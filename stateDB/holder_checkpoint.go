package statedb

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"dex/keys"
)

const (
	HolderCheckpointDefaultLimit   = 500
	HolderCheckpointMaxLimit       = 1000
	HolderCheckpointMaxBytes       = 2 << 20
	HolderCheckpointCursorMaxBytes = 4096
)

var ErrInvalidHolderCheckpointQuery = errors.New("invalid holder checkpoint query")

type HolderCheckpointItem struct {
	Key         string `json:"key"`
	ValueBase64 string `json:"value_base64"`
}

type HolderCheckpointPage struct {
	ProjectionVersion uint32                 `json:"projection_version"`
	Height            uint64                 `json:"height"`
	BlockID           string                 `json:"block_id"`
	StateRoot         string                 `json:"state_root"`
	Family            string                 `json:"family"`
	Items             []HolderCheckpointItem `json:"items"`
	HasMore           bool                   `json:"has_more"`
	NextCursor        string                 `json:"next_cursor"`
	                                                                        
	                                                              
	ScannedKeys int `json:"-"`
	ShardSeeks  int `json:"-"`
}

type holderCheckpointCursor struct {
	Version uint8  `json:"v"`
	Height  uint64 `json:"h"`
	Family  string `json:"f"`
	Shard   int    `json:"s"`
	LastKey string `json:"k"`
}

func HolderCheckpointFamilyPrefix(family string) (string, error) {
	switch family {
	case "balance":
		return keys.KeyBalanceFamilyPrefix(), nil
	case "claim_total":
		return keys.KeyAssetClaimTotalFamilyPrefix(), nil
	case "spot_open_order":
		return keys.KeyOrderStatePrefix(), nil
	case "future_open_order":
		return keys.KeyFutureOrderStatePrefix(), nil
	default:
		return "", ErrInvalidHolderCheckpointQuery
	}
}

                                                                                 
                                                                              
                                                                   
func (s *DB) PageHolderCheckpoint(ctx context.Context, height uint64, family, cursor string, limit int) (*HolderCheckpointPage, error) {
	prefix, err := HolderCheckpointFamilyPrefix(family)
	if err != nil || height == 0 || limit < 0 || limit > HolderCheckpointMaxLimit || len(cursor) > HolderCheckpointCursorMaxBytes {
		return nil, ErrInvalidHolderCheckpointQuery
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit == 0 {
		limit = HolderCheckpointDefaultLimit
	}
	position := holderCheckpointCursor{Version: 1, Height: height, Family: family}
	if cursor != "" {
		raw, decodeErr := base64.RawURLEncoding.DecodeString(cursor)
		if decodeErr != nil || json.Unmarshal(raw, &position) != nil || position.Version != 1 || position.Height != height || position.Family != family {
			return nil, ErrInvalidHolderCheckpointQuery
		}
		if !strings.HasPrefix(position.LastKey, prefix) || len(position.LastKey) <= len(prefix) || len(position.LastKey) > 1024 {
			return nil, ErrInvalidHolderCheckpointQuery
		}
	}

	s.mu.RLock()
	if s.store == nil {
		s.mu.RUnlock()
		return nil, fmt.Errorf("state database is closed")
	}
	if position.Shard < 0 || position.Shard >= len(s.shards) || (cursor != "" && shardOf(position.LastKey, s.conf.ShardHexWidth) != s.shards[position.Shard]) {
		s.mu.RUnlock()
		return nil, ErrInvalidHolderCheckpointQuery
	}
	if err := s.validateCheckpointManifestFastLocked(height, false); err != nil {
		s.mu.RUnlock()
		return nil, err
	}
	manifest, err := s.readCheckpointManifest(height)
	if err != nil {
		s.mu.RUnlock()
		return nil, err
	}
	store, err := s.openHolderCheckpointStore(height)
	shards := append([]string(nil), s.shards...)
	s.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	defer store.Close()

	page := &HolderCheckpointPage{ProjectionVersion: 1, Height: height, Family: family,
		StateRoot: "0x" + hex.EncodeToString(manifest.StateRoot), Items: make([]HolderCheckpointItem, 0, limit)}
	stop := errors.New("holder checkpoint page full")
	last := position
	                                                                           
	                                                                         
	remaining := HolderCheckpointMaxBytes - 16*1024
	err = store.View(func(tx kvReader) error {
		applied, err := tx.Get(kMetaLastAppliedHeight())
		if err != nil || len(applied) != 8 || bytesToU64(applied) != height {
			return fmt.Errorf("checkpoint %d applied height mismatch", height)
		}
		blockID, err := tx.Get(kMetaAppliedBlock(height))
		if err != nil || len(blockID) == 0 || len(blockID) > 2048 {
			return fmt.Errorf("checkpoint %d has no bounded applied block identity", height)
		}
		page.BlockID = string(blockID)
		for shard := position.Shard; shard < len(shards); shard++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			after := ""
			if shard == position.Shard && position.LastKey != "" {
				after = strings.TrimPrefix(position.LastKey, prefix)
			}
			physicalPrefix := kState(shards[shard], prefix)
			physicalShardPrefix := string(kStatePrefix(shards[shard]))
			page.ShardSeeks++
			err := tx.IteratePrefix(physicalPrefix, []byte(after), func(key, value []byte) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				page.ScannedKeys++
				if len(page.Items) == limit {
					page.HasMore = true
					return stop
				}
				bizKey := strings.TrimPrefix(string(key), physicalShardPrefix)
				if len(bizKey) > 1024 || base64.StdEncoding.EncodedLen(len(value))+6*len(bizKey)+64 > HolderCheckpointMaxBytes-16*1024 {
					return fmt.Errorf("holder checkpoint record exceeds response budget")
				}
				item := HolderCheckpointItem{Key: bizKey, ValueBase64: base64.StdEncoding.EncodeToString(value)}
				encoded, err := json.Marshal(item)
				if err != nil {
					return err
				}
				if len(encoded)+1 > remaining {
					page.HasMore = true
					return stop
				}
				remaining -= len(encoded) + 1
				page.Items = append(page.Items, item)
				last = holderCheckpointCursor{Version: 1, Height: height, Family: family, Shard: shard, LastKey: bizKey}
				return nil
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, stop) {
		return nil, err
	}
	if page.HasMore {
		if len(page.Items) == 0 {
			return nil, fmt.Errorf("holder checkpoint cannot make pagination progress")
		}
		raw, _ := json.Marshal(last)
		page.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	return page, nil
}
