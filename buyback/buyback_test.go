package buyback

import (
	"math/big"
	"testing"

	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func mustBig(s string) *big.Int {
	v, ok := new(big.Int).SetString(s, 10)
	if !ok {
		panic("invalid big.Int: " + s)
	}
	return v
}

func TestDefaultAndValidateBuybackConfig(t *testing.T) {
	for _, chainID := range []uint64{protocol.ProductionChainID, protocol.Local20ChainID, 99999} {
		cfg := DefaultBuybackConfig(chainID)
		if err := ValidateBuybackConfig(cfg); err != nil {
			t.Fatalf("DefaultBuybackConfig(%d) invalid: %v", chainID, err)
		}
	}
	if DefaultBuybackConfig(protocol.ProductionChainID).IntervalBlocks != protocol.ProductionBuybackIntervalBlocks {
		t.Fatalf("unexpected mainnet interval")
	}
	if DefaultBuybackConfig(protocol.Local20ChainID).IntervalBlocks != protocol.Local20BuybackIntervalBlocks {
		t.Fatalf("unexpected local20 interval")
	}

	if err := ValidateBuybackConfig(nil); err == nil {
		t.Fatal("nil config must fail")
	}

	clone := func() *pb.BuybackConfig {
		return proto.Clone(DefaultBuybackConfig(protocol.ProductionChainID)).(*pb.BuybackConfig)
	}

	cases := []struct {
		name    string
		mutate  func(*pb.BuybackConfig)
		wantErr bool
	}{
		{"valid_zero_slippage", func(c *pb.BuybackConfig) { c.MaxSlippageBps = 0 }, false},
		{"valid_max_slippage_1000", func(c *pb.BuybackConfig) { c.MaxSlippageBps = 1000 }, false},
		{"slippage_over_1000", func(c *pb.BuybackConfig) { c.MaxSlippageBps = 1001 }, true},
		{"interval_zero", func(c *pb.BuybackConfig) { c.IntervalBlocks = 0 }, true},
		{"makers_zero", func(c *pb.BuybackConfig) { c.MaxMakersPerExec = 0 }, true},
		{"makers_min_1", func(c *pb.BuybackConfig) { c.MaxMakersPerExec = 1 }, false},
		{"makers_max_64", func(c *pb.BuybackConfig) { c.MaxMakersPerExec = 64 }, false},
		{"makers_over_64", func(c *pb.BuybackConfig) { c.MaxMakersPerExec = 65 }, true},
		{"min_quote_zero", func(c *pb.BuybackConfig) { c.MinQuotePerExec = "0" }, true},
		{"min_quote_leading_zero", func(c *pb.BuybackConfig) { c.MinQuotePerExec = "0100" }, true},
		{"max_lt_min", func(c *pb.BuybackConfig) { c.MinQuotePerExec = "100"; c.MaxQuotePerExec = "99" }, true},
		{"max_eq_min", func(c *pb.BuybackConfig) { c.MinQuotePerExec = "100"; c.MaxQuotePerExec = "100" }, false},
		{"ema_window_zero", func(c *pb.BuybackConfig) { c.EmaWindowBlocks = 0 }, true},
		{"ema_clamp_zero", func(c *pb.BuybackConfig) { c.EmaSampleClampBps = 0 }, true},
		{"ema_clamp_over_limit", func(c *pb.BuybackConfig) { c.EmaSampleClampBps = 5001 }, true},
		{"min_anchor_vol_zero", func(c *pb.BuybackConfig) { c.MinAnchorVolDai = "0" }, true},
		{"min_anchor_samples_zero", func(c *pb.BuybackConfig) { c.MinAnchorSamples = 0 }, true},
	}
	for _, tc := range cases {
		cfg := clone()
		tc.mutate(cfg)
		err := ValidateBuybackConfig(cfg)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err=%v, wantErr=%v", tc.name, err, tc.wantErr)
		}
	}
}

