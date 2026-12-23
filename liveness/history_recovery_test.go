package liveness

import (
	"dex/keys"
	statedb "dex/stateDB"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/cockroachdb/pebble"
)

type recoveryLivenessStore struct {
	*mockStore
	getError    map[string]error
	scanError   error
	gets, scans int
}

func (s *recoveryLivenessStore) Get(key string) ([]byte, error) {
	s.gets++
	if err := s.getError[key]; err != nil {
		return nil, err
	}
	value, ok := s.data[key]
	if !ok {
		return nil, pebble.ErrNotFound
	}
	return value, nil
}

func (s *recoveryLivenessStore) Scan(prefix string) (map[string][]byte, error) {
	s.scans++
	if s.scanError != nil {
		return nil, s.scanError
	}
	return s.mockStore.Scan(prefix)
}

func recoveryLivenessFixture(t *testing.T, count int) *recoveryLivenessStore {
	t.Helper()
	store := &recoveryLivenessStore{mockStore: newMockStore(), getError: map[string]error{}}
	put := func(key string, value any) {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		store.Set(key, data)
	}
	put(keys.KeyLivenessGlobal(), GlobalInfo{NextIndex: uint32(count), ActiveCount: count, WindowSize: 100, LastProcessedHeight: 3})
	for i := 0; i < count; i++ {
		put(keys.KeyLivenessMiner(uint32(i)), MinerInfo{Index: uint32(i), Address: fmt.Sprintf("miner-%d", i), State: StateActive, Stake: 100, MaturedStake: 100})
		put(keys.KeyLivenessCounter(uint32(i)), CounterInfo{Samples: 1})
	}
	put(keys.KeyLivenessReport(3), BlockReport{Reporter: "miner-1", Sampled: []uint32{0}, Offline: []uint32{0}})
	return store
}

func livenessRecoverySnapshot(t *Tracker) string {
	data, _ := json.Marshal(struct {
		Miners                   map[uint32]*MinerInfo
		Reports                  map[uint64]BlockReport
		Samples, Offline, Online map[uint32]int
		Next                     uint32
		Height                   uint64
		Active                   int
	}{t.miners, t.reportHistory, t.sampleCount, t.offlineCount, t.onlineCount, t.nextIndex, t.lastProcessedHeight, t.activeCount})
	return string(data)
}

func TestReloadFromDBCheckedLivenessPreservesStateOnReadOrDecodeFailure(t *testing.T) {
	failure := errors.New("injected storage read failure")
	for _, test := range []struct {
		name       string
		breakStore func(*recoveryLivenessStore)
	}{
		{"global_read", func(s *recoveryLivenessStore) { s.getError[keys.KeyLivenessGlobal()] = failure }},
		{"miner_read", func(s *recoveryLivenessStore) { s.getError[keys.KeyLivenessMiner(1)] = failure }},
		{"unrelated_not_found", func(s *recoveryLivenessStore) {
			s.getError[keys.KeyLivenessMiner(1)] = errors.New(statedb.ErrNotFound.Error())
		}},
		{"counter_read", func(s *recoveryLivenessStore) { s.getError[keys.KeyLivenessCounter(1)] = failure }},
		{"report_scan", func(s *recoveryLivenessStore) { s.scanError = failure }},
		{"global_decode", func(s *recoveryLivenessStore) { s.Set(keys.KeyLivenessGlobal(), []byte("{")) }},
		{"miner_decode", func(s *recoveryLivenessStore) { s.Set(keys.KeyLivenessMiner(1), []byte("{")) }},
		{"counter_decode", func(s *recoveryLivenessStore) { s.Set(keys.KeyLivenessCounter(1), []byte("{")) }},
		{"report_decode", func(s *recoveryLivenessStore) { s.Set(keys.KeyLivenessReport(3), []byte("{")) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := recoveryLivenessFixture(t, 3)
			tracker := NewTracker(defaultTestCfg())
			if _, err := tracker.RegisterMinerAtHeight(nil, "previous-miner", 1000, 0); err != nil {
				t.Fatal(err)
			}
			tracker.db = store
			before := livenessRecoverySnapshot(tracker)
			test.breakStore(store)
			if err := tracker.ReloadFromDBChecked(); err == nil {
				t.Fatal("storage failure was swallowed")
			}
			if got := livenessRecoverySnapshot(tracker); got != before {
				t.Fatal("failed recovery published partial liveness state")
			}
			                                                                            
			tracker.db = recoveryLivenessFixture(t, 3)
			if err := tracker.ReloadFromDBChecked(); err != nil {
				t.Fatal(err)
			}
			if len(tracker.miners) != 3 || tracker.lastProcessedHeight != 3 || tracker.sampleCount[0] != 1 {
				t.Fatal("retry did not rebuild persisted state")
			}
		})
	}
}

func TestReloadFromDBCheckedLivenessMissingRowsAndLegacyCompatibility(t *testing.T) {
	store := recoveryLivenessFixture(t, 3)
	                                                                            
	store.Del(keys.KeyLivenessMiner(1))
	store.Del(keys.KeyLivenessCounter(1))
	legacy := NewTracker(defaultTestCfg())
	legacy.db = store
	legacy.ReloadFromDB()
	for _, tc := range []struct {
		name    string
		missing error
	}{
		{"pebble", pebble.ErrNotFound},
		{"state", statedb.ErrNotFound},
		{"wrapped_state", fmt.Errorf("read: %w", statedb.ErrNotFound)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store.getError[keys.KeyLivenessMiner(1)] = tc.missing
			store.getError[keys.KeyLivenessCounter(1)] = tc.missing
			checked := NewTracker(defaultTestCfg())
			checked.db = store
			if err := checked.ReloadFromDBChecked(); err != nil {
				t.Fatal(err)
			}
			if livenessRecoverySnapshot(checked) != livenessRecoverySnapshot(legacy) {
				t.Fatal("successful reconstruction diverged from legacy")
			}
			checked.db = &recoveryLivenessStore{mockStore: newMockStore(), getError: map[string]error{
				keys.KeyLivenessGlobal(): tc.missing,
			}}
			if err := checked.ReloadFromDBChecked(); err != nil {
				t.Fatalf("empty initial store is legal: %v", err)
			}
		})
	}
	store.getError[keys.KeyLivenessGlobal()] = errors.New("legacy tolerated error")
	legacy.ReloadFromDB()                                                
	if legacy.nextIndex != 0 {
		t.Fatal("legacy reset semantics changed")
	}
}

func TestReloadFromDBCheckedLivenessReadWorkIsLinear(t *testing.T) {
	for _, count := range []int{19, 20, 21, 5000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			store := recoveryLivenessFixture(t, count)
			tracker := NewTracker(defaultTestCfg())
			tracker.db = store
			if err := tracker.ReloadFromDBChecked(); err != nil {
				t.Fatal(err)
			}
			if store.gets != 1+2*count || store.scans != 1 {
				t.Fatalf("read amplification: gets=%d scans=%d", store.gets, store.scans)
			}
			store.gets, store.scans = 0, 0
			tracker.ProcessBlock(store.mockStore, 4, nil, nil)
			if store.gets != 0 || store.scans != 0 {
				t.Fatal("ordinary block processing gained recovery IO")
			}
		})
	}
}
