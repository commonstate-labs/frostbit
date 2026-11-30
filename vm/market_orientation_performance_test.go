package vm

import (
	"dex/db"
	"dex/keys"
	"dex/pb"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

type marketOrientationIO struct {
	spotFeePerfIO
	tokenBatches, tokenKeys, marketReads, reverseBookScans int
}

                                                                           
                                                                             
                                                                              
func TestMarketOrientationRealStateViewPerformance(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		fills, takers, reverseTxs int
	}{
		{"maker_page_199", 199, 1, 1},
		{"maker_page_200", 200, 1, 1},
		{"maker_page_201", 201, 1, 1},
		{"local20_5000", 1000, 990, 4000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, canonical := newSpotFeePerfBlock(t, tc.fills, tc.takers, 0, 0)
			baseIO, baseFills := executeMarketOrientationPerfBlock(t, manager, canonical, 0)
			mixed := proto.Clone(canonical).(*pb.Block)
			                                                                 
			                                                                   
			for _, tx := range mixed.Body {
				if base := getBaseMessage(tx); base.FromAddress == spotFeePerfMaker {
					base.Nonce += uint64(tc.reverseTxs)
				}
			}
			reverse := make([]*pb.AnyTx, 0, tc.reverseTxs)
			for i := 0; i < tc.reverseTxs; i++ {
				reverse = append(reverse, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
					Base: &pb.BaseMessage{TxId: fmt.Sprintf("reverse-%04d", i), FromAddress: spotFeePerfMaker, Fee: "1000", Nonce: uint64(i)},
					Op:   pb.OrderOp_ADD, BaseToken: "USDT", QuoteToken: "BTC", Side: pb.OrderSide_SELL,
					Amount: "100000000", Price: "100000000",
				}}})
			}
			mixed.Body = append(reverse, mixed.Body...)
			mixedIO, mixedFills := executeMarketOrientationPerfBlock(t, manager, mixed, tc.reverseTxs)
			if len(baseFills) != tc.fills || !slices.Equal(baseFills, mixedFills) {
				t.Fatalf("maker fills changed: canonical=%d mixed=%d want=%d", len(baseFills), len(mixedFills), tc.fills)
			}
			if baseIO.bookScans == 0 || mixedIO.bookScans != baseIO.bookScans || mixedIO.bookRows != baseIO.bookRows || mixedIO.reverseBookScans != 0 {
				t.Fatalf("unexpected matching IO: canonical=%+v mixed=%+v", baseIO, mixedIO)
			}
			if baseIO.tokenBatches != 1 || baseIO.tokenKeys != 2 || mixedIO.tokenBatches != 1 || mixedIO.tokenKeys != 2 ||
				baseIO.marketReads != 1 || mixedIO.marketReads != 2 {
				t.Fatalf("market IO exceeds the two-token and per-direction cache bounds: canonical=%+v mixed=%+v", baseIO, mixedIO)
			}
		})
	}
}

func executeMarketOrientationPerfBlock(t *testing.T, manager *db.Manager, block *pb.Block, reverseTxs int) (marketOrientationIO, []string) {
	t.Helper()
	registry := NewHandlerRegistry()
	if err := RegisterDefaultHandlers(registry); err != nil {
		t.Fatal(err)
	}
	x := NewExecutor(manager, registry, nil)
	x.SetNetworkChainID(999)
	var io marketOrientationIO
	countSpotFeePerfIO(x, &io.spotFeePerfIO)
	read, batchRead := x.ReadFn, x.BatchReadFn
	x.ReadFn = func(key string) ([]byte, error) {
		if key == keys.KeySpotMarketConfig(spotFeePerfPair) || key == keys.KeySpotMarketConfig("USDT_BTC") {
			io.marketReads++
		}
		return read(key)
	}
	x.BatchReadFn = func(stateKeys []string) (map[string][]byte, error) {
		matched := 0
		for _, key := range stateKeys {
			if key == keys.KeyToken("BTC") || key == keys.KeyToken("USDT") {
				matched++
			}
		}
		if matched > 0 {
			io.tokenBatches++
			io.tokenKeys += matched
		}
		return batchRead(stateKeys)
	}
	reverseBook := []string{
		keys.KeyOrderPriceIndexPrefix("USDT_BTC", pb.OrderSide_BUY, false),
		keys.KeyOrderPriceIndexPrefix("USDT_BTC", pb.OrderSide_SELL, false),
	}
	scan, scanOrdered, scanAfter := x.ScanFn, x.ScanKeysOrderedFn, x.ScanKeysAfterFn
	record := func(prefix string) {
		if slices.Contains(reverseBook, prefix) {
			io.reverseBookScans++
		}
	}
	x.ScanFn = func(prefix string) (map[string][]byte, error) { record(prefix); return scan(prefix) }
	x.ScanKeysOrderedFn = func(prefix string, limit int, reverse bool) ([]string, error) {
		record(prefix)
		return scanOrdered(prefix, limit, reverse)
	}
	x.ScanKeysAfterFn = func(prefix, cursor string, limit int, reverse bool) ([]string, error) {
		record(prefix)
		return scanAfter(prefix, cursor, limit, reverse)
	}
	if openKeys := x.OpenKeysCursorFn; openKeys != nil {
		x.OpenKeysCursorFn = func(prefix, cursor string, reverse bool) (orderedKeyCursor, bool, error) {
			record(prefix)
			return openKeys(prefix, cursor, reverse)
		}
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	result, err := x.buildSpecResult(proto.Clone(block).(*pb.Block), false)
	elapsed := time.Since(start)
	runtime.ReadMemStats(&after)
	if err != nil || result == nil || !result.Valid || len(result.Receipts) != len(block.Body) {
		t.Fatalf("execute %d transactions: %+v, %v", len(block.Body), result, err)
	}
	var fills []string
	for i, rc := range result.Receipts {
		if i < reverseTxs {
			if rc.Status != "FAILED" || !strings.Contains(rc.Error, "noncanonical market direction") || len(rc.Events) != 0 {
				t.Fatalf("reverse order %s: %+v", rc.TxID, rc)
			}
			continue
		}
		if rc.Status != "SUCCEED" {
			t.Fatalf("canonical order %s: %+v", rc.TxID, rc)
		}
		for _, event := range rc.Events {
			if event.Kind == EventOrderMatched {
				fills = append(fills, event.Payload["maker_order_id"])
			}
		}
	}
	t.Logf("tx=%d reverse=%d fills=%d io=%+v build=%s allocs=%d bytes=%d", len(block.Body), reverseTxs, len(fills), io, elapsed, after.Mallocs-before.Mallocs, after.TotalAlloc-before.TotalAlloc)
	return io, fills
}
