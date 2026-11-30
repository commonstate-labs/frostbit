package minerlifecycle

import (
	"encoding/json"
	"fmt"
	"testing"

	"dex/assetid"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
)

func minerAddr(i int) string { return fmt.Sprintf("0x%040x", i+1) }

func seedMiner(t *testing.T, s *testStore, idx uint32, state liveness.MinerState, kicked bool, exitHeight uint64) string {
	t.Helper()
	addr := minerAddr(int(idx))
	isMiner := state != liveness.StateFrozen
	s.values[keys.KeyAccount(addr)] = packed(t, &pb.Account{
		Address: addr, IsMiner: isMiner, Index: uint64(idx),
		Ip: fmt.Sprintf("10.0.0.%d:19001", idx%250+1), RewardAddress: addr,
	})
	s.values[keys.KeyBalance(addr, assetid.FB)] = packed(t, &pb.TokenBalanceRecord{
		Address: addr, Token: assetid.FB,
		Balance: &pb.TokenBalance{Balance: "1000", MinerLockedBalance: "100000000000"},
	})
	rawInfo, err := json.Marshal(&liveness.MinerInfo{
		Index: idx, Address: addr, State: state, JoinHeight: 10 + uint64(idx), ExitHeight: exitHeight, Kicked: kicked,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.values[keys.KeyLivenessMiner(idx)] = rawInfo
	if state == liveness.StateFrozen {
		s.values[keys.KeyMinerExitRecord(addr)] = packed(t, &pb.MinerExitRecord{MinerAddress: addr, ExitHeight: exitHeight})
	}
	return addr
}

func seedGlobal(t *testing.T, s *testStore, active, probation int) {
	t.Helper()
	raw, err := json.Marshal(&liveness.GlobalInfo{ActiveCount: active, ProbationCnt: probation, LastProcessedHeight: s.height})
	if err != nil {
		t.Fatal(err)
	}
	s.values[keys.KeyLivenessGlobal()] = raw
}

func TestListPaginationFiltersCustodyAndValidation(t *testing.T) {
	s := &testStore{height: 500, root: 7, values: map[string][]byte{}}
	a0 := seedMiner(t, s, 0, liveness.StateActive, false, 0)
	a1 := seedMiner(t, s, 1, liveness.StateProbation, false, 0)
	a2 := seedMiner(t, s, 2, liveness.StateFrozen, true, 480)
	a3 := seedMiner(t, s, 3, liveness.StateActive, false, 0)
	a4 := seedMiner(t, s, 4, liveness.StateFrozen, false, 490)
	seedGlobal(t, s, 2, 1)
	s.values[keys.KeyFrostVaultState("btc", 1)] = packed(t, &pb.FrostVaultState{
		Chain: "btc", VaultId: 1, KeyEpoch: 1, Status: "ACTIVE", CommitteeMembers: []string{a0, a2},
	})

	svc := &Service{}
	opts := Options{ChainID: 50120, NodeAddress: a0}

	                                                                   
	var seen []string
	cursor := ""
	for pages := 0; pages < 5; pages++ {
		res := svc.List(s, ListOptions{Options: opts, State: "all", Limit: 2, Cursor: cursor})
		if !res.Consistent || res.Error != "" {
			t.Fatalf("all page %d failed: %+v", pages, res)
		}
		if res.Network == nil || res.Network.ActiveCount != 2 || res.Network.ProbationCount != 1 || res.Network.ExitingCount == nil || *res.Network.ExitingCount != 2 {
			t.Fatalf("unexpected network counts: %+v", res.Network)
		}
		for _, it := range res.Items {
			seen = append(seen, it.Address)
			if it.Address == a0 || it.Address == a2 {
				if it.CustodyDutyCount != 1 || !it.HasCustodyDuty {
					t.Fatalf("expected custody duty for %s: %+v", it.Address, it)
				}
			}
			if it.Address == a2 && (!it.Kicked || it.ExitHeight != "480" || it.State != "exiting") {
				t.Fatalf("expected kicked exiting info for %s: %+v", a2, it)
			}
		}
		if !res.HasMore {
			break
		}
		cursor = res.NextCursor
	}
	if len(seen) != 5 {
		t.Fatalf("expected 5 miners across pages, got %d (%v)", len(seen), seen)
	}

	                   
	activeRes := svc.List(s, ListOptions{Options: opts, State: "active", Limit: 10})
	if !activeRes.Consistent || len(activeRes.Items) != 2 || activeRes.HasMore {
		t.Fatalf("unexpected active result: %+v", activeRes)
	}
	if activeRes.Items[0].Address != a0 || activeRes.Items[1].Address != a3 {
		t.Fatalf("unexpected active items: %+v", activeRes.Items)
	}

	                      
	probRes := svc.List(s, ListOptions{Options: opts, State: "probation", Limit: 10})
	if !probRes.Consistent || len(probRes.Items) != 1 || probRes.Items[0].Address != a1 {
		t.Fatalf("unexpected probation result: %+v", probRes)
	}

	                                 
	ex1 := svc.List(s, ListOptions{Options: opts, State: "exiting", Limit: 1})
	if !ex1.Consistent || len(ex1.Items) != 1 || !ex1.HasMore || ex1.Items[0].Address != a2 || !ex1.Items[0].Kicked {
		t.Fatalf("unexpected exiting page 1: %+v", ex1)
	}
	ex2 := svc.List(s, ListOptions{Options: opts, State: "exiting", Limit: 1, Cursor: ex1.NextCursor})
	if !ex2.Consistent || len(ex2.Items) != 1 || ex2.HasMore || ex2.Items[0].Address != a4 {
		t.Fatalf("unexpected exiting page 2: %+v", ex2)
	}

	                                                    
	if bad := svc.List(s, ListOptions{Options: opts, State: "active", Cursor: ex1.NextCursor}); bad.Error == "" {
		t.Fatalf("expected cross-state cursor error")
	}
	if bad := svc.List(s, ListOptions{Options: opts, State: "invalid"}); bad.Error == "" {
		t.Fatalf("expected invalid state error")
	}
	if bad := svc.List(s, ListOptions{Options: opts, State: "all", Limit: MaxListLimit + 1}); bad.Error == "" {
		t.Fatalf("expected over-limit error")
	}

	                                             
	s.change = true
	mutated := svc.List(s, ListOptions{Options: opts, State: "all", Limit: 2})
	if mutated.Consistent || mutated.Error == "" {
		t.Fatalf("expected inconsistent result when stamp mutates: %+v", mutated)
	}
}

func TestListBoundedIOAndScanTruncation(t *testing.T) {
	s := &testStore{height: 1000, root: 3, values: map[string][]byte{}}
	                                                                                
	                                                                                                      
	for i := uint32(0); i < 1502; i++ {
		st := liveness.StateActive
		if i == 998 || i == 999 {
			st = liveness.StateProbation
		}
		seedMiner(t, s, i, st, false, 0)
	}
	seedMiner(t, s, 2000, liveness.StateFrozen, false, 990)
	seedGlobal(t, s, 1500, 2)

	svc := &Service{}
	opts := Options{ChainID: 50120, NodeAddress: minerAddr(0)}
	                                                               
	if res := svc.List(s, ListOptions{Options: opts, State: "all", Limit: 1}); !res.Consistent {
		t.Fatalf("warmup failed: %+v", res)
	}

	                               
	s.scans, s.batches, s.keysRead = 0, 0, 0
	allPage := svc.List(s, ListOptions{Options: opts, State: "all", Limit: 25})
	if !allPage.Consistent || len(allPage.Items) != 25 || !allPage.HasMore || allPage.ScanTruncated {
		t.Fatalf("unexpected allPage: %+v", allPage)
	}
	if s.scans != 1 || s.batches != 1 {
		t.Fatalf("state=all IO exceeded bound: scans=%d batches=%d (want 1, 1)", s.scans, s.batches)
	}

	                                   
	s.scans, s.batches, s.keysRead = 0, 0, 0
	exPage := svc.List(s, ListOptions{Options: opts, State: "exiting", Limit: 25})
	if !exPage.Consistent || len(exPage.Items) != 1 || exPage.HasMore {
		t.Fatalf("unexpected exPage: %+v", exPage)
	}
	if s.scans != 1 || s.batches != 2 {
		t.Fatalf("state=exiting IO exceeded bound: scans=%d batches=%d (want 1, 2)", s.scans, s.batches)
	}

	                                                                                                               
	                                                                
	s.scans, s.batches = 0, 0
	p1 := svc.List(s, ListOptions{Options: opts, State: "probation", Limit: 10})
	if !p1.Consistent || !p1.ScanTruncated || !p1.HasMore || p1.NextCursor == "" {
		t.Fatalf("expected truncated first probation page, got %+v", p1)
	}
	if s.scans > MaxListFilterScan/ScanPageSize {
		t.Fatalf("probation scan batches exceeded bound: scans=%d", s.scans)
	}
	found := append([]ListItem{}, p1.Items...)
	cur := p1.NextCursor
	for steps := 0; steps < 5 && cur != ""; steps++ {
		next := svc.List(s, ListOptions{Options: opts, State: "probation", Limit: 10, Cursor: cur})
		if !next.Consistent {
			t.Fatalf("probation continuation failed: %+v", next)
		}
		found = append(found, next.Items...)
		if !next.HasMore {
			break
		}
		cur = next.NextCursor
	}
	if len(found) != 2 {
		t.Fatalf("expected to find 2 probation miners across cursor continuation, got %d", len(found))
	}
}
