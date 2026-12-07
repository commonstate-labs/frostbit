package config

import (
	"bytes"
	"encoding/hex"
	"math/big"
	"path/filepath"
	"testing"

	"dex/frost/core/curve"
	"dex/protocol"
	"github.com/btcsuite/btcd/btcec/v2"
)

func testSecpXOnlyHex(scalar int64) string {
	grp := curve.NewSecp256k1Group()
	pt := grp.ScalarBaseMult(big.NewInt(scalar))
	out := make([]byte, 32)
	pt.X.FillBytes(out)
	return hex.EncodeToString(out)
}

func TestAccountSecp256k1GuardianPublicKeyValidation(t *testing.T) {
	cfg := DefaultFrostConfig()
	cfg.Guardian.BTCPublicKey = testSecpXOnlyHex(2)
	cfg.Guardian.AccountPublicKey = "00000000000000000000000000000000000000000000000000000000000000010000000000000000000000000000000000000000000000000000000000000002"

	                              
	if key, err := cfg.AccountSecp256k1GuardianPublicKey(); err != nil || key != nil {
		t.Fatalf("empty optional v4 guardian key: got=(%x,%v)", key, err)
	}
	if err := ValidateFrostGuardianConfig(cfg); err != nil {
		t.Fatalf("v3 config with empty optional v4 guardian rejected: %v", err)
	}

	                                        
	v4Hex := testSecpXOnlyHex(7)
	cfg.Guardian.AccountSecp256k1PublicKey = "0x" + v4Hex
	got, err := cfg.AccountSecp256k1GuardianPublicKey()
	want, _ := hex.DecodeString(v4Hex)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("valid v4 guardian key failed: got=%x err=%v", got, err)
	}
	if err := ValidateFrostGuardianConfig(cfg); err != nil {
		t.Fatalf("valid dual guardian config rejected: %v", err)
	}

	                                
	sameAsBTC := cfg
	sameAsBTC.Guardian.AccountSecp256k1PublicKey = sameAsBTC.Guardian.BTCPublicKey
	if _, err := sameAsBTC.AccountSecp256k1GuardianPublicKey(); err == nil {
		t.Fatal("accepted accountSecp256k1PublicKey equal to btcPublicKey")
	}
	if err := ValidateFrostGuardianConfig(sameAsBTC); err == nil {
		t.Fatal("ValidateFrostGuardianConfig accepted duplicate BTC/EVM guardian key")
	}

	                                                           
	params := btcec.S256().Params()
	nHex := hex.EncodeToString(params.N.FillBytes(make([]byte, 32)))
	gxHex := hex.EncodeToString(params.Gx.FillBytes(make([]byte, 32)))
	for name, bad := range map[string]string{
		"x=Gx":       gxHex,
		"x=N":        nHex,
		"zero":       "0000000000000000000000000000000000000000000000000000000000000000",
		"compressed": "02" + v4Hex,
		"bad-hex":    "zzzz",
	} {
		cand := cfg
		cand.Guardian.AccountSecp256k1PublicKey = bad
		if _, err := cand.AccountSecp256k1GuardianPublicKey(); err == nil {
			t.Fatalf("%s: invalid accountSecp256k1PublicKey accepted", name)
		}
	}

	                                                                              
	v4Chain := cfg
	v4Chain.Guardian.AccountSecp256k1PublicKey = ""
	eth := v4Chain.Chains["eth"]
	eth.SignAlgo = "SCHNORR_SECP256K1_EVM"
	eth.AuthorityProtocol = FrostDualCustodyProtocolV4
	v4Chain.Chains["eth"] = eth
	if err := ValidateFrostGuardianConfig(v4Chain); err == nil {
		t.Fatal("V4 chain accepted without accountSecp256k1PublicKey")
	}
}

func TestResolveAccountSecp256k1GuardianFromImmutableProd51025Config(t *testing.T) {
	cfg, err := LoadFrostConfig(filepath.Join("env", "prod", "frost_default.json"))
	if err != nil {
		t.Fatalf("load prod frost_default.json: %v", err)
	}
	if cfg.Guardian.AccountSecp256k1PublicKey != "" {
		t.Fatal("immutable prod 51025 frost_default.json must remain unmodified without accountSecp256k1PublicKey")
	}
	got, err := cfg.ResolveAccountSecp256k1GuardianPublicKey()
	if err != nil {
		t.Fatalf("resolve prod 51025 V4 guardian pubkey: %v", err)
	}
	if hex.EncodeToString(got) != protocol.ProductionEVMV4AccountGuardianPubkeyHex {
		t.Fatalf("got=%x want=%s", got, protocol.ProductionEVMV4AccountGuardianPubkeyHex)
	}
	                                                    
	conflict := cfg
	conflict.Guardian.AccountSecp256k1PublicKey = testSecpXOnlyHex(11)
	if _, err := conflict.ResolveAccountSecp256k1GuardianPublicKey(); err == nil {
		t.Fatal("conflicting explicit vs protocol V4 guardian key was accepted")
	}
	                                       
	matching := cfg
	matching.Guardian.AccountSecp256k1PublicKey = protocol.ProductionEVMV4AccountGuardianPubkeyHex
	if got2, err := matching.ResolveAccountSecp256k1GuardianPublicKey(); err != nil || !bytes.Equal(got2, got) {
		t.Fatalf("matching explicit V4 guardian key failed: got=%x err=%v", got2, err)
	}
}
