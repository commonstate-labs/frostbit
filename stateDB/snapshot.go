package statedb

import (
	"encoding/binary"
	"fmt"
)

func (s *DB) LatestCheckpointHeight() (uint64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.store == nil {
		return 0, fmt.Errorf("stateDB store is not available")
	}

	var h uint64
	err := s.store.View(func(tx kvReader) error {
		v, err := tx.Get(kCpLatest())
		if err != nil {
			if s.store.IsNotFound(err) {
				return nil
			}
			return err
		}
		if len(v) < 8 {
			return fmt.Errorf("invalid latest checkpoint value")
		}
		h = binary.BigEndian.Uint64(v)
		return nil
	})
	return h, err
}

func (s *DB) ComputeShardFingerprints(E uint64) ([]ShardFingerprint, error) {
	if E == 0 {
		s.mu.RLock()
		defer s.mu.RUnlock()
		if s.store == nil {
			return nil, ErrStateDBClosed
		}
		return s.computeShardFingerprintsFromStore(s.store)
	}
	s.mu.RLock()
	if s.store == nil {
		s.mu.RUnlock()
		return nil, ErrStateDBClosed
	}
	store, err := s.openCheckpointStore(E)
	s.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	defer store.Close()
	return s.computeShardFingerprintsFromStore(store)
}
