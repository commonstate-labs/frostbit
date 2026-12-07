package vm

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"dex/assetid"
	"dex/config"
	"dex/db"
	bridgeasset "dex/frost/asset"
	chainpkg "dex/frost/chain"
	"dex/frost/chain/evm"
	"dex/frost/core/curve"
	frostcore "dex/frost/core/frost"
	"dex/frost/security"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	statedb "dex/stateDB"
	"dex/txverify"
	"dex/utils"

	"github.com/btcsuite/btcd/btcec/v2"
	"google.golang.org/protobuf/proto"
)

func v4TestSecpKey(seed int64) (*big.Int, []byte, []byte) {
	grp := curve.NewSecp256k1Group()
	for s := seed; s < seed+1000; s++ {
		sk := big.NewInt(s)
		pt := grp.ScalarBaseMult(sk)
		comp := grp.SerializePoint(pt)
		px, err := evm.CanonicalEVMSecp256k1PublicKey(comp)
		if err == nil {
			return sk, px, comp
		}
	}
	panic("failed to derive valid EVM V4 secp256k1 key")
}

func v4SignEVM(t *testing.T, priv *big.Int, digest []byte) []byte {
	t.Helper()
	sig, err := frostcore.SignSecp256k1EVM(priv, digest)
	if err != nil {
		t.Fatalf("SignSecp256k1EVM failed: %v", err)
	}
	return sig
}

func v3BN128Pub(secret *big.Int) []byte {
	grp := curve.NewBN256Group()
	pub, err := evm.CanonicalBN128PublicKey(grp.SerializePoint(grp.ScalarBaseMult(secret)))
	if err != nil {
		panic(err)
	}
	return pub
}

func signTxForExecutor(t *testing.T, id *utils.TestIdentity, chainID, nonce uint64, fee string, tx *pb.AnyTx) *pb.AnyTx {
	t.Helper()
	base := tx.GetBase()
	base.ChainId = chainID
	base.FromAddress = id.Address
	base.Nonce = nonce
	base.Fee = fee
	if _, err := txverify.SignWithPrivateKey(tx, id.PrivateKeyHex); err != nil {
		t.Fatalf("sign tx failed: %v", err)
	}
	if err := txverify.Verify(tx, chainID); err != nil {
		t.Fatalf("txverify.Verify failed: %v", err)
	}
	return tx
}

func mustMarshalTestProto(t *testing.T, msg proto.Message) []byte {
	t.Helper()
	raw, err := proto.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal proto: %v", err)
	}
	return raw
}

func readProtoFromManager[T any, PT interface {
	*T
	proto.Message
}](t *testing.T, mgr *db.Manager, key string) PT {
	t.Helper()
	raw, err := mgr.Get(key)
	if err != nil {
		t.Fatalf("db.Get(%s): %v", key, err)
	}
	var out T
	pt := PT(&out)
	if err := proto.Unmarshal(raw, pt); err != nil {
		t.Fatalf("unmarshal %s: %v", key, err)
	}
	return pt
}

func newMgrStateView(mgr *db.Manager) StateView {
	return NewStateViewWithLimitScanOrderedAndBatch(
		mgr.Get, mgr.GetKVs, mgr.Scan,
		mgr.ScanKVWithLimit, mgr.ScanKVWithLimitReverse,
		mgr.ScanKVWithLimitOrdered, mgr.ScanKVWithLimitOrderedAfter,
	)
}

func signDigestWithTestID(t *testing.T, id *utils.TestIdentity, digest []byte) []byte {
	t.Helper()
	km := utils.NewKeyManager()
	if err := km.InitKey(id.PrivateKeyHex); err != nil {
		t.Fatalf("InitKey: %v", err)
	}
	sig, err := km.Sign(digest)
	if err != nil {
		t.Fatalf("km.Sign: %v", err)
	}
	return sig
}

