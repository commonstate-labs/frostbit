package consensus

import (
	"math/big"
	"sort"

	"dex/pb"
	"dex/protocol"
)

const (
	secondsPerMinute = 60
	secondsPerDay    = 86400
	secondsPerWeek   = 7 * secondsPerDay
	minutesPerWeek   = 7 * 24 * 60         
	                                                                                
	unixEpochWeekdayOffsetSec = 3 * secondsPerDay
)

                                                                                                
type OrderBookLevel struct {
	PriceWad *big.Int
	Qty      *big.Int
}

                                                                                                               
type ClosedTradeSample struct {
	PriceWad    *big.Int
	Notional    *big.Int                               
	IsSelfTrade bool
}

                                                                         
type ClosedRefResult struct {
	NextRefWad   *big.Int
	ImpactMidWad *big.Int
	BidImpactWad *big.Int
	AskImpactWad *big.Int
	MinDepthDai  *big.Int
	SpreadBps    uint64
	ThinBook     bool
	HasVwap      bool
	VwapWad      *big.Int
}

                                                                          
type SessionAdvanceInput struct {
	Market          *pb.OracleMarket
	BlockTsSec      int64
	Height          uint64
	FeedUnavailable bool                                                                              
	ExtPriceValid   bool
	ExtPriceWad     *big.Int
	ExtPriceHeight  uint64                                                                                               
	ExtIssue        pb.OracleProtectionReason
	HasClosedTick   bool
	ClosedRef       *ClosedRefResult
}

                                                                     
type MarketPermissions struct {
	CanOpenNewRisk   bool
	CanClosePosition bool
	CanLiquidate     bool
	CanSettleFunding bool
	CanCancel        bool
	CanAddMargin     bool
}

func utcWeekMinute(tsSec int64) uint32 {
	weekSec := ((tsSec + unixEpochWeekdayOffsetSec) % secondsPerWeek + secondsPerWeek) % secondsPerWeek
	return uint32(weekSec / secondsPerMinute)
}

