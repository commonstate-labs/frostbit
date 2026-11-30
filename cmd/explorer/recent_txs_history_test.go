package main

import (
	"bytes"
	"context"
	"dex/cmd/explorer/indexdb"
	"dex/pb"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func recentHistoryDB(t *testing.T) *indexdb.IndexDB {
	t.Helper()
	idb, err := indexdb.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idb.Close() })
	return idb
}

func recentHistoryIndex(t *testing.T, idb *indexdb.IndexDB, height uint64, txs ...*pb.AnyTx) {
	t.Helper()
	if err := idb.IndexBlock(&pb.Block{Header: &pb.BlockHeader{Height: height}, Body: txs}); err != nil {
		t.Fatal(err)
	}
}

func recentHistoryRequest(t *testing.T, s *server, node, typ string, count int) recentTxsResponse {
	t.Helper()
	params, err := json.Marshal(recentTxsRequest{Node: node, TxType: typ, Count: count})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.handleRecentTxs(rec, httptest.NewRequest(http.MethodPost, "/api/recenttxs", bytes.NewReader(params)))
	var got recentTxsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestRecentTxHistoryRetainedDuringOneBlockLagHTTPAndWS(t *testing.T) {
	idb := recentHistoryDB(t)
	for _, height := range []uint64{301, 401, 501, 601, 701} {
		var txs []*pb.AnyTx
		for i := 0; i < 4; i++ {
			txs = append(txs, recentTxTestTransfer(fmt.Sprintf("tx-%d-%d", height, i)))
		}
		recentHistoryIndex(t, idb, height, txs...)
	}
	if err := idb.SetSyncHeight(749); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	node, client := newRecentTxTestNode(t, 750, func(height uint64) *pb.Block {
		if height != 750 {
			t.Errorf("queried already indexed block %d", height)
		}
		return &pb.Block{Header: &pb.BlockHeader{Height: height}}
	}, &calls)
	s := recentTxTestServer(node, client, idb)
	before := recentHistoryRequest(t, s, node, "all", 50)
	if before.Error != "" || len(before.Txs) != 20 {
		t.Fatalf("one-block lag erased sparse history: %+v", before)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("one-block lag fetched %d blocks, want 1", got)
	}
	params, _ := json.Marshal(recentTxsRequest{Node: node, TxType: "all", Count: 50})
	hub := &wsHub{srv: s}
	var pushed recentTxsResponse
	if err := json.Unmarshal(hub.fetchTopicData("recent_txs", params).data, &pushed); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, pushed) {
		t.Fatalf("HTTP and WS disagree: HTTP=%+v WS=%+v", before, pushed)
	}
	if err := idb.SetSyncHeight(750); err != nil {
		t.Fatal(err)
	}
	after := recentHistoryRequest(t, s, node, "all", 50)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("catch-up changed an empty-tail page: before=%+v after=%+v", before, after)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("caught-up request fetched more blocks: %d, want 2 total", got)
	}
}

func TestRecentTxHistoryMergesTailFiltersAndPreservesOccurrences(t *testing.T) {
	idb := recentHistoryDB(t)
	recentHistoryIndex(t, idb, 99, recentTxTestWitnessVote("old-vote"))
	recentHistoryIndex(t, idb, 100, recentTxTestTransfer("shared"))
	var calls atomic.Int32
	node, client := newRecentTxTestNode(t, 102, func(height uint64) *pb.Block {
		txs := []*pb.AnyTx{recentTxTestTransfer("shared")}
		if height == 102 {
			txs = append(txs, recentTxTestTransfer("new-transfer"), recentTxTestWitnessVote("new-vote"))
		}
		return &pb.Block{Header: &pb.BlockHeader{Height: height}, Body: txs}
	}, &calls)
	s := recentTxTestServer(node, client, idb)
	got := recentHistoryRequest(t, s, node, "all", 50)
	if got.Error != "" || len(got.Txs) != 6 {
		t.Fatalf("bad merged page: %+v", got)
	}
	wantIDs := []string{"new-vote", "new-transfer", "shared", "shared", "shared", "old-vote"}
	wantHeights := []uint64{102, 102, 102, 101, 100, 99}
	for i, row := range got.Txs {
		if row.TxID != wantIDs[i] || row.Height != wantHeights[i] {
			t.Fatalf("row[%d]=%+v", i, row)
		}
	}
	filtered := recentHistoryRequest(t, s, node, "WitnessVote", 50)
	if filtered.Error != "" || len(filtered.Txs) != 2 || filtered.Txs[0].TxID != "new-vote" || filtered.Txs[1].TxID != "old-vote" {
		t.Fatalf("bad filtered merge: %+v", filtered)
	}
	if got := calls.Load(); got != 4 {
		t.Fatalf("two queries should each fetch only 2 missing blocks, got %d", got)
	}
}

