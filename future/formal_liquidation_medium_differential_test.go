package future

import (
	"math/big"
	"math/rand"
	"testing"
)

func TestFormalLiquidationMediumProjectedMarginUnidirectional(t *testing.T) {
	                                                                 
	refProjected := func(m, p *big.Int) *big.Int {
		out := new(big.Int)
		if m != nil && m.Sign() > 0 {
			out.Set(m)
		}
		if p != nil && p.Sign() < 0 {
			out.Add(out, p)
			if out.Sign() < 0 {
				out.SetInt64(0)
			}
		}
		return out
	}

	edges := [][2]*big.Int{
		{nil, nil},
		{big.NewInt(0), big.NewInt(0)},
		{big.NewInt(100), big.NewInt(0)},
		{big.NewInt(100), big.NewInt(50)},
		{big.NewInt(100), big.NewInt(-1)},
		{big.NewInt(100), big.NewInt(-100)},
		{big.NewInt(100), big.NewInt(-101)},
		{big.NewInt(-10), big.NewInt(50)},
		{big.NewInt(-10), big.NewInt(-5)},
	}
	for _, tc := range edges {
		got := ProjectedPositionMargin(tc[0], tc[1])
		want := refProjected(tc[0], tc[1])
		if got.Cmp(want) != 0 {
			t.Fatalf("edge (%v, %v): got %s want %s", tc[0], tc[1], got, want)
		}
	}

	rng := rand.New(rand.NewSource(2026112206))
	for i := 0; i < 2000; i++ {
		m := big.NewInt(int64(rng.Intn(10000) - 500))
		p := big.NewInt(int64(rng.Intn(20000) - 10000))
		got := ProjectedPositionMargin(m, p)
		want := refProjected(m, p)
		if got.Cmp(want) != 0 {
			t.Fatalf("trial %d (%s, %s): got %s want %s", i, m, p, got, want)
		}
		if p.Sign() >= 0 && m.Sign() >= 0 && got.Cmp(m) != 0 {
			t.Fatalf("trial %d positive pending inflated/altered margin: m=%s p=%s got=%s", i, m, p, got)
		}
	}

	                                                                                                                        
	mark := new(big.Int).Mul(big.NewInt(100), PriceScale)
	f := newFormalPlanAFixture("BTC_USDT", mark, big.NewInt(500))
	                                                                                     
	                                                                                                                                                     
	posL := f.seedPos("L_pos_pend", "u_l", Long, 10, 51, 10*105*PriceScale.Int64(), 0, 0)
	f.seedPos("S_payer", "u_s", Short, 10, 500, 10*105*PriceScale.Int64(), 0, 0)
	if err := f.eng.SettleFundingRate("BTC_USDT", -500); err != nil {
		t.Fatalf("SettleFundingRate: %v", err)
	}
	cumL, cumS, _ := f.fund.GetCumulativeFunding("BTC_USDT")
	cfg, _ := f.eng.GetMarketConfig("BTC_USDT")
	view := BuildViewWithSettleMark(posL, mark, mark, cumL, cumS, new(big.Int), new(big.Int), cfg)
	if view.PendingFunding.Sign() <= 0 {
		t.Fatalf("fixture sanity: expected positive pending funding for Long, got %s", view.PendingFunding)
	}
	if view.EffectiveMargin.Cmp(posL.Margin) != 0 {
		t.Fatalf("BuildViewWithSettleMark inflated EffectiveMargin with positive pending: got %s want %s", view.EffectiveMargin, posL.Margin)
	}

	moneyBefore := f.totalMoney()
	liqs, _, err := f.eng.CheckAndProcessLiquidations("BTC_USDT")
	if err != nil {
		t.Fatalf("CheckAndProcessLiquidations: %v", err)
	}
	if len(liqs) != 1 || liqs[0].PositionID != "L_pos_pend" {
		t.Fatalf("positive pending funding delayed liquidation of L_pos_pend: got %+v", liqs)
	}
	if f.totalMoney().Cmp(moneyBefore) != 0 {
		t.Fatalf("money conservation violated: before=%s after=%s", moneyBefore, f.totalMoney())
	}
	if lq, sq := f.openOI(); lq.Sign() != 0 || sq.Sign() != 0 {
		t.Fatalf("OI not balanced/closed: L=%s S=%s", lq, sq)
	}

	                                                                                              
	f2 := newFormalPlanAFixture("BTC_USDT", mark, big.NewInt(0))
	                                                                                                                     
	f2.seedPos("L_prof_zero", "u_l2", Long, 10, 10, 10*80*PriceScale.Int64(), 0, 0)
	f2.seedPos("S_opp", "u_s2", Short, 10, 500, 10*80*PriceScale.Int64(), 0, 0)
	if err := f2.eng.SettleFundingRate("BTC_USDT", 500); err != nil {
		t.Fatalf("SettleFundingRate: %v", err)
	}
	                                                                         
	f2.eng.liqIndex = nil
	moneyBefore2 := f2.totalMoney()
	liqs2, _, err := f2.eng.CheckAndProcessLiquidations("BTC_USDT")
	if err != nil {
		t.Fatalf("CheckAndProcessLiquidations(zero projected margin): %v", err)
	}
	if len(liqs2) != 1 || liqs2[0].PositionID != "L_prof_zero" {
		t.Fatalf("expected profitable zero-projected-margin position liquidated, got %+v", liqs2)
	}
	if f2.totalMoney().Cmp(moneyBefore2) != 0 {
		t.Fatalf("money conservation violated: before=%s after=%s", moneyBefore2, f2.totalMoney())
	}
	if lq, sq := f2.openOI(); lq.Sign() != 0 || sq.Sign() != 0 {
		t.Fatalf("OI not balanced: L=%s S=%s", lq, sq)
	}
}

