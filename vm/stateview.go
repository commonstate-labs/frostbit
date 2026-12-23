package vm

import (
	"dex/future"
	keypkg "dex/keys"
	"dex/pb"
	"dex/protocol"
	statedb "dex/stateDB"
	"errors"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/cockroachdb/pebble"
)

const (
	stateViewParallelDiffMinKeys = 4096
	stateViewParallelDiffMaxWork = 8
)

var (
	futureMarketConfigPrefix = keypkg.KeyFutureMarketConfigPrefix()
	govParamsStateKey        = keypkg.KeyGovParams()
)

type cachedGovParams struct {
	valid   bool
	chainID uint64
	height  uint64
	params  protocol.EffectiveGovParams
	raw     *pb.GovParams
}

                                              

                         
type ovVal struct {
	val   []byte
	exist bool                        
}

type phaseBaselineVal struct {
	val   []byte
	exist bool
	known bool                                                                                          
}

                                     
type change struct {
	key     string
	prev    ovVal
	hasPrev bool
}

                                        

                                            
type overlayStateView struct {
	activityObservationBound bool
	activityObservation      bool
	mu                       sync.RWMutex
	networkChainID           uint64                                                                     
	executionHeight          uint64
	executionHeightBound     bool
	executionTimestamp       int64
	executionTimestampBound  bool
	read                     ReadThroughFn
	baseBatchRead            BatchReadFn
	scan                     ScanFn
	scanLimit                ScanWithLimitFn
	scanLimitReverse         ScanWithLimitReverseFn
	scanLimitOrdered         ScanWithLimitOrderedFn
	scanLimitAfter           ScanWithLimitOrderedAfterFn
	scanKeysOrdered          ScanKeysWithLimitOrderedFn
	scanKeysAfter            ScanKeysWithLimitOrderedAfterFn
	scanFutureBook           ScanFutureOrderbookFn
	scanFutureBookVisit      ScanFutureOrderbookVisitFn
	openFutureBookCursor     OpenFutureOrderbookCursorFn
	openKeysCursor           OpenKeysCursorFn
	overlay                  map[string]ovVal
	overlayIndex             *overlayKeyIndex
	baseGetCache             map[string]ovVal
	baseScanCache            map[string]map[string][]byte
	baseOrderedCache         map[orderedScanCacheKey][]KVPair
	futureMarketCache        map[string]future.MarketConfig
	govParamsCache           cachedGovParams
	activitySeq              map[string]uint32
	activitySeqLog           []activitySeqChange
	changelog                []change
	revision                 uint64
	phaseTracking            bool
	phaseBaseline            map[string]phaseBaselineVal
}

func (s *overlayStateView) BindNetworkChainID(chainID uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.networkChainID = chainID
}

func (s *overlayStateView) BindOrderbookCursors(openFuture OpenFutureOrderbookCursorFn, openKeys OpenKeysCursorFn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.openFutureBookCursor = openFuture
	s.openKeysCursor = openKeys
}

type orderedKeyVisitor interface {
	VisitOrderedKeysAfter(prefix, startAfter string, limit int, reverse bool, visit func(string) bool) error
}

func (s *overlayStateView) NetworkChainID() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.networkChainID
}

                                                                               
func (s *overlayStateView) BindExecutionHeight(height uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.executionHeight, s.executionHeightBound = height, true
}

func (s *overlayStateView) ExecutionHeight() (uint64, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.executionHeight, s.executionHeightBound
}

                                                                                  
func (s *overlayStateView) BindExecutionTimestamp(ts int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.executionTimestamp, s.executionTimestampBound = ts, true
}

func (s *overlayStateView) ExecutionTimestamp() (int64, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.executionTimestamp, s.executionTimestampBound
}

type orderedScanCacheKey struct {
	prefix     string
	startAfter string
	limit      int
	reverse    bool
}

type activitySeqChange struct {
	snap   int
	prefix string
	prev   uint32
	had    bool
}

                                                                          
                                                                          
                                                                              
                                                                              
                                                    
func isStateViewNotFound(err error) bool {
	return errors.Is(err, statedb.ErrNotFound) ||
		errors.Is(err, statedb.ErrKVNotFound) ||
		errors.Is(err, pebble.ErrNotFound)
}

                                     
func NewStateView(read ReadThroughFn, scan ScanFn) StateView {
	return &overlayStateView{
		read:      read,
		scan:      scan,
		overlay:   make(map[string]ovVal, 1024),
		changelog: make([]change, 0, 1024),
	}
}

                                                                  
func NewStateViewWithLimitScan(read ReadThroughFn, scan ScanFn, scanLimit ScanWithLimitFn, scanLimitReverse ScanWithLimitReverseFn) StateView {
	return NewStateViewWithLimitScanOrdered(read, scan, scanLimit, scanLimitReverse, nil, nil)
}

func NewStateViewWithLimitScanOrdered(read ReadThroughFn, scan ScanFn, scanLimit ScanWithLimitFn, scanLimitReverse ScanWithLimitReverseFn, scanLimitOrdered ScanWithLimitOrderedFn, scanLimitAfter ScanWithLimitOrderedAfterFn) StateView {
	return &overlayStateView{
		read:             read,
		scan:             scan,
		scanLimit:        scanLimit,
		scanLimitReverse: scanLimitReverse,
		scanLimitOrdered: scanLimitOrdered,
		scanLimitAfter:   scanLimitAfter,
		overlay:          make(map[string]ovVal, 1024),
		changelog:        make([]change, 0, 1024),
	}
}

func NewStateViewWithLimitScanOrderedAndBatch(read ReadThroughFn, batchRead BatchReadFn, scan ScanFn, scanLimit ScanWithLimitFn, scanLimitReverse ScanWithLimitReverseFn, scanLimitOrdered ScanWithLimitOrderedFn, scanLimitAfter ScanWithLimitOrderedAfterFn) StateView {
	sv := NewStateViewWithLimitScanOrdered(read, scan, scanLimit, scanLimitReverse, scanLimitOrdered, scanLimitAfter).(*overlayStateView)
	sv.baseBatchRead = batchRead
	return sv
}

func NewStateViewWithLimitScanOrderedBatchAndKeys(read ReadThroughFn, batchRead BatchReadFn, scan ScanFn, scanLimit ScanWithLimitFn, scanLimitReverse ScanWithLimitReverseFn, scanLimitOrdered ScanWithLimitOrderedFn, scanLimitAfter ScanWithLimitOrderedAfterFn, scanKeysOrdered ScanKeysWithLimitOrderedFn, scanKeysAfter ScanKeysWithLimitOrderedAfterFn) StateView {
	sv := NewStateViewWithLimitScanOrderedAndBatch(read, batchRead, scan, scanLimit, scanLimitReverse, scanLimitOrdered, scanLimitAfter).(*overlayStateView)
	sv.scanKeysOrdered = scanKeysOrdered
	sv.scanKeysAfter = scanKeysAfter
	return sv
}

func NewStateViewWithLimitScanOrderedBatchKeysAndFuture(read ReadThroughFn, batchRead BatchReadFn, scan ScanFn, scanLimit ScanWithLimitFn, scanLimitReverse ScanWithLimitReverseFn, scanLimitOrdered ScanWithLimitOrderedFn, scanLimitAfter ScanWithLimitOrderedAfterFn, scanKeysOrdered ScanKeysWithLimitOrderedFn, scanKeysAfter ScanKeysWithLimitOrderedAfterFn, scanFutureBook ScanFutureOrderbookFn, scanFutureBookVisit ScanFutureOrderbookVisitFn) StateView {
	sv := NewStateViewWithLimitScanOrderedBatchAndKeys(read, batchRead, scan, scanLimit, scanLimitReverse, scanLimitOrdered, scanLimitAfter, scanKeysOrdered, scanKeysAfter).(*overlayStateView)
	sv.scanFutureBook = scanFutureBook
	sv.scanFutureBookVisit = scanFutureBookVisit
	return sv
}

func releaseStateViewHistory(sv StateView) {
	if releaser, ok := sv.(interface{ ReleaseHistory() }); ok {
		releaser.ReleaseHistory()
	}
}

func stateViewChangedKeysSince(sv StateView, snap int) map[string]struct{} {
	if tracker, ok := sv.(interface{ ChangedKeysSince(int) map[string]struct{} }); ok {
		return tracker.ChangedKeysSince(snap)
	}
	return nil
}

