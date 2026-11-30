package indexdb

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/cockroachdb/pebble"
)

const HistoryMetadataVersion = 1

                                                                              
                                                                               
type HistoryMetadata struct {
	Version      int    `json:"version"`
	BaseHeight   uint64 `json:"base_height"`
	Partial      bool   `json:"partial"`
	Reason       string `json:"reason,omitempty"`
	GapCount     uint64 `json:"gap_count,omitempty"`
	LastGapStart uint64 `json:"last_gap_start,omitempty"`
	LastGapEnd   uint64 `json:"last_gap_end,omitempty"`
}

func (idb *IndexDB) GetHistoryMetadata() (*HistoryMetadata, error) {
	return historyMetadata(idb.db)
}

func historyMetadata(reader pebble.Reader) (*HistoryMetadata, error) {
	raw, err := getIndexValue(reader, KeyHistoryMetadata)
	if err != nil || raw == "" {
		return nil, err
	}
	return parseHistoryMetadata(raw)
}

func parseHistoryMetadata(raw string) (*HistoryMetadata, error) {
	var metadata HistoryMetadata
	if err := json.Unmarshal([]byte(raw), &metadata); err != nil {
		return nil, fmt.Errorf("invalid history metadata: %w", err)
	}
	if metadata.Version != HistoryMetadataVersion || metadata.BaseHeight == 0 {
		return nil, fmt.Errorf("invalid history metadata: version=%d base_height=%d", metadata.Version, metadata.BaseHeight)
	}
	if (metadata.GapCount == 0 && (metadata.LastGapStart != 0 || metadata.LastGapEnd != 0)) ||
		(metadata.GapCount > 0 && (!metadata.Partial || metadata.LastGapStart == 0 || metadata.LastGapEnd < metadata.LastGapStart || metadata.LastGapEnd == math.MaxUint64)) {
		return nil, fmt.Errorf("invalid history gap metadata")
	}
	return &metadata, nil
}

const historyGapPrefix = "history_gap/"
const gapParentPrefix = "history_gap_parent/"
const segmentOpenPrefix = "segment_open/"

func gapKey(prefix string, start uint64) string { return fmt.Sprintf("%s%020d", prefix, start) }

                                                                                 
func intervalAt(r pebble.Reader, prefix string, height uint64) (uint64, uint64, error) {
	it, err := r.NewIter(&pebble.IterOptions{LowerBound: []byte(prefix), UpperBound: prefixUpperBound([]byte(prefix))})
	if err != nil {
		return 0, 0, err
	}
	defer it.Close()
	if !it.SeekLT([]byte(gapKey(prefix, height) + "\x00")) {
		return 0, 0, it.Error()
	}
	start, err := strconv.ParseUint(string(it.Key()[len(prefix):]), 10, 64)
	if err != nil {
		return 0, 0, err
	}
	end, err := strconv.ParseUint(string(it.Value()), 10, 64)
	if err != nil {
		return 0, 0, err
	}
	if end < start {
		return 0, 0, fmt.Errorf("invalid gap range %d..%d", start, end)
	}
	if end < height {
		return 0, 0, nil
	}
	return start, end, nil
}

func (idb *IndexDB) HistoryGapAt(height uint64) (uint64, uint64, error) {
	return intervalAt(idb.db, historyGapPrefix, height)
}

func recordHistoryGap(batch *IndexBatch, history *HistoryMetadata, start, end uint64, nextParent string) error {
	if history.GapCount == math.MaxUint64 || start <= history.LastGapEnd {
		return fmt.Errorf("overlapping or overflowing history gap")
	}
	history.Partial = true
	history.GapCount++
	history.LastGapStart = start
	history.LastGapEnd = end
	raw, err := json.Marshal(history)
	if err != nil {
		return err
	}
	if err = batch.SetBytes(KeyHistoryMetadata, raw); err != nil {
		return err
	}
	if err = batch.Set(gapKey(historyGapPrefix, start), strconv.FormatUint(end, 10)); err != nil {
		return err
	}
	if err = batch.Set(gapKey(gapParentPrefix, end), nextParent); err != nil {
		return err
	}
	return batch.batch.DeleteRange([]byte(segmentOpenPrefix), prefixUpperBound([]byte(segmentOpenPrefix)), nil)
}

                                                                                                    
                                                                                                
func (idb *IndexDB) SetPartialHistoryBase(baseHeight uint64, reason string) error {
	if baseHeight <= 1 {
		return fmt.Errorf("partial history base height must be greater than 1: %d", baseHeight)
	}
	metadata := HistoryMetadata{Version: HistoryMetadataVersion, BaseHeight: baseHeight, Partial: true, Reason: reason}
	raw, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	return idb.Set(KeyHistoryMetadata, string(raw))
}

                                                                                                      
                                                                           
func (idb *IndexDB) IsHistoryEmpty() (bool, error) {
	iter, err := idb.db.NewIter(nil)
	if err != nil {
		return false, err
	}
	defer iter.Close()
	for valid := iter.First(); valid; {
		if strings.HasPrefix(string(iter.Key()), notificationNamespace) {
			valid = iter.SeekGE(prefixUpperBound([]byte(notificationNamespace)))
			continue
		}
		if strings.HasPrefix(string(iter.Key()), recentAssetNamespace) {
			valid = iter.SeekGE(prefixUpperBound([]byte(recentAssetNamespace)))
			continue
		}
		if strings.HasPrefix(string(iter.Key()), holderNamespace) {
			valid = iter.SeekGE(prefixUpperBound([]byte(holderNamespace)))
			continue
		}
		switch string(iter.Key()) {
		case KeySyncNode, KeyHistoryMetadata:
			valid = iter.Next()
			continue
		case KeySyncHeight:
			if string(iter.Value()) == "0" {
				valid = iter.Next()
				continue
			}
			return false, nil
		default:
			return false, nil
		}
	}
	if err := iter.Error(); err != nil && err != pebble.ErrNotFound {
		return false, err
	}
	return true, nil
}
