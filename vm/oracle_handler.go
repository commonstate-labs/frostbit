package vm

import (
	"errors"
	"fmt"

	"dex/keys"
	oracleconsensus "dex/oracle/consensus"
	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/proto"
)

func normalizeBlockTimestampSec(ts int64) int64 {
	if ts >= 1_000_000_000_000 {
		return ts / 1000
	}
	return ts
}

func executionTimestampSecFromView(sv StateView) int64 {
	if sv == nil {
		return 0
	}
	if tsView, ok := sv.(interface{ ExecutionTimestamp() (int64, bool) }); ok {
		if ts, bound := tsView.ExecutionTimestamp(); bound && ts > 0 {
			return normalizeBlockTimestampSec(ts)
		}
	}
	return 0
}

func loadOracleGlobalConfig(sv StateView, chainID uint64) (*pb.OracleGlobalConfig, error) {
	raw, exists, err := sv.Get(keys.KeyOracleMeta())
	if err != nil {
		return nil, err
	}
	if !exists || len(raw) == 0 {
		return oracleconsensus.DefaultGlobalConfig(chainID), nil
	}
	var cfg pb.OracleGlobalConfig
	if err := proto.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("decode oracle global config: %w", err)
	}
	return &cfg, nil
}

func saveOracleGlobalConfig(sv StateView, cfg *pb.OracleGlobalConfig) error {
	raw, err := proto.Marshal(cfg)
	if err != nil {
		return err
	}
	sv.Set(keys.KeyOracleMeta(), raw)
	return nil
}

func loadOracleModule(sv StateView, id string) (*pb.OracleModule, bool, error) {
	raw, exists, err := sv.Get(keys.KeyOracleModule(id))
	if err != nil || !exists || len(raw) == 0 {
		return nil, false, err
	}
	var m pb.OracleModule
	if err := proto.Unmarshal(raw, &m); err != nil {
		return nil, false, fmt.Errorf("decode oracle module %s: %w", id, err)
	}
	return &m, true, nil
}

func loadOracleSource(sv StateView, id string) (*pb.OracleSource, bool, error) {
	raw, exists, err := sv.Get(keys.KeyOracleSource(id))
	if err != nil || !exists || len(raw) == 0 {
		return nil, false, err
	}
	var s pb.OracleSource
	if err := proto.Unmarshal(raw, &s); err != nil {
		return nil, false, fmt.Errorf("decode oracle source %s: %w", id, err)
	}
	return &s, true, nil
}

func loadOracleFeed(sv StateView, id string) (*pb.OracleFeed, bool, error) {
	raw, exists, err := sv.Get(keys.KeyOracleFeed(id))
	if err != nil || !exists || len(raw) == 0 {
		return nil, false, err
	}
	var f pb.OracleFeed
	if err := proto.Unmarshal(raw, &f); err != nil {
		return nil, false, fmt.Errorf("decode oracle feed %s: %w", id, err)
	}
	return &f, true, nil
}

func loadOracleMarket(sv StateView, pair string) (*pb.OracleMarket, bool, error) {
	raw, exists, err := sv.Get(keys.KeyOracleMarket(pair))
	if err != nil || !exists || len(raw) == 0 {
		return nil, false, err
	}
	var m pb.OracleMarket
	if err := proto.Unmarshal(raw, &m); err != nil {
		return nil, false, fmt.Errorf("decode oracle market %s: %w", pair, err)
	}
	return &m, true, nil
}

func saveOracleMarket(sv StateView, m *pb.OracleMarket) error {
	raw, err := proto.Marshal(m)
	if err != nil {
		return err
	}
	sv.Set(keys.KeyOracleMarket(m.Pair), raw)
	return nil
}

func loadOracleFeedState(sv StateView, feedID string) (*pb.OracleFeedState, bool, error) {
	raw, exists, err := sv.Get(keys.KeyOracleFeedState(feedID))
	if err != nil || !exists || len(raw) == 0 {
		return nil, false, err
	}
	var st pb.OracleFeedState
	if err := proto.Unmarshal(raw, &st); err != nil {
		return nil, false, fmt.Errorf("decode oracle feed state %s: %w", feedID, err)
	}
	return &st, true, nil
}

