package statedb

import (
	"bytes"
	"dex/keys"
	"dex/logs"
	"encoding/binary"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

                                                                                                    
func (s *DB) GetLiveFingerprint() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return ParseFingerprintFromBytes(s.getLiveFingerprintBytesLocked())
}

func (s *DB) getLiveAccumulatorLocked() StateRootAccumulator {
	var acc StateRootAccumulator
	for _, fp := range s.liveFingerprints {
		if fp == nil {
			continue
		}
		acc.KeyCount += fp.KeyCount
		acc.TotalKeyBytes += fp.TotalKeyBytes
		acc.TotalValueBytes += fp.TotalValueBytes
		acc.Digest.Add(&fp.LtHash)
	}
	return acc
}

func (s *DB) getLiveFingerprintBytesLocked() []byte {
	acc := s.getLiveAccumulatorLocked()
	return acc.RootBytes()
}

                                                                             
func (s *DB) GetLiveShardFingerprints() []ShardFingerprint {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ShardFingerprint, 0, len(s.liveFingerprints))
	for _, fp := range s.liveFingerprints {
		out = append(out, *fp)
	}
	return out
}

func (s *DB) computeShardFingerprintsFromStore(store kvStore) ([]ShardFingerprint, error) {
	n := len(s.shards)
	results := make([]ShardFingerprint, n)
	scanShard := func(idx int, sc *ltHashScratch) error {
		shard := s.shards[idx]
		fp := ShardFingerprint{Shard: shard}
		prefix := kStatePrefix(shard)
		prefixLen := len(prefix)
		err := store.View(func(tx kvReader) error {
			return tx.IteratePrefix(prefix, nil, func(key []byte, value []byte) error {
				bizKey := key
				if len(key) > prefixLen {
					bizKey = key[prefixLen:]
				}
				fp.KeyCount++
				fp.TotalKeyBytes += int64(len(bizKey))
				fp.TotalValueBytes += int64(len(value))
				addLtHashFromLE(&fp.LtHash, sc.hashLeafRawBytes(bizKey, value))
				return nil
			})
		})
		if err != nil {
			return err
		}
		results[idx] = fp
		return nil
	}

	workers := runtime.GOMAXPROCS(0)
	if workers > stateDBApplyCanonicalMaxWork {
		workers = stateDBApplyCanonicalMaxWork
	}
	if workers > n {
		workers = n
	}
	if workers <= 1 {
		sc := newLtHashScratch()
		for i := 0; i < n; i++ {
			if err := scanShard(i, &sc); err != nil {
				return nil, err
			}
		}
		return results, nil
	}

	var (
		nextIdx  atomic.Int64
		firstErr error
		errMu    sync.Mutex
		wg       sync.WaitGroup
	)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sc := newLtHashScratch()
			for {
				idx := int(nextIdx.Add(1) - 1)
				if idx >= n {
					return
				}
				errMu.Lock()
				failed := firstErr != nil
				errMu.Unlock()
				if failed {
					return
				}
				if err := scanShard(idx, &sc); err != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					errMu.Unlock()
					return
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return results, nil
}

                                                                                                            
func (s *DB) rebuildLiveFingerprints() error {
	startAt := time.Now()
	fps, err := s.computeShardFingerprintsFromStore(s.store)
	if err != nil {
		return err
	}
	var totalKeys int64
	for i := range fps {
		fp := fps[i]
		slot := s.liveFingerprints[fp.Shard]
		if slot == nil {
			slot = &ShardFingerprint{}
			s.liveFingerprints[fp.Shard] = slot
		}
		*slot = fp
		totalKeys += fp.KeyCount
	}
	logs.Info("[StateDB] rebuildLiveFingerprints: %d keys across %d shards in %s", totalKeys, len(s.shards), time.Since(startAt))
	return nil
}

                                                                        
func (s *DB) GetLiveFingerprintBytes() []byte {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.getLiveFingerprintBytesLocked()
}

                                                                                          
func ParseFingerprintFromBytes(b []byte) uint64 {
	if len(b) < 8 {
		return 0
	}
	return binary.BigEndian.Uint64(b)
}

                                                                             
func IsZeroFingerprintBytes(b []byte) bool {
	return isAllZeroBytes(b)
}

                                                                    
func FingerprintToBytes(fp uint64) []byte {
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, fp)
	return buf
}

                                                               
                                                                                   
type FingerprintProvider interface {
	GetStateFingerprint() []byte
}

                                                                                                            
func ReadFingerprintFromProvider(p FingerprintProvider) ([]byte, uint64) {
	if p == nil {
		return nil, 0
	}
	raw := p.GetStateFingerprint()
	return raw, ParseFingerprintFromBytes(raw)
}

                                                                     
                                                                                         
func CompareFingerprintBytes(left, right []byte) (uint64, uint64, bool) {
	leftFP := ParseFingerprintFromBytes(left)
	rightFP := ParseFingerprintFromBytes(right)
	if len(left) != StateRootSize || len(right) != StateRootSize {
		return leftFP, rightFP, false
	}
	return leftFP, rightFP, bytes.Equal(left, right)
}

                                                                
func isStatefulKeyForFP(key string) bool {
	return keys.IsStatefulKey(key)
}