func weekStartMondayUTC(tsSec int64) int64 {
	weekSec := ((tsSec + unixEpochWeekdayOffsetSec) % secondsPerWeek + secondsPerWeek) % secondsPerWeek
	return tsSec - weekSec
}

                                                                                                                           
func IsScheduledOpen(sched *pb.OracleMarketSchedule, blockTsSec int64) bool {
	if sched == nil {
		return true
	}
	for _, h := range sched.Holidays {
		if h != nil && h.StartTs <= blockTsSec && blockTsSec < h.EndTs {
			return false
		}
	}
	if sched.Is_24X7 {
		return true
	}
	wm := utcWeekMinute(blockTsSec)
	for _, w := range sched.OpenWindows {
		if w != nil && w.StartWeekMinute <= wm && wm < w.EndWeekMinute {
			return true
		}
	}
	return false
}

                                                                                                                                     
func NextScheduleBoundary(sched *pb.OracleMarketSchedule, blockTsSec int64) int64 {
	if sched == nil || (sched.Is_24X7 && len(sched.Holidays) == 0) {
		return 0
	}
	var cands []int64
	for _, h := range sched.Holidays {
		if h == nil {
			continue
		}
		if h.StartTs > blockTsSec {
			cands = append(cands, h.StartTs)
		}
		if h.EndTs > blockTsSec {
			cands = append(cands, h.EndTs)
		}
	}
	if !sched.Is_24X7 {
		baseMon := weekStartMondayUTC(blockTsSec)
		for wk := int64(0); wk < 2; wk++ {
			wkBase := baseMon + wk*secondsPerWeek
			for _, w := range sched.OpenWindows {
				if w == nil {
					continue
				}
				s := wkBase + int64(w.StartWeekMinute)*secondsPerMinute
				e := wkBase + int64(w.EndWeekMinute)*secondsPerMinute
				if s > blockTsSec {
					cands = append(cands, s)
				}
				if e > blockTsSec {
					cands = append(cands, e)
				}
			}
		}
	}
	if len(cands) == 0 {
		return 0
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i] < cands[j] })
	curOpen := IsScheduledOpen(sched, blockTsSec)
	var prev int64
	for i, ts := range cands {
		if i > 0 && ts == prev {
			continue
		}
		prev = ts
		if IsScheduledOpen(sched, ts) != curOpen {
			return ts
		}
	}
	return cands[0]
}

                                                                                                                                 
func computeSideImpact(levels []OrderBookLevel, impactNotional *big.Int) (totalDepth *big.Int, impactPrice *big.Int, enough bool) {
	totalDepth = new(big.Int)
	limit := len(levels)
	if limit > protocol.OracleClosedBookDepthLevels {
		limit = protocol.OracleClosedBookDepthLevels
	}
	rem := new(big.Int).Set(impactNotional)
	accNotional := new(big.Int)
	accQty := new(big.Int)

	for i := 0; i < limit; i++ {
		lv := levels[i]
		if lv.PriceWad == nil || lv.Qty == nil || lv.PriceWad.Sign() <= 0 || lv.Qty.Sign() <= 0 {
			continue
		}
		notional := MulDivHalfUp(lv.PriceWad, lv.Qty, ContractQtyScale)
		if notional == nil || notional.Sign() <= 0 {
			continue
		}
		totalDepth.Add(totalDepth, notional)
		if rem.Sign() > 0 {
			if notional.Cmp(rem) <= 0 {
				accNotional.Add(accNotional, notional)
				accQty.Add(accQty, lv.Qty)
				rem.Sub(rem, notional)
			} else {
				takeQty := MulDivHalfUp(rem, ContractQtyScale, lv.PriceWad)
				if takeQty != nil && takeQty.Sign() > 0 {
					accNotional.Add(accNotional, rem)
					accQty.Add(accQty, takeQty)
				}
				rem.SetInt64(0)
			}
		}
	}
	if rem.Sign() > 0 || accQty.Sign() <= 0 {
		return totalDepth, nil, false
	}
	return totalDepth, MulDivHalfUp(accNotional, ContractQtyScale, accQty), true
}

                                                                                        
                                                                                                                                                
