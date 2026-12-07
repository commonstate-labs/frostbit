package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dex/config"
	"dex/frost/core/curve"
	"dex/frost/guardian"
)

func TestCLIKeygenOutputsThreePublicKeys(t *testing.T) {
	outPath := filepath.Join(t.TempDir(), "guardian-3key.json")
	var stdout bytes.Buffer
	if err := runWithOutput([]string{"keygen", "--out", outPath}, &stdout); err != nil {
		t.Fatalf("keygen failed: %v", err)
	}
	var payload struct {
		Guardian config.GuardianConfig `json:"guardian"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("decode stdout json: %v (raw=%s)", err, stdout.String())
	}
	if len(payload.Guardian.BTCPublicKey) != 64 || len(payload.Guardian.AccountPublicKey) != 128 || len(payload.Guardian.AccountSecp256k1PublicKey) != 64 {
		t.Fatalf("unexpected public key hex lengths: %+v", payload.Guardian)
	}
	                                                 
	rawKeys, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var kf guardian.KeyFile
	if err := json.Unmarshal(rawKeys, &kf); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{kf.BTCPrivateKey, kf.AccountPrivateKey, kf.AccountSecp256k1PrivateKey} {
		if secret == "" || strings.Contains(stdout.String(), secret) {
			t.Fatal("stdout leaked private key or key is empty")
		}
	}
}

func TestCLIAddAccountSecp256k1OfflineCommand(t *testing.T) {
	dir := t.TempDir()
	                                                                        
	seedPath := filepath.Join(dir, "seed.json")
	btcHex, _, _, err := guardian.GenerateKeyFileV4(seedPath)
	if err != nil {
		t.Fatal(err)
	}
	rawSeed, _ := os.ReadFile(seedPath)
	var seed guardian.KeyFile
	_ = json.Unmarshal(rawSeed, &seed)

	keyPath := filepath.Join(dir, "legacy-2key.json")
	legacy := guardian.KeyFile{
		BTCPrivateKey:     seed.BTCPrivateKey,
		AccountPrivateKey: seed.AccountPrivateKey,
	}
	legacyBytes, _ := json.MarshalIndent(legacy, "", "  ")
	if err := os.WriteFile(keyPath, legacyBytes, 0600); err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	if err := runWithOutput([]string{"add-account-secp256k1", "--keys", keyPath}, &stdout); err != nil {
		t.Fatalf("add-account-secp256k1 failed: %v", err)
	}
	pubHex := strings.TrimSpace(stdout.String())
	pubBytes, err := hex.DecodeString(pubHex)
	if err != nil || len(pubBytes) != 32 || pubHex == btcHex {
		t.Fatalf("unexpected stdout public key: %q err=%v", pubHex, err)
	}
	if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(pubBytes); err != nil {
		t.Fatalf("invalid v4 public key: %v", err)
	}

	updatedRaw, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	var updated guardian.KeyFile
	if err := json.Unmarshal(updatedRaw, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.BTCPrivateKey != legacy.BTCPrivateKey || updated.AccountPrivateKey != legacy.AccountPrivateKey {
		t.Fatal("existing btc/account private keys must remain unchanged")
	}
	if updated.AccountSecp256k1PrivateKey == "" {
		t.Fatal("accountSecp256k1PrivateKey not written")
	}
	if strings.Contains(stdout.String(), updated.AccountSecp256k1PrivateKey) || strings.Contains(stdout.String(), updated.BTCPrivateKey) {
		t.Fatal("stdout must print only public key, never private key")
	}
	derived, err := guardian.AccountSecp256k1PublicKey(updated)
	if err != nil || hex.EncodeToString(derived) != pubHex {
		t.Fatalf("stdout pubkey mismatch with key file: got=%s file=%x err=%v", pubHex, derived, err)
	}

	                                                                 
	stdout.Reset()
	if err := runWithOutput([]string{"add-account-secp256k1", "--keys", keyPath}, &stdout); err == nil {
		t.Fatal("expected refusal when accountSecp256k1PrivateKey already exists")
	}
	if err := runWithOutput([]string{"add-account-secp256k1"}, &stdout); err == nil {
		t.Fatal("expected error when --keys omitted")
	}
}
