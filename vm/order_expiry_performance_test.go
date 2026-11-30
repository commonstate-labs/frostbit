package vm

import (
	"bytes"
	"dex/config"
	"dex/db"
	"dex/future"
	"dex/interfaces"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/utils"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

type orderExpiryPerfIO struct {
	gets, batches, batchKeys, scans, scanRows, futureStateGets int
	prefixes                                                   map[string]int
}

func (c *orderExpiryPerfIO) reset() {
	*c = orderExpiryPerfIO{prefixes: make(map[string]int)}
}

func newOrderExpiryPerfManager(t *testing.T, name string) *db.Manager {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	cfg.Database.StateDB.CheckpointEvery = 1000000
	mgr, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger(name, 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mgr.Close() })
	mgr.InitWriteQueue(1024, time.Hour)
	return mgr
}

func newOrderExpiryRealView(mgr *db.Manager, hot *HotStateCache, chainID uint64) (*overlayStateView, *orderExpiryPerfIO) {
	io := &orderExpiryPerfIO{}
	io.reset()
	getFn := func(k string) ([]byte, error) {
		io.gets++
		if strings.HasPrefix(k, "v1_future_orderstate_") {
			io.futureStateGets++
		}
		return mgr.Get(k)
	}
	getManyFn := func(ks []string) (map[string][]byte, error) {
		io.batches++
		io.batchKeys += len(ks)
		return mgr.GetKVs(ks)
	}
	scanFn := func(p string) (map[string][]byte, error) {
		io.scans++
		io.prefixes[p]++
		rows, err := mgr.Scan(p)
		io.scanRows += len(rows)
		return rows, err
	}
	scanLimitFn := func(p string, l int) (map[string][]byte, error) {
		io.scans++
		io.prefixes[p]++
		rows, err := mgr.ScanKVWithLimit(p, l)
		io.scanRows += len(rows)
		return rows, err
	}
	scanLimitRevFn := func(p string, l int) (map[string][]byte, error) {
		io.scans++
		io.prefixes[p]++
		rows, err := mgr.ScanKVWithLimitReverse(p, l)
		io.scanRows += len(rows)
		return rows, err
	}
	scanOrderedFn := func(p string, l int, r bool) ([]interfaces.KVPair, error) {
		io.scans++
		io.prefixes[p]++
		rows, err := mgr.ScanKVWithLimitOrdered(p, l, r)
		io.scanRows += len(rows)
		return rows, err
	}
	scanOrderedAfterFn := func(p, a string, l int, r bool) ([]interfaces.KVPair, error) {
		io.scans++
		io.prefixes[p]++
		rows, err := mgr.ScanKVWithLimitOrderedAfter(p, a, l, r)
		io.scanRows += len(rows)
		return rows, err
	}

	var sv *overlayStateView
	if hot != nil {
		sv = NewStateViewWithLimitScanOrderedBatchKeysAndFuture(
			getFn, getManyFn, scanFn, scanLimitFn, scanLimitRevFn, scanOrderedFn, scanOrderedAfterFn, nil, nil,
			func(prefix, startAfter string, limit int, reverse bool) ([]futureOrderbookEntry, bool, error) {
				return hot.ScanFutureOrderbookSnapshots(prefix, startAfter, limit, reverse, scanFn)
			},
			func(prefix, startAfter string, limit int, reverse bool, visit FutureOrderbookVisitFn) (bool, error) {
				return hot.VisitFutureOrderbookSnapshots(prefix, startAfter, limit, reverse, scanFn, visit)
			},
		).(*overlayStateView)
		sv.BindOrderbookCursors(
			func(prefix, startAfter string, reverse bool) (futureOrderbookCursor, bool, error) {
				return hot.OpenFutureOrderbookCursor(prefix, startAfter, reverse, scanFn)
			},
			func(prefix, startAfter string, reverse bool) (orderedKeyCursor, bool, error) {
				return hot.OpenKeysCursor(prefix, startAfter, reverse, scanFn)
			},
		)
	} else {
		sv = NewStateViewWithLimitScanOrderedAndBatch(
			getFn, getManyFn, scanFn, scanLimitFn, scanLimitRevFn, scanOrderedFn, scanOrderedAfterFn,
		).(*overlayStateView)
	}
	sv.BindNetworkChainID(chainID)
	return sv, io
}