func ComputeClosedInternalRef(
	sched *pb.OracleMarketSchedule,
	anchorWad, prevRefWad *big.Int,
	bids, asks []OrderBookLevel,
	trades []ClosedTradeSample,
) ClosedRefResult {
	res := ClosedRefResult{ThinBook: true}
	if prevRefWad != nil && prevRefWad.Sign() > 0 {
		res.NextRefWad = new(big.Int).Set(prevRefWad)
	}
	if sched == nil || anchorWad == nil || anchorWad.Sign() <= 0 || prevRefWad == nil || prevRefWad.Sign() <= 0 {
		return res
	}
	impactNotional, ok1 := ParsePositiveBigInt(sched.ClosedImpactNotional)
	minDepth, ok2 := ParsePositiveBigInt(sched.ClosedMinDepth)
	if !ok1 || !ok2 || len(bids) == 0 || len(asks) == 0 {
		return res
	}
	bestBid, bestAsk := bids[0].PriceWad, asks[0].PriceWad
	if bestBid == nil || bestAsk == nil || bestBid.Sign() <= 0 || bestAsk.Sign() <= 0 || bestBid.Cmp(bestAsk) >= 0 {
		return res
	}

	bidDepth, bidImpact, bidOK := computeSideImpact(bids, impactNotional)
	askDepth, askImpact, askOK := computeSideImpact(asks, impactNotional)
	minSide := bidDepth
	if askDepth.Cmp(minSide) < 0 {
		minSide = askDepth
	}
	res.MinDepthDai = new(big.Int).Set(minSide)
	res.BidImpactWad = bidImpact
	res.AskImpactWad = askImpact

	mid := MulDivHalfUp(new(big.Int).Add(bestBid, bestAsk), bigOne, bigTwo)
	spread := new(big.Int).Sub(bestAsk, bestBid)
	spreadBps := new(big.Int).Mul(spread, bigBpsDenom)
	spreadBps.Quo(spreadBps, mid)
	if spreadBps.IsUint64() {
		res.SpreadBps = spreadBps.Uint64()
	} else {
		res.SpreadBps = BpsDenom + 1
	}

	                                                                                                
	lhsSpread := new(big.Int).Mul(spread, bigBpsDenom)
	rhsSpread := new(big.Int).Mul(mid, big.NewInt(int64(sched.ClosedMaxSpreadBps)))
	if !bidOK || !askOK || minSide.Cmp(minDepth) < 0 || lhsSpread.Cmp(rhsSpread) > 0 {
		return res
	}

	impactMid := MulDivHalfUp(new(big.Int).Add(bidImpact, askImpact), bigOne, bigTwo)
	res.ImpactMidWad = impactMid
	res.ThinBook = false

	                                                           
	minTradeVol := bigZero
	if v, ok := ParseNonNegBigInt(sched.ClosedMinTradeNotional); ok {
		minTradeVol = v
	}
	sumPN := new(big.Int)
	sumN := new(big.Int)
	for _, tr := range trades {
		if tr.IsSelfTrade || tr.PriceWad == nil || tr.Notional == nil || tr.PriceWad.Sign() <= 0 || tr.Notional.Cmp(minTradeVol) < 0 {
			continue
		}
		if sched.ClosedTradeOutlierBps > 0 && !WithinDevBps(tr.PriceWad, impactMid, sched.ClosedTradeOutlierBps) {
			continue
		}
		sumPN.Add(sumPN, new(big.Int).Mul(tr.PriceWad, tr.Notional))
		sumN.Add(sumN, tr.Notional)
	}

	rawTarget := new(big.Int).Set(impactMid)
	if sumN.Sign() > 0 {
		vwap := MulDivHalfUp(sumPN, bigOne, sumN)
		res.HasVwap = true
		res.VwapWad = vwap
		if w := uint64(sched.ClosedTradeWeightBps); w > 0 && w <= BpsDenom {
			t1 := new(big.Int).Mul(vwap, big.NewInt(int64(w)))
			t2 := new(big.Int).Mul(impactMid, big.NewInt(int64(BpsDenom-w)))
			rawTarget = MulDivHalfUp(t1.Add(t1, t2), bigOne, bigBpsDenom)
		}
	}

	                                                                            
	lo := new(big.Int).Mul(anchorWad, big.NewInt(int64(BpsDenom)-int64(sched.ClosedMaxDevBps)))
	lo.Quo(lo, bigBpsDenom)
	hi := new(big.Int).Mul(anchorWad, big.NewInt(int64(BpsDenom)+int64(sched.ClosedMaxDevBps)))
	hi.Quo(hi, bigBpsDenom)
	clampedTarget := clampBigInt(rawTarget, lo, hi)

	emaWin := int64(sched.ClosedEmaWindow)
	if emaWin < 1 {
		emaWin = 1
	}
	ewmaNum := new(big.Int).Mul(prevRefWad, big.NewInt(emaWin-1))
	ewmaNum.Add(ewmaNum, clampedTarget)
	ewma := new(big.Int).Quo(ewmaNum, big.NewInt(emaWin))

	stepCap := new(big.Int).Mul(prevRefWad, big.NewInt(int64(sched.ClosedMaxStepBps)))
	stepCap.Quo(stepCap, bigBpsDenom)
	if stepCap.Cmp(bigOne) < 0 {
		stepCap.Set(bigOne)
	}
	stepLo := new(big.Int).Sub(prevRefWad, stepCap)
	stepHi := new(big.Int).Add(prevRefWad, stepCap)
	stepped := clampBigInt(ewma, stepLo, stepHi)
	res.NextRefWad = clampBigInt(stepped, lo, hi)
	return res
}

