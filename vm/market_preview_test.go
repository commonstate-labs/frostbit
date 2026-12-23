package vm

import (
	"bytes"
	"context"
	"fmt"
	"math/big"
	"reflect"
	"runtime"
	"testing"
	"time"

	"dex/config"
	"dex/db"
	"dex/future"
	"dex/keys"
	"dex/pb"
	"dex/queryevents"

	"google.golang.org/protobuf/proto"
)

func TestMarketPreviewDetachedExecution(t *testing.T) {
	manager, block := newSpotFeePerfBlock(t, 5, 1, 0, 0)
	spot := queryevents.PreviewMarket{Pair: spotFeePerfPair}
	tickets := map[string]string{"spot-0000": "taker", "ask-new-0000": "maker", "cancel-ask-cancel-0000": "cancel"}
	before, root := proto.Clone(block), bytes.Clone(manager.GetStateFingerprint())
	preview := func(ctx context.Context) (*queryevents.MarketPreview, error) {
		return PreviewMarkets(ctx, manager, config.DefaultConfig(), 999, block, []queryevents.PreviewMarket{spot}, tickets)
	}
	result, err := preview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(before, block) || !bytes.Equal(root, manager.GetStateFingerprint()) {
		t.Fatal("preview mutated pending transactions or committed state")
	}
	if h, ok, err := manager.GetFinalizedStateHeight(); err != nil || !ok || h != 1 {
		t.Fatalf("height after preview: %d, %v, %v", h, ok, err)
	}
	if len(result.Books) != 1 || len(result.Books[0].Asks) != 0 || len(result.Books[0].Fills) != 5 ||
		len(result.Orders) != 3 || !result.Orders["cancel"].Cancel {
		t.Fatalf("incorrect post-prefix result: %+v", result)
	}
	truth, _, _ := executeSpotFeePerfBlock(t, manager, block, true)
	var fee, rebate big.Int
	for _, rc := range truth.Receipts {
		for _, e := range rc.Events {
			if e.Kind != EventOrderMatched {
				continue
			}
			fee.Add(&fee, previewAmount(e.Payload["spot_taker_fee"]))
			if e.Payload["maker_order_id"] == "ask-new-0000" {
				rebate.Add(&rebate, previewAmount(e.Payload["spot_maker_rebate"]))
			}
		}
	}
	maker, taker := result.Orders["maker"], result.Orders["taker"]
	if taker.Filled != "500000000" || taker.Remaining != "0" || taker.Average != "100000000" ||
		taker.FeeToken != "BTC" || taker.Fee != fee.String() || taker.Available["BTC"] == "" ||
		maker.Filled != "100000000" || maker.Rebate != rebate.String() || maker.RebateToken != "BTC" {
		t.Fatalf("projection disagrees with full VM: maker=%+v taker=%+v", maker, taker)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := preview(cancelled); err == nil {
		t.Fatal("accepted cancelled projection")
	}
	block.Header.PrevBlockHash = "fork"
	if _, err := preview(context.Background()); err == nil {
		t.Fatal("accepted different parent")
	}
}

func TestMarketPreviewFutureAndSpotIsolation(t *testing.T) {
	sv := newFutureMarketTestView(t, spotFeePerfPair)
	putProposalFutureMaker(t, sv, spotFeePerfPair, "long", "alice", future.Long,
		big.NewInt(100000000), big.NewInt(10), big.NewInt(4), 10)
	m := queryevents.PreviewMarket{Pair: spotFeePerfPair, Future: true}
	capture := marketPreviewCapture{ctx: context.Background(), markets: []queryevents.PreviewMarket{m, {Pair: m.Pair}}, tickets: map[string]string{"long": "mine"}}
	block := &pb.Block{Body: []*pb.AnyTx{{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{TxId: "long", FromAddress: "alice"}, Quantity: "10", Pair: m.Pair, Side: int32(future.Long),
	}}}}}
	rc := &Receipt{TxID: "long", Status: "SUCCEED", Events: []Event{
		{Kind: EventOrderMatched, Payload: map[string]string{"price": "90", "quantity": "3"}},
		{Kind: EventOrderMatched, Payload: map[string]string{"price": "110", "quantity": "1"}},
		{Kind: EventFeeCharged, Payload: map[string]string{"role": "taker", "owner": "alice", "token": "USDT", "fee": "3"}},
	}}
	if err := capture.capturePostTransactions(sv, block, []*Receipt{rc}); err != nil {
		t.Fatal(err)
	}
	got := capture.preview
	o := got.Orders["mine"]
	if len(got.Books) != 1 || !got.Books[0].Future || len(got.Books[0].Bids) != 1 || got.Books[0].Bids[0].Amount != "6" ||
		o.Average != "95" || o.Filled != "4" || o.Remaining != "6" || o.FeeToken != "USDT" || o.Fee != "3" {
		t.Fatalf("perpetual projection: %+v", got)
	}
}