func commitOrderExpiryRealView(t *testing.T, mgr *db.Manager, hot *HotStateCache, height uint64, sv StateView) ([]WriteOp, []byte) {
	t.Helper()
	diff := sv.Diff()
	ops := make([]interface{}, len(diff))
	for i := range diff {
		ops[i] = &diff[i]
	}
	if _, err := mgr.SyncStateUpdates(height, ops); err != nil {
		t.Fatalf("sync height %d: %v", height, err)
	}
	if hot != nil {
		hot.ApplyDiff(diff)
	}
	return diff, mgr.GetStateFingerprint()
}

func TestOrderExpiryRealStateViewNonDueBlockBounds(t *testing.T) {
	act := protocol.ProductionNoFillOrderTTLActivationHeight
	pair := utils.GeneratePairKey("BTC", "USDT")
	price := big.NewInt(50_000 * 1e8)
	priceKey, _ := db.PriceToKey128(price.String())

	for _, m := range []int{255, 256, 257, 5000} {
		t.Run(fmt.Sprintf("M=%d", m), func(t *testing.T) {
			mgr := newOrderExpiryPerfManager(t, "expiry-nondue")
			ops := make([]interface{}, 0, m*4+16)
			for i := 0; i < m; i++ {
				createH := act + uint64(i%50)
				dueH := createH + protocol.ProductionNoFillOrderTTLBlocks
				sid := fmt.Sprintf("spot-%05d", i)
				sRaw, _ := proto.Marshal(&pb.OrderState{
					OrderId: sid, Owner: "maker", BaseToken: "BTC", QuoteToken: "USDT",
					Side: pb.OrderSide_SELL, Price: price.String(), Amount: "100", FilledBase: "0",
					Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: createH,
				})
				ops = append(ops,
					&WriteOp{Key: keys.KeyOrderState(sid), Value: sRaw},
					&WriteOp{Key: keys.KeyOrderPriceIndex(pair, pb.OrderSide_SELL, false, priceKey, sid), Value: []byte{1}},
					&WriteOp{Key: keys.KeyOrderExpiry(dueH, sid), Value: []byte(sid)},
				)
				fid := fmt.Sprintf("fut-%05d", i)
				fRaw, _ := proto.Marshal(&pb.FutureOrderState{
					OrderId: fid, Owner: "maker", OwnerAddress: "maker", Pair: pair,
					Side: int32(future.Short), Price: price.String(), Amount: "100", FilledBase: "0",
					Leverage: 10, Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN,
					CreateHeight: createH, ExpiryHeight: dueH,
				})
				ops = append(ops,
					&WriteOp{Key: keys.KeyFutureOrderState(fid), Value: fRaw},
					&WriteOp{Key: keys.KeyFutureOrderPriceIndex(pair, pb.OrderSide_SELL, false, priceKey, fid), Value: fRaw},
					&WriteOp{Key: keys.KeyFutureOrderExpiry(dueH, fid), Value: []byte{1}},
				)
			}
			if _, err := mgr.SyncStateUpdates(act+50, ops); err != nil {
				t.Fatal(err)
			}
			if err := mgr.ForceFlush(); err != nil {
				t.Fatal(err)
			}

			sv, io := newOrderExpiryRealView(mgr, nil, protocol.ProductionChainID)
			                                                                                              
			for i := 0; i < 2000; i++ {
				k := fmt.Sprintf("v1_balance_overlay_%04d_BTC", i)
				if i%2 == 0 {
					sv.Set(k, []byte{1})
				} else {
					sv.Del(k)
				}
			}
			io.reset()
			baseDiffLen := len(sv.Diff())

			checkH := act + 100
			start := time.Now()
			processSpotBlockHooks(sv, checkH)
			if err := expireFutureOrders(sv, checkH); err != nil {
				t.Fatal(err)
			}
			elapsed := time.Since(start)

			if io.scans != 2 || io.scanRows != 0 || io.gets != 0 || io.batches != 0 || len(sv.Diff()) != baseDiffLen {
				t.Fatalf("M=%d non-due block IO amplification: io=%+v diffDelta=%d", m, *io, len(sv.Diff())-baseDiffLen)
			}
			t.Logf("non-due M=%d scans=%d scanRows=%d gets=%d elapsed=%s", m, io.scans, io.scanRows, io.gets, elapsed)
		})
	}
}

