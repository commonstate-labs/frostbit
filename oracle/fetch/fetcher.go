                                                                                                   
                                                                                   
package fetch

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"time"

	"dex/oracle/consensus"
	"dex/pb"
	"dex/protocol"
)

const (
	                                                                                  
	MaxResponseBodyBytes int64 = 65536
	                                                             
	DefaultRequestTimeout = 3 * time.Second
	                                                                       
	MaxRedirects = 2
)

var (
	prefixCGNAT     = netip.MustParsePrefix("100.64.0.0/10")
	prefixThisNet   = netip.MustParsePrefix("0.0.0.0/8")
	prefixBench     = netip.MustParsePrefix("198.18.0.0/15")
	prefixTestNet1  = netip.MustParsePrefix("192.0.2.0/24")
	prefixTestNet2  = netip.MustParsePrefix("198.51.100.0/24")
	prefixTestNet3  = netip.MustParsePrefix("203.0.113.0/24")
	prefixBroadcast = netip.MustParsePrefix("255.255.255.255/32")
	prefixIPv6Doc   = netip.MustParsePrefix("2001:db8::/32")
)

                                                                                                                                                        
func IsPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsValid() ||
		addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return false
	}
	for _, pfx := range []netip.Prefix{
		prefixCGNAT, prefixThisNet, prefixBench,
		prefixTestNet1, prefixTestNet2, prefixTestNet3,
		prefixBroadcast, prefixIPv6Doc,
	} {
		if pfx.Contains(addr) {
			return false
		}
	}
	return true
}

                                                                                        
type IPResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

                                                                                     
                                                                                                                     
func NewSafeDialContext(resolver IPResolver, timeout time.Duration, allowLoopbackForTest bool) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	if timeout <= 0 {
		timeout = DefaultRequestTimeout
	}
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("invalid dial address %q: %w", addr, err)
		}
		if allowLoopbackForTest {
			return dialer.DialContext(ctx, network, addr)
		}
		if net.ParseIP(host) != nil {
			return nil, fmt.Errorf("ssrf blocked: raw IP dial %q is forbidden", host)
		}
		if !consensus.IsValidPublicHostname(strings.ToLower(host)) {
			return nil, fmt.Errorf("ssrf blocked: non-public hostname %q", host)
		}
		ips, err := resolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, fmt.Errorf("dns lookup %q failed: %w", host, err)
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("dns lookup %q returned no addresses", host)
		}
		for _, ipAddr := range ips {
			if !IsPublicIP(ipAddr.IP) {
				return nil, fmt.Errorf("ssrf blocked: %q resolved to non-public IP %s", host, ipAddr.IP.String())
			}
		}
		                                                                                    
		var lastErr error
		for _, ipAddr := range ips {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}
}

                                        
type Config struct {
	PreferredRegion            string
	Timeout                    time.Duration
	TLSConfig                  *tls.Config
	Resolver                   IPResolver
	AllowInsecureTestEndpoints bool                                                              
	BatchCacheTTL              time.Duration                                         
	JitterMax                  time.Duration                                                    
	DisableBatch               bool                                                  
	NowFunc                    func() time.Time
}

                                       
type FetchResult struct {
	RawBody     []byte
	EndpointURL string
}

                                                                                                                             
type Fetcher struct {
	cfg       Config
	transport *http.Transport
	cooldown  *hostCooldown
	batch     *batchCoordinator
}

                                                   
func NewFetcher(cfg Config) *Fetcher {
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultRequestTimeout
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.TLSConfig != nil {
		tlsCfg = cfg.TLSConfig.Clone()
	}
	tr := &http.Transport{
		DialContext:           NewSafeDialContext(cfg.Resolver, cfg.Timeout, cfg.AllowInsecureTestEndpoints),
		TLSClientConfig:       tlsCfg,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   cfg.Timeout,
		ResponseHeaderTimeout: cfg.Timeout,
	}
	var batch *batchCoordinator
	if !cfg.DisableBatch {
		batch = newBatchCoordinator(cfg.BatchCacheTTL, cfg.JitterMax, cfg.NowFunc)
	}
	return &Fetcher{
		cfg:       cfg,
		transport: tr,
		cooldown:  newHostCooldown(cfg.NowFunc),
		batch:     batch,
	}
}

                                                
func (f *Fetcher) CloseIdleConnections() { f.transport.CloseIdleConnections() }

func (f *Fetcher) clientForAllowedHosts(allowed map[string]struct{}) *http.Client {
	return &http.Client{
		Transport: f.transport,
		Timeout:   f.cfg.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= MaxRedirects {
				return fmt.Errorf("too many redirects")
			}
			if !f.cfg.AllowInsecureTestEndpoints {
				if req.URL.Scheme != "https" {
					return fmt.Errorf("redirect to non-https scheme %q blocked", req.URL.Scheme)
				}
				host := strings.ToLower(req.URL.Hostname())
				if !consensus.IsValidPublicHostname(host) {
					return fmt.Errorf("redirect to non-public host %q blocked", host)
				}
				if allowed != nil {
					if _, ok := allowed[host]; !ok {
						return fmt.Errorf("cross-whitelist redirect to %q blocked", host)
					}
				}
			} else if allowed != nil {
				host := strings.ToLower(req.URL.Hostname())
				if _, ok := allowed[host]; !ok {
					return fmt.Errorf("cross-whitelist redirect to %q blocked", host)
				}
			}
			return nil
		},
	}
}

