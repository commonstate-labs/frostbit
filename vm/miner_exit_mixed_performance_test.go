package vm

import (
	"bytes"
	"dex/assetid"
	"errors"
	"fmt"
	"math/big"
	"os"
	"reflect"
	"runtime"
	"testing"
	"time"

	"dex/keys"
	"dex/liveness"
	"dex/pb"
	"dex/protocol"
)

type mixedExitFixture struct {
	base          *custodyTimingFixture
	hots, rewards []string
	principals    []uint64
	shared        string
	eligible      int
}

                                                                           
                                                                            
type mixedExitView struct {
	*custodyTimingView
	failAt, allocations int
}

func (s *mixedExitView) NextUserActivitySeq(prefix string) (uint32, error) {
	s.allocations++
	if s.failAt != 0 && s.allocations == s.failAt {
		return 0, errors.New("injected late activity reservation failure")
	}
	return s.StateView.(userActivitySeqAllocator).NextUserActivitySeq(prefix)
}
func (s *mixedExitView) ActivityObservationEnabled() bool {
	return s.StateView.(interface{ ActivityObservationEnabled() bool }).ActivityObservationEnabled()
}

func newMixedExitFixture(t *testing.T, n int) *mixedExitFixture {
	t.Helper()
	m := newProbationLifecycleDB(t)
	tr := liveness.NewTracker(liveness.DefaultConfig())
	tr.SetStore(m)
	f := &mixedExitFixture{base: &custodyTimingFixture{manager: m, tracker: tr, n: n}, hots: make([]string, n), rewards: make([]string, n), principals: make([]uint64, n), shared: fmt.Sprintf("0x%040x", 1000000)}
	seed := NewStateView(m.Get, m.Scan)
	supply := new(big.Int)
	var protected []string
	seedMinerTestAccount(t, seed, &pb.Account{Address: f.shared}, "10000000000", "0")
	supply.Add(supply, big.NewInt(10000000000))
	for i := range f.hots {
		hot := fmt.Sprintf("0x%040x", i+1)
		f.hots[i] = hot
		reward := hot
		if i%4 == 1 {
			reward = f.shared
		}
		f.rewards[i] = reward
		principal := protocol.MinMinerStakeRaw + uint64(i)
		f.principals[i] = principal
		idx, err := tr.RegisterMinerAtHeight(seed, hot, principal, 0)
		if err != nil {
			t.Fatal(err)
		}
		exitHeight := uint64(1)
		if i%4 == 3 {
			exitHeight = 50
		}
		if err := tr.RemoveMiner(seed, hot, exitHeight); err != nil {
			t.Fatal(err)
		}
		seedMinerTestAccount(t, seed, &pb.Account{Address: hot, Index: uint64(idx), RewardAddress: reward, IsMiner: false}, "10000000000", fmt.Sprint(principal))
		seed.Set(keys.KeyIndexToAccount(uint64(idx)), []byte(keys.KeyAccount(hot)))
		putMigrationProto(t, seed, keys.KeyMinerExitRecord(hot), &pb.MinerExitRecord{MinerAddress: hot, RewardAddress: reward, ExitHeight: exitHeight})
		if i%4 == 0 {
			protected = append(protected, hot)
		} else if i%4 != 3 {
			f.eligible++
		}
		supply.Add(supply, new(big.Int).SetUint64(10000000000+principal))
		                                                                  
		                                                                      
		                                                     
		dust := fmt.Sprintf("0x%040x", 2000000+i)
		seedMinerTestAccount(t, seed, &pb.Account{Address: dust}, "2", "0")
		supply.Add(supply, big.NewInt(2))
	}
	vault := custodyLockVault(protected[0], "btc")
	vault.CommitteeMembers = protected
	putMigrationProto(t, seed, keys.KeyFrostVaultState("btc", 0), vault)
	putMigrationProto(t, seed, keys.KeyToken(assetid.FB), &pb.Token{Address: assetid.FB, TotalSupply: supply.String()})
	commitProbationSeed(t, m, 1, seed)
	                                                                      
	                                                                           
	for i, hot := range f.hots {
		m.EnqueueSet(keys.KeyIndexToAccount(uint64(i)), keys.KeyAccount(hot))
	}
	if err := m.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *mixedExitFixture) view(t *testing.T) (*mixedExitView, *custodyTimingIO) {
	t.Helper()
	v, c := f.base.view(t, false)
	v.StateView.(*overlayStateView).BindActivityObservation(true)
	for i := 0; i+1 < len(f.hots); i += 2 {
		SetBalance(v, fmt.Sprintf("0x%040x", 2000000+i), assetid.FB, &pb.TokenBalance{Balance: "0"})
		SetBalance(v, fmt.Sprintf("0x%040x", 2000001+i), assetid.FB, &pb.TokenBalance{Balance: "4"})
	}
	releaseStateViewHistory(v.StateView)
	c.reset()
	return &mixedExitView{custodyTimingView: v}, c
}

