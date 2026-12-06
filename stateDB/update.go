package statedb

import (
	"bytes"
	"dex/blocktrace"
	"dex/keys"
	"dex/logs"
	"encoding/binary"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"time"
)

const (
	stateDBApplyProbeWarnThreshold      = 300 * time.Millisecond
	stateDBApplyCheckpointInfoThreshold = 80 * time.Millisecond
	stateDBApplyLockWaitWarnThreshold   = 20 * time.Millisecond
	stateDBApplyCanonicalMinUpdates     = 4096
	stateDBApplyPrepMinUpdates          = 256
	stateDBApplyCanonicalMaxWork        = 8
)

type ApplyOptions struct {
	ForceCheckpoint bool
	                                                                           
	                                                                       
	                                                                      
	BlockID string
}

                                                                      
                                                                         
                                                              
func (s *DB) ApplyAccountUpdate(height uint64, kvs ...KVUpdate) error {
	return s.ApplyAccountUpdateWithOptions(height, ApplyOptions{}, kvs...)
}

                                                                                
                                                                             
func (s *DB) ApplyAccountUpdateWithOptions(height uint64, opts ApplyOptions, kvs ...KVUpdate) (err error) {
	startAt := time.Now()
	inputUpdateCount := len(kvs)
	checkpointBoundary := height > 0 && (opts.ForceCheckpoint || checkpointOf(height, s.checkpointEvery()))
	var (
		durLockWait      time.Duration
		durCanonical     time.Duration
		durApplyPrep     time.Duration
		durWriteBatch    time.Duration
		durCheckpoint    time.Duration
		statefulCount    int
		noopSkipped      int
		canonicalWorkers int
		applyPrepWorkers int
		oldMissFallbacks int
		oldMissSample    string
	)
	defer func() {
		total := time.Since(startAt)
		blocktrace.Record(height, "", "StateDB.ApplyAccountUpdate", total,
			blocktrace.F("updates", inputUpdateCount), blocktrace.F("stateful", statefulCount),
			blocktrace.F("noopSkipped", noopSkipped),
			blocktrace.F("canonical", durCanonical), blocktrace.F("canonicalWorkers", canonicalWorkers),
			blocktrace.F("applyPrep", durApplyPrep), blocktrace.F("applyPrepWorkers", applyPrepWorkers),
			blocktrace.F("lockWait", durLockWait),
			blocktrace.F("writeBatch", durWriteBatch), blocktrace.F("checkpoint", durCheckpoint),
			blocktrace.F("boundary", checkpointBoundary), blocktrace.F("oldMissFallbacks", oldMissFallbacks),
			blocktrace.F("err", err),
		)
		if err == nil &&
			total < stateDBApplyCheckpointInfoThreshold &&
			durLockWait < stateDBApplyLockWaitWarnThreshold {
			return
		}
		if err != nil ||
			total >= stateDBApplyProbeWarnThreshold ||
			durLockWait >= stateDBApplyLockWaitWarnThreshold ||
			(checkpointBoundary && total >= stateDBApplyCheckpointInfoThreshold) {
			logs.Warn(
				"[StateDB][Apply] height=%d updates=%d stateful=%d total=%s canonical=%s applyPrep=%s lockWait=%s writeBatch=%s checkpoint=%s boundary=%t err=%v",
				height, inputUpdateCount, statefulCount, total, durCanonical, durApplyPrep, durLockWait, durWriteBatch, durCheckpoint, checkpointBoundary, err,
			)
		}
	}()

	canonicalAt := time.Now()
	kvs, statefulCount, noopSkipped, canonicalWorkers, err = canonicalStateUpdates(kvs)
	durCanonical = time.Since(canonicalAt)
	if err != nil {
		return err
	}
	applyPrepAt := time.Now()
	prepared, mergedDeltas, applyPrepWorkers := prepareStateApplyItems(kvs, s.conf.ShardHexWidth)
	durApplyPrep = time.Since(applyPrepAt)

	lockWaitAt := time.Now()
	s.mu.Lock()
	durLockWait = time.Since(lockWaitAt)
	locked := true
	defer func() {
		if locked {
			s.mu.Unlock()
		}
	}()
	if s.store == nil {
		err = ErrStateDBClosed
		return err
	}

	writeBatchAt := time.Now()
	shardCount := shardCountForWidth(s.conf.ShardHexWidth)
	var fallbackDeltas []*shardDelta
	var fallbackScratch *ltHashScratch
	err = s.store.Update(func(tx kvWriter) error {
		for i := range prepared {
			item := &prepared[i]
			kv := &item.kv
			if item.needsOldLookup {
				oldVal, getErr := tx.Get(item.stateKey)
				if getErr != nil && !s.store.IsNotFound(getErr) {
					return getErr
				}
				if getErr == nil {
					if kv.HasOldValue {
						oldMissFallbacks++
						if oldMissSample == "" {
							oldMissSample = kv.Key
						}
					}
					if fallbackDeltas == nil {
						fallbackDeltas = make([]*shardDelta, shardCount)
						sc := newLtHashScratch()
						fallbackScratch = &sc
					}
					d := getShardDelta(fallbackDeltas, int(item.shardIdx))
					subLtHashFromLE(&d.ltHash, fallbackScratch.hashLeafRaw(kv.Key, oldVal))
					d.keyCount--
					d.totalKeyBytes -= int64(len(kv.Key))
					d.totalValueBytes -= int64(len(oldVal))
				}
			}

			if kv.Deleted {
				if err := tx.Delete(item.stateKey); err != nil && !s.store.IsNotFound(err) {
					return err
				}
				continue
			}
			if err := tx.Set(item.stateKey, kv.Value); err != nil {
				return err
			}
		}

		if height > 0 {
			hb := make([]byte, 8)
			binary.BigEndian.PutUint64(hb, height)

			if err := tx.Set(kMetaLastAppliedHeight(), hb); err != nil {
				return err
			}
			if opts.BlockID != "" {
				existing, getErr := tx.Get(kMetaAppliedBlock(height))
				switch {
				case getErr == nil && string(existing) != opts.BlockID:
					return fmt.Errorf("state height %d already applied with different block %q", height, string(existing))
				case getErr != nil && !s.store.IsNotFound(getErr):
					return getErr
				}
				if err := tx.Set(kMetaAppliedBlock(height), []byte(opts.BlockID)); err != nil {
					return err
				}
			}
		}
		return nil
	})
	durWriteBatch = time.Since(writeBatchAt)
	if err != nil {
		return err
	}

	                                                                             
	                                                                            
	                                                   
	s.applyShardDeltasLocked(mergedDeltas)
	s.applyShardDeltasLocked(fallbackDeltas)

	                                                                           
	                                                                           
	                                                                         
	if opts.BlockID != "" {
		if err := s.store.Sync(); err != nil {
			return fmt.Errorf("sync finalized StateDB height %d: %w", height, err)
		}
	}
	if oldMissFallbacks > 0 {
		logs.Warn("[StateDB][Apply] height=%d old-value-missing fallback used for %d keys (sample=%s)", height, oldMissFallbacks, oldMissSample)
	}

	if checkpointBoundary {
		checkpointAt := time.Now()
		err = s.createCheckpointLocked(height, false)
		durCheckpoint = time.Since(checkpointAt)
		if err != nil {
			return err
		}
	}
	s.mu.Unlock()
	locked = false
	return nil
}

