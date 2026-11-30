package vm

import (
	"fmt"
	"math/big"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"dex/config"
	"dex/db"
	"dex/future"
	"dex/keys"
	"dex/logs"
	"dex/pb"

	"google.golang.org/protobuf/proto"
)

                                                                                
                                                                                
                                                    
type noFeeSpotOrderHandler struct{ OrderTxHandler }

func (h *noFeeSpotOrderHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	ord := tx.GetOrderTx()
	if ord != nil && ord.Op == pb.OrderOp_ADD {
		return h.executeAddOrder(ord, sv, nil, 0, false)
	}
	return h.OrderTxHandler.DryRun(tx, sv)
}

const (
	spotFeePerfPair     = "BTC_USDT"
	spotFeePerfMaker    = "fee-perf-maker"
	spotFeePerfProposer = "fee-perf-proposer"
	spotFeePerfReward   = "0xf1b000000000000000000000000000000000007b"
	spotFeePerfLot      = int64(100_000_000)
	spotFeePerfCanceled = 7
	spotFeePerfInserted = 3
	spotFeePerfBlock    = uint64(2)
)

                                                                             
                                                                              
                                                                             
func TestSpotTradingFeeRealStateViewPerformance(t *testing.T) {
	for _, test := range []struct {
		name        string
		fills       int
		spotTakers  int
		futureCount int
		transfers   int
	}{
		{name: "maker_page_199", fills: 199, spotTakers: 1},
		{name: "maker_page_200", fills: 200, spotTakers: 1},
		{name: "maker_page_201", fills: 201, spotTakers: 1},
		                                                                       
		                                                                    
		                                                                           
		{name: "local20_orders_5000", fills: 1000, spotTakers: 990, futureCount: 4000},
		{name: "local20_mixed_6000", fills: 1000, spotTakers: 990, futureCount: 4000, transfers: 1000},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager, block := newSpotFeePerfBlock(t, test.fills, test.spotTakers, test.futureCount, test.transfers)
			legacy, oldIO, oldFills := executeSpotFeePerfBlock(t, manager, block, false)
			active, newIO, newFills := executeSpotFeePerfBlock(t, manager, block, true)
			if len(oldFills) != test.fills || !slices.Equal(oldFills, newFills) {
				t.Fatalf("spot fills legacy=%d active=%d, expected same %d maker fills", len(oldFills), len(newFills), test.fills)
			}
			for _, id := range newFills {
				if strings.HasPrefix(id, "ask-cancel-") {
					t.Fatalf("orderbook scan resurrected canceled maker %s", id)
				}
			}
			if oldIO.bookScans == 0 || oldIO.bookRows == 0 || oldIO.bookScans != newIO.bookScans || oldIO.bookRows != newIO.bookRows {
				t.Fatalf("spot book IO changed: legacy=%+v active=%+v", oldIO, newIO)
			}
			                                                                      
			                                                                      
			                                                                        
			                                                                      
			                                                      
			oldStateful, newStateful := countStatefulDiffOps(legacy.Diff), countStatefulDiffOps(active.Diff)
			if newIO.gets > oldIO.gets+2 || newIO.batches > oldIO.batches+1 ||
				newIO.batchKeys > oldIO.batchKeys+3 || newIO.scans > oldIO.scans+1 ||
				newIO.scanRows > oldIO.scanRows || newStateful > oldStateful+4 ||
				len(active.Diff) > len(legacy.Diff)+7+test.fills {
				t.Fatalf("unbounded fee IO: legacy=%+v (diff %d stateful %d) active=%+v (diff %d stateful %d)", oldIO, len(legacy.Diff), oldStateful, newIO, len(active.Diff), newStateful)
			}
			assertSpotFeePerfReward(t, active, "BTC", int64(test.fills)*10_000)
			                                                                                                          
			assertSpotFeePerfAccountBalance(t, active, spotFeePerfMaker, "BTC", int64(spotFeePerfCanceled-spotFeePerfInserted)*spotFeePerfLot+int64(test.fills)*40_000)
			assertSpotFeePerfAccountBalance(t, active, spotFeePerfMaker, "USDT", int64(test.fills)*spotFeePerfLot)
		})
	}
}

