package consensus

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"dex/keys"
	"dex/logs"
	"dex/pb"
)

type runtimeFinalizedIdentity struct {
	height  uint64
	blockID string
}

                                                                              
                                                                               
                                                                           
func (s *RealBlockStore) RecoverDurableRuntimeTail() error {
	if s == nil || s.dbManager == nil || s.vmExecutor == nil {
		return fmt.Errorf("finalized runtime recovery dependencies unavailable")
	}
	stateHeight, hasStateHeight, err := s.dbManager.GetFinalizedStateHeight()
	if err != nil {
		return fmt.Errorf("read finalized state height: %w", err)
	}
	if !hasStateHeight {
		return nil
	}
	parentID, acceptedHeight := s.GetLastAccepted()
	if acceptedHeight != stateHeight {
		return fmt.Errorf("recovery accepted height %d differs from StateDB %d", acceptedHeight, stateHeight)
	}
	started := time.Now()
	identities, scanned, err := s.runtimeFinalizedTail(stateHeight)
	if err != nil || len(identities) == 0 {
		return err
	}
	                                                                            
	                                                                         
	blocks := make([]*pb.Block, 0, len(identities))
	previousHeight := stateHeight
	for _, identity := range identities {
		if previousHeight == ^uint64(0) || identity.height != previousHeight+1 {
			return fmt.Errorf("runtime finalized tail gap after %d: next marker is %d", previousHeight, identity.height)
		}
		block, err := s.dbManager.GetBlockByID(identity.blockID)
		if err != nil {
			return fmt.Errorf("load runtime-finalized block %d/%s: %w", identity.height, identity.blockID, err)
		}
		if !isCompleteBlockPayload(block) || block.BlockHash != identity.blockID || block.Header.Height != identity.height {
			return fmt.Errorf("invalid runtime-finalized payload at height %d", identity.height)
		}
		if block.Header.PrevBlockHash != parentID {
			return fmt.Errorf("runtime-finalized parent mismatch at height %d: got %s want %s", identity.height, block.Header.PrevBlockHash, parentID)
		}
		if sanitized, ok := sanitizeBlockTxsForCanonicalValidation(block); ok {
			block = sanitized
		}
		if err := ValidateBlockCommitment(block); err != nil {
			return fmt.Errorf("runtime-finalized block commitment at height %d: %w", identity.height, err)
		}
		blocks = append(blocks, block)
		previousHeight, parentID = identity.height, identity.blockID
	}
	for _, block := range blocks {
		candidate, err := s.adapter.DBBlockToConsensusWithPayload(block)
		if err != nil {
			return fmt.Errorf("convert runtime-finalized block at height %d: %w", block.Header.Height, err)
		}
		                                                                          
		                                                                          
		                                                    
		if _, err := s.Add(candidate); err != nil {
			return fmt.Errorf("admit runtime-finalized block %d: %w", block.Header.Height, err)
		}
		if err := s.SetFinalized(block.Header.Height, block.BlockHash); err != nil {
			return fmt.Errorf("replay runtime-finalized block %d: %w", block.Header.Height, err)
		}
		appliedID, exists, err := s.dbManager.FinalizedStateBlockID(block.Header.Height)
		if err != nil || !exists || appliedID != block.BlockHash {
			return fmt.Errorf("runtime-finalized block %d did not reach StateDB: id=%s exists=%t err=%v", block.Header.Height, appliedID, exists, err)
		}
	}
	if err := s.dbManager.ForceFlush(); err != nil {
		return fmt.Errorf("flush recovered finalized metadata: %w", err)
	}
	logs.Info("[RealBlockStore] Recovered original runtime-finalized tail from=%d to=%d blocks=%d markerRows=%d root=%x duration=%s", stateHeight, previousHeight, len(blocks), scanned, s.dbManager.GetStateFingerprint(), time.Since(started))
	return nil
}

func (s *RealBlockStore) runtimeFinalizedTail(after uint64) ([]runtimeFinalizedIdentity, int, error) {
	                                                                            
	                                                                          
	                                                                         
	prefix := strings.TrimSuffix(keys.KeyVMCommitHeight(0), "0")
	cursor := ""
	scanned := 0
	var tail []runtimeFinalizedIdentity
	for {
		rows, err := s.dbManager.ScanKVWithLimitOrderedAfter(prefix, cursor, 256, false)
		if err != nil {
			return nil, scanned, fmt.Errorf("scan runtime finalized identities: %w", err)
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			height, err := strconv.ParseUint(strings.TrimPrefix(row.Key, prefix), 10, 64)
			if err != nil || keys.KeyVMCommitHeight(height) != row.Key || len(row.Value) == 0 {
				return nil, scanned, fmt.Errorf("malformed runtime finalized identity key %q", row.Key)
			}
			if height > after {
				tail = append(tail, runtimeFinalizedIdentity{height: height, blockID: string(row.Value)})
			}
		}
		scanned += len(rows)
		cursor = rows[len(rows)-1].Key
	}
	sort.Slice(tail, func(i, j int) bool { return tail[i].height < tail[j].height })
	return tail, scanned, nil
}