func (s *DB) applyShardDeltasLocked(deltas []*shardDelta) {
	for idx, d := range deltas {
		if d == nil {
			continue
		}
		fp := s.liveFingerprints[s.shards[idx]]
		if fp == nil {
			continue
		}
		fp.KeyCount += d.keyCount
		fp.TotalKeyBytes += d.totalKeyBytes
		fp.TotalValueBytes += d.totalValueBytes
		fp.LtHash.Add(&d.ltHash)
	}
}

func isNoopStateKVUpdate(kv KVUpdate) bool {
	if !kv.HasOldValue || !kv.OldValueAuthoritative {
		return false
	}
	if kv.Deleted {
		return !kv.OldExists
	}
	return kv.OldExists && bytes.Equal(kv.Value, kv.OldValue)
}

func pruneNoopStateUpdatesInPlace(kvs []KVUpdate) ([]KVUpdate, int) {
	w := 0
	skipped := 0
	for i := range kvs {
		if isNoopStateKVUpdate(kvs[i]) {
			skipped++
			continue
		}
		if w != i {
			kvs[w] = kvs[i]
		}
		w++
	}
	return kvs[:w], skipped
}

func canonicalStateUpdates(kvs []KVUpdate) ([]KVUpdate, int, int, int, error) {
	if len(kvs) == 0 {
		return nil, 0, 0, 1, nil
	}
	prepared, workers, err := prepareCanonicalStateUpdates(kvs)
	if err != nil {
		return nil, 0, 0, workers, err
	}
	if len(prepared) <= 1 {
		pruned, skipped := pruneNoopStateUpdatesInPlace(prepared)
		return pruned, len(pruned), skipped, workers, nil
	}
	strictlyOrdered := prepared[0].Key != ""
	if strictlyOrdered {
		for i := 1; i < len(prepared); i++ {
			if prepared[i].Key == "" || prepared[i-1].Key >= prepared[i].Key {
				strictlyOrdered = false
				break
			}
		}
		if strictlyOrdered {
			pruned, skipped := pruneNoopStateUpdatesInPlace(prepared)
			return pruned, len(pruned), skipped, workers, nil
		}
	}
	byKey := make(map[string]KVUpdate, len(prepared))
	for _, kv := range prepared {
		if prev, ok := byKey[kv.Key]; ok {
			if !prev.HasOldValue {
				kv.HasOldValue = false
				kv.OldExists = false
				kv.OldValue = nil
				kv.OldValueAuthoritative = false
			} else {
				kv.HasOldValue = true
				kv.OldExists = prev.OldExists
				kv.OldValue = cloneUpdateBytes(prev.OldValue)
				kv.OldValueAuthoritative = prev.OldValueAuthoritative
			}
		}
		byKey[kv.Key] = kv
	}
	keysSorted := make([]string, 0, len(byKey))
	for key := range byKey {
		keysSorted = append(keysSorted, key)
	}
	sort.Strings(keysSorted)
	out := make([]KVUpdate, 0, len(keysSorted))
	skipped := 0
	for _, key := range keysSorted {
		kv := byKey[key]
		if isNoopStateKVUpdate(kv) {
			skipped++
			continue
		}
		out = append(out, kv)
	}
	return out, len(out), skipped, workers, nil
}

