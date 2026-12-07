package consensus

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"dex/assetid"
	"dex/certchain"
	"dex/config"
	"dex/db"
	"dex/interfaces"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/txpool"
	"dex/types"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

func setupBLS12381TestChain(t *testing.T, chainID, phaseA, cutover uint64) {
	t.Helper()
	prevChainID := pb.GetDefaultChainID()
	pb.SetDefaultChainID(chainID)
	restore := protocol.SetBLS12381ScheduleForTest(chainID, phaseA, cutover)
	t.Cleanup(func() {
		restore()
		pb.SetDefaultChainID(prevChainID)
	})
}

func newBLS12381TestMiner(t *testing.T) (*utils.KeyManager, []byte, []byte) {
	t.Helper()
	km := utils.NewKeyManager()
	if err := km.InitKeyRandom(); err != nil {
		t.Fatalf("InitKeyRandom: %v", err)
	}
	bnPub, err := km.BLSPublicKeyBytes()
	if err != nil {
		t.Fatalf("BLSPublicKeyBytes: %v", err)
	}
	bls12381Pub := km.GetBLS12381PublicKeyBytes()
	if len(bls12381Pub) != utils.BLS12381PublicKeySize {
		t.Fatalf("unexpected BLS12-381 pubkey len %d", len(bls12381Pub))
	}
	return km, bnPub, bls12381Pub
}

func buildTestBlockWithAlgo(
	t *testing.T,
	km *utils.KeyManager,
	height uint64,
	parentID string,
	stateRoot []byte,
	useBLS12381 bool,
) *pb.Block {
	t.Helper()
	proposer := km.GetAddress()
	chainID := pb.GetDefaultChainID()
	var (
		vrfOut, vrfProof, pubKey, sig []byte
		err                           error
	)
	if useBLS12381 {
		vrfOut, vrfProof, err = km.GenerateVRFBLS12381(height, 0, parentID, types.NodeID(proposer))
		pubKey = km.GetBLS12381PublicKeyBytes()
	} else {
		vrfOut, vrfProof, err = km.GenerateVRF(height, 0, parentID, types.NodeID(proposer))
		pubKey, err = km.BLSPublicKeyBytes()
	}
	if err != nil {
		t.Fatalf("generate VRF (bls12381=%v) at h=%d: %v", useBLS12381, height, err)
	}
	if len(stateRoot) == 0 {
		stateRoot = bytes.Repeat([]byte{byte(height)}, 32)
	}
	block := &pb.Block{
		Header: &pb.BlockHeader{
			Height:        height,
			PrevBlockHash: parentID,
			StateRoot:     append([]byte(nil), stateRoot...),
			TxsHash:       emptyTxsHash,
			Miner:         keys.KeyNode() + proposer,
			Window:        0,
			VrfProof:      vrfProof,
			VrfOutput:     vrfOut,
			PublicKey:     pubKey,
		},
	}
	converted, err := (&ConsensusAdapter{}).DBBlockToConsensus(block)
	if err != nil {
		t.Fatalf("DBBlockToConsensus: %v", err)
	}
	block.BlockHash = converted.Header.ComputeIDForChain(chainID)
	if useBLS12381 {
		sig, err = km.SignBLS12381([]byte(blockProposerSignatureMessageV2(chainID, block.BlockHash)), utils.DSTBLS12381BlockProposer)
	} else {
		sig, err = km.SignBLS([]byte(blockProposerSignatureMessage(chainID, block.BlockHash)))
	}
	if err != nil {
		t.Fatalf("sign block (bls12381=%v) at h=%d: %v", useBLS12381, height, err)
	}
	block.MinerSignature = sig
	return block
}

