package db

import (
	"dex/keys"
	"dex/witness"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cockroachdb/pebble"
)

func witnessPendingKey(s witness.HistorySource) string {
	return fmt.Sprintf("%s%020d/%s", keys.WitnessHistoryPendingPrefix(), s.Height, hex.EncodeToString([]byte(s.Request.RequestId)))
}

                                                                          
                                                                       
func (m *Manager) prepareWitnessHistoryPending(height uint64, blockID string, updates []interface{}) error {
	var batch *pebble.Batch
	defer func() {
		if batch != nil {
			_ = batch.Close()
		}
	}()
	for _, u := range updates {
		op, ok := u.(stateWriteOp)
		if !ok || !strings.HasPrefix(op.GetKey(), keys.WitnessHistoryPrefix()+"source/") {
			continue
		}
		if op.IsDel() {
			return fmt.Errorf("cannot delete witness history source")
		}
		var src witness.HistorySource
		if err := json.Unmarshal(op.GetValue(), &src); err != nil {
			return err
		}
		if src.Request == nil || op.GetKey() != witness.HistorySourceKey(src.Request.RequestId) || src.Height != height || src.BlockID != blockID || height == 0 || blockID == "" {
			return fmt.Errorf("invalid witness history commit identity")
		}
		if batch == nil {
			store, err := m.dbForStorageClass(keys.StorageRuntime)
			if err != nil {
				return err
			}
			batch = store.NewBatch()
		}
		if err := batch.Set([]byte(witnessPendingKey(src)), op.GetValue(), nil); err != nil {
			return err
		}
		if batch.Count() >= 10000 || len(batch.Repr()) >= 4<<20 {
			if err := batch.Commit(pebble.Sync); err != nil {
				return err
			}
			_ = batch.Close()
			batch = nil
		}
	}
	if batch == nil {
		return nil
	}
	return batch.Commit(pebble.Sync)
}

func (m *Manager) ackWitnessHistoryTasks(tasks []WriteTask) error {
	store, err := m.dbForStorageClass(keys.StorageRuntime)
	if err != nil {
		return err
	}
	batch := store.NewBatch()
	defer batch.Close()
	for _, task := range tasks {
		if !strings.HasPrefix(string(task.Key), keys.WitnessHistoryPrefix()+"source/") {
			continue
		}
		var src witness.HistorySource
		if err = json.Unmarshal(task.Value, &src); err != nil {
			return err
		}
		if src.Height == 0 || src.BlockID == "" {
			continue
		}
		if src.Request == nil {
			return fmt.Errorf("missing witness history request")
		}
		if err = batch.Delete([]byte(witnessPendingKey(src)), nil); err != nil {
			return err
		}
	}
	if batch.Count() == 0 {
		return nil
	}
	return batch.Commit(pebble.Sync)
}

                                                                           
                                                                                
func (m *Manager) recoverWitnessHistoryPending() error {
	runtimeStore, err := m.dbForStorageClass(keys.StorageRuntime)
	if err != nil {
		return err
	}
	prefix := []byte(keys.WitnessHistoryPendingPrefix())
	it, err := runtimeStore.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixUpperBound(prefix)})
	if err != nil {
		return err
	}
	defer it.Close()
	if !it.First() {
		return it.Error()
	}
	applied, _, err := m.GetFinalizedStateHeight()
	if err != nil {
		return err
	}
	query, err := m.dbForStorageClass(keys.StorageQuery)
	if err != nil {
		return err
	}
	sources := map[string][]byte{}
	tasks := []WriteTask{}
	var lastHeight uint64
	lastID := ""
	bytes := 0
	flush := func() error {
		if _, e := persistWitnessHistorySources(query, sources, false, 4<<20); e != nil {
			return e
		}
		if e := m.ackWitnessHistoryTasks(tasks); e != nil {
			return e
		}
		sources = map[string][]byte{}
		tasks = nil
		bytes = 0
		return nil
	}
	for ok := true; ok; ok = it.Next() {
		raw := append([]byte(nil), it.Value()...)
		var src witness.HistorySource
		if err = json.Unmarshal(raw, &src); err != nil {
			return err
		}
		if src.Request == nil || src.Height == 0 || src.BlockID == "" || string(it.Key()) != witnessPendingKey(src) {
			return fmt.Errorf("invalid pending witness history")
		}
		                                                                        
		                                                                       
		if src.Height != lastHeight {
			if err = flush(); err != nil {
				return err
			}
			lastHeight = src.Height
			lastID = ""
			if src.Height <= applied {
				var exists bool
				lastID, exists, err = m.FinalizedStateBlockID(src.Height)
				if err != nil {
					return err
				}
				if !exists {
					return fmt.Errorf("missing witness history commit identity at %d", src.Height)
				}
			}
		}
		key := witness.HistorySourceKey(src.Request.RequestId)
		tasks = append(tasks, WriteTask{Key: []byte(key), Value: raw, Op: OpSet})
		                                                                  
		                                                                       
		if src.Height <= applied && lastID == src.BlockID {
			sources[key] = raw
			bytes += len(raw)
		}
		if len(tasks) >= 128 || bytes >= 4<<20 {
			if err = flush(); err != nil {
				return err
			}
		}
	}
	if err = it.Error(); err != nil {
		return err
	}
	return flush()
}
