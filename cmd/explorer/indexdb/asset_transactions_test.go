package indexdb

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"dex/pb"
)

func recentTestBlock(height uint64, count int, asset string) *pb.Block {
	b := &pb.Block{BlockHash: fmt.Sprintf("block-%d", height), Header: &pb.BlockHeader{Height: height, PrevBlockHash: fmt.Sprintf("block-%d", height-1)}}
	for i := 0; i < count; i++ {
		b.Body = append(b.Body, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{TxId: fmt.Sprintf("0x%064x", height*100000+uint64(i)), FromAddress: "0xcb73fffab80793641be51b39e5cb8cadf7d192bf", Status: pb.Status_SUCCEED}, TokenAddress: asset, Amount: "300000000", To: "0xb97795ad51a8102b1f11df86fe765a45b9e3adf5",
		}}})
	}
	return b
}

func TestAssetTransactionsBoundedRestartRetentionAndCursor(t *testing.T) {
	for _, n := range []int{999, 1000, 1001, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "index")
			idb, err := New(path)
			if err != nil {
				t.Fatal(err)
			}
			if err = idb.ResetAssetTransactions("node", 1); err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			work, err := idb.IndexAssetTransactions(recentTestBlock(1, n, "FB"), nil)
			if err != nil {
				t.Fatal(err)
			}
			want := min(n, 1000)
			if work.Writes != want || work.Reads != 1 || work.Scanned != 0 {
				t.Fatalf("unbounded initial work %+v", work)
			}
			t.Logf("input=%d written=%d scanned=%d logical_bytes=%d duration=%s", n, work.Writes, work.Scanned, work.Bytes, time.Since(started))
			page, err := idb.GetAssetTransactionsPage(context.Background(), "FB", "", 200)
			if err != nil {
				t.Fatal(err)
			}
			if page.Retained != want || page.Items[0].TxIndex != n-1 {
				t.Fatalf("page %+v", page)
			}
			oldCursor := page.NextCursor
			if _, err = idb.GetAssetTransactionsPage(context.Background(), "BTC", oldCursor, 200); err != ErrInvalidHolderCursor {
				t.Fatalf("cross asset cursor: %v", err)
			}
			all := len(page.Items)
			seen := map[string]bool{}
			for _, r := range page.Items {
				seen[r.TxID] = true
			}
			for page.HasMore {
				page, err = idb.GetAssetTransactionsPage(context.Background(), "FB", page.NextCursor, 200)
				if err != nil {
					t.Fatal(err)
				}
				for _, r := range page.Items {
					if seen[r.TxID] {
						t.Fatal("duplicate page entry")
					}
					seen[r.TxID] = true
				}
				all += len(page.Items)
			}
			if all != want {
				t.Fatalf("pagination %d want %d", all, want)
			}
			work, err = idb.IndexAssetTransactions(recentTestBlock(2, 2, "FB"), nil)
			if err != nil {
				t.Fatal(err)
			}
			if work.Scanned != max(0, want+2-1000) || work.Reads != 3 {
				t.Fatalf("eviction work %+v", work)
			}
			                                                            
			if raw, _ := idb.Get(KeyTxDetail(recentTestBlock(2, 1, "FB").Body[0].GetTxId())); raw != "" {
				t.Fatal("unexpected shared detail")
			}
			if err = idb.Close(); err != nil {
				t.Fatal(err)
			}
			idb, err = New(path)
			if err != nil {
				t.Fatal(err)
			}
			defer idb.Close()
			page, err = idb.GetAssetTransactionsPage(context.Background(), "FB", "", 200)
			if err != nil || page.Retained != 1000 {
				t.Fatalf("restart %v %+v", err, page)
			}
			work, err = idb.IndexAssetTransactions(recentTestBlock(2, 2, "FB"), nil)
			if err != nil || work.Writes != 0 {
				t.Fatalf("replay %+v %v", work, err)
			}
			work, err = idb.IndexAssetTransactions(recentTestBlock(3, 5000, "FB"), nil)
			if err != nil || work.Writes != 1000 || work.Scanned != 0 || work.SeenScanned != 1000 || work.Reads != 1 {
				t.Fatalf("replace window %+v %v", work, err)
			}
			if _, err = idb.GetAssetTransactionsPage(context.Background(), "FB", oldCursor, 200); err != ErrInvalidHolderCursor {
				t.Fatalf("evicted cursor %v", err)
			}
			page, err = idb.GetAssetTransactionsPage(context.Background(), "FB", "", 1)
			if err != nil {
				t.Fatal(err)
			}
			cursor := page.NextCursor
			if err = idb.ResetAssetTransactions("other", 4); err != nil {
				t.Fatal(err)
			}
			if _, err = idb.IndexAssetTransactions(recentTestBlock(4, 2, "FB"), nil); err != nil {
				t.Fatal(err)
			}
			if _, err = idb.GetAssetTransactionsPage(context.Background(), "FB", cursor, 200); err != ErrInvalidHolderCursor {
				t.Fatalf("reset cursor %v", err)
			}
		})
	}
}