func makeDualKeyMinerState(t *testing.T, km *utils.KeyManager, includeBN256, includeBLS12381 bool) proposalValidationState {
	t.Helper()
	proposer := km.GetAddress()
	pubKeys := map[int32][]byte{}
	if includeBN256 {
		pubKeys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)] = proposalValidationBLSKey(t, km)
	}
	if includeBLS12381 {
		pubKeys[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)] = km.GetBLS12381PublicKeyBytes()
	}
	state := proposalValidationState{}
	proposalValidationPutProto(t, state, keys.KeyAccount(proposer), &pb.Account{
		Address:    proposer,
		Index:      3,
		IsMiner:    true,
		PublicKeys: &pb.PublicKeys{Keys: pubKeys},
	})
	rawLiveness, err := json.Marshal(&liveness.MinerInfo{
		Index:   3,
		Address: proposer,
		State:   liveness.StateActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	state[keys.KeyLivenessMiner(3)] = rawLiveness
	return state
}

func newMigrationProposerHarness(t *testing.T, km *utils.KeyManager) (*RealBlockProposer, *db.Manager) {
	t.Helper()
	logger := logs.NewNodeLogger("bls12381-proposer-test", 100)
	dbm, err := db.NewManager(filepath.Join(t.TempDir(), "db"), logger)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	dbm.InitWriteQueue(100, time.Millisecond)
	t.Cleanup(func() { dbm.Close() })
	pool, err := txpool.NewTxPool(dbm, &mockTxValidator{}, "bls12381-proposer-test", logger)
	if err != nil {
		t.Fatalf("NewTxPool: %v", err)
	}
	winCfg := config.WindowConfig{
		Enabled: true,
		Stages:  []config.WindowStage{{Probability: 1.0}},
	}
	return &RealBlockProposer{
		maxBlocksPerHeight:  2,
		targetTxsPerBlock:   100,
		maxTxsPerBlock:      100,
		maxTxsLimitPerBlock: 100,
		pool:                pool,
		dbManager:           dbm,
		vrfProvider:         utils.NewVRFProvider(),
		windowConfig:        winCfg,
		livenessTracker:     verifiedParticipantTrackerForTest(),
		keyMgr:              km,
		selfAddress:         km.GetAddress(),
	}, dbm
}

                                                                                                    
                                                                                                                               
func TestBLS12381OnlineUpgradeBoundaryProposeAndValidate(t *testing.T) {
	const (
		chainID = uint64(88120)
		phaseA  = uint64(10)
		cutover = uint64(20)
	)
	setupBLS12381TestChain(t, chainID, phaseA, cutover)

	km, bnPub, bls12381Pub := newBLS12381TestMiner(t)
	proposerAddr := km.GetAddress()
	proposer, _ := newMigrationProposerHarness(t, km)
	state := makeDualKeyMinerState(t, km, true, true)
	winCfg := config.WindowConfig{Enabled: true, Stages: []config.WindowStage{{Probability: 1.0}}}

	for _, tc := range []struct {
		height          uint64
		wantBLS12381    bool
		wantPubKeySize  int
		wantVRFProofLen int
		wantSigLen      int
	}{
		{height: 19, wantBLS12381: false, wantPubKeySize: utils.BLSPublicKeySize, wantVRFProofLen: utils.VRFProofSize, wantSigLen: utils.BLSSignatureSize},
		{height: 20, wantBLS12381: false, wantPubKeySize: utils.BLSPublicKeySize, wantVRFProofLen: utils.VRFProofSize, wantSigLen: utils.BLSSignatureSize},
		{height: 21, wantBLS12381: true, wantPubKeySize: utils.BLS12381PublicKeySize, wantVRFProofLen: utils.VRFBLS12381ProofSize, wantSigLen: utils.BLS12381SignatureSize},
	} {
		t.Run(fmt.Sprintf("height_%d", tc.height), func(t *testing.T) {
			parentID := fmt.Sprintf("parent-%d", tc.height-1)
			if !proposer.ShouldPropose(types.NodeID(proposerAddr), 0, 0, int(tc.height-1), int(tc.height), time.Now(), parentID) {
				t.Fatalf("ShouldPropose unexpectedly returned false at height %d", tc.height)
			}
			proposed, err := proposer.ProposeBlock(parentID, tc.height, types.NodeID(proposerAddr), 0)
			if err != nil || proposed == nil {
				t.Fatalf("ProposeBlock(%d) failed: block=%v err=%v", tc.height, proposed, err)
			}
			t.Cleanup(func() { RemoveCachedBlock(proposed.ID) })

			if len(proposed.Header.PublicKey) != tc.wantPubKeySize {
				t.Fatalf("h=%d pubkey len=%d, want %d", tc.height, len(proposed.Header.PublicKey), tc.wantPubKeySize)
			}
			if len(proposed.Header.VRFProof) != tc.wantVRFProofLen {
				t.Fatalf("h=%d VRF proof len=%d, want %d", tc.height, len(proposed.Header.VRFProof), tc.wantVRFProofLen)
			}
			if len(proposed.MinerSignature) != tc.wantSigLen {
				t.Fatalf("h=%d proposer sig len=%d, want %d", tc.height, len(proposed.MinerSignature), tc.wantSigLen)
			}
			wantPub := bnPub
			if tc.wantBLS12381 {
				wantPub = bls12381Pub
			}
			if !bytes.Equal(proposed.Header.PublicKey, wantPub) {
				t.Fatalf("h=%d header public key mismatch", tc.height)
			}

			                                                                            
			est := estimateBlockBaseSize(proposed.Header, chainID, tc.wantBLS12381)
			if est != len(proposed.CanonicalPayload) {
				t.Fatalf("h=%d estimateBlockBaseSize=%d != canonical payload=%d", tc.height, est, len(proposed.CanonicalPayload))
			}

			cached, ok := GetCachedBlock(proposed.ID)
			if !ok {
				t.Fatalf("h=%d proposed block missing from cache", tc.height)
			}
			if err := validateBlockProposerSignature(cached); err != nil {
				t.Fatalf("h=%d valid proposed block rejected by validateBlockProposerSignature: %v", tc.height, err)
			}
			if err := validateProposerVRF(state, winCfg, proposed, true); err != nil {
				t.Fatalf("h=%d valid proposed block rejected by validateProposerVRF: %v", tc.height, err)
			}

			                                                                                                     
			wrongAlgoPB := buildTestBlockWithAlgo(t, km, tc.height, parentID, nil, !tc.wantBLS12381)
			if err := validateBlockProposerSignature(wrongAlgoPB); err == nil {
				t.Fatalf("h=%d accepted wrong-algorithm proposer signature (bls12381=%v)", tc.height, !tc.wantBLS12381)
			}
			wrongConsensus, err := (&ConsensusAdapter{}).DBBlockToConsensus(wrongAlgoPB)
			if err != nil {
				t.Fatal(err)
			}
			if err := validateProposerVRF(state, winCfg, wrongConsensus, true); err == nil {
				t.Fatalf("h=%d accepted wrong-algorithm VRF/public key (bls12381=%v)", tc.height, !tc.wantBLS12381)
			}
		})
	}

	                                                                                                          
	h21 := buildTestBlockWithAlgo(t, km, 21, "parent-20", nil, true)
	mixedSig := proto.Clone(h21).(*pb.Block)
	bnSig, err := km.SignBLS([]byte(blockProposerSignatureMessageV2(chainID, h21.BlockHash)))
	if err != nil {
		t.Fatal(err)
	}
	mixedSig.MinerSignature = bnSig
	if err := validateBlockProposerSignature(mixedSig); err == nil {
		t.Fatal("H=21 accepted 96B BLS12-381 pubkey paired with 64B BN256 signature")
	}

	bnOut, bnProof, err := km.GenerateVRF(21, 0, "parent-20", types.NodeID(proposerAddr))
	if err != nil {
		t.Fatal(err)
	}
	mixedVRF, err := (&ConsensusAdapter{}).DBBlockToConsensus(h21)
	if err != nil {
		t.Fatal(err)
	}
	mixedVRF.Header.VRFProof = bnProof
	mixedVRF.Header.VRFOutput = bnOut
	if err := validateProposerVRF(state, winCfg, mixedVRF, true); err == nil {
		t.Fatal("H=21 accepted 96B BLS12-381 pubkey paired with 64B BN256 VRF proof")
	}
}

                                                                                
                                                                                                                               
func TestBLS12381RejectsCrossDSTForgery(t *testing.T) {
	const (
		chainID = uint64(88121)
		phaseA  = uint64(10)
		cutover = uint64(20)
		height  = uint64(21)
	)
	setupBLS12381TestChain(t, chainID, phaseA, cutover)

	km, _, _ := newBLS12381TestMiner(t)
	proposerAddr := km.GetAddress()
	state := makeDualKeyMinerState(t, km, true, true)
	winCfg := config.WindowConfig{Enabled: true, Stages: []config.WindowStage{{Probability: 1.0}}}

	valid := buildTestBlockWithAlgo(t, km, height, "parent-20", nil, true)
	if err := validateBlockProposerSignature(valid); err != nil {
		t.Fatalf("valid H=21 block rejected: %v", err)
	}

	msgProposer := []byte(blockProposerSignatureMessageV2(chainID, valid.BlockHash))
	for _, tc := range []struct {
		name string
		dst  []byte
	}{
		{name: "VRF_DST", dst: utils.DSTBLS12381VRF},
		{name: "PoP_DST", dst: utils.DSTBLS12381PoP},
		{name: "CertChain_DST", dst: utils.DSTBLS12381CertChain},
	} {
		forgedSig, err := km.SignBLS12381(msgProposer, tc.dst)
		if err != nil {
			t.Fatalf("sign with %s: %v", tc.name, err)
		}
		forged := proto.Clone(valid).(*pb.Block)
		forged.MinerSignature = forgedSig
		if err := validateBlockProposerSignature(forged); err == nil {
			t.Fatalf("MinerSignature accepted cross-DST signature forged with %s", tc.name)
		}
	}

	vrfInput, err := utils.ConstructVRFInputV2(chainID, height, 0, "parent-20", types.NodeID(proposerAddr))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		dst  []byte
	}{
		{name: "BlockProposer_DST", dst: utils.DSTBLS12381BlockProposer},
		{name: "PoP_DST", dst: utils.DSTBLS12381PoP},
		{name: "CertChain_DST", dst: utils.DSTBLS12381CertChain},
	} {
		forgedProof, err := km.SignBLS12381(vrfInput, tc.dst)
		if err != nil {
			t.Fatalf("sign VRF input with %s: %v", tc.name, err)
		}
		h := sha256.New()
		_, _ = h.Write([]byte("dex/vrf-output/v2\x00"))
		_, _ = h.Write(forgedProof)
		forgedOut := h.Sum(nil)

		forgedBlock, err := (&ConsensusAdapter{}).DBBlockToConsensus(valid)
		if err != nil {
			t.Fatal(err)
		}
		forgedBlock.Header.VRFProof = forgedProof
		forgedBlock.Header.VRFOutput = forgedOut
		if err := validateProposerVRF(state, winCfg, forgedBlock, true); err == nil {
			t.Fatalf("VRF verification accepted cross-DST proof forged with %s", tc.name)
		}
	}
}

                                                                                                                
                                                                                                                                                 
