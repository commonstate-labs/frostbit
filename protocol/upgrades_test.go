package protocol

import (
	"encoding/hex"
	"strings"
	"testing"
)

func TestCompiledUpgradeSchedulesAreValid(t *testing.T) {
	upgradeScheduleMu.RLock()
	chainIDs := make([]uint64, 0, len(compiledUpgradeSchedules))
	for chainID := range compiledUpgradeSchedules {
		chainIDs = append(chainIDs, chainID)
	}
	upgradeScheduleMu.RUnlock()
	for _, chainID := range chainIDs {
		if err := ValidateUpgradeSchedule(chainID); err != nil {
			t.Fatalf("chain %d: %v", chainID, err)
		}
	}
}

func TestLocal20EVMFeeUpgradeBoundary(t *testing.T) {
	if Local20EVMFeeActivationHeight != 1 || Local20TokenMetadataActivationHeight != 1 {
		t.Fatal("fresh Local20 must activate fees and token metadata at its first block")
	}
	schedule := UpgradeSchedule(Local20ChainID)
	if len(schedule) != 2 || schedule[0].Version != 2 || schedule[0].ID != UpgradeLocal20EVMFee ||
		schedule[0].ActivationHeight != Local20EVMFeeActivationHeight ||
		schedule[1] != (Upgrade{Version: 3, ActivationHeight: Local20V11ActivationHeight, ID: UpgradeV11}) {
		t.Fatalf("unexpected Local20 fee upgrade: %+v", schedule)
	}
	if !UpgradePending(Local20ChainID, Local20EVMFeeActivationHeight-1, LegacyVersion, UpgradeLocal20EVMFee) ||
		UpgradePending(Local20ChainID, Local20EVMFeeActivationHeight, LegacyVersion, UpgradeLocal20EVMFee) {
		t.Fatal("Local20 fee activation boundary is inconsistent")
	}
}

func TestProduction51025EVMV4Schedule(t *testing.T) {
	if err := ValidateUpgradeSchedule(ProductionChainID); err != nil {
		t.Fatalf("51025 upgrade schedule invalid: %v", err)
	}
	schedule := UpgradeSchedule(ProductionChainID)
	if len(schedule) != 3 ||
		schedule[0] != (Upgrade{Version: 2, ActivationHeight: 40000, ID: UpgradeEVMV4Init}) ||
		schedule[1] != (Upgrade{Version: 3, ActivationHeight: 100000, ID: UpgradeEVMV4Activate}) ||
		schedule[2] != (Upgrade{Version: 4, ActivationHeight: ProductionV11ActivationHeight, ID: UpgradeV11}) {
		t.Fatalf("unexpected 51025 upgrade schedule: %+v", schedule)
	}
	initCfg, ok := LookupEVMV4InitConfig(ProductionChainID)
	if !ok || hex.EncodeToString(initCfg.AccountSecp256k1GuardianPubkey) != ProductionEVMV4AccountGuardianPubkeyHex {
		t.Fatalf("51025 EVM V4 init config missing or invalid: ok=%v pub=%x", ok, initCfg.AccountSecp256k1GuardianPubkey)
	}
	actCfg, ok := LookupEVMV4ActivateConfig(ProductionChainID)
	if !ok || hex.EncodeToString(actCfg.AccountSecp256k1GuardianPubkey) != ProductionEVMV4AccountGuardianPubkeyHex ||
		actCfg.DepositGraceBlocks != 180 || actCfg.SweepActivateDelayBlocks != 60 || len(actCfg.VaultRefs) != 5 {
		t.Fatalf("51025 EVM V4 activate config missing or invalid: ok=%v cfg=%+v", ok, actCfg)
	}
	seenRefs := make(map[string]string, 5)
	for _, chain := range []string{"arb", "base", "bnb", "eth", "trx"} {
		ref := strings.TrimSpace(actCfg.VaultRefs[chain])
		if ref == "" {
			t.Fatalf("51025 EVM V4 activate vault ref missing for %s", chain)
		}
		norm := strings.ToLower(ref)
		if prev, dup := seenRefs[norm]; dup {
			t.Fatalf("51025 EVM V4 activate duplicate vault ref %s between %s and %s", ref, prev, chain)
		}
		seenRefs[norm] = chain
	}
	if !UpgradePending(ProductionChainID, ProductionEVMV4InitActivationHeight-1, LegacyVersion, UpgradeEVMV4Init) ||
		UpgradePending(ProductionChainID, ProductionEVMV4InitActivationHeight, LegacyVersion, UpgradeEVMV4Init) {
		t.Fatal("51025 EVM V4 init pending boundary is inconsistent")
	}
	if !UpgradePending(ProductionChainID, 99999, 2, UpgradeEVMV4Activate) ||
		UpgradePending(ProductionChainID, 100000, 2, UpgradeEVMV4Activate) ||
		UpgradePending(ProductionChainID, 99999, 3, UpgradeEVMV4Activate) {
		t.Fatal("51025 EVM V4 activate pending boundary is inconsistent")
	}
	for _, height := range []uint64{1, 42599, 42600, 1000000} {
		if UpgradePending(ProductionChainID, height, LegacyVersion, UpgradeBTCFeeConfigV2) {
			t.Fatalf("51025 unexpectedly has pending BTC migration at height %d", height)
		}
	}
}