func newSpotFeePerfBlock(t *testing.T, fills, spotTakers, futureCount, transfers int) (*db.Manager, *pb.Block) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	cfg.Database.StateDB.CheckpointEvery = 1_000_000
	manager, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("spot-fee-perf", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	manager.InitWriteQueue(4096, time.Hour)
	seed := NewStateView(nil, nil)
	for _, token := range []string{"BTC", "USDT", FeeToken} {
		seed.Set(keys.KeyToken(token), custodyTimingMarshal(t, &pb.Token{Address: token, TotalSupply: "1000000000000000000"}))
	}
	seed.Set(keys.KeySpotLastPrice(spotFeePerfPair), big.NewInt(spotFeePerfLot).Bytes())
	seed.Set(keys.KeyAccount(spotFeePerfProposer), custodyTimingMarshal(t, &pb.Account{Address: spotFeePerfProposer, RewardAddress: spotFeePerfReward}))
	giveSpotAccount(t, seed, spotFeePerfReward)
	giveSpotAccount(t, seed, spotFeePerfMaker)
	SetBalance(seed, spotFeePerfMaker, FeeToken, &pb.TokenBalance{Balance: "1000000000"})
	for i := 0; i < 20; i++ {
		owner := fmt.Sprintf("fee-perf-trader-%02d", i)
		giveSpotAccount(t, seed, owner)
		SetBalance(seed, owner, FeeToken, &pb.TokenBalance{Balance: "1000000000"})
		SetBalance(seed, owner, "USDT", &pb.TokenBalance{Balance: "1000000000000000"})
	}

	block := &pb.Block{BlockHash: "spot-fee-perf", Header: &pb.BlockHeader{
		Height: spotFeePerfBlock, PrevBlockHash: "spot-fee-perf-parent", Miner: keys.KeyNode() + spotFeePerfProposer,
	}}
	nonces := make(map[string]uint64)
	newBase := func(id, owner string) *pb.BaseMessage {
		nonce := nonces[owner]
		nonces[owner]++
		return &pb.BaseMessage{TxId: id, FromAddress: owner, Fee: "1000", Nonce: nonce}
	}
	appendSpot := func(order *pb.OrderTx) {
		block.Body = append(block.Body, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: order}})
	}
	lot := strconv.FormatInt(spotFeePerfLot, 10)
	persisted := fills + spotFeePerfCanceled - spotFeePerfInserted
	SetBalance(seed, spotFeePerfMaker, "BTC", &pb.TokenBalance{OrderFrozenBalance: strconv.FormatInt(int64(persisted)*spotFeePerfLot, 10)})
	for i := 0; i < persisted; i++ {
		id := fmt.Sprintf("ask-rest-%04d", i)
		if i < spotFeePerfCanceled {
			id = fmt.Sprintf("ask-cancel-%04d", i)
			appendSpot(&pb.OrderTx{Base: newBase("cancel-"+id, spotFeePerfMaker), Op: pb.OrderOp_REMOVE, OpTargetId: id})
		}
		if err := writeSpotOrderSnapshot(seed, &pb.OrderState{
			OrderId: id, Owner: spotFeePerfMaker, BaseToken: "BTC", QuoteToken: "USDT", Amount: lot, Price: lot,
			Side: pb.OrderSide_SELL, Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: 1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < spotFeePerfInserted; i++ {
		appendSpot(&pb.OrderTx{Base: newBase(fmt.Sprintf("ask-new-%04d", i), spotFeePerfMaker), Op: pb.OrderOp_ADD,
			Side: pb.OrderSide_SELL, BaseToken: "BTC", QuoteToken: "USDT", Amount: lot, Price: lot})
	}
	for i := 0; i < spotTakers; i++ {
		lots := fills / spotTakers
		if i < fills%spotTakers {
			lots++
		}
		owner := fmt.Sprintf("fee-perf-trader-%02d", i%20)
		appendSpot(&pb.OrderTx{Base: newBase(fmt.Sprintf("spot-%04d", i), owner), Op: pb.OrderOp_ADD,
			Side: pb.OrderSide_BUY, BaseToken: "BTC", QuoteToken: "USDT", Amount: strconv.FormatInt(int64(lots)*spotFeePerfLot, 10), Price: lot})
	}
	for i := 0; i < futureCount; i++ {
		owner := fmt.Sprintf("fee-perf-trader-%02d", i%20)
		block.Body = append(block.Body, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: newBase(fmt.Sprintf("future-%04d", i), owner), Pair: spotFeePerfPair, Side: int32(future.Long),
			Quantity: lot, Price: lot, Leverage: 10,
		}}})
	}
	for i := 0; i < transfers; i++ {
		owner := fmt.Sprintf("fee-perf-trader-%02d", i%20)
		to := fmt.Sprintf("fee-perf-trader-%02d", (i+1)%20)
		block.Body = append(block.Body, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: newBase(fmt.Sprintf("transfer-%04d", i), owner), To: to, TokenAddress: FeeToken, Amount: "1",
		}}})
	}
	diff := seed.Diff()
	ops := make([]interface{}, len(diff))
	for i := range diff {
		ops[i] = &diff[i]
	}
	if _, err := manager.SyncFinalizedStateUpdatesForBlock(1, block.Header.PrevBlockHash, ops, false); err != nil {
		t.Fatal(err)
	}
	if err := manager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	return manager, block
}

type spotFeePerfIO struct {
	gets, batches, batchKeys, scans, scanRows, bookScans, bookRows int
}

