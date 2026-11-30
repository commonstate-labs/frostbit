package rent

import (
	"dex/keys"
	"dex/pb"
	"fmt"
	"math/big"
	"sync/atomic"
	"testing"

	"google.golang.org/protobuf/proto"
)

type countingBatchStore struct {
	data         memStore
	getManyCalls int
	getManyKeys  int
	setOps       map[string]int
	delOps       map[string]int
	getCalls     atomic.Int64
	scanCalls    atomic.Int64
}

func newCountingBatchStore() *countingBatchStore {
	return &countingBatchStore{
		data:   memStore{},
		setOps: make(map[string]int),
		delOps: make(map[string]int),
	}
}

func (s *countingBatchStore) Get(key string) ([]byte, bool, error) {
	s.getCalls.Add(1)
	return s.data.Get(key)
}

func (s *countingBatchStore) GetMany(ks []string) (map[string][]byte, error) {
	s.getManyCalls++
	s.getManyKeys += len(ks)
	return s.data.GetMany(ks)
}

func (s *countingBatchStore) Scan(prefix string, limit int) (map[string][]byte, error) {
	s.scanCalls.Add(1)
	return s.data.Scan(prefix, limit)
}

func (s *countingBatchStore) Set(key string, value []byte) {
	s.setOps[key]++
	s.data.Set(key, value)
}

func (s *countingBatchStore) Del(key string) {
	s.delOps[key]++
	s.data.Del(key)
}

func testAddr(i int) string {
	return fmt.Sprintf("0x00000000000000000000000000000000%08x", i+1)
}

func TestA3FastExemptBoundaryAndNegativeControls(t *testing.T) {
	                                                                                             
	t.Run("multi_bucket_exempt_fastpath", func(t *testing.T) {
		store := newCountingBatchStore()
		owner := testAddr(1)
		raw, _ := proto.Marshal(&pb.TokenBalanceRecord{
			Address: owner, Token: FeeToken,
			Balance: &pb.TokenBalance{
				Balance:            "200000000",
				MinerLockedBalance: "300000000",
				OrderFrozenBalance: "500000000",
			},
		})
		store.data[keys.KeyBalance(owner, FeeToken)] = raw
		rt := NewRuntime(store)
		if err := rt.ProcessBlock(10, []string{owner}); err != nil {
			t.Fatal(err)
		}
		st := rt.LastStats()
		if st.ExemptAccounts != 1 || st.WrittenStates != 0 || st.UnchangedStates != 1 || st.PrefetchedMarkerKeys != 0 {
			t.Fatalf("unexpected stats: %+v", st)
		}
		if store.delOps[keys.KeyRentState(owner)] != 0 || store.setOps[keys.KeyRentState(owner)] != 0 {
			t.Fatalf("must not write or delete RentState for clean exempt account")
		}
	})

	                                                                                                                                 
	t.Run("existing_rent_state_must_not_be_pruned", func(t *testing.T) {
		store := newCountingBatchStore()
		owner := testAddr(2)
		writeTestBalance(t, store.data, owner, FeeToken, "1000010000")
		testRentState(t, store.data, owner, 1, 50, "1000")
		rt := NewRuntime(store)
		if err := rt.ProcessBlock(10, []string{owner}); err != nil {
			t.Fatal(err)
		}
		if _, exists := store.data[keys.KeyRentState(owner)]; exists {
			t.Fatal("expected old RentState to be cleared")
		}
		if _, exists := store.data[keys.KeyRentExpiry(50, owner)]; exists {
			t.Fatal("expected old rent_expiry_ to be cleared")
		}
	})

	                                                                                            
	t.Run("empty_dirty_rent_state_is_deleted", func(t *testing.T) {
		store := newCountingBatchStore()
		owner := testAddr(3)
		writeTestBalance(t, store.data, owner, FeeToken, DefaultRentExemptMinRaw)
		store.data[keys.KeyRentState(owner)] = []byte{}
		rt := NewRuntime(store)
		if err := rt.ProcessBlock(10, []string{owner}); err != nil {
			t.Fatal(err)
		}
		if store.delOps[keys.KeyRentState(owner)] != 1 {
			t.Fatalf("expected dirty empty RentState to be deleted once, got %d", store.delOps[keys.KeyRentState(owner)])
		}
	})

	                                                                                                           
	t.Run("orphan_expiry_cleaned_even_when_touched_pruned", func(t *testing.T) {
		store := newCountingBatchStore()
		owner := testAddr(4)
		writeTestBalance(t, store.data, owner, FeeToken, DefaultRentExemptMinRaw)
		expiryKey := keys.KeyRentExpiry(10, owner)
		store.data[expiryKey] = []byte(owner)
		rt := NewRuntime(store)
		if err := rt.ProcessBlock(10, []string{owner}); err != nil {
			t.Fatal(err)
		}
		if _, exists := store.data[expiryKey]; exists {
			t.Fatal("expected orphan rent_expiry_ row to be deleted by dueQueue")
		}
	})

	                                                                                               
	t.Run("low_fb_with_claim_exempts_in_remaining", func(t *testing.T) {
		store := newCountingBatchStore()
		owner := testAddr(5)
		writeTestBalance(t, store.data, owner, FeeToken, "100")
		if err := SetClaim(store.data, owner, FeeToken, "pos", "p1", big.NewInt(1_000_000_000)); err != nil {
			t.Fatal(err)
		}
		rt := NewRuntime(store)
		if err := rt.ProcessBlock(10, []string{owner}); err != nil {
			t.Fatal(err)
		}
		if rt.LastStats().ExemptAccounts != 1 {
			t.Fatalf("expected claim-backed account to be exempt, stats=%+v", rt.LastStats())
		}
		if _, exists := store.data[keys.KeyRentState(owner)]; exists {
			t.Fatal("claim-exempt account without prior RentState should not write RentState")
		}
	})

	                                                                                          
	badCases := []struct {
		name string
		raw  []byte
	}{
		{"corrupt_proto", []byte{0xff, 0xff, 0xff, 0x7f}},
		{"nil_balance_payload", func() []byte { b, _ := proto.Marshal(&pb.TokenBalanceRecord{Address: testAddr(6), Token: FeeToken}); return b }()},
		{"negative_bucket", func() []byte {
			b, _ := proto.Marshal(&pb.TokenBalanceRecord{Address: testAddr(6), Token: FeeToken, Balance: &pb.TokenBalance{Balance: DefaultRentExemptMinRaw, MinerLockedBalance: "-1"}})
			return b
		}()},
		{"non_canonical_leading_zero", func() []byte {
			b, _ := proto.Marshal(&pb.TokenBalanceRecord{Address: testAddr(6), Token: FeeToken, Balance: &pb.TokenBalance{Balance: "01000000000"}})
			return b
		}()},
	}
	for _, tc := range badCases {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			store := newCountingBatchStore()
			owner := testAddr(6)
			store.data[keys.KeyBalance(owner, FeeToken)] = tc.raw
			rt := NewRuntime(store)
			if err := rt.ProcessBlock(10, []string{owner}); err == nil {
				t.Fatalf("%s: expected error, got nil", tc.name)
			}
		})
	}
}