type countingUpsertLiqIndex struct {
	*mockLiquidationIndex
	upserts map[string]int
}

func (c *countingUpsertLiqIndex) Upsert(positionID, pair string, side Side, liqPrice *big.Int) error {
	c.upserts[positionID]++
	return c.mockLiquidationIndex.Upsert(positionID, pair, side, liqPrice)
}

func TestFormalLiquidationMediumSettleFundingIndexAndZeroMargin(t *testing.T) {
	mark := new(big.Int).Mul(big.NewInt(100), PriceScale)
	f := newFormalPlanAFixture("BTC_USDT", mark, big.NewInt(0))
	cidx := &countingUpsertLiqIndex{mockLiquidationIndex: f.idx, upserts: make(map[string]int)}
	f.eng.liqIndex = cidx

	                                                                                                                                                 
	f.seedPos("L_z_b", "u1", Long, 5, 10, 5*80*PriceScale.Int64(), 0, 0)                                       
	f.seedPos("L_z_a", "u2", Long, 5, 10, 5*100*PriceScale.Int64(), 0, 0)                            
	f.seedPos("L_dec", "u3", Long, 5, 200, 5*100*PriceScale.Int64(), 0, 0)                                              
	f.seedPos("S_rcv", "u4", Short, 15, 500, 15*100*PriceScale.Int64(), 0, 0)
	                                      
	cidx.upserts = make(map[string]int)

	if err := f.eng.SettleFundingRate("BTC_USDT", 1000); err != nil {                
		t.Fatalf("SettleFundingRate: %v", err)
	}
	moneyBefore := f.totalMoney()
	zeroIDs, err := f.eng.SettlePendingFundingForPair("BTC_USDT")
	if err != nil {
		t.Fatalf("SettlePendingFundingForPair: %v", err)
	}
	if f.totalMoney().Cmp(moneyBefore) != 0 {
		t.Fatalf("funding settlement money conservation violated: before=%s after=%s", moneyBefore, f.totalMoney())
	}
	                                         
	if len(zeroIDs) != 2 || zeroIDs[0] != "L_z_a" || zeroIDs[1] != "L_z_b" {
		t.Fatalf("expected sorted zeroMarginIDs [L_z_a, L_z_b], got %v", zeroIDs)
	}
	                                                                                               
	for _, id := range []string{"L_z_a", "L_z_b", "L_dec", "S_rcv"} {
		if p, _ := f.pos.GetPosition(id); p == nil || p.Status != StatusOpen {
			t.Fatalf("position %s should stay Open until unified liquidation, got %+v", id, p)
		}
	}
	                                                                                                        
	if cidx.upserts["L_dec"] != 1 {
		t.Fatalf("expected exactly 1 liqIndex upsert for margin-decreased L_dec, got %d", cidx.upserts["L_dec"])
	}
	if cidx.upserts["S_rcv"] != 0 {
		t.Fatalf("receiver S_rcv must not incur redundant liqIndex upsert, got %d", cidx.upserts["S_rcv"])
	}
}
