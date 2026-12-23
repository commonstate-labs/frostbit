package consensus

import (
	"context"
	"fmt"
	"time"

	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/types"

	"google.golang.org/protobuf/proto"
)

                                                                           
                                                                             
func (s *RealBlockStore) recoverObserverIfNeeded() error {
	if !s.historyRuntimeRecoveryNeeded.Load() {
		return nil
	}
	                                                                            
	if err := s.dbManager.RecoverHistoryPending(pb.GetDefaultChainID()); err != nil {
		return fmt.Errorf("recover interrupted history commit: %w", err)
	}
	if err := s.vmExecutor.RefreshHistoryRuntime(); err != nil {
		return fmt.Errorf("refresh interrupted commit runtime: %w", err)
	}
	stateHeight, exists, err := s.dbManager.GetFinalizedStateHeight()
	if err != nil {
		return err
	}
	acceptedID, acceptedHeight := s.GetLastAccepted()
	if !exists {
		stateHeight = 0
	}
	if stateHeight < acceptedHeight || stateHeight > acceptedHeight+1 {
		return fmt.Errorf("history recovery cannot jump accepted height %d to StateDB height %d", acceptedHeight, stateHeight)
	}
	if stateHeight == acceptedHeight {
		if stateHeight > 0 {
			id, found, readErr := s.dbManager.FinalizedStateBlockID(stateHeight)
			if readErr != nil || !found || id != acceptedID {
				return fmt.Errorf("history recovery StateDB identity differs from accepted block at %d: %v", stateHeight, readErr)
			}
		}
		s.historyRuntimeRecoveryNeeded.Store(false)
		return nil
	}
	stateID, committed, err := s.dbManager.FinalizedStateBlockID(stateHeight)
	if err != nil || !committed {
		return fmt.Errorf("history recovery lacks committed StateDB identity: %v", err)
	}
	block, err := s.dbManager.GetBlockByID(stateID)
	if err != nil {
		return err
	}
	raw, err := s.dbManager.GetKV(keys.KeyBlockReadModel(stateID))
	if err != nil {
		return err
	}
	model := new(pb.BlockReadModel)
	if err := proto.Unmarshal(raw, model); err != nil {
		return err
	}
	bundle := &pb.GetBlockResponse{Block: block, ReadModel: model}
	if err := db.ValidateObserverBlock(pb.GetDefaultChainID(), bundle); err != nil {
		return err
	}
	if block.Header.Height != stateHeight || block.BlockHash != stateID || block.Header.PrevBlockHash != acceptedID {
		return fmt.Errorf("history recovery does not extend the accepted parent")
	}
	restored := s.convertDBBlockToTypes(block)
	if restored == nil {
		return fmt.Errorf("history recovery block conversion failed")
	}
	s.mu.Lock()
	s.finalizedBlocks[stateHeight] = restored
	s.blockCache[stateID] = restored
	for _, other := range s.heightIndex[stateHeight] {
		if other.ID != stateID {
			delete(s.blockCache, other.ID)
		}
	}
	s.heightIndex[stateHeight] = []*types.Block{restored}
	s.lastAccepted, s.lastAcceptedHeight = restored, stateHeight
	if s.maxHeight < stateHeight {
		s.maxHeight = stateHeight
	}
	events := s.events
	s.mu.Unlock()
	SetBlockCacheAcceptedHeight(stateHeight)
	ReplaceCachedBlock(block)
	s.ensureFinalizationObserved(stateHeight, stateID)
	if s.pool != nil {
		ids := make([]string, 0, len(block.Body))
		for _, tx := range block.Body {
			if tx != nil {
				ids = append(ids, tx.GetTxId())
			}
		}
		s.pool.RemoveAppliedAnyTxs(ids)
		s.pool.RemoveExpiredExecutionGuardTxs(stateHeight)
	}
	s.scheduleOrphanRetry(stateID, stateHeight)
	s.historyRuntimeRecoveryNeeded.Store(false)
	if events != nil {
		events.PublishAsync(types.BaseEvent{EventType: types.EventBlockFinalized, EventData: restored})
	}
	return nil
}

                                                                    
func (s *RealBlockStore) runObserverRecovery(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if s.finalizeMu.TryLock() {
				if err := s.recoverObserverIfNeeded(); err != nil {
					logs.Warn("observer commit recovery: %v", err)
				}
				s.finalizeMu.Unlock()
			}
		}
	}
}
