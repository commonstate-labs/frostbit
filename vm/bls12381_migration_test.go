package vm

import (
	"bytes"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"testing"
	"time"

	"dex/assetid"
	"dex/certchain"
	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
	statedb "dex/stateDB"
	"dex/utils"

	bls12381 "github.com/consensys/gnark-crypto/ecc/bls12-381"
	"google.golang.org/protobuf/proto"
)

type blsMigrationEnv struct {
	t             *testing.T
	chainID       uint64
	manager       *db.Manager
	exec          *Executor
	livenessTr    *liveness.Tracker
	certTr        *certchain.Tracker
	miners        []*utils.KeyManager
	nonces        map[string]uint64
	height        uint64
	lastBlockHash string
	totalSupply   *big.Int
	genesisCert   map[uint32]*certchain.MinerSnapshot
}

func newBLSMigrationEnv(t *testing.T, chainID, phaseA, cutover, certInterval uint64, minerCount int, nativeBLS12381 bool, livenessCfg *liveness.Config) *blsMigrationEnv {
	t.Helper()
	prevCID := pb.GetDefaultChainID()
	pb.SetDefaultChainID(chainID)
	restoreSched := protocol.SetBLS12381ScheduleForTest(chainID, phaseA, cutover)
	t.Cleanup(func() {
		restoreSched()
		pb.SetDefaultChainID(prevCID)
	})

	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	cfg.Database.StateDB.CheckpointEvery = 1000000
	manager, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("bls-mig", 0), cfg)
	if err != nil {
		t.Fatalf("NewManagerWithConfig: %v", err)
	}
	t.Cleanup(func() { manager.Close() })
	manager.InitWriteQueue(4096, time.Hour)

	lcfg := liveness.DefaultConfig()
	if livenessCfg != nil {
		lcfg = *livenessCfg
	}
	lTr := liveness.NewTracker(lcfg)

	seed := NewStateView(nil, nil)
	miners := make([]*utils.KeyManager, minerCount)
	totalSupply := new(big.Int)
	const initAvail uint64 = 100_000_000_000           
	const initStake uint64 = protocol.MinMinerStakeRaw * 2
	genesisSnaps := make([]certchain.MinerSnapshot, 0, minerCount)
	genesisMap := make(map[uint32]*certchain.MinerSnapshot, minerCount)

	for i := 0; i < minerCount; i++ {
		km := newMinerTestKey(t)
		miners[i] = km
		addr := km.GetAddress()
		bnPub, err := km.BLSPublicKeyBytes()
		if err != nil {
			t.Fatalf("bn256 pub: %v", err)
		}
		bls12381Pub := km.GetBLS12381PublicKeyBytes()
		pubKeys := map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
		}
		var certPub []byte
		if nativeBLS12381 {
			pubKeys[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)] = bls12381Pub
			seed.Set(keys.KeyMinerBLS12381PublicKeyOwner(bls12381Pub), []byte(addr))
			certPub = bls12381Pub
		} else {
			pubKeys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)] = bnPub
			seed.Set(keys.KeyMinerBLSPublicKeyOwner(bnPub), []byte(addr))
			certPub = bnPub
		}
		acct := &pb.Account{
			Address:       addr,
			Index:         uint64(i),
			IsMiner:       true,
			Ip:            fmt.Sprintf("10.0.0.%d:6000", i+1),
			RewardAddress: addr,
			PublicKeys:    &pb.PublicKeys{Keys: pubKeys},
		}
		seed.Set(keys.KeyAccount(addr), mustMarshalProto(t, acct))
		seed.Set(keys.KeyIndexToAccount(uint64(i)), []byte(keys.KeyAccount(addr)))
		rent.MarkOwnerInitialized(seed, addr)
		SetBalance(seed, addr, assetid.FB, &pb.TokenBalance{
			Balance:            strconv.FormatUint(initAvail, 10),
			MinerLockedBalance: strconv.FormatUint(initStake, 10),
		})
		totalSupply.Add(totalSupply, new(big.Int).SetUint64(initAvail+initStake))

		idx, err := lTr.RegisterMinerAtHeight(seed, addr, initStake, 0)
		if err != nil {
			t.Fatalf("RegisterMinerAtHeight(%d): %v", i, err)
		}
		w := protocol.ConsensusWeight(initStake)
		genesisSnaps = append(genesisSnaps, certchain.MinerSnapshot{
			Index: idx, Address: addr, PubKey: append([]byte(nil), certPub...), EffectiveWeight: w,
		})
		genesisMap[idx] = &certchain.MinerSnapshot{
			Index: idx, Address: addr, PubKey: append([]byte(nil), certPub...), EffectiveWeight: w,
		}
	}
	seed.Set(keys.KeyToken(assetid.FB), mustMarshalProto(t, &pb.Token{
		Address: assetid.FB, TotalSupply: totalSupply.String(), Owner: "0x0", Type: pb.TokenType_TOKEN_SYSTEM,
	}))
	if receipt := protocol.TokenMetadataReceiptValue(chainID); receipt != "" {
		seed.Set(keys.KeyTokenMetadataUpgradeReceipt(), []byte(receipt))
	}
	if _, err := manager.SyncStateUpdates(0, writeOpsAsInterfaces(seed.Diff())); err != nil {
		t.Fatalf("SyncStateUpdates(genesis): %v", err)
	}
	if err := manager.ForceFlush(); err != nil {
		t.Fatalf("ForceFlush(genesis): %v", err)
	}
	lTr.SetStore(manager)

	var cTr *certchain.Tracker
	if certInterval > 0 {
		cTr = certchain.NewTracker(certchain.Config{CheckpointInterval: certInterval, Quorum: 0.667})
		cTr.SetStore(manager)
		if err := cTr.UpdateMinerSet(genesisSnaps); err != nil {
			t.Fatalf("UpdateMinerSet: %v", err)
		}
	}

	reg := NewHandlerRegistry()
	if err := RegisterDefaultHandlers(reg); err != nil {
		t.Fatalf("RegisterDefaultHandlers: %v", err)
	}
	exec := NewExecutor(manager, reg, NewSpecExecLRU(8))
	exec.SetNetworkChainID(chainID)
	exec.LivenessTracker = lTr
	exec.CertChainTracker = cTr

	return &blsMigrationEnv{
		t: t, chainID: chainID, manager: manager, exec: exec,
		livenessTr: lTr, certTr: cTr, miners: miners,
		nonces: make(map[string]uint64), lastBlockHash: "genesis",
		totalSupply: totalSupply, genesisCert: genesisMap,
	}
}

