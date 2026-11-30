package liveness

import (
	"dex/formal/itftrace"
	"dex/keys"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"
)

func formalProbationConfig(window, samples int) Config {
	cfg := DefaultConfig()
	cfg.WindowFloor, cfg.WindowCeil = window, window
	cfg.MinSamples, cfg.MinReporters = samples, 3
	cfg.FreezeBlocks = 1
	return cfg
}

func formalProbationStart(t *testing.T, cfg Config) (*Tracker, *mockStore, uint32) {
	t.Helper()
	tr, store := newTrackerWithStore(cfg)
	idx, err := tr.RegisterMinerAtHeight(store, "formal-probation", cfg.MinStake, 1)
	if err != nil {
		t.Fatal(err)
	}
	return tr, store, idx
}

func formalProbationCloneStore(s *mockStore) *mockStore {
	copy := newMockStore()
	for k, v := range s.data {
		copy.Set(k, v)
	}
	return copy
}

func formalProbationBlock(tr *Tracker, store *mockStore, idx uint32, height uint64, reporter string, kind int) {
	var sampled, offline, online []uint32
	if kind != 3 {
		sampled = []uint32{idx}
	}
	if kind == 1 {
		offline = []uint32{idx}
	}
	if kind == 2 {
		online = []uint32{idx}
	}
	tr.ProcessBlockWithOnlineReporter(store, height, reporter, sampled, offline, online)
}

func formalProbationInt(t *testing.T, s itftrace.State, name string) int {
	t.Helper()
	v, err := s.Int(name)
	if err != nil {
		t.Fatal(err)
	}
	return int(v)
}

