package vm

import (
	"bytes"
	"crypto/sha256"
	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/rent"
	statedb "dex/stateDB"
	"dex/types"
	"encoding/hex"
	"fmt"
	"math/big"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

func mustPanic(t *testing.T, label string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r == nil {
			t.Fatalf("%s: expected panic, but completed normally", label)
		}
	}()
	fn()
}

func marshalBalRec(addr, token, avail string) []byte {
	data, err := proto.Marshal(&pb.TokenBalanceRecord{
		Address: addr, Token: token, Balance: &pb.TokenBalance{Balance: avail},
	})
	if err != nil {
		panic(err)
	}
	return data
}

func TestA2PhaseConservationNegativeControls(t *testing.T) {
	const (
		addrA = "0x00000000000000000000000000000000000000aa"
		addrB = "0x00000000000000000000000000000000000000bb"
	)
	base := map[string][]byte{
		keys.KeyBalance(addrA, FeeToken): marshalBalRec(addrA, FeeToken, "1000"),
		keys.KeyBalance(addrB, FeeToken): marshalBalRec(addrB, FeeToken, "1000"),
	}
	readFn := func(k string) ([]byte, error) {
		if v, ok := base[k]; ok {
			return cloneBytes(v), nil
		}
		return nil, statedb.ErrNotFound
	}

	                                                                                 
	t.Run("cross_phase_masking_caught_in_phase1", func(t *testing.T) {
		sv := NewStateView(readFn, nil).(*overlayStateView)
		sv.Set(keys.KeyBalance(addrA, FeeToken), marshalBalRec(addrA, FeeToken, "1100"))
		if err := sv.PrefetchMissingOldValues(); err != nil {
			t.Fatal(err)
		}
		mustPanic(t, "phase1 +100", func() {
			AuditGlobalConservationDiffWithStats(sv.NonQueryAuditDiff(), 1, readFn)
		})
	})

	                                                                               
	t.Run("phase1_negative_balance_cannot_be_hidden_by_phase2_del", func(t *testing.T) {
		sv := NewStateView(readFn, nil).(*overlayStateView)
		sv.Set(keys.KeyBalance(addrA, FeeToken), marshalBalRec(addrA, FeeToken, "-50"))
		if err := sv.PrefetchMissingOldValues(); err != nil {
			t.Fatal(err)
		}
		mustPanic(t, "phase1 negative balance", func() {
			SanityCheckBalanceDiff(sv.NonQueryAuditDiff(), 1)
		})
	})

	                                                                                          
	t.Run("phase2_standalone_violation_panics", func(t *testing.T) {
		sv := NewStateView(readFn, nil).(*overlayStateView)
		                                          
		sv.Set(keys.KeyBalance(addrA, FeeToken), marshalBalRec(addrA, FeeToken, "900"))
		sv.Set(keys.KeyBalance(addrB, FeeToken), marshalBalRec(addrB, FeeToken, "1100"))
		if err := sv.PrefetchMissingOldValues(); err != nil {
			t.Fatal(err)
		}
		p1Diff := sv.NonQueryAuditDiff()
		SanityCheckBalanceDiff(p1Diff, 1)
		AuditGlobalConservationDiffWithStats(p1Diff, 1, readFn)

		sv.BeginPhaseTracking()
		                                    
		sv.Set(keys.KeyBalance(addrB, FeeToken), marshalBalRec(addrB, FeeToken, "1101"))
		if err := sv.PrefetchPhaseMissingOldValues(); err != nil {
			t.Fatal(err)
		}
		p2Diff := conservationAuditDiff(sv.PhaseDiff())
		mustPanic(t, "phase2 +1 mismatch", func() {
			AuditGlobalConservationDiffWithStats(p2Diff, 1, sv.Phase1ReadFn())
		})

		                            
		sv.Set(keys.KeyBalance(addrA, FeeToken), marshalBalRec(addrA, FeeToken, "-1"))
		mustPanic(t, "phase2 negative balance", func() {
			SanityCheckBalanceDiff(conservationAuditDiff(sv.PhaseDiff()), 1)
		})
	})

	                                                                                                   
	t.Run("phase2_revert_preserves_s0_and_clean_phase2_audit", func(t *testing.T) {
		sv := NewStateView(readFn, nil).(*overlayStateView)
		sv.Set(keys.KeyBalance(addrA, FeeToken), marshalBalRec(addrA, FeeToken, "900"))
		sv.Set(keys.KeyBalance(addrB, FeeToken), marshalBalRec(addrB, FeeToken, "1100"))
		if err := sv.PrefetchMissingOldValues(); err != nil {
			t.Fatal(err)
		}
		sv.BeginPhaseTracking()
		snap := sv.Snapshot()
		                                                                    
		sv.Set(keys.KeyBalance(addrA, FeeToken), marshalBalRec(addrA, FeeToken, "123456"))
		newKey := keys.KeyBalance("0x00000000000000000000000000000000000000cc", FeeToken)
		sv.Set(newKey, marshalBalRec("0x00000000000000000000000000000000000000cc", FeeToken, "999"))
		if err := sv.Revert(snap); err != nil {
			t.Fatal(err)
		}
		if err := sv.PrefetchPhaseMissingOldValues(); err != nil {
			t.Fatal(err)
		}
		p2 := conservationAuditDiff(sv.PhaseDiff())
		for _, op := range p2 {
			if op.Key == newKey {
				t.Fatalf("reverted new key %s leaked into PhaseDiff", newKey)
			}
		}
		SanityCheckBalanceDiff(p2, 1)
		AuditGlobalConservationDiffWithStats(p2, 1, sv.Phase1ReadFn())

		                                                              
		finalDiff := sv.Diff()
		for _, op := range finalDiff {
			if op.Key == keys.KeyBalance(addrA, FeeToken) {
				if !op.HasOldValue || !op.OldValueAuthoritative || !bytes.Equal(op.OldValue, base[op.Key]) {
					t.Fatalf("finalDiff S0 OldValue corrupted: has=%v auth=%v", op.HasOldValue, op.OldValueAuthoritative)
				}
			}
		}
	})

	                                                                                                            
	t.Run("coalesce_fastpath_and_slowpath_fallbacks", func(t *testing.T) {
		ordered := []WriteOp{
			{Key: "a", Value: []byte("1")},
			{Key: "b", Value: []byte("2")},
			{Key: "c", Value: []byte("3")},
		}
		got := coalesceWriteOpsForConservation(ordered)
		if &got[0] != &ordered[0] {
			t.Fatal("expected zero-copy fast path for strictly ordered unique diff")
		}

		dup := []WriteOp{
			{Key: "b", Value: []byte("2a"), OldValue: []byte("old-b-1"), OldExists: true, HasOldValue: true, OldValueAuthoritative: true},
			{Key: "a", Value: []byte("1")},
			{Key: "b", Value: []byte("2b"), OldValue: []byte("old-b-2"), OldExists: true, HasOldValue: true, OldValueAuthoritative: true},
		}
		merged := coalesceWriteOpsForConservation(dup)
		if len(merged) != 2 || merged[0].Key != "a" || merged[1].Key != "b" ||
			string(merged[1].Value) != "2b" || string(merged[1].OldValue) != "old-b-1" {
			t.Fatalf("unexpected duplicate coalesce result: %+v", merged)
		}
	})
}

