package vm

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"dex/assetid"
	"dex/config"
	"dex/db"
	"dex/formal/itftrace"
	bridgeasset "dex/frost/asset"
	chainpkg "dex/frost/chain"
	"dex/frost/chain/evm"
	"dex/frost/core/curve"
	"dex/frost/core/dkg"
	frostcore "dex/frost/core/frost"
	"dex/frost/core/roast"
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

                                                                                       
type evmV4ModelState struct {
	Height              int64
	V0Status            int64
	V1Status            int64
	V0Epoch             int64
	V1Epoch             int64
	V0VaultRef          int64
	V1VaultRef          int64
	UserBal             int64
	TotalSupply         int64
	TotalDeposited      int64
	ExtUserPaid         int64
	V0Avail             int64
	V0ResUser           int64
	V0ResSweep          int64
	V0Lots              int64
	V1Avail             int64
	V1ResUser           int64
	V1Lots              int64
	V1SweepIn           int64
	V0InflightDeposits  int64
	V0InflightAccepted  int64
	V0InflightFinalized int64
	V1InflightDeposits  int64
	V0QueuedUserAmt     int64
	V0SweepQueuedAmt    int64
	V0JobKind           int64
	V0JobAmt            int64
	V0MinerStakeLocked  bool
	V0DustBlocked       bool
	MBTEdge             int64
}

type evmV4ITFTrace struct {
	States []struct {
		S map[string]json.RawMessage `json:"s"`
	} `json:"states"`
}

func loadEVMV4ITFTrace(path string) ([]evmV4ModelState, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw evmV4ITFTrace
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("unmarshal ITF trace: %w", err)
	}
	if len(raw.States) == 0 {
		return nil, fmt.Errorf("ITF trace has no states")
	}
	states := make([]evmV4ModelState, len(raw.States))
	for i, st := range raw.States {
		decoded, err := decodeEVMV4ModelFields(st.S)
		if err != nil {
			return nil, fmt.Errorf("state %d: %w", i, err)
		}
		states[i] = decoded
	}
	return states, nil
}

func decodeEVMV4ModelFields(fields map[string]json.RawMessage) (evmV4ModelState, error) {
	if len(fields) == 0 {
		return evmV4ModelState{}, fmt.Errorf("missing ITF field \"s\"")
	}
	getInt := func(k string) (int64, error) {
		v, ok := fields[k]
		if !ok {
			return 0, fmt.Errorf("missing ITF field s.%s", k)
		}
		return itftrace.DecodeBigInt(v)
	}
	getBool := func(k string) (bool, error) {
		v, ok := fields[k]
		if !ok {
			return false, fmt.Errorf("missing ITF field s.%s", k)
		}
		var b bool
		if err := json.Unmarshal(v, &b); err != nil {
			return false, fmt.Errorf("decode bool s.%s: %w", k, err)
		}
		return b, nil
	}
	var out evmV4ModelState
	pairs := []struct {
		name string
		dst  *int64
	}{
		{"height", &out.Height},
		{"v0Status", &out.V0Status},
		{"v1Status", &out.V1Status},
		{"v0Epoch", &out.V0Epoch},
		{"v1Epoch", &out.V1Epoch},
		{"v0VaultRef", &out.V0VaultRef},
		{"v1VaultRef", &out.V1VaultRef},
		{"userBal", &out.UserBal},
		{"totalSupply", &out.TotalSupply},
		{"totalDeposited", &out.TotalDeposited},
		{"extUserPaid", &out.ExtUserPaid},
		{"v0Avail", &out.V0Avail},
		{"v0ResUser", &out.V0ResUser},
		{"v0ResSweep", &out.V0ResSweep},
		{"v0Lots", &out.V0Lots},
		{"v1Avail", &out.V1Avail},
		{"v1ResUser", &out.V1ResUser},
		{"v1Lots", &out.V1Lots},
		{"v1SweepIn", &out.V1SweepIn},
		{"v0InflightDeposits", &out.V0InflightDeposits},
		{"v0InflightAccepted", &out.V0InflightAccepted},
		{"v0InflightFinalized", &out.V0InflightFinalized},
		{"v1InflightDeposits", &out.V1InflightDeposits},
		{"v0QueuedUserAmt", &out.V0QueuedUserAmt},
		{"v0SweepQueuedAmt", &out.V0SweepQueuedAmt},
		{"v0JobKind", &out.V0JobKind},
		{"v0JobAmt", &out.V0JobAmt},
		{"mbtEdge", &out.MBTEdge},
	}
	for _, p := range pairs {
		v, err := getInt(p.name)
		if err != nil {
			return out, err
		}
		*p.dst = v
	}
	var err error
	if out.V0MinerStakeLocked, err = getBool("v0MinerStakeLocked"); err != nil {
		return out, err
	}
	if out.V0DustBlocked, err = getBool("v0DustBlocked"); err != nil {
		return out, err
	}
	return out, nil
}

                                                                              
                                                                      
type roastV4Keyring struct {
	Threshold   int
	NumSigners  int
	GroupPriv   *big.Int
	GroupPub    curve.Point
	GroupPubPx  []byte
	GroupPub33  []byte
	Shares      map[int]*big.Int
	NegateShare bool
}

func newROAST3of4V4Keyring(t *testing.T, seed int64) *roastV4Keyring {
	t.Helper()
	grp := curve.NewSecp256k1Group()
	const (
		threshold  = 3
		numSigners = 4
	)
	for s := seed; s < seed+500; s++ {
		                                                                                        
		a0 := big.NewInt(s)
		a1 := big.NewInt(s*17 + 31)
		a2 := big.NewInt(s*29 + 53)
		pub := grp.ScalarBaseMult(a0)
		px := make([]byte, 32)
		pub.X.FillBytes(px)
		if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(px); err != nil {
			continue
		}
		poly := dkg.Polynomial{Coefficients: []*big.Int{a0, a1, a2}}
		shares := make(map[int]*big.Int, numSigners)
		for id := 1; id <= numSigners; id++ {
			shares[id] = poly.Evaluate(big.NewInt(int64(id)), grp)
		}
		return &roastV4Keyring{
			Threshold:   threshold,
			NumSigners:  numSigners,
			GroupPriv:   new(big.Int).Set(a0),
			GroupPub:    pub,
			GroupPubPx:  px,
			GroupPub33:  grp.SerializePoint(pub),
			Shares:      shares,
			NegateShare: pub.Y.Bit(0) == 1,
		}
	}
	t.Fatalf("failed to generate valid ROAST 3-of-4 V4 keyring from seed %d", seed)
	return nil
}

                                                                                                       
func (kr *roastV4Keyring) SignEVMV4(t *testing.T, subset []int, digest32 []byte, nonceSeed uint64) []byte {
	t.Helper()
	if len(subset) != kr.Threshold {
		t.Fatalf("subset size=%d want %d", len(subset), kr.Threshold)
	}
	if len(digest32) != 32 {
		t.Fatalf("digest len=%d want 32", len(digest32))
	}
	grp := curve.NewSecp256k1Group()
	n := grp.Order()
	sortedSubset := append([]int(nil), subset...)
	sort.Ints(sortedSubset)

	for attempt := uint64(0); attempt < 32; attempt++ {
		nonces := make([]roast.SignerNonce, 0, len(sortedSubset))
		for _, id := range sortedSubset {
			h1 := sha256.Sum256([]byte(fmt.Sprintf("roast-v4-h-%d-%d-%d-%x", id, nonceSeed, attempt, digest32)))
			h2 := sha256.Sum256([]byte(fmt.Sprintf("roast-v4-b-%d-%d-%d-%x", id, nonceSeed, attempt, digest32)))
			k := new(big.Int).Mod(new(big.Int).SetBytes(h1[:]), n)
			kp := new(big.Int).Mod(new(big.Int).SetBytes(h2[:]), n)
			if k.Sign() == 0 {
				k.SetInt64(1)
			}
			if kp.Sign() == 0 {
				kp.SetInt64(1)
			}
			nonces = append(nonces, roast.SignerNonce{
				SignerID:     id,
				HidingNonce:  k,
				BindingNonce: kp,
				HidingPoint:  grp.ScalarBaseMult(k),
				BindingPoint: grp.ScalarBaseMult(kp),
			})
		}
		R, err := roast.ComputeGroupCommitment(nonces, digest32, grp)
		if err != nil || R.X == nil || R.Y == nil {
			continue
		}
		e := roast.ComputeChallengeEVM(R, kr.GroupPub.X, digest32, grp)
		if e.Sign() <= 0 || e.Cmp(n) >= 0 {
			continue
		}
		lambdas := roast.ComputeLagrangeCoefficientsForSet(sortedSubset, n)
		partialShares := make([]roast.SignerShare, 0, len(sortedSubset))
		for _, sn := range nonces {
			rho := roast.ComputeBindingCoefficient(sn.SignerID, digest32, nonces, grp)
			z := roast.ComputePartialSignatureEVM(
				sn.SignerID, sn.HidingNonce, sn.BindingNonce,
				kr.Shares[sn.SignerID], rho, lambdas[sn.SignerID], e, grp, kr.NegateShare,
			)
			partialShares = append(partialShares, roast.SignerShare{SignerID: sn.SignerID, Share: z})
		}
		sig, err := roast.AggregateSignaturesEVM(e, partialShares, grp)
		if err != nil {
			continue
		}
		ok, err := frostcore.VerifySecp256k1EVM(kr.GroupPubPx, digest32, sig)
		if err != nil || !ok {
			t.Fatalf("ROAST 3-of-4 signature failed VerifySecp256k1EVM: ok=%v err=%v", ok, err)
		}
		return sig
	}
	t.Fatal("failed to produce ROAST 3-of-4 EVM V4 signature")
	return nil
}

                                                                                     
                                                                       
type formalMigrationHarness struct {
	t             *testing.T
	chainID       uint64
	mgr           *db.Manager
	executor      *Executor
	ethAsset      bridgeasset.Identity
	v3Contract    string
	v4Contract    string
	userDest      string
	v3OpSecret    *big.Int
	v3OpPub       []byte
	v3GuardSecret *big.Int
	v3GuardPub    []byte
	btcGuardPx    []byte
	v4GuardPriv   *big.Int
	v4GuardPx     []byte
	miners        []*utils.TestIdentity
	user          *utils.TestIdentity
	nonces        map[string]uint64
	currentHeight uint64
}

