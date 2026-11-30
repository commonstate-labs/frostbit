package minerlifecycle

import (
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dex/db"
	"dex/interfaces"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
)

type countedExitStore struct {
	*db.Manager
	exitScans, exitRows, otherScans, batches, readKeys atomic.Int64
	                                                                           
	                                                                       
	                                                            
	skipExitScan bool
}

func (s *countedExitStore) ScanKVWithLimitOrderedAfter(prefix, after string, limit int, reverse bool) ([]interfaces.KVPair, error) {
	if prefix == keys.KeyMinerExitPrefix() {
		if s.skipExitScan {
			return nil, nil
		}
		s.exitScans.Add(1)
	} else {
		if prefix != keys.KeyFrostVaultStatePrefix() && prefix != keys.KeyFrostVaultTransitionActivePrefix() {
			return nil, fmt.Errorf("unexpected broad scan: %s", prefix)
		}
		s.otherScans.Add(1)
	}
	rows, err := s.Manager.ScanKVWithLimitOrderedAfter(prefix, after, limit, reverse)
	if prefix == keys.KeyMinerExitPrefix() {
		s.exitRows.Add(int64(len(rows)))
	}
	return rows, err
}

func (s *countedExitStore) GetKVs(names []string) (map[string][]byte, error) {
	s.batches.Add(1)
	s.readKeys.Add(int64(len(names)))
	return s.Manager.GetKVs(names)
}

                                                                              
                                                                           
                                                  
func TestServiceExitingCountRealStateDBPagingAndReuse(t *testing.T) {
	for _, n := range []int{19, 20, 21, 255, 256, 257, 1025} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("exiting-count", 0))
			if err != nil {
				t.Fatal(err)
			}
			defer manager.Close()
			var initial, tombstones []interface{}
			var lastExit string
			for i := 0; i < n*2; i++ {
				address := fmt.Sprintf("0x%040x", i+10000)
				key := keys.KeyMinerExitRecord(address)
				initial = append(initial, stateOp{key: key, value: packed(t, &pb.MinerExitRecord{MinerAddress: address, ExitHeight: 1, RewardAddress: address})})
				if i%2 == 0 {
					tombstones = append(tombstones, stateOp{key: key, deleted: true})
				} else {
					lastExit = key
				}
			}
			var addresses []string
			for i := 0; i < 22; i++ {
				address := fmt.Sprintf("0x%040x", 100+i)
				addresses = append(addresses, address)
				initial = append(initial, stateOp{key: keys.KeyAccount(address), value: packed(t, &pb.Account{Address: address})})
			}
			for i := 0; i < 10000; i++ {
				address := fmt.Sprintf("0x%040x", i+100000)
				initial = append(initial, stateOp{key: keys.KeyAccount(address), value: packed(t, &pb.Account{Address: address})})
			}
			network, _ := json.Marshal(liveness.GlobalInfo{ActiveCount: 22, LastProcessedHeight: 2})
			tombstones = append(tombstones, stateOp{key: keys.KeyLivenessGlobal(), value: network})
			if _, err := manager.SyncFinalizedStateUpdatesForBlock(1, "block-1", initial, false); err != nil {
				t.Fatal(err)
			}
			if _, err := manager.SyncFinalizedStateUpdatesForBlock(2, "block-2", tombstones, false); err != nil {
				t.Fatal(err)
			}
			root := string(manager.GetStateFingerprint())
			baselineStore := &countedExitStore{Manager: manager, skipExitScan: true}
			var baselineService Service
			started := time.Now()
			for _, address := range addresses {
				requireExitingCount(t, baselineService.Read(baselineStore, address, "", Options{}), 0)
			}
			baselineDuration := time.Since(started)
			store := &countedExitStore{Manager: manager}
			var service Service
			started = time.Now()
			for _, address := range addresses {
				requireExitingCount(t, service.Read(store, address, "", Options{}), n)
			}
			sharedDuration := time.Since(started)
			wantScans := int64(n/ScanPageSize + 1)
			if store.exitScans.Load() != wantScans || store.exitRows.Load() != int64(n) || store.otherScans.Load() != 2 || store.batches.Load() != 44 || store.readKeys.Load() != 110 {
				t.Fatalf("exits=%d scans=%d rows=%d otherScans=%d batches=%d keys=%d", n, store.exitScans.Load(), store.exitRows.Load(), store.otherScans.Load(), store.batches.Load(), store.readKeys.Load())
			}
			if baselineStore.otherScans.Load() != store.otherScans.Load() || baselineStore.batches.Load() != store.batches.Load() || baselineStore.readKeys.Load() != store.readKeys.Load() {
				t.Fatal("exit count amplified existing custody or per-account work")
			}
			if root != string(manager.GetStateFingerprint()) {
				t.Fatal("read-only projection changed StateDB root")
			}
			t.Logf("live exits=%d tombstones=%d unrelated accounts=10000 queried addresses=22; no-exit-scan control: scans=2 rows=0 duration=%s; with exits: scans=%d rows=%d duration=%s; both batches=44 point keys=110; writes=0, root unchanged", n, n, baselineDuration, 2+wantScans, n, sharedDuration)
			                                                                       
			network, _ = json.Marshal(liveness.GlobalInfo{ActiveCount: 22, LastProcessedHeight: 3})
			if _, err := manager.SyncFinalizedStateUpdatesForBlock(3, "block-3", []interface{}{stateOp{key: lastExit, deleted: true}, stateOp{key: keys.KeyLivenessGlobal(), value: network}}, false); err != nil {
				t.Fatal(err)
			}
			requireExitingCount(t, service.Read(store, addresses[0], "", Options{}), n-1)
		})
	}
}

func TestServiceExitingCountConcurrentProjection(t *testing.T) {
	manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("exiting-concurrent", 0))
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	network, _ := json.Marshal(liveness.GlobalInfo{LastProcessedHeight: 200})
	var writes []interface{}
	writes = append(writes, stateOp{key: keys.KeyLivenessGlobal(), value: network})
	for i := 0; i < 257; i++ {
		address := fmt.Sprintf("0x%040x", 10000+i)
		writes = append(writes, stateOp{key: keys.KeyMinerExitRecord(address), value: packed(t, &pb.MinerExitRecord{MinerAddress: address, ExitHeight: 1})})
	}
	if _, err := manager.SyncFinalizedStateUpdatesForBlock(200, "block-200", writes, false); err != nil {
		t.Fatal(err)
	}
	store := &countedExitStore{Manager: manager}
	var service Service
	var group sync.WaitGroup
	results := make(chan Status, 22)
	for i := 0; i < 22; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			results <- service.Read(store, fmt.Sprintf("0x%040x", i+100), "", Options{})
		}(i)
	}
	group.Wait()
	close(results)
	for got := range results {
		requireExitingCount(t, got, 257)
	}
	if store.exitScans.Load() != 2 || store.exitRows.Load() != 257 || store.otherScans.Load() != 2 {
		t.Fatalf("concurrent queries repeated projection: exit scans=%d rows=%d other scans=%d", store.exitScans.Load(), store.exitRows.Load(), store.otherScans.Load())
	}
}
