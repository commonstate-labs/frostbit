package workers

import (
	"crypto/sha256"
	"dex/assetid"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/big"
	"strconv"
	"testing"

	"dex/frost/chain"
	"dex/frost/chain/btc"
	"dex/frost/chain/evm"
	"dex/frost/core/curve"
	"dex/frost/runtime/planning"
	"dex/keys"
	"dex/pb"
	"dex/txverify"
	"dex/utils"
	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
	"google.golang.org/protobuf/proto"
)

func pendingSignOuter(t *testing.T, tx *pb.FrostWithdrawSignedTx, networkID uint64, label string) {
	t.Helper()
	identity := utils.GenerateTestIdentity(4201)
	digest := sha256.Sum256([]byte(label))
	tx.Base = &pb.BaseMessage{FromAddress: identity.Address, ChainId: networkID, Fee: "0", Nonce: binary.BigEndian.Uint64(digest[:8])}
	anyTx := &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawSignedTx{FrostWithdrawSignedTx: tx}}
	if _, err := txverify.SignWithSigner(anyTx, testLocalIdentity(t, identity.PrivateKeyHex)); err != nil {
		t.Fatal(err)
	}
	if err := txverify.Verify(anyTx, networkID); err != nil {
		t.Fatalf("real pending envelope invalid: %v", err)
	}
}