func stateViewHasPendingWrite(sv StateView, key string) bool {
	if tracker, ok := sv.(interface{ HasPendingWrite(string) bool }); ok {
		return tracker.HasPendingWrite(key)
	}
	return false
}

func prefetchStateViewOldValues(sv StateView) error {
	if prefetcher, ok := sv.(interface{ PrefetchMissingOldValues() error }); ok {
		return prefetcher.PrefetchMissingOldValues()
	}
	return nil
}

func applyWriteOpsToStateView(sv StateView, ops []WriteOp) {
	if applier, ok := sv.(interface{ ApplyWriteOps([]WriteOp) }); ok {
		applier.ApplyWriteOps(ops)
		return
	}
	for i := range ops {
		op := &ops[i]
		if op.Key == "" {
			continue
		}
		if op.Del {
			sv.Del(op.Key)
			continue
		}
		sv.Set(op.Key, op.Value)
	}
}

func (s *overlayStateView) cachedFutureMarket(pair string) (future.MarketConfig, bool) {
	s.mu.RLock()
	cfg, ok := s.futureMarketCache[pair]
	s.mu.RUnlock()
	return cfg, ok
}

func (s *overlayStateView) rememberFutureMarket(pair string, cfg future.MarketConfig) {
	s.mu.Lock()
	if s.futureMarketCache == nil {
		s.futureMarketCache = make(map[string]future.MarketConfig, 8)
	}
	s.futureMarketCache[pair] = cfg
	s.mu.Unlock()
}

func (s *overlayStateView) invalidateFutureMarketLocked(key string) {
	if key == govParamsStateKey {
		s.govParamsCache.valid = false
		clear(s.futureMarketCache)
		return
	}
	if s.futureMarketCache != nil && strings.HasPrefix(key, futureMarketConfigPrefix) {
		delete(s.futureMarketCache, key[len(futureMarketConfigPrefix):])
	}
}

func (s *overlayStateView) ApplyWriteOps(ops []WriteOp) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range ops {
		op := &ops[i]
		if op.Key == "" {
			continue
		}
		if op.HasOldValue {
			s.rememberBaseValueLocked(op.Key, op.OldValue, op.OldExists)
		}
		s.recordPhaseBaselineLocked(op.Key)
		s.invalidateFutureMarketLocked(op.Key)
		if _, has := s.overlay[op.Key]; !has {
			s.insertOverlayKeyLocked(op.Key)
		}
		if op.Del {
			s.overlay[op.Key] = ovVal{exist: false}
			s.revision++
			continue
		}
		s.overlay[op.Key] = ovVal{val: cloneBytes(op.Value), exist: true}
		s.revision++
	}
}

func (s *overlayStateView) Get(key string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if v, ok := s.overlay[key]; ok {
		if !v.exist {                      
			return nil, false, nil
		}
		                                    
		result := make([]byte, len(v.val))
		copy(result, v.val)
		return result, true, nil
	}
	if v, ok := s.baseGetCache[key]; ok {
		if !v.exist {
			return nil, false, nil
		}
		return cloneBytes(v.val), true, nil
	}

	                        
	val, err := s.read(key)
	if err != nil {
		if isStateViewNotFound(err) {
			s.rememberBaseValueLocked(key, nil, false)
			return nil, false, nil
		}
		return nil, false, err
	}
	if val == nil {
		s.rememberBaseValueLocked(key, nil, false)
		return nil, false, nil
	}
	s.rememberBaseValueLocked(key, val, true)
	return val, true, nil
}

func (s *overlayStateView) GetMany(keys []string) (map[string][]byte, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	result := make(map[string][]byte, len(keys))
	missing := make([]string, 0, len(keys))

	s.mu.Lock()
	seen := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		if v, ok := s.overlay[key]; ok {
			if v.exist {
				result[key] = cloneBytes(v.val)
			}
			continue
		}
		if v, ok := s.baseGetCache[key]; ok {
			if v.exist {
				result[key] = cloneBytes(v.val)
			}
			continue
		}
		missing = append(missing, key)
	}
	batchRead := s.baseBatchRead
	read := s.read
	s.mu.Unlock()

	if len(missing) == 0 {
		return result, nil
	}
	if batchRead != nil {
		values, err := batchRead(missing)
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, key := range missing {
			if _, ok := s.baseGetCache[key]; ok {
				if v, ok := s.baseGetCache[key]; ok && v.exist {
					result[key] = cloneBytes(v.val)
				}
				continue
			}
			v, exists := values[key]
			s.rememberBaseValueLocked(key, v, exists)
			if exists {
				result[key] = cloneBytes(v)
			}
		}
		return result, nil
	}
	if read == nil {
		return result, nil
	}
	values := make(map[string]ovVal, len(missing))
	for _, key := range missing {
		v, err := read(key)
		if err != nil {
			if isStateViewNotFound(err) {
				values[key] = ovVal{exist: false}
				continue
			}
			return nil, err
		}
		values[key] = ovVal{val: v, exist: v != nil}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range missing {
		if _, ok := s.baseGetCache[key]; ok {
			if v, ok := s.baseGetCache[key]; ok && v.exist {
				result[key] = cloneBytes(v.val)
			}
			continue
		}
		v := values[key]
		s.rememberBaseValueLocked(key, v.val, v.exist)
		if v.exist {
			result[key] = cloneBytes(v.val)
		}
	}
	return result, nil
}

func (s *overlayStateView) rememberBaseValueLocked(key string, val []byte, exists bool) {
	if key == "" {
		return
	}
	if s.baseGetCache == nil {
		s.baseGetCache = make(map[string]ovVal)
	}
	if _, ok := s.baseGetCache[key]; ok {
		return
	}
	if !exists {
		s.baseGetCache[key] = ovVal{exist: false}
		return
	}
	s.baseGetCache[key] = ovVal{val: cloneBytes(val), exist: true}
}

func (s *overlayStateView) rememberBaseMapLocked(base map[string][]byte) {
	for k, v := range base {
		s.rememberBaseValueLocked(k, v, true)
	}
}

func (s *overlayStateView) rememberBasePairsLocked(base []KVPair) {
	for _, p := range base {
		s.rememberBaseValueLocked(p.Key, p.Value, true)
	}
}

func (s *overlayStateView) Set(key string, val []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.recordPhaseBaselineLocked(key)
	s.invalidateFutureMarketLocked(key)
	if key == govParamsStateKey {
		s.govParamsCache.valid = false
	}
	prev, has := s.overlay[key]
	s.changelog = append(s.changelog, change{key: key, prev: prev, hasPrev: has})
	if !has {
		s.insertOverlayKeyLocked(key)
	}
	                                                   
	valCopy := make([]byte, len(val))
	copy(valCopy, val)
	s.overlay[key] = ovVal{val: valCopy, exist: true}
	s.revision++
}

func (s *overlayStateView) recordPhaseBaselineLocked(key string) {
	if !s.phaseTracking || key == "" {
		return
	}
	if _, recorded := s.phaseBaseline[key]; recorded {
		return
	}
	if prev, ok := s.overlay[key]; ok {
		s.phaseBaseline[key] = phaseBaselineVal{val: prev.val, exist: prev.exist, known: true}
		return
	}
	if base, ok := s.baseGetCache[key]; ok {
		s.phaseBaseline[key] = phaseBaselineVal{val: base.val, exist: base.exist, known: true}
		return
	}
	s.phaseBaseline[key] = phaseBaselineVal{}
}

func cloneBytes(v []byte) []byte {
	if v == nil {
		return nil
	}
	out := make([]byte, len(v))
	copy(out, v)
	return out
}

func cloneKVPairs(in []KVPair) []KVPair {
	out := make([]KVPair, 0, len(in))
	for _, p := range in {
		out = append(out, KVPair{Key: p.Key, Value: cloneBytes(p.Value)})
	}
	return out
}

func cloneBytesMap(in map[string][]byte) map[string][]byte {
	out := make(map[string][]byte, len(in))
	for k, v := range in {
		out[k] = cloneBytes(v)
	}
	return out
}

func prefixUpperBoundString(prefix string) (string, bool) {
	if prefix == "" {
		return "", false
	}
	b := []byte(prefix)
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] != 0xff {
			b[i]++
			return string(b[:i+1]), true
		}
	}
	return "", false
}

func (s *overlayStateView) insertOverlayKeyLocked(key string) {
	if s.overlayIndex != nil {
		s.overlayIndex.insert(key)
	}
}

func (s *overlayStateView) removeOverlayKeyLocked(key string) {
	if s.overlayIndex != nil {
		s.overlayIndex.remove(key)
	}
}

