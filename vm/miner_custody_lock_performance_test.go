package vm

import (
	"fmt"
	"testing"
	"time"

	"dex/keys"
	"dex/pb"
)

func TestMinerCustodyLockRealStateViewBounds(t *testing.T) {
	for _, n := range []int{20, 255, 256, 257, 10000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			f := newCustodyTimingFixture(t, n)
			seed, _ := f.view(t, false)
			members := make([]string, n)
			for i := range members {
				members[i] = fmt.Sprintf("0x%040x", i+1)
				seedCustodyLockExit(t, seed, members[i])
			}
			                                                                  
			                                                                       
			vault := custodyLockVault(members[0], "btc")
			vault.CommitteeMembers = members
			putMigrationProto(t, seed, keys.KeyFrostVaultState("btc", 0), vault)
			f.commit(t, 1, seed)
			view, c := f.view(t, true)
			started := time.Now()
			if err := (&Executor{}).processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: 101}}, view); err != nil {
				t.Fatal(err)
			}
			elapsed := time.Since(started)
			if c.scans != 3 || c.prefixes[keys.KeyFrostVaultStatePrefix()] != 1 || c.prefixes[keys.KeyFrostVaultTransitionActivePrefix()] != 1 || c.prefixes[keys.KeyMinerExitPrefix()] != 1 {
				t.Fatalf("per-miner repeated custody scans: %+v", c)
			}
			if c.gets != 0 || c.batches != 0 || c.sets != 0 || c.dels != 0 {
				t.Fatalf("protected batch touched account/counter state: %+v", c)
			}
			t.Logf("N=%d scans=3 vaultScans=1 vaultRows=6 accountReads=0 writes=0 elapsed=%s", n, elapsed)
			for _, member := range members {
				assertCustodyLock(t, view, member, true)
			}
		})
	}
}

func TestMinerCustodyLockRealOverlayCompletedHandover(t *testing.T) {
	f := newCustodyTimingFixture(t, 20)
	seed, _ := f.view(t, false)
	hot := "0x0000000000000000000000000000000000000001"
	seedCustodyLockExit(t, seed, hot)
	putMigrationProto(t, seed, keys.KeyFrostVaultState("btc", 0), custodyLockVault(hot, "btc"))
	                                                                        
	extra := custodyLockVault(hot, "eth")
	extra.VaultId = 99
	putMigrationProto(t, seed, keys.KeyFrostVaultState("eth", 99), extra)
	f.commit(t, 1, seed)
	view, _ := f.view(t, true)
	view.Del(keys.KeyFrostVaultState("eth", 99))
	replacement := custodyLockVault("replacement", "btc")
	replacement.KeyEpoch = 2
	putMigrationProto(t, view, keys.KeyFrostVaultState("btc", 0), replacement)
	if err := (&Executor{}).processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: 101}}, view); err != nil {
		t.Fatal(err)
	}
	assertCustodyLock(t, view, hot, false)
	f.commit(t, 101, view)
	if len(f.manager.GetStateFingerprint()) != 32 {
		t.Fatal("missing committed state root")
	}
}

func TestMinerCustodyLockGuardBaselineCost(t *testing.T) {
	f := newCustodyTimingFixture(t, 10000)                                        
	for _, fixed := range []bool{false, true} {
		var elapsed time.Duration
		for i := 0; i < 100; i++ {
			view, c := f.view(t, true)
			started := time.Now()
			var members map[string]struct{}
			var err error
			if fixed {
				members, err = minerCustodyProtectedMembers(view)
			} else {
				members, err = pendingHandoverMembers(view)
			}
			elapsed += time.Since(started)
			if err != nil {
				t.Fatal(err)
			}
			wantScans, wantMembers, wantRows := 1, 0, 0
			if fixed {
				wantScans, wantMembers, wantRows = 2, 100, 6
			}
			if c.scans != wantScans || c.scanRows != wantRows || len(members) != wantMembers || c.gets != 0 || c.batches != 0 || c.sets != 0 || c.dels != 0 {
				t.Fatalf("fixed=%v members=%d IO=%+v", fixed, len(members), c)
			}
		}
		t.Logf("guard fixed=%v N=10000 K=100 vaults=6 iterations=100 mean=%s", fixed, elapsed/100)
	}
}