func saveOracleFeedState(sv StateView, st *pb.OracleFeedState) error {
	raw, err := proto.Marshal(st)
	if err != nil {
		return err
	}
	sv.Set(keys.KeyOracleFeedState(st.FeedId), raw)
	return nil
}

func loadOracleMarketRuntime(sv StateView, pair string) (*pb.OracleMarketRuntimeState, bool, error) {
	raw, exists, err := sv.Get(keys.KeyOracleMarketRuntime(pair))
	if err != nil || !exists || len(raw) == 0 {
		return nil, false, err
	}
	var rt pb.OracleMarketRuntimeState
	if err := proto.Unmarshal(raw, &rt); err != nil {
		return nil, false, fmt.Errorf("decode oracle market runtime %s: %w", pair, err)
	}
	return &rt, true, nil
}

func saveOracleMarketRuntime(sv StateView, rt *pb.OracleMarketRuntimeState) error {
	raw, err := proto.Marshal(rt)
	if err != nil {
		return err
	}
	sv.Set(keys.KeyOracleMarketRuntime(rt.Pair), raw)
	return nil
}

func loadOraclePendingSplit(sv StateView, pair string) (*pb.OracleCorporateSplitAction, bool, error) {
	raw, exists, err := sv.Get(keys.KeyOraclePendingSplit(pair))
	if err != nil || !exists || len(raw) == 0 {
		return nil, false, err
	}
	var act pb.OracleCorporateSplitAction
	if err := proto.Unmarshal(raw, &act); err != nil {
		return nil, false, fmt.Errorf("decode oracle pending split %s: %w", pair, err)
	}
	return &act, true, nil
}

func setOracleFeedMarketReverseIndexes(sv StateView, m *pb.OracleMarket) {
	if m == nil || m.Pair == "" {
		return
	}
	if m.FeedId != "" {
		sv.Set(keys.KeyOracleFeedMarket(m.FeedId, m.Pair), []byte{1})
	}
}

func clearOracleFeedMarketReverseIndexes(sv StateView, m *pb.OracleMarket) {
	if m == nil || m.Pair == "" {
		return
	}
	if m.FeedId != "" {
		sv.Del(keys.KeyOracleFeedMarket(m.FeedId, m.Pair))
	}
}

func syncOracleMarketScheduleDue(sv StateView, pair string, oldTs, newTs int64) {
	if pair == "" || oldTs == newTs {
		return
	}
	if oldTs > 0 {
		sv.Del(keys.KeyOracleScheduleDue(oldTs, pair))
	}
	if newTs > 0 {
		sv.Set(keys.KeyOracleScheduleDue(newTs, pair), []byte(pair))
	}
}

                                                                                                                            
type OracleReportTxHandler struct{}

func (h *OracleReportTxHandler) Kind() string            { return "oracle_report" }
func (h *OracleReportTxHandler) Apply(_ *pb.AnyTx) error { return ErrNotImplemented }

