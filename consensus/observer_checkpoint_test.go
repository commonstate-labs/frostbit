package consensus

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/types"

	"github.com/cockroachdb/pebble"
)

func TestObserverRecoversCertifiedCheckpointWithoutInventingExecutionHistory(t *testing.T) {
	previousChainID, previousCacheHeight := pb.GetDefaultChainID(), blockCacheAcceptedHeight.Load()
	pb.SetDefaultChainID(1)
	t.Cleanup(func() {
		pb.SetDefaultChainID(previousChainID)
		blockCacheAcceptedHeight.Store(previousCacheHeight)
	})
	                                                                            
	                                                                  
	cfg := config.DefaultConfig()
	cfg.ExplorerObserver = true
	manager, _, anchor, stateRoot, dir := prepareCertifiedAnchorRecoveryWithConfig(t, "", cfg)
	t.Cleanup(manager.Close)
	t.Cleanup(func() { clearCachedBlockForTest(anchor.BlockHash) })
	if _, err := manager.GetKV(keys.KeyCertifiedAnchorRecovery()); err != nil {
		t.Fatalf("fixture did not persist checkpoint recovery intent: %v", err)
	}
	if _, err := manager.GetBlockByID(anchor.BlockHash); err == nil {
		t.Fatal("fixture already completed archive recovery before restart")
	}
	manager.Close()

	restarted, err := db.NewManagerWithConfig(dir, logs.NewNodeLogger("observer-checkpoint-restart", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.Close)
	restarted.InitWriteQueue(128, time.Hour)
	store := NewRealBlockStore(types.NodeID("recovery-node"), restarted, nil, cfg).(*RealBlockStore)
	if err := store.RecoveryError(); err != nil {
		t.Fatalf("observer guard blocked completion of an already-installed checkpoint: %v", err)
	}
	if !store.vmExecutor.ExplorerObserverEnabled() {
		t.Fatal("restarted executor did not enable observer policy")
	}
	if id, height := store.GetLastAccepted(); id != anchor.BlockHash || height != anchor.Header.Height {
		t.Fatalf("restart left inconsistent tip %d/%s, want %d/%s", height, id, anchor.Header.Height, anchor.BlockHash)
	}
	if _, err := restarted.GetKV(keys.KeyCertifiedAnchorRecovery()); !errors.Is(err, pebble.ErrNotFound) {
		t.Fatalf("completed recovery retained its intent: %v", err)
	}
	if !bytes.Equal(stateRoot, restarted.GetStateFingerprint()) {
		t.Fatal("recovery changed the already-installed certified state")
	}

	if raw, err := restarted.GetKV(keys.KeyBlockReadModel(anchor.BlockHash)); !errors.Is(err, pebble.ErrNotFound) || len(raw) != 0 {
		t.Fatalf("checkpoint manufactured execution history: %v", err)
	}
}
