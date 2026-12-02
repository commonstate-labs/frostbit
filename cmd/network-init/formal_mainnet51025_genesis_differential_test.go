package main

import (
	"dex/assetid"
	"dex/config"
	"dex/formal/itftrace"
	"dex/protocol"
	"dex/utils"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

const (
	formalMainnet51025GenesisITFEnv = "DEX_FORMAL_ITF_MAINNET51025_SUPPLY"
	formalMainnetLaunchAddr         = "0x2432fbbc486c7f01f3960bbe3155f595d147ad07"
	formalMainnetIncentivePool      = "0x661420f2dda9d1da7377e25f943b56507d00a754"
	formalValidatorTotalFBRaw       = int64(6_400_000_000)                                      
)

                                                                                            
                                                                                                    
func TestFormalMainnet51025GenesisCheckedInArtifactsConservation(t *testing.T) {
	prodDir := filepath.Join("..", "..", "config", "env", "prod")
	prodGenesis, err := config.LoadGenesisConfig(filepath.Join(prodDir, "genesis.json"))
	if err != nil {
		t.Fatalf("load prod genesis.json: %v", err)
	}
	if prodGenesis.ChainID != protocol.ProductionChainID {
		t.Fatalf("prod genesis chain_id=%d want %d", prodGenesis.ChainID, protocol.ProductionChainID)
	}
	if err := validateProductionGenesisTokens(prodGenesis.Tokens); err != nil {
		t.Fatalf("validateProductionGenesisTokens(prod): %v", err)
	}
	if len(prodGenesis.Tokens) != 16 {
		t.Fatalf("prod token count=%d want 16", len(prodGenesis.Tokens))
	}

	var fbCount, bridgedCount int
	for _, tok := range prodGenesis.Tokens {
		switch tok.Type {
		case "SYSTEM":
			fbCount++
			if tok.Address != assetid.FB || tok.TotalSupply != strconv.FormatUint(protocol.ProductionGenesisFBSupplyRaw, 10) {
				t.Fatalf("unexpected SYSTEM token: %+v", tok)
			}
		case "BRIDGED":
			bridgedCount++
			if tok.TotalSupply != "0" {
				t.Fatalf("I1 bridged asset %s total_supply=%q want 0", tok.Address, tok.TotalSupply)
			}
		default:
			t.Fatalf("unexpected token type %q", tok.Type)
		}
	}
	if fbCount != 1 || bridgedCount != 15 {
		t.Fatalf("token breakdown fb=%d bridged=%d want 1/15", fbCount, bridgedCount)
	}

	prodPeers, err := config.LoadPeerManifest(filepath.Join(prodDir, "peers.json"))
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
	if len(prodGenesis.Alloc) != 22 {
		t.Fatalf("prod alloc address count=%d want 22 (18 ordinary + 4 validators)", len(prodGenesis.Alloc))
	}

	                                                                                         
	sumFB := new(big.Int)
	var count129M, countIncentive, count1M, countVal int
	for addr, alloc := range prodGenesis.Alloc {
		if addr == "default" || !utils.IsDexAddress(addr) {
			t.Fatalf("non-canonical address %q in prod genesis", addr)
		}
		if len(alloc.Balances) != 1 {
			t.Fatalf("address %s has %d tokens, want 1 (FB only)", addr, len(alloc.Balances))
		}
		fb, ok := alloc.Balances[assetid.FB]
		if !ok {
			t.Fatalf("address %s missing FB", addr)
		}
		if _, isVal := validatorSet[addr]; isVal {
			if fb.Balance != "3200000000" || fb.MinerLockedBalance != "3200000000" {
				t.Fatalf("validator %s unexpected FB balance=%+v", addr, fb)
			}
			countVal++
			sumFB.Add(sumFB, big.NewInt(formalValidatorTotalFBRaw))
			continue
		}
		if strings.TrimSpace(fb.MinerLockedBalance) != "" {
			t.Fatalf("ordinary address %s must not carry miner_locked_balance", addr)
		}
		amt, ok := new(big.Int).SetString(fb.Balance, 10)
		if !ok || amt.Sign() <= 0 {
			t.Fatalf("address %s invalid FB balance %q", addr, fb.Balance)
		}
		switch fb.Balance {
		case "12900000000000000":
			if addr != formalMainnetLaunchAddr {
				t.Fatalf("unexpected 129M address %s", addr)
			}
			count129M++
		case "499974400000000":
			if addr != formalMainnetIncentivePool {
				t.Fatalf("unexpected post-funding incentive pool address %s", addr)
			}
			countIncentive++
		case "100000000000000":
			count1M++
		default:
			t.Fatalf("unexpected allocation %s=%s", addr, fb.Balance)
		}
		sumFB.Add(sumFB, amt)
	}
	if count129M != 1 || countIncentive != 1 || count1M != 16 || countVal != 4 {
		t.Fatalf("distribution 129M=%d incentive=%d 1M=%d validators=%d want 1/1/16/4", count129M, countIncentive, count1M, countVal)
	}
	wantSupply := new(big.Int).SetUint64(protocol.ProductionGenesisFBSupplyRaw)
	if sumFB.Cmp(wantSupply) != 0 {
		t.Fatalf("I1 sum(22 addresses)=%s != FB.total_supply=%s", sumFB, wantSupply)
	}
	if err := validateGenesisAllocationsWithinSupply(prodGenesis); err != nil {
		t.Fatalf("validateGenesisAllocationsWithinSupply(prod): %v", err)
	}
	if _, err := os.Stat(filepath.Join("..", "..", "deploy", "mainnet51025")); err == nil {
		checkedManifest, err := loadPublicGenesisAllocations(filepath.Join("..", "..", "deploy", "mainnet51025", "genesis-allocations.mainnet51025.json"))
		if err != nil {
			t.Fatalf("load mainnet51025 allocations manifest: %v", err)
		}
		if err := validatePublicGenesisAllocationsMatchWithOptions(prodDir, checkedManifest, false, false, formalMainnetIncentivePool); err != nil {
			t.Fatalf("prod genesis failed exact manifest match with funding source: %v", err)
		}
		if err := validatePublicGenesisAllocationsMatchWithOptions(prodDir, checkedManifest, false, false, ""); err == nil {
			t.Fatal("prod genesis unexpectedly matched pre-funding manifest without funding source")
		}
	} else if !os.IsNotExist(err) {
		t.Fatalf("stat deploy/mainnet51025: %v", err)
	}

	                                                                                            
	tamperedBridged := append([]config.GenesisToken(nil), prodGenesis.Tokens...)
	tamperedBridged[1].TotalSupply = "1"
	if err := validateProductionGenesisTokens(tamperedBridged); err == nil {
		t.Fatal("validateProductionGenesisTokens accepted nonzero bridged supply")
	}
	tamperedFB := append([]config.GenesisToken(nil), prodGenesis.Tokens...)
	tamperedFB[0].TotalSupply = "15000000000000001"
	if err := validateProductionGenesisTokens(tamperedFB); err == nil {
		t.Fatal("validateProductionGenesisTokens accepted tampered FB supply")
	}
}

                                                                                                    
func TestFormalMainnet51025GenesisDefaultTokensChainIsolation(t *testing.T) {
	wantProd := config.ProductionGenesisTokens()
	wantDefault := config.DefaultGenesisConfig().Tokens

	prodGen, err := defaultGenesisForNetwork(runtimeProfileGeneric, protocol.ProductionChainID)
	if err != nil {
		t.Fatalf("defaultGenesisForNetwork(generic, 51025): %v", err)
	}
	if !reflect.DeepEqual(prodGen.Tokens, wantProd) {
		t.Fatal("generic+51025 did not select ProductionGenesisTokens()")
	}

	for _, tc := range []struct {
		name    string
		profile runtimeProfile
		chainID uint64
	}{
		{"generic-local20", runtimeProfileGeneric, protocol.Local20ChainID},
		{"generic-dev51520", runtimeProfileGeneric, 51520},
		{"generic-other99999", runtimeProfileGeneric, 99999},
		{"localdevnet20-51025", runtimeProfileLocalDevnet20, protocol.ProductionChainID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gen, err := defaultGenesisForNetwork(tc.profile, tc.chainID)
			if err != nil {
				t.Fatalf("defaultGenesisForNetwork(%s,%d): %v", tc.profile, tc.chainID, err)
			}
			if reflect.DeepEqual(gen.Tokens, wantProd) {
				t.Fatalf("%s unexpectedly selected ProductionGenesisTokens()", tc.name)
			}
			if tc.profile == runtimeProfileGeneric && !reflect.DeepEqual(gen.Tokens, wantDefault) {
				t.Fatalf("%s did not preserve DefaultGenesisConfig().Tokens", tc.name)
			}
		})
	}
}

                                                                                           
                                                                                                   
