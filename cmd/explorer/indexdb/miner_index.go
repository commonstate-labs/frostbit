package indexdb

import (
	"sort"
	"strings"
)

const maxMinerIndexAddressLen = 128

                                                                                
                                                                                   
func (idb *IndexDB) GetMinerIndexAddresses(indices []uint32) (map[uint32]string, error) {
	if idb == nil || len(indices) == 0 {
		return nil, nil
	}
	idb.mu.RLock()
	defer idb.mu.RUnlock()
	if idb.db == nil {
		return nil, nil
	}
	out := make(map[uint32]string, len(indices))
	seen := make(map[uint32]struct{}, len(indices))
	for _, idx := range indices {
		if _, dup := seen[idx]; dup {
			continue
		}
		seen[idx] = struct{}{}
		val, err := getIndexValue(idb.db, KeyMinerIndex(idx))
		if err != nil {
			return out, err
		}
		if val != "" {
			out[idx] = val
		}
	}
	return out, nil
}

                                                                                     
                                                                                          
func (idb *IndexDB) PutMinerIndexAddresses(entries map[uint32]string) error {
	if idb == nil || len(entries) == 0 {
		return nil
	}
	ordered := make([]uint32, 0, len(entries))
	for idx, raw := range entries {
		addr := strings.TrimSpace(raw)
		if addr == "" || len(addr) > maxMinerIndexAddressLen {
			continue
		}
		ordered = append(ordered, idx)
	}
	if len(ordered) == 0 {
		return nil
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })

	idb.writeMu.Lock()
	defer idb.writeMu.Unlock()
	idb.mu.RLock()
	defer idb.mu.RUnlock()
	if idb.db == nil {
		return nil
	}

	var batch *IndexBatch
	written := 0
	for _, idx := range ordered {
		addr := strings.TrimSpace(entries[idx])
		key := KeyMinerIndex(idx)
		existing, err := getIndexValue(idb.db, key)
		if err != nil {
			if batch != nil {
				_ = batch.Close()
			}
			return err
		}
		if existing == addr {
			continue
		}
		if batch == nil {
			batch = idb.NewBatch()
		}
		if err := batch.Set(key, addr); err != nil {
			_ = batch.Close()
			return err
		}
		written++
	}
	if batch == nil {
		return nil
	}
	defer batch.Close()
	if written == 0 {
		return nil
	}
	return batch.Commit()
}