func executeSpotFeePerfBlock(t *testing.T, manager *db.Manager, block *pb.Block, active bool) (*SpecResult, spotFeePerfIO, []string) {
	t.Helper()
	registry := NewHandlerRegistry()
	if err := RegisterDefaultHandlers(registry); err != nil {
		t.Fatal(err)
	}
	if !active {
		registry.m["order"] = &noFeeSpotOrderHandler{}
	}
	x := NewExecutor(manager, registry, nil)
	x.SetNetworkChainID(999)
	var io spotFeePerfIO
	countSpotFeePerfIO(x, &io)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	started := time.Now()
	result, err := x.buildSpecResult(proto.Clone(block).(*pb.Block), false)
	elapsed := time.Since(started)
	runtime.ReadMemStats(&after)
	if err != nil || result == nil || !result.Valid {
		t.Fatalf("build active=%v: %+v, %v", active, result, err)
	}
	if len(result.Receipts) != len(block.Body) {
		t.Fatalf("got %d receipts for %d transactions", len(result.Receipts), len(block.Body))
	}
	var fills []string
	for i, receipt := range result.Receipts {
		if receipt.Status != "SUCCEED" {
			t.Fatalf("tx %d (%s) active=%v failed: %s", i, receipt.TxID, active, receipt.Error)
		}
		if block.Body[i].GetOrderTx() != nil {
			for _, event := range receipt.Events {
				if event.Kind == EventOrderMatched {
					fills = append(fills, event.Payload["maker_order_id"])
				}
			}
		}
	}
	t.Logf("active=%v tx=%d fills=%d diff=%d io=%+v build=%s allocs=%d bytes=%d", active, len(block.Body), len(fills), len(result.Diff), io, elapsed, after.Mallocs-before.Mallocs, after.TotalAlloc-before.TotalAlloc)
	return result, io, fills
}

func countSpotFeePerfIO(x *Executor, io *spotFeePerfIO) {
	read, batchRead := x.ReadFn, x.BatchReadFn
	x.ReadFn = func(key string) ([]byte, error) { io.gets++; return read(key) }
	x.BatchReadFn = func(keys []string) (map[string][]byte, error) {
		io.batches++
		io.batchKeys += len(keys)
		return batchRead(keys)
	}
	scan, scanOrdered, scanAfter := x.ScanFn, x.ScanKeysOrderedFn, x.ScanKeysAfterFn
	buy := keys.KeyOrderPriceIndexPrefix(spotFeePerfPair, pb.OrderSide_BUY, false)
	sell := keys.KeyOrderPriceIndexPrefix(spotFeePerfPair, pb.OrderSide_SELL, false)
	record := func(prefix string, rows int) {
		io.scans++
		io.scanRows += rows
		if prefix == buy || prefix == sell {
			io.bookScans++
			io.bookRows += rows
		}
	}
	x.ScanFn = func(prefix string) (map[string][]byte, error) {
		rows, err := scan(prefix)
		record(prefix, len(rows))
		return rows, err
	}
	x.ScanKeysOrderedFn = func(prefix string, limit int, reverse bool) ([]string, error) {
		rows, err := scanOrdered(prefix, limit, reverse)
		record(prefix, len(rows))
		return rows, err
	}
	x.ScanKeysAfterFn = func(prefix, cursor string, limit int, reverse bool) ([]string, error) {
		rows, err := scanAfter(prefix, cursor, limit, reverse)
		record(prefix, len(rows))
		return rows, err
	}
	if openKeys := x.OpenKeysCursorFn; openKeys != nil {
		x.OpenKeysCursorFn = func(prefix, cursor string, reverse bool) (orderedKeyCursor, bool, error) {
			cur, ok, err := openKeys(prefix, cursor, reverse)
			if err != nil || !ok || cur == nil {
				return cur, ok, err
			}
			return &countingOrderedKeyCursor{inner: cur, onClose: func(rows int) { record(prefix, rows) }}, true, nil
		}
	}
}

type countingOrderedKeyCursor struct {
	inner   orderedKeyCursor
	rows    int
	started bool
	onClose func(int)
}

func (c *countingOrderedKeyCursor) Current() (string, bool) {
	k, ok := c.inner.Current()
	if ok && !c.started {
		c.started = true
		c.rows++
	}
	return k, ok
}

func (c *countingOrderedKeyCursor) Next() (bool, error) {
	ok, err := c.inner.Next()
	if err == nil && ok {
		c.rows++
	}
	return ok, err
}

func (c *countingOrderedKeyCursor) Close() {
	c.inner.Close()
	if c.onClose != nil {
		c.onClose(c.rows)
		c.onClose = nil
	}
}

func countStatefulDiffOps(diff []WriteOp) int {
	n := 0
	for _, op := range diff {
		if keys.IsStatefulKey(op.Key) {
			n++
		}
	}
	return n
}

func assertSpotFeePerfReward(t *testing.T, result *SpecResult, token string, amount int64) {
	t.Helper()
	assertSpotFeePerfAccountBalance(t, result, spotFeePerfReward, token, amount)
}

func assertSpotFeePerfAccountBalance(t *testing.T, result *SpecResult, account, token string, amount int64) {
	t.Helper()
	for _, op := range result.Diff {
		if op.Key == keys.KeyBalance(account, token) && !op.Del {
			var balance pb.TokenBalanceRecord
			if err := proto.Unmarshal(op.Value, &balance); err != nil || balance.GetBalance().GetBalance() != strconv.FormatInt(amount, 10) {
				t.Fatalf("%s %s = %q, want %d: %v", account, token, balance.GetBalance().GetBalance(), amount, err)
			}
			return
		}
	}
	t.Fatalf("missing balance for %s/%s", account, token)
}
