package vm

import (
	"bytes"
	"dex/db"
	"dex/future"
	"dex/keys"
	"encoding/binary"
	"fmt"
	"math/big"
	"testing"
)

func seedMediumPositionWithIndex(t *testing.T, sv StateView, pair, id, owner string, side future.Side, qty, margin, entryNotional int64) {
	t.Helper()
	seedFormalPlanAPosition(t, sv, pair, id, owner, side, qty, margin, entryNotional, 0)
	eng := newFutureEngine(sv, 1)
	cfg, err := eng.GetMarketConfig(pair)
	if err != nil {
		t.Fatal(err)
	}
	pos, err := (&svPositionStore{sv: sv}).GetPosition(id)
	if err != nil || pos == nil {
		t.Fatalf("reload position %s: %v", id, err)
	}
	eng.RefreshLiquidationIndex(pos, cfg)
}

func assertOpenOIBalanced(t *testing.T, sv StateView, pair string) (*big.Int, *big.Int) {
	t.Helper()
	longOI, shortOI := new(big.Int), new(big.Int)
	for _, p := range scanOpenPositions(t, sv, pair) {
		q := parseBigOrZero(p.Quantity)
		m := parseBigOrZero(p.Margin)
		if q.Sign() <= 0 || m.Sign() <= 0 {
			t.Fatalf("invalid open position %s: qty=%s margin=%s", p.PositionId, p.Quantity, p.Margin)
		}
		if future.Side(p.Side) == future.Long {
			longOI.Add(longOI, q)
		} else {
			shortOI.Add(shortOI, q)
		}
	}
	if longOI.Cmp(shortOI) != 0 {
		t.Fatalf("open OI mismatch: long=%s short=%s", longOI, shortOI)
	}
	return longOI, shortOI
}

func TestFormalLiquidationMediumInvM1CrossEntryConsistency(t *testing.T) {
	const pair = "BTC_USDT"
	const height uint64 = 100
	scale := future.PriceScale.Int64()

	                                                                                                   
	t.Run("positive_pending_never_delays_vm_liquidation", func(t *testing.T) {
		seed := newMemStateView()
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		mark := big.NewInt(100 * scale)
		seed.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
		seed.Set(keys.KeyFutureSettleMarkPrice(pair), mark.Bytes())
		                                                                                    
		seedMediumPositionWithIndex(t, seed, pair, "L_pos", "alice", future.Long, 10, 51, 10*105*scale)
		seedMediumPositionWithIndex(t, seed, pair, "S_opp", "bob", future.Short, 10, 500, 10*105*scale)
		                                                  
		seedFormalPlanABookOrder(t, seed, pair, "carol", "carol_bid", future.Long, mark, big.NewInt(10), 10, false)
		                                               
		if err := newFutureEngine(seed, 1).SettleFundingRate(pair, -500); err != nil {
			t.Fatal(err)
		}

		sv, _ := newCountingOverlayStateView(seed)
		eng := newFutureEngine(sv, height)
		pos, _ := (&svPositionStore{sv: sv}).GetPosition("L_pos")
		cand, err := previewFutureLiquidationCandidate(eng, pos, mark, 50)
		if err != nil || !cand.shouldLiquidate {
			t.Fatalf("previewFutureLiquidationCandidate delayed by positive pending: cand=%+v err=%v", cand, err)
		}
		res := tryOrderbookLiquidate(sv, pair, height, eng)
		if len(res) != 1 || res[0].PositionID != "L_pos" {
			t.Fatalf("tryOrderbookLiquidate delayed by positive pending: got %+v", res)
		}
		assertStrictConservation(t, seed, sv, height)
		assertOpenOIBalanced(t, sv, pair)
	})

	                                                                                                                         
	t.Run("zero_projected_margin_protection_across_entries", func(t *testing.T) {
		seed := newMemStateView()
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		mark := big.NewInt(100 * scale)
		seed.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
		seed.Set(keys.KeyFutureSettleMarkPrice(pair), mark.Bytes())
		                                                                                                        
		seedMediumPositionWithIndex(t, seed, pair, "L_prof_zero", "alice", future.Long, 10, 10, 10*80*scale)
		seedMediumPositionWithIndex(t, seed, pair, "S_opp", "bob", future.Short, 10, 500, 10*80*scale)
		                                                                                                 
		pKey, _ := db.PriceToKey128(big.NewInt(101 * scale).String())
		idxKey := keys.KeyFutureLiqIndex("long", pair, pKey, "L_prof_zero")
		seed.Set(idxKey, []byte("L_prof_zero"))
		seed.Set(keys.KeyFutureLiqPosRef("L_prof_zero"), []byte(idxKey))
		if err := newFutureEngine(seed, 1).SettleFundingRate(pair, 500); err != nil {
			t.Fatal(err)
		}

		sv, _ := newCountingOverlayStateView(seed)
		                                                                           
		makerSnap := &makerOrderSnapshot{
			owner: "alice", side: int32(future.Short), price: mark, remain: big.NewInt(5), leverage: 10,
		}
		if futureMakerOppositeCloseSolvent(sv, pair, makerSnap, big.NewInt(5), false) {
			t.Fatalf("futureMakerOppositeCloseSolvent must reject zero-projected-margin maker")
		}
		                                                                                                                                 
		eng := newFutureEngine(sv, height)
		_ = tryOrderbookLiquidate(sv, pair, height, eng)
		posAfter, _ := (&svPositionStore{sv: sv}).GetPosition("L_prof_zero")
		if posAfter == nil || posAfter.Margin.Sign() != 0 {
			t.Fatalf("expected tryOrderbookLiquidate to apply funding and drop margin to 0, got pos=%+v", posAfter)
		}
		assertStrictConservation(t, seed, sv, height)
	})
}

