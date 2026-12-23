package main

import (
	"bytes"
	"errors"
	"math"
	"math/big"
	"testing"

	"dex/frost/chain/evm"
	"dex/frost/core/curve"
	"dex/keys"
	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/proto"
)

type protocolStartupReader struct {
	height uint64
	data   map[string]string
}

func (r protocolStartupReader) Read(key string) (string, error) {
	value, ok := r.data[key]
	if !ok {
		return "", errors.New("not found")
	}
	return value, nil
}

func (r protocolStartupReader) GetFinalizedStateHeight() (uint64, bool, error) {
	return r.height, r.height > 0, nil
}

func TestProduction51025StartupUpgradeBoundary(t *testing.T) {
	reader := protocolStartupReader{data: map[string]string{}}
	if status, err := validatePersistedProtocolUpgradeState(reader, 51025, 0); err != nil ||
		status.Version != protocol.LegacyVersion || status.Pending == nil ||
		status.Pending.ID != protocol.UpgradeEVMV4Init || status.Pending.ActivationHeight != protocol.ProductionEVMV4InitActivationHeight {
		t.Fatalf("height=0 status=%+v err=%v", status, err)
	}
	if _, err := validatePersistedProtocolUpgradeState(reader, 51025, 1); err == nil {
		t.Fatal("missing 51025 token metadata receipt at height 1 was accepted")
	}
	reader.data[keys.KeyTokenMetadataUpgradeReceipt()] = protocol.TokenMetadataReceiptValue(51025)
	for _, height := range []uint64{1, 35988, protocol.ProductionEVMV4InitActivationHeight - 1} {
		reader.height = height
		status, err := validatePersistedProtocolUpgradeState(reader, 51025, reader.height)
		if err != nil || status.Version != protocol.LegacyVersion || status.Pending == nil || status.Pending.ID != protocol.UpgradeEVMV4Init {
			t.Fatalf("height=%d status=%+v err=%v", height, status, err)
		}
		if ok, err := pendingLegacyBTCFeeCompatibility(reader, 51025); err != nil || ok {
			t.Fatalf("height=%d legacy compatibility=%v err=%v", height, ok, err)
		}
	}
	                                                           
	if _, err := validatePersistedProtocolUpgradeState(reader, 51025, protocol.ProductionEVMV4InitActivationHeight); err == nil {
		t.Fatal("missing 51025 evm-vault-v4-init receipt at activation height was accepted")
	}
	                                                                                                                     
	reader.data[keys.KeyProtocolVersion()] = "2"
	reader.data[keys.KeyProtocolUpgradeReceipt(2)] = protocol.UpgradeReceiptValue(protocol.Upgrade{
		Version: 2, ActivationHeight: protocol.ProductionEVMV4InitActivationHeight, ID: protocol.UpgradeEVMV4Init,
	})
	wantV3 := protocol.Upgrade{Version: 3, ActivationHeight: protocol.ProductionEVMV4ActivateActivationHeight, ID: protocol.UpgradeEVMV4Activate}
	for _, height := range []uint64{protocol.ProductionEVMV4InitActivationHeight, protocol.ProductionEVMV4ActivateActivationHeight - 1} {
		reader.height = height
		if status, err := validatePersistedProtocolUpgradeState(reader, 51025, reader.height); err != nil || status.Version != 2 || status.Pending == nil || *status.Pending != wantV3 {
			t.Fatalf("post-v2 height=%d status=%+v err=%v", height, status, err)
		}
	}
	                                                           
	if _, err := validatePersistedProtocolUpgradeState(reader, 51025, protocol.ProductionEVMV4ActivateActivationHeight); err == nil {
		t.Fatal("missing 51025 evm-vault-v4-activate receipt at activation height was accepted")
	}
	                                                                                                                                                
	reader.data[keys.KeyProtocolVersion()] = "3"
	reader.data[keys.KeyProtocolUpgradeReceipt(3)] = protocol.UpgradeReceiptValue(wantV3)
	wantV4 := protocol.Upgrade{Version: 4, ActivationHeight: protocol.ProductionV11ActivationHeight, ID: protocol.UpgradeV11}
	for _, height := range []uint64{protocol.ProductionEVMV4ActivateActivationHeight, protocol.ProductionBLS12381ActivationHeight - 1} {
		reader.height = height
		if status, err := validatePersistedProtocolUpgradeState(reader, 51025, reader.height); err != nil || status.Version != 3 || status.Pending == nil || *status.Pending != wantV4 {
			t.Fatalf("post-v3 height=%d status=%+v err=%v", height, status, err)
		}
	}
	reader.data[keys.KeyBLS12381CutoverReceipt()] = protocol.BLS12381CutoverReceiptValue(51025)
	if _, err := validatePersistedProtocolUpgradeState(reader, 51025, protocol.ProductionBLS12381ActivationHeight-1); err == nil {
		t.Fatal("early 51025 BLS12-381 cutover receipt before H_cut was accepted")
	}
	delete(reader.data, keys.KeyBLS12381CutoverReceipt())
	if _, err := validatePersistedProtocolUpgradeState(reader, 51025, protocol.ProductionBLS12381ActivationHeight); err == nil {
		t.Fatal("missing 51025 BLS12-381 cutover receipt at H_cut was accepted")
	}
	reader.data[keys.KeyBLS12381CutoverReceipt()] = "chain=51025;height=110000;algo=bls12381_g2;cert_version=4"
	if _, err := validatePersistedProtocolUpgradeState(reader, 51025, protocol.ProductionBLS12381ActivationHeight); err == nil {
		t.Fatal("conflicting 51025 BLS12-381 cutover receipt at H_cut was accepted")
	}
	reader.data[keys.KeyBLS12381CutoverReceipt()] = protocol.BLS12381CutoverReceiptValue(51025)
	                                                                               
	const oldV11Height = 170000
	for _, height := range []uint64{protocol.ProductionBLS12381ActivationHeight, oldV11Height, 175364, wantV4.ActivationHeight - 1} {
		reader.height = height
		if status, err := validatePersistedProtocolUpgradeState(reader, 51025, reader.height); err != nil || status.Version != 3 || status.Pending == nil || *status.Pending != wantV4 {
			t.Fatalf("post-bls12381 height=%d status=%+v err=%v", height, status, err)
		}
	}
	for _, height := range []uint64{wantV4.ActivationHeight, wantV4.ActivationHeight + 1} {
		if _, err := validatePersistedProtocolUpgradeState(reader, 51025, height); err == nil {
			t.Fatalf("v3 state without v4 receipt accepted at height %d", height)
		}
	}
	reader.data[keys.KeyProtocolVersion()] = "4"
	oldV4 := wantV4
	oldV4.ActivationHeight = oldV11Height
	reader.data[keys.KeyProtocolUpgradeReceipt(4)] = protocol.UpgradeReceiptValue(oldV4)
	for _, height := range []uint64{oldV11Height, wantV4.ActivationHeight} {
		if _, err := validatePersistedProtocolUpgradeState(reader, 51025, height); err == nil {
			t.Fatalf("obsolete v4 receipt accepted at height %d", height)
		}
	}
	reader.data[keys.KeyProtocolUpgradeReceipt(4)] = protocol.UpgradeReceiptValue(wantV4)
	for _, height := range []uint64{wantV4.ActivationHeight, wantV4.ActivationHeight + 1} {
		if status, err := validatePersistedProtocolUpgradeState(reader, 51025, height); err != nil || status.Version != 4 || status.Pending != nil {
			t.Fatalf("post-v4 height=%d status=%+v err=%v", height, status, err)
		}
	}
}