func readBoundedBody(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response body exceeds %d bytes limit", limit)
	}
	return data, nil
}

func (f *Fetcher) fetchURL(ctx context.Context, rawURL string, allowed map[string]struct{}) ([]byte, error) {
	return f.doRequest(ctx, http.MethodGet, rawURL, nil, "", allowed, MaxResponseBodyBytes)
}

func (f *Fetcher) doRequest(ctx context.Context, method, rawURL string, body []byte, contentType string, allowed map[string]struct{}, maxBody int64) ([]byte, error) {
	var host string
	if !f.cfg.AllowInsecureTestEndpoints {
		h, err := consensus.ExtractHTTPSHost(rawURL)
		if err != nil {
			return nil, err
		}
		host = h
		if allowed != nil {
			if _, ok := allowed[host]; !ok {
				return nil, fmt.Errorf("host %q not in allowed_hosts", host)
			}
		}
	} else {
		u, err := url.Parse(rawURL)
		if err != nil {
			return nil, err
		}
		host = strings.ToLower(u.Hostname())
		if allowed != nil {
			if _, ok := allowed[host]; !ok {
				return nil, fmt.Errorf("host %q not in allowed_hosts", u.Hostname())
			}
		}
	}
	if rem, blocked := f.cooldown.check(host); blocked {
		return nil, fmt.Errorf("host %q cooling down for %s", host, rem.Round(time.Second))
	}
	var reqBody io.Reader
	if len(body) > 0 {
		reqBody = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, reqBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "FrostBit-Oracle/1.1")
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := f.clientForAllowedHosts(allowed).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden {
		cd := f.cooldown.recordRateLimit(host, resp.Header.Get("Retry-After"))
		return nil, fmt.Errorf("http status %d (host %q cooldown %s)", resp.StatusCode, host, cd.Round(time.Second))
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http status %d", resp.StatusCode)
	}
	f.cooldown.recordSuccess(host)
	return readBoundedBody(resp.Body, maxBody)
}

                                                                                                                                                
func (f *Fetcher) FetchSource(ctx context.Context, src *pb.OracleSource) (*FetchResult, error) {
	if src == nil || !src.Enabled {
		return nil, fmt.Errorf("source nil or disabled")
	}
	if !f.cfg.AllowInsecureTestEndpoints {
		if err := consensus.ValidateOracleSource(src); err != nil {
			return nil, err
		}
		if bt, ok := classifyBatchTarget(src); ok {
			if res, handled, err := f.fetchBatchItem(ctx, bt); handled {
				return res, err
			}
		}
	}
	singleSourceCap := f.cfg.Timeout * 2
	if singleSourceCap <= 0 {
		singleSourceCap = DefaultRequestTimeout * 2
	}
	srcCtx, srcCancel := context.WithTimeout(ctx, singleSourceCap)
	defer srcCancel()

	allowed := make(map[string]struct{}, len(src.AllowedHosts))
	for _, h := range src.AllowedHosts {
		allowed[strings.ToLower(h)] = struct{}{}
	}

	eps := make([]*pb.OracleSourceEndpoint, len(src.Endpoints))
	copy(eps, src.Endpoints)
	if pref := strings.ToLower(strings.TrimSpace(f.cfg.PreferredRegion)); pref != "" {
		sort.SliceStable(eps, func(i, j int) bool {
			return strings.EqualFold(eps[i].RegionTag, pref) && !strings.EqualFold(eps[j].RegionTag, pref)
		})
	}

	var lastErr error
	for _, ep := range eps {
		if srcCtx.Err() != nil {
			lastErr = srcCtx.Err()
			break
		}
		body, err := f.fetchURL(srcCtx, ep.UrlTemplate, allowed)
		if err == nil {
			return &FetchResult{RawBody: body, EndpointURL: ep.UrlTemplate}, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no endpoints configured for source %q", src.SourceId)
	}
	return nil, lastErr
}

                                                                           
type SourceQuote struct {
	Source      *pb.OracleSource
	SourceIndex uint32
	PriceWad    *big.Int
	SourceTsSec int64
}

                                                            
                        
                                                                                              
                                                                                 
                                                                                                 
func AggregateLocalQuotes(feed *pb.OracleFeed, quotes []SourceQuote, nowSec int64) (*pb.OracleFeedQuote, error) {
	if feed == nil {
		return nil, fmt.Errorf("nil feed")
	}
	sorted := make([]SourceQuote, len(quotes))
	copy(sorted, quotes)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].SourceIndex < sorted[j].SourceIndex })

	                                                                                         
	directByCanon := make(map[string]SourceQuote)
	aggByCanon := make(map[string]SourceQuote)
	for _, q := range sorted {
		if q.Source == nil || q.Source.CanonicalUpstreamId == "" || q.PriceWad == nil || q.PriceWad.Sign() <= 0 {
			continue
		}
		if q.SourceTsSec > 0 && feed.MaxSourceAgeSec > 0 {
			if q.SourceTsSec > nowSec+60 || (nowSec > q.SourceTsSec && uint64(nowSec-q.SourceTsSec) > feed.MaxSourceAgeSec) {
				continue
			}
		}
		cid := q.Source.CanonicalUpstreamId
		if !q.Source.IsAggregator {
			if _, ok := directByCanon[cid]; !ok {
				directByCanon[cid] = q
			}
		} else {
			if _, ok := aggByCanon[cid]; !ok {
				aggByCanon[cid] = q
			}
		}
	}

	covered := make(map[string]struct{}, len(directByCanon))
	selected := make([]SourceQuote, 0, len(directByCanon)+len(aggByCanon))
	for cid, q := range directByCanon {
		covered[cid] = struct{}{}
		selected = append(selected, q)
	}

	aggKeys := make([]string, 0, len(aggByCanon))
	for k := range aggByCanon {
		aggKeys = append(aggKeys, k)
	}
	sort.Strings(aggKeys)
	for _, k := range aggKeys {
		if _, exists := covered[k]; exists {
			continue
		}
		q := aggByCanon[k]
		overlaps := false
		for _, u := range q.Source.UnderlyingUpstreams {
			if _, exists := covered[u]; exists {
				overlaps = true
				break
			}
		}
		if overlaps {
			continue
		}
		selected = append(selected, q)
		covered[k] = struct{}{}
		for _, u := range q.Source.UnderlyingUpstreams {
			covered[u] = struct{}{}
		}
	}

	minReq := int(feed.MinSources)
	if minReq < protocol.OracleMinSources {
		minReq = protocol.OracleMinSources
	}
	if len(selected) < minReq {
		return nil, fmt.Errorf("feed %q has only %d independent valid sources, want >= %d", feed.FeedId, len(selected), minReq)
	}

	sort.Slice(selected, func(i, j int) bool {
		if c := selected[i].PriceWad.Cmp(selected[j].PriceWad); c != 0 {
			return c < 0
		}
		return selected[i].SourceIndex < selected[j].SourceIndex
	})

	calcMed := func(list []SourceQuote) *big.Int {
		n := len(list)
		if n%2 == 1 {
			return new(big.Int).Set(list[n/2].PriceWad)
		}
		sum := new(big.Int).Add(list[n/2-1].PriceWad, list[n/2].PriceWad)
		return consensus.MulDivHalfUp(sum, big.NewInt(1), big.NewInt(2))
	}

	var med, lhs *big.Int
	for {
		if len(selected) < minReq {
			return nil, fmt.Errorf("feed %q source spread exceeds max_source_spread_bps (%d)", feed.FeedId, feed.MaxSourceSpreadBps)
		}
		med = calcMed(selected)
		diff := new(big.Int).Sub(selected[len(selected)-1].PriceWad, selected[0].PriceWad)
		                                                                                               
		lhs = new(big.Int).Mul(diff, big.NewInt(int64(consensus.BpsDenom)))
		rhs := new(big.Int).Mul(med, big.NewInt(int64(feed.MaxSourceSpreadBps)))
		if feed.MaxSourceSpreadBps == 0 || lhs.Cmp(rhs) <= 0 {
			break
		}
		if len(selected) <= minReq {
			return nil, fmt.Errorf("feed %q source spread exceeds max_source_spread_bps (%d)", feed.FeedId, feed.MaxSourceSpreadBps)
		}
		                                                                                                                       
		loDist := new(big.Int).Sub(med, selected[0].PriceWad)
		hiDist := new(big.Int).Sub(selected[len(selected)-1].PriceWad, med)
		cmp := hiDist.Cmp(loDist)
		if cmp > 0 || (cmp == 0 && selected[len(selected)-1].SourceIndex > selected[0].SourceIndex) {
			selected = selected[:len(selected)-1]
		} else {
			selected = selected[1:]
		}
	}
	n := len(selected)
	spreadBps := uint32(new(big.Int).Quo(lhs, med).Uint64())

	var mask uint64
	var minTs, maxTs int64
	for _, q := range selected {
		if q.SourceIndex < 64 {
			mask |= 1 << q.SourceIndex
		}
		ts := q.SourceTsSec
		if ts <= 0 {
			ts = nowSec
		}
		if minTs == 0 || ts < minTs {
			minTs = ts
		}
		if ts > maxTs {
			maxTs = ts
		}
	}
	return &pb.OracleFeedQuote{
		FeedId:          feed.FeedId,
		FeedVersion:     feed.Version,
		PriceWad:        med.String(),
		SourceCount:     uint32(n),
		SourceMask:      mask,
		SourceSpreadBps: spreadBps,
		MinSourceTs:     minTs,
		MaxSourceTs:     maxTs,
	}, nil
}
