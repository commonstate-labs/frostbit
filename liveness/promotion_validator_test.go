package liveness

import (
	"dex/protocol"
	"fmt"
	"testing"
)

func TestPromotionValidatorSkipPreservesChurnQuotaAndBoundaries(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinSamples = 3
	cfg.MinReporters = 3
	cfg.WindowFloor = 3
	cfg.WindowCeil = 3

	newFixture := func() (*Tracker, *mockStore) {
		tr, store := newTrackerWithStore(cfg)
		                                                                                 
		tr.SetActivationChurnPolicy(10, 3, 16)
		for i := 0; i < 4; i++ {
			if _, err := tr.RegisterMinerAtHeight(store, fmt.Sprintf("gen-%d", i), protocol.MinMinerStakeRaw, 0); err != nil {
				t.Fatal(err)
			}
		}
		                                                          
		for i := 0; i < 6; i++ {
			if _, err := tr.RegisterMinerAtHeight(store, fmt.Sprintf("prob-%d", i), protocol.MinMinerStakeRaw, 1); err != nil {
				t.Fatal(err)
			}
		}
		return tr, store
	}

	t.Run("skip_uneligible_without_consuming_quota_and_hit_Q_and_Q_plus_1", func(t *testing.T) {
		tr, store := newFixture()
		                                                                                                    
		allowed := map[string]bool{
			"prob-2": true,
			"prob-3": true,
			"prob-4": true,
			"prob-5": true,
		}
		tr.SetPromotionValidator(func(addr string) bool { return allowed[addr] })

		targets := []uint32{4, 5, 6, 7, 8, 9}
		for h := uint64(2); h <= 4; h++ {
			tr.ProcessBlockWithOnlineReporter(store, h, fmt.Sprintf("gen-%d", h-2), targets, nil, targets)
		}

		                                                                                                  
		for _, skipped := range []string{"prob-0", "prob-1"} {
			info := tr.GetMinerByAddress(skipped)
			if info == nil || info.State != StateProbation || info.Kicked || info.ExitHeight != 0 {
				t.Fatalf("skipped miner %s must stay Probation untouched, got %+v", skipped, info)
			}
		}
		                                                                                              
		for _, promoted := range []string{"prob-2", "prob-3", "prob-4"} {
			if !tr.IsActive(promoted) {
				t.Fatalf("expected eligible miner %s to promote within Q=3 quota", promoted)
			}
		}
		if info := tr.GetMinerByAddress("prob-5"); info == nil || info.State != StateProbation {
			t.Fatalf("Q+1 miner prob-5 must remain Probation, got %+v", info)
		}
		ep, used, quota := tr.GetActivationChurnState()
		if ep != 0 || used != 3 || quota != 3 {
			t.Fatalf("epoch 0 churn state = (%d,%d,%d), want (0,3,3)", ep, used, quota)
		}
	})

	t.Run("Q_minus_1_then_fill_Q_then_block_Q_plus_1_and_survive_reload", func(t *testing.T) {
		tr, store := newFixture()
		allowed := map[string]bool{
			"prob-1": true,
			"prob-3": true,
		}
		tr.SetPromotionValidator(func(addr string) bool { return allowed[addr] })

		targets := []uint32{4, 5, 6, 7, 8, 9}
		for h := uint64(2); h <= 4; h++ {
			tr.ProcessBlockWithOnlineReporter(store, h, fmt.Sprintf("gen-%d", h-2), targets, nil, targets)
		}
		                                                                                       
		ep, used, quota := tr.GetActivationChurnState()
		if ep != 0 || used != 2 || quota != 3 {
			t.Fatalf("Q-1 churn state = (%d,%d,%d), want (0,2,3)", ep, used, quota)
		}
		if !tr.IsActive("prob-1") || !tr.IsActive("prob-3") {
			t.Fatal("expected Q-1 eligible miners prob-1 and prob-3 to promote")
		}
		for _, pending := range []string{"prob-0", "prob-2", "prob-4", "prob-5"} {
			if tr.GetMinerState(pending) != int(StateProbation) {
				t.Fatalf("miner %s should remain Probation", pending)
			}
		}

		                                                                                        
		if err := tr.ReloadFromDBChecked(); err != nil {
			t.Fatalf("ReloadFromDBChecked: %v", err)
		}
		                                                                                                                                              
		allowed["prob-2"] = true
		allowed["prob-4"] = true
		tr.ProcessBlockWithOnlineReporter(store, 5, "gen-3", []uint32{4, 6, 8, 9}, nil, []uint32{4, 6, 8, 9})
		if !tr.IsActive("prob-2") {
			t.Fatal("expected prob-2 to consume final remaining quota slot")
		}
		if tr.GetMinerState("prob-4") != int(StateProbation) || tr.GetMinerState("prob-0") != int(StateProbation) {
			t.Fatal("expected prob-4 (Q+1) and prob-0 (uneligible) to remain Probation")
		}
		ep, used, quota = tr.GetActivationChurnState()
		if ep != 0 || used != 3 || quota != 3 {
			t.Fatalf("filled-Q churn state = (%d,%d,%d), want (0,3,3)", ep, used, quota)
		}
	})

	t.Run("all_rejected_consumes_zero_quota", func(t *testing.T) {
		tr, store := newFixture()
		tr.SetPromotionValidator(func(string) bool { return false })
		targets := []uint32{4, 5, 6, 7, 8, 9}
		for h := uint64(2); h <= 4; h++ {
			tr.ProcessBlockWithOnlineReporter(store, h, fmt.Sprintf("gen-%d", h-2), targets, nil, targets)
		}
		ep, used, quota := tr.GetActivationChurnState()
		if ep != 0 || used != 0 || quota != 3 {
			t.Fatalf("all-rejected churn state = (%d,%d,%d), want (0,0,3)", ep, used, quota)
		}
		if tr.GetActiveCount() != 4 {
			t.Fatalf("activeCount=%d want 4", tr.GetActiveCount())
		}
	})
}

