package minerlifecycle

import (
	"dex/assetid"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"dex/interfaces"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

const testAddress = "0x1111111111111111111111111111111111111111"
const otherAddress = "0x2222222222222222222222222222222222222222"

type testStore struct {
	values                   map[string][]byte
	height                   uint64
	root                     byte
	scans, batches, keysRead int
	fail                     bool
	change                   bool
}

func (s *testStore) GetKVs(keys []string) (map[string][]byte, error) {
	s.batches++
	s.keysRead += len(keys)
	if s.fail {
		return nil, errors.New("unavailable")
	}
	out := map[string][]byte{}
	for _, key := range keys {
		if val, ok := s.values[key]; ok {
			out[key] = val
		}
	}
	return out, nil
}
func (s *testStore) ScanKVWithLimitOrderedAfter(prefix, after string, limit int, reverse bool) ([]interfaces.KVPair, error) {
	s.scans++
	if s.fail {
		return nil, errors.New("unavailable")
	}
	var names []string
	for key := range s.values {
		if strings.HasPrefix(key, prefix) && key > after {
			names = append(names, key)
		}
	}
	sort.Strings(names)
	if len(names) > limit {
		names = names[:limit]
	}
	var result []interfaces.KVPair
	for _, key := range names {
		result = append(result, interfaces.KVPair{Key: key, Value: s.values[key]})
	}
	return result, nil
}
func (s *testStore) GetFinalizedStateHeight() (uint64, bool, error) { return s.height, true, nil }
func (s *testStore) FinalizedStateBlockID(h uint64) (string, bool, error) {
	return fmt.Sprintf("block-%d", h), true, nil
}
func (s *testStore) GetStateFingerprint() []byte {
	if s.change {
		s.root++
	}
	result := make([]byte, 32)
	result[0] = s.root
	return result
}
func packed(t *testing.T, message proto.Message) []byte {
	t.Helper()
	raw, err := proto.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func fixture(t *testing.T, mining bool) *testStore {
	t.Helper()
	s := &testStore{height: 200, root: 1, values: map[string][]byte{}}
	s.values[keys.KeyAccount(testAddress)] = packed(t, &pb.Account{Address: testAddress, IsMiner: mining, Index: 1, Nonce: 4})
	s.values[keys.KeyBalance(testAddress, assetid.FB)] = packed(t, &pb.TokenBalanceRecord{Address: testAddress, Token: assetid.FB, Balance: &pb.TokenBalance{Balance: "10000", MinerLockedBalance: "3200000000"}})
	info := liveness.MinerInfo{Address: testAddress, Index: 1, State: liveness.StateFrozen, ExitHeight: 100}
	if mining {
		info.State = liveness.StateActive
	} else {
		s.values[keys.KeyMinerExitRecord(testAddress)] = packed(t, &pb.MinerExitRecord{MinerAddress: testAddress, ExitHeight: 100, RewardAddress: testAddress})
	}
	s.values[keys.KeyLivenessMiner(1)], _ = json.Marshal(info)
	return s
}

func TestServiceCustodianRemainsProtectedAfterExit(t *testing.T) {
	s := fixture(t, false)
	s.values[keys.KeyFrostVaultState("ETH", 2)] = packed(t, &pb.FrostVaultState{Chain: "ETH", VaultId: 2, KeyEpoch: 3, GroupPubkey: []byte{1}, CommitteeMembers: []string{testAddress}, Status: "RETIRED", NextCommitteeReviewHeight: 150})
	var service Service
	got := service.Read(s, testAddress, "", Options{ChainID: 1})
	if !got.Consistent || !got.Custody.Complete || got.MiningAndCustodyClear || got.Exit.Phase != "exit_pending" || got.Exit.RemainingFreezeBlocks != "0" || len(got.Custody.Duties) != 1 || got.Custody.Duties[0].BlocksExit || !got.Custody.Duties[0].ProtectsStake {
		t.Fatalf("custody status: %+v", got)
	}
	                                                                              
	if len(got.Exit.Blockers) != 1 || got.Exit.Blockers[0].Code != "custody" {
		t.Fatalf("blockers: %+v", got.Exit.Blockers)
	}
}

func TestServiceFreezeBoundaryAndNoRefundClaim(t *testing.T) {
	for _, height := range []uint64{199, 200, 201} {
		t.Run(fmt.Sprint(height), func(t *testing.T) {
			s := fixture(t, false)
			s.height = height
			var service Service
			got := service.Read(s, testAddress, "", Options{})
			if !got.Consistent || !got.MiningAndCustodyClear || got.Exit.EarliestReleaseHeight != "200" {
				t.Fatalf("status: %+v", got)
			}
			want := "0"
			if height == 199 {
				want = "1"
			}
			if got.Exit.RemainingFreezeBlocks != want {
				t.Fatalf("remaining=%s", got.Exit.RemainingFreezeBlocks)
			}
		})
	}
	s := fixture(t, false)
	delete(s.values, keys.KeyMinerExitRecord(testAddress))
	s.values[keys.KeyBalance(testAddress, assetid.FB)] = packed(t, &pb.TokenBalanceRecord{Address: testAddress, Token: assetid.FB, Balance: &pb.TokenBalance{Balance: "1"}})
	var service Service
	got := service.Read(s, testAddress, "", Options{})
	if !got.Consistent || got.Exit.Phase != "not_mining" || !got.MiningAndCustodyClear || got.OtherRolesChecked {
		t.Fatalf("status must not assert refund or other roles: %+v", got)
	}
}

func TestServiceTransitionExitAndStakeProtection(t *testing.T) {
	for _, dkg := range []string{"NOT_STARTED", "COMMITTING", "SHARING", "RESOLVING", "KEY_READY", "FAILED"} {
		t.Run(dkg, func(t *testing.T) {
			s := fixture(t, true)
			transition := &pb.VaultTransitionState{Chain: "ETH", VaultId: 1, EpochId: 2, DkgStatus: dkg, Lifecycle: "DRAINING", OldCommitteeMembers: []string{otherAddress}, NewCommitteeMembers: []string{testAddress}}
			key := keys.KeyFrostVaultTransition("ETH", 1, 2)
			s.values[key] = packed(t, transition)
			s.values[keys.KeyFrostVaultTransitionActive("ETH", 1, 2)] = []byte(key)
			var service Service
			got := service.Read(s, testAddress, "", Options{})
			if !got.Consistent {
				t.Fatalf("status: %+v", got)
			}
			if dkg == "FAILED" {
				if len(got.Custody.Duties) != 0 {
					t.Fatal(got.Custody)
				}
				return
			}
			if len(got.Custody.Duties) != 1 || !got.Custody.Duties[0].BlocksExit || got.Custody.Duties[0].ProtectsStake != (dkg == "KEY_READY") {
				t.Fatal(got.Custody)
			}
		})
	}
}

func TestServiceFailClosed(t *testing.T) {
	cases := map[string]func(*testStore){
		"missing transition": func(s *testStore) {
			s.values[keys.KeyFrostVaultTransitionActive("ETH", 1, 2)] = []byte(keys.KeyFrostVaultTransition("ETH", 1, 2))
		},
		"bad vault": func(s *testStore) { s.values[keys.KeyFrostVaultState("ETH", 1)] = []byte("broken") },
		"key without members": func(s *testStore) {
			s.values[keys.KeyFrostVaultState("ETH", 1)] = packed(t, &pb.FrostVaultState{Chain: "ETH", VaultId: 1, GroupPubkey: []byte{1}})
		},
		"bad balance": func(s *testStore) {
			s.values[keys.KeyBalance(testAddress, assetid.FB)] = packed(t, &pb.TokenBalanceRecord{Address: testAddress, Token: assetid.FB, Balance: &pb.TokenBalance{MinerLockedBalance: "-1"}})
		},
		"wrong balance token": func(s *testStore) {
			s.values[keys.KeyBalance(testAddress, assetid.FB)] = packed(t, &pb.TokenBalanceRecord{Address: testAddress, Token: "ETH", Balance: &pb.TokenBalance{MinerLockedBalance: "3200000000"}})
		},
		"wrong balance owner": func(s *testStore) {
			s.values[keys.KeyBalance(testAddress, assetid.FB)] = packed(t, &pb.TokenBalanceRecord{Address: otherAddress, Token: assetid.FB, Balance: &pb.TokenBalance{MinerLockedBalance: "3200000000"}})
		},
		"bare balance": func(s *testStore) {
			s.values[keys.KeyBalance(testAddress, assetid.FB)] = packed(t, &pb.TokenBalance{MinerLockedBalance: "3200000000"})
		},
		"missing liveness":  func(s *testStore) { delete(s.values, keys.KeyLivenessMiner(1)) },
		"store error":       func(s *testStore) { s.fail = true },
		"changing snapshot": func(s *testStore) { s.change = true },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			s := fixture(t, true)
			mutate(s)
			var service Service
			got := service.Read(s, testAddress, "", Options{})
			if got.Consistent || got.Custody.Complete || got.MiningAndCustodyClear || got.Pending.Available || got.Error == "" {
				t.Fatalf("unsafe status: %+v", got)
			}
		})
	}
	s := fixture(t, false)
	var service Service
	got := service.Read(s, testAddress, "", Options{Accepted: func() (string, uint64) { return "old", 199 }})
	if got.Consistent || got.MiningAndCustodyClear {
		t.Fatalf("accepted tip mismatch allowed: %+v", got)
	}
}