func newFormalMigrationHarness(t *testing.T, chainID, hInit, hActivate, graceBlk, sweepDly uint64, initV0Bal int64, distinctV1Miners bool) *formalMigrationHarness {
	t.Helper()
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

	miners := make([]*utils.TestIdentity, 8)
	for i := range miners {
		miners[i] = utils.GenerateTestIdentity(7100 + i)
	}
	user := utils.GenerateTestIdentity(7200)

	dbCfg := config.DefaultConfig()
	dbCfg.Database.StateDB.ShardHexWidth = 1
	dbCfg.Database.StateDB.CheckpointEvery = 1000000
	mgr, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("evm-v4-diff", 0), dbCfg)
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

	stakeRaw := protocol.MinMinerStakeRaw
	fbPerAcc := new(big.Int).SetUint64(10_000_000_000)
	totalFB := new(big.Int)
	var initOps []interface{}
	putOp := func(k string, v []byte) { initOps = append(initOps, &WriteOp{Key: k, Value: v}) }

	v0Members := []string{miners[0].Address, miners[1].Address, miners[2].Address, miners[3].Address}
	activeTopCount := 4
	topStart := 0
	if distinctV1Miners {
		                                                                                
		                                                                                    
		activeTopCount = 4
		topStart = 4
	}
	for i, m := range miners {
		locked := uint64(0)
		isMiner := i < 4 || (distinctV1Miners && i < 8)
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
		Address: user.Address, Token: ethAsset.ID, Balance: &pb.TokenBalance{Balance: strconv.FormatInt(initV0Bal, 10)},
	}))
	putOp(keys.KeyToken(assetid.FB), mustMarshalTestProto(t, &pb.Token{
		Address: assetid.FB, TotalSupply: totalFB.String(), Type: pb.TokenType_TOKEN_NATIVE,
	}))
	putOp(keys.KeyToken(ethAsset.ID), mustMarshalTestProto(t, &pb.Token{
		Address: ethAsset.ID, TotalSupply: strconv.FormatInt(initV0Bal, 10),
		Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: "eth", NativeContract: ethAsset.Contract,
	}))
	putOp(keys.KeyNativeTokenIndex("eth", ethAsset.Contract), []byte(ethAsset.ID))

	putOp(keys.KeyFrostVaultAvailableBalance("eth", ethAsset.ID, 0), []byte(strconv.FormatInt(initV0Bal, 10)))
	putOp(keys.KeyFrostVaultFundsLedger("eth", ethAsset.ID, 0), []byte(strconv.FormatInt(initV0Bal, 10)))
	putOp(keys.KeyRechargeRequest("seed_v3_dep_0"), mustMarshalTestProto(t, &pb.RechargeRequest{
		RequestId: "seed_v3_dep_0", NativeChain: "eth", TokenAddress: ethAsset.ID, VaultId: 0,
		Amount: strconv.FormatInt(initV0Bal, 10), Status: pb.RechargeRequestStatus_RECHARGE_FINALIZED, FinalizeHeight: 1,
	}))
	putOp(keys.KeyFrostFundsLotIndex("eth", ethAsset.ID, 0, 1, 1), []byte("seed_v3_dep_0"))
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
		CommitteeMembers:          v0Members, CommitteeThreshold: 3,
	}))

	topAddrs := make([]string, activeTopCount)
	topIdxs := make([]uint64, activeTopCount)
	topPks := make([][]byte, activeTopCount)
	topStakes := make([]uint64, activeTopCount)
	topHeights := make([]uint64, activeTopCount)
	for i := 0; i < activeTopCount; i++ {
		m := miners[topStart+i]
		topAddrs[i] = m.Address
		topIdxs[i] = uint64(topStart + i)
		topPks[i] = m.PublicKey
		topStakes[i] = stakeRaw
		topHeights[i] = 1
	}
	putOp(keys.KeyFrostActiveMiners(), mustMarshalTestProto(t, &pb.FrostActiveMiners{
		Height: 1, UpdateHeight: 1, Indices: topIdxs, Addresses: topAddrs,
		PublicKeys: topPks, MaturedStakes: topStakes, ActiveSinceHeights: topHeights,
		EligibleCount: uint32(activeTopCount),
	}))

	if _, err := mgr.SyncStateUpdates(1, initOps); err != nil {
		t.Fatal(err)
	}
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	return &formalMigrationHarness{
		t: t, chainID: chainID, mgr: mgr, executor: executor, ethAsset: ethAsset,
		v3Contract: v3Contract, v4Contract: v4Contract, userDest: userDest,
		v3OpSecret: v3OpSecret, v3OpPub: v3OpPub, v3GuardSecret: v3GuardSecret, v3GuardPub: v3GuardPub,
		btcGuardPx: btcGuardPx, v4GuardPriv: v4GuardPriv, v4GuardPx: v4GuardPx,
		miners: miners, user: user, nonces: make(map[string]uint64), currentHeight: 1,
	}
}

func (h *formalMigrationHarness) nextNonce(id *utils.TestIdentity) uint64 {
	n := h.nonces[id.Address]
	h.nonces[id.Address] = n + 1
	return n
}

func (h *formalMigrationHarness) commitOneBlock(txs ...*pb.AnyTx) {
	h.t.Helper()
	h.currentHeight++
	stateRoot, _ := statedb.ReadFingerprintFromProvider(h.mgr)
	blk := &pb.Block{
		BlockHash: fmt.Sprintf("formal-blk-%d", h.currentHeight),
		Header: &pb.BlockHeader{
			Height:        h.currentHeight,
			PrevBlockHash: fmt.Sprintf("formal-blk-%d", h.currentHeight-1),
			Miner:         h.miners[0].Address,
			StateRoot:     stateRoot,
		},
		Body: txs,
	}
	                                                                             
	if err := h.executor.CommitFinalizedBlock(blk); err != nil {
		h.t.Fatalf("CommitFinalizedBlock(h=%d) failed: %v", h.currentHeight, err)
	}
}

func (h *formalMigrationHarness) commitTo(targetHeight uint64, txs ...*pb.AnyTx) {
	h.t.Helper()
	if targetHeight <= h.currentHeight {
		h.t.Fatalf("targetHeight %d <= currentHeight %d", targetHeight, h.currentHeight)
	}
	for h.currentHeight+1 < targetHeight {
		h.commitOneBlock()
	}
	h.commitOneBlock(txs...)
}

func (h *formalMigrationHarness) readInt64Key(k string) int64 {
	h.t.Helper()
	raw, err := h.mgr.Get(k)
	if err != nil || len(raw) == 0 {
		return 0
	}
	v, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil {
		h.t.Fatalf("parse int64 key %s=%q: %v", k, string(raw), err)
	}
	return v
}

func (h *formalMigrationHarness) readUserBal() int64 {
	h.t.Helper()
	rec := readProtoFromManager[pb.TokenBalanceRecord](h.t, h.mgr, keys.KeyBalance(h.user.Address, h.ethAsset.ID))
	v, err := strconv.ParseInt(rec.GetBalance().GetBalance(), 10, 64)
	if err != nil {
		h.t.Fatalf("parse user balance: %v", err)
	}
	return v
}

func (h *formalMigrationHarness) readTotalSupply() int64 {
	h.t.Helper()
	tok := readProtoFromManager[pb.Token](h.t, h.mgr, keys.KeyToken(h.ethAsset.ID))
	v, err := strconv.ParseInt(tok.TotalSupply, 10, 64)
	if err != nil {
		h.t.Fatalf("parse totalSupply: %v", err)
	}
	return v
}

func (h *formalMigrationHarness) completeDKGOnChain(vaultID uint32, epoch uint64, committee []*utils.TestIdentity, kr *roastV4Keyring) {
	h.t.Helper()
	ts := readProtoFromManager[pb.VaultTransitionState](h.t, h.mgr, keys.KeyFrostVaultTransition("eth", vaultID, epoch))
	secpGrp := curve.NewSecp256k1Group()
	n := secpGrp.Order()

	                                                                     
	d0, d1, d2 := big.NewInt(101), big.NewInt(103), big.NewInt(107)
	d3 := new(big.Int).Sub(kr.GroupPriv, new(big.Int).Add(new(big.Int).Add(d0, d1), d2))
	d3.Mod(d3, n)
	dealerSecrets := []*big.Int{d0, d1, d2, d3}

	var commitTxs []*pb.AnyTx
	for i := 0; i < 4; i++ {
		c0 := secpGrp.SerializePoint(secpGrp.ScalarBaseMult(dealerSecrets[i]))
		c1 := secpGrp.SerializePoint(secpGrp.ScalarBaseMult(big.NewInt(int64(201 + i))))
		c2 := secpGrp.SerializePoint(secpGrp.ScalarBaseMult(big.NewInt(int64(301 + i))))
		tx := &pb.AnyTx{Content: &pb.AnyTx_FrostVaultDkgCommitTx{FrostVaultDkgCommitTx: &pb.FrostVaultDkgCommitTx{
			Base: &pb.BaseMessage{}, Chain: "eth", VaultId: vaultID, EpochId: epoch,
			SignAlgo:         pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
			CommitmentPoints: [][]byte{c0, c1, c2}, AI0: c0, SessionId: ts.DkgSessionId,
		}}}
		commitTxs = append(commitTxs, signTxForExecutor(h.t, committee[i], h.chainID, h.nextNonce(committee[i]), "1000", tx))
	}
	h.commitTo(ts.TriggerHeight, commitTxs...)

	var shareTxs []*pb.AnyTx
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			if i == j {
				continue
			}
			randSeed := sha256.Sum256([]byte(fmt.Sprintf("formal-share-%d-%d-%d", epoch, i, j)))
			cipher, err := security.ECIESEncrypt(committee[j].PublicKey, []byte("dkg-share"), randSeed[:])
			if err != nil {
				h.t.Fatal(err)
			}
			tx := &pb.AnyTx{Content: &pb.AnyTx_FrostVaultDkgShareTx{FrostVaultDkgShareTx: &pb.FrostVaultDkgShareTx{
				Base: &pb.BaseMessage{}, Chain: "eth", VaultId: vaultID, EpochId: epoch,
				DealerId: committee[i].Address, ReceiverId: committee[j].Address,
				Ciphertext: cipher, SessionId: ts.DkgSessionId,
			}}}
			shareTxs = append(shareTxs, signTxForExecutor(h.t, committee[i], h.chainID, h.nextNonce(committee[i]), "1000", tx))
		}
	}
	h.commitTo(ts.DkgCommitDeadline+1, shareTxs...)

	valHash := computeDkgValidationMsgHash("eth", vaultID, epoch, pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, kr.GroupPub33)
	var valTxs []*pb.AnyTx
	for i := 0; i < 4; i++ {
		sig := signDigestWithTestID(h.t, committee[i], valHash)
		tx := &pb.AnyTx{Content: &pb.AnyTx_FrostVaultDkgValidationSignedTx{FrostVaultDkgValidationSignedTx: &pb.FrostVaultDkgValidationSignedTx{
			Base: &pb.BaseMessage{}, Chain: "eth", VaultId: vaultID, EpochId: epoch,
			MsgHash: valHash, NewGroupPubkey: kr.GroupPub33, Signature: sig, SessionId: ts.DkgSessionId,
		}}}
		valTxs = append(valTxs, signTxForExecutor(h.t, committee[i], h.chainID, h.nextNonce(committee[i]), "1000", tx))
	}
	h.commitTo(ts.DkgDisputeDeadline+1, valTxs...)
}