func TestOrderExpiryRealStateViewDueBatchLinearBounds(t *testing.T) {
	act := protocol.ProductionNoFillOrderTTLActivationHeight
	pair := utils.GeneratePairKey("BTC", "USDT")
	price := big.NewInt(50_000 * 1e8)
	priceKey, _ := db.PriceToKey128(price.String())
	unitQty := big.NewInt(1e8)
	unitMargin := future.CalcRequiredMargin(unitQty, price, 10)

	for _, d := range []int{1, 255, 256, 257, 1000} {
		t.Run(fmt.Sprintf("D=%d", d), func(t *testing.T) {
			mgr := newOrderExpiryPerfManager(t, "expiry-due")
			                                                                                                        
			targetDue := act + protocol.ProductionNoFillOrderTTLBlocks
			crossDue := uint64(7500) + protocol.DefaultNoFillOrderTTLBlocks
			totalSpotFrozen := new(big.Int).Mul(unitQty, big.NewInt(int64(d)))
			totalFutFrozen := new(big.Int).Mul(unitMargin, big.NewInt(int64(d)))

			spotBal, _ := proto.Marshal(&pb.TokenBalanceRecord{Balance: &pb.TokenBalance{Balance: "0", OrderFrozenBalance: totalSpotFrozen.String()}})
			futBal, _ := proto.Marshal(&pb.TokenBalanceRecord{Balance: &pb.TokenBalance{Balance: "0", OrderFrozenBalance: totalFutFrozen.String()}})
			ops := make([]interface{}, 0, d*7+10)
			ops = append(ops,
				&WriteOp{Key: keys.KeyBalance("maker_s", "BTC"), Value: spotBal},
				&WriteOp{Key: keys.KeyBalance("maker_f", "USDT"), Value: futBal},
				&WriteOp{Key: keys.KeyFutureMarketConfig(pair), Value: futureMarketFixture(t, pair)},
			)
			for i := 0; i < d; i++ {
				sid := fmt.Sprintf("sd-%04d", i)
				sRaw, _ := proto.Marshal(&pb.OrderState{
					OrderId: sid, Owner: "maker_s", BaseToken: "BTC", QuoteToken: "USDT",
					Side: pb.OrderSide_SELL, Price: price.String(), Amount: unitQty.String(), FilledBase: "0",
					Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: act,
				})
				ops = append(ops,
					&WriteOp{Key: keys.KeyOrderState(sid), Value: sRaw},
					&WriteOp{Key: keys.KeyOrderPriceIndex(pair, pb.OrderSide_SELL, false, priceKey, sid), Value: []byte{1}},
					&WriteOp{Key: keys.KeyOrderExpiry(targetDue, sid), Value: []byte(sid)},
				)

				fid := fmt.Sprintf("fd-%04d", i)
				fRaw, _ := proto.Marshal(&pb.FutureOrderState{
					OrderId: fid, Owner: "maker_f", OwnerAddress: "maker_f", Pair: pair,
					Side: int32(future.Long), Price: price.String(), Amount: unitQty.String(), FilledBase: "0",
					Leverage: 10, Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN,
					CreateHeight: act, ExpiryHeight: targetDue,
				})
				ops = append(ops,
					&WriteOp{Key: keys.KeyFutureOrderState(fid), Value: fRaw},
					&WriteOp{Key: keys.KeyFutureOrderPriceIndex(pair, pb.OrderSide_BUY, false, priceKey, fid), Value: fRaw},
					&WriteOp{Key: keys.KeyFutureOrderReservedMargin(fid), Value: encodeFutureReservedMarginAllocation(&futureReservedMarginAllocation{
						Remaining: unitMargin, BaselineReserve: unitMargin, BaselineQty: unitQty,
						ConsumedQty: new(big.Int), OpenConsumedQty: new(big.Int), MakerPrice: price, MakerLeverage: 10,
					})},
					&WriteOp{Key: keys.KeyFutureOrderExpiry(targetDue, fid), Value: []byte{1}},
				)
			}
			                                                                                      
			ops = append(ops, &WriteOp{Key: keys.KeyOrderExpiry(crossDue, "cross-other"), Value: []byte("cross-other")})
			if _, err := mgr.SyncStateUpdates(act, ops); err != nil {
				t.Fatal(err)
			}
			if err := mgr.ForceFlush(); err != nil {
				t.Fatal(err)
			}

			sv, io := newOrderExpiryRealView(mgr, nil, protocol.ProductionChainID)
			                                 
			for i := 0; i < 128; i++ {
				sv.Del(fmt.Sprintf("v1_balance_tomb_%03d_BTC", i))
			}
			io.reset()

			start := time.Now()
			processSpotBlockHooks(sv, targetDue)
			if err := expireFutureOrders(sv, targetDue); err != nil {
				t.Fatal(err)
			}
			elapsed := time.Since(start)

			spotExpPfx := keys.KeyOrderExpiryPrefix(targetDue)
			futExpPfx := keys.KeyFutureOrderExpiryPrefix(targetDue)
			if io.prefixes[spotExpPfx] != 1 || io.prefixes[futExpPfx] != 1 || io.scans > 4 || io.scanRows != 2*d {
				t.Fatalf("D=%d unexpected scan amplification: scans=%d rows=%d prefixes=%v", d, io.scans, io.scanRows, io.prefixes)
			}
			                                                                                                                            
			if io.gets > 5*d+10 {
				t.Fatalf("D=%d gets=%d exceeded linear bound %d", d, io.gets, 5*d+10)
			}
			if bal := GetBalance(sv, "maker_s", "BTC"); bal.Balance != totalSpotFrozen.String() || bal.OrderFrozenBalance != "0" {
				t.Fatalf("D=%d spot unfreeze conservation mismatch: %+v", d, bal)
			}
			if bal := GetBalance(sv, "maker_f", "USDT"); bal.Balance != totalFutFrozen.String() || bal.OrderFrozenBalance != "0" {
				t.Fatalf("D=%d future unfreeze conservation mismatch: %+v", d, bal)
			}
			if rem, err := sv.Scan(keys.KeyOrderExpiryPrefix(targetDue)); err != nil || len(rem) != 0 {
				t.Fatalf("D=%d leaked spot expiry keys: %d err=%v", d, len(rem), err)
			}
			if rem, err := sv.Scan(keys.KeyFutureOrderExpiryPrefix(targetDue)); err != nil || len(rem) != 0 {
				t.Fatalf("D=%d leaked future expiry keys: %d err=%v", d, len(rem), err)
			}
			t.Logf("due batch D=%d scans=%d scanRows=%d gets=%d elapsed=%s", d, io.scans, io.scanRows, io.gets, elapsed)
		})
	}
}

