package future

import (
	"fmt"
	"math/big"
	"math/rand"
	"testing"
)

type formalPlanAFixture struct {
	pair string
	eng  *Engine
	pos  *mockPositionStore
	ins  *mockInsuranceFund
	bal  *mockBalanceAccessor
	mp   *mockMarkPrice
	fund *mockCumulativeFunding
	idx  *mockLiquidationIndex
}

func newFormalPlanAFixture(pair string, markPrice, initInsurance *big.Int) *formalPlanAFixture {
	pos := newMockPositionStore()
	ins := newMockInsuranceFund()
	if initInsurance != nil && initInsurance.Sign() > 0 {
		_ = ins.SetBalance(pair, initInsurance)
	}
	bal := newMockBalanceAccessor()
	mp := newMockMarkPrice()
	mp.prices[pair] = new(big.Int).Set(markPrice)
	mp.settles[pair] = new(big.Int).Set(markPrice)
	fund := newMockCumulativeFunding()
	idx := newMockLiquidationIndex()
	eng := NewEngine(pos, ins, bal, mp, fund, idx)
	eng.RegisterMarket(&MarketConfig{
		Pair: pair, BaseToken: "BTC", QuoteToken: "USDT",
		MaxLeverage: 100, MaintenanceMarginRateBps: 50,
	})
	eng.SetCurrentHeight(100)
	return &formalPlanAFixture{pair: pair, eng: eng, pos: pos, ins: ins, bal: bal, mp: mp, fund: fund, idx: idx}
}

func (f *formalPlanAFixture) seedPos(id, owner string, side Side, qty, margin, entryNotional, pnlRem, withheld int64) *Position {
	q := big.NewInt(qty)
	m := big.NewInt(margin)
	n := big.NewInt(entryNotional)
	ep := new(big.Int)
	if qty > 0 {
		ep.Quo(n, q)
	}
	p := &Position{
		ID: id, Owner: owner, Pair: f.pair, Side: side,
		EntryPrice: ep, EntryNotionalNumerator: n,
		Quantity: q, Margin: m,
		MarginBasisAmount: new(big.Int).Set(m), MarginBasisClosed: new(big.Int),
		Status: StatusOpen, OpenHeight: 1,
		LastCumulativeFunding: new(big.Int), FirstCumulativeFunding: new(big.Int),
		SettledFunding: new(big.Int), LastSettledFunding: new(big.Int),
		RealizedPnL: new(big.Int), ADLWithheldPnL: big.NewInt(withheld),
		ClosedQty: new(big.Int), ExitNotional: new(big.Int),
		ClosePnLRemainder: big.NewInt(pnlRem),
		MaxQuantity: new(big.Int).Set(q), InitialMargin: new(big.Int).Set(m),
	}
	_ = f.pos.SetPosition(p)
	cfg, _ := f.eng.GetMarketConfig(f.pair)
	f.eng.updateLiqIndex(p, cfg)
	return p
}

func (f *formalPlanAFixture) totalMoney() *big.Int {
	total, _ := f.ins.GetBalance(f.pair)
	for _, b := range f.bal.balances {
		total.Add(total, b)
	}
	for _, p := range f.pos.data {
		if p.Status == StatusOpen && p.Margin != nil {
			total.Add(total, p.Margin)
		}
	}
	return total
}

func (f *formalPlanAFixture) openOI() (longQ, shortQ *big.Int) {
	longQ, shortQ = new(big.Int), new(big.Int)
	for _, p := range f.pos.data {
		if p.Status != StatusOpen {
			continue
		}
		if p.Side == Long {
			longQ.Add(longQ, p.Quantity)
		} else {
			shortQ.Add(shortQ, p.Quantity)
		}
	}
	return longQ, shortQ
}

