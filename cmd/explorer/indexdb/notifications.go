package indexdb

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"dex/keys"
	"dex/pb"
	"dex/queryevents"
	"github.com/cockroachdb/pebble"
)

const notificationNamespace = "explorer_messages_v1/"
const notificationNetworkKey = notificationNamespace + "network"
const notificationCoverageKey = notificationNamespace + "complete_from"
const NotificationLimit = 100

type Notification struct {
	Key    string            `json:"key"`
	Seq    uint64            `json:"seq"`
	Record queryevents.Event `json:"record"`
}
type notificationBucket struct {
	Last  uint64         `json:"last"`
	Items []Notification `json:"items,omitempty"`                                                 
}
type NotificationGroup struct {
	Kind  string `json:"kind"`
	First uint64 `json:"first"`
	Last  uint64 `json:"last"`
}
type NotificationPage struct {
	Address            string              `json:"address"`
	NetworkID          string              `json:"network_id"`
	IndexedHeight      uint64              `json:"indexed_height"`
	Groups             []NotificationGroup `json:"groups"`
	Items              []Notification      `json:"items"`
	Total              int                 `json:"total"`
	Offset             int                 `json:"offset"`
	HasMore            bool                `json:"has_more"`
	NextCursor         string              `json:"next_cursor,omitempty"`
	Partial            bool                `json:"partial"`
	CompleteFromHeight uint64              `json:"complete_from_height"`
	HistoryCoverage    *HistoryMetadata    `json:"history_coverage,omitempty"`
}

func notificationSourceKey(key string) bool {
	return strings.HasPrefix(key, keys.KeyUserActivityFamilyPrefix()) || strings.HasPrefix(key, queryevents.ReceiptPrefix) || strings.HasPrefix(key, queryevents.StateEventPrefix)
}
func notificationOwnerPrefix(owner string) string {
	return notificationNamespace + "group/" + hex.EncodeToString([]byte(strings.ToLower(owner))) + "/"
}
func notificationBucketKey(owner, kind string) string { return notificationOwnerPrefix(owner) + kind }
func notificationRowsPrefix(owner string) string {
	return notificationNamespace + "row/" + hex.EncodeToString([]byte(strings.ToLower(owner))) + "/"
}
func notificationSlotKey(owner, kind string, seq uint64) string {
	return fmt.Sprintf("%s%s/%03d", notificationRowsPrefix(owner), kind, seq%NotificationLimit)
}
func (idb *IndexDB) NotificationsEnabled() bool { return idb != nil && idb.notifications }

func isReferralPayoutNotificationKind(kind string) bool {
	lower := strings.ToLower(kind)
	return strings.Contains(lower, "referral") || strings.Contains(lower, "referrer")
}

                                                                             
                                                                              
                                                                               
func (idb *IndexDB) appendNotifications(batch *IndexBatch, incoming []Notification) error {
	grouped := make(map[string][]Notification)
	for _, n := range incoming {
		if n.Record.Owner == "" || n.Record.Kind == "" || strings.ContainsAny(n.Record.Kind, "/\\") || len(n.Record.Kind) > 96 {
			continue
		}
		                                                                                            
		if isReferralPayoutNotificationKind(n.Record.Kind) {
			continue
		}
		n.Record.Owner = strings.ToLower(n.Record.Owner)
		key := notificationBucketKey(n.Record.Owner, n.Record.Kind)
		grouped[key] = append(grouped[key], n)
	}
	if len(grouped) == 0 {
		return nil
	}
	ordered := make([]string, 0, len(grouped))
	for key := range grouped {
		ordered = append(ordered, key)
	}
	sort.Strings(ordered)
	                                                                         
	                                                                         
	prefix := []byte(notificationNamespace + "group/")
	iter, err := idb.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixUpperBound(prefix)})
	if err != nil {
		return err
	}
	defer iter.Close()
	for _, key := range ordered {
		additions := grouped[key]
		var bucket notificationBucket
		var raw []byte
		if idb.mayHaveIndexKey(key) {
			batch.notificationGroupReads++
			if iter.SeekGE([]byte(key)) && string(iter.Key()) == key {
				raw = iter.Value()
			}
			if err := iter.Error(); err != nil {
				return err
			}
		}
		if len(raw) > 0 {
			if err = json.Unmarshal(raw, &bucket); err != nil {
				return err
			}
		}
		if len(bucket.Items) > 0 {
			return fmt.Errorf("legacy message bucket was not migrated")
		}
		seen := make(map[string]bool, len(additions))
		var slots [NotificationLimit]*Notification
		for _, n := range additions {
			if seen[n.Key] {
				continue
			}
			seen[n.Key] = true
			bucket.Last++
			n.Seq = bucket.Last
			copy := n
			slots[n.Seq%NotificationLimit] = &copy
		}
		for _, n := range slots {
			if n == nil {
				continue
			}
			raw, err := json.Marshal(n)
			if err != nil {
				return err
			}
			if err = batch.SetBytes(notificationSlotKey(n.Record.Owner, n.Record.Kind, n.Seq), raw); err != nil {
				return err
			}
		}
		data, err := json.Marshal(bucket)
		if err != nil {
			return err
		}
		if err = batch.SetBytes(key, data); err != nil {
			return err
		}
	}
	return nil
}

