package main

import (
	"container/list"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"
)

                                                                              
                                                                               
                                                                        
  
                                                                              
                                                                             
                                                                             
type ResourceGuard struct {
	global    chan struct{}
	gates     map[explorerWorkClass]chan struct{}
	heavyWait time.Duration
	stats     map[explorerWorkClass]*workClassStats

	mu             sync.Mutex
	clients        map[string]*explorerClientBudget
	clientLRU      *list.List
	maxClientState int
	trustedProxies []netip.Prefix
}

type explorerWorkClass uint8

const (
	explorerWorkStandard explorerWorkClass = iota
	explorerWorkWS
	explorerWorkRead
	explorerWorkHeavy
	explorerWorkDepositAddress
	explorerWorkAdmin
)

func (c explorerWorkClass) String() string {
	switch c {
	case explorerWorkStandard:
		return "standard"
	case explorerWorkWS:
		return "ws_handshake"
	case explorerWorkRead:
		return "read"
	case explorerWorkHeavy:
		return "heavy"
	case explorerWorkDepositAddress:
		return "deposit_address"
	case explorerWorkAdmin:
		return "admin"
	default:
		return "unknown"
	}
}

type workClassStats struct {
	requests    atomic.Uint64
	rejected429 atomic.Uint64
	rejected503 atomic.Uint64
	inflight    atomic.Int64
}

type workClassStatsSnapshot struct {
	Requests    uint64 `json:"requests_total"`
	Rejected429 uint64 `json:"rejected_429"`
	Rejected503 uint64 `json:"rejected_503"`
	Inflight    int64  `json:"inflight"`
	Capacity    int    `json:"capacity"`
}

type explorerRouteBudget struct {
	class     explorerWorkClass
	bodyLimit int64
	timeout   time.Duration
	rate      rate.Limit
	burst     int
}

type explorerClientBudget struct {
	limits   map[explorerWorkClass]*rate.Limiter
	lruEntry *list.Element
}

const (
	explorerDefaultBodyLimit = int64(512 << 10)
	explorerWalletBodyLimit  = int64(10 << 20)
	explorerAdminBodyLimit   = int64(64 << 10)
	explorerHeavyWaitWindow  = 200 * time.Millisecond
)

func newResourceGuard(maxInflight int) *ResourceGuard {
	if maxInflight <= 0 {
		maxInflight = maxInt(32, runtime.GOMAXPROCS(0)*16)
	}
	wsCap := maxInt(32, maxInflight/2)
	readCap := maxInt(32, runtime.GOMAXPROCS(0)*8)
	heavyCap := maxInt(4, runtime.GOMAXPROCS(0))
	stats := map[explorerWorkClass]*workClassStats{
		explorerWorkStandard:       {},
		explorerWorkWS:             {},
		explorerWorkRead:           {},
		explorerWorkHeavy:          {},
		explorerWorkDepositAddress: {},
		explorerWorkAdmin:          {},
	}
	return &ResourceGuard{
		global:    make(chan struct{}, maxInflight),
		heavyWait: explorerHeavyWaitWindow,
		stats:     stats,
		gates: map[explorerWorkClass]chan struct{}{
			explorerWorkStandard:       make(chan struct{}, maxInflight),
			explorerWorkWS:             make(chan struct{}, wsCap),
			explorerWorkRead:           make(chan struct{}, readCap),
			explorerWorkHeavy:          make(chan struct{}, heavyCap),
			explorerWorkDepositAddress: make(chan struct{}, 8),
			explorerWorkAdmin:          make(chan struct{}, 1),
		},
		clients:        make(map[string]*explorerClientBudget),
		clientLRU:      list.New(),
		maxClientState: 4096,
		trustedProxies: parseTrustedProxyPrefixes(os.Getenv("EXPLORER_TRUSTED_PROXIES")),
	}
}

func (g *ResourceGuard) classStats(class explorerWorkClass) *workClassStats {
	if g == nil || g.stats == nil {
		return nil
	}
	return g.stats[class]
}

