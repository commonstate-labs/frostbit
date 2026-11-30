package db

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"dex/keys"
	"dex/pb"
	"dex/witness"
	"github.com/cockroachdb/pebble"
	"google.golang.org/protobuf/proto"
)

var ErrWitnessHistoryCursor = errors.New("invalid witness history cursor")

func (manager *Manager) WitnessHistoryDetail(owner, id string) (*witness.HistorySource, error) {
	manager.rechargeQueryIndexMu.RLock()
	defer manager.rechargeQueryIndexMu.RUnlock()
	if manager.rechargeQueryIndexErr != nil {
		return nil, manager.rechargeQueryIndexErr
	}
	store, err := manager.dbForStorageClass(keys.StorageQuery)
	if err != nil {
		return nil, err
	}
	raw, closer, err := store.Get([]byte(witness.HistorySourceKey(id)))
	if err == pebble.ErrNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	var src witness.HistorySource
	if err = json.Unmarshal(raw, &src); err != nil {
		return nil, err
	}
	for _, r := range witness.HistoryRows(src) {
		if r.Owner == owner {
			return &src, nil
		}
	}
	return nil, nil
}

type WitnessHistoryPage struct {
	Items      []witness.HistoryRow    `json:"items"`
	NextCursor string                  `json:"next_cursor,omitempty"`
	HasMore    bool                    `json:"has_more"`
	Coverage   witness.HistoryCoverage `json:"coverage"`
	Scanned    int                     `json:"-"`
	ReadKeys   int                     `json:"-"`
}
type witnessHistoryCursor struct {
	Filter     string `json:"f"`
	After      string `json:"a"`
	Upper      string `json:"u"`
	Generation uint64 `json:"g"`
}

                                                                            
                                                                           
                                                                             
func persistWitnessHistorySources(store *pebble.DB, sources map[string][]byte, rebuild bool, byteLimit int) (int, error) {
	if len(sources) == 0 {
		return 0, nil
	}
	ordered := make([]string, 0, len(sources))
	for k := range sources {
		ordered = append(ordered, k)
	}
	sort.Strings(ordered)
	previous := map[string][]byte{}
	if !rebuild {
		if err := readKVKeysFromPebble(store, ordered, previous); err != nil {
			return 0, err
		}
	}
	batch := store.NewBatch()
	defer func() { _ = batch.Close() }()
	commits := 0
	flush := func() error {
		if batch.Count() == 0 {
			return nil
		}
		if err := batch.Commit(pebble.Sync); err != nil {
			return err
		}
		_ = batch.Close()
		batch = store.NewBatch()
		commits++
		return nil
	}
	for _, key := range ordered {
		var old, next witness.HistorySource
		if raw := previous[key]; len(raw) > 0 {
			if err := json.Unmarshal(raw, &old); err != nil {
				return commits, err
			}
		}
		if err := json.Unmarshal(sources[key], &next); err != nil {
			return commits, err
		}
		if next.Request == nil || key != witness.HistorySourceKey(next.Request.RequestId) {
			return commits, fmt.Errorf("invalid witness history source identity")
		}
		                                                                      
		                                                                      
		if next.Height == 0 && old.Request != nil &&
			(next.Request.Status == pb.RechargeRequestStatus_RECHARGE_FINALIZED || next.Request.Status == pb.RechargeRequestStatus_RECHARGE_REJECTED) &&
			len(next.Request.SelectedWitnesses) == 0 && len(next.Request.CaseCollateral) == 0 && len(next.Request.Votes) == 0 {
			full := proto.Clone(old.Request).(*pb.RechargeRequest)
			full.Status, full.FinalizeHeight = next.Request.Status, next.Request.FinalizeHeight
			next.Request = full
			if next.Challenge == nil {
				next.Challenge = old.Challenge
			}
			next.Height, next.BlockID = old.Height, old.BlockID
		}
		witness.MergeHistoryParticipants(old, &next)
		                                                                         
		if !rebuild && next.Height > 0 && old.Height > next.Height {
			continue
		}
		if len(witness.HistoryRows(next)) == 0 && len(witness.HistoryRows(old)) == 0 {
			continue
		}
		puts, dels, err := witness.HistoryMutations(old, next)
		if err != nil {
			return commits, err
		}
		for _, k := range dels {
			if err = batch.Delete([]byte(k), nil); err != nil {
				return commits, err
			}
		}
		ks := make([]string, 0, len(puts))
		for k := range puts {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		for _, k := range ks {
			if err = batch.Set([]byte(k), puts[k], nil); err != nil {
				return commits, err
			}
		}
		                                                                         
		if len(batch.Repr()) >= byteLimit || batch.Count() >= 10000 {
			if err = flush(); err != nil {
				return commits, err
			}
		}
	}
	err := flush()
	return commits, err
}

func splitWitnessHistoryTasks(tasks []WriteTask) ([]WriteTask, map[string][]byte, error) {
	var sources map[string][]byte
	prefix := keys.WitnessHistoryPrefix() + "source/"
	for _, task := range tasks {
		if strings.HasPrefix(string(task.Key), prefix) {
			if task.Op != OpSet {
				return nil, nil, fmt.Errorf("witness history source deletion is not supported")
			}
			if sources == nil {
				sources = map[string][]byte{}
			}
			key := string(task.Key)
			value := task.Value
			if prior := sources[key]; len(prior) > 0 {
				var old, next witness.HistorySource
				if err := json.Unmarshal(prior, &old); err != nil {
					return nil, nil, err
				}
				if err := json.Unmarshal(value, &next); err != nil {
					return nil, nil, err
				}
				witness.MergeHistoryParticipants(old, &next)
				var err error
				value, err = json.Marshal(next)
				if err != nil {
					return nil, nil, err
				}
			}
			sources[key] = value
		}
	}
	if len(sources) == 0 {
		return tasks, nil, nil
	}
	other := make([]WriteTask, 0, len(tasks)-len(sources))
	for _, task := range tasks {
		if !strings.HasPrefix(string(task.Key), prefix) {
			other = append(other, task)
		}
	}
	return other, sources, nil
}

                                                                              
                                                                               
                                                                             
func (manager *Manager) rebuildWitnessHistoryLocked(force bool) error {
	if err := manager.recoverWitnessHistoryPending(); err != nil {
		return err
	}
	store, err := manager.dbForStorageClass(keys.StorageQuery)
	if err != nil {
		return err
	}
	coverage := witness.HistoryCoverage{Version: 1, CompleteFromHeight: 1}
	existed := false
	if raw, c, e := store.Get([]byte(witness.HistoryMetadataKey())); e == nil {
		existed = true
		err = json.Unmarshal(raw, &coverage)
		_ = c.Close()
		if err != nil {
			return err
		}
		if !force && coverage.Version == 1 {
			return nil
		}
	} else if e != pebble.ErrNotFound {
		return e
	}
	height, _, err := manager.GetFinalizedStateHeight()
	if err != nil {
		return err
	}
	if !existed && height > 0 {
		coverage.Partial = true
		coverage.CompleteFromHeight = height + 1
	}
	coverage.Generation++
	coverage.Version = 0
	marker, _ := json.Marshal(coverage)
	if err = store.Set([]byte(witness.HistoryMetadataKey()), marker, pebble.Sync); err != nil {
		return err
	}
	for _, family := range []string{"index/", "row/", "lookup/"} {
		p := []byte(keys.WitnessHistoryPrefix() + family)
		if err = store.DeleteRange(p, prefixUpperBound(p), pebble.Sync); err != nil {
			return err
		}
	}
	pending := map[string][]byte{}
	pendingBytes := 0
	fresh := true
	flush := func() error {
		_, e := persistWitnessHistorySources(store, pending, fresh, 4<<20)
		pending = map[string][]byte{}
		pendingBytes = 0
		return e
	}
	write := func(src witness.HistorySource) error {
		if src.Request == nil || src.Request.RequestId == "" {
			return fmt.Errorf("invalid witness history rebuild request")
		}
		raw, e := json.Marshal(src)
		if e != nil {
			return e
		}
		pending[witness.HistorySourceKey(src.Request.RequestId)] = raw
		pendingBytes += len(raw)
		if len(pending) >= 128 || pendingBytes >= 4<<20 {
			return flush()
		}
		return nil
	}
	                                                                       
	prefix := []byte(keys.WitnessHistoryPrefix() + "source/")
	iter, err := store.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixUpperBound(prefix)})
	if err != nil {
		return err
	}
	for ok := iter.First(); ok; ok = iter.Next() {
		var src witness.HistorySource
		if err = json.Unmarshal(iter.Value(), &src); err != nil {
			break
		}
		if err = write(src); err != nil {
			break
		}
	}
	if err == nil {
		err = iter.Error()
	}
	_ = iter.Close()
	if err != nil {
		return err
	}
	if err = flush(); err != nil {
		return err
	}
	fresh = false
	requests := []*pb.RechargeRequest{}
	requestBytes := 0
	flushRequests := func() error {
		readSet := map[string]bool{}
		for _, r := range requests {
			if r.ChallengeId != "" {
				readSet[keys.KeyChallengeRecord(r.ChallengeId)] = true
				readSet[keys.KeyArchiveChallengeRecord(r.ChallengeId)] = true
			}
		}
		readKeys := make([]string, 0, len(readSet))
		for k := range readSet {
			readKeys = append(readKeys, k)
		}
		sort.Strings(readKeys)
		values, e := manager.GetKVs(readKeys)
		if e != nil {
			return e
		}
		for _, r := range requests {
			src := witness.HistorySource{Request: r}
			if r.ChallengeId != "" {
				raw := values[keys.KeyArchiveChallengeRecord(r.ChallengeId)]
				if len(raw) == 0 {
					raw = values[keys.KeyChallengeRecord(r.ChallengeId)]
				}
				if len(raw) > 0 {
					src.Challenge = &pb.ChallengeRecord{}
					if e = proto.Unmarshal(raw, src.Challenge); e != nil {
						return e
					}
				}
			}
			if e = write(src); e != nil {
				return e
			}
		}
		requests = nil
		requestBytes = 0
		return flush()
	}
	visit := func(raw []byte) error {
		var req pb.RechargeRequest
		if e := proto.Unmarshal(raw, &req); e != nil {
			return e
		}
		requests = append(requests, &req)
		requestBytes += len(raw)
		if len(requests) >= 128 || requestBytes >= 4<<20 {
			return flushRequests()
		}
		return nil
	}
	archive, err := manager.dbForKVKey(keys.KeyArchiveRechargeRequest(""))
	if err != nil {
		return err
	}
	prefix = []byte(keys.KeyArchiveRechargeRequest(""))
	iter, err = archive.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixUpperBound(prefix)})
	if err != nil {
		return err
	}
	for ok := iter.First(); ok; ok = iter.Next() {
		if err = visit(iter.Value()); err != nil {
			break
		}
	}
	if err == nil {
		err = iter.Error()
	}
	_ = iter.Close()
	if err != nil {
		return err
	}
	if err = flushRequests(); err != nil {
		return err
	}
	manager.mu.RLock()
	state := manager.stateDB
	manager.mu.RUnlock()
	if state == nil {
		return fmt.Errorf("witness history requires stateDB")
	}
	if err = state.IterateLatestByPrefix(keys.KeyRechargeRequestPrefix(), func(_ string, v []byte) error { return visit(v) }); err != nil {
		return err
	}
	if err = flushRequests(); err != nil {
		return err
	}
	coverage.Version = 1
	raw, _ := json.Marshal(coverage)
	return store.Set([]byte(witness.HistoryMetadataKey()), raw, pebble.Sync)
}

