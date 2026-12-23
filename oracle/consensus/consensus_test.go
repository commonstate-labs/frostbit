package consensus

import (
	"crypto/sha256"
	"go/parser"
	"go/token"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dex/assetid"
	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/proto"
)

func wad(n int64) *big.Int {
	return new(big.Int).Mul(big.NewInt(n), protocol.OracleWAD)
}

func wadBps(base int64, bps int64) *big.Int {
	return MulDivHalfUp(wad(base), big.NewInt(bps), big.NewInt(10000))
}

func TestConsensusPackagePureDeterminismImports(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	fset := token.NewFileSet()
	forbidden := []string{"wazero", "net", "net/http", "time"}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(".", name), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range f.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			for _, bad := range forbidden {
				if p == bad || strings.HasPrefix(p, bad+"/") || strings.Contains(p, "wazero") {
					t.Fatalf("oracle/consensus/%s must not import %q", name, p)
				}
			}
		}
	}
}

func TestMathMulDivAndWithinDevBps(t *testing.T) {
	if got := MulDivHalfUp(big.NewInt(5), big.NewInt(1), big.NewInt(2)); got.Cmp(big.NewInt(3)) != 0 {
		t.Fatalf("MulDivHalfUp(5,1,2)=%v, want 3", got)
	}
	if got := MulDivHalfUp(big.NewInt(4), big.NewInt(1), big.NewInt(2)); got.Cmp(big.NewInt(2)) != 0 {
		t.Fatalf("MulDivHalfUp(4,1,2)=%v, want 2", got)
	}
	if got := MulDivHalfUp(big.NewInt(1), big.NewInt(1), big.NewInt(0)); got != nil {
		t.Fatalf("div by zero should return nil")
	}

	                                                                                      
	ref := big.NewInt(10000)
	if !WithinDevBps(big.NewInt(10500), ref, 500) {
		t.Fatal("exact 500 bps should pass")
	}
	if WithinDevBps(big.NewInt(10501), ref, 500) {
		t.Fatal("500 bps + 1 should fail")
	}
	if got := AbsDevBps(big.NewInt(10500), ref); got != 500 {
		t.Fatalf("AbsDevBps=%d, want 500", got)
	}
}