func TestA2PhaseAuditScaleAndActivitySeq(t *testing.T) {
	                                                                                      
	const phase1Keys = 50000
	baseSpotKey := keys.KeySpotLastPrice("BTC_USDT")
	newSpotKey := keys.KeySpotLastPrice("ETH_USDT")
	base := map[string][]byte{
		baseSpotKey: big.NewInt(50000).Bytes(),
	}
	sv := NewStateView(func(k string) ([]byte, error) {
		if v, ok := base[k]; ok {
			return cloneBytes(v), nil
		}
		return nil, statedb.ErrNotFound
	}, nil).(*overlayStateView)
	sv.BindActivityObservation(true)

	for i := 0; i < phase1Keys; i++ {
		sv.Set(fmt.Sprintf("v1_future_acc_order_u_%06d", i), []byte("x"))
	}
	sv.Set(baseSpotKey, big.NewInt(60000).Bytes())
	sv.Set(newSpotKey, big.NewInt(3000).Bytes())
	actPrefix := keys.KeyUserActivityHeightPrefix("0x00000000000000000000000000000000000000aa", 5)
	s0, err := sv.NextUserActivitySeq(actPrefix)
	if err != nil || s0 != 0 {
		t.Fatalf("phase1 seq0=%d err=%v", s0, err)
	}
	sv.Set(keys.KeyUserActivity("0x00000000000000000000000000000000000000aa", 5, s0), []byte("a0"))
	sv.ensureOverlayIndexLocked()

	sv.BeginPhaseTracking()

	                                                                                                   
	prevPrices, err := sv.PreBlockValuesForPrefix(keys.KeySpotLastPricePrefix())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(prevPrices[baseSpotKey], base[baseSpotKey]) {
		t.Fatalf("expected S0 price for BTC_USDT, got %x", prevPrices[baseSpotKey])
	}
	if val, present := prevPrices[newSpotKey]; !present || val != nil {
		t.Fatalf("expected present nil S0 for newly created ETH_USDT, got present=%v val=%x", present, val)
	}

	                                                                                     
	s1, err := sv.NextUserActivitySeq(actPrefix)
	if err != nil || s1 != 1 {
		t.Fatalf("phase2 seq1=%d err=%v, want 1", s1, err)
	}

	                                               
	for i := 0; i < 5; i++ {
		a := fmt.Sprintf("0x000000000000000000000000000000000000%04x", 0x100+i)
		b := fmt.Sprintf("0x000000000000000000000000000000000000%04x", 0x200+i)
		sv.Set(keys.KeyBalance(a, FeeToken), marshalBalRec(a, FeeToken, "0"))
		sv.Set(keys.KeyBalance(b, FeeToken), marshalBalRec(b, FeeToken, "0"))
	}
	if err := sv.PrefetchPhaseMissingOldValues(); err != nil {
		t.Fatal(err)
	}
	p2Diff := conservationAuditDiff(sv.PhaseDiff())
	if len(p2Diff) != 10 {
		t.Fatalf("Phase 2 audit diff must be O(H)=10, got %d", len(p2Diff))
	}
	stats := AuditGlobalConservationDiffWithStats(p2Diff, 5, sv.Phase1ReadFn())
	if stats.InputOps != 10 {
		t.Fatalf("Phase 2 audit InputOps=%d, want 10", stats.InputOps)
	}
}