func TestFormalLiquidationMediumInvM2FundingUnifiedLiquidationAndConservation(t *testing.T) {
	const pair = "BTC_USDT"
	height := future.DefaultFundingInterval                                      
	scale := future.PriceScale.Int64()

	seed := newMemStateView()
	seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
	mark := big.NewInt(2000 * scale)
	seed.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
	seed.Set(keys.KeyFutureSettleMarkPrice(pair), mark.Bytes())
	                                                                          
	seed.Set(keys.KeyFutureSpotEMA(pair), big.NewInt(2000*scale).Bytes())
	seed.Set(keys.KeyFutureEMA(pair), big.NewInt(2200*scale).Bytes())
	writeFutureEMAHeights(seed, pair, height-1, height-1)
	seed.Set(keys.KeyFutureFundingDue(height, pair), []byte(pair))
	seed.Set(keys.KeyFutureLiqIndexBackfillDone(pair), []byte{1})

	                                                                                                                                                  
	                                                                                                                                       
	seedMediumPositionWithIndex(t, seed, pair, "L_prof_zero", "alice", future.Long, 100, 1100, 100*10*scale)
	if _, hasRef, _ := seed.Get(keys.KeyFutureLiqPosRef("L_prof_zero")); hasRef {
		t.Fatalf("fixture sanity: L_prof_zero must have zero conservative liq price and no liq index entry")
	}
	                                                                                                                                  
	                                                                             
	seedMediumPositionWithIndex(t, seed, pair, "L_ob_liq", "bob", future.Long, 100, 2400, 100*2000*scale)
	seedFormalPlanABookOrder(t, seed, pair, "maker_ob", "ob_bid_1", future.Long, big.NewInt(1995*scale), big.NewInt(100), 10, false)
	                                                                             
	seedMediumPositionWithIndex(t, seed, pair, "S_opp_1", "carol", future.Short, 100, 250_000, 100*10*scale)
	seedMediumPositionWithIndex(t, seed, pair, "S_opp_2", "dave", future.Short, 100, 50_000, 100*2000*scale)

	sv, _ := newCountingOverlayStateView(seed)
	if err := processFutureBlockHooks(sv, height, nil, nil); err != nil {
		t.Fatalf("processFutureBlockHooks(funding block) failed: %v", err)
	}
	assertStrictConservation(t, seed, sv, height)
	longOI, shortOI := assertOpenOIBalanced(t, sv, pair)

	                                                                            
	if p, _ := (&svPositionStore{sv: sv}).GetPosition("L_prof_zero"); p != nil && p.Status == future.StatusOpen {
		t.Fatalf("profitable zero-margin position L_prof_zero must be liquidated, still Open with margin=%s", p.Margin)
	}
	                                                                                       
	if p, _ := (&svPositionStore{sv: sv}).GetPosition("L_ob_liq"); p != nil && p.Status == future.StatusOpen {
		t.Fatalf("L_ob_liq must be liquidated via unified pipeline")
	}
	makerData, exists, _ := sv.Get(keys.KeyFutureOrderState("ob_bid_1"))
	if exists && len(makerData) > 0 {
		t.Fatalf("expected ob_bid_1 to be filled and removed from hot open order state during unified funding liquidation")
	}
	                                                                                                                                   
	if longOI.Cmp(big.NewInt(100)) != 0 || shortOI.Cmp(big.NewInt(100)) != 0 {
		t.Fatalf("expected balanced remaining OI 100/100, got L=%s S=%s", longOI, shortOI)
	}
}