func TestEVMV4MigrationFullLifecycleRealExecutor(t *testing.T) {
	const (
		chainID   uint64 = 59025
		hInit     uint64 = 5
		hActivate uint64 = 20
		graceBlk  uint64 = 3
		sweepDly  uint64 = 2
	)
	v3Contract := "0x1111111111111111111111111111111111111111"
	v4Contract := "0x4444444444444444444444444444444444444444"
	userDest := "0x7777777777777777777777777777777777777777"
	usdtNative := "0x8888888888888888888888888888888888888888"

	ethAsset, err := bridgeasset.Resolve("eth", usdtNative)
	if err != nil {
		t.Fatal(err)
	}

	                                                                                                                                          
	v3OpSecret := accountTestSecret(false)
	v3OpPub := v3BN128Pub(v3OpSecret)
	v3GuardSecret := big.NewInt(17)
	v3GuardPub := v3BN128Pub(v3GuardSecret)

	_, btcGuardPx, _ := v4TestSecpKey(901)
	v4GuardPriv, v4GuardPx, _ := v4TestSecpKey(977)
	if bytes.Equal(btcGuardPx, v4GuardPx) {
		t.Fatal("test guardian keys unexpectedly equal")
	}

	miners := make([]*utils.TestIdentity, 6)
	for i := range miners {
		miners[i] = utils.GenerateTestIdentity(6100 + i)
	}
	user := utils.GenerateTestIdentity(6200)
	nonces := make(map[string]uint64)
	nextNonce := func(id *utils.TestIdentity) uint64 {
		n := nonces[id.Address]
		nonces[id.Address] = n + 1
		return n
	}

	                                                                                                       
	dbCfg := config.DefaultConfig()
	dbCfg.Database.StateDB.ShardHexWidth = 1
	dbCfg.Database.StateDB.CheckpointEvery = 1000000
	mgr, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("evm-v4-e2e", 0), dbCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mgr.Close() })
	mgr.InitWriteQueue(1024, time.Hour)

	registry := NewHandlerRegistry()
	if err := RegisterDefaultHandlers(registry); err != nil {
		t.Fatal(err)
	}
	executor := NewExecutor(mgr, registry, NewSpecExecLRU(32))
	executor.SetNetworkChainID(chainID)
	executor.protocolUpgradeSchedule = []protocol.Upgrade{
		{Version: 2, ActivationHeight: 2, ID: protocol.UpgradeBTCFeeConfigV2},
		{Version: 3, ActivationHeight: 3, ID: protocol.UpgradeBTCIsolationV3},
		{Version: 4, ActivationHeight: hInit, ID: protocol.UpgradeEVMV4Init},
		{Version: 5, ActivationHeight: hActivate, ID: protocol.UpgradeEVMV4Activate},
	}

	                           
	restoreInit := protocol.SetEVMV4InitConfigForTest(chainID, &protocol.EVMV4InitConfig{
		AccountSecp256k1GuardianPubkey: v4GuardPx,
	})
	t.Cleanup(restoreInit)
	restoreAct := protocol.SetEVMV4ActivateConfigForTest(chainID, &protocol.EVMV4ActivateConfig{
		VaultRefs:                map[string]string{"eth": v4Contract},
		DepositGraceBlocks:       graceBlk,
		SweepActivateDelayBlocks: sweepDly,
	})
	t.Cleanup(restoreAct)

	                                                                                                                               
	initialMiners := []string{miners[0].Address, miners[1].Address, miners[2].Address, miners[3].Address}
	stakeRaw := protocol.MinMinerStakeRaw
	fbPerAcc := new(big.Int).SetUint64(10_000_000_000)
	totalFB := new(big.Int)
	var initOps []interface{}
	putOp := func(k string, v []byte) { initOps = append(initOps, &WriteOp{Key: k, Value: v}) }

	for i, m := range miners {
		locked := uint64(0)
		isMiner := i < 4
		if isMiner {
			locked = stakeRaw
		}
		putOp(keys.KeyAccount(m.Address), mustMarshalTestProto(t, &pb.Account{
			Address: m.Address,
			Index:   uint64(i),
			IsMiner: isMiner,
			PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): m.PublicKey,
			}},
		}))
		putOp(keys.KeyBalance(m.Address, assetid.FB), mustMarshalTestProto(t, &pb.TokenBalanceRecord{
			Address: m.Address, Token: assetid.FB,
			Balance: &pb.TokenBalance{Balance: fbPerAcc.String(), MinerLockedBalance: fmt.Sprintf("%d", locked)},
		}))
		totalFB.Add(totalFB, fbPerAcc)
		totalFB.Add(totalFB, new(big.Int).SetUint64(locked))
	}
	                                                                                  
	const initV0Bal = 10001
	putOp(keys.KeyAccount(user.Address), mustMarshalTestProto(t, &pb.Account{
		Address: user.Address,
		PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): user.PublicKey,
		}},
	}))
	putOp(keys.KeyBalance(user.Address, assetid.FB), mustMarshalTestProto(t, &pb.TokenBalanceRecord{
		Address: user.Address, Token: assetid.FB, Balance: &pb.TokenBalance{Balance: fbPerAcc.String()},
	}))
	totalFB.Add(totalFB, fbPerAcc)
	putOp(keys.KeyBalance(user.Address, ethAsset.ID), mustMarshalTestProto(t, &pb.TokenBalanceRecord{
		Address: user.Address, Token: ethAsset.ID, Balance: &pb.TokenBalance{Balance: fmt.Sprintf("%d", initV0Bal)},
	}))
	putOp(keys.KeyToken(assetid.FB), mustMarshalTestProto(t, &pb.Token{
		Address: assetid.FB, TotalSupply: totalFB.String(), Type: pb.TokenType_TOKEN_NATIVE,
	}))
	putOp(keys.KeyToken(ethAsset.ID), mustMarshalTestProto(t, &pb.Token{
		Address: ethAsset.ID, TotalSupply: fmt.Sprintf("%d", initV0Bal),
		Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: "eth", NativeContract: ethAsset.Contract,
	}))
	putOp(keys.KeyNativeTokenIndex("eth", ethAsset.Contract), []byte(ethAsset.ID))

	                                
	putOp(keys.KeyFrostVaultAvailableBalance("eth", ethAsset.ID, 0), []byte(fmt.Sprintf("%d", initV0Bal)))
	putOp(keys.KeyFrostVaultFundsLedger("eth", ethAsset.ID, 0), []byte(fmt.Sprintf("%d", initV0Bal)))
	putOp(keys.KeyRechargeRequest("seed_v3_dep_1"), mustMarshalTestProto(t, &pb.RechargeRequest{
		RequestId: "seed_v3_dep_1", NativeChain: "eth", TokenAddress: ethAsset.ID, VaultId: 0,
		Amount: fmt.Sprintf("%d", initV0Bal), Status: pb.RechargeRequestStatus_RECHARGE_FINALIZED, FinalizeHeight: 1,
	}))
	putOp(keys.KeyFrostFundsLotIndex("eth", ethAsset.ID, 0, 1, 1), []byte("seed_v3_dep_1"))
	putOp(keys.KeyFrostFundsLotHead("eth", ethAsset.ID, 0), []byte("1|1"))

	                               
	btcCfg := testVaultCommitteePolicyConfig("btc", 4)
	btcCfg.SignAlgo = pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340
	btcCfg.BtcNetwork = "mainnet"
	btcCfg.GuardianPubkey = btcGuardPx
	putOp(keys.KeyFrostVaultConfig("btc", 0), mustMarshalTestProto(t, btcCfg))

	ethCfg := testVaultCommitteePolicyConfig("eth", 4)
	ethCfg.SignAlgo = pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128
	ethCfg.AuthorityProtocol = protocol.AuthorityProtocolV3
	ethCfg.DepositProtocol = protocol.DepositProtocolVault
	ethCfg.DepositDexChainId = chainID
	ethCfg.EvmChainId = 1
	ethCfg.GuardianPubkey = v3GuardPub
	ethCfg.VaultRefs = []string{v3Contract}
	ethCfg.DkgCommitWindowBlocks = 2
	ethCfg.DkgSharingWindowBlocks = 2
	ethCfg.DkgDisputeWindowBlocks = 2
	putOp(keys.KeyFrostVaultConfig("eth", 0), mustMarshalTestProto(t, ethCfg))
	putOp(keys.KeyFrostVaultState("eth", 0), mustMarshalTestProto(t, &pb.FrostVaultState{
		Chain: "eth", VaultId: 0, KeyEpoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
		GroupPubkey: v3OpPub, Status: VaultStatusActive, ActiveSinceHeight: 1,
		NextCommitteeReviewHeight: 1 + protocol.VaultCommitteeTermBlocks,
		CommitteeMembers:          initialMiners, CommitteeThreshold: 3,
	}))

	                     
	top := &pb.FrostActiveMiners{
		Height:             1,
		UpdateHeight:       1,
		Indices:            []uint64{0, 1, 2, 3},
		Addresses:          initialMiners,
		PublicKeys:         [][]byte{miners[0].PublicKey, miners[1].PublicKey, miners[2].PublicKey, miners[3].PublicKey},
		MaturedStakes:      []uint64{stakeRaw, stakeRaw, stakeRaw, stakeRaw},
		ActiveSinceHeights: []uint64{1, 1, 1, 1},
		EligibleCount:      4,
	}
	putOp(keys.KeyFrostActiveMiners(), mustMarshalTestProto(t, top))

	if _, err := mgr.SyncStateUpdates(1, initOps); err != nil {
		t.Fatal(err)
	}
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	currentHeight := uint64(1)
	commitOneBlock := func(txs ...*pb.AnyTx) {
		t.Helper()
		currentHeight++
		stateRoot, _ := statedb.ReadFingerprintFromProvider(mgr)
		blk := &pb.Block{
			BlockHash: fmt.Sprintf("blk-%d", currentHeight),
			Header: &pb.BlockHeader{
				Height:        currentHeight,
				PrevBlockHash: fmt.Sprintf("blk-%d", currentHeight-1),
				Miner:         miners[0].Address,
				StateRoot:     stateRoot,
			},
			Body: txs,
		}
		if err := executor.CommitFinalizedBlock(blk); err != nil {
			t.Fatalf("CommitFinalizedBlock(h=%d) failed: %v", currentHeight, err)
		}
	}
	commitBlock := func(targetHeight uint64, txs ...*pb.AnyTx) {
		t.Helper()
		if targetHeight <= currentHeight {
			t.Fatalf("targetHeight %d must exceed currentHeight %d", targetHeight, currentHeight)
		}
		for currentHeight+1 < targetHeight {
			commitOneBlock()
		}
		commitOneBlock(txs...)
	}
	syncDirectSV := func(sv StateView) {
		t.Helper()
		currentHeight++
		diff := sv.Diff()
		ops := make([]interface{}, len(diff))
		for i := range diff {
			ops[i] = &diff[i]
		}
		if _, err := mgr.SyncStateUpdates(currentHeight, ops); err != nil {
			t.Fatalf("SyncStateUpdates(h=%d): %v", currentHeight, err)
		}
	}

	                                                                                       
	t.Run("RejectGuardianKeyReuseWithBTC", func(t *testing.T) {
		badSV := newMgrStateView(mgr)
		restoreBad := protocol.SetEVMV4InitConfigForTest(chainID+1, &protocol.EVMV4InitConfig{
			AccountSecp256k1GuardianPubkey: btcGuardPx,
		})
		defer restoreBad()
		if err := migrateEVMV4Init(badSV, chainID+1, hInit); err == nil {
			t.Fatal("expected migrateEVMV4Init to reject guardian pubkey reused from BTC")
		}
	})

	                                                     
	commitBlock(2)
	cfgPre := readProtoFromManager[pb.FrostVaultConfig](t, mgr, keys.KeyFrostVaultConfig("eth", 0))
	if cfgPre.VaultCount != 1 || len(cfgPre.VaultSpecs) != 0 {
		t.Fatalf("unexpected pre-init config: count=%d specs=%d", cfgPre.VaultCount, len(cfgPre.VaultSpecs))
	}

	                                                                                                                                                         
	commitBlock(hInit)
	cfgAfterInit := readProtoFromManager[pb.FrostVaultConfig](t, mgr, keys.KeyFrostVaultConfig("eth", 0))
	if cfgAfterInit.VaultCount != 2 || len(cfgAfterInit.VaultSpecs) != 2 {
		t.Fatalf("phase1 config mismatch: count=%d specs=%d", cfgAfterInit.VaultCount, len(cfgAfterInit.VaultSpecs))
	}
	if cfgAfterInit.VaultSpecs[0].DepositPolicy != pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN ||
		cfgAfterInit.VaultSpecs[1].DepositPolicy != pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED ||
		cfgAfterInit.VaultSpecs[1].VaultRef != "" ||
		cfgAfterInit.VaultSpecs[1].SignAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM {
		t.Fatalf("phase1 vault specs mismatch: %+v", cfgAfterInit.VaultSpecs)
	}
	v1Init := readProtoFromManager[pb.FrostVaultState](t, mgr, keys.KeyFrostVaultState("eth", 1))
	if v1Init.Status != VaultStatusPending || v1Init.KeyEpoch != 0 || v1Init.SignAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM {
		t.Fatalf("phase1 v1 state mismatch: %+v", v1Init)
	}
	tsInit := readProtoFromManager[pb.VaultTransitionState](t, mgr, keys.KeyFrostVaultTransition("eth", 1, 1))
	if tsInit.DkgSessionId == "" || tsInit.TriggerHeight != hInit+1 {
		t.Fatalf("phase1 transition mismatch: %+v", tsInit)
	}

	                                                                                                      
	secpGrp := curve.NewSecp256k1Group()
	v1DealerSecrets := []*big.Int{big.NewInt(101), big.NewInt(103), big.NewInt(107), big.NewInt(109)}
	v1AggregatePriv := new(big.Int)
	for _, s := range v1DealerSecrets {
		v1AggregatePriv.Add(v1AggregatePriv, s)
	}
	v1AggregatePriv.Mod(v1AggregatePriv, secpGrp.Order())
	expectedV1Pub := secpGrp.SerializePoint(secpGrp.ScalarBaseMult(v1AggregatePriv))
	if _, err := evm.CanonicalEVMSecp256k1PublicKey(expectedV1Pub); err != nil {
		t.Fatalf("invalid test aggregate V4 pubkey: %v", err)
	}

	                                               
	var commitTxs []*pb.AnyTx
	for i := 0; i < 4; i++ {
		c0 := secpGrp.SerializePoint(secpGrp.ScalarBaseMult(v1DealerSecrets[i]))
		c1 := secpGrp.SerializePoint(secpGrp.ScalarBaseMult(big.NewInt(int64(201 + i))))
		c2 := secpGrp.SerializePoint(secpGrp.ScalarBaseMult(big.NewInt(int64(301 + i))))
		tx := &pb.AnyTx{Content: &pb.AnyTx_FrostVaultDkgCommitTx{FrostVaultDkgCommitTx: &pb.FrostVaultDkgCommitTx{
			Base:             &pb.BaseMessage{},
			Chain:            "eth",
			VaultId:          1,
			EpochId:          1,
			SignAlgo:         pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
			CommitmentPoints: [][]byte{c0, c1, c2},
			AI0:              c0,
			SessionId:        tsInit.DkgSessionId,
		}}}
		commitTxs = append(commitTxs, signTxForExecutor(t, miners[i], chainID, nextNonce(miners[i]), "1000", tx))
	}
	commitBlock(tsInit.TriggerHeight, commitTxs...)

	                                                                            
	var shareTxs []*pb.AnyTx
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			if i == j {
				continue
			}
			randSeed := sha256.Sum256([]byte(fmt.Sprintf("share-%d-%d", i, j)))
			cipher, encErr := security.ECIESEncrypt(miners[j].PublicKey, []byte("dkg-share-payload"), randSeed[:])
			if encErr != nil {
				t.Fatalf("ECIESEncrypt: %v", encErr)
			}
			tx := &pb.AnyTx{Content: &pb.AnyTx_FrostVaultDkgShareTx{FrostVaultDkgShareTx: &pb.FrostVaultDkgShareTx{
				Base:       &pb.BaseMessage{},
				Chain:      "eth",
				VaultId:    1,
				EpochId:    1,
				DealerId:   miners[i].Address,
				ReceiverId: miners[j].Address,
				Ciphertext: cipher,
				SessionId:  tsInit.DkgSessionId,
			}}}
			shareTxs = append(shareTxs, signTxForExecutor(t, miners[i], chainID, nextNonce(miners[i]), "1000", tx))
		}
	}
	commitBlock(tsInit.DkgCommitDeadline+1, shareTxs...)

	                                                                                                                     
	valHash := computeDkgValidationMsgHash("eth", 1, 1, pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, expectedV1Pub)
	var valTxs []*pb.AnyTx
	for i := 0; i < 4; i++ {
		sig := signDigestWithTestID(t, miners[i], valHash)
		tx := &pb.AnyTx{Content: &pb.AnyTx_FrostVaultDkgValidationSignedTx{FrostVaultDkgValidationSignedTx: &pb.FrostVaultDkgValidationSignedTx{
			Base:           &pb.BaseMessage{},
			Chain:          "eth",
			VaultId:        1,
			EpochId:        1,
			MsgHash:        valHash,
			NewGroupPubkey: expectedV1Pub,
			Signature:      sig,
			SessionId:      tsInit.DkgSessionId,
		}}}
		valTxs = append(valTxs, signTxForExecutor(t, miners[i], chainID, nextNonce(miners[i]), "1000", tx))
	}
	commitBlock(tsInit.DkgDisputeDeadline+1, valTxs...)

	v1Ready := readProtoFromManager[pb.FrostVaultState](t, mgr, keys.KeyFrostVaultState("eth", 1))
	if v1Ready.Status != VaultStatusKeyReady || v1Ready.KeyEpoch != 1 || !bytes.Equal(v1Ready.GroupPubkey, expectedV1Pub) {
		t.Fatalf("expected v1 KEY_READY after phase1 DKG, got status=%s epoch=%d", v1Ready.Status, v1Ready.KeyEpoch)
	}

	                                                                                                           
	svCheck := newMgrStateView(mgr)
	wHandler := &WitnessRequestTxHandler{}
	reqV1Closed := &pb.AnyTx{Content: &pb.AnyTx_WitnessRequestTx{WitnessRequestTx: &pb.WitnessRequestTx{
		Base:              &pb.BaseMessage{TxId: "req-v1-closed", FromAddress: user.Address, ChainId: chainID, ExecutedHeight: 15},
		NativeChain:       "eth",
		NativeTxHash:      "0x" + strings.Repeat("11", 32),
		NativeContract:    ethAsset.Contract,
		Amount:            "5000",
		ReceiverAddress:   user.Address,
		DepositProtocol:   protocol.DepositProtocolVault,
		VaultId:           1,
		DepositEventIndex: 0,
		RechargeFee:       "1000000",
	}}}
	if _, rcp, err := wHandler.DryRun(reqV1Closed, svCheck); err == nil && rcp.Status == "SUCCEED" {
		t.Fatal("expected deposit to unactivated vault_id=1 to fail")
	}

	                                                                                                                                     
	t.Run("ActivateFailClosedCases", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			mutateSV func(StateView)
			vaultRef string
		}{
			{name: "empty-vault-ref", vaultRef: ""},
			{name: "same-as-v0-ref", vaultRef: v3Contract},
			{name: "not-key-ready", vaultRef: v4Contract, mutateSV: func(sv StateView) {
				v := proto.Clone(v1Ready).(*pb.FrostVaultState)
				v.Status = VaultStatusPending
				sv.Set(keys.KeyFrostVaultState("eth", 1), mustMarshalTestProto(t, v))
			}},
			{name: "pubkey-equals-guardian", vaultRef: v4Contract, mutateSV: func(sv StateView) {
				v := proto.Clone(v1Ready).(*pb.FrostVaultState)
				v.GroupPubkey = append([]byte(nil), v4GuardPx...)
				sv.Set(keys.KeyFrostVaultState("eth", 1), mustMarshalTestProto(t, v))
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				sv := newMgrStateView(mgr)
				if tc.mutateSV != nil {
					tc.mutateSV(sv)
				}
				restore := protocol.SetEVMV4ActivateConfigForTest(chainID+2, &protocol.EVMV4ActivateConfig{
					VaultRefs:                map[string]string{"eth": tc.vaultRef},
					DepositGraceBlocks:       graceBlk,
					SweepActivateDelayBlocks: sweepDly,
				})
				defer restore()
				if err := migrateEVMV4Activate(sv, chainID+2, hActivate); err != nil {
					t.Fatalf("fail-closed should skip chain without halting: %v", err)
				}
				rawV1, _, _ := sv.Get(keys.KeyFrostVaultState("eth", 1))
				var got pb.FrostVaultState
				_ = proto.Unmarshal(rawV1, &got)
				if got.Status == VaultStatusActive {
					t.Fatalf("case %s unexpectedly activated vault_id=1", tc.name)
				}
			})
		}
	})

	                                                      
	commitBlock(hActivate)
	cfgAct := readProtoFromManager[pb.FrostVaultConfig](t, mgr, keys.KeyFrostVaultConfig("eth", 0))
	v1Act := readProtoFromManager[pb.FrostVaultState](t, mgr, keys.KeyFrostVaultState("eth", 1))
	wantCutoff := hActivate + graceBlk
	wantSweepAt := wantCutoff + sweepDly
	if v1Act.Status != VaultStatusActive || v1Act.ActiveSinceHeight != hActivate ||
		v1Act.NextCommitteeReviewHeight != hActivate+protocol.VaultCommitteeTermBlocks {
		t.Fatalf("v1 activation state mismatch: %+v", v1Act)
	}
	if cfgAct.VaultSpecs[1].VaultRef != v4Contract || cfgAct.VaultSpecs[1].DepositPolicy != pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN ||
		cfgAct.VaultSpecs[0].DepositPolicy != pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY ||
		cfgAct.VaultSpecs[0].DepositCutoffHeight != wantCutoff ||
		cfgAct.VaultSpecs[0].SweepActivateHeight != wantSweepAt {
		t.Fatalf("activated specs mismatch: v0=%+v v1=%+v", cfgAct.VaultSpecs[0], cfgAct.VaultSpecs[1])
	}

	                                                                                                                                                                        
	{
		sv := newMgrStateView(mgr)
		v1DepReq := &pb.RechargeRequest{
			RequestId: "dep_v1_50000", NativeChain: "eth", NativeTxHash: "0x" + strings.Repeat("22", 32),
			NativeContract: ethAsset.Contract, TokenAddress: ethAsset.ID, Amount: "50000",
			ReceiverAddress: user.Address, RequesterAddress: user.Address,
			DepositProtocol: protocol.DepositProtocolVault, VaultId: 1, DepositEventIndex: 0,
			EconomicsPolicy: protocol.RechargeEconomicsLegacy,
			Status:          pb.RechargeRequestStatus_RECHARGE_CHALLENGE_PERIOD, CreateHeight: hActivate,
		}
		sv.Set(keys.KeyRechargeRequest(v1DepReq.RequestId), mustMarshalTestProto(t, v1DepReq))
		sv.Set(keys.KeyRechargeEventPending("eth", v1DepReq.NativeTxHash, 0), []byte(v1DepReq.RequestId))
		if err := applyRechargeFinalized(sv, v1DepReq, currentHeight+1, 1); err != nil {
			t.Fatalf("finalize v1 deposit failed: %v", err)
		}
		syncDirectSV(sv)
	}

	                                
	                                                                                                   
	wTxAntiDust := signTxForExecutor(t, user, chainID, nextNonce(user), "1000", &pb.AnyTx{
		Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{
			Base: &pb.BaseMessage{}, Chain: "eth", Asset: ethAsset.ID, To: userDest, Amount: "10000",
		}},
	})
	                                                                              
	wTxPreferV0 := signTxForExecutor(t, user, chainID, nextNonce(user), "1000", &pb.AnyTx{
		Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{
			Base: &pb.BaseMessage{}, Chain: "eth", Asset: ethAsset.ID, To: userDest, Amount: "5000",
		}},
	})
	                                                                                                      
	graceTxHash := "0x" + strings.Repeat("33", 32)
	graceDepositTx := signTxForExecutor(t, user, chainID, nextNonce(user), "1000", &pb.AnyTx{
		Content: &pb.AnyTx_WitnessRequestTx{WitnessRequestTx: &pb.WitnessRequestTx{
			Base: &pb.BaseMessage{}, NativeChain: "eth", NativeTxHash: graceTxHash,
			NativeContract: ethAsset.Contract, Amount: "3000", ReceiverAddress: user.Address,
			DepositProtocol: protocol.DepositProtocolVault, VaultId: 0, DepositEventIndex: 0, RechargeFee: "1000000",
		}},
	})
	commitBlock(currentHeight+1, wTxAntiDust, wTxPreferV0, graceDepositTx)

	widAntiDustRaw, err := mgr.Get(keys.KeyFrostWithdrawTxRef(wTxAntiDust.GetTxId()))
	if err != nil {
		t.Fatalf("anti-dust withdraw ref missing: %v", err)
	}
	wAntiDust := readProtoFromManager[pb.FrostWithdrawState](t, mgr, keys.KeyFrostWithdraw(string(widAntiDustRaw)))
	if wAntiDust.VaultId != 1 {
		t.Fatalf("anti-1wei-dust routing failed: got vault=%d want 1", wAntiDust.VaultId)
	}
	widPreferV0Raw, err := mgr.Get(keys.KeyFrostWithdrawTxRef(wTxPreferV0.GetTxId()))
	if err != nil {
		t.Fatalf("prefer-v0 withdraw ref missing: %v", err)
	}
	wPreferV0 := readProtoFromManager[pb.FrostWithdrawState](t, mgr, keys.KeyFrostWithdraw(string(widPreferV0Raw)))
	if wPreferV0.VaultId != 0 {
		t.Fatalf("prefer-v0 routing failed: got vault=%d want 0", wPreferV0.VaultId)
	}
	graceReq := readProtoFromManager[pb.RechargeRequest](t, mgr, keys.KeyRechargeRequest(graceDepositTx.GetTxId()))
	if graceReq.VaultId != 0 || graceReq.Status != pb.RechargeRequestStatus_RECHARGE_PENDING_SELECTION {
		t.Fatalf("grace deposit not accepted for v0: %+v", graceReq)
	}

	                                                                                                                                                                                                  
	                                                                                                                                                
	commitBlock(wantCutoff + 1)                              
	cfgClosed := readProtoFromManager[pb.FrostVaultConfig](t, mgr, keys.KeyFrostVaultConfig("eth", 0))
	if cfgClosed.VaultSpecs[0].DepositPolicy != pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED {
		t.Fatalf("expected v0 DepositPolicy CLOSED after cutoff, got %v", cfgClosed.VaultSpecs[0].DepositPolicy)
	}
	                                                                
	{
		sv := newMgrStateView(mgr)
		lateReq := &pb.AnyTx{Content: &pb.AnyTx_WitnessRequestTx{WitnessRequestTx: &pb.WitnessRequestTx{
			Base: &pb.BaseMessage{TxId: "late-v0-dep", FromAddress: user.Address, ChainId: chainID, ExecutedHeight: wantCutoff + 2},
			NativeChain: "eth", NativeTxHash: "0x" + strings.Repeat("55", 32), NativeContract: ethAsset.Contract,
			Amount: "3000", ReceiverAddress: user.Address, DepositProtocol: protocol.DepositProtocolVault,
			VaultId: 0, DepositEventIndex: 0, RechargeFee: "1000000",
		}}}
		if _, rcp, err := (&WitnessRequestTxHandler{}).DryRun(lateReq, sv); err == nil && rcp.Status == "SUCCEED" {
			t.Fatal("expected post-cutoff deposit to v0 to be rejected")
		}
	}
	                                                                                                                  
	{
		sv := newMgrStateView(mgr)
		stored := readProtoFromManager[pb.RechargeRequest](t, mgr, keys.KeyRechargeRequest(graceReq.RequestId))
		stored.Status = pb.RechargeRequestStatus_RECHARGE_CHALLENGE_PERIOD
		stored.EconomicsPolicy = protocol.RechargeEconomicsLegacy
		sv.Set(keys.KeyRechargeRequest(stored.RequestId), mustMarshalTestProto(t, stored))
		if err := applyRechargeFinalized(sv, stored, currentHeight+1, 1); err != nil {
			t.Fatalf("in-flight v0 grace deposit must finalize after cutoff: %v", err)
		}
		syncDirectSV(sv)
		                                                                
		avail0, _ := mgr.Get(keys.KeyFrostVaultAvailableBalance("eth", ethAsset.ID, 0))
		if string(avail0) != "8001" {
			t.Fatalf("expected v0 available 8001 after in-flight deposit, got %s", string(avail0))
		}
	}

	                                                                                                                                                    
	signAccountBatch := func(height uint64, vaultID uint32, epoch uint64, wids []string, includesHandover bool, committee []*utils.TestIdentity, opSign func([]byte) []byte, guardSign func([]byte) []byte, badGuardSigLen int) {
		t.Helper()
		sv := newMgrStateView(mgr)
		tpl, firstSeq, err := buildCanonicalAccountTemplate(sv, "eth", "", vaultID, epoch, wids)
		if err != nil {
			t.Fatalf("buildCanonicalAccountTemplate(v=%d): %v", vaultID, err)
		}
		decoded, err := evm.FromJSON(tpl.TemplateData)
		if err != nil {
			t.Fatal(err)
		}
		jobID := chainpkg.ComputeWithdrawJobID("eth", "", vaultID, firstSeq, tpl.TemplateHash, epoch)
		coordAddr, err := chainpkg.WithdrawCoordinator(jobID, epoch, func() []string {
			out := make([]string, len(committee))
			for i, c := range committee {
				out[i] = c.Address
			}
			return out
		}())
		if err != nil {
			t.Fatal(err)
		}
		var coord *utils.TestIdentity
		for _, c := range committee {
			if c.Address == coordAddr {
				coord = c
				break
			}
		}
		claimTx := signTxForExecutor(t, coord, chainID, nextNonce(coord), "1000", &pb.AnyTx{
			Content: &pb.AnyTx_FrostWithdrawClaimTx{FrostWithdrawClaimTx: &pb.FrostWithdrawClaimTx{
				Base: &pb.BaseMessage{}, JobId: jobID, Chain: "eth", Asset: "", VaultId: vaultID, KeyEpoch: epoch,
				WithdrawIds: wids, TemplateHash: tpl.TemplateHash, TemplateData: tpl.TemplateData,
				BatchSeq: decoded.BatchSeq, IncludesHandover: includesHandover,
			}},
		})
		commitBlock(height, claimTx)

		                                                                                                       
		gSig := guardSign(tpl.SigHashes[0])
		if badGuardSigLen > 0 {
			badGTx := &pb.AnyTx{Content: &pb.AnyTx_FrostGuardianSignatureTx{FrostGuardianSignatureTx: &pb.FrostGuardianSignatureTx{
				Base: &pb.BaseMessage{ChainId: chainID, Fee: "0", ExecutedHeight: height + 1},
				Chain: "eth", VaultId: vaultID, KeyEpoch: epoch, JobId: jobID,
				TemplateHash: tpl.TemplateHash, Signatures: [][]byte{bytes.Repeat([]byte{0x11}, badGuardSigLen)},
			}}}
			badGTx.GetBase().TxId = badGTx.GenerateTxID()
			if err := txverify.Verify(badGTx, chainID); err != nil {
				t.Fatalf("txverify should allow both 64 and 96 byte account guardian sigs: %v", err)
			}
			svBad := newMgrStateView(mgr)
			if _, rcp, err := (&FrostGuardianSignatureTxHandler{}).DryRun(badGTx, svBad); err == nil && rcp.Status == "SUCCEED" {
				t.Fatalf("VM should reject %d-byte guardian sig for vault %d", badGuardSigLen, vaultID)
			}
			                                                                                  
			junkGTx := &pb.AnyTx{Content: &pb.AnyTx_FrostGuardianSignatureTx{FrostGuardianSignatureTx: &pb.FrostGuardianSignatureTx{
				Base: &pb.BaseMessage{ChainId: chainID, Fee: "0"}, Chain: "eth", VaultId: vaultID, KeyEpoch: epoch, JobId: jobID,
				TemplateHash: tpl.TemplateHash, Signatures: [][]byte{bytes.Repeat([]byte{0x22}, 65)},
			}}}
			junkGTx.GetBase().TxId = junkGTx.GenerateTxID()
			if err := txverify.Verify(junkGTx, chainID); err == nil {
				t.Fatalf("txverify must reject 65-byte account guardian sig")
			}
			btc96Tx := &pb.AnyTx{Content: &pb.AnyTx_FrostGuardianSignatureTx{FrostGuardianSignatureTx: &pb.FrostGuardianSignatureTx{
				Base: &pb.BaseMessage{ChainId: chainID, Fee: "0"}, Chain: "btc", VaultId: 0, KeyEpoch: 1, JobId: jobID,
				TemplateHash: tpl.TemplateHash, Signatures: [][]byte{bytes.Repeat([]byte{0x33}, 96)},
			}}}
			btc96Tx.GetBase().TxId = btc96Tx.GenerateTxID()
			if err := txverify.Verify(btc96Tx, chainID); err == nil {
				t.Fatalf("txverify must reject 96-byte BTC guardian sig")
			}
		}

		gTx := &pb.AnyTx{Content: &pb.AnyTx_FrostGuardianSignatureTx{FrostGuardianSignatureTx: &pb.FrostGuardianSignatureTx{
			Base: &pb.BaseMessage{ChainId: chainID, Fee: "0"},
			Chain: "eth", VaultId: vaultID, KeyEpoch: epoch, JobId: jobID,
			TemplateHash: tpl.TemplateHash, Signatures: [][]byte{gSig},
		}}}
		gTx.GetBase().TxId = gTx.GenerateTxID()
		if err := txverify.Verify(gTx, chainID); err != nil {
			t.Fatalf("txverify guardian tx(v=%d): %v", vaultID, err)
		}

		opSig := opSign(tpl.SigHashes[0])
		signedTx := signTxForExecutor(t, coord, chainID, nextNonce(coord), "1000", &pb.AnyTx{
			Content: &pb.AnyTx_FrostWithdrawSignedTx{FrostWithdrawSignedTx: &pb.FrostWithdrawSignedTx{
				Base: &pb.BaseMessage{}, JobId: jobID, Chain: "eth", Asset: "", VaultId: vaultID, KeyEpoch: epoch,
				WithdrawIds: wids, TemplateHash: tpl.TemplateHash, TemplateData: tpl.TemplateData,
				SignedPackageBytes: opSig, GuardianSigs: [][]byte{gSig},
				BatchSeq: decoded.BatchSeq, IncludesHandover: includesHandover,
			}},
		})
		commitBlock(height+1, gTx, signedTx)
	}

	                                                                      
	signAccountBatch(130, 1, 1, []string{wAntiDust.WithdrawId}, false, miners[:4],
		func(m []byte) []byte { return v4SignEVM(t, v1AggregatePriv, m) },
		func(m []byte) []byte { return v4SignEVM(t, v4GuardPriv, m) },
		96,
	)
	                                                                                           
	                                                                                                                                                                         
	signAccountBatch(132, 0, 1, []string{wPreferV0.WithdrawId}, false, miners[:4],
		func(m []byte) []byte { return signAccountThresholdTest(t, v3OpSecret, m) },
		func(m []byte) []byte { return signAccountThresholdTest(t, v3GuardSecret, m) },
		64,
	)

	                                                               
	v0Drain := readProtoFromManager[pb.FrostVaultState](t, mgr, keys.KeyFrostVaultState("eth", 0))
	if v0Drain.Status != VaultStatusDrainingOut {
		t.Fatalf("expected v0 DRAINING_OUT after clearing normal withdraws, got %s", v0Drain.Status)
	}
	sweepTailRaw, err := mgr.Get(keys.KeyFrostWithdrawLiveTail("eth", 0))
	if err != nil {
		t.Fatal(err)
	}
	var sweepTail uint64
	_, _ = fmt.Sscanf(string(sweepTailRaw), "%d", &sweepTail)
	sweepIDRaw, err := mgr.Get(keys.KeyFrostWithdrawLiveIndex("eth", 0, sweepTail))
	if err != nil || len(sweepIDRaw) == 0 {
		t.Fatalf("expected generated sweep withdraw in v0 FIFO: err=%v", err)
	}
	sweepW := readProtoFromManager[pb.FrostWithdrawState](t, mgr, keys.KeyFrostWithdraw(string(sweepIDRaw)))
	if !sweepW.IsVaultSweep || sweepW.SweepTargetVaultId != 1 || sweepW.GrossAmount != "8001" || sweepW.To != v4Contract {
		t.Fatalf("unexpected sweep withdraw: %+v", sweepW)
	}

	                                                                                                  
	{
		sv := newMgrStateView(mgr)
		altTop := proto.Clone(top).(*pb.FrostActiveMiners)
		altTop.Addresses = []string{miners[1].Address, miners[2].Address, miners[3].Address, miners[4].Address}
		altTop.Indices = []uint64{1, 2, 3, 4}
		altTop.PublicKeys = [][]byte{miners[1].PublicKey, miners[2].PublicKey, miners[3].PublicKey, miners[4].PublicKey}
		executor.processFrostAutoTransitions(&pb.Block{Header: &pb.BlockHeader{Height: v0Drain.NextCommitteeReviewHeight + 10}}, altTop, sv)
		if _, exists, _ := sv.Get(keys.KeyFrostVaultTransition("eth", 0, 2)); exists {
			t.Fatal("INV-P0-08 violated: created new transition for DRAINING_OUT vault")
		}
	}

	                                              
	{
		sv := newMgrStateView(mgr)
		cancelTx := &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawCancelTx{FrostWithdrawCancelTx: &pb.FrostWithdrawCancelTx{
			Base: &pb.BaseMessage{TxId: "cancel-sweep", FromAddress: miners[0].Address, ChainId: chainID, ExecutedHeight: 134},
			WithdrawId: sweepW.WithdrawId,
		}}}
		if _, rcp, err := (&FrostWithdrawCancelTxHandler{}).DryRun(cancelTx, sv); err == nil && rcp.Status == "SUCCEED" {
			t.Fatal("INV-P0-07 violated: vault sweep withdrawal was cancelled")
		}
	}

	                                                            
	{
		sv := newMgrStateView(mgr)
		fakeSeq := sweepW.LiveSeq + 1
		fakeUserW := &pb.FrostWithdrawState{
			WithdrawId: "fake-user-mix", Seq: fakeSeq, LiveSeq: fakeSeq, Chain: "eth", Asset: ethAsset.ID,
			VaultId: 0, KeyEpoch: 1, To: userDest, Amount: "1000", GrossAmount: "1000", FeeAmount: "1",
			NetAmount: "999", FeeVersion: 1, RequestHeight: 1, Status: "QUEUED", IsVaultSweep: false,
		}
		sv.Set(keys.KeyFrostWithdraw(fakeUserW.WithdrawId), mustMarshalTestProto(t, fakeUserW))
		sv.Set(keys.KeyFrostWithdrawLiveIndex("eth", 0, fakeSeq), []byte(fakeUserW.WithdrawId))
		sv.Set(keys.KeyFrostWithdrawLiveTail("eth", 0), []byte(fmt.Sprintf("%d", fakeSeq)))
		sv.Set(keys.KeyFrostWithdrawLivePending("eth", 0), []byte("2"))
		mixIDs := []string{sweepW.WithdrawId, fakeUserW.WithdrawId}
		tpl, firstSeq, tplErr := buildCanonicalAccountTemplate(sv, "eth", "", 0, 1, mixIDs)
		if tplErr != nil {
			t.Fatalf("build mix template: %v", tplErr)
		}
		dec, _ := evm.FromJSON(tpl.TemplateData)
		jobID := chainpkg.ComputeWithdrawJobID("eth", "", 0, firstSeq, tpl.TemplateHash, 1)
		mixClaim := &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawClaimTx{FrostWithdrawClaimTx: &pb.FrostWithdrawClaimTx{
			Base: &pb.BaseMessage{TxId: "mix-claim", FromAddress: miners[0].Address, ExecutedHeight: 200},
			JobId: jobID, Chain: "eth", VaultId: 0, KeyEpoch: 1, WithdrawIds: mixIDs,
			TemplateHash: tpl.TemplateHash, TemplateData: tpl.TemplateData, BatchSeq: dec.BatchSeq,
		}}}
		if _, rcp, err := (&FrostWithdrawClaimTxHandler{}).DryRun(mixClaim, sv); err == nil && rcp.Status == "SUCCEED" {
			t.Fatal("mixed sweep + user withdrawal batch was unexpectedly accepted")
		}
	}

	                                                                                  
	{
		sv := newMgrStateView(mgr)
		protected, err := minerCustodyProtectedMembers(sv)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := protected[miners[0].Address]; !ok {
			t.Fatal("INV-P0-10 violated: DRAINING_OUT vault member not protected")
		}
	}

	                                                                                                
	                                                                                                                                
	supplyBefore := readProtoFromManager[pb.Token](t, mgr, keys.KeyToken(ethAsset.ID)).TotalSupply
	signAccountBatch(134, 0, 1, []string{sweepW.WithdrawId}, false, miners[:4],
		func(m []byte) []byte { return signAccountThresholdTest(t, v3OpSecret, m) },
		func(m []byte) []byte { return signAccountThresholdTest(t, v3GuardSecret, m) },
		0,
	)
	supplyAfter := readProtoFromManager[pb.Token](t, mgr, keys.KeyToken(ethAsset.ID)).TotalSupply
	if supplyBefore != supplyAfter {
		t.Fatalf("INV-P0-01 violated: sweep altered TotalSupply before=%s after=%s", supplyBefore, supplyAfter)
	}

	                                                                                                                            
	v0Final := readProtoFromManager[pb.FrostVaultState](t, mgr, keys.KeyFrostVaultState("eth", 0))
	if v0Final.Status != VaultStatusRetired {
		t.Fatalf("expected v0 RETIRED after sweep completion, got %s", v0Final.Status)
	}
	v1AvailRaw, _ := mgr.Get(keys.KeyFrostVaultAvailableBalance("eth", ethAsset.ID, 1))
	v1SweepInRaw, _ := mgr.Get(keys.KeyFrostVaultSweepIn("eth", ethAsset.ID, 1))
	                                                           
	if string(v1AvailRaw) != "48001" || string(v1SweepInRaw) != "8001" {
		t.Fatalf("v1 sweep credit mismatch: avail=%s sweep_in=%s", string(v1AvailRaw), string(v1SweepInRaw))
	}

	                                                                                                                                                                 
	wTxDrainAllV1 := signTxForExecutor(t, user, chainID, nextNonce(user), "1000", &pb.AnyTx{
		Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{
			Base: &pb.BaseMessage{}, Chain: "eth", Asset: ethAsset.ID, To: userDest, Amount: "48001",
		}},
	})
	commitBlock(136, wTxDrainAllV1)
	widDrainAllV1Raw, err := mgr.Get(keys.KeyFrostWithdrawTxRef(wTxDrainAllV1.GetTxId()))
	if err != nil {
		t.Fatal(err)
	}
	signAccountBatch(240, 1, 1, []string{string(widDrainAllV1Raw)}, false, miners[:4],
		func(m []byte) []byte { return v4SignEVM(t, v1AggregatePriv, m) },
		func(m []byte) []byte { return v4SignEVM(t, v4GuardPriv, m) },
		0,
	)
	v1AvailEmpty, _ := mgr.Get(keys.KeyFrostVaultAvailableBalance("eth", ethAsset.ID, 1))
	if string(v1AvailEmpty) != "0" {
		t.Fatalf("expected v1 available=0 after consuming sweep lot, got %s", string(v1AvailEmpty))
	}

	                                                                                                                                                               
	                                                                                                                         
	newCommittee := []string{miners[1].Address, miners[2].Address, miners[3].Address, miners[4].Address}
	newCommitteeIDs := []*utils.TestIdentity{miners[1], miners[2], miners[3], miners[4]}
	v1Epoch2Secrets := []*big.Int{big.NewInt(211), big.NewInt(223), big.NewInt(227), big.NewInt(229)}
	v1Epoch2Priv := new(big.Int)
	for _, s := range v1Epoch2Secrets {
		v1Epoch2Priv.Add(v1Epoch2Priv, s)
	}
	v1Epoch2Priv.Mod(v1Epoch2Priv, secpGrp.Order())
	v1Epoch2Pub := secpGrp.SerializePoint(secpGrp.ScalarBaseMult(v1Epoch2Priv))

	                                                                       
	                                                                                                                  
	{
		sv := newMgrStateView(mgr)
		newTop := &pb.FrostActiveMiners{
			Height: currentHeight, UpdateHeight: currentHeight,
			Indices:            []uint64{1, 2, 3, 4},
			Addresses:          newCommittee,
			PublicKeys:         [][]byte{miners[1].PublicKey, miners[2].PublicKey, miners[3].PublicKey, miners[4].PublicKey},
			MaturedStakes:      []uint64{stakeRaw, stakeRaw, stakeRaw, stakeRaw},
			ActiveSinceHeights: []uint64{1, 1, 1, 1},
			EligibleCount:      4,
		}
		executor.processFrostAutoTransitions(&pb.Block{Header: &pb.BlockHeader{Height: v1Act.NextCommitteeReviewHeight}}, newTop, sv)
		if _, exists, _ := sv.Get(keys.KeyFrostVaultTransition("eth", 0, 2)); exists {
			t.Fatal("RETIRED vault_id=0 must never create new transitions")
		}
		rawAutoE2, exists, _ := sv.Get(keys.KeyFrostVaultTransition("eth", 1, 2))
		if !exists {
			t.Fatal("expected processFrostAutoTransitions to open V4 epoch=2 transition for v1")
		}
		var autoTS pb.VaultTransitionState
		if err := proto.Unmarshal(rawAutoE2, &autoTS); err != nil || autoTS.SignAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM || autoTS.Lifecycle != VaultLifecycleDraining {
			t.Fatalf("unexpected auto V4 epoch2 transition: %+v", &autoTS)
		}
	}

	                                                                                                                                                                
	{
		sv := newMgrStateView(mgr)
		cfgNow := readProtoFromManager[pb.FrostVaultConfig](t, mgr, keys.KeyFrostVaultConfig("eth", 0))
		v1Now := readProtoFromManager[pb.FrostVaultState](t, mgr, keys.KeyFrostVaultState("eth", 1))
		ts, buildErr := buildAutoTransitionState(
			"eth", 1, 2, 1,
			pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, currentHeight+2,
			v1Now.CommitteeMembers, newCommittee, v1Now.GroupPubkey, cfgNow,
		)
		if buildErr != nil {
			t.Fatalf("build V4 epoch2 transition: %v", buildErr)
		}
		if err := setTransitionStateWithIndex(sv, keys.KeyFrostVaultTransition("eth", 1, 2), ts); err != nil {
			t.Fatal(err)
		}
		syncDirectSV(sv)
	}
	tsE2 := readProtoFromManager[pb.VaultTransitionState](t, mgr, keys.KeyFrostVaultTransition("eth", 1, 2))
	if tsE2.SignAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM || tsE2.Lifecycle != VaultLifecycleDraining {
		t.Fatalf("unexpected v1 epoch2 transition: %+v", tsE2)
	}

	                                                                       
	var e2Commits []*pb.AnyTx
	for i := 0; i < 4; i++ {
		c0 := secpGrp.SerializePoint(secpGrp.ScalarBaseMult(v1Epoch2Secrets[i]))
		c1 := secpGrp.SerializePoint(secpGrp.ScalarBaseMult(big.NewInt(int64(401 + i))))
		c2 := secpGrp.SerializePoint(secpGrp.ScalarBaseMult(big.NewInt(int64(501 + i))))
		tx := &pb.AnyTx{Content: &pb.AnyTx_FrostVaultDkgCommitTx{FrostVaultDkgCommitTx: &pb.FrostVaultDkgCommitTx{
			Base: &pb.BaseMessage{}, Chain: "eth", VaultId: 1, EpochId: 2,
			SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
			CommitmentPoints: [][]byte{c0, c1, c2}, AI0: c0, SessionId: tsE2.DkgSessionId,
		}}}
		e2Commits = append(e2Commits, signTxForExecutor(t, newCommitteeIDs[i], chainID, nextNonce(newCommitteeIDs[i]), "1000", tx))
	}
	commitBlock(tsE2.TriggerHeight, e2Commits...)

	var e2Shares []*pb.AnyTx
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			if i == j {
				continue
			}
			randSeed := sha256.Sum256([]byte(fmt.Sprintf("e2-share-%d-%d", i, j)))
			cipher, _ := security.ECIESEncrypt(newCommitteeIDs[j].PublicKey, []byte("e2-share"), randSeed[:])
			tx := &pb.AnyTx{Content: &pb.AnyTx_FrostVaultDkgShareTx{FrostVaultDkgShareTx: &pb.FrostVaultDkgShareTx{
				Base: &pb.BaseMessage{}, Chain: "eth", VaultId: 1, EpochId: 2,
				DealerId: newCommitteeIDs[i].Address, ReceiverId: newCommitteeIDs[j].Address,
				Ciphertext: cipher, SessionId: tsE2.DkgSessionId,
			}}}
			e2Shares = append(e2Shares, signTxForExecutor(t, newCommitteeIDs[i], chainID, nextNonce(newCommitteeIDs[i]), "1000", tx))
		}
	}
	commitBlock(tsE2.DkgCommitDeadline+1, e2Shares...)

	e2ValHash := computeDkgValidationMsgHash("eth", 1, 2, pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, v1Epoch2Pub)
	var e2Vals []*pb.AnyTx
	for i := 0; i < 4; i++ {
		sig := signDigestWithTestID(t, newCommitteeIDs[i], e2ValHash)
		tx := &pb.AnyTx{Content: &pb.AnyTx_FrostVaultDkgValidationSignedTx{FrostVaultDkgValidationSignedTx: &pb.FrostVaultDkgValidationSignedTx{
			Base: &pb.BaseMessage{}, Chain: "eth", VaultId: 1, EpochId: 2,
			MsgHash: e2ValHash, NewGroupPubkey: v1Epoch2Pub, Signature: sig, SessionId: tsE2.DkgSessionId,
		}}}
		e2Vals = append(e2Vals, signTxForExecutor(t, newCommitteeIDs[i], chainID, nextNonce(newCommitteeIDs[i]), "1000", tx))
	}
	                                                                              
	commitBlock(tsE2.DkgDisputeDeadline+1, e2Vals...)

	migE2 := readProtoFromManager[pb.FrostVaultMigrationState](t, mgr, keys.KeyFrostVaultMigration("eth", 1, 2))
	if migE2.Status != migrationStatusIntentFinalized || migE2.AuthorityProtocol != protocol.AuthorityProtocolV4 {
		t.Fatalf("unexpected V4 migration intent: %+v", migE2)
	}

	                                                                                                            
	migGuardSig := v4SignEVM(t, v4GuardPriv, migE2.IntentHash)
	migGuardTx := &pb.AnyTx{Content: &pb.AnyTx_FrostGuardianSignatureTx{FrostGuardianSignatureTx: &pb.FrostGuardianSignatureTx{
		Base: &pb.BaseMessage{ChainId: chainID, Fee: "0"},
		Chain: "eth", VaultId: 1, KeyEpoch: 1, JobId: migE2.MigrationId,
		TemplateHash: migE2.TemplateHash, Signatures: [][]byte{migGuardSig},
	}}}
	migGuardTx.GetBase().TxId = migGuardTx.GenerateTxID()
	if err := txverify.Verify(migGuardTx, chainID); err != nil {
		t.Fatalf("txverify V4 migration guardian tx: %v", err)
	}

	migOpSig := v4SignEVM(t, v1AggregatePriv, migE2.IntentHash)
	transSignedTx := signTxForExecutor(t, miners[0], chainID, nextNonce(miners[0]), "1000", &pb.AnyTx{
		Content: &pb.AnyTx_FrostVaultTransitionSignedTx{FrostVaultTransitionSignedTx: &pb.FrostVaultTransitionSignedTx{
			Base: &pb.BaseMessage{}, Chain: "eth", OldVaultId: 1, NewVaultId: 1, EpochId: 2,
			MigrationId: migE2.MigrationId, MsgHash: migE2.IntentHash,
			TemplateHash: migE2.TemplateHash, TemplateData: migE2.TemplateData,
			Signature: migOpSig, GuardianSigs: [][]byte{migGuardSig},
		}},
	})
	commitBlock(tsE2.DkgDisputeDeadline+2, migGuardTx, transSignedTx)

	                                                                                                                                   
	v1E2 := readProtoFromManager[pb.FrostVaultState](t, mgr, keys.KeyFrostVaultState("eth", 1))
	if v1E2.KeyEpoch != 2 || !bytes.Equal(v1E2.GroupPubkey, v1Epoch2Pub) || v1E2.Status != VaultStatusActive {
		t.Fatalf("v1 epoch2 state mismatch: %+v", v1E2)
	}
	proof128, err := mgr.Get(keys.KeyFrostVaultHandoverProof("eth", 1, 2))
	if err != nil || len(proof128) != 128 {
		t.Fatalf("expected 128B V4 handover proof, got len=%d err=%v", len(proof128), err)
	}
	{
		sv := newMgrStateView(mgr)
		protected, err := minerCustodyProtectedMembers(sv)
		if err != nil {
			t.Fatal(err)
		}
		if _, stillLocked := protected[miners[0].Address]; stillLocked {
			t.Fatalf("INV-P0-10 violated: retired v0 + handed-over v1 member %s is still locked", miners[0].Address)
		}
		if _, ok := protected[miners[4].Address]; !ok {
			t.Fatalf("active v1 epoch2 member %s must be protected", miners[4].Address)
		}
	}

	                                                                                                                                  
	{
		sv := newMgrStateView(mgr)
		depE2 := &pb.RechargeRequest{
			RequestId: "dep_v1_e2", NativeChain: "eth", NativeTxHash: "0x" + strings.Repeat("66", 32),
			NativeContract: ethAsset.Contract, TokenAddress: ethAsset.ID, Amount: "20000",
			ReceiverAddress: user.Address, RequesterAddress: user.Address,
			DepositProtocol: protocol.DepositProtocolVault, VaultId: 1, DepositEventIndex: 0,
			EconomicsPolicy: protocol.RechargeEconomicsLegacy,
			Status:          pb.RechargeRequestStatus_RECHARGE_CHALLENGE_PERIOD, CreateHeight: tsE2.DkgDisputeDeadline + 3,
		}
		sv.Set(keys.KeyRechargeRequest(depE2.RequestId), mustMarshalTestProto(t, depE2))
		sv.Set(keys.KeyRechargeEventPending("eth", depE2.NativeTxHash, 0), []byte(depE2.RequestId))
		if err := applyRechargeFinalized(sv, depE2, currentHeight+1, 1); err != nil {
			t.Fatalf("finalize v1 e2 deposit: %v", err)
		}
		syncDirectSV(sv)
	}
	wTxE2 := signTxForExecutor(t, user, chainID, nextNonce(user), "1000", &pb.AnyTx{
		Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{
			Base: &pb.BaseMessage{}, Chain: "eth", Asset: ethAsset.ID, To: userDest, Amount: "20000",
		}},
	})
	commitBlock(currentHeight+1, wTxE2)
	widE2Raw, err := mgr.Get(keys.KeyFrostWithdrawTxRef(wTxE2.GetTxId()))
	if err != nil {
		t.Fatal(err)
	}
	signAccountBatch(currentHeight+105, 1, 2, []string{string(widE2Raw)}, true, newCommitteeIDs,
		func(m []byte) []byte { return v4SignEVM(t, v1Epoch2Priv, m) },
		func(m []byte) []byte { return v4SignEVM(t, v4GuardPriv, m) },
		0,
	)
	                                                                               
	svFinal := newMgrStateView(mgr)
	done, err := accountEpochHandoverCompleted(svFinal, "eth", 1, 2)
	if err != nil || !done {
		t.Fatalf("expected V4 epoch 2 handover completed, done=%v err=%v", done, err)
	}
}

