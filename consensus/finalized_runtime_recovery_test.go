package consensus

import (
	"dex/assetid"
	"fmt"
	"strings"
	"testing"
	"time"

	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/types"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

func runtimeRecoveryManager(t *testing.T) *db.Manager {
	t.Helper()
	manager, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("runtime-recovery", 0), config.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	manager.InitWriteQueue(256, time.Hour)
	t.Cleanup(func() { manager.Close() })
	return manager
}

func TestRuntimeFinalizedTailPaginationAndNumericOrder(t *testing.T) {
	for _, n := range []int{255, 256, 257, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			manager := runtimeRecoveryManager(t)
			for h := 1; h <= n; h++ {
				manager.EnqueueSet(keys.KeyVMCommitHeight(uint64(h)), fmt.Sprintf("block-%d", h))
			}
			if err := manager.ForceFlushHot(); err != nil {
				t.Fatal(err)
			}
			store := &RealBlockStore{dbManager: manager}
			tail, scanned, err := store.runtimeFinalizedTail(9)
			if err != nil {
				t.Fatal(err)
			}
			if scanned != n || len(tail) != n-9 {
				t.Fatalf("scanned=%d tail=%d want %d/%d", scanned, len(tail), n, n-9)
			}
			for i, identity := range tail {
				if identity.height != uint64(i+10) || identity.blockID != fmt.Sprintf("block-%d", i+10) {
					t.Fatalf("numeric order at %d: %+v", i, identity)
				}
			}
		})
	}
}

func runtimeRecoveryStoreFixture(t *testing.T) (*db.Manager, *RealBlockStore, *pb.Block) {
	t.Helper()
	previousChainID := pb.GetDefaultChainID()
	pb.SetDefaultChainID(0)
	t.Cleanup(func() { pb.SetDefaultChainID(previousChainID) })
	manager := runtimeRecoveryManager(t)
	key := utils.NewKeyManager()
	if err := key.InitKeyRandom(); err != nil {
		t.Fatal(err)
	}
	publicKey := proposalValidationBLSKey(t, key)
	state := proposalValidationStateForMiner(t, key.GetAddress(), publicKey, liveness.StateActive)
	for k, v := range state {
		manager.EnqueueSet(k, string(v))
	}
	tokenRaw, err := proto.Marshal(&pb.Token{Address: assetid.FB, TotalSupply: "0"})
	if err != nil {
		t.Fatal(err)
	}
	manager.EnqueueSet(keys.KeyToken(assetid.FB), string(tokenRaw))
	if err := manager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	parent := &pb.Block{BlockHash: "recovery-parent-10", Header: &pb.BlockHeader{Height: 10, Miner: key.GetAddress(), TxsHash: emptyTxsHash}}
	if err := manager.SaveBlock(parent); err != nil {
		t.Fatal(err)
	}
	if err := manager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.SyncFinalizedStateUpdatesForBlock(10, parent.BlockHash, nil, false); err != nil {
		t.Fatal(err)
	}
	output, proof, err := key.GenerateVRF(11, 0, parent.BlockHash, types.NodeID(key.GetAddress()))
	if err != nil {
		t.Fatal(err)
	}
	block := &pb.Block{Header: &pb.BlockHeader{Height: 11, PrevBlockHash: parent.BlockHash, Miner: keys.KeyNode() + key.GetAddress(), PublicKey: publicKey, VrfProof: proof, VrfOutput: output, StateRoot: manager.GetStateFingerprint(), TxsHash: emptyTxsHash}}
	converted, err := (&ConsensusAdapter{}).DBBlockToConsensus(block)
	if err != nil {
		t.Fatal(err)
	}
	block.BlockHash = converted.Header.ComputeIDForChain(0)
	block.MinerSignature, err = signBlockProposal(key, block.BlockHash)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.SaveBlock(block); err != nil {
		t.Fatal(err)
	}
	manager.EnqueueSet(keys.KeyVMCommitHeight(11), block.BlockHash)
	if err := manager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	                                                                         
	                                                                             
	cfg.Window = config.WindowConfig{Enabled: true, Stages: []config.WindowStage{{Probability: 1, ExpectedProposers: 0}}}
	store := NewRealBlockStore(types.NodeID(key.GetAddress()), manager, nil, cfg).(*RealBlockStore)
	if err := store.RecoveryError(); err != nil {
		t.Fatal(err)
	}
	return manager, store, block
}

func TestRecoverDurableRuntimeTailReplaysOriginalBlock(t *testing.T) {
	manager, store, block := runtimeRecoveryStoreFixture(t)
	if err := store.RecoverDurableRuntimeTail(); err != nil {
		t.Fatal(err)
	}
	if id, height := store.GetLastAccepted(); id != block.BlockHash || height != 11 {
		t.Fatalf("accepted=%s/%d", id, height)
	}
	if id, exists, err := manager.FinalizedStateBlockID(11); err != nil || !exists || id != block.BlockHash {
		t.Fatalf("state identity=%s/%t err=%v", id, exists, err)
	}
	root := string(manager.GetStateFingerprint())
	if err := store.RecoverDurableRuntimeTail(); err != nil {
		t.Fatal(err)
	}
	if root != string(manager.GetStateFingerprint()) {
		t.Fatal("second startup recovery changed state")
	}
}

func TestRecoverDurableRuntimeTailRejectsMarkerGapBeforeMutation(t *testing.T) {
	manager, store, _ := runtimeRecoveryStoreFixture(t)
	manager.EnqueueSet(keys.KeyVMCommitHeight(13), "original-13")
	if err := manager.ForceFlushHot(); err != nil {
		t.Fatal(err)
	}
	root := string(manager.GetStateFingerprint())
	if err := store.RecoverDurableRuntimeTail(); err == nil || !strings.Contains(err.Error(), "gap") {
		t.Fatalf("missing marker accepted: %v", err)
	}
	if root != string(manager.GetStateFingerprint()) {
		t.Fatal("marker gap mutated state")
	}
}
