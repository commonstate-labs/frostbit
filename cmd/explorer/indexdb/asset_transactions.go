package indexdb

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"

	"dex/pb"
	"github.com/cockroachdb/pebble"
)

const AssetTransactionLimit = 1000
const recentAssetNamespace = "asset_recent_v1_"
const recentAssetMetadataKey = recentAssetNamespace + "metadata"

var ErrAssetTransactionsUnavailable = errors.New("asset transactions unavailable")

                                                                             
                                                                              
                                                                             
type AssetTransaction struct {
	TxID        string `json:"tx_id"`
	TxType      string `json:"tx_type"`
	Status      string `json:"status"`
	FromAddress string `json:"from_address,omitempty"`
	ToAddress   string `json:"to_address,omitempty"`
	Amount      string `json:"amount,omitempty"`
	Height      uint64 `json:"height"`
	TxIndex     int    `json:"tx_index"`
}

type AssetTransactionMetadata struct {
	Version       int    `json:"version"`
	Generation    string `json:"generation"`
	SourceNode    string `json:"source_node"`
	FirstHeight   uint64 `json:"first_height"`
	IndexedHeight uint64 `json:"indexed_height"`
	BlockID       string `json:"block_id"`
	Unresolved    uint64 `json:"unresolved_transactions"`
	CoverageGaps  uint64 `json:"coverage_gaps"`
	LastGapStart  uint64 `json:"last_gap_start,omitempty"`
	LastGapEnd    uint64 `json:"last_gap_end,omitempty"`
}

type AssetTransactionsPage struct {
	AssetTransactionMetadata
	AssetID    string             `json:"asset_id"`
	Limit      int                `json:"retention_limit"`
	Retained   int                `json:"retained_count"`
	SyncHeight uint64             `json:"sync_height"`
	Items      []AssetTransaction `json:"items"`
	HasMore    bool               `json:"has_more"`
	NextCursor string             `json:"next_cursor"`
}

type assetTxCursor struct{ Generation, Asset, Last string }
type AssetTransactionWork struct{ Associations, Writes, Evictions, Reads, Scanned, SeenScanned, Bytes int }

func assetTxPrefix(asset string) string {
	return recentAssetNamespace + "row_" + hex.EncodeToString([]byte(asset)) + "_"
}
func assetTxCountKey(asset string) string {
	return recentAssetNamespace + "count_" + hex.EncodeToString([]byte(asset))
}
func assetTxSeenPrefix(asset string) string {
	return recentAssetNamespace + "seen_" + hex.EncodeToString([]byte(asset)) + "_"
}
func assetTxSuffix(height uint64, index int) string {
	return fmt.Sprintf("%020d_%020d", ^height, ^uint64(index))
}

func (idb *IndexDB) GetAssetTransactionMetadata() (*AssetTransactionMetadata, error) {
	raw, err := idb.Get(recentAssetMetadataKey)
	if err != nil || raw == "" {
		return nil, err
	}
	var meta AssetTransactionMetadata
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		return nil, err
	}
	if meta.Version != 1 || meta.Generation == "" || meta.FirstHeight == 0 || meta.IndexedHeight < meta.FirstHeight-1 {
		return nil, ErrAssetTransactionsUnavailable
	}
	return &meta, nil
}

                                                                             
func (idb *IndexDB) ResetAssetTransactions(source string, firstHeight uint64) error {
	if firstHeight == 0 {
		return ErrInvalidHolderQuery
	}
	idb.writeMu.Lock()
	defer idb.writeMu.Unlock()
	var generation [16]byte
	if _, err := rand.Read(generation[:]); err != nil {
		return err
	}
	meta := AssetTransactionMetadata{Version: 1, Generation: hex.EncodeToString(generation[:]), SourceNode: source, FirstHeight: firstHeight, IndexedHeight: firstHeight - 1}
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	batch := idb.db.NewBatch()
	defer batch.Close()
	if err := batch.DeleteRange([]byte(recentAssetNamespace), prefixUpperBound([]byte(recentAssetNamespace)), nil); err != nil {
		return err
	}
	if err := batch.Set([]byte(recentAssetMetadataKey), raw, nil); err != nil {
		return err
	}
	return batch.Commit(pebble.Sync)
}

                                                                             
                                                                           
func (idb *IndexDB) IndexAssetTransactions(block *pb.Block, model *pb.BlockReadModel) (AssetTransactionWork, error) {
	idb.writeMu.Lock()
	defer idb.writeMu.Unlock()
	batch := idb.NewBatch()
	defer batch.Close()
	work, err := idb.applyAssetTransactions(batch, block, model)
	if err != nil {
		return work, err
	}
	return work, batch.Commit()
}

                                                                              
                                                                            
