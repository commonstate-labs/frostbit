package vm

import (
	"encoding/binary"
	"fmt"
	"math/big"
	"sort"
	"strings"

	"dex/assetid"
	"dex/buyback"
	"dex/future"
	"dex/keys"
	oracleconsensus "dex/oracle/consensus"
	"dex/pb"
	"dex/protocol"
	"dex/rent"

	"google.golang.org/protobuf/proto"
)

func validateOracleGlobalConfig(cfg *pb.OracleGlobalConfig) error {
	if cfg == nil {
		return fmt.Errorf("nil oracle global config")
	}
	if cfg.RoundIntervalBlocks == 0 || cfg.RoundIntervalBlocks > 1000 {
		return fmt.Errorf("invalid round_interval_blocks: %d", cfg.RoundIntervalBlocks)
	}
	if cfg.QuorumBps < 6667 || cfg.QuorumBps > 10000 {
		return fmt.Errorf("quorum_bps %d must be in [6667, 10000]", cfg.QuorumBps)
	}
	return nil
}

func validateCorporateSplitAction(act *pb.OracleCorporateSplitAction) (*big.Int, *big.Int, error) {
	if act == nil || act.Pair == "" {
		return nil, nil, fmt.Errorf("missing corporate_split pair")
	}
	num, ok1 := oracleconsensus.ParsePositiveBigInt(act.Numerator)
	den, ok2 := oracleconsensus.ParsePositiveBigInt(act.Denominator)
	if !ok1 || !ok2 {
		return nil, nil, fmt.Errorf("corporate_split numerator and denominator must be positive integers")
	}
	maxFactor := big.NewInt(10000)
	if num.Cmp(maxFactor) > 0 || den.Cmp(maxFactor) > 0 {
		return nil, nil, fmt.Errorf("corporate_split factor exceeds 10000")
	}
	if num.Cmp(den) == 0 {
		return nil, nil, fmt.Errorf("corporate_split numerator == denominator is a no-op")
	}
	return num, den, nil
}

                                                                                                                                                                   
func validateGovOracleActionsHook(sv StateView, chainID, height uint64, actions []*pb.GovOracleAction) error {
	stagedMod := make(map[string]*pb.OracleModule)
	stagedSrc := make(map[string]*pb.OracleSource)
	stagedFeed := make(map[string]*pb.OracleFeed)
	stagedMkt := make(map[string]*pb.OracleMarket)
	stagedSplit := make(map[string]struct{})

	getMod := func(id string) (*pb.OracleModule, bool, error) {
		if m, ok := stagedMod[id]; ok {
			return m, true, nil
		}
		return loadOracleModule(sv, id)
	}
	getSrc := func(id string) (*pb.OracleSource, bool) {
		if s, ok := stagedSrc[id]; ok {
			return s, true
		}
		s, ok, err := loadOracleSource(sv, id)
		if err != nil {
			return nil, false
		}
		return s, ok
	}
	getFeed := func(id string) (*pb.OracleFeed, bool, error) {
		if f, ok := stagedFeed[id]; ok {
			return f, true, nil
		}
		return loadOracleFeed(sv, id)
	}
	getMkt := func(pair string) (*pb.OracleMarket, bool, error) {
		if m, ok := stagedMkt[pair]; ok {
			return m, true, nil
		}
		return loadOracleMarket(sv, pair)
	}

	for i, act := range actions {
		if act == nil {
			return fmt.Errorf("oracle_action[%d] is nil", i)
		}
		switch act.Kind {
		case pb.GovOracleActionKind_GOV_ORACLE_UPSERT_MODULE:
			if err := oracleconsensus.ValidateOracleModule(act.Module); err != nil {
				return fmt.Errorf("oracle_action[%d] upsert_module: %w", i, err)
			}
			stagedMod[act.Module.ModuleId] = act.Module

		case pb.GovOracleActionKind_GOV_ORACLE_UPSERT_SOURCE:
			if err := oracleconsensus.ValidateOracleSource(act.Source); err != nil {
				return fmt.Errorf("oracle_action[%d] upsert_source: %w", i, err)
			}
			mod, ok, err := getMod(act.Source.ModuleId)
			if err != nil || !ok || mod == nil || !mod.Enabled {
				return fmt.Errorf("oracle_action[%d] source %s references missing/disabled module %s", i, act.Source.SourceId, act.Source.ModuleId)
			}
			stagedSrc[act.Source.SourceId] = act.Source

		case pb.GovOracleActionKind_GOV_ORACLE_UPSERT_FEED:
			if err := oracleconsensus.ValidateOracleFeed(act.Feed, getSrc); err != nil {
				return fmt.Errorf("oracle_action[%d] upsert_feed: %w", i, err)
			}
			stagedFeed[act.Feed.FeedId] = act.Feed

		case pb.GovOracleActionKind_GOV_ORACLE_CREATE_MARKET:
			if err := oracleconsensus.ValidateOracleMarket(act.Market); err != nil {
				return fmt.Errorf("oracle_action[%d] create_market: %w", i, err)
			}
			if act.Market.Status != pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE {
				return fmt.Errorf("oracle_action[%d] create_market initial status must be ACTIVE", i)
			}
			if act.Market.LegacyUnpermissioned || act.Market.HaltedByGov {
				return fmt.Errorf("oracle_action[%d] create_market forbids legacy_unpermissioned or halted_by_gov", i)
			}
			if existing, ok, err := getMkt(act.Market.Pair); err != nil {
				return err
			} else if ok && existing != nil && existing.Status != pb.OracleMarketStatus_ORACLE_MARKET_DELISTED {
				return fmt.Errorf("oracle_action[%d] market %s already exists", i, act.Market.Pair)
			}
			if f, ok, err := getFeed(act.Market.FeedId); err != nil || !ok || f == nil || !f.Enabled {
				return fmt.Errorf("oracle_action[%d] market feed %s missing or disabled", i, act.Market.FeedId)
			}
			stagedMkt[act.Market.Pair] = act.Market

		case pb.GovOracleActionKind_GOV_ORACLE_UPDATE_MARKET_SAFE:
			if act.Market == nil {
				return fmt.Errorf("oracle_action[%d] update_market_safe missing market", i)
			}
			cur, ok, err := getMkt(act.Market.Pair)
			if err != nil || !ok || cur == nil || cur.LegacyUnpermissioned ||
				cur.Status == pb.OracleMarketStatus_ORACLE_MARKET_DELISTED ||
				cur.Status == pb.OracleMarketStatus_ORACLE_MARKET_SETTLED {
				return fmt.Errorf("oracle_action[%d] target market %q not updatable", i, act.Market.Pair)
			}
			if err := oracleconsensus.ValidateOracleMarket(act.Market); err != nil {
				return fmt.Errorf("oracle_action[%d] update_market_safe: %w", i, err)
			}
			if err := validateOracleMarketSafeUpdate(cur, act.Market); err != nil {
				return fmt.Errorf("oracle_action[%d] update_market_safe: %w", i, err)
			}
			stagedMkt[act.Market.Pair] = act.Market

		case pb.GovOracleActionKind_GOV_ORACLE_UPDATE_MARKET_RISK:
			if act.Market == nil {
				return fmt.Errorf("oracle_action[%d] update_market_risk missing market", i)
			}
			cur, ok, err := getMkt(act.Market.Pair)
			if err != nil || !ok || cur == nil || cur.LegacyUnpermissioned ||
				cur.Status == pb.OracleMarketStatus_ORACLE_MARKET_DELISTED ||
				cur.Status == pb.OracleMarketStatus_ORACLE_MARKET_SETTLED {
				return fmt.Errorf("oracle_action[%d] target market %q not updatable", i, act.Market.Pair)
			}
			if err := oracleconsensus.ValidateOracleMarket(act.Market); err != nil {
				return fmt.Errorf("oracle_action[%d] update_market_risk: %w", i, err)
			}
			if f, ok, err := getFeed(act.Market.FeedId); err != nil || !ok || f == nil || !f.Enabled {
				return fmt.Errorf("oracle_action[%d] market feed %s missing or disabled", i, act.Market.FeedId)
			}
			stagedMkt[act.Market.Pair] = act.Market

		case pb.GovOracleActionKind_GOV_ORACLE_TRANSITION_DELIST:
			mkt, ok, err := getMkt(act.TargetPair)
			if err != nil || !ok || mkt == nil ||
				mkt.Status == pb.OracleMarketStatus_ORACLE_MARKET_DELISTED ||
				mkt.Status == pb.OracleMarketStatus_ORACLE_MARKET_SETTLED {
				return fmt.Errorf("oracle_action[%d] delist target %q not active/reduce_only", i, act.TargetPair)
			}

		case pb.GovOracleActionKind_GOV_ORACLE_CORPORATE_SPLIT:
			if _, _, err := validateCorporateSplitAction(act.CorporateSplit); err != nil {
				return fmt.Errorf("oracle_action[%d]: %w", i, err)
			}
			if act.CorporateSplit.EffectiveHeight > 0 && act.CorporateSplit.EffectiveHeight > height+protocol.MaxGovOracleFutureBlocks {
				return fmt.Errorf("oracle_action[%d] corporate_split effective_height %d exceeds max horizon", i, act.CorporateSplit.EffectiveHeight)
			}
			mkt, ok, err := getMkt(act.CorporateSplit.Pair)
			if err != nil || !ok || mkt == nil || mkt.LegacyUnpermissioned ||
				mkt.Status == pb.OracleMarketStatus_ORACLE_MARKET_DELISTED ||
				mkt.Status == pb.OracleMarketStatus_ORACLE_MARKET_SETTLED {
				return fmt.Errorf("oracle_action[%d] corporate_split target market %q not active", i, act.CorporateSplit.Pair)
			}
			if _, dup := stagedSplit[act.CorporateSplit.Pair]; dup {
				return fmt.Errorf("oracle_action[%d] duplicate corporate_split for market %q", i, act.CorporateSplit.Pair)
			}
			if existingSplit, hasPending, sErr := loadOraclePendingSplit(sv, act.CorporateSplit.Pair); sErr != nil {
				return sErr
			} else if hasPending && existingSplit != nil {
				return fmt.Errorf("oracle_action[%d] market %q already has pending corporate_split at height %d", i, act.CorporateSplit.Pair, existingSplit.EffectiveHeight)
			}
			stagedSplit[act.CorporateSplit.Pair] = struct{}{}

		case pb.GovOracleActionKind_GOV_ORACLE_UPDATE_GLOBAL_CFG:
			if err := validateOracleGlobalConfig(act.GlobalCfg); err != nil {
				return fmt.Errorf("oracle_action[%d] update_global_cfg: %w", i, err)
			}

		case pb.GovOracleActionKind_GOV_ORACLE_UPDATE_BUYBACK_CFG:
			if err := buyback.ValidateBuybackConfig(act.BuybackCfg); err != nil {
				return fmt.Errorf("oracle_action[%d] update_buyback_cfg: %w", i, err)
			}

		case pb.GovOracleActionKind_GOV_ORACLE_EMERGENCY_HALT:
			                                                                                                         
			if !act.HaltFlag {
				return fmt.Errorf("oracle_action[%d] emergency_halt must set halt_flag=true (monotonic halt only)", i)
			}
			mkt, ok, err := getMkt(act.TargetPair)
			if err != nil || !ok || mkt == nil ||
				mkt.Status == pb.OracleMarketStatus_ORACLE_MARKET_DELISTED ||
				mkt.Status == pb.OracleMarketStatus_ORACLE_MARKET_SETTLED {
				return fmt.Errorf("oracle_action[%d] emergency_halt target market %q not active", i, act.TargetPair)
			}

		default:
			return fmt.Errorf("oracle_action[%d] unsupported kind %v", i, act.Kind)
		}
	}
	return nil
}

                                                                                                                                  
func applyGovOracleActionsHook(sv StateView, chainID, height uint64, actions []*pb.GovOracleAction) error {
	if err := validateGovOracleActionsHook(sv, chainID, height, actions); err != nil {
		return err
	}
	blockTsSec := executionTimestampSecFromView(sv)

	for _, act := range actions {
		switch act.Kind {
		case pb.GovOracleActionKind_GOV_ORACLE_UPSERT_MODULE:
			m := proto.Clone(act.Module).(*pb.OracleModule)
			if prev, ok, err := loadOracleModule(sv, m.ModuleId); err != nil {
				return err
			} else if ok && prev != nil {
				m.Version = prev.Version + 1
			} else if m.Version == 0 {
				m.Version = 1
			}
			m.UpdatedHeight = height
			raw, err := proto.Marshal(m)
			if err != nil {
				return err
			}
			sv.Set(keys.KeyOracleModule(m.ModuleId), raw)

		case pb.GovOracleActionKind_GOV_ORACLE_UPSERT_SOURCE:
			s := proto.Clone(act.Source).(*pb.OracleSource)
			if prev, ok, err := loadOracleSource(sv, s.SourceId); err != nil {
				return err
			} else if ok && prev != nil {
				s.Version = prev.Version + 1
			} else if s.Version == 0 {
				s.Version = 1
			}
			s.UpdatedHeight = height
			raw, err := proto.Marshal(s)
			if err != nil {
				return err
			}
			sv.Set(keys.KeyOracleSource(s.SourceId), raw)

		case pb.GovOracleActionKind_GOV_ORACLE_UPSERT_FEED:
			f := proto.Clone(act.Feed).(*pb.OracleFeed)
			if prev, ok, err := loadOracleFeed(sv, f.FeedId); err != nil {
				return err
			} else if ok && prev != nil {
				f.Version = prev.Version + 1
			} else if f.Version == 0 {
				f.Version = 1
			}
			f.UpdatedHeight = height
			raw, err := proto.Marshal(f)
			if err != nil {
				return err
			}
			sv.Set(keys.KeyOracleFeed(f.FeedId), raw)
			if !f.Enabled {
				if err := disableOracleFeedAndProtectMarkets(sv, f.FeedId); err != nil {
					return err
				}
			}

		case pb.GovOracleActionKind_GOV_ORACLE_CREATE_MARKET:
			m := proto.Clone(act.Market).(*pb.OracleMarket)
			m.Version = 1
			m.ActivateHeight = height
			m.UpdatedHeight = height
			if m.ContractMultiplierNum == "" {
				m.ContractMultiplierNum = "1"
			}
			if m.ContractMultiplierDen == "" {
				m.ContractMultiplierDen = "1"
			}
			if err := registerNewOracleMarket(sv, m, height, blockTsSec); err != nil {
				return err
			}

		case pb.GovOracleActionKind_GOV_ORACLE_UPDATE_MARKET_SAFE,
			pb.GovOracleActionKind_GOV_ORACLE_UPDATE_MARKET_RISK:
			cur, _, err := loadOracleMarket(sv, act.Market.Pair)
			if err != nil {
				return err
			}
			if act.Kind == pb.GovOracleActionKind_GOV_ORACLE_UPDATE_MARKET_SAFE {
				if err := validateOracleMarketSafeUpdate(cur, act.Market); err != nil {
					return fmt.Errorf("oracle_action update_market_safe at exec: %w", err)
				}
			}
			upd := proto.Clone(act.Market).(*pb.OracleMarket)
			upd.Version = cur.Version + 1
			upd.Status = cur.Status
			upd.ActivateHeight = cur.ActivateHeight
			upd.SettleHeight = cur.SettleHeight
			upd.LegacyUnpermissioned = cur.LegacyUnpermissioned
			upd.ContractMultiplierNum = cur.ContractMultiplierNum
			upd.ContractMultiplierDen = cur.ContractMultiplierDen
			upd.UpdatedHeight = height

			if cur.FeedId != upd.FeedId {
				clearOracleFeedMarketReverseIndexes(sv, cur)
				setOracleFeedMarketReverseIndexes(sv, upd)
			}
			if err := saveOracleMarket(sv, upd); err != nil {
				return err
			}
			if cur.MmRateBps != upd.MmRateBps {
				sv.Del(keys.KeyFutureLiqIndexBackfillDone(upd.Pair))
				scheduleFutureLiqDue(sv, upd.Pair, height)
			}
			if rt, ok, _ := loadOracleMarketRuntime(sv, upd.Pair); ok && rt != nil {
				oldTs := rt.NextScheduleCheckTs
				if blockTsSec > 0 {
					rt.NextScheduleCheckTs = oracleconsensus.NextScheduleBoundary(upd.Schedule, blockTsSec)
					_ = saveOracleMarketRuntime(sv, rt)
					syncOracleMarketScheduleDue(sv, upd.Pair, oldTs, rt.NextScheduleCheckTs)
				}
			}

		case pb.GovOracleActionKind_GOV_ORACLE_TRANSITION_DELIST:
			mkt, _, err := loadOracleMarket(sv, act.TargetPair)
			if err != nil {
				return err
			}
			mkt.Version++
			mkt.UpdatedHeight = height
			if act.TargetHeight <= height {
				mkt.Status = pb.OracleMarketStatus_ORACLE_MARKET_REDUCE_ONLY
				mkt.SettleHeight = height
				if err := settleDelistingOracleMarket(sv, mkt, height); err != nil {
					return err
				}
			} else {
				mkt.Status = pb.OracleMarketStatus_ORACLE_MARKET_REDUCE_ONLY
				mkt.SettleHeight = act.TargetHeight
				if err := saveOracleMarket(sv, mkt); err != nil {
					return err
				}
				sv.Set(keys.KeyOracleLifecycleDue(act.TargetHeight, mkt.Pair), []byte{1})
			}

		case pb.GovOracleActionKind_GOV_ORACLE_CORPORATE_SPLIT:
			if act.CorporateSplit.EffectiveHeight > height {
				pending := proto.Clone(act.CorporateSplit).(*pb.OracleCorporateSplitAction)
				raw, err := proto.Marshal(pending)
				if err != nil {
					return err
				}
				sv.Set(keys.KeyOraclePendingSplit(pending.Pair), raw)
				sv.Set(keys.KeyOracleLifecycleDue(pending.EffectiveHeight, pending.Pair), []byte{1})
			} else {
				if err := applyCorporateSplitToMarket(sv, act.CorporateSplit, height, false); err != nil {
					return err
				}
			}

		case pb.GovOracleActionKind_GOV_ORACLE_UPDATE_GLOBAL_CFG:
			prev, err := loadOracleGlobalConfig(sv, chainID)
			if err != nil {
				return err
			}
			next := proto.Clone(act.GlobalCfg).(*pb.OracleGlobalConfig)
			next.ConfigVersion = prev.ConfigVersion + 1
			if err := saveOracleGlobalConfig(sv, next); err != nil {
				return err
			}
			if prev.RoundIntervalBlocks != next.RoundIntervalBlocks {
				if err := clearStaleOracleRoundReportsOnIntervalChange(sv, height, prev.RoundIntervalBlocks, next.RoundIntervalBlocks); err != nil {
					return err
				}
			}

		case pb.GovOracleActionKind_GOV_ORACLE_UPDATE_BUYBACK_CFG:
			if err := saveBuybackConfig(sv, proto.Clone(act.BuybackCfg).(*pb.BuybackConfig)); err != nil {
				return err
			}

		case pb.GovOracleActionKind_GOV_ORACLE_EMERGENCY_HALT:
			mkt, _, err := loadOracleMarket(sv, act.TargetPair)
			if err != nil {
				return err
			}
			mkt.HaltedByGov = true
			mkt.Version++
			mkt.UpdatedHeight = height
			if err := saveOracleMarket(sv, mkt); err != nil {
				return err
			}
			rt, ok, err := loadOracleMarketRuntime(sv, mkt.Pair)
			if err != nil {
				return err
			}
			if !ok || rt == nil {
				rt = &pb.OracleMarketRuntimeState{Pair: mkt.Pair}
			}
			rt.Protection = pb.OracleProtectionReason_ORACLE_PROTECT_MARKET_HALTED
			if err := saveOracleMarketRuntime(sv, rt); err != nil {
				return err
			}
		}
	}
	return nil
}

                                                                                                                                
func disableOracleFeedAndProtectMarkets(sv StateView, feedID string) error {
	if st, ok, err := loadOracleFeedState(sv, feedID); err != nil {
		return err
	} else if ok && st != nil && st.Valid {
		st.Valid = false
		st.LastIssue = pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE
		if err := saveOracleFeedState(sv, st); err != nil {
			return err
		}
	}
	fmPfx := keys.KeyOracleFeedMarketPrefix(feedID)
	fmMap, err := sv.Scan(fmPfx)
	if err != nil {
		return fmt.Errorf("scan oracle feed->market index %s: %w", feedID, err)
	}
	for _, k := range sortedBytesMapKeys(fmMap) {
		pair := strings.TrimPrefix(k, fmPfx)
		if pair == "" {
			continue
		}
		mkt, ok, err := loadOracleMarket(sv, pair)
		if err != nil {
			return err
		}
		if !ok || mkt == nil || mkt.LegacyUnpermissioned ||
			mkt.Status == pb.OracleMarketStatus_ORACLE_MARKET_SETTLED ||
			mkt.Status == pb.OracleMarketStatus_ORACLE_MARKET_DELISTED {
			continue
		}
		rt, ok, err := loadOracleMarketRuntime(sv, pair)
		if err != nil {
			return err
		}
		if !ok || rt == nil {
			rt = &pb.OracleMarketRuntimeState{Pair: pair}
		}
		rt.ReopenConfirmStreak = 0
		if mkt.HaltedByGov {
			rt.Protection = pb.OracleProtectionReason_ORACLE_PROTECT_MARKET_HALTED
		} else {
			rt.Protection = pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE
		}
		if err := saveOracleMarketRuntime(sv, rt); err != nil {
			return err
		}
	}
	return nil
}

                                                                                                                                                          
func clearStaleOracleRoundReportsOnIntervalChange(sv StateView, height, oldInterval, newInterval uint64) error {
	prevRound := protocol.OracleRoundForHeight(height, oldInterval)
	newRound := protocol.OracleRoundForHeight(height, newInterval)
	for i := uint64(0); i <= protocol.OracleRoundRetainRounds; i++ {
		if prevRound < i {
			break
		}
		oldR := prevRound - i
		if oldR == newRound {
			continue
		}
		pfx := keys.KeyOracleRoundReportPrefix(oldR)
		oldReps, err := sv.Scan(pfx)
		if err != nil {
			return fmt.Errorf("scan stale oracle round reports %d: %w", oldR, err)
		}
		for _, k := range sortedBytesMapKeys(oldReps) {
			sv.Del(k)
		}
	}
	return nil
}

                                                                                                                                                                       
func registerNewOracleMarket(sv StateView, m *pb.OracleMarket, height uint64, blockTsSec int64) error {
	if err := saveOracleMarket(sv, m); err != nil {
		return err
	}
	encodedID, err := protocol.EncodeMarketIdentity(m.BaseCode, m.QuoteToken)
	if err != nil {
		return err
	}
	sv.Set(keys.KeyFutureMarketConfig(m.Pair), encodedID)
	setOracleFeedMarketReverseIndexes(sv, m)
	if err := saveFutureMarketOI(sv, m.Pair, new(big.Int), new(big.Int)); err != nil {
		return err
	}

	heightBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(heightBytes, height)
	sv.Set(keys.KeyFutureFundingHeight(m.Pair), heightBytes)
	scheduleFutureFundingDue(sv, m.Pair, height+EffectiveGovParamsAt(sv, height).FutureFundingIntervalBlocks)

	var nextTs int64
	if blockTsSec > 0 && m.Schedule != nil && !m.Schedule.Is_24X7 {
		nextTs = oracleconsensus.NextScheduleBoundary(m.Schedule, blockTsSec)
	}
	rt := &pb.OracleMarketRuntimeState{
		Pair:                m.Pair,
		SessionMode:         pb.OracleSessionMode_ORACLE_SESSION_NORMAL,
		Protection:          pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START,
		NextScheduleCheckTs: nextTs,
	}
	if err := saveOracleMarketRuntime(sv, rt); err != nil {
		return err
	}
	syncOracleMarketScheduleDue(sv, m.Pair, 0, nextTs)
	return nil
}

                                                                                                                     
func cancelAllOpenFutureOrdersForPair(sv StateView, pair string, height uint64, reason string) error {
	for _, side := range []pb.OrderSide{pb.OrderSide_BUY, pb.OrderSide_SELL} {
		pfx := keys.KeyFutureOrderPriceIndexPrefix(pair, side, false)
		kvs, err := sv.Scan(pfx)
		if err != nil {
			return fmt.Errorf("scan future orderbook %s/%v: %w", pair, side, err)
		}
		for _, k := range sortedBytesMapKeys(kvs) {
			if len(kvs[k]) == 0 {
				sv.Del(k)
				continue
			}
			var st pb.FutureOrderState
			if proto.Unmarshal(kvs[k], &st) != nil {
				sv.Del(k)
				continue
			}
			if st.Status != pb.FutureOrderStatus_FUTURE_ORDER_OPEN {
				sv.Del(k)
				continue
			}
			if st.IsClose {
				                                                            
				cancelled := proto.Clone(&st).(*pb.FutureOrderState)
				cancelled.Status = pb.FutureOrderStatus_FUTURE_ORDER_CANCELLED
				if err := writeFutureOrderSnapshot(sv, cancelled, &st); err != nil {
					return err
				}
				continue
			}
			if _, _, err := cancelFutureOpenOrderState(sv, &st, height, reason); err != nil {
				return err
			}
		}
	}
	return nil
}

                                                                                                 
                                                
                                                                                                                                                                     
                                                                                                            