func TestFutureHotOrderbookMultiFillExpiryRefreshRealStateView(t *testing.T) {
	act := protocol.ProductionNoFillOrderTTLActivationHeight
	pair := "BTC_USDT"
	const leverage uint64 = 10
	price := big.NewInt(50_000 * 1e8)
	initBal := big.NewInt(1_000_000_000_000_000)

	hotMgr := newOrderExpiryPerfManager(t, "expiry-hot")
	coldMgr := newOrderExpiryPerfManager(t, "expiry-cold")
	hotCache := NewHotStateCache()

	seed := func(mgr *db.Manager, hot *HotStateCache) {
		sv, _ := newOrderExpiryRealView(mgr, hot, protocol.ProductionChainID)
		sv.Set(keys.KeySpotLastPrice(pair), price.Bytes())
		seedFutureOrderSpotMarketForTest(t, sv, pair)
		sv.Set(keys.KeyFutureMarkPrice(pair), price.Bytes())
		giveBalance(t, sv, "maker", "USDT", initBal)
		giveBalance(t, sv, "taker", "USDT", initBal)
		commitOrderExpiryRealView(t, mgr, hot, 7499, sv)
	}
	seed(hotMgr, hotCache)
	seed(coldMgr, nil)

	handler := &FutureOrderTxHandler{}
	runBlock := func(height uint64, txs []*pb.AnyTx) (*orderExpiryPerfIO, []byte) {
		hotSV, hotIO := newOrderExpiryRealView(hotMgr, hotCache, protocol.ProductionChainID)
		coldSV, _ := newOrderExpiryRealView(coldMgr, nil, protocol.ProductionChainID)
		hotIO.reset()
		for _, tx := range txs {
			if _, rc, err := handler.DryRun(tx, hotSV); err != nil || rc == nil || rc.Status != "SUCCEED" {
				t.Fatalf("hot height=%d tx=%s rc=%+v err=%v", height, tx.GetFutureOrderTx().Base.TxId, rc, err)
			}
			if _, rc, err := handler.DryRun(tx, coldSV); err != nil || rc == nil || rc.Status != "SUCCEED" {
				t.Fatalf("cold height=%d tx=%s rc=%+v err=%v", height, tx.GetFutureOrderTx().Base.TxId, rc, err)
			}
		}
		hotDiff, hotFP := commitOrderExpiryRealView(t, hotMgr, hotCache, height, hotSV)
		coldDiff, coldFP := commitOrderExpiryRealView(t, coldMgr, nil, height, coldSV)
		if !bytes.Equal(hotFP, coldFP) {
			t.Fatalf("height=%d hot/cold StateDB fingerprint diverged: hot=%x cold=%x", height, hotFP, coldFP)
		}
		if len(hotDiff) != len(coldDiff) {
			t.Fatalf("height=%d diff len mismatch hot=%d cold=%d", height, len(hotDiff), len(coldDiff))
		}
		for i := range hotDiff {
			if hotDiff[i].Key != coldDiff[i].Key || hotDiff[i].Del != coldDiff[i].Del || !bytes.Equal(hotDiff[i].Value, coldDiff[i].Value) {
				t.Fatalf("height=%d diff[%d] mismatch hot=%+v cold=%+v", height, i, hotDiff[i], coldDiff[i])
			}
		}
		return hotIO, hotFP
	}

	mkTx := func(id, from string, side future.Side, qty *big.Int, h uint64) *pb.AnyTx {
		return &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{TxId: id, FromAddress: from, ExecutedHeight: h, ChainId: protocol.ProductionChainID},
			Pair: pair, Side: int32(side), Quantity: qty.String(), Price: price.String(), Leverage: leverage,
		}}}
	}

	                                                                    
	runBlock(7500, []*pb.AnyTx{mkTx("cross_maker", "maker", future.Short, big.NewInt(10*1e8), 7500)})

	                                                                                                 
	h1 := act + 100
	runBlock(h1, []*pb.AnyTx{
		mkTx("fill_1a", "taker", future.Long, big.NewInt(2*1e8), h1),
		mkTx("fill_1b", "taker", future.Long, big.NewInt(2*1e8), h1),
	})
	due1 := h1 + protocol.ProductionNoFillOrderTTLBlocks

	                                                                                                                                            
	h2 := act + 105
	hotIO2, _ := runBlock(h2, []*pb.AnyTx{mkTx("fill_2", "taker", future.Long, big.NewInt(3*1e8), h2)})
	if hotIO2.futureStateGets != 0 {
		t.Fatalf("hot orderbook fill should not re-read KeyFutureOrderState, got %d", hotIO2.futureStateGets)
	}
	due2 := h2 + protocol.ProductionNoFillOrderTTLBlocks
	if _, err := hotMgr.Get(keys.KeyFutureOrderExpiry(due1, "cross_maker")); err == nil {
		t.Fatalf("hot path leaked prior expiry key %d after cross-block partial fill", due1)
	}
	if _, err := hotMgr.Get(keys.KeyFutureOrderExpiry(due2, "cross_maker")); err != nil {
		t.Fatalf("hot path missing refreshed expiry key %d: %v", due2, err)
	}

	                                                                         
	h3 := act + 110
	hotIO3, _ := runBlock(h3, []*pb.AnyTx{mkTx("fill_3", "taker", future.Long, big.NewInt(3*1e8), h3)})
	if hotIO3.futureStateGets != 0 {
		t.Fatalf("hot orderbook full fill should not re-read KeyFutureOrderState, got %d", hotIO3.futureStateGets)
	}
	if rem, err := hotMgr.Scan("v1_future_order_expiry_"); err != nil || len(rem) != 0 {
		t.Fatalf("expected 0 remaining future expiry keys after full fill, got %d (err=%v)", len(rem), err)
	}
}
