package indexdb

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"dex/keys"
	"github.com/cockroachdb/pebble"
)

                                                                          
                                                                               
                                                                     
func (idb *IndexDB) EnableNotifications() error {
	idb.writeMu.Lock()
	defer idb.writeMu.Unlock()
	if err := idb.migrateNotificationSlots(); err != nil {
		return err
	}
	complete, err := idb.Get(notificationNamespace + "migration_complete")
	if err != nil {
		return err
	}
	if complete == "1" {
		idb.notifications = true
		return nil
	}
	prefix := []byte(keys.KeyUserActivityFamilyPrefix())
	iter, err := idb.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixUpperBound(prefix)})
	if err != nil {
		return err
	}
	batch := idb.NewBatch()
	defer func() { batch.Close() }()
	pending := make([]Notification, 0, 1000)
	count := 0
	flush := func() error {
		if err := idb.appendNotifications(batch, pending); err != nil {
			return err
		}
		if err := batch.Commit(); err != nil {
			return err
		}
		batch.Close()
		batch = idb.NewBatch()
		pending = pending[:0]
		count = 0
		return nil
	}
	for ok := iter.First(); ok; ok = iter.Next() {
		key := string(iter.Key())
		if e, ok := activityEvent(key, iter.Value()); ok {
			sum := sha256.Sum256([]byte("legacy/" + key))
			pending = append(pending, Notification{Key: hex.EncodeToString(sum[:]), Record: e})
		}
		if err = batch.Delete(key); err != nil {
			iter.Close()
			return err
		}
		count++
		if count >= 1000 {
			if err = flush(); err != nil {
				iter.Close()
				return err
			}
		}
	}
	err = iter.Error()
	iter.Close()
	if err != nil {
		return err
	}
	if count > 0 {
		if err = flush(); err != nil {
			return err
		}
	}
	                                                                             
	                                                                             
	prefix = []byte("height_manifest_")
	iter, err = idb.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixUpperBound(prefix)})
	if err != nil {
		return err
	}
	for ok := iter.First(); ok; ok = iter.Next() {
		var m heightManifest
		if err = json.Unmarshal(iter.Value(), &m); err != nil {
			iter.Close()
			return err
		}
		old := len(m.Keys) + len(m.OwnedKeys)
		kept := m.Keys[:0]
		for _, key := range m.Keys {
			if !notificationSourceKey(key) {
				kept = append(kept, key)
			}
		}
		m.Keys = kept
		owned := m.OwnedKeys[:0]
		for _, item := range m.OwnedKeys {
			if !notificationSourceKey(item.Key) {
				owned = append(owned, item)
			} else {
				if err = batch.Delete(KeyReadModelOwner(item.Key)); err != nil {
					iter.Close()
					return err
				}
			}
		}
		m.OwnedKeys = owned
		if old == len(m.Keys)+len(m.OwnedKeys) {
			continue
		}
		raw, e := json.Marshal(m)
		if e != nil {
			iter.Close()
			return e
		}
		if err = batch.SetBytes(string(iter.Key()), raw); err != nil {
			iter.Close()
			return err
		}
		count++
		if count >= 250 {
			if err = flush(); err != nil {
				iter.Close()
				return err
			}
		}
	}
	err = iter.Error()
	iter.Close()
	if err != nil {
		return err
	}
	if count > 0 {
		if err = flush(); err != nil {
			return err
		}
	}
	network, err := idb.Get(notificationNetworkKey)
	if err != nil {
		return err
	}
	if network == "" {
		h, e := idb.GetSyncHeight()
		if e != nil {
			return e
		}
		if h > 0 {
			anchor, e := idb.GetBlockHash(h)
			if e != nil {
				return e
			}
			if strings.TrimSpace(anchor) == "" {
				return fmt.Errorf("message migration missing canonical anchor at %d", h)
			}
			sum := sha256.Sum256([]byte("migrated/" + anchor))
			if err = idb.Set(notificationNetworkKey, hex.EncodeToString(sum[:])); err != nil {
				return err
			}
		}
	}
	coverage, err := idb.Get(notificationCoverageKey)
	if err != nil {
		return err
	}
	if coverage == "" {
		h, err := idb.GetSyncHeight()
		if err != nil {
			return err
		}
		if err := idb.Set(notificationCoverageKey, fmt.Sprint(h+1)); err != nil {
			return err
		}
	}
	if err := idb.Set(notificationNamespace+"migration_complete", "1"); err != nil {
		return err
	}
	idb.notifications = true
	return nil
}

                                                                         
                                                                               
                                                                             
func (idb *IndexDB) migrateNotificationSlots() error {
	marker := notificationNamespace + "slots_v1"
	version, err := idb.Get(marker)
	if err != nil || version == "1" {
		return err
	}
	prefix := []byte(notificationNamespace + "group/")
	iter, err := idb.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixUpperBound(prefix)})
	if err != nil {
		return err
	}
	defer iter.Close()
	batch := idb.NewBatch()
	defer func() { batch.Close() }()
	groups, bytes := 0, 0
	flush := func() error {
		if err := batch.Commit(); err != nil {
			return err
		}
		batch.Close()
		batch = idb.NewBatch()
		groups, bytes = 0, 0
		return nil
	}
	for ok := iter.First(); ok; ok = iter.Next() {
		var bucket notificationBucket
		if err := json.Unmarshal(iter.Value(), &bucket); err != nil {
			return err
		}
		if len(bucket.Items) == 0 {
			continue
		}
		if len(bucket.Items) > NotificationLimit {
			return fmt.Errorf("oversized legacy message bucket")
		}
		for _, n := range bucket.Items {
			if n.Seq == 0 || n.Seq > bucket.Last || bucket.Last-n.Seq >= NotificationLimit {
				return fmt.Errorf("invalid legacy message sequence")
			}
			raw, err := json.Marshal(n)
			if err != nil {
				return err
			}
			if err := batch.SetBytes(notificationSlotKey(n.Record.Owner, n.Record.Kind, n.Seq), raw); err != nil {
				return err
			}
			bytes += len(raw)
		}
		bucket.Items = nil
		raw, err := json.Marshal(bucket)
		if err != nil {
			return err
		}
		if err := batch.SetBytes(string(iter.Key()), raw); err != nil {
			return err
		}
		groups++
		if groups >= 100 || bytes >= 8<<20 {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := iter.Error(); err != nil {
		return err
	}
	if err := batch.Set(marker, "1"); err != nil {
		return err
	}
	return batch.Commit()
}