func settleDelistingOracleMarket(sv StateView, mkt *pb.OracleMarket, height uint64) error {
	pair := mkt.Pair
	if err := cancelAllOpenFutureOrdersForPair(sv, pair, height, "oracle_delist_order_cancel"); err != nil {
		return err
	}

	posStore := &svPositionStore{sv: sv}
	openPositions, err := posStore.GetAllOpenPositions(pair)
	if err != nil {
		return err
	}

	ins := &svInsuranceFund{sv: sv}
	insBal, err := ins.GetBalance(pair)
	if err != nil {
		return err
	}

	if len(openPositions) > 0 {
		settlePrice := readPosBig(sv, keys.KeyFutureMarkPrice(pair))
		if settlePrice == nil {
			if rt, ok, _ := loadOracleMarketRuntime(sv, pair); ok && rt != nil {
				settlePrice, _ = oracleconsensus.ParsePositiveBigInt(rt.InternalRefWad)
			}
		}
		if settlePrice == nil {
			settlePrice = readPosBig(sv, keys.KeySpotLastPrice(pair))
		}
		if settlePrice == nil || settlePrice.Sign() <= 0 {
			return fmt.Errorf("cannot settle delisting market %s: no valid settlement price", pair)
		}

		sort.Slice(openPositions, func(i, j int) bool { return openPositions[i].ID < openPositions[j].ID })

		type winEntry struct {
			pos *future.Position
			pnl *big.Int
		}
		var winners []winEntry
		totalWinPnL := new(big.Int)
		liqIdx := &svLiquidationIndex{sv: sv}
		ba := &svBalanceAccessor{sv: sv, height: height}

		                                                                               
		for _, pos := range openPositions {
			pnl := future.CalcUnrealizedPnL(pos.Side, pos.EntryPrice, settlePrice, pos.Quantity)
			if pnl.Sign() < 0 {
				loss := new(big.Int).Neg(pnl)
				if loss.Cmp(pos.Margin) > 0 {
					loss = new(big.Int).Set(pos.Margin)
				}
				refund, sErr := SafeSub(pos.Margin, loss)
				if sErr != nil {
					return sErr
				}
				if loss.Sign() > 0 {
					insBal.Add(insBal, loss)
				}
				if refund.Sign() > 0 {
					if err := ba.AddBalance(pos.Owner, mkt.QuoteToken, refund); err != nil {
						return err
					}
				}
				pos.RealizedPnL = new(big.Int).Add(pos.RealizedPnL, new(big.Int).Neg(loss)) // safe-math-ok: RealizedPnL 为有符号展示汇总字段
				pos.Quantity = new(big.Int)
				pos.Margin = new(big.Int)
				pos.Status = future.StatusClosed
				pos.CloseHeight = height
				if err := posStore.SetPosition(pos); err != nil {
					return err
				}
				_ = liqIdx.Remove(pos.ID, pair, pos.Side, nil)
			} else {
				winners = append(winners, winEntry{pos: pos, pnl: pnl})
				if pnl.Sign() > 0 {
					totalWinPnL.Add(totalWinPnL, pnl)
				}
			}
		}

		                                                                                               
		availPool := new(big.Int).Set(insBal)
		for _, w := range winners {
			paidPnL := new(big.Int)
			if w.pnl.Sign() > 0 && availPool.Sign() > 0 {
				if availPool.Cmp(totalWinPnL) >= 0 {
					paidPnL.Set(w.pnl)
				} else {
					paidPnL.Mul(w.pnl, availPool)
					paidPnL.Quo(paidPnL, totalWinPnL)
				}
				if paidPnL.Cmp(insBal) > 0 {
					paidPnL.Set(insBal)
				}
				insBal.Sub(insBal, paidPnL)
			}
			payout, aErr := SafeAdd(w.pos.Margin, paidPnL)
			if aErr != nil {
				return aErr
			}
			if payout.Sign() > 0 {
				if err := ba.AddBalance(w.pos.Owner, mkt.QuoteToken, payout); err != nil {
					return err
				}
			}
			w.pos.RealizedPnL = new(big.Int).Add(w.pos.RealizedPnL, paidPnL) // safe-math-ok: RealizedPnL 为有符号展示汇总字段
			w.pos.Quantity = new(big.Int)
			w.pos.Margin = new(big.Int)
			w.pos.Status = future.StatusClosed
			w.pos.CloseHeight = height
			if err := posStore.SetPosition(w.pos); err != nil {
				return err
			}
			_ = liqIdx.Remove(w.pos.ID, pair, w.pos.Side, nil)
		}
		if err := ins.SetBalance(pair, insBal); err != nil {
			return err
		}
	}

	                                                                                                                                  
	if insBal != nil && insBal.Sign() > 0 {
		switch mkt.QuoteToken {
		case assetid.ETHDAI:
			ensureBuybackPoolAccount(sv)
			if err := NewLedger(sv).Move(MoveRequest{
				Account: protocol.BuybackPoolAccount, Token: assetid.ETHDAI, Amount: insBal,
				From: BucketMargin, To: BucketAvailable,
				Reason: "oracle_delist_insurance_to_buyback", Height: height, Ref: pair,
			}); err != nil {
				return err
			}
		case assetid.FB:
			if _, err := adjustTokenTotalSupplyForAudit(sv, assetid.FB, new(big.Int).Neg(insBal)); err != nil {
				return err
			}
		default:
			if err := NewLedger(sv).Move(MoveRequest{
				Account: rent.RecycleFundAccount, Token: mkt.QuoteToken, Amount: insBal,
				From: BucketMargin, To: BucketAvailable,
				Reason: "oracle_delist_insurance_to_recycle", Height: height, Ref: pair,
			}); err != nil {
				return err
			}
		}
	}
	for _, key := range []string{
		keys.KeyFutureInsuranceFund(pair),
		keys.KeyFutureInsuranceShortfall(pair),
		keys.KeyFutureMarketOI(pair),
		keys.KeyFutureMarkPrice(pair),
		keys.KeyFutureSettleMarkPrice(pair),
		keys.KeyFutureSpotEMA(pair),
		keys.KeyFutureEMA(pair),
		keys.KeyFutureEMAHeights(pair),
		keys.KeyFutureLastPrice(pair),
		keys.KeyFutureCumulativeFunding(pair),
		keys.KeyFutureFundingRate(pair),
		keys.KeySpotLastPrice(pair),
		keys.KeyFutureLiqIndexBackfillDone(pair),
	} {
		sv.Del(key)
	}

	                                                                                                                        
	if pendingSplit, hasPending, sErr := loadOraclePendingSplit(sv, pair); sErr == nil && hasPending && pendingSplit != nil {
		sv.Del(keys.KeyOraclePendingSplit(pair))
		if pendingSplit.EffectiveHeight > 0 {
			sv.Del(keys.KeyOracleLifecycleDue(pendingSplit.EffectiveHeight, pair))
		}
	}
	clearOracleFeedMarketReverseIndexes(sv, mkt)
	if rt, ok, _ := loadOracleMarketRuntime(sv, pair); ok && rt != nil {
		syncOracleMarketScheduleDue(sv, pair, rt.NextScheduleCheckTs, 0)
		rt.NextScheduleCheckTs = 0
		rt.Protection = pb.OracleProtectionReason_ORACLE_PROTECT_MARKET_HALTED
		_ = saveOracleMarketRuntime(sv, rt)
	}
	mkt.Status = pb.OracleMarketStatus_ORACLE_MARKET_DELISTED
	mkt.UpdatedHeight = height
	return saveOracleMarket(sv, mkt)
}

                                                                                
                                                                                                               
                                                                                                                    
func applyCorporateSplitToMarket(sv StateView, act *pb.OracleCorporateSplitAction, height uint64, inBlockHook bool) error {
	num, den, err := validateCorporateSplitAction(act)
	if err != nil {
		return err
	}
	pair := act.Pair
	mkt, exists, err := loadOracleMarket(sv, pair)
	if err != nil || !exists || mkt == nil {
		return fmt.Errorf("corporate split market %s not found", pair)
	}

	if err := cancelAllOpenFutureOrdersForPair(sv, pair, height, "corporate_split_order_cancel"); err != nil {
		return err
	}

	scalePrice := func(p *big.Int) *big.Int {
		if p == nil || p.Sign() <= 0 {
			return p
		}
		out := oracleconsensus.MulDivHalfUp(p, den, num)
		if out == nil || out.Sign() <= 0 {
			return big.NewInt(1)
		}
		return out
	}
	scaleSigned := func(v *big.Int) *big.Int {
		if v == nil || v.Sign() == 0 {
			return new(big.Int)
		}
		neg := v.Sign() < 0
		abs := new(big.Int).Abs(v)
		res := oracleconsensus.MulDivHalfUp(abs, den, num)
		if neg {
			res.Neg(res)
		}
		return res
	}

	posStore := &svPositionStore{sv: sv}
	liqIdx := &svLiquidationIndex{sv: sv}
	ba := &svBalanceAccessor{sv: sv, height: height}
	openPositions, err := posStore.GetAllOpenPositions(pair)
	if err != nil {
		return err
	}
	sort.Slice(openPositions, func(i, j int) bool { return openPositions[i].ID < openPositions[j].ID })
	for _, pos := range openPositions {
		newQty, mErr := SafeMul(pos.Quantity, num)
		if mErr != nil {
			return mErr
		}
		newQty.Quo(newQty, den)
		if newQty.Sign() <= 0 {
			                                                                            
			if pos.Margin != nil && pos.Margin.Sign() > 0 {
				if err := ba.AddBalance(pos.Owner, mkt.QuoteToken, pos.Margin); err != nil {
					return err
				}
			}
			pos.Quantity = new(big.Int)
			pos.Margin = new(big.Int)
			pos.MarginBasisAmount = new(big.Int)
			pos.MarginBasisClosed = new(big.Int)
			pos.Status = future.StatusClosed
			pos.CloseHeight = height
			if err := posStore.SetPosition(pos); err != nil {
				return err
			}
			_ = liqIdx.Remove(pos.ID, pair, pos.Side, nil)
			continue
		}
		pos.Quantity = newQty
		if pos.Margin != nil {
			pos.MarginBasisAmount = new(big.Int).Set(pos.Margin)
		} else {
			pos.MarginBasisAmount = new(big.Int)
		}
		pos.MarginBasisClosed = new(big.Int)
		pos.EntryPrice = scalePrice(pos.EntryPrice)
		pos.EntryNotionalNumerator = new(big.Int)
		pos.LastCumulativeFunding = scaleSigned(pos.LastCumulativeFunding)
		pos.FirstCumulativeFunding = scaleSigned(pos.FirstCumulativeFunding)
		if pos.MaxQuantity != nil && pos.MaxQuantity.Sign() > 0 {
			mq, mErr := SafeMul(pos.MaxQuantity, num)
			if mErr != nil {
				return mErr
			}
			mq.Quo(mq, den)
			if mq.Cmp(newQty) < 0 {
				mq.Set(newQty)
			}
			pos.MaxQuantity = mq
		}
		if err := posStore.SetPosition(pos); err != nil {
			return err
		}
	}

	                                                                
	cfStore := &svCumulativeFundingStore{sv: sv}
	cumL, cumS, err := cfStore.GetCumulativeFunding(pair)
	if err != nil {
		return err
	}
	prevL, prevS, err := cfStore.GetPrevCumulativeFunding(pair)
	if err != nil {
		return err
	}
	if err := cfStore.SetPrevCumulativeFunding(pair, scaleSigned(prevL), scaleSigned(prevS)); err != nil {
		return err
	}
	if err := cfStore.SetCumulativeFunding(pair, scaleSigned(cumL), scaleSigned(cumS)); err != nil {
		return err
	}

	for _, key := range []string{
		keys.KeySpotLastPrice(pair),
		keys.KeyFutureLastPrice(pair),
		keys.KeyFutureSpotEMA(pair),
		keys.KeyFutureEMA(pair),
		keys.KeyFutureMarkPrice(pair),
		keys.KeyFutureSettleMarkPrice(pair),
	} {
		if p := readPosBig(sv, key); p != nil {
			sv.Set(key, scalePrice(p).Bytes())
		}
	}

	if rt, ok, err := loadOracleMarketRuntime(sv, pair); err == nil && ok && rt != nil {
		if p, okP := oracleconsensus.ParsePositiveBigInt(rt.AnchorIndexWad); okP {
			rt.AnchorIndexWad = scalePrice(p).String()
		}
		if p, okP := oracleconsensus.ParsePositiveBigInt(rt.InternalRefWad); okP {
			rt.InternalRefWad = scalePrice(p).String()
		}
		rt.LastPriceHeight = 0
		rt.ReopenConfirmStreak = 0
		rt.Protection = pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START
		if err := saveOracleMarketRuntime(sv, rt); err != nil {
			return err
		}
	}
	                                                                                                                                     
	if !inBlockHook {
		if cfg, cErr := loadOracleGlobalConfig(sv, networkChainIDFromView(sv)); cErr == nil && cfg.RoundIntervalBlocks > 0 &&
			protocol.IsOracleRoundSettlementHeight(height, cfg.RoundIntervalBlocks) {
			if err := saveOracleFeedState(sv, &pb.OracleFeedState{
				FeedId:        mkt.FeedId,
				UpdatedHeight: height,
				UpdatedRound:  protocol.OracleRoundForHeight(height, cfg.RoundIntervalBlocks),
				LastIssue:     pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START,
			}); err != nil {
				return err
			}
		} else {
			sv.Del(keys.KeyOracleFeedState(mkt.FeedId))
		}
	} else {
		sv.Del(keys.KeyOracleFeedState(mkt.FeedId))
	}

	                              
	curNum, ok1 := oracleconsensus.ParsePositiveBigInt(mkt.ContractMultiplierNum)
	if !ok1 {
		curNum = big.NewInt(1)
	}
	curDen, ok2 := oracleconsensus.ParsePositiveBigInt(mkt.ContractMultiplierDen)
	if !ok2 {
		curDen = big.NewInt(1)
	}
	newNum, mErr := SafeMul(curNum, num)
	if mErr != nil {
		return mErr
	}
	newDen, mErr := SafeMul(curDen, den)
	if mErr != nil {
		return mErr
	}
	g := new(big.Int).GCD(nil, nil, newNum, newDen)
	if g.Sign() > 0 {
		newNum.Quo(newNum, g)
		newDen.Quo(newDen, g)
	}
	mkt.ContractMultiplierNum = newNum.String()
	mkt.ContractMultiplierDen = newDen.String()
	mkt.Version++
	mkt.UpdatedHeight = height
	if err := saveOracleMarket(sv, mkt); err != nil {
		return err
	}
	sv.Del(keys.KeyFutureLiqIndexBackfillDone(pair))
	return nil
}

