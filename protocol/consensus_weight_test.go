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

func TestActivationChurnParamsAtBoundaries(t *testing.T) {
	if ProductionActivationChurnV2ActivationHeight != 103680 || ProductionActivationChurnV2ActivationHeight%ProductionActivationChurnEpochBlocks != 0 {
		t.Fatalf("v2 activation height=%d must align to epoch %d (want 103680)", ProductionActivationChurnV2ActivationHeight, ProductionActivationChurnEpochBlocks)
	}
	cases := []struct {
		chainID, height uint64
		wantEp          uint64
		wantMin, wantDv int
	}{
		{ProductionChainID, 0, 17280, 2, 16},
		{ProductionChainID, 1, 17280, 2, 16},
		{ProductionChainID, ProductionActivationChurnV2ActivationHeight - 1, 17280, 2, 16},
		{ProductionChainID, ProductionActivationChurnV2ActivationHeight, 17280, 4, 16},
		{ProductionChainID, ProductionActivationChurnV2ActivationHeight + 1, 17280, 4, 16},
		{ProductionChainID, 120960, 17280, 4, 16},
		{Local20ChainID, 0, 20, 2, 16},
		{Local20ChainID, ProductionActivationChurnV2ActivationHeight - 1, 20, 2, 16},
		{Local20ChainID, ProductionActivationChurnV2ActivationHeight, 20, 2, 16},
		{Local20ChainID, ProductionActivationChurnV2ActivationHeight + 1, 20, 2, 16},
		{99999, 0, 0, 0, 0},
		{99999, ProductionActivationChurnV2ActivationHeight, 0, 0, 0},
	}
	for _, tc := range cases {
		ep, minQ, div := ActivationChurnParamsAt(tc.chainID, tc.height)
		if ep != tc.wantEp || minQ != tc.wantMin || div != tc.wantDv {
			t.Fatalf("ActivationChurnParamsAt(%d,%d)=(%d,%d,%d), want (%d,%d,%d)", tc.chainID, tc.height, ep, minQ, div, tc.wantEp, tc.wantMin, tc.wantDv)
		}
	}
	for _, tc := range []struct{ active, v1, v2 int }{{0, 2, 4}, {4, 2, 4}, {47, 2, 4}, {48, 3, 4}, {63, 3, 4}, {64, 4, 4}, {80, 5, 5}} {
		if got := ActivationChurnQuota(tc.active, DefaultActivationChurnMinQuota, DefaultActivationChurnDivisor); got != tc.v1 {
			t.Fatalf("v1 quota(%d)=%d want %d", tc.active, got, tc.v1)
		}
		if got := ActivationChurnQuota(tc.active, ProductionActivationChurnMinQuotaV2, DefaultActivationChurnDivisor); got != tc.v2 {
			t.Fatalf("v2 quota(%d)=%d want %d", tc.active, got, tc.v2)
		}
	}
}
