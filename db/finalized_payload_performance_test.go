package db

import (
	"dex/config"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"fmt"
	"runtime"
	"testing"
	"time"
)

func countArchiveKeys(t *testing.T, mgr *Manager) int {
	t.Helper()
	archiveDB, err := mgr.dbForStorageClass(keys.StorageArchive)
	if err != nil {
		t.Fatal(err)
	}
	iter, err := archiveDB.NewIter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer iter.Close()
	n := 0
	for iter.First(); iter.Valid(); iter.Next() {
		n++
	}
	if err := iter.Error(); err != nil {
		t.Fatal(err)
	}
	return n
}

func archiveWALBytes(t *testing.T, mgr *Manager) uint64 {
	t.Helper()
	archiveDB, err := mgr.dbForStorageClass(keys.StorageArchive)
	if err != nil {
		t.Fatal(err)
	}
	return archiveDB.Metrics().WAL.BytesWritten
}

func TestSaveBlockIndexesEnqueuesOnlyThreeIndexKeys(t *testing.T) {
	mgr, err := NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("idx-ops", 0), config.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	                                                                                          
	mgr.coldWriteQueueChan = make(chan WriteTask, 16)
	mgr.writeQueueChan = make(chan WriteTask, 16)

	blk := makeTestBlockWithTxs(10, "block-idx-only", 256)
	if err := mgr.SaveBlockIndexes(blk); err != nil {
		t.Fatal(err)
	}
	if got := len(mgr.writeQueueChan); got != 0 {
		t.Fatalf("hot queue ops = %d, want 0 (all 3 indexes belong to archiveDB)", got)
	}
	if got := len(mgr.coldWriteQueueChan); got != 3 {
		t.Fatalf("cold queue ops = %d, want 3", got)
	}
	gotKeys := make(map[string]bool, 3)
	for i := 0; i < 3; i++ {
		task := <-mgr.coldWriteQueueChan
		if task.Op != OpSet {
			t.Fatalf("unexpected task op: %+v", task)
		}
		gotKeys[string(task.Key)] = true
	}
	for _, want := range []string{
		keys.KeyHeightBlocks(10),
		keys.KeyBlockIDToHeight("block-idx-only"),
		keys.KeyLatestHeight(),
	} {
		if !gotKeys[want] {
			t.Fatalf("missing expected index key %s in %+v", want, gotKeys)
		}
	}
	if gotKeys[keys.KeyBlockData("block-idx-only")] {
		t.Fatal("SaveBlockIndexes must not enqueue duplicate KeyBlockData")
	}
}

