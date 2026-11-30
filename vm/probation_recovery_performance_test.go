package vm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"testing"
	"time"

	"dex/keys"
	"dex/liveness"
	"dex/protocol"
)

                                                                            
                                                                             
                                                                             
                         
func newProbationTimingFixture(t *testing.T, n int) *custodyTimingFixture {
	t.Helper()
	f := newCustodyTimingFixture(t, n)
	                                                                           
	                                                                      
	cfg := liveness.DefaultConfig()
	w := cfg.MinSamples * n * cfg.SafetyMultiplier / (cfg.BetaRounds * cfg.K)
	if w < cfg.WindowFloor {
		w = cfg.WindowFloor
	}
	if w > cfg.WindowCeil {
		w = cfg.WindowCeil
	}
	raw, err := f.manager.Get(keys.KeyLivenessGlobal())
	if err != nil {
		t.Fatal(err)
	}
	var global liveness.GlobalInfo
	if err := json.Unmarshal(raw, &global); err != nil {
		t.Fatal(err)
	}
	global.WindowSize = w
	raw, err = json.Marshal(global)
	if err != nil {
		t.Fatal(err)
	}
	sv, _ := f.view(t, false)
	sv.Set(keys.KeyLivenessGlobal(), raw)
	f.commit(t, 1, sv)
	f.tracker = liveness.NewTracker(cfg)
	f.tracker.SetStore(f.manager)
	return f
}

func TestProbationRecoveryRealStateRootAfterUnregister(t *testing.T) {
	a := newProbationTimingFixture(t, 3000)
	b := newProbationTimingFixture(t, 3000)
	var target uint32
	for _, f := range []*custodyTimingFixture{a, b} {
		sv, _ := f.view(t, true)
		idx, err := f.tracker.RegisterMinerAtHeight(sv, "departing-probation", protocol.MinMinerStakeRaw, 1)
		if err != nil {
			t.Fatal(err)
		}
		target = idx
		f.commit(t, 1, sv)
		for _, h := range []uint64{90, 91} {
			sv, _ = f.view(t, true)
			f.tracker.ProcessBlockWithOnlineReporter(sv, h, "miner-00000", []uint32{idx}, nil, []uint32{idx})
			f.commit(t, h, sv)
		}
		sv, _ = f.view(t, true)
		if err := f.tracker.RemoveMiner(sv, "departing-probation", 100); err != nil {
			t.Fatal(err)
		}
		f.tracker.ProcessBlockWithOnlineReporter(sv, 100, "miner-00001", nil, nil, nil)
		f.commit(t, 100, sv)
		sv, _ = f.view(t, true)
		if err := f.tracker.UnregisterMiner(sv, "departing-probation"); err != nil {
			t.Fatal(err)
		}
		f.tracker.ProcessBlockWithOnlineReporter(sv, 200, "miner-00002", nil, nil, nil)
		f.commit(t, 200, sv)
		if f.tracker.GetWindowSize() != 200 {
			t.Fatalf("window=%d, want 200", f.tracker.GetWindowSize())
		}
	}
	if !bytes.Equal(a.manager.GetStateFingerprint(), b.manager.GetStateFingerprint()) {
		t.Fatal("initial roots differ")
	}
	                                                                          
	b.tracker = liveness.NewTracker(liveness.DefaultConfig())
	b.tracker.SetStore(b.manager)
	if got := b.tracker.GetSampleCountForTest(target); got != 0 {
		t.Errorf("reload resurrected removed counter: %d", got)
	}
	for _, h := range []uint64{289, 290, 291, 300} {
		av, ac := a.view(t, true)
		bv, bc := b.view(t, true)
		a.tracker.ProcessBlockWithOnlineReporter(av, h, "miner-00000", nil, nil, nil)
		b.tracker.ProcessBlockWithOnlineReporter(bv, h, "miner-00000", nil, nil, nil)
		if !reflect.DeepEqual(av.Diff(), bv.Diff()) {
			t.Errorf("height %d continuous/reload diffs differ", h)
		}
		for _, c := range []*custodyTimingIO{ac, bc} {
			if c.scans != 0 || c.gets != 0 || c.batchKeys != 0 {
				t.Fatalf("tracker performed storage reads: %+v", c)
			}
		}
		a.commit(t, h, av)
		b.commit(t, h, bv)
		if !bytes.Equal(a.manager.GetStateFingerprint(), b.manager.GetStateFingerprint()) {
			t.Fatalf("height %d roots differ", h)
		}
		if raw, err := b.manager.Get(keys.KeyLivenessCounter(target)); err == nil && len(raw) > 0 {
			t.Fatalf("height %d persisted ghost counter: %s", h, raw)
		}
	}
	t.Logf("continuous/reload roots equal through partial/full report expiry: %x", a.manager.GetStateFingerprint())
}

