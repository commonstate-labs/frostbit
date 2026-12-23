package fetch

import (
	"context"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"dex/pb"
	"dex/protocol"
)

type stubResolver struct {
	ips []net.IPAddr
	err error
}

func (r stubResolver) LookupIPAddr(_ context.Context, _ string) ([]net.IPAddr, error) {
	return r.ips, r.err
}

func TestAntiSSRFIPChecksAndDialer(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "127.255.255.254", "10.0.0.1", "172.16.0.1", "192.168.1.1",
		"169.254.169.254", "0.0.0.0", "100.64.0.1", "224.0.0.1", "255.255.255.255",
		"::1", "::", "fe80::1", "fc00::1", "fd12:3456::1", "ff02::1",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254",
	}
	for _, s := range blocked {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("failed to parse test ip %s", s)
		}
		if IsPublicIP(ip) {
			t.Fatalf("non-public IP %s must be blocked", s)
		}
	}
	allowed := []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"}
	for _, s := range allowed {
		if !IsPublicIP(net.ParseIP(s)) {
			t.Fatalf("public IP %s must be allowed", s)
		}
	}

	                                                                       
	dialBadSingle := NewSafeDialContext(stubResolver{ips: []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}}, time.Second, false)
	if _, err := dialBadSingle(context.Background(), "tcp", "api.binance.com:443"); err == nil || !strings.Contains(err.Error(), "ssrf blocked") {
		t.Fatalf("expected ssrf block for loopback DNS, got %v", err)
	}
	dialBadMixed := NewSafeDialContext(stubResolver{ips: []net.IPAddr{
		{IP: net.ParseIP("8.8.8.8")},
		{IP: net.ParseIP("169.254.169.254")},
	}}, time.Second, false)
	if _, err := dialBadMixed(context.Background(), "tcp", "api.binance.com:443"); err == nil || !strings.Contains(err.Error(), "ssrf blocked") {
		t.Fatalf("expected ssrf block for mixed public+link-local DNS, got %v", err)
	}
	                            
	if _, err := dialBadSingle(context.Background(), "tcp", "8.8.8.8:443"); err == nil || !strings.Contains(err.Error(), "raw IP") {
		t.Fatalf("expected raw IP dial block, got %v", err)
	}
}