func TestFrostVaultConfigLegacyExceptionIsNarrow(t *testing.T) {
	expected := &pb.FrostVaultConfig{Chain: "btc", VaultCount: 1, BtcNetwork: "mainnet", BtcFeeSatsPerVbyte: protocol.BTCFeeSatsPerVByteV2}
	legacy := &pb.FrostVaultConfig{Chain: "btc", VaultCount: 1, BtcNetwork: "mainnet"}
	if !frostVaultConfigMatchesProtocol(legacy, expected, true) {
		t.Fatal("pending exact legacy BTC fee was rejected")
	}
	if frostVaultConfigMatchesProtocol(legacy, expected, false) {
		t.Fatal("legacy BTC fee was accepted without a pending migration")
	}
	legacy.VaultCount = 2
	if frostVaultConfigMatchesProtocol(legacy, expected, true) {
		t.Fatal("compatibility exception masked an unrelated config mismatch")
	}
}

func testValidEVMSecpXOnlyKey(seed int64) []byte {
	grp := curve.NewSecp256k1Group()
	for s := seed; s < seed+1000; s++ {
		comp := grp.SerializePoint(grp.ScalarBaseMult(big.NewInt(s)))
		if px, err := evm.CanonicalEVMSecp256k1PublicKey(comp); err == nil {
			return px
		}
	}
	panic("failed to build valid EVM V4 secp256k1 pubkey")
}

