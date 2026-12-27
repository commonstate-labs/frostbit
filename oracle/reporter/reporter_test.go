package reporter

import (
	"context"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"dex/oracle/consensus"
	"dex/oracle/fetch"
	"dex/oracle/wasm"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/utils"
)

func startMockQuoteServer(t *testing.T, body string) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	u, _ := url.Parse(srv.URL)
	return srv, u.Hostname()
}

func TestReporterEndToEndSecp256k1AndPQ1Miners(t *testing.T) {
	ctx := context.Background()
	sb := wasm.NewSandbox(ctx)
	defer func() { _ = sb.Close(ctx) }()

	                                                           
	s1, h1 := startMockQuoteServer(t, `{"symbol":"BTCUSDT","price":"95000.00"}`)
	defer s1.Close()
	s2, h2 := startMockQuoteServer(t, `{"code":"0","data":[{"last":"95010.00","ts":"1700000000000"}]}`)
	defer s2.Close()
	s3, h3 := startMockQuoteServer(t, `{"result":{"list":[{"lastPrice":"95020.00"}]},"time":1700000000000}`)
	defer s3.Close()

	mod := wasm.BuiltinModuleRecord(2)
	srcMap := map[string]*pb.OracleSource{
		"bn": {
			SourceId: "bn", CanonicalUpstreamId: "binance", ModuleId: mod.ModuleId,
			AllowedHosts: []string{h1}, Endpoints: []*pb.OracleSourceEndpoint{{RegionTag: "global", UrlTemplate: s1.URL}},
			ParseSpec: []byte("price=price"), Enabled: true,
		},
		"okx": {
			SourceId: "okx", CanonicalUpstreamId: "okx", ModuleId: mod.ModuleId,
			AllowedHosts: []string{h2}, Endpoints: []*pb.OracleSourceEndpoint{{RegionTag: "global", UrlTemplate: s2.URL}},
			ParseSpec: []byte("price=data.0.last;ts=data.0.ts;ts_scale=ms"), Enabled: true,
		},
		"bybit": {
			SourceId: "bybit", CanonicalUpstreamId: "bybit", ModuleId: mod.ModuleId,
			AllowedHosts: []string{h3}, Endpoints: []*pb.OracleSourceEndpoint{{RegionTag: "global", UrlTemplate: s3.URL}},
			ParseSpec: []byte("price=result.list.0.lastPrice;ts=time;ts_scale=ms"), Enabled: true,
		},
	}

	btcFeed := &pb.OracleFeed{
		FeedId: "CRYPTO_BTC_USDT", Version: 1, BaseSymbol: "BTC", QuoteSymbol: "USDT",
		SourceIds: []string{"bn", "okx", "bybit"}, MinSources: 3,
		MaxSourceSpreadBps: 300, MaxValidatorDevBps: 200, MaxJumpBps: 1000, JumpConfirmRounds: 2,
		MaxSourceAgeSec: 120, MaxStaleBlocks: 20, Enabled: true,
	}
	                                                                                          
	incompleteFeed := &pb.OracleFeed{
		FeedId: "CRYPTO_ETH_USDT", Version: 1, BaseSymbol: "ETH", QuoteSymbol: "USDT",
		SourceIds: []string{"bn", "okx"}, MinSources: 3,
		MaxSourceSpreadBps: 300, MaxValidatorDevBps: 200, MaxJumpBps: 1000, JumpConfirmRounds: 2,
		MaxSourceAgeSec: 120, MaxStaleBlocks: 20, Enabled: true,
	}

	runCase := func(t *testing.T, signer TxSigner, expectPrefix string) {
		var (
			mu        sync.Mutex
			height    uint64 = 3                                                                                                     
			submitted []*pb.AnyTx
		)
		rep, err := NewReporter(Config{
			SnapshotProvider: func(_ context.Context) (*RegistrySnapshot, error) {
				mu.Lock()
				h := height
				mu.Unlock()
				return &RegistrySnapshot{
					ChainID:      protocol.Local20ChainID,
					Height:       h,
					BlockTsSec:   1700000010,
					GlobalConfig: consensus.DefaultGlobalConfig(protocol.Local20ChainID),
					Modules:      map[string]*pb.OracleModule{mod.ModuleId: mod},
					Sources:      srcMap,
					Feeds:        []*pb.OracleFeed{btcFeed, incompleteFeed},
				}, nil
			},
			TxSubmitter: func(_ context.Context, tx *pb.AnyTx) error {
				mu.Lock()
				submitted = append(submitted, tx)
				mu.Unlock()
				return nil
			},
			Signer:  signer,
			Fetcher: fetch.NewFetcher(fetch.Config{AllowInsecureTestEndpoints: true}),
			Sandbox: sb,
			NowFunc: func() time.Time { return time.Unix(1700000010, 0) },
		})
		if err != nil {
			t.Fatalf("NewReporter failed: %v", err)
		}

		                                                 
		tx, err := rep.RunOnce(ctx)
		if err != nil || tx == nil {
			t.Fatalf("first RunOnce failed: tx=%v err=%v", tx, err)
		}
		if !strings.HasPrefix(tx.GetBase().FromAddress, expectPrefix) {
			t.Fatalf("unexpected from_address %q, want prefix %q", tx.GetBase().FromAddress, expectPrefix)
		}
		                                                          
		if err := txverify.VerifyAtHeight(tx, protocol.Local20ChainID, 4); err != nil {
			t.Fatalf("txverify.VerifyAtHeight failed: %v", err)
		}
		rpt := tx.GetOracleReportTx()
		if rpt == nil || rpt.Round != 2 || len(rpt.Quotes) != 1 || rpt.Quotes[0].FeedId != "CRYPTO_BTC_USDT" {
			t.Fatalf("unexpected OracleReportTx payload: %+v", rpt)
		}
		wantPrice := new(big.Int).Mul(big.NewInt(95010), protocol.OracleWAD).String()
		if rpt.Quotes[0].PriceWad != wantPrice || rpt.Quotes[0].SourceCount != 3 {
			t.Fatalf("unexpected quote: %+v", rpt.Quotes[0])
		}

		                                                                                    
		mu.Lock()
		height = 4
		mu.Unlock()
		txDup, err := rep.RunOnce(ctx)
		if err != nil || txDup != nil {
			t.Fatalf("duplicate round should be skipped, got tx=%v err=%v", txDup, err)
		}

		                                                                                      
		mu.Lock()
		height = 5
		mu.Unlock()
		txNext, err := rep.RunOnce(ctx)
		if err != nil || txNext == nil || txNext.GetOracleReportTx().Round != 3 {
			t.Fatalf("next round submit failed: tx=%v err=%v", txNext, err)
		}
		if len(submitted) != 2 {
			t.Fatalf("submitted count=%d, want 2", len(submitted))
		}
	}

	t.Run("0x secp256k1 miner", func(t *testing.T) {
		km := utils.NewKeyManager()
		if err := km.InitKey("1111111111111111111111111111111111111111111111111111111111111111"); err != nil {
			t.Fatalf("init secp256k1 key: %v", err)
		}
		addr, err := utils.AddressFromSecp256k1PubKey(km.PublicKeyBytes())
		if err != nil {
			t.Fatalf("derive secp256k1 address: %v", err)
		}
		runCase(t, NewSecp256k1Signer(addr, km), "0x")
	})

	t.Run("pq1 ML-DSA-65 miner", func(t *testing.T) {
		priv, _, _, _, err := utils.GenerateMLDSA65Key()
		if err != nil {
			t.Fatalf("generate ML-DSA-65 key: %v", err)
		}
		pqSigner, err := NewMLDSA65Signer(priv)
		if err != nil {
			t.Fatalf("NewMLDSA65Signer: %v", err)
		}
		runCase(t, pqSigner, "pq1")
	})

	t.Run("RoundProvider skips SnapshotProvider in same round", func(t *testing.T) {
		snapCalls := 0
		round := uint64(5)
		km := utils.NewKeyManager()
		if err := km.InitKey("2222222222222222222222222222222222222222222222222222222222222222"); err != nil {
			t.Fatal(err)
		}
		rep, err := NewReporter(Config{
			RoundProvider: func() (uint64, uint64, uint64, bool) { return round, 1, 2, true },
			SnapshotProvider: func(_ context.Context) (*RegistrySnapshot, error) {
				snapCalls++
				return &RegistrySnapshot{
					ChainID:      protocol.Local20ChainID,
					Height:       9,                
					GlobalConfig: consensus.DefaultGlobalConfig(protocol.Local20ChainID),
					Modules:      map[string]*pb.OracleModule{mod.ModuleId: mod},
					Sources:      srcMap,
					Feeds:        []*pb.OracleFeed{btcFeed},
				}, nil
			},
			TxSubmitter: func(_ context.Context, _ *pb.AnyTx) error { return nil },
			Signer:      NewSecp256k1Signer(km.GetAddress(), km),
			Fetcher:     fetch.NewFetcher(fetch.Config{AllowInsecureTestEndpoints: true}),
			Sandbox:     sb,
			NowFunc:     func() time.Time { return time.Unix(1700000010, 0) },
		})
		if err != nil {
			t.Fatal(err)
		}
		if tx, err := rep.RunOnce(ctx); err != nil || tx == nil || snapCalls != 1 {
			t.Fatalf("first round expected tx with 1 snapshot call, got tx=%v err=%v calls=%d", tx, err, snapCalls)
		}
		if tx, err := rep.RunOnce(ctx); err != nil || tx != nil || snapCalls != 1 {
			t.Fatalf("same round must skip SnapshotProvider, got tx=%v err=%v calls=%d", tx, err, snapCalls)
		}
	})

	t.Run("skips closed market, uses yahoo only as fallback, and retries cached tx", func(t *testing.T) {
		var cnbcHits, wbHits, yahooHits, submitCalls int
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/cnbc":
				cnbcHits++
				_, _ = w.Write([]byte(`{"price":"150.0"}`))
			case "/wb":
				wbHits++
				w.WriteHeader(http.StatusInternalServerError)
			case "/yahoo":
				yahooHits++
				_, _ = w.Write([]byte(`{"price":"150.5"}`))
			}
		}))
		defer srv.Close()
		u, _ := url.Parse(srv.URL)
		host := u.Hostname()
		srcs := map[string]*pb.OracleSource{
			"s_cnbc":  {SourceId: "s_cnbc", CanonicalUpstreamId: "cnbc", ModuleId: mod.ModuleId, AllowedHosts: []string{host}, Endpoints: []*pb.OracleSourceEndpoint{{RegionTag: "global", UrlTemplate: srv.URL + "/cnbc"}}, ParseSpec: []byte("price=price"), Enabled: true},
			"s_wb":    {SourceId: "s_wb", CanonicalUpstreamId: "webull", ModuleId: mod.ModuleId, AllowedHosts: []string{host}, Endpoints: []*pb.OracleSourceEndpoint{{RegionTag: "global", UrlTemplate: srv.URL + "/wb"}}, ParseSpec: []byte("price=price"), Enabled: true},
			"s_yahoo": {SourceId: "s_yahoo", CanonicalUpstreamId: "yahoo", ModuleId: mod.ModuleId, AllowedHosts: []string{host}, Endpoints: []*pb.OracleSourceEndpoint{{RegionTag: "global", UrlTemplate: srv.URL + "/yahoo"}}, ParseSpec: []byte("price=price"), Enabled: true},
		}
		eqFeed := &pb.OracleFeed{
			FeedId: "USEQ_AAPL_USD", Version: 1, AssetClass: pb.OracleAssetClass_ORACLE_ASSET_US_EQUITY,
			BaseSymbol: "AAPL", QuoteSymbol: "USD",
			SourceIds:  []string{"s_yahoo", "s_cnbc", "s_wb"},
			MinSources: 2, MaxSourceSpreadBps: 300, MaxSourceAgeSec: 120, Enabled: true,
		}
		km := utils.NewKeyManager()
		if err := km.InitKey("3333333333333333333333333333333333333333333333333333333333333333"); err != nil {
			t.Fatal(err)
		}
		                                                                         
		closedTs := time.Unix(1700000010, 0)
		openTs := time.Unix(1700000010-5*3600, 0)
		now := closedTs
		submitFail := true
		f := fetch.NewFetcher(fetch.Config{
			Timeout: time.Second, TLSConfig: srv.Client().Transport.(*http.Transport).TLSClientConfig, AllowInsecureTestEndpoints: true,
		})
		defer f.CloseIdleConnections()
		rep, err := NewReporter(Config{
			SnapshotProvider: func(_ context.Context) (*RegistrySnapshot, error) {
				return &RegistrySnapshot{
					ChainID:         protocol.ProductionChainID,
					Height:          protocol.ProductionV11ActivationHeight,
					GlobalConfig:    consensus.DefaultGlobalConfig(protocol.ProductionChainID),
					Modules:         map[string]*pb.OracleModule{mod.ModuleId: mod},
					Sources:         srcs,
					Feeds:           []*pb.OracleFeed{eqFeed},
					MarketSchedules: map[string]*pb.OracleMarketSchedule{eqFeed.FeedId: consensus.USEquityMarketSchedule(nil)},
				}, nil
			},
			TxSubmitter: func(_ context.Context, _ *pb.AnyTx) error {
				submitCalls++
				if submitFail {
					return fmt.Errorf("temp txpool busy")
				}
				return nil
			},
			Signer:  NewSecp256k1Signer(km.GetAddress(), km),
			Fetcher: f,
			Sandbox: sb,
			NowFunc: func() time.Time { return now },
		})
		if err != nil {
			t.Fatal(err)
		}
		                                                              
		if tx, err := rep.RunOnce(ctx); err != nil || tx != nil || cnbcHits != 0 || wbHits != 0 || yahooHits != 0 {
			t.Fatalf("closed market must not fetch: tx=%v err=%v hits=(%d,%d,%d)", tx, err, cnbcHits, wbHits, yahooHits)
		}
		                                                                                                                   
		now = openTs
		rep2, _ := NewReporter(rep.cfg)
		if _, err := rep2.RunOnce(ctx); err == nil {
			t.Fatal("expected submit error")
		}
		if cnbcHits != 1 || wbHits != 1 || yahooHits != 1 || submitCalls != 1 {
			t.Fatalf("unexpected hits after fallback: cnbc=%d wb=%d yahoo=%d submit=%d", cnbcHits, wbHits, yahooHits, submitCalls)
		}
		                                                                                 
		submitFail = false
		if tx, err := rep2.RunOnce(ctx); err != nil || tx == nil {
			t.Fatalf("expected cached tx resubmit success, tx=%v err=%v", tx, err)
		}
		if cnbcHits != 1 || wbHits != 1 || yahooHits != 1 || submitCalls != 2 {
			t.Fatalf("resubmit must not refetch HTTP: cnbc=%d wb=%d yahoo=%d submit=%d", cnbcHits, wbHits, yahooHits, submitCalls)
		}
	})

	t.Run("fallback quotes are strictly sorted by FeedId", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/aapl_cnbc":
				_, _ = w.Write([]byte(`{"price":"200.0"}`))
			case "/aapl_wb":
				w.WriteHeader(http.StatusInternalServerError)
			case "/aapl_yahoo":
				_, _ = w.Write([]byte(`{"price":"200.2"}`))
			case "/nvda_cnbc":
				_, _ = w.Write([]byte(`{"price":"140.0"}`))
			case "/nvda_wb":
				_, _ = w.Write([]byte(`{"price":"140.1"}`))
			}
		}))
		defer srv.Close()
		u, _ := url.Parse(srv.URL)
		host := u.Hostname()
		mkSrc := func(id, canon, path string) *pb.OracleSource {
			return &pb.OracleSource{
				SourceId: id, CanonicalUpstreamId: canon, ModuleId: mod.ModuleId,
				AllowedHosts: []string{host}, Endpoints: []*pb.OracleSourceEndpoint{{RegionTag: "global", UrlTemplate: srv.URL + path}},
				ParseSpec: []byte("price=price"), Enabled: true,
			}
		}
		srcs := map[string]*pb.OracleSource{
			"aapl_cnbc":  mkSrc("aapl_cnbc", "cnbc", "/aapl_cnbc"),
			"aapl_wb":    mkSrc("aapl_wb", "webull", "/aapl_wb"),
			"aapl_yahoo": mkSrc("aapl_yahoo", "yahoo", "/aapl_yahoo"),
			"nvda_cnbc":  mkSrc("nvda_cnbc", "cnbc", "/nvda_cnbc"),
			"nvda_wb":    mkSrc("nvda_wb", "webull", "/nvda_wb"),
		}
		feeds := []*pb.OracleFeed{
			{
				FeedId: "USEQ_AAPL_USD", Version: 1, AssetClass: pb.OracleAssetClass_ORACLE_ASSET_US_EQUITY,
				BaseSymbol: "AAPL", QuoteSymbol: "USD", SourceIds: []string{"aapl_cnbc", "aapl_wb", "aapl_yahoo"},
				MinSources: 2, MaxSourceSpreadBps: 300, MaxSourceAgeSec: 120, Enabled: true,
			},
			{
				FeedId: "USEQ_NVDA_USD", Version: 1, AssetClass: pb.OracleAssetClass_ORACLE_ASSET_US_EQUITY,
				BaseSymbol: "NVDA", QuoteSymbol: "USD", SourceIds: []string{"nvda_cnbc", "nvda_wb"},
				MinSources: 2, MaxSourceSpreadBps: 300, MaxSourceAgeSec: 120, Enabled: true,
			},
		}
		km := utils.NewKeyManager()
		if err := km.InitKey("4444444444444444444444444444444444444444444444444444444444444444"); err != nil {
			t.Fatal(err)
		}
		rep, err := NewReporter(Config{
			SnapshotProvider: func(_ context.Context) (*RegistrySnapshot, error) {
				return &RegistrySnapshot{
					ChainID:      protocol.ProductionChainID,
					Height:       protocol.ProductionV11ActivationHeight,
					GlobalConfig: consensus.DefaultGlobalConfig(protocol.ProductionChainID),
					Modules:      map[string]*pb.OracleModule{mod.ModuleId: mod},
					Sources:      srcs,
					Feeds:        feeds,
				}, nil
			},
			TxSubmitter: func(_ context.Context, _ *pb.AnyTx) error { return nil },
			Signer:      NewSecp256k1Signer(km.GetAddress(), km),
			Fetcher:     fetch.NewFetcher(fetch.Config{AllowInsecureTestEndpoints: true}),
			Sandbox:     sb,
			NowFunc:     func() time.Time { return time.Unix(1700000010, 0) },
		})
		if err != nil {
			t.Fatal(err)
		}
		tx, err := rep.RunOnce(ctx)
		if err != nil || tx == nil {
			t.Fatalf("expected quote tx, got tx=%v err=%v", tx, err)
		}
		qs := tx.GetOracleReportTx().GetQuotes()
		if len(qs) != 2 || qs[0].FeedId != "USEQ_AAPL_USD" || qs[1].FeedId != "USEQ_NVDA_USD" {
			t.Fatalf("quotes not strictly sorted by FeedId: %+v", qs)
		}
	})

	t.Run("config version and interval change resets round dedup", func(t *testing.T) {
		var mu sync.Mutex
		height := uint64(199998)
		gcfg := &pb.OracleGlobalConfig{RoundIntervalBlocks: 1, QuorumBps: 6667, ConfigVersion: 1}
		snapCalls := 0
		km := utils.NewKeyManager()
		if err := km.InitKey("5555555555555555555555555555555555555555555555555555555555555555"); err != nil {
			t.Fatal(err)
		}
		rep, err := NewReporter(Config{
			RoundProvider: func() (uint64, uint64, uint64, bool) {
				mu.Lock()
				defer mu.Unlock()
				return protocol.OracleRoundForHeight(height+1, gcfg.RoundIntervalBlocks), gcfg.ConfigVersion, gcfg.RoundIntervalBlocks, true
			},
			SnapshotProvider: func(_ context.Context) (*RegistrySnapshot, error) {
				mu.Lock()
				defer mu.Unlock()
				snapCalls++
				return &RegistrySnapshot{
					ChainID:      protocol.ProductionChainID,
					Height:       height,
					GlobalConfig: &pb.OracleGlobalConfig{RoundIntervalBlocks: gcfg.RoundIntervalBlocks, QuorumBps: gcfg.QuorumBps, ConfigVersion: gcfg.ConfigVersion},
					Modules:      map[string]*pb.OracleModule{mod.ModuleId: mod},
					Sources:      srcMap,
					Feeds:        []*pb.OracleFeed{btcFeed},
				}, nil
			},
			TxSubmitter: func(_ context.Context, _ *pb.AnyTx) error { return nil },
			Signer:      NewSecp256k1Signer(km.GetAddress(), km),
			Fetcher:     fetch.NewFetcher(fetch.Config{AllowInsecureTestEndpoints: true}),
			Sandbox:     sb,
			NowFunc:     func() time.Time { return time.Unix(1700000010, 0) },
		})
		if err != nil {
			t.Fatal(err)
		}
		                                                                  
		tx1, err := rep.RunOnce(ctx)
		if err != nil || tx1 == nil || tx1.GetOracleReportTx().GetRound() != 199999 {
			t.Fatalf("expected round 199999 before change, got tx=%v err=%v", tx1, err)
		}
		                                                                                                             
		mu.Lock()
		height = 200000
		gcfg.RoundIntervalBlocks = 2
		gcfg.ConfigVersion = 2
		mu.Unlock()
		tx2, err := rep.RunOnce(ctx)
		if err != nil || tx2 == nil || tx2.GetOracleReportTx().GetRound() != 100000 {
			t.Fatalf("expected immediate report at round 100000 after interval change, got tx=%v err=%v", tx2, err)
		}
		                                                                   
		callsBefore := snapCalls
		if tx3, err := rep.RunOnce(ctx); err != nil || tx3 != nil || snapCalls != callsBefore {
			t.Fatalf("same round after interval change must skip SnapshotProvider: tx=%v err=%v calls=%d->%d", tx3, err, callsBefore, snapCalls)
		}
	})

	t.Run("prefetched cache submits multiple rounds with zero extra HTTP fetches", func(t *testing.T) {
		var mu sync.Mutex
		round := uint64(10)
		cfgVer := uint64(1)
		snapCalls := 0
		submitted := make([]uint64, 0, 3)
		now := time.Unix(1700000010, 0)
		km := utils.NewKeyManager()
		if err := km.InitKey("6666666666666666666666666666666666666666666666666666666666666666"); err != nil {
			t.Fatal(err)
		}
		rep, err := NewReporter(Config{
			RoundProvider: func() (uint64, uint64, uint64, bool) {
				mu.Lock()
				defer mu.Unlock()
				return round, cfgVer, 1, true
			},
			SnapshotProvider: func(_ context.Context) (*RegistrySnapshot, error) {
				mu.Lock()
				defer mu.Unlock()
				snapCalls++
				return &RegistrySnapshot{
					ChainID:      protocol.ProductionChainID,
					Height:       round - 1,
					GlobalConfig: &pb.OracleGlobalConfig{RoundIntervalBlocks: 1, QuorumBps: 6667, ConfigVersion: cfgVer},
					Modules:      map[string]*pb.OracleModule{mod.ModuleId: mod},
					Sources:      srcMap,
					Feeds:        []*pb.OracleFeed{btcFeed},
				}, nil
			},
			TxSubmitter: func(_ context.Context, tx *pb.AnyTx) error {
				mu.Lock()
				submitted = append(submitted, tx.GetOracleReportTx().GetRound())
				mu.Unlock()
				return nil
			},
			Signer:         NewSecp256k1Signer(km.GetAddress(), km),
			Fetcher:        fetch.NewFetcher(fetch.Config{AllowInsecureTestEndpoints: true}),
			Sandbox:        sb,
			PrefetchMaxAge: 10 * time.Second,
			NowFunc:        func() time.Time { return now },
		})
		if err != nil {
			t.Fatal(err)
		}
		if !rep.RefreshCache(ctx) {
			t.Fatal("RefreshCache failed")
		}
		if snapCalls != 1 {
			t.Fatalf("expected 1 snapshot call on prefetch, got %d", snapCalls)
		}
		for _, rNum := range []uint64{10, 11, 12} {
			mu.Lock()
			round = rNum
			mu.Unlock()
			tx, err := rep.SubmitCached(ctx)
			if err != nil || tx == nil || tx.GetOracleReportTx().GetRound() != rNum {
				t.Fatalf("round %d SubmitCached failed: tx=%v err=%v", rNum, tx, err)
			}
		}
		if snapCalls != 1 || len(submitted) != 3 {
			t.Fatalf("expected 3 submits from 1 prefetch, got snapCalls=%d submitted=%v", snapCalls, submitted)
		}
		                                                            
		mu.Lock()
		cfgVer = 2
		round = 1
		mu.Unlock()
		if tx, err := rep.SubmitCached(ctx); err != nil || tx != nil {
			t.Fatalf("mismatched configVersion must skip cached quotes, got tx=%v err=%v", tx, err)
		}
		mu.Lock()
		cfgVer = 1
		round = 13
		mu.Unlock()
		now = now.Add(11 * time.Second)
		if tx, err := rep.SubmitCached(ctx); err != nil || tx != nil {
			t.Fatalf("expired prefetch cache must not submit, got tx=%v err=%v", tx, err)
		}
	})

	t.Run("stale or already pending submit clears pendingTx", func(t *testing.T) {
		km := utils.NewKeyManager()
		if err := km.InitKeyRandom(); err != nil {
			t.Fatal(err)
		}
		for _, errMsg := range []string{"stale oracle report round 1 < expected 2", "oracle report round already pending", "duplicate oracle report"} {
			var subCalls int
			rep, err := NewReporter(Config{
				SnapshotProvider: func(_ context.Context) (*RegistrySnapshot, error) { return nil, nil },
				TxSubmitter: func(_ context.Context, _ *pb.AnyTx) error {
					subCalls++
					return fmt.Errorf("%s", errMsg)
				},
				Signer:  NewSecp256k1Signer(km.GetAddress(), km),
				Fetcher: fetch.NewFetcher(fetch.Config{AllowInsecureTestEndpoints: true}),
				Sandbox: sb,
			})
			if err != nil {
				t.Fatal(err)
			}
			cur := roundCursor{configVersion: 1, interval: 1, round: 99}
			tx := &pb.AnyTx{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{Round: 99}}}
			if _, err := rep.submitTx(ctx, cur, tx); err == nil {
				t.Fatalf("expected error for %q", errMsg)
			}
			rep.mu.Lock()
			rem := rep.pendingTx
			rep.mu.Unlock()
			if rem != nil || subCalls != 1 {
				t.Fatalf("err=%q must clear pendingTx, rem=%v calls=%d", errMsg, rem, subCalls)
			}
		}
	})
}