func prepareCanonicalStateUpdates(kvs []KVUpdate) ([]KVUpdate, int, error) {
	workers := stateDBApplyWorkerCount(len(kvs), stateDBApplyCanonicalMinUpdates)
	if workers <= 1 {
		out := make([]KVUpdate, 0, len(kvs))
		for _, kv := range kvs {
			prepared, keep, err := prepareCanonicalStateUpdate(kv)
			if err != nil {
				return nil, 1, err
			}
			if keep {
				out = append(out, prepared)
			}
		}
		return out, 1, nil
	}
	chunk := (len(kvs) + workers - 1) / workers
	type partResult struct {
		kvs []KVUpdate
		err error
	}
	parts := make([]partResult, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		start := i * chunk
		if start >= len(kvs) {
			parts = parts[:i]
			break
		}
		end := start + chunk
		if end > len(kvs) {
			end = len(kvs)
		}
		wg.Add(1)
		go func(idx, start, end int) {
			defer wg.Done()
			out := make([]KVUpdate, 0, end-start)
			for _, kv := range kvs[start:end] {
				prepared, keep, err := prepareCanonicalStateUpdate(kv)
				if err != nil {
					parts[idx] = partResult{err: err}
					return
				}
				if keep {
					out = append(out, prepared)
				}
			}
			parts[idx] = partResult{kvs: out}
		}(i, start, end)
	}
	wg.Wait()
	total := 0
	for _, part := range parts {
		if part.err != nil {
			return nil, len(parts), part.err
		}
		total += len(part.kvs)
	}
	out := make([]KVUpdate, 0, total)
	for _, part := range parts {
		out = append(out, part.kvs...)
	}
	return out, len(parts), nil
}

func prepareCanonicalStateUpdate(kv KVUpdate) (KVUpdate, bool, error) {
	switch keys.CategorizeKey(kv.Key) {
	case keys.CategoryState:
	case keys.CategoryKV:
		return KVUpdate{}, false, nil
	default:
		return KVUpdate{}, false, fmt.Errorf("unregistered StateDB update key prefix: %q", kv.Key)
	}
	kv.OldValue = cloneUpdateBytes(kv.OldValue)
	kv.Value = cloneUpdateBytes(kv.Value)
	return kv, true, nil
}

func stateDBApplyWorkerCount(items, minItems int) int {
	if items < minItems {
		return 1
	}
	workers := runtime.GOMAXPROCS(0)
	if workers > stateDBApplyCanonicalMaxWork {
		workers = stateDBApplyCanonicalMaxWork
	}
	if workers < 2 || items < workers*2 {
		return 1
	}
	return workers
}

type shardDelta struct {
	keyCount        int64
	totalKeyBytes   int64
	totalValueBytes int64
	ltHash          LtHash
}

func getShardDelta(deltas []*shardDelta, idx int) *shardDelta {
	d := deltas[idx]
	if d == nil {
		d = &shardDelta{}
		deltas[idx] = d
	}
	return d
}

type preparedStateApplyItem struct {
	kv             KVUpdate
	stateKey       []byte
	shardIdx       uint16
	needsOldLookup bool
}