func TestFormalMainnet51025GenesisValidatorFundingSourceBoundary(t *testing.T) {
	baseAllocs := reconstructPreFundingMainnet51025OrdinaryAllocations(t, filepath.Join("..", "..", "config", "env", "prod"))
	origIncentive := baseAllocs[formalMainnetIncentivePool].Balances[assetid.FB].Balance
	const exactDrainN int64 = 78_125                                                           

	                                                                                                         
	{
		valCost := new(big.Int).Mul(big.NewInt(exactDrainN-1), big.NewInt(formalValidatorTotalFBRaw))
		adjusted, err := applyValidatorFundingSource(baseAllocs, nil, formalMainnetIncentivePool, valCost)
		if err != nil {
			t.Fatalf("N=78124 funding failed: %v", err)
		}
		gotRem := adjusted[formalMainnetIncentivePool].Balances[assetid.FB].Balance
		if gotRem != strconv.FormatInt(formalValidatorTotalFBRaw, 10) {
			t.Fatalf("N=78124 remaining=%s want %d", gotRem, formalValidatorTotalFBRaw)
		}
		                                    
		if baseAllocs[formalMainnetIncentivePool].Balances[assetid.FB].Balance != origIncentive {
			t.Fatal("applyValidatorFundingSource mutated caller allocations map")
		}
		                                                              
		sum := new(big.Int).Set(valCost)
		for _, alloc := range adjusted {
			v, _ := new(big.Int).SetString(alloc.Balances[assetid.FB].Balance, 10)
			if v.Sign() <= 0 {
				t.Fatal("zero or negative ordinary balance after funding")
			}
			sum.Add(sum, v)
		}
		if sum.Cmp(new(big.Int).SetUint64(protocol.ProductionGenesisFBSupplyRaw)) != 0 {
			t.Fatalf("N=78124 total sum=%s != 150M FB", sum)
		}
	}

	                                                                                                                   
	exactCost := new(big.Int).Mul(big.NewInt(exactDrainN), big.NewInt(formalValidatorTotalFBRaw))
	if _, err := applyValidatorFundingSource(baseAllocs, nil, formalMainnetIncentivePool, exactCost); err == nil {
		t.Fatal("I1 violation: exact drain (bal == validatorTotalFB) was accepted")
	}

	                                                             
	overCost := new(big.Int).Mul(big.NewInt(exactDrainN+1), big.NewInt(formalValidatorTotalFBRaw))
	if _, err := applyValidatorFundingSource(baseAllocs, nil, formalMainnetIncentivePool, overCost); err == nil {
		t.Fatal("I1 violation: shortfall (bal < validatorTotalFB) was accepted")
	}

	                                                                
	overlap := map[string]struct{}{formalMainnetIncentivePool: {}}
	if _, err := applyValidatorFundingSource(baseAllocs, overlap, formalMainnetIncentivePool, big.NewInt(formalValidatorTotalFBRaw)); err == nil {
		t.Fatal("I1 violation: funding source overlapping node identity was accepted")
	}

	                                                                                                                    
	if _, err := applyValidatorFundingSource(baseAllocs, nil, testOrdinaryGenesisAddress, big.NewInt(formalValidatorTotalFBRaw)); err == nil {
		t.Fatal("missing funding source accepted")
	}
	if _, err := applyValidatorFundingSource(baseAllocs, nil, formalMainnetIncentivePool, big.NewInt(0)); err == nil {
		t.Fatal("zero validatorTotalFB accepted")
	}
	if _, err := applyValidatorFundingSource(baseAllocs, nil, formalMainnetIncentivePool, big.NewInt(-1)); err == nil {
		t.Fatal("negative validatorTotalFB accepted")
	}
	if _, err := applyValidatorFundingSource(nil, nil, formalMainnetIncentivePool, big.NewInt(formalValidatorTotalFBRaw)); err == nil {
		t.Fatal("empty allocations accepted")
	}
	if _, err := applyValidatorFundingSource(baseAllocs, nil, strings.ToUpper(formalMainnetIncentivePool), big.NewInt(formalValidatorTotalFBRaw)); err == nil {
		t.Fatal("non-canonical uppercase funding source accepted")
	}
	withLocked := map[string]config.GenesisAlloc{
		formalMainnetIncentivePool: {Balances: map[string]config.GenesisBalance{
			assetid.FB: {Balance: "500000000000000", MinerLockedBalance: "1"},
		}},
	}
	if _, err := applyValidatorFundingSource(withLocked, nil, formalMainnetIncentivePool, big.NewInt(formalValidatorTotalFBRaw)); err == nil {
		t.Fatal("funding source with miner_locked_balance accepted")
	}
}

                                                                                                  
                                                                        
