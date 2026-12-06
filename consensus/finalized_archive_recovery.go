package consensus

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"dex/keys"
	"dex/logs"
	"dex/pb"

	"github.com/cockroachdb/pebble"
)

                                                                             
                                                                           
                                           
func (s *RealBlockStore) findPersistedHeightBounds(maxAllowed uint64, bounded bool) (maxAll uint64, hasAll bool, maxUpTo uint64, hasUpTo bool) {
	if s.dbManager == nil {
		return 0, false, 0, false
	}
	const (
		prefix = "v1_height_"
		suffix = "_blocks"
	)
	records, err := s.dbManager.Scan(prefix)
	if err != nil {
		return 0, false, 0, false
	}
	for key := range records {
		if !strings.HasSuffix(key, suffix) {
			continue
		}
		raw := strings.TrimSuffix(strings.TrimPrefix(key, prefix), suffix)
		h, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			continue
		}
		if !hasAll || h > maxAll {
			maxAll = h
			hasAll = true
		}
		if bounded && h <= maxAllowed && (!hasUpTo || h > maxUpTo) {
			maxUpTo = h
			hasUpTo = true
		}
	}
	return maxAll, hasAll, maxUpTo, hasUpTo
}

                                                                              
                                                                        
                                                                             
                                                                             
                                                                                 
func (s *RealBlockStore) repairFinalizedArchiveTail(archiveTip uint64, hasArchiveTip bool, stateTip uint64) (int, error) {
	if s == nil || s.dbManager == nil {
		return 0, fmt.Errorf("archive tail repair dependencies unavailable")
	}
	if stateTip == 0 || (hasArchiveTip && stateTip <= archiveTip) {
		return 0, nil
	}
	started := time.Now()

	                                                                          
	tipID, tipExists, err := s.dbManager.FinalizedStateBlockID(stateTip)
	if err != nil {
		return 0, fmt.Errorf("read StateDB tip identity at height %d: %w", stateTip, err)
	}
	if !tipExists || tipID == "" {
		return 0, fmt.Errorf("StateDB finalized height %d has no block identity", stateTip)
	}
	if _, err := s.dbManager.GetBlockByID(tipID); err != nil {
		return 0, fmt.Errorf("missing write-ahead block payload %s at StateDB tip %d: %w", tipID, stateTip, err)
	}

	repairFrom := uint64(1)
	if hasArchiveTip {
		repairFrom = archiveTip + 1
	}

	expectedParentID := "genesis"
	if repairFrom > 1 {
		parentBlock, parentErr := s.loadFinalizedBlockFromDB(repairFrom - 1)
		if parentErr != nil {
			return 0, fmt.Errorf("load archive repair parent at height %d: %w", repairFrom-1, parentErr)
		}
		if parentBlock == nil || parentBlock.BlockHash == "" {
			return 0, fmt.Errorf("archive repair parent at height %d is empty", repairFrom-1)
		}
		expectedParentID = parentBlock.BlockHash
	}

	blocks := make([]*pb.Block, 0, stateTip-repairFrom+1)
	for h := repairFrom; h <= stateTip; h++ {
		stateID, exists, idErr := s.dbManager.FinalizedStateBlockID(h)
		if idErr != nil {
			return 0, fmt.Errorf("read StateDB block identity at height %d: %w", h, idErr)
		}
		if !exists || stateID == "" {
			return 0, fmt.Errorf("missing StateDB block identity at height %d", h)
		}
		if raw, rtErr := s.dbManager.GetKV(keys.KeyVMCommitHeight(h)); rtErr == nil {
			if string(raw) != stateID {
				return 0, fmt.Errorf("finalized block identity conflict at height %d: state=%s runtime=%s", h, stateID, string(raw))
			}
		} else if !errors.Is(rtErr, pebble.ErrNotFound) {
			return 0, fmt.Errorf("read runtime commit marker at height %d: %w", h, rtErr)
		}

		block, loadErr := s.dbManager.GetBlockByID(stateID)
		if loadErr != nil {
			return 0, fmt.Errorf("load write-ahead block payload %s at height %d: %w", stateID, h, loadErr)
		}
		if !isCompleteBlockPayload(block) || block.BlockHash != stateID || block.Header.Height != h {
			return 0, fmt.Errorf("invalid finalized block payload %s at height %d", stateID, h)
		}
		if block.Header.PrevBlockHash != expectedParentID {
			return 0, fmt.Errorf("archive tail parent mismatch at height %d: got %s want %s", h, block.Header.PrevBlockHash, expectedParentID)
		}
		canonical := block
		if sanitized, ok := sanitizeBlockTxsForCanonicalValidation(block); ok {
			canonical = sanitized
		}
		if err := ValidateBlockCommitment(canonical); err != nil {
			return 0, fmt.Errorf("archive tail block commitment at height %d: %w", h, err)
		}
		blocks = append(blocks, block)
		expectedParentID = stateID
	}

	if err := s.dbManager.PersistFinalizedBlockIndexesSync(blocks, stateTip); err != nil {
		return 0, fmt.Errorf("persist repaired archive indexes through height %d: %w", stateTip, err)
	}
	for _, blk := range blocks {
		s.dbManager.ObserveBlockArchiveHeight(blk.Header.Height)
	}
	if err := s.dbManager.CommitBlockArchiveCoverage(); err != nil {
		return 0, fmt.Errorf("commit repaired block archive coverage: %w", err)
	}
	logs.Info("[RealBlockStore] Repaired %d lagging archive block index(es) from=%d to=%d duration=%s",
		len(blocks), repairFrom, stateTip, time.Since(started))
	return len(blocks), nil
}
