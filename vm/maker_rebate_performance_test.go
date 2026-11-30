package vm

import (
	"fmt"
	"math/big"
	"runtime"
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

func TestSpotMakerRebateEndToEndBoundaries(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	cfg.Database.StateDB.CheckpointEvery = 1_000_000
	manager, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("spot-rebate-e2e", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	manager.InitWriteQueue(4096, time.Hour)

	const (
		pair       = "BTC_USDT"
		proposer   = "rebate-proposer"
		rewardAddr = "0xf1b00000000000000000000000000000000000aa"
		maker1     = "rebate-maker-1"
		maker2     = "rebate-maker-2"
		takerBuy   = "rebate-taker-buy"
		takerSell  = "rebate-taker-sell"
		selfTrader = "rebate-self"
	)
	seed := NewStateView(nil, nil)
	for _, token := range []string{"BTC", "USDT", FeeToken} {
		seed.Set(keys.KeyToken(token), custodyTimingMarshal(t, &pb.Token{Address: token, TotalSupply: "1000000000000000000"}))
	}
	seed.Set(keys.KeySpotLastPrice(pair), big.NewInt(1e8).Bytes())
	seed.Set(keys.KeyAccount(proposer), custodyTimingMarshal(t, &pb.Account{Address: proposer, RewardAddress: rewardAddr}))
	for _, owner := range []string{rewardAddr, maker1, maker2, takerBuy, takerSell, selfTrader} {
		giveSpotAccount(t, seed, owner)
		SetBalance(seed, owner, FeeToken, &pb.TokenBalance{Balance: "1000000000"})
	}
	                                            
	                                                                   
	                                                                     
	SetBalance(seed, maker1, "BTC", &pb.TokenBalance{OrderFrozenBalance: "2500"})
	SetBalance(seed, maker2, "BTC", &pb.TokenBalance{OrderFrozenBalance: "10000"})
	for _, ord := range []*pb.OrderState{
		{OrderId: "ask-2500", Owner: maker1, BaseToken: "BTC", QuoteToken: "USDT", Amount: "2500", Price: "100000000", Side: pb.OrderSide_SELL, Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: 1},
		{OrderId: "ask-10000", Owner: maker2, BaseToken: "BTC", QuoteToken: "USDT", Amount: "10000", Price: "100000000", Side: pb.OrderSide_SELL, Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: 1},
	} {
		if err := writeSpotOrderSnapshot(seed, ord); err != nil {
			t.Fatal(err)
		}
	}
	                                                                                                                       
	                                                                                             
	SetBalance(seed, maker1, "USDT", &pb.TokenBalance{OrderFrozenBalance: "20000"})
	if err := writeSpotOrderSnapshot(seed, &pb.OrderState{
		OrderId: "bid-sell", Owner: maker1, BaseToken: "BTC", QuoteToken: "USDT", Amount: "10000", Price: "200000000", Side: pb.OrderSide_BUY, Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: 1,
	}); err != nil {
		t.Fatal(err)
	}
	                                                                                                                                                    
	SetBalance(seed, selfTrader, "USDT", &pb.TokenBalance{OrderFrozenBalance: "10000"})
	SetBalance(seed, selfTrader, "BTC", &pb.TokenBalance{Balance: "20000"})
	if err := writeSpotOrderSnapshot(seed, &pb.OrderState{
		OrderId: "self-bid", Owner: selfTrader, BaseToken: "BTC", QuoteToken: "USDT", Amount: "20000", Price: "50000000", Side: pb.OrderSide_BUY, Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: 1,
	}); err != nil {
		t.Fatal(err)
	}
	               
	SetBalance(seed, takerBuy, "USDT", &pb.TokenBalance{Balance: "100000"})
	SetBalance(seed, takerSell, "BTC", &pb.TokenBalance{Balance: "10000"})

	block := &pb.Block{
		BlockHash: "spot-rebate-e2e-block",
		Header:    &pb.BlockHeader{Height: 2, PrevBlockHash: "spot-rebate-parent", Miner: keys.KeyNode() + proposer},
		Body: []*pb.AnyTx{
			                                                                                                          
			{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
				Base: &pb.BaseMessage{TxId: "tx-buy", FromAddress: takerBuy, Fee: "1000", Nonce: 0},
				Op:   pb.OrderOp_ADD, Side: pb.OrderSide_BUY, BaseToken: "BTC", QuoteToken: "USDT", Amount: "12500", Price: "120000000",
			}}},
			                                                                                                  
			{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
				Base: &pb.BaseMessage{TxId: "tx-sell", FromAddress: takerSell, Fee: "1000", Nonce: 0},
				Op:   pb.OrderOp_ADD, Side: pb.OrderSide_SELL, BaseToken: "BTC", QuoteToken: "USDT", Amount: "10000", Price: "200000000",
			}}},
			                                                                                                                                      
			{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
				Base: &pb.BaseMessage{TxId: "tx-self", FromAddress: selfTrader, Fee: "1000", Nonce: 0},
				Op:   pb.OrderOp_ADD, Side: pb.OrderSide_SELL, BaseToken: "BTC", QuoteToken: "USDT", Amount: "20000", Price: "50000000",
			}}},
		},
	}

	if _, err := manager.SyncFinalizedStateUpdatesForBlock(1, block.Header.PrevBlockHash, writeOpsAsInterfaces(seed.Diff()), false); err != nil {
		t.Fatal(err)
	}
	if err := manager.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	registry := NewHandlerRegistry()
	if err := RegisterDefaultHandlers(registry); err != nil {
		t.Fatal(err)
	}
	x := NewExecutor(manager, registry, nil)
	x.SetNetworkChainID(999)
	res, err := x.buildSpecResult(block, false)
	if err != nil || !res.Valid {
		t.Fatalf("buildSpecResult failed: res=%+v err=%v", res, err)
	}
	for i, rc := range res.Receipts {
		if rc.Status != "SUCCEED" {
			t.Fatalf("tx %d failed: %s", i, rc.Error)
		}
	}
	                     
	stats := AuditGlobalConservationDiffWithStats(res.Diff, block.Header.Height, manager.Get)
	if stats.OldValueFallbacks != 0 {
		t.Fatalf("unexpected old-value fallbacks: %+v", stats)
	}

	                                          
	buyMatches := 0
	for _, ev := range res.Receipts[0].Events {
		if ev.Kind != EventOrderMatched {
			continue
		}
		buyMatches++
		switch ev.Payload["maker_order_id"] {
		case "ask-2500":
			if ev.Payload["spot_taker_fee"] != "1" || ev.Payload["spot_maker_rebate"] != "0" || ev.Payload["spot_miner_fee"] != "1" {
				t.Fatalf("ask-2500 payload=%+v", ev.Payload)
			}
		case "ask-10000":
			if ev.Payload["spot_taker_fee"] != "5" || ev.Payload["spot_maker_rebate"] != "4" || ev.Payload["spot_miner_fee"] != "1" {
				t.Fatalf("ask-10000 payload=%+v", ev.Payload)
			}
		}
	}
	if buyMatches != 2 {
		t.Fatalf("expected 2 buy matches, got %d", buyMatches)
	}

	                        
	                                                                                                      
	assertSpotFeePerfAccountBalance(t, res, takerBuy, "BTC", 12494)
	assertSpotFeePerfAccountBalance(t, res, takerBuy, "USDT", 87500)
	                                                                                                                                                              
	assertSpotFeePerfAccountBalance(t, res, maker1, "BTC", 10000)
	assertSpotFeePerfAccountBalance(t, res, maker1, "USDT", 2508)
	                                                                        
	assertSpotFeePerfAccountBalance(t, res, maker2, "BTC", 4)
	assertSpotFeePerfAccountBalance(t, res, maker2, "USDT", 10000)
	                                       
	assertSpotFeePerfAccountBalance(t, res, takerSell, "USDT", 19990)
	                                                                                              
	assertSpotFeePerfAccountBalance(t, res, selfTrader, "USDT", 9999)
	assertSpotFeePerfAccountBalance(t, res, selfTrader, "BTC", 20000)
	                                              
	assertSpotFeePerfAccountBalance(t, res, rewardAddr, "BTC", 2)
	assertSpotFeePerfAccountBalance(t, res, rewardAddr, "USDT", 3)
}

