package vm

import (
	"bytes"
	"dex/db"
	"dex/future"
	"dex/keys"
	"dex/pb"
	"fmt"
	"math/big"
	"testing"

	"google.golang.org/protobuf/proto"
)

func seedFormalPlanAPosition(t *testing.T, sv StateView, pair, id, owner string, side future.Side, qty, margin, entryNotional, pnlRem int64) {
	t.Helper()
	q := big.NewInt(qty)
	m := big.NewInt(margin)
	n := big.NewInt(entryNotional)
	ep := new(big.Int).Quo(n, q)
	pos := &pb.FuturePositionState{
		PositionId:             id,
		Owner:                  owner,
		Pair:                   pair,
		Side:                   int32(side),
		EntryPrice:             ep.String(),
		EntryNotionalNumerator: n.String(),
		Quantity:               q.String(),
		Margin:                 m.String(),
		MarginBasisAmount:      m.String(),
		MarginBasisClosed:      "0",
		Status:                 int32(future.StatusOpen),
		OpenHeight:             1,
		ClosePnlRemainder:      big.NewInt(pnlRem).String(),
	}
	writeFuturePosition(t, sv, pos)
}

func seedFormalPlanABookOrder(t *testing.T, sv StateView, pair, owner, orderID string, side future.Side, price, qty *big.Int, lev uint64, isClose bool) {
	t.Helper()
	obSide := pb.OrderSide_BUY
	if side == future.Short {
		obSide = pb.OrderSide_SELL
	}
	st := &pb.FutureOrderState{
		OrderId:      orderID,
		Owner:        owner,
		OwnerAddress: owner,
		Pair:         pair,
		Side:         int32(side),
		Price:        price.String(),
		Amount:       qty.String(),
		FilledBase:   "0",
		FilledQuote:  "0",
		Leverage:     lev,
		IsClose:      isClose,
		Status:       pb.FutureOrderStatus_FUTURE_ORDER_OPEN,
		CreateHeight: 1,
	}
	writeFutureOrderState(t, sv, st)
	if !isClose {
		req := future.CalcRequiredMargin(qty, price, lev)
		giveBalance(t, sv, owner, "USDT", new(big.Int).Mul(req, big.NewInt(2)))
		reserveFutureOrderMarginForTest(t, sv, owner, "USDT", orderID, req)
	}
	pk, err := db.PriceToKey128(price.String())
	if err != nil {
		t.Fatalf("PriceToKey128(%s): %v", price, err)
	}
	data, err := proto.Marshal(st)
	if err != nil {
		t.Fatalf("marshal order %s: %v", orderID, err)
	}
	sv.Set(keys.KeyFutureOrderPriceIndex(pair, obSide, false, pk, orderID), data)
}

func assertStrictConservation(t *testing.T, base StateView, work StateView, height uint64) {
	t.Helper()
	baseMap := make(map[string][]byte)
	for _, op := range base.Diff() {
		if !op.Del {
			baseMap[op.Key] = append([]byte(nil), op.Value...)
		}
	}
	readBase := func(k string) ([]byte, error) {
		if v, ok := baseMap[k]; ok {
			return append([]byte(nil), v...), nil
		}
		return nil, nil
	}
	AuditGlobalConservationDiff(work.Diff(), height, readBase)
}

func snapshotMapFromSV(sv StateView) map[string][]byte {
	out := make(map[string][]byte)
	for _, op := range sv.Diff() {
		if !op.Del {
			out[op.Key] = append([]byte(nil), op.Value...)
		}
	}
	return out
}