func TestEVMV4Migration1WeiDustBlocksRetirement(t *testing.T) {
	sv := NewMockStateView()
	_, v4GuardPx, _ := v4TestSecpKey(313)
	v3GuardPub := v3BN128Pub(big.NewInt(19))
	v3OpPub := v3BN128Pub(big.NewInt(23))
	_, _, v4OpComp := v4TestSecpKey(317)
	v3Ref := "0x1111111111111111111111111111111111111111"
	v4Ref := "0x4444444444444444444444444444444444444444"

	cfg := testVaultCommitteePolicyConfig("eth", 4)
	cfg.SignAlgo = pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128
	cfg.AuthorityProtocol = protocol.AuthorityProtocolV3
	cfg.VaultCount = 2
	cfg.VaultRefs = []string{v3Ref, v4Ref}
	cfg.VaultSpecs = []*pb.FrostVaultSpec{
		{
			VaultId: 0, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, AuthorityProtocol: protocol.AuthorityProtocolV3,
			GuardianPubkey: v3GuardPub, VaultRef: v3Ref,
			DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED, DepositCutoffHeight: 10, SweepActivateHeight: 12,
		},
		{
			VaultId: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, AuthorityProtocol: protocol.AuthorityProtocolV4,
			GuardianPubkey: v4GuardPx, VaultRef: v4Ref, DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN,
		},
	}
	sv.Set(keys.KeyFrostVaultConfig("eth", 0), mustMarshalTestProto(t, cfg))
	sv.Set(keys.KeyFrostVaultState("eth", 0), mustMarshalTestProto(t, &pb.FrostVaultState{
		Chain: "eth", VaultId: 0, KeyEpoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
		GroupPubkey: v3OpPub, Status: VaultStatusDrainingOut, CommitteeMembers: []string{"m1", "m2", "m3", "m4"}, CommitteeThreshold: 3,
	}))
	sv.Set(keys.KeyFrostVaultState("eth", 1), mustMarshalTestProto(t, &pb.FrostVaultState{
		Chain: "eth", VaultId: 1, KeyEpoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
		GroupPubkey: v4OpComp, Status: VaultStatusActive, CommitteeMembers: []string{"m5", "m6", "m7", "m8"}, CommitteeThreshold: 3,
	}))
	                                                                
	sv.Set(keys.KeyFrostVaultAvailableBalance("eth", "asset_dust", 0), []byte("1"))

	if err := processLegacyV3VaultDrainAndRetire(sv, 20); err != nil {
		t.Fatalf("processLegacyV3VaultDrainAndRetire: %v", err)
	}
	raw, _, _ := sv.Get(keys.KeyFrostVaultState("eth", 0))
	var got pb.FrostVaultState
	_ = proto.Unmarshal(raw, &got)
	if got.Status != VaultStatusDrainingOut {
		t.Fatalf("INV-P0-12 violated: 1 wei dust allowed transition to %s", got.Status)
	}
	if pendingRaw, exists, _ := sv.Get(keys.KeyFrostWithdrawLivePending("eth", 0)); exists && string(pendingRaw) != "0" {
		t.Fatalf("1 wei dust should not generate illegal zero-net sweep withdraw: pending=%s", string(pendingRaw))
	}
	protected, err := minerCustodyProtectedMembers(sv)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := protected["m1"]; !ok {
		t.Fatal("1 wei dust blocked retirement must keep v0 committee custody lock")
	}

	                                                                                  
	sv.Set(keys.KeyFrostVaultAvailableBalance("eth", "asset_dust", 0), []byte("0"))
	if err := processLegacyV3VaultDrainAndRetire(sv, 21); err != nil {
		t.Fatalf("processLegacyV3VaultDrainAndRetire(clear): %v", err)
	}
	raw, _, _ = sv.Get(keys.KeyFrostVaultState("eth", 0))
	_ = proto.Unmarshal(raw, &got)
	if got.Status != VaultStatusRetired {
		t.Fatalf("expected RETIRED after dust cleared, got %s", got.Status)
	}
	protected, err = minerCustodyProtectedMembers(sv)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := protected["m1"]; ok {
		t.Fatal("expected m1 released once v0 is RETIRED")
	}
}