func TestMarketPreviewWideWeightedAverage(t *testing.T) {
	sv := newFutureMarketTestView(t, spotFeePerfPair)
	m := queryevents.PreviewMarket{Pair: spotFeePerfPair, Future: true}
	capture := marketPreviewCapture{ctx: context.Background(), markets: []queryevents.PreviewMarket{m}, tickets: map[string]string{"wide": "mine"}}
	block := &pb.Block{Body: []*pb.AnyTx{{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{TxId: "wide", FromAddress: "alice"}, Quantity: "4", Pair: m.Pair, Side: int32(future.Long),
	}}}}}
	                                                                              
	low := new(big.Int).Sub(MaxUint256, big.NewInt(5))
	rc := &Receipt{TxID: "wide", Status: "SUCCEED", Events: []Event{
		{Kind: EventOrderMatched, Payload: map[string]string{"price": low.String(), "quantity": "1"}},
		{Kind: EventOrderMatched, Payload: map[string]string{"price": MaxUint256.String(), "quantity": "3"}},
	}}
	if err := capture.capturePostTransactions(sv, block, []*Receipt{rc}); err != nil {
		t.Fatal(err)
	}
	want := new(big.Int).Sub(MaxUint256, big.NewInt(2)).String()
	if o := capture.preview.Orders["mine"]; o.Average != want || o.Filled != "4" || o.Remaining != "0" {
		t.Fatalf("wide weighted average: got %+v, want average %s with 4 filled", o, want)
	}
}

func TestMarketPreviewIndexBudget(t *testing.T) {
	mgr := newOrderExpiryPerfManager(t, "preview-budget")
	x := NewExecutorWithWitnessService(mgr, nil, nil, nil)
	calls := 0
	x.ScanKeysAfterFn = func(prefix, after string, limit int, reverse bool) ([]string, error) {
		if limit <= 0 || limit > previewPageSize {
			t.Fatalf("unbounded page read: %d", limit)
		}
		calls++
		rows := make([]string, limit)
		for i := 0; i < limit; i++ {
			rows[i] = fmt.Sprintf("%sprice:%010d|order_id:%05d", prefix, calls, i)
		}
		return rows, nil
	}
	c := &marketPreviewCapture{ctx: context.Background()}
	c.bindBookCursors(x)
	prefix := keys.KeyOrderPriceIndexPrefix(spotFeePerfPair, pb.OrderSide_BUY, false)
	cur, ok, err := x.OpenKeysCursorFn(prefix, "", true)
	if !ok || err != nil {
		t.Fatalf("open cursor failed: ok=%v err=%v", ok, err)
	}
	defer cur.Close()
	for i := 0; i <= previewScanLimit; i++ {
		hasNext, nextErr := cur.Next()
		if nextErr != nil {
			if c.capturePostTransaction(nil, nil, 0, nil, nil) == nil {
				t.Fatal("index cap must suppress the entire preview")
			}
			return
		}
		if !hasNext {
			t.Fatalf("cursor stopped unexpectedly at %d", i)
		}
	}
	t.Fatal("index cap did not trigger")
}

                                                                            
                                                                            
