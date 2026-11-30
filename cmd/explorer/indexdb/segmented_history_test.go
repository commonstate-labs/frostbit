package indexdb

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"dex/assetid"
	"dex/future"
	"dex/keys"
	"dex/pb"
)

                                                                              
func segmentOrderMutations(id string, filled bool) []*pb.ReadModelMutation {
	const owner, pair = "alice", "FB_USDT"
	spot, perp := pb.OrderStateStatus_ORDER_OPEN, pb.FutureOrderStatus_FUTURE_ORDER_OPEN
	retention := pb.ReadModelRetention_READ_MODEL_RETENTION_CURRENT
	if filled {
		spot, perp = pb.OrderStateStatus_ORDER_FILLED, pb.FutureOrderStatus_FUTURE_ORDER_FILLED
		retention = pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED
	}
	                                                                  
	spotKey := keys.KeySpotAccountOrder(owner, pair, spot, 1, id)
	perpKey := keys.KeyFutureAccountOrder(owner, pair, perp, 1, id)
	return []*pb.ReadModelMutation{
		readModelPut(0, spotKey, []byte(id), retention),
		readModelPut(1, keys.KeySpotAccountOrderRecent(owner, spot, 1, pair, id), []byte(spotKey), retention),
		readModelPut(2, perpKey, []byte(id), retention),
		readModelPut(3, keys.KeyFutureAccountOrderRecent(owner, perp, 1, pair, id), []byte(perpKey), retention),
	}
}

func joinSegmentMutations(groups ...[]*pb.ReadModelMutation) []*pb.ReadModelMutation {
	var out []*pb.ReadModelMutation
	for _, group := range groups {
		for _, m := range group {
			m.Ordinal = uint32(len(out))
			out = append(out, m)
		}
	}
	return out
}

func assertSegmentOrders(t *testing.T, idb *IndexDB, status string, want ...string) {
	t.Helper()
	for _, query := range []func(string, string, string, int) (map[string][]byte, error){idb.ScanSpotAccountOrders, idb.ScanFutureAccountOrders} {
		for _, pair := range []string{"", "FB_USDT"} {
			rows, err := query("alice", pair, status, 40)
			if err != nil {
				t.Fatal(err)
			}
			var values []string
			for _, raw := range rows {
				values = append(values, string(raw))
			}
			slices.Sort(values)
			if !slices.Equal(values, want) {
				t.Fatalf("pair=%q status=%q: got %v, want %v", pair, status, values, want)
			}
		}
	}
}

