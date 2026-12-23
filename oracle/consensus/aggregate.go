package consensus

import (
	"math/big"
	"math/bits"
	"sort"

	"dex/pb"
	"dex/protocol"
)

func meetsQuorum(part, total uint64, quorumBps uint32) bool {
	if !hasStrictTwoThirds(part, total) {
		return false
	}
	if quorumBps <= 6667 {
		return true
	}
	if quorumBps > uint32(BpsDenom) {
		quorumBps = uint32(BpsDenom)
	}
	hi1, lo1 := bits.Mul64(part, BpsDenom)
	hi2, lo2 := bits.Mul64(total, uint64(quorumBps))
	return hi1 > hi2 || (hi1 == hi2 && lo1 >= lo2)
}

                                                                                                      
type ValidatorQuote struct {
	Validator    string
	MaturedStake uint64
	Weight       uint64                                                                                 
	PriceWad     *big.Int                        
}

                                                                    
type AggregateFeedResult struct {
	State           *pb.OracleFeedState
	RawMedianWad    *big.Int
	AppliedPriceWad *big.Int
	Applied         bool
	JumpPending     bool
	ParticipatingW  uint64
	InlierW         uint64
	Issue           pb.OracleProtectionReason
}

func resolveValidatorWeight(weight, maturedStake uint64) uint64 {
	w := weight
	if w == 0 {
		w = protocol.ConsensusWeight(maturedStake)
	}
	if w < 1 {
		return 1
	}
	if w > protocol.MaxConsensusWeight {
		return protocol.MaxConsensusWeight
	}
	return w
}

type weightedVal struct {
	val    *big.Int
	weight uint64
}

                                                                                                    
                                                                                  
                                                                            
func WeightedMedianBigInt(items []weightedVal) *big.Int {
	if len(items) == 0 {
		return nil
	}
	sorted := make([]weightedVal, len(items))
	copy(sorted, items)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].val.Cmp(sorted[j].val) < 0 })

	var totalW uint64
	for _, it := range sorted {
		totalW += it.weight
	}
	if totalW == 0 {
		return nil
	}
	var cum uint64
	var pLo, pHi *big.Int
	for _, it := range sorted {
		cum += it.weight
		if pLo == nil && cum*2 >= totalW {
			pLo = it.val
		}
		if cum*2 > totalW {
			pHi = it.val
			break
		}
	}
	if pLo == nil {
		return nil
	}
	if pHi == nil || pLo.Cmp(pHi) == 0 {
		return new(big.Int).Set(pLo)
	}
	sum := new(big.Int).Add(pLo, pHi)
	return MulDivHalfUp(sum, bigOne, bigTwo)
}

func cloneFeedState(feedID string, prev *pb.OracleFeedState) *pb.OracleFeedState {
	if prev == nil {
		return &pb.OracleFeedState{FeedId: feedID}
	}
	return &pb.OracleFeedState{
		FeedId:              feedID,
		PriceWad:            prev.PriceWad,
		UpdatedHeight:       prev.UpdatedHeight,
		UpdatedRound:        prev.UpdatedRound,
		ParticipatingWeight: prev.ParticipatingWeight,
		TotalActiveWeight:   prev.TotalActiveWeight,
		Valid:               prev.Valid,
		PendingJumpPriceWad: prev.PendingJumpPriceWad,
		PendingJumpStreak:   prev.PendingJumpStreak,
		PendingJumpDir:      prev.PendingJumpDir,
		LastIssue:           prev.LastIssue,
	}
}

                                                                                                                      
func AggregateFeedRound(
	feed *pb.OracleFeed,
	prev *pb.OracleFeedState,
	quotes []ValidatorQuote,
	totalActiveWeight uint64,
	round, height uint64,
) AggregateFeedResult {
	return AggregateFeedRoundWithQuorum(feed, prev, quotes, totalActiveWeight, 6667, round, height)
}

                                                                          
                                                                                                                                                       
