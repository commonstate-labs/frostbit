package protocol

import (
	"math"
	"testing"
)

func TestNoFillOrderTTLActivationBoundaries(t *testing.T) {
	act := ProductionNoFillOrderTTLActivationHeight
	if act != 8000 || DefaultNoFillOrderTTLBlocks != 1000 || ProductionNoFillOrderTTLBlocks != 518400 {
		t.Fatalf("unexpected constants: act=%d default=%d prod=%d", act, DefaultNoFillOrderTTLBlocks, ProductionNoFillOrderTTLBlocks)
	}
	if NoFillOrderTTLActivationHeight(ProductionChainID) != act {
		t.Fatalf("prod activation height = %d, want %d", NoFillOrderTTLActivationHeight(ProductionChainID), act)
	}
	for _, chainID := range []uint64{0, 1, Local20ChainID, 51520, 99999} {
		if got := NoFillOrderTTLActivationHeight(chainID); got != 0 {
			t.Fatalf("chain %d activation height = %d, want 0", chainID, got)
		}
		for _, h := range []uint64{0, 1, act - 1, act, act + 1, 1_000_000} {
			if NoFillOrderTTLUpgradeActive(chainID, h) {
				t.Fatalf("chain %d height %d should not activate", chainID, h)
			}
			if ttl := NoFillOrderTTLBlocksAt(chainID, h); ttl != DefaultNoFillOrderTTLBlocks {
				t.Fatalf("chain %d height %d ttl = %d, want %d", chainID, h, ttl, DefaultNoFillOrderTTLBlocks)
			}
		}
	}

	if NoFillOrderTTLUpgradeActive(ProductionChainID, act-1) {
		t.Fatalf("mainnet should not activate at H-1 (%d)", act-1)
	}
	if !NoFillOrderTTLUpgradeActive(ProductionChainID, act) || !NoFillOrderTTLUpgradeActive(ProductionChainID, act+1) {
		t.Fatalf("mainnet should activate at H (%d) and H+1", act)
	}
	if got := NoFillOrderTTLBlocksAt(ProductionChainID, act-1); got != DefaultNoFillOrderTTLBlocks {
		t.Fatalf("mainnet H-1 ttl = %d, want %d", got, DefaultNoFillOrderTTLBlocks)
	}
	if got := NoFillOrderTTLBlocksAt(ProductionChainID, act); got != ProductionNoFillOrderTTLBlocks {
		t.Fatalf("mainnet H ttl = %d, want %d", got, ProductionNoFillOrderTTLBlocks)
	}
	if due, ok := NoFillOrderDueHeightAt(ProductionChainID, act-1); !ok || due != act-1+DefaultNoFillOrderTTLBlocks {
		t.Fatalf("mainnet H-1 due = (%d,%v)", due, ok)
	}
	if due, ok := NoFillOrderDueHeightAt(ProductionChainID, act); !ok || due != act+ProductionNoFillOrderTTLBlocks {
		t.Fatalf("mainnet H due = (%d,%v)", due, ok)
	}
}

func TestNoFillOrderDueHeightZeroAndOverflowFailClosed(t *testing.T) {
	for _, chainID := range []uint64{0, Local20ChainID, ProductionChainID} {
		if due, ok := NoFillOrderDueHeightAt(chainID, 0); ok || due != 0 {
			t.Fatalf("chain %d anchor=0 must fail closed, got (%d,%v)", chainID, due, ok)
		}
	}
	prodMax := math.MaxUint64 - ProductionNoFillOrderTTLBlocks
	if due, ok := NoFillOrderDueHeightAt(ProductionChainID, prodMax); !ok || due != math.MaxUint64 {
		t.Fatalf("prod max legal anchor got (%d,%v)", due, ok)
	}
	if due, ok := NoFillOrderDueHeightAt(ProductionChainID, prodMax+1); ok || due != 0 {
		t.Fatalf("prod overflow anchor must fail closed, got (%d,%v)", due, ok)
	}
	defMax := math.MaxUint64 - DefaultNoFillOrderTTLBlocks
	if due, ok := NoFillOrderDueHeightAt(Local20ChainID, defMax); !ok || due != math.MaxUint64 {
		t.Fatalf("local20 max legal anchor got (%d,%v)", due, ok)
	}
	if due, ok := NoFillOrderDueHeightAt(Local20ChainID, defMax+1); ok || due != 0 {
		t.Fatalf("local20 overflow anchor must fail closed, got (%d,%v)", due, ok)
	}
}

func TestNoFillOrderDueHeightMonotonic(t *testing.T) {
	act := ProductionNoFillOrderTTLActivationHeight
	heights := []uint64{1, 4946, act - 2, act - 1, act, act + 1, act + 1000}
	for _, chainID := range []uint64{Local20ChainID, ProductionChainID} {
		var prevTTL, prevDue uint64
		for _, h := range heights {
			ttl := NoFillOrderTTLBlocksAt(chainID, h)
			due, ok := NoFillOrderDueHeightAt(chainID, h)
			if !ok || ttl < prevTTL || due < prevDue {
				t.Fatalf("non-monotonic chain=%d h=%d ttl=%d<%d due=%d<%d", chainID, h, ttl, prevTTL, due, prevDue)
			}
			prevTTL, prevDue = ttl, due
		}
	}
}