func TestUpgradeScheduleReturnsCopy(t *testing.T) {
	const syntheticChainID = 9901
	restore := SetUpgradeScheduleForTest(syntheticChainID, []Upgrade{{Version: 2, ActivationHeight: 42600, ID: UpgradeBTCFeeConfigV2}})
	t.Cleanup(restore)
	first := UpgradeSchedule(syntheticChainID)
	first[0].ActivationHeight++
	second := UpgradeSchedule(syntheticChainID)
	if second[0].ActivationHeight != 42600 {
		t.Fatal("caller mutated compiled upgrade schedule")
	}
	if !UpgradePending(syntheticChainID, 42599, LegacyVersion, UpgradeBTCFeeConfigV2) ||
		UpgradePending(syntheticChainID, 42600, LegacyVersion, UpgradeBTCFeeConfigV2) {
		t.Fatal("generic pending migration boundary changed")
	}
}

func TestWitnessRechargeEconomicsIsGenesisChainRule(t *testing.T) {
	if !WitnessRechargeEconomicsActive(51025) {
		t.Fatal("launch chain must enforce economics from its first request")
	}
	for _, chainID := range []uint64{0, 1, 1001, 1002} {
		if WitnessRechargeEconomicsActive(chainID) {
			t.Fatalf("historical/local chain %d unexpectedly enforces launch economics", chainID)
		}
	}
}

func TestParseStateVersionRequiresCanonicalDecimal(t *testing.T) {
	if got, err := ParseStateVersion([]byte("2")); err != nil || got != 2 {
		t.Fatalf("parse version: got=%d err=%v", got, err)
	}
	for _, raw := range []string{"", "0", "02", " 2", "2\n", "v2"} {
		if _, err := ParseStateVersion([]byte(raw)); err == nil {
			t.Fatalf("accepted invalid version %q", raw)
		}
	}
}

