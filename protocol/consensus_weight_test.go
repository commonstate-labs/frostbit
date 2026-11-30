package protocol

import (
	"math"
	"testing"
)

func TestConsensusWeightBounds(t *testing.T) {
	cases := []struct {
		stake uint64
		want  uint64
	}{
		{0, 1},
		{1, 1},
		{MinMinerStakeRaw - 1, 1},
		{MinMinerStakeRaw, 1},
		{2*MinMinerStakeRaw - 1, 1},
		{2 * MinMinerStakeRaw, 2},
		{9 * MinMinerStakeRaw, 9},
		{10 * MinMinerStakeRaw, 10},
		{100 * MinMinerStakeRaw, 10},
		{math.MaxUint64, 10},
	}
	for _, tc := range cases {
		if got := ConsensusWeight(tc.stake); got != tc.want {
			t.Fatalf("ConsensusWeight(%d) = %d, want %d", tc.stake, got, tc.want)
		}
	}
}

func TestActivationChurnAndExitFreezePolicies(t *testing.T) {
	if ep, minQ, div := ActivationChurnParams(ProductionChainID); ep != 17280 || minQ != 2 || div != 16 {
		t.Fatalf("prod churn params = (%d,%d,%d)", ep, minQ, div)
	}
	if ep, minQ, div := ActivationChurnParams(Local20ChainID); ep != 20 || minQ != 2 || div != 16 {
		t.Fatalf("local20 churn params = (%d,%d,%d)", ep, minQ, div)
	}
	if ep, _, _ := ActivationChurnParams(99999); ep != 0 {
		t.Fatalf("dev chain churn epoch = %d, want 0", ep)
	}
	if q := ActivationChurnQuota(19, 2, 16); q != 2 {
		t.Fatalf("quota(19) = %d, want 2", q)
	}
	if q := ActivationChurnQuota(64, 2, 16); q != 4 {
		t.Fatalf("quota(64) = %d, want 4", q)
	}
	if got := MinerExitFreezeBlocks(ProductionChainID, false); got != 100 {
		t.Fatalf("prod voluntary freeze = %d, want 100", got)
	}
	if got := MinerExitFreezeBlocks(ProductionChainID, true); got != 120960 {
		t.Fatalf("prod kicked freeze = %d, want 120960", got)
	}
	if got := MinerExitFreezeBlocks(Local20ChainID, true); got != 300 {
		t.Fatalf("local20 kicked freeze = %d, want 300", got)
	}
}
