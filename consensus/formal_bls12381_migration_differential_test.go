package consensus

import (
	"fmt"
	"os"
	"testing"

	"dex/config"
	"dex/formal/itftrace"
)

                                                                                
                                                                                 
                                                                             
                                                                               
func TestFormalBLS12381ConsensusITFAndAntiDowngrade(t *testing.T) {
	onlinePath := os.Getenv("DEX_FORMAL_ITF_BLS12381_ONLINE")
	if onlinePath == "" {
		t.Skip("DEX_FORMAL_ITF_BLS12381_ONLINE is set by formal/formal_bls12381_migration.ps1")
	}
	freshPath := os.Getenv("DEX_FORMAL_ITF_BLS12381_FRESH")
	if freshPath == "" {
		t.Fatal("DEX_FORMAL_ITF_BLS12381_FRESH must be set alongside DEX_FORMAL_ITF_BLS12381_ONLINE")
	}

	replayBlockEdges := func(t *testing.T, tracePath string, chainID uint64, nativeGenesis bool) {
		t.Helper()
		tr, err := itftrace.Load(tracePath)
		if err != nil {
			t.Fatalf("load ITF %s: %v", tracePath, err)
		}
		hPhaseA, err := tr.States[0].Int("hPhaseA")
		if err != nil {
			t.Fatal(err)
		}
		hCut, err := tr.States[0].Int("hCut")
		if err != nil {
			t.Fatal(err)
		}
		setupBLS12381TestChain(t, chainID, uint64(hPhaseA), uint64(hCut))

		km, _, _ := newBLS12381TestMiner(t)
		state := makeDualKeyMinerState(t, km, !nativeGenesis, true)
		winCfg := config.WindowConfig{Enabled: true, Stages: []config.WindowStage{{Probability: 1.0}}}

		checkedEdges := 0
		for i := 1; i < len(tr.States); i++ {
			st := tr.States[i]
			op, err := st.Int("lastOp")
			if err != nil {
				t.Fatalf("state %d lastOp: %v", i, err)
			}
			if op != 2 {                    
				continue
			}
			h, err := st.Int("lastArg1")
			if err != nil {
				t.Fatalf("state %d lastArg1: %v", i, err)
			}
			algo, err := st.Int("lastArg2")
			if err != nil {
				t.Fatalf("state %d lastArg2: %v", i, err)
			}
			wantAccepted, err := st.Bool("lastAccepted")
			if err != nil {
				t.Fatalf("state %d lastAccepted: %v", i, err)
			}
			useBLS12381 := algo == 2
			parentID := fmt.Sprintf("formal-parent-%d", h-1)
			blk := buildTestBlockWithAlgo(t, km, uint64(h), parentID, nil, useBLS12381)

			sigErr := validateBlockProposerSignature(blk)
			consBlk, convErr := (&ConsensusAdapter{}).DBBlockToConsensus(blk)
			if convErr != nil {
				t.Fatalf("step %d DBBlockToConsensus: %v", i, convErr)
			}
			vrfErr := validateProposerVRF(state, winCfg, consBlk, true)

			gotSigOK := sigErr == nil
			gotVRFOK := vrfErr == nil
			if gotSigOK != wantAccepted {
				t.Fatalf("step %d block h=%d algo=%d: validateBlockProposerSignature ok=%v want=%v (err=%v)",
					i, h, algo, gotSigOK, wantAccepted, sigErr)
			}
			if gotVRFOK != wantAccepted {
				t.Fatalf("step %d block h=%d algo=%d: validateProposerVRF ok=%v want=%v (err=%v)",
					i, h, algo, gotVRFOK, wantAccepted, vrfErr)
			}
			checkedEdges++
		}
		if checkedEdges == 0 {
			t.Fatalf("ITF %s contained 0 OP_PRODUCE_BLOCK edges", tracePath)
		}
	}

	t.Run("OnlineUpgradeBlockCryptoITF", func(t *testing.T) {
		replayBlockEdges(t, onlinePath, 88951, false)
	})
	t.Run("FreshGenesisBlockCryptoITF", func(t *testing.T) {
		replayBlockEdges(t, freshPath, 88952, true)
	})
}