func prepareStateApplyItems(kvs []KVUpdate, shardHexWidth int) ([]preparedStateApplyItem, []*shardDelta, int) {
	n := len(kvs)
	shardCount := shardCountForWidth(shardHexWidth)
	if n == 0 {
		return nil, nil, 1
	}
	out := make([]preparedStateApplyItem, n)
	workers := stateDBApplyWorkerCount(n, stateDBApplyPrepMinUpdates)
	if workers <= 1 {
		deltas := make([]*shardDelta, shardCount)
		sc := newLtHashScratch()
		prepareStateApplyRange(kvs, out, deltas, &sc, shardHexWidth)
		return out, deltas, 1
	}

	chunk := (n + workers - 1) / workers
	workerDeltas := make([][]*shardDelta, workers)
	var wg sync.WaitGroup
	activeWorkers := 0
	for i := 0; i < workers; i++ {
		start := i * chunk
		if start >= n {
			break
		}
		end := start + chunk
		if end > n {
			end = n
		}
		activeWorkers++
		wg.Add(1)
		go func(idx, start, end int) {
			defer wg.Done()
			deltas := make([]*shardDelta, shardCount)
			sc := newLtHashScratch()
			prepareStateApplyRange(kvs[start:end], out[start:end], deltas, &sc, shardHexWidth)
			workerDeltas[idx] = deltas
		}(i, start, end)
	}
	wg.Wait()

	merged := make([]*shardDelta, shardCount)
	for i := 0; i < activeWorkers; i++ {
		for sIdx, wd := range workerDeltas[i] {
			if wd == nil {
				continue
			}
			md := getShardDelta(merged, sIdx)
			md.keyCount += wd.keyCount
			md.totalKeyBytes += wd.totalKeyBytes
			md.totalValueBytes += wd.totalValueBytes
			md.ltHash.Add(&wd.ltHash)
		}
	}
	return out, merged, activeWorkers
}

func prepareStateApplyRange(kvs []KVUpdate, out []preparedStateApplyItem, deltas []*shardDelta, sc *ltHashScratch, shardHexWidth int) {
	prefixBaseLen := len("v1_sdb_state_") + shardHexWidth + 1
	totalKeyBytes := 0
	for i := range kvs {
		totalKeyBytes += prefixBaseLen + len(kvs[i].Key)
	}
	keySlab := make([]byte, 0, totalKeyBytes)
	for i := range kvs {
		kv := kvs[i]
		sIdx := sc.shardIndexOf(kv.Key, shardHexWidth)
		sh := shardNameForIndex(sIdx, shardHexWidth)
		keyStart := len(keySlab)
		keySlab = append(keySlab, "v1_sdb_state_"...)
		keySlab = append(keySlab, sh...)
		keySlab = append(keySlab, '_')
		keySlab = append(keySlab, kv.Key...)
		stateKey := keySlab[keyStart:len(keySlab):len(keySlab)]
		needsOldLookup := !kv.HasOldValue || (!kv.OldExists && !kv.OldValueAuthoritative)
		out[i] = preparedStateApplyItem{
			kv:             kv,
			stateKey:       stateKey,
			shardIdx:       uint16(sIdx),
			needsOldLookup: needsOldLookup,
		}
		if !needsOldLookup {
			if !kv.Deleted {
				d := getShardDelta(deltas, sIdx)
				addLtHashFromLE(&d.ltHash, sc.hashLeafRaw(kv.Key, kv.Value))
				d.totalValueBytes += int64(len(kv.Value))
				if kv.OldExists {
					subLtHashFromLE(&d.ltHash, sc.hashLeafRaw(kv.Key, kv.OldValue))
					d.totalValueBytes -= int64(len(kv.OldValue))
				} else {
					d.keyCount++
					d.totalKeyBytes += int64(len(kv.Key))
				}
			} else if kv.OldExists {
				d := getShardDelta(deltas, sIdx)
				subLtHashFromLE(&d.ltHash, sc.hashLeafRaw(kv.Key, kv.OldValue))
				d.keyCount--
				d.totalKeyBytes -= int64(len(kv.Key))
				d.totalValueBytes -= int64(len(kv.OldValue))
			}
			continue
		}
		                                                                          
		                                                                                    
		if !kv.Deleted {
			d := getShardDelta(deltas, sIdx)
			addLtHashFromLE(&d.ltHash, sc.hashLeafRaw(kv.Key, kv.Value))
			d.keyCount++
			d.totalKeyBytes += int64(len(kv.Key))
			d.totalValueBytes += int64(len(kv.Value))
		}
	}
}

func cloneUpdateBytes(v []byte) []byte {
	if v == nil {
		return nil
	}
	out := make([]byte, len(v))
	copy(out, v)
	return out
}

                                                 
                                                         
func (s *DB) FlushAndRotate(epochEnd uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.createCheckpointLocked(epochEnd, false)
}

                                                                                  
func (s *DB) RecreateCheckpoint(height uint64) error {
	if height == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.createCheckpointLocked(height, true)
}
