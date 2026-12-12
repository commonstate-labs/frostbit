package sender

import (
	"container/list"
	"context"
	"crypto/tls"
	"dex/config"
	"dex/logs"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

const (
	defaultQUICDialTimeout     = 700 * time.Millisecond
	defaultTCPFallbackTTL      = 5 * time.Minute
	defaultTCPFallbackMaxPeers = 1024
	tcpMaxConnsPerHost         = 16
	tcpMaxIdleConnsPerHost     = 8
	tcpMaxIdleConns            = 128
	tcpIdleConnTimeout         = 45 * time.Second
	tcpTLSHandshakeTimeout     = 3 * time.Second
)

type http3ClientOptions struct {
	quicDialTimeout time.Duration
	fallbackTTL     time.Duration
	fallbackMax     int
	now             func() time.Time
	h3Transport     http.RoundTripper
	tcpTransport    http.RoundTripper
}

type headerRoundTripper struct {
	rt      http.RoundTripper
	address string
}

func (h *headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if clone.Header == nil {
		clone.Header = make(http.Header)
	}
	clone.Header.Set("X-Node-Address", h.address)
	clone.Header.Set("Accept-Encoding", "gzip")
	return h.rt.RoundTrip(clone)
}

func (h *headerRoundTripper) CloseIdleConnections() {
	if closer, ok := h.rt.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

type quicDialError struct {
	err error
	at  time.Time
}

func (e *quicDialError) Error() string { return e.err.Error() }
func (e *quicDialError) Unwrap() error { return e.err }

type peerRoute uint8

const (
	routeQUIC peerRoute = iota
	routeTCP
	routeQUICProbe
)

type peerFallbackEntry struct {
	key       string
	expiresAt time.Time
	probing   bool
	elem      *list.Element
}

type peerFallbackTable struct {
	mu       sync.RWMutex
	count    atomic.Int32
	maxPeers int
	ttl      time.Duration
	now      func() time.Time
	entries  map[string]*peerFallbackEntry
	lru      list.List
}

func newPeerFallbackTable(maxPeers int, ttl time.Duration, now func() time.Time) *peerFallbackTable {
	if maxPeers < 1 {
		maxPeers = defaultTCPFallbackMaxPeers
	}
	if ttl <= 0 {
		ttl = defaultTCPFallbackTTL
	}
	if now == nil {
		now = time.Now
	}
	return &peerFallbackTable{
		maxPeers: maxPeers,
		ttl:      ttl,
		now:      now,
		entries:  make(map[string]*peerFallbackEntry),
	}
}

func (t *peerFallbackTable) decide(key string) peerRoute {
	if t == nil || key == "" || t.count.Load() == 0 {
		return routeQUIC
	}
	now := t.now()
	t.mu.RLock()
	e := t.entries[key]
	if e == nil {
		t.mu.RUnlock()
		return routeQUIC
	}
	if now.Before(e.expiresAt) || e.probing {
		t.mu.RUnlock()
		return routeTCP
	}
	t.mu.RUnlock()

	t.mu.Lock()
	defer t.mu.Unlock()
	e = t.entries[key]
	if e == nil {
		return routeQUIC
	}
	if t.now().Before(e.expiresAt) || e.probing {
		return routeTCP
	}
	e.probing = true
	return routeQUICProbe
}

                                                                                                       
func (t *peerFallbackTable) markTCP(key string) bool {
	if t == nil || key == "" {
		return false
	}
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if e := t.entries[key]; e != nil {
		e.expiresAt = now.Add(t.ttl)
		e.probing = false
		t.lru.MoveToFront(e.elem)
		return false
	}
	t.evictIfFullLocked(now)
	e := &peerFallbackEntry{key: key, expiresAt: now.Add(t.ttl)}
	e.elem = t.lru.PushFront(e)
	t.entries[key] = e
	t.count.Store(int32(len(t.entries)))
	return true
}

func (t *peerFallbackTable) evictIfFullLocked(now time.Time) {
	for len(t.entries) >= t.maxPeers {
		var victim *peerFallbackEntry
		for elem := t.lru.Back(); elem != nil; elem = elem.Prev() {
			cand := elem.Value.(*peerFallbackEntry)
			if !cand.probing && !now.Before(cand.expiresAt) {
				victim = cand
				break
			}
		}
		if victim == nil {
			for elem := t.lru.Back(); elem != nil; elem = elem.Prev() {
				cand := elem.Value.(*peerFallbackEntry)
				if !cand.probing {
					victim = cand
					break
				}
			}
		}
		if victim == nil {
			if back := t.lru.Back(); back != nil {
				victim = back.Value.(*peerFallbackEntry)
			} else {
				return
			}
		}
		t.lru.Remove(victim.elem)
		delete(t.entries, victim.key)
	}
}

func (t *peerFallbackTable) clear(key string) bool {
	if t == nil || key == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.entries[key]
	if e == nil {
		return false
	}
	t.lru.Remove(e.elem)
	delete(t.entries, key)
	t.count.Store(int32(len(t.entries)))
	return true
}

func (t *peerFallbackTable) releaseProbe(key string) {
	if t == nil || key == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if e := t.entries[key]; e != nil {
		e.probing = false
	}
}

func (t *peerFallbackTable) len() int {
	if t == nil {
		return 0
	}
	return int(t.count.Load())
}

type fallbackRoundTripper struct {
	h3    http.RoundTripper
	tcp   http.RoundTripper
	table *peerFallbackTable
	now   func() time.Time
}

func (f *fallbackRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	key := fallbackPeerKey(req.URL)
	route := f.table.decide(key)
	if route == routeTCP {
		return f.tcp.RoundTrip(req)
	}
	probeHandled := false
	if route == routeQUICProbe {
		defer func() {
			if !probeHandled {
				f.table.releaseProbe(key)
			}
		}()
	}

	resp, err, isDialErr := f.roundTripH3(req)
	if err == nil {
		if route == routeQUICProbe {
			probeHandled = true
			if f.table.clear(key) {
				logs.Info("[Sender][Transport] peer=%s recovered to HTTP/3", key)
			}
		}
		return resp, nil
	}
	if req.Context().Err() != nil {
		return nil, err
	}
	if !isDialErr {
		                                                                                       
		if route == routeQUICProbe {
			probeHandled = true
			if f.table.clear(key) {
				logs.Info("[Sender][Transport] peer=%s recovered to HTTP/3", key)
			}
		}
		return nil, err
	}

	isNew := f.table.markTCP(key)
	probeHandled = true
	if isNew {
		logs.Info("[Sender][Transport] peer=%s QUIC dial unreachable, switching to TCP/TLS 1.3 for %s", key, f.table.ttl)
	} else {
		logs.Debug("[Sender][Transport] peer=%s QUIC probe still unreachable, extending TCP/TLS 1.3 for %s", key, f.table.ttl)
	}

	retryReq, ok, bodyErr := cloneForRetry(req)
	if bodyErr != nil || !ok {
		return nil, err
	}
	return f.tcp.RoundTrip(retryReq)
}

func (f *fallbackRoundTripper) roundTripH3(req *http.Request) (*http.Response, error, bool) {
	for attempt := 0; attempt < 2; attempt++ {
		attemptStart := f.now()
		curReq := req
		if attempt > 0 {
			cloned, ok, bodyErr := cloneForRetry(req)
			if bodyErr != nil || !ok {
				return nil, bodyErr, false
			}
			curReq = cloned
		}
		resp, err := f.h3.RoundTrip(curReq)
		if err == nil {
			return resp, nil, false
		}
		var dialErr *quicDialError
		if !errors.As(err, &dialErr) {
			return nil, err, false
		}
		                                                                                                  
		if attempt == 0 && dialErr.at.Before(attemptStart) && req.Context().Err() == nil && canResetBody(req) {
			continue
		}
		return nil, err, true
	}
	return nil, context.Canceled, false
}

func (f *fallbackRoundTripper) CloseIdleConnections() {
	if closer, ok := f.h3.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
	if closer, ok := f.tcp.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

func canResetBody(req *http.Request) bool {
	return req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
}

func cloneForRetry(req *http.Request) (*http.Request, bool, error) {
	if !canResetBody(req) {
		return nil, false, nil
	}
	cloned := req.Clone(req.Context())
	if req.Body != nil && req.Body != http.NoBody {
		body, err := req.GetBody()
		if err != nil {
			return nil, false, err
		}
		cloned.Body = body
	}
	return cloned, true, nil
}

func fallbackPeerKey(u *url.URL) string {
	if u == nil || strings.TrimSpace(u.Host) == "" {
		return ""
	}
	host := strings.TrimSpace(u.Host)
	h, port, err := net.SplitHostPort(host)
	if err != nil {
		h = strings.Trim(host, "[]")
		port = "443"
	}
	h = strings.ToLower(strings.TrimSpace(h))
	if ip := net.ParseIP(h); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			h = ip4.String()
		} else {
			h = ip.String()
		}
	}
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(h, port)
}

func createHttp3Client(cfg *config.Config, selfAddress, localEndpoint string) *http.Client {
	return createHttp3ClientWithOptions(cfg, selfAddress, localEndpoint, http3ClientOptions{})
}

func createHttp3ClientWithOptions(cfg *config.Config, selfAddress, localEndpoint string, opts http3ClientOptions) *http.Client {
	if cfg == nil {
		cfg = config.DefaultConfig()
	}
	quicDialTimeout := opts.quicDialTimeout
	if quicDialTimeout <= 0 {
		quicDialTimeout = defaultQUICDialTimeout
	}
	fallbackTTL := opts.fallbackTTL
	if fallbackTTL <= 0 {
		fallbackTTL = defaultTCPFallbackTTL
	}
	fallbackMax := opts.fallbackMax
	if fallbackMax <= 0 {
		fallbackMax = defaultTCPFallbackMaxPeers
	}
	now := opts.now
	if now == nil {
		now = time.Now
	}

	localIP := localIPv4(localEndpoint)
	h3RT := opts.h3Transport
	if h3RT == nil {
		h3RT = newP2PHTTP3Transport(localIP, quicDialTimeout, now)
	}
	tcpRT := opts.tcpTransport
	if tcpRT == nil {
		tcpRT = newP2PTCPTransport(localIP)
	}

	rt := &fallbackRoundTripper{
		h3:    h3RT,
		tcp:   tcpRT,
		table: newPeerFallbackTable(fallbackMax, fallbackTTL, now),
		now:   now,
	}
	return &http.Client{
		Transport: &headerRoundTripper{rt: rt, address: selfAddress},
		Timeout:   cfg.Network.ConnectionTimeout,
		                                                                          
		                                                                         
		                                                     
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func newP2PHTTP3Transport(localIP net.IP, dialTimeout time.Duration, now func() time.Time) *http3.Transport {
	tlsCfg := &tls.Config{
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS13,
		MaxVersion:         tls.VersionTLS13,
		ClientSessionCache: tls.NewLRUClientSessionCache(128),
		NextProtos:         []string{"h3", "h3-29", "h3-28", "h3-27"},
	}
	quicCfg := &quic.Config{
		KeepAlivePeriod: 10 * time.Second,
		MaxIdleTimeout:  5 * time.Minute,
		Allow0RTT:       false,
	}
	var transportMu sync.Mutex
	var qt, publicQT *quic.Transport
	var localUDPAddr *net.UDPAddr
	if localIP != nil {
		localUDPAddr = &net.UDPAddr{IP: localIP, Port: 0}
	}
	getTransport := func(remoteIP net.IP) (*quic.Transport, error) {
		usePublic := localIP != nil && localIP.IsLoopback() && remoteIP != nil && !remoteIP.IsLoopback()
		transportMu.Lock()
		defer transportMu.Unlock()
		if usePublic {
			if publicQT != nil {
				return publicQT, nil
			}
			udpConn, err := net.ListenUDP("udp4", nil)
			if err != nil {
				return nil, err
			}
			publicQT = &quic.Transport{Conn: udpConn}
			return publicQT, nil
		}
		if qt != nil {
			return qt, nil
		}
		udpConn, err := net.ListenUDP("udp4", localUDPAddr)
		if err != nil {
			return nil, err
		}
		qt = &quic.Transport{Conn: udpConn}
		return qt, nil
	}

	return &http3.Transport{
		DisableCompression: true,
		TLSClientConfig:    tlsCfg,
		QUICConfig:         quicCfg,
		Dial: func(ctx context.Context, addr string, tlsCfg *tls.Config, cfg *quic.Config) (*quic.Conn, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			dialCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dialTimeout)
			defer cancel()
			remoteIP, port, err := resolveIPv4Addr(dialCtx, addr)
			if err != nil {
				return nil, err
			}
			qt, err := getTransport(remoteIP)
			if err != nil {
				return nil, err
			}
			                                                                                                    
			conn, err := qt.Dial(dialCtx, &net.UDPAddr{IP: remoteIP, Port: port}, tlsCfg, cfg)
			if err != nil {
				return nil, &quicDialError{err: err, at: now()}
			}
			return conn, nil
		},
	}
}

func newP2PTCPTransport(localIP net.IP) *http.Transport {
	tlsCfg := &tls.Config{
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS13,
		MaxVersion:         tls.VersionTLS13,
		ClientSessionCache: tls.NewLRUClientSessionCache(128),
		NextProtos:         []string{"http/1.1"},
	}
	return &http.Transport{
		Proxy:                 nil,
		DisableCompression:    true,
		ForceAttemptHTTP2:     false,
		TLSNextProto:          make(map[string]func(string, *tls.Conn) http.RoundTripper),
		TLSClientConfig:       tlsCfg,
		MaxConnsPerHost:       tcpMaxConnsPerHost,
		MaxIdleConnsPerHost:   tcpMaxIdleConnsPerHost,
		MaxIdleConns:          tcpMaxIdleConns,
		IdleConnTimeout:       tcpIdleConnTimeout,
		TLSHandshakeTimeout:   tcpTLSHandshakeTimeout,
		ExpectContinueTimeout: 0,
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			remoteIP, port, err := resolveIPv4Addr(ctx, addr)
			if err != nil {
				return nil, err
			}
			var localAddr net.Addr
			usePublic := localIP != nil && localIP.IsLoopback() && !remoteIP.IsLoopback()
			if localIP != nil && !usePublic {
				localAddr = &net.TCPAddr{IP: localIP, Port: 0}
			}
			dialer := &net.Dialer{LocalAddr: localAddr, KeepAlive: 15 * time.Second}
			return dialer.DialContext(ctx, "tcp4", net.JoinHostPort(remoteIP.String(), strconv.Itoa(port)))
		},
	}
}

func resolveIPv4Addr(ctx context.Context, addr string) (net.IP, int, error) {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return nil, 0, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return nil, 0, fmt.Errorf("invalid port in %q", addr)
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if ip := net.ParseIP(host); ip != nil {
		ip4 := ip.To4()
		if ip4 == nil {
			return nil, 0, fmt.Errorf("ipv6 address rejected for ipv4 p2p transport: %s", host)
		}
		return ip4, port, nil
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	if err != nil {
		return nil, 0, err
	}
	for _, ip := range ips {
		if ip4 := ip.To4(); ip4 != nil {
			return ip4, port, nil
		}
	}
	return nil, 0, fmt.Errorf("no ipv4 address resolved for %q", host)
}

func localIPv4(endpoint string) net.IP {
	host := strings.TrimSpace(endpoint)
	if host == "" {
		return nil
	}
	if splitHost, _, err := net.SplitHostPort(host); err == nil {
		host = splitHost
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host).To4()
	if ip == nil || ip.Equal(net.IPv4zero) {
		return nil
	}
	return ip
}

func localIPv4UDPAddr(endpoint string) *net.UDPAddr {
	ip := localIPv4(endpoint)
	if ip == nil {
		return nil
	}
	return &net.UDPAddr{IP: ip, Port: 0}
}