func TestFormalLiquidationPlanAOrderbookLimitAndPartialRollback(t *testing.T) {
	const pair = "BTC_USDT"
	const height uint64 = 100
	scale := future.PriceScale.Int64()

	                                                                                            
	                                                                                                        
	t.Run("bankrupt_limit_blocks_fishing_bid", func(t *testing.T) {
		seed := newMemStateView()
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		mark := big.NewInt(94 * scale)
		seed.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
		seedFormalPlanAPosition(t, seed, pair, "liq_long", "alice", future.Long, 10, 50, 10*100*scale, 0)
		seedFormalPlanAPosition(t, seed, pair, "opp_short", "carol", future.Short, 10, 200, 10*100*scale, 0)
		seedFormalPlanABookOrder(t, seed, pair, "fisher", "fish_bid", future.Long, big.NewInt(92*scale), big.NewInt(10), 10, false)

		sv, _ := newCountingOverlayStateView(seed)
		if err := checkFutureLiquidations(sv, pair, height); err != nil {
			t.Fatalf("checkFutureLiquidations failed: %v", err)
		}
		assertStrictConservation(t, seed, sv, height)

		                                          
		fishData, exists, _ := sv.Get(keys.KeyFutureOrderState("fish_bid"))
		if !exists {
			t.Fatalf("fishing order should remain OPEN")
		}
		var fish pb.FutureOrderState
		if err := proto.Unmarshal(fishData, &fish); err != nil {
			t.Fatal(err)
		}
		if fish.Status != pb.FutureOrderStatus_FUTURE_ORDER_OPEN || fish.FilledBase != "0" {
			t.Fatalf("fishing bid below P_bankrupt must not fill: status=%v filled=%s", fish.Status, fish.FilledBase)
		}
		                                          
		if open := scanOpenPositions(t, sv, pair); len(open) != 0 {
			t.Fatalf("expected 0 open positions after Plan A batch close, got %d", len(open))
		}
	})

	                                                                                
	                                                                           
	                                                                                                                           
	                                                                                             
	t.Run("partial_fill_1raw_bankrupt_rolls_back_to_batch", func(t *testing.T) {
		seed := newMemStateView()
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		mark := big.NewInt(99 * scale)
		seed.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
		seedFormalPlanAPosition(t, seed, pair, "p_3b", "alice", future.Long, 3, 2, 3*100*scale, -60_000_000)
		seedFormalPlanAPosition(t, seed, pair, "opp_s", "carol", future.Short, 3, 200, 3*100*scale, 0)
		pbPrice := big.NewInt(9_953_333_334)
		seedFormalPlanABookOrder(t, seed, pair, "maker1", "m_bid_1", future.Long, pbPrice, big.NewInt(1), 2, false)

		sv, _ := newCountingOverlayStateView(seed)
		if err := checkFutureLiquidations(sv, pair, height); err != nil {
			t.Fatalf("checkFutureLiquidations failed: %v", err)
		}
		assertStrictConservation(t, seed, sv, height)

		                                                                                                     
		mData, exists, _ := sv.Get(keys.KeyFutureOrderState("m_bid_1"))
		if !exists {
			t.Fatalf("partial 1-raw maker order should be rolled back and stay OPEN")
		}
		var mOrder pb.FutureOrderState
		_ = proto.Unmarshal(mData, &mOrder)
		if mOrder.Status != pb.FutureOrderStatus_FUTURE_ORDER_OPEN || mOrder.FilledBase != "0" {
			t.Fatalf("expected rolled-back maker order OPEN/0 filled, got status=%v filled=%s", mOrder.Status, mOrder.FilledBase)
		}
		if open := scanOpenPositions(t, sv, pair); len(open) != 0 {
			t.Fatalf("expected 0 open positions after batch fallback, got %d", len(open))
		}
	})
}