func TestFutureMakerRebateEndToEndSchemeBAndZeroLiqFee(t *testing.T) {
	sv := newMemStateView()
	pair := "BTC_USDT"
	const height uint64 = 100
	price := big.NewInt(1e8)                         

	sv.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
	sv.Set(keys.KeySpotLastPrice(pair), price.Bytes())
	sv.Set(keys.KeyFutureMarkPrice(pair), price.Bytes())

	                                       
	if err := (&svReferrerStore{sv: sv}).SetReferrer("taker", "ref"); err != nil {
		t.Fatal(err)
	}
	                                                                                                                                                     
	for _, spec := range []struct {
		id, owner string
		qty       int64
	}{
		{"m1", "maker1", 3334},
		{"m2", "maker2", 1_000_000},
	} {
		ord := &pb.FutureOrderState{
			OrderId: spec.id, Owner: spec.owner, OwnerAddress: spec.owner, Pair: pair,
			Side: int32(future.Short), Price: price.String(), Amount: strconv.FormatInt(spec.qty, 10),
			FilledBase: "0", FilledQuote: "0", Leverage: 10,
			Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN, CreateHeight: 1,
		}
		writeFutureOrderState(t, sv, ord)
		reserveFutureOrderMarginForTest(t, sv, spec.owner, "USDT", ord.OrderId, future.CalcRequiredMargin(big.NewInt(spec.qty), price, 10))
		priceKey, _ := db.PriceToKey128(price.String())
		raw, _ := proto.Marshal(ord)
		sv.Set(keys.KeyFutureOrderPriceIndex(pair, pb.OrderSide_SELL, false, priceKey, ord.OrderId), raw)
	}
	giveBalance(t, sv, "taker", "USDT", big.NewInt(500_000))

	eng := NewFutureMatchEngine(sv, height)
	totalQty := big.NewInt(1_003_334)
	reqMargin := future.CalcRequiredMargin(totalQty, price, 10)
	res, err := eng.OpenOrder("taker", pair, "USDT", future.Long, totalQty, price, 10, false, 0, reqMargin, &pb.BaseMessage{TxId: "tx-fut-open", FromAddress: "taker", ExecutedHeight: height})
	if err != nil {
		t.Fatalf("OpenOrder failed: %v", err)
	}
	                                                                                           
	feeEvents := 0
	for _, ev := range res.Events {
		if ev.Kind != EventFeeCharged {
			continue
		}
		feeEvents++
		if ev.Payload["owner"] != "taker" || ev.Payload["role"] != "taker" || ev.Payload["fee"] != "450" ||
			ev.Payload["maker"] != "maker2" || ev.Payload["maker_rebate"] != "300" ||
			ev.Payload["referrer"] != "ref" || ev.Payload["referrer_rebate"] != "100" ||
			ev.Payload["insurance"] != "50" {
			t.Fatalf("unexpected EventFeeCharged payload: %+v", ev.Payload)
		}
	}
	if feeEvents != 1 {
		t.Fatalf("expected 1 EventFeeCharged, got %d", feeEvents)
	}
	if got := GetBalance(sv, "maker1", "USDT").Balance; got != "0" && got != "" {
		t.Fatalf("maker1 at notional=3334 with referrer must receive 0 rebate, got %s", got)
	}
	if got := GetBalance(sv, "maker2", "USDT").Balance; got != "300" {
		t.Fatalf("maker2 rebate = %s, want 300", got)
	}
	if got := GetBalance(sv, "ref", "USDT").Balance; got != "100" {
		t.Fatalf("referrer rebate = %s, want 100", got)
	}
	insBal, _ := (&svInsuranceFund{sv: sv}).GetBalance(pair)
	if insBal == nil || insBal.Cmp(big.NewInt(50)) != 0 {
		t.Fatalf("insurance = %v, want 50", insBal)
	}
	                                                         
	recData, exists, err := sv.Get(keys.KeyTradingFeeRecord("taker", height, "tx-fut-open", 0))
	if err != nil || !exists {
		t.Fatalf("missing TradingFeeRecord: exists=%v err=%v", exists, err)
	}
	var rec pb.TradingFeeRecord
	if err := proto.Unmarshal(recData, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Maker != "maker2" || rec.MakerRebate != "300" || rec.Referrer != "ref" || rec.ReferrerRebate != "100" || rec.InsuranceAmount != "50" {
		t.Fatalf("unexpected TradingFeeRecord: %+v", &rec)
	}

	                                                                                                         
	svLiq := newMemStateView()
	entry50k := big.NewInt(50_000 * 1e8)
	mark49100 := big.NewInt(49_100 * 1e8)
	bid49200 := big.NewInt(49_200 * 1e8)
	oneBTC := big.NewInt(1e8)
	svLiq.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
	svLiq.Set(keys.KeySpotLastPrice(pair), entry50k.Bytes())
	svLiq.Set(keys.KeyFutureMarkPrice(pair), mark49100.Bytes())
	liqPos := &pb.FuturePositionState{
		PositionId: "liq-pos-1", Owner: "victim", Pair: pair,
		Side: int32(future.Long), EntryPrice: entry50k.String(), Quantity: oneBTC.String(),
		Margin: future.CalcRequiredMargin(oneBTC, entry50k, 50).String(),
		Status: int32(future.StatusOpen), OpenHeight: 1,
	}
	writeFuturePosition(t, svLiq, liqPos)
	liqBid := &pb.FutureOrderState{
		OrderId: "liq-maker-bid", Owner: "liq_maker", OwnerAddress: "liq_maker", Pair: pair,
		Side: 1, Price: bid49200.String(), Amount: oneBTC.String(),
		FilledBase: "0", FilledQuote: "0", Leverage: 10,
		Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN, CreateHeight: 1,
	}
	writeFutureOrderState(t, svLiq, liqBid)
	reserveFutureOrderMarginForTest(t, svLiq, "liq_maker", "USDT", liqBid.OrderId, future.CalcRequiredMargin(oneBTC, bid49200, 10))
	pk, _ := db.PriceToKey128(liqBid.Price)
	rawBid, _ := proto.Marshal(liqBid)
	svLiq.Set(keys.KeyFutureOrderPriceIndex(pair, pb.OrderSide_BUY, false, pk, liqBid.OrderId), rawBid)

	futEng := newFutureEngine(svLiq, height)
	liqResults := tryOrderbookLiquidate(svLiq, pair, height, futEng)
	if len(liqResults) != 1 {
		t.Fatalf("expected 1 orderbook liquidation result, got %d", len(liqResults))
	}
	if got := GetBalance(svLiq, "liq_maker", "USDT").Balance; got != "0" && got != "" {
		t.Fatalf("orderbook liquidation must not pay maker rebate, got %s", got)
	}
	if feeRecs, err := svLiq.Scan(keys.KeyTradingFeePrefix("victim")); err != nil || len(feeRecs) != 0 {
		t.Fatalf("liquidation must not emit trading fee records: len=%d err=%v", len(feeRecs), err)
	}
}

type makerRebatePerfIO struct {
	spotFeePerfIO
	referrerReads int
	feeScans      int
}

                                                                                                                              
                                                                                                                       
                                                                                         
func TestMakerRebateRealStateViewPerformance(t *testing.T) {
	                                                                                                                     
	t.Run("spot_ordinary_node_constant_diff", func(t *testing.T) {
		for _, fills := range []int{199, 200, 201, 1000} {
			t.Run(fmt.Sprintf("fills_%d", fills), func(t *testing.T) {
				manager, block := newSpotFeePerfBlock(t, fills, 1, 0, 0)
				run := func(active bool) (*SpecResult, spotFeePerfIO) {
					registry := NewHandlerRegistry()
					if err := RegisterDefaultHandlers(registry); err != nil {
						t.Fatal(err)
					}
					if !active {
						registry.m["order"] = &noFeeSpotOrderHandler{}
					}
					x := NewExecutor(manager, registry, nil)
					x.SetNetworkChainID(999)
					x.SetExplorerObserver(false)
					var io spotFeePerfIO
					countSpotFeePerfIO(x, &io)
					res, err := x.buildSpecResult(proto.Clone(block).(*pb.Block), false)
					if err != nil || !res.Valid {
						t.Fatalf("build active=%v failed: %v", active, err)
					}
					return res, io
				}
				legacy, oldIO := run(false)
				active, newIO := run(true)
				if newIO.gets > oldIO.gets+2 || newIO.batches > oldIO.batches+1 ||
					newIO.scans > oldIO.scans+1 || newIO.scanRows > oldIO.scanRows ||
					len(active.Diff) > len(legacy.Diff)+4 {
					t.Fatalf("ordinary node spot maker rebate not O(1): legacy=%+v (diff %d) active=%+v (diff %d)", oldIO, len(legacy.Diff), newIO, len(active.Diff))
				}
				stats := AuditGlobalConservationDiffWithStats(active.Diff, block.Header.Height, manager.Get)
				if stats.OldValueFallbacks != 0 {
					t.Fatalf("spot audit old-value fallbacks=%d", stats.OldValueFallbacks)
				}
				t.Logf("spot_ordinary fills=%d legacyDiff=%d activeDiff=%d deltaDiff=%d gets=%d->%d scans=%d->%d",
					fills, len(legacy.Diff), len(active.Diff), len(active.Diff)-len(legacy.Diff), oldIO.gets, newIO.gets, oldIO.scans, newIO.scans)
			})
		}
	})

	                                                                                                     
	                                                                                                                 
	t.Run("future_maker_rebate_io_and_scale", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			fills       int
			takers      int
			extraOrders int
		}{
			{name: "page_199", fills: 199, takers: 1},
			{name: "page_200", fills: 200, takers: 1},
			{name: "page_201", fills: 201, takers: 1},
			{name: "local20_5000tx", fills: 1000, takers: 200, extraOrders: 3800},
		} {
			t.Run(tc.name, func(t *testing.T) {
				manager, block := newFutureRebatePerfBlock(t, tc.fills, tc.takers, tc.extraOrders)
				registry := NewHandlerRegistry()
				if err := RegisterDefaultHandlers(registry); err != nil {
					t.Fatal(err)
				}
				x := NewExecutor(manager, registry, nil)
				x.SetNetworkChainID(999)
				x.SetExplorerObserver(false)

				var io makerRebatePerfIO
				read, batchRead := x.ReadFn, x.BatchReadFn
				x.ReadFn = func(key string) ([]byte, error) {
					io.gets++
					if strings.HasPrefix(key, "v1_referrer_") {
						io.referrerReads++
					}
					return read(key)
				}
				x.BatchReadFn = func(ks []string) (map[string][]byte, error) {
					io.batches++
					io.batchKeys += len(ks)
					for _, k := range ks {
						if strings.HasPrefix(k, "v1_referrer_") {
							io.referrerReads++
						}
					}
					return batchRead(ks)
				}
				scan, scanOrdered, scanAfter := x.ScanFn, x.ScanKeysOrderedFn, x.ScanKeysAfterFn
				recordScan := func(prefix string, rows int) {
					io.scans++
					io.scanRows += rows
					if strings.HasPrefix(prefix, "v1_referrer_") || strings.HasPrefix(prefix, "v1_trading_fee_") || strings.HasPrefix(prefix, "v1_referral_") {
						io.feeScans++
					}
				}
				x.ScanFn = func(prefix string) (map[string][]byte, error) {
					rows, err := scan(prefix)
					recordScan(prefix, len(rows))
					return rows, err
				}
				x.ScanKeysOrderedFn = func(prefix string, limit int, reverse bool) ([]string, error) {
					rows, err := scanOrdered(prefix, limit, reverse)
					recordScan(prefix, len(rows))
					return rows, err
				}
				x.ScanKeysAfterFn = func(prefix, cursor string, limit int, reverse bool) ([]string, error) {
					rows, err := scanAfter(prefix, cursor, limit, reverse)
					recordScan(prefix, len(rows))
					return rows, err
				}

				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				started := time.Now()
				res, err := x.buildSpecResult(block, false)
				elapsed := time.Since(started)
				runtime.ReadMemStats(&after)
				if err != nil || !res.Valid {
					t.Fatalf("future perf build failed: %v", err)
				}
				feeEventCount, matchCount := 0, 0
				for i, rc := range res.Receipts {
					if rc.Status != "SUCCEED" {
						t.Fatalf("tx %d failed: %s", i, rc.Error)
					}
					for _, ev := range rc.Events {
						if ev.Kind == EventOrderMatched {
							matchCount++
						} else if ev.Kind == EventFeeCharged {
							feeEventCount++
						}
					}
				}
				if matchCount != tc.fills {
					t.Fatalf("matched=%d want=%d", matchCount, tc.fills)
				}
				if feeEventCount != tc.fills {
					t.Fatalf("EventFeeCharged=%d want=%d (1 per fill, halved from 2)", feeEventCount, tc.fills)
				}
				if io.feeScans != 0 {
					t.Fatalf("unexpected fee/referral prefix scans: %d", io.feeScans)
				}
				                                                                                                                      
				if io.referrerReads > tc.fills || io.referrerReads > tc.takers {
					t.Fatalf("referrer DB point reads=%d exceeds takers=%d (fills=%d)", io.referrerReads, tc.takers, tc.fills)
				}
				feeRecordWrites := 0
				for _, op := range res.Diff {
					if strings.HasPrefix(op.Key, "v1_trading_fee_") && !op.Del {
						feeRecordWrites++
					}
				}
				if feeRecordWrites != tc.fills {
					t.Fatalf("KeyTradingFeeRecord writes=%d want=%d (1 per fill)", feeRecordWrites, tc.fills)
				}
				stats := AuditGlobalConservationDiffWithStats(res.Diff, block.Header.Height, manager.Get)
				if stats.OldValueFallbacks != 0 {
					t.Fatalf("future audit old-value fallbacks=%d", stats.OldValueFallbacks)
				}
				                                                                                                                                                              
				assertSpotFeePerfAccountBalance(t, res, "fut-perf-maker", "USDT", 5*10_000_000+int64(tc.fills)*30_000)
				assertSpotFeePerfAccountBalance(t, res, "fut-perf-ref", "USDT", int64(tc.fills)*10_000)
				t.Logf("future_perf %s tx=%d fills=%d diff=%d referrerReads=%d feeRecordWrites=%d feeScans=%d gets=%d batches=%d scans=%d build=%s allocs=%d bytes=%d",
					tc.name, len(block.Body), tc.fills, len(res.Diff), io.referrerReads, feeRecordWrites, io.feeScans,
					io.gets, io.batches, io.scans, elapsed, after.Mallocs-before.Mallocs, after.TotalAlloc-before.TotalAlloc)
			})
		}
	})
}