func formalProbationBool(t *testing.T, s itftrace.State, name string) bool {
	t.Helper()
	v, err := s.Bool(name)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func formalProbationAssertCounts(t *testing.T, tr *Tracker, idx uint32, s itftrace.State) {
	t.Helper()
	for name, got := range map[string]int{"samples": tr.sampleCount[idx], "offline": tr.offlineCount[idx], "online": tr.onlineCount[idx]} {
		if want := formalProbationInt(t, s, name); got != want {
			t.Fatalf("%s: model=%d production=%d", name, want, got)
		}
	}
}

                                                                            
                                                                           
func TestFormalProbationAdmissionITFDifferential(t *testing.T) {
	path := os.Getenv("DEX_FORMAL_ITF_PROBATION_ADMISSION")
	if path == "" {
		t.Skip("run formal/formal_probation.ps1 for Quint ITF differential")
	}
	trace, err := itftrace.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(trace.States) != 11 {
		t.Fatalf("truncated admission trace: got %d states, want 11", len(trace.States))
	}
	cfg := formalProbationConfig(6, 5)
	tr, store, idx := formalProbationStart(t, cfg)
	peerStore := formalProbationCloneStore(store)
	peer := NewTracker(cfg)
	peer.SetStore(peerStore)
	for i, expected := range trace.States {
		if i > 0 {
			h := uint64(formalProbationInt(t, expected, "height"))
			reporter := fmt.Sprintf("reporter-%d", formalProbationInt(t, expected, "reporter"))
			kind := formalProbationInt(t, expected, "kind")
			formalProbationBlock(tr, store, idx, h, reporter, kind)
			formalProbationBlock(peer, peerStore, idx, h, reporter, kind)
		}
		for _, tracker := range []*Tracker{tr, peer} {
			formalProbationAssertCounts(t, tracker, idx, expected)
			m := tracker.GetMinerByAddress("formal-probation")
			if m == nil || (m.State == StateActive) != formalProbationBool(t, expected, "active") || m.ActiveSinceHeight != uint64(formalProbationInt(t, expected, "promotedAt")) {
				t.Fatalf("state %d membership differs: %+v", i, m)
			}
			for name, refs := range map[string]map[uint32]map[string]int{"sampleReporters": tracker.sampleReporterRefs, "offlineReporters": tracker.offlineReporterRefs, "onlineReporters": tracker.onlineReporterRefs} {
				if got, want := len(refs[idx]), formalProbationInt(t, expected, name); got != want {
					t.Fatalf("state %d %s=%d want %d", i, name, got, want)
				}
			}
		}
		if !reflect.DeepEqual(store.data, peerStore.data) {
			t.Fatalf("state %d: uninterrupted/restarted persistent bytes diverge", i)
		}
		peer = NewTracker(cfg)
		peer.SetStore(peerStore)
		formalProbationAssertCounts(t, peer, idx, expected)
	}
}

func TestFormalProbationCountersITFDifferential(t *testing.T) {
	for _, name := range []string{"DEX_FORMAL_ITF_PROBATION_COUNTERS", "DEX_FORMAL_ITF_PROBATION_FROZEN_EXPIRY"} {
		t.Run(name, func(t *testing.T) { formalProbationCounterTrace(t, name) })
	}
}

func formalProbationCounterTrace(t *testing.T, env string) {
	path := os.Getenv(env)
	if path == "" {
		t.Skip("run formal/formal_probation.ps1 for Quint ITF differential")
	}
	trace, err := itftrace.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(trace.States) != 10 {
		t.Fatalf("truncated counter trace: got %d states, want 10", len(trace.States))
	}
	cfg := formalProbationConfig(4, 10)                                         
	tr, store, idx := formalProbationStart(t, cfg)
	peerStore := formalProbationCloneStore(store)
	peer := NewTracker(cfg)
	peer.SetStore(peerStore)
	for i, expected := range trace.States {
		if i > 0 {
			h := uint64(formalProbationInt(t, expected, "height"))
			event := formalProbationInt(t, expected, "event")
			for _, node := range []struct {
				tr    *Tracker
				store *mockStore
			}{{tr, store}, {peer, peerStore}} {
				switch event {
				case 1:
					formalProbationBlock(node.tr, node.store, idx, h, "reporter", formalProbationInt(t, expected, "kind"))
				case 2:
					if err := node.tr.RemoveMiner(node.store, "formal-probation", h); err != nil {
						t.Fatal(err)
					}
				case 3:
					if err := node.tr.UnregisterMiner(node.store, "formal-probation"); err != nil {
						t.Fatal(err)
					}
				case 4:                                                   
				default:
					t.Fatalf("unknown model event %d", event)
				}
			}
			if event == 4 {
				peer = NewTracker(cfg)
				peer.SetStore(peerStore)
			}
		}
		for _, node := range []struct {
			tr    *Tracker
			store *mockStore
		}{{tr, store}, {peer, peerStore}} {
			formalProbationAssertCounts(t, node.tr, idx, expected)
			m := node.tr.GetMinerByAddress("formal-probation")
			present := formalProbationBool(t, expected, "present")
			if (m != nil) != present || (present && (m.State == StateFrozen) != formalProbationBool(t, expected, "frozen")) {
				t.Fatalf("state %d registration/Frozen projection differs: %+v", i, m)
			}
			var persisted CounterInfo
			if raw := node.store.data[keys.KeyLivenessCounter(idx)]; len(raw) > 0 {
				if err := json.Unmarshal(raw, &persisted); err != nil {
					t.Fatal(err)
				}
				if !present {
					t.Fatalf("state %d: absent miner has persistent counter", i)
				}
			}
			if persisted.Samples != formalProbationInt(t, expected, "storedSamples") || persisted.Offline != formalProbationInt(t, expected, "storedOffline") {
				t.Fatalf("state %d persisted counter differs: %+v", i, persisted)
			}
		}
		if !reflect.DeepEqual(store.data, peerStore.data) {
			t.Fatalf("state %d persistent bytes diverge", i)
		}
		peer = NewTracker(cfg)
		peer.SetStore(peerStore)
		formalProbationAssertCounts(t, peer, idx, expected)
	}
}

                                                                             
                                                                             
func TestFormalProbationExplicitEvidence(t *testing.T) {
	cases := []struct {
		name              string
		positive          int
		positiveReporters int
		negatives         bool
		negativeReporters int
		active            bool
	}{
		{"legacy-unknown", 0, 0, false, 0, false},
		{"two-negative-one-sampled", 0, 0, true, 2, false},
		{"seven-positives-insufficient", 7, 3, false, 0, false},
		{"one-positive-reporter", 8, 1, false, 0, false},
		{"eight-positives-three-reporters", 8, 3, false, 0, true},
		{"one-negative-reporter-no-veto", 8, 3, true, 1, true},
		{"three-negative-reporters-retain-veto", 8, 3, true, 3, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := formalProbationConfig(20, 10)
			tr, store, idx := formalProbationStart(t, cfg)
			for h := 2; h <= 21; h++ {
				kind, reporter := 0, fmt.Sprintf("sample-%d", h%3)
				if h-2 < tc.positive {
					kind, reporter = 2, fmt.Sprintf("positive-%d", (h-2)%tc.positiveReporters)
				} else if tc.negatives && h < 21 {
					kind, reporter = 1, fmt.Sprintf("negative-%d", h%tc.negativeReporters)
				}
				formalProbationBlock(tr, store, idx, uint64(h), reporter, kind)
				if h < 21 && tr.IsActive("formal-probation") {
					t.Fatal("promoted before complete probation window")
				}
			}
			if got := tr.IsActive("formal-probation"); got != tc.active {
				t.Fatalf("active=%v want %v (online=%d reporters=%d)", got, tc.active, tr.onlineCount[idx], len(tr.onlineReporterRefs[idx]))
			}
		})
	}
}

