package protocol

import "testing"

func TestMinerProbationNetworkMinimum(t *testing.T) {
	if got := MinerProbationMinBlocks(ProductionChainID); got != 17280 {
		t.Fatalf("production delay=%d", got)
	}
	for _, chain := range []uint64{0, 1, 1001, 1002, Local20ChainID} {
		if got := MinerProbationMinBlocks(chain); got != 0 {
			t.Fatalf("chain %d changed existing window policy: %d", chain, got)
		}
	}
}