func newFutureRebatePerfBlock(t *testing.T, fills, takers, extraOrders int) (*db.Manager, *pb.Block) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	cfg.Database.StateDB.CheckpointEvery = 1_000_000
	manager, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("fut-rebate-perf", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	manager.InitWriteQueue(4096, time.Hour)

	const (
		pair        = "BTC_USDT"
		makerOwner  = "fut-perf-maker"
		refOwner    = "fut-perf-ref"
		lotInt      = int64(100_000_000)
		cancelCount = 5
		insertCount = 3
	)
	lotStr := strconv.FormatInt(lotInt, 10)
	lotBI := big.NewInt(lotInt)
	marginPerLot := future.CalcRequiredMargin(lotBI, lotBI, 10)

	seed := NewStateView(nil, nil)
	for _, token := range []string{"BTC", "USDT", FeeToken} {
		seed.Set(keys.KeyToken(token), custodyTimingMarshal(t, &pb.Token{Address: token, TotalSupply: "1000000000000000000"}))
	}
	seed.Set(keys.KeySpotLastPrice(pair), lotBI.Bytes())
	seed.Set(keys.KeyFutureMarkPrice(pair), lotBI.Bytes())
	seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
	giveSpotAccount(t, seed, makerOwner)
	giveSpotAccount(t, seed, refOwner)
	SetBalance(seed, makerOwner, FeeToken, &pb.TokenBalance{Balance: "10000000000"})
	SetBalance(seed, makerOwner, "USDT", &pb.TokenBalance{Balance: "0"})
	SetBalance(seed, refOwner, FeeToken, &pb.TokenBalance{Balance: "10000000000"})

	persisted := fills + cancelCount - insertCount
	totalFrozen := new(big.Int).Mul(marginPerLot, big.NewInt(int64(persisted)))
	SetBalance(seed, makerOwner, "USDT", &pb.TokenBalance{
		Balance:            new(big.Int).Mul(marginPerLot, big.NewInt(int64(insertCount+10))).String(),
		OrderFrozenBalance: totalFrozen.String(),
	})

	block := &pb.Block{
		BlockHash: "fut-rebate-perf",
		Header:    &pb.BlockHeader{Height: 2, PrevBlockHash: "fut-rebate-parent"},
	}
	nonces := map[string]uint64{}
	newBase := func(id, owner string) *pb.BaseMessage {
		n := nonces[owner]
		nonces[owner]++
		return &pb.BaseMessage{TxId: id, FromAddress: owner, Fee: "1000", Nonce: n}
	}

	                                                                            
	priceKey, _ := db.PriceToKey128(lotStr)
	for i := 0; i < persisted; i++ {
		id := fmt.Sprintf("fask-%04d", i)
		if i < cancelCount {
			id = fmt.Sprintf("fask-cancel-%04d", i)
			block.Body = append(block.Body, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderCancelTx{FutureOrderCancelTx: &pb.FutureOrderCancelTx{
				Base: newBase("fcancel-"+id, makerOwner), OrderId: id,
			}}})
		}
		ord := &pb.FutureOrderState{
			OrderId: id, Owner: makerOwner, OwnerAddress: makerOwner, Pair: pair,
			Side: int32(future.Short), Price: lotStr, Amount: lotStr,
			FilledBase: "0", FilledQuote: "0", Leverage: 10,
			Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN, CreateHeight: 1,
		}
		if err := writeFutureOrderSnapshot(seed, ord); err != nil {
			t.Fatal(err)
		}
		alloc, err := newFutureReservedMarginAllocation(marginPerLot, lotBI, lotBI, 10)
		if err != nil {
			t.Fatal(err)
		}
		seed.Set(keys.KeyFutureOrderReservedMargin(id), encodeFutureReservedMarginAllocation(alloc))
		raw, _ := proto.Marshal(ord)
		seed.Set(keys.KeyFutureOrderPriceIndex(pair, pb.OrderSide_SELL, false, priceKey, id), raw)
	}
	                                                                                                   
	SetBalance(seed, makerOwner, "USDT", &pb.TokenBalance{
		Balance:            new(big.Int).Mul(marginPerLot, big.NewInt(int64(insertCount))).String(),
		OrderFrozenBalance: totalFrozen.String(),
	})

	                                                   
	for i := 0; i < insertCount; i++ {
		block.Body = append(block.Body, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: newBase(fmt.Sprintf("fask-new-%04d", i), makerOwner), Pair: pair, Side: int32(future.Short),
			Quantity: lotStr, Price: lotStr, Leverage: 10,
		}}})
	}

	                                              
	for i := 0; i < takers; i++ {
		owner := fmt.Sprintf("fut-perf-taker-%03d", i)
		giveSpotAccount(t, seed, owner)
		SetBalance(seed, owner, FeeToken, &pb.TokenBalance{Balance: "10000000000"})
		SetBalance(seed, owner, "USDT", &pb.TokenBalance{Balance: "1000000000000000"})
		seed.Set(keys.KeyReferrer(owner), []byte(refOwner))
	}
	for i := 0; i < takers; i++ {
		lots := fills / takers
		if i < fills%takers {
			lots++
		}
		if lots == 0 {
			continue
		}
		owner := fmt.Sprintf("fut-perf-taker-%03d", i)
		block.Body = append(block.Body, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: newBase(fmt.Sprintf("ftaker-%04d", i), owner), Pair: pair, Side: int32(future.Long),
			Quantity: strconv.FormatInt(int64(lots)*lotInt, 10), Price: lotStr, Leverage: 10,
		}}})
	}
	                                                                                              
	for i := 0; i < extraOrders; i++ {
		owner := fmt.Sprintf("fut-perf-taker-%03d", i%takers)
		block.Body = append(block.Body, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: newBase(fmt.Sprintf("fextra-%04d", i), owner), Pair: pair, Side: int32(future.Long),
			Quantity: lotStr, Price: "50000000", Leverage: 10,
		}}})
	}

	if _, err := manager.SyncFinalizedStateUpdatesForBlock(1, block.Header.PrevBlockHash, writeOpsAsInterfaces(seed.Diff()), false); err != nil {
		t.Fatal(err)
	}
	if err := manager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	return manager, block
}