func TestMergeRecentTxRecordsDeduplicatesOnlyExactOccurrence(t *testing.T) {
	indexed := &txRecord{TxID: "shared", Height: 9, TxIndex: 1, Fee: "authoritative"}
	tail := []*txRecord{
		{TxID: "shared", Height: 10, TxIndex: 1},
		{TxID: "shared", Height: 10, TxIndex: 0},
		{TxID: "shared", Height: 9, TxIndex: 1, Fee: "untrusted duplicate"},
	}
	got := mergeRecentTxRecords([]*txRecord{indexed}, tail, 50)
	if len(got) != 3 || got[0] != tail[0] || got[1] != tail[1] || got[2] != indexed {
		t.Fatalf("occurrence or authority mismatch: %+v", got)
	}
	if tail[2].Fee != "untrusted duplicate" {
		t.Fatal("merge mutated its cached input")
	}
}

func TestRecentTxHistoryKeepsSnapshotWhenTailFails(t *testing.T) {
	for _, emptyPage := range []bool{false, true} {
		t.Run(fmt.Sprintf("empty=%t", emptyPage), func(t *testing.T) {
			idb := recentHistoryDB(t)
			recentHistoryIndex(t, idb, 1, recentTxTestTransfer("indexed"))
			node, client := newRecentTxTestNodeWithContext(t, 3, func(ctx context.Context, height uint64) *pb.Block {
				if height == 3 {
					return &pb.Block{Header: &pb.BlockHeader{Height: height}, Body: []*pb.AnyTx{recentTxTestWitnessVote("partial")}}
				}
				<-ctx.Done()
				return nil
			}, nil)
			s := recentTxTestServer(node, client, idb)
			s.timeout = 100 * time.Millisecond
			typ := "all"
			want := 1
			if emptyPage {
				typ, want = "WitnessVote", 0
			}
			got := recentHistoryRequest(t, s, node, typ, 50)
			if got.Error != "" || len(got.Txs) != want || (want == 1 && got.Txs[0].TxID != "indexed") {
				t.Fatalf("failed tail replaced committed snapshot: %+v", got)
			}
		})
	}
}

func TestRecentTxHistoryDoesNotBridgeUnscannedGap(t *testing.T) {
	for _, fullTail := range []bool{false, true} {
		t.Run(fmt.Sprintf("fullTail=%t", fullTail), func(t *testing.T) {
			idb := recentHistoryDB(t)
			recentHistoryIndex(t, idb, 1, recentTxTestTransfer("indexed"))
			var calls atomic.Int32
			node, client := newRecentTxTestNode(t, 100, func(height uint64) *pb.Block {
				block := &pb.Block{Header: &pb.BlockHeader{Height: height}}
				if height == 100 {
					block.Body = []*pb.AnyTx{recentTxTestTransfer("new")}
					if fullTail {
						                                                           
						block.Body = append(block.Body, recentTxTestTransfer("new"), recentTxTestTransfer("new"))
					}
				}
				return block
			}, &calls)
			s := recentTxTestServer(node, client, idb)
			got := recentHistoryRequest(t, s, node, "all", 3)
			if fullTail {
				if got.Error != "" || len(got.Txs) != 3 || got.Txs[0].Height != 100 || calls.Load() != 1 {
					t.Fatalf("full newest page rejected: %+v, calls=%d", got, calls.Load())
				}
			} else if got.Error != "" || len(got.Txs) != 1 || got.Txs[0].TxID != "indexed" || calls.Load() != int32(recentTxFallbackBlockLimit(3)) {
				t.Fatalf("gapped tail was merged or scan exceeded budget: %+v, calls=%d", got, calls.Load())
			}
		})
	}
}