func calcLNetSnapshot(positions []*Position, mark *big.Int) *big.Int {
	lNet := new(big.Int)
	for _, p := range positions {
		if p == nil || p.Status != StatusOpen || p.Quantity == nil || p.Quantity.Sign() <= 0 {
			continue
		}
		pnl := adlAvailablePnL(p, mark, p.Quantity)
		negM := new(big.Int).Neg(nonNegBig(p.Margin))
		if pnl.Cmp(negM) > 0 {
			lNet.Add(lNet, pnl)
		} else {
			lNet.Add(lNet, negM)
		}
	}
	return lNet
}

func TestFormalLiquidationPlanABankruptPriceAndPartialEdge(t *testing.T) {
	rng := rand.New(rand.NewSource(20261122))
	                                                                            
	for i := 0; i < 2000; i++ {
		side := Long
		if rng.Intn(2) == 1 {
			side = Short
		}
		qty := big.NewInt(int64(1 + rng.Intn(100000)))
		entryP := big.NewInt(int64(10000 + rng.Intn(100000000)))
		remN := big.NewInt(int64(rng.Intn(int(qty.Int64()))))
		entryN := new(big.Int).Add(new(big.Int).Mul(entryP, qty), remN)
		margin := big.NewInt(int64(1 + rng.Intn(100000)))
		r := big.NewInt(int64(rng.Intn(2*100_000_000-1) - (100_000_000 - 1)))
		pos := &Position{
			ID: "p", Side: side, Quantity: qty, Margin: margin,
			EntryNotionalNumerator: entryN, EntryPrice: entryP, ClosePnLRemainder: r, Status: StatusOpen,
		}
		pb := CalcPositionBankruptPrice(pos)
		if side == Short && pb.Sign() <= 0 {
			continue
		}
		pnl, _ := previewIncrementalClosePnL(pos, qty, pb)
		if new(big.Int).Add(margin, pnl).Sign() < 0 {
			t.Fatalf("full close at CalcPositionBankruptPrice went bankrupt: side=%v Q=%s M=%s R=%s pb=%s pnl=%s",
				side, qty, margin, r, pb, pnl)
		}
	}

	                                                                                         
	pos3A := &Position{
		ID: "p3a", Side: Long, Quantity: big.NewInt(100001), Margin: big.NewInt(2),
		EntryNotionalNumerator: new(big.Int).Add(new(big.Int).Mul(big.NewInt(100001), big.NewInt(10_000_000_000)), big.NewInt(50000)),
		EntryPrice:             big.NewInt(10_000_000_000), ClosePnLRemainder: new(big.Int), Status: StatusOpen,
	}
	pb3A := CalcPositionBankruptPrice(pos3A)
	pnl3A, _ := previewIncrementalClosePnL(pos3A, big.NewInt(50000), pb3A)
	rel3A := previewMarginRelease(pos3A, big.NewInt(50000))
	if eq := new(big.Int).Add(rel3A, pnl3A); eq.Cmp(big.NewInt(-1)) != 0 {
		t.Fatalf("expected counterexample 3A partial equity -1, got %s", eq)
	}

	for _, side := range []Side{Long, Short} {
		pos3B := &Position{
			ID: "p3b", Side: side, Quantity: big.NewInt(3), Margin: big.NewInt(2),
			EntryNotionalNumerator: new(big.Int).Mul(big.NewInt(3), new(big.Int).Mul(big.NewInt(100), PriceScale)),
			EntryPrice:             new(big.Int).Mul(big.NewInt(100), PriceScale),
			ClosePnLRemainder:      big.NewInt(-60_000_000), Status: StatusOpen,
		}
		pb3B := CalcPositionBankruptPrice(pos3B)
		pnl3B, _ := previewIncrementalClosePnL(pos3B, big.NewInt(1), pb3B)
		rel3B := previewMarginRelease(pos3B, big.NewInt(1))
		if eq := new(big.Int).Add(rel3B, pnl3B); eq.Cmp(big.NewInt(-1)) != 0 {
			t.Fatalf("expected counterexample 3B(%v) partial equity -1, got %s", side, eq)
		}
	}
}