func TestA2DualArchitectureCommitParity(t *testing.T) {
	                                                                          
	                                                                             
	for _, observer := range []bool{false, true} {
		t.Run(fmt.Sprintf("observer_%v", observer), func(t *testing.T) {
			mkEnv := func() (*db.Manager, *Executor, *pb.Block) {
				cfg := config.DefaultConfig()
				cfg.Database.StateDB.ShardHexWidth = 1
				cfg.Database.StateDB.CheckpointEvery = 1_000_000
				mgr, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("a2-parity", 0), cfg)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { mgr.Close() })
				mgr.InitWriteQueue(4096, time.Hour)

				reg := NewHandlerRegistry()
				if err := RegisterDefaultHandlers(reg); err != nil {
					t.Fatal(err)
				}
				ex := NewExecutor(mgr, reg, nil)
				ex.SetExplorerObserver(observer)
				ex.SetNetworkChainID(999)

				const (
					alice    = "0x00000000000000000000000000000000000000a1"
					bob      = "0x00000000000000000000000000000000000000b2"
					proposer = "0x00000000000000000000000000000000000000f1"
				)
				seed := NewStateView(nil, nil)
				seed.Set(keys.KeyToken(FeeToken), custodyTimingMarshal(t, &pb.Token{Address: FeeToken, TotalSupply: "1000000000000"}))
				seed.Set(keys.KeyToken("USDT"), custodyTimingMarshal(t, &pb.Token{Address: "USDT", TotalSupply: "1000000000000"}))
				for _, addr := range []string{alice, bob, proposer} {
					giveSpotAccount(t, seed, addr)
				}
				SetBalance(seed, alice, FeeToken, &pb.TokenBalance{Balance: "5000000000"})
				SetBalance(seed, bob, FeeToken, &pb.TokenBalance{Balance: "100000"})                                            
				diff := seed.Diff()
				ops := make([]interface{}, len(diff))
				for i := range diff {
					ops[i] = &diff[i]
				}
				if _, err := mgr.SyncFinalizedStateUpdatesForBlock(1, "genesis", ops, false); err != nil {
					t.Fatal(err)
				}
				if err := mgr.ForceFlush(); err != nil {
					t.Fatal(err)
				}
				preRoot, _ := statedb.ReadFingerprintFromProvider(mgr)
				body := []*pb.AnyTx{
					{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
						Base:         &pb.BaseMessage{TxId: "tx-1", FromAddress: alice, Fee: "1000", Nonce: 0},
						To:           bob,
						TokenAddress: FeeToken,
						Amount:       "50000",
					}}},
				}
				acc := sha256.Sum256(nil)
				for _, tx := range body {
					h := sha256.New()
					h.Write(acc[:])
					h.Write([]byte(tx.GetTxId()))
					copy(acc[:], h.Sum(nil))
				}
				txsHash := hex.EncodeToString(acc[:])
				th := types.BlockHeader{
					Height: 2, ParentID: "genesis", Timestamp: 1700000002,
					StateRoot: string(preRoot), TxHash: txsHash,
					Proposer: proposer, Miner: keys.KeyNode() + proposer,
				}
				blk := &pb.Block{
					BlockHash: th.ComputeIDForChain(999),
					Header: &pb.BlockHeader{
						Height:        2,
						PrevBlockHash: "genesis",
						Miner:         keys.KeyNode() + proposer,
						StateRoot:     preRoot,
						TxsHash:       txsHash,
						Timestamp:     1700000002,
					},
					Body: body,
				}
				return mgr, ex, blk
			}

			                                        
			mgrNew, exNew, blkNew := mkEnv()
			if err := exNew.CommitFinalizedBlock(blkNew); err != nil {
				t.Fatalf("CommitFinalizedBlock failed: %v", err)
			}
			newRoot, _ := statedb.ReadFingerprintFromProvider(mgrNew)

			                                                              
			mgrOld, exOld, blkOld := mkEnv()
			resOld, err := exOld.buildSpecResult(blkOld, false)
			if err != nil || !resOld.Valid {
				t.Fatalf("legacy buildSpecResult: %v %+v", err, resOld)
			}
			refSV := NewStateViewWithLimitScanOrderedBatchKeysAndFuture(exOld.ReadFn, exOld.BatchReadFn, exOld.ScanFn, exOld.ScanWithLimitFn, exOld.ScanWithLimitReverseFn, exOld.ScanWithLimitOrderedFn, exOld.ScanWithLimitAfterFn, exOld.ScanKeysOrderedFn, exOld.ScanKeysAfterFn, exOld.ScanFutureOrderbookFn, exOld.ScanFutureOrderbookVisitFn).(*overlayStateView)
			refSV.BindNetworkChainID(exOld.networkChainID)
			refSV.BindActivityObservation(exOld.explorerObserver)
			applyWriteOpsToStateView(refSV, resOld.Diff)
			exOld.processFrostDkgTimeouts(blkOld, refSV)
			latestTop, _, err := exOld.processLivenessHooks(blkOld, refSV)
			if err != nil {
				t.Fatal(err)
			}
			exOld.processFrostAutoTransitions(blkOld, latestTop, refSV)
			if err := exOld.processFrostMigrationIntents(blkOld, refSV); err != nil {
				t.Fatal(err)
			}
			if err := exOld.processMinerExitUnlocks(blkOld, refSV); err != nil {
				t.Fatal(err)
			}
			if _, _, err := exOld.processRentHooks(blkOld, refSV, resOld.Diff); err != nil {
				t.Fatal(err)
			}
			if err := refSV.PrefetchMissingOldValues(); err != nil {
				t.Fatal(err)
			}
			refFinalDiff := refSV.Diff()
			nodeDiff := finalizedNodeDiff(refFinalDiff)
			if _, err := exOld.syncFinalizedState(blkOld.Header.Height, blkOld.BlockHash, nodeDiff, false); err != nil {
				t.Fatal(err)
			}
			oldRoot, _ := statedb.ReadFingerprintFromProvider(mgrOld)

			if !bytes.Equal(newRoot, oldRoot) {
				t.Fatalf("StateRoot drift between single-view and two-view: new=%x old=%x", newRoot, oldRoot)
			}
			                                                                           
			if _, err := mgrNew.Get(keys.KeyRentState("0x00000000000000000000000000000000000000b2")); err != nil {
				t.Fatalf("expected bob rent state to exist: %v", err)
			}
			if v, err := mgrNew.Get(keys.KeyRentState("0x00000000000000000000000000000000000000a1")); err == nil && len(v) > 0 {
				t.Fatalf("expected exempt alice to have no rent state, got %s", string(v))
			}
			_ = rent.DefaultPolicy()
		})
	}
}
