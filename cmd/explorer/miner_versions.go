package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"dex/minerlifecycle"
	"dex/pb"
)

const (
	minerVersionCacheEntries           = 1024
	minerVersionCacheMaxBytes          = 512 << 10
	minerVersionFreshTTL               = 5 * time.Minute
	minerVersionRetainTTL              = 15 * time.Minute
	minerVersionNegativeTTL            = 60 * time.Second
	minerVersionProbeWorkers           = 4
	minerVersionProbeQueueSize         = 256
	minerVersionProbeTimeout           = 2 * time.Second
	minerVersionDNSTimeout             = 1 * time.Second
	minerVersionDialTimeout            = 1 * time.Second
	minerVersionTLSHandshakeTimeout    = 1 * time.Second
	minerVersionRespHeaderTimeout      = 1500 * time.Millisecond
	minerVersionMaxResponseBytes       = 8 << 10
	minerVersionMaxEndpointLen         = 259
	minerVersionMaxDNSAttempts         = 2
	minerVersionWarmupInitialDelay     = 2 * time.Second
	minerVersionWarmupInterval         = 3 * time.Minute
	minerVersionWarmupRetryBase        = 15 * time.Second
	minerVersionWarmupRoundTimeout     = 15 * time.Second
	minerVersionWarmupPageTimeout      = 5 * time.Second
	minerVersionWarmupConsistencyRetry = 150 * time.Millisecond
	minerVersionWarmupMaxPages         = 20
	minerVersionWarmupMaxItems         = 1000
	minerVersionWarmupMaxNodeAttempts  = 3
)

var (
	errMinerVersionInvalidEndpoint     = errors.New("invalid miner probe endpoint")
	errMinerVersionBlockedIP           = errors.New("miner probe target IP is not public")
	errMinerVersionBlockedNetwork      = errors.New("miner probe network is not tcp")
	errMinerVersionWarmupNoNode        = errors.New("no configured node available for miner version warmup")
	errMinerVersionWarmupQueueFull     = errors.New("miner version probe queue full during warmup")
	errMinerVersionWarmupInvalidCursor = errors.New("invalid or duplicate miner list cursor during warmup")
)

var blockedMinerProbePrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("::ffff:0:0/96"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
}

type minerVersionInfo struct {
	DexVersion  string
	BuildCommit string
}

type minerVersionRecord struct {
	endpoint     string
	dexVersion   string
	buildCommit  string
	reachable    bool
	observed     bool
	refreshAfter time.Time
}

func (r minerVersionRecord) visible() (minerVersionInfo, bool) {
	if r.dexVersion == "" {
		return minerVersionInfo{}, false
	}
	return minerVersionInfo{DexVersion: r.dexVersion, BuildCommit: r.buildCommit}, true
}

type minerVersionProbeTask struct {
	address  string
	endpoint string
}

                                                                                                      
                                                                                                  
type minerVersionProber struct {
	cache              *boundedTTLCache[minerVersionRecord]
	client             *http.Client
	queue              chan minerVersionProbeTask
	onChange           func()
	warmupFetch        func(ctx context.Context, emit func(address, endpoint string) bool) error
	now                func() time.Time
	freshTTL           time.Duration
	retainTTL          time.Duration
	negativeTTL        time.Duration
	probeLimit         time.Duration
	warmupInitialDelay time.Duration
	warmupInterval     time.Duration
	warmupRetryBase    time.Duration
	warmupRoundTimeout time.Duration

	mu      sync.Mutex
	pending map[string]string

	startOnce sync.Once
	stopOnce  sync.Once
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	started   atomic.Bool
	stopped   atomic.Bool
}