func TestComputeInsuranceTarget(t *testing.T) {
	wad := protocol.OracleWAD
	floor := new(big.Int).Mul(big.NewInt(10_000), wad)              

	                                  
	got := ComputeInsuranceTarget(floor, big.NewInt(1e8), big.NewInt(2e8), new(big.Int).Mul(big.NewInt(1000), wad), 1000)
	if got.Cmp(floor) != 0 {
		t.Fatalf("floor should dominate: got=%s want=%s", got, floor)
	}

	                                                                                               
	oiLong := new(big.Int).Mul(big.NewInt(500), PriceScale)
	oiShort := new(big.Int).Mul(big.NewInt(300), PriceScale)
	mark := new(big.Int).Mul(big.NewInt(60_000), wad)
	want := new(big.Int).Mul(big.NewInt(3_000_000), wad)
	got = ComputeInsuranceTarget(floor, oiLong, oiShort, mark, 1000)
	if got.Cmp(want) != 0 {
		t.Fatalf("oi target mismatch: got=%s want=%s", got, want)
	}

	                                                       
	gotTrunc := ComputeInsuranceTarget(big.NewInt(0), big.NewInt(1), big.NewInt(99_999_999), big.NewInt(10001), 500)
	                                                                                                
	if gotTrunc.Cmp(big.NewInt(500)) != 0 {
		t.Fatalf("truncation mismatch: got=%s want=500", gotTrunc)
	}

	                                                      
	neg := big.NewInt(-100)
	if res := ComputeInsuranceTarget(nil, neg, nil, nil, 1000); res.Sign() != 0 {
		t.Fatalf("expected 0 for nil/neg inputs, got=%s", res)
	}
	if neg.Cmp(big.NewInt(-100)) != 0 {
		t.Fatal("input mutated")
	}
}

func TestSplitNetTakerFee(t *testing.T) {
	tests := []struct {
		name         string
		net          int64
		insBal       int64
		shortfall    int64
		target       int64
		hasValidMark bool
		wantIns      int64
		wantBuy      int64
	}{
		{"zero_net", 0, 0, 0, 100, true, 0, 0},
		{"neg_net", -5, 0, 0, 100, true, 0, 0},
		{"shortfall_overrides_full_waterline", 100, 500, 1, 100, true, 100, 0},
		{"invalid_mark_overrides_full_waterline", 100, 500, 0, 100, false, 100, 0},
		{"at_target_all_buyback", 100, 100, 0, 100, true, 0, 100},
		{"above_target_all_buyback", 101, 200, 0, 100, true, 0, 101},
		{"below_target_odd_1wei_prefers_insurance", 1, 0, 0, 100, true, 1, 0},
		{"below_target_odd_101_prefers_insurance", 101, 0, 0, 100, true, 51, 50},
		{"below_target_even_split", 100, 0, 0, 100, true, 50, 50},
		{"cross_waterline_exact_fill", 100, 95, 0, 100, true, 5, 95},
		{"cross_waterline_odd_gap_4_net_9", 9, 96, 0, 100, true, 4, 5},
		{"cross_waterline_exact_half_equals_gap", 10, 95, 0, 100, true, 5, 5},
		{"cross_waterline_gap_1_net_3", 3, 99, 0, 100, true, 1, 2},
	}

	for _, tc := range tests {
		toIns, toBuy := SplitNetTakerFee(
			big.NewInt(tc.net), big.NewInt(tc.insBal), big.NewInt(tc.shortfall), big.NewInt(tc.target), tc.hasValidMark,
		)
		if toIns.Cmp(big.NewInt(tc.wantIns)) != 0 || toBuy.Cmp(big.NewInt(tc.wantBuy)) != 0 {
			t.Errorf("%s: got=(%s, %s), want=(%d, %d)", tc.name, toIns, toBuy, tc.wantIns, tc.wantBuy)
		}
		if tc.net > 0 {
			sum := new(big.Int).Add(toIns, toBuy)
			if sum.Cmp(big.NewInt(tc.net)) != 0 {
				t.Errorf("%s: conservation violated: %s + %s != %d", tc.name, toIns, toBuy, tc.net)
			}
		}
	}

	                                                
	for _, net := range []int64{1, 2, 3, 7, 10, 99, 100, 101, 1000001} {
		for _, ins := range []int64{0, 1, 50, 95, 99, 100, 150} {
			for _, sf := range []int64{0, 1} {
				for _, validMark := range []bool{false, true} {
					toIns, toBuy := SplitNetTakerFee(big.NewInt(net), big.NewInt(ins), big.NewInt(sf), big.NewInt(100), validMark)
					if toIns.Sign() < 0 || toBuy.Sign() < 0 {
						t.Fatalf("negative split: net=%d ins=%d sf=%d valid=%v => (%s,%s)", net, ins, sf, validMark, toIns, toBuy)
					}
					if new(big.Int).Add(toIns, toBuy).Cmp(big.NewInt(net)) != 0 {
						t.Fatalf("conservation broken: net=%d => (%s,%s)", net, toIns, toBuy)
					}
					if sf == 0 && validMark && ins < 100 && ins+toIns.Int64() > 100 {
						t.Fatalf("overshot target waterline: ins=%d toIns=%s target=100", ins, toIns)
					}
				}
			}
		}
	}
}

