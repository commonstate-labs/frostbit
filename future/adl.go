package future

import (
	"errors"
	"fmt"
	"math/big"
	"sort"
)

func nonNegBig(v *big.Int) *big.Int {
	if v == nil || v.Sign() <= 0 {
		return new(big.Int)
	}
	return new(big.Int).Set(v)
}

func minBig(a, b *big.Int) *big.Int {
	if a.Cmp(b) <= 0 {
		return new(big.Int).Set(a)
	}
	return new(big.Int).Set(b)
}

func maxBig(a, b *big.Int) *big.Int {
	if a.Cmp(b) >= 0 {
		return new(big.Int).Set(a)
	}
	return new(big.Int).Set(b)
}

func compareTier1(a, b *Position, pnlA, pnlB, scoreA, scoreB *big.Int) bool {
	zeroA := a.Margin == nil || a.Margin.Sign() <= 0
	zeroB := b.Margin == nil || b.Margin.Sign() <= 0
	if zeroA != zeroB {
		return zeroA
	}
	if zeroA {
		if cmp := pnlA.Cmp(pnlB); cmp != 0 {
			return cmp > 0
		}
		return a.ID < b.ID
	}
	if cmp := scoreA.Cmp(scoreB); cmp != 0 {
		return cmp > 0
	}
	return a.ID < b.ID
}

                                                                                   
                                                                                                
func RankADLCandidates(positions []*Position, markPrice *big.Int, targetSide Side) []ADLCandidate {
	type item struct {
		pos   *Position
		pnl   *big.Int
		score *big.Int
	}
	var items []item
	for _, pos := range positions {
		if pos == nil || pos.Status != StatusOpen || pos.Side != targetSide || pos.Quantity == nil || pos.Quantity.Sign() <= 0 {
			continue
		}
		pnl := adlAvailablePnL(pos, markPrice, pos.Quantity)
		if pnl.Sign() <= 0 {
			continue
		}
		notional := CalcNotional(pos.Quantity, markPrice)
		items = append(items, item{pos: pos, pnl: pnl, score: CalcADLScore(pnl, notional, pos.Margin)})
	}
	sort.Slice(items, func(i, j int) bool {
		return compareTier1(items[i].pos, items[j].pos, items[i].pnl, items[j].pnl, items[i].score, items[j].score)
	})
	candidates := make([]ADLCandidate, len(items))
	for i, it := range items {
		candidates[i] = ADLCandidate{
			PositionID: it.pos.ID,
			Owner:      it.pos.Owner,
			Score:      it.score,
			Quantity:   new(big.Int).Set(it.pos.Quantity),
		}
	}
	return candidates
}

                                                                                     
                                                                                                  
                                                                                                                  
func RankDeleverageCandidates(positions []*Position, markPrice *big.Int, targetSide Side) (tier1, tier2 []*Position) {
	type t1Item struct {
		pos   *Position
		pnl   *big.Int
		score *big.Int
	}
	type t2Item struct {
		pos *Position
		pnl *big.Int
	}
	var t1 []t1Item
	var t2 []t2Item
	for _, pos := range positions {
		if pos == nil || pos.Status != StatusOpen || pos.Side != targetSide || pos.Quantity == nil || pos.Quantity.Sign() <= 0 {
			continue
		}
		pnl := adlAvailablePnL(pos, markPrice, pos.Quantity)
		if pnl.Sign() > 0 {
			notional := CalcNotional(pos.Quantity, markPrice)
			t1 = append(t1, t1Item{pos: pos, pnl: pnl, score: CalcADLScore(pnl, notional, pos.Margin)})
		} else {
			t2 = append(t2, t2Item{pos: pos, pnl: pnl})
		}
	}
	sort.Slice(t1, func(i, j int) bool {
		return compareTier1(t1[i].pos, t1[j].pos, t1[i].pnl, t1[j].pnl, t1[i].score, t1[j].score)
	})
	sort.Slice(t2, func(i, j int) bool {
		lhs := new(big.Int).Mul(t2[i].pnl, t2[j].pos.Quantity) // safe-math-ok: 有符号单位亏损交叉乘法比较，无余额写入
		rhs := new(big.Int).Mul(t2[j].pnl, t2[i].pos.Quantity) // safe-math-ok: 有符号单位亏损交叉乘法比较，无余额写入
		if cmp := lhs.Cmp(rhs); cmp != 0 {
			return cmp > 0
		}
		return t2[i].pos.ID < t2[j].pos.ID
	})
	tier1 = make([]*Position, len(t1))
	for i, it := range t1 {
		tier1[i] = it.pos
	}
	tier2 = make([]*Position, len(t2))
	for i, it := range t2 {
		tier2[i] = it.pos
	}
	return tier1, tier2
}

