package syncer

import (
	"bytes"
	"context"
	"dex/config"
	"dex/db"
	"dex/pb"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
)

var errBlockNotFound = errors.New("block_not_found")
var errReadModelNotFound = errors.New("finalized read model unavailable")

func historyUnavailable(err error) bool {
	return errors.Is(err, errBlockNotFound) || errors.Is(err, errReadModelNotFound)
}

const (
	maxSyncHeightResponseBytes = 64 << 10
	maxSyncBlockResponseBytes  = 128 << 20
	maxSyncErrorResponseBytes  = 4 << 10
)

                         
func (s *Syncer) setStatus(status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
}

                                                 
func (s *Syncer) getLatestHeight(ctx context.Context, node string) (uint64, error) {
	                                         
	url := fmt.Sprintf("%s/heightquery", node)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return 0, err
	}
	setExplorerServiceHeaders(req.Header)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("heightquery request failed: %d", resp.StatusCode)
	}

	body, err := readSyncResponse(resp.Body, maxSyncHeightResponseBytes)
	if err != nil {
		return 0, err
	}

	                         
	var heightResp pb.HeightResponse
	if err := proto.Unmarshal(body, &heightResp); err != nil {
		return 0, fmt.Errorf("failed to unmarshal height response: %v", err)
	}

	                                                    
	return heightResp.LastAcceptedHeight, nil
}

func (s *Syncer) fetchFinalizedBlock(ctx context.Context, node string, height uint64) (*finalizedBlock, error) {
	return s.fetchFinalizedBlockWithClient(ctx, s.httpClient, node, height)
}

func (s *Syncer) fetchFinalizedBlockWithClient(ctx context.Context, client *http.Client, node string, height uint64) (*finalizedBlock, error) {
	url := fmt.Sprintf("%s/getblock", node)

	                         
	reqProto := &pb.GetBlockRequest{Height: height, IncludeReadModel: true}
	reqBody, err := proto.Marshal(reqProto)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-protobuf")
	req.Header.Set("X-Node-Address", "explorer-syncer")
	setExplorerServiceHeaders(req.Header)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, readErr := readSyncResponse(resp.Body, maxSyncErrorResponseBytes)
		if readErr != nil {
			return nil, fmt.Errorf("read getblock error at height %d: %w", height, readErr)
		}
		if resp.StatusCode == http.StatusNotFound {
			                                                                  
			                                                               
			                                                                
			var missing pb.GetBlockResponse
			if proto.Unmarshal(body, &missing) == nil && missing.Block == nil && missing.ReadModel == nil &&
				missing.Error == fmt.Sprintf("Block not found at height %d", height) {
				return nil, fmt.Errorf("%w at height %d", errBlockNotFound, height)
			}
			switch strings.TrimSpace(string(body)) {
			case "Finalized Explorer read model unavailable on this node":
				return nil, fmt.Errorf("%w at height %d", errReadModelNotFound, height)
			}
		}
		return nil, fmt.Errorf("getblock failed: %d - %s", resp.StatusCode, string(body))
	}

	body, err := readSyncResponse(resp.Body, maxSyncBlockResponseBytes)
	if err != nil {
		return nil, err
	}

	var blockResp pb.GetBlockResponse
	if err := proto.Unmarshal(body, &blockResp); err != nil {
		return nil, err
	}

	if blockResp.Error != "" {
		return nil, fmt.Errorf("getblock error: %s", blockResp.Error)
	}

	fb, err := validateFinalizedBlock(s.chainID, height, &blockResp)
	if err != nil {
		return nil, err
	}
	if rawTs := strings.TrimSpace(resp.Header.Get("X-DEX-Block-Observed-At")); rawTs != "" {
		if ts, parseErr := strconv.ParseInt(rawTs, 10, 64); parseErr == nil && ts > 0 {
			fb.ObservedAtMs = ts
		}
	}
	return fb, nil
}

func validateFinalizedBlock(chainID, height uint64, resp *pb.GetBlockResponse) (*finalizedBlock, error) {
	if resp.GetBlock().GetHeader().GetHeight() != height {
		return nil, fmt.Errorf("requested finalized block at height %d, received %d", height, resp.GetBlock().GetHeader().GetHeight())
	}
	if err := db.ValidateObserverBlock(chainID, resp); err != nil {
		return nil, fmt.Errorf("invalid finalized block at height %d: %w", height, err)
	}
	return &finalizedBlock{Block: resp.Block, ReadModel: resp.ReadModel}, nil
}

func setExplorerServiceHeaders(header http.Header) {
	header.Set(config.ExplorerServiceHeader, "explorer")
	if token := config.ExplorerServiceToken(); token != "" {
		header.Set(config.ExplorerServiceTokenHeader, token)
	}
}

func readSyncResponse(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("sync response exceeds %d-byte budget", limit)
	}
	return data, nil
}