func (h *formalMigrationHarness) claimBatch(targetHeight uint64, vaultID uint32, epoch uint64, wids []string, includesHandover bool, committee []*utils.TestIdentity) (jobID string, tpl *chainpkg.TemplateResult, batchSeq string, coord *utils.TestIdentity) {
	h.t.Helper()
	sv := newMgrStateView(h.mgr)
	tpl, firstSeq, err := buildCanonicalAccountTemplate(sv, "eth", "", vaultID, epoch, wids)
	if err != nil {
		h.t.Fatalf("buildCanonicalAccountTemplate(v=%d,e=%d): %v", vaultID, epoch, err)
	}
	decoded, err := evm.FromJSON(tpl.TemplateData)
	if err != nil {
		h.t.Fatal(err)
	}
	jobID = chainpkg.ComputeWithdrawJobID("eth", "", vaultID, firstSeq, tpl.TemplateHash, epoch)
	addrs := make([]string, len(committee))
	for i, c := range committee {
		addrs[i] = c.Address
	}
	coordAddr, err := chainpkg.WithdrawCoordinator(jobID, epoch, addrs)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, c := range committee {
		if c.Address == coordAddr {
			coord = c
			break
		}
	}
	claimTx := signTxForExecutor(h.t, coord, h.chainID, h.nextNonce(coord), "1000", &pb.AnyTx{
		Content: &pb.AnyTx_FrostWithdrawClaimTx{FrostWithdrawClaimTx: &pb.FrostWithdrawClaimTx{
			Base: &pb.BaseMessage{}, JobId: jobID, Chain: "eth", Asset: "", VaultId: vaultID, KeyEpoch: epoch,
			WithdrawIds: wids, TemplateHash: tpl.TemplateHash, TemplateData: tpl.TemplateData,
			BatchSeq: decoded.BatchSeq, IncludesHandover: includesHandover,
		}},
	})
	h.commitTo(targetHeight, claimTx)
	return jobID, tpl, decoded.BatchSeq, coord
}

func (h *formalMigrationHarness) signClaimedBatch(targetHeight uint64, vaultID uint32, epoch uint64, wids []string, includesHandover bool, jobID string, tpl *chainpkg.TemplateResult, batchSeq string, coord *utils.TestIdentity, opSig, guardSig []byte) {
	h.t.Helper()
	gTx := &pb.AnyTx{Content: &pb.AnyTx_FrostGuardianSignatureTx{FrostGuardianSignatureTx: &pb.FrostGuardianSignatureTx{
		Base: &pb.BaseMessage{ChainId: h.chainID, Fee: "0"},
		Chain: "eth", VaultId: vaultID, KeyEpoch: epoch, JobId: jobID,
		TemplateHash: tpl.TemplateHash, Signatures: [][]byte{guardSig},
	}}}
	gTx.GetBase().TxId = gTx.GenerateTxID()
	if err := txverify.Verify(gTx, h.chainID); err != nil {
		h.t.Fatalf("txverify guardian tx(v=%d): %v", vaultID, err)
	}
	signedTx := signTxForExecutor(h.t, coord, h.chainID, h.nextNonce(coord), "1000", &pb.AnyTx{
		Content: &pb.AnyTx_FrostWithdrawSignedTx{FrostWithdrawSignedTx: &pb.FrostWithdrawSignedTx{
			Base: &pb.BaseMessage{}, JobId: jobID, Chain: "eth", Asset: "", VaultId: vaultID, KeyEpoch: epoch,
			WithdrawIds: wids, TemplateHash: tpl.TemplateHash, TemplateData: tpl.TemplateData,
			SignedPackageBytes: opSig, GuardianSigs: [][]byte{guardSig},
			BatchSeq: batchSeq, IncludesHandover: includesHandover,
		}},
	})
	h.commitTo(targetHeight, gTx, signedTx)
}

func (h *formalMigrationHarness) finalizeRechargeDirectly(reqID string, vaultID uint32, amount int64, txHashByte byte, alreadyStored bool) {
	h.t.Helper()
	sv := newMgrStateView(h.mgr)
	var req *pb.RechargeRequest
	if alreadyStored {
		req = readProtoFromManager[pb.RechargeRequest](h.t, h.mgr, keys.KeyRechargeRequest(reqID))
		req.Status = pb.RechargeRequestStatus_RECHARGE_CHALLENGE_PERIOD
		req.EconomicsPolicy = protocol.RechargeEconomicsLegacy
		sv.Set(keys.KeyRechargeRequest(req.RequestId), mustMarshalTestProto(h.t, req))
	} else {
		req = &pb.RechargeRequest{
			RequestId: reqID, NativeChain: "eth", NativeTxHash: "0x" + strings.Repeat(fmt.Sprintf("%02x", txHashByte), 32),
			NativeContract: h.ethAsset.Contract, TokenAddress: h.ethAsset.ID, Amount: strconv.FormatInt(amount, 10),
			ReceiverAddress: h.user.Address, RequesterAddress: h.user.Address,
			DepositProtocol: protocol.DepositProtocolVault, VaultId: vaultID, DepositEventIndex: 0,
			EconomicsPolicy: protocol.RechargeEconomicsLegacy,
			Status:          pb.RechargeRequestStatus_RECHARGE_CHALLENGE_PERIOD, CreateHeight: h.currentHeight,
		}
		sv.Set(keys.KeyRechargeRequest(req.RequestId), mustMarshalTestProto(h.t, req))
		sv.Set(keys.KeyRechargeEventPending("eth", req.NativeTxHash, 0), []byte(req.RequestId))
	}
	if err := applyRechargeFinalized(sv, req, h.currentHeight+1, 1); err != nil {
		h.t.Fatalf("applyRechargeFinalized(%s): %v", reqID, err)
	}
	h.currentHeight++
	diff := sv.Diff()
	ops := make([]interface{}, len(diff))
	for i := range diff {
		ops[i] = &diff[i]
	}
	if _, err := h.mgr.SyncStateUpdates(h.currentHeight, ops); err != nil {
		h.t.Fatalf("SyncStateUpdates: %v", err)
	}
}

func (h *formalMigrationHarness) checkConservationInvariant(stepIdx int) {
	h.t.Helper()
	v0Avail := h.readInt64Key(keys.KeyFrostVaultAvailableBalance("eth", h.ethAsset.ID, 0))
	v0Res := h.readInt64Key(keys.KeyFrostVaultReservedBalance("eth", h.ethAsset.ID, 0))
	v1Avail := h.readInt64Key(keys.KeyFrostVaultAvailableBalance("eth", h.ethAsset.ID, 1))
	v1Res := h.readInt64Key(keys.KeyFrostVaultReservedBalance("eth", h.ethAsset.ID, 1))
	supply := h.readTotalSupply()
	userBal := h.readUserBal()
	if userBal != supply {
		h.t.Fatalf("step %d INV-P0-01 userBal=%d != totalSupply=%d", stepIdx, userBal, supply)
	}
	if v0Avail < 0 || v0Res < 0 || v1Avail < 0 || v1Res < 0 {
		h.t.Fatalf("step %d INV-P0-02 negative vault bucket: v0=(%d,%d) v1=(%d,%d)", stepIdx, v0Avail, v0Res, v1Avail, v1Res)
	}
}

func (h *formalMigrationHarness) mapV0Status() int64 {
	h.t.Helper()
	v0 := readProtoFromManager[pb.FrostVaultState](h.t, h.mgr, keys.KeyFrostVaultState("eth", 0))
	cfg := readProtoFromManager[pb.FrostVaultConfig](h.t, h.mgr, keys.KeyFrostVaultConfig("eth", 0))
	spec0, ok := protocol.ResolveVaultSpec(cfg, 0)
	if !ok {
		h.t.Fatal("missing spec0")
	}
	switch v0.Status {
	case VaultStatusRetired:
		return 4
	case VaultStatusDrainingOut:
		return 3
	case VaultStatusActive:
		switch spec0.DepositPolicy {
		case pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED:
			return 2
		case pb.VaultDepositPolicy_VAULT_DEPOSIT_GRACE_ONLY:
			return 1
		default:
			return 0
		}
	default:
		return -1
	}
}

func (h *formalMigrationHarness) mapV1Status() int64 {
	h.t.Helper()
	raw, err := h.mgr.Get(keys.KeyFrostVaultState("eth", 1))
	if err != nil || len(raw) == 0 {
		return 0
	}
	var v1 pb.FrostVaultState
	if err := proto.Unmarshal(raw, &v1); err != nil {
		h.t.Fatal(err)
	}
	switch v1.Status {
	case VaultStatusPending:
		return 1
	case VaultStatusKeyReady:
		return 2
	case VaultStatusActive:
		return 3
	default:
		return -1
	}
}

func (h *formalMigrationHarness) isLegacyMinerLocked() bool {
	h.t.Helper()
	sv := newMgrStateView(h.mgr)
	protected, err := minerCustodyProtectedMembers(sv)
	if err != nil {
		h.t.Fatal(err)
	}
	_, ok := protected[h.miners[0].Address]
	return ok
}

                                                                             
                                                                                              