type deleverageLegPlan struct {
	before         *Position
	reduceQty      *big.Int
	segPnL         *big.Int
	nextRemainder  *big.Int
	releasedMargin *big.Int
	collectedLoss  *big.Int                      
	resetBasis     bool                                       
}

type sideDeleveragePlan struct {
	tier1         []deleverageLegPlan
	tier2         []deleverageLegPlan
	grossProfit   *big.Int
	collectedLoss *big.Int
	selectedQty   *big.Int
}

func planSideDeleverage(positions []*Position, markPrice *big.Int, targetSide Side, targetQty *big.Int) sideDeleveragePlan {
	plan := sideDeleveragePlan{
		grossProfit:   new(big.Int),
		collectedLoss: new(big.Int),
		selectedQty:   new(big.Int),
	}
	if targetQty == nil || targetQty.Sign() <= 0 {
		return plan
	}
	tier1Pos, tier2Pos := RankDeleverageCandidates(positions, markPrice, targetSide)
	rem := new(big.Int).Set(targetQty)
	addFrom := func(list []*Position) {
		for _, pos := range list {
			if rem.Sign() <= 0 {
				break
			}
			reduceQty := minBig(rem, pos.Quantity)
			segPnL, nextRem := previewIncrementalClosePnL(pos, reduceQty, markPrice)
			relMargin := previewMarginRelease(pos, reduceQty)
			leg := deleverageLegPlan{
				before:         clonePositionForUpdate(pos),
				reduceQty:      reduceQty,
				segPnL:         segPnL,
				nextRemainder:  nextRem,
				releasedMargin: relMargin,
				collectedLoss:  new(big.Int),
			}
			if segPnL.Sign() > 0 {
				plan.tier1 = append(plan.tier1, leg)
				plan.grossProfit.Add(plan.grossProfit, segPnL)
			} else {
				loss := new(big.Int).Neg(segPnL)
				if reduceQty.Cmp(pos.Quantity) < 0 && loss.Cmp(relMargin) > 0 && pos.Margin != nil && pos.Margin.Cmp(loss) > 0 {
					leg.releasedMargin = new(big.Int).Set(loss)
					leg.collectedLoss = new(big.Int).Set(loss)
					leg.resetBasis = true
				} else {
					leg.collectedLoss = minBig(relMargin, loss)
				}
				plan.tier2 = append(plan.tier2, leg)
				plan.collectedLoss.Add(plan.collectedLoss, leg.collectedLoss)
			}
			plan.selectedQty.Add(plan.selectedQty, reduceQty)
			rem.Sub(rem, reduceQty)
		}
	}
	addFrom(tier1Pos)
	addFrom(tier2Pos)
	return plan
}