func TestFormalLiquidationMediumInvM3IndexStalenessPrecision(t *testing.T) {
	const pair = "BTC_USDT"
	scale := future.PriceScale.Int64()
	mark := big.NewInt(100 * scale)

	                                                                                                                                               
	seed := newMemStateView()
	seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
	seed.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
	seed.Set(keys.KeyFutureLiqIndexBackfillDone(pair), []byte{1})
	seedMediumPositionWithIndex(t, seed, pair, "small_healthy", "alice", future.Long, 1, 1, 100*scale)

	sv, _ := newCountingOverlayStateView(seed)
	eng := newFutureEngine(sv, 10)
	cfg, _ := eng.GetMarketConfig(pair)
	posStore := &svPositionStore{sv: sv}
	pos, _ := posStore.GetPosition("small_healthy")
	if future.ShouldLiquidatePosition(pos, pos.Margin, mark, cfg.MaintenanceMarginRateOrDefault()) {
		t.Fatalf("fixture sanity: small_healthy must be healthy")
	}
	if future.CalcConservativeLiquidationPrice(pos, pos.Margin, cfg.MaintenanceMarginRateOrDefault()).Cmp(mark) < 0 {
		t.Fatalf("fixture sanity: small_healthy conservative liqPrice must be >= mark to enter at-risk scan")
	}
	stale, err := futureLiquidationIndexEntryStale(sv, pos, cfg)
	if err != nil || stale {
		t.Fatalf("healthy position inside conservative rounding band must not be marked stale: stale=%v err=%v", stale, err)
	}
	cands, trunc, err := collectFutureLiquidationCandidatesWithOptions(posStore, eng, cfg, pair, mark, nil, FutureLiqScanLimit, FutureLiqScanBuffer)
	if err != nil || trunc {
		t.Fatalf("collectFutureLiquidationCandidatesWithOptions failed: trunc=%v err=%v", trunc, err)
	}
	if len(cands) != 1 || cands[0].shouldLiquidate {
		t.Fatalf("expected 1 non-liquidatable candidate, got %+v", cands)
	}
	if sv.pairPosScans != 0 {
		t.Fatalf("healthy rounding-band candidate must NOT trigger full pair scan, got pairPosScans=%d", sv.pairPosScans)
	}
	if len(sv.Diff()) != 0 {
		t.Fatalf("non-stale candidate must not write redundant index refreshes, got %d diff ops", len(sv.Diff()))
	}

	                                                                                                                               
	t.Run("stale_price_ref_triggers_full_repair", func(t *testing.T) {
		sv2, _ := newCountingOverlayStateView(seed)
		oldPK, _ := db.PriceToKey128(big.NewInt(105 * scale).String())
		oldKey := keys.KeyFutureLiqIndex("long", pair, oldPK, "small_healthy")
		sv2.Set(oldKey, []byte("small_healthy"))
		sv2.Set(keys.KeyFutureLiqPosRef("small_healthy"), []byte(oldKey))

		eng2 := newFutureEngine(sv2, 10)
		ps2 := &svPositionStore{sv: sv2}
		p2, _ := ps2.GetPosition("small_healthy")
		st, err := futureLiquidationIndexEntryStale(sv2, p2, cfg)
		if err != nil || !st {
			t.Fatalf("expected stale=true for wrong price ref, got stale=%v err=%v", st, err)
		}
		if _, _, err := collectFutureLiquidationCandidatesWithOptions(ps2, eng2, cfg, pair, mark, nil, FutureLiqScanLimit, FutureLiqScanBuffer); err != nil {
			t.Fatal(err)
		}
		if sv2.pairPosScans == 0 {
			t.Fatalf("truly stale index entry must trigger full-scan repair")
		}
		stAfter, err := futureLiquidationIndexEntryStale(sv2, p2, cfg)
		if err != nil || stAfter {
			t.Fatalf("expected index repaired after full scan, got stale=%v err=%v", stAfter, err)
		}
	})

	t.Run("missing_ref_and_lingering_zero_liq_ref", func(t *testing.T) {
		sv3, _ := newCountingOverlayStateView(seed)
		sv3.Del(keys.KeyFutureLiqPosRef("small_healthy"))
		p3, _ := (&svPositionStore{sv: sv3}).GetPosition("small_healthy")
		if st, err := futureLiquidationIndexEntryStale(sv3, p3, cfg); err != nil || !st {
			t.Fatalf("expected stale=true for missing ref, got stale=%v err=%v", st, err)
		}

		                                                                                                           
		seed4 := newMemStateView()
		seed4.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		seedFormalPlanAPosition(t, seed4, pair, "over_col", "bob", future.Long, 1, 200, 100*scale, 0)
		staleKey := keys.KeyFutureLiqIndex("long", pair, "0000000000000000000000000000000000000000000000000000000000000001", "over_col")
		seed4.Set(keys.KeyFutureLiqPosRef("over_col"), []byte(staleKey))
		p4, _ := (&svPositionStore{sv: seed4}).GetPosition("over_col")
		if future.CalcConservativeLiquidationPrice(p4, p4.Margin, cfg.MaintenanceMarginRateOrDefault()).Sign() != 0 {
			t.Fatalf("fixture sanity: expected zero conservative liq price")
		}
		if st, err := futureLiquidationIndexEntryStale(seed4, p4, cfg); err != nil || !st {
			t.Fatalf("expected stale=true for lingering ref on zero-liq-price position, got stale=%v err=%v", st, err)
		}
	})
}