func TestFormalEVMV4MigrationITF(t *testing.T) {
	fullPath := os.Getenv("DEX_FORMAL_ITF_EVM_V4_MIGRATION")
	if fullPath == "" {
		fullPath = os.Getenv("DEX_FORMAL_ITF_EVM_V4_MIGRATION_FULL")
	}
	if fullPath == "" {
		t.Skip("DEX_FORMAL_ITF_EVM_V4_MIGRATION is set by formal/formal_evm_v4_migration.ps1")
	}
	dustPath := os.Getenv("DEX_FORMAL_ITF_EVM_V4_MIGRATION_DUST")
	if dustPath == "" {
		t.Fatal("DEX_FORMAL_ITF_EVM_V4_MIGRATION_DUST must be set alongside DEX_FORMAL_ITF_EVM_V4_MIGRATION")
	}

	t.Run("FullLifecycleITF", func(t *testing.T) {
		states, err := loadEVMV4ITFTrace(fullPath)
		if err != nil {
			t.Fatalf("load full ITF trace: %v", err)
		}
		if len(states) < 28 {
			t.Fatalf("expected >= 28 states in full lifecycle ITF, got %d", len(states))
		}

		const (
			chainID   uint64 = 59125
			hInit     uint64 = 10
			hActivate uint64 = 25
			graceBlk  uint64 = 5
			sweepDly  uint64 = 120                                                                  
		)
		                                                                                       
		                                                                                              
		h := newFormalMigrationHarness(t, chainID, hInit, hActivate, graceBlk, sweepDly, 4, true)
		v4Keyring := newROAST3of4V4Keyring(t, 411)

		var (
			histWithdrawID   string
			inflightReqID    string
			normalV0Wid      string
			normalV0JobID    string
			normalV0Tpl      *chainpkg.TemplateResult
			normalV0Seq      string
			normalV0Coord    *utils.TestIdentity
			sweepWid         string
			sweepJobID       string
			sweepTpl         *chainpkg.TemplateResult
			sweepSeq         string
			sweepCoord       *utils.TestIdentity
			sweepClaimed     bool
			sweepFinalized   bool
			wantCutoffHeight = hActivate + graceBlk
			wantSweepHeight  = wantCutoffHeight + sweepDly
		)

		assertExactState := func(stepIdx int, m evmV4ModelState) {
			t.Helper()
			h.checkConservationInvariant(stepIdx)
			if got := h.mapV1Status(); got != m.V1Status {
				t.Fatalf("step %d (edge=%d): v1Status got=%d want=%d", stepIdx, m.MBTEdge, got, m.V1Status)
			}
			                                                                                      
			                                                                                   
			if m.MBTEdge < 19 || m.MBTEdge >= 26 {
				if got := h.mapV0Status(); got != m.V0Status {
					t.Fatalf("step %d (edge=%d): v0Status got=%d want=%d", stepIdx, m.MBTEdge, got, m.V0Status)
				}
				if got := h.readInt64Key(keys.KeyFrostVaultAvailableBalance("eth", h.ethAsset.ID, 0)); got != m.V0Avail {
					t.Fatalf("step %d (edge=%d): v0Avail got=%d want=%d", stepIdx, m.MBTEdge, got, m.V0Avail)
				}
				if got := h.readInt64Key(keys.KeyFrostVaultReservedBalance("eth", h.ethAsset.ID, 0)); got != m.V0ResUser+m.V0ResSweep {
					t.Fatalf("step %d (edge=%d): v0Res got=%d want=%d", stepIdx, m.MBTEdge, got, m.V0ResUser+m.V0ResSweep)
				}
				if got := h.readInt64Key(keys.KeyFrostVaultAvailableBalance("eth", h.ethAsset.ID, 1)); got != m.V1Avail {
					t.Fatalf("step %d (edge=%d): v1Avail got=%d want=%d", stepIdx, m.MBTEdge, got, m.V1Avail)
				}
				if got := h.readInt64Key(keys.KeyFrostVaultSweepIn("eth", h.ethAsset.ID, 1)); got != m.V1SweepIn {
					t.Fatalf("step %d (edge=%d): v1SweepIn got=%d want=%d", stepIdx, m.MBTEdge, got, m.V1SweepIn)
				}
			} else {
				                                                                                                  
				v0A := h.readInt64Key(keys.KeyFrostVaultAvailableBalance("eth", h.ethAsset.ID, 0))
				v0R := h.readInt64Key(keys.KeyFrostVaultReservedBalance("eth", h.ethAsset.ID, 0))
				v1A := h.readInt64Key(keys.KeyFrostVaultAvailableBalance("eth", h.ethAsset.ID, 1))
				if v0A+v0R+v1A != m.TotalSupply {
					t.Fatalf("step %d (edge=%d): sweep refinement conservation broken: %d+%d+%d != %d", stepIdx, m.MBTEdge, v0A, v0R, v1A, m.TotalSupply)
				}
			}
			if got := h.readTotalSupply(); got != m.TotalSupply {
				t.Fatalf("step %d (edge=%d): totalSupply got=%d want=%d", stepIdx, m.MBTEdge, got, m.TotalSupply)
			}
			if got := h.readUserBal(); got != m.UserBal {
				t.Fatalf("step %d (edge=%d): userBal got=%d want=%d", stepIdx, m.MBTEdge, got, m.UserBal)
			}
			if m.MBTEdge < 25 {
				if locked := h.isLegacyMinerLocked(); locked != m.V0MinerStakeLocked {
					t.Fatalf("step %d (edge=%d): minerStakeLocked got=%v want=%v", stepIdx, m.MBTEdge, locked, m.V0MinerStakeLocked)
				}
			} else if m.MBTEdge >= 26 {
				if locked := h.isLegacyMinerLocked(); locked {
					t.Fatalf("step %d (edge=%d): retired legacy miner stake still locked", stepIdx, m.MBTEdge)
				}
			}
		}

		assertExactState(0, states[0])

		for i := 1; i < len(states); i++ {
			before := states[i-1]
			after := states[i]
			if before.MBTEdge == after.MBTEdge {
				               
				assertExactState(i, after)
				continue
			}

			switch before.MBTEdge {
			case 0:                                                           
				wTx := signTxForExecutor(t, h.user, chainID, h.nextNonce(h.user), "1000", &pb.AnyTx{
					Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{
						Base: &pb.BaseMessage{}, Chain: "eth", Asset: h.ethAsset.ID, To: h.userDest, Amount: "2",
					}},
				})
				h.commitOneBlock(wTx)
				raw, err := h.mgr.Get(keys.KeyFrostWithdrawTxRef(wTx.GetTxId()))
				if err != nil || len(raw) == 0 {
					t.Fatalf("edge 0 historical withdraw ref missing: %v", err)
				}
				histWithdrawID = string(raw)

			case 1:                                                                            
				cTx := signTxForExecutor(t, h.user, chainID, h.nextNonce(h.user), "1000", &pb.AnyTx{
					Content: &pb.AnyTx_FrostWithdrawCancelTx{FrostWithdrawCancelTx: &pb.FrostWithdrawCancelTx{
						Base: &pb.BaseMessage{}, WithdrawId: histWithdrawID,
					}},
				})
				h.commitOneBlock(cTx)

			case 2:                                                                        
				h.commitTo(hInit - 1)

			case 3:                                                                      
				h.commitTo(hInit)

			case 4:                                                                                 
				h.completeDKGOnChain(1, 1, h.miners[4:8], v4Keyring)

			case 5:                                                                  
				h.commitTo(hActivate - 1)

			case 6:                                                                          
				h.commitTo(hActivate)

			case 7:                                   
				h.commitOneBlock()

			case 8:                             
				h.finalizeRechargeDirectly("itf_v1_dep_2", 1, 2, 0x21, false)

			case 9:                                                                     
				graceDepTx := signTxForExecutor(t, h.user, chainID, h.nextNonce(h.user), "1000", &pb.AnyTx{
					Content: &pb.AnyTx_WitnessRequestTx{WitnessRequestTx: &pb.WitnessRequestTx{
						Base: &pb.BaseMessage{}, NativeChain: "eth", NativeTxHash: "0x" + strings.Repeat("31", 32),
						NativeContract: h.ethAsset.Contract, Amount: "2", ReceiverAddress: h.user.Address,
						DepositProtocol: protocol.DepositProtocolVault, VaultId: 0, DepositEventIndex: 0, RechargeFee: "1000000",
					}},
				})
				h.commitOneBlock(graceDepTx)
				inflightReqID = graceDepTx.GetTxId()

			case 10:                     
				h.commitTo(wantCutoffHeight)

			case 11:                                                      
				                                                                                      

			case 12:                                                                                            
				h.commitTo(wantCutoffHeight + 1)
				                                                         
				svLate := newMgrStateView(h.mgr)
				lateReq := &pb.AnyTx{Content: &pb.AnyTx_WitnessRequestTx{WitnessRequestTx: &pb.WitnessRequestTx{
					Base: &pb.BaseMessage{TxId: "itf-late-v0", FromAddress: h.user.Address, ChainId: chainID, ExecutedHeight: h.currentHeight + 1},
					NativeChain: "eth", NativeTxHash: "0x" + strings.Repeat("51", 32), NativeContract: h.ethAsset.Contract,
					Amount: "2", ReceiverAddress: h.user.Address, DepositProtocol: protocol.DepositProtocolVault,
					VaultId: 0, DepositEventIndex: 0, RechargeFee: "1000000",
				}}}
				if _, rcp, err := (&WitnessRequestTxHandler{}).DryRun(lateReq, svLate); err == nil && rcp.Status == "SUCCEED" {
					t.Fatal("INV-P0-06 violated: late V0 deposit accepted after cutoff")
				}

			case 13:                                                                                                
				h.finalizeRechargeDirectly(inflightReqID, 0, 2, 0x31, true)

			case 14:                                                                              
				wTx := signTxForExecutor(t, h.user, chainID, h.nextNonce(h.user), "1000", &pb.AnyTx{
					Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{
						Base: &pb.BaseMessage{}, Chain: "eth", Asset: h.ethAsset.ID, To: h.userDest, Amount: "2",
					}},
				})
				h.commitOneBlock(wTx)
				raw, err := h.mgr.Get(keys.KeyFrostWithdrawTxRef(wTx.GetTxId()))
				if err != nil || len(raw) == 0 {
					t.Fatalf("edge 14 withdraw ref missing: %v", err)
				}
				normalV0Wid = string(raw)
				ws := readProtoFromManager[pb.FrostWithdrawState](t, h.mgr, keys.KeyFrostWithdraw(normalV0Wid))
				if ws.VaultId != 0 {
					t.Fatalf("priority routing failed: got vault=%d want 0", ws.VaultId)
				}

			case 15:                                                                         
				normalV0JobID, normalV0Tpl, normalV0Seq, normalV0Coord = h.claimBatch(
					h.currentHeight+101, 0, 1, []string{normalV0Wid}, false, h.miners[0:4],
				)

			case 16:                                                           
				opSig := signAccountThresholdTest(t, h.v3OpSecret, normalV0Tpl.SigHashes[0])
				gSig := signAccountThresholdTest(t, h.v3GuardSecret, normalV0Tpl.SigHashes[0])
				h.signClaimedBatch(h.currentHeight+1, 0, 1, []string{normalV0Wid}, false, normalV0JobID, normalV0Tpl, normalV0Seq, normalV0Coord, opSig, gSig)

			case 17:                                                 
				h.commitTo(wantSweepHeight - 1)

			case 18:                                                                                                          
				h.commitTo(wantSweepHeight)
				tailRaw, err := h.mgr.Get(keys.KeyFrostWithdrawLiveTail("eth", 0))
				if err != nil {
					t.Fatal(err)
				}
				tail, _ := strconv.ParseUint(string(tailRaw), 10, 64)
				idRaw, err := h.mgr.Get(keys.KeyFrostWithdrawLiveIndex("eth", 0, tail))
				if err != nil || len(idRaw) == 0 {
					t.Fatalf("expected generated sweep order at H_SWEEP: %v", err)
				}
				sweepWid = string(idRaw)
				sw := readProtoFromManager[pb.FrostWithdrawState](t, h.mgr, keys.KeyFrostWithdraw(sweepWid))
				if !sw.IsVaultSweep || sw.SweepTargetVaultId != 1 || sw.GrossAmount != "4" || sw.To != h.v4Contract {
					t.Fatalf("unexpected generated sweep order: %+v", sw)
				}

			case 19:                                                                                        
				                                                    
				svC := newMgrStateView(h.mgr)
				cTx := &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawCancelTx{FrostWithdrawCancelTx: &pb.FrostWithdrawCancelTx{
					Base: &pb.BaseMessage{TxId: "itf-cancel-sweep", FromAddress: h.miners[0].Address, ChainId: chainID, ExecutedHeight: h.currentHeight + 1},
					WithdrawId: sweepWid,
				}}}
				if _, rcp, err := (&FrostWithdrawCancelTxHandler{}).DryRun(cTx, svC); err == nil && rcp.Status == "SUCCEED" {
					t.Fatal("INV-P0-07 violated: sweep order cancelled")
				}

			case 20:                                                               
				sweepJobID, sweepTpl, sweepSeq, sweepCoord = h.claimBatch(
					h.currentHeight+1, 0, 1, []string{sweepWid}, false, h.miners[0:4],
				)
				sweepClaimed = true

			case 21, 22, 23:                                                                                                                
				if !sweepClaimed {
					t.Fatal("expected sweep claimed")
				}
				if !h.isLegacyMinerLocked() {
					t.Fatal("INV-P0-10 violated: miner stake unlocked while sweep in flight")
				}

			case 24:                                                                                                    
				supplyBefore := h.readTotalSupply()
				opSig := signAccountThresholdTest(t, h.v3OpSecret, sweepTpl.SigHashes[0])
				gSig := signAccountThresholdTest(t, h.v3GuardSecret, sweepTpl.SigHashes[0])
				h.signClaimedBatch(h.currentHeight+1, 0, 1, []string{sweepWid}, false, sweepJobID, sweepTpl, sweepSeq, sweepCoord, opSig, gSig)
				if supplyAfter := h.readTotalSupply(); supplyBefore != supplyAfter {
					t.Fatalf("INV-P0-01 violated: sweep altered TotalSupply %d -> %d", supplyBefore, supplyAfter)
				}
				sweepFinalized = true

			case 25:                                           
				if !sweepFinalized {
					t.Fatal("expected sweep finalized")
				}
				v0Fin := readProtoFromManager[pb.FrostVaultState](t, h.mgr, keys.KeyFrostVaultState("eth", 0))
				if v0Fin.Status != VaultStatusRetired {
					t.Fatalf("expected v0 RETIRED, got %s", v0Fin.Status)
				}

			case 26:                                                          
				if h.isLegacyMinerLocked() {
					t.Fatal("INV-P0-10 violated: retired legacy miner lock was not released")
				}
			}

			assertExactState(i, after)
		}
	})

	t.Run("OneWeiDustITF", func(t *testing.T) {
		states, err := loadEVMV4ITFTrace(dustPath)
		if err != nil {
			t.Fatalf("load dust ITF trace: %v", err)
		}
		if len(states) < 3 {
			t.Fatalf("expected >= 3 states in dust ITF, got %d", len(states))
		}

		                                                                         
		                                                                                               
		const (
			chainID   uint64 = 59126
			hInit     uint64 = 500                                                               
			hActivate uint64 = 600
		)
		h := newFormalMigrationHarness(t, chainID, hInit, hActivate, 5, 5, 1, true)
		v4Keyring := newROAST3of4V4Keyring(t, 521)

		                                                                                            
		                                                                                  
		{
			sv := newMgrStateView(h.mgr)
			cfg := readProtoFromManager[pb.FrostVaultConfig](t, h.mgr, keys.KeyFrostVaultConfig("eth", 0))
			cfg.VaultCount = 2
			cfg.VaultRefs = []string{h.v3Contract, h.v4Contract}
			cfg.VaultSpecs = []*pb.FrostVaultSpec{
				{
					VaultId: 0, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, AuthorityProtocol: protocol.AuthorityProtocolV3,
					GuardianPubkey: h.v3GuardPub, VaultRef: h.v3Contract,
					DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED, DepositCutoffHeight: 2, SweepActivateHeight: 3,
				},
				{
					VaultId: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, AuthorityProtocol: protocol.AuthorityProtocolV4,
					GuardianPubkey: h.v4GuardPx, VaultRef: h.v4Contract,
					DepositPolicy: pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN,
				},
			}
			sv.Set(keys.KeyFrostVaultConfig("eth", 0), mustMarshalTestProto(t, cfg))
			sv.Set(keys.KeyFrostVaultState("eth", 1), mustMarshalTestProto(t, &pb.FrostVaultState{
				Chain: "eth", VaultId: 1, KeyEpoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
				GroupPubkey: v4Keyring.GroupPub33, Status: VaultStatusActive, ActiveSinceHeight: 1,
				NextCommitteeReviewHeight: 1 + protocol.VaultCommitteeTermBlocks,
				CommitteeMembers:          []string{h.miners[4].Address, h.miners[5].Address, h.miners[6].Address, h.miners[7].Address},
				CommitteeThreshold:        3,
			}))
			diff := sv.Diff()
			ops := make([]interface{}, len(diff))
			for i := range diff {
				ops[i] = &diff[i]
			}
			h.currentHeight++
			if _, err := h.mgr.SyncStateUpdates(h.currentHeight, ops); err != nil {
				t.Fatal(err)
			}
		}
		                                                                                        
		                                                                                     
		h.finalizeRechargeDirectly("dust_v1_dep_2", 1, 2, 0x44, false)
		{
			sv := newMgrStateView(h.mgr)
			cfg := readProtoFromManager[pb.FrostVaultConfig](t, h.mgr, keys.KeyFrostVaultConfig("eth", 0))
			cfg.VaultSpecs[0].SweepActivateHeight = h.currentHeight + 1
			sv.Set(keys.KeyFrostVaultConfig("eth", 0), mustMarshalTestProto(t, cfg))
			diff := sv.Diff()
			ops := make([]interface{}, len(diff))
			for i := range diff {
				ops[i] = &diff[i]
			}
			h.currentHeight++
			if _, err := h.mgr.SyncStateUpdates(h.currentHeight, ops); err != nil {
				t.Fatal(err)
			}
		}

		for i, m := range states {
			if i == 1 || i == 2 {
				                                                                                
				h.commitOneBlock()
			}
			h.checkConservationInvariant(i)
			if got := h.mapV0Status(); got != m.V0Status {
				t.Fatalf("dust step %d (edge=%d): v0Status got=%d want=%d", i, m.MBTEdge, got, m.V0Status)
			}
			if got := h.readInt64Key(keys.KeyFrostVaultAvailableBalance("eth", h.ethAsset.ID, 0)); got != 1 {
				t.Fatalf("dust step %d: v0Avail got=%d want=1", i, got)
			}
			if pending := h.readInt64Key(keys.KeyFrostWithdrawLivePending("eth", 0)); pending != 0 {
				t.Fatalf("dust step %d: INV-P0-12 violated, generated sweep for 1 wei dust (pending=%d)", i, pending)
			}
			if !h.isLegacyMinerLocked() {
				t.Fatalf("dust step %d: INV-P0-10 violated, legacy miner lock released while 1 wei dust blocks retirement", i)
			}
		}
	})
}

                                                                                       
                                                                                      
                                                               
func TestFormalEVMV4MigrationROAST3of4AndHandoverE2E(t *testing.T) {
	const (
		chainID   uint64 = 59127
		hInit     uint64 = 4
		hActivate uint64 = 16
	)
	h := newFormalMigrationHarness(t, chainID, hInit, hActivate, 5, 5, 1000, true)
	krE1 := newROAST3of4V4Keyring(t, 611)
	krE2 := newROAST3of4V4Keyring(t, 733)
	krE3 := newROAST3of4V4Keyring(t, 857)
	v4Committee := h.miners[4:8]

	                                                           
	h.commitTo(hInit)
	h.completeDKGOnChain(1, 1, v4Committee, krE1)
	h.commitTo(hActivate)

	                                                                                             
	h.finalizeRechargeDirectly("roast_v4_dep_1", 1, 50000, 0x71, false)
	wTx1 := signTxForExecutor(t, h.user, chainID, h.nextNonce(h.user), "1000", &pb.AnyTx{
		Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{
			Base: &pb.BaseMessage{}, Chain: "eth", Asset: h.ethAsset.ID, To: h.userDest, Amount: "20000",
		}},
	})
	h.commitOneBlock(wTx1)
	wid1Raw, err := h.mgr.Get(keys.KeyFrostWithdrawTxRef(wTx1.GetTxId()))
	if err != nil {
		t.Fatal(err)
	}
	jobID1, tpl1, seq1, coord1 := h.claimBatch(h.currentHeight+101, 1, 1, []string{string(wid1Raw)}, false, v4Committee)
	                                                                    
	roastOpSig1 := krE1.SignEVMV4(t, []int{1, 2, 4}, tpl1.SigHashes[0], 1001)
	guardSig1 := v4SignEVM(t, h.v4GuardPriv, tpl1.SigHashes[0])
	h.signClaimedBatch(h.currentHeight+1, 1, 1, []string{string(wid1Raw)}, false, jobID1, tpl1, seq1, coord1, roastOpSig1, guardSig1)

	                                                                           
	runHandover := func(fromEpoch, toEpoch uint64, oldKR, newKR *roastV4Keyring, subset []int, nonceSeed uint64) {
		sv := newMgrStateView(h.mgr)
		cfgNow := readProtoFromManager[pb.FrostVaultConfig](t, h.mgr, keys.KeyFrostVaultConfig("eth", 0))
		v1Now := readProtoFromManager[pb.FrostVaultState](t, h.mgr, keys.KeyFrostVaultState("eth", 1))
		ts, err := buildAutoTransitionState(
			"eth", 1, toEpoch, 1,
			pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, h.currentHeight+2,
			v1Now.CommitteeMembers, v1Now.CommitteeMembers, v1Now.GroupPubkey, cfgNow,
		)
		if err != nil {
			t.Fatal(err)
		}
		if err := setTransitionStateWithIndex(sv, keys.KeyFrostVaultTransition("eth", 1, toEpoch), ts); err != nil {
			t.Fatal(err)
		}
		diff := sv.Diff()
		ops := make([]interface{}, len(diff))
		for i := range diff {
			ops[i] = &diff[i]
		}
		h.currentHeight++
		if _, err := h.mgr.SyncStateUpdates(h.currentHeight, ops); err != nil {
			t.Fatal(err)
		}
		h.completeDKGOnChain(1, toEpoch, v4Committee, newKR)
		mig := readProtoFromManager[pb.FrostVaultMigrationState](t, h.mgr, keys.KeyFrostVaultMigration("eth", 1, toEpoch))
		if mig.Status != migrationStatusIntentFinalized || mig.AuthorityProtocol != protocol.AuthorityProtocolV4 {
			t.Fatalf("epoch %d->%d migration intent invalid: %+v", fromEpoch, toEpoch, mig)
		}
		opSig := oldKR.SignEVMV4(t, subset, mig.IntentHash, nonceSeed)
		gSig := v4SignEVM(t, h.v4GuardPriv, mig.IntentHash)
		gTx := &pb.AnyTx{Content: &pb.AnyTx_FrostGuardianSignatureTx{FrostGuardianSignatureTx: &pb.FrostGuardianSignatureTx{
			Base: &pb.BaseMessage{ChainId: chainID, Fee: "0"},
			Chain: "eth", VaultId: 1, KeyEpoch: fromEpoch, JobId: mig.MigrationId,
			TemplateHash: mig.TemplateHash, Signatures: [][]byte{gSig},
		}}}
		gTx.GetBase().TxId = gTx.GenerateTxID()
		transTx := signTxForExecutor(t, v4Committee[0], chainID, h.nextNonce(v4Committee[0]), "1000", &pb.AnyTx{
			Content: &pb.AnyTx_FrostVaultTransitionSignedTx{FrostVaultTransitionSignedTx: &pb.FrostVaultTransitionSignedTx{
				Base: &pb.BaseMessage{}, Chain: "eth", OldVaultId: 1, NewVaultId: 1, EpochId: toEpoch,
				MigrationId: mig.MigrationId, MsgHash: mig.IntentHash,
				TemplateHash: mig.TemplateHash, TemplateData: mig.TemplateData,
				Signature: opSig, GuardianSigs: [][]byte{gSig},
			}},
		})
		h.commitOneBlock(gTx, transTx)
		proof, err := h.mgr.Get(keys.KeyFrostVaultHandoverProof("eth", 1, toEpoch))
		if err != nil || len(proof) != evm.HandoverV4ProofSize {
			t.Fatalf("expected 128B V4 handover proof for epoch %d, got len=%d err=%v", toEpoch, len(proof), err)
		}
	}

	runHandover(1, 2, krE1, krE2, []int{1, 3, 4}, 2002)
	runHandover(2, 3, krE2, krE3, []int{2, 3, 4}, 3003)

	                                                                                               
	wTx2 := signTxForExecutor(t, h.user, chainID, h.nextNonce(h.user), "1000", &pb.AnyTx{
		Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{
			Base: &pb.BaseMessage{}, Chain: "eth", Asset: h.ethAsset.ID, To: h.userDest, Amount: "30000",
		}},
	})
	h.commitOneBlock(wTx2)
	wid2Raw, err := h.mgr.Get(keys.KeyFrostWithdrawTxRef(wTx2.GetTxId()))
	if err != nil {
		t.Fatal(err)
	}
	jobID2, tpl2, seq2, coord2 := h.claimBatch(h.currentHeight+101, 1, 3, []string{string(wid2Raw)}, true, v4Committee)
	roastOpSig2 := krE3.SignEVMV4(t, []int{1, 2, 3}, tpl2.SigHashes[0], 4004)
	guardSig2 := v4SignEVM(t, h.v4GuardPriv, tpl2.SigHashes[0])
	h.signClaimedBatch(h.currentHeight+1, 1, 3, []string{string(wid2Raw)}, true, jobID2, tpl2, seq2, coord2, roastOpSig2, guardSig2)

	svFinal := newMgrStateView(h.mgr)
	if done, err := accountEpochHandoverCompleted(svFinal, "eth", 1, 3); err != nil || !done {
		t.Fatalf("expected V4 epoch 3 handover completed, done=%v err=%v", done, err)
	}
	h.checkConservationInvariant(99)
}

                                                                                  
                                                                  
