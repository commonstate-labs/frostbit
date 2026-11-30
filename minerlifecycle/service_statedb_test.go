package minerlifecycle

import (
	"dex/assetid"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"dex/db"
	"dex/interfaces"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
)

func TestServiceRealStateDBBalanceAndConcurrentStatus(t *testing.T) {
	manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("miner-status-balance", 0))
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	live, _ := json.Marshal(liveness.MinerInfo{Address: testAddress, Index: 20, State: liveness.StateFrozen, ExitHeight: 100})
	_, err = manager.SyncFinalizedStateUpdatesForBlock(201, "block-201", []interface{}{
		stateOp{key: keys.KeyAccount(testAddress), value: packed(t, &pb.Account{Address: testAddress, Index: 20, Nonce: 7})},
		stateOp{key: keys.KeyBalance(testAddress, assetid.FB), value: packed(t, &pb.TokenBalanceRecord{Address: testAddress, Token: assetid.FB, Balance: &pb.TokenBalance{Balance: "10000", MinerLockedBalance: "3200000000"}})},
		stateOp{key: keys.KeyMinerExitRecord(testAddress), value: packed(t, &pb.MinerExitRecord{MinerAddress: testAddress, ExitHeight: 100, RewardAddress: testAddress})},
		stateOp{key: keys.KeyLivenessMiner(20), value: live},
		stateOp{key: keys.KeyFrostVaultState("ETH", 0), value: packed(t, &pb.FrostVaultState{Chain: "ETH", GroupPubkey: []byte{1}, CommitteeMembers: []string{testAddress}})},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	stake, err := manager.CalcStake(testAddress)
	if err != nil {
		t.Fatal(err)
	}
	var service Service
	var group sync.WaitGroup
	results := make(chan Status, 22)
	for i := 0; i < 22; i++ {
		group.Add(1)
		go func() { defer group.Done(); results <- service.Read(manager, testAddress, "", Options{}) }()
	}
	group.Wait()
	close(results)
	for got := range results {
		if !got.Consistent || got.Account.MinerLocked != stake.String() || got.Account.MinerLocked != "3200000000" || got.Liveness == nil || got.Liveness.State != "frozen" || got.MiningAndCustodyClear || got.Exit.Phase != "exit_pending" {
			t.Fatalf("read-model differs from production balance reader: %+v", got)
		}
	}
}

type stateOp struct {
	key     string
	value   []byte
	deleted bool
}

func (op stateOp) GetKey() string   { return op.key }
func (op stateOp) GetValue() []byte { return op.value }
func (op stateOp) IsDel() bool      { return op.deleted }

type countedStateStore struct {
	*db.Manager
	scans, scanRows, batches, readKeys int
}

func (s *countedStateStore) ScanKVWithLimitOrderedAfter(prefix, after string, limit int, reverse bool) ([]interfaces.KVPair, error) {
	s.scans++
	result, err := s.Manager.ScanKVWithLimitOrderedAfter(prefix, after, limit, reverse)
	s.scanRows += len(result)
	return result, err
}
func (s *countedStateStore) GetKVs(keys []string) (map[string][]byte, error) {
	s.batches++
	s.readKeys += len(keys)
	return s.Manager.GetKVs(keys)
}

                                                                             
                                                                            
func TestServiceRealStateDBPagingAndSharedCustody(t *testing.T) {
	for _, n := range []int{ScanPageSize - 1, ScanPageSize, ScanPageSize + 1, 1025} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("miner-status", 0))
			if err != nil {
				t.Fatal(err)
			}
			defer manager.Close()
			var initial, tombstones []interface{}
			for i := 0; i < n*2; i++ {
				key := keys.KeyFrostVaultState("ETH", uint32(i))
				initial = append(initial, stateOp{key: key, value: packed(t, &pb.FrostVaultState{Chain: "ETH", VaultId: uint32(i), GroupPubkey: []byte{1}, CommitteeMembers: []string{otherAddress}})})
				if i%2 == 0 {
					tombstones = append(tombstones, stateOp{key: key, deleted: true})
				}
			}
			                                                                        
			                                                             
			for i := 0; i < n; i++ {
				key := keys.KeyFrostVaultTransition("ETH", uint32(i), 2)
				initial = append(initial, stateOp{key: key, value: packed(t, &pb.VaultTransitionState{Chain: "ETH", VaultId: uint32(i), EpochId: 2, DkgStatus: "KEY_READY", Lifecycle: "DRAINING", OldCommitteeMembers: []string{otherAddress}})}, stateOp{key: keys.KeyFrostVaultTransitionActive("ETH", uint32(i), 2), value: []byte(key)})
			}
			var addresses []string
			for i := 0; i < 22; i++ {
				address := fmt.Sprintf("0x%040x", i+100)
				addresses = append(addresses, address)
				initial = append(initial, stateOp{key: keys.KeyAccount(address), value: packed(t, &pb.Account{Address: address})})
			}
			for i := 0; i < 10000; i++ {
				address := fmt.Sprintf("0x%040x", i+100000)
				initial = append(initial, stateOp{key: keys.KeyAccount(address), value: packed(t, &pb.Account{Address: address})})
			}
			if _, err := manager.SyncFinalizedStateUpdatesForBlock(1, "block-1", initial, false); err != nil {
				t.Fatal(err)
			}
			if _, err := manager.SyncFinalizedStateUpdatesForBlock(2, "block-2", tombstones, false); err != nil {
				t.Fatal(err)
			}
			store := &countedStateStore{Manager: manager}
			var service Service
			beforeRoot := string(manager.GetStateFingerprint())
			started := time.Now()
			for _, address := range addresses {
				got := service.Read(store, address, "", Options{Accepted: func() (string, uint64) { return "block-2", 2 }})
				if !got.Consistent || !got.MiningAndCustodyClear {
					t.Fatalf("status: %+v", got)
				}
			}
			sharedDuration := time.Since(started)
			wantScans := 2*(n/ScanPageSize+1) + 1                                   
			if store.scans != wantScans || store.scanRows != 2*n || store.batches != 1+22*2 || store.readKeys != n+22*5 {
				t.Fatalf("n=%d scans=%d/%d rows=%d batches=%d keys=%d", n, store.scans, wantScans, store.scanRows, store.batches, store.readKeys)
			}
			sharedScans := store.scans
			if beforeRoot != string(manager.GetStateFingerprint()) {
				t.Fatal("read-only status changed StateDB root")
			}
			                                                                    
			                                                                   
			store.scans, store.scanRows, store.batches, store.readKeys = 0, 0, 0, 0
			started = time.Now()
			for _, address := range addresses {
				var uncached Service
				if got := uncached.Read(store, address, "", Options{}); !got.Consistent {
					t.Fatal(got)
				}
			}
			if store.scans != wantScans*22 {
				t.Fatalf("uncached baseline scan count=%d", store.scans)
			}
			t.Logf("live_vaults=%d transitions=%d tombstones=%d unrelated_accounts=10000 addresses=22; shared scans=%d rows=%d duration=%s; uncached scans=%d duration=%s; writes=0 root unchanged", n, n, n, sharedScans, 2*n, sharedDuration, store.scans, time.Since(started))
		})
	}
}
