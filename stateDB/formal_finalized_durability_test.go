package statedb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"dex/keys"

	"github.com/cockroachdb/pebble"
)

const (
	formalDurabilityChildEnv = "DEX_FORMAL_FINALIZED_DURABILITY_CHILD"
	formalDurabilityModeEnv  = "DEX_FORMAL_FINALIZED_DURABILITY_MODE"
	formalDurabilityExitCode = 86
	formalDurabilityBase     = uint64(652)
	formalDurabilityTip      = uint64(661)
	formalDurabilityKey      = "v1_account_formal_finalized_durability"
	formalDurabilityWitness  = "FORMAL_FINALIZED_DURABILITY_WITNESS "
)

type formalDurabilityObservation struct {
	Height uint64 `json:"height"`
	Root   []byte `json:"root"`
	Value  []byte `json:"value"`
}

type formalDurabilityIO struct {
	updates, gets, scans, writes, syncRequests, diskSyncs int
}

type formalDurabilityStore struct {
	kvStore
	io formalDurabilityIO
	                                                                       
	                                                                      
	skipSync bool
	failSync int
}

func (s *formalDurabilityStore) Update(fn func(kvWriter) error) error {
	s.io.updates++
	return s.kvStore.Update(func(tx kvWriter) error {
		return fn(&formalDurabilityWriter{kvWriter: tx, io: &s.io})
	})
}

func (s *formalDurabilityStore) Sync() error {
	s.io.syncRequests++
	if s.failSync > 0 {
		s.failSync--
		return errors.New("formal injected WAL sync failure")
	}
	if s.skipSync {
		return nil
	}
	s.io.diskSyncs++
	return s.kvStore.Sync()
}

type formalDurabilityWriter struct {
	kvWriter
	io *formalDurabilityIO
}

func (w *formalDurabilityWriter) Get(key []byte) ([]byte, error) {
	w.io.gets++
	return w.kvWriter.Get(key)
}

func (w *formalDurabilityWriter) IteratePrefix(prefix, after []byte, fn func([]byte, []byte) error) error {
	w.io.scans++
	return w.kvWriter.IteratePrefix(prefix, after, fn)
}

func (w *formalDurabilityWriter) Set(key, value []byte) error {
	w.io.writes++
	return w.kvWriter.Set(key, value)
}

func (w *formalDurabilityWriter) Delete(key []byte) error {
	w.io.writes++
	return w.kvWriter.Delete(key)
}