func TestFormalMainnet51025GenesisGenerateAndValidateDirDifferential(t *testing.T) {
	allocations := reconstructPreFundingMainnet51025OrdinaryAllocations(t, filepath.Join("..", "..", "config", "env", "prod"))

	                                                                                       
	noFundDir := filepath.Join(t.TempDir(), "no-fund")
	if err := generateNetworkTopologyWithValidatorFundingSource(
		noFundDir, 4, 5, protocol.ProductionChainID, "127.0.0.1", 6000, "",
		runtimeProfileGeneric, allocations, false, "", testNetworkGuardian(),
	); err == nil {
		t.Fatal("51025 generation without validator funding source unexpectedly succeeded")
	}
	if _, err := os.Stat(noFundDir); !os.IsNotExist(err) {
		t.Fatalf("failed generation left partial directory: %v", err)
	}

	                                                                                           
	outDir := filepath.Join(t.TempDir(), "prod51025")
	if err := generateNetworkTopologyWithValidatorFundingSource(
		outDir, 4, 5, protocol.ProductionChainID, "127.0.0.1", 6000, "",
		runtimeProfileGeneric, allocations, false, formalMainnetIncentivePool, testNetworkGuardian(),
	); err != nil {
		t.Fatalf("generate mainnet 51025 dir: %v", err)
	}

	                                   
	if err := validateExistingNetworkTopologyWithProfileAndTailArbitrageFunding(outDir, 4, 5, protocol.ProductionChainID, runtimeProfileGeneric, false); err != nil {
		t.Fatalf("validate-dir topology failed: %v", err)
	}
	if err := validatePublicGenesisAllocationsMatchWithOptions(outDir, allocations, false, false, formalMainnetIncentivePool); err != nil {
		t.Fatalf("validate-dir allocations match failed: %v", err)
	}

	                                                                                                           
	genesisPath := filepath.Join(outDir, "genesis.json")
	genesis, err := config.LoadGenesisConfig(genesisPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, hasDefault := genesis.Alloc["default"]; hasDefault {
		t.Fatal("generated 51025 genesis must not contain 'default'")
	}
	if len(genesis.Alloc) != 22 {
		t.Fatalf("alloc count=%d want 22 (4 validators + 18 ordinary)", len(genesis.Alloc))
	}
	manifest, err := config.LoadPeerManifest(filepath.Join(outDir, "peers.json"))
	if err != nil {
		t.Fatal(err)
	}
	validatorSet := make(map[string]struct{}, len(manifest.GenesisValidators))
	for _, v := range manifest.GenesisValidators {
		validatorSet[v.Address] = struct{}{}
		if _, overlapsOrdinary := allocations[v.Address]; overlapsOrdinary {
			t.Fatalf("I1 validator %s overlaps ordinary genesis address", v.Address)
		}
	}
	sumFB := new(big.Int)
	for addr, item := range genesis.Alloc {
		if len(item.Balances) != 1 {
			t.Fatalf("account %s unexpectedly funded non-FB token in mainnet 51025", addr)
		}
		fb := item.Balances[assetid.FB]
		if _, isVal := validatorSet[addr]; isVal {
			if fb.Balance != "3200000000" || fb.MinerLockedBalance != "3200000000" {
				t.Fatalf("validator %s unexpected balance=%+v", addr, fb)
			}
			sumFB.Add(sumFB, big.NewInt(formalValidatorTotalFBRaw))
		} else {
			if fb.MinerLockedBalance != "" {
				t.Fatalf("ordinary %s has miner_locked_balance", addr)
			}
			v, _ := new(big.Int).SetString(fb.Balance, 10)
			if v.Sign() <= 0 {
				t.Fatalf("ordinary %s non-positive balance %s", addr, fb.Balance)
			}
			sumFB.Add(sumFB, v)
		}
	}
	if sumFB.Cmp(new(big.Int).SetUint64(protocol.ProductionGenesisFBSupplyRaw)) != 0 {
		t.Fatalf("I1 generated total FB=%s != 150M FB", sumFB)
	}

	                                                                                      
	origBytes, err := os.ReadFile(genesisPath)
	if err != nil {
		t.Fatal(err)
	}
	tampered := *genesis
	tampered.Tokens = append([]config.GenesisToken(nil), genesis.Tokens...)
	tampered.Tokens[1].TotalSupply = "1"
	if err := config.SaveGenesisConfig(genesisPath, &tampered); err != nil {
		t.Fatal(err)
	}
	if err := validateExistingNetworkTopologyWithProfileAndTailArbitrageFunding(outDir, 4, 5, protocol.ProductionChainID, runtimeProfileGeneric, false); err == nil {
		t.Fatal("validate-dir accepted tampered nonzero bridged supply")
	}
	if err := os.WriteFile(genesisPath, origBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	                                                                               
	if pattern := strings.TrimSpace(os.Getenv(formalMainnet51025GenesisITFEnv)); pattern != "" {
		matches, err := filepath.Glob(pattern)
		if err != nil || len(matches) == 0 {
			t.Fatalf("no ITF files matched %q (err=%v)", pattern, err)
		}
		trace, err := itftrace.Load(matches[0])
		if err != nil {
			t.Fatalf("load ITF: %v", err)
		}
		                                                                                                                               
		                                                                                                              
		scaledBase := map[string]config.GenesisAlloc{
			formalMainnetIncentivePool: {Balances: map[string]config.GenesisBalance{assetid.FB: {Balance: "2000000000"}}},
		}
		cases := []struct {
			edgeIdx  int
			n        int64
			overlap  bool
			bridged1 bool
		}{
			{1, 4, false, false},                      
			{2, 2, true, false},                      
			{3, 2, false, true},                               
			{4, 2, false, false},                              
		}
		for _, tc := range cases {
			st := trace.States[tc.edgeIdx]
			lastOp, err := st.Int("lastOp")
			if err != nil || lastOp != 1 {
				t.Fatalf("ITF state %d op=%d (err=%v) want 1 (OP_GENESIS_FUND)", tc.edgeIdx, lastOp, err)
			}
			modelAccepted, err := st.Bool("lastAccepted")
			if err != nil {
				t.Fatalf("ITF state %d lastAccepted: %v", tc.edgeIdx, err)
			}
			modelSourceBal, err := st.Int("sourceBal")
			if err != nil {
				t.Fatalf("ITF state %d sourceBal: %v", tc.edgeIdx, err)
			}
			var excl map[string]struct{}
			if tc.overlap {
				excl = map[string]struct{}{formalMainnetIncentivePool: {}}
			}
			tokens := config.ProductionGenesisTokens()
			if tc.bridged1 {
				tokens[1].TotalSupply = "1"
			}
			tokenErr := validateProductionGenesisTokens(tokens)
			adj, fundErr := applyValidatorFundingSource(scaledBase, excl, formalMainnetIncentivePool, big.NewInt(tc.n*600_000_000))
			prodAccepted := tokenErr == nil && fundErr == nil
			if prodAccepted != modelAccepted {
				t.Fatalf("ITF H0 edge %d prodAccepted=%v != model=%v (tokenErr=%v fundErr=%v)", tc.edgeIdx, prodAccepted, modelAccepted, tokenErr, fundErr)
			}
			if prodAccepted {
				wantRem := strconv.FormatInt(modelSourceBal, 10) + "00000000"
				if got := adj[formalMainnetIncentivePool].Balances[assetid.FB].Balance; got != wantRem {
					t.Fatalf("ITF H0 edge %d rem=%s want=%s", tc.edgeIdx, got, wantRem)
				}
			}
		}
	}
}