func (e *blsMigrationEnv) seedUser(km *utils.KeyManager, avail uint64) {
	e.t.Helper()
	addr := km.GetAddress()
	sv := NewStateView(e.manager.Get, e.manager.Scan)
	sv.Set(keys.KeyAccount(addr), mustMarshalProto(e.t, &pb.Account{Address: addr}))
	rent.MarkOwnerInitialized(sv, addr)
	SetBalance(sv, addr, assetid.FB, &pb.TokenBalance{Balance: strconv.FormatUint(avail, 10)})
	e.totalSupply.Add(e.totalSupply, new(big.Int).SetUint64(avail))
	sv.Set(keys.KeyToken(assetid.FB), mustMarshalProto(e.t, &pb.Token{
		Address: assetid.FB, TotalSupply: e.totalSupply.String(), Owner: "0x0", Type: pb.TokenType_TOKEN_SYSTEM,
	}))
	if _, err := e.manager.SyncStateUpdates(e.height, writeOpsAsInterfaces(sv.Diff())); err != nil {
		e.t.Fatalf("seedUser SyncStateUpdates: %v", err)
	}
	if err := e.manager.ForceFlush(); err != nil {
		e.t.Fatalf("seedUser ForceFlush: %v", err)
	}
}

func (e *blsMigrationEnv) nextNonce(addr string) uint64 {
	n := e.nonces[addr]
	e.nonces[addr] = n + 1
	return n
}

func (e *blsMigrationEnv) buildMinerInfoTx(km *utils.KeyManager, txID, endpoint string, pk, proof []byte) *pb.AnyTx {
	addr := km.GetAddress()
	return &pb.AnyTx{Content: &pb.AnyTx_MinerInfoTx{MinerInfoTx: &pb.MinerInfoTx{
		Base: &pb.BaseMessage{
			TxId: txID, FromAddress: addr, Nonce: e.nextNonce(addr), Fee: "1000", ChainId: e.chainID,
			PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
			}},
		},
		Endpoint:          endpoint,
		Bls12381PublicKey: pk,
		Bls12381Proof:     proof,
	}}}
}

func (e *blsMigrationEnv) buildMinerAddTx(km *utils.KeyManager, txID, amount, endpoint string, withBN256, withBLS12381 bool) *pb.AnyTx {
	e.t.Helper()
	addr := km.GetAddress()
	mtx := &pb.MinerTx{
		Base: &pb.BaseMessage{
			TxId: txID, FromAddress: addr, Nonce: e.nextNonce(addr), Fee: "1000", ChainId: e.chainID,
			PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
			}},
		},
		Op:            pb.OrderOp_ADD,
		Amount:        amount,
		RewardAddress: addr,
		Endpoint:      endpoint,
	}
	if withBN256 {
		bnPub, err := km.BLSPublicKeyBytes()
		if err != nil {
			e.t.Fatal(err)
		}
		mtx.BlsPublicKey = bnPub
		digest, err := MinerRegistrationPoPDigest(mtx)
		if err != nil {
			e.t.Fatalf("MinerRegistrationPoPDigest: %v", err)
		}
		sig, err := km.SignBLS(digest)
		if err != nil {
			e.t.Fatalf("SignBLS: %v", err)
		}
		mtx.BlsProof = sig
	}
	if withBLS12381 {
		mtx.Bls12381PublicKey = km.GetBLS12381PublicKeyBytes()
		pop, err := km.SignBLS12381PoP(e.chainID, addr)
		if err != nil {
			e.t.Fatalf("SignBLS12381PoP: %v", err)
		}
		mtx.Bls12381Proof = pop
	}
	return &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: mtx}}
}

func (e *blsMigrationEnv) commitBlock(proposer string, txs []*pb.AnyTx, sampled, offline, online []uint32) (map[string]*Receipt, error) {
	e.t.Helper()
	nextH := e.height + 1
	preRoot, _ := statedb.ReadFingerprintFromProvider(e.manager)
	blk := &pb.Block{
		BlockHash: fmt.Sprintf("blk-c%d-h%d", e.chainID, nextH),
		Header: &pb.BlockHeader{
			PrevBlockHash:  e.lastBlockHash,
			Height:         nextH,
			Miner:          proposer,
			Timestamp:      int64(1700000000 + nextH*5),
			StateRoot:      preRoot,
			SampledReports: sampled,
			OfflineReports: offline,
			OnlineReports:  online,
		},
		Body: txs,
	}
	if err := e.exec.CommitFinalizedBlock(blk); err != nil {
		return nil, err
	}
	e.height = nextH
	e.lastBlockHash = blk.BlockHash
	return e.exec.TakeCommittedReceipts(blk.BlockHash), nil
}

func (e *blsMigrationEnv) mustCommitBlock(proposer string, txs []*pb.AnyTx, sampled, offline, online []uint32) map[string]*Receipt {
	e.t.Helper()
	receipts, err := e.commitBlock(proposer, txs, sampled, offline, online)
	if err != nil {
		e.t.Fatalf("CommitFinalizedBlock(h=%d) failed: %v", e.height+1, err)
	}
	return receipts
}

