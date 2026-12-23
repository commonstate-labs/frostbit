package future

import (
	"dex/protocol"
	"math/big"
	"testing"
)

func newMultiPosTestEngine(maxLev uint64, mmBps uint64) (*Engine, *mockPositionStore, *mockInsuranceFund, *mockBalanceAccessor, *mockMarkPrice, *mockCumulativeFunding) {
	eng, ps, ins, ba, mp, cf := newTestEngineFull()
	eng.SetMultiPositionMode(true)
	eng.RegisterMarket(&MarketConfig{
		Pair:                     "TSLA_DAI",
		BaseToken:                "TSLA",
		QuoteToken:               "DAI",
		MaxLeverage:              maxLev,
		MaintenanceMarginRateBps: mmBps,
	})
	mp.prices["TSLA_DAI"] = big.NewInt(400 * 1e8)
	return eng, ps, ins, ba, mp, cf
}

func TestMultiPositionIsolatedAndFundingErosionDoesNotBlockNewPosition(t *testing.T) {
	eng, ps, ins, ba, mp, _ := newMultiPosTestEngine(10, 500)
	pair := "TSLA_DAI"
	price := big.NewInt(400 * 1e8)
	qty := big.NewInt(10 * 1e8)                         
	margin5x := CalcRequiredMargin(qty, price, 5)
	ins.balances[pair] = big.NewInt(1_000_000 * 1e8)

	                                
	p1ID, err := eng.ProcessTradeWithOptions("alice", pair, Short, qty, price, margin5x, 10, TradeOptions{})
	if err != nil {
		t.Fatalf("open P1 failed: %v", err)
	}
	p1, _ := ps.GetPosition(p1ID)
	if p1 == nil || p1.FifoSeq != 1 {
		t.Fatalf("unexpected P1: %+v", p1)
	}

	                                                                                                           
	p1.Margin = big.NewInt(250 * 1e8)
	_ = ps.SetPosition(p1)

	                                                                                                                
	p2ID, err := eng.ProcessTradeWithOptions("alice", pair, Short, qty, price, margin5x, 11, TradeOptions{})
	if err != nil {
		t.Fatalf("open independent P2 while P1 eroded >MaxLev failed: %v", err)
	}
	if p2ID == p1ID {
		t.Fatalf("expected distinct position ID for P2, got %s", p2ID)
	}
	cnt, _ := ps.GetOpenPositionCount("alice", pair, Short)
	if cnt != 2 {
		t.Fatalf("expected 2 open positions, got %d", cnt)
	}

	                                                                                               
	                                                                  
	mp.prices[pair] = big.NewInt(425 * 1e8)
	eng.SetCurrentHeight(12)
	liqs, _, err := eng.CheckAndProcessLiquidations(pair)
	if err != nil {
		t.Fatalf("liquidations failed: %v", err)
	}
	if len(liqs) != 1 || liqs[0].PositionID != p1ID {
		t.Fatalf("expected only P1 liquidated, got %+v", liqs)
	}
	p1After, _ := ps.GetPosition(p1ID)
	p2After, _ := ps.GetPosition(p2ID)
	if p1After.Status != StatusLiquidated {
		t.Fatalf("expected P1 liquidated, got %v", p1After.Status)
	}
	if p2After.Status != StatusOpen || p2After.Margin.Cmp(margin5x) != 0 {
		t.Fatalf("expected P2 completely isolated and intact, got status=%v margin=%s", p2After.Status, p2After.Margin)
	}
	_ = ba
}

func TestMultiPositionFIFOCloseFlipAndTargetedClose(t *testing.T) {
	eng, ps, ins, ba, _, _ := newMultiPosTestEngine(10, 500)
	pair := "TSLA_DAI"
	ins.balances[pair] = big.NewInt(1_000_000 * 1e8)

	                                                          
	legacy := &Position{
		ID:                     "alice_TSLA_DAI_1_1",
		Owner:                  "alice",
		Pair:                   pair,
		Side:                   Long,
		EntryPrice:             big.NewInt(100 * 1e8),
		EntryNotionalNumerator: new(big.Int).Mul(big.NewInt(100*1e8), big.NewInt(2*1e8)),
		Quantity:               big.NewInt(2 * 1e8),
		Margin:                 big.NewInt(40 * 1e8),
		MarginBasisAmount:      big.NewInt(40 * 1e8),
		MarginBasisClosed:      new(big.Int),
		Status:                 StatusOpen,
		OpenHeight:             1,
		FifoSeq:                0,
	}
	_ = ps.SetPosition(legacy)

	                                                                             
	p1ID, err := eng.ProcessTradeWithOptions("alice", pair, Long, big.NewInt(3*1e8), big.NewInt(100*1e8), big.NewInt(60*1e8), 10, TradeOptions{})
	if err != nil {
		t.Fatalf("open P1: %v", err)
	}
	p2ID, err := eng.ProcessTradeWithOptions("alice", pair, Long, big.NewInt(4*1e8), big.NewInt(100*1e8), big.NewInt(80*1e8), 11, TradeOptions{})
	if err != nil {
		t.Fatalf("open P2: %v", err)
	}

	                                                                                          
	if _, err := eng.ProcessTradeWithOptions("alice", pair, Short, big.NewInt(2*1e8), big.NewInt(100*1e8), new(big.Int), 12, TradeOptions{ClosePositionID: p2ID, ReduceOnly: true}); err != nil {
		t.Fatalf("targeted close P2: %v", err)
	}
	legAfter, _ := ps.GetPosition(legacy.ID)
	p1After, _ := ps.GetPosition(p1ID)
	p2After, _ := ps.GetPosition(p2ID)
	if legAfter.Quantity.Cmp(big.NewInt(2*1e8)) != 0 || p1After.Quantity.Cmp(big.NewInt(3*1e8)) != 0 || p2After.Quantity.Cmp(big.NewInt(2*1e8)) != 0 {
		t.Fatalf("targeted close mutated wrong positions: leg=%s p1=%s p2=%s", legAfter.Quantity, p1After.Quantity, p2After.Quantity)
	}

	                                                                                                                         
	balBefore, _ := ba.GetAvailableBalance("alice", "DAI")
	shortMargin := big.NewInt(160 * 1e8)                          
	shortID, err := eng.ProcessTradeWithOptions("alice", pair, Short, big.NewInt(8*1e8), big.NewInt(100*1e8), shortMargin, 13, TradeOptions{})
	if err != nil {
		t.Fatalf("FIFO reverse flip failed: %v", err)
	}
	if shortID == "" {
		t.Fatalf("expected flipped Short position ID")
	}
	longCnt, _ := ps.GetOpenPositionCount("alice", pair, Long)
	shortCnt, _ := ps.GetOpenPositionCount("alice", pair, Short)
	if longCnt != 0 || shortCnt != 1 {
		t.Fatalf("expected 0 Long / 1 Short after flip, got %d / %d", longCnt, shortCnt)
	}
	shortPos, _ := ps.GetPosition(shortID)
	if shortPos.Quantity.Cmp(big.NewInt(1*1e8)) != 0 || shortPos.Margin.Cmp(big.NewInt(20*1e8)) != 0 {
		t.Fatalf("unexpected flipped short pos: qty=%s margin=%s", shortPos.Quantity, shortPos.Margin)
	}
	                                  
	                                                                                 
	balAfter, _ := ba.GetAvailableBalance("alice", "DAI")
	gotDelta := new(big.Int).Sub(balAfter, balBefore)
	if gotDelta.Cmp(big.NewInt(280*1e8)) != 0 {
		t.Fatalf("money conservation mismatch on FIFO flip: got delta=%s want=%s", gotDelta, big.NewInt(280*1e8))
	}
}