func TestEVMV4UpgradeConfigIsolationAndVersionSupport(t *testing.T) {
	if CurrentVersion != 5 {
		t.Fatalf("CurrentVersion=%d want 5", CurrentVersion)
	}
	if UpgradeEVMV4Init != "evm-vault-v4-init" || UpgradeEVMV4Activate != "evm-vault-v4-activate" {
		t.Fatalf("unexpected upgrade IDs: %q %q", UpgradeEVMV4Init, UpgradeEVMV4Activate)
	}
	const syntheticChainID = 99401
	if _, ok := LookupEVMV4InitConfig(syntheticChainID); ok {
		t.Fatal("unexpected init config before registration")
	}
	if _, ok := LookupEVMV4ActivateConfig(syntheticChainID); ok {
		t.Fatal("unexpected activate config before registration")
	}
	initCfg := &EVMV4InitConfig{
		AccountSecp256k1GuardianPubkey: []byte{1, 2, 3, 4},
		VaultRefs:                      map[string]string{"eth": "0x2222222222222222222222222222222222222222"},
		DepositGraceBlocks:             100,
		SweepActivateDelayBlocks:       200,
	}
	restoreInit := SetEVMV4InitConfigForTest(syntheticChainID, initCfg)
	t.Cleanup(restoreInit)
	gotInit, ok := LookupEVMV4InitConfig(syntheticChainID)
	if !ok || len(gotInit.AccountSecp256k1GuardianPubkey) != 4 || gotInit.VaultRefs["eth"] != initCfg.VaultRefs["eth"] ||
		gotInit.DepositGraceBlocks != 100 || gotInit.SweepActivateDelayBlocks != 200 {
		t.Fatalf("unexpected init config: %+v ok=%v", gotInit, ok)
	}
	gotInit.AccountSecp256k1GuardianPubkey[0] = 0xff
	gotInit.VaultRefs["eth"] = "mutated"
	gotInit2, _ := LookupEVMV4InitConfig(syntheticChainID)
	if gotInit2.AccountSecp256k1GuardianPubkey[0] != 1 || gotInit2.VaultRefs["eth"] != initCfg.VaultRefs["eth"] {
		t.Fatal("caller mutated stored EVMV4InitConfig")
	}

	actCfg := &EVMV4ActivateConfig{
		AccountSecp256k1GuardianPubkey: []byte{5, 6},
		VaultRefs:                      map[string]string{"bnb": "0x3333333333333333333333333333333333333333"},
		DepositGraceBlocks:             300,
		SweepActivateDelayBlocks:       400,
	}
	restoreAct := SetEVMV4ActivateConfigForTest(syntheticChainID, actCfg)
	t.Cleanup(restoreAct)
	gotAct, ok := LookupEVMV4ActivateConfig(syntheticChainID)
	if !ok || gotAct.VaultRefs["bnb"] != actCfg.VaultRefs["bnb"] || gotAct.DepositGraceBlocks != 300 || gotAct.SweepActivateDelayBlocks != 400 {
		t.Fatalf("unexpected activate config: %+v ok=%v", gotAct, ok)
	}
	schedule := []Upgrade{
		{Version: 2, ActivationHeight: 10, ID: UpgradeBTCFeeConfigV2},
		{Version: 3, ActivationHeight: 20, ID: UpgradeBTCIsolationV3},
		{Version: 4, ActivationHeight: 30, ID: UpgradeEVMV4Init},
		{Version: 5, ActivationHeight: 40, ID: UpgradeEVMV4Activate},
	}
	if err := ValidateUpgradeScheduleEntries(syntheticChainID, schedule); err != nil {
		t.Fatalf("valid v2..v5 schedule rejected: %v", err)
	}
}

func TestIsEVMV4AccountChainAndKnownUpgradeID(t *testing.T) {
	for _, c := range []string{"arb", "base", "bnb", "eth", "trx", " ETH ", "TRX", "Base"} {
		if !IsEVMV4AccountChain(c) {
			t.Fatalf("expected %q to be an EVM V4 account chain", c)
		}
	}
	for _, c := range []string{"", " ", "btc", "BTC", "sol", "eth2", "tron"} {
		if IsEVMV4AccountChain(c) {
			t.Fatalf("unexpected EVM V4 account chain match for %q", c)
		}
	}
	for _, id := range []string{UpgradeBTCFeeConfigV2, UpgradeBTCIsolationV3, UpgradeLocal20EVMFee, UpgradeEVMV4Init, UpgradeEVMV4Activate} {
		if !IsKnownUpgradeID(id) {
			t.Fatalf("known upgrade ID %q rejected", id)
		}
	}
	for _, id := range []string{"", "other", "btc-withdraw-isolation-v3 ", "evm-vault-v4-init\n"} {
		if IsKnownUpgradeID(id) {
			t.Fatalf("unknown upgrade ID %q accepted", id)
		}
	}
}