func TestFormalLiquidationPlanABidirectionalJointSolvency(t *testing.T) {
	mark := new(big.Int).Mul(big.NewInt(100), PriceScale)

	                                                                                                                    
	                                                                                                         
	f1 := newFormalPlanAFixture("BTC_USDT", mark, big.NewInt(0))
	f1.seedPos("Liq_L", "u_ll", Long, 5, 10, 5*140*PriceScale.Int64(), 0, 0)
	f1.seedPos("Open_L", "u_ol", Long, 5, 100, 5*60*PriceScale.Int64(), 0, 0)
	f1.seedPos("H_L", "u_hl", Long, 5, 200, 5*102*PriceScale.Int64(), 0, 0)
	f1.seedPos("Liq_S", "u_ls", Short, 5, 100, 5*60*PriceScale.Int64(), 0, 0)
	f1.seedPos("S_degen", "u_sd", Short, 5, 5, 5*102*PriceScale.Int64(), 0, 0)
	f1.seedPos("S_whale", "u_sw", Short, 5, 10000, 5*140*PriceScale.Int64(), 0, 0)

	moneyBefore := f1.totalMoney()
	_, adls, err := f1.eng.CheckAndProcessLiquidations("BTC_USDT")
	if err != nil {
		t.Fatalf("CheckAndProcessLiquidations failed: %v", err)
	}
	if f1.totalMoney().Cmp(moneyBefore) != 0 {
		t.Fatalf("money conservation violated: before=%s after=%s", moneyBefore, f1.totalMoney())
	}
	if lq, sq := f1.openOI(); lq.Cmp(sq) != 0 || lq.Cmp(big.NewInt(5)) != 0 {
		t.Fatalf("OI not closed at 5/5: L=%s S=%s", lq, sq)
	}
	insAfter, _ := f1.ins.GetBalance("BTC_USDT")
	sfAfter, _ := f1.ins.GetShortfall("BTC_USDT")
	if insAfter.Cmp(big.NewInt(110)) != 0 {
		t.Fatalf("solvency violated: expected insurance=110 (zero misappropriation), got %s", insAfter)
	}
	if sfAfter.Cmp(big.NewInt(80)) != 0 {
		t.Fatalf("expected uncovered shortfall=80, got %s", sfAfter)
	}
	if len(adls) != 2 {
		t.Fatalf("expected 2 side ADL results, got %d", len(adls))
	}
	if p, _ := f1.pos.GetPosition("Open_L"); p.Status != StatusADLClosed || p.ADLWithheldPnL.Cmp(big.NewInt(200)) != 0 {
		t.Fatalf("expected Open_L ADLClosed with withheld=200, got status=%v withheld=%s", p.Status, p.ADLWithheldPnL)
	}
	if p, _ := f1.pos.GetPosition("S_degen"); p.Status != StatusADLClosed || p.ADLWithheldPnL.Cmp(big.NewInt(10)) != 0 {
		t.Fatalf("expected S_degen ADLClosed with withheld=10, got status=%v withheld=%s", p.Status, p.ADLWithheldPnL)
	}
	if p, _ := f1.pos.GetPosition("S_whale"); p.Status != StatusOpen {
		t.Fatalf("expected S_whale untouched Open, got %v", p.Status)
	}

	                                                                                                                             
	                                                                                                                            
	f2 := newFormalPlanAFixture("BTC_USDT", mark, big.NewInt(0))
	f2.seedPos("Liq_L", "u_ll", Long, 5, 100, 5*140*PriceScale.Int64(), 0, 0)                                
	f2.seedPos("L_degen", "u_ld", Long, 5, 5, 5*98*PriceScale.Int64(), 0, 0)                           
	f2.seedPos("L_whale", "u_lw", Long, 5, 10000, 5*60*PriceScale.Int64(), 0, 0)                      
	f2.seedPos("Liq_S", "u_ls", Short, 5, 10, 5*60*PriceScale.Int64(), 0, 0)                                
	f2.seedPos("Open_S", "u_os", Short, 5, 100, 5*140*PriceScale.Int64(), 0, 0)              
	f2.seedPos("H_S", "u_hs", Short, 5, 200, 5*98*PriceScale.Int64(), 0, 0)                 

	moneyBefore2 := f2.totalMoney()
	if _, _, err := f2.eng.CheckAndProcessLiquidations("BTC_USDT"); err != nil {
		t.Fatalf("symmetric reverse CheckAndProcessLiquidations failed: %v", err)
	}
	if f2.totalMoney().Cmp(moneyBefore2) != 0 {
		t.Fatalf("symmetric money conservation violated")
	}
	if lq, sq := f2.openOI(); lq.Cmp(sq) != 0 || lq.Cmp(big.NewInt(5)) != 0 {
		t.Fatalf("symmetric OI not closed: L=%s S=%s", lq, sq)
	}
	ins2, _ := f2.ins.GetBalance("BTC_USDT")
	sf2, _ := f2.ins.GetShortfall("BTC_USDT")
	if ins2.Cmp(big.NewInt(110)) != 0 || sf2.Cmp(big.NewInt(80)) != 0 {
		t.Fatalf("symmetric joint solvency violated: ins=%s sf=%s (want 110/80)", ins2, sf2)
	}
}