func TestFormalLiquidationMediumInvM4CrossBlockContinuationAndTermination(t *testing.T) {
	const pair = "BTC_USDT"
	scale := future.PriceScale.Int64()
	mark := big.NewInt(90 * scale)

	                                                                           
	for _, tc := range []struct {
		name     string
		count    int
		wantCont bool
	}{
		{"limit_minus_1", 1, false},
		{"exact_limit", 2, false},
		{"limit_plus_1", 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seed := newMemStateView()
			seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
			seed.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
			seed.Set(keys.KeyFutureLiqIndexBackfillDone(pair), []byte{1})
			for i := 0; i < tc.count; i++ {
				seedMediumPositionWithIndex(t, seed, pair, fmt.Sprintf("L_%02d", i), fmt.Sprintf("uL_%02d", i), future.Long, 5, 10, 5*100*scale)
				seedMediumPositionWithIndex(t, seed, pair, fmt.Sprintf("S_%02d", i), fmt.Sprintf("uS_%02d", i), future.Short, 5, 500, 5*100*scale)
			}
			sv, _ := newCountingOverlayStateView(seed)
			cont, err := checkFutureLiquidationsWithOptions(sv, pair, 100, nil, nil, 2, 0)
			if err != nil {
				t.Fatalf("checkFutureLiquidationsWithOptions: %v", err)
			}
			if cont != tc.wantCont {
				t.Fatalf("count=%d (limit=2): got needsContinue=%v want %v", tc.count, cont, tc.wantCont)
			}
			assertStrictConservation(t, seed, sv, 100)
			assertOpenOIBalanced(t, sv, pair)
		})
	}

	                                                                                            
	t.Run("all_healthy_overflow_never_continues", func(t *testing.T) {
		seed := newMemStateView()
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		m100 := big.NewInt(100 * scale)
		seed.Set(keys.KeyFutureMarkPrice(pair), m100.Bytes())
		seed.Set(keys.KeyFutureLiqIndexBackfillDone(pair), []byte{1})
		for i := 0; i < 3; i++ {
			seedMediumPositionWithIndex(t, seed, pair, fmt.Sprintf("HL_%d", i), fmt.Sprintf("uHL_%d", i), future.Long, 1, 1, 100*scale)
			seedMediumPositionWithIndex(t, seed, pair, fmt.Sprintf("HS_%d", i), fmt.Sprintf("uHS_%d", i), future.Short, 1, 100, 100*scale)
		}
		sv, _ := newCountingOverlayStateView(seed)
		cont, err := checkFutureLiquidationsWithOptions(sv, pair, 100, nil, nil, 2, 0)
		if err != nil {
			t.Fatal(err)
		}
		if cont {
			t.Fatalf("all-healthy rounding-band overflow must return needsContinue=false")
		}
	})

	                                                                                                                       
	                                                                                                                             
	t.Run("multi_block_no_trade_continuation_terminates", func(t *testing.T) {
		const total = FutureLiqScanLimit + 5
		seed := newMemStateView()
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		seed.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
		seed.Set(keys.KeyFutureSpotEMA(pair), mark.Bytes())
		seed.Set(keys.KeyFutureEMA(pair), mark.Bytes())
		seed.Set(keys.KeyFutureLastPrice(pair), mark.Bytes())
		writeFutureEMAHeights(seed, pair, 100, 100)
		fh := make([]byte, 8)
		binary.BigEndian.PutUint64(fh, 99)
		seed.Set(keys.KeyFutureFundingHeight(pair), fh)
		seed.Set(keys.KeyFutureLiqIndexBackfillDone(pair), []byte{1})

		engSeed := newFutureEngine(seed, 1)
		cfg, _ := engSeed.GetMarketConfig(pair)
		psSeed := &svPositionStore{sv: seed}
		                                                   
		seedFormalPlanAPosition(t, seed, pair, "BS_BIG", "uBS_big", future.Short, int64(5*total), int64(500*total), int64(5*total)*100*scale, 0)
		if pBig, _ := psSeed.GetPosition("BS_BIG"); pBig != nil {
			engSeed.RefreshLiquidationIndex(pBig, cfg)
		}
		for i := 0; i < total; i++ {
			id := fmt.Sprintf("BL_%05d", i)
			seedFormalPlanAPosition(t, seed, pair, id, fmt.Sprintf("uBL_%05d", i), future.Long, 5, 10, 5*100*scale, 0)
			if p, _ := psSeed.GetPosition(id); p != nil {
				engSeed.RefreshLiquidationIndex(p, cfg)
			}
		}

		                                                                                               
		snap100 := snapshotMapFromSV(seed)
		sv1 := newMemStateView()
		for k, v := range snap100 {
			sv1.Set(k, v)
		}
		if err := processFutureBlockHooks(sv1, 100, nil, map[string]bool{pair: true}); err != nil {
			t.Fatalf("block 100 hooks failed: %v", err)
		}
		read100 := func(k string) ([]byte, error) {
			if v, ok := snap100[k]; ok {
				return append([]byte(nil), v...), nil
			}
			return nil, nil
		}
		AuditGlobalConservationDiff(sv1.Diff(), 100, read100)
		l1, s1 := assertOpenOIBalanced(t, sv1, pair)
		if l1.Cmp(big.NewInt(25)) != 0 || s1.Cmp(big.NewInt(25)) != 0 {
			t.Fatalf("after block 100 expected remaining OI 25/25 (5 positions), got L=%s S=%s", l1, s1)
		}
		if _, dueExists, _ := sv1.Get(keys.KeyFutureLiqDue(101, pair)); !dueExists {
			t.Fatalf("expected KeyFutureLiqDue(101, %s) scheduled after truncated batch", pair)
		}

		                                                                                                                              
		snap101 := snapshotMapFromSV(sv1)
		sv2 := newMemStateView()
		for k, v := range snap101 {
			sv2.Set(k, v)
		}
		if err := processFutureBlockHooks(sv2, 101, nil, nil); err != nil {
			t.Fatalf("block 101 continuation hooks failed: %v", err)
		}
		read101 := func(k string) ([]byte, error) {
			if v, ok := snap101[k]; ok {
				return append([]byte(nil), v...), nil
			}
			return nil, nil
		}
		AuditGlobalConservationDiff(sv2.Diff(), 101, read101)
		l2, s2 := assertOpenOIBalanced(t, sv2, pair)
		if l2.Sign() != 0 || s2.Sign() != 0 {
			t.Fatalf("after block 101 continuation expected 0/0 OI, got L=%s S=%s", l2, s2)
		}
		if _, oldDue, _ := sv2.Get(keys.KeyFutureLiqDue(101, pair)); oldDue {
			t.Fatalf("KeyFutureLiqDue(101) must be deleted after consumption")
		}
		if _, nextDue, _ := sv2.Get(keys.KeyFutureLiqDue(102, pair)); nextDue {
			t.Fatalf("KeyFutureLiqDue(102) must NOT be scheduled after all liquidations drained")
		}
	})
}