func (manager *Manager) markWitnessHistoryCheckpoint(height uint64) error {
	store, err := manager.dbForStorageClass(keys.StorageQuery)
	if err != nil {
		return err
	}
	c := witness.HistoryCoverage{Partial: true, CompleteFromHeight: height + 1}
	if raw, closer, e := store.Get([]byte(witness.HistoryMetadataKey())); e == nil {
		err = json.Unmarshal(raw, &c)
		_ = closer.Close()
		if err != nil {
			return err
		}
	} else if e != pebble.ErrNotFound {
		return e
	}
	c.Version = 0
	c.Partial = true
	c.CompleteFromHeight = height + 1
	raw, _ := json.Marshal(c)
	return store.Set([]byte(witness.HistoryMetadataKey()), raw, pebble.Sync)
}

func (manager *Manager) RebuildWitnessHistory() error {
	manager.rechargeQueryIndexMu.Lock()
	defer manager.rechargeQueryIndexMu.Unlock()
	if err := manager.ForceFlush(); err != nil {
		return err
	}
	err := manager.rebuildWitnessHistoryLocked(true)
	manager.rechargeQueryIndexErr = err
	return err
}

func (manager *Manager) QueryWitnessHistory(f witness.HistoryFilter, cursor string, limit int) (WitnessHistoryPage, error) {
	p := WitnessHistoryPage{Items: []witness.HistoryRow{}}
	if limit < 1 || limit > 100 || len(cursor) > 2048 {
		return p, ErrWitnessHistoryCursor
	}
	manager.rechargeQueryIndexMu.RLock()
	defer manager.rechargeQueryIndexMu.RUnlock()
	if manager.rechargeQueryIndexErr != nil {
		return p, manager.rechargeQueryIndexErr
	}
	store, err := manager.dbForStorageClass(keys.StorageQuery)
	if err != nil {
		return p, err
	}
	snap := store.NewSnapshot()
	defer snap.Close()
	raw, closer, err := snap.Get([]byte(witness.HistoryMetadataKey()))
	if err != nil {
		return p, fmt.Errorf("witness history index not ready: %w", err)
	}
	err = json.Unmarshal(raw, &p.Coverage)
	_ = closer.Close()
	if err != nil || p.Coverage.Version != 1 {
		return p, fmt.Errorf("invalid witness history coverage")
	}
	encoded, _ := json.Marshal(f)
	sum := sha256.Sum256(encoded)
	digest := hex.EncodeToString(sum[:])
	c := witnessHistoryCursor{Filter: digest, Generation: p.Coverage.Generation}
	if cursor != "" {
		decoded, e := base64.RawURLEncoding.DecodeString(cursor)
		if e != nil || json.Unmarshal(decoded, &c) != nil || c.Filter != digest || c.Generation != p.Coverage.Generation || !validHistoryOrder(c.After) || !validHistoryOrder(c.Upper) || c.After < c.Upper {
			return p, ErrWitnessHistoryCursor
		}
	}
	prefix := witness.HistoryQueryPrefix(f)
	if f.Search != "" {
		prefix = witness.HistorySearchPrefix(f.Owner, f.Search)
	}
	lo := []byte(prefix)
	hi := prefixUpperBound(lo)
	it, err := snap.NewIter(&pebble.IterOptions{LowerBound: lo, UpperBound: hi})
	if err != nil {
		return p, err
	}
	defer it.Close()
	start := prefix + c.After
	if c.After != "" {
		start += "\x00"
	}
	type ref struct{ order, key string }
	refs := []ref{}
	for ok := it.SeekGE([]byte(start)); ok && len(refs) < limit+1; ok = it.Next() {
		order := strings.TrimPrefix(string(it.Key()), prefix)
		if !validHistoryOrder(order) {
			return p, fmt.Errorf("invalid witness history index order")
		}
		if c.Upper == "" {
			c.Upper = order
		}
		refs = append(refs, ref{order, string(it.Value())})
		p.Scanned++
	}
	if err = it.Error(); err != nil {
		return p, err
	}
	if len(refs) > limit {
		p.HasMore = true
		refs = refs[:limit]
	}
	rowKeys := make([]string, 0, len(refs))
	for _, r := range refs {
		rowKeys = append(rowKeys, r.key)
	}
	sort.Strings(rowKeys)
	rowPrefix := []byte(keys.WitnessHistoryPrefix() + "row/")
	rowsIter, err := snap.NewIter(&pebble.IterOptions{LowerBound: rowPrefix, UpperBound: prefixUpperBound(rowPrefix)})
	if err != nil {
		return p, err
	}
	defer rowsIter.Close()
	rows := map[string]witness.HistoryRow{}
	for _, k := range rowKeys {
		p.ReadKeys++
		if !rowsIter.SeekGE([]byte(k)) || string(rowsIter.Key()) != k {
			return p, fmt.Errorf("witness history row unavailable; retry")
		}
		var row witness.HistoryRow
		if json.Unmarshal(rowsIter.Value(), &row) != nil || witness.HistoryRowKey(row.Owner, row.RequestID) != k || row.Owner != f.Owner {
			return p, fmt.Errorf("invalid witness history row")
		}
		rows[k] = row
	}
	if err = rowsIter.Error(); err != nil {
		return p, err
	}
	for _, r := range refs {
		row := rows[r.key]
		if witness.HistoryOrder(row) != r.order {
			return p, fmt.Errorf("invalid witness history pointer")
		}
		if witness.HistoryMatches(row, f) {
			p.Items = append(p.Items, row)
		} else if f.Search == "" {
			return p, fmt.Errorf("stale witness history facet; rebuild required")
		}
		c.After = r.order
	}
	if p.HasMore {
		b, _ := json.Marshal(c)
		p.NextCursor = base64.RawURLEncoding.EncodeToString(b)
	}
	return p, nil
}

func validHistoryOrder(v string) bool {
	parts := strings.Split(v, "/")
	if len(parts) != 2 || len(parts[0]) != 20 || len(parts[1]) == 0 || len(parts[1]) > 512 {
		return false
	}
	for _, c := range parts[0] {
		if c < '0' || c > '9' {
			return false
		}
	}
	_, err := hex.DecodeString(parts[1])
	return err == nil
}
