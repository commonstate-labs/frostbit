package vm

import (
	"bytes"
	"dex/assetid"
	"fmt"
	"reflect"
	"strconv"
	"testing"
	"time"

	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"google.golang.org/protobuf/proto"
)

                                                                        
                                                                              
                                                                          
                                                                             
func TestMinerFundedHandoverPersistsPartialMigrationAndUnlocksOnce(t *testing.T) {
	for _, protection := range []string{"released", "retained-new-committee", "other-serving-vault"} {
		t.Run(protection, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.Database.StateDB.ShardHexWidth = 1
			cfg.Database.StateDB.CheckpointEvery = 1000000
			dir := t.TempDir()
			var manager *db.Manager
			open := func() {
				var err error
				manager, err = db.NewManagerWithConfig(dir, logs.NewNodeLogger("funded-handover", 0), cfg)
				if err != nil {
					t.Fatal(err)
				}
				manager.InitWriteQueue(1024, time.Hour)
			}
			open()
			t.Cleanup(func() { manager.Close() })
			view := func() StateView {
				sv := NewStateViewWithLimitScanOrderedAndBatch(manager.Get, manager.GetKVs, manager.Scan,
					manager.ScanKVWithLimit, manager.ScanKVWithLimitReverse, manager.ScanKVWithLimitOrdered, manager.ScanKVWithLimitOrderedAfter)
				sv.(interface{ BindNetworkChainID(uint64) }).BindNetworkChainID(51025)
				return sv
			}
			commit := func(height uint64, sv StateView, audit bool) {
				if audit {
					AuditGlobalConservationDiff(sv.Diff(), height, manager.Get)
				}
				ops := []interface{}{}
				for _, op := range sv.Diff() {
					copy := op
					ops = append(ops, &copy)
					if !keys.IsStatefulKey(op.Key) {
						if op.Del {
							manager.EnqueueDelete(op.Key)
						} else {
							manager.EnqueueSet(op.Key, string(op.Value))
						}
					}
				}
				if _, err := manager.SyncStateUpdates(height, ops); err != nil {
					t.Fatal(err)
				}
				if err := manager.ForceFlush(); err != nil {
					t.Fatal(err)
				}
			}
			seed := view()
			for _, op := range seedBTCIsolationMigration(t, 2).Diff() {
				if op.Del {
					seed.Del(op.Key)
				} else {
					seed.Set(op.Key, op.Value)
				}
			}
			hotSigner := newMinerTestKey(t)
			hot := hotSigner.GetAddress()
			replacement := fmt.Sprintf("0x%040x", 3)
			vaultConfig := testVaultCommitteePolicyConfig("btc", 4)
			vaultConfig.BtcNetwork, vaultConfig.BtcFeeSatsPerVbyte, vaultConfig.DepositDexChainId = "mainnet", 25, 51025
			putMigrationProto(t, seed, keys.KeyFrostVaultConfig("btc", 0), vaultConfig)
			transitionKey := keys.KeyFrostVaultTransition("btc", 0, 2)
			raw, _, _ := seed.Get(transitionKey)
			var transition pb.VaultTransitionState
			if err := proto.Unmarshal(raw, &transition); err != nil {
				t.Fatal(err)
			}
			transition.OldCommitteeMembers = []string{hot}
			transition.NewCommitteeMembers = []string{replacement}
			if protection == "retained-new-committee" {
				transition.NewCommitteeMembers = []string{hot}
			}
			                                                                   
			                                                                 
			seed.Del(transitionKey)
			seed.Del(keys.KeyFrostVaultTransitionActive("btc", 0, 2))
			var vault pb.FrostVaultState
			raw, _, _ = seed.Get(keys.KeyFrostVaultState("btc", 0))
			if err := proto.Unmarshal(raw, &vault); err != nil {
				t.Fatal(err)
			}
			vault.CommitteeMembers, vault.CommitteeThreshold = []string{hot}, 1
			vault.ActiveSinceHeight, vault.NextCommitteeReviewHeight = 1, 1+protocol.VaultCommitteeTermBlocks
			putMigrationProto(t, seed, keys.KeyFrostVaultState("btc", 0), &vault)
			if protection == "other-serving-vault" {
				putMigrationProto(t, seed, keys.KeyFrostVaultState("eth", 0), custodyLockVault(hot, "eth"))
			}
			tracker := liveness.NewTracker(liveness.DefaultConfig())
			for i := 0; i < 20; i++ {
				signer := newMinerTestKey(t)
				if i == 0 {
					signer = hotSigner
				}
				address := signer.GetAddress()
				if i == 1 && protection != "retained-new-committee" {
					transition.NewCommitteeMembers = []string{address}
				}
				index, err := tracker.RegisterMinerAtHeight(seed, address, protocol.MinMinerStakeRaw, 0)
				if err != nil {
					t.Fatal(err)
				}
				seedMinerTestAccount(t, seed, &pb.Account{Address: address, RewardAddress: address, IsMiner: true, Index: uint64(index), PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): signer.PublicKeyBytes()}}}, "7", strconv.FormatUint(protocol.MinMinerStakeRaw, 10))
				seed.Set(keys.KeyIndexToAccount(uint64(index)), []byte(keys.KeyAccount(address)))
			}
			commit(1, seed, false)                                                       
			tracker.SetStore(manager)
			executor := &Executor{DB: manager, LivenessTracker: tracker}
			due := uint64(1 + protocol.VaultCommitteeTermBlocks)
			exitHeight := due - 101
			sv := view()
			remove := &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: &pb.MinerTx{Base: &pb.BaseMessage{TxId: "funded-custody-stop", FromAddress: hot, ExecutedHeight: exitHeight}, Op: pb.OrderOp_REMOVE}}}
			ops, receipt, err := (&MinerTxHandler{}).DryRun(remove, sv)
			if err != nil || receipt.Status != "SUCCEED" {
				t.Fatalf("REMOVE failed: %+v %v", receipt, err)
			}
			applyMinerTestOps(sv, ops)
			if _, _, err := executor.processLivenessHooks(&pb.Block{Header: &pb.BlockHeader{Height: exitHeight}, Body: []*pb.AnyTx{remove}}, sv); err != nil {
				t.Fatal(err)
			}
			commit(exitHeight, sv, true)
			sv = view()
			transition.TriggerHeight = due
			if err := setTransitionStateWithIndex(sv, transitionKey, &transition); err != nil {
				t.Fatal(err)
			}
			if err := executor.processFrostMigrationIntents(&pb.Block{Header: &pb.BlockHeader{Height: due}}, sv); err != nil {
				t.Fatal(err)
			}
			parent := loadBTCIsolationMigrationParent(t, sv)
			if parent.NoFunds || parent.BtcChildCount != 2 || parent.Status != migrationStatusIntentFinalized {
				t.Fatalf("wrong funded intent: %+v", parent)
			}
			if err := executor.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: due}}, sv); err != nil {
				t.Fatal(err)
			}
			minerFundedAssertCustody(t, sv, hot, true)
			first := btcIsolationMigrationSignedForTest(t, sv, parent, 1)
			first.GetBase().FromAddress, first.GetBase().ExecutedHeight = hot, due+1
			bad := proto.Clone(first).(*pb.AnyTx)
			bad.GetFrostVaultTransitionSignedTx().GuardianSigs[0][0] ^= 1
			before := sv.Diff()
			if _, receipt, err := (&FrostVaultTransitionSignedTxHandler{}).DryRun(bad, sv); err == nil || receipt.Status != "FAILED" {
				t.Fatal("accepted bad funded guardian signature")
			}
			if !reflect.DeepEqual(before, sv.Diff()) {
				t.Fatal("bad child partially changed funds or custody")
			}
			childIO := &btcIsolationMigrationIOView{StateView: sv}
			if _, receipt, err := (&FrostVaultTransitionSignedTxHandler{}).DryRun(first, childIO); err != nil || receipt.Status != "SUCCEED" {
				t.Fatalf("first child: %+v %v", receipt, err)
			}
			if childIO.unboundedUTXOScans != 0 || len(childIO.scans) != 0 || childIO.batches > 3 || childIO.batchKeys > 4 {
				t.Fatalf("partial migration amplified reads: scans=%d unbounded=%d batches=%d keys=%d", len(childIO.scans), childIO.unboundedUTXOScans, childIO.batches, childIO.batchKeys)
			}
			if err := executor.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: due + 1}}, sv); err != nil {
				t.Fatal(err)
			}
			minerFundedAssertCustody(t, sv, hot, true)
			commit(due+1, sv, true)
			                                                             
			rootBeforeRestart := append([]byte(nil), manager.GetStateFingerprint()...)
			manager.Close()
			open()
			if !bytes.Equal(rootBeforeRestart, manager.GetStateFingerprint()) {
				t.Fatal("restart changed funded checkpoint state root")
			}
			tracker = liveness.NewTracker(liveness.DefaultConfig())
			tracker.SetStore(manager)
			executor = &Executor{DB: manager, LivenessTracker: tracker}
			sv = view()
			parent = loadBTCIsolationMigrationParent(t, sv)
			if parent.BtcSignedChildCount != 1 || tracker.GetMinerState(hot) != int(liveness.StateFrozen) {
				t.Fatal("restart lost partial progress or frozen custodian")
			}
			if _, receipt, err := (&FrostVaultTransitionSignedTxHandler{}).DryRun(first, sv); err != nil || receipt.Status != "SUCCEED" {
				t.Fatalf("child replay: %+v %v", receipt, err)
			}
			if loadBTCIsolationMigrationParent(t, sv).BtcSignedChildCount != 1 {
				t.Fatal("replay counted first child twice")
			}
			second := btcIsolationMigrationSignedForTest(t, sv, parent, 2)
			second.GetBase().FromAddress, second.GetBase().ExecutedHeight = hot, due+2
			if _, receipt, err := (&FrostVaultTransitionSignedTxHandler{}).DryRun(second, sv); err != nil || receipt.Status != "SUCCEED" {
				t.Fatalf("second child: %+v %v", receipt, err)
			}
			if p := loadBTCIsolationMigrationParent(t, sv); p.Status != migrationStatusSigned || p.BtcSignedChildCount != 2 {
				t.Fatal("funded manifest not finished")
			}
			raw, _, _ = sv.Get(keys.KeyFrostVaultState("btc", 0))
			if err := proto.Unmarshal(raw, &vault); err != nil {
				t.Fatal(err)
			}
			if vault.KeyEpoch != 2 || !bytes.Equal(vault.GroupPubkey, transition.NewGroupPubkey) || vault.ActiveSinceHeight != due+2 || vault.NextCommitteeReviewHeight != due+2+protocol.VaultCommitteeTermBlocks {
				t.Fatalf("actual activation did not begin a full new term: %+v", &vault)
			}
			if err := executor.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: due + 2}}, sv); err != nil {
				t.Fatal(err)
			}
			held := protection != "released"
			minerFundedAssertCustody(t, sv, hot, held)
			if tracker.IsRegistered(hot) != held {
				t.Fatal("tracker registration disagrees with custody unlock")
			}
			commit(due+2, sv, true)
			sv = view()
			balanceBefore, _, _ := sv.Get(keys.KeyBalance(hot, assetid.FB))
			for i := 0; i < 2; i++ {
				if _, receipt, err := (&FrostVaultTransitionSignedTxHandler{}).DryRun(second, sv); err != nil || receipt.Status != "SUCCEED" {
					t.Fatalf("completed replay: %+v %v", receipt, err)
				}
				if err := executor.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: due + 3 + uint64(i)}}, sv); err != nil {
					t.Fatal(err)
				}
			}
			balanceAfter, _, _ := sv.Get(keys.KeyBalance(hot, assetid.FB))
			if !bytes.Equal(balanceBefore, balanceAfter) {
				t.Fatal("replay refunded stake twice")
			}
			minerFundedAssertCustody(t, sv, hot, held)
			assertPermanentFrostCopy(t, sv, keys.KeyFrostPermanentMigration(parent.MigrationId), keys.KeyArchiveFrostMigration(parent.MigrationId))
			for _, signed := range []*pb.AnyTx{first, second} {
				assertPermanentMigrationDelivery(t, sv, signed.GetFrostVaultTransitionSignedTx().MigrationId)
			}
			commit(due+4, sv, true)
			recovered := liveness.NewTracker(liveness.DefaultConfig())
			recovered.SetStore(manager)
			if recovered.IsRegistered(hot) != held {
				t.Fatal("durable unregister disagrees after handover")
			}
			t.Logf("20-miner funded checkpoint: 2 BTC children, 1 actual DB reopen/root equality, dual signatures, protection=%s, once-only refund=%v; first-child UTXO scans=0 batches=%d keys=%d", protection, !held, childIO.batches, childIO.batchKeys)
		})
	}
}

func minerFundedAssertCustody(t *testing.T, sv StateView, hot string, held bool) {
	t.Helper()
	locked, available := "0", strconv.FormatUint(protocol.MinMinerStakeRaw+7, 10)
	if held {
		locked, available = strconv.FormatUint(protocol.MinMinerStakeRaw, 10), "7"
	}
	balance := GetBalance(sv, hot, assetid.FB)
	if balance.MinerLockedBalance != locked || balance.Balance != available {
		t.Fatalf("held=%v locked=%s available=%s", held, balance.MinerLockedBalance, balance.Balance)
	}
	if _, exists, err := sv.Get(keys.KeyMinerExitRecord(hot)); err != nil || exists != held {
		t.Fatalf("held=%v exit=%v err=%v", held, exists, err)
	}
}