func TestFormalLiquidationMediumInvM5MarkPriceSingleSideStaleTimeout(t *testing.T) {
	const pair = "BTC_USDT"
	scale := future.PriceScale.Int64()

	                                                                                       
	t.Run("upgrade_grace_and_exact_20_block_timeout", func(t *testing.T) {
		sv := newMemStateView()
		sv.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		spotInit := big.NewInt(100 * scale)
		futInit := big.NewInt(120 * scale)
		markInit := big.NewInt(100 * scale)
		sv.Set(keys.KeyFutureSpotEMA(pair), spotInit.Bytes())
		sv.Set(keys.KeyFutureEMA(pair), futInit.Bytes())
		sv.Set(keys.KeyFutureMarkPrice(pair), markInit.Bytes())
		sv.Set(keys.KeyFutureLastPrice(pair), big.NewInt(150*scale).Bytes())

		                                                                                                             
		if _, err := updateMarkPriceEMAAtHeight(sv, pair, 100, false, true); err != nil {
			t.Fatal(err)
		}
		spotH, futH, exists, err := readFutureEMAHeightsChecked(sv, pair)
		if err != nil || !exists || spotH != 100 || futH != 100 {
			t.Fatalf("expected upgrade grace heights (100,100), got (%d,%d) exists=%v err=%v", spotH, futH, exists, err)
		}
		mark100 := readPosBig(sv, keys.KeyFutureMarkPrice(pair))
		if mark100.Cmp(spotInit) != 0 {
			t.Fatalf("at H=100 fresh median expected 100e8, got %s", mark100)
		}

		                                                                                       
		if _, err := updateMarkPriceEMAAtHeight(sv, pair, 119, false, true); err != nil {
			t.Fatal(err)
		}
		mark119 := readPosBig(sv, keys.KeyFutureMarkPrice(pair))
		if mark119.Cmp(spotInit) != 0 {
			t.Fatalf("at H=119 (<20 stale boundary) expected median 100e8, got %s", mark119)
		}

		                                                                                                                               
		spotBytesBefore, _, _ := sv.Get(keys.KeyFutureSpotEMA(pair))
		changed, err := updateMarkPriceEMAAtHeight(sv, pair, 120, false, true)
		if err != nil || !changed {
			t.Fatalf("at H=120 expected stale fallback mark change, got changed=%v err=%v", changed, err)
		}
		futEMA120 := readPosBig(sv, keys.KeyFutureEMA(pair))
		wantMark120 := future.CalcEMA(mark119, futEMA120, future.DefaultEMAWindow)
		gotMark120 := readPosBig(sv, keys.KeyFutureMarkPrice(pair))
		if gotMark120.Cmp(wantMark120) != 0 {
			t.Fatalf("at H=120 expected CalcEMA(lastMark, futEMA, 20)=%s, got %s", wantMark120, gotMark120)
		}
		spotBytesAfter, _, _ := sv.Get(keys.KeyFutureSpotEMA(pair))
		if !bytes.Equal(spotBytesBefore, spotBytesAfter) {
			t.Fatalf("idle spotEMA bytes must never be mutated on stale fallback")
		}
	})

	                                                                                        
	t.Run("due_block_without_trades_advances_stale_mark", func(t *testing.T) {
		seed := newMemStateView()
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		spotInit := big.NewInt(100 * scale)
		futActive := big.NewInt(150 * scale)
		markInit := big.NewInt(100 * scale)
		seed.Set(keys.KeyFutureSpotEMA(pair), spotInit.Bytes())
		seed.Set(keys.KeyFutureEMA(pair), futActive.Bytes())
		seed.Set(keys.KeyFutureMarkPrice(pair), markInit.Bytes())
		seed.Set(keys.KeyFutureSettleMarkPrice(pair), markInit.Bytes())
		writeFutureEMAHeights(seed, pair, 100, 118)                                         
		fh := make([]byte, 8)
		binary.BigEndian.PutUint64(fh, 110)
		seed.Set(keys.KeyFutureFundingHeight(pair), fh)
		seed.Set(keys.KeyFutureFundingDue(120, pair), []byte(pair))

		sv, _ := newCountingOverlayStateView(seed)
		if err := processFutureBlockHooks(sv, 120, nil, nil); err != nil {
			t.Fatalf("processFutureBlockHooks(st.due only) failed: %v", err)
		}
		wantMark := future.CalcEMA(markInit, futActive, future.DefaultEMAWindow)
		gotMark := readPosBig(sv, keys.KeyFutureMarkPrice(pair))
		if gotMark.Cmp(wantMark) != 0 {
			t.Fatalf("st.due block without trades must advance stale mark to %s, got %s", wantMark, gotMark)
		}
		spotAfter, _, _ := sv.Get(keys.KeyFutureSpotEMA(pair))
		if !bytes.Equal(spotInit.Bytes(), spotAfter) {
			t.Fatalf("idle spotEMA must stay unchanged on st.due block")
		}
	})
}