func testValidBN128Key(seed int64) []byte {
	grp := curve.NewBN256Group()
	pub, err := evm.CanonicalBN128PublicKey(grp.SerializePoint(grp.ScalarBaseMult(big.NewInt(seed))))
	if err != nil {
		panic(err)
	}
	return pub
}

func TestReadPersistedEVMV4UpgradeStatusValidation(t *testing.T) {
	const chainID uint64 = 99511
	btcGuard := testValidEVMSecpXOnlyKey(101)
	v4Guard := testValidEVMSecpXOnlyKey(211)
	if bytes.Equal(btcGuard, v4Guard) {
		t.Fatal("test guardian keys unexpectedly equal")
	}
	schedule := []protocol.Upgrade{
		{Version: 2, ActivationHeight: 10, ID: protocol.UpgradeEVMV4Init},
		{Version: 3, ActivationHeight: 20, ID: protocol.UpgradeEVMV4Activate},
	}
	t.Cleanup(protocol.SetUpgradeScheduleForTest(chainID, schedule))
	t.Cleanup(protocol.SetEVMV4InitConfigForTest(chainID, &protocol.EVMV4InitConfig{
		AccountSecp256k1GuardianPubkey: v4Guard,
	}))
	t.Cleanup(protocol.SetEVMV4ActivateConfigForTest(chainID, &protocol.EVMV4ActivateConfig{
		VaultRefs:                map[string]string{"eth": "0x2222222222222222222222222222222222222222"},
		DepositGraceBlocks:       5,
		SweepActivateDelayBlocks: 3,
	}))
	btcCfgBytes, err := proto.Marshal(&pb.FrostVaultConfig{
		Chain: "btc", VaultCount: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340, GuardianPubkey: btcGuard,
	})
	if err != nil {
		t.Fatal(err)
	}
	r2 := protocol.UpgradeReceiptValue(schedule[0])
	r3 := protocol.UpgradeReceiptValue(schedule[1])

	t.Run("v1 before upgrades", func(t *testing.T) {
		reader := protocolStartupReader{height: 5, data: map[string]string{keys.KeyFrostVaultConfig("btc", 0): string(btcCfgBytes)}}
		st, err := readPersistedEVMV4UpgradeStatus(reader, chainID)
		if err != nil || st.InitApplied || st.ActivateApplied || !st.HasFinalizedHeight || st.FinalizedHeight != 5 {
			t.Fatalf("unexpected v1 status: %+v err=%v", st, err)
		}
	})

	t.Run("v2 init applied", func(t *testing.T) {
		reader := protocolStartupReader{height: 12, data: map[string]string{
			keys.KeyProtocolVersion():          "2",
			keys.KeyProtocolUpgradeReceipt(2):  r2,
			keys.KeyFrostVaultConfig("btc", 0): string(btcCfgBytes),
		}}
		st, err := readPersistedEVMV4UpgradeStatus(reader, chainID)
		if err != nil || !st.InitApplied || st.ActivateApplied || st.InitHeight != 10 || !bytes.Equal(st.InitGuardianPubkey, v4Guard) {
			t.Fatalf("unexpected v2 status: %+v err=%v", st, err)
		}
	})

	t.Run("v3 activate applied", func(t *testing.T) {
		reader := protocolStartupReader{height: 26, data: map[string]string{
			keys.KeyProtocolVersion():          "3",
			keys.KeyProtocolUpgradeReceipt(2):  r2,
			keys.KeyProtocolUpgradeReceipt(3):  r3,
			keys.KeyFrostVaultConfig("btc", 0): string(btcCfgBytes),
		}}
		st, err := readPersistedEVMV4UpgradeStatus(reader, chainID)
		if err != nil || !st.InitApplied || !st.ActivateApplied || st.ActivateHeight != 20 || st.FinalizedHeight != 26 {
			t.Fatalf("unexpected v3 status: %+v err=%v", st, err)
		}
	})

	t.Run("negative cases fail closed", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			data map[string]string
		}{
			{"v2 missing init receipt", map[string]string{keys.KeyProtocolVersion(): "2"}},
			{"v1 with init receipt", map[string]string{keys.KeyProtocolVersion(): "1", keys.KeyProtocolUpgradeReceipt(2): r2}},
			{"conflicting init receipt", map[string]string{keys.KeyProtocolVersion(): "2", keys.KeyProtocolUpgradeReceipt(2): "version=2;activation_height=99;id=" + protocol.UpgradeEVMV4Init}},
			{"v3 missing activate receipt", map[string]string{keys.KeyProtocolVersion(): "3", keys.KeyProtocolUpgradeReceipt(2): r2}},
			{"activate without init receipt", map[string]string{keys.KeyProtocolVersion(): "3", keys.KeyProtocolUpgradeReceipt(3): r3}},
			{"v2 with activate receipt", map[string]string{keys.KeyProtocolVersion(): "2", keys.KeyProtocolUpgradeReceipt(2): r2, keys.KeyProtocolUpgradeReceipt(3): r3}},
			{"conflicting activate receipt", map[string]string{keys.KeyProtocolVersion(): "3", keys.KeyProtocolUpgradeReceipt(2): r2, keys.KeyProtocolUpgradeReceipt(3): "version=3;activation_height=99;id=" + protocol.UpgradeEVMV4Activate}},
			{"future protocol version", map[string]string{keys.KeyProtocolVersion(): "99"}},
		} {
			if _, err := readPersistedEVMV4UpgradeStatus(protocolStartupReader{height: 30, data: tc.data}, chainID); err == nil {
				t.Fatalf("case %s: accepted invalid persisted status", tc.name)
			}
		}

		                                        
		collidingBTC, _ := proto.Marshal(&pb.FrostVaultConfig{
			Chain: "btc", VaultCount: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340, GuardianPubkey: v4Guard,
		})
		if _, err := readPersistedEVMV4UpgradeStatus(protocolStartupReader{height: 15, data: map[string]string{
			keys.KeyProtocolVersion():          "2",
			keys.KeyProtocolUpgradeReceipt(2):  r2,
			keys.KeyFrostVaultConfig("btc", 0): string(collidingBTC),
		}}, chainID); err == nil {
			t.Fatal("accepted EVM V4 guardian key colliding with BTC guardian key")
		}

		                                                             
		restoreNilInit := protocol.SetEVMV4InitConfigForTest(chainID, nil)
		if _, err := readPersistedEVMV4UpgradeStatus(protocolStartupReader{height: 15, data: map[string]string{
			keys.KeyProtocolVersion():         "2",
			keys.KeyProtocolUpgradeReceipt(2): r2,
		}}, chainID); err == nil {
			t.Fatal("accepted missing EVMV4InitConfig")
		}
		restoreNilInit()

		restoreBadAct := protocol.SetEVMV4ActivateConfigForTest(chainID, &protocol.EVMV4ActivateConfig{
			VaultRefs:          map[string]string{"eth": "0x2222222222222222222222222222222222222222"},
			DepositGraceBlocks: math.MaxUint64,
		})
		if _, err := readPersistedEVMV4UpgradeStatus(protocolStartupReader{height: 30, data: map[string]string{
			keys.KeyProtocolVersion():         "3",
			keys.KeyProtocolUpgradeReceipt(2): r2,
			keys.KeyProtocolUpgradeReceipt(3): r3,
		}}, chainID); err == nil {
			t.Fatal("accepted overflowing EVM V4 cutoff height")
		}
		restoreBadAct()
	})
}