func (f *mixedExitFixture) assertResult(t *testing.T, sv StateView) {
	t.Helper()
	sharedWant := big.NewInt(10000000000)
	for i, hot := range f.hots {
		released := i%4 == 1 || i%4 == 2
		balance := GetBalance(sv, hot, assetid.FB)
		available, locked := "10000000000", fmt.Sprint(f.principals[i])
		if released {
			locked = "0"
			if f.rewards[i] == hot {
				available = fmt.Sprint(10000000000 + f.principals[i])
			} else {
				sharedWant.Add(sharedWant, new(big.Int).SetUint64(f.principals[i]))
			}
		}
		if balance.Balance != available || balance.MinerLockedBalance != locked {
			t.Fatalf("miner %d released=%v balance=%+v want %s/%s", i, released, balance, available, locked)
		}
		for _, key := range []string{keys.KeyMinerExitRecord(hot), keys.KeyLivenessMiner(uint32(i)), keys.KeyIndexToAccount(uint64(i))} {
			if _, exists, err := sv.Get(key); err != nil || exists == released {
				t.Fatalf("miner %d key %s released=%v exists=%v err=%v", i, key, released, exists, err)
			}
		}
		if f.base.tracker.IsRegistered(hot) == released {
			t.Fatalf("miner %d tracker release mismatch", i)
		}
	}
	if got := GetBalance(sv, f.shared, assetid.FB).Balance; got != sharedWant.String() {
		t.Fatalf("shared reward=%s want=%s", got, sharedWant)
	}
}

func TestMinerExitMixedRealStateViewWorkBounds(t *testing.T) {
	for _, n := range []int{20, 255, 256, 257, 10000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			f := newMixedExitFixture(t, n)
			sv, c := f.view(t)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			start := time.Now()
			x := &Executor{LivenessTracker: f.base.tracker}
			if err := x.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: 101}}, sv); err != nil {
				t.Fatal(err)
			}
			elapsed := time.Since(start)
			runtime.ReadMemStats(&after)
			if c.scans != 3 || c.prefixes[keys.KeyMinerExitPrefix()] != 1 || c.prefixes[keys.KeyFrostVaultStatePrefix()] != 1 || c.prefixes[keys.KeyFrostVaultTransitionActivePrefix()] != 1 {
				t.Fatalf("per-exit scans: %+v", c)
			}
			if c.gets != 0 || c.batches > 2 || c.batchKeys > 5*f.eligible+2 || sv.allocations != f.eligible {
				t.Fatalf("read/reservation amplification eligible=%d allocations=%d IO=%+v", f.eligible, sv.allocations, c)
			}
			if c.sets != 2*f.eligible+2 || c.dels != 4*f.eligible {
				t.Fatalf("work omitted/amplified eligible=%d sets=%d dels=%d", f.eligible, c.sets, c.dels)
			}
			t.Logf("N=%d eligible=%d prefixScans=%d GetMany=%d keys=%d sets=%d dels=%d allocations=%d elapsed=%s allocatedBytes=%d", n, f.eligible, c.scans, c.batches, c.batchKeys, c.sets, c.dels, sv.allocations, elapsed, after.TotalAlloc-before.TotalAlloc)
			f.assertResult(t, sv)
			AuditGlobalConservationDiff(sv.Diff(), 101, f.base.manager.Get)
			beforeRetry := sv.Diff()
			if err := x.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: 101}}, sv); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(beforeRetry, sv.Diff()) {
				t.Fatal("retry refunded or deleted twice")
			}
			f.base.commit(t, 101, sv)
			                                                                    
			                                                                  
			for _, op := range sv.Diff() {
				if keys.IsStatefulKey(op.Key) {
					continue
				}
				if op.Del {
					f.base.manager.EnqueueDel(op.Key)
				} else {
					f.base.manager.EnqueueSet(op.Key, string(op.Value))
				}
			}
			if err := f.base.manager.ForceFlush(); err != nil {
				t.Fatal(err)
			}
			root := append([]byte(nil), f.base.manager.GetStateFingerprint()...)
			f.base.tracker.ReloadFromDB()
			check, _ := f.base.view(t, false)
			f.assertResult(t, check)
			if !bytes.Equal(root, f.base.manager.GetStateFingerprint()) {
				t.Fatal("reload changed root")
			}
		})
	}
}