func (s *overlayStateView) ensureOverlayIndexLocked() {
	if s.overlayIndex != nil {
		return
	}
	keys := make([]string, 0, len(s.overlay))
	for k := range s.overlay {
		keys = append(keys, k)
	}
	s.overlayIndex = newOverlayKeyIndex(keys)
}

func (s *overlayStateView) overlayKeysLocked(prefix, startAfter, frontier string, reverse bool) []string {
	s.ensureOverlayIndexLocked()
	return s.overlayIndex.rangeKeys(prefix, startAfter, frontier, reverse)
}

func (s *overlayStateView) overlayTombstoneCountLocked(prefix, startAfter string, reverse bool) int {
	count := 0
	for _, k := range s.overlayKeysLocked(prefix, startAfter, "", reverse) {
		if !s.overlay[k].exist {
			count++
		}
	}
	return count
}

func (s *overlayStateView) effectiveBaseLimitLocked(prefix, startAfter string, limit int, reverse bool) int {
	if limit <= 0 {
		return limit
	}
	return limit + s.overlayTombstoneCountLocked(prefix, startAfter, reverse)
}

func (s *overlayStateView) baseScanCachedLocked(prefix string) (map[string][]byte, error) {
	if s.scan == nil {
		return nil, nil
	}
	if s.baseScanCache != nil {
		if cached, ok := s.baseScanCache[prefix]; ok {
			return cloneBytesMap(cached), nil
		}
	}
	base, err := s.scan(prefix)
	if err != nil {
		return nil, err
	}
	s.rememberBaseMapLocked(base)
	if s.baseScanCache == nil {
		s.baseScanCache = make(map[string]map[string][]byte)
	}
	cached := cloneBytesMap(base)
	s.baseScanCache[prefix] = cached
	return cloneBytesMap(cached), nil
}

func (s *overlayStateView) baseOrderedCachedLocked(prefix, startAfter string, limit int, reverse bool) ([]KVPair, error) {
	key := orderedScanCacheKey{prefix: prefix, startAfter: startAfter, limit: limit, reverse: reverse}
	if s.baseOrderedCache != nil {
		if cached, ok := s.baseOrderedCache[key]; ok {
			return cached, nil
		}
	}

	var (
		base []KVPair
		err  error
	)
	if startAfter != "" && s.scanLimitAfter != nil {
		base, err = s.scanLimitAfter(prefix, startAfter, limit, reverse)
	} else if startAfter == "" && s.scanLimitOrdered != nil {
		base, err = s.scanLimitOrdered(prefix, limit, reverse)
	} else {
		var kvs map[string][]byte
		if startAfter != "" && s.scan != nil {
			kvs, err = s.scan(prefix)
		} else if reverse && s.scanLimitReverse != nil {
			kvs, err = s.scanLimitReverse(prefix, limit)
		} else if !reverse && s.scanLimit != nil {
			kvs, err = s.scanLimit(prefix, limit)
		} else if s.scan != nil {
			kvs, err = s.scan(prefix)
		}
		if err != nil {
			return nil, err
		}
		base = kvMapToOrderedPairs(kvs, reverse)
	}
	if startAfter != "" {
		filtered := base[:0]
		for _, pair := range base {
			if orderedAfter(pair.Key, startAfter, reverse) {
				filtered = append(filtered, pair)
			}
		}
		base = filtered
	}
	if limit > 0 && len(base) > limit {
		base = base[:limit]
	}
	s.rememberBasePairsLocked(base)
	if s.baseOrderedCache == nil {
		s.baseOrderedCache = make(map[orderedScanCacheKey][]KVPair)
	}
	cached := cloneKVPairs(base)
	s.baseOrderedCache[key] = cached
	return cached, nil
}