func TestFormalLiquidationPlanALoop1RescueAndFundingRecheck(t *testing.T) {
	const pair = "BTC_USDT"
	const height uint64 = 100
	scale := future.PriceScale.Int64()

	                                                                                 
	t.Run("self_topup_rescues_and_skips_loop2", func(t *testing.T) {
		seed := newMemStateView()
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		mark := big.NewInt(96 * scale)
		seed.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
		                                                                                                                           
		                                                                             
		                                                                                                                                                  
		seedFormalPlanAPosition(t, seed, pair, "rescue_l", "alice", future.Long, 10, 42, 10*100*scale, 0)
		seedFormalPlanAPosition(t, seed, pair, "opp_s", "bob", future.Short, 10, 200, 10*100*scale, 0)
		seedFormalPlanABookOrder(t, seed, pair, "alice", "alice_self_bid", future.Long, big.NewInt(96*scale), big.NewInt(10), 10, false)

		sv, _ := newCountingOverlayStateView(seed)
		if err := checkFutureLiquidations(sv, pair, height); err != nil {
			t.Fatalf("checkFutureLiquidations failed: %v", err)
		}
		assertStrictConservation(t, seed, sv, height)

		posStore := &svPositionStore{sv: sv}
		p, err := posStore.GetPosition("rescue_l")
		if err != nil || p == nil || p.Status != future.StatusOpen {
			t.Fatalf("rescued position must remain StatusOpen, got pos=%+v err=%v", p, err)
		}
		if p.Margin.Cmp(big.NewInt(42)) <= 0 {
			t.Fatalf("expected margin increased by self topup, got %s", p.Margin)
		}
	})

	                                                                                                      
	t.Run("vm_bidirectional_joint_budget_conservation", func(t *testing.T) {
		seed := newMemStateView()
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		mark := big.NewInt(100 * scale)
		seed.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
		seedFormalPlanAPosition(t, seed, pair, "Liq_L", "u_ll", future.Long, 5, 10, 5*140*scale, 0)
		seedFormalPlanAPosition(t, seed, pair, "Open_L", "u_ol", future.Long, 5, 100, 5*60*scale, 0)
		seedFormalPlanAPosition(t, seed, pair, "H_L", "u_hl", future.Long, 5, 200, 5*102*scale, 0)
		seedFormalPlanAPosition(t, seed, pair, "Liq_S", "u_ls", future.Short, 5, 100, 5*60*scale, 0)
		seedFormalPlanAPosition(t, seed, pair, "S_degen", "u_sd", future.Short, 5, 5, 5*102*scale, 0)
		seedFormalPlanAPosition(t, seed, pair, "S_whale", "u_sw", future.Short, 5, 10000, 5*140*scale, 0)

		sv, _ := newCountingOverlayStateView(seed)
		if err := checkFutureLiquidations(sv, pair, height); err != nil {
			t.Fatalf("checkFutureLiquidations failed: %v", err)
		}
		assertStrictConservation(t, seed, sv, height)

		insStore := &svInsuranceFund{sv: sv}
		insBal, _ := insStore.GetBalance(pair)
		sfBal, _ := insStore.GetShortfall(pair)
		if insBal.Cmp(big.NewInt(110)) != 0 || sfBal.Cmp(big.NewInt(80)) != 0 {
			t.Fatalf("VM joint budget mismatch: ins=%s sf=%s (want 110/80)", insBal, sfBal)
		}
	})
}

