package indexdb

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"dex/keys"
	"dex/pb"

	"github.com/cockroachdb/pebble"
)

const (
	KLineMarketSpot               = "spot"
	KLineMarketFuture             = "future"
	MaxKLineCandlesPerBucket      = 5000
	defaultKLineQueryCount        = 1000
	defaultKLinePruneDeletesPerRun = 500

	klineNamespace   = "kline_v1/"
	klineReadyTipKey = klineNamespace + "ready_tip"
	klinePairPrefix  = klineNamespace + "pair/"
)

var (
	KLineBuckets = []uint64{1, 5, 20, 100}

	spotTradeRecordFamilyPrefix   = strings.TrimSuffix(keys.KeyTradeRecordPrefix(""), "_")
	futureTradeRecordFamilyPrefix = strings.TrimSuffix(keys.KeyFutureTradeRecordPrefix(""), "_")
)

type KLineCandle struct {
	StartHeight     uint64 `json:"start_height"`
	EndHeight       uint64 `json:"end_height"`
	LastTradeHeight uint64 `json:"last_trade_height,omitempty"`
	StartTimeMs     int64  `json:"start_time_ms,omitempty"`
	Open            string `json:"open"`
	High            string `json:"high"`
	Low             string `json:"low"`
	Close           string `json:"close"`
	Volume          string `json:"volume"`
	Trades          uint64 `json:"trades"`
	Liquidations    uint64 `json:"liquidations,omitempty"`
}

type klineTrade struct {
	market string
	record *pb.TradeRecord
}

type klinePairKey struct {
	market, pair string
}

func klineBucketStart(height, bucket uint64) uint64 {
	if height == 0 || bucket == 0 {
		return 0
	}
	return ((height - 1) / bucket * bucket) + 1
}

func klineBucketAllowed(bucket uint64) bool {
	for _, b := range KLineBuckets {
		if bucket == b {
			return true
		}
	}
	return false
}

func klineBucketPrefix(market, pair string, bucket uint64) string {
	return fmt.Sprintf("%s%s/%s/%d/", klineNamespace, market, pair, bucket)
}

func klineCandleKey(market, pair string, bucket, startHeight uint64) string {
	return fmt.Sprintf("%s%s/%s/%d/%020d", klineNamespace, market, pair, bucket, startHeight)
}

func klineActivePairKey(market, pair string) string {
	return klinePairPrefix + market + "/" + pair
}

func parseKLineCandleStartHeight(key, prefix []byte) (uint64, bool) {
	if len(key) != len(prefix)+20 {
		return 0, false
	}
	h, err := strconv.ParseUint(string(key[len(prefix):]), 10, 64)
	return h, err == nil
}

func compareKLineDecimalStrings(a, b string) int {
	ai, aok := new(big.Int).SetString(a, 10)
	bi, bok := new(big.Int).SetString(b, 10)
	if aok && bok {
		return ai.Cmp(bi)
	}
	return strings.Compare(a, b)
}

func addKLineIntegerStrings(a, b string) string {
	ai, aok := new(big.Int).SetString(a, 10)
	if !aok {
		ai = new(big.Int)
	}
	bi, bok := new(big.Int).SetString(b, 10)
	if !bok {
		return ai.String()
	}
	return ai.Add(ai, bi).String()
}

                                                                        
                                                                      
