package syncer

import (
	"context"
	"fmt"
	"time"
)

func (s *Syncer) EnableAssetTransactions() {
	s.mu.Lock()
	s.assetTransactionsEnabled = true
	s.indexDB.BindHolderSource(s.node)
	s.mu.Unlock()
	s.Trigger(0)
}

                                                                               
                                                                               
                                                    
func (s *Syncer) prepareAssetTransactions(ctx context.Context, version uint64, node string, localDB bool, tip uint64, load blockLoader) error {
	s.mu.RLock()
	enabled := s.assetTransactionsEnabled
	s.mu.RUnlock()
	if !enabled {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	meta, err := s.indexDB.GetAssetTransactionMetadata()
	if err != nil {
		return err
	}
	reset := func(first uint64) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.sourceVersion != version {
			return errSyncSourceChanged
		}
		return s.indexDB.ResetAssetTransactions(node, first)
	}
	if meta == nil || meta.SourceNode != node {
		first := uint64(1)
		if history, err := s.indexDB.GetHistoryMetadata(); err != nil {
			return err
		} else if history != nil {
			first = history.BaseHeight
		}
		if err := reset(first); err != nil {
			return err
		}
		meta, err = s.indexDB.GetAssetTransactionMetadata()
		if err != nil {
			return err
		}
	}
	                                                                   
	                                                                      
	                                                           
	absentThrough := uint64(0)
	loadCanonical := func(ctx context.Context, height uint64) (*finalizedBlock, error) {
		canonical, err := s.indexDB.GetBlockHash(height)
		if err != nil {
			return nil, err
		}
		if canonical == "" {
			history, err := s.indexDB.GetHistoryMetadata()
			if err != nil {
				return nil, err
			}
			if history != nil && height < history.BaseHeight {
				absentThrough = history.BaseHeight - 1
				return nil, errBlockNotFound
			}
			_, end, err := s.indexDB.HistoryGapAt(height)
			if err != nil {
				return nil, err
			}
			if end >= height {
				absentThrough = end
				return nil, errBlockNotFound
			}
			return nil, fmt.Errorf("missing canonical asset backfill hash at height %d", height)
		}
		finalized, err := load(ctx, height)
		if err != nil {
			return nil, err
		}
		if finalized == nil || finalized.Block.GetHeader().GetHeight() != height ||
			finalized.Block.GetBlockHash() != canonical || finalized.ReadModel == nil {
			return nil, fmt.Errorf("invalid canonical asset transaction block at height %d", height)
		}
		return finalized, nil
	}
	for n := 0; n < DefaultMaxBlocksPerSync && meta.IndexedHeight < tip; n++ {
		height := meta.IndexedHeight + 1
		finalized, err := loadCanonical(ctx, height)
		if historyUnavailable(err) {
			if height == tip {
				return nil
			}
			if !s.assetProbe.matches(version, localDB, height) {
				s.assetProbe = newGapProbe(version, localDB, height)
			}
			if absentThrough >= s.assetProbe.next && absentThrough < tip {
				s.assetProbe.next = absentThrough + 1
			}
			first, found, err := s.assetProbe.find(ctx, tip, loadCanonical)
			if err != nil || found == nil {
				return err
			}
			if meta.IndexedHeight < meta.FirstHeight {
				if err := reset(first); err != nil {
					return err
				}
			} else {
				s.mu.Lock()
				if s.sourceVersion != version {
					s.mu.Unlock()
					return errSyncSourceChanged
				}
				err = s.indexDB.SkipAssetTransactionGap(node, meta.IndexedHeight, first)
				s.mu.Unlock()
				if err != nil {
					return err
				}
			}
			meta, err = s.indexDB.GetAssetTransactionMetadata()
			if err != nil {
				return err
			}
			height = first
			finalized = found
		} else if err != nil {
			return err
		}
		s.mu.Lock()
		if s.sourceVersion != version {
			s.mu.Unlock()
			return errSyncSourceChanged
		}
		_, err = s.indexDB.IndexAssetTransactions(finalized.Block, finalized.ReadModel)
		s.mu.Unlock()
		if err != nil {
			return err
		}
		meta.IndexedHeight = height
		s.assetProbe = gapProbe{}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}
