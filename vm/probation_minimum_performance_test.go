package vm

import (
	"encoding/json"
	"fmt"
	"runtime"
	"testing"
	"time"

	"dex/keys"
	"dex/liveness"
	"dex/protocol"
)

func TestProductionProbationMinimumRealStateViewCost(t *testing.T) {
	for _, n := range []int{20, 255, 256, 257, 10000} {
		for _, minimum := range []uint64{0, protocol.ProductionMinerProbationBlocks} {
			t.Run(fmt.Sprintf("N%d/min%d", n, minimum), func(t *testing.T) {
				f := newProbationTimingFixture(t, n)
				seed, _ := f.view(t, false)
				for i := 0; i < n; i++ {
					info := f.tracker.GetMinerByAddress(fmt.Sprintf("miner-%05d", i))
					info.State = liveness.StateProbation
					info.JoinHeight = 1
					info.OfflineSinceHeight = 0
					raw, _ := json.Marshal(info)
					seed.Set(keys.KeyLivenessMiner(uint32(i)), raw)
				}
				raw, _ := json.Marshal(&liveness.GlobalInfo{NextIndex: uint32(n), ProbationCnt: n, WindowSize: f.tracker.GetWindowSize(), LastProcessedHeight: 1})
				seed.Set(keys.KeyLivenessGlobal(), raw)
				f.commit(t, 1, seed)
				f.tracker = liveness.NewTracker(liveness.DefaultConfig())
				f.tracker.SetStore(f.manager)
				f.tracker.SetProbationMinBlocks(minimum)
				var elapsed time.Duration
				var allocBytes uint64
				var counterWrites, pages int
				for lo := 0; lo < n; lo += 256 {
					hi := lo + 256
					if hi > n {
						hi = n
					}
					indices := make([]uint32, hi-lo)
					for i := range indices {
						indices[i] = uint32(lo + i)
					}
					sv, c := f.view(t, true)
					var before, after runtime.MemStats
					runtime.ReadMemStats(&before)
					start := time.Now()
					f.tracker.ProcessBlockWithOnlineReporter(sv, uint64(2+pages), "reporter", indices, nil, indices)
					elapsed += time.Since(start)
					runtime.ReadMemStats(&after)
					allocBytes += after.TotalAlloc - before.TotalAlloc
					if c.gets != 0 || c.batches != 0 || c.scans != 0 || c.sets != len(indices)+2 || c.dels != 0 {
						t.Fatalf("changed work/IO: %+v", c)
					}
					for _, index := range indices {
						if f.tracker.GetSampleCountForTest(index) != 1 {
							t.Fatalf("missed index %d", index)
						}
					}
					f.commit(t, uint64(2+pages), sv)
					counterWrites += len(indices)
					pages++
				}
				if f.tracker.GetActiveCount() != 0 {
					t.Fatal("one observation promoted a candidate")
				}
				t.Logf("N=%d minimum=%d pages=%d counterWrites=%d reads=0 scans=0 elapsed=%s allocBytes=%d", n, minimum, pages, counterWrites, elapsed, allocBytes)
			})
		}
	}
}