func (idb *IndexDB) SkipAssetTransactionGap(source string, expectedHeight, nextHeight uint64) error {
	idb.writeMu.Lock()
	defer idb.writeMu.Unlock()
	meta, err := idb.GetAssetTransactionMetadata()
	if err != nil {
		return err
	}
	if meta == nil || meta.SourceNode != source || meta.IndexedHeight != expectedHeight || nextHeight <= expectedHeight+1 {
		return ErrAssetTransactionsUnavailable
	}
	meta.CoverageGaps++
	meta.LastGapStart = expectedHeight + 1
	meta.LastGapEnd = nextHeight - 1
	meta.IndexedHeight = nextHeight - 1
	meta.BlockID = ""
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return idb.Set(recentAssetMetadataKey, string(raw))
}

func (idb *IndexDB) applyAssetTransactions(batch *IndexBatch, block *pb.Block, model *pb.BlockReadModel) (AssetTransactionWork, error) {
	var work AssetTransactionWork
	meta, err := idb.GetAssetTransactionMetadata()
	if err != nil || meta == nil {
		return work, err
	}
	if block == nil || block.Header == nil {
		return work, ErrAssetTransactionsUnavailable
	}
	height := block.Header.Height
	if height <= meta.IndexedHeight {
		return work, nil
	}
	if batch.gapStart != 0 && meta.IndexedHeight >= batch.gapStart-1 && meta.IndexedHeight < height-1 {
		meta.CoverageGaps++
		meta.LastGapStart, meta.LastGapEnd = meta.IndexedHeight+1, height-1
		meta.IndexedHeight, meta.BlockID = height-1, ""
	}
	                                                                     
	if height != meta.IndexedHeight+1 {
		return work, nil
	}
	if meta.BlockID != "" && meta.BlockID != block.Header.PrevBlockHash {
		return work, fmt.Errorf("recent asset transaction parent mismatch")
	}
	groups, unresolved := extractAssetTransactions(block, model)
	assets := make([]string, 0, len(groups))
	for asset := range groups {
		assets = append(assets, asset)
	}
	sort.Strings(assets)
	for _, asset := range assets {
		rows := groups[asset]
		work.Associations += len(rows)
		raw, err := idb.Get(assetTxCountKey(asset))
		work.Reads++
		if err != nil {
			return work, err
		}
		count := 0
		if raw != "" {
			count, err = strconv.Atoi(raw)
			if err != nil || count < 0 || count > AssetTransactionLimit {
				return work, fmt.Errorf("invalid asset transaction count")
			}
		}
		prefix := assetTxPrefix(asset)
		seenPrefix := assetTxSeenPrefix(asset)
		if count > 0 {
			rows, err = idb.excludeRetainedAssetTransactions(rows, seenPrefix, count, &work)
			if err != nil {
				return work, err
			}
		}
		if len(rows) >= AssetTransactionLimit {
			                                                                            
			if err := batch.batch.DeleteRange([]byte(prefix), prefixUpperBound([]byte(prefix)), nil); err != nil {
				return work, err
			}
			if err := batch.batch.DeleteRange([]byte(seenPrefix), prefixUpperBound([]byte(seenPrefix)), nil); err != nil {
				return work, err
			}
			work.Evictions += count
			count = 0
			rows = rows[len(rows)-AssetTransactionLimit:]
		} else if excess := count + len(rows) - AssetTransactionLimit; excess > 0 {
			iter, err := idb.db.NewIter(&pebble.IterOptions{LowerBound: []byte(prefix), UpperBound: prefixUpperBound([]byte(prefix))})
			if err != nil {
				return work, err
			}
			valid := iter.Last()
			for i := 0; i < excess; i++ {
				if !valid {
					iter.Close()
					return work, fmt.Errorf("asset transaction count mismatch")
				}
				work.Scanned++
				work.Evictions++
				var old AssetTransaction
				if err := json.Unmarshal(iter.Value(), &old); err != nil {
					iter.Close()
					return work, err
				}
				if err := batch.Delete(seenPrefix + old.TxID); err != nil {
					iter.Close()
					return work, err
				}
				if err := batch.Delete(string(iter.Key())); err != nil {
					iter.Close()
					return work, err
				}
				valid = iter.Prev()
			}
			err = iter.Error()
			iter.Close()
			if err != nil {
				return work, err
			}
			count -= excess
		}
		for _, row := range rows {
			data, err := json.Marshal(row)
			if err != nil {
				return work, err
			}
			key := prefix + assetTxSuffix(row.Height, row.TxIndex)
			if err := batch.SetBytes(key, data); err != nil {
				return work, err
			}
			if err := batch.Set(seenPrefix+row.TxID, ""); err != nil {
				return work, err
			}
			work.Writes++
			work.Bytes += len(key) + len(data) + len(seenPrefix) + len(row.TxID)
		}
		if err := batch.Set(assetTxCountKey(asset), strconv.Itoa(count+len(rows))); err != nil {
			return work, err
		}
	}
	meta.IndexedHeight = height
	meta.BlockID = block.BlockHash
	meta.Unresolved += unresolved
	raw, err := json.Marshal(meta)
	if err != nil {
		return work, err
	}
	return work, batch.SetBytes(recentAssetMetadataKey, raw)
}

                                                                            
                                                                              
                                                                               
func (idb *IndexDB) excludeRetainedAssetTransactions(rows []AssetTransaction, prefix string, count int, work *AssetTransactionWork) ([]AssetTransaction, error) {
	iter, err := idb.db.NewIter(&pebble.IterOptions{LowerBound: []byte(prefix), UpperBound: prefixUpperBound([]byte(prefix))})
	if err != nil {
		return nil, err
	}
	defer iter.Close()
	seen := make(map[string]bool, min(count, len(rows)))
	if len(rows) >= count {
		for ok := iter.First(); ok; ok = iter.Next() {
			if len(seen) >= count {
				return nil, fmt.Errorf("asset transaction marker count exceeds %d", count)
			}
			seen[string(iter.Key()[len(prefix):])] = true
			work.SeenScanned++
		}
	} else {
		ids := make([]string, len(rows))
		for i, row := range rows {
			ids[i] = row.TxID
		}
		sort.Strings(ids)
		for _, id := range ids {
			key := prefix + id
			work.Reads++
			if iter.SeekGE([]byte(key)) && string(iter.Key()) == key {
				seen[id] = true
			}
		}
	}
	if err := iter.Error(); err != nil {
		return nil, err
	}
	kept := rows[:0]
	for _, row := range rows {
		if !seen[row.TxID] {
			kept = append(kept, row)
		}
	}
	return kept, nil
}