func TestEVMV4DKGInvalidGroupPubkeyTriggersAttemptRetry(t *testing.T) {
	sv := NewMockStateView()
	signers := newValidationSigners(t, 4)
	committee := signerAddresses(signers)
	grp := curve.NewSecp256k1Group()
	n := grp.Order()

	                                                                                                            
	                                  
	s1, s2, s3 := big.NewInt(11), big.NewInt(13), big.NewInt(17)
	s4 := new(big.Int).Sub(big.NewInt(1), new(big.Int).Add(new(big.Int).Add(s1, s2), s3))
	s4.Mod(s4, n)
	secrets := []*big.Int{s1, s2, s3, s4}
	sumPt := grp.ScalarBaseMult(big.NewInt(1))
	if sumPt.X.Cmp(btcec.S256().Params().Gx) != 0 {
		t.Fatal("expected generator G")
	}
	badGroupPub := grp.SerializePoint(sumPt)

	sessionID := "eth_1_1_1"
	ts := &pb.VaultTransitionState{
		Chain: "eth", VaultId: 1, EpochId: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
		TriggerHeight: 10, OldCommitteeMembers: committee, NewCommitteeMembers: committee,
		DkgStatus: DKGStatusSharing, DkgSessionId: sessionID, DkgThresholdT: 3, DkgN: 4,
		DkgCommitDeadline: 12, DkgSharingDeadline: 14, DkgDisputeDeadline: 16,
		ValidationStatus: "NOT_STARTED", Lifecycle: VaultLifecycleActive, DkgAttempt: 1,
	}
	transitionKey := keys.KeyFrostVaultTransition("eth", 1, 1)
	if err := setTransitionStateWithIndex(sv, transitionKey, ts); err != nil {
		t.Fatal(err)
	}
	for i, member := range committee {
		ai0 := grp.SerializePoint(grp.ScalarBaseMult(secrets[i]))
		commit := &pb.FrostVaultDkgCommitment{
			Chain: "eth", VaultId: 1, EpochId: 1, MinerAddress: member,
			SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, CommitmentPoints: [][]byte{ai0}, AI0: ai0,
		}
		sv.Set(keys.KeyFrostVaultDkgCommit("eth", 1, 1, sessionID, member), mustMarshalTestProto(t, commit))
	}

	                                                               
	msgHash := computeDkgValidationMsgHash("eth", 1, 1, pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, badGroupPub)
	valTx := buildValidationTx(t, signers[0], "eth", 1, 1, sessionID, 17, badGroupPub, msgHash)
	if _, rcp, err := (&FrostVaultDkgValidationSignedTxHandler{}).DryRun(valTx, sv); err == nil && rcp.Status == "SUCCEED" {
		t.Fatalf("expected invalid V4 group pubkey (Px==Gx) to be rejected, got receipt=%+v", rcp)
	}

	                                                                                                                     
	exec := &Executor{}
	exec.processFrostDkgTimeouts(&pb.Block{Header: &pb.BlockHeader{Height: 16}}, sv)
	updated := mustLoadTransition(t, sv, transitionKey)
	if updated.DkgAttempt != 2 || updated.DkgStatus != DKGStatusNotStarted || len(updated.DkgDisqualifiedMembers) != 0 {
		t.Fatalf("expected clean attempt retry without disqualifying members, got attempt=%d status=%s disq=%v",
			updated.DkgAttempt, updated.DkgStatus, updated.DkgDisqualifiedMembers)
	}
	                                                                     
	_, guardPx, guardComp := v4TestSecpKey(555)
	cfg := testVaultCommitteePolicyConfig("eth", 4)
	cfg.VaultCount = 2
	cfg.VaultRefs = []string{"0x1111111111111111111111111111111111111111", ""}
	cfg.VaultSpecs = []*pb.FrostVaultSpec{
		{VaultId: 0, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, AuthorityProtocol: protocol.AuthorityProtocolV3, GuardianPubkey: v3BN128Pub(big.NewInt(19)), VaultRef: cfg.VaultRefs[0]},
		{VaultId: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, AuthorityProtocol: protocol.AuthorityProtocolV4, GuardianPubkey: guardPx, VaultRef: ""},
	}
	sv2 := NewMockStateView()
	sv2.Set(keys.KeyFrostVaultConfig("eth", 0), mustMarshalTestProto(t, cfg))
	sv2.Set(keys.KeyFrostVaultDkgCommit("eth", 1, 1, "sess_coll", "m1"), mustMarshalTestProto(t, &pb.FrostVaultDkgCommitment{
		Chain: "eth", VaultId: 1, EpochId: 1, MinerAddress: "m1",
		SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, CommitmentPoints: [][]byte{guardComp}, AI0: guardComp,
	}))
	if _, err := deriveDkgGroupPubkeyFromCommitments(sv2, "eth", 1, 1, "sess_coll", []string{"m1"}, pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM); err == nil {
		t.Fatal("expected collision with V4 guardian pubkey to fail")
	}
	_ = hex.EncodeToString(guardPx)
}

                                                                                                                
                                                                                                    
                                                                                                                                               
                                                                                                   