func TestFetcherRedirectBodyLimitAndFailover(t *testing.T) {
	ctx := context.Background()

	                                                                           
	evilSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"price":"1"}`))
	}))
	defer evilSrv.Close()

	var okHits int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect-evil":
			http.Redirect(w, r, "https://evil.example.com/p", http.StatusFound)
		case "/oversize":
			_, _ = w.Write(make([]byte, MaxResponseBodyBytes+10))
		case "/fail":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/ok":
			okHits++
			_, _ = w.Write([]byte(`{"price":"95000.5"}`))
		}
	}))
	defer srv.Close()

	srvURL, _ := url.Parse(srv.URL)
	host := srvURL.Hostname()

	f := NewFetcher(Config{
		PreferredRegion:            "eu",
		Timeout:                    2 * time.Second,
		TLSConfig:                  srv.Client().Transport.(*http.Transport).TLSClientConfig,
		AllowInsecureTestEndpoints: true,
	})
	defer f.CloseIdleConnections()

	                              
	srcRedir := &pb.OracleSource{
		SourceId: "s_redir", CanonicalUpstreamId: "ex1", ModuleId: "m1",
		AllowedHosts: []string{host},
		Endpoints:    []*pb.OracleSourceEndpoint{{RegionTag: "global", UrlTemplate: srv.URL + "/redirect-evil"}},
		ParseSpec:    []byte("price=price"), Enabled: true,
	}
	if _, err := f.FetchSource(ctx, srcRedir); err == nil {
		t.Fatal("cross-whitelist 3xx redirect must be rejected")
	}

	                                
	srcBig := &pb.OracleSource{
		SourceId: "s_big", CanonicalUpstreamId: "ex1", ModuleId: "m1",
		AllowedHosts: []string{host},
		Endpoints:    []*pb.OracleSourceEndpoint{{RegionTag: "global", UrlTemplate: srv.URL + "/oversize"}},
		ParseSpec:    []byte("price=price"), Enabled: true,
	}
	if _, err := f.FetchSource(ctx, srcBig); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversized body must be rejected, got %v", err)
	}

	                                                         
	srcFailover := &pb.OracleSource{
		SourceId: "s_fo", CanonicalUpstreamId: "ex1", ModuleId: "m1",
		AllowedHosts: []string{host},
		Endpoints: []*pb.OracleSourceEndpoint{
			{RegionTag: "eu", UrlTemplate: srv.URL + "/fail"},
			{RegionTag: "global", UrlTemplate: srv.URL + "/ok"},
		},
		ParseSpec: []byte("price=price"), Enabled: true,
	}
	res, err := f.FetchSource(ctx, srcFailover)
	if err != nil || string(res.RawBody) != `{"price":"95000.5"}` || okHits != 1 {
		t.Fatalf("failover failed: res=%+v err=%v", res, err)
	}
}

func TestAggregateLocalQuotesDedupAndNoAggregatorDoubleCount(t *testing.T) {
	wad := func(n int64) *big.Int { return new(big.Int).Mul(big.NewInt(n), protocol.OracleWAD) }
	feed := &pb.OracleFeed{
		FeedId: "CRYPTO_BTC_USDT", Version: 1,
		MinSources: 3, MaxSourceSpreadBps: 300, MaxSourceAgeSec: 60,
	}
	sBn1 := &pb.OracleSource{SourceId: "bn1", CanonicalUpstreamId: "binance"}
	sBn2 := &pb.OracleSource{SourceId: "bn2", CanonicalUpstreamId: "binance"}                
	sOkx := &pb.OracleSource{SourceId: "okx", CanonicalUpstreamId: "okx"}
	sBybit := &pb.OracleSource{SourceId: "bybit", CanonicalUpstreamId: "bybit"}
	sAggOverlap := &pb.OracleSource{
		SourceId: "cg", CanonicalUpstreamId: "coingecko", IsAggregator: true,
		UnderlyingUpstreams: []string{"binance", "kraken"},
	}

	                                                                                                  
	_, err := AggregateLocalQuotes(feed, []SourceQuote{
		{Source: sBn1, SourceIndex: 0, PriceWad: wad(100000), SourceTsSec: 1000},
		{Source: sBn2, SourceIndex: 1, PriceWad: wad(100001), SourceTsSec: 1000},
		{Source: sOkx, SourceIndex: 2, PriceWad: wad(100010), SourceTsSec: 1000},
		{Source: sAggOverlap, SourceIndex: 3, PriceWad: wad(100020), SourceTsSec: 1000},
	}, 1010)
	if err == nil {
		t.Fatal("duplicate canonical upstream + overlapping aggregator must not reach 3 sources")
	}

	                                                                       
	q, err := AggregateLocalQuotes(feed, []SourceQuote{
		{Source: sBn1, SourceIndex: 0, PriceWad: wad(100000), SourceTsSec: 1000},
		{Source: sBn2, SourceIndex: 1, PriceWad: wad(999999), SourceTsSec: 1000},                         
		{Source: sOkx, SourceIndex: 2, PriceWad: wad(100010), SourceTsSec: 1005},
		{Source: sBybit, SourceIndex: 4, PriceWad: wad(100020), SourceTsSec: 1008},
		{Source: sAggOverlap, SourceIndex: 3, PriceWad: wad(105000), SourceTsSec: 1009},                            
	}, 1010)
	if err != nil {
		t.Fatalf("expected valid 3-source local quote, got err=%v", err)
	}
	if q.PriceWad != wad(100010).String() || q.SourceCount != 3 || q.SourceMask != (1<<0|1<<2|1<<4) {
		t.Fatalf("unexpected local quote: %+v", q)
	}

	                                    
	_, err = AggregateLocalQuotes(feed, []SourceQuote{
		{Source: sBn1, SourceIndex: 0, PriceWad: wad(100000), SourceTsSec: 1000},
		{Source: sOkx, SourceIndex: 1, PriceWad: wad(100010), SourceTsSec: 1000},
		{Source: sBybit, SourceIndex: 2, PriceWad: wad(104000), SourceTsSec: 1000},
	}, 1010)
	if err == nil {
		t.Fatal("excessive source spread must be rejected")
	}
}

func TestFetcherSingleSourceTotalTimeoutCap(t *testing.T) {
	slow := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(500 * time.Millisecond):
			_, _ = w.Write([]byte(`{"price":"1"}`))
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	u, _ := url.Parse(slow.URL)
	f := NewFetcher(Config{
		Timeout:                    60 * time.Millisecond,
		TLSConfig:                  slow.Client().Transport.(*http.Transport).TLSClientConfig,
		AllowInsecureTestEndpoints: true,
	})
	defer f.CloseIdleConnections()
	src := &pb.OracleSource{
		SourceId: "s_slow", CanonicalUpstreamId: "slow", ModuleId: "m1",
		AllowedHosts: []string{u.Hostname()},
		Endpoints: []*pb.OracleSourceEndpoint{
			{RegionTag: "a", UrlTemplate: slow.URL + "/1"},
			{RegionTag: "b", UrlTemplate: slow.URL + "/2"},
			{RegionTag: "c", UrlTemplate: slow.URL + "/3"},
			{RegionTag: "d", UrlTemplate: slow.URL + "/4"},
		},
		ParseSpec: []byte("price=price"), Enabled: true,
	}
	start := time.Now()
	if _, err := f.FetchSource(context.Background(), src); err == nil {
		t.Fatal("expected timeout error")
	}
	if elapsed := time.Since(start); elapsed >= 220*time.Millisecond {
		t.Fatalf("single source retry exceeded cap: elapsed=%v", elapsed)
	}
}

func TestAggregateLocalQuotesMinTwoAndOutlierTrim(t *testing.T) {
	wad := func(v int64) *big.Int { return new(big.Int).Mul(big.NewInt(v), protocol.OracleWAD) }
	s1 := &pb.OracleSource{SourceId: "s1", CanonicalUpstreamId: "cnbc"}
	s2 := &pb.OracleSource{SourceId: "s2", CanonicalUpstreamId: "webull"}
	s3 := &pb.OracleSource{SourceId: "s3", CanonicalUpstreamId: "robinhood"}
	eqFeed := &pb.OracleFeed{FeedId: "USEQ_AAPL_USD", MinSources: 2, MaxSourceSpreadBps: 300, MaxSourceAgeSec: 60}

	                                      
	q, err := AggregateLocalQuotes(eqFeed, []SourceQuote{
		{Source: s1, SourceIndex: 0, PriceWad: wad(100), SourceTsSec: 1000},
		{Source: s2, SourceIndex: 1, PriceWad: wad(102), SourceTsSec: 1002},
	}, 1010)
	if err != nil || q.PriceWad != wad(101).String() || q.SourceCount != 2 {
		t.Fatalf("expected valid 2-source mean=101, got q=%+v err=%v", q, err)
	}
	                                                                                    
	q2, err := AggregateLocalQuotes(eqFeed, []SourceQuote{
		{Source: s1, SourceIndex: 0, PriceWad: wad(100), SourceTsSec: 1000},
		{Source: s2, SourceIndex: 1, PriceWad: wad(101), SourceTsSec: 1002},
		{Source: s3, SourceIndex: 2, PriceWad: wad(110), SourceTsSec: 1003},
	}, 1010)
	if err != nil || q2.SourceCount != 2 || q2.SourceMask != (1<<0|1<<1) {
		t.Fatalf("expected outlier trim to keep s1+s2, got q=%+v err=%v", q2, err)
	}
	                                                  
	if _, err := AggregateLocalQuotes(eqFeed, []SourceQuote{
		{Source: s1, SourceIndex: 0, PriceWad: wad(100), SourceTsSec: 1000},
		{Source: s2, SourceIndex: 1, PriceWad: wad(105), SourceTsSec: 1002},
		{Source: s3, SourceIndex: 2, PriceWad: wad(110), SourceTsSec: 1003},
	}, 1010); err == nil {
		t.Fatal("expected rejection when all pairs exceed spread")
	}
}

func TestSplitBatchResponsesAndCooldown(t *testing.T) {
	cases := []struct {
		family string
		raw    string
		key    string
		want   string
	}{
		{"binance", `[{"symbol":"BTCUSDT","price":"46000"}]`, "BTCUSDT", `{"symbol":"BTCUSDT","price":"46000"}`},
		{"okx", `{"code":"0","data":[{"instId":"BTC-USDT","last":"46000","ts":"1"}]}`, "BTC-USDT", `{"code":"0","data":[{"instId":"BTC-USDT","last":"46000","ts":"1"}]}`},
		{"kucoin", `{"code":"200000","data":{"time":123,"ticker":[{"symbol":"BTC-USDT","last":"46000"}]}}`, "BTC-USDT", `{"code":"200000","data":{"price":"46000","time":123}}`},
		{"gate", `[{"currency_pair":"BTC_USDT","last":"46000"}]`, "BTC_USDT", `[{"currency_pair":"BTC_USDT","last":"46000"}]`},
		{"bitget", `{"code":"00000","requestTime":123,"data":[{"symbol":"BTCUSDT","lastPr":"46000"}]}`, "BTCUSDT", `{"code":"00000","requestTime":123,"data":[{"symbol":"BTCUSDT","lastPr":"46000"}]}`},
		{"mexc", `[{"symbol":"BTCUSDT","price":"46000"}]`, "BTCUSDT", `{"symbol":"BTCUSDT","price":"46000"}`},
		{"htx", `{"ts":123,"data":[{"symbol":"btcusdt","close":46000.5}]}`, "btcusdt", `{"ts":123,"tick":{"close":46000.5}}`},
		{"cnbc", `{"FormattedQuoteResult":{"FormattedQuote":[{"symbol":"ANT","last":"155.07"}]}}`, "ANT", `{"FormattedQuoteResult":{"FormattedQuote":[{"symbol":"ANT","last":"155.07"}]}}`},
		{"webull", `[{"tickerId":951025944,"close":"155.07"}]`, "951025944", `[{"tickerId":951025944,"close":"155.07"}]`},
		{"robinhood", `{"results":[{"symbol":"ANT","last_trade_price":"155.18"},null]}`, "ANT", `{"results":[{"symbol":"ANT","last_trade_price":"155.18"}]}`},
		{"yahoo", `{"ANT":{"symbol":"ANT","timestamp":[100,160,220],"close":[154.9,155.07,null]}}`, "ANT", `{"chart":{"result":[{"meta":{"regularMarketPrice":155.07,"regularMarketTime":160}}]}}`},
	}
	for _, tc := range cases {
		items, err := splitBatchResponse(tc.family, []byte(tc.raw))
		if err != nil {
			t.Fatalf("%s split failed: %v", tc.family, err)
		}
		if got := string(items[tc.key]); got != tc.want {
			t.Fatalf("%s[%s]=%s want=%s", tc.family, tc.key, got, tc.want)
		}
	}

	now := time.Unix(1700000000, 0)
	hits := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"price":"1"}`))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	f := NewFetcher(Config{
		Timeout:                    time.Second,
		TLSConfig:                  srv.Client().Transport.(*http.Transport).TLSClientConfig,
		AllowInsecureTestEndpoints: true,
		NowFunc:                    func() time.Time { return now },
	})
	defer f.CloseIdleConnections()
	src := &pb.OracleSource{
		SourceId: "s_rl", CanonicalUpstreamId: "rl", ModuleId: "m1",
		AllowedHosts: []string{u.Hostname()},
		Endpoints:    []*pb.OracleSourceEndpoint{{RegionTag: "global", UrlTemplate: srv.URL + "/q"}},
		ParseSpec:    []byte("price=price"), Enabled: true,
	}
	if _, err := f.FetchSource(context.Background(), src); err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("expected 429 error, got %v", err)
	}
	if _, err := f.FetchSource(context.Background(), src); err == nil || !strings.Contains(err.Error(), "cooling down") || hits != 1 {
		t.Fatalf("expected cooldown skip without hitting server, hits=%d err=%v", hits, err)
	}
	now = now.Add(46 * time.Second)
	if _, err := f.FetchSource(context.Background(), src); err != nil || hits != 2 {
		t.Fatalf("expected recovery after Retry-After, hits=%d err=%v", hits, err)
	}
}
