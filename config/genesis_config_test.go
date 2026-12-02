package config

import (
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"dex/assetid"
	bridgeasset "dex/frost/asset"
	"dex/protocol"
)

func TestDefaultGenesisKeepsCanonicalBuiltInAssets(t *testing.T) {
	genesis := DefaultGenesisConfig()
	if len(genesis.Tokens) != 16 {
		t.Fatalf("default token count=%d want 16", len(genesis.Tokens))
	}
	byAddress := make(map[string]GenesisToken, len(genesis.Tokens))
	for _, token := range genesis.Tokens {
		byAddress[token.Address] = token
	}
	if token := byAddress[assetid.FB]; token.Type != "SYSTEM" {
		t.Fatalf("unexpected FB token: %+v", token)
	}
	for _, native := range []struct{ chain, contract string }{
		{chain: "btc"},
		{chain: "eth"},
		{chain: "bnb"},
		{chain: "trx"},
		{chain: "eth", contract: "0xdAC17F958D2ee523a2206206994597C13D831ec7"},
	} {
		identity, err := bridgeasset.Resolve(native.chain, native.contract)
		if err != nil {
			t.Fatal(err)
		}
		token, exists := byAddress[identity.ID]
		if !exists || token.NativeChain != identity.Chain || token.NativeContract != identity.Contract {
			t.Fatalf("missing canonical built-in asset %+v", identity)
		}
	}
}

func TestCheckedInGenesisUsesCanonicalBuiltInAssets(t *testing.T) {
	want := DefaultGenesisConfig().Tokens
	for _, path := range []string{
		"genesis.json",
		filepath.Join("env", "dev", "genesis.json"),
		filepath.Join("env", "local20", "genesis.json"),
		filepath.Join("env", "test", "genesis.json"),
	} {
		genesis, err := LoadGenesisConfig(path)
		if err != nil {
			t.Fatalf("load %s: %v", path, err)
		}
		if len(genesis.Tokens) != len(want) {
			t.Fatalf("%s token count=%d want %d", path, len(genesis.Tokens), len(want))
		}
		if !reflect.DeepEqual(genesis.Tokens, want) {
			t.Fatalf("%s token registry differs from DefaultGenesisConfig", path)
		}
		if err := ValidateGenesisConfig(genesis); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}

	prodDir := filepath.Join("env", "prod")
	prodPath := filepath.Join(prodDir, "genesis.json")
	prod, err := LoadGenesisConfig(prodPath)
	if err != nil {
		t.Fatalf("load %s: %v", prodPath, err)
	}
	if prod.ChainID != protocol.ProductionChainID {
		t.Fatalf("prod chain_id=%d want %d", prod.ChainID, protocol.ProductionChainID)
	}
	if wantProd := ProductionGenesisTokens(); !reflect.DeepEqual(prod.Tokens, wantProd) {
		t.Fatalf("prod token registry differs from ProductionGenesisTokens")
	}
	if err := ValidateGenesisConfig(prod); err != nil {
		t.Fatalf("validate prod genesis: %v", err)
	}
	prodPeers, err := LoadPeerManifest(filepath.Join(prodDir, "peers.json"))
	if err != nil {
		t.Fatalf("load prod peers.json: %v", err)
	}
	if prodPeers.ChainID != protocol.ProductionChainID || len(prodPeers.GenesisValidators) != 4 {
		t.Fatalf("prod peers chain_id=%d validators=%d want %d/4", prodPeers.ChainID, len(prodPeers.GenesisValidators), protocol.ProductionChainID)
	}
	validatorSet := make(map[string]struct{}, len(prodPeers.GenesisValidators))
	for _, v := range prodPeers.GenesisValidators {
		validatorSet[v.Address] = struct{}{}
	}
	if len(prod.Alloc) != 18+len(validatorSet) {
		t.Fatalf("prod alloc count=%d want %d", len(prod.Alloc), 18+len(validatorSet))
	}
	if _, hasDefault := prod.Alloc["default"]; hasDefault {
		t.Fatal("prod genesis must not contain default allocation")
	}
	totalFB, validatorTotalFB := new(big.Int), new(big.Int)
	for addr, alloc := range prod.Alloc {
		if len(alloc.Balances) != 1 {
			t.Fatalf("prod alloc %s asset count=%d want 1 (FB only)", addr, len(alloc.Balances))
		}
		fb, ok := alloc.Balances[assetid.FB]
		if !ok {
			t.Fatalf("prod alloc %s missing FB balance: %+v", addr, alloc)
		}
		if _, isValidator := validatorSet[addr]; isValidator {
			if fb.Balance != "3200000000" || fb.MinerLockedBalance != "3200000000" {
				t.Fatalf("prod validator %s invalid FB balance: %+v", addr, fb)
			}
			validatorTotalFB.Add(validatorTotalFB, big.NewInt(6_400_000_000))
			totalFB.Add(totalFB, big.NewInt(6_400_000_000))
			continue
		}
		if fb.MinerLockedBalance != "" {
			t.Fatalf("prod ordinary alloc %s invalid FB balance: %+v", addr, fb)
		}
		amt, ok := new(big.Int).SetString(fb.Balance, 10)
		if !ok || amt.Sign() <= 0 {
			t.Fatalf("prod alloc %s invalid amount %q", addr, fb.Balance)
		}
		totalFB.Add(totalFB, amt)
	}
	wantTotal := new(big.Int).SetUint64(protocol.ProductionGenesisFBSupplyRaw)
	if totalFB.Cmp(wantTotal) != 0 {
		t.Fatalf("prod genesis FB sum=%s want=%s", totalFB, wantTotal)
	}

	                                                                                                                   
	                                                                           
	if _, err := os.Stat(filepath.Join("..", "deploy", "mainnet51025")); err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatalf("stat deploy/mainnet51025: %v", err)
	}
	manifestRaw, err := os.ReadFile(filepath.Join("..", "deploy", "mainnet51025", "genesis-allocations.mainnet51025.json"))
	if err != nil {
		t.Fatalf("read mainnet51025 public allocations manifest: %v", err)
	}
	var manifest struct {
		SchemaVersion int                     `json:"schema_version"`
		Kind          string                  `json:"kind"`
		Alloc         map[string]GenesisAlloc `json:"alloc"`
	}
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		t.Fatalf("parse mainnet51025 public allocations manifest: %v", err)
	}
	if manifest.SchemaVersion != 1 || manifest.Kind != "public-genesis-allocations" {
		t.Fatalf("unexpected manifest header: schema=%d kind=%q", manifest.SchemaVersion, manifest.Kind)
	}
	const incentivePool = "0x661420f2dda9d1da7377e25f943b56507d00a754"
	reconstructed := make(map[string]GenesisAlloc, len(prod.Alloc)-len(validatorSet))
	for addr, alloc := range prod.Alloc {
		if _, isValidator := validatorSet[addr]; isValidator {
			if _, overlaps := manifest.Alloc[addr]; overlaps {
				t.Fatalf("validator %s overlaps ordinary genesis manifest", addr)
			}
			continue
		}
		fb := alloc.Balances[assetid.FB]
		if addr == incentivePool {
			bal, _ := new(big.Int).SetString(fb.Balance, 10)
			fb.Balance = new(big.Int).Add(bal, validatorTotalFB).String()
		}
		reconstructed[addr] = GenesisAlloc{Balances: map[string]GenesisBalance{assetid.FB: fb}}
	}
	if !reflect.DeepEqual(manifest.Alloc, reconstructed) {
		t.Fatal("deploy/mainnet51025/genesis-allocations.mainnet51025.json differs from reconstructed pre-funding config/env/prod/genesis.json")
	}
}