func (s *overlayStateView) baseOrderedKeysLocked(prefix, startAfter string, limit int, reverse bool) ([]string, error) {
	if startAfter != "" && s.scanKeysAfter != nil {
		return s.scanKeysAfter(prefix, startAfter, limit, reverse)
	}
	if startAfter == "" && s.scanKeysOrdered != nil {
		return s.scanKeysOrdered(prefix, limit, reverse)
	}
	base, err := s.baseOrderedCachedLocked(prefix, startAfter, limit, reverse)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(base))
	for _, p := range base {
		out = append(out, p.Key)
	}
	return out, nil
}

                                            
func (s *overlayStateView) Scan(prefix string) (map[string][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := make(map[string][]byte)

	                                                                                
	base, err := s.baseScanCachedLocked(prefix)
	if err != nil {
		return nil, err
	}
	for k, v := range base {
		result[k] = v
	}

	                        
	for _, k := range s.overlayKeysLocked(prefix, "", "", false) {
		v := s.overlay[k]
		if !v.exist {
			delete(result, k)
			continue
		}
		result[k] = cloneBytes(v.val)
	}

	return result, nil
}

func (s *overlayStateView) NextUserActivitySeq(prefix string) (uint32, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activitySeq == nil {
		s.activitySeq = make(map[string]uint32)
	}
	next, ok := s.activitySeq[prefix]
	if !ok {
		if s.activityObservationBound {
			                                                                  
			                                                                 
			for _, k := range s.overlayKeysLocked(prefix, "", "", false) {
				if s.overlay[k].exist {
					next++
				}
			}
		} else {
			n, err := s.countEffectivePrefixLocked(prefix)
			if err != nil {
				return 0, err
			}
			next = uint32(n)
		}
	}
	if next == ^uint32(0) {
		return 0, errors.New("user activity seq overflow")
	}
	prev, had := s.activitySeq[prefix]
	s.activitySeqLog = append(s.activitySeqLog, activitySeqChange{
		snap:   len(s.changelog),
		prefix: prefix,
		prev:   prev,
		had:    had,
	})
	s.activitySeq[prefix] = next + 1
	return next, nil
}

func (s *overlayStateView) countEffectivePrefixLocked(prefix string) (int, error) {
	base, err := s.baseScanCachedLocked(prefix)
	if err != nil {
		return 0, err
	}
	count := len(base)
	for _, k := range s.overlayKeysLocked(prefix, "", "", false) {
		v := s.overlay[k]
		_, inBase := base[k]
		if v.exist {
			if !inBase {
				count++
			}
			continue
		}
		if inBase {
			count--
		}
	}
	return count, nil
}

                                                                          
func (s *overlayStateView) mergeOverlay(result map[string][]byte, prefix string) {
	for _, k := range s.overlayKeysLocked(prefix, "", "", false) {
		v := s.overlay[k]
		if !v.exist {
			delete(result, k)
			continue
		}
		result[k] = cloneBytes(v.val)
	}
}

func kvMapToOrderedPairs(kvs map[string][]byte, reverse bool) []KVPair {
	keys := make([]string, 0, len(kvs))
	for k := range kvs {
		keys = append(keys, k)
	}
	if reverse {
		sort.Sort(sort.Reverse(sort.StringSlice(keys)))
	} else {
		sort.Strings(keys)
	}
	out := make([]KVPair, 0, len(keys))
	for _, k := range keys {
		val := make([]byte, len(kvs[k]))
		copy(val, kvs[k])
		out = append(out, KVPair{Key: k, Value: val})
	}
	return out
}

func orderedPairsToMap(pairs []KVPair) map[string][]byte {
	out := make(map[string][]byte, len(pairs))
	for _, p := range pairs {
		out[p.Key] = cloneBytes(p.Value)
	}
	return out
}

func orderedCompare(a, b string, reverse bool) int {
	if a == b {
		return 0
	}
	if reverse {
		if a > b {
			return -1
		}
		return 1
	}
	if a < b {
		return -1
	}
	return 1
}

func orderedAfter(key, startAfter string, reverse bool) bool {
	if startAfter == "" {
		return true
	}
	if reverse {
		return key < startAfter
	}
	return key > startAfter
}

func appendKVPairCopy(out []KVPair, key string, value []byte) []KVPair {
	return append(out, KVPair{Key: key, Value: cloneBytes(value)})
}

func (s *overlayStateView) mergeOrderedPairsWithOverlay(base []KVPair, prefix, startAfter string, reverse bool) []KVPair {
	overlayKeys := s.overlayKeysLocked(prefix, startAfter, "", reverse)
	out := make([]KVPair, 0, len(base)+len(overlayKeys))

	baseIdx := 0
	overlayIdx := 0
	overlayDone := func() bool { return overlayIdx >= len(overlayKeys) }
	nextOverlayKey := func() string { return overlayKeys[overlayIdx] }
	advanceOverlay := func() { overlayIdx++ }

	for baseIdx < len(base) || !overlayDone() {
		if baseIdx >= len(base) {
			k := nextOverlayKey()
			v := s.overlay[k]
			if v.exist && orderedAfter(k, startAfter, reverse) {
				out = appendKVPairCopy(out, k, v.val)
			}
			advanceOverlay()
			continue
		}
		if overlayDone() {
			p := base[baseIdx]
			if orderedAfter(p.Key, startAfter, reverse) {
				out = appendKVPairCopy(out, p.Key, p.Value)
			}
			baseIdx++
			continue
		}

		baseKey := base[baseIdx].Key
		overlayKey := nextOverlayKey()
		switch orderedCompare(baseKey, overlayKey, reverse) {
		case 0:
			v := s.overlay[overlayKey]
			if v.exist && orderedAfter(overlayKey, startAfter, reverse) {
				out = appendKVPairCopy(out, overlayKey, v.val)
			}
			baseIdx++
			advanceOverlay()
		case -1:
			p := base[baseIdx]
			if orderedAfter(p.Key, startAfter, reverse) {
				out = appendKVPairCopy(out, p.Key, p.Value)
			}
			baseIdx++
		default:
			v := s.overlay[overlayKey]
			if v.exist && orderedAfter(overlayKey, startAfter, reverse) {
				out = appendKVPairCopy(out, overlayKey, v.val)
			}
			advanceOverlay()
		}
	}
	return out
}

func (s *overlayStateView) mergeOrderedKeysWithOverlay(base []string, prefix, startAfter string, reverse bool) []string {
	overlayKeys := s.overlayKeysLocked(prefix, startAfter, "", reverse)
	out := make([]string, 0, len(base)+len(overlayKeys))

	baseIdx := 0
	overlayIdx := 0
	overlayDone := func() bool { return overlayIdx >= len(overlayKeys) }
	nextOverlayKey := func() string { return overlayKeys[overlayIdx] }
	advanceOverlay := func() { overlayIdx++ }

	for baseIdx < len(base) || !overlayDone() {
		if baseIdx >= len(base) {
			k := nextOverlayKey()
			if s.overlay[k].exist && orderedAfter(k, startAfter, reverse) {
				out = append(out, k)
			}
			advanceOverlay()
			continue
		}
		if overlayDone() {
			k := base[baseIdx]
			if orderedAfter(k, startAfter, reverse) {
				out = append(out, k)
			}
			baseIdx++
			continue
		}

		baseKey := base[baseIdx]
		overlayKey := nextOverlayKey()
		switch orderedCompare(baseKey, overlayKey, reverse) {
		case 0:
			if s.overlay[overlayKey].exist && orderedAfter(overlayKey, startAfter, reverse) {
				out = append(out, overlayKey)
			}
			baseIdx++
			advanceOverlay()
		case -1:
			if orderedAfter(baseKey, startAfter, reverse) {
				out = append(out, baseKey)
			}
			baseIdx++
		default:
			if s.overlay[overlayKey].exist && orderedAfter(overlayKey, startAfter, reverse) {
				out = append(out, overlayKey)
			}
			advanceOverlay()
		}
	}
	return out
}

func growOrderedScanChunk(chunk int) int {
	maxInt := int(^uint(0) >> 1)
	if chunk >= maxInt/2 {
		return maxInt
	}
	return chunk * 2
}

func (s *overlayStateView) mergeOrderedPairWindowLocked(base []KVPair, prefix, startAfter, frontier string, reverse bool, limit int) []KVPair {
	overlayKeys := s.overlayKeysLocked(prefix, startAfter, frontier, reverse)
	capacity := len(base) + len(overlayKeys)
	if limit > 0 && capacity > limit {
		capacity = limit
	}
	out := make([]KVPair, 0, capacity)
	baseIdx := 0
	overlayIdx := 0
	overlayDone := func() bool { return overlayIdx >= len(overlayKeys) }
	nextOverlayKey := func() string { return overlayKeys[overlayIdx] }
	advanceOverlay := func() { overlayIdx++ }
	appendPair := func(key string, value []byte) {
		if limit <= 0 || len(out) < limit {
			out = appendKVPairCopy(out, key, value)
		}
	}
	for (limit <= 0 || len(out) < limit) && (baseIdx < len(base) || !overlayDone()) {
		if baseIdx >= len(base) {
			key := nextOverlayKey()
			value := s.overlay[key]
			if value.exist {
				appendPair(key, value.val)
			}
			advanceOverlay()
			continue
		}
		if overlayDone() {
			pair := base[baseIdx]
			appendPair(pair.Key, pair.Value)
			baseIdx++
			continue
		}
		baseKey := base[baseIdx].Key
		overlayKey := nextOverlayKey()
		switch orderedCompare(baseKey, overlayKey, reverse) {
		case 0:
			value := s.overlay[overlayKey]
			if value.exist {
				appendPair(overlayKey, value.val)
			}
			baseIdx++
			advanceOverlay()
		case -1:
			appendPair(baseKey, base[baseIdx].Value)
			baseIdx++
		default:
			value := s.overlay[overlayKey]
			if value.exist {
				appendPair(overlayKey, value.val)
			}
			advanceOverlay()
		}
	}
	return out
}

func (s *overlayStateView) mergeOrderedKeyWindowLocked(base []string, prefix, startAfter, frontier string, reverse bool, limit int) []string {
	overlayKeys := s.overlayKeysLocked(prefix, startAfter, frontier, reverse)
	capacity := len(base) + len(overlayKeys)
	if limit > 0 && capacity > limit {
		capacity = limit
	}
	out := make([]string, 0, capacity)
	baseIdx := 0
	overlayIdx := 0
	overlayDone := func() bool { return overlayIdx >= len(overlayKeys) }
	nextOverlayKey := func() string { return overlayKeys[overlayIdx] }
	advanceOverlay := func() { overlayIdx++ }
	appendKey := func(key string) {
		if limit <= 0 || len(out) < limit {
			out = append(out, key)
		}
	}
	for (limit <= 0 || len(out) < limit) && (baseIdx < len(base) || !overlayDone()) {
		if baseIdx >= len(base) {
			key := nextOverlayKey()
			if s.overlay[key].exist {
				appendKey(key)
			}
			advanceOverlay()
			continue
		}
		if overlayDone() {
			appendKey(base[baseIdx])
			baseIdx++
			continue
		}
		baseKey := base[baseIdx]
		overlayKey := nextOverlayKey()
		switch orderedCompare(baseKey, overlayKey, reverse) {
		case 0:
			if s.overlay[overlayKey].exist {
				appendKey(overlayKey)
			}
			baseIdx++
			advanceOverlay()
		case -1:
			appendKey(baseKey)
			baseIdx++
		default:
			if s.overlay[overlayKey].exist {
				appendKey(overlayKey)
			}
			advanceOverlay()
		}
	}
	return out
}

                                                                              
                                                                            
                                                                             
                                                                              
                                                        
func (s *overlayStateView) scanOrderedPairsAfterFilledLocked(prefix, startAfter string, limit int, reverse bool) ([]KVPair, error) {
	if limit <= 0 {
		base, err := s.baseOrderedCachedLocked(prefix, startAfter, limit, reverse)
		if err != nil {
			return nil, err
		}
		return s.mergeOrderedPairsWithOverlay(base, prefix, startAfter, reverse), nil
	}

	baseCursor := startAfter
	chunk := limit
	out := make([]KVPair, 0, limit)
	for {
		page, err := s.baseOrderedCachedLocked(prefix, baseCursor, chunk, reverse)
		if err != nil {
			return nil, err
		}
		if len(page) > chunk {
			page = page[:chunk]
		}
		previous := baseCursor
		for _, pair := range page {
			if !orderedAfter(pair.Key, previous, reverse) {
				return nil, errors.New("stateview: non-monotonic ordered base scan")
			}
			previous = pair.Key
		}
		exhausted := len(page) < chunk
		frontier := ""
		if !exhausted {
			frontier = page[len(page)-1].Key
		}
		out = append(out, s.mergeOrderedPairWindowLocked(page, prefix, baseCursor, frontier, reverse, limit-len(out))...)
		if len(out) >= limit || exhausted {
			return out, nil
		}
		frontier = page[len(page)-1].Key
		baseCursor = frontier
		chunk = growOrderedScanChunk(chunk)
	}
}

type pagedOrderedKeyCursor struct {
	fetchPage func(cursor string, chunk int) ([]string, error)
	cursor    string
	chunk     int
	page      []string
	idx       int
	exhausted bool
}

func newPagedOrderedKeyCursor(startAfter string, limit int, canPage bool, fetchPage func(cursor string, chunk int) ([]string, error)) (*pagedOrderedKeyCursor, error) {
	chunk := limit
	if chunk <= 0 {
		chunk = 0
	} else if !canPage {
		chunk = 0
	}
	c := &pagedOrderedKeyCursor{fetchPage: fetchPage, cursor: startAfter, chunk: chunk}
	if err := c.refill(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *pagedOrderedKeyCursor) refill() error {
	if c.exhausted {
		c.page, c.idx = nil, 0
		return nil
	}
	page, err := c.fetchPage(c.cursor, c.chunk)
	if err != nil {
		return err
	}
	if c.chunk > 0 && len(page) > c.chunk {
		page = page[:c.chunk]
	}
	c.page = page
	c.idx = 0
	if len(page) == 0 || c.chunk <= 0 || len(page) < c.chunk {
		c.exhausted = true
	} else {
		c.cursor = page[len(page)-1]
		c.chunk = growOrderedScanChunk(c.chunk)
	}
	return nil
}

func (c *pagedOrderedKeyCursor) Current() (string, bool) {
	if c == nil || c.idx >= len(c.page) {
		return "", false
	}
	return c.page[c.idx], true
}

func (c *pagedOrderedKeyCursor) Next() (bool, error) {
	if c == nil || c.idx >= len(c.page) {
		return false, nil
	}
	c.idx++
	if c.idx < len(c.page) {
		return true, nil
	}
	if c.exhausted {
		return false, nil
	}
	if err := c.refill(); err != nil {
		return false, err
	}
	return c.idx < len(c.page), nil
}

func (c *pagedOrderedKeyCursor) Close() {}

func (s *overlayStateView) visitOrderedKeysAfterLocked(prefix, startAfter string, limit int, reverse bool, visit func(string) bool) error {
	if visit == nil {
		return nil
	}
	var cur orderedKeyCursor
	if s.openKeysCursor != nil {
		opened, ok, err := s.openKeysCursor(prefix, startAfter, reverse)
		if err != nil {
			return err
		}
		if ok {
			cur = opened
		}
	}
	if cur == nil {
		canPage := s.scanKeysAfter != nil || s.scanLimitAfter != nil
		var err error
		cur, err = newPagedOrderedKeyCursor(startAfter, limit, canPage, func(cursor string, chunk int) ([]string, error) {
			return s.baseOrderedKeysLocked(prefix, cursor, chunk, reverse)
		})
		if err != nil {
			return err
		}
	}
	defer cur.Close()

	baseKey, baseValid := cur.Current()
	baseValidated := false
	prevBaseKey := startAfter
	emitted := 0
	stopped := false
	var walkErr error

	ensureBaseValid := func() bool {
		if baseValidated {
			return true
		}
		if !orderedAfter(baseKey, prevBaseKey, reverse) {
			walkErr = errors.New("stateview: non-monotonic ordered base key scan")
			return false
		}
		prevBaseKey = baseKey
		baseValidated = true
		return true
	}
	advanceBase := func() bool {
		_, err := cur.Next()
		if err != nil {
			walkErr = err
			return false
		}
		baseKey, baseValid = cur.Current()
		baseValidated = false
		return true
	}
	emit := func(key string) bool {
		emitted++
		if !visit(key) || (limit > 0 && emitted >= limit) {
			stopped = true
			return false
		}
		return true
	}

	s.visitOverlayWindowLocked(prefix, startAfter, "", reverse, func(ovKey string) bool {
		for baseValid {
			if !ensureBaseValid() {
				return false
			}
			cmp := orderedCompare(baseKey, ovKey, reverse)
			if cmp < 0 {
				if !emit(baseKey) {
					return false
				}
				if !advanceBase() {
					return false
				}
				continue
			}
			if cmp == 0 {
				if !advanceBase() {
					return false
				}
			}
			break
		}
		if s.overlay[ovKey].exist {
			if !emit(ovKey) {
				return false
			}
		}
		return !stopped && walkErr == nil
	})
	for !stopped && walkErr == nil && baseValid {
		if !ensureBaseValid() {
			break
		}
		if !emit(baseKey) {
			break
		}
		if !advanceBase() {
			break
		}
	}
	return walkErr
}

func (s *overlayStateView) scanOrderedKeysAfterFilledLocked(prefix, startAfter string, limit int, reverse bool) ([]string, error) {
	capacity := limit
	if capacity <= 0 {
		capacity = 0
	}
	out := make([]string, 0, capacity)
	if err := s.visitOrderedKeysAfterLocked(prefix, startAfter, limit, reverse, func(key string) bool {
		out = append(out, key)
		return true
	}); err != nil {
		return nil, err
	}
	return out, nil
}

func compareFutureOrderbookKeys(aPrice, aOrder, bPrice, bOrder string, reverse bool) int {
	cmp := 0
	if aPrice < bPrice {
		cmp = -1
	} else if aPrice > bPrice {
		cmp = 1
	} else if aOrder < bOrder {
		cmp = -1
	} else if aOrder > bOrder {
		cmp = 1
	}
	if reverse {
		return -cmp
	}
	return cmp
}

func futureOrderbookEntryAfter(e futureOrderbookEntry, startAfter string, reverse bool) bool {
	if startAfter == "" {
		return true
	}
	_, priceKey, orderID, ok := parseFutureOrderbookKey(startAfter)
	if !ok {
		return true
	}
	return compareFutureOrderbookKeys(e.priceKey, e.orderID, priceKey, orderID, reverse) > 0
}

func canonicalFutureOrderbookCursor(prefix, cursor string) string {
	if cursor == "" {
		return ""
	}
	pfx, priceKey, orderID, ok := parseFutureOrderbookKey(cursor)
	if !ok || pfx != prefix {
		return ""
	}
	canonical := (futureOrderbookEntry{priceKey: priceKey, orderID: orderID}).indexKey(prefix)
	if canonical != cursor {
		return ""
	}
	return canonical
}

func canonicalFutureOrderbookEntryKey(prefix string, entry futureOrderbookEntry) (string, bool) {
	key := entry.indexKey(prefix)
	pfx, priceKey, orderID, ok := parseFutureOrderbookKey(key)
	if !ok || pfx != prefix || priceKey != entry.priceKey || orderID != entry.orderID {
		return "", false
	}
	return key, true
}

func makeOverlayFutureOrderbookEntry(prefix, key string, side int32, v ovVal) (futureOrderbookEntry, bool) {
	pfx, priceKey, orderID, ok := parseFutureOrderbookKey(key)
	if !ok || pfx != prefix || (futureOrderbookEntry{priceKey: priceKey, orderID: orderID}).indexKey(prefix) != key {
		return futureOrderbookEntry{}, false
	}
	return futureOrderbookEntry{
		priceKey: priceKey,
		orderID:  orderID,
		snapshot: compactFutureOrderSnapshot(orderID, side, v.val),
	}, true
}

                                                                               
                                                                            
                                                                         
func (s *overlayStateView) visitOverlayWindowLocked(prefix, startAfter, frontier string, reverse bool, visit func(string) bool) {
	s.ensureOverlayIndexLocked()
	index := s.overlayIndex
	if index == nil || index.tree.Len() == 0 {
		return
	}
	upper, hasUpper := prefixUpperBoundString(prefix)
	walk := func(key string) bool {
		index.rangeVisits++
		if reverse {
			if startAfter != "" && key >= startAfter {
				return true
			}
			if hasUpper && key >= upper {
				return true
			}
			if key < prefix {
				return false
			}
			if frontier != "" && key < frontier {
				return false
			}
			return visit(key)
		}
		if key < prefix || (startAfter != "" && key <= startAfter) {
			return true
		}
		if hasUpper && key >= upper {
			return false
		}
		if frontier != "" && key > frontier {
			return false
		}
		return visit(key)
	}
	if reverse {
		pivot := startAfter
		if hasUpper && (pivot == "" || pivot > upper) {
			pivot = upper
		}
		if pivot != "" {
			index.tree.DescendLessOrEqual(pivot, walk)
		} else {
			index.tree.Descend(walk)
		}
		return
	}
	pivot := prefix
	if startAfter > pivot {
		pivot = startAfter
	}
	index.tree.AscendGreaterOrEqual(pivot, walk)
}

func parseOverlayFutureOrderbookKey(prefix, key string) (string, string, bool) {
	if !strings.HasPrefix(key, prefix) {
		return "", "", false
	}
	rest := key[len(prefix):]
	const priceMarker = "price:"
	const orderMarker = "|order_id:"
	if !strings.HasPrefix(rest, priceMarker) {
		return "", "", false
	}
	rest = rest[len(priceMarker):]
	if len(rest) <= 67+len(orderMarker) || rest[67:67+len(orderMarker)] != orderMarker {
		return "", "", false
	}
	priceKey := rest[:67]
	orderID := rest[67+len(orderMarker):]
	if orderID == "" || strings.Contains(priceKey, "|price:") {
		return "", "", false
	}
	return priceKey, orderID, true
}

func validFutureOrderbookEntryFields(entry futureOrderbookEntry) bool {
	return len(entry.priceKey) == 67 && entry.orderID != "" &&
		!strings.Contains(entry.priceKey, "|price:") &&
		!strings.Contains(entry.priceKey, "|order_id:")
}

type pagedFutureOrderbookCursor struct {
	prefix    string
	scanPage  ScanFutureOrderbookFn
	cursor    string
	chunk     int
	reverse   bool
	page      []futureOrderbookEntry
	idx       int
	exhausted bool
}

func newPagedFutureOrderbookCursor(prefix, startAfter string, limit int, reverse bool, scanPage ScanFutureOrderbookFn) (*pagedFutureOrderbookCursor, bool, error) {
	chunk := limit
	if chunk <= 0 {
		chunk = 0
	}
	c := &pagedFutureOrderbookCursor{prefix: prefix, scanPage: scanPage, cursor: startAfter, chunk: chunk, reverse: reverse}
	ok, err := c.refill()
	if err != nil || !ok {
		return nil, ok, err
	}
	return c, true, nil
}

func (c *pagedFutureOrderbookCursor) refill() (bool, error) {
	if c.exhausted {
		c.page, c.idx = nil, 0
		return true, nil
	}
	page, ok, err := c.scanPage(c.prefix, c.cursor, c.chunk, c.reverse)
	if err != nil || !ok {
		return ok, err
	}
	if c.chunk > 0 && len(page) > c.chunk {
		page = page[:c.chunk]
	}
	c.page = page
	c.idx = 0
	if len(page) == 0 || c.chunk <= 0 || len(page) < c.chunk {
		c.exhausted = true
	} else {
		next, valid := canonicalFutureOrderbookEntryKey(c.prefix, page[len(page)-1])
		if !valid {
			c.exhausted = true
		} else {
			c.cursor = next
			c.chunk = growOrderedScanChunk(c.chunk)
		}
	}
	return true, nil
}

func (c *pagedFutureOrderbookCursor) Current() (futureOrderbookEntry, bool) {
	if c == nil || c.idx >= len(c.page) {
		return futureOrderbookEntry{}, false
	}
	return c.page[c.idx], true
}

func (c *pagedFutureOrderbookCursor) Next() (bool, error) {
	if c == nil || c.idx >= len(c.page) {
		return false, nil
	}
	c.idx++
	if c.idx < len(c.page) {
		return true, nil
	}
	if c.exhausted {
		return false, nil
	}
	ok, err := c.refill()
	if err != nil || !ok {
		return false, err
	}
	return c.idx < len(c.page), nil
}

func (c *pagedFutureOrderbookCursor) Close() {}

func (s *overlayStateView) openFutureBookBaseCursorLocked(prefix, canonicalStart string, limit int, reverse bool) (futureOrderbookCursor, bool, error) {
	if s.openFutureBookCursor != nil {
		cur, ok, err := s.openFutureBookCursor(prefix, canonicalStart, reverse)
		if err != nil || ok {
			return cur, ok, err
		}
	}
	if s.scanFutureBookVisit != nil {
		scanPage := func(prefix, startAfter string, limit int, reverse bool) ([]futureOrderbookEntry, bool, error) {
			capacity := limit
			if capacity <= 0 || capacity > 4096 {
				capacity = 4096
			}
			page := make([]futureOrderbookEntry, 0, capacity)
			ok, err := s.scanFutureBookVisit(prefix, startAfter, limit, reverse, func(entry futureOrderbookEntry) bool {
				page = append(page, entry)
				return limit <= 0 || len(page) < limit
			})
			return page, ok, err
		}
		return newPagedFutureOrderbookCursor(prefix, canonicalStart, limit, reverse, scanPage)
	}
	if s.scanFutureBook != nil {
		return newPagedFutureOrderbookCursor(prefix, canonicalStart, limit, reverse, s.scanFutureBook)
	}
	return nil, false, nil
}

func (s *overlayStateView) visitFutureOrderbookSnapshotsLocked(prefix, startAfter string, limit int, reverse bool, visit FutureOrderbookVisitFn) (bool, error) {
	if !isFutureOrderbookPriceIndexPrefix(prefix) || visit == nil {
		return false, nil
	}
	_, side, _ := parseFutureOrderbookPrefix(prefix)
	canonicalStart := canonicalFutureOrderbookCursor(prefix, startAfter)
	var startPriceKey, startOrderID string
	hasStart := false
	if canonicalStart != "" {
		_, startPriceKey, startOrderID, hasStart = parseFutureOrderbookKey(canonicalStart)
	}

	cur, ok, err := s.openFutureBookBaseCursorLocked(prefix, canonicalStart, limit, reverse)
	if err != nil || !ok {
		return ok, err
	}
	defer cur.Close()

	baseEntry, baseValid := cur.Current()
	baseValidated := false
	hasPrevBase := false
	var prevBasePrice, prevBaseOrder string
	emitted := 0
	stopped := false
	var walkErr error

	ensureBaseValid := func() bool {
		if baseValidated {
			return true
		}
		if !validFutureOrderbookEntryFields(baseEntry) {
			walkErr = errors.New("stateview: non-monotonic future orderbook base scan")
			return false
		}
		if hasPrevBase {
			if compareFutureOrderbookKeys(baseEntry.priceKey, baseEntry.orderID, prevBasePrice, prevBaseOrder, reverse) <= 0 {
				walkErr = errors.New("stateview: non-monotonic future orderbook base scan")
				return false
			}
		} else if hasStart {
			if compareFutureOrderbookKeys(baseEntry.priceKey, baseEntry.orderID, startPriceKey, startOrderID, reverse) <= 0 {
				walkErr = errors.New("stateview: non-monotonic future orderbook base scan")
				return false
			}
		}
		prevBasePrice, prevBaseOrder, hasPrevBase = baseEntry.priceKey, baseEntry.orderID, true
		baseValidated = true
		return true
	}
	advanceBase := func() bool {
		_, err := cur.Next()
		if err != nil {
			walkErr = err
			return false
		}
		baseEntry, baseValid = cur.Current()
		baseValidated = false
		return true
	}
	emit := func(entry futureOrderbookEntry) bool {
		emitted++
		if !visit(entry) || (limit > 0 && emitted >= limit) {
			stopped = true
			return false
		}
		return true
	}

	s.visitOverlayWindowLocked(prefix, canonicalStart, "", reverse, func(ovKey string) bool {
		ovPrice, ovOrder, valid := parseOverlayFutureOrderbookKey(prefix, ovKey)
		if !valid {
			return true
		}
		for baseValid {
			if !ensureBaseValid() {
				return false
			}
			cmp := compareFutureOrderbookKeys(baseEntry.priceKey, baseEntry.orderID, ovPrice, ovOrder, reverse)
			if cmp < 0 {
				if !emit(baseEntry) {
					return false
				}
				if !advanceBase() {
					return false
				}
				continue
			}
			if cmp == 0 {
				if !advanceBase() {
					return false
				}
			}
			break
		}
		v := s.overlay[ovKey]
		if v.exist {
			ovEntry := futureOrderbookEntry{
				priceKey: ovPrice,
				orderID:  ovOrder,
				snapshot: compactFutureOrderSnapshot(ovOrder, side, v.val),
			}
			if !emit(ovEntry) {
				return false
			}
		}
		return !stopped && walkErr == nil
	})
	for !stopped && walkErr == nil && baseValid {
		if !ensureBaseValid() {
			break
		}
		if !emit(baseEntry) {
			break
		}
		if !advanceBase() {
			break
		}
	}
	return true, walkErr
}

func (s *overlayStateView) VisitFutureOrderbookSnapshots(prefix, startAfter string, limit int, reverse bool, visit FutureOrderbookVisitFn) (bool, error) {
	if (s.openFutureBookCursor == nil && s.scanFutureBookVisit == nil && s.scanFutureBook == nil) || !isFutureOrderbookPriceIndexPrefix(prefix) {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.visitFutureOrderbookSnapshotsLocked(prefix, startAfter, limit, reverse, visit)
}

func (s *overlayStateView) ScanFutureOrderbookSnapshots(prefix, startAfter string, limit int, reverse bool) ([]futureOrderbookEntry, bool, error) {
	if (s.openFutureBookCursor == nil && s.scanFutureBook == nil && s.scanFutureBookVisit == nil) || !isFutureOrderbookPriceIndexPrefix(prefix) {
		return nil, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	capacity := limit
	if capacity <= 0 {
		capacity = 0
	}
	out := make([]futureOrderbookEntry, 0, capacity)
	ok, err := s.visitFutureOrderbookSnapshotsLocked(prefix, startAfter, limit, reverse, func(entry futureOrderbookEntry) bool {
		out = append(out, entry)
		return true
	})
	if err != nil || !ok {
		return nil, ok, err
	}
	return out, true, nil
}

func (s *overlayStateView) VisitOrderedKeysAfter(prefix, startAfter string, limit int, reverse bool, visit func(string) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.visitOrderedKeysAfterLocked(prefix, startAfter, limit, reverse, visit)
}

func (s *overlayStateView) ScanWithLimitOrdered(prefix string, limit int, reverse bool) ([]KVPair, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	baseLimit := s.effectiveBaseLimitLocked(prefix, "", limit, reverse)
	base, err := s.baseOrderedCachedLocked(prefix, "", baseLimit, reverse)
	if err != nil {
		return nil, err
	}

	return s.mergeOrderedPairsWithOverlay(base, prefix, "", reverse), nil
}

func (s *overlayStateView) ScanKeysWithLimitOrdered(prefix string, limit int, reverse bool) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	baseLimit := s.effectiveBaseLimitLocked(prefix, "", limit, reverse)
	base, err := s.baseOrderedKeysLocked(prefix, "", baseLimit, reverse)
	if err != nil {
		return nil, err
	}
	return s.mergeOrderedKeysWithOverlay(base, prefix, "", reverse), nil
}

func (s *overlayStateView) ScanWithLimitOrderedAfter(prefix, startAfter string, limit int, reverse bool) ([]KVPair, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scanOrderedPairsAfterFilledLocked(prefix, startAfter, limit, reverse)
}

func (s *overlayStateView) ScanKeysWithLimitOrderedAfter(prefix, startAfter string, limit int, reverse bool) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scanOrderedKeysAfterFilledLocked(prefix, startAfter, limit, reverse)
}

                                                                                                
func (s *overlayStateView) ScanWithLimit(prefix string, limit int) (map[string][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	baseLimit := s.effectiveBaseLimitLocked(prefix, "", limit, false)
	base, err := s.baseOrderedCachedLocked(prefix, "", baseLimit, false)
	if err != nil {
		return nil, err
	}
	result := orderedPairsToMap(base)
	s.mergeOverlay(result, prefix)
	return result, nil
}

                                                                                                       
func (s *overlayStateView) ScanWithLimitReverse(prefix string, limit int) (map[string][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	baseLimit := s.effectiveBaseLimitLocked(prefix, "", limit, true)
	base, err := s.baseOrderedCachedLocked(prefix, "", baseLimit, true)
	if err != nil {
		return nil, err
	}
	result := orderedPairsToMap(base)
	s.mergeOverlay(result, prefix)
	return result, nil
}

func (s *overlayStateView) Del(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.recordPhaseBaselineLocked(key)
	s.invalidateFutureMarketLocked(key)
	if key == govParamsStateKey {
		s.govParamsCache.valid = false
	}
	prev, has := s.overlay[key]
	s.changelog = append(s.changelog, change{key: key, prev: prev, hasPrev: has})
	if !has {
		s.insertOverlayKeyLocked(key)
	}
	s.overlay[key] = ovVal{val: nil, exist: false}
	s.revision++
}

func (s *overlayStateView) Snapshot() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.changelog)
}

                                                                             
                                                                              
                                               
func (s *overlayStateView) Revision() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.revision
}

func (s *overlayStateView) Revert(snap int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if snap < 0 || snap > len(s.changelog) {
		return ErrInvalidSnapshot
	}

	                               
	for i := len(s.changelog) - 1; i >= snap; i-- {
		c := s.changelog[i]
		s.invalidateFutureMarketLocked(c.key)
		if c.key == govParamsStateKey {
			s.govParamsCache.valid = false
		}
		if c.hasPrev {
			if _, ok := s.overlay[c.key]; !ok {
				s.insertOverlayKeyLocked(c.key)
			}
			s.overlay[c.key] = c.prev
		} else {
			delete(s.overlay, c.key)
			s.removeOverlayKeyLocked(c.key)
		}
	}
	s.changelog = s.changelog[:snap]
	for i := len(s.activitySeqLog) - 1; i >= 0; i-- {
		ch := s.activitySeqLog[i]
		if ch.snap < snap {
			break
		}
		if ch.had {
			s.activitySeq[ch.prefix] = ch.prev
		} else {
			delete(s.activitySeq, ch.prefix)
		}
		s.activitySeqLog = s.activitySeqLog[:i]
	}
	s.revision++
	return nil
}

func (s *overlayStateView) releaseHistoryLocked() {
	for i := range s.changelog {
		s.changelog[i] = change{}
	}
	s.changelog = s.changelog[:0]
	for i := range s.activitySeqLog {
		s.activitySeqLog[i] = activitySeqChange{}
	}
	s.activitySeqLog = s.activitySeqLog[:0]
	s.revision++
}

func (s *overlayStateView) ReleaseHistory() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releaseHistoryLocked()
}

                                                                                 
                                                                     
