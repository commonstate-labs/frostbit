package db

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"dex/config"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/types"

	"google.golang.org/protobuf/proto"
)

func historyPruneBundle(t *testing.T, height uint64, parent string) *pb.GetBlockResponse {
	t.Helper()
	empty := sha256.Sum256(nil)
	header := types.BlockHeader{Height: height, ParentID: parent, StateRoot: string(bytes.Repeat([]byte{1}, 32)), TxHash: hex.EncodeToString(empty[:])}
	block := &pb.Block{BlockHash: header.ComputeIDForChain(1), Header: &pb.BlockHeader{
		Height: height, PrevBlockHash: parent, StateRoot: []byte(header.StateRoot), TxsHash: header.TxHash,
	}}
	model := &pb.BlockReadModel{SchemaVersion: pb.BlockReadModelSchemaVersion, Height: height, BlockId: block.BlockHash, ParentId: parent}
	if err := pb.SealBlockReadModel(model); err != nil {
		t.Fatal(err)
	}
	return &pb.GetBlockResponse{Block: block, ReadModel: model}
}

func historyPruneManager(t *testing.T, observer bool) *Manager {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.ExplorerObserver = observer
	cfg.Database.BlockPruneKeepRecentHeights = 1
	manager, err := NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("history-prune", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	manager.InitWriteQueue(256, time.Hour)
	t.Cleanup(manager.Close)
	return manager
}

func saveHistoryPruneBundle(t *testing.T, manager *Manager, bundle *pb.GetBlockResponse) {
	t.Helper()
	if err := manager.SaveBlock(bundle.Block); err != nil {
		t.Fatal(err)
	}
	raw, err := proto.Marshal(bundle.ReadModel)
	if err != nil {
		t.Fatal(err)
	}
	manager.EnqueueSet(keys.KeyBlockReadModel(bundle.Block.BlockHash), string(raw))
	manager.EnqueueSet(keys.KeyVMCommitHeight(bundle.Block.Header.Height), bundle.Block.BlockHash)
	if err := manager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
}

func TestObserverRetainsOriginalBlockAndExecutionModelUnderPressure(t *testing.T) {
	for _, observer := range []bool{false, true} {
		manager := historyPruneManager(t, observer)
		bundle := historyPruneBundle(t, 1, "genesis")
		saveHistoryPruneBundle(t, manager, bundle)
		result, err := manager.PruneOldBlockData(100, 100)
		if err != nil {
			t.Fatal(err)
		}
		if observer && (result.ScannedHeights != 0 || result.MaxPruneHeight != 0 || result.DeletedBlocks != 0) {
			t.Fatalf("observer pruned permanent block data: %+v", result)
		}
		if observer {
			raw, err := manager.GetKV(keys.KeyBlockReadModel(bundle.Block.BlockHash))
			var recovered pb.BlockReadModel
			if err != nil || proto.Unmarshal(raw, &recovered) != nil || !proto.Equal(bundle.ReadModel, &recovered) {
				t.Fatalf("lost original read model after prune: %v", err)
			}
			raw, err = manager.GetKV(keys.KeyBlockData(bundle.Block.BlockHash))
			if err != nil || len(raw) == 0 {
				t.Fatalf("lost original block after prune: %v", err)
			}
			id, err := manager.GetKV(keys.KeyVMCommitHeight(bundle.Block.Header.Height))
			if err != nil || string(id) != bundle.Block.BlockHash {
				t.Fatalf("lost finalized height mapping: id=%q, err=%v", id, err)
			}
			height, err := manager.GetKV(keys.KeyBlockIDToHeight(bundle.Block.BlockHash))
			if err != nil || string(height) != "1" {
				t.Fatalf("lost block ID mapping: height=%q, err=%v", height, err)
			}
		}
		if !observer && result.DeletedBlocks != 1 {
			t.Fatalf("ordinary pruning behavior changed: %+v", result)
		}
	}
}