func TestFormalLiquidationPlanATier1And2Ordering(t *testing.T) {
	                                                                                         
	mark := new(big.Int).Mul(big.NewInt(100), PriceScale)
	pZeroBig := &Position{
		ID: "p_z2", Side: Short, Quantity: big.NewInt(5), Margin: big.NewInt(0),
		EntryPrice: new(big.Int).Mul(big.NewInt(130), PriceScale),
		EntryNotionalNumerator: big.NewInt(5 * 130 * PriceScale.Int64()), Status: StatusOpen,
	}
	pZeroSmall := &Position{
		ID: "p_z1", Side: Short, Quantity: big.NewInt(5), Margin: big.NewInt(0),
		EntryPrice: new(big.Int).Mul(big.NewInt(110), PriceScale),
		EntryNotionalNumerator: big.NewInt(5 * 110 * PriceScale.Int64()), Status: StatusOpen,
	}
	pHighScore := &Position{
		ID: "p_hs", Side: Short, Quantity: big.NewInt(5), Margin: big.NewInt(1),
		EntryPrice: new(big.Int).Mul(big.NewInt(200), PriceScale),
		EntryNotionalNumerator: big.NewInt(5 * 200 * PriceScale.Int64()), Status: StatusOpen,
	}
	t1, _ := RankDeleverageCandidates([]*Position{pHighScore, pZeroSmall, pZeroBig}, mark, Short)
	if len(t1) != 3 || t1[0].ID != "p_z2" || t1[1].ID != "p_z1" || t1[2].ID != "p_hs" {
		t.Fatalf("Tier 1 margin<=0 priority mismatch: len=%d", len(t1))
	}

	                                                                                                                             
	                                                                                                                                         
	lowMark := big.NewInt(100)
	posA := &Position{ID: "Z_zero_notional", Side: Short, Quantity: big.NewInt(1), Margin: big.NewInt(10), EntryPrice: big.NewInt(100), EntryNotionalNumerator: big.NewInt(100), Status: StatusOpen}
	posB := &Position{ID: "B", Side: Short, Quantity: big.NewInt(10_000_000), Margin: big.NewInt(100), EntryPrice: big.NewInt(90), EntryNotionalNumerator: big.NewInt(10_000_000*100 - PriceScale.Int64()), Status: StatusOpen}
	posC := &Position{ID: "C", Side: Short, Quantity: big.NewInt(10_000_000), Margin: big.NewInt(100), EntryPrice: big.NewInt(50), EntryNotionalNumerator: big.NewInt(10_000_000*100 - 5*PriceScale.Int64()), Status: StatusOpen}
	if CalcNotional(posA.Quantity, lowMark).Sign() != 0 {
		t.Fatalf("fixture sanity: expected notional(A)==0")
	}
	rng := rand.New(rand.NewSource(42))
	for trial := 0; trial < 20; trial++ {
		input := []*Position{posA, posB, posC}
		rng.Shuffle(len(input), func(i, j int) { input[i], input[j] = input[j], input[i] })
		_, t2 := RankDeleverageCandidates(input, lowMark, Short)
		if len(t2) != 3 || t2[0].ID != "Z_zero_notional" || t2[1].ID != "B" || t2[2].ID != "C" {
			t.Fatalf("Tier 2 strict weak ordering failed on shuffle %d: got [%s, %s, %s]", trial, t2[0].ID, t2[1].ID, t2[2].ID)
		}
	}

	                                                                           
	                                                                                                                              
	                                                                                              
	f := newFormalPlanAFixture("BTC_USDT", mark, big.NewInt(500))
	f.seedPos("Liq_L", "u_ll", Long, 6, 10, 6*110*PriceScale.Int64(), 0, 0)
	f.seedPos("S_hist", "u_sh", Short, 4, 20, 4*120*PriceScale.Int64(), 0, 5)
	f.seedPos("S_clean", "u_sc", Short, 2, 100, 2*100*PriceScale.Int64(), 0, 0)
	if _, _, err := f.eng.CheckAndProcessLiquidations("BTC_USDT"); err != nil {
		t.Fatalf("CheckAndProcessLiquidations failed: %v", err)
	}
	if p, _ := f.pos.GetPosition("S_hist"); p.Status != StatusADLClosed || p.ADLWithheldPnL.Cmp(big.NewInt(5)) != 0 {
		t.Fatalf("expected cumulative withheld S_hist to be StatusADLClosed, got status=%v withheld=%s", p.Status, p.ADLWithheldPnL)
	}
	if p, _ := f.pos.GetPosition("S_clean"); p.Status != StatusInsuredDeleveraged || p.ADLWithheldPnL.Sign() != 0 {
		t.Fatalf("expected clean S_clean to be StatusInsuredDeleveraged, got status=%v withheld=%s", p.Status, p.ADLWithheldPnL)
	}
}