func newMinerVersionProber(onChange func()) *minerVersionProber {
	return &minerVersionProber{
		cache:              newBoundedTTLCache[minerVersionRecord](minerVersionCacheEntries, minerVersionCacheMaxBytes, 1),
		client:             newMinerVersionHTTPClient(nil),
		queue:              make(chan minerVersionProbeTask, minerVersionProbeQueueSize),
		onChange:           onChange,
		now:                time.Now,
		freshTTL:           minerVersionFreshTTL,
		retainTTL:          minerVersionRetainTTL,
		negativeTTL:        minerVersionNegativeTTL,
		probeLimit:         minerVersionProbeTimeout,
		warmupInitialDelay: minerVersionWarmupInitialDelay,
		warmupInterval:     minerVersionWarmupInterval,
		warmupRetryBase:    minerVersionWarmupRetryBase,
		warmupRoundTimeout: minerVersionWarmupRoundTimeout,
		pending:            make(map[string]string),
	}
}

                                                                                                                                
func (p *minerVersionProber) SetWarmupFetcher(fn func(ctx context.Context, emit func(address, endpoint string) bool) error) {
	if p == nil || p.started.Load() {
		return
	}
	p.warmupFetch = fn
}

func (p *minerVersionProber) Start() {
	if p == nil {
		return
	}
	p.startOnce.Do(func() {
		p.ctx, p.cancel = context.WithCancel(context.Background())
		p.started.Store(true)
		for i := 0; i < minerVersionProbeWorkers; i++ {
			p.wg.Add(1)
			go func() {
				defer p.wg.Done()
				p.runWorker()
			}()
		}
		if p.warmupFetch != nil {
			p.wg.Add(1)
			go func() {
				defer p.wg.Done()
				p.runWarmupLoop()
			}()
		}
	})
}

func (p *minerVersionProber) Stop() {
	if p == nil {
		return
	}
	p.stopOnce.Do(func() {
		p.stopped.Store(true)
		if p.cancel != nil {
			p.cancel()
		}
		if p.client != nil {
			p.client.CloseIdleConnections()
		}
	})
	p.wg.Wait()
}

func (p *minerVersionProber) CacheStats() boundedCacheStats {
	if p == nil || p.cache == nil {
		return boundedCacheStats{}
	}
	return p.cache.Stats()
}

                                                                                                               
                                           
func (p *minerVersionProber) RecordObserved(address, endpoint, dexVersion, buildCommit string) {
	if p == nil || p.stopped.Load() || !minerlifecycle.ValidAddress(address) {
		return
	}
	ver := sanitizeExplorerDexVersion(dexVersion)
	commit := ""
	if ver != "" {
		commit = sanitizeExplorerBuildCommit(buildCommit)
	}
	now := p.now()
	p.storeRecord(address, minerVersionRecord{
		endpoint:     strings.TrimSpace(endpoint),
		dexVersion:   ver,
		buildCommit:  commit,
		reachable:    true,
		observed:     true,
		refreshAfter: now.Add(p.freshTTL),
	}, p.retainTTL)
}

                                                                                                                                    
func (p *minerVersionProber) LookupOrEnqueue(address, endpoint string) (minerVersionInfo, bool) {
	info, ok, _ := p.lookupAndMaybeEnqueue(address, endpoint)
	return info, ok
}

func (p *minerVersionProber) lookupAndMaybeEnqueue(address, endpoint string) (minerVersionInfo, bool, bool) {
	if p == nil || !minerlifecycle.ValidAddress(address) {
		return minerVersionInfo{}, false, false
	}
	ep := strings.TrimSpace(endpoint)
	now := p.now()
	if rec, ok := p.cache.Get(address); ok {
		if rec.observed {
			info, vis := rec.visible()
			return info, vis, false
		}
		if rec.endpoint == ep {
			queueFull := false
			if rec.reachable && !now.Before(rec.refreshAfter) && ep != "" {
				queueFull = p.enqueue(address, ep)
			}
			info, vis := rec.visible()
			return info, vis, queueFull
		}
	}
	queueFull := false
	if ep != "" {
		queueFull = p.enqueue(address, ep)
	}
	return minerVersionInfo{}, false, queueFull
}