func cloneMarketRuntime(pair string, prev *pb.OracleMarketRuntimeState) *pb.OracleMarketRuntimeState {
	if prev == nil {
		return &pb.OracleMarketRuntimeState{
			Pair:       pair,
			Protection: pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START,
		}
	}
	return &pb.OracleMarketRuntimeState{
		Pair:                pair,
		SessionMode:         prev.SessionMode,
		Protection:          prev.Protection,
		AnchorIndexWad:      prev.AnchorIndexWad,
		InternalRefWad:      prev.InternalRefWad,
		ReopenConfirmStreak: prev.ReopenConfirmStreak,
		LastPriceHeight:     prev.LastPriceHeight,
		NextScheduleCheckTs: prev.NextScheduleCheckTs,
		ThinBookHalted:      prev.ThinBookHalted,
	}
}

                                                                  
               
                                                                                                                                              
                                                                                                                                                     
                                                                                                                                                                               
func AdvanceMarketSession(prev *pb.OracleMarketRuntimeState, in SessionAdvanceInput) *pb.OracleMarketRuntimeState {
	pair := ""
	if in.Market != nil {
		pair = in.Market.Pair
	}
	next := cloneMarketRuntime(pair, prev)
	if in.Market == nil {
		next.Protection = pb.OracleProtectionReason_ORACLE_PROTECT_MARKET_HALTED
		return next
	}
	sched := in.Market.Schedule
	scheduledOpen := IsScheduledOpen(sched, in.BlockTsSec)
	hasValidExt := !in.FeedUnavailable && in.ExtPriceValid && in.ExtPriceWad != nil && in.ExtPriceWad.Sign() > 0

	prevMode := next.SessionMode
	                        
	switch next.SessionMode {
	case pb.OracleSessionMode_ORACLE_SESSION_NORMAL:
		if !scheduledOpen {
			                                                                                 
			next.SessionMode = pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED
			if !in.FeedUnavailable && next.AnchorIndexWad != "" {
				next.InternalRefWad = next.AnchorIndexWad
			}
			next.ReopenConfirmStreak = 0
			next.ThinBookHalted = false
		} else if hasValidExt {
			pStr := in.ExtPriceWad.String()
			next.AnchorIndexWad = pStr
			next.InternalRefWad = pStr
			next.LastPriceHeight = in.Height
		}

	case pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED:
		if scheduledOpen {
			                                                                               
			next.SessionMode = pb.OracleSessionMode_ORACLE_SESSION_REOPEN_CONFIRM
			next.ReopenConfirmStreak = 0
			next.ThinBookHalted = false
		}

	case pb.OracleSessionMode_ORACLE_SESSION_REOPEN_CONFIRM:
		if !scheduledOpen {
			                                                                                                                    
			next.SessionMode = pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED
			next.ReopenConfirmStreak = 0
			next.ThinBookHalted = true
		}
	}

	                                                       
	switch next.SessionMode {
	case pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED:
		if in.HasClosedTick && in.ClosedRef != nil && !in.Market.HaltedByGov && !in.FeedUnavailable {
			if in.ClosedRef.ThinBook {
				next.ThinBookHalted = true
			} else {
				next.ThinBookHalted = false
				if in.ClosedRef.NextRefWad != nil && in.ClosedRef.NextRefWad.Sign() > 0 {
					next.InternalRefWad = in.ClosedRef.NextRefWad.String()
					next.LastPriceHeight = in.Height
				}
			}
		}

	case pb.OracleSessionMode_ORACLE_SESSION_REOPEN_CONFIRM:
		reqRounds := uint32(1)
		if sched != nil && sched.ReopenConfirmRounds > 0 {
			reqRounds = sched.ReopenConfirmRounds
		}
		if hasValidExt {
			                                                                                                                                         
			enteredReopen := prevMode == pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED
			freshAdvance := in.ExtPriceHeight == 0 || (in.ExtPriceHeight > next.LastPriceHeight && (!enteredReopen || in.ExtPriceHeight == in.Height))
			if freshAdvance {
				if in.ExtPriceHeight > 0 {
					next.LastPriceHeight = in.ExtPriceHeight
				}
				next.ReopenConfirmStreak++
				if next.ReopenConfirmStreak >= reqRounds {
					pStr := in.ExtPriceWad.String()
					next.SessionMode = pb.OracleSessionMode_ORACLE_SESSION_NORMAL
					next.ReopenConfirmStreak = 0
					next.ThinBookHalted = false
					next.AnchorIndexWad = pStr
					next.InternalRefWad = pStr
					next.LastPriceHeight = in.Height
				}
			}
		} else {
			next.ReopenConfirmStreak = 0
		}
	}

	next.NextScheduleCheckTs = NextScheduleBoundary(sched, in.BlockTsSec)

	                                                                     
	hasAnchor := next.LastPriceHeight > 0 && next.InternalRefWad != ""
	switch {
	case in.Market.HaltedByGov:
		next.Protection = pb.OracleProtectionReason_ORACLE_PROTECT_MARKET_HALTED
	case !hasAnchor:
		next.Protection = pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START
	case next.SessionMode == pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED && next.ThinBookHalted:
		next.Protection = pb.OracleProtectionReason_ORACLE_PROTECT_THIN_BOOK_CLOSED
	case next.SessionMode == pb.OracleSessionMode_ORACLE_SESSION_REOPEN_CONFIRM:
		next.Protection = pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE
	case next.SessionMode == pb.OracleSessionMode_ORACLE_SESSION_NORMAL && !hasValidExt:
		if in.ExtIssue != pb.OracleProtectionReason_ORACLE_PROTECT_NONE {
			next.Protection = in.ExtIssue
		} else {
			next.Protection = pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE
		}
	case in.FeedUnavailable:
		next.Protection = pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE
	default:
		next.Protection = pb.OracleProtectionReason_ORACLE_PROTECT_NONE
	}
	return next
}

                                                                                                   
                                                                                                       
