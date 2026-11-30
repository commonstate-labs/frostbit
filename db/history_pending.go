package db

import (
	"bytes"
	"dex/keys"
	"dex/pb"
	"errors"
	"fmt"

	"github.com/cockroachdb/pebble"
	"google.golang.org/protobuf/proto"
)

                                                                               
                                                                               
                                                                           
func (manager *Manager) PrepareHistoryPending(chainID uint64, bundle *pb.GetBlockResponse) error {
	raw, err := encodeObserverJournal(chainID, bundle)
	if err != nil {
		return fmt.Errorf("prepare pending history: %w", err)
	}
	manager.historyPendingMu.Lock()
	defer manager.historyPendingMu.Unlock()
	runtimeDB, previous, err := manager.readHistoryPending()
	if err != nil {
		return err
	}
	if previous != nil {
		if bytes.Equal(previous, raw) {
			_, err = manager.historyPendingCommitted(bundle)
			return err
		}
		if err = manager.recoverHistoryPendingLocked(chainID, nil); err != nil {
			return err
		}
	}
	if _, err = manager.historyPendingCommitted(bundle); err != nil {
		return err
	}
	if err = runtimeDB.Set([]byte(keys.KeyHistoryPendingBundle()), raw, pebble.Sync); err != nil {
		return fmt.Errorf("sync pending history before StateDB commit: %w", err)
	}
	return nil
}

                                                                            
                                                                             
                                                                              
                                                                               
func (manager *Manager) RecoverHistoryPending(chainID uint64) error {
	_, err := manager.RecoverHistoryPendingBundle(chainID)
	return err
}

                                                                               
                                                                               
                                                                             
                                                                             
func (manager *Manager) RecoverHistoryPendingBundle(chainID uint64) (*pb.GetBlockResponse, error) {
	manager.historyPendingMu.Lock()
	defer manager.historyPendingMu.Unlock()
	return manager.recoverHistoryPendingBundleLocked(chainID, nil)
}

func (manager *Manager) recoverHistoryPendingLocked(chainID uint64, fault func(string) error) error {
	_, err := manager.recoverHistoryPendingBundleLocked(chainID, fault)
	return err
}

func (manager *Manager) recoverHistoryPendingBundleLocked(chainID uint64, fault func(string) error) (*pb.GetBlockResponse, error) {
	runtimeDB, raw, err := manager.readHistoryPending()
	if err != nil || raw == nil {
		return nil, err
	}
	bundle, err := decodeObserverJournal(chainID, raw)
	if err != nil {
		return nil, fmt.Errorf("decode pending history: %w", err)
	}
	committed, err := manager.historyPendingCommitted(bundle)
	if err != nil {
		return nil, err
	}
	if !committed {
		if err = runtimeDB.Delete([]byte(keys.KeyHistoryPendingBundle()), pebble.Sync); err != nil {
			return nil, err
		}
		return bundle, nil
	}
	                                                                          
	                                                                             
	if manager.writeQueueChan == nil || manager.forceFlushChan == nil {
		return nil, fmt.Errorf("pending history recovery requires initialized write queue")
	}
	height, blockID := bundle.Block.Header.Height, bundle.Block.BlockHash
	if err = manager.RecoverFinalizedStateCommit(height, blockID, false); err != nil {
		return nil, err
	}
	if err = injectHistoryPendingFault(fault, "state-identity-durable"); err != nil {
		return nil, err
	}
	if err = manager.SaveBlock(bundle.Block); err != nil {
		return nil, err
	}
	modelRaw, err := (proto.MarshalOptions{Deterministic: true}).Marshal(bundle.ReadModel)
	if err != nil {
		return nil, err
	}
	if err = runtimeDB.Set([]byte(keys.KeyBlockReadModel(blockID)), modelRaw, pebble.Sync); err != nil {
		return nil, err
	}
	if err = injectHistoryPendingFault(fault, "model-durable"); err != nil {
		return nil, err
	}
	if err = manager.ForceFlush(); err != nil {
		return nil, err
	}
	manager.ObserveBlockArchiveHeight(height)
	if err = manager.CommitBlockArchiveCoverage(); err != nil {
		return nil, err
	}
	if err = injectHistoryPendingFault(fault, "records-durable"); err != nil {
		return nil, err
	}
	if err = manager.verifyHistoryPendingRecords(bundle); err != nil {
		return nil, err
	}
	if committed, err = manager.historyPendingCommitted(bundle); err != nil || !committed {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("pending history lost finalized identity")
	}
	if err = injectHistoryPendingFault(fault, "before-clear"); err != nil {
		return nil, err
	}
	if err = runtimeDB.Delete([]byte(keys.KeyHistoryPendingBundle()), pebble.Sync); err != nil {
		return nil, err
	}
	return bundle, nil
}

                                                                                              
                                                                              