func TestValidateModuleSourceFeedMarket(t *testing.T) {
	validWasm := append([]byte(nil), wasmMagicHeader...)
	sum := sha256.Sum256(validWasm)
	mod := &pb.OracleModule{
		ModuleId:     "mod_test_v1",
		Version:      1,
		AbiVersion:   1,
		WasmBytecode: validWasm,
		Sha256:       sum[:],
		Enabled:      true,
	}
	if err := ValidateOracleModule(mod); err != nil {
		t.Fatalf("valid module rejected: %v", err)
	}
	badSize := proto.Clone(mod).(*pb.OracleModule)
	badSize.WasmBytecode = append(append([]byte(nil), wasmMagicHeader...), make([]byte, protocol.OracleMaxWasmBytes)...)
	s2 := sha256.Sum256(badSize.WasmBytecode)
	badSize.Sha256 = s2[:]
	if err := ValidateOracleModule(badSize); err == nil {
		t.Fatal("oversized wasm must be rejected")
	}
	badABI := proto.Clone(mod).(*pb.OracleModule)
	badABI.AbiVersion = 2
	if err := ValidateOracleModule(badABI); err == nil {
		t.Fatal("abi_version != 1 must be rejected")
	}
	badHash := proto.Clone(mod).(*pb.OracleModule)
	badHash.Sha256 = make([]byte, 32)
	if err := ValidateOracleModule(badHash); err == nil {
		t.Fatal("sha256 mismatch must be rejected")
	}

	                            
	badHosts := []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "[::1]", "::1", "*.binance.com", "localhost", "svc.internal", "foo.local", "API.BINANCE.COM"}
	for _, h := range badHosts {
		if IsValidPublicHostname(h) {
			t.Fatalf("host %q must be rejected", h)
		}
	}
	src := makeSeedSource("s1", "binance", []string{"api.binance.com"},
		[]*pb.OracleSourceEndpoint{ep("global", "https://api.binance.com/api/v3/ticker/price?symbol=BTCUSDT")},
		"price=price", 1)
	if err := ValidateOracleSource(src); err != nil {
		t.Fatalf("valid source rejected: %v", err)
	}
	                                                        
	httpSrc := proto.Clone(src).(*pb.OracleSource)
	httpSrc.Endpoints = []*pb.OracleSourceEndpoint{ep("global", "http://api.binance.com/price")}
	if err := ValidateOracleSource(httpSrc); err == nil {
		t.Fatal("http endpoint must be rejected")
	}
	hostMismatch := proto.Clone(src).(*pb.OracleSource)
	hostMismatch.Endpoints = []*pb.OracleSourceEndpoint{ep("global", "https://evil.example.com/price")}
	if err := ValidateOracleSource(hostMismatch); err == nil {
		t.Fatal("endpoint host outside allowed_hosts must be rejected")
	}
	bigSpec := proto.Clone(src).(*pb.OracleSource)
	bigSpec.ParseSpec = make([]byte, protocol.OracleMaxParseSpecBytes+1)
	if err := ValidateOracleSource(bigSpec); err == nil {
		t.Fatal("oversized parse_spec must be rejected")
	}

	                                            
	sBinanceDirect := makeSeedSource("src_bn_1", "binance", []string{"api.binance.com"}, []*pb.OracleSourceEndpoint{ep("global", "https://api.binance.com/a")}, "price=p", 1)
	sBinanceMirror := makeSeedSource("src_bn_2", "binance", []string{"data-api.binance.vision"}, []*pb.OracleSourceEndpoint{ep("us", "https://data-api.binance.vision/a")}, "price=p", 1)
	sOkx := makeSeedSource("src_okx", "okx", []string{"www.okx.com"}, []*pb.OracleSourceEndpoint{ep("global", "https://www.okx.com/a")}, "price=p", 1)
	sAggOverlap := makeSeedSource("src_agg_cg", "coingecko", []string{"api.coingecko.com"}, []*pb.OracleSourceEndpoint{ep("global", "https://api.coingecko.com/a")}, "price=p", 1)
	sAggOverlap.IsAggregator = true
	sAggOverlap.UnderlyingUpstreams = []string{"binance", "okx", "coinbase"}
	sAggIndep := makeSeedSource("src_agg_indep", "kaiko", []string{"api.kaiko.com"}, []*pb.OracleSourceEndpoint{ep("global", "https://api.kaiko.com/a")}, "price=p", 1)
	sAggIndep.IsAggregator = true
	sAggIndep.UnderlyingUpstreams = []string{"kraken", "bitstamp"}

	srcMap := map[string]*pb.OracleSource{
		sBinanceDirect.SourceId: sBinanceDirect,
		sBinanceMirror.SourceId: sBinanceMirror,
		sOkx.SourceId:           sOkx,
		sAggOverlap.SourceId:    sAggOverlap,
		sAggIndep.SourceId:      sAggIndep,
	}
	lookup := func(id string) (*pb.OracleSource, bool) { s, ok := srcMap[id]; return s, ok }

	                                                                            
	feedBad := &pb.OracleFeed{
		FeedId: "CRYPTO_BTC_USDT", BaseSymbol: "BTC", QuoteSymbol: "USDT",
		SourceIds:          []string{"src_bn_1", "src_bn_2", "src_okx", "src_agg_cg"},
		MinSources:         3,
		MaxSourceSpreadBps: 300, MaxValidatorDevBps: 200, MaxJumpBps: 1000, JumpConfirmRounds: 2,
		MaxSourceAgeSec: 60, MaxStaleBlocks: 30, Enabled: true,
	}
	if err := ValidateOracleFeed(feedBad, lookup); err == nil {
		t.Fatal("feed with duplicate upstream + overlapping aggregator must be rejected")
	}
	                                                         
	feedGood := proto.Clone(feedBad).(*pb.OracleFeed)
	feedGood.SourceIds = []string{"src_bn_1", "src_okx", "src_agg_indep"}
	if err := ValidateOracleFeed(feedGood, lookup); err != nil {
		t.Fatalf("feed with 3 truly independent upstreams rejected: %v", err)
	}

	                                           
	mkt := PresetUSEquityMarketTemplate("NVDA", 10, nil)
	if err := ValidateOracleMarket(mkt); err != nil {
		t.Fatalf("NVDA template invalid: %v", err)
	}
	fbMkt := proto.Clone(mkt).(*pb.OracleMarket)
	fbMkt.BaseCode = "FB"
	fbMkt.Pair = protocol.OraclePerpPair("FB")
	if err := ValidateOracleMarket(fbMkt); err == nil {
		t.Fatal("FB perpetual market must be forbidden")
	}
	badQuote := proto.Clone(mkt).(*pb.OracleMarket)
	badQuote.QuoteToken = assetid.ETHUSDT
	if err := ValidateOracleMarket(badQuote); err == nil {
		t.Fatal("non-ETH.DAI quote_token must be rejected")
	}
	for _, validCap := range []string{"", "0", "00", "100"} {
		c := proto.Clone(mkt).(*pb.OracleMarket)
		c.OiCap = validCap
		if err := ValidateOracleMarket(c); err != nil {
			t.Fatalf("oi_cap=%q should be allowed: %v", validCap, err)
		}
	}
	for _, badCap := range []string{"-1", "+1", " 0 ", "1.5", "abc"} {
		c := proto.Clone(mkt).(*pb.OracleMarket)
		c.OiCap = badCap
		if err := ValidateOracleMarket(c); err == nil {
			t.Fatalf("oi_cap=%q must be rejected", badCap)
		}
	}
}