func splitJointWithhold(wTarget, gS, gL, dL, dS *big.Int) (wS, wL *big.Int) {
	if wTarget.Sign() <= 0 {
		return new(big.Int), new(big.Int)
	}
	if gL.Sign() <= 0 {
		return minBig(wTarget, gS), new(big.Int)
	}
	if gS.Sign() <= 0 {
		return new(big.Int), minBig(wTarget, gL)
	}
	aS, aL := dL, dS
	aSum := new(big.Int).Add(aS, aL) // safe-math-ok: 双向穿仓权重求和，仅用于分摊比例分母
	if aSum.Sign() <= 0 {
		aS, aL = gS, gL
		aSum = new(big.Int).Add(aS, aL) // safe-math-ok: 双向盈利权重求和，仅用于分摊比例分母
	}
	wS0 := MulDivFloor(wTarget, aS, aSum)
	wL0 := new(big.Int).Sub(wTarget, wS0) // safe-math-ok: wS0<=wTarget，余数由 Long 侧承接，零尾差
	if wS0.Cmp(gS) > 0 {
		return new(big.Int).Set(gS), new(big.Int).Sub(wTarget, gS) // safe-math-ok: wTarget<=gS+gL，溢出由另一侧承接
	}
	if wL0.Cmp(gL) > 0 {
		return new(big.Int).Sub(wTarget, gL), new(big.Int).Set(gL) // safe-math-ok: wTarget<=gS+gL，溢出由另一侧承接
	}
	return wS0, wL0
}

                                                                                
                                                                                                                                
                                                                                                                                  
func (e *Engine) DeleverageLiquidatedBatch(pair string, markPrice *big.Int, batch LiquidationDeleverageBatch) ([]ADLResult, error) {
	if batch.IsEmpty() {
		return nil, nil
	}
	if e.insurance == nil {
		return nil, fmt.Errorf("deleverage batch for %s: insurance store is nil", pair)
	}
	if markPrice == nil || markPrice.Sign() <= 0 {
		var err error
		markPrice, err = e.markPrice.GetMarkPrice(pair)
		if err != nil {
			return nil, err
		}
	}
	cfg, err := e.GetMarketConfig(pair)
	if err != nil {
		return nil, err
	}
	positions, err := e.positions.GetAllOpenPositions(pair)
	if err != nil {
		return nil, err
	}
	iAfter, err := e.insurance.GetBalance(pair)
	if err != nil {
		return nil, fmt.Errorf("load deleverage insurance balance for %s: %w", pair, err)
	}
	iAfter = nonNegBig(iAfter)

	                                                                      
	lNet := new(big.Int)
	oiLong, oiShort := new(big.Int), new(big.Int)
	for _, pos := range positions {
		if pos == nil || pos.Status != StatusOpen || pos.Quantity == nil || pos.Quantity.Sign() <= 0 {
			continue
		}
		pnl := adlAvailablePnL(pos, markPrice, pos.Quantity)
		negM := new(big.Int).Neg(nonNegBig(pos.Margin))
		if pnl.Cmp(negM) > 0 {
			lNet.Add(lNet, pnl)
		} else {
			lNet.Add(lNet, negM)
		}
		if pos.Side == Long {
			oiLong.Add(oiLong, pos.Quantity)
		} else if pos.Side == Short {
			oiShort.Add(oiShort, pos.Quantity)
		}
	}

	qL, mL, dL := nonNegBig(batch.LongQty), nonNegBig(batch.LongMarginLost), nonNegBig(batch.LongShortfall)
	qS, mS, dS := nonNegBig(batch.ShortQty), nonNegBig(batch.ShortMarginLost), nonNegBig(batch.ShortShortfall)

	                           
	netCancel := new(big.Int)
	if qL.Sign() > 0 && qS.Sign() > 0 {
		minQ := minBig(qL, qS)
		if lNet.Cmp(iAfter) <= 0 {
			netCancel = minQ
		} else {
			overflow := maxBig(new(big.Int), maxBig(new(big.Int).Sub(qL, oiShort), new(big.Int).Sub(qS, oiLong))) // safe-math-ok: 夹紧下界 0 后用于强制重叠净额
			netCancel = minBig(minQ, overflow)
		}
	}
	dSQty := new(big.Int).Sub(qL, netCancel) // safe-math-ok: netCancel<=qL
	dLQty := new(big.Int).Sub(qS, netCancel) // safe-math-ok: netCancel<=qS

	planS := planSideDeleverage(positions, markPrice, Short, dSQty)
	planL := planSideDeleverage(positions, markPrice, Long, dLQty)

	                              
	mUnmatched, dUnmatched := new(big.Int), new(big.Int)
	if unmatchedS := new(big.Int).Sub(dSQty, planS.selectedQty); unmatchedS.Sign() > 0 && qL.Sign() > 0 { // safe-math-ok: 仅在 >0 时按未匹配比例补偿
		dUnmatched.Add(dUnmatched, MulDivFloor(dL, unmatchedS, qL))
		mUnmatched.Add(mUnmatched, MulDivFloor(mL, unmatchedS, qL))
	}
	if unmatchedL := new(big.Int).Sub(dLQty, planL.selectedQty); unmatchedL.Sign() > 0 && qS.Sign() > 0 { // safe-math-ok: 仅在 >0 时按未匹配比例补偿
		dUnmatched.Add(dUnmatched, MulDivFloor(dS, unmatchedL, qS))
		mUnmatched.Add(mUnmatched, MulDivFloor(mS, unmatchedL, qS))
	}

	                     
	lColl := new(big.Int).Add(planS.collectedLoss, planL.collectedLoss)      // safe-math-ok: 两侧 Tier 2 实收亏损之和
	iAvailable := new(big.Int).Add(iAfter, lColl)                            // safe-math-ok: 保险余额加 Tier 2 实收亏损
	gTotal := new(big.Int).Add(planS.grossProfit, planL.grossProfit)         // safe-math-ok: 两侧 Tier 1 毛盈利之和
	dTotal := new(big.Int).Add(dL, dS)                                       // safe-math-ok: 双向穿仓缺口之和
	lEff := new(big.Int).Add(lNet, new(big.Int).Add(mUnmatched, dUnmatched)) // safe-math-ok: 非负资金缺口与未匹配补偿求和
	deficit := maxBig(new(big.Int), new(big.Int).Sub(lEff, iAfter))          // safe-math-ok: 夹紧下界 0 计算保险基金缺口
	wSolvency := minBig(dTotal, deficit)
	wLiquidity := maxBig(new(big.Int), new(big.Int).Sub(gTotal, iAvailable)) // safe-math-ok: 夹紧下界 0 计算流动性缺口
	wTarget := minBig(maxBig(wSolvency, wLiquidity), gTotal)

	wS, wL := splitJointWithhold(wTarget, planS.grossProfit, planL.grossProfit, dL, dS)

	var applied []adlAppliedChange
	resS := ADLResult{TotalCovered: new(big.Int), TotalReducedQty: new(big.Int)}
	resL := ADLResult{TotalCovered: new(big.Int), TotalReducedQty: new(big.Int)}

	applyTier2 := func(legs []deleverageLegPlan, out *ADLResult) error {
		for _, leg := range legs {
			before := clonePositionForUpdate(leg.before)
			next := clonePositionForUpdate(leg.before)
			if leg.collectedLoss.Sign() > 0 {
				if err := e.DepositInsuranceFund(pair, leg.collectedLoss); err != nil {
					return e.rollbackADL(applied, cfg, fmt.Errorf("deposit tier2 deleverage loss for %s: %w", next.ID, err))
				}
			}
			refund := new(big.Int).Sub(leg.releasedMargin, leg.collectedLoss) // safe-math-ok: collectedLoss<=releasedMargin
			if refund.Sign() > 0 {
				if err := e.balance.AddBalance(next.Owner, cfg.QuoteToken, refund); err != nil {
					cause := fmt.Errorf("credit tier2 deleverage margin for %s: %w", next.ID, err)
					if rerr := e.deductADLInsurance(pair, leg.collectedLoss); rerr != nil {
						cause = errors.Join(cause, rerr)
					}
					return e.rollbackADL(applied, cfg, cause)
				}
			}
			paidPnL := new(big.Int).Neg(leg.collectedLoss)
			e.accumulateClose(next, leg.reduceQty, markPrice, paidPnL)
			reduceEntryNotional(next, leg.reduceQty)
			if leg.reduceQty.Cmp(next.Quantity) >= 0 {
				next.Status = terminalDeleverageStatus(next)
				next.Quantity = new(big.Int)
				next.Margin = new(big.Int)
				clearMarginBasis(next)
				next.ClosePnLRemainder = new(big.Int)
				next.CloseHeight = e.currentHeight
			} else {
				if leg.resetBasis {
					next.Quantity = new(big.Int).Sub(next.Quantity, leg.reduceQty)      // safe-math-ok: 部分减仓分支
					next.Margin = new(big.Int).Sub(next.Margin, leg.releasedMargin)     // safe-math-ok: 规划阶段保证 Margin > loss
					resetMarginBasis(next)
				} else {
					advanceMarginBasis(next, leg.reduceQty)
					next.Quantity = new(big.Int).Sub(next.Quantity, leg.reduceQty)      // safe-math-ok: 部分减仓分支
					next.Margin = new(big.Int).Sub(next.Margin, leg.releasedMargin)     // safe-math-ok: previewMarginRelease 限幅
				}
				next.ClosePnLRemainder = leg.nextRemainder
			}
			if err := e.setPosition(next); err != nil {
				cause := fmt.Errorf("persist tier2 deleverage %s: %w", next.ID, err)
				if refund.Sign() > 0 {
					if rerr := e.balance.DeductBalance(next.Owner, cfg.QuoteToken, refund); rerr != nil {
						cause = errors.Join(cause, rerr)
					}
				}
				if rerr := e.deductADLInsurance(pair, leg.collectedLoss); rerr != nil {
					cause = errors.Join(cause, rerr)
				}
				return e.rollbackADL(applied, cfg, cause)
			}
			if next.Status != StatusOpen {
				e.removeLiqIndex(next)
			} else {
				e.updateLiqIndex(next, cfg)
			}
			applied = append(applied, adlAppliedChange{
				before:             before,
				balanceCredit:      new(big.Int).Set(refund),
				insuranceDeposited: new(big.Int).Set(leg.collectedLoss),
			})
			out.TotalReducedQty.Add(out.TotalReducedQty, leg.reduceQty)
			out.Reduced = append(out.Reduced, ADLReducedPosition{
				PositionID:      before.ID,
				Owner:           before.Owner,
				ReducedQuantity: new(big.Int).Set(leg.reduceQty),
				SettlePrice:     new(big.Int).Set(markPrice),
				GrossProfit:     new(big.Int).Set(leg.segPnL),
				WithheldProfit:  new(big.Int),
				PaidProfit:      paidPnL,
			})
		}
		return nil
	}

	applyTier1 := func(legs []deleverageLegPlan, withholdBudget *big.Int, out *ADLResult) error {
		wRem := nonNegBig(withholdBudget)
		for _, leg := range legs {
			before := clonePositionForUpdate(leg.before)
			next := clonePositionForUpdate(leg.before)
			withheld := minBig(wRem, leg.segPnL)
			paid := new(big.Int).Sub(leg.segPnL, withheld) // safe-math-ok: withheld<=segPnL
			wRem.Sub(wRem, withheld)

			if paid.Sign() > 0 {
				consumed, unpaid, err := e.WithdrawInsuranceFund(pair, paid)
				if err != nil {
					return e.rollbackADL(applied, cfg, fmt.Errorf("pay deleverage profit for %s: %w", next.ID, err))
				}
				if unpaid.Sign() > 0 || consumed.Cmp(paid) != 0 {
					cause := fmt.Errorf("pay deleverage profit for %s: insurance changed during settlement", next.ID)
					if rerr := e.restoreADLInsurance(pair, consumed); rerr != nil {
						cause = errors.Join(cause, rerr)
					}
					return e.rollbackADL(applied, cfg, cause)
				}
			}
			balanceCredit := new(big.Int).Add(leg.releasedMargin, paid) // safe-math-ok: 实付利润先经保险池实扣
			if balanceCredit.Sign() > 0 {
				if err := e.balance.AddBalance(next.Owner, cfg.QuoteToken, balanceCredit); err != nil {
					cause := fmt.Errorf("credit deleverage margin/profit for %s: %w", next.ID, err)
					if rerr := e.restoreADLInsurance(pair, paid); rerr != nil {
						cause = errors.Join(cause, rerr)
					}
					return e.rollbackADL(applied, cfg, cause)
				}
			}

			e.accumulateClose(next, leg.reduceQty, markPrice, paid)
			next.ADLWithheldPnL = biAdd(next.ADLWithheldPnL, withheld)
			reduceEntryNotional(next, leg.reduceQty)
			advanceMarginBasis(next, leg.reduceQty)
			if leg.reduceQty.Cmp(next.Quantity) >= 0 {
				next.Status = terminalDeleverageStatus(next)
				next.Quantity = new(big.Int)
				next.Margin = new(big.Int)
				clearMarginBasis(next)
				next.ClosePnLRemainder = new(big.Int)
				next.CloseHeight = e.currentHeight
			} else {
				next.Quantity = new(big.Int).Sub(next.Quantity, leg.reduceQty)  // safe-math-ok: 部分减仓分支
				next.Margin = new(big.Int).Sub(next.Margin, leg.releasedMargin) // safe-math-ok: previewMarginRelease 限幅
				next.ClosePnLRemainder = leg.nextRemainder
			}
			if err := e.setPosition(next); err != nil {
				cause := fmt.Errorf("persist tier1 deleverage %s: %w", next.ID, err)
				if balanceCredit.Sign() > 0 {
					if rerr := e.balance.DeductBalance(next.Owner, cfg.QuoteToken, balanceCredit); rerr != nil {
						cause = errors.Join(cause, rerr)
					}
				}
				if rerr := e.restoreADLInsurance(pair, paid); rerr != nil {
					cause = errors.Join(cause, rerr)
				}
				return e.rollbackADL(applied, cfg, cause)
			}
			if next.Status != StatusOpen {
				e.removeLiqIndex(next)
			} else {
				e.updateLiqIndex(next, cfg)
			}
			applied = append(applied, adlAppliedChange{
				before:        before,
				balanceCredit: new(big.Int).Set(balanceCredit),
				insurancePaid: new(big.Int).Set(paid),
			})
			out.TotalCovered.Add(out.TotalCovered, withheld)
			out.TotalReducedQty.Add(out.TotalReducedQty, leg.reduceQty)
			out.Reduced = append(out.Reduced, ADLReducedPosition{
				PositionID:      before.ID,
				Owner:           before.Owner,
				ReducedQuantity: new(big.Int).Set(leg.reduceQty),
				SettlePrice:     new(big.Int).Set(markPrice),
				GrossProfit:     new(big.Int).Set(leg.segPnL),
				WithheldProfit:  new(big.Int).Set(withheld),
				PaidProfit:      new(big.Int).Set(paid),
			})
		}
		return nil
	}

	                                                           
	if err := applyTier2(planS.tier2, &resS); err != nil {
		return nil, err
	}
	if err := applyTier2(planL.tier2, &resL); err != nil {
		return nil, err
	}
	                                                           
	if err := applyTier1(planS.tier1, wS, &resS); err != nil {
		return nil, err
	}
	if err := applyTier1(planL.tier1, wL, &resL); err != nil {
		return nil, err
	}

	                              
	totalWithheld := new(big.Int).Add(wS, wL) // safe-math-ok: 两侧实际扣留总额
	if uncovered := new(big.Int).Sub(wSolvency, totalWithheld); uncovered.Sign() > 0 { // safe-math-ok: 仅在 >0 时记录未覆盖穿仓缺口
		if err := e.recordADLShortfall(pair, uncovered); err != nil {
			return nil, e.rollbackADL(applied, cfg, err)
		}
	}

	var results []ADLResult
	if len(resS.Reduced) > 0 {
		results = append(results, resS)
	}
	if len(resL.Reduced) > 0 {
		results = append(results, resL)
	}
	return results, nil
}