func TestFormalLiquidationPlanANormalTradeBankruptBlocking(t *testing.T) {
	const pair = "BTC_USDT"
	const height uint64 = 100
	scale := future.PriceScale.Int64()

	                                                                          
	t.Run("bankrupt_taker_close_rejected_atomically", func(t *testing.T) {
		seed := newMemStateView()
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		seed.Set(keys.KeyFutureMarkPrice(pair), big.NewInt(80*scale).Bytes())
		seedFormalPlanAPosition(t, seed, pair, "bk_long", "alice", future.Long, 5, 10, 5*100*scale, 0)                        
		seedFormalPlanABookOrder(t, seed, pair, "bob", "bob_bid", future.Long, big.NewInt(80*scale), big.NewInt(5), 10, false)

		sv, _ := newCountingOverlayStateView(seed)
		fme := NewFutureMatchEngine(sv, height)
		base := &pb.BaseMessage{TxId: "tx_bk_close", FromAddress: "alice", ExecutedHeight: height}
		if _, err := fme.CloseOrder("alice", pair, "USDT", future.Short, big.NewInt(5), big.NewInt(80*scale), 10, false, 0, "bk_long", base); err == nil {
			t.Fatalf("expected bankrupt taker CloseOrder to be rejected")
		}
		if len(sv.Diff()) != 0 {
			t.Fatalf("expected atomic rollback with 0 diff ops, got %d", len(sv.Diff()))
		}
	})

	                                                                                                                
	                                                                              
	t.Run("funding_bankrupt_maker_skipped_by_precheck", func(t *testing.T) {
		seed := newMemStateView()
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		mark := big.NewInt(100 * scale)
		seed.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
		seed.Set(keys.KeyFutureSettleMarkPrice(pair), mark.Bytes())
		                                                                                                                                                  
		seedEng := newFutureEngine(seed, 1)
		if err := seedEng.SettleFundingRate(pair, -1000); err != nil {                              
			t.Fatalf("SettleFundingRate: %v", err)
		}
		                                                                                                                       
		                                                                                                                                            
		seedFormalPlanAPosition(t, seed, pair, "maker_a_short", "maker_a", future.Short, 5, 10, 5*100*scale, 0)
		seedFormalPlanABookOrder(t, seed, pair, "maker_a", "order_bad_maker", future.Long, big.NewInt(101*scale), big.NewInt(5), 10, false)
		                                                                  
		seedFormalPlanABookOrder(t, seed, pair, "maker_b", "order_good_maker", future.Long, big.NewInt(100*scale), big.NewInt(5), 10, false)
		                          
		giveBalance(t, seed, "taker", "USDT", big.NewInt(10_000))
		takerReq := future.CalcRequiredMargin(big.NewInt(5), big.NewInt(100*scale), 10)

		sv, _ := newCountingOverlayStateView(seed)
		                                                                                                    
		if err := NewLedger(sv).Move(MoveRequest{
			Account: "taker", Token: "USDT", Amount: takerReq,
			From: BucketAvailable, To: BucketMargin, Reason: "test_open", Height: height, Ref: "tx_taker",
		}); err != nil {
			t.Fatal(err)
		}
		fme := NewFutureMatchEngine(sv, height)
		base := &pb.BaseMessage{TxId: "tx_taker", FromAddress: "taker", ExecutedHeight: height}
		res, err := fme.OpenOrder("taker", pair, "USDT", future.Short, big.NewInt(5), big.NewInt(99*scale), 10, false, 0, takerReq, base)
		if err != nil {
			t.Fatalf("normal taker must not be blocked by funding-bankrupt maker: %v", err)
		}
		if res.MatchedQty.Cmp(big.NewInt(5)) != 0 {
			t.Fatalf("expected full fill against healthy maker B, got matched=%s", res.MatchedQty)
		}
		assertStrictConservation(t, seed, sv, height)
		                                               
		badData, exists, _ := sv.Get(keys.KeyFutureOrderState("order_bad_maker"))
		if !exists {
			t.Fatalf("bad maker order should remain untouched")
		}
		var badOrder pb.FutureOrderState
		_ = proto.Unmarshal(badData, &badOrder)
		if badOrder.FilledBase != "0" {
			t.Fatalf("funding-bankrupt maker must be skipped, got filled=%s", badOrder.FilledBase)
		}
	})
}

type failOnKeyGetSV struct {
	StateView
	failKey string
}

func (f *failOnKeyGetSV) Get(key string) ([]byte, bool, error) {
	if key == f.failKey {
		return nil, false, fmt.Errorf("injected storage error on %s", key)
	}
	return f.StateView.Get(key)
}

func TestFormalLiquidationPlanAAtomicHookRollback(t *testing.T) {
	const pair = "BTC_USDT"
	const height uint64 = 100
	scale := future.PriceScale.Int64()

	seed := newMemStateView()
	seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
	seed.Set(keys.KeyFutureMarkPrice(pair), big.NewInt(80*scale).Bytes())
	seedFormalPlanAPosition(t, seed, pair, "liq_l", "alice", future.Long, 5, 10, 5*100*scale, 0)
	seedFormalPlanAPosition(t, seed, pair, "opp_s", "bob", future.Short, 5, 200, 5*100*scale, 0)

	sv, _ := newCountingOverlayStateView(seed)
	before := snapshotMapFromSV(sv)
	wrapped := &failOnKeyGetSV{StateView: sv, failKey: keys.KeyFutureInsuranceFund(pair)}
	if err := checkFutureLiquidations(wrapped, pair, height); err == nil {
		t.Fatalf("expected injected insurance read error to abort checkFutureLiquidations")
	}
	after := snapshotMapFromSV(sv)
	if len(before) != len(after) {
		t.Fatalf("atomic rollback key count mismatch: before=%d after=%d", len(before), len(after))
	}
	for k, v := range before {
		if !bytes.Equal(v, after[k]) {
			t.Fatalf("atomic rollback byte mismatch on key %s", k)
		}
	}
}