func TestMarketPreviewPagedDepthIO(t *testing.T) {
	for _, n := range []int{63, 64, 65, 199, 200, 201, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			manager := newOrderExpiryPerfManager(t, "preview-depth")
			seed := NewStateView(nil, nil)
			add := func(sv StateView, id string) {
				putProposalSpotMaker(t, sv, "BTC", "USDT", id, "maker", pb.OrderSide_SELL,
					big.NewInt(100000000), big.NewInt(4), big.NewInt(1))
			}
			for i := 0; i < n; i++ {
				add(seed, fmt.Sprintf("%05d", i))
			}
			commitOrderExpiryRealView(t, manager, nil, 1, seed)
			sv, io := newOrderExpiryRealView(manager, nil, 999)
			x := NewExecutorWithWitnessService(manager, nil, nil, nil)
			x.ScanWithLimitFn = sv.scanLimit
			x.ScanWithLimitAfterFn = sv.scanLimitAfter
			x.ScanKeysAfterFn = func(p, a string, l int, r bool) ([]string, error) {
				io.scans++
				io.prefixes[p]++
				rows, err := manager.ScanKeysWithLimitOrderedAfter(p, a, l, r)
				io.scanRows += len(rows)
				return rows, err
			}
			capture := marketPreviewCapture{ctx: context.Background()}
			capture.bindBookCursors(x)
			sv.BindOrderbookCursors(x.OpenFutureBookCursorFn, x.OpenKeysCursorFn)
			price, _ := db.PriceToKey128("100000000")
			sv.Del(keys.KeyOrderPriceIndex(spotFeePerfPair, pb.OrderSide_SELL, false, price, "00000"))
			add(sv, "new")
			market := queryevents.PreviewMarket{Pair: spotFeePerfPair}
			budget := 20000
			levels, err := previewDepth(context.Background(), sv, market, pb.OrderSide_SELL, &budget)
			if err != nil || len(levels) != 1 || levels[0].Amount != fmt.Sprint(3*n) {
				t.Fatalf("depth=%+v err=%v", levels, err)
			}
			                                                                                 
			firstScans, firstRows := io.scans, io.scanRows
			budget = 20000
			if levels2, err := previewDepth(context.Background(), sv, market, pb.OrderSide_SELL, &budget); err != nil || len(levels2) != 1 || levels2[0].Amount != fmt.Sprint(3*n) {
				t.Fatalf("second depth=%+v err=%v", levels2, err)
			}
			if io.scans != firstScans || io.scanRows != firstRows {
				t.Fatalf("reopened cursor rescanned DB: before=(%d,%d) after=(%d,%d)", firstScans, firstRows, io.scans, io.scanRows)
			}
			expectedScans := n/previewPageSize + 1
			pages := n/proposalSpotProjectionScanBatch + 1
			t.Logf("remaining=%d IO=%+v", budget, io)
			if io.gets != 0 || io.batches > pages || io.batchKeys != n-1 || io.scans != expectedScans || io.scanRows != n {
				t.Fatalf("expected lazy paged cursors: got scans=%d want=%d rows=%d want=%d IO=%+v", io.scans, expectedScans, io.scanRows, n, io)
			}
			if n > proposalSpotProjectionScanBatch {
				budget = proposalSpotProjectionScanBatch
				if partial, err := previewDepth(context.Background(), sv, market, pb.OrderSide_SELL, &budget); err == nil || partial != nil {
					t.Fatal("returned a truncated level")
				}
			}
		})
	}
}