func (manager *Manager) ClearHistoryPending(height uint64, blockID string) error {
	manager.historyPendingMu.Lock()
	defer manager.historyPendingMu.Unlock()
	runtimeDB, raw, err := manager.readHistoryPending()
	if err != nil || raw == nil {
		return err
	}
	if height == 0 || blockID == "" {
		return fmt.Errorf("pending history clear identity is required")
	}
	var bundle pb.GetBlockResponse
	if err = proto.Unmarshal(raw, &bundle); err != nil {
		return err
	}
	if bundle.Block == nil || bundle.Block.Header == nil || height == 0 || blockID == "" || bundle.Block.Header.Height != height || bundle.Block.BlockHash != blockID {
		return fmt.Errorf("pending history clear identity mismatch")
	}
	committed, err := manager.historyPendingCommitted(&bundle)
	if err != nil {
		return err
	}
	if !committed {
		return fmt.Errorf("cannot clear uncommitted pending history")
	}
	if err = pb.VerifyBlockReadModel(bundle.ReadModel, height, blockID); err != nil {
		return err
	}
	if err = manager.verifyHistoryPendingRecords(&bundle); err != nil {
		return err
	}
	return runtimeDB.Delete([]byte(keys.KeyHistoryPendingBundle()), pebble.Sync)
}

func (manager *Manager) historyPendingCommitted(bundle *pb.GetBlockResponse) (bool, error) {
	return manager.historyPendingIdentityCommitted(bundle.Block.Header.Height, bundle.Block.BlockHash)
}

func (manager *Manager) historyPendingIdentityCommitted(height uint64, blockID string) (bool, error) {
	manager.mu.RLock()
	hasState := manager.stateDB != nil
	manager.mu.RUnlock()
	if !hasState {
		return false, fmt.Errorf("pending history requires initialized StateDB")
	}
	applied, exists, err := manager.GetFinalizedStateHeight()
	if err != nil {
		return false, err
	}
	if !exists {
		applied = 0
	}
	if applied == height-1 {
		id, exists, e := manager.FinalizedStateBlockID(height)
		if e != nil {
			return false, e
		}
		if exists {
			return false, fmt.Errorf("pending history height %d has StateDB identity %q above applied height %d", height, id, applied)
		}
		return false, nil
	}
	if applied != height {
		return false, fmt.Errorf("pending history height %d incompatible with StateDB height %d", height, applied)
	}
	id, exists, err := manager.FinalizedStateBlockID(height)
	if err != nil {
		return false, err
	}
	if !exists || id != blockID {
		return false, fmt.Errorf("pending history block %q conflicts with StateDB identity %q at %d", blockID, id, height)
	}
	return true, nil
}

func (manager *Manager) readHistoryPending() (*pebble.DB, []byte, error) {
	manager.mu.RLock()
	runtimeDB := manager.runtimeDB
	if runtimeDB == nil {
		runtimeDB = manager.Db
	}
	manager.mu.RUnlock()
	if runtimeDB == nil {
		return nil, nil, fmt.Errorf("pending history runtime database unavailable")
	}
	raw, closer, err := runtimeDB.Get([]byte(keys.KeyHistoryPendingBundle()))
	if errors.Is(err, pebble.ErrNotFound) {
		return runtimeDB, nil, nil
	}
	if err != nil {
		return runtimeDB, nil, err
	}
	defer closer.Close()
	if len(raw) == 0 {
		return runtimeDB, nil, fmt.Errorf("pending history record is empty")
	}
	return runtimeDB, append([]byte(nil), raw...), nil
}

func (manager *Manager) verifyHistoryPendingRecords(bundle *pb.GetBlockResponse) error {
	                                                                        
	                                                                      
	                                                               
	id := bundle.Block.BlockHash
	blockKey := keys.KeyBlockData(id)
	modelKey := keys.KeyBlockReadModel(id)
	markerKey := keys.KeyVMCommitHeight(bundle.Block.Header.Height)
	records, err := manager.readKVKeys([]string{blockKey, modelKey, markerKey})
	if err != nil {
		return err
	}
	if string(records[markerKey]) != id {
		return fmt.Errorf("pending history durable VM marker mismatch")
	}
	expectedBlock, err := ProtoMarshal(bundle.Block)
	if err != nil {
		return err
	}
	if !bytes.Equal(records[blockKey], expectedBlock) {
		return fmt.Errorf("pending history durable block mismatch")
	}
	expectedModel, err := ProtoMarshal(bundle.ReadModel)
	if err != nil {
		return err
	}
	if !bytes.Equal(records[modelKey], expectedModel) {
		return fmt.Errorf("pending history durable read-model mismatch")
	}
	return nil
}

func injectHistoryPendingFault(fault func(string) error, stage string) error {
	if fault != nil {
		return fault(stage)
	}
	return nil
}

func encodeObserverJournal(chainID uint64, entry *pb.GetBlockResponse) ([]byte, error) {
	if err := ValidateObserverBlock(chainID, entry); err != nil {
		return nil, err
	}
	return (proto.MarshalOptions{Deterministic: true}).Marshal(entry)
}

func decodeObserverJournal(chainID uint64, raw []byte) (*pb.GetBlockResponse, error) {
	entry := new(pb.GetBlockResponse)
	if err := proto.Unmarshal(raw, entry); err != nil {
		return nil, err
	}
	if err := ValidateObserverBlock(chainID, entry); err != nil {
		return nil, err
	}
	return entry, nil
}