func TestSegmentedHistoryAtomicOrderViewsAndRestart(t *testing.T) {
	path := t.TempDir()
	idb, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = idb.Close() }()
	if err := idb.ResetAssetTransactions("source", 1); err != nil {
		t.Fatal(err)
	}
	b1, m1 := earningsTestBlock(t, 1, earningsMinerA, earningsReward(earningsMinerA, "BLOCK_PROPOSER", assetid.FB, "5"))
	pos1 := terminalFuturePosition("before", "alice", "FB_USDT", future.StatusClosed, 1)
	m1 = sealedReadModel(t, b1, joinSegmentMutations(m1.Mutations, segmentOrderMutations("before", true), segmentOrderMutations("stale", false), segmentOrderMutations("fresh-again", false), terminalFuturePositionMutations(t, pos1))...)
	if err := idb.IndexBlockWithReadModel(b1, m1); err != nil {
		t.Fatal(err)
	}
	b4, m4 := earningsTestBlock(t, 4, earningsMinerA, earningsReward(earningsMinerA, "BLOCK_PROPOSER", assetid.FB, "7"))
	pos4 := terminalFuturePosition("after", "alice", "FB_USDT", future.StatusLiquidated, 4)
	m4 = sealedReadModel(t, b4, joinSegmentMutations(m4.Mutations, segmentOrderMutations("after", true), segmentOrderMutations("fresh-again", false), terminalFuturePositionMutations(t, pos4))...)
	if err := idb.IndexBlockWithReadModel(b4, m4); err == nil {
		t.Fatal("ordinary append skipped gap")
	}
	if err := idb.IndexBlockAfterGap(b4, m4, 3); err == nil {
		t.Fatal("unproven gap start accepted")
	}
	bad := sealedReadModel(t, b4, readModelPut(0, minerEarningsProjectionKey, []byte("bad"), pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED))
	if err := idb.IndexBlockAfterGap(b4, bad, 2); err == nil {
		t.Fatal("malformed head accepted")
	}
	if h, err := idb.GetHistoryMetadata(); err != nil || h != nil {
		t.Fatalf("failed batch published gap: %+v, %v", h, err)
	}
	if h, err := idb.GetSyncHeight(); err != nil || h != 1 {
		t.Fatalf("failed batch moved height: %d %v", h, err)
	}
	assertSegmentOrders(t, idb, "open", "fresh-again", "stale")
	if err := idb.IndexBlockAfterGap(b4, m4, 2); err != nil {
		t.Fatal(err)
	}
	if err := idb.IndexBlockAfterGap(b4, m4, 2); err != nil {
		t.Fatal(err)
	}
	if err := idb.IndexBlockAfterGap(b4, m4, 3); err == nil {
		t.Fatal("replayed gap start changed")
	}
	assertSegmentOrders(t, idb, "open", "fresh-again")
	assertSegmentOrders(t, idb, "filled", "after", "before")
	if err := idb.Close(); err != nil {
		t.Fatal(err)
	}
	idb, err = New(path)
	if err != nil {
		t.Fatal(err)
	}
	assertSegmentOrders(t, idb, "all", "after", "before", "fresh-again")
	b7, m7 := earningsTestBlock(t, 7, earningsMinerA)
	bad = sealedReadModel(t, b7, readModelPut(0, minerEarningsProjectionKey, []byte("bad"), pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED))
	if err := idb.IndexBlockAfterGap(b7, bad, 5); err == nil {
		t.Fatal("accepted malformed second segment")
	}
	assertSegmentOrders(t, idb, "open", "fresh-again")
	if err := idb.IndexBlockAfterGap(b7, m7, 5); err != nil {
		t.Fatal(err)
	}
	b8, m8 := earningsTestBlock(t, 8, earningsMinerA)
	if err := idb.IndexBlockWithReadModel(b8, m8); err != nil {
		t.Fatal(err)
	}
	assertSegmentOrders(t, idb, "open")
	assertSegmentOrders(t, idb, "all", "after", "before")
	history, err := idb.GetHistoryMetadata()
	if err != nil || history == nil || history.GapCount != 2 || history.LastGapStart != 5 || history.LastGapEnd != 6 || history.BaseHeight != 1 || !history.Partial {
		t.Fatalf("history %+v %v", history, err)
	}
	for _, interval := range [][3]uint64{{1, 0, 0}, {2, 2, 3}, {3, 2, 3}, {4, 0, 0}, {5, 5, 6}, {6, 5, 6}, {7, 0, 0}, {8, 0, 0}} {
		a, b, err := idb.HistoryGapAt(interval[0])
		if err != nil || a != interval[1] || b != interval[2] {
			t.Fatalf("interval at %d: %d..%d %v", interval[0], a, b, err)
		}
	}
	pos, err := idb.GetFuturePositionHistoryPage("alice", "", "closed", "", 5)
	if err != nil || pos.CompleteFromHeight != 7 || pos.HistoryCoverage.GapCount != 2 || !reflect.DeepEqual(futurePositionIDs(pos.Positions), []string{"after", "before"}) {
		t.Fatalf("positions %+v %v", pos, err)
	}
	notes, err := idb.GetNotifications("alice", "", "", 10, 0, false)
	if err != nil || !notes.Partial || notes.CompleteFromHeight != 7 || notes.HistoryCoverage.GapCount != 2 {
		t.Fatalf("notifications %+v %v", notes, err)
	}
	am, err := idb.GetAssetTransactionMetadata()
	if err != nil || am.CoverageGaps != 2 || am.LastGapEnd != 6 || am.IndexedHeight != 8 {
		t.Fatalf("assets %+v %v", am, err)
	}
	ep := earningsPage(t, idb, earningsMinerA, "summary", "", "", 20)
	if !ep.Partial || ep.MissingBlocks != "4" || ep.FB.Total != "12" || ep.ProducedBlocks != "4" {
		t.Fatalf("earnings %+v", ep)
	}
	for height, known := range []bool{true, false, false, true, false, false, true, true} {
		p := earningsPage(t, idb, earningsMinerA, "rewards", fmt.Sprint(height+1), "", 20)
		if p.DetailAvailable != known {
			t.Fatalf("earnings at %d availability %v", height+1, p.DetailAvailable)
		}
	}
}