func TestAssetTransactionDedupAroundFullWindow(t *testing.T) {
	for _, n := range []int{999, 1000, 1001, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			idb, err := New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer idb.Close()
			if err = idb.ResetAssetTransactions("node", 1); err != nil {
				t.Fatal(err)
			}
			old := recentTestBlock(1, 1000, "FB")
			if _, err = idb.IndexAssetTransactions(old, nil); err != nil {
				t.Fatal(err)
			}
			if err = idb.db.Flush(); err != nil {
				t.Fatal(err)
			}
			incoming := recentTestBlock(2, n, "FB")
			                                                                 
			                                                                  
			incoming.Body[n-1] = old.Body[999]
			w, err := idb.IndexAssetTransactions(incoming, nil)
			if err != nil || w.Writes != min(n-1, AssetTransactionLimit) {
				t.Fatalf("new rows %+v, error %v", w, err)
			}
			if (n < 1000 && (w.SeenScanned != 0 || w.Reads != n+1)) ||
				(n >= 1000 && (w.SeenScanned != 1000 || w.Reads != 1)) {
				t.Fatalf("dedup work %+v", w)
			}
			page, err := idb.GetAssetTransactionsPage(context.Background(), "FB", "", 1)
			if err != nil || page.Retained != 1000 || page.Items[0].TxID != incoming.Body[n-2].GetTxId() {
				t.Fatalf("last retained row %+v, error %v", page, err)
			}
		})
	}
}

func TestAssetTransactionsAssociationsAndNoFeeContamination(t *testing.T) {
	b := recentTestBlock(1, 1, "TOKEN")
	b.Body[0].GetBase().Fee = "1000"
	b.Body = append(b.Body, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{Base: &pb.BaseMessage{TxId: "order", Status: pb.Status_FAILED}, BaseToken: "TOKEN", QuoteToken: "FB", Amount: "5", Price: "2"}}})
	b.Body = append(b.Body, b.Body[1])
	groups, _ := extractAssetTransactions(b, nil)
	if len(groups["TOKEN"]) != 2 || len(groups["FB"]) != 1 || groups["FB"][0].Amount != "" {
		t.Fatalf("incorrect associations %+v", groups)
	}
	if groups["TOKEN"][1].Status != "FAILED" {
		t.Fatal("failed transaction lost")
	}
}