func (g *ResourceGuard) StatsSnapshot() map[string]workClassStatsSnapshot {
	out := make(map[string]workClassStatsSnapshot, len(g.gates))
	for class, gate := range g.gates {
		snap := workClassStatsSnapshot{Capacity: cap(gate)}
		if st := g.classStats(class); st != nil {
			snap.Requests = st.requests.Load()
			snap.Rejected429 = st.rejected429.Load()
			snap.Rejected503 = st.rejected503.Load()
			snap.Inflight = st.inflight.Load()
		}
		out[class.String()] = snap
	}
	return out
}

func acquireBoundedGate(ctx context.Context, gate chan struct{}, wait time.Duration) bool {
	select {
	case gate <- struct{}{}:
		return true
	default:
	}
	if wait <= 0 {
		return false
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case gate <- struct{}{}:
		return true
	case <-timer.C:
		return false
	case <-ctx.Done():
		return false
	}
}

func explorerBudgetForRequest(r *http.Request) explorerRouteBudget {
	budget := explorerBudgetForRoute(r.URL.Path)
	if r.Method != http.MethodGet {
		return budget
	}
	                                                                       
	                                                                       
	if r.URL.Path == "/api/frost/withdraw/result" && r.URL.Query().Get("summary_only") == "1" {
		return explorerBudgetForRoute("")
	}
	                                                                       
	if r.URL.Path == "/api/witness/requests" {
		q := r.URL.Query()
		if q.Has("request_id") || q.Has("native_tx_hash") {
			return explorerBudgetForRoute("/api/tx")
		}
	}
	return budget
}