func TestMultiPosition100CapAndPerOrderAffinityMerge(t *testing.T) {
	eng, ps, _, _, _, _ := newMultiPosTestEngine(10, 500)
	pair := "TSLA_DAI"
	price := big.NewInt(100 * 1e8)
	qty := big.NewInt(1 * 1e8)
	margin := CalcRequiredMargin(qty, price, 5)

	var lastID string
	for i := uint64(0); i < protocol.MaxOpenFuturePositionsPerMarket; i++ {
		id, err := eng.ProcessTradeWithOptions("alice", pair, Long, qty, price, margin, 100+i, TradeOptions{})
		if err != nil {
			t.Fatalf("open pos #%d failed: %v", i+1, err)
		}
		lastID = id
	}
	cnt, _ := ps.GetOpenPositionCount("alice", pair, Long)
	if cnt != protocol.MaxOpenFuturePositionsPerMarket {
		t.Fatalf("expected %d positions, got %d", protocol.MaxOpenFuturePositionsPerMarket, cnt)
	}

	                                       
	if _, err := eng.ProcessTradeWithOptions("alice", pair, Long, qty, price, margin, 300, TradeOptions{}); err == nil {
		t.Fatalf("expected 101st position to fail with cap error")
	}

	                                                                                                                                  
	bound, _ := ps.GetPosition(lastID)
	bound.Margin = big.NewInt(6 * 1e8)                         
	_ = ps.SetPosition(bound)
	mergedID, err := eng.ProcessTradeWithOptions("alice", pair, Long, qty, price, margin, 301, TradeOptions{BindPositionID: lastID})
	if err != nil {
		t.Fatalf("per-order affinity merge at 100-cap failed: %v", err)
	}
	if mergedID != lastID {
		t.Fatalf("expected merged ID %s, got %s", lastID, mergedID)
	}
	cntAfter, _ := ps.GetOpenPositionCount("alice", pair, Long)
	if cntAfter != protocol.MaxOpenFuturePositionsPerMarket {
		t.Fatalf("affinity merge must not change open count, got %d", cntAfter)
	}
}

func TestMultiPositionRemoveMarginEnforcesMaxLeverage(t *testing.T) {
	eng, ps, _, _, mp, _ := newMultiPosTestEngine(10, 500)
	pair := "TSLA_DAI"
	price := big.NewInt(100 * 1e8)
	mp.prices[pair] = price
	qty := big.NewInt(10 * 1e8)                                                   
	id, err := eng.ProcessTradeWithOptions("alice", pair, Long, qty, price, big.NewInt(200*1e8), 10, TradeOptions{})
	if err != nil {
		t.Fatalf("open failed: %v", err)
	}

	                                                                                 
	if err := eng.RemoveMargin(id, big.NewInt(101*1e8)); err == nil {
		t.Fatalf("expected RemoveMargin exceeding MaxLeverage=10 to be rejected")
	}
	                                                                            
	if err := eng.RemoveMarginWithMaxLeverage(id, big.NewInt(1*1e8), 5); err == nil {
		t.Fatalf("expected RemoveMargin exceeding session cap 5x to be rejected")
	}
	                                                           
	if err := eng.RemoveMargin(id, big.NewInt(100*1e8)); err != nil {
		t.Fatalf("expected RemoveMargin to exact 10x boundary to succeed: %v", err)
	}
	pos, _ := ps.GetPosition(id)
	if pos.Margin.Cmp(big.NewInt(100*1e8)) != 0 {
		t.Fatalf("unexpected remaining margin: %s", pos.Margin)
	}
}