func TestFormalLiquidationPlanATier2PartialOneRawAdjustment(t *testing.T) {
	                                                                                     
	                                                                                                                          
	mark := big.NewInt(9_930_000_000)
	f := newFormalPlanAFixture("BTC_USDT", mark, big.NewInt(100))
	f.seedPos("T2_L", "u_t2", Long, 10, 9, 10*100*PriceScale.Int64(), -99_000_000, 0)

	posBefore, _ := f.pos.GetAllOpenPositions("BTC_USDT")
	lNetBefore := calcLNetSnapshot(posBefore, mark)
	insBefore, _ := f.ins.GetBalance("BTC_USDT")
	moneyBefore := f.totalMoney()

	batch := LiquidationDeleverageBatch{
		ShortQty: big.NewInt(1), ShortMarginLost: big.NewInt(0), ShortShortfall: big.NewInt(0),
	}
	if _, err := f.eng.DeleverageLiquidatedBatch("BTC_USDT", mark, batch); err != nil {
		t.Fatalf("DeleverageLiquidatedBatch failed: %v", err)
	}
	if f.totalMoney().Cmp(moneyBefore) != 0 {
		t.Fatalf("money conservation violated: before=%s after=%s", moneyBefore, f.totalMoney())
	}
	pAfter, _ := f.pos.GetPosition("T2_L")
	if pAfter.Status != StatusOpen || pAfter.Quantity.Cmp(big.NewInt(9)) != 0 || pAfter.Margin.Cmp(big.NewInt(8)) != 0 {
		t.Fatalf("expected T2_L adjusted to Q=9 M=8, got status=%v Q=%s M=%s", pAfter.Status, pAfter.Quantity, pAfter.Margin)
	}
	if pAfter.MarginBasisAmount.Cmp(big.NewInt(8)) != 0 || pAfter.MarginBasisClosed.Sign() != 0 {
		t.Fatalf("expected resetMarginBasis after 1-raw adjustment, got basis=%s/%s", pAfter.MarginBasisAmount, pAfter.MarginBasisClosed)
	}
	posAfter, _ := f.pos.GetAllOpenPositions("BTC_USDT")
	lNetAfter := calcLNetSnapshot(posAfter, mark)
	insAfter, _ := f.ins.GetBalance("BTC_USDT")
	diffBefore := new(big.Int).Sub(lNetBefore, insBefore)
	diffAfter := new(big.Int).Sub(lNetAfter, insAfter)
	if diffAfter.Cmp(diffBefore) != 0 {
		t.Fatalf("Tier 2 1-raw leak detected: (L_net - I) drifted from %s to %s", diffBefore, diffAfter)
	}
}