func TestEVMV4Migration51025ScheduleV2V3DoesNotTriggerBTCIsolation(t *testing.T) {
	const (
		chainID   uint64 = 51025
		hInit     uint64 = 5
		hActivate uint64 = 15
		graceBlk  uint64 = 2
		sweepDly  uint64 = 1
	)
	v3Contract := "0x1111111111111111111111111111111111111111"
	v4Contract := "0x4444444444444444444444444444444444444444"
	btcDest := "bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3t4"
	usdtNative := "0x8888888888888888888888888888888888888888"

	ethAsset, err := bridgeasset.Resolve("eth", usdtNative)
	if err != nil {
		t.Fatal(err)
	}
	btcAsset, err := bridgeasset.Resolve("btc", "")
	if err != nil {
		t.Fatal(err)
	}

	v3OpSecret := accountTestSecret(false)
	v3OpPub := v3BN128Pub(v3OpSecret)
	v3GuardSecret := big.NewInt(29)
	v3GuardPub := v3BN128Pub(v3GuardSecret)
	_, btcOpPx, _ := v4TestSecpKey(809)
	_, btcGuardPx, _ := v4TestSecpKey(907)
	_, v4GuardPx, _ := v4TestSecpKey(983)
	if bytes.Equal(btcGuardPx, v4GuardPx) {
		t.Fatal("test guardian keys unexpectedly equal")
	}

	miners := make([]*utils.TestIdentity, 4)
	initialMiners := make([]string, 4)
	for i := range miners {
		miners[i] = utils.GenerateTestIdentity(7100 + i)
		initialMiners[i] = miners[i].Address
	}
	user := utils.GenerateTestIdentity(7200)
	nonces := make(map[string]uint64)
	nextNonce := func(id *utils.TestIdentity) uint64 {
		n := nonces[id.Address]
		nonces[id.Address] = n + 1
		return n
	}

	                                                                               
	t.Cleanup(protocol.SetUpgradeScheduleForTest(chainID, []protocol.Upgrade{
		{Version: 2, ActivationHeight: hInit, ID: protocol.UpgradeEVMV4Init},
		{Version: 3, ActivationHeight: hActivate, ID: protocol.UpgradeEVMV4Activate},
	}))
	t.Cleanup(protocol.SetEVMV4InitConfigForTest(chainID, &protocol.EVMV4InitConfig{
		AccountSecp256k1GuardianPubkey: v4GuardPx,
	}))
	t.Cleanup(protocol.SetEVMV4ActivateConfigForTest(chainID, &protocol.EVMV4ActivateConfig{
		VaultRefs:                map[string]string{"eth": v4Contract},
		DepositGraceBlocks:       graceBlk,
		SweepActivateDelayBlocks: sweepDly,
	}))

	dbCfg := config.DefaultConfig()
	dbCfg.Database.StateDB.ShardHexWidth = 1
	dbCfg.Database.StateDB.CheckpointEvery = 1000000
	mgr, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("evm-v4-51025-e2e", 0), dbCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mgr.Close() })
	mgr.InitWriteQueue(1024, time.Hour)

	registry := NewHandlerRegistry()
	if err := RegisterDefaultHandlers(registry); err != nil {
		t.Fatal(err)
	}
	executor := NewExecutor(mgr, registry, NewSpecExecLRU(32))
	executor.SetNetworkChainID(chainID)

	stakeRaw := protocol.MinMinerStakeRaw
	fbPerAcc := new(big.Int).SetUint64(10_000_000_000)
	totalFB := new(big.Int)
	var initOps []interface{}
	putOp := func(k string, v []byte) { initOps = append(initOps, &WriteOp{Key: k, Value: v}) }

	for i, m := range miners {
		putOp(keys.KeyAccount(m.Address), mustMarshalTestProto(t, &pb.Account{
			Address: m.Address, Index: uint64(i), IsMiner: true,
			PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): m.PublicKey,
			}},
		}))
		putOp(keys.KeyBalance(m.Address, assetid.FB), mustMarshalTestProto(t, &pb.TokenBalanceRecord{
			Address: m.Address, Token: assetid.FB,
			Balance: &pb.TokenBalance{Balance: fbPerAcc.String(), MinerLockedBalance: fmt.Sprintf("%d", stakeRaw)},
		}))
		totalFB.Add(totalFB, fbPerAcc)
		totalFB.Add(totalFB, new(big.Int).SetUint64(stakeRaw))
	}

	const initBTCBal = 500_000
	putOp(keys.KeyAccount(user.Address), mustMarshalTestProto(t, &pb.Account{
		Address: user.Address,
		PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): user.PublicKey,
		}},
	}))
	putOp(keys.KeyBalance(user.Address, assetid.FB), mustMarshalTestProto(t, &pb.TokenBalanceRecord{
		Address: user.Address, Token: assetid.FB, Balance: &pb.TokenBalance{Balance: fbPerAcc.String()},
	}))
	totalFB.Add(totalFB, fbPerAcc)
	putOp(keys.KeyBalance(user.Address, btcAsset.ID), mustMarshalTestProto(t, &pb.TokenBalanceRecord{
		Address: user.Address, Token: btcAsset.ID, Balance: &pb.TokenBalance{Balance: fmt.Sprintf("%d", initBTCBal)},
	}))

	                                                                                                
	seededTokens := map[string]bool{}
	for _, seed := range protocol.Local20TokenMetadataSeeds() {
		supply := "0"
		if seed.Address == assetid.FB {
			supply = totalFB.String()
		} else if seed.Address == btcAsset.ID {
			supply = fmt.Sprintf("%d", initBTCBal)
		}
		seededTokens[seed.Address] = true
		putOp(keys.KeyToken(seed.Address), mustMarshalTestProto(t, &pb.Token{
			Address: seed.Address, Type: pb.TokenType(seed.Type),
			NativeChain: seed.NativeChain, NativeContract: seed.NativeContract, TotalSupply: supply,
		}))
	}
	putOp(keys.KeyNativeTokenIndex(btcAsset.Chain, btcAsset.Contract), []byte(btcAsset.ID))
	if !seededTokens[ethAsset.ID] {
		putOp(keys.KeyToken(ethAsset.ID), mustMarshalTestProto(t, &pb.Token{
			Address: ethAsset.ID, TotalSupply: "0",
			Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: ethAsset.Chain, NativeContract: ethAsset.Contract,
		}))
	}
	putOp(keys.KeyNativeTokenIndex(ethAsset.Chain, ethAsset.Contract), []byte(ethAsset.ID))

	                                 
	btcCfg := testVaultCommitteePolicyConfig("btc", 4)
	btcCfg.SignAlgo = pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340
	btcCfg.BtcNetwork = "mainnet"
	btcCfg.BtcFeeSatsPerVbyte = protocol.BTCFeeSatsPerVByteV2
	btcCfg.GuardianPubkey = btcGuardPx
	putOp(keys.KeyFrostVaultConfig("btc", 0), mustMarshalTestProto(t, btcCfg))
	putOp(keys.KeyFrostVaultState("btc", 0), mustMarshalTestProto(t, &pb.FrostVaultState{
		Chain: "btc", VaultId: 0, KeyEpoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340,
		GroupPubkey: btcOpPx, Status: VaultStatusActive, ActiveSinceHeight: 1,
		NextCommitteeReviewHeight: 1 + protocol.VaultCommitteeTermBlocks,
		CommitteeMembers:          initialMiners, CommitteeThreshold: 3,
	}))

	ethCfg := testVaultCommitteePolicyConfig("eth", 4)
	ethCfg.SignAlgo = pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128
	ethCfg.AuthorityProtocol = protocol.AuthorityProtocolV3
	ethCfg.DepositProtocol = protocol.DepositProtocolVault
	ethCfg.DepositDexChainId = chainID
	ethCfg.EvmChainId = 1
	ethCfg.GuardianPubkey = v3GuardPub
	ethCfg.VaultRefs = []string{v3Contract}
	ethCfg.DkgCommitWindowBlocks = 2
	ethCfg.DkgSharingWindowBlocks = 2
	ethCfg.DkgDisputeWindowBlocks = 2
	putOp(keys.KeyFrostVaultConfig("eth", 0), mustMarshalTestProto(t, ethCfg))
	putOp(keys.KeyFrostVaultState("eth", 0), mustMarshalTestProto(t, &pb.FrostVaultState{
		Chain: "eth", VaultId: 0, KeyEpoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
		GroupPubkey: v3OpPub, Status: VaultStatusActive, ActiveSinceHeight: 1,
		NextCommitteeReviewHeight: 1 + protocol.VaultCommitteeTermBlocks,
		CommitteeMembers:          initialMiners, CommitteeThreshold: 3,
	}))
	putOp(keys.KeyFrostActiveMiners(), mustMarshalTestProto(t, &pb.FrostActiveMiners{
		Height: 1, UpdateHeight: 1, Indices: []uint64{0, 1, 2, 3}, Addresses: initialMiners,
		PublicKeys:         [][]byte{miners[0].PublicKey, miners[1].PublicKey, miners[2].PublicKey, miners[3].PublicKey},
		MaturedStakes:      []uint64{stakeRaw, stakeRaw, stakeRaw, stakeRaw},
		ActiveSinceHeights: []uint64{1, 1, 1, 1}, EligibleCount: 4,
	}))

	if _, err := mgr.SyncStateUpdates(0, initOps); err != nil {
		t.Fatal(err)
	}
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	currentHeight := uint64(0)
	commitOneBlock := func(txs ...*pb.AnyTx) {
		t.Helper()
		currentHeight++
		stateRoot, _ := statedb.ReadFingerprintFromProvider(mgr)
		blk := &pb.Block{
			BlockHash: fmt.Sprintf("blk51025-%d", currentHeight),
			Header: &pb.BlockHeader{
				Height: currentHeight, PrevBlockHash: fmt.Sprintf("blk51025-%d", currentHeight-1),
				Miner: miners[0].Address, StateRoot: stateRoot,
			},
			Body: txs,
		}
		if err := executor.CommitFinalizedBlock(blk); err != nil {
			t.Fatalf("CommitFinalizedBlock(h=%d) failed: %v", currentHeight, err)
		}
	}
	commitBlock := func(targetHeight uint64, txs ...*pb.AnyTx) {
		t.Helper()
		for currentHeight+1 < targetHeight {
			commitOneBlock()
		}
		commitOneBlock(txs...)
	}

	                                                                            
	commitBlock(hInit)
	if ver, err := mgr.Get(keys.KeyProtocolVersion()); err != nil || string(ver) != "2" {
		t.Fatalf("expected protocol version 2 at H_init, got %q err=%v", string(ver), err)
	}
	tsInit := readProtoFromManager[pb.VaultTransitionState](t, mgr, keys.KeyFrostVaultTransition("eth", 1, 1))

	                                                 
	secpGrp := curve.NewSecp256k1Group()
	v1Secrets := []*big.Int{big.NewInt(131), big.NewInt(137), big.NewInt(139), big.NewInt(149)}
	v1Agg := new(big.Int)
	for _, s := range v1Secrets {
		v1Agg.Add(v1Agg, s)
	}
	v1Agg.Mod(v1Agg, secpGrp.Order())
	expectedV1Pub := secpGrp.SerializePoint(secpGrp.ScalarBaseMult(v1Agg))
	if _, err := evm.CanonicalEVMSecp256k1PublicKey(expectedV1Pub); err != nil {
		t.Fatal(err)
	}

	var commitTxs []*pb.AnyTx
	for i := 0; i < 4; i++ {
		c0 := secpGrp.SerializePoint(secpGrp.ScalarBaseMult(v1Secrets[i]))
		c1 := secpGrp.SerializePoint(secpGrp.ScalarBaseMult(big.NewInt(int64(231 + i))))
		c2 := secpGrp.SerializePoint(secpGrp.ScalarBaseMult(big.NewInt(int64(331 + i))))
		commitTxs = append(commitTxs, signTxForExecutor(t, miners[i], chainID, nextNonce(miners[i]), "1000", &pb.AnyTx{
			Content: &pb.AnyTx_FrostVaultDkgCommitTx{FrostVaultDkgCommitTx: &pb.FrostVaultDkgCommitTx{
				Base: &pb.BaseMessage{}, Chain: "eth", VaultId: 1, EpochId: 1,
				SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
				CommitmentPoints: [][]byte{c0, c1, c2}, AI0: c0, SessionId: tsInit.DkgSessionId,
			}},
		}))
	}
	commitBlock(tsInit.TriggerHeight, commitTxs...)

	var shareTxs []*pb.AnyTx
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			if i == j {
				continue
			}
			seed := sha256.Sum256([]byte(fmt.Sprintf("51025-share-%d-%d", i, j)))
			cipher, err := security.ECIESEncrypt(miners[j].PublicKey, []byte("dkg-share"), seed[:])
			if err != nil {
				t.Fatal(err)
			}
			shareTxs = append(shareTxs, signTxForExecutor(t, miners[i], chainID, nextNonce(miners[i]), "1000", &pb.AnyTx{
				Content: &pb.AnyTx_FrostVaultDkgShareTx{FrostVaultDkgShareTx: &pb.FrostVaultDkgShareTx{
					Base: &pb.BaseMessage{}, Chain: "eth", VaultId: 1, EpochId: 1,
					DealerId: miners[i].Address, ReceiverId: miners[j].Address,
					Ciphertext: cipher, SessionId: tsInit.DkgSessionId,
				}},
			}))
		}
	}
	commitBlock(tsInit.DkgCommitDeadline+1, shareTxs...)

	valHash := computeDkgValidationMsgHash("eth", 1, 1, pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, expectedV1Pub)
	var valTxs []*pb.AnyTx
	for i := 0; i < 4; i++ {
		valTxs = append(valTxs, signTxForExecutor(t, miners[i], chainID, nextNonce(miners[i]), "1000", &pb.AnyTx{
			Content: &pb.AnyTx_FrostVaultDkgValidationSignedTx{FrostVaultDkgValidationSignedTx: &pb.FrostVaultDkgValidationSignedTx{
				Base: &pb.BaseMessage{}, Chain: "eth", VaultId: 1, EpochId: 1,
				MsgHash: valHash, NewGroupPubkey: expectedV1Pub,
				Signature: signDigestWithTestID(t, miners[i], valHash), SessionId: tsInit.DkgSessionId,
			}},
		}))
	}
	commitBlock(tsInit.DkgDisputeDeadline+1, valTxs...)

	                                                                                                
	commitBlock(hActivate)
	if ver, err := mgr.Get(keys.KeyProtocolVersion()); err != nil || string(ver) != "3" {
		t.Fatalf("expected protocol version 3 at H_activate, got %q err=%v", string(ver), err)
	}
	wantR3 := protocol.UpgradeReceiptValue(protocol.Upgrade{Version: 3, ActivationHeight: hActivate, ID: protocol.UpgradeEVMV4Activate})
	if r3, err := mgr.Get(keys.KeyProtocolUpgradeReceipt(3)); err != nil || string(r3) != wantR3 {
		t.Fatalf("unexpected v3 receipt: got=%q want=%q err=%v", string(r3), wantR3, err)
	}
	                                                                                                                                      
	if active, err := chainpkg.BTCIsolationActive(newMgrStateView(mgr).Get); err != nil || active {
		t.Fatalf("BUG-4 regression: BTCIsolationActive after 51025 v3 evm-v4-activate = (%v, %v), want (false, nil)", active, err)
	}

	                                                                                                                              
	legacyBTCTx := signTxForExecutor(t, user, chainID, nextNonce(user), "1000", &pb.AnyTx{
		Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{
			Base: &pb.BaseMessage{}, Chain: "btc", Asset: btcAsset.ID, To: btcDest, Amount: "200000",
		}},
	})
	commitBlock(hActivate+1, legacyBTCTx)
	widRaw, err := mgr.Get(keys.KeyFrostWithdrawTxRef(legacyBTCTx.GetTxId()))
	if err != nil || len(widRaw) == 0 {
		t.Fatalf("BUG-4 regression: legacy BTC withdraw failed after 51025 v3 activation: wid=%q err=%v", string(widRaw), err)
	}
	wState := readProtoFromManager[pb.FrostWithdrawState](t, mgr, keys.KeyFrostWithdraw(string(widRaw)))
	if wState.BtcProtocolVersion != 0 || wState.Status != string(WithdrawStatusQueued) {
		t.Fatalf("unexpected BTC withdraw state: proto=%d status=%s", wState.BtcProtocolVersion, wState.Status)
	}
	v3RejectedTx := &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{
		Base: &pb.BaseMessage{TxId: "reject-btcv3-on-51025", FromAddress: user.Address, ExecutedHeight: hActivate + 2},
		Chain: "btc", Asset: btcAsset.ID, To: btcDest, Amount: "200000",
		BtcProtocolVersion: protocol.BTCIsolationVersion, BtcMaxTotalFee: "20000", BtcMaxParts: 2,
	}}}
	if _, rcp, err := (&FrostWithdrawRequestTxHandler{}).DryRun(v3RejectedTx, newMgrStateView(mgr)); err == nil && rcp.Status == "SUCCEED" {
		t.Fatal("BTC v3 request unexpectedly succeeded when v3 receipt is evm-vault-v4-activate")
	}

	                                                                                                                            
	commitBlock(hActivate + graceBlk + sweepDly)
	v0Final := readProtoFromManager[pb.FrostVaultState](t, mgr, keys.KeyFrostVaultState("eth", 0))
	if v0Final.Status != VaultStatusRetired {
		t.Fatalf("expected zero-balance eth/0 to reach RETIRED at sweepActivate height, got %s", v0Final.Status)
	}
}
