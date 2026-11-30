package vm

import (
	"fmt"
	"testing"

	"dex/interfaces"
	"dex/liveness"
	"dex/pb"
	"dex/protocol"
)

type probationPolicyBlindTracker struct{ interfaces.LivenessTracker }

func TestProductionProbationMinimumRequiresPolicySupport(t *testing.T) {
	tracker := liveness.NewTracker(liveness.DefaultConfig())
	sv := NewMockStateView()
	x := &Executor{LivenessTracker: probationPolicyBlindTracker{LivenessTracker: tracker}}
	x.SetNetworkChainID(protocol.ProductionChainID)
	if _, _, err := x.processLivenessHooks(&pb.Block{Header: &pb.BlockHeader{Height: 1}}, sv); err == nil {
		t.Fatal("production silently accepted tracker without probation policy support")
	}
	if len(sv.Diff()) != 0 {
		t.Fatal("failed policy binding mutated state")
	}
}

func TestProductionProbationMinimumHook(t *testing.T) {
	for _, chainID := range []uint64{51025, protocol.Local20ChainID, 1001, 1002} {
		t.Run(fmt.Sprint(chainID), func(t *testing.T) {
			sv := NewMockStateView()
			tracker := liveness.NewTracker(liveness.DefaultConfig())
			index, err := tracker.RegisterMinerAtHeight(sv, "new-miner", protocol.MinMinerStakeRaw, 1)
			if err != nil {
				t.Fatal(err)
			}
			x := &Executor{LivenessTracker: tracker}
			x.SetNetworkChainID(chainID)
			run := func(height uint64) {
				t.Helper()
				                                                                    
				tracker.SetProbationMinBlocks(999999)
				_, _, err := x.processLivenessHooks(&pb.Block{Header: &pb.BlockHeader{Height: height, Miner: fmt.Sprintf("reporter-%d", height%3), SampledReports: []uint32{index}, OnlineReports: []uint32{index}}}, sv)
				if err != nil {
					t.Fatal(err)
				}
			}
			for h := uint64(2); h <= 21; h++ {
				run(h)
			}
			if chainID != 51025 {
				if !tracker.IsActive("new-miner") {
					t.Fatal("test/local network lost 20-block admission")
				}
				return
			}
			if tracker.IsActive("new-miner") {
				t.Fatal("production promoted after only 20 blocks")
			}
			for h := uint64(17270); h <= 17280; h++ {
				run(h)
			}
			if tracker.IsActive("new-miner") {
				t.Fatal("production promoted before 17280-block age")
			}
			run(17281)
			if !tracker.IsActive("new-miner") {
				t.Fatal("eligible production miner did not promote at 17280-block age")
			}
			if tracker.GetWindowSize() != 20 {
				t.Fatalf("admission delay changed evidence window: %d", tracker.GetWindowSize())
			}
		})
	}
}
