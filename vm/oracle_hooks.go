package vm

import (
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	"dex/keys"
	"dex/liveness"
	oracleconsensus "dex/oracle/consensus"
	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/proto"
)

type oracleBlockHookStats struct {
	Duration            time.Duration
	RoundSettled        bool
	ReportsScanned      int
	FeedsEvaluated      int
	FeedsUpdated        int
	MarketsUpdated      int
	ScheduleDueMarkets  int
	LifecycleDueMarkets int
	ClosedBookRefreshed int
	GCReportsDeleted    int
	TouchedSessionIDs   map[string]struct{}
}

func collectActiveValidatorWeightsForOracle(sv StateView) (map[string]uint64, uint64, error) {
	prefix := keys.KeyLivenessMinerPrefix()
	cursor := ""
	weights := make(map[string]uint64, 64)
	var total uint64
	for {
		pairs, err := scanStateViewOrderedAfter(sv, prefix, cursor, protocol.GovMinerScanPageSize, false)
		if err != nil {
			return nil, 0, fmt.Errorf("scan liveness miners for oracle: %w", err)
		}
		if len(pairs) == 0 {
			break
		}
		for _, pair := range pairs {
			cursor = pair.Key
			if len(pair.Value) == 0 {
				continue
			}
			var info liveness.MinerInfo
			if err := json.Unmarshal(pair.Value, &info); err != nil {
				return nil, 0, fmt.Errorf("decode liveness miner %s: %w", pair.Key, err)
			}
			stake := liveness.CappedActiveMaturedStake(&info)
			if stake == 0 || info.Address == "" {
				continue
			}
			if _, dup := weights[info.Address]; dup {
				continue
			}
			w := protocol.ConsensusWeight(stake)
			weights[info.Address] = w
			total += w
		}
		if len(pairs) < protocol.GovMinerScanPageSize {
			break
		}
	}
	return weights, total, nil
}

                                                                                                                                  
func loadClosedBookSideLevels(sv StateView, pair string, side pb.OrderSide) ([]oracleconsensus.OrderBookLevel, error) {
	prefix := keys.KeyFutureOrderPriceIndexPrefix(pair, side, false)
	reverse := side == pb.OrderSide_BUY
	const maxOrderScan = protocol.OracleClosedBookDepthLevels * 4
	entries, err := scanStateViewOrdered(sv, prefix, maxOrderScan, reverse)
	if err != nil {
		return nil, err
	}
	levels := make([]oracleconsensus.OrderBookLevel, 0, protocol.OracleClosedBookDepthLevels)
	for _, kv := range entries {
		if len(kv.Value) == 0 {
			continue
		}
		var st pb.FutureOrderState
		if proto.Unmarshal(kv.Value, &st) != nil || st.Status != pb.FutureOrderStatus_FUTURE_ORDER_OPEN {
			continue
		}
		p, okP := oracleconsensus.ParsePositiveBigInt(st.Price)
		amt := parseFutureOrderBigInt(st.Amount)
		filled := parseFutureOrderBigInt(st.FilledBase)
		rem, sErr := SafeSub(amt, filled)
		if !okP || sErr != nil || rem.Sign() <= 0 {
			continue
		}
		if n := len(levels); n > 0 && levels[n-1].PriceWad.Cmp(p) == 0 {
			levels[n-1].Qty.Add(levels[n-1].Qty, rem)
			continue
		}
		if len(levels) >= protocol.OracleClosedBookDepthLevels {
			break
		}
		levels = append(levels, oracleconsensus.OrderBookLevel{PriceWad: p, Qty: rem})
	}
	return levels, nil
}

func parseOracleScheduleDueKey(key, prefix string) (int64, string, bool) {
	if !strings.HasPrefix(key, prefix) {
		return 0, "", false
	}
	rest := strings.TrimPrefix(key, prefix)
	if len(rest) <= 21 || rest[20] != '_' {
		return 0, "", false
	}
	ts, err := strconv.ParseInt(rest[:20], 10, 64)
	if err != nil {
		return 0, "", false
	}
	return ts, rest[21:], rest[21:] != ""
}