func TestAggregateFeedRoundByzantineAndSameDirJump(t *testing.T) {
	feed := &pb.OracleFeed{
		FeedId:             "CRYPTO_BTC_USDT",
		MaxValidatorDevBps: 500,       
		MaxJumpBps:         1000,       
		JumpConfirmRounds:  2,
	}
	const wActive uint64 = 30                                    

	                                           
	res20 := AggregateFeedRound(feed, nil, []ValidatorQuote{
		{Validator: "v0", Weight: 10, PriceWad: wad(1000)},
		{Validator: "v1", Weight: 7, PriceWad: wad(1000)},
		{Validator: "v4", Weight: 3, PriceWad: wad(1000)},
	}, wActive, 1, 10)
	if res20.Applied || res20.Issue != pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE {
		t.Fatalf("W_part=20 must be rejected as STALE, got %+v", res20)
	}

	                                                                                                                                                       
	resByz := AggregateFeedRound(feed, nil, []ValidatorQuote{
		{Validator: "v0", Weight: 10, PriceWad: wad(1000)},          
		{Validator: "v1", Weight: 7, PriceWad: wad(1005)},           
		{Validator: "v2", Weight: 6, PriceWad: wad(1010)},           
		{Validator: "v3", Weight: 4, PriceWad: wad(5000)},                       
		{Validator: "v4", Weight: 3, PriceWad: wad(1040)},                                                
	}, wActive, 1, 10)
	if !resByz.Applied || resByz.AppliedPriceWad.Cmp(wad(1000)) < 0 || resByz.AppliedPriceWad.Cmp(wad(1010)) > 0 {
		t.Fatalf("byzantine median escaped honest interval [1000,1010]: %+v", resByz)
	}

	                                                                                                              
	medEven := WeightedMedianBigInt([]weightedVal{
		{val: wad(1000), weight: 10},
		{val: wad(1000), weight: 1},
		{val: wad(1020), weight: 11},
	})
	if medEven.Cmp(wad(1010)) != 0 {
		t.Fatalf("symmetric even weighted median=%s, want %s", medEven, wad(1010))
	}

	                                                                                               
	resDisagree := AggregateFeedRound(feed, resByz.State, []ValidatorQuote{
		{Validator: "v0", Weight: 10, PriceWad: wad(900)},
		{Validator: "v1", Weight: 7, PriceWad: wad(1000)},
		{Validator: "v2", Weight: 6, PriceWad: wad(1100)},
		{Validator: "v3", Weight: 4, PriceWad: wad(1120)},
		{Validator: "v4", Weight: 3, PriceWad: wad(1150)},
	}, wActive, 2, 16)
	if resDisagree.Applied || resDisagree.Issue != pb.OracleProtectionReason_ORACLE_PROTECT_FEED_DISAGREEMENT {
		t.Fatalf("disagreement must be rejected, got %+v", resDisagree)
	}

	                                                                          
	baseState := &pb.OracleFeedState{
		FeedId: feed.FeedId, PriceWad: wad(1000).String(), Valid: true, UpdatedRound: 1, UpdatedHeight: 10,
	}
	mkUnanimous := func(p *big.Int) []ValidatorQuote {
		return []ValidatorQuote{
			{Validator: "v0", Weight: 10, PriceWad: p},
			{Validator: "v1", Weight: 7, PriceWad: p},
			{Validator: "v2", Weight: 6, PriceWad: p},
		}
	}
	                                                              
	rUp1 := AggregateFeedRound(feed, baseState, mkUnanimous(wad(1200)), wActive, 2, 16)
	if rUp1.Applied || !rUp1.JumpPending || rUp1.State.PendingJumpStreak != 1 || rUp1.State.PendingJumpDir != 1 || rUp1.State.PriceWad != wad(1000).String() {
		t.Fatalf("first +20%% jump should pend dir=+1 streak=1, got %+v", rUp1.State)
	}
	                                                                                           
	rDown1 := AggregateFeedRound(feed, rUp1.State, mkUnanimous(wad(800)), wActive, 3, 22)
	if rDown1.Applied || !rDown1.JumpPending || rDown1.State.PendingJumpStreak != 1 || rDown1.State.PendingJumpDir != -1 || rDown1.State.PriceWad != wad(1000).String() {
		t.Fatalf("opposite jump must reset streak to 1 and dir=-1, got %+v", rDown1.State)
	}
	                                                                                    
	rDown2 := AggregateFeedRound(feed, rDown1.State, mkUnanimous(wad(780)), wActive, 4, 28)
	if !rDown2.Applied || rDown2.JumpPending || rDown2.State.PriceWad != wad(780).String() || rDown2.State.PendingJumpStreak != 0 {
		t.Fatalf("second same-direction jump must confirm 780, got %+v", rDown2.State)
	}
}

