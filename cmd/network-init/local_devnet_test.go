package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"dex/config"
)

func TestLocalDevnet20GeneratesAndValidates(t *testing.T) {
	for _, chainID := range []uint64{50120, 51520} {
		t.Run(strconv.FormatUint(chainID, 10), func(t *testing.T) { testLocalDevnet20Profile(t, chainID) })
	}
}

func testLocalDevnet20Profile(t *testing.T, chainID uint64) {
	dir := filepath.Join(t.TempDir(), "network")
	guardian := testNetworkGuardian()
	guardian.Endpoint = localDevnetGuardianEndpoint
	if err := generateNetworkTopologyWithProfile(dir, 20, 20, chainID, "127.0.0.1", 16000, "", runtimeProfileLocalDevnet20, guardian); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFromDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Witness.Enabled || cfg.Witness.ArbitrationPeriodBlocks != 20 || !cfg.Frost.Enabled ||
		len(cfg.Frost.Chains) != 6 || cfg.Frost.Chains["btc"].BTCNetwork != "regtest" ||
		cfg.Frost.Vault.DefaultK != 4 || cfg.Frost.Vault.ThresholdRatio != 0.75 ||
		cfg.TxPool.TargetTxsPerBlock != config.DefaultConfig().TxPool.TargetTxsPerBlock {
		t.Fatal("unexpected effective local profile")
	}
	for _, name := range []string{"btc", "eth", "bnb", "base", "arb", "trx"} {
		c, ok := cfg.Frost.Chains[name]
		if !ok || c.VaultsPerChain != 1 || len(c.InitialGroupPubkeys) != 0 || len(c.VaultRefs) != 0 ||
			(name == "btc" && len(c.OnlineDKGVaultRefs) != 0) || (name != "btc" && len(c.OnlineDKGVaultRefs) != 1) {
			t.Fatalf("invalid online-DKG genesis for %s", name)
		}
	}
	validate := func() error {
		return validateExistingNetworkTopologyWithProfile(dir, 20, 20, chainID, runtimeProfileLocalDevnet20)
	}
	if err := validate(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, file string
		change     func(map[string]any)
	}{
		{"public guardian", "frost_default.json", func(d map[string]any) { d["guardian"].(map[string]any)["endpoint"] = "http://192.0.2.1:16021" }},
		{"mainnet BTC", "frost_default.json", func(d map[string]any) { d["chains"].(map[string]any)["btc"].(map[string]any)["btcNetwork"] = "mainnet" }},
		{"old BTC-only genesis", "frost_default.json", func(d map[string]any) {
			d["chains"] = map[string]any{"btc": d["chains"].(map[string]any)["btc"]}
		}},
		{"old chain selection", "frost_default.json", func(d map[string]any) { d["enabledChains"] = []string{"btc"} }},
		{"missing TRON reference", "frost_default.json", func(d map[string]any) {
			delete(d["chains"].(map[string]any)["trx"].(map[string]any), "onlineDkgVaultRefs")
		}},
		{"disabled witness", "witness_default.json", func(d map[string]any) { d["enabled"] = false }},
		{"public miner", "peers.json", func(d map[string]any) {
			d["bootstrap_endpoints"].([]any)[0].(map[string]any)["endpoint"] = "192.0.2.1:16000"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.file)
			saved, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.WriteFile(path, saved, 0600); err != nil {
					t.Error(err)
				}
			})
			var data map[string]any
			if err := json.Unmarshal(saved, &data); err != nil {
				t.Fatal(err)
			}
			tc.change(data)
			updated, err := json.Marshal(data)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, updated, 0600); err != nil {
				t.Fatal(err)
			}
			if err := validate(); err == nil {
				t.Fatal("invalid local devnet accepted")
			}
		})
	}
}

func TestLocalDevnet20RejectsWrongTopology(t *testing.T) {
	for _, tc := range []struct {
		validators, identities int
		chainID                uint64
		host                   string
	}{
		{20, 20, 51521, "127.0.0.1"},
		{19, 19, 51520, "127.0.0.1"},
		{20, 21, 51520, "127.0.0.1"},
		{20, 20, 51520, "192.0.2.1"},
		{20, 20, 50120, "192.0.2.1"},
	} {
		dir := filepath.Join(t.TempDir(), "network")
		guardian := testNetworkGuardian()
		guardian.Endpoint = localDevnetGuardianEndpoint
		if err := generateNetworkTopologyWithProfile(dir, tc.validators, tc.identities, tc.chainID, tc.host, 16000, "", runtimeProfileLocalDevnet20, guardian); err == nil {
			t.Fatal("unexpectedly generated a local devnet", tc)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatal("failed generation left network directory", dir, err)
		}
	}
}