func TestA3ScaleAndBatchBoundaries(t *testing.T) {
	                                                                                       
	                                                                                 
	for _, n := range []int{63, 64, 65, 127, 128, 129, 1023, 1024, 1025} {
		t.Run(fmt.Sprintf("mixed_parity_%d", n), func(t *testing.T) {
			storeBatch := newCountingBatchStore()
			storeRef := memStore{}
			owners := make([]string, n)
			for i := 0; i < n; i++ {
				owner := testAddr(1000 + i)
				owners[i] = owner
				if i%3 == 0 {
					               
					writeTestBalance(t, storeBatch.data, owner, FeeToken, DefaultRentExemptMinRaw)
					writeTestBalance(t, storeRef, owner, FeeToken, DefaultRentExemptMinRaw)
				} else if i%3 == 1 {
					                                              
					writeTestBalance(t, storeBatch.data, owner, FeeToken, "50000")
					writeTestBalance(t, storeRef, owner, FeeToken, "50000")
				} else {
					                                                                  
					writeTestBalance(t, storeBatch.data, owner, FeeToken, DefaultRentExemptMinRaw)
					writeTestBalance(t, storeRef, owner, FeeToken, DefaultRentExemptMinRaw)
					testRentState(t, storeBatch.data, owner, 1, 200, "1000")
					testRentState(t, storeRef, owner, 1, 200, "1000")
				}
			}

			rtBatch := NewRuntime(storeBatch)
			if err := rtBatch.ProcessBlock(10, owners); err != nil {
				t.Fatalf("ProcessBlock(n=%d): %v", n, err)
			}

			                                                                
			rtRef := NewRuntime(storeRef)
			for _, owner := range owners {
				if _, err := rtRef.SettleRent(owner, 10); err != nil {
					t.Fatalf("ref SettleRent(%s): %v", owner, err)
				}
			}

			                                                 
			if len(storeBatch.data) != len(storeRef) {
				t.Fatalf("n=%d KV count mismatch: batch=%d ref=%d", n, len(storeBatch.data), len(storeRef))
			}
			for k, wantV := range storeRef {
				gotV, ok := storeBatch.data[k]
				if !ok || string(gotV) != string(wantV) {
					t.Fatalf("n=%d key %s mismatch: got=%q want=%q", n, k, string(gotV), string(wantV))
				}
			}
		})
	}

	                                                                          
	t.Run("scale_5000_all_exempt", func(t *testing.T) {
		const total = 5000
		store := newCountingBatchStore()
		owners := make([]string, total)
		for i := 0; i < total; i++ {
			owner := testAddr(100000 + i)
			owners[i] = owner
			writeTestBalance(t, store.data, owner, FeeToken, DefaultRentExemptMinRaw)
		}
		rt := NewRuntime(store)
		if err := rt.ProcessBlock(57, owners); err != nil {
			t.Fatal(err)
		}
		st := rt.LastStats()
		if st.ExemptAccounts != total || st.WrittenStates != 0 || st.UnchangedStates != total {
			t.Fatalf("unexpected stats: %+v", st)
		}
		if st.PrefetchedMarkerKeys != 0 {
			t.Fatalf("expected 0 marker prefetch keys, got %d", st.PrefetchedMarkerKeys)
		}
		if store.getManyKeys > 2*total {
			t.Fatalf("GetMany read keys %d exceeded 2*N=%d", store.getManyKeys, 2*total)
		}
		if store.getManyCalls != 5 {                          
			t.Fatalf("expected 5 GetMany batches for 5000 accounts, got %d", store.getManyCalls)
		}
		if len(store.setOps) != 0 || len(store.delOps) != 0 {
			t.Fatalf("expected zero state mutations/tombstones for 5000 clean exempt accounts, got sets=%d dels=%d", len(store.setOps), len(store.delOps))
		}
	})
}