func TestPromotionValidatorNilCompatibility(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinSamples = 3
	cfg.MinReporters = 3
	cfg.WindowFloor = 3
	cfg.WindowCeil = 3
	tr, store := newTrackerWithStore(cfg)
	tr.SetActivationChurnPolicy(10, 2, 16)
	tr.SetPromotionValidator(nil)

	for i := 0; i < 4; i++ {
		if _, err := tr.RegisterMinerAtHeight(store, fmt.Sprintf("gen-%d", i), protocol.MinMinerStakeRaw, 0); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ {
		if _, err := tr.RegisterMinerAtHeight(store, fmt.Sprintf("prob-%d", i), protocol.MinMinerStakeRaw, 1); err != nil {
			t.Fatal(err)
		}
	}
	targets := []uint32{4, 5, 6}
	for h := uint64(2); h <= 4; h++ {
		tr.ProcessBlockWithOnlineReporter(store, h, fmt.Sprintf("gen-%d", h-2), targets, nil, targets)
	}
	if !tr.IsActive("prob-0") || !tr.IsActive("prob-1") || tr.IsActive("prob-2") {
		t.Fatal("nil promotion validator did not preserve default FIFO + quota behavior")
	}
}

func TestRemoveMinerUnmigratedActiveTransitionsToZeroSlashFrozen(t *testing.T) {
	cfg := DefaultConfig()
	tr, store := newTrackerWithStore(cfg)
	for i := 0; i < 4; i++ {
		if _, err := tr.RegisterMinerAtHeight(store, fmt.Sprintf("miner-%d", i), protocol.MinMinerStakeRaw, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := tr.RemoveMiner(store, "miner-2", 40); err != nil {
		t.Fatalf("RemoveMiner: %v", err)
	}
	info := tr.GetMinerByAddress("miner-2")
	if info == nil || info.State != StateFrozen || info.Kicked || info.TotalSlashed != 0 || info.ExitHeight != 40 {
		t.Fatalf("unexpected frozen state for unmigrated exit: %+v", info)
	}
	if tr.IsActive("miner-2") || tr.IsActiveOrProbation("miner-2") || !tr.IsRegistered("miner-2") {
		t.Fatal("frozen miner query predicates inconsistent")
	}
	if tr.GetActiveCount() != 3 {
		t.Fatalf("activeCount=%d want 3", tr.GetActiveCount())
	}
	                                                                                                         
	tr.ProcessBlockWithOnlineReporter(store, 40, "miner-0", nil, nil, nil)
	snap := tr.GetConsensusVoterSnapshotWithWeights()
	if snap.ActiveCount != 3 || len(snap.Members) != 3 {
		t.Fatalf("unexpected consensus voter snapshot after RemoveMiner: %+v", snap)
	}
	for _, m := range snap.Members {
		if m.Address == "miner-2" {
			t.Fatal("removed unmigrated miner still present in consensus voter snapshot")
		}
	}
}