func TestFinalizedPayloadWriteAheadAndIndexPerformanceRegression(t *testing.T) {
	txCounts := []int{0, 255, 256, 257, 2000}

	for _, txCount := range txCounts {
		t.Run(fmt.Sprintf("txs_%d", txCount), func(t *testing.T) {
			cfg := config.DefaultConfig()
			block := makeTestBlockWithTxs(10, fmt.Sprintf("block-perf-%d", txCount), txCount)

			                                                                                     
			baseMgr, err := NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("perf-base", 0), cfg)
			if err != nil {
				t.Fatal(err)
			}
			baseMgr.InitWriteQueue(4096, time.Hour)
			defer baseMgr.Close()
			baseWALBefore := archiveWALBytes(t, baseMgr)

			var m0, m1 runtime.MemStats
			runtime.ReadMemStats(&m0)
			baseStart := time.Now()
			if err := baseMgr.SaveBlock(block); err != nil {
				t.Fatal(err)
			}
			baseEnqueueDur := time.Since(baseStart)
			if err := baseMgr.ForceFlush(); err != nil {
				t.Fatal(err)
			}
			baseTotalDur := time.Since(baseStart)
			runtime.ReadMemStats(&m1)
			baseAllocs := m1.Mallocs - m0.Mallocs
			baseWALDelta := archiveWALBytes(t, baseMgr) - baseWALBefore

			                                                                                             
			newMgr, err := NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("perf-optc", 0), cfg)
			if err != nil {
				t.Fatal(err)
			}
			newMgr.InitWriteQueue(4096, time.Hour)
			defer newMgr.Close()
			optWALBefore := archiveWALBytes(t, newMgr)

			var m2, m3 runtime.MemStats
			runtime.ReadMemStats(&m2)
			optStart := time.Now()
			payloadBytes, err := newMgr.PersistFinalizedBlockPayload(block)
			if err != nil {
				t.Fatal(err)
			}
			payloadDur := time.Since(optStart)

			                                                                     
			if got := countArchiveKeys(t, newMgr); got != 1 {
				t.Fatalf("archive keys after PersistFinalizedBlockPayload = %d, want 1 (no premature index keys)", got)
			}
			if _, err := newMgr.GetLatestBlockHeight(); err == nil {
				t.Fatal("KeyLatestHeight must not exist after PersistFinalizedBlockPayload alone")
			}

			idxStart := time.Now()
			if err := newMgr.SaveBlockIndexes(block); err != nil {
				t.Fatal(err)
			}
			idxEnqueueDur := time.Since(idxStart)
			if err := newMgr.ForceFlush(); err != nil {
				t.Fatal(err)
			}
			optTotalDur := time.Since(optStart)
			runtime.ReadMemStats(&m3)
			optAllocs := m3.Mallocs - m2.Mallocs
			optWALDelta := archiveWALBytes(t, newMgr) - optWALBefore

			                                                                                                      
			if got, want := countArchiveKeys(t, newMgr), countArchiveKeys(t, baseMgr); got != want || got != 4 {
				t.Fatalf("archive key count = %d, baseline = %d, want 4", got, want)
			}
			                                                                                                                   
			if optWALDelta > baseWALDelta+512 {
				t.Fatalf("Option C WAL bytes (%d) exceeded 1.0x baseline (%d) + 512B overhead", optWALDelta, baseWALDelta)
			}
			if h, err := newMgr.GetLatestBlockHeight(); err != nil || h != 10 {
				t.Fatalf("GetLatestBlockHeight = (%d, %v), want (10, nil)", h, err)
			}

			t.Logf("[Perf][BlockPersist] txs=%d payloadBytes=%d | baseline(SaveBlock+Flush=%v enqueue=%v walBytes=%d allocs=%d) | optC(PayloadSync=%v IndexEnqueue=%v Total+Flush=%v walBytes=%d allocs=%d)",
				txCount, payloadBytes, baseTotalDur, baseEnqueueDur, baseWALDelta, baseAllocs, payloadDur, idxEnqueueDur, optTotalDur, optWALDelta, optAllocs)
		})
	}
}

func TestPersistFinalizedBlockIndexesSyncLinearity(t *testing.T) {
	for _, k := range []int{1, 3, 16, 64} {
		t.Run(fmt.Sprintf("lag_%d", k), func(t *testing.T) {
			mgr, err := NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("perf-repair", 0), config.DefaultConfig())
			if err != nil {
				t.Fatal(err)
			}
			mgr.InitWriteQueue(4096, time.Hour)
			defer mgr.Close()

			blocks := make([]*pb.Block, 0, k)
			for i := 1; i <= k; i++ {
				blk := makeTestBlockWithTxs(uint64(i), fmt.Sprintf("block-lag-%d", i), 2)
				if _, err := mgr.PersistFinalizedBlockPayload(blk); err != nil {
					t.Fatal(err)
				}
				blocks = append(blocks, blk)
			}
			beforeKeys := countArchiveKeys(t, mgr)
			if beforeKeys != k {
				t.Fatalf("archive keys before repair = %d, want %d", beforeKeys, k)
			}

			var m0, m1 runtime.MemStats
			runtime.ReadMemStats(&m0)
			start := time.Now()
			if err := mgr.PersistFinalizedBlockIndexesSync(blocks, uint64(k)); err != nil {
				t.Fatal(err)
			}
			dur := time.Since(start)
			runtime.ReadMemStats(&m1)

			                                                                                   
			afterKeys := countArchiveKeys(t, mgr)
			wantKeys := k + 2*k + 1
			if afterKeys != wantKeys {
				t.Fatalf("archive keys after repair = %d, want %d", afterKeys, wantKeys)
			}
			if h, err := mgr.GetLatestBlockHeight(); err != nil || h != uint64(k) {
				t.Fatalf("latest height after repair = (%d, %v), want (%d, nil)", h, err, k)
			}
			t.Logf("[Perf][ArchiveTailIndexRepair] lag=%d addedKeys=%d dur=%v allocs=%d",
				k, afterKeys-beforeKeys, dur, m1.Mallocs-m0.Mallocs)
		})
	}
}