func TestProbationRealStateViewWorkBounds(t *testing.T) {
	for _, n := range []int{20, 255, 256, 257, 10000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			f := newProbationTimingFixture(t, n)
			                                                                  
			                                                                      
			pages := (n + protocol.MaxLivenessReportsPerBlock - 1) / protocol.MaxLivenessReportsPerBlock
			totalCounterWrites, totalReports := 0, 0
			var before, after runtime.MemStats
			var trackerTime time.Duration
			runtime.ReadMemStats(&before)
			started := time.Now()
			for page := 0; page < pages; page++ {
				lo, hi := page*protocol.MaxLivenessReportsPerBlock, (page+1)*protocol.MaxLivenessReportsPerBlock
				if hi > n {
					hi = n
				}
				indices := make([]uint32, hi-lo)
				for j := range indices {
					indices[j] = uint32(lo + j)
				}
				sv, c := f.view(t, true)
				hookStart := time.Now()
				f.tracker.ProcessBlockWithOnlineReporter(sv, uint64(page+2), "miner-00000", indices, nil, indices)
				trackerTime += time.Since(hookStart)
				if c.scans != 0 || c.gets != 0 || c.batchKeys != 0 {
					t.Fatalf("per-target IO: %+v", c)
				}
				                                                                 
				                                                                   
				for _, idx := range indices {
					if f.tracker.GetSampleCountForTest(idx) != 1 {
						t.Fatalf("missing target %d", idx)
					}
				}
				if c.sets-c.minerWrites != len(indices)+2 {
					t.Fatalf("unexpected writes: targets=%d %+v", len(indices), c)
				}
				totalCounterWrites += len(indices)
				totalReports++
				                                                            
				                                                                 
				f.commit(t, uint64(page+2), sv)
			}
			runtime.ReadMemStats(&after)
			t.Logf("N=%d reportPages=%d counterWrites=%d trackerReads=0 trackerScans=0 elapsed=%s trackerTime=%s allocs=%d allocatedBytes=%d", n, totalReports, totalCounterWrites, time.Since(started), trackerTime, after.Mallocs-before.Mallocs, after.TotalAlloc-before.TotalAlloc)
			for i := 0; i < n; i++ {
				if f.tracker.GetSampleCountForTest(uint32(i)) != 1 {
					t.Fatalf("target %d was omitted or lost before its actual window expired", i)
				}
			}
			                                                                    
			addresses := make([]string, n)
			for i := range addresses {
				addresses[i] = fmt.Sprintf("miner-%05d", i)
			}
			sv, c := f.view(t, true)
			for _, address := range addresses {
				if err := f.tracker.RemoveMiner(sv, address, 100); err != nil {
					t.Fatal(err)
				}
			}
			c.reset()
			started = time.Now()
			if err := f.tracker.UnregisterMinersBatch(sv, addresses); err != nil {
				t.Fatal(err)
			}
			if c.gets != 0 || c.scans != 0 || c.batchKeys != 0 || c.sets != 1 || c.dels != 2*n {
				t.Fatalf("unregister IO grew beyond batch: %+v", c)
			}
			t.Logf("unregister N=%d sets=%d deletes=%d reads=0 scans=0 elapsed=%s", n, c.sets, c.dels, time.Since(started))
		})
	}
}

func TestProbationLocal20IndependentStateViews(t *testing.T) {
	f := newProbationTimingFixture(t, 20)
	seed, _ := f.view(t, true)
	idx, err := f.tracker.RegisterMinerAtHeight(seed, "new-probation", protocol.MinMinerStakeRaw, 1)
	if err != nil {
		t.Fatal(err)
	}
	f.commit(t, 1, seed)
	trackers := make([]*liveness.Tracker, 20)
	for i := range trackers {
		trackers[i] = liveness.NewTracker(liveness.DefaultConfig())
		trackers[i].SetStore(f.manager)
	}
	for h := uint64(2); h <= 21; h++ {
		var samples, online []uint32
		if h >= 12 {
			samples = []uint32{idx}
		}
		if h >= 14 {
			online = []uint32{idx}
		}
		var first StateView
		for i, tracker := range trackers {
			sv, c := f.view(t, true)
			tracker.ProcessBlockWithOnlineReporter(sv, h, fmt.Sprintf("miner-%05d", h%3), samples, nil, online)
			if c.gets != 0 || c.scans != 0 || c.batchKeys != 0 {
				t.Fatalf("node %d performed tracker reads", i)
			}
			if i == 0 {
				first = sv
			} else if !reflect.DeepEqual(first.Diff(), sv.Diff()) {
				t.Fatalf("node %d height %d diff mismatch", i, h)
			}
			want := liveness.StateProbation
			if h == 21 {
				want = liveness.StateActive
			}
			if got := tracker.GetMinerState("new-probation"); got != int(want) {
				t.Fatalf("node %d height %d state=%d want=%d", i, h, got, want)
			}
		}
		f.commit(t, h, first)
		if h == 16 {
			                                                                        
			trackers[19] = liveness.NewTracker(liveness.DefaultConfig())
			trackers[19].SetStore(f.manager)
		}
	}
	t.Log("20 independent trackers/real StateViews: identical final writes, including mid-probation reload; 10 samples/8 explicit positives/3 reporters promote at age W")
}