func TestFrostVaultConfigMatchesPersistedProtocolMatrix(t *testing.T) {
	v3Guard := testValidBN128Key(17)
	v4Guard := testValidEVMSecpXOnlyKey(307)
	otherV4Guard := testValidEVMSecpXOnlyKey(409)
	v0Ref := "0x1111111111111111111111111111111111111111"
	v1Ref := "0x2222222222222222222222222222222222222222"

	expectedETH := &pb.FrostVaultConfig{
		Chain: "eth", SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
		VaultCount: 1, ThresholdRatio: 0.75, CommitteeSize: 4,
		VaultRefs: []string{v0Ref}, EvmChainId: 1, DepositDexChainId: 51025,
		DepositProtocol: 2, AuthorityProtocol: protocol.AuthorityProtocolV3,
		GuardianPubkey: v3Guard, CommitteeTermBlocks: protocol.VaultCommitteeTermBlocks,
	}
	makeDualInit := func() *pb.FrostVaultConfig {
		cfg := proto.Clone(expectedETH).(*pb.FrostVaultConfig)
		cfg.VaultCount = 2
		cfg.VaultRefs = []string{v0Ref, ""}
		cfg.VaultSpecs = []*pb.FrostVaultSpec{
			{
				VaultId: 0, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
				AuthorityProtocol: protocol.AuthorityProtocolV3, GuardianPubkey: v3Guard,
				VaultRef: v0Ref, DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN,
			},
			{
				VaultId: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
				AuthorityProtocol: protocol.AuthorityProtocolV4, GuardianPubkey: v4Guard,
				VaultRef: "", DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED,
			},
		}
		return cfg
	}
	makeDualActive := func(policy pb.VaultDepositPolicy, cutoff, sweep uint64) *pb.FrostVaultConfig {
		cfg := makeDualInit()
		cfg.VaultRefs[1] = v1Ref
		cfg.VaultSpecs[0].DepositPolicy = policy
		cfg.VaultSpecs[0].DepositCutoffHeight = cutoff
		cfg.VaultSpecs[0].SweepActivateHeight = sweep
		cfg.VaultSpecs[1].VaultRef = v1Ref
		cfg.VaultSpecs[1].DepositPolicy = pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN
		return cfg
	}

	initStatus := evmV4UpgradeStatus{StateVersion: 2, InitApplied: true, InitHeight: 10, InitGuardianPubkey: v4Guard}
	actStatus := evmV4UpgradeStatus{
		StateVersion: 3, InitApplied: true, InitHeight: 10, InitGuardianPubkey: v4Guard,
		ActivateApplied: true, ActivateHeight: 20,
		ActivateCfg: protocol.EVMV4ActivateConfig{
			VaultRefs:                map[string]string{"eth": v1Ref},
			DepositGraceBlocks:       5,               
			SweepActivateDelayBlocks: 3,              
		},
	}

	                                                   
	if res := frostVaultConfigMatchesPersistedProtocol(makeDualInit(), expectedETH, "eth", false, evmV4UpgradeStatus{StateVersion: 1}); res.Matched {
		t.Fatal("accepted dual-vault config before EVM V4 init")
	}
	if res := frostVaultConfigMatchesPersistedProtocol(expectedETH, expectedETH, "eth", false, evmV4UpgradeStatus{StateVersion: 1}); !res.Matched || res.V4Activated {
		t.Fatalf("rejected unmodified pre-upgrade config: %+v", res)
	}

	                                                                                                      
	if res := frostVaultConfigMatchesPersistedProtocol(makeDualInit(), expectedETH, "eth", false, initStatus); !res.Matched || res.V4Activated {
		t.Fatalf("rejected valid Init dual-vault config: %+v", res)
	}
	if res := frostVaultConfigMatchesPersistedProtocol(expectedETH, expectedETH, "eth", false, initStatus); res.Matched {
		t.Fatal("accepted fallback to single-vault after Init applied")
	}
	if res := frostVaultConfigMatchesPersistedProtocol(makeDualActive(pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY, 25, 28), expectedETH, "eth", false, initStatus); res.Matched {
		t.Fatal("accepted Activate config before Activate applied")
	}
	for _, mutate := range []struct {
		name string
		fn   func(*pb.FrostVaultConfig)
	}{
		{"top-level EvmChainId", func(c *pb.FrostVaultConfig) { c.EvmChainId = 999 }},
		{"top-level CommitteeSize", func(c *pb.FrostVaultConfig) { c.CommitteeSize = 5 }},
		{"top-level GuardianPubkey", func(c *pb.FrostVaultConfig) { c.GuardianPubkey = testValidBN128Key(99) }},
		{"spec1 GuardianPubkey", func(c *pb.FrostVaultConfig) { c.VaultSpecs[1].GuardianPubkey = otherV4Guard }},
		{"spec0 VaultRef", func(c *pb.FrostVaultConfig) { c.VaultSpecs[0].VaultRef = v1Ref }},
		{"spec1 DepositPolicy", func(c *pb.FrostVaultConfig) { c.VaultSpecs[1].DepositPolicy = pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN }},
		{"VaultRefs[1] non-empty", func(c *pb.FrostVaultConfig) { c.VaultRefs[1] = v1Ref }},
	} {
		cfg := makeDualInit()
		mutate.fn(cfg)
		if res := frostVaultConfigMatchesPersistedProtocol(cfg, expectedETH, "eth", false, initStatus); res.Matched {
			t.Fatalf("init phase accepted mutated field %s", mutate.name)
		}
	}

	                                                                                                               
	if res := frostVaultConfigMatchesPersistedProtocol(makeDualInit(), expectedETH, "eth", false, actStatus); !res.Matched || res.V4Activated || res.V4DepositClosed {
		t.Fatalf("fail-closed skipped chain in Init phase rejected or marked activated: %+v", res)
	}
	graceStatus := actStatus
	graceStatus.HasFinalizedHeight, graceStatus.FinalizedHeight = true, 25                     
	if res := frostVaultConfigMatchesPersistedProtocol(makeDualActive(pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY, 25, 28), expectedETH, "eth", false, graceStatus); !res.Matched || !res.V4Activated || res.V4DepositClosed || res.SweepActivateHeight != 28 {
		t.Fatalf("grace-period Activate config mismatch: %+v", res)
	}
	if res := frostVaultConfigMatchesPersistedProtocol(makeDualActive(pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED, 25, 28), expectedETH, "eth", false, graceStatus); res.Matched {
		t.Fatal("accepted premature CLOSED policy while finalizedHeight <= expectedCutoff")
	}

	closedStatus := actStatus
	closedStatus.HasFinalizedHeight, closedStatus.FinalizedHeight = true, 26                    
	if res := frostVaultConfigMatchesPersistedProtocol(makeDualActive(pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED, 25, 28), expectedETH, "eth", false, closedStatus); !res.Matched || !res.V4Activated || !res.V4DepositClosed || res.SweepActivateHeight != 28 {
		t.Fatalf("closed-deposit Activate config mismatch: %+v", res)
	}
	if res := frostVaultConfigMatchesPersistedProtocol(makeDualActive(pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY, 25, 28), expectedETH, "eth", false, closedStatus); res.Matched {
		t.Fatal("accepted stale GRACE_ONLY policy while finalizedHeight > expectedCutoff")
	}
	for _, mutate := range []struct {
		name string
		fn   func(*pb.FrostVaultConfig)
	}{
		{"wrong cutoff", func(c *pb.FrostVaultConfig) { c.VaultSpecs[0].DepositCutoffHeight = 24 }},
		{"wrong sweep", func(c *pb.FrostVaultConfig) { c.VaultSpecs[0].SweepActivateHeight = 27 }},
		{"wrong v4 ref", func(c *pb.FrostVaultConfig) {
			other := "0x3333333333333333333333333333333333333333"
			c.VaultRefs[1], c.VaultSpecs[1].VaultRef = other, other
		}},
		{"v4 ref collides with v0", func(c *pb.FrostVaultConfig) { c.VaultRefs[1], c.VaultSpecs[1].VaultRef = v0Ref, v0Ref }},
		{"spec1 closed", func(c *pb.FrostVaultConfig) { c.VaultSpecs[1].DepositPolicy = pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED }},
		{"spec0 open", func(c *pb.FrostVaultConfig) { c.VaultSpecs[0].DepositPolicy = pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN }},
	} {
		cfg := makeDualActive(pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED, 25, 28)
		mutate.fn(cfg)
		if res := frostVaultConfigMatchesPersistedProtocol(cfg, expectedETH, "eth", false, closedStatus); res.Matched {
			t.Fatalf("activate phase accepted mutated field %s", mutate.name)
		}
	}

	                                                                                                            
	expectedBTC := &pb.FrostVaultConfig{Chain: "btc", VaultCount: 1, BtcNetwork: "mainnet", BtcFeeSatsPerVbyte: protocol.BTCFeeSatsPerVByteV2}
	legacyBTC := &pb.FrostVaultConfig{Chain: "btc", VaultCount: 1, BtcNetwork: "mainnet"}
	if res := frostVaultConfigMatchesPersistedProtocol(legacyBTC, expectedBTC, "btc", true, closedStatus); !res.Matched || res.V4Activated {
		t.Fatalf("BTC legacy fee compatibility broken under V4 status: %+v", res)
	}
	dualBTC := proto.Clone(expectedBTC).(*pb.FrostVaultConfig)
	dualBTC.VaultCount = 2
	if res := frostVaultConfigMatchesPersistedProtocol(dualBTC, expectedBTC, "btc", false, closedStatus); res.Matched {
		t.Fatal("BTC unexpectedly matched dual-vault config")
	}
}
