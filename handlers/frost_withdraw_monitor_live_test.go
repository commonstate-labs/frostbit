package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"dex/interfaces"
	"dex/keys"
	"dex/pb"
)

                                                                          
                                                                          
                                                                          
func TestFrostWithdrawMonitorAccountLiveQueueWithoutLegacyFIFO(t *testing.T) {
	for _, count := range []int{0, 1, 63, 64, 65, 255, 256, 257} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			hm, store := newFrostQueryTestHandler(t)
			defer store.Close()
			enqueueProto(t, store, keys.KeyFrostVaultConfig("eth", 0), &pb.FrostVaultConfig{Chain: "eth", VaultCount: 2})
			want := make(map[string]bool)
			for i := 0; i < count; i++ {
				id := fmt.Sprintf("live-%03d", i)
				vault := uint32(i % 2)
				seq := uint64(i+1) * 1000000                                                      
				status := "QUEUED"
				if i%2 == 1 {
					status = "SIGNING"
				}
				state := &pb.FrostWithdrawState{WithdrawId: id, Chain: "eth", Asset: "ETH.USDT", VaultId: vault, LiveSeq: seq, Seq: uint64(i + 1), RequestHeight: uint64(i + 1), Status: status}
				enqueueProto(t, store, keys.KeyFrostWithdraw(id), state)
				store.EnqueueSet(keys.KeyFrostWithdrawLiveIndex("eth", vault, seq), id)
				store.EnqueueSet(keys.KeyFrostWithdrawLiveTail("eth", vault), fmt.Sprint(seq))
				want[id] = true
			}
			if err := store.ForceFlush(); err != nil {
				t.Fatal(err)
			}
			for _, query := range []string{"", "chain=eth&", "chain=ETH&asset=ETH.USDT&"} {
				rec := httptest.NewRecorder()
				hm.HandleFrostWithdrawMonitor(rec, httptest.NewRequest(http.MethodGet, "/frost/withdraw/monitor?"+query+"limit=1000&completed_limit=0", nil))
				got := decodeFrostWithdrawMonitor(t, rec)
				if len(got.States) != len(want) {
					t.Fatalf("query=%q: got %d live requests, want %d", query, len(got.States), len(want))
				}
				seen := make(map[string]bool)
				for _, state := range got.States {
					if !want[state.WithdrawId] || seen[state.WithdrawId] {
						t.Fatalf("unexpected/duplicate live request %q", state.WithdrawId)
					}
					seen[state.WithdrawId] = true
				}
			}
		})
	}
}

type countedFrostMonitorLiveStore struct {
	frostMonitorLiveStore
	scans, batches, readKeys int
	cursors                  []string
}

func (s *countedFrostMonitorLiveStore) ScanKVWithLimitOrderedAfter(prefix, after string, limit int, reverse bool) ([]interfaces.KVPair, error) {
	s.scans++
	s.cursors = append(s.cursors, after)
	return s.frostMonitorLiveStore.ScanKVWithLimitOrderedAfter(prefix, after, limit, reverse)
}

func (s *countedFrostMonitorLiveStore) GetKVs(keys []string) (map[string][]byte, error) {
	s.batches++
	s.readKeys += len(keys)
	return s.frostMonitorLiveStore.GetKVs(keys)
}

