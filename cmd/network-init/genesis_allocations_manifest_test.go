package main

import (
	"dex/assetid"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"dex/config"
	"dex/protocol"
)

const testOrdinaryGenesisAddress = "0x7e5f4552091a69125d5dfcb7b8c2659029395bdf"

func TestGenerateNetworkMergesStrictPublicGenesisAllocations(t *testing.T) {
	tokens := config.DefaultGenesisConfig().Tokens
	allocation := quarterSupplyAllocation(t, tokens)
	output := filepath.Join(t.TempDir(), "network")
	if err := generateNetworkTopologyWithProfileAndAllocations(
		output, 5, 8, 51021, "127.0.0.1", 6000, "",
		runtimeProfilePhysical20FrostStress,
		map[string]config.GenesisAlloc{testOrdinaryGenesisAddress: allocation},
		testNetworkGuardian()); err != nil {
		t.Fatalf("generate network with public allocations: %v", err)
	}
	genesis, err := config.LoadGenesisConfig(filepath.Join(output, "genesis.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := genesis.Alloc[testOrdinaryGenesisAddress]; !reflect.DeepEqual(got, allocation) {
		t.Fatalf("ordinary allocation mismatch\ngot:  %#v\nwant: %#v", got, allocation)
	}
	if err := validatePublicGenesisAllocationsMatch(output, map[string]config.GenesisAlloc{testOrdinaryGenesisAddress: allocation}, true); err != nil {
		t.Fatalf("exact public allocation match failed: %v", err)
	}
	tampered := cloneGenesisAllocation(allocation)
	tampered.Balances["UNREGISTERED"] = config.GenesisBalance{Balance: "1"}
	if err := validatePublicGenesisAllocationsMatch(output, map[string]config.GenesisAlloc{testOrdinaryGenesisAddress: tampered}, true); err == nil {
		t.Fatal("mismatching public allocation manifest was accepted")
	}
}

func TestGenericProfileAcceptsOnlyExplicitOrdinaryAllocations(t *testing.T) {
	output := filepath.Join(t.TempDir(), "network")
	allocation := config.GenesisAlloc{Balances: map[string]config.GenesisBalance{
		assetid.FB: {Balance: "1000000000000"},
	}}
	if err := generateNetworkTopologyWithProfileAndAllocations(
		output, 2, 2, 51022, "127.0.0.1", 6000, "", runtimeProfileGeneric,
		map[string]config.GenesisAlloc{testOrdinaryGenesisAddress: allocation},
		testNetworkGuardian()); err != nil {
		t.Fatalf("generic explicit ordinary allocation: %v", err)
	}
	genesis, err := config.LoadGenesisConfig(filepath.Join(output, "genesis.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := genesis.Alloc[testOrdinaryGenesisAddress]; !exists {
		t.Fatal("explicit generic ordinary allocation was omitted")
	}

	withoutOptIn := filepath.Join(t.TempDir(), "network")
	if err := generateNetworkTopologyWithProfile(withoutOptIn, 2, 2, 51023, "127.0.0.1", 6000, "", runtimeProfileGeneric, testNetworkGuardian()); err != nil {
		t.Fatal(err)
	}
	genesis, err = config.LoadGenesisConfig(filepath.Join(withoutOptIn, "genesis.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(genesis.Alloc) != 2 {
		t.Fatalf("generic profile generated implicit ordinary accounts: alloc=%d", len(genesis.Alloc))
	}
}

func TestLoadPublicGenesisAllocationsFailsClosed(t *testing.T) {
	allocation := config.GenesisAlloc{Balances: map[string]config.GenesisBalance{assetid.FB: {Balance: "1"}}}
	document := publicGenesisAllocationsDocument{
		SchemaVersion: publicGenesisAllocationsSchema,
		Kind:          publicGenesisAllocationsKind,
		Notice:        "PUBLIC GENESIS ALLOCATIONS — NO PRIVATE KEYS",
		Alloc:         map[string]config.GenesisAlloc{testOrdinaryGenesisAddress: allocation},
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "genesis-allocations.json")
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadPublicGenesisAllocations(path)
	if err != nil {
		t.Fatalf("load valid public allocations: %v", err)
	}
	if !reflect.DeepEqual(loaded, document.Alloc) {
		t.Fatalf("loaded allocations mismatch: %#v", loaded)
	}

	withSecret := strings.Replace(string(encoded), `"alloc":`, `"private_key":"forbidden","alloc":`, 1)
	if err := os.WriteFile(path, []byte(withSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadPublicGenesisAllocations(path); err == nil {
		t.Fatal("private_key field was accepted in public allocations")
	}
}

func TestOrdinaryGenesisAllocationValidationRejectsMinerStateAndMalformedAmounts(t *testing.T) {
	tokens := config.DefaultGenesisConfig().Tokens
	valid := quarterSupplyAllocation(t, tokens)
	tests := []struct {
		name   string
		mutate func(config.GenesisAlloc) config.GenesisAlloc
	}{
		{"miner locked", func(a config.GenesisAlloc) config.GenesisAlloc {
			b := a.Balances[assetid.FB]
			b.MinerLockedBalance = "1"
			a.Balances[assetid.FB] = b
			return a
		}},
		{"leading zero", func(a config.GenesisAlloc) config.GenesisAlloc {
			a.Balances[assetid.FB] = config.GenesisBalance{Balance: "01"}
			return a
		}},
		{"missing asset", func(a config.GenesisAlloc) config.GenesisAlloc {
			delete(a.Balances, assetid.FB)
			return a
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			allocation := test.mutate(cloneGenesisAllocation(valid))
			err := validateOrdinaryGenesisAllocations(map[string]config.GenesisAlloc{testOrdinaryGenesisAddress: allocation}, tokens, nil, true)
			if err == nil {
				t.Fatal("invalid ordinary allocation was accepted")
			}
		})
	}
}

func TestValidateExistingNetworkRejectsOrdinaryAllocationForLateJoinIdentity(t *testing.T) {
	output := filepath.Join(t.TempDir(), "network")
	const (
		validators = 5
		identities = 6
	)
	if err := generateNetworkTopologyWithProfile(output, validators, identities, 51024, "127.0.0.1", 6000, "", runtimeProfilePhysical20FrostStress, testNetworkGuardian()); err != nil {
		t.Fatal(err)
	}
	identityDocument, err := loadIdentityDocument(filepath.Join(output, "identities.json"))
	if err != nil {
		t.Fatal(err)
	}
	lateJoinAddress := identityDocument.Nodes[validators].Address
	genesisPath := filepath.Join(output, "genesis.json")
	genesis, err := config.LoadGenesisConfig(genesisPath)
	if err != nil {
		t.Fatal(err)
	}
	genesis.Alloc[lateJoinAddress] = quarterSupplyAllocation(t, genesis.Tokens)
	encoded, err := json.MarshalIndent(genesis, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(genesisPath, append(encoded, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	err = validateExistingNetworkTopologyWithProfile(output, validators, identities, 51024, runtimeProfilePhysical20FrostStress)
	if err == nil || !strings.Contains(err.Error(), "duplicates node identity") {
		t.Fatalf("late-join identity allocation error=%v", err)
	}
}

func quarterSupplyAllocation(t *testing.T, tokens []config.GenesisToken) config.GenesisAlloc {
	t.Helper()
	balances := make(map[string]config.GenesisBalance, len(tokens))
	for _, token := range tokens {
		supply, ok := new(big.Int).SetString(token.TotalSupply, 10)
		if !ok {
			t.Fatalf("invalid token supply for %s", token.Address)
		}
		balances[token.Address] = config.GenesisBalance{Balance: new(big.Int).Quo(supply, big.NewInt(4)).String()}
	}
	return config.GenesisAlloc{Balances: balances}
}

                                                                            
                                                                                   
                                                                              
                                              
func reconstructPreFundingMainnet51025OrdinaryAllocations(t *testing.T, prodDir string) map[string]config.GenesisAlloc {
	t.Helper()
	const incentivePool = "0x661420f2dda9d1da7377e25f943b56507d00a754"
	prodGenesis, err := config.LoadGenesisConfig(filepath.Join(prodDir, "genesis.json"))
	if err != nil {
		t.Fatalf("load checked-in prod genesis: %v", err)
	}
	manifest, err := config.LoadPeerManifest(filepath.Join(prodDir, "peers.json"))
	if err != nil {
		t.Fatalf("load checked-in prod peers: %v", err)
	}
	if manifest.ChainID != protocol.ProductionChainID || len(manifest.GenesisValidators) != 4 {
		t.Fatalf("prod peers chain_id=%d validators=%d want %d/4", manifest.ChainID, len(manifest.GenesisValidators), protocol.ProductionChainID)
	}
	validatorSet := make(map[string]struct{}, len(manifest.GenesisValidators))
	for _, v := range manifest.GenesisValidators {
		validatorSet[v.Address] = struct{}{}
	}
	if len(prodGenesis.Alloc) != 18+len(validatorSet) {
		t.Fatalf("prod genesis account count=%d want %d", len(prodGenesis.Alloc), 18+len(validatorSet))
	}
	validatorTotal := new(big.Int)
	ordinary := make(map[string]config.GenesisAlloc, 18)
	for addr, item := range prodGenesis.Alloc {
		if len(item.Balances) != 1 {
			t.Fatalf("prod genesis %s asset count=%d want 1", addr, len(item.Balances))
		}
		fb, ok := item.Balances[assetid.FB]
		if !ok {
			t.Fatalf("prod genesis %s missing FB balance", addr)
		}
		if _, isVal := validatorSet[addr]; isVal {
			if fb.Balance != "3200000000" || fb.MinerLockedBalance != "3200000000" {
				t.Fatalf("prod validator %s unexpected FB=%+v", addr, fb)
			}
			validatorTotal.Add(validatorTotal, big.NewInt(6_400_000_000))
			continue
		}
		if fb.MinerLockedBalance != "" {
			t.Fatalf("prod ordinary %s has miner_locked_balance", addr)
		}
		ordinary[addr] = config.GenesisAlloc{Balances: map[string]config.GenesisBalance{assetid.FB: fb}}
	}
	poolFB, ok := ordinary[incentivePool].Balances[assetid.FB]
	if !ok {
		t.Fatalf("prod genesis missing incentive pool %s", incentivePool)
	}
	poolBal, ok := new(big.Int).SetString(poolFB.Balance, 10)
	if !ok {
		t.Fatalf("invalid incentive pool balance %q", poolFB.Balance)
	}
	ordinary[incentivePool] = config.GenesisAlloc{Balances: map[string]config.GenesisBalance{
		assetid.FB: {Balance: new(big.Int).Add(poolBal, validatorTotal).String()},
	}}
	return ordinary
}

func TestMainnet51025ProductionGenesisAllocationsWithValidatorFundingSource(t *testing.T) {
	const (
		launchAddr    = "0x2432fbbc486c7f01f3960bbe3155f595d147ad07"
		incentivePool = "0x661420f2dda9d1da7377e25f943b56507d00a754"
	)
	prodDir := filepath.Join("..", "..", "config", "env", "prod")
	allocations := reconstructPreFundingMainnet51025OrdinaryAllocations(t, prodDir)
	if len(allocations) != 18 {
		t.Fatalf("reconstructed prod ordinary account count=%d want 18", len(allocations))
	}
	if _, err := os.Stat(filepath.Join("..", "..", "deploy", "mainnet51025")); err == nil {
		manifestAllocs, err := loadPublicGenesisAllocations(filepath.Join("..", "..", "deploy", "mainnet51025", "genesis-allocations.mainnet51025.json"))
		if err != nil {
			t.Fatalf("load mainnet 51025 allocations manifest: %v", err)
		}
		if !reflect.DeepEqual(allocations, manifestAllocs) {
			t.Fatal("reconstructed config/env/prod/genesis.json ordinary alloc does not match deploy/mainnet51025/genesis-allocations.mainnet51025.json")
		}
		if err := validatePublicGenesisAllocationsMatchWithOptions(prodDir, manifestAllocs, false, false, incentivePool); err != nil {
			t.Fatalf("checked-in config/env/prod failed validatePublicGenesisAllocationsMatchWithOptions: %v", err)
		}
	} else if !os.IsNotExist(err) {
		t.Fatalf("stat deploy/mainnet51025: %v", err)
	}

	                                                                                                                                             
	overAllocDir := filepath.Join(t.TempDir(), "over-alloc")
	err := generateNetworkTopologyWithValidatorFundingSource(
		overAllocDir, 4, 4, protocol.ProductionChainID, "127.0.0.1", 6000, "",
		runtimeProfileGeneric, allocations, false, "", testNetworkGuardian(),
	)
	if err == nil || !strings.Contains(err.Error(), "exceeds total_supply") {
		t.Fatalf("without funding source err=%v want exceeds total_supply", err)
	}
	if _, statErr := os.Stat(overAllocDir); !os.IsNotExist(statErr) {
		t.Fatalf("failed generation left directory behind: %v", statErr)
	}

	                                                                                                                 
	outputDir := filepath.Join(t.TempDir(), "mainnet51025")
	if err := generateNetworkTopologyWithValidatorFundingSource(
		outputDir, 4, 4, protocol.ProductionChainID, "127.0.0.1", 6000, "",
		runtimeProfileGeneric, allocations, false, incentivePool, testNetworkGuardian(),
	); err != nil {
		t.Fatalf("generate mainnet 51025 with funding source: %v", err)
	}
	genesis, err := config.LoadGenesisConfig(filepath.Join(outputDir, "genesis.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(genesis.Tokens, config.ProductionGenesisTokens()) {
		t.Fatal("generated mainnet 51025 tokens do not match ProductionGenesisTokens()")
	}
	if len(genesis.Alloc) != 22 {
		t.Fatalf("generated mainnet 51025 alloc count=%d want 22 (4 validators + 18 ordinary)", len(genesis.Alloc))
	}
	if got := genesis.Alloc[launchAddr].Balances[assetid.FB].Balance; got != "12900000000000000" {
		t.Fatalf("launch address FB=%s want 12900000000000000", got)
	}
	if got := genesis.Alloc[incentivePool].Balances[assetid.FB].Balance; got != "499974400000000" {
		t.Fatalf("incentive pool FB=%s want 499974400000000 (5M - 256 FB)", got)
	}
	sumFB := new(big.Int)
	for addr, item := range genesis.Alloc {
		fb, ok := item.Balances[assetid.FB]
		if !ok {
			t.Fatalf("missing FB balance for %s", addr)
		}
		if fb.Balance != "" {
			v, _ := new(big.Int).SetString(fb.Balance, 10)
			sumFB.Add(sumFB, v)
		}
		if fb.MinerLockedBalance != "" {
			v, _ := new(big.Int).SetString(fb.MinerLockedBalance, 10)
			sumFB.Add(sumFB, v)
		}
	}
	wantTotal := new(big.Int).SetUint64(protocol.ProductionGenesisFBSupplyRaw)
	if sumFB.Cmp(wantTotal) != 0 {
		t.Fatalf("total allocated FB=%s want %s", sumFB, wantTotal)
	}
	if err := validateExistingNetworkTopologyWithProfile(outputDir, 4, 4, protocol.ProductionChainID, runtimeProfileGeneric); err != nil {
		t.Fatalf("validateExistingNetworkTopology failed: %v", err)
	}
	if err := validatePublicGenesisAllocationsMatchWithOptions(outputDir, allocations, false, false, incentivePool); err != nil {
		t.Fatalf("validatePublicGenesisAllocationsMatchWithOptions failed: %v", err)
	}
	if err := validatePublicGenesisAllocationsMatchWithOptions(outputDir, allocations, false, false, ""); err == nil {
		t.Fatal("matching without funding source unexpectedly succeeded")
	}

	                                                                                                                         
	exactDrain := map[string]config.GenesisAlloc{
		testOrdinaryGenesisAddress: {Balances: map[string]config.GenesisBalance{
			assetid.FB: {Balance: "25600000000"},                         
		}},
	}
	if _, err := applyValidatorFundingSource(exactDrain, nil, testOrdinaryGenesisAddress, big.NewInt(25600000000)); err == nil || !strings.Contains(err.Error(), "strictly exceed") {
		t.Fatalf("exact drain err=%v want strictly exceed", err)
	}
	if _, err := applyValidatorFundingSource(exactDrain, nil, testOrdinaryGenesisAddress, big.NewInt(25600000001)); err == nil || !strings.Contains(err.Error(), "strictly exceed") {
		t.Fatalf("shortfall err=%v want strictly exceed", err)
	}
	if _, err := applyValidatorFundingSource(exactDrain, nil, incentivePool, big.NewInt(1)); err == nil || !strings.Contains(err.Error(), "not present") {
		t.Fatalf("missing source err=%v want not present", err)
	}
	if _, err := applyValidatorFundingSource(exactDrain, nil, " "+testOrdinaryGenesisAddress, big.NewInt(1)); err == nil || !strings.Contains(err.Error(), "canonical 0x account") {
		t.Fatalf("whitespace source err=%v want canonical 0x account", err)
	}
}
