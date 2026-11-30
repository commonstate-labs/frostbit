package indexdb

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/cockroachdb/pebble"
)

                                                                             
                                                                             
                                                                    
func (idb *IndexDB) GetRecentTxsWithHeight(txType string, limit int) ([]*TxRecord, uint64, error) {
	snapshot := idb.db.NewSnapshot()
	defer snapshot.Close()
	return recentTxsFromSnapshot(snapshot, txType, limit)
}

type recentTxReader interface {
	Get([]byte) ([]byte, io.Closer, error)
	NewIter(*pebble.IterOptions) (*pebble.Iterator, error)
}

func recentTxSnapshotValue(reader recentTxReader, key string) ([]byte, error) {
	raw, closer, err := reader.Get([]byte(key))
	if err == pebble.ErrNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	value := bytes.Clone(raw)
	return value, closer.Close()
}

func recentTxsFromSnapshot(reader recentTxReader, txType string, limit int) ([]*TxRecord, uint64, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > maxRecentTxPageSize {
		limit = maxRecentTxPageSize
	}
	txType = strings.TrimSpace(txType)
	results := make([]*TxRecord, 0, limit)
	rawHeight, err := recentTxSnapshotValue(reader, KeySyncHeight)
	if err != nil {
		return nil, 0, err
	}
	if len(rawHeight) == 0 {
		return results, 0, nil
	}
	height, err := strconv.ParseUint(string(rawHeight), 10, 64)
	if err != nil {
		return nil, 0, fmt.Errorf("invalid recent transaction sync height: %w", err)
	}
	if height == 0 {
		return results, height, nil
	}
	baseHeight := uint64(1)
	rawHistory, err := recentTxSnapshotValue(reader, KeyHistoryMetadata)
	if err != nil {
		return nil, 0, err
	}
	if len(rawHistory) != 0 {
		var history HistoryMetadata
		if err := json.Unmarshal(rawHistory, &history); err != nil {
			return nil, 0, fmt.Errorf("invalid history metadata: %w", err)
		}
		if history.Version != HistoryMetadataVersion || history.BaseHeight == 0 {
			return nil, 0, fmt.Errorf("invalid history metadata: version=%d base_height=%d", history.Version, history.BaseHeight)
		}
		baseHeight = history.BaseHeight
	}
	if height < baseHeight {
		return results, height, nil
	}

	all := txType == "" || txType == "all"
	lower := []byte(KeyBlockTxPrefix(baseHeight))
	upper := prefixUpperBound([]byte(KeyBlockTxPrefix(height)))
	if !all {
		prefix := KeyTxTypeTxPrefix(txType)
		                                                                      
		                                                                    
		lower = []byte(fmt.Sprintf("%s%020d_", prefix, ^height))
		upper = prefixUpperBound([]byte(fmt.Sprintf("%s%020d_", prefix, ^baseHeight)))
	}
	iter, err := reader.NewIter(&pebble.IterOptions{LowerBound: lower, UpperBound: upper})
	if err != nil {
		return nil, 0, err
	}
	defer iter.Close()
	valid := iter.First
	next := iter.Next
	if all {
		valid = iter.Last
		next = iter.Prev
	}
	type reference struct {
		txID   string
		height uint64
		slot   int
	}
	refs := make([]reference, 0, limit)
	ids := make([]string, 0, limit)
	details := make(map[string]*TxRecord, limit)
	                                                                       
	                                                                             
	                                                                       
	for ok := valid(); ok; ok = next() {
		key, txID := string(iter.Key()), string(iter.Value())
		var h uint64
		var slot int
		var parsed bool
		if all {
			h, slot, parsed = ParseBlockTxKey(key)
		} else {
			h, slot, parsed = ParseTxTypeTxKey(key, txType)
		}
		if !parsed || h < baseHeight || h > height || slot < 0 || slot >= maxIndexedBlockTxs || txID == "" {
			return nil, 0, fmt.Errorf("invalid recent transaction index row %q", key)
		}
		refs = append(refs, reference{txID: txID, height: h, slot: slot})
		if _, exists := details[txID]; !exists {
			ids = append(ids, txID)
			details[txID] = nil
		}
		if len(refs) == limit {
			break
		}
	}
	if err := iter.Error(); err != nil {
		return nil, 0, err
	}
	                                                                            
	                                                                            
	                                                         
	for _, txID := range ids {
		raw, err := recentTxSnapshotValue(reader, KeyTxDetail(txID))
		if err != nil {
			return nil, 0, fmt.Errorf("read recent transaction %q: %w", txID, err)
		}
		var record TxRecord
		if len(raw) == 0 {
			return nil, 0, fmt.Errorf("missing recent transaction detail %q", txID)
		}
		if err := json.Unmarshal(raw, &record); err != nil {
			return nil, 0, fmt.Errorf("invalid recent transaction %q: %w", txID, err)
		}
		if record.TxID != txID || (!all && record.TxType != txType) {
			return nil, 0, fmt.Errorf("mismatched recent transaction detail %q", txID)
		}
		details[txID] = &record
	}
	for _, ref := range refs {
		record := *details[ref.txID]
		record.Height, record.TxIndex = ref.height, ref.slot
		results = append(results, &record)
	}
	return results, height, nil
}