func AggregateFeedRoundWithQuorum(
	feed *pb.OracleFeed,
	prev *pb.OracleFeedState,
	quotes []ValidatorQuote,
	totalActiveWeight uint64,
	quorumBps uint32,
	round, height uint64,
) AggregateFeedResult {
	feedID := ""
	if feed != nil {
		feedID = feed.FeedId
	}
	next := cloneFeedState(feedID, prev)
	next.TotalActiveWeight = totalActiveWeight
	if feed == nil || totalActiveWeight == 0 {
		next.PendingJumpPriceWad = ""
		next.PendingJumpStreak = 0
		next.PendingJumpDir = 0
		next.LastIssue = pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE
		return AggregateFeedResult{State: next, Issue: next.LastIssue}
	}

	                                                                                                              
	sortedQuotes := make([]ValidatorQuote, len(quotes))
	copy(sortedQuotes, quotes)
	sort.SliceStable(sortedQuotes, func(i, j int) bool { return sortedQuotes[i].Validator < sortedQuotes[j].Validator })

	seen := make(map[string]struct{}, len(sortedQuotes))
	items := make([]weightedVal, 0, len(sortedQuotes))
	var wPart uint64
	for _, q := range sortedQuotes {
		if q.Validator == "" || q.PriceWad == nil || q.PriceWad.Sign() <= 0 {
			continue
		}
		if _, dup := seen[q.Validator]; dup {
			continue
		}
		seen[q.Validator] = struct{}{}
		w := resolveValidatorWeight(q.Weight, q.MaturedStake)
		items = append(items, weightedVal{val: q.PriceWad, weight: w})
		wPart += w
	}
	next.ParticipatingWeight = wPart

	if !meetsQuorum(wPart, totalActiveWeight, quorumBps) {
		next.PendingJumpPriceWad = ""
		next.PendingJumpStreak = 0
		next.PendingJumpDir = 0
		next.LastIssue = pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE
		return AggregateFeedResult{
			State:          next,
			ParticipatingW: wPart,
			Issue:          next.LastIssue,
		}
	}

	med := WeightedMedianBigInt(items)
	if med == nil || med.Sign() <= 0 {
		next.PendingJumpPriceWad = ""
		next.PendingJumpStreak = 0
		next.PendingJumpDir = 0
		next.LastIssue = pb.OracleProtectionReason_ORACLE_PROTECT_FEED_DISAGREEMENT
		return AggregateFeedResult{State: next, ParticipatingW: wPart, Issue: next.LastIssue}
	}

	var wInlier uint64
	for _, it := range items {
		if WithinDevBps(it.val, med, feed.MaxValidatorDevBps) {
			wInlier += it.weight
		}
	}
	if !meetsQuorum(wInlier, totalActiveWeight, quorumBps) {
		next.PendingJumpPriceWad = ""
		next.PendingJumpStreak = 0
		next.PendingJumpDir = 0
		next.LastIssue = pb.OracleProtectionReason_ORACLE_PROTECT_FEED_DISAGREEMENT
		return AggregateFeedResult{
			State:          next,
			RawMedianWad:   med,
			ParticipatingW: wPart,
			InlierW:        wInlier,
			Issue:          next.LastIssue,
		}
	}

	                                                                                                                    
	var prevPrice *big.Int
	if prev != nil && prev.Valid {
		if p, ok := ParsePositiveBigInt(prev.PriceWad); ok {
			prevPrice = p
		}
	}
	if prevPrice != nil && feed.MaxJumpBps > 0 && ExceedsDevBps(med, prevPrice, feed.MaxJumpBps) {
		dir := int32(1)
		if med.Cmp(prevPrice) < 0 {
			dir = -1
		}
		var streak uint32 = 1
		if prev.PendingJumpDir == dir && prev.PendingJumpStreak > 0 {
			streak = prev.PendingJumpStreak + 1
		}
		reqRounds := feed.JumpConfirmRounds
		if reqRounds < 1 {
			reqRounds = 1
		}
		if streak < reqRounds {
			next.PendingJumpPriceWad = med.String()
			next.PendingJumpStreak = streak
			next.PendingJumpDir = dir
			next.LastIssue = pb.OracleProtectionReason_ORACLE_PROTECT_NONE
			return AggregateFeedResult{
				State:           next,
				RawMedianWad:    med,
				AppliedPriceWad: prevPrice,
				Applied:         false,
				JumpPending:     true,
				ParticipatingW:  wPart,
				InlierW:         wInlier,
				Issue:           pb.OracleProtectionReason_ORACLE_PROTECT_NONE,
			}
		}
	}

	                           
	next.PriceWad = med.String()
	next.UpdatedHeight = height
	next.UpdatedRound = round
	next.Valid = true
	next.PendingJumpPriceWad = ""
	next.PendingJumpStreak = 0
	next.PendingJumpDir = 0
	next.LastIssue = pb.OracleProtectionReason_ORACLE_PROTECT_NONE
	return AggregateFeedResult{
		State:           next,
		RawMedianWad:    med,
		AppliedPriceWad: new(big.Int).Set(med),
		Applied:         true,
		ParticipatingW:  wPart,
		InlierW:         wInlier,
		Issue:           pb.OracleProtectionReason_ORACLE_PROTECT_NONE,
	}
}