func (idb *IndexDB) applyBlockKLines(batch *IndexBatch, blockHeight uint64, observedAtMs int64, trades []klineTrade) error {
	grouped := make(map[klinePairKey][]*pb.TradeRecord)
	for _, item := range trades {
		tr := item.record
		if tr == nil || tr.Height == 0 || tr.Pair == "" || tr.Price == "" || tr.Amount == "" || strings.ContainsAny(tr.Pair, "/\x00") {
			continue
		}
		pk := klinePairKey{market: item.market, pair: tr.Pair}
		grouped[pk] = append(grouped[pk], tr)
	}

	existingTipRaw, err := idb.Get(klineReadyTipKey)
	if err != nil {
		return err
	}
	var existingTip uint64
	if existingTipRaw != "" {
		existingTip, err = strconv.ParseUint(existingTipRaw, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid kline ready tip %q: %w", existingTipRaw, err)
		}
	}
	if len(grouped) == 0 {
		if existingTipRaw != "" && blockHeight > existingTip {
			return batch.Set(klineReadyTipKey, strconv.FormatUint(blockHeight, 10))
		}
		return nil
	}

	pairs := make([]klinePairKey, 0, len(grouped))
	keySet := make(map[string]struct{}, len(grouped)*len(KLineBuckets))
	for pk, records := range grouped {
		pairs = append(pairs, pk)
		sort.SliceStable(records, func(i, j int) bool {
			if records[i].Height != records[j].Height {
				return records[i].Height < records[j].Height
			}
			if records[i].Timestamp != records[j].Timestamp {
				return records[i].Timestamp < records[j].Timestamp
			}
			return records[i].TradeId < records[j].TradeId
		})
		for _, tr := range records {
			for _, bucket := range KLineBuckets {
				keySet[klineCandleKey(pk.market, pk.pair, bucket, klineBucketStart(tr.Height, bucket))] = struct{}{}
			}
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].market != pairs[j].market {
			return pairs[i].market < pairs[j].market
		}
		return pairs[i].pair < pairs[j].pair
	})

	orderedKeys := make([]string, 0, len(keySet))
	for k := range keySet {
		orderedKeys = append(orderedKeys, k)
	}
	sort.Strings(orderedKeys)

	candles := make(map[string]*KLineCandle, len(orderedKeys))
	if err := walkExact(idb.db, orderedKeys, func(key string, raw []byte) error {
		if len(raw) == 0 {
			return nil
		}
		var c KLineCandle
		if err := json.Unmarshal(raw, &c); err != nil {
			return fmt.Errorf("decode kline candle %q: %w", key, err)
		}
		candles[key] = &c
		return nil
	}); err != nil {
		return err
	}

	heightStr := strconv.FormatUint(blockHeight, 10)
	for _, pk := range pairs {
		records := grouped[pk]
		for _, bucket := range KLineBuckets {
			for _, tr := range records {
				start := klineBucketStart(tr.Height, bucket)
				ckey := klineCandleKey(pk.market, pk.pair, bucket, start)
				c, exists := candles[ckey]
				if !exists {
					c = &KLineCandle{
						StartHeight:     start,
						EndHeight:       start + bucket - 1,
						LastTradeHeight: tr.Height,
						StartTimeMs:     max(0, observedAtMs),
						Open:            tr.Price,
						High:            tr.Price,
						Low:             tr.Price,
						Close:           tr.Price,
						Volume:          "0",
					}
					candles[ckey] = c
				} else if c.StartTimeMs <= 0 && observedAtMs > 0 {
					c.StartTimeMs = observedAtMs
				}
				c.LastTradeHeight = tr.Height
				c.Close = tr.Price
				if compareKLineDecimalStrings(tr.Price, c.High) > 0 {
					c.High = tr.Price
				}
				if compareKLineDecimalStrings(tr.Price, c.Low) < 0 {
					c.Low = tr.Price
				}
				c.Volume = addKLineIntegerStrings(c.Volume, tr.Amount)
				c.Trades++
				if pk.market == KLineMarketFuture && strings.HasPrefix(tr.TradeId, "liq_") {
					c.Liquidations++
				}
			}
		}
		if err := batch.Set(klineActivePairKey(pk.market, pk.pair), heightStr); err != nil {
			return err
		}
	}

	for _, ckey := range orderedKeys {
		raw, err := json.Marshal(candles[ckey])
		if err != nil {
			return err
		}
		if err := batch.SetBytes(ckey, raw); err != nil {
			return err
		}
	}
	nextTip := blockHeight
	if existingTip > nextTip {
		nextTip = existingTip
	}
	return batch.Set(klineReadyTipKey, strconv.FormatUint(nextTip, 10))
}

                                                                                
                                                                                 
                                                                            
func (idb *IndexDB) GetKLines(market, pair string, buckets []uint64, count int) (map[string][]KLineCandle, uint64, bool, error) {
	if idb == nil || idb.db == nil {
		return nil, 0, false, nil
	}
	if market != KLineMarketSpot && market != KLineMarketFuture {
		return nil, 0, false, fmt.Errorf("invalid kline market %q", market)
	}
	if pair == "" || strings.ContainsAny(pair, "/\x00") {
		return nil, 0, false, fmt.Errorf("invalid kline pair %q", pair)
	}
	if count <= 0 {
		count = defaultKLineQueryCount
	}
	if count > MaxKLineCandlesPerBucket {
		count = MaxKLineCandlesPerBucket
	}

	selected := make([]uint64, 0, len(KLineBuckets))
	seen := make(map[uint64]struct{}, len(KLineBuckets))
	for _, b := range buckets {
		if !klineBucketAllowed(b) {
			continue
		}
		if _, ok := seen[b]; ok {
			continue
		}
		seen[b] = struct{}{}
		selected = append(selected, b)
	}
	if len(selected) == 0 {
		selected = KLineBuckets
	}

	snap := idb.db.NewSnapshot()
	defer snap.Close()

	rawTip, err := getIndexValue(snap, klineReadyTipKey)
	if err != nil {
		return nil, 0, false, err
	}
	if rawTip == "" {
		return nil, 0, false, nil
	}
	tip, err := strconv.ParseUint(rawTip, 10, 64)
	if err != nil {
		return nil, 0, false, fmt.Errorf("invalid kline ready tip %q: %w", rawTip, err)
	}

	out := make(map[string][]KLineCandle, len(selected))
	for _, bucket := range selected {
		pfx := []byte(klineBucketPrefix(market, pair, bucket))
		iter, err := snap.NewIter(&pebble.IterOptions{LowerBound: pfx, UpperBound: prefixUpperBound(pfx)})
		if err != nil {
			return nil, 0, false, err
		}
		candles := make([]KLineCandle, 0)
		for ok := iter.Last(); ok && len(candles) < count; ok = iter.Prev() {
			var c KLineCandle
			if err := json.Unmarshal(iter.Value(), &c); err != nil {
				iter.Close()
				return nil, 0, false, fmt.Errorf("decode kline candle %q: %w", string(iter.Key()), err)
			}
			candles = append(candles, c)
		}
		if err := iter.Error(); err != nil {
			iter.Close()
			return nil, 0, false, err
		}
		if err := iter.Close(); err != nil {
			return nil, 0, false, err
		}
		for i, j := 0, len(candles)-1; i < j; i, j = i+1, j-1 {
			candles[i], candles[j] = candles[j], candles[i]
		}
		out[strconv.FormatUint(bucket, 10)] = candles
	}
	return out, tip, true, nil
}

                                                                         
                                                                        
