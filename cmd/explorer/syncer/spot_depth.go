package syncer

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"dex/cmd/explorer/indexdb"
)

const spotDepthCheckpointFamily = "spot_open_order"
const futureDepthCheckpointFamily = "future_open_order"

                                                                          
                                                                            
func (s *Syncer) EnableMarketDepthRecovery() {
	s.mu.Lock()
	s.marketDepthRecoveryEnabled = true
	s.mu.Unlock()
}

                                                                           
                                                                                
func (s *Syncer) depthRecoveryLoop(ctx context.Context, depth *indexdb.MarketDepth, family string) {
	var lastError string
	for ctx.Err() == nil {
		s.mu.RLock()
		version, node, client := s.sourceVersion, s.node, s.holderHTTPClient
		s.mu.RUnlock()
		                                                                    
		                                                                          
		load := func(ctx context.Context, height uint64) (*finalizedBlock, error) {
			if client == nil {
				return nil, fmt.Errorf("market depth block gateway unavailable")
			}
			return s.fetchFinalizedBlockWithClient(ctx, client, node, height)
		}
		progress, err := s.recoverDepth(ctx, depth, family, version, node, load)
		delay := 5 * time.Second
		if err == nil {
			lastError = ""
			if progress {
				delay = 250 * time.Millisecond
			}
		} else if ctx.Err() == nil && !errors.Is(err, errSyncSourceChanged) {
			if message := err.Error(); message != lastError {
				log.Printf("[syncer] %s checkpoint recovery: %v", family, err)
				lastError = message
			}
			delay = 15 * time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

                                                                                
                                                                              
func (s *Syncer) commitDepth(version uint64, commit func() error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.sourceVersion != version {
		return errSyncSourceChanged
	}
	return commit()
}

func (s *Syncer) recoverDepth(ctx context.Context, depth *indexdb.MarketDepth, family string, version uint64, node string, load blockLoader) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	s.mu.RLock()
	client := s.holderHTTPClient
	s.mu.RUnlock()
	pages, replays := 0, 0
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if !s.isSourceVersionCurrent(version) {
			return false, errSyncSourceChanged
		}
		meta, err := depth.Bootstrap()
		if err != nil || meta == nil || meta.Phase == "ready" {
			return false, err
		}
		if client == nil || node == "" {
			return false, fmt.Errorf("order checkpoint gateway unavailable")
		}
		reset := func() error {
			return s.commitDepth(version, func() error { return depth.ResetImport(meta.Source) })
		}
		if meta.Source != "" && meta.Source != node {
			return true, reset()
		}
		switch meta.Phase {
		case "partial", "importing":
			if pages == holderPagesPerRound {
				return true, nil
			}
			page, err := fetchHolderStatePage(ctx, client, node, meta.BaselineHeight, family, meta.Cursor)
			if errors.Is(err, errHolderCheckpointExpired) && meta.Phase == "importing" {
				return true, reset()
			}
			if err != nil {
				return false, fmt.Errorf("read order checkpoint: %w", err)
			}
			if page.Family != family || page.Height == 0 ||
				meta.BaselineHeight != 0 && (meta.BaselineHeight != page.Height || meta.StateRoot != page.StateRoot || meta.BlockID != page.BlockID) {
				if meta.Phase == "importing" {
					if err := reset(); err != nil {
						return false, err
					}
				}
				return false, fmt.Errorf("order checkpoint identity changed between pages")
			}
			err = s.commitDepth(version, func() error { return depth.ImportPage(ctx, node, meta.Cursor, page) })
			if errors.Is(err, indexdb.ErrSpotDepthTipChanged) {
				return true, nil
			}
			if errors.Is(err, indexdb.ErrSpotDepthBaseline) && meta.Phase == "importing" {
				return true, reset()
			}
			if err != nil {
				return false, err
			}
			pages++
		case "catchup":
			tip, err := s.indexDB.GetSyncHeight()
			if err != nil || tip < meta.Height {
				return false, err
			}
			if tip == meta.Height {
				err = s.commitDepth(version, func() error { return depth.ConfirmBaseline(node) })
				if errors.Is(err, indexdb.ErrSpotDepthBaseline) {
					return true, reset()
				}
				if errors.Is(err, indexdb.ErrSpotDepthTipChanged) {
					return true, nil
				}
				return false, err
			}
			if replays == DefaultMaxBlocksPerSync {
				return true, nil
			}
			next := meta.Height + 1
			block, err := load(ctx, next)
			if historyUnavailable(err) {
				return true, reset()
			}
			if err != nil {
				return false, err
			}
			if block == nil || block.Block.GetHeader().GetHeight() != next || block.ReadModel == nil {
				return false, fmt.Errorf("invalid market depth catch-up block at %d", next)
			}
			err = s.commitDepth(version, func() error { return depth.ReplayBlock(ctx, node, block.Block, block.ReadModel) })
			if errors.Is(err, indexdb.ErrSpotDepthBaseline) {
				return true, reset()
			}
			if errors.Is(err, indexdb.ErrSpotDepthTipChanged) {
				return true, nil
			}
			if err != nil {
				return false, err
			}
			replays++
		default:
			return false, fmt.Errorf("unknown market depth recovery phase %q", meta.Phase)
		}
	}
}
