package db

import (
	"context"
	statedb "dex/stateDB"
	"fmt"
)

func (manager *Manager) PageHolderCheckpoint(ctx context.Context, height uint64, family, cursor string, limit int) (*statedb.HolderCheckpointPage, error) {
	manager.mu.RLock()
	stateStore := manager.stateDB
	manager.mu.RUnlock()
	if stateStore == nil {
		return nil, fmt.Errorf("stateDB is not initialized")
	}
	return stateStore.PageHolderCheckpoint(ctx, height, family, cursor, limit)
}