func TestFrostWithdrawMonitorLiveScanIsLinearAcrossRealDBTombstones(t *testing.T) {
	for _, count := range []int{255, 256, 257, 1000, 5000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			_, store := newFrostQueryTestHandler(t)
			defer store.Close()
			for i := 0; i < count; i++ {
				seq := uint64(i+1) * 1000000
				id := fmt.Sprintf("cost-%d", i)
				enqueueProto(t, store, keys.KeyFrostWithdraw(id), &pb.FrostWithdrawState{WithdrawId: id, Chain: "eth", VaultId: 0, Asset: "ETH.USDT", LiveSeq: seq, Status: "QUEUED"})
				store.EnqueueSet(keys.KeyFrostWithdrawLiveIndex("eth", 0, seq), id)
				store.EnqueueSet(keys.KeyFrostWithdrawLiveIndex("eth", 0, seq-1), "cancelled")
			}
			if err := store.ForceFlush(); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < count; i++ {
				store.EnqueueDel(keys.KeyFrostWithdrawLiveIndex("eth", 0, uint64(i+1)*1000000-1))
			}
			if err := store.ForceFlush(); err != nil {
				t.Fatal(err)
			}
			measured := &countedFrostMonitorLiveStore{frostMonitorLiveStore: store}
			                                                                    
			                                                                          
			got, visited, err := scanAccountFrostMonitorQueue(measured, frostWithdrawQueueRef{chain: "eth", asset: "ETH.OTHER", accountLive: true}, 1, count)
			if err != nil {
				t.Fatal(err)
			}
			pages := (count + frostMonitorLivePageSize - 1) / frostMonitorLivePageSize
			if len(got) != 0 || visited != count || measured.scans != pages || measured.batches != pages || measured.readKeys != count {
				t.Fatalf("rows=%d scans=%d batches=%d keys=%d results=%d, want rows/keys=%d pages=%d", visited, measured.scans, measured.batches, measured.readKeys, len(got), count, pages)
			}
			for i := 1; i < len(measured.cursors); i++ {
				if measured.cursors[i] <= measured.cursors[i-1] {
					t.Fatal("scan restarted or cursor did not advance")
				}
			}
			t.Logf("live=%d deleted=%d scans=%d batches=%d state_keys=%d", count, count, measured.scans, measured.batches, measured.readKeys)
		})
	}
}

func TestFrostWithdrawMonitorLiveValidatesRowsAndIncludesCompletedWithoutFIFO(t *testing.T) {
	hm, store := newFrostQueryTestHandler(t)
	defer store.Close()
	enqueueProto(t, store, keys.KeyFrostVaultConfig("eth", 0), &pb.FrostVaultConfig{Chain: "eth", VaultCount: 1})
	for i, state := range []*pb.FrostWithdrawState{
		{WithdrawId: "good", Chain: "eth", Asset: "ETH.USDT", Status: "SIGNING", LiveSeq: 1},
		{WithdrawId: "wrong-vault", Chain: "eth", Asset: "ETH.USDT", Status: "QUEUED", VaultId: 1, LiveSeq: 2},
		{WithdrawId: "wrong-seq", Chain: "eth", Asset: "ETH.USDT", Status: "QUEUED", LiveSeq: 99},
		{WithdrawId: "cancelled", Chain: "eth", Asset: "ETH.USDT", Status: "CANCELLED", LiveSeq: 4},
		{WithdrawId: "other-asset", Chain: "eth", Asset: "ETH.USDC", Status: "QUEUED", LiveSeq: 5},
	} {
		enqueueProto(t, store, keys.KeyFrostWithdraw(state.WithdrawId), state)
		store.EnqueueSet(keys.KeyFrostWithdrawLiveIndex("eth", 0, uint64(i+1)), state.WithdrawId)
	}
	store.EnqueueSet(keys.KeyFrostWithdrawLiveIndex("eth", 0, 6), "good")
	done := &pb.FrostWithdrawState{WithdrawId: "done", Chain: "eth", Asset: "ETH.USDT", Status: "SIGNED", Seq: 7, RequestHeight: 10}
	enqueueProto(t, store, keys.KeyArchiveFrostWithdraw("done"), done)
	store.EnqueueSet(keys.KeyArchiveFrostWithdrawDone("eth", "ETH.USDT", 7, "done"), "done")
	if err := store.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	hm.HandleFrostWithdrawMonitor(rec, httptest.NewRequest(http.MethodGet, "/frost/withdraw/monitor?chain=eth&asset=ETH.USDT&limit=100&completed_limit=100", nil))
	got := decodeFrostWithdrawMonitor(t, rec)
	if len(got.States) != 2 || got.States[0].WithdrawId != "good" || got.States[1].WithdrawId != "done" {
		t.Fatalf("unexpected validated monitor window: %+v", got.States)
	}
}