func TestRecentTxHistoryTailBlockBudgetBoundary(t *testing.T) {
	for _, gap := range []uint64{63, 64, 65} {
		t.Run(fmt.Sprintf("gap=%d", gap), func(t *testing.T) {
			const indexedHeight = uint64(100)
			idb := recentHistoryDB(t)
			recentHistoryIndex(t, idb, indexedHeight, recentTxTestTransfer("indexed"))
			tip := indexedHeight + gap
			var calls atomic.Int32
			node, client := newRecentTxTestNode(t, tip, func(height uint64) *pb.Block {
				block := &pb.Block{Header: &pb.BlockHeader{Height: height}}
				if height == tip {
					block.Body = []*pb.AnyTx{recentTxTestTransfer("tail")}
				}
				return block
			}, &calls)
			s := recentTxTestServer(node, client, idb)
			got := recentHistoryRequest(t, s, node, "all", 50)
			if got.Error != "" {
				t.Fatalf("query failed: %s", got.Error)
			}
			if gap <= 64 {
				if len(got.Txs) != 2 || got.Txs[0].TxID != "tail" || got.Txs[1].TxID != "indexed" {
					t.Fatalf("complete tail was not merged: %+v", got)
				}
			} else if len(got.Txs) != 1 || got.Txs[0].TxID != "indexed" {
				t.Fatalf("incomplete tail replaced or mixed with history: %+v", got)
			}
			if want := int32(min(gap, 64)); calls.Load() != want {
				t.Fatalf("block calls=%d, want %d", calls.Load(), want)
			}
		})
	}
}

func TestRecentTxTailCacheIncludesIndexedLowerBound(t *testing.T) {
	var calls atomic.Int32
	node, client := newRecentTxTestNode(t, 3, func(height uint64) *pb.Block {
		return &pb.Block{Header: &pb.BlockHeader{Height: height}, Body: []*pb.AnyTx{recentTxTestTransfer(fmt.Sprint(height))}}
	}, &calls)
	s := recentTxTestServer(node, client, nil)
	s.recentTxCache = newBoundedTTLCache[[]*txRecord](8, 1<<20, 2)
	wide, err := s.recentTxRecordsFromNodeRange(context.Background(), node, 3, 1, "all", 50)
	if err != nil || len(wide) != 2 {
		t.Fatalf("wide=%+v err=%v", wide, err)
	}
	narrow, err := s.recentTxRecordsFromNodeRange(context.Background(), node, 3, 2, "all", 50)
	if err != nil || len(narrow) != 1 || narrow[0].Height != 3 {
		t.Fatalf("lower bound reused wider cached tail: %+v err=%v", narrow, err)
	}
	_, _ = s.recentTxRecordsFromNodeRange(context.Background(), node, 3, 2, "all", 50)
	if got := calls.Load(); got != 3 {
		t.Fatalf("cache should fetch 2+1 blocks, then reuse: got %d", got)
	}
}

func TestRecentTxTailBoundsHighTransactionBlock(t *testing.T) {
	txs := make([]*pb.AnyTx, 5000)
	for i := range txs {
		txs[i] = recentTxTestTransfer(fmt.Sprint(i))
	}
	var calls atomic.Int32
	node, client := newRecentTxTestNode(t, 2, func(height uint64) *pb.Block {
		return &pb.Block{Header: &pb.BlockHeader{Height: height}, Body: txs}
	}, &calls)
	s := recentTxTestServer(node, client, nil)
	for _, count := range []int{49, 50, 51, 199, 200, 201} {
		got := recentHistoryRequest(t, s, node, "all", count)
		want := min(count, 200)
		if got.Error != "" || len(got.Txs) != want || got.Txs[0].TxIndex != 4999 || got.Txs[want-1].TxIndex != 5000-want {
			t.Fatalf("count=%d: invalid bounded page: %+v", count, got)
		}
	}
	if got := calls.Load(); got != 6 {
		t.Fatalf("one high-transaction block should fill each page: calls=%d", got)
	}
}