func TestSegmentedHistoryHolderCheckpointAndCatchup(t *testing.T) {
	idb := newReadModelTestDB(t)
	holderTestReady(t, idb, nil, nil)
	b4 := readModelTestBlock(4, "block-4", "block-3")
	m4 := sealedReadModel(t, b4, holderTestMutations(holderTestClaim(holderTestOwner(0), assetid.FB, "9"))...)
	if err := idb.IndexBlockAfterGap(b4, m4, 2); err != nil {
		t.Fatal(err)
	}
	if m, err := idb.GetHolderBootstrapState(); err != nil || m != nil {
		t.Fatalf("old holder baseline survived %+v %v", m, err)
	}
	page := holderTestPage("balance")
	page.Height, page.BlockID = 3, "wrong-3"
	if err := idb.BeginHolderBaseline("source", page); err == nil {
		t.Fatal("false gap-end checkpoint accepted")
	}
	page.BlockID = "block-3"
	if err := idb.BeginHolderBaseline("source", page); err != nil {
		t.Fatal(err)
	}
	b5 := readModelTestBlock(5, "block-5", "block-4")
	m5 := sealedReadModel(t, b5, holderTestMutations()...)
	if err := idb.IndexBlockWithReadModel(b5, m5); err != nil {
		t.Fatal(err)
	}
	if err := idb.ImportHolderBaselinePage("source", "", page); err != nil {
		t.Fatal(err)
	}
	page.Family = "claim_total"
	if err := idb.ImportHolderBaselinePage("source", "", page); err != nil {
		t.Fatal(err)
	}
	if err := idb.ConfirmHolderBaseline(); err != nil {
		t.Fatal(err)
	}
	if err := idb.IndexHolderCatchupBlock(b5, m5); err == nil {
		t.Fatal("out-of-order holder replay accepted")
	}
	tampered := sealedReadModel(t, b4, holderTestMutations()...)
	if err := idb.IndexHolderCatchupBlock(b4, tampered); err == nil {
		t.Fatal("different sidecar accepted by holder replay")
	}
	if err := idb.IndexHolderCatchupBlock(b4, m4); err != nil {
		t.Fatal(err)
	}
	if err := idb.IndexHolderCatchupBlock(b5, m5); err != nil {
		t.Fatal(err)
	}
	m, err := idb.GetHolderBootstrapState()
	if err != nil || m.Phase != "ready" || m.IndexedHeight != 5 {
		t.Fatalf("holders %+v %v", m, err)
	}
	page = holderTestPage("balance")
	page.Height, page.BlockID = 8, "block-8"
	if err := idb.BeginHolderBaseline("source", page); err != nil {
		t.Fatal(err)
	}
	b8 := readModelTestBlock(8, "block-8", "block-7")
	if err := idb.IndexBlockAfterGap(b8, sealedReadModel(t, b8), 6); err != nil {
		t.Fatal(err)
	}
	if err := idb.ImportHolderBaselinePage("source", "", page); err != nil {
		t.Fatal(err)
	}
	page.Family = "claim_total"
	if err := idb.ImportHolderBaselinePage("source", "", page); err != nil {
		t.Fatal(err)
	}
	if err := idb.ConfirmHolderBaseline(); err != nil {
		t.Fatal(err)
	}
	m, err = idb.GetHolderBootstrapState()
	if err != nil || m.Phase != "ready" || m.IndexedHeight != 8 {
		t.Fatalf("covering checkpoint %+v %v", m, err)
	}

	                                                                      
	                                                                           
	page.Family, page.Height, page.BlockID = "balance", 9, "wrong-9"
	if err := idb.BeginHolderBaseline("source", page); err != nil {
		t.Fatal(err)
	}
	b9 := readModelTestBlock(9, "block-9", "block-8")
	if err := idb.IndexBlockWithReadModel(b9, sealedReadModel(t, b9)); err != nil {
		t.Fatal(err)
	}
	if err := idb.ImportHolderBaselinePage("source", "", page); err != nil {
		t.Fatal(err)
	}
	page.Family = "claim_total"
	if err := idb.ImportHolderBaselinePage("source", "", page); err != nil {
		t.Fatal(err)
	}
	if err := idb.ConfirmHolderBaseline(); err == nil {
		t.Fatal("confirmed conflicting checkpoint")
	}
	if m, err := idb.GetHolderBootstrapState(); err != nil || m != nil {
		t.Fatalf("retained conflicting checkpoint %+v %v", m, err)
	}
}