func collectOracleScheduleDuePairs(sv StateView, blockTsSec int64) ([]string, error) {
	if blockTsSec <= 0 {
		return nil, nil
	}
	pfx := keys.KeyOracleScheduleDuePrefix()
	cursor := ""
	const page = 32
	var pairs []string
	for {
		entries, err := scanStateViewOrderedAfter(sv, pfx, cursor, page, false)
		if err != nil {
			return nil, fmt.Errorf("scan oracle schedule due: %w", err)
		}
		if len(entries) == 0 {
			break
		}
		stop := false
		for _, kv := range entries {
			cursor = kv.Key
			ts, pair, ok := parseOracleScheduleDueKey(kv.Key, pfx)
			if !ok {
				sv.Del(kv.Key)
				continue
			}
			if ts > blockTsSec {
				stop = true
				break
			}
			sv.Del(kv.Key)
			pairs = append(pairs, pair)
		}
		if stop || len(entries) < page {
			break
		}
	}
	return pairs, nil
}

func collectOracleLifecycleDuePairs(sv StateView, height uint64) ([]string, error) {
	pfx := keys.KeyOracleLifecycleDuePrefix(height)
	kvs, err := sv.Scan(pfx)
	if err != nil {
		return nil, fmt.Errorf("scan oracle lifecycle due at height %d: %w", height, err)
	}
	if len(kvs) == 0 {
		return nil, nil
	}
	keysSorted := sortedBytesMapKeys(kvs)
	pairs := make([]string, 0, len(keysSorted))
	for _, k := range keysSorted {
		pair := strings.TrimPrefix(k, pfx)
		sv.Del(k)
		if pair != "" {
			pairs = append(pairs, pair)
		}
	}
	return pairs, nil
}

                                                                                       
                                                                                                          
                                                                                                                           
                                                                                                                                                          
