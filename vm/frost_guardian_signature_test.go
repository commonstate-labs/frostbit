package vm

import (
	"bytes"
	"testing"

	"dex/keys"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

func buildVMGuardianSigAnyTx(chain string, vaultID uint32, epoch uint64, jobID string, templateHash []byte, sigs [][]byte) *pb.AnyTx {
	g := &pb.FrostGuardianSignatureTx{
		Base: &pb.BaseMessage{
			ChainId:        51025,
			Fee:            "0",
			ExecutedHeight: 77,
		},
		Chain:        chain,
		VaultId:      vaultID,
		KeyEpoch:     epoch,
		JobId:        jobID,
		TemplateHash: append([]byte(nil), templateHash...),
		Signatures:   cloneByteSlices(sigs),
	}
	anyTx := &pb.AnyTx{Content: &pb.AnyTx_FrostGuardianSignatureTx{FrostGuardianSignatureTx: g}}
	g.Base.TxId = anyTx.GenerateTxID()
	return anyTx
}

func TestFrostGuardianSignatureHandlerBTCWithdrawAndCleanup(t *testing.T) {
	sv, signed := btcDualSignedFixture(t)
	h := &FrostGuardianSignatureTxHandler{}

	                                                  
	forgedSigs := cloneByteSlices(signed.GuardianSigs)
	forgedSigs[0][0] ^= 1
	forgedTx := buildVMGuardianSigAnyTx("btc", signed.VaultId, signed.KeyEpoch, signed.JobId, signed.TemplateHash, forgedSigs)
	if _, rc, err := h.DryRun(forgedTx, sv); err == nil || rc == nil || rc.Status != "FAILED" {
		t.Fatalf("forged guardian signature accepted: rc=%+v err=%v", rc, err)
	}

	                                                                
	validTx := buildVMGuardianSigAnyTx("btc", signed.VaultId, signed.KeyEpoch, signed.JobId, signed.TemplateHash, signed.GuardianSigs)
	if _, rc, err := h.DryRun(validTx, sv); err != nil || rc == nil || rc.Status != "SUCCEED" {
		t.Fatalf("valid BTC guardian signature rejected: rc=%+v err=%v", rc, err)
	}
	stateKey := keys.KeyFrostGuardianSignature("btc", signed.VaultId, signed.KeyEpoch, signed.JobId, signed.TemplateHash)
	raw, exists, err := sv.Get(stateKey)
	if err != nil || !exists || len(raw) == 0 {
		t.Fatalf("guardian signature state missing: exists=%v err=%v", exists, err)
	}
	var stored pb.FrostGuardianSignatureState
	if err := proto.Unmarshal(raw, &stored); err != nil || len(stored.Signatures) != len(signed.GuardianSigs) || !bytes.Equal(stored.Signatures[0], signed.GuardianSigs[0]) {
		t.Fatalf("unexpected stored guardian signature state: %+v err=%v", &stored, err)
	}

	                                  
	if _, rc, err := h.DryRun(validTx, sv); err == nil || rc == nil || rc.Status != "FAILED" {
		t.Fatalf("duplicate guardian signature accepted: rc=%+v err=%v", rc, err)
	}

	                                                                                        
	if _, rc, err := (&FrostWithdrawSignedTxHandler{}).DryRun(&pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawSignedTx{FrostWithdrawSignedTx: signed}}, sv); err != nil || rc == nil || rc.Status != "SUCCEED" {
		t.Fatalf("withdraw signed failed: rc=%+v err=%v", rc, err)
	}
	if _, stillExists, err := sv.Get(stateKey); err != nil || stillExists {
		t.Fatalf("guardian signature key leaked after BTC withdraw signed: exists=%v err=%v", stillExists, err)
	}
}

func TestFrostGuardianSignatureHandlerAccountWithdrawAndCleanup(t *testing.T) {
	fixture := newFormalVaultRotationFixture(t)
	formalRotationFreezeIntent(t, fixture)
	formalRotationActivate(t, fixture)
	formalRotationQueueWithdraw(t, fixture)
	formalRotationClaimNewEpoch(t, fixture)
	signed := formalRotationSignedTx(t, fixture, fixture.newSecret, "guardian-acct-signed").GetFrostWithdrawSignedTx()
	sv := newOverlayOrderedTestStateView(fixture.sv.data)

	validTx := buildVMGuardianSigAnyTx(signed.Chain, signed.VaultId, signed.KeyEpoch, signed.JobId, signed.TemplateHash, signed.GuardianSigs)
	if _, rc, err := (&FrostGuardianSignatureTxHandler{}).DryRun(validTx, sv); err != nil || rc == nil || rc.Status != "SUCCEED" {
		t.Fatalf("valid account guardian signature rejected: rc=%+v err=%v", rc, err)
	}
	stateKey := keys.KeyFrostGuardianSignature(signed.Chain, signed.VaultId, signed.KeyEpoch, signed.JobId, signed.TemplateHash)
	if _, exists, err := sv.Get(stateKey); err != nil || !exists {
		t.Fatalf("account guardian signature missing: exists=%v err=%v", exists, err)
	}
	if _, rc, err := (&FrostWithdrawSignedTxHandler{}).DryRun(&pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawSignedTx{FrostWithdrawSignedTx: signed}}, sv); err != nil || rc == nil || rc.Status != "SUCCEED" {
		t.Fatalf("account withdraw signed failed: rc=%+v err=%v", rc, err)
	}
	if _, stillExists, err := sv.Get(stateKey); err != nil || stillExists {
		t.Fatalf("guardian signature key leaked after account withdraw signed: exists=%v err=%v", stillExists, err)
	}
}

func TestFrostGuardianSignatureHandlerMigrationAndCleanup(t *testing.T) {
	sv, req := formalDualNoFundsFixture(t, 16)
	oldEpoch := req.EpochId - 1
	validTx := buildVMGuardianSigAnyTx("btc", req.OldVaultId, oldEpoch, req.MigrationId, req.TemplateHash, req.GuardianSigs)
	if _, rc, err := (&FrostGuardianSignatureTxHandler{}).DryRun(validTx, sv); err != nil || rc == nil || rc.Status != "SUCCEED" {
		t.Fatalf("valid migration guardian signature rejected: rc=%+v err=%v", rc, err)
	}
	stateKey := keys.KeyFrostGuardianSignature("btc", req.OldVaultId, oldEpoch, req.MigrationId, req.TemplateHash)
	if _, exists, err := sv.Get(stateKey); err != nil || !exists {
		t.Fatalf("migration guardian signature missing: exists=%v err=%v", exists, err)
	}
	if _, rc, err := (&FrostVaultTransitionSignedTxHandler{}).DryRun(&pb.AnyTx{Content: &pb.AnyTx_FrostVaultTransitionSignedTx{FrostVaultTransitionSignedTx: req}}, sv); err != nil || rc == nil || rc.Status != "SUCCEED" {
		t.Fatalf("migration signed failed: rc=%+v err=%v", rc, err)
	}
	if _, stillExists, err := sv.Get(stateKey); err != nil || stillExists {
		t.Fatalf("guardian signature key leaked after migration signed: exists=%v err=%v", stillExists, err)
	}
}