func (p *minerVersionProber) enqueue(address, endpoint string) bool {
	if !p.started.Load() || p.stopped.Load() {
		return false
	}
	if _, _, err := validateProbeEndpoint(endpoint); err != nil {
		p.storeRecord(address, minerVersionRecord{endpoint: endpoint}, p.negativeTTL)
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped.Load() {
		return false
	}
	if _, exists := p.pending[address]; exists {
		return false
	}
	if len(p.pending) >= minerVersionProbeQueueSize+minerVersionProbeWorkers {
		return true
	}
	select {
	case p.queue <- minerVersionProbeTask{address: address, endpoint: endpoint}:
		p.pending[address] = endpoint
		return false
	default:
		return true
	}
}

func (p *minerVersionProber) effectiveWarmupInterval() time.Duration {
	if p.warmupInterval > 0 {
		return p.warmupInterval
	}
	return minerVersionWarmupInterval
}

func (p *minerVersionProber) warmupBackoff(consecutiveFails int) time.Duration {
	maxDelay := p.effectiveWarmupInterval()
	base := p.warmupRetryBase
	if base <= 0 {
		base = minerVersionWarmupRetryBase
	}
	if base >= maxDelay {
		return maxDelay
	}
	shift := consecutiveFails - 1
	if shift < 0 {
		shift = 0
	}
	if shift > 4 {
		shift = 4
	}
	if d := base << shift; d > 0 && d < maxDelay {
		return d
	}
	return maxDelay
}

func (p *minerVersionProber) runWarmupLoop() {
	delay := p.warmupInitialDelay
	if delay < 0 {
		delay = 0
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()

	consecutiveFails := 0
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-timer.C:
		}
		if err := p.runWarmupRound(); err != nil {
			if p.ctx.Err() != nil {
				return
			}
			consecutiveFails++
			delay = p.warmupBackoff(consecutiveFails)
		} else {
			consecutiveFails = 0
			delay = p.effectiveWarmupInterval()
		}
		timer.Reset(delay)
	}
}

func (p *minerVersionProber) runWarmupRound() error {
	timeout := p.warmupRoundTimeout
	if timeout <= 0 {
		timeout = minerVersionWarmupRoundTimeout
	}
	roundCtx, cancel := context.WithTimeout(p.ctx, timeout)
	defer cancel()
	return p.warmupFetch(roundCtx, func(address, endpoint string) bool {
		if roundCtx.Err() != nil || p.stopped.Load() {
			return false
		}
		_, _, queueFull := p.lookupAndMaybeEnqueue(address, endpoint)
		return !queueFull
	})
}

type warmupMinerListPage struct {
	Consistent bool   `json:"consistent"`
	Error      string `json:"error"`
	HasMore    bool   `json:"has_more"`
	NextCursor string `json:"next_cursor"`
	Items      []struct {
		Address  string `json:"address"`
		State    string `json:"state"`
		Endpoint string `json:"endpoint"`
	} `json:"items"`
}

