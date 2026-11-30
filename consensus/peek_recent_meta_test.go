package consensus

import (
	"fmt"
	"testing"
	"time"

	"dex/config"
	"dex/db"
	"dex/logs"
	"dex/pb"
	"dex/types"
)

func TestPeekRecentFinalizedMetaDoesNotPolluteCacheBounds(t *testing.T) {
	cfg := config.DefaultConfig()
	mgr, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("peek-meta", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.InitWriteQueue(64, time.Hour)

	const tipHeight = uint64(150)
	for h := uint64(1); h <= tipHeight; h++ {
		id := fmt.Sprintf("blk-%03d", h)
		if err := mgr.SaveBlock(&pb.Block{
			BlockHash: id,
			Header:    &pb.BlockHeader{Height: h, Miner: "miner"},
		}); err != nil {
			t.Fatal(err)
		}
		mgr.EnqueueSet(fmt.Sprintf("finalization_chits_%d", h), fmt.Sprintf(`{"height":%d,"finalized_at":%d}`, h, 1700000000000+h))
		if _, err := mgr.SyncFinalizedStateUpdatesForBlock(h, id, nil, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	store, ok := NewRealBlockStore(types.NodeID("node"), mgr, nil, cfg).(*RealBlockStore)
	if !ok {
		t.Fatal("expected *RealBlockStore")
	}
	if err := store.RecoveryError(); err != nil {
		t.Fatal(err)
	}
	                                                                            
	store.mu.Lock()
	store.cleanupOldData(tipHeight - 19)
	for h := tipHeight - 19; h <= tipHeight; h++ {
		store.finalizedBlocks[h] = &types.Block{ID: fmt.Sprintf("blk-%03d", h), Header: types.BlockHeader{Height: h}}
		store.finalizationChits[h] = &types.FinalizationChits{Height: h, FinalizedAt: int64(1700000000000 + h)}
	}
	beforeBlocks := len(store.finalizedBlocks)
	beforeChits := len(store.finalizationChits)
	store.mu.Unlock()

	tip, blockIDs, observedAt := store.PeekRecentFinalizedMeta(100)
	if tip != tipHeight {
		t.Fatalf("tip=%d want %d", tip, tipHeight)
	}
	if len(blockIDs) != 20 || len(observedAt) != 20 {
		t.Fatalf("expected only in-memory 20 entries, got blockIDs=%d observedAt=%d", len(blockIDs), len(observedAt))
	}
	store.mu.RLock()
	afterBlocks := len(store.finalizedBlocks)
	afterChits := len(store.finalizationChits)
	store.mu.RUnlock()
	if afterBlocks != beforeBlocks || afterChits != beforeChits || afterBlocks > 21 || afterChits > 21 {
		t.Fatalf("PeekRecentFinalizedMeta mutated memory cache bounds: blocks %d->%d chits %d->%d",
			beforeBlocks, afterBlocks, beforeChits, afterChits)
	}
}
