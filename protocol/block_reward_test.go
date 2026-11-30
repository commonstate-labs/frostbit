package protocol

import (
	"math"
	"math/bits"
	"testing"
)

func TestProductionBlockRewardScheduleAndCaps(t *testing.T) {
	cases := []struct {
		height uint64
		want   uint64
	}{
		{0, 0},
		{1, 100_000_000},
		{25_000_000, 100_000_000},
		{25_000_001, 50_000_000},
		{50_000_000, 50_000_000},
		{50_000_001, 25_000_000},
		{650_000_000, 2},
		{650_000_001, 1},
		{675_000_000, 1},
		{675_000_001, 0},
		{64 * ProductionBlockRewardHalvingStep, 0},
		{64*ProductionBlockRewardHalvingStep + 1, 0},
		{math.MaxInt64, 0},
		{math.MaxUint64, 0},
	}
	for _, tc := range cases {
		if got := ProductionBlockRewardRaw(tc.height); got != tc.want {
			t.Fatalf("height=%d got=%d want=%d", tc.height, got, tc.want)
		}
		if got := ProductionBlockReward(tc.height).Uint64(); got != tc.want {
			t.Fatalf("big.Int height=%d got=%d want=%d", tc.height, got, tc.want)
		}
	}

	                                                                            
	expectedEpochSum := 2*ProductionBlockRewardInitialRaw - uint64(bits.OnesCount64(ProductionBlockRewardInitialRaw))
	expectedLifetime := expectedEpochSum * ProductionBlockRewardHalvingStep
	if expectedLifetime != ProductionLifetimeMiningSupplyRaw {
		t.Fatalf("expected lifetime=%d constant=%d", expectedLifetime, ProductionLifetimeMiningSupplyRaw)
	}
	if ProductionCumulativeBlockRewardRaw(0) != 0 {
		t.Fatalf("cumulative(0) != 0")
	}
	if got := ProductionCumulativeBlockRewardRaw(25_000_000); got != 2_500_000_000_000_000 {
		t.Fatalf("epoch-0 cumulative=%d want 25M FB", got)
	}
	if got := ProductionCumulativeBlockRewardRaw(675_000_000); got != ProductionLifetimeMiningSupplyRaw {
		t.Fatalf("cumulative(675M)=%d want=%d", got, ProductionLifetimeMiningSupplyRaw)
	}
	if got := ProductionCumulativeBlockRewardRaw(math.MaxUint64); got != ProductionLifetimeMiningSupplyRaw {
		t.Fatalf("cumulative(MaxUint64)=%d want=%d", got, ProductionLifetimeMiningSupplyRaw)
	}
	if ProductionLifetimeMiningSupplyRaw > ProductionMiningSupplyCapRaw {
		t.Fatalf("lifetime mining %d exceeds cap %d", ProductionLifetimeMiningSupplyRaw, ProductionMiningSupplyCapRaw)
	}
	if ProductionGenesisFBSupplyRaw+ProductionLifetimeMiningSupplyRaw > ProductionTotalSupplyCapRaw {
		t.Fatalf("total supply %d exceeds cap %d", ProductionGenesisFBSupplyRaw+ProductionLifetimeMiningSupplyRaw, ProductionTotalSupplyCapRaw)
	}
}

func TestProductionBlockRewardMonotonicAcrossAllEpochBoundaries(t *testing.T) {
	prev := ProductionBlockRewardRaw(1)
	for epoch := uint64(0); epoch < 70; epoch++ {
		start := epoch*ProductionBlockRewardHalvingStep + 1
		end := (epoch + 1) * ProductionBlockRewardHalvingStep
		rStart, rEnd := ProductionBlockRewardRaw(start), ProductionBlockRewardRaw(end)
		if rStart != rEnd {
			t.Fatalf("epoch=%d boundary mismatch start=%d(%d) end=%d(%d)", epoch, start, rStart, end, rEnd)
		}
		if rStart > prev {
			t.Fatalf("epoch=%d reward increased from %d to %d", epoch, prev, rStart)
		}
		prev = rStart
	}
}
