package liveness

import (
	"dex/protocol"
	"fmt"
	"testing"
)

func TestWeightedSnapshotReuseAndWindowScaling(t *testing.T) {
	cfg := DefaultConfig()
	cfg.WindowFloor = 20
	cfg.WindowCeil = 10000
	tr, store := newTrackerWithStore(cfg)

	for i := 0; i < 7; i++ {
		if _, err := tr.RegisterMinerAtHeight(store, fmt.Sprintf("heavy-%02d", i), 10*protocol.MinMinerStakeRaw, 0); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 12; i++ {
		if _, err := tr.RegisterMinerAtHeight(store, fmt.Sprintf("light-%02d", i), protocol.MinMinerStakeRaw, 0); err != nil {
			t.Fatal(err)
		}
	}
	snap0 := tr.GetConsensusVoterSnapshotWithWeights()
	if snap0 == nil || snap0.Height != 0 || snap0.ActiveCount != 19 || snap0.TotalWeight != 82 {
		t.Fatalf("unexpected genesis weighted snapshot: %+v", snap0)
	}
	                                                                 
	if snap0.PrefixSums[len(snap0.PrefixSums)-1] != 82 {
		t.Fatalf("prefix sum tail=%d want 82", snap0.PrefixSums[len(snap0.PrefixSums)-1])
	}
	                                                                        
	tr.ProcessBlockWithOnlineReporter(store, 1, "heavy-00", nil, nil, nil)
	snap1 := tr.GetConsensusVoterSnapshotWithWeights()
	if snap1.Height != 1 || &snap1.Members[0] != &snap0.Members[0] || &snap1.PrefixSums[0] != &snap0.PrefixSums[0] {
		t.Fatal("steady-state block unnecessarily rebuilt immutable weighted snapshot slices")
	}
	                                                                         
	if gotW := tr.GetWindowSize(); gotW < 20 {
		t.Fatalf("windowSize=%d < WindowFloor", gotW)
	}
	                                                        
	if err := tr.ReloadFromDBChecked(); err != nil {
		t.Fatalf("ReloadFromDBChecked: %v", err)
	}
	reloaded := tr.GetConsensusVoterSnapshotWithWeights()
	if reloaded == nil || reloaded.Height != 1 || reloaded.TotalWeight != 82 || len(reloaded.Members) != 19 {
		t.Fatalf("reloaded snapshot mismatch: %+v", reloaded)
	}
}

func TestActivationChurnLimitEpoch0FIFOAndRestart(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinSamples = 3
	cfg.MinReporters = 3
	cfg.WindowFloor = 3
	cfg.WindowCeil = 3
	tr, store := newTrackerWithStore(cfg)
	tr.SetActivationChurnPolicy(10, 2, 16)

	for i := 0; i < 4; i++ {
		if _, err := tr.RegisterMinerAtHeight(store, fmt.Sprintf("gen-%d", i), protocol.MinMinerStakeRaw, 0); err != nil {
			t.Fatal(err)
		}
	}
	                                                                
	for i := 0; i < 4; i++ {
		if _, err := tr.RegisterMinerAtHeight(store, fmt.Sprintf("new-%d", i), protocol.MinMinerStakeRaw, 1); err != nil {
			t.Fatal(err)
		}
	}
	                                                                                         
	targets := []uint32{4, 5, 6, 7}
	for h := uint64(2); h <= 4; h++ {
		tr.ProcessBlockWithOnlineReporter(store, h, fmt.Sprintf("gen-%d", h-2), targets, nil, targets)
	}
	                                                                                                    
	if !tr.IsActive("new-0") || !tr.IsActive("new-1") {
		t.Fatal("expected FIFO lowest-index probation miners new-0, new-1 to promote in epoch 0")
	}
	if tr.IsActive("new-2") || tr.IsActive("new-3") {
		t.Fatal("epoch 0 activation churn cap exceeded: new-2/new-3 promoted early")
	}
	ep, used, quota := tr.GetActivationChurnState()
	if ep != 0 || used != 2 || quota != 2 {
		t.Fatalf("epoch 0 churn state = (%d,%d,%d), want (0,2,2)", ep, used, quota)
	}

	                                                                                                 
	if err := tr.ReloadFromDBChecked(); err != nil {
		t.Fatalf("ReloadFromDBChecked: %v", err)
	}
	tr.ProcessBlockWithOnlineReporter(store, 5, "gen-3", targets, nil, targets)
	if tr.IsActive("new-2") || tr.IsActive("new-3") {
		t.Fatal("restart lost persisted epoch 0 churn usage")
	}

	                                                                                                      
	for h := uint64(8); h <= 10; h++ {
		tr.ProcessBlockWithOnlineReporter(store, h, fmt.Sprintf("gen-%d", (h-8)%3), []uint32{6, 7}, nil, []uint32{6, 7})
	}
	if !tr.IsActive("new-2") || !tr.IsActive("new-3") {
		t.Fatal("expected remaining probation miners new-2, new-3 to promote in epoch 1")
	}
	ep, used, quota = tr.GetActivationChurnState()
	if ep != 1 || used != 2 || quota != 2 {
		t.Fatalf("epoch 1 churn state = (%d,%d,%d), want (1,2,2)", ep, used, quota)
	}
}

func TestDifferentiatedExitFreezeReRegister(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinSamples = 3
	cfg.MinReporters = 3
	cfg.WindowFloor = 3
	cfg.WindowCeil = 3
	cfg.OfflineGraceBlocks = 1
	cfg.FreezeBlocks = 100
	tr, store := newTrackerWithStore(cfg)
	tr.SetKickedFreezeBlocks(300)

	if _, err := tr.RegisterMinerAtHeight(store, "vol", protocol.MinMinerStakeRaw, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.RegisterMinerAtHeight(store, "kick", protocol.MinMinerStakeRaw, 0); err != nil {
		t.Fatal(err)
	}
	if err := tr.RemoveMiner(store, "vol", 10); err != nil {
		t.Fatal(err)
	}
	                                                                                                 
	for h := uint64(1); h <= 4; h++ {
		tr.ProcessBlockWithOnlineReporter(store, h, fmt.Sprintf("rep-%d", h), []uint32{1}, []uint32{1}, nil)
	}
	info := tr.GetMinerByAddress("kick")
	if info == nil || info.State != StateFrozen || !info.Kicked || info.ExitHeight != 4 {
		t.Fatalf("expected kicked frozen at height 4, got %+v", info)
	}
	                                                    
	if _, err := tr.RegisterMinerAtHeight(store, "vol", protocol.MinMinerStakeRaw, 109); err == nil {
		t.Fatal("voluntary exit re-registered before 100 blocks")
	}
	if _, err := tr.RegisterMinerAtHeight(store, "vol", protocol.MinMinerStakeRaw, 110); err != nil {
		t.Fatalf("voluntary exit failed to re-register at 110: %v", err)
	}
	                                                                               
	if _, err := tr.RegisterMinerAtHeight(store, "kick", protocol.MinMinerStakeRaw, 104); err == nil {
		t.Fatal("kicked miner bypassed extended freeze at voluntary boundary")
	}
	if _, err := tr.RegisterMinerAtHeight(store, "kick", protocol.MinMinerStakeRaw, 303); err == nil {
		t.Fatal("kicked miner bypassed extended freeze at 303")
	}
	if _, err := tr.RegisterMinerAtHeight(store, "kick", protocol.MinMinerStakeRaw, 304); err != nil {
		t.Fatalf("kicked miner failed to re-register at 304: %v", err)
	}
}