func TestBLS12381FutureBlockPrevalidationAcrossCutover(t *testing.T) {
	const (
		chainID = uint64(88122)
		phaseA  = uint64(10)
		cutover = uint64(20)
	)
	setupBLS12381TestChain(t, chainID, phaseA, cutover)

	km, bnPub, bls12381Pub := newBLS12381TestMiner(t)
	proposerAddr := km.GetAddress()

	cfg := config.DefaultConfig()
	cfg.Window = config.WindowConfig{Enabled: true, Stages: []config.WindowStage{{Probability: 1.0}}}
	logger := logs.NewNodeLogger("bls12381-future-test", 100)
	dbm, err := db.NewManagerWithConfig(t.TempDir(), logger, cfg)
	if err != nil {
		t.Fatal(err)
	}
	dbm.InitWriteQueue(128, time.Millisecond)
	t.Cleanup(func() { dbm.Close() })

	                                                                                                     
	accountRaw, err := proto.Marshal(&pb.Account{
		Address: proposerAddr,
		Index:   0,
		IsMiner: true,
		PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2): bnPub,
			int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2):  bls12381Pub,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	livenessRaw, err := json.Marshal(&liveness.MinerInfo{
		Index:   0,
		Address: proposerAddr,
		State:   liveness.StateActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dbm.SyncFinalizedStateUpdatesForBlock(19, "block-19", []interface{}{
		certifiedAnchorRecoveryWriteOp{key: keys.KeyAccount(proposerAddr), value: accountRaw},
		certifiedAnchorRecoveryWriteOp{key: keys.KeyLivenessMiner(0), value: livenessRaw},
	}, false); err != nil {
		t.Fatal(err)
	}

	store := NewRealBlockStore(types.NodeID("validator-node"), dbm, nil, cfg).(*RealBlockStore)
	t.Cleanup(func() { store.Stop() })

	stateRoot19 := dbm.GetStateFingerprint()
	b19PB := buildTestBlockWithAlgo(t, km, 19, "block-18", stateRoot19, false)
	b19, err := (&ConsensusAdapter{}).DBBlockToConsensus(b19PB)
	if err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	store.blockCache[b19.ID] = b19
	store.heightIndex[19] = []*types.Block{b19}
	store.finalizedBlocks[19] = b19
	store.lastAccepted = b19
	store.lastAcceptedHeight = 19
	store.maxHeight = 19
	store.mu.Unlock()
	prevAccepted := blockCacheAcceptedHeight.Load()
	SetBlockCacheAcceptedHeight(19)
	t.Cleanup(func() { SetBlockCacheAcceptedHeight(prevAccepted) })

	b20BN := buildTestBlockWithAlgo(t, km, 20, b19.ID, stateRoot19, false)
	b20BLS := buildTestBlockWithAlgo(t, km, 20, b19.ID, stateRoot19, true)
	b21BLS := buildTestBlockWithAlgo(t, km, 21, b20BN.BlockHash, stateRoot19, true)
	b21BN := buildTestBlockWithAlgo(t, km, 21, b20BN.BlockHash, stateRoot19, false)
	t.Cleanup(func() {
		clearCachedBlockForTest(b20BN.BlockHash)
		clearCachedBlockForTest(b20BLS.BlockHash)
		clearCachedBlockForTest(b21BLS.BlockHash)
		clearCachedBlockForTest(b21BN.BlockHash)
	})

	                                                                                                                                              
	if err := validateBlockProposerSignature(b21BLS); err != nil {
		t.Fatalf("stateless validateBlockProposerSignature rejected future H=21 BLS12-381 block: %v", err)
	}
	if err := validateBlockProposerSignature(b21BN); err == nil {
		t.Fatal("stateless validateBlockProposerSignature accepted future H=21 BN256 downgrade block")
	}

	toCandidate := func(pbBlock *pb.Block) *types.Block {
		t.Helper()
		blk, convErr := (&ConsensusAdapter{}).DBBlockToConsensus(pbBlock)
		if convErr != nil {
			t.Fatal(convErr)
		}
		raw, marshalErr := proto.Marshal(pbBlock)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		blk.CanonicalPayload = raw
		return blk
	}

	if err := store.PrevalidateDeferredLiveBlock(toCandidate(b21BLS), 19); err != nil {
		t.Fatalf("PrevalidateDeferredLiveBlock rejected valid future H=21 BLS12-381 block: %v", err)
	}
	if err := store.PrevalidateDeferredLiveBlock(toCandidate(b21BN), 19); err == nil {
		t.Fatal("PrevalidateDeferredLiveBlock accepted future H=21 BN256 downgrade block")
	}

	                                                                                                                                                                                                           
	if added, err := store.Add(toCandidate(b21BLS)); added || !isMissingParentBlockError(err) {
		t.Fatalf("future H=21 BLS12-381 before H=20: added=%v err=%v, want missing-parent orphan", added, err)
	}
	if added, err := store.Add(toCandidate(b20BLS)); added || err == nil {
		t.Fatalf("Cutover H=20 BLS12-381 block unexpectedly accepted: added=%v err=%v", added, err)
	}
	if added, err := store.Add(toCandidate(b20BN)); !added || err != nil {
		t.Fatalf("Cutover H=20 BN256 block rejected by RealBlockStore.Add: added=%v err=%v", added, err)
	}
	if added, err := store.Add(toCandidate(b21BN)); added || err == nil {
		t.Fatalf("Post-cutover H=21 BN256 downgrade block unexpectedly accepted: added=%v err=%v", added, err)
	}
	if added, err := store.Add(toCandidate(b21BLS)); !added || err != nil {
		t.Fatalf("Post-cutover H=21 BLS12-381 block rejected by RealBlockStore.Add: added=%v err=%v", added, err)
	}
}

                                                                                                   
                                                                                                                      
func TestBLS12381NativeGenesisAtHeightOne(t *testing.T) {
	const chainID = uint64(88123)
	setupBLS12381TestChain(t, chainID, 1, 1)

	km, _, bls12381Pub := newBLS12381TestMiner(t)
	proposerAddr := km.GetAddress()
	proposer, _ := newMigrationProposerHarness(t, km)
	winCfg := config.WindowConfig{Enabled: true, Stages: []config.WindowStage{{Probability: 1.0}}}

	if !proposer.ShouldPropose(types.NodeID(proposerAddr), 0, 0, 0, 1, time.Now(), "genesis") {
		t.Fatal("ShouldPropose returned false at native BLS12-381 genesis height 1")
	}
	proposed, err := proposer.ProposeBlock("genesis", 1, types.NodeID(proposerAddr), 0)
	if err != nil || proposed == nil {
		t.Fatalf("ProposeBlock(1) failed: block=%v err=%v", proposed, err)
	}
	t.Cleanup(func() { RemoveCachedBlock(proposed.ID) })

	if len(proposed.Header.PublicKey) != utils.BLS12381PublicKeySize || !bytes.Equal(proposed.Header.PublicKey, bls12381Pub) {
		t.Fatalf("H=1 pubkey len=%d, want %d BLS12-381 key", len(proposed.Header.PublicKey), utils.BLS12381PublicKeySize)
	}
	if len(proposed.Header.VRFProof) != utils.VRFBLS12381ProofSize {
		t.Fatalf("H=1 VRF proof len=%d, want %d", len(proposed.Header.VRFProof), utils.VRFBLS12381ProofSize)
	}
	if len(proposed.MinerSignature) != utils.BLS12381SignatureSize {
		t.Fatalf("H=1 proposer sig len=%d, want %d", len(proposed.MinerSignature), utils.BLS12381SignatureSize)
	}

	cached, ok := GetCachedBlock(proposed.ID)
	if !ok {
		t.Fatal("H=1 proposed block missing from cache")
	}
	if err := validateBlockProposerSignature(cached); err != nil {
		t.Fatalf("H=1 native BLS12-381 signature rejected: %v", err)
	}

	                                                                    
	nativeOnlyState := makeDualKeyMinerState(t, km, false, true)
	if err := validateProposerVRF(nativeOnlyState, winCfg, proposed, true); err != nil {
		t.Fatalf("H=1 native BLS12-381 VRF rejected: %v", err)
	}

	                                                                              
	dualState := makeDualKeyMinerState(t, km, true, true)
	bnBlock := buildTestBlockWithAlgo(t, km, 1, "genesis", nil, false)
	if err := validateBlockProposerSignature(bnBlock); err == nil {
		t.Fatal("native BLS12-381 H=1 accepted BN256 proposer signature")
	}
	bnConsensus, err := (&ConsensusAdapter{}).DBBlockToConsensus(bnBlock)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateProposerVRF(dualState, winCfg, bnConsensus, true); err == nil {
		t.Fatal("native BLS12-381 H=1 accepted BN256 VRF")
	}
}

type migrationSyncMiner struct {
	index       uint32
	km          *utils.KeyManager
	bnPub       []byte
	bls12381Pub []byte
	weight      uint64
}

func writeSnapshotMinerStateForAnchor(
	t *testing.T,
	dbm *db.Manager,
	anchorHeight uint64,
	anchorBlockID string,
	miners []migrationSyncMiner,
	includeBLS12381 bool,
) []byte {
	t.Helper()
	ops := make([]interface{}, 0, len(miners)*3+2)
	for _, m := range miners {
		addr := m.km.GetAddress()
		pubKeys := map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2): append([]byte(nil), m.bnPub...),
		}
		if includeBLS12381 {
			pubKeys[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)] = append([]byte(nil), m.bls12381Pub...)
		}
		accRaw, err := (proto.MarshalOptions{Deterministic: true}).Marshal(&pb.Account{
			Address:    addr,
			Index:      uint64(m.index),
			IsMiner:    true,
			PublicKeys: &pb.PublicKeys{Keys: pubKeys},
		})
		if err != nil {
			t.Fatal(err)
		}
		stakeVal := protocol.MinMinerStakeRaw * m.weight
		stake := fmt.Sprintf("%d", stakeVal)
		balRaw, err := (proto.MarshalOptions{Deterministic: true}).Marshal(&pb.TokenBalanceRecord{
			Address: addr,
			Token:   assetid.FB,
			Balance: &pb.TokenBalance{MinerLockedBalance: stake},
		})
		if err != nil {
			t.Fatal(err)
		}
		liveRaw, err := json.Marshal(&liveness.MinerInfo{
			Index:        m.index,
			Address:      addr,
			State:        liveness.StateActive,
			Stake:        stakeVal,
			MaturedStake: stakeVal,
		})
		if err != nil {
			t.Fatal(err)
		}
		ops = append(ops,
			certifiedAnchorRecoveryWriteOp{key: keys.KeyAccount(addr), value: accRaw},
			certifiedAnchorRecoveryWriteOp{key: keys.KeyBalance(addr, assetid.FB), value: balRaw},
			certifiedAnchorRecoveryWriteOp{key: keys.KeyLivenessMiner(m.index), value: liveRaw},
		)
	}
	globalRaw, err := json.Marshal(&liveness.GlobalInfo{
		NextIndex:           uint32(len(miners)),
		ActiveCount:         len(miners),
		WindowSize:          100,
		LastProcessedHeight: anchorHeight,
	})
	if err != nil {
		t.Fatal(err)
	}
	ops = append(ops,
		certifiedAnchorRecoveryWriteOp{key: keys.KeyLivenessGlobal(), value: globalRaw},
		certifiedAnchorRecoveryWriteOp{key: keys.KeyBlockHashByHeight(anchorHeight), value: []byte(anchorBlockID)},
	)
	if _, err := dbm.SyncFinalizedStateUpdatesForBlock(anchorHeight, anchorBlockID, ops, false); err != nil {
		t.Fatalf("SyncFinalizedStateUpdatesForBlock(%d): %v", anchorHeight, err)
	}
	return dbm.GetStateFingerprint()
}

                                                                                                     
                                                                                                       
                                                                                                                                            
func TestBLS12381CrossBoundaryDeepSyncAndAnchorValidation(t *testing.T) {
	const (
		chainID  = uint64(88124)
		interval = uint64(10)
		phaseA   = uint64(10)
		cutover  = uint64(20)
	)
	setupBLS12381TestChain(t, chainID, phaseA, cutover)

	miners := make([]migrationSyncMiner, 3)
	genesisSnapshots := make([]certchain.MinerSnapshot, 3)
	activeBN := make([]interfaces.CertMinerSnapshot, 3)
	activeBLS12381 := make([]interfaces.CertMinerSnapshot, 3)
	for i := range miners {
		km, bnPub, bls12381Pub := newBLS12381TestMiner(t)
		miners[i] = migrationSyncMiner{
			index:       uint32(i),
			km:          km,
			bnPub:       bnPub,
			bls12381Pub: bls12381Pub,
			weight:      2,
		}
		genesisSnapshots[i] = certchain.MinerSnapshot{
			Index:           uint32(i),
			Address:         km.GetAddress(),
			PubKey:          bnPub,
			EffectiveWeight: 2,
		}
		activeBN[i] = interfaces.CertMinerSnapshot{
			Index:           uint32(i),
			Address:         km.GetAddress(),
			PublicKey:       bnPub,
			EffectiveWeight: 2,
		}
		activeBLS12381[i] = interfaces.CertMinerSnapshot{
			Index:           uint32(i),
			Address:         km.GetAddress(),
			PublicKey:       bls12381Pub,
			EffectiveWeight: 2,
		}
	}

	signCertAtHeight := func(tb *testing.T, tr *certchain.Tracker, h uint64, flush func() error) []byte {
		tb.Helper()
		digest, ok := tr.GetPendingCertDigest(h)
		if !ok {
			tb.Fatalf("missing pending cert digest at height %d", h)
		}
		useBLS12381 := protocol.CertSignerSignAlgo(chainID, h) == pb.SignAlgo_SIGN_ALGO_BLS12381_G2
		for _, m := range miners {
			var (
				sig []byte
				err error
			)
			if useBLS12381 {
				sig, err = m.km.SignBLS12381(digest, utils.DSTBLS12381CertChain)
			} else {
				sig, err = m.km.SignBLS(digest)
			}
			if err != nil {
				tb.Fatalf("sign cert h=%d (bls12381=%v): %v", h, useBLS12381, err)
			}
			if err := tr.ProcessCertSign(h, m.km.GetAddress(), sig, digest); err != nil {
				tb.Fatalf("ProcessCertSign h=%d: %v", h, err)
			}
		}
		if flush != nil {
			if err := flush(); err != nil {
				tb.Fatalf("flush assembled cert h=%d: %v", h, err)
			}
		}
		raw, ok := tr.GetCertificate(h)
		if !ok || len(raw) == 0 {
			tb.Fatalf("certificate %d was not assembled", h)
		}
		return raw
	}

	                                                                                                                  
	anchorHeights := []uint64{10, 20, 30}
	anchorBlocks := make(map[uint64]*pb.Block, 3)
	anchorStateRoots := make(map[uint64][]byte, 3)

	for _, h := range anchorHeights {
		useBLS12381Block := protocol.BLS12381BlockCryptoActive(chainID, h)
		anchor := buildTestBlockWithAlgo(t, miners[0].km, h, fmt.Sprintf("parent-%d", h-1), bytes.Repeat([]byte{byte(h)}, 32), useBLS12381Block)
		anchorBlocks[h] = anchor

		                                                                                                                
		tmpDB, err := db.NewManager(filepath.Join(t.TempDir(), fmt.Sprintf("root-%d", h)), logs.NewNodeLogger("root-gen", 0))
		if err != nil {
			t.Fatal(err)
		}
		anchorStateRoots[h] = writeSnapshotMinerStateForAnchor(t, tmpDB, h, anchor.BlockHash, miners, true)
		tmpDB.Close()
	}

	                                                                                              
	remoteStore := newCertOverlapTestStore()
	remoteTracker := certchain.NewTracker(certchain.Config{CheckpointInterval: interval, Quorum: 0.667})
	remoteTracker.SetStore(remoteStore)
	if err := remoteTracker.UpdateMinerSet(genesisSnapshots); err != nil {
		t.Fatalf("remote UpdateMinerSet: %v", err)
	}

	rawCertByHeight := make(map[uint64][]byte, 3)
	certByHeight := make(map[uint64]*pb.CheckpointCertificate, 3)
	for _, h := range anchorHeights {
		activeSet := activeBN
		if protocol.CertNextSetSignAlgo(chainID, h) == pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
			activeSet = activeBLS12381
		}
		remoteTracker.OnCheckpointExecuted(h, []byte(anchorBlocks[h].BlockHash), anchorStateRoots[h], activeSet)
		raw := signCertAtHeight(t, remoteTracker, h, nil)
		parsed, err := certchain.ParseCertificate(raw)
		if err != nil {
			t.Fatal(err)
		}
		rawCertByHeight[h] = raw
		certByHeight[h] = parsed
	}

	                                                                               
	allCerts := []*pb.CheckpointCertificate{certByHeight[10], certByHeight[20], certByHeight[30]}
	verifiedH, verifiedRoot, err := certchain.VerifyCertChain(remoteTracker.GetGenesisMinerSet(), allCerts, 0.667, interval)
	if err != nil {
		t.Fatalf("VerifyCertChain across cutover failed: %v", err)
	}
	if verifiedH != 30 || !bytes.Equal(verifiedRoot, anchorStateRoots[30]) {
		t.Fatalf("VerifyCertChain=(%d,%x), want (30,%x)", verifiedH, verifiedRoot, anchorStateRoots[30])
	}

	                                                                                       
	for idx, anchorH := range anchorHeights {
		t.Run(fmt.Sprintf("anchor_height_%d", anchorH), func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.Window = config.WindowConfig{Enabled: true, Stages: []config.WindowStage{{Probability: 1.0}}}
			logger := logs.NewNodeLogger(fmt.Sprintf("deep-sync-%d", anchorH), 100)
			dbm, err := db.NewManagerWithConfig(t.TempDir(), logger, cfg)
			if err != nil {
				t.Fatal(err)
			}
			dbm.InitWriteQueue(128, time.Millisecond)
			t.Cleanup(func() { dbm.Close() })

			store := NewRealBlockStore(types.NodeID("sync-node"), dbm, nil, cfg).(*RealBlockStore)
			t.Cleanup(func() { store.Stop() })

			                                                                         
			lt := liveness.NewTracker(liveness.DefaultConfig())
			lt.SetStore(dbm)
			tr := certchain.NewTracker(certchain.Config{CheckpointInterval: interval, Quorum: 0.667})
			tr.SetStore(dbm)
			if err := tr.UpdateMinerSet(genesisSnapshots); err != nil {
				t.Fatalf("local UpdateMinerSet: %v", err)
			}
			exec := store.GetExecutor()
			exec.LivenessTracker = lt
			exec.CertChainTracker = tr

			sm := NewSyncManager(
				types.NodeID("sync-node"),
				&frontierCoreTestTransport{},
				store,
				&SyncConfig{},
				nil,
				nil,
				logger,
			)

			                                                            
			prefixRaw := make([][]byte, 0, idx+1)
			for j := 0; j <= idx; j++ {
				prefixRaw = append(prefixRaw, rawCertByHeight[anchorHeights[j]])
			}
			dlResult, err := certchain.DownloadAndVerify(
				[]certchain.CertFetcher{func(uint64, uint64, uint64) ([][]byte, error) { return prefixRaw, nil }},
				tr.GetGenesisMinerSet(),
				anchorH,
				interval,
				0.667,
			)
			if err != nil {
				t.Fatalf("DownloadAndVerify(anchor=%d) failed: %v", anchorH, err)
			}
			certBlockHash, err := sm.installVerifiedCertificateChain(tr, 0, dbm, dlResult, dbm.ForceFlushHot)
			if err != nil {
				t.Fatalf("installVerifiedCertificateChain(anchor=%d) failed: %v", anchorH, err)
			}

			anchor := anchorBlocks[anchorH]
			if certBlockHash != anchor.BlockHash {
				t.Fatalf("certBlockHash=%q, want %q", certBlockHash, anchor.BlockHash)
			}
			t.Cleanup(func() { clearCachedBlockForTest(anchor.BlockHash) })

			                                                                     
			if err := validateBlockProposerSignature(anchor); err != nil {
				t.Fatalf("anchor %d validateBlockProposerSignature failed: %v", anchorH, err)
			}
			wrongAlgoAnchor := buildTestBlockWithAlgo(t, miners[0].km, anchorH, anchor.Header.PrevBlockHash, anchor.Header.StateRoot, !protocol.BLS12381BlockCryptoActive(chainID, anchorH))
			if err := validateBlockProposerSignature(wrongAlgoAnchor); err == nil {
				t.Fatalf("anchor %d accepted wrong-algorithm block signature", anchorH)
			}

			                                                                                                                                        
			if err := store.prepareCertifiedAnchorRecovery(0, anchorH, anchor.BlockHash, anchorStateRoots[anchorH], anchor); err != nil {
				t.Fatalf("prepareCertifiedAnchorRecovery(%d): %v", anchorH, err)
			}
			installedRoot := writeSnapshotMinerStateForAnchor(t, dbm, anchorH, anchor.BlockHash, miners, true)
			if !bytes.Equal(installedRoot, anchorStateRoots[anchorH]) {
				t.Fatalf("installed snapshot root mismatch at height %d", anchorH)
			}

			                                                                       
			wrongAnchorConsensus, err := (&ConsensusAdapter{}).DBBlockToConsensus(wrongAlgoAnchor)
			if err != nil {
				t.Fatal(err)
			}
			if err := validateProposerVRF(dbm, cfg.Window, wrongAnchorConsensus, false); err == nil {
				t.Fatalf("anchor %d accepted wrong-algorithm VRF against installed snapshot", anchorH)
			}

			                                                                                                  
			prevAccepted := blockCacheAcceptedHeight.Load()
			t.Cleanup(func() { SetBlockCacheAcceptedHeight(prevAccepted) })
			if ok := sm.fastForwardAfterStateSync(anchorH, anchorStateRoots[anchorH], certBlockHash, anchor); !ok {
				t.Fatalf("fastForwardAfterStateSync failed at anchor height %d", anchorH)
			}
			if gotID, gotH := store.GetLastAccepted(); gotID != anchor.BlockHash || gotH != anchorH {
				t.Fatalf("lastAccepted=(%q,%d), want (%q,%d)", gotID, gotH, anchor.BlockHash, anchorH)
			}

			                                                                                                                  
			                                                    
			if err := sm.reloadStatefulTrackersAfterSnapshot(anchorH); err != nil {
				t.Fatalf("reloadStatefulTrackersAfterSnapshot(%d) failed: %v", anchorH, err)
			}

			                                                                                                                                           
			nextH := anchorH + interval
			nextActive := activeBN
			if protocol.CertNextSetSignAlgo(chainID, nextH) == pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
				nextActive = activeBLS12381
			}
			tr.OnCheckpointExecuted(nextH, []byte(fmt.Sprintf("block-%d", nextH)), bytes.Repeat([]byte{byte(nextH)}, 32), nextActive)
			nextCertRaw := signCertAtHeight(t, tr, nextH, dbm.ForceFlushHot)
			nextCert, err := certchain.ParseCertificate(nextCertRaw)
			if err != nil {
				t.Fatal(err)
			}
			extended := append(append([]*pb.CheckpointCertificate(nil), dlResult.Certs...), nextCert)
			extH, _, err := certchain.VerifyCertChain(tr.GetGenesisMinerSet(), extended, 0.667, interval)
			if err != nil || extH != nextH {
				t.Fatalf("post-sync next checkpoint %d failed VerifyCertChain: extH=%d err=%v", nextH, extH, err)
			}
			if nextCert.CommitteeVersion != protocol.CertExpectedCommitteeVersion(chainID, nextH) {
				t.Fatalf("next checkpoint %d version=%d, want V%d", nextH, nextCert.CommitteeVersion, protocol.CertExpectedCommitteeVersion(chainID, nextH))
			}
		})
	}
}