func TestMarketPreviewManyMarketsLargeBooks(t *testing.T) {
	mgr := newOrderExpiryPerfManager(t, "preview-20-markets")
	seed := NewStateView(func(string) ([]byte, error) { return nil, nil }, nil)
	const numMarkets = 20
	const ordersPerSide = 1100                                                    
	var markets []queryevents.PreviewMarket
	for m := 0; m < numMarkets; m++ {
		pair := fmt.Sprintf("M%02d_ETH.DAI", m)
		markets = append(markets, queryevents.PreviewMarket{Pair: pair, Future: true})
		for i := 0; i < ordersPerSide; i++ {
			putProposalFutureMaker(t, seed, pair, fmt.Sprintf("b-%02d-%04d", m, i), "maker", future.Long,
				big.NewInt(int64(100000000-i)), big.NewInt(10), big.NewInt(0), 10)
			putProposalFutureMaker(t, seed, pair, fmt.Sprintf("s-%02d-%04d", m, i), "maker", future.Short,
				big.NewInt(int64(200000000+i)), big.NewInt(10), big.NewInt(0), 10)
		}
	}
	commitOrderExpiryRealView(t, mgr, nil, 1, seed)
	root := bytes.Clone(mgr.GetStateFingerprint())
	sv, io := newOrderExpiryRealView(mgr, nil, 999)
	x := NewExecutorWithWitnessService(mgr, nil, nil, nil)
	x.ScanWithLimitAfterFn = sv.scanLimitAfter
	x.ScanKeysAfterFn = func(p, a string, l int, r bool) ([]string, error) {
		io.scans++
		io.prefixes[p]++
		rows, err := mgr.ScanKeysWithLimitOrderedAfter(p, a, l, r)
		io.scanRows += len(rows)
		return rows, err
	}
	capture := &marketPreviewCapture{ctx: context.Background(), markets: markets[:16]}
	capture.bindBookCursors(x)
	sv.BindOrderbookCursors(x.OpenFutureBookCursorFn, x.OpenKeysCursorFn)
	for m := 0; m < numMarkets; m++ {
		pair := fmt.Sprintf("M%02d_ETH.DAI", m)
		for _, side := range []pb.OrderSide{pb.OrderSide_BUY, pb.OrderSide_SELL} {
			pfx := keys.KeyFutureOrderPriceIndexPrefix(pair, side, false)
			cur, ok, err := x.OpenFutureBookCursorFn(pfx, "", side == pb.OrderSide_BUY)
			if !ok || err != nil {
				t.Fatalf("open future cursor %s failed: %v", pair, err)
			}
			                                                                          
			for k := 0; k < 3; k++ {
				if _, valid := cur.Current(); !valid {
					t.Fatalf("missing resting order %s %v %d", pair, side, k)
				}
				if k < 2 {
					if hasNext, err := cur.Next(); err != nil || !hasNext {
						t.Fatalf("next failed: %v %v", hasNext, err)
					}
				}
			}
			cur.Close()
		}
	}
	wantRows := numMarkets * 2 * previewPageSize
	if io.scanRows != wantRows || io.scans != numMarkets*2 || !bytes.Equal(root, mgr.GetStateFingerprint()) {
		t.Fatalf("expected 1 page per side across 20 markets: scans=%d rows=%d wantRows=%d", io.scans, io.scanRows, wantRows)
	}
}

func TestMarketPreviewLocal20BlockIO(t *testing.T) {
	manager, block := newSpotFeePerfBlock(t, 1000, 990, 4000, 0)
	root := bytes.Clone(manager.GetStateFingerprint())
	markets := []queryevents.PreviewMarket{{Pair: spotFeePerfPair}, {Pair: spotFeePerfPair, Future: true}}
	run := func(capture *marketPreviewCapture, cached bool) (spotFeePerfIO, uint64) {
		reg := NewHandlerRegistry()
		if err := RegisterDefaultHandlers(reg); err != nil {
			t.Fatal(err)
		}
		x := NewExecutorWithWitnessService(manager, reg, nil, nil)
		x.SetNetworkChainID(999)
		x.explorerObserver = false
		var io spotFeePerfIO
		countSpotFeePerfIO(x, &io)
		if cached {
			capture.bindBookCursors(x)
		} else {
			x.HotState = nil
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		start := time.Now()
		r, err := x.buildSpecResult(proto.Clone(block).(*pb.Block), false, capture)
		elapsed := time.Since(start)
		runtime.ReadMemStats(&after)
		if err != nil || r == nil || !r.Valid || len(r.Receipts) != 5000 || !bytes.Equal(root, manager.GetStateFingerprint()) {
			t.Fatalf("detached VM: %v", err)
		}
		t.Logf("cached=%v tx=%d IO=%+v time=%v bytes=%d allocs=%d", cached, len(block.Body), io, elapsed, after.TotalAlloc-before.TotalAlloc, after.Mallocs-before.Mallocs)
		return io, after.TotalAlloc - before.TotalAlloc
	}
	tickets := map[string]string{"spot-0000": "one", "future-0000": "two"}
	cold := &marketPreviewCapture{ctx: context.Background(), markets: markets, tickets: tickets}
	baseline, coldBytes := run(cold, false)
	capture := &marketPreviewCapture{ctx: context.Background(), markets: markets, tickets: tickets}
	projected, newBytes := run(capture, true)
	if len(capture.preview.Books) != 2 || len(capture.preview.Orders) != 2 || len(capture.preview.Books[0].Fills) != 12 ||
		!reflect.DeepEqual(cold.preview, capture.preview) || newBytes > coldBytes ||
		projected.gets > baseline.gets+2 || projected.batches > baseline.batches+2 || projected.bookScans > 24 || projected.bookRows > 1004 {
		t.Fatalf("projection work not bounded: books=%d orders=%d before=%+v after=%+v", len(capture.preview.Books), len(capture.preview.Orders), baseline, projected)
	}
}