func TestScheduleClosedRefAndFailClosedReopenFallback(t *testing.T) {
	sched := USEquityMarketSchedule(nil)
	                                                                                                            
	base := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)                        
	for step := 0; step < 7*48; step++ {
		tm := base.Add(time.Duration(step) * 30 * time.Minute)
		ts := tm.Unix()
		wd := (int(tm.Weekday()) + 6) % 7                
		wantMin := uint32(wd*1440 + tm.Hour()*60 + tm.Minute())
		if got := utcWeekMinute(ts); got != wantMin {
			t.Fatalf("ts=%s utcWeekMinute=%d want %d", tm, got, wantMin)
		}
		wantOpen := wd < 5 && (tm.Hour()*60+tm.Minute() >= 14*60+30) && (tm.Hour()*60+tm.Minute() < 21*60)
		if got := IsScheduledOpen(sched, ts); got != wantOpen {
			t.Fatalf("ts=%s IsScheduledOpen=%v want %v", tm, got, wantOpen)
		}
	}

	                                                                                                                                 
	mon1400 := time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC).Unix()
	mon1430 := time.Date(2026, 12, 14, 14, 30, 0, 0, time.UTC).Unix()
	mon2100 := time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC).Unix()
	if got := NextScheduleBoundary(sched, mon1400); got != mon1430 {
		t.Fatalf("NextScheduleBoundary(14:00)=%d want %d", got, mon1430)
	}
	if got := NextScheduleBoundary(sched, mon1430); got != mon2100 {
		t.Fatalf("NextScheduleBoundary(14:30)=%d want %d", got, mon2100)
	}

	                                                                                          
	anchor := wad(100)
	prevRef := wad(100)
	healthyBids := []OrderBookLevel{{PriceWad: wadBps(100, 10490), Qty: new(big.Int).Mul(big.NewInt(300), ContractQtyScale)}}
	healthyAsks := []OrderBookLevel{{PriceWad: wadBps(100, 10510), Qty: new(big.Int).Mul(big.NewInt(300), ContractQtyScale)}}
	trades := []ClosedTradeSample{
		{PriceWad: wad(180), Notional: wad(50000), IsSelfTrade: true},
		{PriceWad: wadBps(100, 10500), Notional: wad(5000), IsSelfTrade: false},
	}
	closedHealthy := ComputeClosedInternalRef(sched, anchor, prevRef, healthyBids, healthyAsks, trades)
	if closedHealthy.ThinBook {
		t.Fatalf("expected healthy book, got thin: %+v", closedHealthy)
	}
	if closedHealthy.NextRefWad.Cmp(wadBps(100, 10100)) > 0 {
		t.Fatalf("step clamp violated: got %s > 101", closedHealthy.NextRefWad)
	}

	wideBids := []OrderBookLevel{{PriceWad: wad(99), Qty: new(big.Int).Mul(big.NewInt(400), ContractQtyScale)}}
	wideAsks := []OrderBookLevel{{PriceWad: wad(102), Qty: new(big.Int).Mul(big.NewInt(400), ContractQtyScale)}}
	closedThin := ComputeClosedInternalRef(sched, anchor, prevRef, wideBids, wideAsks, nil)
	if !closedThin.ThinBook || closedThin.NextRefWad.Cmp(prevRef) != 0 {
		t.Fatalf("wide spread must trigger thin book freeze: %+v", closedThin)
	}

	mkt := PresetUSEquityMarketTemplate("NVDA", 1, nil)
	mkt.Status = pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE

	                     
	rt := AdvanceMarketSession(nil, SessionAdvanceInput{
		Market: mkt, BlockTsSec: mon1430, Height: 10, ExtPriceValid: true, ExtPriceWad: wad(100),
	})
	if rt.SessionMode != pb.OracleSessionMode_ORACLE_SESSION_NORMAL || rt.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_NONE {
		t.Fatalf("normal open state unexpected: %+v", rt)
	}
	                                                                                                                
	mktHalted := proto.Clone(mkt).(*pb.OracleMarket)
	mktHalted.HaltedByGov = true
	rtClosedHalted := AdvanceMarketSession(rt, SessionAdvanceInput{
		Market: mktHalted, BlockTsSec: mon2100, Height: 11, HasClosedTick: true, ClosedRef: &closedHealthy,
	})
	if rtClosedHalted.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_MARKET_HALTED || rtClosedHalted.InternalRefWad != rt.AnchorIndexWad {
		t.Fatalf("HaltedByGov must override closed internal pricing and freeze ref, got %+v", rtClosedHalted)
	}
	perms := DeriveMarketPermissions(mktHalted, rtClosedHalted)
	if perms.CanOpenNewRisk || perms.CanLiquidate || perms.CanSettleFunding || !perms.CanCancel || !perms.CanAddMargin {
		t.Fatalf("HaltedByGov protection permissions violated: %+v", perms)
	}

	                                                                                                                                                        
	rtClosedThin := AdvanceMarketSession(rt, SessionAdvanceInput{
		Market: mkt, BlockTsSec: mon2100, Height: 11, HasClosedTick: true, ClosedRef: &closedThin,
	})
	if !rtClosedThin.ThinBookHalted || rtClosedThin.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_THIN_BOOK_CLOSED {
		t.Fatalf("expected thin book halt, got %+v", rtClosedThin)
	}
	rtReopen := AdvanceMarketSession(rtClosedThin, SessionAdvanceInput{
		Market: mkt, BlockTsSec: mon1430, Height: 12, ExtPriceValid: true, ExtPriceWad: wad(101),
	})
	if rtReopen.SessionMode != pb.OracleSessionMode_ORACLE_SESSION_REOPEN_CONFIRM || rtReopen.ReopenConfirmStreak != 1 {
		t.Fatalf("must enter REOPEN_CONFIRM with streak=1, got %+v", rtReopen)
	}
	rtFallback := AdvanceMarketSession(rtReopen, SessionAdvanceInput{
		Market: mkt, BlockTsSec: mon2100, Height: 13,
	})
	if rtFallback.SessionMode != pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED ||
		!rtFallback.ThinBookHalted ||
		rtFallback.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_THIN_BOOK_CLOSED {
		t.Fatalf("REOPEN_CONFIRM->SCHEDULED_CLOSED fallback MUST fail-closed thin_book_halted=true, got %+v", rtFallback)
	}
	rtRecovered := AdvanceMarketSession(rtFallback, SessionAdvanceInput{
		Market: mkt, BlockTsSec: mon2100 + 60, Height: 14, HasClosedTick: true, ClosedRef: &closedHealthy,
	})
	if rtRecovered.ThinBookHalted || rtRecovered.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_NONE {
		t.Fatalf("healthy closed book tick should clear thin_book_halted, got %+v", rtRecovered)
	}
}