func TestFrostWithdrawMonitorAccountCompletedUsesCrossAssetNewestIndex(t *testing.T) {
	hm, store := newFrostQueryTestHandler(t)
	defer store.Close()
	enqueueProto(t, store, keys.KeyFrostVaultConfig("eth", 0), &pb.FrostVaultConfig{Chain: "eth", VaultCount: 2})
	add := func(id, asset string, height uint64, corruptPermanent bool) {
		state := &pb.FrostWithdrawState{WithdrawId: id, Chain: "eth", Asset: asset, Status: "SIGNED", RequestHeight: height, Seq: height}
		enqueueProto(t, store, keys.KeyArchiveFrostWithdraw(id), state)
		store.EnqueueSet(keys.KeyArchiveFrostWithdrawDone("eth", asset, height, id), id)
		store.EnqueueSet(keys.KeyFrostWithdrawQueryChainState("eth", true, height, height, id), id)
		if corruptPermanent {
			store.EnqueueSet(keys.KeyFrostPermanentWithdraw(id), string([]byte{255}))
		}
	}
	for i := 1; i <= 70; i++ {
		add(fmt.Sprintf("old-z-%d", i), "ETH.ZZZ", uint64(i), false)
	}
	add("new-a", "ETH.AAA", 1000, false)
	add("corrupt-permanent", "ETH.AAA", 1001, true)
	                                                                             
	store.EnqueueSet(keys.KeyFrostWithdrawQueryChain("eth", 1000, 1000, "new-a"), "new-a")
	if err := store.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	for _, filter := range []string{"", "chain=eth&", "chain=eth&asset=ETH.AAA&"} {
		rec := httptest.NewRecorder()
		hm.HandleFrostWithdrawMonitor(rec, httptest.NewRequest(http.MethodGet, "/frost/withdraw/monitor?"+filter+"limit=1&completed_limit=2", nil))
		got := decodeFrostWithdrawMonitor(t, rec)
		if len(got.States) == 0 || got.States[0].WithdrawId != "new-a" {
			t.Fatalf("filter=%q lost new asset behind older dictionary-last asset: %+v", filter, got.States)
		}
		seen := map[string]bool{}
		for _, state := range got.States {
			if state.WithdrawId == "corrupt-permanent" || seen[state.WithdrawId] {
				t.Fatalf("corrupt fallback/duplicate: %s", state.WithdrawId)
			}
			seen[state.WithdrawId] = true
		}
	}
}

func TestFrostWithdrawMonitorCompletedBudgetDoesNotTriggerLegacyFallback(t *testing.T) {
	hm, store := newFrostQueryTestHandler(t)
	defer store.Close()
	enqueueProto(t, store, keys.KeyFrostVaultConfig("eth", 0), &pb.FrostVaultConfig{Chain: "eth", VaultCount: 1})
	for i := 0; i < 257; i++ {
		id := fmt.Sprintf("active-%d", i)
		store.EnqueueSet(keys.KeyFrostWithdrawQueryChainState("eth", false, uint64(i+1), uint64(i+1), id), id)
	}
	done := &pb.FrostWithdrawState{WithdrawId: "legacy-only", Chain: "eth", Asset: "ETH.USDT", Status: "SIGNED", Seq: 1}
	enqueueProto(t, store, keys.KeyArchiveFrostWithdraw(done.WithdrawId), done)
	store.EnqueueSet(keys.KeyArchiveFrostWithdrawDone("eth", done.Asset, 1, done.WithdrawId), done.WithdrawId)
	if err := store.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	for _, budget := range []int{255, 256, 257} {
		measured := &countedFrostMonitorLiveStore{frostMonitorLiveStore: store}
		got, visited, empty, err := scanAccountFrostMonitorCompleted(measured, frostWithdrawQueueRef{chain: "eth"}, 2, budget)
		if err != nil || len(got) != 0 || visited != budget || empty || measured.readKeys != 0 || measured.scans != (budget+255)/256 {
			t.Fatalf("budget=%d got=%d visited=%d empty=%v reads=%d scans=%d error=%v", budget, len(got), visited, empty, measured.readKeys, measured.scans, err)
		}
	}
	got, _, err := hm.scanFrostWithdrawMonitorCompletedQueue(frostWithdrawQueueRef{chain: "eth", asset: "ETH.USDT", completedQuery: true, legacyAssets: []string{"ETH.USDT"}}, 2, 256)
	if err != nil || len(got) != 0 {
		t.Fatalf("nonempty query prefix fell back to old history: %+v %v", got, err)
	}
}