func TestUpdateSpotRefEMAAndAntiManipulation(t *testing.T) {
	cfg := DefaultBuybackConfig(protocol.Local20ChainID)
	cfg.EmaWindowBlocks = 3                                                                
	cfg.EmaSampleClampBps = 1000
	cfg.MinAnchorVolDai = "1000000000000000000"         
	cfg.MinAnchorSamples = 2

	state := &pb.BuybackState{}
	wad := protocol.OracleWAD

	                                   
	if _, ok, reason := CheckAnchorReliable(state, cfg); ok || reason != SkipInvalidRefEMA {
		t.Fatalf("cold start without EMA must skip with SkipInvalidRefEMA, got ok=%v reason=%s", ok, reason)
	}

	                                                                   
	if ok := UpdateSpotRefEMA(state, cfg, 10, new(big.Int).Mul(big.NewInt(9999), wad), big.NewInt(1)); ok {
		t.Fatal("1 wei manipulation sample must be rejected")
	}
	if state.SpotRefEmaWad != "" || state.AnchorSampleCount != 0 || state.LastAnchorHeight != 0 {
		t.Fatalf("rejected sample mutated state: %+v", state)
	}

	                               
	justBelow := new(big.Int).Sub(wad, big.NewInt(1))
	if ok := UpdateSpotRefEMA(state, cfg, 11, new(big.Int).Mul(big.NewInt(10), wad), justBelow); ok {
		t.Fatal("below min_anchor_vol_dai must be rejected")
	}

	                                          
	p100 := new(big.Int).Mul(big.NewInt(100), wad)
	if ok := UpdateSpotRefEMA(state, cfg, 12, p100, wad); !ok {
		t.Fatal("first valid sample should succeed")
	}
	if state.SpotRefEmaWad != p100.String() || state.AnchorSampleCount != 1 || state.LastAnchorHeight != 12 {
		t.Fatalf("unexpected state after sample 1: %+v", state)
	}

	                                   
	if _, ok, reason := CheckAnchorReliable(state, cfg); ok || reason != SkipInsufficientSamples {
		t.Fatalf("expected SkipInsufficientSamples, got ok=%v reason=%s", ok, reason)
	}

	                                                                                                                    
	p1000 := new(big.Int).Mul(big.NewInt(1000), wad)
	if ok := UpdateSpotRefEMA(state, cfg, 13, p1000, wad); !ok {
		t.Fatal("second valid sample should succeed")
	}
	p105 := new(big.Int).Mul(big.NewInt(105), wad)
	if state.SpotRefEmaWad != p105.String() || state.AnchorSampleCount != 2 || state.LastAnchorHeight != 13 {
		t.Fatalf("clamped EMA mismatch: got=%s want=%s", state.SpotRefEmaWad, p105)
	}

	                                                
	if ok := UpdateSpotRefEMA(state, cfg, 14, p105, wad); !ok {
		t.Fatal("fixed-point sample should succeed")
	}
	if state.SpotRefEmaWad != p105.String() {
		t.Fatalf("fixed point drifted: got=%s want=%s", state.SpotRefEmaWad, p105)
	}

	                                                                                                                                    
	if ok := UpdateSpotRefEMA(state, cfg, 15, big.NewInt(1), wad); !ok {
		t.Fatal("downside clamped sample should succeed")
	}
	wantDown := mustBig("99750000000000000000")
	if state.SpotRefEmaWad != wantDown.String() {
		t.Fatalf("downside clamped EMA mismatch: got=%s want=%s", state.SpotRefEmaWad, wantDown)
	}

	                                                                                                               
	if ema, ok, reason := CheckAnchorReliable(state, cfg); !ok || reason != "" || ema.Cmp(wantDown) != 0 {
		t.Fatalf("expected reliable once cold-start samples met: ok=%v reason=%s ema=%v", ok, reason, ema)
	}
	cfgDisabled := proto.Clone(cfg).(*pb.BuybackConfig)
	cfgDisabled.Enabled = false
	if _, ok, reason := CheckAnchorReliable(state, cfgDisabled); ok || reason != SkipDisabled {
		t.Fatalf("expected SkipDisabled, got ok=%v reason=%s", ok, reason)
	}
}