func (idb *IndexDB) indexNotifications(batch *IndexBatch, block *pb.Block, model *pb.BlockReadModel) error {
	network, err := idb.Get(notificationNetworkKey)
	if err != nil {
		return err
	}
	if network == "" {
		                                                                        
		                                                                            
		sum := sha256.Sum256([]byte(block.BlockHash))
		if err = batch.Set(notificationNetworkKey, hex.EncodeToString(sum[:])); err != nil {
			return err
		}
	}
	events, err := extractNotifications(block, model)
	if err != nil {
		return err
	}
	return idb.appendNotifications(batch, events)
}

                                                                               
                                                                          
                                                                          
func (idb *IndexDB) GetNotifications(address, kind, cursor string, limit, offset int, catalog bool) (*NotificationPage, error) {
	if len(cursor) > 160 {
		return nil, fmt.Errorf("invalid message cursor")
	}
	snapshot := idb.db.NewSnapshot()
	defer snapshot.Close()
	get := func(key string) (string, error) { return getIndexValue(snapshot, key) }
	p := &NotificationPage{Address: address, Items: []Notification{}, Groups: []NotificationGroup{}, Offset: offset}
	var err error
	p.NetworkID, err = get(notificationNetworkKey)
	if err != nil {
		return nil, err
	}
	h, err := get(KeySyncHeight)
	if err != nil {
		return nil, err
	}
	_, _ = fmt.Sscan(h, &p.IndexedHeight)
	coverage, err := get(notificationCoverageKey)
	if err != nil {
		return nil, err
	}
	_, _ = fmt.Sscan(coverage, &p.CompleteFromHeight)
	p.Partial = p.CompleteFromHeight > 1
	hist, err := get(KeyHistoryMetadata)
	if err != nil {
		return nil, err
	}
	if hist != "" {
		m, err := parseHistoryMetadata(hist)
		if err != nil {
			return nil, err
		}
		if m.Partial {
			p.Partial = true
			p.CompleteFromHeight = max(p.CompleteFromHeight, m.BaseHeight)
			if m.GapCount > 0 {
				p.HistoryCoverage = m
				p.CompleteFromHeight = max(p.CompleteFromHeight, m.LastGapEnd+1)
			}
		}
	}
	prefix := notificationOwnerPrefix(address)
	lower, upper := []byte(prefix), prefixUpperBound([]byte(prefix))
	if kind != "" && !catalog {
		lower = []byte(prefix + kind)
		upper = append(append([]byte(nil), lower...), 0)
	}
	iter, err := snapshot.NewIter(&pebble.IterOptions{LowerBound: lower, UpperBound: upper})
	if err != nil {
		return nil, err
	}
	defer iter.Close()
	groups := make(map[string]NotificationGroup)
	for ok := iter.First(); ok; ok = iter.Next() {
		k := strings.TrimPrefix(string(iter.Key()), prefix)
		var b notificationBucket
		if err = json.Unmarshal(iter.Value(), &b); err != nil {
			return nil, err
		}
		first := uint64(0)
		if b.Last > 0 {
			first = 1
			if b.Last > NotificationLimit {
				first = b.Last - NotificationLimit + 1
			}
		}
		g := NotificationGroup{Kind: k, First: first, Last: b.Last}
		p.Groups = append(p.Groups, g)
		groups[k] = g
	}
	if err = iter.Error(); err != nil {
		return nil, err
	}
	if !catalog && len(groups) > 0 {
		rowsPrefix := notificationRowsPrefix(address)
		if kind != "" {
			rowsPrefix += kind + "/"
		}
		rows, err := snapshot.NewIter(&pebble.IterOptions{LowerBound: []byte(rowsPrefix), UpperBound: prefixUpperBound([]byte(rowsPrefix))})
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for ok := rows.First(); ok; ok = rows.Next() {
			var n Notification
			if err := json.Unmarshal(rows.Value(), &n); err != nil {
				return nil, err
			}
			g, ok := groups[n.Record.Kind]
			if ok && n.Seq >= g.First && n.Seq <= g.Last {
				p.Items = append(p.Items, n)
			}
		}
		if err := rows.Error(); err != nil {
			return nil, err
		}
	}
	sort.Slice(p.Items, func(i, j int) bool { return notificationOrder(p.Items[i]) > notificationOrder(p.Items[j]) })
	p.Total = len(p.Items)
	start := 0
	if cursor != "" {
		for start < len(p.Items) && notificationOrder(p.Items[start]) >= cursor {
			start++
		}
	} else if offset > 0 {
		start = offset
	}
	if start > len(p.Items) {
		start = len(p.Items)
	}
	if limit < 1 || limit > 500 {
		limit = 100
	}
	end := start + limit
	if end > len(p.Items) {
		end = len(p.Items)
	}
	p.HasMore = end < len(p.Items)
	p.Items = p.Items[start:end]
	if p.HasMore && len(p.Items) > 0 {
		p.NextCursor = notificationOrder(p.Items[len(p.Items)-1])
	}
	return p, nil
}
func notificationOrder(n Notification) string {
	return fmt.Sprintf("%020d/%s/%020d", n.Record.Height, n.Record.Kind, n.Seq)
}