func TestFormalLiquidationMediumInvM6AtomicRollbackOnCorruptEMAHeights(t *testing.T) {
	const pair = "BTC_USDT"
	const height uint64 = 100
	scale := future.PriceScale.Int64()

	                                                                                                                 
	t.Run("corrupt_ema_heights_length_reverts_atomically", func(t *testing.T) {
		seed := newMemStateView()
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		seed.Set(keys.KeyFutureMarkPrice(pair), big.NewInt(100*scale).Bytes())
		seed.Set(keys.KeyFutureSpotEMA(pair), big.NewInt(100*scale).Bytes())
		seed.Set(keys.KeyFutureEMA(pair), big.NewInt(100*scale).Bytes())
		seed.Set(keys.KeyFutureLastPrice(pair), big.NewInt(110*scale).Bytes())
		seed.Set(keys.KeyFutureFundingDue(height, pair), []byte(pair))
		seed.Set(keys.KeyFutureLiqDue(height, pair), []byte(pair))
		seed.Set(keys.KeyFutureEMAHeights(pair), []byte{1, 2, 3, 4, 5, 6, 7})                

		sv, _ := newCountingOverlayStateView(seed)
		before := snapshotMapFromSV(sv)
		if err := processFutureBlockHooks(sv, height, nil, map[string]bool{pair: true}); err == nil {
			t.Fatalf("expected corrupt 7-byte KeyFutureEMAHeights to fail closed")
		}
		after := snapshotMapFromSV(sv)
		if len(before) != len(after) || len(sv.Diff()) != 0 {
			t.Fatalf("expected full atomic rollback on corrupt EMA heights, diffLen=%d", len(sv.Diff()))
		}
		if _, dueStill, _ := sv.Get(keys.KeyFutureFundingDue(height, pair)); !dueStill {
			t.Fatalf("rollback must restore deleted KeyFutureFundingDue")
		}
		if _, liqStill, _ := sv.Get(keys.KeyFutureLiqDue(height, pair)); !liqStill {
			t.Fatalf("rollback must restore deleted KeyFutureLiqDue")
		}
		assertStrictConservation(t, seed, sv, height)
	})

	                                                                                     
	t.Run("ema_heights_read_error_reverts_atomically", func(t *testing.T) {
		seed := newMemStateView()
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		seed.Set(keys.KeyFutureMarkPrice(pair), big.NewInt(100*scale).Bytes())
		seed.Set(keys.KeyFutureLastPrice(pair), big.NewInt(110*scale).Bytes())
		seed.Set(keys.KeyFutureFundingDue(height, pair), []byte(pair))

		sv, _ := newCountingOverlayStateView(seed)
		wrapped := &failOnKeyGetSV{StateView: sv, failKey: keys.KeyFutureEMAHeights(pair)}
		if err := processFutureBlockHooks(wrapped, height, nil, map[string]bool{pair: true}); err == nil {
			t.Fatalf("expected read error on KeyFutureEMAHeights to abort hooks")
		}
		if len(sv.Diff()) != 0 {
			t.Fatalf("expected 0 diff ops after atomic rollback, got %d", len(sv.Diff()))
		}
		assertStrictConservation(t, seed, sv, height)
	})
}