func TestDefaultSeedRegistryValidatesCompletely(t *testing.T) {
	reg, err := DefaultSeedRegistry(protocol.ProductionChainID, protocol.ProductionV11ActivationHeight, BuiltinJSONQuoteV1Wasm())
	if err != nil {
		t.Fatalf("DefaultSeedRegistry failed: %v", err)
	}
	                                                                                                                                                                   
	if len(reg.Modules) != 1 || len(reg.Feeds) != 33 || len(reg.Sources) != 192 || len(reg.Markets) != 33 {
		t.Fatalf("unexpected seed counts: mods=%d feeds=%d sources=%d markets=%d", len(reg.Modules), len(reg.Feeds), len(reg.Sources), len(reg.Markets))
	}
	for _, f := range reg.Feeds {
		wantMin := uint32(3)
		if f.AssetClass == pb.OracleAssetClass_ORACLE_ASSET_US_EQUITY {
			wantMin = 2
		}
		if f.MinSources != wantMin {
			t.Fatalf("feed %s min_sources=%d want=%d", f.FeedId, f.MinSources, wantMin)
		}
	}
	srcMap := make(map[string]*pb.OracleSource, len(reg.Sources))
	for _, s := range reg.Sources {
		if err := ValidateOracleSource(s); err != nil {
			t.Fatalf("seed source %s invalid: %v", s.SourceId, err)
		}
		if s.CanonicalUpstreamId == "stockanalysis" || strings.Contains(s.SourceId, "stockanalysis") {
			t.Fatalf("stockanalysis source must be removed from seeds: %s", s.SourceId)
		}
		srcMap[s.SourceId] = s
	}
	                                                                 
	bnBTC := srcMap["src_binance_btc_usdt"]
	if bnBTC == nil || len(bnBTC.Endpoints) == 0 || bnBTC.Endpoints[0].RegionTag != "global" || !strings.Contains(bnBTC.Endpoints[0].UrlTemplate, "data-api.binance.vision") {
		t.Fatalf("binance global endpoint must be data-api.binance.vision: %+v", bnBTC)
	}
	cryptoFeeds, equityFeeds := 0, 0
	for _, f := range reg.Feeds {
		if err := ValidateOracleFeed(f, func(id string) (*pb.OracleSource, bool) { s, ok := srcMap[id]; return s, ok }); err != nil {
			t.Fatalf("seed feed %s invalid: %v", f.FeedId, err)
		}
		if strings.HasPrefix(f.FeedId, "METAL_") {
			t.Fatalf("metal seed feed should not be registered: %s", f.FeedId)
		}
		switch f.AssetClass {
		case pb.OracleAssetClass_ORACLE_ASSET_CRYPTO:
			cryptoFeeds++
			if len(f.SourceIds) != 7 {
				t.Fatalf("crypto feed %s expected 7 sources, got %d", f.FeedId, len(f.SourceIds))
			}
		case pb.OracleAssetClass_ORACLE_ASSET_US_EQUITY:
			equityFeeds++
			if len(f.SourceIds) != 4 {
				t.Fatalf("US equity feed %s expected 4 sources (yahoo/cnbc/robinhood/webull), got %d", f.FeedId, len(f.SourceIds))
			}
		default:
			t.Fatalf("unexpected seed feed asset class: %s (%v)", f.FeedId, f.AssetClass)
		}
	}
	if cryptoFeeds != 20 || equityFeeds != 13 {
		t.Fatalf("unexpected feed breakdown: crypto=%d equity=%d want 20/13", cryptoFeeds, equityFeeds)
	}
	activeCnt := 0
	for _, m := range reg.Markets {
		if err := ValidateOracleMarket(m); err != nil {
			t.Fatalf("seed market %s invalid: %v", m.Pair, err)
		}
		if m.OiCap != "" {
			t.Fatalf("seed market %s must have empty open oi_cap, got %q", m.Pair, m.OiCap)
		}
		if m.Status == pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE {
			activeCnt++
		} else {
			t.Fatalf("seed market %s expected ACTIVE, got %v", m.Pair, m.Status)
		}
	}
	if activeCnt != 33 {
		t.Fatalf("unexpected seed statuses: active=%d want 33", activeCnt)
	}
	if m := PresetMetalMarketTemplate("XAU", 1, nil); m.OiCap != "" || m.Schedule.ClosedOiCap == "" {
		t.Fatalf("metal template must have unlimited open oi_cap and non-empty closed_oi_cap, got %q / %q", m.OiCap, m.Schedule.ClosedOiCap)
	}
	if m := PresetUSEquityMarketTemplate("AAPL", 1, nil); m.Status != pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE || m.ActivateHeight != 1 || m.Schedule.ClosedOiCap == "" {
		t.Fatalf("US equity template must be ACTIVE with ActivateHeight=1 and retain closed_oi_cap, got status=%v h=%d", m.Status, m.ActivateHeight)
	}
}

