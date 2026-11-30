package syncer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"dex/cmd/explorer/indexdb"
)

const holderPagesPerRound = 4
const holderImportPageSize = 500
const holderResponseBytes = 2 << 20

var errHolderCheckpointExpired = errors.New("holder checkpoint expired")

                                                                            
                                                                           
func (s *Syncer) SetHolderHTTPClient(client *http.Client) {
	s.mu.Lock()
	s.holderHTTPClient = client
	s.mu.Unlock()
}

func (s *Syncer) EnableTokenHolders() {
	s.mu.Lock()
	s.holdersEnabled = true
	s.indexDB.BindHolderSource(s.node)
	meta, err := s.indexDB.GetHolderBootstrapState()
	if err == nil && meta != nil && meta.SourceNode != s.node {
		err = s.indexDB.ResetTokenHolders()
	}
	if err != nil {
		s.status = fmt.Sprintf("token holders unavailable during startup: %v", err)
	}
	s.mu.Unlock()
	s.Trigger(0)
}

func (s *Syncer) resetHoldersForSource(version uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sourceVersion != version {
		return errSyncSourceChanged
	}
	return s.indexDB.ResetTokenHolders()
}

                                                                              
                                                                                 
func (s *Syncer) prepareTokenHolders(ctx context.Context, version uint64, node string) (bool, error) {
	s.mu.RLock()
	enabled, client := s.holdersEnabled, s.holderHTTPClient
	s.mu.RUnlock()
	if !enabled {
		return true, nil
	}
	if client == nil || node == "" {
		return false, fmt.Errorf("holder checkpoint gateway unavailable")
	}
	roundCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for pages := 0; pages < holderPagesPerRound; pages++ {
		if err := roundCtx.Err(); err != nil {
			return false, err
		}
		meta, err := s.indexDB.GetHolderBootstrapState()
		if err != nil {
			return false, err
		}
		if meta != nil && meta.SourceNode != node {
			if err := s.resetHoldersForSource(version); err != nil {
				return false, err
			}
			meta = nil
		}
		if meta != nil && meta.Phase != "importing" {
			s.mu.Lock()
			if s.sourceVersion != version {
				s.mu.Unlock()
				return false, errSyncSourceChanged
			}
			err := s.indexDB.ConfirmHolderBaseline()
			s.mu.Unlock()
			return err == nil, err
		}
		height, family, cursor := uint64(0), "balance", ""
		if meta != nil {
			height, family, cursor = meta.BaselineHeight, meta.Family, meta.Cursor
		}
		page, err := fetchHolderStatePage(roundCtx, client, node, height, family, cursor)
		if err != nil {
			if errors.Is(err, errHolderCheckpointExpired) && meta != nil {
				if resetErr := s.resetHoldersForSource(version); resetErr != nil {
					return false, resetErr
				}
			}
			return false, err
		}
		if page.Family != family || (height != 0 && page.Height != height) {
			return false, fmt.Errorf("holder checkpoint response identity mismatch")
		}
		s.mu.Lock()
		if s.sourceVersion != version {
			s.mu.Unlock()
			return false, errSyncSourceChanged
		}
		if meta == nil {
			err = s.indexDB.BeginHolderBaseline(node, page)
		}
		if err == nil {
			err = s.indexDB.ImportHolderBaselinePage(node, cursor, page)
		}
		s.mu.Unlock()
		if err != nil {
			return false, err
		}
	}
	return false, nil
}

func fetchHolderStatePage(ctx context.Context, client *http.Client, node string, height uint64, family, cursor string) (*indexdb.HolderStatePage, error) {
	body, err := json.Marshal(struct {
		Height uint64 `json:"checkpoint_height"`
		Family string `json:"family"`
		Cursor string `json:"cursor"`
		Limit  int    `json:"limit"`
	}{height, family, cursor, holderImportPageSize})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(node, "/")+"/token/holders/state", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	setExplorerServiceHeaders(req.Header)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusGone {
		return nil, errHolderCheckpointExpired
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("holder checkpoint request failed: %d", resp.StatusCode)
	}
	raw, err := readSyncResponse(resp.Body, holderResponseBytes)
	if err != nil {
		return nil, err
	}
	var page indexdb.HolderStatePage
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, fmt.Errorf("invalid holder checkpoint response: %w", err)
	}
	if len(page.Items) > holderImportPageSize {
		return nil, fmt.Errorf("holder checkpoint exceeded requested page size")
	}
	return &page, nil
}

                                                                           
                                                                            
                                                                             
func (s *Syncer) catchUpTokenHolders(ctx context.Context, version uint64, node string, tip uint64, load blockLoader) error {
	s.mu.RLock()
	enabled := s.holdersEnabled
	s.mu.RUnlock()
	if !enabled {
		return nil
	}
	meta, err := s.indexDB.GetHolderBootstrapState()
	if err != nil || meta == nil || meta.Phase != "ready" || meta.SourceNode != node || meta.IndexedHeight >= tip {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for n := 0; n < DefaultMaxBlocksPerSync && meta.IndexedHeight < tip; n++ {
		height := meta.IndexedHeight + 1
		block, err := load(ctx, height)
		if historyUnavailable(err) {
			                                                                  
			                                                                       
			return s.resetHoldersForSource(version)
		}
		if err != nil {
			return err
		}
		if block == nil || block.Block.GetHeader().GetHeight() != height || block.ReadModel == nil {
			return fmt.Errorf("invalid holder backfill block at height %d", height)
		}
		s.mu.Lock()
		if s.sourceVersion != version {
			s.mu.Unlock()
			return errSyncSourceChanged
		}
		err = s.indexDB.IndexHolderCatchupBlock(block.Block, block.ReadModel)
		s.mu.Unlock()
		if errors.Is(err, indexdb.ErrInvalidHolderProjection) {
			return s.resetHoldersForSource(version)
		}
		if err != nil {
			return err
		}
		meta.IndexedHeight = height
	}
	return nil
}
