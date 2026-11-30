package indexdb

import (
	"encoding/json"
	"sort"
	"strings"

	"dex/keys"
)

const (
	defaultReadModelActivityLimit = 50
	defaultReadModelOrderLimit    = 100
	maxReadModelQueryLimit        = 500
	maxReadModelActivityOffset    = 5000
)

type UserActivityItem struct {
	Key    string          `json:"key"`
	Record json.RawMessage `json:"record"`
}

type UserActivityPage struct {
	Items   []UserActivityItem `json:"items"`
	Total   int                `json:"total"`
	Offset  int                `json:"offset"`
	Limit   int                `json:"limit"`
	HasMore bool               `json:"has_more"`
}

                                                                          
                                                                           
func (idb *IndexDB) GetUserActivities(address, kind string, limit, offset int) (*UserActivityPage, error) {
	limit = boundedReadModelLimit(limit, defaultReadModelActivityLimit)
	if offset < 0 {
		offset = 0
	}
	if offset > maxReadModelActivityOffset {
		offset = maxReadModelActivityOffset
	}
	scanLimit := offset + limit + 1
	page := &UserActivityPage{Items: make([]UserActivityItem, 0, limit), Offset: offset, Limit: limit}

	if kind == "" {
		rows, err := idb.ScanPrefixReverse(keys.KeyUserActivityPrefix(address), scanLimit)
		if err != nil {
			return nil, err
		}
		rows = offsetRows(rows, offset)
		if len(rows) > limit {
			page.HasMore = true
			rows = rows[:limit]
		}
		for _, row := range rows {
			page.Items = append(page.Items, UserActivityItem{Key: row.Key, Record: json.RawMessage([]byte(row.Value))})
		}
	} else {
		refs, err := idb.ScanPrefix(keys.KeyUserActivityKindIndexPrefix(address, kind), scanLimit)
		if err != nil {
			return nil, err
		}
		refs = offsetRows(refs, offset)
		if len(refs) > limit {
			page.HasMore = true
			refs = refs[:limit]
		}
		for _, ref := range refs {
			if ref.Value == "" {
				continue
			}
			raw, err := idb.Get(ref.Value)
			if err != nil {
				return nil, err
			}
			if raw == "" {
				continue
			}
			page.Items = append(page.Items, UserActivityItem{Key: ref.Value, Record: json.RawMessage([]byte(raw))})
		}
	}
	page.Total = page.Offset + len(page.Items)
	if page.HasMore {
		page.Total++
	}
	return page, nil
}

                                                                           
                                                                               
                                             
func (idb *IndexDB) ScanSpotAccountOrders(address, pair, status string, limit int) (map[string][]byte, error) {
	return idb.scanAccountOrders(address, pair, status, limit, keys.SpotAccountOrderStatusKeys(), keys.KeySpotAccountOrderPrefix, keys.KeySpotAccountOrderRecentPrefix)
}

func (idb *IndexDB) ScanFutureAccountOrders(address, pair, status string, limit int) (map[string][]byte, error) {
	return idb.scanAccountOrders(address, pair, status, limit, keys.FutureAccountOrderStatusKeys(), keys.KeyFutureAccountOrderPrefix, keys.KeyFutureAccountOrderRecentPrefix)
}

                                                                            
                                                                        
func (idb *IndexDB) scanAccountOrders(address, pair, status string, limit int, statuses []string, primary func(string, string, string) string, recent func(string, string) string) (map[string][]byte, error) {
	limit = boundedReadModelLimit(limit, defaultReadModelOrderLimit)
	if status != "" && status != "all" {
		statuses = []string{status}
	}
	snapshot := idb.db.NewSnapshot()
	defer snapshot.Close()
	history, err := historyMetadata(snapshot)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte)
	var targets []KV
	for _, bucket := range statuses {
		ns := ""
		if bucket == "open" && history != nil && history.GapCount > 0 {
			ns = segmentOpenPrefix
		}
		prefix := primary(address, pair, bucket)
		if pair == "" {
			prefix = recent(address, bucket)
		}
		rows, err := scanSnapshotPrefixAfter(snapshot, ns+prefix, "", limit)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			key := strings.TrimPrefix(row.Key, ns)
			if pair != "" {
				out[key] = []byte(row.Value)
			} else if row.Value != "" {
				targets = append(targets, KV{Key: key, Value: ns + row.Value})
			}
		}
	}
	if len(targets) == 0 {
		return out, nil
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].Value < targets[j].Value })
	iter, err := snapshot.NewIter(nil)
	if err != nil {
		return nil, err
	}
	defer iter.Close()
	for _, target := range targets {
		if iter.SeekGE([]byte(target.Value)) && string(iter.Key()) == target.Value {
			out[target.Key] = append([]byte(nil), iter.Value()...)
		}
	}
	return out, iter.Error()
}

func offsetRows(rows []KV, offset int) []KV {
	if offset >= len(rows) {
		return rows[len(rows):]
	}
	return rows[offset:]
}

func boundedReadModelLimit(limit, fallback int) int {
	if limit <= 0 {
		return fallback
	}
	if limit > maxReadModelQueryLimit {
		return maxReadModelQueryLimit
	}
	return limit
}