func (e *blsMigrationEnv) readAccount(addr string) *pb.Account {
	e.t.Helper()
	raw, err := e.manager.Get(keys.KeyAccount(addr))
	if err != nil {
		e.t.Fatalf("read account %s: %v", addr, err)
	}
	var acct pb.Account
	if err := proto.Unmarshal(raw, &acct); err != nil {
		e.t.Fatalf("unmarshal account %s: %v", addr, err)
	}
	return &acct
}

func (e *blsMigrationEnv) readFBBalance(addr string) *pb.TokenBalance {
	e.t.Helper()
	raw, err := e.manager.Get(keys.KeyBalance(addr, assetid.FB))
	if err != nil {
		e.t.Fatalf("read FB balance %s: %v", addr, err)
	}
	var rec pb.TokenBalanceRecord
	if err := proto.Unmarshal(raw, &rec); err != nil || rec.Balance == nil {
		e.t.Fatalf("unmarshal FB balance %s: %v", addr, err)
	}
	return rec.Balance
}

                                                                                                                          
                                                            
                                                                                                                                                                                  
                                                                                                                            
                                                                                                                                                    
func TestBLS12381OnlineUpgradeEndToEnd(t *testing.T) {
	const (
		chainID  uint64 = 51901
		phaseA   uint64 = 10
		cutover  uint64 = 20
		interval uint64 = 20
	)
	env := newBLSMigrationEnv(t, chainID, phaseA, cutover, interval, 4, false, nil)
	m0, m1, m2, m3 := env.miners[0], env.miners[1], env.miners[2], env.miners[3]
	proposer := m0.GetAddress()

	                                                                                                      
	for env.height < 4 {
		env.mustCommitBlock(proposer, nil, nil, nil, nil)
	}
	m0Pop, err := m0.SignBLS12381PoP(chainID, m0.GetAddress())
	if err != nil {
		t.Fatal(err)
	}
	preInfoTx := env.buildMinerInfoTx(m0, "pre-phaseA-info", "", m0.GetBLS12381PublicKeyBytes(), m0Pop)
	preNewKM := newMinerTestKey(t)
	env.seedUser(preNewKM, 100_000_000_000)
	preAddTx := env.buildMinerAddTx(preNewKM, "pre-phaseA-add", strconv.FormatUint(protocol.MinMinerStakeRaw, 10), "10.0.9.1:6000", true, true)
	preRemoveTx := &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: &pb.MinerTx{
		Base: &pb.BaseMessage{
			TxId: "pre-phaseA-remove", FromAddress: m3.GetAddress(), Nonce: env.nextNonce(m3.GetAddress()), Fee: "1000", ChainId: chainID,
			PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): m3.PublicKeyBytes()}},
		},
		Op: pb.OrderOp_REMOVE, Bls12381PublicKey: m3.GetBLS12381PublicKeyBytes(),
	}}}
	rcs := env.mustCommitBlock(proposer, []*pb.AnyTx{preInfoTx, preAddTx, preRemoveTx}, nil, nil, nil)
	for _, id := range []string{"pre-phaseA-info", "pre-phaseA-add", "pre-phaseA-remove"} {
		if rc := rcs[id]; rc == nil || rc.Status != "FAILED" {
			t.Fatalf("expected %s to FAIL before H_phaseA, got %+v", id, rc)
		}
	}
	if hasCanonicalBLS12381Key(env.readAccount(m0.GetAddress())) {
		t.Fatal("m0 must not have BLS12-381 key before H_phaseA")
	}

	                                          
	for env.height < phaseA-1 {
		env.mustCommitBlock(proposer, nil, nil, nil, nil)
	}

	                                                                                                      
	m0OrigIP := env.readAccount(m0.GetAddress()).Ip
	m0OrigBN := append([]byte(nil), env.readAccount(m0.GetAddress()).PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)]...)
	var bindTxs []*pb.AnyTx
	for i, km := range []*utils.KeyManager{m0, m1, m2} {
		pop, err := km.SignBLS12381PoP(chainID, km.GetAddress())
		if err != nil {
			t.Fatal(err)
		}
		bindTxs = append(bindTxs, env.buildMinerInfoTx(km, fmt.Sprintf("phaseA-bind-%d", i), "", km.GetBLS12381PublicKeyBytes(), pop))
	}
	rcs = env.mustCommitBlock(proposer, bindTxs, nil, nil, nil)
	for i, km := range []*utils.KeyManager{m0, m1, m2} {
		if rc := rcs[fmt.Sprintf("phaseA-bind-%d", i)]; rc == nil || rc.Status != "SUCCEED" {
			t.Fatalf("phaseA bind %d failed: %+v", i, rc)
		}
		acct := env.readAccount(km.GetAddress())
		if !bytes.Equal(acct.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)], km.GetBLS12381PublicKeyBytes()) {
			t.Fatalf("miner %d BLS12-381 key not persisted", i)
		}
		owner, err := env.manager.Get(keys.KeyMinerBLS12381PublicKeyOwner(km.GetBLS12381PublicKeyBytes()))
		if err != nil || string(owner) != km.GetAddress() {
			t.Fatalf("miner %d owner key mismatch: got=%q err=%v", i, string(owner), err)
		}
	}
	m0Acct := env.readAccount(m0.GetAddress())
	if m0Acct.Ip != m0OrigIP {
		t.Fatalf("endpoint==\"\" altered account.Ip: got %q want %q", m0Acct.Ip, m0OrigIP)
	}
	if !bytes.Equal(m0Acct.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)], m0OrigBN) {
		t.Fatal("Phase A binding must preserve legacy BN256 public key")
	}

	                                                                                                                               
	                                            
	wrongDSTDigest := utils.MinerBLS12381PoPDigest(chainID, m3.GetAddress(), m3.PublicKeyBytes(), m3.GetBLS12381PublicKeyBytes())
	wrongDSTProof, err := m3.SignBLS12381(wrongDSTDigest, utils.DSTBLS12381CertChain)
	if err != nil {
		t.Fatal(err)
	}
	wrongChainProof, err := m3.SignBLS12381PoP(chainID+1, m3.GetAddress())
	if err != nil {
		t.Fatal(err)
	}
	                                            
	var infG2 bls12381.G2Affine
	infG2.SetInfinity()
	infBytes := infG2.Bytes()
	                                                                                                                              
	dupDigest := utils.MinerBLS12381PoPDigest(chainID, m3.GetAddress(), m3.PublicKeyBytes(), m0.GetBLS12381PublicKeyBytes())
	dupValidPoP, err := m0.SignBLS12381(dupDigest, utils.DSTBLS12381PoP)
	if err != nil {
		t.Fatal(err)
	}
	                                                                                                                        
	altKM := newMinerTestKey(t)
	overwriteDigest := utils.MinerBLS12381PoPDigest(chainID, m0.GetAddress(), m0.PublicKeyBytes(), altKM.GetBLS12381PublicKeyBytes())
	overwriteValidPoP, err := altKM.SignBLS12381(overwriteDigest, utils.DSTBLS12381PoP)
	if err != nil {
		t.Fatal(err)
	}
	                                                                                    
	newBNOnly := newMinerTestKey(t)
	newBLSOnly := newMinerTestKey(t)
	newDual := newMinerTestKey(t)
	for _, km := range []*utils.KeyManager{newBNOnly, newBLSOnly, newDual} {
		env.seedUser(km, 100_000_000_000)
	}
	stakeStr := strconv.FormatUint(protocol.MinMinerStakeRaw, 10)

	                                                                                                                                                 
	negAndPosTxs := []*pb.AnyTx{
		env.buildMinerInfoTx(m3, "neg-wrong-dst", "", m3.GetBLS12381PublicKeyBytes(), wrongDSTProof),
		env.buildMinerInfoTx(m3, "neg-wrong-chain", "", m3.GetBLS12381PublicKeyBytes(), wrongChainProof),
		env.buildMinerInfoTx(m3, "neg-inf-pk", "", infBytes[:], m0Pop),
		env.buildMinerInfoTx(m3, "neg-dup-owner", "", m0.GetBLS12381PublicKeyBytes(), dupValidPoP),
		env.buildMinerInfoTx(m3, "neg-half-only", "", m3.GetBLS12381PublicKeyBytes(), nil),
		env.buildMinerAddTx(m3, "pos-legacy-topup", stakeStr, "", false, false),
		env.buildMinerInfoTx(m0, "neg-overwrite", "", altKM.GetBLS12381PublicKeyBytes(), overwriteValidPoP),
		env.buildMinerInfoTx(m0, "pos-idempotent", "", m0.GetBLS12381PublicKeyBytes(), m0Pop),
		env.buildMinerAddTx(newBNOnly, "neg-phaseA-bn-only", stakeStr, "10.0.1.1:6000", true, false),
		env.buildMinerAddTx(newBLSOnly, "neg-phaseA-bls-only", stakeStr, "10.0.1.2:6000", false, true),
		env.buildMinerAddTx(newDual, "pos-phaseA-dual", stakeStr, "10.0.1.3:6000", true, true),
	}
	rcs = env.mustCommitBlock(proposer, negAndPosTxs, nil, nil, nil)
	wantErrs := map[string]string{
		"neg-wrong-dst":       "proof-of-possession",
		"neg-wrong-chain":     "proof-of-possession",
		"neg-inf-pk":          "invalid miner BLS12-381 public key",
		"neg-dup-owner":       "already bound to another hot address",
		"neg-overwrite":       "BLS12-381 key is immutable",
		"neg-half-only":       "must be provided together",
		"neg-phaseA-bn-only":  "Phase A miner registration requires BLS12-381",
		"neg-phaseA-bls-only": "incomplete miner identity",
	}
	for id, substr := range wantErrs {
		rc := rcs[id]
		if rc == nil || rc.Status != "FAILED" || !strings.Contains(rc.Error, substr) {
			t.Fatalf("expected %s to FAIL containing %q, got %+v", id, substr, rc)
		}
	}
	if rc := rcs["pos-idempotent"]; rc == nil || rc.Status != "SUCCEED" || rc.WriteCount != 0 {
		t.Fatalf("idempotent MinerInfoTx must SUCCEED with WriteCount=0, got %+v", rc)
	}
	if rc := rcs["pos-phaseA-dual"]; rc == nil || rc.Status != "SUCCEED" {
		t.Fatalf("Phase A dual-key registration failed: %+v", rc)
	}
	if env.livenessTr.GetMinerState(newDual.GetAddress()) != int(liveness.StateProbation) {
		t.Fatalf("newDual expected StateProbation, got %d", env.livenessTr.GetMinerState(newDual.GetAddress()))
	}
	if rc := rcs["pos-legacy-topup"]; rc == nil || rc.Status != "SUCCEED" {
		t.Fatalf("Phase A legacy topup must SUCCEED, got %+v", rc)
	}

	                                                                       
	m3LockedBeforeCut := env.readFBBalance(m3.GetAddress()).MinerLockedBalance
	m3BNBeforeCut := append([]byte(nil), env.readAccount(m3.GetAddress()).PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)]...)

	                                                                         
	for env.height < cutover {
		env.mustCommitBlock(proposer, nil, nil, nil, nil)
	}

	                                    
	                                                                                                                                        
	m3Snap := env.livenessTr.GetMinerSnapshot(m3.GetAddress())
	if m3Snap == nil || m3Snap.State != int(liveness.StateFrozen) || m3Snap.Kicked || m3Snap.TotalSlashed != 0 || m3Snap.ExitHeight != cutover {
		t.Fatalf("unmigrated M3 snapshot mismatch after cutover: %+v", m3Snap)
	}
	m3AcctAfter := env.readAccount(m3.GetAddress())
	if m3AcctAfter.IsMiner {
		t.Fatal("unmigrated M3 account.IsMiner must be false after cutover")
	}
	if !bytes.Equal(m3AcctAfter.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)], m3BNBeforeCut) {
		t.Fatal("unmigrated M3 legacy BN256 public key must be preserved after cutover")
	}
	if gotLocked := env.readFBBalance(m3.GetAddress()).MinerLockedBalance; gotLocked != m3LockedBeforeCut {
		t.Fatalf("unmigrated M3 locked balance changed at cutover (zero-slash violated): got=%s want=%s", gotLocked, m3LockedBeforeCut)
	}
	exitRaw, err := env.manager.Get(keys.KeyMinerExitRecord(m3.GetAddress()))
	if err != nil || len(exitRaw) == 0 {
		t.Fatalf("missing MinerExitRecord for unmigrated M3: err=%v", err)
	}
	var exitRec pb.MinerExitRecord
	if err := proto.Unmarshal(exitRaw, &exitRec); err != nil || exitRec.Kicked || exitRec.ExitHeight != cutover {
		t.Fatalf("unexpected MinerExitRecord for unmigrated M3: %+v err=%v", &exitRec, err)
	}

	                               
	receiptRaw, err := env.manager.Get(keys.KeyBLS12381CutoverReceipt())
	wantReceipt := protocol.BLS12381CutoverReceiptValue(chainID)
	if err != nil || string(receiptRaw) != wantReceipt {
		t.Fatalf("cutover receipt mismatch: got=%q want=%q err=%v", string(receiptRaw), wantReceipt, err)
	}

	                                                                                                      
	voterSnap := env.livenessTr.GetConsensusVoterSnapshotWithWeights()
	if voterSnap == nil || voterSnap.Height != cutover || voterSnap.ActiveCount != 3 {
		t.Fatalf("consensusVoterSnapshot at cutover=%+v want height=%d activeCount=3", voterSnap, cutover)
	}
	svCheck := NewStateViewWithLimitScanOrderedAndBatch(env.manager.Get, env.manager.GetKVs, env.manager.Scan, nil, nil, nil, nil)
	certActive, err := BuildCertificateActiveMinersForAlgo(env.livenessTr, svCheck, pb.SignAlgo_SIGN_ALGO_BLS12381_G2)
	if err != nil || len(certActive) != 3 {
		t.Fatalf("BuildCertificateActiveMinersForAlgo(BLS12381) len=%d err=%v", len(certActive), err)
	}
	for _, m := range certActive {
		if _, err := utils.DecodeCanonicalBLS12381PublicKey(m.PublicKey); err != nil {
			t.Fatalf("active miner %s pubkey not canonical BLS12-381: %v", m.Address, err)
		}
	}

	                                                                                                            
	digest20, ok := env.certTr.GetPendingCertDigest(20)
	if !ok {
		t.Fatal("missing pending cert digest at bridge checkpoint 20")
	}
	badBLS12381At20, err := m0.SignBLS12381(digest20, utils.DSTBLS12381CertChain)
	if err != nil {
		t.Fatal(err)
	}
	var cp20Txs []*pb.AnyTx
	cp20Txs = append(cp20Txs, &pb.AnyTx{Content: &pb.AnyTx_CertSignTx{CertSignTx: &pb.CertSignTx{
		Base:             &pb.BaseMessage{TxId: "cp20-wrong-algo", FromAddress: m0.GetAddress(), Fee: "1000", ChainId: chainID},
		CheckpointHeight: 20, SignerIndex: 0, BlsSignature: badBLS12381At20, CheckpointDigest: digest20,
	}}})
	for i, km := range []*utils.KeyManager{m0, m1, m2} {
		sig, err := km.SignBLS(digest20)
		if err != nil {
			t.Fatal(err)
		}
		cp20Txs = append(cp20Txs, &pb.AnyTx{Content: &pb.AnyTx_CertSignTx{CertSignTx: &pb.CertSignTx{
			Base:             &pb.BaseMessage{TxId: fmt.Sprintf("cp20-bn-%d", i), FromAddress: km.GetAddress(), Fee: "1000", ChainId: chainID},
			CheckpointHeight: 20, SignerIndex: uint32(i), BlsSignature: sig, CheckpointDigest: digest20,
		}}})
	}
	rcs = env.mustCommitBlock(proposer, cp20Txs, nil, nil, nil)
	if rc := rcs["cp20-wrong-algo"]; rc == nil || rc.Status != "FAILED" {
		t.Fatalf("bridge checkpoint 20 must reject BLS12-381 signature, got %+v", rc)
	}
	for i := 0; i < 3; i++ {
		if rc := rcs[fmt.Sprintf("cp20-bn-%d", i)]; rc == nil || rc.Status != "SUCCEED" {
			t.Fatalf("bridge checkpoint 20 BN256 CertSignTx %d failed: %+v", i, rc)
		}
	}
	rawCert20, ok := env.certTr.GetCertificate(20)
	if !ok {
		t.Fatal("bridge V4 certificate 20 was not assembled")
	}
	cert20, err := certchain.ParseCertificate(rawCert20)
	if err != nil || cert20.CommitteeVersion != certchain.CommitteeVersionBLS12381V4 {
		t.Fatalf("unexpected cert20: ver=%d err=%v", cert20.GetCommitteeVersion(), err)
	}

	                                                                                                                                                       
	for env.height < 40 {
		env.mustCommitBlock(proposer, nil, nil, nil, nil)
	}
	digest40, ok := env.certTr.GetPendingCertDigest(40)
	if !ok {
		t.Fatal("missing pending cert digest at pure V4 checkpoint 40")
	}
	crossDSTSig, err := m0.SignBLS12381(digest40, utils.DSTBLS12381PoP)
	if err != nil {
		t.Fatal(err)
	}
	bnSig40, err := m0.SignBLS(digest40)
	if err != nil {
		t.Fatal(err)
	}
	cp40Txs := []*pb.AnyTx{
		{Content: &pb.AnyTx_CertSignTx{CertSignTx: &pb.CertSignTx{
			Base:             &pb.BaseMessage{TxId: "cp40-cross-dst", FromAddress: m0.GetAddress(), Fee: "1000", ChainId: chainID},
			CheckpointHeight: 40, SignerIndex: 0, BlsSignature: crossDSTSig, CheckpointDigest: digest40,
		}}},
		{Content: &pb.AnyTx_CertSignTx{CertSignTx: &pb.CertSignTx{
			Base:             &pb.BaseMessage{TxId: "cp40-bn-reject", FromAddress: m0.GetAddress(), Fee: "1000", ChainId: chainID},
			CheckpointHeight: 40, SignerIndex: 0, BlsSignature: bnSig40, CheckpointDigest: digest40,
		}}},
	}
	for i, km := range []*utils.KeyManager{m0, m1, m2} {
		sig, err := km.SignBLS12381(digest40, utils.DSTBLS12381CertChain)
		if err != nil {
			t.Fatal(err)
		}
		cp40Txs = append(cp40Txs, &pb.AnyTx{Content: &pb.AnyTx_CertSignTx{CertSignTx: &pb.CertSignTx{
			Base:             &pb.BaseMessage{TxId: fmt.Sprintf("cp40-bls12381-%d", i), FromAddress: km.GetAddress(), Fee: "1000", ChainId: chainID},
			CheckpointHeight: 40, SignerIndex: uint32(i), BlsSignature: sig, CheckpointDigest: digest40,
		}}})
	}
	rcs = env.mustCommitBlock(proposer, cp40Txs, nil, nil, nil)
	for _, id := range []string{"cp40-cross-dst", "cp40-bn-reject"} {
		if rc := rcs[id]; rc == nil || rc.Status != "FAILED" {
			t.Fatalf("pure V4 checkpoint 40 must reject %s, got %+v", id, rc)
		}
	}
	for i := 0; i < 3; i++ {
		if rc := rcs[fmt.Sprintf("cp40-bls12381-%d", i)]; rc == nil || rc.Status != "SUCCEED" {
			t.Fatalf("pure V4 checkpoint 40 BLS12-381 CertSignTx %d failed: %+v", i, rc)
		}
	}
	rawCert40, ok := env.certTr.GetCertificate(40)
	if !ok {
		t.Fatal("pure V4 certificate 40 was not assembled")
	}
	cert40, err := certchain.ParseCertificate(rawCert40)
	if err != nil || cert40.CommitteeVersion != certchain.CommitteeVersionBLS12381V4 || len(cert40.AggSig) != utils.BLS12381SignatureSize {
		t.Fatalf("unexpected cert40: ver=%d aggLen=%d err=%v", cert40.GetCommitteeVersion(), len(cert40.GetAggSig()), err)
	}
	gotH, _, err := certchain.VerifyCertChain(env.genesisCert, []*pb.CheckpointCertificate{cert20, cert40}, 0.667, interval)
	if err != nil || gotH != 40 {
		t.Fatalf("VerifyCertChain([20, 40]) failed: h=%d err=%v", gotH, err)
	}
}

                                                                                                              
                                                                                                  