func processOracleBlockHooks(
	sv StateView,
	height uint64,
	blockTsRaw int64,
	priceFeed *blockPriceFeedCollector,
	futureChanged map[string]bool,
) (oracleChangedPairs map[string]bool, stats oracleBlockHookStats, err error) {
	chainID := networkChainIDFromView(sv)
	if height == 0 || !protocol.V11Active(chainID, height) {
		return nil, stats, nil
	}
	startAt := time.Now()
	oracleSnap := sv.Snapshot()
	defer func() {
		stats.Duration = time.Since(startAt)
		if err == nil && stats.MarketsUpdated > 0 {
			stats.TouchedSessionIDs = collectTouchedSessionIDsSince(sv, oracleSnap, stats.TouchedSessionIDs)
		}
	}()

	blockTsSec := normalizeBlockTimestampSec(blockTsRaw)
	cfg, err := loadOracleGlobalConfig(sv, chainID)
	if err != nil {
		return nil, stats, err
	}

	changedFeeds := make(map[string]struct{})
	affectedPairs := make(map[string]struct{})

	                                                                                                                           
	if protocol.IsOracleRoundSettlementHeight(height, cfg.RoundIntervalBlocks) {
		stats.RoundSettled = true
		round := protocol.OracleRoundForHeight(height, cfg.RoundIntervalBlocks)
		activeWeights, totalActiveWeight, err := collectActiveValidatorWeightsForOracle(sv)
		if err != nil {
			return nil, stats, err
		}

		                                                            
		repPrefix := keys.KeyOracleRoundReportPrefix(round)
		repMap, err := sv.Scan(repPrefix)
		if err != nil {
			return nil, stats, fmt.Errorf("scan oracle round reports %d: %w", round, err)
		}
		                                                                                                            
		type feedVersion struct {
			id      string
			version uint64
		}
		quotesByFeed := make(map[feedVersion][]oracleconsensus.ValidatorQuote)
		for _, k := range sortedBytesMapKeys(repMap) {
			stats.ReportsScanned++
			valAddr := strings.TrimPrefix(k, repPrefix)
			weight, isActive := activeWeights[valAddr]
			if !isActive || weight == 0 {
				continue
			}
			var rtx pb.OracleReportTx
			if proto.Unmarshal(repMap[k], &rtx) != nil {
				continue
			}
			for _, q := range rtx.Quotes {
				if q == nil || q.FeedId == "" {
					continue
				}
				if p, ok := oracleconsensus.ParsePositiveBigInt(q.PriceWad); ok {
					key := feedVersion{q.FeedId, q.FeedVersion}
					quotesByFeed[key] = append(quotesByFeed[key], oracleconsensus.ValidatorQuote{
						Validator: valAddr, Weight: weight, PriceWad: p,
					})
				}
			}
		}

		                                                                           
		feedPfx := keys.KeyOracleFeedPrefix()
		feedMap, err := sv.Scan(feedPfx)
		if err != nil {
			return nil, stats, fmt.Errorf("scan oracle feeds: %w", err)
		}
		prevEvalHeight := uint64(0)
		if height >= cfg.RoundIntervalBlocks {
			prevEvalHeight = height - cfg.RoundIntervalBlocks
		}
		for _, fk := range sortedBytesMapKeys(feedMap) {
			var feed pb.OracleFeed
			if proto.Unmarshal(feedMap[fk], &feed) != nil || feed.FeedId != strings.TrimPrefix(fk, feedPfx) {
				continue
			}
			if !feed.Enabled {
				if prevSt, _, stErr := loadOracleFeedState(sv, feed.FeedId); stErr != nil {
					return nil, stats, stErr
				} else if prevSt != nil && prevSt.Valid {
					prevSt.Valid = false
					prevSt.LastIssue = pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE
					if err := saveOracleFeedState(sv, prevSt); err != nil {
						return nil, stats, err
					}
					changedFeeds[feed.FeedId] = struct{}{}
				}
				continue
			}
			prevSt, _, err := loadOracleFeedState(sv, feed.FeedId)
			if err != nil {
				return nil, stats, err
			}
			                                                                                        
			if prevSt != nil && !prevSt.Valid && prevSt.UpdatedHeight == height &&
				prevSt.LastIssue == pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START {
				sv.Del(keys.KeyOracleFeedState(feed.FeedId))
				changedFeeds[feed.FeedId] = struct{}{}
				continue
			}
			stats.FeedsEvaluated++
			quotes := quotesByFeed[feedVersion{feed.FeedId, feed.Version}]
			res := oracleconsensus.AggregateFeedRoundWithQuorum(&feed, prevSt, quotes, totalActiveWeight, cfg.QuorumBps, round, height)
			if err := saveOracleFeedState(sv, res.State); err != nil {
				return nil, stats, err
			}
			if res.Applied {
				stats.FeedsUpdated++
				if histRaw, mErr := proto.Marshal(res.State); mErr == nil {
					sv.Set(keys.KeyOracleRoundHistory(round, feed.FeedId), histRaw)
				}
			}
			isFreshAt := func(st *pb.OracleFeedState, evalH uint64) bool {
				if st == nil || !st.Valid {
					return false
				}
				return feed.MaxStaleBlocks == 0 || evalH <= st.UpdatedHeight || evalH-st.UpdatedHeight <= feed.MaxStaleBlocks
			}
			prevFresh, nowFresh := isFreshAt(prevSt, prevEvalHeight), isFreshAt(res.State, height)
			if prevSt == nil || prevFresh != nowFresh || res.Applied || (!nowFresh && prevSt.LastIssue != res.State.LastIssue) {
				changedFeeds[feed.FeedId] = struct{}{}
			}
		}

		                                          
		if round >= protocol.OracleRoundRetainRounds {
			gcPrefix := keys.KeyOracleRoundReportPrefix(round - protocol.OracleRoundRetainRounds)
			if oldReps, gcErr := sv.Scan(gcPrefix); gcErr == nil {
				for _, k := range sortedBytesMapKeys(oldReps) {
					sv.Del(k)
					stats.GCReportsDeleted++
				}
			}
		}
	}

	                                                                                                      
	lifePairs, err := collectOracleLifecycleDuePairs(sv, height)
	if err != nil {
		return nil, stats, err
	}
	stats.LifecycleDueMarkets = len(lifePairs)
	for _, p := range lifePairs {
		affectedPairs[p] = struct{}{}
	}

	                                                                                          
	schedPairs, err := collectOracleScheduleDuePairs(sv, blockTsSec)
	if err != nil {
		return nil, stats, err
	}
	stats.ScheduleDueMarkets = len(schedPairs)
	for _, p := range schedPairs {
		affectedPairs[p] = struct{}{}
	}

	                                                                                 
	if len(changedFeeds) > 0 {
		fids := make([]string, 0, len(changedFeeds))
		for fid := range changedFeeds {
			fids = append(fids, fid)
		}
		sort.Strings(fids)
		for _, fid := range fids {
			fmPfx := keys.KeyOracleFeedMarketPrefix(fid)
			fmMap, err := sv.Scan(fmPfx)
			if err != nil {
				return nil, stats, fmt.Errorf("scan oracle feed->market index %s: %w", fid, err)
			}
			for _, k := range sortedBytesMapKeys(fmMap) {
				if pair := strings.TrimPrefix(k, fmPfx); pair != "" {
					affectedPairs[pair] = struct{}{}
				}
			}
		}
	}

	                                                                              
	for pair, ch := range futureChanged {
		if !ch || pair == "" {
			continue
		}
		if _, already := affectedPairs[pair]; already {
			continue
		}
		if rt, ok, _ := loadOracleMarketRuntime(sv, pair); ok && rt != nil &&
			rt.SessionMode == pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED {
			affectedPairs[pair] = struct{}{}
		}
	}

	if len(affectedPairs) == 0 {
		return nil, stats, nil
	}

	pairs := make([]string, 0, len(affectedPairs))
	for p := range affectedPairs {
		pairs = append(pairs, p)
	}
	sort.Strings(pairs)

	oracleChangedPairs = make(map[string]bool)
	for _, pair := range pairs {
		mkt, exists, err := loadOracleMarket(sv, pair)
		if err != nil {
			return nil, stats, err
		}
		if !exists || mkt == nil || mkt.Pair != pair ||
			mkt.Status == pb.OracleMarketStatus_ORACLE_MARKET_SETTLED ||
			mkt.Status == pb.OracleMarketStatus_ORACLE_MARKET_DELISTED {
			continue
		}

		                                                                                                                                                 
		if mkt.Status == pb.OracleMarketStatus_ORACLE_MARKET_REDUCE_ONLY && mkt.SettleHeight > 0 && height >= mkt.SettleHeight {
			if err := settleDelistingOracleMarket(sv, mkt, height); err != nil {
				return nil, stats, fmt.Errorf("settle delisting market %s: %w", pair, err)
			}
			stats.MarketsUpdated++
			continue
		}

		                                                                                                                        
		if mkt.LegacyUnpermissioned {
			continue
		}

		                                                                                                                                  
		if splitAct, hasSplit, sErr := loadOraclePendingSplit(sv, pair); sErr != nil {
			return nil, stats, sErr
		} else if hasSplit && splitAct != nil && splitAct.EffectiveHeight <= height {
			sv.Del(keys.KeyOraclePendingSplit(pair))
			if err := applyCorporateSplitToMarket(sv, splitAct, height, true); err != nil {
				return nil, stats, fmt.Errorf("apply delayed corporate split %s: %w", pair, err)
			}
			stats.MarketsUpdated++
			continue
		}

		                                                                               
		input, err := loadOracleSessionInput(sv, mkt, height, blockTsSec)
		if err != nil {
			return nil, stats, err
		}

		prevRT, _, err := loadOracleMarketRuntime(sv, pair)
		if err != nil {
			return nil, stats, err
		}
		var prevSchedTs int64
		if prevRT != nil {
			prevSchedTs = prevRT.NextScheduleCheckTs
		}

		                                                                                    
		if !mkt.HaltedByGov && !input.FeedUnavailable && blockTsSec > 0 && mkt.Schedule != nil &&
			!mkt.Schedule.Is_24X7 && !oracleconsensus.IsScheduledOpen(mkt.Schedule, blockTsSec) {
			var anchor, prevRef *big.Int
			if prevRT != nil {
				anchor, _ = oracleconsensus.ParsePositiveBigInt(prevRT.AnchorIndexWad)
				prevRef, _ = oracleconsensus.ParsePositiveBigInt(prevRT.InternalRefWad)
			}
			if anchor == nil && input.ExtPriceValid {
				anchor = input.ExtPriceWad
			}
			if prevRef == nil {
				prevRef = anchor
			}
			if anchor != nil && prevRef != nil {
				bids, err := loadClosedBookSideLevels(sv, pair, pb.OrderSide_BUY)
				if err != nil {
					return nil, stats, err
				}
				asks, err := loadClosedBookSideLevels(sv, pair, pb.OrderSide_SELL)
				if err != nil {
					return nil, stats, err
				}
				var trades []oracleconsensus.ClosedTradeSample
				if priceFeed != nil {
					if vwap, vol := priceFeed.futurePairVWAPAndQuoteVolume(pair); vwap != nil && vol != nil && vol.Sign() > 0 {
						trades = append(trades, oracleconsensus.ClosedTradeSample{PriceWad: vwap, Notional: vol})
					}
				}
				cr := oracleconsensus.ComputeClosedInternalRef(mkt.Schedule, anchor, prevRef, bids, asks, trades)
				input.ClosedRef = &cr
				input.HasClosedTick = true
				stats.ClosedBookRefreshed++
			}
		}

		nextRT := oracleconsensus.AdvanceMarketSession(prevRT, input)
		if err := saveOracleMarketRuntime(sv, nextRT); err != nil {
			return nil, stats, err
		}
		syncOracleMarketScheduleDue(sv, pair, prevSchedTs, nextRT.NextScheduleCheckTs)
		stats.MarketsUpdated++

		                                                                                                                 
		if nextRT.Protection == pb.OracleProtectionReason_ORACLE_PROTECT_NONE {
			if refP, ok := oracleconsensus.ParsePositiveBigInt(nextRT.InternalRefWad); ok {
				sv.Set(keys.KeySpotLastPrice(pair), refP.Bytes())
				oracleChangedPairs[pair] = true
			}
		}
	}
	return oracleChangedPairs, stats, nil
}

