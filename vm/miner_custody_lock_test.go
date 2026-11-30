package vm

import (
	"dex/assetid"
	"fmt"
	"reflect"
	"testing"

	chainpkg "dex/frost/chain"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
	"google.golang.org/protobuf/proto"
)

func seedCustodyLockExit(t *testing.T, sv StateView, hot string) {
	t.Helper()
	seedMinerTestAccount(t, sv, &pb.Account{Address: hot, RewardAddress: hot}, "7", "125")
	putMigrationProto(t, sv, keys.KeyMinerExitRecord(hot), &pb.MinerExitRecord{MinerAddress: hot, RewardAddress: hot, ExitHeight: 1})
}

func TestMinerCustodyLockStopsMiningWithoutUnlockingCustody(t *testing.T) {
	sv := NewMockStateView()
	hot := newMinerTestKey(t).GetAddress()
	seedMinerTestAccount(t, sv, &pb.Account{Address: hot, RewardAddress: hot, IsMiner: true}, "7", "125")
	putMigrationProto(t, sv, keys.KeyFrostVaultState("btc", 0), custodyLockVault(hot, "btc"))
	tx := &pb.MinerTx{Base: &pb.BaseMessage{TxId: "custody-stop", FromAddress: hot, ExecutedHeight: 1}, Op: pb.OrderOp_REMOVE}
	ops, receipt, err := (&MinerTxHandler{}).DryRun(&pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: tx}}, sv)
	if err != nil || receipt.Status != "SUCCEED" {
		t.Fatalf("stop mining failed: %+v %v", receipt, err)
	}
	applyMinerTestOps(sv, ops)
	if err := (&Executor{}).processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: 101}}, sv); err != nil {
		t.Fatal(err)
	}
	assertCustodyLock(t, sv, hot, true)
}

func TestMinerCustodyLockAuthorizedHandoverReleasesOldMember(t *testing.T) {
	sv := NewMockStateView()
	hot := newMinerTestKey(t).GetAddress()
	seedCustodyLockExit(t, sv, hot)
	oldPriv, oldPub := migrationTestKey(t, 2)
	_, newPub := migrationTestKey(t, 3)
	templateHash := chainpkg.EmptyMigrationTemplateHash()
	intent := &pb.FrostVaultMigrationState{MigrationId: chainpkg.MigrationID("btc", 0, 2), Chain: "btc", VaultId: 0,
		OldEpoch: 1, NewEpoch: 2, OldGroupPubkey: oldPub, NewGroupPubkey: newPub,
		TemplateHash: templateHash, NoFunds: true, Status: migrationStatusIntentFinalized, IntentHeight: 40}
	intent.IntentHash = chainpkg.MigrationIntentHash("btc", 0, 1, 2, oldPub, newPub, templateHash, true)
	transition := seedBTCMigrationIntent(t, sv, oldPub, newPub, intent)
	transition.OldCommitteeMembers = []string{hot}
	if err := setTransitionStateWithIndex(sv, keys.KeyFrostVaultTransition("btc", 0, 2), transition); err != nil {
		t.Fatal(err)
	}
	vault := custodyLockVault(hot, "btc")
	vault.GroupPubkey, vault.SignAlgo = oldPub, transition.SignAlgo
	putMigrationProto(t, sv, keys.KeyFrostVaultState("btc", 0), vault)
	block := &pb.Block{Header: &pb.BlockHeader{Height: 101}}
	if err := (&Executor{}).processMinerExitUnlocks(block, sv); err != nil {
		t.Fatal(err)
	}
	assertCustodyLock(t, sv, hot, true)
	authorization, err := schnorr.Sign(oldPriv, intent.IntentHash)
	if err != nil {
		t.Fatal(err)
	}
	_, guardianPriv := btcDualTestKeys()
	guardianSig, err := schnorr.Sign(guardianPriv, intent.IntentHash)
	if err != nil {
		t.Fatal(err)
	}
	req := &pb.FrostVaultTransitionSignedTx{Base: &pb.BaseMessage{TxId: "custody-handover", FromAddress: hot, ExecutedHeight: 102},
		Chain: "btc", OldVaultId: 0, NewVaultId: 0, EpochId: 2, MigrationId: intent.MigrationId,
		MsgHash: intent.IntentHash, Signature: authorization.Serialize(), TemplateHash: templateHash, GuardianSigs: [][]byte{guardianSig.Serialize()}}
	_, receipt, err := (&FrostVaultTransitionSignedTxHandler{}).DryRun(&pb.AnyTx{Content: &pb.AnyTx_FrostVaultTransitionSignedTx{FrostVaultTransitionSignedTx: req}}, sv)
	if err != nil || receipt.Status != "SUCCEED" {
		t.Fatalf("authorized handover failed: %+v %v", receipt, err)
	}
	assertPermanentMigrationDelivery(t, sv, intent.MigrationId)
	block.Header.Height = 102
	if err := (&Executor{}).processMinerExitUnlocks(block, sv); err != nil {
		t.Fatal(err)
	}
	assertCustodyLock(t, sv, hot, false)
}

func custodyLockVault(hot, chain string) *pb.FrostVaultState {
	return &pb.FrostVaultState{Chain: chain, VaultId: 0, KeyEpoch: 1, Status: VaultStatusActive,
		GroupPubkey: []byte{1}, CommitteeMembers: []string{hot}, CommitteeThreshold: 1,
		ActiveSinceHeight: 1, NextCommitteeReviewHeight: 120961}
}