func terminalDeleverageStatus(pos *Position) PositionStatus {
	if pos != nil && pos.ADLWithheldPnL != nil && pos.ADLWithheldPnL.Sign() > 0 {
		return StatusADLClosed
	}
	return StatusInsuredDeleveraged
}

type adlAppliedChange struct {
	before             *Position
	balanceCredit      *big.Int
	insurancePaid      *big.Int
	insuranceDeposited *big.Int
}

                                                                            
                                          
func (e *Engine) rollbackADL(applied []adlAppliedChange, cfg *MarketConfig, cause error) error {
	err := cause
	for i := len(applied) - 1; i >= 0; i-- {
		change := applied[i]
		if change.before == nil {
			continue
		}
		if rerr := e.positions.SetPosition(clonePositionForUpdate(change.before)); rerr != nil {
			err = errors.Join(err, fmt.Errorf("restore ADL position %s: %w", change.before.ID, rerr))
		} else {
			e.updateLiqIndex(change.before, cfg)
		}
		if change.balanceCredit != nil && change.balanceCredit.Sign() > 0 {
			if rerr := e.balance.DeductBalance(change.before.Owner, cfg.QuoteToken, change.balanceCredit); rerr != nil {
				err = errors.Join(err, fmt.Errorf("restore ADL balance for %s: %w", change.before.ID, rerr))
			}
		}
		if rerr := e.restoreADLInsurance(change.before.Pair, change.insurancePaid); rerr != nil {
			err = errors.Join(err, rerr)
		}
		if rerr := e.deductADLInsurance(change.before.Pair, change.insuranceDeposited); rerr != nil {
			err = errors.Join(err, rerr)
		}
	}
	return err
}