func TestParseUpgradeReceiptStrictValidation(t *testing.T) {
	for _, u := range []Upgrade{
		{Version: 2, ActivationHeight: 1, ID: UpgradeLocal20EVMFee},
		{Version: 2, ActivationHeight: 50, ID: UpgradeEVMV4Init},
		{Version: 3, ActivationHeight: 100, ID: UpgradeEVMV4Activate},
		{Version: 3, ActivationHeight: 123, ID: UpgradeBTCIsolationV3},
		{Version: 5, ActivationHeight: 999999, ID: UpgradeEVMV4Activate},
	} {
		raw := []byte(UpgradeReceiptValue(u))
		got, err := ParseUpgradeReceipt(u.Version, raw)
		if err != nil || got != u {
			t.Fatalf("ParseUpgradeReceipt(%d, %q) = (%+v, %v), want %+v", u.Version, raw, got, err, u)
		}
	}
	for _, tc := range []struct {
		name    string
		version uint64
		raw     string
	}{
		{"legacy v1", LegacyVersion, "version=1;activation_height=1;id=" + UpgradeBTCFeeConfigV2},
		{"future version", CurrentVersion + 1, "version=6;activation_height=1;id=" + UpgradeBTCFeeConfigV2},
		{"empty", 3, ""},
		{"version mismatch", 3, "version=4;activation_height=10;id=" + UpgradeBTCIsolationV3},
		{"missing id separator", 3, "version=3;activation_height=10"},
		{"zero height", 3, "version=3;activation_height=0;id=" + UpgradeBTCIsolationV3},
		{"leading zero height", 3, "version=3;activation_height=010;id=" + UpgradeBTCIsolationV3},
		{"unknown id", 3, "version=3;activation_height=10;id=other"},
		{"trailing newline", 3, "version=3;activation_height=10;id=" + UpgradeBTCIsolationV3 + "\n"},
		{"extra suffix", 3, "version=3;activation_height=10;id=" + UpgradeBTCIsolationV3 + ";extra=1"},
	} {
		if _, err := ParseUpgradeReceipt(tc.version, []byte(tc.raw)); err == nil {
			t.Fatalf("case %s: accepted invalid receipt %q", tc.name, tc.raw)
		}
	}
}

func TestValidateUpgradeScheduleEntriesHardening(t *testing.T) {
	const cid = 99409
	                                                                                                    
	valid51025 := []Upgrade{
		{Version: 2, ActivationHeight: 10, ID: UpgradeEVMV4Init},
		{Version: 3, ActivationHeight: 20, ID: UpgradeEVMV4Activate},
		{Version: 4, ActivationHeight: 30, ID: UpgradeBTCIsolationV3},
	}
	if err := ValidateUpgradeScheduleEntries(cid, valid51025); err != nil {
		t.Fatalf("valid 51025-style schedule rejected: %v", err)
	}
	for _, tc := range []struct {
		name     string
		schedule []Upgrade
	}{
		{"unknown ID", []Upgrade{{Version: 2, ActivationHeight: 10, ID: "custom-upgrade"}}},
		{"duplicate ID", []Upgrade{
			{Version: 2, ActivationHeight: 10, ID: UpgradeBTCFeeConfigV2},
			{Version: 3, ActivationHeight: 20, ID: UpgradeBTCFeeConfigV2},
		}},
		{"btc isolation at v2", []Upgrade{
			{Version: 2, ActivationHeight: 10, ID: UpgradeBTCIsolationV3},
		}},
		{"activate without init", []Upgrade{
			{Version: 2, ActivationHeight: 10, ID: UpgradeEVMV4Activate},
		}},
		{"activate before init", []Upgrade{
			{Version: 2, ActivationHeight: 10, ID: UpgradeEVMV4Activate},
			{Version: 3, ActivationHeight: 20, ID: UpgradeEVMV4Init},
		}},
	} {
		if err := ValidateUpgradeScheduleEntries(cid, tc.schedule); err == nil {
			t.Fatalf("case %s: accepted invalid schedule %+v", tc.name, tc.schedule)
		}
	}

	                                                            
	restore := SetUpgradeScheduleForTest(cid, valid51025[:2])
	if got := UpgradeSchedule(cid); len(got) != 2 || got[1].ID != UpgradeEVMV4Activate {
		t.Fatalf("unexpected injected schedule: %+v", got)
	}
	restore()
	if got := UpgradeSchedule(cid); len(got) != 0 {
		t.Fatalf("schedule not restored after cleanup: %+v", got)
	}
}