func TestFormalProbationCounterRecovery(t *testing.T) {
	cfg := formalProbationConfig(6, 10)
	tr, store, idx := formalProbationStart(t, cfg)
	formalProbationBlock(tr, store, idx, 2, "reporter-a", 2)
	formalProbationBlock(tr, store, idx, 3, "reporter-b", 1)
	if err := tr.RemoveMiner(store, "formal-probation", 3); err != nil {
		t.Fatal(err)
	}
	frozen := NewTracker(cfg)
	frozen.SetStore(store)
	if frozen.sampleCount[idx] != 2 || frozen.onlineCount[idx] != 1 || frozen.offlineCount[idx] != 1 {
		t.Fatal("Frozen miner lost its counters on recovery")
	}
	formalProbationBlock(tr, store, idx, 4, "reporter", 3)
	if err := tr.UnregisterMiner(store, "formal-probation"); err != nil {
		t.Fatal(err)
	}
	if tr.sampleCount[idx] != 0 || tr.offlineCount[idx] != 0 || tr.onlineCount[idx] != 0 || len(tr.onlineReporterRefs[idx]) != 0 {
		t.Fatal("unregister retained derived evidence")
	}
	if len(tr.reportHistory) == 0 {
		t.Fatal("fixture must retain historical reports across unregister")
	}
	peerStore := formalProbationCloneStore(store)
	peer := NewTracker(cfg)
	peer.SetStore(peerStore)
	for h := 5; h <= 9; h++ {
		if peer.sampleCount[idx] != 0 || peer.offlineCount[idx] != 0 || peer.onlineCount[idx] != 0 {
			t.Fatalf("height %d recovery resurrected absent miner", h)
		}
		formalProbationBlock(tr, store, idx, uint64(h), "reporter", 3)
		formalProbationBlock(peer, peerStore, idx, uint64(h), "reporter", 3)
		if !reflect.DeepEqual(store.data, peerStore.data) {
			t.Fatalf("height %d continuous/recovered persistent bytes diverge", h)
		}
		if _, ok := peerStore.data[keys.KeyLivenessCounter(idx)]; ok {
			t.Fatalf("height %d expired report persisted a ghost counter", h)
		}
		peer.ReloadFromDB()
	}
}

func TestFormalProbationAbsentCounterPersistenceGuard(t *testing.T) {
	tr, store := newTrackerWithStore(formalProbationConfig(6, 10))
	                                                                         
	                                                                         
	tr.sampleCount[77], tr.offlineCount[77] = 2, 1
	store.Set(keys.KeyLivenessCounter(77), []byte(`{"s":2,"f":1}`))
	tr.persistCounter(store, 77)
	if _, ok := store.data[keys.KeyLivenessCounter(77)]; ok {
		t.Fatal("persistCounter wrote an absent miner counter")
	}
}