func (idb *IndexDB) GetAssetTransactionsPage(ctx context.Context, asset, cursor string, limit int) (*AssetTransactionsPage, error) {
	if !ValidHolderAssetID(asset) || limit < 1 || limit > HolderPageMaximum {
		return nil, ErrInvalidHolderQuery
	}
	if len(cursor) > 2048 {
		return nil, ErrInvalidHolderCursor
	}
	snapshot := idb.db.NewSnapshot()
	defer snapshot.Close()
	get := func(key string) ([]byte, error) {
		data, closer, err := snapshot.Get([]byte(key))
		if err != nil {
			return nil, err
		}
		defer closer.Close()
		return append([]byte(nil), data...), nil
	}
	raw, err := get(recentAssetMetadataKey)
	if err != nil {
		return nil, ErrAssetTransactionsUnavailable
	}
	page := &AssetTransactionsPage{AssetID: asset, Limit: AssetTransactionLimit, Items: []AssetTransaction{}}
	if err = json.Unmarshal(raw, &page.AssetTransactionMetadata); err != nil {
		return nil, err
	}
	idb.mu.RLock()
	source := idb.holderSource
	idb.mu.RUnlock()
	if page.Version != 1 || (source != "" && page.SourceNode != source) || page.IndexedHeight < page.FirstHeight {
		return nil, ErrAssetTransactionsUnavailable
	}
	if raw, err = get(KeySyncHeight); err == nil {
		page.SyncHeight, _ = strconv.ParseUint(string(raw), 10, 64)
	} else if !errors.Is(err, pebble.ErrNotFound) {
		return nil, err
	}
	if raw, err = get(assetTxCountKey(asset)); err == nil {
		page.Retained, err = strconv.Atoi(string(raw))
		if err != nil {
			return nil, err
		}
	} else if !errors.Is(err, pebble.ErrNotFound) {
		return nil, err
	}
	prefix := assetTxPrefix(asset)
	start := prefix
	if cursor != "" {
		var decoded assetTxCursor
		data, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || json.Unmarshal(data, &decoded) != nil || decoded.Generation != page.Generation || decoded.Asset != asset || len(decoded.Last) != 41 {
			return nil, ErrInvalidHolderCursor
		}
		start = prefix + decoded.Last
		if _, err := get(start); err != nil {
			if errors.Is(err, pebble.ErrNotFound) {
				return nil, ErrInvalidHolderCursor
			}
			return nil, err
		}
		start += "\x00"
	}
	iter, err := snapshot.NewIter(&pebble.IterOptions{LowerBound: []byte(prefix), UpperBound: prefixUpperBound([]byte(prefix))})
	if err != nil {
		return nil, err
	}
	defer iter.Close()
	last := ""
	for valid := iter.SeekGE([]byte(start)); valid; valid = iter.Next() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(page.Items) == limit {
			page.HasMore = true
			break
		}
		var row AssetTransaction
		if err := json.Unmarshal(iter.Value(), &row); err != nil {
			return nil, err
		}
		page.Items = append(page.Items, row)
		last = string(iter.Key())[len(prefix):]
	}
	if err := iter.Error(); err != nil {
		return nil, err
	}
	if page.HasMore {
		data, _ := json.Marshal(assetTxCursor{page.Generation, asset, last})
		page.NextCursor = base64.RawURLEncoding.EncodeToString(data)
	}
	return page, nil
}