func TestFormalFinalizedDurabilitySyncFailure(t *testing.T) {
	cfg := formalDurabilityConfig(t.TempDir())
	state, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	store := &formalDurabilityStore{kvStore: state.store, failSync: 1}
	state.store = store
	err = state.ApplyAccountUpdateWithOptions(1, ApplyOptions{BlockID: "formal-sync-retry"},
		KVUpdate{Key: formalDurabilityKey, Value: []byte("applied-once")})
	if err == nil || !strings.Contains(err.Error(), "formal injected WAL sync failure") {
		t.Fatalf("a failed durability barrier must fail finalization: %v", err)
	}
	if id, exists, err := state.AppliedBlockID(1); err != nil || !exists || id != "formal-sync-retry" {
		t.Fatalf("expected atomic batch visible before failed Sync: (%q,%t,%v)", id, exists, err)
	}
	requireLiveMatchesStore(t, state)
	root := append([]byte(nil), state.GetLiveFingerprintBytes()...)
	if err := state.Sync(); err != nil {
		t.Fatal(err)
	}
	if store.io.updates != 1 || store.io.syncRequests != 2 || store.io.diskSyncs != 1 {
		t.Fatalf("retry must repeat the barrier without replaying the state batch: %+v", store.io)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if height, exists, err := reopened.LastAppliedHeight(); err != nil || !exists || height != 1 {
		t.Fatalf("retry failed to persist height: (%d,%t,%v)", height, exists, err)
	}
	if !bytes.Equal(root, reopened.GetLiveFingerprintBytes()) {
		t.Fatal("retry changed the already applied state")
	}
}

func TestFormalFinalizedDurabilityStateDBCost(t *testing.T) {
	for _, count := range []int{0, 255, 256, 257, 5000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			var baseline formalDurabilityIO
			for _, durable := range []bool{false, true} {
				state, err := New(formalDurabilityConfig(t.TempDir()))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = state.Close() })
				                                                                  
				                                                                     
				seed := make([]KVUpdate, count)
				updates := make([]KVUpdate, count)
				for i := range seed {
					key := fmt.Sprintf("v1_account_durability_cost_%05d", i)
					old := []byte(fmt.Sprintf("old-%d", i))
					seed[i] = KVUpdate{Key: key, Value: old}
					updates[i] = KVUpdate{Key: key, Value: []byte(fmt.Sprintf("new-%d", i)), Deleted: i%2 == 0,
						HasOldValue: true, OldExists: true, OldValue: old, OldValueAuthoritative: true}
				}
				if err := state.ApplyAccountUpdate(0, seed...); err != nil {
					t.Fatal(err)
				}
				if err := state.Sync(); err != nil {
					t.Fatal(err)
				}
				store := &formalDurabilityStore{kvStore: state.store, skipSync: !durable}
				state.store = store
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				start := time.Now()
				err = state.ApplyAccountUpdateWithOptions(1, ApplyOptions{BlockID: "formal-cost-1"}, updates...)
				elapsed := time.Since(start)
				runtime.ReadMemStats(&after)
				if err != nil {
					t.Fatal(err)
				}
				io := store.io
				if io.updates != 1 || io.gets != 1 || io.scans != 0 || io.writes != count+2 || io.syncRequests != 1 {
					t.Fatalf("nonlinear or duplicated finalized work: n=%d io=%+v", count, io)
				}
				wantSyncs := 0
				if durable {
					wantSyncs = 1
				}
				if io.diskSyncs != wantSyncs {
					t.Fatalf("disk syncs=%d want=%d independent of %d keys and 16 shards", io.diskSyncs, wantSyncs, count)
				}
				if durable {
					comparable := io
					comparable.diskSyncs = 0
					if comparable != baseline {
						t.Fatalf("durability changed KV work: old=%+v new=%+v", baseline, io)
					}
				} else {
					baseline = io
				}
				t.Logf("durable=%t updates=%d tombstones=%d io=%+v elapsed=%s allocs=%d bytes=%d", durable, count,
					(count+1)/2, io, elapsed, after.Mallocs-before.Mallocs, after.TotalAlloc-before.TotalAlloc)
				store.io = formalDurabilityIO{}
				if err := state.ApplyAccountUpdate(0, KVUpdate{Key: formalDurabilityKey, Value: []byte("queue-write")}); err != nil {
					t.Fatal(err)
				}
				if store.io.syncRequests != 0 {
					t.Fatalf("height=0 queue write added a sync: %+v", store.io)
				}
				requireLiveMatchesStore(t, state)
				if err := state.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func formalDurabilityConfig(dir string) Config {
	return Config{
		Backend: BackendPebble, DataDir: filepath.Join(dir, "state"),
		CheckpointEvery: 1000, CheckpointKeep: 2, ShardHexWidth: 1,
		PageSize: 256, BlockCacheSize: 1 << 20,
	}
}

func formalDurabilityBlockID(height uint64) string {
	return fmt.Sprintf("block-%d-formal-finalized-durability", height)
}

                                                                            
                                                                              
                                                                              
                                                                   
func TestFormalFinalizedDurabilityCrashChild(t *testing.T) {
	dir := os.Getenv(formalDurabilityChildEnv)
	if dir == "" {
		t.Skip("only invoked by the isolated crash regression")
	}
	mode := os.Getenv(formalDurabilityModeEnv)
	if mode != "state-diff" && mode != "empty-diff" {
		t.Fatalf("unexpected child mode %q", mode)
	}
	cfg := formalDurabilityConfig(dir)
	state, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.ApplyAccountUpdateWithOptions(formalDurabilityBase,
		ApplyOptions{BlockID: formalDurabilityBlockID(formalDurabilityBase)},
		KVUpdate{Key: formalDurabilityKey, Value: []byte("state-at-652")}); err != nil {
		t.Fatal(err)
	}
	                                                              
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	state, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	runtimeDB, err := pebble.Open(filepath.Join(dir, "runtime"), &pebble.Options{})
	if err != nil {
		t.Fatal(err)
	}
	                                                                            
	                                                                        
	                                                                       
	time.Sleep(25 * time.Millisecond)
	for height := formalDurabilityBase + 1; height <= formalDurabilityTip; height++ {
		var updates []KVUpdate
		if mode == "state-diff" {
			updates = []KVUpdate{{Key: formalDurabilityKey, Value: []byte(fmt.Sprintf("state-at-%d", height))}}
		}
		if err := state.ApplyAccountUpdateWithOptions(height,
			ApplyOptions{BlockID: formalDurabilityBlockID(height)}, updates...); err != nil {
			t.Fatal(err)
		}
		                                                                  
		                                                                  
		if err := runtimeDB.Set([]byte(keys.KeyVMCommitHeight(height)),
			[]byte(formalDurabilityBlockID(height)), pebble.Sync); err != nil {
			t.Fatal(err)
		}
	}
	height, exists, err := state.LastAppliedHeight()
	if err != nil || !exists || height != formalDurabilityTip {
		t.Fatalf("pre-crash state height=(%d,%t,%v)", height, exists, err)
	}
	value, exists, err := state.Get(formalDurabilityKey)
	if err != nil || !exists {
		t.Fatalf("pre-crash state value: exists=%t err=%v", exists, err)
	}
	witness, err := json.Marshal(formalDurabilityObservation{
		Height: height, Root: state.GetLiveFingerprintBytes(), Value: value,
	})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("%s%s\n", formalDurabilityWitness, witness)
	os.Exit(formalDurabilityExitCode)
}

func TestFormalFinalizedDurabilitySurvivesProcessExit(t *testing.T) {
	for _, mode := range []string{"state-diff", "empty-diff"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFormalFinalizedDurabilityCrashChild$", "-test.count=1")
			cmd.Env = append(os.Environ(), formalDurabilityChildEnv+"="+dir, formalDurabilityModeEnv+"="+mode)
			output, runErr := cmd.CombinedOutput()
			var exitErr *exec.ExitError
			if !errors.As(runErr, &exitErr) || exitErr.ExitCode() != formalDurabilityExitCode {
				t.Fatalf("child did not reach the deliberate process-exit cut: err=%v output=%s", runErr, output)
			}
			var before formalDurabilityObservation
			witnessFound := false
			for _, line := range strings.Split(string(output), "\n") {
				if strings.HasPrefix(line, formalDurabilityWitness) {
					if err := json.Unmarshal([]byte(strings.TrimPrefix(line, formalDurabilityWitness)), &before); err != nil {
						t.Fatal(err)
					}
					witnessFound = true
				}
			}
			if !witnessFound || before.Height != formalDurabilityTip {
				t.Fatalf("missing successful state commit witness: %s", output)
			}
			state, err := New(formalDurabilityConfig(dir))
			if err != nil {
				t.Fatal(err)
			}
			defer state.Close()
			runtimeDB, err := pebble.Open(filepath.Join(dir, "runtime"), &pebble.Options{ReadOnly: true})
			if err != nil {
				t.Fatal(err)
			}
			defer runtimeDB.Close()
			for height := formalDurabilityBase + 1; height <= formalDurabilityTip; height++ {
				runtimeID, closer, err := runtimeDB.Get([]byte(keys.KeyVMCommitHeight(height)))
				if err != nil {
					t.Fatalf("runtime marker %d not persisted: %v", height, err)
				}
				if string(runtimeID) != formalDurabilityBlockID(height) {
					t.Errorf("runtime marker %d=%q", height, runtimeID)
				}
				closer.Close()
				stateID, exists, err := state.AppliedBlockID(height)
				if err != nil || !exists || stateID != formalDurabilityBlockID(height) {
					t.Errorf("durableStateBeforeRuntimeMarker: height=%d stateID=(%q,%t,%v), runtime marker survived", height, stateID, exists, err)
				}
			}
			height, exists, err := state.LastAppliedHeight()
			if err != nil || !exists || height != before.Height {
				t.Errorf("acknowledgedHeightSurvivesCrash: before=%d after=(%d,%t,%v)", before.Height, height, exists, err)
			}
			value, exists, err := state.Get(formalDurabilityKey)
			if err != nil || !exists || !bytes.Equal(value, before.Value) {
				t.Errorf("acknowledgedStateSurvivesCrash: before=%q after=(%q,%t,%v)", before.Value, value, exists, err)
			}
			if root := state.GetLiveFingerprintBytes(); !bytes.Equal(root, before.Root) {
				t.Errorf("acknowledgedRootSurvivesCrash: before=%x after=%x", before.Root, root)
			}
			t.Logf("mode=%s before_height=%d after_height=%d runtime_tip=%d state_value=%q", mode, before.Height, height, formalDurabilityTip, value)
		})
	}
}
