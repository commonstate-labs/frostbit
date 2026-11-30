package incentive

import (
	"context"
	"sync"

	"github.com/shopspring/decimal"
)

                                                                                               
type MemoryEpochStore struct {
	mu          sync.RWMutex
	seen        map[string]map[string]struct{}
	orderScores map[string]map[string]decimal.Decimal
	snapshots   map[string][]SnapshotResult
	settlements map[string]EpochSettlement
}

func NewMemoryEpochStore() *MemoryEpochStore {
	return &MemoryEpochStore{
		seen:        make(map[string]map[string]struct{}),
		orderScores: make(map[string]map[string]decimal.Decimal),
		snapshots:   make(map[string][]SnapshotResult),
		settlements: make(map[string]EpochSettlement),
	}
}

func (s *MemoryEpochStore) RecordSnapshot(_ context.Context, epochID string, result SnapshotResult) error {
	if epochID == "" {
		return ErrInvalidSnapshot
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if result.SnapshotID != "" {
		seenEpoch := s.seen[epochID]
		if seenEpoch == nil {
			seenEpoch = make(map[string]struct{})
			s.seen[epochID] = seenEpoch
		}
		if _, dup := seenEpoch[result.SnapshotID]; dup {
			return nil
		}
		seenEpoch[result.SnapshotID] = struct{}{}
	}

	s.snapshots[epochID] = append(s.snapshots[epochID], result)
	if !result.Valid {
		return nil
	}
	epochScores := s.orderScores[epochID]
	if epochScores == nil {
		epochScores = make(map[string]decimal.Decimal)
		s.orderScores[epochID] = epochScores
	}
	for owner, us := range result.UserScores {
		if us.Score.Sign() > 0 {
			epochScores[owner] = epochScores[owner].Add(us.Score)
		}
	}
	return nil
}

func (s *MemoryEpochStore) GetEpochOrderScores(_ context.Context, epochID string) (map[string]decimal.Decimal, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	src := s.orderScores[epochID]
	out := make(map[string]decimal.Decimal, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out, nil
}

func (s *MemoryEpochStore) SaveSettlement(_ context.Context, settlement EpochSettlement) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settlements[settlement.EpochID] = settlement
	return nil
}

func (s *MemoryEpochStore) Snapshots(epochID string) []SnapshotResult {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]SnapshotResult(nil), s.snapshots[epochID]...)
}

func (s *MemoryEpochStore) Settlement(epochID string) (EpochSettlement, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st, ok := s.settlements[epochID]
	return st, ok
}