func (s *server) fetchWarmupMinerVersions(ctx context.Context, emit func(address, endpoint string) bool) error {
	candidates := s.orderedStickyNodes("", explorerHealthHeightLag, minerVersionWarmupMaxNodeAttempts)
	if len(candidates) == 0 {
		return errMinerVersionWarmupNoNode
	}
	pageTimeout := s.timeoutOrDefault()
	if pageTimeout > minerVersionWarmupPageTimeout {
		pageTimeout = minerVersionWarmupPageTimeout
	}
	var lastErr error
	for _, node := range candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		seenAddrs := make(map[string]struct{})
		seenCursors := make(map[string]struct{})
		cursor, scanned := "", 0
		failedFirstPage := false
		for page := 0; page < minerVersionWarmupMaxPages && scanned < minerVersionWarmupMaxItems; page++ {
			res, err := s.fetchWarmupMinerListPage(ctx, node, cursor, pageTimeout)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if page == 0 {
					lastErr = err
					failedFirstPage = true
					break
				}
				return err
			}
			for _, item := range res.Items {
				if scanned >= minerVersionWarmupMaxItems {
					return nil
				}
				scanned++
				if item.State != "active" && item.State != "probation" {
					continue
				}
				addr := strings.TrimSpace(item.Address)
				ep := strings.TrimSpace(item.Endpoint)
				if ep == "" || !minerlifecycle.ValidAddress(addr) {
					continue
				}
				if _, dup := seenAddrs[addr]; dup {
					continue
				}
				seenAddrs[addr] = struct{}{}
				if !emit(addr, ep) {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					return errMinerVersionWarmupQueueFull
				}
			}
			if !res.HasMore || res.NextCursor == "" || page+1 >= minerVersionWarmupMaxPages || scanned >= minerVersionWarmupMaxItems {
				return nil
			}
			if _, err := minerlifecycle.DecodeListCursor("all", res.NextCursor); err != nil {
				return errMinerVersionWarmupInvalidCursor
			}
			if _, dup := seenCursors[res.NextCursor]; dup {
				return errMinerVersionWarmupInvalidCursor
			}
			seenCursors[res.NextCursor] = struct{}{}
			cursor = res.NextCursor
		}
		if !failedFirstPage {
			return nil
		}
	}
	if lastErr != nil {
		return lastErr
	}
	return errMinerVersionWarmupNoNode
}