func TestBLS12381CutoverFailClosedOnZeroMigrated(t *testing.T) {
	const (
		chainID uint64 = 51902
		phaseA  uint64 = 5
		cutover uint64 = 10
	)
	env := newBLSMigrationEnv(t, chainID, phaseA, cutover, 10, 4, false, nil)
	proposer := env.miners[0].GetAddress()
	for env.height < cutover-1 {
		env.mustCommitBlock(proposer, nil, nil, nil, nil)
	}
	if _, err := env.commitBlock(proposer, nil, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "0/4 active miners migrated") {
		t.Fatalf("expected fail-closed error on 0 migrated miners, got %v", err)
	}
	if raw, err := env.manager.Get(keys.KeyBLS12381CutoverReceipt()); err == nil && len(raw) > 0 {
		t.Fatalf("aborted cutover must not persist receipt, got %q", string(raw))
	}
	if env.livenessTr.GetActiveCount() != 4 {
		t.Fatalf("aborted cutover corrupted Active count: got %d want 4", env.livenessTr.GetActiveCount())
	}
}

                                                                    
                                                                                                                
                                                                  
                                                                                      
                                                                                                                               
                                                                                              
func TestBLS12381PhaseBProbationGateAndSingleKeyRegistration(t *testing.T) {
	const (
		chainID uint64 = protocol.Local20ChainID                                                 
		phaseA  uint64 = 5
		cutover uint64 = 10
	)
	lcfg := liveness.DefaultConfig()
	lcfg.MinSamples = 3
	lcfg.MinReporters = 3
	lcfg.WindowFloor = 3
	lcfg.WindowCeil = 3
	env := newBLSMigrationEnv(t, chainID, phaseA, cutover, 10, 4, false, &lcfg)
	proposer := env.miners[0].GetAddress()
	stakeStr := strconv.FormatUint(protocol.MinMinerStakeRaw, 10)

	                                                                                                                     
	pNoKey, pOK1, pOK2 := newMinerTestKey(t), newMinerTestKey(t), newMinerTestKey(t)
	for _, km := range []*utils.KeyManager{pNoKey, pOK1, pOK2} {
		env.seedUser(km, 100_000_000_000)
	}
	regTxs := []*pb.AnyTx{
		env.buildMinerAddTx(pNoKey, "prob-reg-0", stakeStr, "10.0.2.1:6000", true, false),
		env.buildMinerAddTx(pOK1, "prob-reg-1", stakeStr, "10.0.2.2:6000", true, false),
		env.buildMinerAddTx(pOK2, "prob-reg-2", stakeStr, "10.0.2.3:6000", true, false),
	}
	rcs := env.mustCommitBlock(proposer, regTxs, nil, nil, nil)
	for _, id := range []string{"prob-reg-0", "prob-reg-1", "prob-reg-2"} {
		if rc := rcs[id]; rc == nil || rc.Status != "SUCCEED" {
			t.Fatalf("%s failed: %+v", id, rc)
		}
	}

	                                                                                                                 
	for env.height < phaseA-1 {
		env.mustCommitBlock(proposer, nil, nil, nil, nil)
	}
	var phaseABinds []*pb.AnyTx
	for i, km := range append(append([]*utils.KeyManager(nil), env.miners...), pOK1, pOK2) {
		pop, err := km.SignBLS12381PoP(chainID, km.GetAddress())
		if err != nil {
			t.Fatal(err)
		}
		phaseABinds = append(phaseABinds, env.buildMinerInfoTx(km, fmt.Sprintf("bind-p-%d", i), "", km.GetBLS12381PublicKeyBytes(), pop))
	}
	env.mustCommitBlock(proposer, phaseABinds, nil, nil, nil)

	                                                                                                                            
	for env.height < cutover-1 {
		env.mustCommitBlock(proposer, nil, nil, nil, nil)
	}
	probTargets := []uint32{4, 5, 6}
	for i := 0; i < 3; i++ {
		env.mustCommitBlock(env.miners[i].GetAddress(), nil, probTargets, nil, probTargets)
	}
	                                                                                                                                          
	if env.livenessTr.GetMinerState(pNoKey.GetAddress()) != int(liveness.StateProbation) {
		t.Fatalf("pNoKey without BLS12-381 must remain Probation, got %d", env.livenessTr.GetMinerState(pNoKey.GetAddress()))
	}
	if !env.livenessTr.IsActive(pOK1.GetAddress()) || !env.livenessTr.IsActive(pOK2.GetAddress()) {
		t.Fatalf("expected pOK1 and pOK2 to promote within Q=2 quota without pNoKey consuming quota")
	}
	_, used, quota := env.livenessTr.GetActivationChurnState()
	if used != 2 || quota != 2 {
		t.Fatalf("churn state=(used=%d, quota=%d) want (2, 2)", used, quota)
	}

	                                                                                                                                                 
	pNoKeyPop, err := pNoKey.SignBLS12381PoP(chainID, pNoKey.GetAddress())
	if err != nil {
		t.Fatal(err)
	}
	phaseBNew := newMinerTestKey(t)
	phaseBMissingBLS := newMinerTestKey(t)
	env.seedUser(phaseBNew, 100_000_000_000)
	env.seedUser(phaseBMissingBLS, 100_000_000_000)
	phaseBTxs := []*pb.AnyTx{
		env.buildMinerInfoTx(pNoKey, "phaseB-bind-pNoKey", "", pNoKey.GetBLS12381PublicKeyBytes(), pNoKeyPop),
		env.buildMinerAddTx(phaseBNew, "phaseB-bls12381-only-reg", stakeStr, "10.0.3.1:6000", false, true),
		env.buildMinerAddTx(phaseBMissingBLS, "phaseB-bn-only-reject", stakeStr, "10.0.3.2:6000", true, false),
		env.buildMinerAddTx(pOK1, "phaseB-topup-no-key", stakeStr, "", false, false),
	}
	rcs = env.mustCommitBlock(proposer, phaseBTxs, nil, nil, nil)
	for _, id := range []string{"phaseB-bind-pNoKey", "phaseB-bls12381-only-reg", "phaseB-topup-no-key"} {
		if rc := rcs[id]; rc == nil || rc.Status != "SUCCEED" {
			t.Fatalf("%s failed in Phase B: %+v", id, rc)
		}
	}
	if rc := rcs["phaseB-bn-only-reject"]; rc == nil || rc.Status != "FAILED" {
		t.Fatalf("Phase B BN256-only registration must FAIL, got %+v", rc)
	}
	newAcct := env.readAccount(phaseBNew.GetAddress())
	if !hasCanonicalBLS12381Key(newAcct) || len(newAcct.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)]) != 0 {
		t.Fatalf("Phase B single-key registration stored unexpected keys: %+v", newAcct.PublicKeys)
	}

	                                                                                                                                     
	for env.height < 19 {
		env.mustCommitBlock(proposer, nil, nil, nil, nil)
	}
	for i := 0; i < 3; i++ {
		env.mustCommitBlock(env.miners[i].GetAddress(), nil, []uint32{4}, nil, []uint32{4})
	}
	if !env.livenessTr.IsActive(pNoKey.GetAddress()) {
		t.Fatalf("pNoKey must promote to Active after binding BLS12-381, got state=%d", env.livenessTr.GetMinerState(pNoKey.GetAddress()))
	}

	                                                                                                                    
	                                                                                                                   
	legacyRejoin := newMinerTestKey(t)
	legacyBN, err := legacyRejoin.BLSPublicKeyBytes()
	if err != nil {
		t.Fatal(err)
	}
	legacyAddr := legacyRejoin.GetAddress()
	env.seedUser(legacyRejoin, 100_000_000_000)
	svSeed := NewStateView(env.manager.Get, env.manager.Scan)
	svSeed.Set(keys.KeyAccount(legacyAddr), mustMarshalProto(t, &pb.Account{
		Address: legacyAddr, IsMiner: false, Ip: "10.0.4.1:6000", RewardAddress: legacyAddr,
		PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): legacyRejoin.PublicKeyBytes(),
			int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2):        legacyBN,
		}},
	}))
	if _, err := env.manager.SyncStateUpdates(env.height, writeOpsAsInterfaces(svSeed.Diff())); err != nil {
		t.Fatal(err)
	}
	if err := env.manager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	rejoinTxs := []*pb.AnyTx{
		env.buildMinerAddTx(legacyRejoin, "phaseB-legacy-rejoin-missing-bls12381", stakeStr, "", false, false),
		env.buildMinerAddTx(legacyRejoin, "phaseB-legacy-rejoin-with-bls12381", stakeStr, "", false, true),
	}
	rcs = env.mustCommitBlock(proposer, rejoinTxs, nil, nil, nil)
	if rc := rcs["phaseB-legacy-rejoin-missing-bls12381"]; rc == nil || rc.Status != "FAILED" || !strings.Contains(rc.Error, "Phase B miner registration requires BLS12-381") {
		t.Fatalf("legacy rejoin without BLS12-381 must FAIL, got %+v", rc)
	}
	if rc := rcs["phaseB-legacy-rejoin-with-bls12381"]; rc == nil || rc.Status != "SUCCEED" {
		t.Fatalf("legacy rejoin with BLS12-381 must SUCCEED, got %+v", rc)
	}
	rejoinedAcct := env.readAccount(legacyAddr)
	if !hasCanonicalBLS12381Key(rejoinedAcct) || !bytes.Equal(rejoinedAcct.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)], legacyBN) {
		t.Fatalf("legacy rejoin must bind BLS12-381 and preserve legacy BN256")
	}
}

                                                                                                 
                                                                                                                    
