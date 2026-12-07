package protocol

import (
	"bytes"
	"testing"

	"dex/pb"
)

func TestResolveVaultSpecFallbackAndExplicit(t *testing.T) {
	if spec, ok := ResolveVaultSpec(nil, 0); ok || spec != nil {
		t.Fatalf("nil config resolved: %+v %v", spec, ok)
	}
	legacy := &pb.FrostVaultConfig{
		Chain:             "eth",
		SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
		VaultCount:        1,
		AuthorityProtocol: 3,
		GuardianPubkey:    []byte{1, 2, 3},
		VaultRefs:         []string{"0x1111111111111111111111111111111111111111"},
	}
	spec0, ok := ResolveVaultSpec(legacy, 0)
	if !ok || spec0.VaultId != 0 || spec0.SignAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128 ||
		spec0.AuthorityProtocol != 3 || spec0.VaultRef != legacy.VaultRefs[0] ||
		spec0.DepositPolicy != pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN ||
		!bytes.Equal(spec0.GuardianPubkey, legacy.GuardianPubkey) {
		t.Fatalf("unexpected fallback spec: %+v ok=%v", spec0, ok)
	}
	spec0.GuardianPubkey[0] = 99
	if legacy.GuardianPubkey[0] != 1 {
		t.Fatal("ResolveVaultSpec leaked GuardianPubkey slice")
	}
	if _, ok := ResolveVaultSpec(legacy, 1); ok {
		t.Fatal("out-of-range fallback vault resolved")
	}

	btcLegacy := &pb.FrostVaultConfig{
		Chain:          "btc",
		SignAlgo:       pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340,
		VaultCount:     1,
		GuardianPubkey: []byte{7, 8},
	}
	btcSpec, ok := ResolveVaultSpec(btcLegacy, 0)
	if !ok || btcSpec.VaultRef != "" || btcSpec.SignAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340 ||
		btcSpec.DepositPolicy != pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN {
		t.Fatalf("unexpected btc fallback spec: %+v ok=%v", btcSpec, ok)
	}

	dual := &pb.FrostVaultConfig{
		Chain:      "eth",
		VaultCount: 2,
		VaultSpecs: []*pb.FrostVaultSpec{
			{
				VaultId:             0,
				SignAlgo:            pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
				AuthorityProtocol:   3,
				GuardianPubkey:      []byte{0xaa},
				VaultRef:            "0x1111111111111111111111111111111111111111",
				DepositPolicy:       pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY,
				DepositCutoffHeight: 1000,
				SweepActivateHeight: 1200,
			},
			{
				VaultId:           1,
				SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
				AuthorityProtocol: 4,
				GuardianPubkey:    []byte{0xbb},
				VaultRef:          "0x2222222222222222222222222222222222222222",
				DepositPolicy:     pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN,
			},
		},
	}
	v1, ok := ResolveVaultSpec(dual, 1)
	if !ok || v1.SignAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM || v1.AuthorityProtocol != 4 ||
		v1.VaultRef != dual.VaultSpecs[1].VaultRef || !bytes.Equal(v1.GuardianPubkey, []byte{0xbb}) {
		t.Fatalf("unexpected v1 spec: %+v ok=%v", v1, ok)
	}
	if _, ok := ResolveVaultSpec(dual, 2); ok {
		t.Fatal("missing explicit vault_id resolved")
	}
}

func TestDepositAllowedAt(t *testing.T) {
	if DepositAllowedAt(nil, 10) {
		t.Fatal("nil spec allowed deposit")
	}
	open := &pb.FrostVaultSpec{DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN}
	if !DepositAllowedAt(open, 0) || !DepositAllowedAt(open, 999999) {
		t.Fatal("OPEN should allow deposits at any height")
	}
	grace := &pb.FrostVaultSpec{DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY, DepositCutoffHeight: 500}
	if !DepositAllowedAt(grace, 499) || !DepositAllowedAt(grace, 500) || DepositAllowedAt(grace, 501) {
		t.Fatal("GRACE_ONLY cutoff boundary mismatch")
	}
	graceZero := &pb.FrostVaultSpec{DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY, DepositCutoffHeight: 0}
	if DepositAllowedAt(graceZero, 0) || DepositAllowedAt(graceZero, 1) {
		t.Fatal("GRACE_ONLY with zero cutoff must fail closed")
	}
	closed := &pb.FrostVaultSpec{DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED, DepositCutoffHeight: 9999}
	if DepositAllowedAt(closed, 1) {
		t.Fatal("CLOSED allowed deposit")
	}
	unknown := &pb.FrostVaultSpec{DepositPolicy: pb.VaultDepositPolicy(99)}
	if DepositAllowedAt(unknown, 1) {
		t.Fatal("unknown policy must fail closed")
	}
}

func TestAccountSignAlgoHelpers(t *testing.T) {
	if !IsAccountSignAlgo(pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128) ||
		!IsAccountSignAlgo(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM) {
		t.Fatal("expected BN128 and EVM secp256k1 to be account sign algos")
	}
	for _, nonAccount := range []pb.SignAlgo{
		pb.SignAlgo_SIGN_ALGO_UNSPECIFIED,
		pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340,
		pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1,
		pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX,
		pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2,
	} {
		if IsAccountSignAlgo(nonAccount) {
			t.Fatalf("%v should not be account sign algo", nonAccount)
		}
	}

	if got := AuthorityProtocolForAlgo(pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128); got != 3 {
		t.Fatalf("BN128 protocol=%d want 3", got)
	}
	if got := AuthorityProtocolForAlgo(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM); got != 4 {
		t.Fatalf("EVM secp256k1 protocol=%d want 4", got)
	}
	if got := AuthorityProtocolForAlgo(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340); got != 0 {
		t.Fatalf("BIP340 protocol=%d want 0", got)
	}

	if got := AccountSignatureSize(pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128); got != 96 {
		t.Fatalf("BN128 sig size=%d want 96", got)
	}
	if got := AccountSignatureSize(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM); got != 64 {
		t.Fatalf("EVM secp256k1 sig size=%d want 64", got)
	}
	if got := AccountSignatureSize(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340); got != 64 {
		t.Fatalf("BIP340 sig size=%d want 64", got)
	}
	if got := AccountSignatureSize(pb.SignAlgo_SIGN_ALGO_UNSPECIFIED); got != 0 {
		t.Fatalf("unspecified sig size=%d want 0", got)
	}

	if got := AccountHandoverProofSize(pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128); got != 192 {
		t.Fatalf("BN128 handover size=%d want 192", got)
	}
	if got := AccountHandoverProofSize(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM); got != 128 {
		t.Fatalf("EVM secp256k1 handover size=%d want 128", got)
	}
	if got := AccountHandoverProofSize(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340); got != 0 {
		t.Fatalf("BIP340 handover size=%d want 0", got)
	}
}