func loadOracleSessionInput(sv StateView, mkt *pb.OracleMarket, height uint64, blockTsSec int64) (oracleconsensus.SessionAdvanceInput, error) {
	in := oracleconsensus.SessionAdvanceInput{
		Market: mkt, Height: height, BlockTsSec: blockTsSec,
		FeedUnavailable: true, ExtIssue: pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE,
	}
	feed, ok, err := loadOracleFeed(sv, mkt.FeedId)
	if err != nil || !ok || !feed.Enabled {
		return in, err
	}
	st, _, err := loadOracleFeedState(sv, mkt.FeedId)
	if err != nil {
		return in, err
	}
	if st == nil || !st.Valid {
		in.ExtIssue = pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START
		if st != nil && st.LastIssue != pb.OracleProtectionReason_ORACLE_PROTECT_NONE {
			in.ExtIssue = st.LastIssue
		}
		return in, nil
	}
	                                                                                             
	in.FeedUnavailable = false
	if feed.MaxStaleBlocks > 0 && height > st.UpdatedHeight && height-st.UpdatedHeight > feed.MaxStaleBlocks {
		return in, nil
	}
	p, ok := oracleconsensus.ParsePositiveBigInt(st.PriceWad)
	if !ok {
		in.FeedUnavailable = true
		return in, nil
	}
	in.ExtPriceValid = true
	in.ExtPriceWad = p
	in.ExtPriceHeight = st.UpdatedHeight
	in.ExtIssue = pb.OracleProtectionReason_ORACLE_PROTECT_NONE
	return in, nil
}