func pendingAccountFixture(t *testing.T, r *testStateReader, label string, seq uint64) (*planning.Job, *pb.FrostWithdrawSignedTx) {
	t.Helper()
	result, err := evm.NewETHAdapter().BuildWithdrawTemplate(chain.WithdrawTemplateParams{AuthorityProtocol: 3, DexChainID: r.NetworkChainID(), GuardianPubkey: workerAccountGuardianKey(), Chain: "eth", Asset: "native", VaultID: 2, KeyEpoch: 9, BatchSeq: strconv.FormatUint(seq, 10), WithdrawIDs: []string{label}, Nonce: seq, ContractAddr: "0x00000000000000000000000000000000000000aa", Outputs: []chain.WithdrawOutput{{WithdrawID: label, To: "0x00000000000000000000000000000000000000bb", Amount: "80", BroadcastFee: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	id := chain.ComputeWithdrawJobID("eth", "", 2, seq, result.TemplateHash, 9)
	job := &planning.Job{JobID: id, Chain: "eth", VaultID: 2, KeyEpoch: 9, FirstSeq: seq, BatchSeq: strconv.FormatUint(seq, 10), WithdrawIDs: []string{label}, TemplateHash: result.TemplateHash, TemplateData: result.TemplateData}
	claim := &pb.FrostWithdrawJobState{JobId: id, Chain: "eth", VaultId: 2, KeyEpoch: 9, FirstSeq: seq, LastSeq: seq, BatchSeq: job.BatchSeq, WithdrawIds: job.WithdrawIDs, TemplateHash: job.TemplateHash, TemplateData: job.TemplateData, Status: "CLAIMED", ClaimHeight: 100}
	r.data[keys.KeyFrostWithdrawJob(id)] = mustMarshalRecoveryProto(t, claim)
	pendingEnsureAccountContext(t, r, claim)
	tx := pendingAccountPackage(t, job, r.NetworkChainID(), label)
	pendingStorePackage(t, r, tx)
	return job, tx
}

func pendingBTCFixture(t *testing.T, r *testStateReader, label string, seq uint64) (*planning.Job, *pb.FrostWithdrawSignedTx) {
	t.Helper()
	template, _, _ := buildTestBTCTemplate(t, 0, 2)
	template.WithdrawIDs = []string{label}
	operator, _ := btcec.PrivKeyFromBytes([]byte{1})
	guardian, guardianPub := workerBTCGuardian()
	scripts := make([][]byte, len(template.Inputs))
	for i := range template.Inputs {
		h := sha256.Sum256([]byte(fmt.Sprintf("%s-input-%d", label, i)))
		template.Inputs[i].TxID = hex.EncodeToString(h[:])
		scripts[i] = inScript(t, template.Inputs[i])
		in := template.Inputs[i]
		mustStoreUtxo(t, r, 0, in.TxID, in.Vout, strconv.FormatUint(in.Amount, 10), scripts[i], nil)
	}
	data, err := template.ToJSON()
	if err != nil {
		t.Fatal(err)
	}
	id := chain.ComputeWithdrawJobID("btc", assetid.BTC, 0, seq, template.TemplateHash(), 2)
	job := &planning.Job{JobID: id, Chain: "btc", Asset: assetid.BTC, VaultID: 0, KeyEpoch: 2, FirstSeq: seq, WithdrawIDs: template.WithdrawIDs, TemplateHash: template.TemplateHash(), TemplateData: data}
	hashes, err := template.ComputeTaprootSighash(scripts, btc.SighashDefault)
	if err != nil {
		t.Fatal(err)
	}
	tx := &pb.FrostWithdrawSignedTx{JobId: id, Chain: job.Chain, Asset: job.Asset, KeyEpoch: 2, WithdrawIds: job.WithdrawIDs, TemplateHash: job.TemplateHash, TemplateData: data, ScriptPubkeys: scripts}
	for _, h := range hashes {
		sig, e := schnorr.Sign(operator, h)
		if e != nil {
			t.Fatal(e)
		}
		gs, e := schnorr.Sign(guardian, h)
		if e != nil {
			t.Fatal(e)
		}
		tx.InputSigs = append(tx.InputSigs, sig.Serialize())
		tx.GuardianSigs = append(tx.GuardianSigs, gs.Serialize())
		tx.SignedPackageBytes = append(tx.SignedPackageBytes, sig.Serialize()...)
	}
	pendingSignOuter(t, tx, r.NetworkChainID(), label)
	r.data[keys.KeyFrostVaultConfig("btc", 0)] = mustMarshalRecoveryProto(t, &pb.FrostVaultConfig{Chain: "btc", GuardianPubkey: guardianPub, AuthorityProtocol: 3, VaultCount: 1})
	r.data[keys.KeyFrostVaultState("btc", 0)] = mustMarshalRecoveryProto(t, &pb.FrostVaultState{Chain: "btc", KeyEpoch: 2, GroupPubkey: operator.PubKey().SerializeCompressed(), SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340, Status: "ACTIVE"})
	r.data[keys.KeyFrostWithdrawJob(id)] = mustMarshalRecoveryProto(t, &pb.FrostWithdrawJobState{JobId: id, Chain: "btc", Asset: assetid.BTC, KeyEpoch: 2, FirstSeq: seq, LastSeq: seq, WithdrawIds: job.WithdrawIDs, TemplateHash: job.TemplateHash, TemplateData: data, Status: "CLAIMED", ClaimHeight: 100})
	pendingStorePackage(t, r, tx)
	return job, tx
}

func pendingAccountPackage(t *testing.T, job *planning.Job, networkID uint64, label string) *pb.FrostWithdrawSignedTx {
	t.Helper()
	message, err := evm.SigningHashFromTemplateData(job.TemplateData)
	if err != nil {
		t.Fatal(err)
	}
	tx := &pb.FrostWithdrawSignedTx{JobId: job.JobID, Chain: job.Chain, Asset: job.Asset, VaultId: job.VaultID, KeyEpoch: job.KeyEpoch, BatchSeq: job.BatchSeq, IncludesHandover: job.IncludesHandover,
		WithdrawIds: append([]string(nil), job.WithdrawIDs...), TemplateHash: append([]byte(nil), job.TemplateHash...), TemplateData: append([]byte(nil), job.TemplateData...),
		SignedPackageBytes: workerAccountSignature(message, 11), GuardianSigs: [][]byte{workerAccountSignature(message, 29)}}
	pendingSignOuter(t, tx, networkID, label)
	return tx
}

func pendingStorePackage(t *testing.T, r *testStateReader, tx *pb.FrostWithdrawSignedTx) {
	t.Helper()
	r.data[keys.KeyPendingAnyTx(tx.Base.TxId)] = mustMarshalRecoveryProto(t, &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawSignedTx{FrostWithdrawSignedTx: tx}})
}

func pendingEnsureAccountContext(t *testing.T, r *testStateReader, claim *pb.FrostWithdrawJobState) {
	t.Helper()
	var cfg pb.FrostVaultConfig
	_ = proto.Unmarshal(r.data[keys.KeyFrostVaultConfig(claim.Chain, 0)], &cfg)
	template, err := evm.FromJSON(claim.TemplateData)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Chain, cfg.AuthorityProtocol, cfg.GuardianPubkey, cfg.DepositDexChainId = claim.Chain, 3, workerAccountGuardianKey(), template.DexChainID
	r.data[keys.KeyFrostVaultConfig(claim.Chain, 0)] = mustMarshalRecoveryProto(t, &cfg)
	var vault pb.FrostVaultState
	_ = proto.Unmarshal(r.data[keys.KeyFrostVaultState(claim.Chain, claim.VaultId)], &vault)
	g := curve.NewBN256Group()
	pub, err := evm.CanonicalBN128PublicKey(g.SerializePoint(g.ScalarBaseMult(big.NewInt(11))))
	if err != nil {
		t.Fatal(err)
	}
	vault.Chain, vault.VaultId, vault.KeyEpoch, vault.Status, vault.GroupPubkey, vault.SignAlgo = claim.Chain, claim.VaultId, claim.KeyEpoch, "ACTIVE", pub, pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128
	r.data[keys.KeyFrostVaultState(claim.Chain, claim.VaultId)] = mustMarshalRecoveryProto(t, &vault)
}
