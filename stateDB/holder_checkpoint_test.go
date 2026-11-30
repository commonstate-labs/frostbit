package statedb

import (
	"context"
	"dex/assetid"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"dex/keys"
)

func holderCheckpointFixture(t *testing.T, count int, value []byte) *DB {
	t.Helper()
	cfg := testPebbleConfig(t.TempDir())
	cfg.CheckpointEvery = 0
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	updates := make([]KVUpdate, 0, count+1)
	for i := 0; i < count; i++ {
		updates = append(updates, KVUpdate{Key: keys.KeyBalance(fmt.Sprintf("owner%06d", i), assetid.FB), Value: value})
	}
	updates = append(updates, KVUpdate{Key: keys.KeyAssetClaimTotal("claim-only", assetid.FB), Value: []byte("11")})
	if err := s.ApplyAccountUpdateWithOptions(10, ApplyOptions{BlockID: "block-10", ForceCheckpoint: true}, updates...); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestHolderCheckpointPaginationBoundariesAndProductionScale(t *testing.T) {
	for _, count := range []int{0, 999, 1000, 1001, 10000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s := holderCheckpointFixture(t, count, []byte("balance"))
			seen := make(map[string]bool)
			cursor := ""
			seeks, scanned, pages := 0, 0, 0
			var cached *cpCacheEntry
			for {
				page, err := s.PageHolderCheckpoint(context.Background(), 10, "balance", cursor, 1000)
				if err != nil {
					t.Fatal(err)
				}
				if page.Height != 10 || page.BlockID != "block-10" || page.ProjectionVersion != 1 || len(page.StateRoot) != 66 {
					t.Fatalf("bad identity: %+v", page)
				}
				if len(page.Items) > 1000 || page.ScannedKeys > 1001 {
					t.Fatalf("unbounded page work: rows=%d scanned=%d", len(page.Items), page.ScannedKeys)
				}
				if cached == nil {
					cached = s.cpCache[10]
				}
				if cached == nil || s.cpCache[10] != cached || cached.refCount != 1 || len(s.cpCache) != 1 {
					t.Fatal("each page reopened checkpoint or leaked an active reference")
				}
				for _, item := range page.Items {
					if seen[item.Key] {
						t.Fatalf("duplicate %s", item.Key)
					}
					seen[item.Key] = true
					decoded, err := base64.StdEncoding.DecodeString(item.ValueBase64)
					if err != nil || string(decoded) != "balance" {
						t.Fatalf("bad value %q", decoded)
					}
				}
				seeks += page.ShardSeeks
				scanned += page.ScannedKeys
				pages++
				if !page.HasMore {
					if page.NextCursor != "" {
						t.Fatal("terminal cursor")
					}
					break
				}
				if page.NextCursor == "" || page.NextCursor == cursor {
					t.Fatal("cursor did not advance")
				}
				cursor = page.NextCursor
			}
			if len(seen) != count || scanned > count+pages-1 || seeks > len(s.shards)+2*pages {
				t.Fatalf("count=%d seen=%d pages=%d scans=%d seeks=%d", count, len(seen), pages, scanned, seeks)
			}
			t.Logf("records=%d pages=%d scanned=%d shardSeeks=%d checkpointOpen=1 (single monotonic traversal)", count, pages, scanned, seeks)
		})
	}
}