func sameProtoSlice[T proto.Message](a, b []T) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !proto.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

                                                                                                                        
                                                                                                                              
func validateOracleMarketSafeUpdate(cur, next *pb.OracleMarket) error {
	if cur == nil || next == nil {
		return fmt.Errorf("missing market")
	}
	if next.FeedId != cur.FeedId {
		return fmt.Errorf("cannot change feed_id")
	}
	if next.MaxLeverage > cur.MaxLeverage || next.MmRateBps < cur.MmRateBps {
		return fmt.Errorf("cannot loosen leverage or maintenance margin")
	}
	curOI, _ := oracleconsensus.ParsePositiveBigInt(cur.OiCap)
	newOI, _ := oracleconsensus.ParsePositiveBigInt(next.OiCap)
	if curOI != nil && (newOI == nil || newOI.Cmp(curOI) > 0) {
		return fmt.Errorf("cannot raise oi_cap")
	}
	if cur.HaltedByGov && !next.HaltedByGov {
		return fmt.Errorf("cannot unhalt market")
	}
	curFloor, _ := parseBigIntOrZero(cur.InsuranceFloor)
	newFloor, _ := parseBigIntOrZero(next.InsuranceFloor)
	if newFloor.Cmp(curFloor) < 0 {
		return fmt.Errorf("cannot lower insurance_floor")
	}
	curInsBps := cur.InsuranceOiBps
	if curInsBps == 0 {
		curInsBps = 100
	}
	newInsBps := next.InsuranceOiBps
	if newInsBps == 0 {
		newInsBps = 100
	}
	if newInsBps < curInsBps {
		return fmt.Errorf("cannot lower insurance_oi_bps")
	}
	if cs := cur.Schedule; cs != nil {
		ns := next.Schedule
		if ns == nil {
			if !cs.Is_24X7 {
				return fmt.Errorf("cannot drop non-24x7 schedule")
			}
			return nil
		}
		if !cs.Is_24X7 && ns.Is_24X7 {
			return fmt.Errorf("cannot relax non-24x7 schedule to 24x7")
		}
		if !sameProtoSlice(cs.OpenWindows, ns.OpenWindows) || !sameProtoSlice(cs.Holidays, ns.Holidays) {
			return fmt.Errorf("cannot modify schedule open_windows or holidays via safe channel")
		}
		if ns.ReopenConfirmRounds < cs.ReopenConfirmRounds {
			return fmt.Errorf("cannot lower reopen_confirm_rounds")
		}
		if ns.ClosedEmaWindow != cs.ClosedEmaWindow ||
			ns.ClosedTradeWeightBps != cs.ClosedTradeWeightBps ||
			ns.ClosedImpactNotional != cs.ClosedImpactNotional {
			return fmt.Errorf("cannot modify closed-session pricing weights via safe channel")
		}
		if ns.ClosedMaxDevBps > cs.ClosedMaxDevBps ||
			ns.ClosedMaxStepBps > cs.ClosedMaxStepBps ||
			ns.ClosedMaxSpreadBps > cs.ClosedMaxSpreadBps ||
			(cs.ClosedTradeOutlierBps > 0 && ns.ClosedTradeOutlierBps == 0) ||
			ns.ClosedTradeOutlierBps > cs.ClosedTradeOutlierBps ||
			ns.ClosedMaxLeverage > cs.ClosedMaxLeverage {
			return fmt.Errorf("cannot loosen closed-session risk limits")
		}
		curClosedOI, _ := parseBigIntOrZero(cs.ClosedOiCap)
		newClosedOI, _ := parseBigIntOrZero(ns.ClosedOiCap)
		if curClosedOI.Sign() > 0 && (newClosedOI.Sign() == 0 || newClosedOI.Cmp(curClosedOI) > 0) {
			return fmt.Errorf("cannot raise closed_oi_cap")
		}
		curMinDepth, _ := parseBigIntOrZero(cs.ClosedMinDepth)
		newMinDepth, _ := parseBigIntOrZero(ns.ClosedMinDepth)
		if newMinDepth.Cmp(curMinDepth) < 0 {
			return fmt.Errorf("cannot lower closed_min_depth")
		}
		curMinTrade, _ := parseBigIntOrZero(cs.ClosedMinTradeNotional)
		newMinTrade, _ := parseBigIntOrZero(ns.ClosedMinTradeNotional)
		if newMinTrade.Cmp(curMinTrade) < 0 {
			return fmt.Errorf("cannot lower closed_min_trade_notional")
		}
	}
	return nil
}