func TestServiceReceiptAndPendingNonce(t *testing.T) {
	s := fixture(t, true)
	id := "0x" + strings.Repeat("a", 64)
	s.values[keys.KeyVMAppliedTx(id)] = []byte("SUCCEED")
	s.values[keys.KeyVMTxHeight(id)] = []byte("199")
	var service Service
	got := service.Read(s, testAddress, id, Options{Pending: func(string) (Pending, error) {
		return Pending{Available: true, FinalizedNonce: "4", NextNonce: "6", Count: 2}, nil
	}})
	if !got.Consistent || !got.Pending.Available || got.Pending.NextNonce != "6" || got.Receipt.State != "finalized" {
		t.Fatal(got)
	}
	got = service.Read(s, testAddress, id, Options{Pending: func(string) (Pending, error) {
		return Pending{Available: true, FinalizedNonce: "3", NextNonce: "5"}, nil
	}})
	if got.Pending.Available {
		t.Fatal("nonce accepted from different finalized state")
	}
	s.values[keys.KeyVMTxHeight(id)] = []byte("201")
	got = service.Read(s, testAddress, id, Options{})
	if got.Receipt.State != "unavailable" {
		t.Fatal(got.Receipt)
	}
	delete(s.values, keys.KeyVMAppliedTx(id))
	got = service.Read(s, testAddress, id, Options{})
	if got.Receipt.State != "not_found" {
		t.Fatal(got.Receipt)
	}
}

func TestServiceCustodyCacheInvalidatesOnSameHeightFingerprint(t *testing.T) {
	s := fixture(t, false)
	var service Service
	if got := service.Read(s, testAddress, "", Options{}); !got.MiningAndCustodyClear {
		t.Fatal(got)
	}
	first := s.scans
	for i := 0; i < 22; i++ {
		service.Read(s, testAddress, "", Options{})
	}
	if s.scans != first {
		t.Fatalf("per-address scans grew: %d -> %d", first, s.scans)
	}
	s.values[keys.KeyFrostVaultState("ETH", 0)] = packed(t, &pb.FrostVaultState{Chain: "ETH", CommitteeMembers: []string{testAddress}})
	s.root++
	if got := service.Read(s, testAddress, "", Options{}); got.MiningAndCustodyClear || !got.Consistent {
		t.Fatal(got)
	}
	if s.scans != first+3 {
		t.Fatalf("expected three prefix scans after root change, got %d", s.scans-first)
	}
}