func (e *Engine) restoreADLInsurance(pair string, amount *big.Int) error {
	if amount == nil || amount.Sign() <= 0 {
		return nil
	}
	current, err := e.insurance.GetBalance(pair)
	if err != nil {
		return fmt.Errorf("restore ADL insurance for %s: %w", pair, err)
	}
	if current == nil {
		current = new(big.Int)
	}
	if err := e.insurance.SetBalance(pair, new(big.Int).Add(current, amount)); err != nil { // safe-math-ok: 补偿返还先前实际扣除的保险额
		return fmt.Errorf("restore ADL insurance for %s: %w", pair, err)
	}
	return nil
}

func (e *Engine) deductADLInsurance(pair string, amount *big.Int) error {
	if amount == nil || amount.Sign() <= 0 {
		return nil
	}
	current, err := e.insurance.GetBalance(pair)
	if err != nil {
		return fmt.Errorf("revert ADL insurance deposit for %s: %w", pair, err)
	}
	if current == nil || current.Cmp(amount) < 0 {
		return fmt.Errorf("revert ADL insurance deposit for %s: balance %v below %s", pair, current, amount)
	}
	if err := e.insurance.SetBalance(pair, new(big.Int).Sub(current, amount)); err != nil { // safe-math-ok: 已验证 current>=amount，补偿撤销 Tier 2 入金
		return fmt.Errorf("revert ADL insurance deposit for %s: %w", pair, err)
	}
	return nil
}

func adlAvailablePnL(pos *Position, markPrice, quantity *big.Int) *big.Int {
	pnl, _ := previewIncrementalClosePnL(pos, quantity, markPrice)
	return pnl
}

func (e *Engine) recordADLShortfall(pair string, amount *big.Int) error {
	if amount == nil || amount.Sign() <= 0 {
		return nil
	}
	if e.insurance == nil {
		return fmt.Errorf("record ADL shortfall for %s: insurance store is nil", pair)
	}
	if err := e.insurance.AddShortfall(pair, amount); err != nil {
		return fmt.Errorf("record ADL shortfall for %s: %w", pair, err)
	}
	return nil
}