func TestFormalEVMV4MigrationGuardsAndBoundaries(t *testing.T) {
	                                                                                                   
	t.Run("PubKeyRedLines_XEqN_And_XEqGx", func(t *testing.T) {
		params := btcec.S256().Params()
		nBytes := make([]byte, 32)
		params.N.FillBytes(nBytes)
		if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(nBytes); !errors.Is(err, curve.ErrInvalidEVMSecp256k1PubKey) {
			t.Fatalf("ValidateEVMSecp256k1XOnlyPubKey must reject on-curve x = N, got err=%v", err)
		}
		gxBytes := make([]byte, 32)
		params.Gx.FillBytes(gxBytes)
		if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(gxBytes); !errors.Is(err, curve.ErrInvalidEVMSecp256k1PubKey) {
			t.Fatalf("ValidateEVMSecp256k1XOnlyPubKey must reject x = Gx (+G/-G), got err=%v", err)
		}
	})

	                                                                                            
	t.Run("SchnorrEVMMalleability_EGeN_And_SGeN", func(t *testing.T) {
		priv, px, _ := v4TestSecpKey(13)
		digest := sha256.Sum256([]byte("formal-malleability-guard"))
		sig, err := frostcore.SignSecp256k1EVM(priv, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		nWord := make([]byte, 32)
		btcec.S256().Params().N.FillBytes(nWord)

		                                                                 
		badE := append(append([]byte(nil), nWord...), sig[32:]...)
		if valid, err := frostcore.VerifySecp256k1EVM(px, digest[:], badE); valid || !errors.Is(err, frostcore.ErrInvalidSignature) {
			t.Fatalf("VerifySecp256k1EVM must reject e=N with ErrInvalidSignature, got valid=%v err=%v", valid, err)
		}
		                                                                 
		badS := append(append([]byte(nil), sig[:32]...), nWord...)
		if valid, err := frostcore.VerifySecp256k1EVM(px, digest[:], badS); valid || !errors.Is(err, frostcore.ErrInvalidSignature) {
			t.Fatalf("VerifySecp256k1EVM must reject s=N with ErrInvalidSignature, got valid=%v err=%v", valid, err)
		}
	})

	                                                                                          
	t.Run("InitRejectsBTCGuardianReuse", func(t *testing.T) {
		const cid uint64 = 59201
		h := newFormalMigrationHarness(t, cid, 50, 100, 5, 5, 1000, false)
		restore := protocol.SetEVMV4InitConfigForTest(cid+1, &protocol.EVMV4InitConfig{
			AccountSecp256k1GuardianPubkey: h.btcGuardPx,
		})
		defer restore()
		sv := newMgrStateView(h.mgr)
		if err := migrateEVMV4Init(sv, cid+1, 50); err == nil {
			t.Fatal("migrateEVMV4Init unexpectedly accepted V4 guardian pubkey identical to BTC guardian")
		}
	})

	                                                                                                               
	t.Run("ActivateFailClosedNotKeyReady", func(t *testing.T) {
		const cid uint64 = 59202
		h := newFormalMigrationHarness(t, cid, 5, 50, 5, 5, 1000, false)
		h.commitTo(5)
		_, _, validComp := v4TestSecpKey(888)
		sv := newMgrStateView(h.mgr)
		v1 := readProtoFromManager[pb.FrostVaultState](t, h.mgr, keys.KeyFrostVaultState("eth", 1))
		v1.Status = VaultStatusPending                  
		v1.KeyEpoch = 1
		v1.GroupPubkey = validComp
		sv.Set(keys.KeyFrostVaultState("eth", 1), mustMarshalTestProto(t, v1))
		if err := migrateEVMV4Activate(sv, cid, 50); err != nil {
			t.Fatalf("fail-closed should skip chain without error: %v", err)
		}
		raw, _, _ := sv.Get(keys.KeyFrostVaultState("eth", 1))
		var got pb.FrostVaultState
		_ = proto.Unmarshal(raw, &got)
		if got.Status == VaultStatusActive {
			t.Fatal("migrateEVMV4Activate activated vault_id=1 despite Status != KEY_READY")
		}
	})

	                                                                                
	t.Run("WitnessRejectsPostCutoffDeposit", func(t *testing.T) {
		const cid uint64 = 59203
		h := newFormalMigrationHarness(t, cid, 5, 20, 3, 5, 1000, false)
		kr := newROAST3of4V4Keyring(t, 333)
		h.commitTo(5)
		h.completeDKGOnChain(1, 1, h.miners[0:4], kr)
		h.commitTo(20)
		                                                                             
		sv := newMgrStateView(h.mgr)
		lateReq := &pb.AnyTx{Content: &pb.AnyTx_WitnessRequestTx{WitnessRequestTx: &pb.WitnessRequestTx{
			Base: &pb.BaseMessage{TxId: "guard-late-v0", FromAddress: h.user.Address, ChainId: cid, ExecutedHeight: 24},
			NativeChain: "eth", NativeTxHash: "0x" + strings.Repeat("aa", 32), NativeContract: h.ethAsset.Contract,
			Amount: "500", ReceiverAddress: h.user.Address, DepositProtocol: protocol.DepositProtocolVault,
			VaultId: 0, DepositEventIndex: 0, RechargeFee: "1000000",
		}}}
		if _, rcp, err := (&WitnessRequestTxHandler{}).DryRun(lateReq, sv); err == nil && rcp.Status == "SUCCEED" {
			t.Fatal("WitnessRequestTxHandler accepted post-cutoff deposit into legacy vault_id=0")
		}
	})

	                                                                                                          
	t.Run("CancelForbidsVaultSweep", func(t *testing.T) {
		const cid uint64 = 59204
		h := newFormalMigrationHarness(t, cid, 50, 100, 5, 5, 1000, false)
		sv := newMgrStateView(h.mgr)
		wid := "sweep-guard-cancel-1"
		wReq := &FrostWithdrawRequest{
			WithdrawID: wid, TxID: "vault_sweep:eth:0:1", Seq: 1, LiveSeq: 1,
			Chain: "eth", Asset: h.ethAsset.ID, To: h.v4Contract,
			Amount: "500", BroadcastFee: "1", NetAmount: "499", FeeVersion: 1,
			KeyEpoch: 1, RequestHeight: 1, Status: WithdrawStatusQueued,
			VaultID: 0, Requester: h.user.Address, IsVaultSweep: true, SweepTargetVaultID: 1,
		}
		wBytes, _ := marshalWithdrawRequest(wReq)
		sv.Set(keys.KeyFrostWithdraw(wid), wBytes)
		sv.Set(keys.KeyFrostWithdrawLiveIndex("eth", 0, 1), []byte(wid))
		sv.Set(keys.KeyFrostWithdrawLiveHead("eth", 0), []byte("1"))
		sv.Set(keys.KeyFrostWithdrawLiveTail("eth", 0), []byte("1"))
		sv.Set(keys.KeyFrostWithdrawLivePending("eth", 0), []byte("1"))
		sv.Set(keys.KeyFrostVaultAvailableBalance("eth", h.ethAsset.ID, 0), []byte("500"))
		sv.Set(keys.KeyFrostVaultReservedBalance("eth", h.ethAsset.ID, 0), []byte("500"))

		cancelTx := &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawCancelTx{FrostWithdrawCancelTx: &pb.FrostWithdrawCancelTx{
			Base: &pb.BaseMessage{TxId: "cancel-sweep-guard", FromAddress: h.user.Address, ChainId: cid, ExecutedHeight: 2},
			WithdrawId: wid,
		}}}
		if _, rcp, err := (&FrostWithdrawCancelTxHandler{}).DryRun(cancelTx, sv); err == nil && rcp.Status == "SUCCEED" {
			t.Fatal("FrostWithdrawCancelTxHandler allowed cancelling an IsVaultSweep withdrawal")
		} else if err == nil || !strings.Contains(err.Error(), "vault sweep withdrawal cannot be cancelled") {
			t.Fatalf("expected explicit sweep-cancel guard error, got err=%v rcp=%+v", err, rcp)
		}
	})

	                                                                                                      
	t.Run("ClaimForbidsMixingSweepAndUserBatch", func(t *testing.T) {
		const cid uint64 = 59205
		h := newFormalMigrationHarness(t, cid, 5, 20, 2, 2, 1000, false)
		kr := newROAST3of4V4Keyring(t, 444)
		h.commitTo(5)
		h.completeDKGOnChain(1, 1, h.miners[0:4], kr)
		h.commitTo(20)

		sv := newMgrStateView(h.mgr)
		                                                                                                      
		                                                                    
		wUser := &FrostWithdrawRequest{
			WithdrawID: "mix-user-1", TxID: "tx-u-1", Seq: 1, LiveSeq: 1, Chain: "eth", Asset: h.ethAsset.ID,
			To: h.userDest, Amount: "200", BroadcastFee: "1", NetAmount: "199", FeeVersion: 1,
			KeyEpoch: 1, RequestHeight: 1, Status: WithdrawStatusQueued, VaultID: 0, IsVaultSweep: false,
		}
		wSweep := &FrostWithdrawRequest{
			WithdrawID: "mix-sweep-2", TxID: "vault_sweep:eth:0:2", Seq: 2, LiveSeq: 2, Chain: "eth", Asset: h.ethAsset.ID,
			To: h.v4Contract, Amount: "300", BroadcastFee: "1", NetAmount: "299", FeeVersion: 1,
			KeyEpoch: 1, RequestHeight: 1, Status: WithdrawStatusQueued, VaultID: 0, IsVaultSweep: true, SweepTargetVaultID: 1,
		}
		b1, _ := marshalWithdrawRequest(wUser)
		b2, _ := marshalWithdrawRequest(wSweep)
		sv.Set(keys.KeyFrostWithdraw(wUser.WithdrawID), b1)
		sv.Set(keys.KeyFrostWithdraw(wSweep.WithdrawID), b2)
		sv.Set(keys.KeyFrostWithdrawLiveIndex("eth", 0, 1), []byte(wUser.WithdrawID))
		sv.Set(keys.KeyFrostWithdrawLiveIndex("eth", 0, 2), []byte(wSweep.WithdrawID))
		sv.Set(keys.KeyFrostWithdrawLiveHead("eth", 0), []byte("1"))
		sv.Set(keys.KeyFrostWithdrawLiveTail("eth", 0), []byte("2"))
		sv.Set(keys.KeyFrostWithdrawLivePending("eth", 0), []byte("2"))
		sv.Set(keys.KeyFrostVaultAvailableBalance("eth", h.ethAsset.ID, 0), []byte("500"))
		sv.Set(keys.KeyFrostVaultReservedBalance("eth", h.ethAsset.ID, 0), []byte("500"))

		mixIDs := []string{wUser.WithdrawID, wSweep.WithdrawID}
		tpl, firstSeq, err := buildCanonicalAccountTemplate(sv, "eth", "", 0, 1, mixIDs)
		if err != nil {
			t.Fatal(err)
		}
		dec, _ := evm.FromJSON(tpl.TemplateData)
		jobID := chainpkg.ComputeWithdrawJobID("eth", "", 0, firstSeq, tpl.TemplateHash, 1)
		addrs := []string{h.miners[0].Address, h.miners[1].Address, h.miners[2].Address, h.miners[3].Address}
		coordAddr, _ := chainpkg.WithdrawCoordinator(jobID, 1, addrs)
		claimTx := &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawClaimTx{FrostWithdrawClaimTx: &pb.FrostWithdrawClaimTx{
			Base: &pb.BaseMessage{TxId: "mix-claim-guard", FromAddress: coordAddr, ChainId: cid, ExecutedHeight: 150},
			JobId: jobID, Chain: "eth", VaultId: 0, KeyEpoch: 1, WithdrawIds: mixIDs,
			TemplateHash: tpl.TemplateHash, TemplateData: tpl.TemplateData, BatchSeq: dec.BatchSeq,
		}}}
		if _, rcp, err := (&FrostWithdrawClaimTxHandler{}).DryRun(claimTx, sv); err == nil && rcp.Status == "SUCCEED" {
			t.Fatal("FrostWithdrawClaimTxHandler allowed mixing user and vault sweep withdrawals in one batch")
		} else if err == nil || !strings.Contains(err.Error(), "cannot mix vault sweep") {
			t.Fatalf("expected explicit mix-batch error, got err=%v rcp=%+v", err, rcp)
		}
	})

	                                                                                                                     
	t.Run("SignedCreditsSweepTargetWithoutMutatingSupply", func(t *testing.T) {
		const cid uint64 = 59206
		h := newFormalMigrationHarness(t, cid, 5, 20, 2, 2, 1000, true)
		kr := newROAST3of4V4Keyring(t, 555)
		h.commitTo(5)
		h.completeDKGOnChain(1, 1, h.miners[4:8], kr)
		h.commitTo(20)
		                                                                                
		h.commitTo(24)
		tailRaw, _ := h.mgr.Get(keys.KeyFrostWithdrawLiveTail("eth", 0))
		tail, _ := strconv.ParseUint(string(tailRaw), 10, 64)
		idRaw, _ := h.mgr.Get(keys.KeyFrostWithdrawLiveIndex("eth", 0, tail))
		sweepID := string(idRaw)

		supplyBefore := h.readTotalSupply()
		jobID, tpl, seq, coord := h.claimBatch(25, 0, 1, []string{sweepID}, false, h.miners[0:4])
		opSig := signAccountThresholdTest(t, h.v3OpSecret, tpl.SigHashes[0])
		gSig := signAccountThresholdTest(t, h.v3GuardSecret, tpl.SigHashes[0])
		h.signClaimedBatch(26, 0, 1, []string{sweepID}, false, jobID, tpl, seq, coord, opSig, gSig)

		if got := h.readTotalSupply(); got != supplyBefore {
			t.Fatalf("sweep mutated TotalSupply: before=%d after=%d", supplyBefore, got)
		}
		if v1Avail := h.readInt64Key(keys.KeyFrostVaultAvailableBalance("eth", h.ethAsset.ID, 1)); v1Avail != 1000 {
			t.Fatalf("sweep target vault V4 was not credited: v1Avail=%d want=1000", v1Avail)
		}
		if v1SweepIn := h.readInt64Key(keys.KeyFrostVaultSweepIn("eth", h.ethAsset.ID, 1)); v1SweepIn != 1000 {
			t.Fatalf("sweep target V4 SweepIn mismatch: got=%d want=1000", v1SweepIn)
		}
	})

	                                                                                                     
	t.Run("AutoTransitionsForbidDrainingOutRotation", func(t *testing.T) {
		const cid uint64 = 59207
		h := newFormalMigrationHarness(t, cid, 5, 20, 2, 2, 1000, false)
		kr := newROAST3of4V4Keyring(t, 666)
		h.commitTo(5)
		h.completeDKGOnChain(1, 1, h.miners[0:4], kr)
		h.commitTo(24)                          
		v0 := readProtoFromManager[pb.FrostVaultState](t, h.mgr, keys.KeyFrostVaultState("eth", 0))
		if v0.Status != VaultStatusDrainingOut {
			t.Fatalf("expected DRAINING_OUT, got %s", v0.Status)
		}
		sv := newMgrStateView(h.mgr)
		altTop := &pb.FrostActiveMiners{
			Height: v0.NextCommitteeReviewHeight + 5, UpdateHeight: v0.NextCommitteeReviewHeight + 5,
			Indices:            []uint64{1, 2, 3, 4},
			Addresses:          []string{h.miners[1].Address, h.miners[2].Address, h.miners[3].Address, h.miners[4].Address},
			PublicKeys:         [][]byte{h.miners[1].PublicKey, h.miners[2].PublicKey, h.miners[3].PublicKey, h.miners[4].PublicKey},
			MaturedStakes:      []uint64{protocol.MinMinerStakeRaw, protocol.MinMinerStakeRaw, protocol.MinMinerStakeRaw, protocol.MinMinerStakeRaw},
			ActiveSinceHeights: []uint64{1, 1, 1, 1},
			EligibleCount:      4,
		}
		h.executor.processFrostAutoTransitions(&pb.Block{Header: &pb.BlockHeader{Height: v0.NextCommitteeReviewHeight + 5}}, altTop, sv)
		if _, exists, _ := sv.Get(keys.KeyFrostVaultTransition("eth", 0, 2)); exists {
			t.Fatal("INV-P0-08 violated: processFrostAutoTransitions started rotation on DRAINING_OUT vault")
		}
	})

	                                                                                                   
	t.Run("OneWeiDustBlocksRetireAndDrainingMaintainsMinerLock", func(t *testing.T) {
		const cid uint64 = 59208
		h := newFormalMigrationHarness(t, cid, 5, 20, 2, 2, 1, true)
		kr := newROAST3of4V4Keyring(t, 777)
		h.commitTo(5)
		h.completeDKGOnChain(1, 1, h.miners[4:8], kr)
		h.commitTo(24)                                                                                                
		h.commitTo(25)

		v0 := readProtoFromManager[pb.FrostVaultState](t, h.mgr, keys.KeyFrostVaultState("eth", 0))
		if v0.Status != VaultStatusDrainingOut {
			t.Fatalf("INV-P0-12 violated: 1 wei dust allowed vault_id=0 status=%s", v0.Status)
		}
		if !h.isLegacyMinerLocked() {
			t.Fatal("INV-P0-10 violated: DRAINING_OUT vault released legacy miner custody stake lock")
		}
	})
}

                                                                              
                                                                                
                                                                                           
                                                                            