func TestFormalLiquidationPlanAImbalancedUncoveredAndNetCancel(t *testing.T) {
	mark := new(big.Int).Mul(big.NewInt(100), PriceScale)

	                                                                                           
	f1 := newFormalPlanAFixture("BTC_USDT", mark, big.NewInt(80))
	f1.seedPos("Liq_L", "u_ll", Long, 5, 20, 5*110*PriceScale.Int64(), 0, 0)
	f1.seedPos("Open_L", "u_ol", Long, 5, 100, 5*90*PriceScale.Int64(), 0, 0)
	f1.seedPos("Liq_S", "u_ls", Short, 5, 20, 5*90*PriceScale.Int64(), 0, 0)
	f1.seedPos("Open_S", "u_os", Short, 5, 100, 5*110*PriceScale.Int64(), 0, 0)
	_, adls, err := f1.eng.CheckAndProcessLiquidations("BTC_USDT")
	if err != nil {
		t.Fatalf("netCancel CheckAndProcessLiquidations failed: %v", err)
	}
	if len(adls) != 0 {
		t.Fatalf("expected netCancel to produce 0 deleverage legs, got %d", len(adls))
	}
	if lq, sq := f1.openOI(); lq.Cmp(big.NewInt(5)) != 0 || sq.Cmp(big.NewInt(5)) != 0 {
		t.Fatalf("expected 5/5 open OI preserved, got L=%s S=%s", lq, sq)
	}

	                                                                                         
	                                                                                                        
	                                                                                        
	f2 := newFormalPlanAFixture("BTC_USDT", mark, big.NewInt(20))
	f2.seedPos("S_only", "u_s", Short, 6, 100, 6*105*PriceScale.Int64(), 0, 0)           
	batch := LiquidationDeleverageBatch{
		LongQty: big.NewInt(10), LongMarginLost: big.NewInt(20), LongShortfall: big.NewInt(100),
	}
	res, err := f2.eng.DeleverageLiquidatedBatch("BTC_USDT", mark, batch)
	if err != nil {
		t.Fatalf("imbalanced DeleverageLiquidatedBatch failed: %v", err)
	}
	if len(res) != 1 || res[0].TotalCovered.Cmp(big.NewInt(30)) != 0 || res[0].TotalReducedQty.Cmp(big.NewInt(6)) != 0 {
		t.Fatalf("unexpected imbalanced result: %+v", res)
	}
	sf, _ := f2.ins.GetShortfall("BTC_USDT")
	if sf.Cmp(big.NewInt(28)) != 0 {
		t.Fatalf("expected exact imbalanced uncovered=28, got %s", sf)
	}
}

type failingBalanceOnOwner struct {
	*mockBalanceAccessor
	failOwner string
}

func (f *failingBalanceOnOwner) AddBalance(owner, token string, amount *big.Int) error {
	if owner == f.failOwner {
		return fmt.Errorf("injected balance write error for %s", owner)
	}
	return f.mockBalanceAccessor.AddBalance(owner, token, amount)
}

