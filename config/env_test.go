package config

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"dex/protocol"
	"dex/utils"
)

func TestResolveConfigDir(t *testing.T) {
	if got := ResolveConfigDir("", ""); got != filepath.Join("config", "env", "dev") {
		t.Fatalf("default config dir = %q", got)
	}
	if got := ResolveConfigDir("test", ""); got != filepath.Join("config", "env", "test") {
		t.Fatalf("env config dir = %q", got)
	}
	if got := ResolveConfigDir("test", filepath.Join("x", "prod")); got != filepath.Join("x", "prod") {
		t.Fatalf("explicit config dir = %q", got)
	}
}

func TestLoadPeers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "peers.json")
	data := []byte(`{
		"schema_version":1,
		"kind":"public-peer-manifest",
		"_notice":"EXAMPLE PUBLIC DATA ONLY — NO SECRETS",
		"chain_id":1,
        "genesis_validators":[{"address":"0x1111111111111111111111111111111111111111","reward_address":"0x2222222222222222222222222222222222222222","secp_public_key":"02","bls_public_key":"03","is_miner":true}],
		"bootstrap_endpoints":[{"address":"0x1111111111111111111111111111111111111111","endpoint":"node:6000"}]
	}`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	peers, err := LoadPeers(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(peers) != 1 || peers[0].Address != "0x1111111111111111111111111111111111111111" || !peers[0].IsMiner {
		t.Fatalf("unexpected peers: %+v", peers)
	}
	manifest, err := LoadPeerManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.ChainID != 1 || len(manifest.BootstrapEndpoints) != 1 || manifest.BootstrapEndpoints[0].Endpoint != "node:6000" {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}

	invalid := map[string]string{
		"array":         `[{"address":"addr"}]`,
		"notice":        `{"schema_version":1,"kind":"public-peer-manifest","_notice":"public","chain_id":1,"genesis_validators":[],"bootstrap_endpoints":[]}`,
		"private_key":   `{"schema_version":1,"kind":"public-peer-manifest","chain_id":1,"genesis_validators":[{"address":"addr","private_key":""}],"bootstrap_endpoints":[]}`,
		"index":         `{"schema_version":1,"kind":"public-peer-manifest","chain_id":1,"genesis_validators":[{"address":"addr","index":0}],"bootstrap_endpoints":[]}`,
		"missing_route": `{"schema_version":1,"kind":"public-peer-manifest","_notice":"PUBLIC NO SECRETS","chain_id":1,"genesis_validators":[{"address":"0x1111111111111111111111111111111111111111","reward_address":"0x2222222222222222222222222222222222222222","secp_public_key":"02","bls_public_key":"03","is_miner":true}],"bootstrap_endpoints":[]}`,
		"trailing":      `{"schema_version":1,"kind":"public-peer-manifest","chain_id":1,"genesis_validators":[],"bootstrap_endpoints":[]} {}`,
	}
	for name, raw := range invalid {
		t.Run(name, func(t *testing.T) {
			invalidPath := filepath.Join(dir, name+".json")
			if err := os.WriteFile(invalidPath, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadPeerManifest(invalidPath); err == nil {
				t.Fatalf("invalid manifest %s was accepted", name)
			}
		})
	}
}

func TestLoadPeersBLS12381GenesisValidation(t *testing.T) {
	km := utils.NewKeyManager()
	var seed [32]byte
	seed[31] = 7
	if err := km.InitKeyBytes(seed[:]); err != nil {
		t.Fatal(err)
	}
	validPKHex := hex.EncodeToString(km.GetBLS12381PublicKeyBytes())
	dir := t.TempDir()

	                                                                                 
	legacyWithValid := filepath.Join(dir, "legacy_valid.json")
	if err := os.WriteFile(legacyWithValid, []byte(fmt.Sprintf(`{
		"schema_version":1,"kind":"public-peer-manifest","_notice":"PUBLIC NO SECRETS","chain_id":1,
		"genesis_validators":[{"address":"0x1111111111111111111111111111111111111111","reward_address":"0x2222222222222222222222222222222222222222","secp_public_key":"02","bls_public_key":"03","bls12381_public_key":%q,"is_miner":true}],
		"bootstrap_endpoints":[{"address":"0x1111111111111111111111111111111111111111","endpoint":"node:6000"}]
	}`, validPKHex)), 0600); err != nil {
		t.Fatal(err)
	}
	peers, err := LoadPeers(legacyWithValid)
	if err != nil || len(peers) != 1 || peers[0].BLS12381PublicKey != validPKHex {
		t.Fatalf("legacy chain with valid optional bls12381_public_key failed: peers=%+v err=%v", peers, err)
	}
	legacyWithBad := filepath.Join(dir, "legacy_bad.json")
	if err := os.WriteFile(legacyWithBad, []byte(`{
		"schema_version":1,"kind":"public-peer-manifest","_notice":"PUBLIC NO SECRETS","chain_id":1,
		"genesis_validators":[{"address":"0x1111111111111111111111111111111111111111","reward_address":"0x2222222222222222222222222222222222222222","secp_public_key":"02","bls_public_key":"03","bls12381_public_key":"deadbeef","is_miner":true}],
		"bootstrap_endpoints":[{"address":"0x1111111111111111111111111111111111111111","endpoint":"node:6000"}]
	}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPeerManifest(legacyWithBad); err == nil {
		t.Fatal("legacy chain accepted invalid optional bls12381_public_key")
	}

	                                                                                                              
	const nativeChainID = uint64(64001)
	defer protocol.SetBLS12381ScheduleForTest(nativeChainID, 1, 1)()

	nativeOK := filepath.Join(dir, "native_ok.json")
	if err := os.WriteFile(nativeOK, []byte(fmt.Sprintf(`{
		"schema_version":1,"kind":"public-peer-manifest","_notice":"PUBLIC NO SECRETS","chain_id":%d,
		"genesis_validators":[{"address":"0x1111111111111111111111111111111111111111","reward_address":"0x2222222222222222222222222222222222222222","secp_public_key":"02","bls12381_public_key":%q,"is_miner":true}],
		"bootstrap_endpoints":[{"address":"0x1111111111111111111111111111111111111111","endpoint":"node:6000"}]
	}`, nativeChainID, validPKHex)), 0600); err != nil {
		t.Fatal(err)
	}
	nativePeers, err := LoadPeers(nativeOK)
	if err != nil || len(nativePeers) != 1 || nativePeers[0].BLS12381PublicKey != validPKHex {
		t.Fatalf("native BLS12-381 manifest rejected: peers=%+v err=%v", nativePeers, err)
	}

	                                             
	infHex := "c0" + hex.EncodeToString(make([]byte, 95))
	for name, pkField := range map[string]string{
		"missing":  "",
		"short":    "aabbcc",
		"infinity": infHex,
	} {
		badPath := filepath.Join(dir, "native_"+name+".json")
		if err := os.WriteFile(badPath, []byte(fmt.Sprintf(`{
			"schema_version":1,"kind":"public-peer-manifest","_notice":"PUBLIC NO SECRETS","chain_id":%d,
			"genesis_validators":[{"address":"0x1111111111111111111111111111111111111111","reward_address":"0x2222222222222222222222222222222222222222","secp_public_key":"02","bls_public_key":"03","bls12381_public_key":%q,"is_miner":true}],
			"bootstrap_endpoints":[{"address":"0x1111111111111111111111111111111111111111","endpoint":"node:6000"}]
		}`, nativeChainID, pkField)), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadPeerManifest(badPath); err == nil {
			t.Fatalf("native BLS12-381 manifest accepted invalid key case %s", name)
		}
	}
}