func TestAggregateFeedRoundWithQuorumAndReopenFreshness(t *testing.T) {
	feed := &pb.OracleFeed{
		FeedId: "CRYPTO_BTC_USDT", MinSources: 3, MaxValidatorDevBps: 500,
		MaxJumpBps: 1000, JumpConfirmRounds: 2, Enabled: true,
	}
	q21 := []ValidatorQuote{
		{Validator: "v0", Weight: 10, PriceWad: wad(100)},
		{Validator: "v1", Weight: 7, PriceWad: wad(100)},
		{Validator: "v2", Weight: 4, PriceWad: wad(100)},
	}
	                                                        
	if r := AggregateFeedRoundWithQuorum(feed, nil, q21, 30, 7500, 1, 10); r.Applied {
		t.Fatalf("21/30 must fail quorum_bps=7500: %+v", r)
	}
	q23 := append(append([]ValidatorQuote(nil), q21...), ValidatorQuote{Validator: "v3", Weight: 2, PriceWad: wad(100)})
	if r := AggregateFeedRoundWithQuorum(feed, nil, q23, 30, 7500, 1, 10); !r.Applied {
		t.Fatalf("23/30 must pass quorum_bps=7500: %+v", r)
	}

	mkt := PresetUSEquityMarketTemplate("NVDA", 1, nil)
	mkt.Schedule.ReopenConfirmRounds = 2
	mon1430 := time.Date(2024, 1, 8, 14, 30, 0, 0, time.UTC).Unix()
	prevClosed := &pb.OracleMarketRuntimeState{
		Pair: mkt.Pair, SessionMode: pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED,
		AnchorIndexWad: wad(100).String(), InternalRefWad: wad(100).String(), LastPriceHeight: 8,
	}
	                                                                                                         
	rt1 := AdvanceMarketSession(prevClosed, SessionAdvanceInput{
		Market: mkt, BlockTsSec: mon1430, Height: 10, ExtPriceValid: true, ExtPriceWad: wad(101), ExtPriceHeight: 9,
	})
	if rt1.SessionMode != pb.OracleSessionMode_ORACLE_SESSION_REOPEN_CONFIRM || rt1.ReopenConfirmStreak != 0 {
		t.Fatalf("stale snapshot on reopen must not increment streak: %+v", rt1)
	}
	                                                                                     
	rt2 := AdvanceMarketSession(rt1, SessionAdvanceInput{
		Market: mkt, BlockTsSec: mon1430 + 10, Height: 12, ExtPriceValid: true, ExtPriceWad: wad(101), ExtPriceHeight: 12,
	})
	rtDup := AdvanceMarketSession(rt2, SessionAdvanceInput{
		Market: mkt, BlockTsSec: mon1430 + 15, Height: 13, ExtPriceValid: true, ExtPriceWad: wad(101), ExtPriceHeight: 12,
	})
	if rt2.ReopenConfirmStreak != 1 || rtDup.ReopenConfirmStreak != 1 || rtDup.SessionMode != pb.OracleSessionMode_ORACLE_SESSION_REOPEN_CONFIRM {
		t.Fatalf("reopen must advance only on fresh heights: rt2=%+v rtDup=%+v", rt2, rtDup)
	}
	                                               
	rt3 := AdvanceMarketSession(rtDup, SessionAdvanceInput{
		Market: mkt, BlockTsSec: mon1430 + 20, Height: 14, ExtPriceValid: true, ExtPriceWad: wad(102), ExtPriceHeight: 14,
	})
	if rt3.SessionMode != pb.OracleSessionMode_ORACLE_SESSION_NORMAL || rt3.ReopenConfirmStreak != 0 {
		t.Fatalf("second fresh round must restore NORMAL: %+v", rt3)
	}
}