func TestAssetTransactionsLiveIndexAtomicAndHistoricalPrune(t *testing.T) {
	idb, err := New(filepath.Join(t.TempDir(), "index"))
	if err != nil {
		t.Fatal(err)
	}
	defer idb.Close()
	if err = idb.ResetAssetTransactions("node", 1); err != nil {
		t.Fatal(err)
	}
	for h := uint64(1); h <= 3; h++ {
		if err = idb.IndexBlock(recentTestBlock(h, 2, "FB")); err != nil {
			t.Fatal(err)
		}
	}
	if err = idb.PruneToKeepLimited(3, 1, 20); err != nil {
		t.Fatal(err)
	}
	page, err := idb.GetAssetTransactionsPage(context.Background(), "FB", "", 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 6 || page.IndexedHeight != 3 {
		t.Fatalf("retention removed independent summaries %+v", page)
	}
	if err = idb.IndexBlock(recentTestBlock(4, 3, "BTC")); err != nil {
		t.Fatal(err)
	}
	page, err = idb.GetAssetTransactionsPage(context.Background(), "FB", "", 200)
	if err != nil || len(page.Items) != 6 {
		t.Fatal("other asset changed retention", err)
	}
	idb.BindHolderSource("other")
	if _, err = idb.GetAssetTransactionsPage(context.Background(), "FB", "", 50); err != ErrAssetTransactionsUnavailable {
		t.Fatalf("wrong source readable %v", err)
	}
}

func TestAssetTransactionsChurnKeepsDedupMarkersBounded(t *testing.T) {
	idb, err := New(filepath.Join(t.TempDir(), "index"))
	if err != nil {
		t.Fatal(err)
	}
	defer idb.Close()
	if err = idb.ResetAssetTransactions("node", 1); err != nil {
		t.Fatal(err)
	}
	first := recentTestBlock(1, 1000, "br_0123456789012345678901234567890123456789012345678901234567890123")
	asset := first.Body[0].GetTransaction().TokenAddress
	if _, err = idb.IndexAssetTransactions(first, nil); err != nil {
		t.Fatal(err)
	}
	duplicate := recentTestBlock(2, 0, asset)
	duplicate.Body = first.Body[900:]
	w, err := idb.IndexAssetTransactions(duplicate, nil)
	if err != nil || w.Writes != 0 || w.Reads != 101 {
		t.Fatalf("cross-block dedup %+v %v", w, err)
	}
	started := time.Now()
	totalScans := 0
	for h := uint64(3); h <= 52; h++ {
		w, err = idb.IndexAssetTransactions(recentTestBlock(h, 100, asset), nil)
		if err != nil {
			t.Fatal(err)
		}
		if w.Scanned != 100 || w.Reads != 101 || w.Writes != 100 {
			t.Fatalf("churn amplification %+v", w)
		}
		totalScans += w.Scanned
	}
	rows, err := idb.ScanPrefix(assetTxPrefix(asset), 0)
	if err != nil {
		t.Fatal(err)
	}
	markers, err := idb.ScanPrefix(assetTxSeenPrefix(asset), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1000 || len(markers) != 1000 {
		t.Fatalf("leaked rows=%d markers=%d", len(rows), len(markers))
	}
	logical := 0
	for _, row := range append(rows, markers...) {
		logical += len(row.Key) + len(row.Value)
	}
	t.Logf("5000 churn input, evicted rows scanned=%d, live summaries=%d, markers=%d, logical bytes=%d, elapsed=%s", totalScans, len(rows), len(markers), logical, time.Since(started))
}

func TestAssetTransactionsGapPreservesInactiveAsset(t *testing.T) {
	idb, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer idb.Close()
	if err = idb.ResetAssetTransactions("node", 1); err != nil {
		t.Fatal(err)
	}
	if _, err = idb.IndexAssetTransactions(recentTestBlock(1, 1, "FB"), nil); err != nil {
		t.Fatal(err)
	}
	if err = idb.SkipAssetTransactionGap("other", 1, 10); err == nil {
		t.Fatal("wrong source skipped gap")
	}
	if err = idb.SkipAssetTransactionGap("node", 1, 10); err != nil {
		t.Fatal(err)
	}
	if _, err = idb.IndexAssetTransactions(recentTestBlock(10, 1, "BTC"), nil); err != nil {
		t.Fatal(err)
	}
	page, err := idb.GetAssetTransactionsPage(context.Background(), "FB", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.CoverageGaps != 1 || page.LastGapStart != 2 || page.LastGapEnd != 9 || page.IndexedHeight != 10 {
		t.Fatalf("lost cache/coverage %+v", page)
	}
}