func (g *ResourceGuard) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		budget := explorerBudgetForRequest(r)
		st := g.classStats(budget.class)
		if st != nil {
			st.requests.Add(1)
		}
		if !g.allowClient(r, budget) {
			if st != nil {
				st.rejected429.Add(1)
			}
			http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
			return
		}
		select {
		case g.global <- struct{}{}:
			defer func() { <-g.global }()
		default:
			if st != nil {
				st.rejected503.Add(1)
			}
			http.Error(w, "Explorer is busy", http.StatusServiceUnavailable)
			return
		}

		gate := g.gates[budget.class]
		wait := time.Duration(0)
		if budget.class == explorerWorkHeavy {
			wait = g.heavyWait
		}
		if !acquireBoundedGate(r.Context(), gate, wait) {
			if st != nil {
				st.rejected503.Add(1)
			}
			http.Error(w, "Explorer is busy", http.StatusServiceUnavailable)
			return
		}
		defer func() { <-gate }()

		if st != nil {
			st.inflight.Add(1)
			defer st.inflight.Add(-1)
		}

		if budget.bodyLimit > 0 && r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, budget.bodyLimit)
		}
		if budget.timeout > 0 {
			ctx, cancel := context.WithTimeout(r.Context(), budget.timeout)
			defer cancel()
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

func explorerBudgetForRoute(path string) explorerRouteBudget {
	                                                                             
	                                                                            
	                                                                          
	                                                    
	standard := explorerRouteBudget{
		class:     explorerWorkStandard,
		bodyLimit: explorerDefaultBodyLimit,
		timeout:   10 * time.Second,
		rate:      rate.Limit(120),
		burst:     240,
	}
	if path == "/rpc" || strings.HasPrefix(path, "/rpc/") {
		standard.bodyLimit = walletRPCBodyLimit
		standard.timeout = walletRPCTimeout
		standard.rate = rate.Limit(30)
		standard.burst = 60
		return standard
	}
	wsHandshake := explorerRouteBudget{
		class:     explorerWorkWS,
		bodyLimit: explorerDefaultBodyLimit,
		timeout:   5 * time.Second,
		rate:      rate.Limit(10),
		burst:     20,
	}
	readLane := explorerRouteBudget{
		class:     explorerWorkRead,
		bodyLimit: explorerDefaultBodyLimit,
		timeout:   8 * time.Second,
		rate:      rate.Limit(60),
		burst:     120,
	}
	heavy := explorerRouteBudget{
		class:     explorerWorkHeavy,
		bodyLimit: explorerDefaultBodyLimit,
		timeout:   8 * time.Second,
		rate:      rate.Limit(12),
		burst:     24,
	}
	depositAddr := explorerRouteBudget{
		class:     explorerWorkDepositAddress,
		bodyLimit: explorerDefaultBodyLimit,
		timeout:   10 * time.Second,
		rate:      rate.Every(15 * time.Second),
		burst:     5,
	}
	switch path {
	case "/api/ws":
		return wsHandshake
	case "/api/wallet/deposit-address":
		return depositAddr
	case "/api/orderbook", "/api/future/orderbook",
		"/api/klines", "/api/future/klines",
		"/api/trades", "/api/future/trades",
		"/api/block", "/api/tx", "/api/address",
		"/api/txhistory", "/api/recentblocks", "/api/recenttxs",
		"/api/myorders", "/api/future/myorders", "/api/future/positions",
		"/api/tradingpairs", "/api/spot/markets/hot", "/api/spot/markets/search",
		"/api/future/markets/hot", "/api/future/markets/search",
		"/api/tokenregistry", "/api/token/transactions",
		"/api/campaigns", "/api/campaigns/leaderboard", "/api/campaigns/address",
		"/api/session/list", "/api/session/get",
		"/api/oracle/markets", "/api/oracle/feeds", "/api/oracle/feed-history", "/api/oracle/module",
		"/api/buyback/summary", "/api/buyback/history",
		"/api/gov/params", "/api/gov/proposals", "/api/gov/proposal":
		return readLane
	case "/api/summary",
		"/api/frost/withdraw/queue", "/api/frost/withdraw/jobs",
		"/api/frost/withdraw/page", "/api/frost/withdraw/detail", "/api/frost/withdraw/result",
		"/api/frost/withdraw/availability", "/api/frost/withdraw/batch", "/api/frost/vault/handover/page",
		"/api/frost/btc/policy", "/api/frost/withdraw/parts", "/api/frost/withdraw/part", "/api/frost/vault/migration/parts",
		"/api/witness/requests", "/api/witness/rewards", "/api/witness/history", "/api/witness/history/detail", "/api/witness/my_requests", "/api/witness/list",
		"/api/frost/dkg/list", "/api/frost/dkg/progress", "/api/frost/vault/list", "/api/frost/vault/activity", "/api/frost/vault/utxos",
		"/api/frost/vault/migration/detail", "/api/frost/vault/migration/download",
		"/api/user/activity", "/api/miner/list", "/api/miner/distribution", "/api/miner/earnings", "/api/cert/summary", "/api/referral/rebates",
		"/api/tokens", "/api/token/holders":
		return heavy
	case "/api/wallet/submittx", "/api/session/submittx":
		standard.bodyLimit = explorerWalletBodyLimit
		standard.timeout = 15 * time.Second
		standard.rate = rate.Limit(30)
		standard.burst = 60
		return standard
	case "/api/wallet/action/prepare", "/api/wallet/action/submit":
		standard.bodyLimit = walletActionJSONLimit
		standard.timeout = 15 * time.Second
		return standard
	default:
		return standard
	}
}

func explorerAdminBudget() explorerRouteBudget {
	return explorerRouteBudget{
		class:     explorerWorkAdmin,
		bodyLimit: explorerAdminBodyLimit,
		timeout:   10 * time.Second,
		rate:      rate.Limit(5),
		burst:     10,
	}
}

func (g *ResourceGuard) WrapAdmin(next http.Handler, token string) http.Handler {
	trimmedToken := strings.TrimSpace(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
			http.Error(w, "admin listener does not accept browser requests", http.StatusForbidden)
			return
		}
		if !isLoopbackRemote(r.RemoteAddr) {
			http.Error(w, "admin listener is loopback-only", http.StatusForbidden)
			return
		}
		if trimmedToken != "" && r.Header.Get("X-Explorer-Admin-Token") != trimmedToken {
			http.Error(w, "admin authentication required", http.StatusForbidden)
			return
		}

		budget := explorerAdminBudget()
		if !g.allowClientWithBudget(r, budget) {
			http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
			return
		}
		select {
		case g.global <- struct{}{}:
			defer func() { <-g.global }()
		default:
			http.Error(w, "Explorer is busy", http.StatusServiceUnavailable)
			return
		}
		gate := g.gates[budget.class]
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		default:
			http.Error(w, "Admin plane is busy", http.StatusServiceUnavailable)
			return
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, budget.bodyLimit)
		}
		ctx, cancel := context.WithTimeout(r.Context(), budget.timeout)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (g *ResourceGuard) allowClient(r *http.Request, budget explorerRouteBudget) bool {
	return g.allowClientWithBudget(r, budget)
}