func (s *server) fetchWarmupMinerListPage(ctx context.Context, node, cursor string, pageTimeout time.Duration) (warmupMinerListPage, error) {
	params := url.Values{"state": {"all"}, "limit": {strconv.Itoa(minerlifecycle.MaxListLimit)}}
	if cursor != "" {
		params.Set("cursor", cursor)
	}
	endpoint := (&url.URL{Scheme: "https", Host: node, Path: "/miner/list", RawQuery: params.Encode()}).String()
	for attempt := 0; attempt < 2; attempt++ {
		pageCtx, cancel := context.WithTimeout(ctx, pageTimeout)
		req, err := http.NewRequestWithContext(pageCtx, http.MethodGet, endpoint, nil)
		if err != nil {
			cancel()
			return warmupMinerListPage{}, err
		}
		resp, err := s.nodeDo(req)
		if err != nil {
			cancel()
			return warmupMinerListPage{}, err
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, minerListMaxBodyBytes+1))
		_ = resp.Body.Close()
		cancel()
		if readErr != nil || len(raw) > minerListMaxBodyBytes || resp.StatusCode != http.StatusOK {
			return warmupMinerListPage{}, errors.New("miner list warmup upstream error")
		}
		var parsed warmupMinerListPage
		if err := json.Unmarshal(raw, &parsed); err != nil || parsed.Error != "" {
			return warmupMinerListPage{}, errors.New("miner list warmup invalid payload")
		}
		if parsed.Consistent {
			return parsed, nil
		}
		if attempt == 0 {
			timer := time.NewTimer(minerVersionWarmupConsistencyRetry)
			select {
			case <-ctx.Done():
				timer.Stop()
				return warmupMinerListPage{}, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return warmupMinerListPage{}, errors.New("miner list warmup inconsistent snapshot")
}

func (p *minerVersionProber) runWorker() {
	for {
		select {
		case <-p.ctx.Done():
			return
		case task := <-p.queue:
			p.probeAndStore(task)
		}
	}
}

func (p *minerVersionProber) probeAndStore(task minerVersionProbeTask) {
	defer func() {
		p.mu.Lock()
		if p.pending[task.address] == task.endpoint {
			delete(p.pending, task.address)
		}
		p.mu.Unlock()
	}()
	if p.ctx.Err() != nil {
		return
	}
	rec, ttl, ok := p.probeOnce(p.ctx, task)
	if !ok || p.ctx.Err() != nil {
		return
	}
	p.storeRecord(task.address, rec, ttl)
}

func (p *minerVersionProber) probeOnce(parent context.Context, task minerVersionProbeTask) (minerVersionRecord, time.Duration, bool) {
	neg := minerVersionRecord{endpoint: task.endpoint}
	if _, _, err := validateProbeEndpoint(task.endpoint); err != nil {
		return neg, p.negativeTTL, true
	}
	timeout := p.probeLimit
	if timeout <= 0 {
		timeout = minerVersionProbeTimeout
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+task.endpoint+"/heightquery", nil)
	if err != nil {
		return neg, p.negativeTTL, true
	}
	req.Header.Set("Accept", "application/x-protobuf")

	resp, err := p.client.Do(req)
	if err != nil {
		if parent.Err() != nil {
			return minerVersionRecord{}, 0, false
		}
		return neg, p.negativeTTL, true
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return neg, p.negativeTTL, true
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, minerVersionMaxResponseBytes+1))
	if err != nil || len(raw) > minerVersionMaxResponseBytes {
		return neg, p.negativeTTL, true
	}
	var hr pb.HeightResponse
	if err := pb.UnmarshalSanitize(raw, &hr); err != nil || hr.Address != task.address {
		return neg, p.negativeTTL, true
	}
	ver := sanitizeExplorerDexVersion(hr.DexVersion)
	commit := ""
	if ver != "" {
		commit = sanitizeExplorerBuildCommit(hr.BuildCommit)
	}
	now := p.now()
	return minerVersionRecord{
		endpoint:     task.endpoint,
		dexVersion:   ver,
		buildCommit:  commit,
		reachable:    true,
		refreshAfter: now.Add(p.freshTTL),
	}, p.retainTTL, true
}

func (p *minerVersionProber) storeRecord(address string, next minerVersionRecord, ttl time.Duration) {
	prev, hadPrev := p.cache.Get(address)
	if hadPrev && prev.observed && !next.observed && !next.reachable {
		return
	}
	weight := int64(len(address) + len(next.endpoint) + len(next.dexVersion) + len(next.buildCommit) + 128)
	p.cache.Set(address, next, weight, ttl)
	prevVis, _ := prev.visible()
	nextVis, _ := next.visible()
	if (prevVis != nextVis || (prev.endpoint != next.endpoint && nextVis.DexVersion != "")) && p.onChange != nil {
		p.onChange()
	}
}

type minerProbeLookupFunc func(ctx context.Context, host string) ([]netip.Addr, error)

func newMinerVersionHTTPClient(lookup minerProbeLookupFunc) *http.Client {
	return &http.Client{
		Transport: newMinerVersionTransport(lookup),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func newMinerVersionTransport(lookup minerProbeLookupFunc) *http.Transport {
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	return &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialPublicMinerProbe(ctx, network, addr, lookup)
		},
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS13,
			MaxVersion:         tls.VersionTLS13,
			InsecureSkipVerify: true,                                                                               
			NextProtos:         []string{"http/1.1"},
		},
		DisableKeepAlives:     true,
		TLSHandshakeTimeout:   minerVersionTLSHandshakeTimeout,
		ResponseHeaderTimeout: minerVersionRespHeaderTimeout,
		MaxConnsPerHost:       minerVersionProbeWorkers,
		ForceAttemptHTTP2:     false,
	}
}