func (idb *IndexDB) PruneKLinesLimited(maxDeletes int) (int, error) {
	if idb == nil || idb.db == nil {
		return 0, nil
	}
	retentionMu.Lock()
	defer retentionMu.Unlock()
	return idb.pruneKLinesLimited(maxDeletes)
}

func (idb *IndexDB) pruneKLinesLimited(maxDeletes int) (int, error) {
	if idb == nil || idb.db == nil {
		return 0, nil
	}
	if maxDeletes <= 0 {
		maxDeletes = defaultKLinePruneDeletesPerRun
	}
	readyRaw, err := idb.Get(klineReadyTipKey)
	if err != nil || readyRaw == "" {
		return 0, err
	}

	snap := idb.db.NewSnapshot()
	defer snap.Close()

	pairPfx := []byte(klinePairPrefix)
	pairIter, err := snap.NewIter(&pebble.IterOptions{LowerBound: pairPfx, UpperBound: prefixUpperBound(pairPfx)})
	if err != nil {
		return 0, err
	}
	defer pairIter.Close()

	toDelete := make([][]byte, 0, min(maxDeletes, 64))
	for ok := pairIter.First(); ok && len(toDelete) < maxDeletes; ok = pairIter.Next() {
		rest := string(pairIter.Key()[len(klinePairPrefix):])
		market, pair, found := strings.Cut(rest, "/")
		if !found || (market != KLineMarketSpot && market != KLineMarketFuture) || pair == "" || strings.ContainsAny(pair, "/\x00") {
			continue
		}
		for _, bucket := range KLineBuckets {
			if len(toDelete) >= maxDeletes {
				break
			}
			pfx := []byte(klineBucketPrefix(market, pair, bucket))
			it, err := snap.NewIter(&pebble.IterOptions{LowerBound: pfx, UpperBound: prefixUpperBound(pfx)})
			if err != nil {
				return 0, err
			}
			pruned, err := collectExcessKLineKeys(it, pfx, bucket, maxDeletes-len(toDelete))
			closeErr := it.Close()
			if err != nil {
				return 0, err
			}
			if closeErr != nil {
				return 0, closeErr
			}
			toDelete = append(toDelete, pruned...)
		}
	}
	if err := pairIter.Error(); err != nil {
		return 0, err
	}
	if len(toDelete) == 0 {
		return 0, nil
	}

	idb.writeMu.Lock()
	defer idb.writeMu.Unlock()
	if currentReady, err := idb.Get(klineReadyTipKey); err != nil || currentReady == "" {
		return 0, err
	}
	batch := idb.db.NewBatch()
	defer batch.Close()
	for _, key := range toDelete {
		if err := batch.Delete(key, pebble.NoSync); err != nil {
			return 0, err
		}
	}
	if err := batch.Commit(pebble.NoSync); err != nil {
		return 0, err
	}
	return len(toDelete), nil
}

func collectExcessKLineKeys(it *pebble.Iterator, prefix []byte, bucket uint64, limit int) ([][]byte, error) {
	if limit <= 0 || !it.Last() {
		return nil, it.Error()
	}
	lastStart, ok := parseKLineCandleStartHeight(it.Key(), prefix)
	if !ok || !it.First() {
		return nil, it.Error()
	}
	firstStart, ok := parseKLineCandleStartHeight(it.Key(), prefix)
	if !ok {
		return nil, it.Error()
	}
	                                                                        
	if lastStart >= firstStart && (lastStart-firstStart)/bucket+1 <= MaxKLineCandlesPerBucket {
		return nil, it.Error()
	}

	if !it.Last() {
		return nil, it.Error()
	}
	kept := 1
	for kept < MaxKLineCandlesPerBucket && it.Prev() {
		kept++
	}
	if err := it.Error(); err != nil {
		return nil, err
	}
	if kept < MaxKLineCandlesPerBucket || !it.Prev() {
		return nil, it.Error()
	}
	cutoff := append([]byte(nil), it.Key()...)
	var out [][]byte
	for ok := it.First(); ok && len(out) < limit; ok = it.Next() {
		if bytes.Compare(it.Key(), cutoff) > 0 {
			break
		}
		out = append(out, append([]byte(nil), it.Key()...))
	}
	return out, it.Error()
}