func TestSegmentedHistoryLargeGapWorkBound(t *testing.T) {
	for _, size := range []uint64{1, 100_000_000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			idb := newReadModelTestDB(t)
			b1 := readModelTestBlock(1, "one", "genesis")
			if err := idb.IndexBlockWithReadModel(b1, sealedReadModel(t, b1)); err != nil {
				t.Fatal(err)
			}
			b := idb.NewBatch()
			if err := recordHistoryGap(b, &HistoryMetadata{Version: 1, BaseHeight: 1}, 2, 1+size, "prev"); err != nil {
				t.Fatal(err)
			}
			if got := b.batch.Count(); got != 4 {
				t.Fatalf("gap requires %d Pebble ops", got)
			}
			b.Close()
			head := readModelTestBlock(2+size, "head", "prev")
			if err := idb.IndexBlockAfterGap(head, sealedReadModel(t, head), 2); err != nil {
				t.Fatal(err)
			}
			result, err := idb.PruneToKeepLimitedResult(head.Header.Height, 1, 2)
			if err != nil || result.ProcessedHeights != 2 || result.CursorAfter != head.Header.Height || result.PrunedHeights != 1 {
				t.Fatalf("prune %+v %v", result, err)
			}
			meta, err := idb.GetHistoryMetadata()
			if err != nil || meta.GapCount != 1 || meta.LastGapEnd != 1+size {
				t.Fatalf("lost gap at retention %+v %v", meta, err)
			}
		})
	}
}

func BenchmarkSegmentedHistoryAppend(b *testing.B) {
	for _, size := range []uint64{0, 1, 100_000_000} {
		b.Run(fmt.Sprintf("missing-%d", size), func(b *testing.B) {
			idb, err := New(b.TempDir())
			if err != nil {
				b.Fatal(err)
			}
			defer idb.Close()
			groups := make([][]*pb.ReadModelMutation, 2500)
			for i := range groups {
				groups[i] = segmentOrderMutations(fmt.Sprint(i), false)
			}
			block := readModelTestBlock(1, "seed", "genesis")
			if err := idb.IndexBlockWithReadModel(block, sealedReadModel(b, block, joinSegmentMutations(groups...)...)); err != nil {
				b.Fatal(err)
			}
			                                                                   
			                                                                 
			block = readModelTestBlock(3, "seed-segment", "anchor")
			if err := idb.IndexBlockAfterGap(block, sealedReadModel(b, block, joinSegmentMutations(groups...)...), 2); err != nil {
				b.Fatal(err)
			}
			before := idb.db.Metrics().WAL.BytesIn
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				next := block.Header.Height + 1
				block = readModelTestBlock(next+size, fmt.Sprint(i), block.BlockHash)
				model := sealedReadModel(b, block, joinSegmentMutations(groups[:10]...)...)
				if size == 0 {
					err = idb.IndexBlockWithReadModel(block, model)
				} else {
					err = idb.IndexBlockAfterGap(block, model, next)
				}
				if err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(idb.db.Metrics().WAL.BytesIn-before)/float64(b.N), "WAL-B/op")
		})
	}
}