func TestLoadGenesisConfigRejectsNonCanonicalBridgedAssetID(t *testing.T) {
	genesis := DefaultGenesisConfig()
	genesis.Tokens[1].Address = "BTC"
	encoded, err := json.Marshal(genesis)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "genesis.json")
	if err := os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = LoadGenesisConfig(path)
	if err == nil {
		t.Fatal("non-canonical bridged genesis AssetID was accepted")
	}
}

func TestGenesisRejectsInvalidAssetNamespacesAndAllocations(t *testing.T) {
	const issuedID = "0xf111111111111111111111111111111111111111111111111111111111111111"
	cases := map[string]func(*GenesisConfig){
		"legacy system name":        func(g *GenesisConfig) { g.Tokens[0].Address = "FB" },
		"other system slot":         func(g *GenesisConfig) { g.Tokens[0].Address = assetid.ETH },
		"native in reserved domain": func(g *GenesisConfig) { g.Tokens[0].Type = "NATIVE" },
		"native without issuance": func(g *GenesisConfig) {
			g.Tokens = append(g.Tokens, GenesisToken{Type: "NATIVE", Address: issuedID})
		},
		"missing type without issuance": func(g *GenesisConfig) {
			g.Tokens = append(g.Tokens, GenesisToken{Address: issuedID})
		},
		"unknown type":          func(g *GenesisConfig) { g.Tokens[0].Type = "unsupported" },
		"wrong external source": func(g *GenesisConfig) { g.Tokens[1].NativeChain = "eth" },
		"unregistered allocation": func(g *GenesisConfig) {
			g.Alloc["default"] = GenesisAlloc{Balances: map[string]GenesisBalance{"FB": {Balance: "1"}}}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			g := DefaultGenesisConfig()
			mutate(g)
			if err := ValidateGenesisConfig(g); err == nil {
				t.Fatal("invalid genesis accepted")
			}
		})
	}
}
