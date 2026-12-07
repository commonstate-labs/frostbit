package main

import (
	"fmt"
	"os"
	"testing"

	"dex/formal/itftrace"
	"dex/keys"
	"dex/protocol"
)

                                                                                
                                                                             
                                                                           
func TestFormalBLS12381StartupReceiptITF(t *testing.T) {
	onlinePath := os.Getenv("DEX_FORMAL_ITF_BLS12381_ONLINE")
	if onlinePath == "" {
		t.Skip("DEX_FORMAL_ITF_BLS12381_ONLINE is set by formal/formal_bls12381_migration.ps1")
	}
	freshPath := os.Getenv("DEX_FORMAL_ITF_BLS12381_FRESH")
	if freshPath == "" {
		t.Fatal("DEX_FORMAL_ITF_BLS12381_FRESH must be set alongside DEX_FORMAL_ITF_BLS12381_ONLINE")
	}

	replayStartupEdges := func(t *testing.T, tracePath string, chainID uint64) {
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
		interval, err := tr.States[0].Int("certInterval")
		if err != nil {
			t.Fatal(err)
		}
		defer protocol.SetBLS12381ScheduleForTest(chainID, uint64(hPhaseA), uint64(hCut))()
		wantReceipt := protocol.BLS12381CutoverReceiptValue(chainID)

		                                                                            
		preH := uint64(0)
		if hCut > 1 {
			preH = uint64(hCut - 1)
		}
		if err := validatePersistedBLS12381CutoverState(&countingProtocolReader{data: map[string]string{}}, chainID, preH, uint64(interval)); err != nil {
			t.Fatalf("pre-cutover h=%d empty receipt rejected: %v", preH, err)
		}
		if err := validatePersistedBLS12381CutoverState(&countingProtocolReader{data: map[string]string{
			keys.KeyBLS12381CutoverReceipt(): wantReceipt,
		}}, chainID, preH, uint64(interval)); err == nil {
			t.Fatalf("pre-cutover h=%d accepted premature receipt", preH)
		}

		checkedEdges := 0
		for i := 1; i < len(tr.States); i++ {
			st := tr.States[i]
			op, err := st.Int("lastOp")
			if err != nil {
				t.Fatalf("state %d lastOp: %v", i, err)
			}
			if op != 5 {                    
				continue
			}
			h, err := st.Int("lastArg1")
			if err != nil {
				t.Fatalf("state %d lastArg1: %v", i, err)
			}
			mode, err := st.Int("lastArg2")
			if err != nil {
				t.Fatalf("state %d lastArg2: %v", i, err)
			}
			wantAllowed, err := st.Bool("lastAccepted")
			if err != nil {
				t.Fatalf("state %d lastAccepted: %v", i, err)
			}
			data := map[string]string{}
			switch mode {
			case 0:                
				data[keys.KeyBLS12381CutoverReceipt()] = wantReceipt
			case 1:                   
				            
			case 2:                       
				data[keys.KeyBLS12381CutoverReceipt()] = fmt.Sprintf("chain=%d;height=%d;algo=bls12381_g2;cert_version=4", chainID+1, hCut)
			case 3:                        
				data[keys.KeyBLS12381CutoverReceipt()] = fmt.Sprintf("chain=%d;height=%d;algo=bls12381_g2;cert_version=4", chainID, hCut+1)
			default:
				t.Fatalf("step %d unexpected startup mode %d", i, mode)
			}
			gotErr := validatePersistedBLS12381CutoverState(&countingProtocolReader{data: data}, chainID, uint64(h), uint64(interval))
			if (gotErr == nil) != wantAllowed {
				t.Fatalf("step %d startup h=%d mode=%d: prodAllowed=%v want=%v err=%v", i, h, mode, gotErr == nil, wantAllowed, gotErr)
			}
			checkedEdges++
		}
		if checkedEdges == 0 {
			t.Fatalf("ITF %s contained 0 OP_STARTUP_CHECK edges", tracePath)
		}
	}

	t.Run("OnlineUpgradeStartupReceiptITF", func(t *testing.T) {
		replayStartupEdges(t, onlinePath, 51991)
	})
	t.Run("FreshGenesisStartupReceiptITF", func(t *testing.T) {
		replayStartupEdges(t, freshPath, 51992)
	})
}