func (h *OracleReportTxHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	rtx := tx.GetOracleReportTx()
	if rtx == nil || rtx.Base == nil {
		return nil, failedReceipt(tx.GetBase(), "invalid oracle report tx"), errors.New("invalid oracle report tx")
	}
	base := rtx.Base
	height := base.ExecutedHeight
	chainID := networkChainIDFromView(sv)

	if !protocol.V11Active(chainID, height) {
		return nil, failedReceipt(base, "oracle report requires v1.1 activation"), errors.New("oracle report requires v1.1 activation")
	}
	if _, err := loadActiveMinerInfoByAddr(sv, base.FromAddress); err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	cfg, err := loadOracleGlobalConfig(sv, chainID)
	if err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	if cfg.RoundIntervalBlocks == 0 {
		return nil, failedReceipt(base, "oracle round interval is zero"), errors.New("oracle round interval is zero")
	}
	expectedRound := protocol.OracleRoundForHeight(height, cfg.RoundIntervalBlocks)
	if rtx.Round != expectedRound {
		err := fmt.Errorf("oracle report round %d != current round %d", rtx.Round, expectedRound)
		return nil, failedReceipt(base, err.Error()), err
	}

	reportKey := keys.KeyOracleRoundReport(rtx.Round, base.FromAddress)
	if _, exists, err := sv.Get(reportKey); err != nil {
		return nil, failedReceipt(base, err.Error()), err
	} else if exists {
		err := fmt.Errorf("duplicate oracle report for round %d by %s", rtx.Round, base.FromAddress)
		return nil, failedReceipt(base, err.Error()), err
	}

	if len(rtx.Quotes) == 0 {
		return nil, failedReceipt(base, "oracle report is empty"), errors.New("oracle report is empty")
	}
	if len(rtx.Quotes) > protocol.OracleMaxQuotesPerReport {
		err := fmt.Errorf("oracle report quotes %d exceeds max %d", len(rtx.Quotes), protocol.OracleMaxQuotesPerReport)
		return nil, failedReceipt(base, err.Error()), err
	}

	blockTsSec := executionTimestampSecFromView(sv)
	prevFeedID := ""
	for i, q := range rtx.Quotes {
		if q == nil || q.FeedId == "" {
			return nil, failedReceipt(base, "nil quote or empty feed_id"), errors.New("nil quote or empty feed_id")
		}
		if i > 0 && q.FeedId <= prevFeedID {
			err := fmt.Errorf("oracle report quotes must be strictly sorted by feed_id (%q <= %q)", q.FeedId, prevFeedID)
			return nil, failedReceipt(base, err.Error()), err
		}
		prevFeedID = q.FeedId

		feed, exists, err := loadOracleFeed(sv, q.FeedId)
		if err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
		if !exists || feed == nil || !feed.Enabled {
			err := fmt.Errorf("oracle feed %s not found or disabled", q.FeedId)
			return nil, failedReceipt(base, err.Error()), err
		}
		if q.FeedVersion != feed.Version {
			err := fmt.Errorf("oracle feed %s version mismatch: got %d want %d", q.FeedId, q.FeedVersion, feed.Version)
			return nil, failedReceipt(base, err.Error()), err
		}
		if _, ok := oracleconsensus.ParsePositiveBigInt(q.PriceWad); !ok {
			err := fmt.Errorf("oracle feed %s invalid price_wad", q.FeedId)
			return nil, failedReceipt(base, err.Error()), err
		}
		if q.SourceCount < feed.MinSources {
			err := fmt.Errorf("oracle feed %s source_count %d < min_sources %d", q.FeedId, q.SourceCount, feed.MinSources)
			return nil, failedReceipt(base, err.Error()), err
		}
		if q.SourceSpreadBps > feed.MaxSourceSpreadBps {
			err := fmt.Errorf("oracle feed %s spread %d > max %d", q.FeedId, q.SourceSpreadBps, feed.MaxSourceSpreadBps)
			return nil, failedReceipt(base, err.Error()), err
		}
		if q.MinSourceTs > 0 && q.MaxSourceTs > 0 && q.MinSourceTs > q.MaxSourceTs {
			err := fmt.Errorf("oracle feed %s min_source_ts > max_source_ts", q.FeedId)
			return nil, failedReceipt(base, err.Error()), err
		}
		if blockTsSec > 0 && feed.MaxSourceAgeSec > 0 {
			if q.MinSourceTs == 0 {
				err := fmt.Errorf("oracle feed %s missing min_source_ts", q.FeedId)
				return nil, failedReceipt(base, err.Error()), err
			}
			if q.MaxSourceTs > blockTsSec+60 {
				err := fmt.Errorf("oracle feed %s source timestamp in future", q.FeedId)
				return nil, failedReceipt(base, err.Error()), err
			}
			if blockTsSec > q.MinSourceTs && uint64(blockTsSec-q.MinSourceTs) > feed.MaxSourceAgeSec {
				err := fmt.Errorf("oracle feed %s quote too old", q.FeedId)
				return nil, failedReceipt(base, err.Error()), err
			}
		}
	}

	                                                                                                      
	compact := &pb.OracleReportTx{
		Round:  rtx.Round,
		Quotes: rtx.Quotes,
	}
	encoded, err := proto.Marshal(compact)
	if err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	sv.Set(reportKey, encoded)
	return nil, &Receipt{TxID: base.TxId, Status: "SUCCEED"}, nil
}