func TestFormalLiquidationPlanAFundingAndRollbackAtomicity(t *testing.T) {
	mark := new(big.Int).Mul(big.NewInt(100), PriceScale)

	                                                                                   
	f := newFormalPlanAFixture("BTC_USDT", mark, big.NewInt(0))
	f.seedPos("L_pay", "u_lp", Long, 5, 10, 5*100*PriceScale.Int64(), 0, 0)                               
	f.seedPos("S_rcv", "u_sr", Short, 5, 100, 5*100*PriceScale.Int64(), 0, 0)
	if err := f.eng.SettleFundingRate("BTC_USDT", 1000); err != nil {                       
		t.Fatalf("SettleFundingRate failed: %v", err)
	}
	moneyBefore := f.totalMoney()
	if err := f.eng.ApplyPendingFundingForPair("BTC_USDT"); err != nil {
		t.Fatalf("ApplyPendingFundingForPair failed: %v", err)
	}
	if f.totalMoney().Cmp(moneyBefore) != 0 {
		t.Fatalf("funding batch conservation violated: before=%s after=%s", moneyBefore, f.totalMoney())
	}
	if lq, sq := f.openOI(); lq.Sign() != 0 || sq.Sign() != 0 {
		t.Fatalf("expected ApplyPendingFundingForPair Phase 2 to close OI to 0/0, got L=%s S=%s", lq, sq)
	}

	                                                                                                                
	f2 := newFormalPlanAFixture("BTC_USDT", mark, big.NewInt(50))
	f2.seedPos("S_t1", "u_t1_fail", Short, 3, 20, 3*120*PriceScale.Int64(), 0, 0)                  
	f2.seedPos("S_t2", "u_t2_ok", Short, 3, 100, 3*90*PriceScale.Int64(), 0, 0)                                      
	f2.eng.balance = &failingBalanceOnOwner{mockBalanceAccessor: f2.bal, failOwner: "u_t1_fail"}

	insBefore, _ := f2.ins.GetBalance("BTC_USDT")
	balBeforeT2, _ := f2.bal.GetAvailableBalance("u_t2_ok", "USDT")
	batch := LiquidationDeleverageBatch{
		LongQty: big.NewInt(6), LongMarginLost: big.NewInt(50), LongShortfall: big.NewInt(0),
	}
	if _, err := f2.eng.DeleverageLiquidatedBatch("BTC_USDT", mark, batch); err == nil {
		t.Fatalf("expected injected AddBalance failure to return error")
	}
	insAfter, _ := f2.ins.GetBalance("BTC_USDT")
	balAfterT2, _ := f2.bal.GetAvailableBalance("u_t2_ok", "USDT")
	if insAfter.Cmp(insBefore) != 0 {
		t.Fatalf("rollbackADL failed to revert Tier 2 insurance deposit: before=%s after=%s", insBefore, insAfter)
	}
	if balAfterT2.Cmp(balBeforeT2) != 0 {
		t.Fatalf("rollbackADL failed to revert Tier 2 balance refund: before=%s after=%s", balBeforeT2, balAfterT2)
	}
	if p, _ := f2.pos.GetPosition("S_t2"); p.Status != StatusOpen || p.Quantity.Cmp(big.NewInt(3)) != 0 || p.Margin.Cmp(big.NewInt(100)) != 0 {
		t.Fatalf("rollbackADL failed to restore Tier 2 position: %+v", p)
	}
}