func TestFormalEVMV4MigrationExportSolidityCrossVectors(t *testing.T) {
	reqPath := os.Getenv("DEX_FORMAL_SOLIDITY_DEPLOY_SPEC")
	outPath := os.Getenv("DEX_FORMAL_SOLIDITY_VECTORS_OUT")
	if reqPath == "" || outPath == "" {
		t.Skip("DEX_FORMAL_SOLIDITY_DEPLOY_SPEC and DEX_FORMAL_SOLIDITY_VECTORS_OUT are set by formal/frost/verify_go_solidity_v4_cross.js")
	}

	type deploySpec struct {
		ChainID       uint64 `json:"chainId"`
		DexChainID    uint64 `json:"dexChainId"`
		V3Addr        string `json:"v3Addr"`
		V4Addr        string `json:"v4Addr"`
		TronV3Addr    string `json:"tronV3Addr"`
		TronV4Addr    string `json:"tronV4Addr"`
		ERC20Addr     string `json:"erc20Addr"`
		TronUSDTAddr  string `json:"tronUsdtAddr"`
		RecipientAddr string `json:"recipientAddr"`
		V3OpSecret    string `json:"v3OpSecret"`
		V3GuardSecret string `json:"v3GuardSecret"`
	}
	rawReq, err := os.ReadFile(reqPath)
	if err != nil {
		t.Fatalf("read deploy spec: %v", err)
	}
	var spec deploySpec
	if err := json.Unmarshal(rawReq, &spec); err != nil {
		t.Fatalf("parse deploy spec: %v", err)
	}

	v3OpSecret, ok := new(big.Int).SetString(strings.TrimPrefix(spec.V3OpSecret, "0x"), 16)
	if !ok {
		t.Fatalf("invalid v3OpSecret %q", spec.V3OpSecret)
	}
	v3GuardSecret, ok := new(big.Int).SetString(strings.TrimPrefix(spec.V3GuardSecret, "0x"), 16)
	if !ok {
		t.Fatalf("invalid v3GuardSecret %q", spec.V3GuardSecret)
	}
	v3OpPub := v3BN128Pub(v3OpSecret)
	v3GuardPub := v3BN128Pub(v3GuardSecret)

	                                                                                                    
	krE1 := newROAST3of4V4Keyring(t, 1009)
	krE2 := newROAST3of4V4Keyring(t, 2017)
	krE3 := newROAST3of4V4Keyring(t, 3023)
	krE4 := newROAST3of4V4Keyring(t, 4049)
	guardPriv, guardPx, _ := v4TestSecpKey(9001)

	v4Adapter := evm.NewEVMAdapterWithAlgo(chainpkg.ChainETH, spec.ChainID, chainpkg.SignAlgoEVMV4)
	v3Adapter := evm.NewEVMAdapterWithAlgo(chainpkg.ChainETH, spec.ChainID, chainpkg.SignAlgoETH)

	                                                                                                                      
	tpl1, err := v4Adapter.BuildWithdrawTemplate(chainpkg.WithdrawTemplateParams{
		AuthorityProtocol: evm.AuthorityProtocolV4,
		GuardianPubkey:    guardPx,
		DexChainID:        spec.DexChainID,
		Chain:             chainpkg.ChainETH,
		VaultID:           1,
		KeyEpoch:          1,
		BatchSeq:          "1",
		ContractAddr:      spec.V4Addr,
		WithdrawIDs:       []string{"go-sol-v4-eth-1", "go-sol-v4-erc20-2"},
		Outputs: []chainpkg.WithdrawOutput{
			{WithdrawID: "go-sol-v4-eth-1", To: spec.RecipientAddr, Amount: "100000", Token: ""},
			{WithdrawID: "go-sol-v4-erc20-2", To: spec.RecipientAddr, Amount: "250000", Token: spec.ERC20Addr},
		},
	})
	if err != nil {
		t.Fatalf("build V4 withdrawBatch: %v", err)
	}
	pkgWithdrawV4, err := v4Adapter.PackageSigned(
		tpl1.TemplateData,
		[][]byte{krE1.SignEVMV4(t, []int{1, 2, 4}, tpl1.SigHashes[0], 11)},
		[][]byte{v4SignEVM(t, guardPriv, tpl1.SigHashes[0])},
	)
	if err != nil {
		t.Fatalf("package V4 withdrawBatch: %v", err)
	}

	                                                                                                                        
	makeV4Cert := func(from, to uint64, frozenSeq string, oldKR, newKR *roastV4Keyring, subset []int, nSeed uint64) evm.SignedHandover {
		mig, _, err := evm.BuildMigrationTemplateV4(evm.MigrationV2Params{
			AuthorityProtocol:  evm.AuthorityProtocolV4,
			Chain:              chainpkg.ChainETH,
			ChainID:            spec.ChainID,
			DexChainID:         spec.DexChainID,
			ContractAddr:       spec.V4Addr,
			VaultID:            1,
			OldEpoch:           from,
			NewEpoch:           to,
			NewGroupPubkey:     newKR.GroupPubPx,
			GuardianPubkey:     guardPx,
			FrozenNextBatchSeq: frozenSeq,
		})
		if err != nil {
			t.Fatalf("BuildMigrationTemplateV4(%d->%d): %v", from, to, err)
		}
		return evm.SignedHandover{
			FromEpoch:          from,
			ToEpoch:            to,
			NewGroupPubkey:     newKR.GroupPubPx,
			FrozenNextBatchSeq: frozenSeq,
			Signature:          oldKR.SignEVMV4(t, subset, mig.SigHashes[0], nSeed),
			GuardianSignature:  v4SignEVM(t, guardPriv, mig.SigHashes[0]),
		}
	}
	certs123 := []evm.SignedHandover{
		makeV4Cert(1, 2, "2", krE1, krE2, []int{1, 3, 4}, 21),
		makeV4Cert(2, 3, "2", krE2, krE3, []int{2, 3, 4}, 22),
	}
	tpl2, err := v4Adapter.BuildWithdrawTemplate(chainpkg.WithdrawTemplateParams{
		AuthorityProtocol: evm.AuthorityProtocolV4,
		GuardianPubkey:    guardPx,
		DexChainID:        spec.DexChainID,
		Chain:             chainpkg.ChainETH,
		VaultID:           1,
		KeyEpoch:          3,
		BatchSeq:          "2",
		ContractAddr:      spec.V4Addr,
		WithdrawIDs:       []string{"go-sol-v4-handover-eth-3"},
		Outputs: []chainpkg.WithdrawOutput{
			{WithdrawID: "go-sol-v4-handover-eth-3", To: spec.RecipientAddr, Amount: "75000", Token: ""},
		},
	})
	if err != nil {
		t.Fatalf("build V4 handover batch: %v", err)
	}
	pkgHandoverV4, err := v4Adapter.PackageSignedWithHandovers(
		tpl2.TemplateData,
		krE3.SignEVMV4(t, []int{1, 2, 3}, tpl2.SigHashes[0], 31),
		v4SignEVM(t, guardPriv, tpl2.SigHashes[0]),
		certs123,
	)
	if err != nil {
		t.Fatalf("PackageSignedWithHandovers V4: %v", err)
	}

	                                                                  
	cert34 := makeV4Cert(3, 4, "3", krE3, krE4, []int{1, 2, 4}, 41)
	catchUpCalldata, err := evm.EncodeCatchUpAuthorityV4Call([]evm.SignedHandover{cert34})
	if err != nil {
		t.Fatalf("EncodeCatchUpAuthorityV4Call: %v", err)
	}

	                                                                                                          
	tplSweepEVM, err := v3Adapter.BuildWithdrawTemplate(chainpkg.WithdrawTemplateParams{
		AuthorityProtocol: evm.AuthorityProtocolV3,
		GuardianPubkey:    v3GuardPub,
		DexChainID:        spec.DexChainID,
		Chain:             chainpkg.ChainETH,
		VaultID:           0,
		KeyEpoch:          1,
		BatchSeq:          "1",
		ContractAddr:      spec.V3Addr,
		WithdrawIDs:       []string{"go-sol-sweep-evm-eth", "go-sol-sweep-evm-erc20"},
		Outputs: []chainpkg.WithdrawOutput{
			{WithdrawID: "go-sol-sweep-evm-eth", To: spec.V4Addr, Amount: "50001", Token: ""},
			{WithdrawID: "go-sol-sweep-evm-erc20", To: spec.V4Addr, Amount: "88888", Token: spec.ERC20Addr},
		},
	})
	if err != nil {
		t.Fatalf("build V3 sweep template: %v", err)
	}
	pkgLegacySweepEVM, err := v3Adapter.PackageSigned(
		tplSweepEVM.TemplateData,
		[][]byte{signAccountThresholdTest(t, v3OpSecret, tplSweepEVM.SigHashes[0])},
		[][]byte{signAccountThresholdTest(t, v3GuardSecret, tplSweepEVM.SigHashes[0])},
	)
	if err != nil {
		t.Fatalf("package V3 sweep: %v", err)
	}
	evmSweepDec, _ := evm.FromJSON(tplSweepEVM.TemplateData)
	receiveSweepEVMCalldata, err := evm.EncodeReceiveSweepFromLegacyVaultCall(pkgLegacySweepEVM.RawTx, evmSweepDec.RewardTokens)
	if err != nil {
		t.Fatalf("EncodeReceiveSweepFromLegacyVaultCall(EVM): %v", err)
	}

	                                                                                                                 
	tplSweepTron, err := v3Adapter.BuildWithdrawTemplate(chainpkg.WithdrawTemplateParams{
		AuthorityProtocol: evm.AuthorityProtocolV3,
		GuardianPubkey:    v3GuardPub,
		DexChainID:        spec.DexChainID,
		Chain:             chainpkg.ChainETH,
		VaultID:           0,
		KeyEpoch:          1,
		BatchSeq:          "1",
		ContractAddr:      spec.TronV3Addr,
		WithdrawIDs:       []string{"go-sol-sweep-tron-native", "go-sol-sweep-tron-erc20", "go-sol-sweep-tron-usdt"},
		Outputs: []chainpkg.WithdrawOutput{
			{WithdrawID: "go-sol-sweep-tron-native", To: spec.TronV4Addr, Amount: "33333", Token: ""},
			{WithdrawID: "go-sol-sweep-tron-erc20", To: spec.TronV4Addr, Amount: "44444", Token: spec.ERC20Addr},
			{WithdrawID: "go-sol-sweep-tron-usdt", To: spec.TronV4Addr, Amount: "66666", Token: spec.TronUSDTAddr},
		},
	})
	if err != nil {
		t.Fatalf("build Tron V3 sweep template: %v", err)
	}
	pkgLegacySweepTron, err := v3Adapter.PackageSigned(
		tplSweepTron.TemplateData,
		[][]byte{signAccountThresholdTest(t, v3OpSecret, tplSweepTron.SigHashes[0])},
		[][]byte{signAccountThresholdTest(t, v3GuardSecret, tplSweepTron.SigHashes[0])},
	)
	if err != nil {
		t.Fatalf("package Tron V3 sweep: %v", err)
	}
	tronSweepDec, _ := evm.FromJSON(tplSweepTron.TemplateData)
	receiveSweepTronCalldata, err := evm.EncodeReceiveSweepFromLegacyVaultCall(pkgLegacySweepTron.RawTx, tronSweepDec.RewardTokens)
	if err != nil {
		t.Fatalf("EncodeReceiveSweepFromLegacyVaultCall(Tron): %v", err)
	}

	                                                              
	tplTronWithdraw, err := v4Adapter.BuildWithdrawTemplate(chainpkg.WithdrawTemplateParams{
		AuthorityProtocol: evm.AuthorityProtocolV4,
		GuardianPubkey:    guardPx,
		DexChainID:        spec.DexChainID,
		Chain:             chainpkg.ChainETH,
		VaultID:           1,
		KeyEpoch:          1,
		BatchSeq:          "1",
		ContractAddr:      spec.TronV4Addr,
		WithdrawIDs:       []string{"go-sol-tron-v4-usdt-out"},
		Outputs: []chainpkg.WithdrawOutput{
			{WithdrawID: "go-sol-tron-v4-usdt-out", To: spec.RecipientAddr, Amount: "50000", Token: spec.TronUSDTAddr},
		},
	})
	if err != nil {
		t.Fatalf("build Tron V4 withdraw template: %v", err)
	}
	pkgTronWithdrawV4, err := v4Adapter.PackageSigned(
		tplTronWithdraw.TemplateData,
		[][]byte{krE1.SignEVMV4(t, []int{2, 3, 4}, tplTronWithdraw.SigHashes[0], 51)},
		[][]byte{v4SignEVM(t, guardPriv, tplTronWithdraw.SigHashes[0])},
	)
	if err != nil {
		t.Fatalf("package Tron V4 withdraw: %v", err)
	}

	toHex := func(b []byte) string { return "0x" + hex.EncodeToString(b) }
	payload := map[string]any{
		"v3OpPubX":                toHex(v3OpPub[:32]),
		"v3OpPubY":                toHex(v3OpPub[32:]),
		"v3GuardPubX":             toHex(v3GuardPub[:32]),
		"v3GuardPubY":             toHex(v3GuardPub[32:]),
		"opE1Px":                  toHex(krE1.GroupPubPx),
		"opE2Px":                  toHex(krE2.GroupPubPx),
		"opE3Px":                  toHex(krE3.GroupPubPx),
		"opE4Px":                  toHex(krE4.GroupPubPx),
		"guardianPx":              toHex(guardPx),
		"withdrawBatchV4":         toHex(pkgWithdrawV4.RawTx),
		"withdrawWithHandoversV4": toHex(pkgHandoverV4.RawTx),
		"catchUpAuthorityV4":      toHex(catchUpCalldata),
		"receiveSweepEVMV4":       toHex(receiveSweepEVMCalldata),
		"receiveSweepTronV4":      toHex(receiveSweepTronCalldata),
		"withdrawBatchTronV4":     toHex(pkgTronWithdrawV4.RawTx),
		"roastE1OrigOddY":         krE1.NegateShare,
		"roastE2OrigOddY":         krE2.NegateShare,
		"roastE3OrigOddY":         krE3.NegateShare,
		"roastE4OrigOddY":         krE4.NegateShare,
	}
	encoded, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outPath, encoded, 0o600); err != nil {
		t.Fatalf("write vectors: %v", err)
	}
}