func (s *overlayStateView) BeginPhaseTracking() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releaseHistoryLocked()
	s.phaseTracking = true
	s.phaseBaseline = make(map[string]phaseBaselineVal, 64)
}

func (s *overlayStateView) OverlayLen() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.overlay)
}

func (s *overlayStateView) ForEachOverlayKey(fn func(string) bool) {
	if fn == nil {
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for k := range s.overlay {
		if !fn(k) {
			return
		}
	}
}

                                                                                
                                                                               
                                                                             
func (s *overlayStateView) PreBlockValuesForPrefix(prefix string) (map[string][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := s.overlayKeysLocked(prefix, "", "", false)
	out := make(map[string][]byte, len(keys))
	for _, k := range keys {
		if old, ok := s.baseGetCache[k]; ok {
			if old.exist {
				out[k] = cloneBytes(old.val)
			} else {
				out[k] = nil
			}
			continue
		}
		if s.read == nil {
			out[k] = nil
			continue
		}
		v, err := s.read(k)
		if err != nil {
			if isStateViewNotFound(err) {
				s.rememberBaseValueLocked(k, nil, false)
				out[k] = nil
				continue
			}
			return nil, err
		}
		s.rememberBaseValueLocked(k, v, v != nil)
		if v != nil {
			out[k] = cloneBytes(v)
		} else {
			out[k] = nil
		}
	}
	return out, nil
}

func (s *overlayStateView) ChangedKeysSince(snap int) map[string]struct{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if snap < 0 {
		snap = 0
	}
	if snap > len(s.changelog) {
		snap = len(s.changelog)
	}
	changed := make(map[string]struct{}, len(s.changelog)-snap)
	for _, c := range s.changelog[snap:] {
		changed[c.key] = struct{}{}
	}
	return changed
}

func (s *overlayStateView) HasPendingWrite(key string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.overlay[key]
	return ok
}

func (s *overlayStateView) PrefetchMissingOldValues() error {
	s.mu.RLock()
	missing := make([]string, 0, len(s.overlay))
	for k := range s.overlay {
		if _, ok := s.baseGetCache[k]; ok || !keypkg.IsStatefulKey(k) {
			continue
		}
		missing = append(missing, k)
	}
	sort.Strings(missing)
	s.mu.RUnlock()
	return s.prefetchBaseKeys(missing)
}

func (s *overlayStateView) PrefetchPhaseMissingOldValues() error {
	s.mu.RLock()
	if !s.phaseTracking || len(s.phaseBaseline) == 0 {
		s.mu.RUnlock()
		return nil
	}
	missing := make([]string, 0, len(s.phaseBaseline))
	for k := range s.phaseBaseline {
		if _, inOverlay := s.overlay[k]; !inOverlay {
			continue
		}
		if _, ok := s.baseGetCache[k]; ok || !keypkg.IsStatefulKey(k) {
			continue
		}
		missing = append(missing, k)
	}
	sort.Strings(missing)
	s.mu.RUnlock()
	return s.prefetchBaseKeys(missing)
}

func (s *overlayStateView) prefetchBaseKeys(missing []string) error {
	if len(missing) == 0 {
		return nil
	}
	s.mu.RLock()
	batchRead := s.baseBatchRead
	read := s.read
	s.mu.RUnlock()
	if batchRead != nil {
		values, err := batchRead(missing)
		if err != nil {
			return err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, k := range missing {
			if _, ok := s.baseGetCache[k]; ok {
				continue
			}
			v, exists := values[k]
			s.rememberBaseValueLocked(k, v, exists)
		}
		return nil
	}
	if read == nil {
		return nil
	}
	values := make(map[string]ovVal, len(missing))
	for _, k := range missing {
		v, err := read(k)
		if err != nil {
			if isStateViewNotFound(err) {
				values[k] = ovVal{exist: false}
				continue
			}
			return err
		}
		values[k] = ovVal{val: cloneBytes(v), exist: v != nil}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range missing {
		if _, ok := s.baseGetCache[k]; ok {
			continue
		}
		v := values[k]
		s.rememberBaseValueLocked(k, v.val, v.exist)
	}
	return nil
}

func (s *overlayStateView) orderedOverlayKeysLocked() []string {
	orderedKeys := make([]string, 0, len(s.overlay))
	if s.overlayIndex != nil && s.overlayIndex.tree.Len() == len(s.overlay) {
		s.overlayIndex.tree.Ascend(func(k string) bool {
			orderedKeys = append(orderedKeys, k)
			return true
		})
		return orderedKeys
	}
	for k := range s.overlay {
		orderedKeys = append(orderedKeys, k)
	}
	sort.Strings(orderedKeys)
	return orderedKeys
}

func stateViewDiffWorkers(n int) int {
	if n < stateViewParallelDiffMinKeys {
		return 1
	}
	workers := runtime.GOMAXPROCS(0)
	if workers > stateViewParallelDiffMaxWork {
		workers = stateViewParallelDiffMaxWork
	}
	if workers < 2 || n < workers*2 {
		return 1
	}
	return workers
}

                                                                                
                                                                              
func (s *overlayStateView) NonQueryAuditDiff() []WriteOp {
	s.mu.RLock()
	defer s.mu.RUnlock()
	orderedKeys := s.orderedOverlayKeysLocked()
	n := len(orderedKeys)
	workers := stateViewDiffWorkers(n)
	if workers <= 1 {
		diff := make([]WriteOp, 0, n)
		for _, k := range orderedKeys {
			if keypkg.StorageClassForKey(k) == keypkg.StorageQuery {
				continue
			}
			v := s.overlay[k]
			op := WriteOp{Key: k, Value: v.val, Del: !v.exist}
			if old, ok := s.baseGetCache[k]; ok {
				op.OldValue = old.val
				op.OldExists = old.exist
				op.HasOldValue = true
				op.OldValueAuthoritative = true
			}
			diff = append(diff, op)
		}
		return diff
	}
	                                                                               
	chunk := (n + workers - 1) / workers
	parts := make([][]WriteOp, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		start := i * chunk
		if start >= n {
			parts = parts[:i]
			break
		}
		end := start + chunk
		if end > n {
			end = n
		}
		wg.Add(1)
		go func(idx, start, end int) {
			defer wg.Done()
			part := make([]WriteOp, 0, end-start)
			for _, k := range orderedKeys[start:end] {
				if keypkg.StorageClassForKey(k) == keypkg.StorageQuery {
					continue
				}
				v := s.overlay[k]
				op := WriteOp{Key: k, Value: v.val, Del: !v.exist}
				if old, ok := s.baseGetCache[k]; ok {
					op.OldValue = old.val
					op.OldExists = old.exist
					op.HasOldValue = true
					op.OldValueAuthoritative = true
				}
				part = append(part, op)
			}
			parts[idx] = part
		}(i, start, end)
	}
	wg.Wait()
	total := 0
	for _, p := range parts {
		total += len(p)
	}
	diff := make([]WriteOp, 0, total)
	for _, p := range parts {
		diff = append(diff, p...)
	}
	return diff
}

                                                                         
                                                              
func (s *overlayStateView) PhaseDiff() []WriteOp {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.phaseTracking || len(s.phaseBaseline) == 0 {
		return nil
	}
	orderedKeys := make([]string, 0, len(s.phaseBaseline))
	for k := range s.phaseBaseline {
		if _, inOverlay := s.overlay[k]; !inOverlay {
			continue
		}
		orderedKeys = append(orderedKeys, k)
	}
	if len(orderedKeys) == 0 {
		return nil
	}
	sort.Strings(orderedKeys)
	diff := make([]WriteOp, 0, len(orderedKeys))
	for _, k := range orderedKeys {
		v := s.overlay[k]
		op := WriteOp{Key: k, Value: v.val, Del: !v.exist}
		base := s.phaseBaseline[k]
		if base.known {
			op.OldValue = cloneBytes(base.val)
			op.OldExists = base.exist
			op.HasOldValue = true
			op.OldValueAuthoritative = true
		} else if old, ok := s.baseGetCache[k]; ok {
			op.OldValue = cloneBytes(old.val)
			op.OldExists = old.exist
			op.HasOldValue = true
			op.OldValueAuthoritative = true
		}
		diff = append(diff, op)
	}
	return diff
}

                                                                                   
                                                                                
func (s *overlayStateView) Phase1ReadFn() ReadThroughFn {
	return func(key string) ([]byte, error) {
		s.mu.RLock()
		if s.phaseTracking {
			if b, ok := s.phaseBaseline[key]; ok {
				if b.known {
					val, exist := b.val, b.exist
					s.mu.RUnlock()
					if !exist {
						return nil, statedb.ErrNotFound
					}
					return cloneBytes(val), nil
				}
				if base, ok := s.baseGetCache[key]; ok {
					val, exist := base.val, base.exist
					s.mu.RUnlock()
					if !exist {
						return nil, statedb.ErrNotFound
					}
					return cloneBytes(val), nil
				}
				read := s.read
				s.mu.RUnlock()
				if read == nil {
					return nil, statedb.ErrNotFound
				}
				return read(key)
			}
		}
		s.mu.RUnlock()
		val, exist, err := s.Get(key)
		if err != nil {
			return nil, err
		}
		if !exist {
			return nil, statedb.ErrNotFound
		}
		return val, nil
	}
}

func (s *overlayStateView) Diff() []WriteOp {
	s.mu.RLock()
	defer s.mu.RUnlock()

	                                                            
	orderedKeys := s.orderedOverlayKeysLocked()
	n := len(orderedKeys)
	workers := stateViewDiffWorkers(n)
	if workers <= 1 {
		diff := make([]WriteOp, 0, n)
		for _, k := range orderedKeys {
			v := s.overlay[k]
			                                                        
			op := WriteOp{
				Key:   k,
				Value: v.val,
				Del:   !v.exist,
			}
			if old, ok := s.baseGetCache[k]; ok {
				op.OldValue = cloneBytes(old.val)
				op.OldExists = old.exist
				op.HasOldValue = true
				op.OldValueAuthoritative = true
			}
			diff = append(diff, op)
		}
		return diff
	}

	                                                                               
	chunk := (n + workers - 1) / workers
	diff := make([]WriteOp, n)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		start := i * chunk
		if start >= n {
			break
		}
		end := start + chunk
		if end > n {
			end = n
		}
		wg.Add(1)
		go func(start, end int) {
			defer wg.Done()
			for j := start; j < end; j++ {
				k := orderedKeys[j]
				v := s.overlay[k]
				op := WriteOp{Key: k, Value: v.val, Del: !v.exist}
				if old, ok := s.baseGetCache[k]; ok {
					op.OldValue = cloneBytes(old.val)
					op.OldExists = old.exist
					op.HasOldValue = true
					op.OldValueAuthoritative = true
				}
				diff[j] = op
			}
		}(start, end)
	}
	wg.Wait()
	return diff
}