func DeriveMarketPermissions(
	market *pb.OracleMarket,
	rt *pb.OracleMarketRuntimeState,
) MarketPermissions {
	if market == nil || rt == nil {
		return MarketPermissions{CanCancel: true, CanAddMargin: true}
	}
	if market.Status == pb.OracleMarketStatus_ORACLE_MARKET_SETTLED ||
		market.Status == pb.OracleMarketStatus_ORACLE_MARKET_DELISTED {
		return MarketPermissions{CanCancel: true}
	}
	protected := market.HaltedByGov ||
		rt.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_NONE ||
		rt.SessionMode == pb.OracleSessionMode_ORACLE_SESSION_REOPEN_CONFIRM ||
		(rt.SessionMode == pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED && rt.ThinBookHalted)
	if protected {
		return MarketPermissions{
			CanOpenNewRisk:   false,
			CanClosePosition: true,
			CanLiquidate:     false,
			CanSettleFunding: false,
			CanCancel:        true,
			CanAddMargin:     true,
		}
	}
	if market.Status == pb.OracleMarketStatus_ORACLE_MARKET_REDUCE_ONLY {
		return MarketPermissions{
			CanOpenNewRisk:   false,
			CanClosePosition: true,
			CanLiquidate:     true,
			CanSettleFunding: true,
			CanCancel:        true,
			CanAddMargin:     true,
		}
	}
	return MarketPermissions{
		CanOpenNewRisk:   true,
		CanClosePosition: true,
		CanLiquidate:     true,
		CanSettleFunding: true,
		CanCancel:        true,
		CanAddMargin:     true,
	}
}
