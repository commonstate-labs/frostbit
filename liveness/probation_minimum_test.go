package liveness

import (
	"bytes"
	"fmt"
	"math"
	"testing"

	"dex/protocol"
)

func TestProductionProbationMinimumAgeAndEvidence(t *testing.T) {
	for _, age := range []uint64{17279, 17280, 17281} {
		for _, positives := range []int{7, 8, 10} {
			t.Run(fmt.Sprintf("age%d/online%d", age, positives), func(t *testing.T) {
				tr, sv := newPositiveProbationFixture(t, DefaultConfig())
				tr.SetProbationMinBlocks(protocol.ProductionMinerProbationBlocks)
				end := age + 1
				for i := 0; i < 10; i++ {
					var online []uint32
					if i < positives {
						online = []uint32{0}
					}
					tr.ProcessBlockWithOnlineReporter(sv, end-9+uint64(i), fmt.Sprintf("reporter-%d", i%3), []uint32{0}, nil, online)
				}
				if got, want := tr.IsActive("candidate"), age >= 17280 && positives >= 8; got != want {
					t.Fatalf("active=%v want=%v", got, want)
				}
				if tr.GetWindowSize() != 20 {
					t.Fatal("minimum age enlarged report window")
				}
			})
		}
	}
}

func TestProductionProbationMinimumKeepsWindowBounded(t *testing.T) {
	tr, sv := newPositiveProbationFixture(t, DefaultConfig())
	tr.SetProbationMinBlocks(protocol.ProductionMinerProbationBlocks)
	for h := uint64(2); h <= 17281; h++ {
		tr.ProcessBlockWithOnlineReporter(sv, h, fmt.Sprintf("reporter-%d", h%3), []uint32{0}, nil, []uint32{0})
		if h < 17281 && tr.IsActive("candidate") {
			t.Fatalf("promoted early at %d", h)
		}
		if len(tr.reportHistory) > 20 {
			t.Fatalf("report retention grew to %d", len(tr.reportHistory))
		}
	}
	if !tr.IsActive("candidate") {
		t.Fatal("fully observed candidate failed to promote")
	}
}

func TestProductionProbationMinimumReloadDeterminism(t *testing.T) {
	a, sa := newPositiveProbationFixture(t, DefaultConfig())
	a.SetProbationMinBlocks(protocol.ProductionMinerProbationBlocks)
	for h := uint64(17270); h <= 17275; h++ {
		a.ProcessBlockWithOnlineReporter(sa, h, fmt.Sprintf("r-%d", h%3), []uint32{0}, nil, []uint32{0})
	}
	sb := newMockStore()
	for k, v := range sa.data {
		sb.Set(k, v)
	}
	b := NewTracker(DefaultConfig())
	b.SetStore(sb)
	                                                                             
	b.SetProbationMinBlocks(protocol.MinerProbationMinBlocks(protocol.ProductionChainID))
	for h := uint64(17276); h <= 17282; h++ {
		a.ProcessBlockWithOnlineReporter(sa, h, fmt.Sprintf("r-%d", h%3), []uint32{0}, nil, []uint32{0})
		b.ProcessBlockWithOnlineReporter(sb, h, fmt.Sprintf("r-%d", h%3), []uint32{0}, nil, []uint32{0})
		if !bytes.Equal(snapshotStore(sa), snapshotStore(sb)) {
			t.Fatalf("restart diverged at height %d", h)
		}
	}
}

func TestProductionProbationMinimumOverflowAndGenesis(t *testing.T) {
	tr, sv := newTrackerWithStore(DefaultConfig())
	tr.SetProbationMinBlocks(protocol.ProductionMinerProbationBlocks)
	if _, err := tr.RegisterMinerAtHeight(sv, "genesis", protocol.MinMinerStakeRaw, 0); err != nil {
		t.Fatal(err)
	}
	if !tr.IsActive("genesis") {
		t.Fatal("genesis bootstrap was put on probation")
	}
	idx, err := tr.RegisterMinerAtHeight(sv, "near-limit", protocol.MinMinerStakeRaw, math.MaxUint64-30)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		tr.ProcessBlockWithOnlineReporter(sv, math.MaxUint64-uint64(9-i), fmt.Sprintf("r-%d", i%3), []uint32{idx}, nil, []uint32{idx})
	}
	if tr.IsActive("near-limit") {
		t.Fatal("height overflow bypassed minimum age")
	}
}
