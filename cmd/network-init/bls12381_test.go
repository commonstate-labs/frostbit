package main

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dex/config"
	"dex/protocol"
	"dex/utils"
)

func TestNetworkInitEmitsCanonicalBLS12381PublicKeys(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "net-dual")
	if err := generateNetwork(outDir, 4, 51026, "127.0.0.1", 6000); err != nil {
		t.Fatalf("generateNetwork: %v", err)
	}
	manifest, err := config.LoadPeerManifest(filepath.Join(outDir, "peers.json"))
	if err != nil {
		t.Fatalf("LoadPeerManifest: %v", err)
	}
	for _, v := range manifest.GenesisValidators {
		if v.BLSPublicKey == "" || v.SecpPublicKey == "" {
			t.Fatalf("validator %s missing legacy secp/bn256 public key", v.Address)
		}
		rawPK96, err := hex.DecodeString(v.BLS12381PublicKey)
		if err != nil {
			t.Fatalf("validator %s decode bls12381_public_key: %v", v.Address, err)
		}
		if _, err := utils.DecodeCanonicalBLS12381PublicKey(rawPK96); err != nil {
			t.Fatalf("validator %s invalid canonical BLS12-381 key: %v", v.Address, err)
		}
		secretRaw, err := os.ReadFile(filepath.Join(outDir, "secrets", v.Address+".key"))
		if err != nil {
			t.Fatalf("read secret for %s: %v", v.Address, err)
		}
		km := utils.NewKeyManager()
		if err := km.InitKey(strings.TrimSpace(string(secretRaw))); err != nil {
			t.Fatalf("InitKey for %s: %v", v.Address, err)
		}
		if !bytes.Equal(rawPK96, km.GetBLS12381PublicKeyBytes()) {
			t.Fatalf("validator %s bls12381_public_key does not match secret key derivation", v.Address)
		}
	}
}

func TestNetworkInitSupportsNativeBLS12381GenesisChain(t *testing.T) {
	const nativeChainID uint64 = 51982
	defer protocol.SetBLS12381ScheduleForTest(nativeChainID, 1, 1)()

	outDir := filepath.Join(t.TempDir(), "net-native-bls12381")
	if err := generateNetwork(outDir, 4, nativeChainID, "127.0.0.1", 6100); err != nil {
		t.Fatalf("generateNetwork(native BLS12-381): %v", err)
	}
	if err := validateExistingNetworkDirectory(outDir, 4, nativeChainID); err != nil {
		t.Fatalf("validateExistingNetworkDirectory(native BLS12-381): %v", err)
	}
}