func testMinerExitMixedLateFailure(t *testing.T, pendingReservation bool) {
	for _, failAt := range []int{2, 128} {
		t.Run(fmt.Sprint(failAt), func(t *testing.T) {
			f := newMixedExitFixture(t, 257)
			sv, _ := f.view(t)
			sv.failAt = failAt
			underlying := sv.StateView.(*overlayStateView)
			prefix := keys.KeyUserActivityHeightPrefix(f.shared, 101)
			if seq, err := underlying.NextUserActivitySeq(prefix); err != nil || seq != 0 {
				t.Fatalf("seed reservation: %d %v", seq, err)
			}
			if !pendingReservation {
				                                                              
				                                                        
				writeUserActivity(sv, f.shared, 101, 0, []byte(`{"kind":"EXISTING_ACTIVITY","height":101}`))
			}
			before := sv.Diff()
			root := append([]byte(nil), f.base.manager.GetStateFingerprint()...)
			seqBefore := make(map[string]uint32)
			for k, v := range underlying.activitySeq {
				seqBefore[k] = v
			}
			x := &Executor{LivenessTracker: f.base.tracker}
			err := x.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: 101}}, sv)
			if err == nil || sv.allocations != failAt {
				t.Fatalf("did not hit late reservation %d: count=%d err=%v", failAt, sv.allocations, err)
			}
			if !reflect.DeepEqual(before, sv.Diff()) || !reflect.DeepEqual(seqBefore, underlying.activitySeq) || !bytes.Equal(root, f.base.manager.GetStateFingerprint()) {
				t.Fatalf("failure leaked changes: diffEqual=%v seqBefore=%v seqAfter=%v rootEqual=%v", reflect.DeepEqual(before, sv.Diff()), seqBefore, underlying.activitySeq, bytes.Equal(root, f.base.manager.GetStateFingerprint()))
			}
			for i, hot := range f.hots {
				if !f.base.tracker.IsRegistered(hot) || GetBalance(sv, hot, assetid.FB).MinerLockedBalance != fmt.Sprint(f.principals[i]) {
					t.Fatalf("failure changed miner %d", i)
				}
				for _, key := range []string{keys.KeyMinerExitRecord(hot), keys.KeyIndexToAccount(uint64(i))} {
					if _, exists, err := sv.Get(key); err != nil || !exists {
						t.Fatalf("failure deleted %s", key)
					}
				}
			}
			sv.failAt = 0
			sv.allocations = 0
			if err := x.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: 101}}, sv); err != nil {
				t.Fatal(err)
			}
			f.assertResult(t, sv)
			AuditGlobalConservationDiff(sv.Diff(), 101, f.base.manager.Get)
			if underlying.activitySeq[prefix] != seqBefore[prefix]+64 {
				t.Fatalf("shared reward reservations leaked after retry: %v", underlying.activitySeq[prefix])
			}
			t.Logf("failure reservation=%d rolled back exact diff and allocator state; retry released %d once", failAt, f.eligible)
		})
	}
}

func TestMinerExitMixedRealStateViewLateFailureRollback(t *testing.T) {
	testMinerExitMixedLateFailure(t, false)
}

                                                                            
                                                                            
                                                                             
                                                                              
                                                                  
                                                                              
func TestProbationAllocatorSnapshotPendingReservationCounterexample(t *testing.T) {
	if os.Getenv("DEX_TEST_PROBATION_ALLOCATOR_COUNTEREXAMPLE") != "1" {
		t.Skip("explicit pending-reservation counterexample; production reachability not established")
	}
	testMinerExitMixedLateFailure(t, true)
}