func TestHolderCheckpointIsImmutableAndIncludesClaimOnlyOwners(t *testing.T) {
	s := holderCheckpointFixture(t, 21, []byte("old"))
	first, err := s.PageHolderCheckpoint(context.Background(), 10, "balance", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyAccountUpdateWithOptions(11, ApplyOptions{BlockID: "block-11"},
		KVUpdate{Key: keys.KeyBalance("owner000000", assetid.FB), Deleted: true},
		KVUpdate{Key: keys.KeyBalance("new-owner", assetid.FB), Value: []byte("new")},
		KVUpdate{Key: keys.KeyAssetClaimTotal("claim-only", assetid.FB), Deleted: true}); err != nil {
		t.Fatal(err)
	}
	count := len(first.Items)
	cursor := first.NextCursor
	for cursor != "" {
		page, err := s.PageHolderCheckpoint(context.Background(), 10, "balance", cursor, 5)
		if err != nil {
			t.Fatal(err)
		}
		if page.StateRoot != first.StateRoot || page.BlockID != "block-10" {
			t.Fatal("checkpoint identity changed")
		}
		for _, item := range page.Items {
			if item.ValueBase64 != base64.StdEncoding.EncodeToString([]byte("old")) {
				t.Fatal("read live state")
			}
		}
		count += len(page.Items)
		cursor = page.NextCursor
	}
	if count != 21 {
		t.Fatalf("lost old rows: %d", count)
	}
	claims, err := s.PageHolderCheckpoint(context.Background(), 10, "claim_total", "", 5)
	if err != nil || len(claims.Items) != 1 || claims.Items[0].Key != keys.KeyAssetClaimTotal("claim-only", assetid.FB) {
		t.Fatalf("claims=%+v err=%v", claims, err)
	}
}

func TestHolderCheckpointRejectsInvalidQueriesAndMissingCheckpoint(t *testing.T) {
	s := holderCheckpointFixture(t, 2, []byte("ok"))
	for _, q := range []struct {
		height         uint64
		family, cursor string
		limit          int
	}{
		{0, "balance", "", 1}, {10, "account", "", 1}, {10, "balance", "", -1}, {10, "balance", "", 1001}, {10, "balance", "!invalid", 1}, {10, "balance", strings.Repeat("x", 4097), 1},
	} {
		if _, err := s.PageHolderCheckpoint(context.Background(), q.height, q.family, q.cursor, q.limit); !errors.Is(err, ErrInvalidHolderCheckpointQuery) {
			t.Fatalf("accepted %+v: %v", q, err)
		}
	}
	first, err := s.PageHolderCheckpoint(context.Background(), 10, "balance", "", 1)
	if err != nil || !first.HasMore {
		t.Fatal(err)
	}
	if _, err := s.PageHolderCheckpoint(context.Background(), 10, "claim_total", first.NextCursor, 1); !errors.Is(err, ErrInvalidHolderCheckpointQuery) {
		t.Fatalf("cross-family cursor: %v", err)
	}
	if _, err := s.PageHolderCheckpoint(context.Background(), 11, "balance", first.NextCursor, 1); !errors.Is(err, ErrInvalidHolderCheckpointQuery) {
		t.Fatalf("cross-height cursor: %v", err)
	}
	for _, bad := range []holderCheckpointCursor{
		{Version: 1, Height: 10, Family: "balance", Shard: 99, LastKey: keys.KeyBalance("x", assetid.FB)},
		{Version: 1, Height: 10, Family: "balance", LastKey: keys.KeyAccount("x")},
	} {
		raw, _ := json.Marshal(bad)
		if _, err := s.PageHolderCheckpoint(context.Background(), 10, "balance", base64.RawURLEncoding.EncodeToString(raw), 1); !errors.Is(err, ErrInvalidHolderCheckpointQuery) {
			t.Fatalf("bad cursor accepted: %v", err)
		}
	}
	if _, err := s.PageHolderCheckpoint(context.Background(), 9, "balance", "", 1); err == nil {
		t.Fatal("missing checkpoint accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.PageHolderCheckpoint(ctx, 10, "balance", "", 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestHolderCheckpointBoundsEncodedResponseBytes(t *testing.T) {
	s := holderCheckpointFixture(t, 70, []byte(strings.Repeat("x", 40000)))
	cursor, count, pages := "", 0, 0
	for {
		page, err := s.PageHolderCheckpoint(context.Background(), 10, "balance", cursor, 1000)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(page)
		if err != nil || len(raw) > HolderCheckpointMaxBytes {
			t.Fatalf("encoded bytes=%d err=%v", len(raw), err)
		}
		count += len(page.Items)
		pages++
		if !page.HasMore {
			break
		}
		cursor = page.NextCursor
	}
	if count != 70 || pages < 2 {
		t.Fatalf("count=%d pages=%d", count, pages)
	}
}

func TestHolderCheckpointRequiresPersistedAppliedBlockIdentity(t *testing.T) {
	s, err := New(testPebbleConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.ApplyAccountUpdate(10, KVUpdate{Key: keys.KeyBalance("a", assetid.FB), Value: []byte("1")}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PageHolderCheckpoint(context.Background(), 10, "balance", "", 10); err == nil {
		t.Fatal("missing block identity accepted")
	}
}

func TestHolderCheckpointReaderCacheLifecycle(t *testing.T) {
	s := holderCheckpointFixture(t, 3, []byte("v"))
	if _, err := s.PageHolderCheckpoint(context.Background(), 10, "balance", "", 1); err != nil {
		t.Fatal(err)
	}
	old := s.cpCache[10]
	if err := s.ApplyAccountUpdateWithOptions(11, ApplyOptions{BlockID: "block-11", ForceCheckpoint: true}, KVUpdate{Key: keys.KeyBalance("next", assetid.FB), Value: []byte("v")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PageHolderCheckpoint(context.Background(), 11, "balance", "", 1); err != nil {
		t.Fatal(err)
	}
	if old.refCount != 0 || s.cpCache[10] != nil || len(s.cpCache) != 1 || s.holderCheckpointHeight != 11 {
		t.Fatal("cache did not evict prior height")
	}
	                                                                   
	s.mu.Lock()
	err := s.ensureNoCheckpointReadersLocked()
	s.mu.Unlock()
	if err != nil || len(s.cpCache) != 0 || s.holderCheckpointEntry != nil {
		t.Fatalf("idle reader blocked install: %v", err)
	}
	s.mu.RLock()
	active, err := s.openHolderCheckpointStore(11)
	s.mu.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	err = s.ensureNoCheckpointReadersLocked()
	s.mu.Unlock()
	if err == nil || s.holderCheckpointEntry != nil || s.cpCache[11].refCount != 1 {
		t.Fatal("active request not protected during installation")
	}
	if _, err := active.Get(kMetaLastAppliedHeight()); err != nil {
		t.Fatal("active reader closed prematurely", err)
	}
	if err := active.Close(); err != nil {
		t.Fatal(err)
	}
	if len(s.cpCache) != 0 {
		t.Fatal("active reader leaked")
	}
	if _, err := s.PageHolderCheckpoint(context.Background(), 11, "balance", "", 1); err != nil {
		t.Fatal(err)
	}
	if err := s.RecreateCheckpoint(11); err != nil {
		t.Fatal("idle cache blocked checkpoint recreation", err)
	}
	if len(s.cpCache) != 0 {
		t.Fatal("recreated checkpoint retained stale reader")
	}
	s.mu.RLock()
	active, err = s.openHolderCheckpointStore(11)
	s.mu.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s.holderCheckpointEntry != nil || s.cpCache[11].refCount != 1 {
		t.Fatal("close did not release exactly cache reference")
	}
	if _, err := active.Get(kMetaLastAppliedHeight()); err != nil {
		t.Fatal("close terminated active request", err)
	}
	if err := active.Close(); err != nil {
		t.Fatal(err)
	}
	if len(s.cpCache) != 0 {
		t.Fatal("reader leaked after close")
	}
	if _, err := s.PageHolderCheckpoint(context.Background(), 11, "balance", "", 1); err == nil {
		t.Fatal("closed DB allowed new page")
	}
}

func TestHolderCheckpointReaderCacheCannotPreventPruning(t *testing.T) {
	for _, withActive := range []bool{false, true} {
		t.Run(fmt.Sprint(withActive), func(t *testing.T) {
			s := holderCheckpointFixture(t, 3, []byte("v"))
			s.conf.CheckpointKeep = 1
			if _, err := s.PageHolderCheckpoint(context.Background(), 10, "balance", "", 1); err != nil {
				t.Fatal(err)
			}
			var active kvStore
			if withActive {
				s.mu.RLock()
				var err error
				active, err = s.openCheckpointStore(10)
				s.mu.RUnlock()
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := s.ApplyAccountUpdateWithOptions(11, ApplyOptions{BlockID: "block-11", ForceCheckpoint: true}, KVUpdate{Key: keys.KeyBalance("next", assetid.FB), Value: []byte("v")}); err != nil {
				t.Fatal(err)
			}
			if s.holderCheckpointEntry != nil {
				t.Fatal("prune retained idle cache")
			}
			if withActive {
				if _, err := os.Stat(s.checkpointPath(10)); err != nil {
					t.Fatal("pruned an active checkpoint", err)
				}
				if _, err := active.Get(kMetaLastAppliedHeight()); err != nil {
					t.Fatal(err)
				}
				if err := active.Close(); err != nil {
					t.Fatal(err)
				}
				s.mu.Lock()
				err := s.pruneOldCheckpointsLocked()
				s.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err := os.Stat(s.checkpointPath(10)); !os.IsNotExist(err) {
				t.Fatalf("cached checkpoint prevented prune: %v", err)
			}
			if _, err := s.PageHolderCheckpoint(context.Background(), 10, "balance", "", 1); err == nil {
				t.Fatal("pruned checkpoint silently read live state")
			}
		})
	}
}

func TestHolderCheckpointConcurrentPagesReuseReader(t *testing.T) {
	s := holderCheckpointFixture(t, 1001, []byte("balance"))
	var workers sync.WaitGroup
	for i := 0; i < 8; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			cursor, count := "", 0
			for {
				page, err := s.PageHolderCheckpoint(context.Background(), 10, "balance", cursor, 100)
				if err != nil {
					t.Error(err)
					return
				}
				count += len(page.Items)
				if !page.HasMore {
					break
				}
				cursor = page.NextCursor
			}
			if count != 1001 {
				t.Errorf("concurrent scan lost rows: %d", count)
			}
		}()
	}
	workers.Wait()
	if len(s.cpCache) != 1 || s.cpCache[10].refCount != 1 {
		t.Fatal("concurrent pages leaked references")
	}
}

func TestMarketOrderCheckpointDoesNotScanUnrelatedState(t *testing.T) {
	t.Run("spot", func(t *testing.T) { checkOrderCheckpointScan(t, "spot_open_order", keys.KeyOrderState) })
	t.Run("future", func(t *testing.T) { checkOrderCheckpointScan(t, "future_open_order", keys.KeyFutureOrderState) })
}

func checkOrderCheckpointScan(t *testing.T, family string, orderKey func(string) string) {
	t.Helper()
	cfg := testPebbleConfig(t.TempDir())
	cfg.CheckpointEvery = 0
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const orders = 10001
	updates := make([]KVUpdate, 0, orders*2)
	for i := 0; i < orders; i++ {
		id := fmt.Sprintf("order-%06d", i)
		updates = append(updates, KVUpdate{Key: orderKey(id), Value: []byte("open")},
			KVUpdate{Key: keys.KeyBalance(id, assetid.FB), Value: []byte("other")})
	}
	if err := s.ApplyAccountUpdateWithOptions(10, ApplyOptions{BlockID: "block-10", ForceCheckpoint: true}, updates...); err != nil {
		t.Fatal(err)
	}
	var cursor string
	var scanned, pages, seeks, observed int
	for {
		p, err := s.PageHolderCheckpoint(context.Background(), 10, family, cursor, 500)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		scanned += p.ScannedKeys
		seeks += p.ShardSeeks
		observed += len(p.Items)
		if len(p.Items) > 500 || p.ScannedKeys > 501 {
			t.Fatalf("page rows=%d reads=%d", len(p.Items), p.ScannedKeys)
		}
		if !p.HasMore {
			break
		}
		if cursor == p.NextCursor {
			t.Fatal("stalled cursor")
		}
		cursor = p.NextCursor
	}
	if observed != orders || scanned > orders+pages-1 || seeks > len(s.shards)+2*pages {
		t.Fatalf("orders=%d observed=%d pages=%d scanned=%d seeks=%d", orders, observed, pages, scanned, seeks)
	}
	t.Logf("orders=%d unrelated=%d pages=%d scanned=%d shard seeks=%d", orders, orders, pages, scanned, seeks)
}