func TestFormalLiquidationPlanARandomZeroSumDifferential(t *testing.T) {
	rng := rand.New(rand.NewSource(2026112204))
	mark := new(big.Int).Mul(big.NewInt(100), PriceScale)

	for trial := 0; trial < 2000; trial++ {
		i0 := big.NewInt([]int64{0, 0, 10, 50, 500}[rng.Intn(5)])
		f := newFormalPlanAFixture("BTC_USDT", mark, i0)
		nTrades := 2 + rng.Intn(4)
		for k := 0; k < nTrades; k++ {
			qty := int64(1 + rng.Intn(20))
			entryP := int64(50+rng.Intn(101)) * PriceScale.Int64()
			mL := int64(1 + rng.Intn(400))
			mS := int64(1 + rng.Intn(400))
			rL := int64(rng.Intn(3)-1) * 40_000_000
			rS := int64(rng.Intn(3)-1) * 40_000_000
			f.seedPos(fmt.Sprintf("L%d", k), fmt.Sprintf("uL%d", k), Long, qty, mL, qty*entryP, rL, 0)
			f.seedPos(fmt.Sprintf("S%d", k), fmt.Sprintf("uS%d", k), Short, qty, mS, qty*entryP, rS, 0)
		}

		moneyBefore := f.totalMoney()
		                                                         
		var liqDL, liqDS, liqML, liqMS int64
		for _, p := range f.pos.data {
			if ShouldLiquidatePosition(p, p.Margin, mark, 50) {
				pnl := adlAvailablePnL(p, mark, p.Quantity)
				eq := new(big.Int).Add(p.Margin, pnl)
				if p.Side == Long {
					liqML += p.Margin.Int64()
					if eq.Sign() < 0 {
						liqDL += (-eq.Int64())
					}
				} else {
					liqMS += p.Margin.Int64()
					if eq.Sign() < 0 {
						liqDS += (-eq.Int64())
					}
				}
			}
		}

		_, adls, err := f.eng.CheckAndProcessLiquidations("BTC_USDT")
		if err != nil {
			t.Fatalf("trial %d failed: %v", trial, err)
		}

		                                   
		if f.totalMoney().Cmp(moneyBefore) != 0 {
			t.Fatalf("trial %d money conservation violated: before=%s after=%s", trial, moneyBefore, f.totalMoney())
		}
		                                                              
		insAfter, _ := f.ins.GetBalance("BTC_USDT")
		if insAfter.Sign() < 0 {
			t.Fatalf("trial %d negative insurance: %s", trial, insAfter)
		}
		for owner, b := range f.bal.balances {
			if b.Sign() < 0 {
				t.Fatalf("trial %d negative balance %s: %s", trial, owner, b)
			}
		}
		for _, p := range f.pos.data {
			if p.Status == StatusOpen {
				if p.Margin.Sign() <= 0 || p.Quantity.Sign() <= 0 {
					t.Fatalf("trial %d invalid open pos %s: Q=%s M=%s", trial, p.ID, p.Quantity, p.Margin)
				}
			} else {
				if p.Margin.Sign() != 0 || p.Quantity.Sign() != 0 {
					t.Fatalf("trial %d non-zero closed pos %s: Q=%s M=%s", trial, p.ID, p.Quantity, p.Margin)
				}
			}
			                                      
			if p.Status == StatusADLClosed && (p.ADLWithheldPnL == nil || p.ADLWithheldPnL.Sign() <= 0) {
				t.Fatalf("trial %d StatusADLClosed with zero withheld: %s", trial, p.ID)
			}
			if p.Status == StatusInsuredDeleveraged && p.ADLWithheldPnL != nil && p.ADLWithheldPnL.Sign() > 0 {
				t.Fatalf("trial %d StatusInsuredDeleveraged with positive withheld: %s", trial, p.ID)
			}
		}
		                                      
		if lq, sq := f.openOI(); lq.Cmp(sq) != 0 {
			t.Fatalf("trial %d OI mismatch: L=%s S=%s", trial, lq, sq)
		}
		                                                                                                                              
		for _, adl := range adls {
			sawTier1Paid := false
			for _, leg := range adl.Reduced {
				if leg.GrossProfit.Sign() <= 0 {
					continue
				}
				if sawTier1Paid && leg.WithheldProfit.Sign() > 0 {
					t.Fatalf("trial %d waterfall monotonicity violated: %+v", trial, adl.Reduced)
				}
				if leg.PaidProfit.Sign() > 0 {
					sawTier1Paid = true
				}
			}
		}
		                                                                                                                                            
		sfAfter, _ := f.ins.GetShortfall("BTC_USDT")
		if sfAfter.Sign() > 0 {
			for _, adl := range adls {
				for _, leg := range adl.Reduced {
					if leg.GrossProfit.Sign() > 0 && leg.PaidProfit.Sign() > 0 {
						t.Fatalf("trial %d solvency violated: paid profit %s while shortfall=%s (dL=%d dS=%d)",
							trial, leg.PaidProfit, sfAfter, liqDL, liqDS)
					}
				}
			}
		}
	}
}