func assertCustodyLock(t *testing.T, sv StateView, hot string, held bool) {
	t.Helper()
	balance := GetBalance(sv, hot, assetid.FB)
	wantLocked, wantAvailable := "0", "132"
	if held {
		wantLocked, wantAvailable = "125", "7"
	}
	if balance.MinerLockedBalance != wantLocked || balance.Balance != wantAvailable {
		t.Fatalf("held=%v locked=%s available=%s", held, balance.MinerLockedBalance, balance.Balance)
	}
	if _, exists, err := sv.Get(keys.KeyMinerExitRecord(hot)); err != nil || exists != held {
		t.Fatalf("held=%v exit exists=%v err=%v", held, exists, err)
	}
}

func TestMinerCustodyLockServingMemberWithoutTransition(t *testing.T) {
	sv := NewMockStateView()
	hot := newMinerTestKey(t).GetAddress()
	seedCustodyLockExit(t, sv, hot)
	putMigrationProto(t, sv, keys.KeyFrostVaultState("btc", 0), custodyLockVault(hot, "btc"))
	tracker := liveness.NewTracker(liveness.DefaultConfig())
	if _, err := tracker.RegisterMinerAtHeight(sv, hot, MinMinerStake.Uint64(), 0); err != nil {
		t.Fatal(err)
	}
	if err := tracker.RemoveMiner(sv, hot, 1); err != nil {
		t.Fatal(err)
	}
	if err := (&Executor{LivenessTracker: tracker}).processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: 101}}, sv); err != nil {
		t.Fatal(err)
	}
	assertCustodyLock(t, sv, hot, true)
	if !tracker.IsRegistered(hot) {
		t.Fatal("serving custodian was unregistered")
	}
}

                                                                             
                                                                                   
func TestFormalMinerCustodyLockDecisionMatrix(t *testing.T) {
	for mask := 0; mask < 32; mask++ {
		t.Run(fmt.Sprint(mask), func(t *testing.T) {
			sv := NewMockStateView()
			hot := fmt.Sprintf("0x%040x", mask+1)
			seedCustodyLockExit(t, sv, hot)
			for i, chain := range []string{"btc", "eth"} {
				if mask&(1<<i) != 0 {
					putMigrationProto(t, sv, keys.KeyFrostVaultState(chain, 0), custodyLockVault(hot, chain))
				}
			}
			if mask&12 != 0 {
				transition := &pb.VaultTransitionState{Chain: "btc", VaultId: 0, EpochId: 2, Lifecycle: VaultLifecycleDraining, DkgStatus: DKGStatusKeyReady}
				if mask&4 != 0 {
					transition.OldCommitteeMembers = []string{hot}
				}
				if mask&8 != 0 {
					transition.NewCommitteeMembers = []string{hot}
				}
				if err := setTransitionStateWithIndex(sv, keys.KeyFrostVaultTransition("btc", 0, 2), transition); err != nil {
					t.Fatal(err)
				}
			}
			height := uint64(100)
			if mask&16 != 0 {
				height = 101
			}
			if err := (&Executor{}).processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: height}}, sv); err != nil {
				t.Fatal(err)
			}
			assertCustodyLock(t, sv, hot, mask&15 != 0 || mask&16 == 0)
		})
	}
}

func TestMinerCustodyLockReleaseRequiresEveryVault(t *testing.T) {
	sv := NewMockStateView()
	hot := newMinerTestKey(t).GetAddress()
	seedCustodyLockExit(t, sv, hot)
	for _, chain := range []string{"btc", "eth"} {
		putMigrationProto(t, sv, keys.KeyFrostVaultState(chain, 0), custodyLockVault(hot, chain))
	}
	for i, chain := range []string{"btc", "eth"} {
		vault := custodyLockVault("replacement", chain)
		vault.KeyEpoch = 2
		putMigrationProto(t, sv, keys.KeyFrostVaultState(chain, 0), vault)
		                                                                          
		transition := &pb.VaultTransitionState{Chain: chain, VaultId: 0, EpochId: 2, Lifecycle: VaultLifecycleActive, DkgStatus: DKGStatusKeyReady, OldCommitteeMembers: []string{hot}, NewCommitteeMembers: []string{"replacement"}}
		if err := setTransitionStateWithIndex(sv, keys.KeyFrostVaultTransition(chain, 0, 2), transition); err != nil {
			t.Fatal(err)
		}
		if err := (&Executor{}).processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: uint64(101 + i)}}, sv); err != nil {
			t.Fatal(err)
		}
		assertCustodyLock(t, sv, hot, i == 0)
	}
}

func TestMinerCustodyLockMalformedVaultIsAtomic(t *testing.T) {
	for _, kind := range []string{"scan", "decode", "key", "missing-committee"} {
		t.Run(kind, func(t *testing.T) {
			base := newFormalMinerExitStateView()
			hot := newMinerTestKey(t).GetAddress()
			seedCustodyLockExit(t, base, hot)
			vault := custodyLockVault(hot, "btc")
			raw, _ := proto.Marshal(vault)
			switch kind {
			case "decode":
				raw = []byte{255}
			case "key":
				vault.Chain = "eth"
				raw, _ = proto.Marshal(vault)
			case "missing-committee":
				vault.CommitteeMembers = nil
				raw, _ = proto.Marshal(vault)
			}
			base.Set(keys.KeyFrostVaultState("btc", 0), raw)
			var sv StateView = base
			if kind == "scan" {
				sv = formalMinerExitFaultView{StateView: base, scanErrorKey: keys.KeyFrostVaultStatePrefix()}
			}
			before := base.Diff()
			if err := (&Executor{}).processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: 101}}, sv); err == nil {
				t.Fatal("untrusted custody state must fail closed")
			}
			if !reflect.DeepEqual(before, base.Diff()) {
				t.Fatal("failed custody check mutated state")
			}
			assertCustodyLock(t, base, hot, true)
		})
	}
}