func dialPublicMinerProbe(ctx context.Context, network, addr string, lookup minerProbeLookupFunc) (net.Conn, error) {
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, errMinerVersionBlockedNetwork
	}
	host, port, err := validateProbeEndpoint(addr)
	if err != nil {
		return nil, err
	}
	var targets []netip.Addr
	if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
		ip = ip.Unmap()
		if !isPublicProbeIP(ip) {
			return nil, errMinerVersionBlockedIP
		}
		targets = []netip.Addr{ip}
	} else {
		dnsCtx, cancel := context.WithTimeout(ctx, minerVersionDNSTimeout)
		resolved, lookupErr := lookup(dnsCtx, host)
		cancel()
		if lookupErr != nil {
			return nil, lookupErr
		}
		seen := make(map[netip.Addr]struct{}, minerVersionMaxDNSAttempts)
		for _, ip := range resolved {
			ip = ip.Unmap()
			if !isPublicProbeIP(ip) {
				continue
			}
			if _, dup := seen[ip]; dup {
				continue
			}
			seen[ip] = struct{}{}
			targets = append(targets, ip)
			if len(targets) >= minerVersionMaxDNSAttempts {
				break
			}
		}
		if len(targets) == 0 {
			return nil, errMinerVersionBlockedIP
		}
	}
	dialer := &net.Dialer{
		Timeout: minerVersionDialTimeout,
		Control: minerProbeDialControl,
	}
	var lastErr error
	for _, ip := range targets {
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
	}
	if lastErr == nil {
		lastErr = errMinerVersionBlockedIP
	}
	return nil, lastErr
}

func minerProbeDialControl(network, address string, _ syscall.RawConn) error {
	if !strings.HasPrefix(network, "tcp") {
		return errMinerVersionBlockedNetwork
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return errMinerVersionInvalidEndpoint
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !isPublicProbeIP(ip) {
		return errMinerVersionBlockedIP
	}
	return nil
}

func isPublicProbeIP(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	for _, prefix := range blockedMinerProbePrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func validateProbeEndpoint(raw string) (string, string, error) {
	if raw == "" || len(raw) > minerVersionMaxEndpointLen {
		return "", "", errMinerVersionInvalidEndpoint
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c <= 0x20 || c >= 0x7f || c == '/' || c == '?' || c == '#' || c == '@' || c == '\\' {
			return "", "", errMinerVersionInvalidEndpoint
		}
	}
	host, portStr, err := net.SplitHostPort(raw)
	if err != nil || host == "" || portStr == "" {
		return "", "", errMinerVersionInvalidEndpoint
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != portStr {
		return "", "", errMinerVersionInvalidEndpoint
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !isPublicProbeIP(ip) {
			return "", "", errMinerVersionBlockedIP
		}
		return ip.Unmap().String(), portStr, nil
	}
	if !isValidPublicProbeHostname(host) {
		return "", "", errMinerVersionInvalidEndpoint
	}
	return strings.ToLower(host), portStr, nil
}

func isValidPublicProbeHostname(host string) bool {
	if len(host) == 0 || len(host) > 253 || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	lower := strings.ToLower(host)
	if lower == "localhost" || strings.HasSuffix(lower, ".localhost") ||
		strings.HasSuffix(lower, ".local") || strings.HasSuffix(lower, ".internal") ||
		strings.HasSuffix(lower, ".home.arpa") {
		return false
	}
	labels := strings.Split(lower, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	tld := labels[len(labels)-1]
	allDigits := true
	for i := 0; i < len(tld); i++ {
		if tld[i] < '0' || tld[i] > '9' {
			allDigits = false
			break
		}
	}
	return !allDigits
}

func sanitizeExplorerDexVersion(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) == 0 || len(s) > 64 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		alnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if i == 0 {
			if !alnum {
				return ""
			}
			continue
		}
		if !alnum && c != '.' && c != '_' && c != '+' && c != '-' {
			return ""
		}
	}
	return s
}

func sanitizeExplorerBuildCommit(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) < 7 || len(s) > 40 || strings.EqualFold(s, "unknown") {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f':
			b.WriteByte(c)
		case c >= 'A' && c <= 'F':
			b.WriteByte(c + ('a' - 'A'))
		default:
			return ""
		}
	}
	return b.String()
}