func (g *ResourceGuard) allowClientWithBudget(r *http.Request, budget explorerRouteBudget) bool {
	key := g.clientIP(r)

	g.mu.Lock()
	state := g.clients[key]
	if state == nil {
		maxClientState := g.maxClientState
		if maxClientState <= 0 {
			maxClientState = 1
		}
		if len(g.clients) >= maxClientState {
			g.evictOldestClientLocked()
		}
		state = &explorerClientBudget{limits: make(map[explorerWorkClass]*rate.Limiter)}
		if g.clientLRU == nil {
			g.clientLRU = list.New()
		}
		state.lruEntry = g.clientLRU.PushBack(key)
		g.clients[key] = state
	} else {
		if g.clientLRU == nil {
			g.clientLRU = list.New()
		}
		if state.lruEntry == nil {
			state.lruEntry = g.clientLRU.PushBack(key)
		} else {
			g.clientLRU.MoveToBack(state.lruEntry)
		}
	}
	limiter := state.limits[budget.class]
	if limiter == nil {
		limiter = rate.NewLimiter(budget.rate, budget.burst)
		state.limits[budget.class] = limiter
	}
	g.mu.Unlock()
	return limiter.Allow()
}

const maxForwardedProxyHops = 32

                                                                        
                                                                              
                                                                              
                                   
func (g *ResourceGuard) clientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	remoteText := explorerClientIP(r.RemoteAddr)
	remote, err := netip.ParseAddr(strings.Trim(remoteText, "[]"))
	if err != nil {
		return remoteText
	}
	remote = remote.Unmap()
	if !g.isTrustedProxy(remote) {
		return remote.String()
	}

	values := r.Header.Values("X-Forwarded-For")
	if len(values) == 0 {
		return remote.String()
	}
	hops := strings.Split(strings.Join(values, ","), ",")
	if len(hops) == 0 || len(hops) > maxForwardedProxyHops {
		return remote.String()
	}

	current := remote
	for i := len(hops) - 1; i >= 0; i-- {
		if !g.isTrustedProxy(current) {
			return current.String()
		}
		hop, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(hops[i]), "[]"))
		if err != nil {
			return remote.String()
		}
		current = hop.Unmap()
	}
	return current.String()
}

func (g *ResourceGuard) isTrustedProxy(ip netip.Addr) bool {
	for _, prefix := range g.trustedProxies {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func parseTrustedProxyPrefixes(raw string) []netip.Prefix {
	const maxTrustedProxyPrefixes = 128
	prefixes := make([]netip.Prefix, 0)
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if len(prefixes) >= maxTrustedProxyPrefixes {
			break
		}
		if prefix, err := netip.ParsePrefix(item); err == nil {
			if prefix.Addr().Is4In6() {
				                                                                  
				                                             
				continue
			}
			prefixes = append(prefixes, prefix.Masked())
			continue
		}
		if ip, err := netip.ParseAddr(strings.Trim(item, "[]")); err == nil {
			ip = ip.Unmap()
			prefixes = append(prefixes, netip.PrefixFrom(ip, ip.BitLen()))
		}
	}
	return prefixes
}

func (g *ResourceGuard) evictOldestClientLocked() {
	if g.clientLRU == nil {
		return
	}
	oldest := g.clientLRU.Front()
	if oldest == nil {
		return
	}
	g.clientLRU.Remove(oldest)
	if key, ok := oldest.Value.(string); ok {
		delete(g.clients, key)
	}
}

func explorerClientIP(remote string) string {
	host, _, err := net.SplitHostPort(remote)
	if err == nil && host != "" {
		return host
	}
	return remote
}

func isLoopbackRemote(remote string) bool {
	host := explorerClientIP(remote)
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isLoopbackListenAddress(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	host = strings.Trim(host, "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func explorerServerError(err error) error {
	if err == nil || err == http.ErrServerClosed {
		return nil
	}
	return fmt.Errorf("explorer server: %w", err)
}