func TestPlanPeriodicBuyback(t *testing.T) {
	cfg := DefaultBuybackConfig(protocol.ProductionChainID)
	wad := protocol.OracleWAD
	refEMA := new(big.Int).Mul(big.NewInt(2), wad)                
	state := &pb.BuybackState{
		SpotRefEmaWad:     refEMA.String(),
		LastAnchorHeight:  150000,
		AnchorSampleCount: cfg.MinAnchorSamples,
	}

	                        
	if plan := PlanPeriodicBuyback(mustBig("1000000000000000000000"), cfg, state, 150001); plan.ShouldExec || plan.SkipReason != SkipNotInterval {
		t.Fatalf("non-interval should skip: %+v", plan)
	}
	if plan := PlanPeriodicBuyback(mustBig("1000000000000000000000"), cfg, state, 0); plan.ShouldExec || plan.SkipReason != SkipNotInterval {
		t.Fatalf("height 0 should skip: %+v", plan)
	}

	                                                              
	emptyEMA := proto.Clone(state).(*pb.BuybackState)
	emptyEMA.SpotRefEmaWad = ""
	if plan := PlanPeriodicBuyback(mustBig("1000000000000000000000"), cfg, emptyEMA, 150060); plan.ShouldExec || plan.SkipReason != SkipInvalidRefEMA {
		t.Fatalf("empty EMA should skip: %+v", plan)
	}
	lowSamples := proto.Clone(state).(*pb.BuybackState)
	lowSamples.AnchorSampleCount = cfg.MinAnchorSamples - 1
	if plan := PlanPeriodicBuyback(mustBig("1000000000000000000000"), cfg, lowSamples, 150060); plan.ShouldExec || plan.SkipReason != SkipInsufficientSamples {
		t.Fatalf("insufficient samples should skip: %+v", plan)
	}

	                                               
	if plan := PlanPeriodicBuyback(mustBig("49999999999999999999"), cfg, state, 150060); plan.ShouldExec || plan.SkipReason != SkipBelowMinQuote {
		t.Fatalf("below min quote should skip: %+v", plan)
	}

	                                                                                                                                        
	pool210 := new(big.Int).Mul(big.NewInt(210), wad)
	plan := PlanPeriodicBuyback(pool210, cfg, state, 150060)
	if !plan.ShouldExec || plan.SkipReason != "" {
		t.Fatalf("expected exec: %+v", plan)
	}
	wantLimit := mustBig("2100000000000000000")           
	wantQty := mustBig("10000000000")                                
	if plan.BudgetDAI.Cmp(pool210) != 0 || plan.LimitPrice.Cmp(wantLimit) != 0 || plan.MaxBaseQty.Cmp(wantQty) != 0 || plan.MaxMakers != 64 {
		t.Fatalf("unexpected plan: budget=%s limit=%s qty=%s makers=%d", plan.BudgetDAI, plan.LimitPrice, plan.MaxBaseQty, plan.MaxMakers)
	}

	                                                                                                                                                              
	farHeight := state.LastAnchorHeight + 100020                                                                 
	if ema, ok, reason := CheckAnchorReliable(state, cfg); !ok || reason != "" || ema.Cmp(refEMA) != 0 {
		t.Fatalf("CheckAnchorReliable across +100000 blocks failed: ok=%v reason=%s ema=%v", ok, reason, ema)
	}
	farPlan := PlanPeriodicBuyback(pool210, cfg, state, farHeight)
	if !farPlan.ShouldExec || farPlan.SkipReason != "" || farPlan.LimitPrice.Cmp(wantLimit) != 0 || farPlan.MaxBaseQty.Cmp(wantQty) != 0 {
		t.Fatalf("PlanPeriodicBuyback across +100000 blocks mismatch: %+v", farPlan)
	}

	                                                       
	poolLarge := new(big.Int).Mul(big.NewInt(99999), wad)
	planCapped := PlanPeriodicBuyback(poolLarge, cfg, state, 150060)
	wantCap := mustBig(cfg.MaxQuotePerExec)
	wantCapQty := new(big.Int).Quo(new(big.Int).Mul(wantCap, PriceScale), wantLimit)
	if !planCapped.ShouldExec || planCapped.BudgetDAI.Cmp(wantCap) != 0 || planCapped.MaxBaseQty.Cmp(wantCapQty) != 0 {
		t.Fatalf("capped plan mismatch: %+v", planCapped)
	}
}

func TestBuybackConfigBackwardCompatReservedTag10(t *testing.T) {
	orig := DefaultBuybackConfig(protocol.ProductionChainID)
	orig.MaxMakersPerExec = 42
	raw, err := proto.Marshal(orig)
	if err != nil {
		t.Fatalf("marshal BuybackConfig: %v", err)
	}
	                                                                         
	legacyWire := append([]byte(nil), raw...)
	legacyWire = protowire.AppendTag(legacyWire, 10, protowire.VarintType)
	legacyWire = protowire.AppendVarint(legacyWire, 17280)

	var decoded pb.BuybackConfig
	if err := proto.Unmarshal(legacyWire, &decoded); err != nil {
		t.Fatalf("unmarshal legacy BuybackConfig with tag 10 failed: %v", err)
	}
	if decoded.MaxMakersPerExec != 42 || decoded.IntervalBlocks != orig.IntervalBlocks || decoded.MinAnchorSamples != orig.MinAnchorSamples {
		t.Fatalf("decoded fields corrupted after tag 10: %+v", &decoded)
	}
	if err := ValidateBuybackConfig(&decoded); err != nil {
		t.Fatalf("ValidateBuybackConfig on decoded legacy config failed: %v", err)
	}
}
