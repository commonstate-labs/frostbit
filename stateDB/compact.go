package statedb

import (
	"fmt"
	"strings"
)

                                                                            
                                             
func (s *DB) CompactBusinessPrefix(bizPrefix string) error {
	bizPrefix = strings.TrimSpace(bizPrefix)
	if bizPrefix == "" {
		return fmt.Errorf("business prefix is empty")
	}
	if !s.compactRunning.CompareAndSwap(false, true) {
		return ErrCompactBusy
	}
	defer s.compactRunning.Store(false)

	s.mu.RLock()
	if s.store == nil {
		s.mu.RUnlock()
		return ErrStateDBClosed
	}
	ps, ok := s.store.(*pebbleStore)
	if !ok {
		backend := s.conf.Backend
		s.mu.RUnlock()
		return fmt.Errorf("compact is not supported for backend: %s", backend)
	}
	s.bgMu.Lock()
	if s.closed {
		s.bgMu.Unlock()
		s.mu.RUnlock()
		return ErrStateDBClosed
	}
	if s.bgPaused {
		s.bgMu.Unlock()
		s.mu.RUnlock()
		return ErrStateDBSwitching
	}
	s.bgActive++
	hook := s.compactShardHook
	s.bgMu.Unlock()
	shards := append([]string(nil), s.shards...)
	s.mu.RUnlock()

	defer func() {
		s.bgMu.Lock()
		s.bgActive--
		if s.bgActive == 0 {
			s.bgCond.Broadcast()
		}
		s.bgMu.Unlock()
	}()

	for _, shard := range shards {
		if s.bgStopRequested.Load() {
			return s.liveMaintenanceStopErr()
		}
		if hook != nil {
			hook(shard)
		}
		start := kState(shard, bizPrefix)
		end := prefixUpperBound(start)
		if err := ps.db.Compact(start, end, true); err != nil {
			return fmt.Errorf("compact failed shard=%s prefix=%s: %w", shard, bizPrefix, err)
		}
	}
	return nil
}