func TestBLS12381NativeGenesisHeightOneReceipt(t *testing.T) {
	t.Run("native_genesis_succeeds_and_writes_receipt", func(t *testing.T) {
		const chainID uint64 = 51904
		env := newBLSMigrationEnv(t, chainID, 1, 1, 5, 4, true, nil)
		proposer := env.miners[0].GetAddress()
		env.mustCommitBlock(proposer, nil, nil, nil, nil)

		raw, err := env.manager.Get(keys.KeyBLS12381CutoverReceipt())
		want := protocol.BLS12381CutoverReceiptValue(chainID)
		if err != nil || string(raw) != want {
			t.Fatalf("native genesis H=1 receipt=%q want %q err=%v", string(raw), want, err)
		}
		                                                                   
		for env.height < 5 {
			env.mustCommitBlock(proposer, nil, nil, nil, nil)
		}
		digest5, ok := env.certTr.GetPendingCertDigest(5)
		if !ok {
			t.Fatal("missing pending cert digest at native genesis checkpoint 5")
		}
		var txs []*pb.AnyTx
		for i, km := range env.miners[:3] {
			sig, err := km.SignBLS12381(digest5, utils.DSTBLS12381CertChain)
			if err != nil {
				t.Fatal(err)
			}
			txs = append(txs, &pb.AnyTx{Content: &pb.AnyTx_CertSignTx{CertSignTx: &pb.CertSignTx{
				Base:             &pb.BaseMessage{TxId: fmt.Sprintf("gen-cp5-%d", i), FromAddress: km.GetAddress(), Fee: "1000", ChainId: chainID},
				CheckpointHeight: 5, SignerIndex: uint32(i), BlsSignature: sig, CheckpointDigest: digest5,
			}}})
		}
		env.mustCommitBlock(proposer, txs, nil, nil, nil)
		rawCert5, ok := env.certTr.GetCertificate(5)
		if !ok {
			t.Fatal("native genesis checkpoint 5 cert not assembled")
		}
		cert5, err := certchain.ParseCertificate(rawCert5)
		if err != nil {
			t.Fatal(err)
		}
		if gotH, _, err := certchain.VerifyCertChain(env.genesisCert, []*pb.CheckpointCertificate{cert5}, 0.667, 5); err != nil || gotH != 5 {
			t.Fatalf("VerifyCertChain native genesis failed: h=%d err=%v", gotH, err)
		}
	})

	t.Run("native_genesis_rejects_missing_bls12381_key", func(t *testing.T) {
		const chainID uint64 = 51905
		env := newBLSMigrationEnv(t, chainID, 1, 1, 0, 4, false, nil)                                   
		if _, err := env.commitBlock(env.miners[0].GetAddress(), nil, nil, nil, nil); err == nil {
			t.Fatal("native genesis H=1 must fail-closed when active miners lack BLS12-381 keys")
		}
	})

	t.Run("cutover_rejects_conflicting_receipt", func(t *testing.T) {
		const chainID uint64 = 51906
		env := newBLSMigrationEnv(t, chainID, 1, 1, 0, 4, true, nil)
		sv := NewStateView(env.manager.Get, env.manager.Scan)
		sv.Set(keys.KeyBLS12381CutoverReceipt(), []byte("tampered-receipt"))
		if _, err := env.exec.applyBLS12381Cutover(sv, 1); err == nil || !strings.Contains(err.Error(), "conflicting BLS12-381 cutover receipt") {
			t.Fatalf("expected conflicting receipt rejection, got %v", err)
		}
	})
}
