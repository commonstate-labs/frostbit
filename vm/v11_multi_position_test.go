package vm

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/big"
	"math/rand"
	"runtime"
	"strings"
	"testing"
	"time"

	"dex/assetid"
	"dex/future"
	"dex/keys"
	oracleconsensus "dex/oracle/consensus"
	"dex/pb"
	"dex/protocol"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func setupV11MultiPosMarket(t *testing.T, sv StateView, pair, baseCode string, height uint64, priceWad *big.Int, maxLev uint64, mmBps uint32) {
	t.Helper()
	require.NoError(t, saveOracleGlobalConfig(sv, oracleconsensus.DefaultGlobalConfig(protocol.Local20ChainID)))
	mkt := &pb.OracleMarket{
		Pair: pair, Version: 1, BaseCode: baseCode, QuoteToken: assetid.ETHDAI,
		FeedId: "FEED_" + baseCode,
		Status: pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE, Schedule: oracleconsensus.Crypto24x7Schedule(),
		MaxLeverage: maxLev, MmRateBps: mmBps, OiCap: "1000000000000000000000000000",
		InsuranceFloor: "0", InsuranceOiBps: 500,
	}
	require.NoError(t, registerNewOracleMarket(sv, mkt, height, 1765720050))
	require.NoError(t, saveOracleMarketRuntime(sv, &pb.OracleMarketRuntimeState{
		Pair: pair, SessionMode: pb.OracleSessionMode_ORACLE_SESSION_NORMAL,
		Protection:     pb.OracleProtectionReason_ORACLE_PROTECT_NONE,
		AnchorIndexWad: priceWad.String(), InternalRefWad: priceWad.String(), LastPriceHeight: height,
	}))
	sv.Set(keys.KeySpotLastPrice(pair), priceWad.Bytes())
	sv.Set(keys.KeyFutureMarkPrice(pair), priceWad.Bytes())
	sv.Set(keys.KeyFutureSettleMarkPrice(pair), priceWad.Bytes())
	sv.Set(keys.KeyFutureInsuranceFund(pair), new(big.Int).Mul(big.NewInt(1_000_000), protocol.OracleWAD).Bytes())
}

func fundV11Account(sv StateView, addr string, daiWhole int64) {
	daiAmt := new(big.Int).Mul(big.NewInt(daiWhole), protocol.OracleWAD)
	fbAmt := big.NewInt(100_000 * 1e8)
	SetBalance(sv, addr, assetid.ETHDAI, &pb.TokenBalance{Balance: daiAmt.String()})
	SetBalance(sv, addr, assetid.FB, &pb.TokenBalance{Balance: fbAmt.String()})
}

func execFutureOrderTx(t *testing.T, sv StateView, txID, from, pair string, side future.Side, qty, price *big.Int, lev uint64, isClose bool, closePosID string, height uint64) (*Receipt, error) {
	t.Helper()
	tx := &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base:            &pb.BaseMessage{TxId: txID, FromAddress: from, ChainId: protocol.Local20ChainID, ExecutedHeight: height, Fee: "1000"},
		Pair:            pair,
		Side:            int32(side),
		Quantity:        qty.String(),
		Price:           price.String(),
		Leverage:        lev,
		IsClose:         isClose,
		ClosePositionId: closePosID,
	}}}
	h := &FutureOrderTxHandler{}
	_, rec, err := h.DryRun(tx, sv)
	return rec, err
}

func bestBookPrices(t *testing.T, sv StateView, pair string) (bestBid, bestAsk *big.Int) {
	t.Helper()
	bids, err := scanStateViewOrdered(sv, keys.KeyFutureOrderPriceIndexPrefix(pair, pb.OrderSide_BUY, false), 1, true)
	require.NoError(t, err)
	if len(bids) > 0 {
		var st pb.FutureOrderState
		require.NoError(t, proto.Unmarshal(bids[0].Value, &st))
		bestBid, _ = new(big.Int).SetString(st.Price, 10)
	}
	asks, err := scanStateViewOrdered(sv, keys.KeyFutureOrderPriceIndexPrefix(pair, pb.OrderSide_SELL, false), 1, false)
	require.NoError(t, err)
	if len(asks) > 0 {
		var st pb.FutureOrderState
		require.NoError(t, proto.Unmarshal(asks[0].Value, &st))
		bestAsk, _ = new(big.Int).SetString(st.Price, 10)
	}
	return bestBid, bestAsk
}

func assertV11MultiPosConservation(t *testing.T, sv *overlayStateView, height uint64) {
	t.Helper()
	AuditGlobalConservationDiff(sv.Diff(), height, sv.read)
}

                                                                                                    
                                                                                                                                                                      
func TestV11MultiPositionReproTSLA10xNoCrossedBook(t *testing.T) {
	mgr := newOrderExpiryPerfManager(t, "v11-mp-tsla")
	cache := NewHotStateCache()
	pair := protocol.OraclePerpPair("TSLA")
	price400 := new(big.Int).Mul(big.NewInt(400), protocol.OracleWAD)
	qty10 := big.NewInt(10 * 1e8)                       

	seedSV, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(10)
	setupV11MultiPosMarket(t, seedSV, pair, "TSLA", 10, price400, 10, 500)
	fundV11Account(seedSV, "0x1111111111111111111111111111111111111111", 500_000)
	fundV11Account(seedSV, "0x2222222222222222222222222222222222222222", 500_000)
	commitOrderExpiryRealView(t, mgr, cache, 10, seedSV)

	sv, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv.BindExecutionHeight(11)
	alice := "0x1111111111111111111111111111111111111111"
	bob := "0x2222222222222222222222222222222222222222"

	                                                                                
	_, err := execFutureOrderTx(t, sv, "tx_s1", alice, pair, future.Short, qty10, price400, 5, false, "", 11)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv, "tx_b1", bob, pair, future.Long, qty10, price400, 5, false, "", 11)
	require.NoError(t, err)
	assertV11MultiPosConservation(t, sv, 11)
	commitOrderExpiryRealView(t, mgr, cache, 11, sv)

	                                                                                                                                      
	sv2, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv2.BindExecutionHeight(12)
	store := &svPositionStore{sv: sv2, height: 12}
	alicePos, err := store.GetOpenPositionsFIFO(alice, pair, future.Short, nil)
	require.NoError(t, err)
	require.Len(t, alicePos, 1)
	drainAmt := new(big.Int).Sub(alicePos[0].Margin, new(big.Int).Mul(big.NewInt(244), protocol.OracleWAD))
	alicePos[0].Margin.Sub(alicePos[0].Margin, drainAmt)
	require.NoError(t, store.SetPosition(alicePos[0]))
	insBal, _ := (&svInsuranceFund{sv: sv2}).GetBalance(pair)
	require.NoError(t, (&svInsuranceFund{sv: sv2}).SetBalance(pair, new(big.Int).Add(insBal, drainAmt)))
	assertV11MultiPosConservation(t, sv2, 12)
	commitOrderExpiryRealView(t, mgr, cache, 12, sv2)

	                                                                                                                                                             
	sv3, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv3.BindExecutionHeight(13)
	price395 := new(big.Int).Mul(big.NewInt(395), protocol.OracleWAD)
	price398 := new(big.Int).Mul(big.NewInt(398), protocol.OracleWAD)
	_, err = execFutureOrderTx(t, sv3, "tx_s2", alice, pair, future.Short, qty10, price395, 5, false, "", 13)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv3, "tx_b2", bob, pair, future.Long, qty10, price398, 5, false, "", 13)
	require.NoError(t, err)
	assertV11MultiPosConservation(t, sv3, 13)

	                                                                                                  
	bid, ask := bestBookPrices(t, sv3, pair)
	require.Nil(t, bid, "buy should fully fill against 395 ask, leaving no crossed bid")
	require.Nil(t, ask, "395 ask should fully fill, leaving no zombie ask")
	store3 := &svPositionStore{sv: sv3, height: 13}
	aOpen, err := store3.GetOpenPositionsFIFO(alice, pair, future.Short, nil)
	require.NoError(t, err)
	require.Len(t, aOpen, 2)
	require.Equal(t, uint64(1), aOpen[0].FifoSeq)
	require.Equal(t, uint64(2), aOpen[1].FifoSeq)
	require.Equal(t, new(big.Int).Mul(big.NewInt(244), protocol.OracleWAD).String(), aOpen[0].Margin.String(), "old P1 margin must remain untouched")
}

                                                                     
                                                                                             
                                                                                                                                                            
                                                                                                           
func TestV11MultiPositionCap100FIFOFlipAndBoundedLazyCancel64(t *testing.T) {
	mgr := newOrderExpiryPerfManager(t, "v11-mp-cap100-lazy64")
	cache := NewHotStateCache()
	pair := protocol.OraclePerpPair("NVDA")
	price100 := new(big.Int).Mul(big.NewInt(100), protocol.OracleWAD)
	qty1 := big.NewInt(1 * 1e8)

	seedSV, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(10)
	setupV11MultiPosMarket(t, seedSV, pair, "NVDA", 10, price100, 10, 500)
	alice := "0x1111111111111111111111111111111111111111"
	bob := "0x2222222222222222222222222222222222222222"
	carol := "0x3333333333333333333333333333333333333333"
	fundV11Account(seedSV, alice, 5_000_000)
	fundV11Account(seedSV, bob, 5_000_000)
	fundV11Account(seedSV, carol, 5_000_000)
	commitOrderExpiryRealView(t, mgr, cache, 10, seedSV)

	                                                                                                         
	sv1, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv1.BindExecutionHeight(11)
	for i := 0; i < 65; i++ {
		_, err := execFutureOrderTx(t, sv1, fmt.Sprintf("rest_buy_%03d", i), alice, pair, future.Long, qty1, price100, 5, false, "", 11)
		require.NoError(t, err)
	}
	                                                                                                                                                         
	price101 := new(big.Int).Mul(big.NewInt(101), protocol.OracleWAD)
	_, err := execFutureOrderTx(t, sv1, "bound_buy", alice, pair, future.Long, big.NewInt(2*1e8), price101, 5, false, "", 11)
	require.NoError(t, err)
	assertV11MultiPosConservation(t, sv1, 11)
	commitOrderExpiryRealView(t, mgr, cache, 11, sv1)

	                                                                                                        
	sv2, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv2.BindExecutionHeight(12)
	price105 := new(big.Int).Mul(big.NewInt(105), protocol.OracleWAD)
	for i := 0; i < 99; i++ {
		_, err := execFutureOrderTx(t, sv2, fmt.Sprintf("s99_%03d", i), carol, pair, future.Short, qty1, price105, 5, false, "", 12)
		require.NoError(t, err)
		_, err = execFutureOrderTx(t, sv2, fmt.Sprintf("b99_%03d", i), alice, pair, future.Long, qty1, price105, 5, false, "", 12)
		require.NoError(t, err)
	}
	                                                                                                   
	_, err = execFutureOrderTx(t, sv2, "eat_bound_half1", bob, pair, future.Short, qty1, price101, 5, false, "", 12)
	require.NoError(t, err)
	store2 := &svPositionStore{sv: sv2, height: 12}
	aCnt, err := store2.GetOpenPositionCount(alice, pair, future.Long)
	require.NoError(t, err)
	require.Equal(t, uint64(100), aCnt)
	assertV11MultiPosConservation(t, sv2, 12)
	commitOrderExpiryRealView(t, mgr, cache, 12, sv2)

	                                                                            
	sv3, io3 := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv3.BindExecutionHeight(13)
	io3.reset()
	_, err = execFutureOrderTx(t, sv3, "b101_reject", alice, pair, future.Long, qty1, price105, 5, false, "", 13)
	require.Error(t, err)
	require.Contains(t, err.Error(), "open position limit reached")
	for _, pfx := range io3.prefixes {
		require.NotEqual(t, keys.KeyFutureOwnerPositionPrefix(alice), pfx)
		require.NotEqual(t, keys.KeyFuturePairPositionPrefix(pair), pfx)
	}

	                                                                                                                                   
	_, err = execFutureOrderTx(t, sv3, "eat_bound_half2", bob, pair, future.Short, qty1, price101, 5, false, "", 13)
	require.NoError(t, err)
	cntAfterMerge, _ := (&svPositionStore{sv: sv3, height: 13}).GetOpenPositionCount(alice, pair, future.Long)
	require.Equal(t, uint64(100), cntAfterMerge)
	assertV11MultiPosConservation(t, sv3, 13)
	commitOrderExpiryRealView(t, mgr, cache, 13, sv3)

	                                                                                                                  
	                                                                     
	                                                                                                                                                                                          
	sv4, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv4.BindExecutionHeight(14)
	price99 := new(big.Int).Mul(big.NewInt(99), protocol.OracleWAD)
	rec, err := execFutureOrderTx(t, sv4, "bob_sweep_65", bob, pair, future.Short, big.NewInt(10*1e8), price99, 5, false, "", 14)
	require.NoError(t, err)
	lazyCancels := 0
	for _, ev := range rec.Events {
		if ev.Kind == EventOrderCancelled && strings.HasPrefix(ev.Payload["reason"], "lazy_cancel_") {
			lazyCancels++
		}
	}
	require.Equal(t, protocol.MaxLazyCancelPerFutureMatch, lazyCancels, "must lazy-cancel exactly 64 invalid makers")
	bid4, ask4 := bestBookPrices(t, sv4, pair)
	require.NotNil(t, bid4, "65th unvisited bid remains on book")
	require.Nil(t, ask4, "taker remainder MUST convert to IOC, never resting a crossed ask @ 99 below 100 bid")
	assertV11MultiPosConservation(t, sv4, 14)
	commitOrderExpiryRealView(t, mgr, cache, 14, sv4)

	                                                                                                                                                                         
	sv5, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv5.BindExecutionHeight(15)
	_, err = execFutureOrderTx(t, sv5, "bob_sweep_65th", bob, pair, future.Short, qty1, price99, 5, false, "", 15)
	require.NoError(t, err)
	bid5, ask5 := bestBookPrices(t, sv5, pair)
	require.Nil(t, bid5, "65th invalid bid lazy-cancelled")
	require.NotNil(t, ask5)
	                                                                             
	price98 := new(big.Int).Mul(big.NewInt(98), protocol.OracleWAD)
	_, err = execFutureOrderTx(t, sv5, "bob_liq_buy", bob, pair, future.Long, big.NewInt(102*1e8), price98, 5, false, "", 15)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv5, "alice_fifo_flip", alice, pair, future.Short, big.NewInt(102*1e8), price98, 5, false, "", 15)
	require.NoError(t, err)
	assertV11MultiPosConservation(t, sv5, 15)

	store5 := &svPositionStore{sv: sv5, height: 15}
	aLongCnt, _ := store5.GetOpenPositionCount(alice, pair, future.Long)
	aShortCnt, _ := store5.GetOpenPositionCount(alice, pair, future.Short)
	require.Equal(t, uint64(0), aLongCnt)
	require.Equal(t, uint64(1), aShortCnt)
	aShorts, _ := store5.GetOpenPositionsFIFO(alice, pair, future.Short, nil)
	require.Len(t, aShorts, 1)
	require.Equal(t, qty1.String(), aShorts[0].Quantity.String())
}

                                                                 
                                                                                                                                       
                                                                                                                              
func TestV11MultiPositionLiquidationIsolationAndMigration(t *testing.T) {
	mgr := newOrderExpiryPerfManager(t, "v11-mp-liq-mig")
	cache := NewHotStateCache()
	pair := protocol.OraclePerpPair("XAU")
	price100 := new(big.Int).Mul(big.NewInt(100), protocol.OracleWAD)
	qty10 := big.NewInt(10 * 1e8)

	seedSV, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(10)
	setupV11MultiPosMarket(t, seedSV, pair, "XAU", 10, price100, 10, 500)
	alice := "0x1111111111111111111111111111111111111111"
	bob := "0x2222222222222222222222222222222222222222"
	fundV11Account(seedSV, alice, 500_000)
	fundV11Account(seedSV, bob, 500_000)
	commitOrderExpiryRealView(t, mgr, cache, 10, seedSV)

	sv, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv.BindExecutionHeight(11)
	                                                                                                                  
	_, err := execFutureOrderTx(t, sv, "s1", bob, pair, future.Short, qty10, price100, 5, false, "", 11)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv, "b1", alice, pair, future.Long, qty10, price100, 10, false, "", 11)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv, "s2", bob, pair, future.Short, qty10, price100, 5, false, "", 11)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv, "b2", alice, pair, future.Long, qty10, price100, 2, false, "", 11)
	require.NoError(t, err)
	price93 := new(big.Int).Mul(big.NewInt(93), protocol.OracleWAD)
	_, err = execFutureOrderTx(t, sv, "alice_indep_bid", alice, pair, future.Long, qty10, price93, 5, false, "", 11)
	require.NoError(t, err)
	frozenBefore := GetBalance(sv, alice, assetid.ETHDAI).OrderFrozenBalance
	assertV11MultiPosConservation(t, sv, 11)
	commitOrderExpiryRealView(t, mgr, cache, 11, sv)

	                                                                                                                     
	sv2, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv2.BindExecutionHeight(12)
	price94 := new(big.Int).Mul(big.NewInt(94), protocol.OracleWAD)
	sv2.Set(keys.KeyFutureMarkPrice(pair), price94.Bytes())
	eng := newFutureEngineWithActivity(sv2, 12)
	cfg, err := eng.GetMarketConfig(pair)
	require.NoError(t, err)
	beforeLiqPos, err := (&svPositionStore{sv: sv2, height: 12}).GetOpenPositionsFIFO(alice, pair, future.Long, nil)
	require.NoError(t, err)
	require.Len(t, beforeLiqPos, 2)
	                                                                                                                                   
	_, err = tryOrderbookLiquidatePositionChecked(sv2, pair, 12, eng, cfg, price94, beforeLiqPos[0])
	require.NoError(t, err)
	liqs, _, err := eng.CheckAndProcessLiquidations(pair)
	require.NoError(t, err)
	require.Len(t, liqs, 1)
	                                                                   
	require.Equal(t, frozenBefore, GetBalance(sv2, alice, assetid.ETHDAI).OrderFrozenBalance, "liquidation of P1 must NOT touch independent resting order frozen margin")
	remPos, err := (&svPositionStore{sv: sv2, height: 12}).GetOpenPositionsFIFO(alice, pair, future.Long, nil)
	require.NoError(t, err)
	require.Len(t, remPos, 1)
	require.Equal(t, uint64(2), remPos[0].FifoSeq)
	require.Equal(t, new(big.Int).Mul(big.NewInt(500), protocol.OracleWAD).String(), remPos[0].Margin.String())
	_ = cfg
	assertV11MultiPosConservation(t, sv2, 12)
	commitOrderExpiryRealView(t, mgr, cache, 12, sv2)

	                                                                                 
	sv3, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv3.BindExecutionHeight(13)
	_, err = execFutureOrderTx(t, sv3, "bob_buy_close", bob, pair, future.Long, qty10, price94, 5, false, "", 13)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv3, "alice_fifo_close_empty_id", alice, pair, future.Short, big.NewInt(50*1e8), price94, 1, true, "", 13)
	require.NoError(t, err)
	assertV11MultiPosConservation(t, sv3, 13)
	aLongCnt, _ := (&svPositionStore{sv: sv3, height: 13}).GetOpenPositionCount(alice, pair, future.Long)
	aShortCnt, _ := (&svPositionStore{sv: sv3, height: 13}).GetOpenPositionCount(alice, pair, future.Short)
	require.Equal(t, uint64(0), aLongCnt)
	require.Equal(t, uint64(0), aShortCnt, "empty-ID FIFO reduce-only close must NEVER flip reverse")
}

                                                                                                                          
                                                                                                                                  
func TestV11MultiPositionLocal20Scale2000PosFundingPerf(t *testing.T) {
	const (
		numAccounts = 20
		posPerAcct  = 100
	)
	mgr := newOrderExpiryPerfManager(t, "v11-mp-funding-2000")
	cache := NewHotStateCache()
	pair := protocol.OraclePerpPair("BTC")
	price1000 := new(big.Int).Mul(big.NewInt(1000), protocol.OracleWAD)
	qty1 := big.NewInt(1 * 1e8)
	margin := future.CalcRequiredMargin(qty1, price1000, 5)

	seedSV, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(10)
	setupV11MultiPosMarket(t, seedSV, pair, "BTC", 10, price1000, 20, 250)
	store := &svPositionStore{sv: seedSV, height: 10}
	engSeed := newFutureEngine(seedSV, 10)
	cfg, err := engSeed.GetMarketConfig(pair)
	require.NoError(t, err)
	for a := 0; a < numAccounts; a++ {
		owner := fmt.Sprintf("0x%040x", a+1)
		fundV11Account(seedSV, owner, 500_000)
		side := future.Long
		if a%2 == 1 {
			side = future.Short
		}
		for i := 0; i < posPerAcct; i++ {
			pid, seq, err := store.AllocateMultiPositionID(owner, pair, side, 10)
			require.NoError(t, err)
			pos := &future.Position{
				ID: pid, Owner: owner, Pair: pair, Side: side,
				EntryPrice: new(big.Int).Set(price1000), EntryNotionalNumerator: new(big.Int).Mul(price1000, qty1),
				Quantity: new(big.Int).Set(qty1), Margin: new(big.Int).Set(margin),
				MarginBasisAmount: new(big.Int).Set(margin), MarginBasisClosed: new(big.Int),
				Status: future.StatusOpen, OpenHeight: 10,
				LastCumulativeFunding: new(big.Int), FirstCumulativeFunding: new(big.Int),
				SettledFunding: new(big.Int), LastSettledFunding: new(big.Int),
				RealizedPnL: new(big.Int), ClosedQty: new(big.Int), ExitNotional: new(big.Int),
				ClosePnLRemainder: new(big.Int), MaxQuantity: new(big.Int).Set(qty1), InitialMargin: new(big.Int).Set(margin),
				FifoSeq: seq,
			}
			require.NoError(t, store.SetPosition(pos))
		}
	}
	_ = cfg
	commitOrderExpiryRealView(t, mgr, cache, 10, seedSV)

	                                                                                 
	sv, io := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv.BindExecutionHeight(20)
	                                                               
	_, err = (&svPositionStore{sv: sv, height: 20}).GetAllOpenPositions(pair)
	require.NoError(t, err)
	io.reset()

	eng := newFutureEngine(sv, 20)
	start := time.Now()
	require.NoError(t, eng.SettleFundingRate(pair, 50))
	require.NoError(t, eng.ApplyPendingFundingForPair(pair))
	elapsed := time.Since(start)

	diff := sv.Diff()
	fifoWrites := 0
	metaWrites := 0
	for _, op := range diff {
		if strings.HasPrefix(op.Key, keys.KeyFuturePosFIFOGlobalPrefix()) {
			fifoWrites++
		}
		if strings.HasPrefix(op.Key, keys.KeyFuturePosMetaPrefix()) {
			metaWrites++
		}
	}
	require.Zero(t, fifoWrites, "OPEN->OPEN funding settlement must write 0 fpos_fifo_ keys")
	require.Zero(t, metaWrites, "OPEN->OPEN funding settlement must write 0 fpos_meta_ keys")
	AuditGlobalConservationDiff(diff, 20, sv.read)
	t.Logf("20 accounts x 100 positions = 2000 open positions funding settlement: duration=%s db_gets=%d db_scans=%d diff_ops=%d",
		elapsed, io.gets, io.scans, len(diff))
}

                                                                                                    
                                                                                                                                                                          
                                                                                                              
                                                                 
func TestV11OrderbookLiquidationMakerMergeAtCap100AndBind(t *testing.T) {
	mgr := newOrderExpiryPerfManager(t, "v11-ob-liq-merge-100")
	cache := NewHotStateCache()
	pair := protocol.OraclePerpPair("BTC")
	price100 := new(big.Int).Mul(big.NewInt(100), protocol.OracleWAD)
	price96 := new(big.Int).Mul(big.NewInt(96), protocol.OracleWAD)
	price95 := new(big.Int).Mul(big.NewInt(95), protocol.OracleWAD)
	price94 := new(big.Int).Mul(big.NewInt(94), protocol.OracleWAD)
	qty1 := big.NewInt(1 * 1e8)
	qty3 := big.NewInt(3 * 1e8)

	alice := "0x1111111111111111111111111111111111111111"
	bob := "0x2222222222222222222222222222222222222222"
	carol := "0x3333333333333333333333333333333333333333"
	dave := "0x4444444444444444444444444444444444444444"
	eve := "0x5555555555555555555555555555555555555555"
	frank := "0x6666666666666666666666666666666666666666"

	seedSV, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(10)
	setupV11MultiPosMarket(t, seedSV, pair, "BTC", 10, price100, 10, 500)
	for _, u := range []string{alice, bob, carol, dave, eve, frank} {
		fundV11Account(seedSV, u, 5_000_000)
	}
	commitOrderExpiryRealView(t, mgr, cache, 10, seedSV)

	sv1, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv1.BindExecutionHeight(11)
	                                                                                                                                   
	for i := 0; i < 99; i++ {
		_, err := execFutureOrderTx(t, sv1, fmt.Sprintf("b_s99_%03d", i), bob, pair, future.Short, qty1, price100, 2, false, "", 11)
		require.NoError(t, err)
		_, err = execFutureOrderTx(t, sv1, fmt.Sprintf("a_b99_%03d", i), alice, pair, future.Long, qty1, price100, 2, false, "", 11)
		require.NoError(t, err)
	}
	_, err := execFutureOrderTx(t, sv1, "alice_bound_liq_buy", alice, pair, future.Long, qty3, price96, 2, false, "", 11)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv1, "bob_fill_alice_1", bob, pair, future.Short, qty1, price96, 2, false, "", 11)
	require.NoError(t, err)
	                                                                                         
	_, err = execFutureOrderTx(t, sv1, "dave_unbound_liq_buy", dave, pair, future.Long, qty3, price95, 2, false, "", 11)
	require.NoError(t, err)
	                                                                                           
	_, err = execFutureOrderTx(t, sv1, "frank_vs_carol", frank, pair, future.Short, qty1, price100, 2, false, "", 11)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv1, "carol_victim", carol, pair, future.Long, qty1, price100, 10, false, "", 11)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv1, "frank_vs_eve", frank, pair, future.Short, qty1, price100, 2, false, "", 11)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv1, "eve_victim", eve, pair, future.Long, qty1, price100, 10, false, "", 11)
	require.NoError(t, err)

	store1 := &svPositionStore{sv: sv1, height: 11}
	aliceCnt, err := store1.GetOpenPositionCount(alice, pair, future.Long)
	require.NoError(t, err)
	require.Equal(t, uint64(100), aliceCnt)
	boundPosID, err := loadFutureOrderOpenedPositionID(sv1, "alice_bound_liq_buy")
	require.NoError(t, err)
	require.NotEmpty(t, boundPosID)
	assertV11MultiPosConservation(t, sv1, 11)
	commitOrderExpiryRealView(t, mgr, cache, 11, sv1)

	                                                                                                                         
	sv2, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv2.BindExecutionHeight(12)
	sv2.Set(keys.KeyFutureMarkPrice(pair), price94.Bytes())
	eng := newFutureEngineWithActivity(sv2, 12)
	cfg, err := eng.GetMarketConfig(pair)
	require.NoError(t, err)
	store2 := &svPositionStore{sv: sv2, height: 12}

	carolPos, err := store2.GetOpenPositionsFIFO(carol, pair, future.Long, nil)
	require.NoError(t, err)
	require.Len(t, carolPos, 1)
	res1, err := tryOrderbookLiquidatePositionChecked(sv2, pair, 12, eng, cfg, price94, carolPos[0])
	require.NoError(t, err)
	require.NotNil(t, res1, "liquidation must match Alice's bound resting order at cap 100")

	aliceCntAfter, err := store2.GetOpenPositionCount(alice, pair, future.Long)
	require.NoError(t, err)
	require.Equal(t, uint64(100), aliceCntAfter)
	mergedPos, err := store2.GetPosition(boundPosID)
	require.NoError(t, err)
	require.Equal(t, big.NewInt(2*1e8).String(), mergedPos.Quantity.String(), "bound position must absorb liquidation fill qty=1")

	                                                                                                                                 
	_, err = execFutureOrderTx(t, sv2, "frank_clear_alice_rem", frank, pair, future.Short, qty1, price96, 2, false, "", 12)
	require.NoError(t, err)
	evePos, err := store2.GetOpenPositionsFIFO(eve, pair, future.Long, nil)
	require.NoError(t, err)
	require.Len(t, evePos, 1)
	res2, err := tryOrderbookLiquidatePositionChecked(sv2, pair, 12, eng, cfg, price94, evePos[0])
	require.NoError(t, err)
	require.NotNil(t, res2, "liquidation must match Dave's unbound resting order")
	daveBoundID, err := loadFutureOrderOpenedPositionID(sv2, "dave_unbound_liq_buy")
	require.NoError(t, err)
	require.NotEmpty(t, daveBoundID, "liquidation partial fill must bind OpenedPositionID on unbound maker order")
	assertV11MultiPosConservation(t, sv2, 12)
}

                                                                                
                                                                                    
                                                                                                                                 
                                                           
func TestV11SessionRemoveMarginNegativePendingFundingRejected(t *testing.T) {
	mgr := newOrderExpiryPerfManager(t, "v11-ses-rm-margin-funding")
	cache := NewHotStateCache()
	pair := protocol.OraclePerpPair("ETH")
	price100 := new(big.Int).Mul(big.NewInt(100), protocol.OracleWAD)
	qty10 := big.NewInt(10 * 1e8)                       

	owner := "0x1111111111111111111111111111111111111111"
	maker := "0x2222222222222222222222222222222222222222"
	sid := "0123456789abcdef0123456789abcdef"
	saddr := protocol.SessionAddressFromID(sid)

	seedSV, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(10)
	setupV11MultiPosMarket(t, seedSV, pair, "ETH", 10, price100, 20, 250)
	fundV11Account(seedSV, owner, 50_000)
	fundV11Account(seedSV, maker, 50_000)
	fundV11Account(seedSV, saddr, 50_000)
	rec := &pb.SessionRecord{
		SessionId:       sid,
		SessionAddress:  saddr,
		Owner:           owner,
		Status:          pb.SessionStatus_SESSION_STATUS_ACTIVE,
		AllowedPairs:    []string{pair},
		MaxLeverage:     2,
		ExpiresAtHeight: 1000,
	}
	require.NoError(t, saveSessionRecord(seedSV, rec))
	commitOrderExpiryRealView(t, mgr, cache, 10, seedSV)

	                                                                                            
	sv1, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv1.BindExecutionHeight(11)
	_, err := execFutureOrderTx(t, sv1, "maker_s", maker, pair, future.Short, qty10, price100, 5, false, "", 11)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv1, "sess_b", saddr, pair, future.Long, qty10, price100, 2, false, "", 11)
	require.NoError(t, err)
	store1 := &svPositionStore{sv: sv1, height: 11}
	sessPos, err := store1.GetOpenPositionsFIFO(saddr, pair, future.Long, nil)
	require.NoError(t, err)
	require.Len(t, sessPos, 1)
	posID := sessPos[0].ID
	addAmt := new(big.Int).Mul(big.NewInt(50), protocol.OracleWAD)
	require.NoError(t, newFutureEngineWithActivity(sv1, 11).AddMargin(posID, addAmt))
	assertV11MultiPosConservation(t, sv1, 11)
	commitOrderExpiryRealView(t, mgr, cache, 11, sv1)

	                                                                                                                                               
	sv2, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv2.BindExecutionHeight(12)
	eng2 := newFutureEngine(sv2, 12)
	require.NoError(t, eng2.SettleFundingRate(pair, 1000))
	removeAmt := new(big.Int).Mul(big.NewInt(10), protocol.OracleWAD)
	rmTx := &pb.AnyTx{Content: &pb.AnyTx_FutureRemoveMarginTx{FutureRemoveMarginTx: &pb.FutureRemoveMarginTx{
		Base:       &pb.BaseMessage{TxId: "sess_rm_1", FromAddress: saddr, ChainId: protocol.Local20ChainID, ExecutedHeight: 12, Fee: "1000"},
		PositionId: posID,
		Amount:     removeAmt.String(),
	}}}
	err = checkSessionPolicyGate(sv2, rmTx, rec, 12)
	require.Error(t, err)
	require.Contains(t, err.Error(), "max_leverage 2")

	_, _, err = (&FutureRemoveMarginTxHandler{}).DryRun(rmTx, sv2)
	require.Error(t, err)
	require.Contains(t, err.Error(), "exceeds max 2")

	                                                    
	sv3, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv3.BindExecutionHeight(12)
	sv3.Del(keys.KeySession(sid))
	_, _, err = (&FutureRemoveMarginTxHandler{}).DryRun(rmTx, sv3)
	require.Error(t, err)
	require.Contains(t, err.Error(), "session record not found")
}

                                                                                
                                                               
                                                                                                                                
func TestV11MultiPositionMakerPartialFillCumulativeOrderDelta(t *testing.T) {
	mgr := newOrderExpiryPerfManager(t, "v11-mp-maker-delta")
	cache := NewHotStateCache()
	pair := protocol.OraclePerpPair("SOL")
	price4 := new(big.Int).Mul(big.NewInt(4), future.PriceScale)                                     
	alice := "0x1111111111111111111111111111111111111111"
	bob := "0x2222222222222222222222222222222222222222"

	seedSV, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(10)
	setupV11MultiPosMarket(t, seedSV, pair, "SOL", 10, price4, 100, 50)
	fundV11Account(seedSV, alice, 50_000)
	fundV11Account(seedSV, bob, 50_000)
	commitOrderExpiryRealView(t, mgr, cache, 10, seedSV)

	sv, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv.BindExecutionHeight(11)
	_, err := execFutureOrderTx(t, sv, "alice_m10", alice, pair, future.Long, big.NewInt(10), price4, 10, false, "", 11)
	require.NoError(t, err)
	rawAlloc, ok, err := sv.Get(keys.KeyFutureOrderReservedMargin("alice_m10"))
	require.NoError(t, err)
	require.True(t, ok)
	alloc, versioned, err := decodeFutureReservedMarginAllocation(rawAlloc)
	require.NoError(t, err)
	require.True(t, versioned)
	require.Equal(t, "10", alloc.BaselineQty.String())
	require.Equal(t, "4", alloc.Remaining.String())

	for i, qty := range []int64{1, 1, 8} {
		rec, fErr := execFutureOrderTx(t, sv, fmt.Sprintf("bob_fill_%d", i+1), bob, pair, future.Short, big.NewInt(qty), price4, 10, false, "", 11)
		require.NoError(t, fErr, "fill %d (qty=%d) must succeed", i+1, qty)
		for _, ev := range rec.Events {
			require.NotEqual(t, EventOrderCancelled, ev.Kind, "fill %d must not cancel healthy maker", i+1)
		}
		if i < 2 {
			raw, exists, gErr := sv.Get(keys.KeyFutureOrderReservedMargin("alice_m10"))
			require.NoError(t, gErr)
			require.True(t, exists)
			cur, _, dErr := decodeFutureReservedMarginAllocation(raw)
			require.NoError(t, dErr)
			wantRem := int64(3 - i)                          
			require.Equal(t, fmt.Sprintf("%d", wantRem), cur.Remaining.String())
		}
	}
	_, exists, err := sv.Get(keys.KeyFutureOrderReservedMargin("alice_m10"))
	require.NoError(t, err)
	require.False(t, exists, "fully filled maker reserve key must be deleted")
	_, exists, err = sv.Get(keys.KeyFutureOrderState("alice_m10"))
	require.NoError(t, err)
	require.False(t, exists, "fully filled maker order state must be deleted")

	aOpen, err := (&svPositionStore{sv: sv, height: 11}).GetOpenPositionsFIFO(alice, pair, future.Long, nil)
	require.NoError(t, err)
	require.Len(t, aOpen, 1)
	require.Equal(t, "10", aOpen[0].Quantity.String())
	require.Equal(t, "4", aOpen[0].Margin.String())
	assertV11MultiPosConservation(t, sv, 11)
}

                                                                                                                    
                                                                                                                             
                                                                                                                                                            
func TestV11MakerReserveSurplusPureCloseAndNoOvercharge(t *testing.T) {
	mgr := newOrderExpiryPerfManager(t, "v11-mr-surplus")
	cache := NewHotStateCache()
	pair := protocol.OraclePerpPair("BTC")
	p100 := new(big.Int).Mul(big.NewInt(100), protocol.OracleWAD)
	p90 := new(big.Int).Mul(big.NewInt(90), protocol.OracleWAD)
	alice := "0x1111111111111111111111111111111111111111"
	bob := "0x2222222222222222222222222222222222222222"

	seedSV, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(10)
	setupV11MultiPosMarket(t, seedSV, pair, "BTC", 10, p100, 100, 50)
	seedSV.Del(keys.KeyFutureInsuranceFund(pair))
	fundV11Account(seedSV, alice, 100_000)
	fundV11Account(seedSV, bob, 100_000)
	commitOrderExpiryRealView(t, mgr, cache, 10, seedSV)

	sv, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv.BindExecutionHeight(11)
	                                                                                                                 
	_, err := execFutureOrderTx(t, sv, "bob_s1", bob, pair, future.Short, big.NewInt(5*1e8), p90, 5, false, "", 11)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv, "alice_b1", alice, pair, future.Long, big.NewInt(10*1e8), p100, 5, false, "", 11)
	require.NoError(t, err)
	rawAlloc, ok, err := sv.Get(keys.KeyFutureOrderReservedMargin("alice_b1"))
	require.NoError(t, err)
	require.True(t, ok)
	alloc, _, err := decodeFutureReservedMarginAllocation(rawAlloc)
	require.NoError(t, err)
	want110 := new(big.Int).Mul(big.NewInt(110), protocol.OracleWAD)
	require.Equal(t, want110.String(), alloc.BaselineReserve.String())

	                                                                    
	_, err = execFutureOrderTx(t, sv, "bob_s2", bob, pair, future.Short, big.NewInt(2*1e8), p100, 5, false, "", 11)
	require.NoError(t, err)
	                                                                                   
	_, err = execFutureOrderTx(t, sv, "bob_b_opp", bob, pair, future.Long, big.NewInt(10*1e8), p100, 5, false, "", 11)
	require.NoError(t, err)
	_, err = execFutureOrderTx(t, sv, "alice_s_opp", alice, pair, future.Short, big.NewInt(10*1e8), p100, 5, false, "", 11)
	require.NoError(t, err)

	                                                                                                           
	_, err = execFutureOrderTx(t, sv, "bob_s3", bob, pair, future.Short, big.NewInt(2*1e8), p100, 5, false, "", 11)
	require.NoError(t, err)
	rawAlloc, ok, err = sv.Get(keys.KeyFutureOrderReservedMargin("alice_b1"))
	require.NoError(t, err)
	require.True(t, ok)
	alloc, _, err = decodeFutureReservedMarginAllocation(rawAlloc)
	require.NoError(t, err)
	want70 := new(big.Int).Mul(big.NewInt(70), protocol.OracleWAD)
	require.Equal(t, want70.String(), alloc.Remaining.String(), "pure close must not deduct reserve")

	                                                                                                                
	                                                                                                                   
	_, err = execFutureOrderTx(t, sv, "bob_s_clear", bob, pair, future.Short, big.NewInt(1*1e8), p100, 5, false, "", 11)
	require.NoError(t, err)
	                                                                                                       
	_, exists, err := sv.Get(keys.KeyFutureOrderReservedMargin("alice_b1"))
	require.NoError(t, err)
	require.False(t, exists)
	assertV11MultiPosConservation(t, sv, 11)

	                                                                                                                                                       
	ordID := "alice_surplus_open"
	surplusBase := new(big.Int).Mul(big.NewInt(110), protocol.OracleWAD)
	SetBalance(sv, alice, assetid.ETHDAI, &pb.TokenBalance{OrderFrozenBalance: surplusBase.String()})
	sv.Set(keys.KeyFutureOrderReservedMargin(ordID), encodeFutureReservedMarginAllocation(&futureReservedMarginAllocation{
		Remaining:       new(big.Int).Set(surplusBase),
		BaselineReserve: new(big.Int).Set(surplusBase),
		BaselineQty:     big.NewInt(5 * 1e8),
		ConsumedQty:     new(big.Int),
		OpenConsumedQty: new(big.Int),
		MakerPrice:      new(big.Int).Set(p100),
		MakerLeverage:   5,
	}))
	c1, d1, err := consumeFutureOrderReservedMarginDetailed(sv, ordID, alice, pair, assetid.ETHDAI, future.Long, big.NewInt(2*1e8), big.NewInt(5*1e8), big.NewInt(2*1e8), p100, 5, false, 11)
	require.NoError(t, err)
	require.False(t, d1)
	require.Equal(t, new(big.Int).Mul(big.NewInt(40), protocol.OracleWAD).String(), c1.String())
	c2, d2, err := consumeFutureOrderReservedMarginDetailed(sv, ordID, alice, pair, assetid.ETHDAI, future.Long, big.NewInt(1*1e8), big.NewInt(3*1e8), big.NewInt(1*1e8), p100, 5, false, 11)
	require.NoError(t, err)
	require.False(t, d2)
	require.Equal(t, new(big.Int).Mul(big.NewInt(20), protocol.OracleWAD).String(), c2.String(), "second open fill must not overcharge surplus")
	                                                                                              
	snapEval := &makerOrderSnapshot{
		owner: alice, side: int32(future.Long), remain: big.NewInt(2 * 1e8), price: new(big.Int).Set(p100), leverage: 5,
		future: &pb.FutureOrderState{OrderId: ordID, OwnerAddress: alice, Pair: pair, Side: int32(future.Long), Price: p100.String(), Amount: fmt.Sprintf("%d", int64(5*1e8)), FilledBase: fmt.Sprintf("%d", int64(3*1e8)), Leverage: 5, Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN},
	}
	eval, err := evaluateFutureMakerV11(sv, pair, bob, snapEval, big.NewInt(2*1e8), 11, 0, false, &inMatchMakerTracker{})
	require.NoError(t, err)
	require.True(t, eval.execOK)
	c3, d3, err := consumeFutureOrderReservedMarginDetailed(sv, ordID, alice, pair, assetid.ETHDAI, future.Long, big.NewInt(2*1e8), big.NewInt(2*1e8), big.NewInt(2*1e8), p100, 5, true, 11)
	require.NoError(t, err)
	require.False(t, d3)
	require.Equal(t, new(big.Int).Mul(big.NewInt(40), protocol.OracleWAD).String(), c3.String())
}

                                                                                                                                    
                                                                                                      
                                                                                                             
func TestV11MakerReserveMaxFeasibleShrinkThenPureClose(t *testing.T) {
	mgr := newOrderExpiryPerfManager(t, "v11-mr-shrink")
	cache := NewHotStateCache()
	pair := protocol.OraclePerpPair("SOL")
	price := big.NewInt(150_000_000)         
	alice := "0x1111111111111111111111111111111111111111"

	seedSV, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(10)
	setupV11MultiPosMarket(t, seedSV, pair, "SOL", 10, price, 10, 50)
	commitOrderExpiryRealView(t, mgr, cache, 10, seedSV)

	sv, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	sv.BindExecutionHeight(11)
	ordID := "alice_shrink"
	initRes := future.CalcRequiredMargin(big.NewInt(6), price, 2)     
	require.Equal(t, "5", initRes.String())
	SetBalance(sv, alice, assetid.ETHDAI, &pb.TokenBalance{OrderFrozenBalance: initRes.String()})
	sv.Set(keys.KeyFutureOrderReservedMargin(ordID), encodeFutureReservedMarginAllocation(&futureReservedMarginAllocation{
		Remaining:       new(big.Int).Set(initRes),
		BaselineReserve: new(big.Int).Set(initRes),
		BaselineQty:     big.NewInt(6),
		ConsumedQty:     new(big.Int),
		OpenConsumedQty: new(big.Int),
		MakerPrice:      new(big.Int).Set(price),
		MakerLeverage:   2,
	}))

	                                                                                  
	c1, d1, err := consumeFutureOrderReservedMarginDetailed(sv, ordID, alice, pair, assetid.ETHDAI, future.Long, big.NewInt(3), big.NewInt(6), big.NewInt(3), price, 2, false, 11)
	require.NoError(t, err)
	require.False(t, d1)
	require.Equal(t, "2", c1.String())

	                                                                    
	c2, d2, err := consumeFutureOrderReservedMarginDetailed(sv, ordID, alice, pair, assetid.ETHDAI, future.Long, big.NewInt(2), big.NewInt(3), big.NewInt(0), price, 2, false, 11)
	require.NoError(t, err)
	require.False(t, d2)
	require.Equal(t, "0", c2.String(), "pure close after maxFeasible shrink must consume 0")

	                                                                                                  
	c3, d3, err := consumeFutureOrderReservedMarginDetailed(sv, ordID, alice, pair, assetid.ETHDAI, future.Long, big.NewInt(1), big.NewInt(1), big.NewInt(1), price, 2, true, 11)
	require.NoError(t, err)
	require.False(t, d3)
	require.Equal(t, "1", c3.String())
	bal := GetBalance(sv, alice, assetid.ETHDAI)
	require.Equal(t, "0", bal.OrderFrozenBalance)
	require.Equal(t, "2", bal.Balance, "total consumed (2+0+1) + refund (2) must equal BaselineReserve (5)")
}

                                                                                                                                                          
                                                        
func TestV11MakerReserveStress20MarketsZeroDrift(t *testing.T) {
	                                                                        
	                                                                           
	retained := runMakerReserveStress(t, false)
	released := runMakerReserveStress(t, true)
	require.Equal(t, retained, released)
}

type makerReserveBlockResult struct {
	root, receipts []byte
	fills          int
}

func runMakerReserveStress(t *testing.T, releaseHistory bool) []makerReserveBlockResult {
	t.Helper()
	mgr := newOrderExpiryPerfManager(t, "v11-mr-stress20")
	cache := NewHotStateCache()
	type mktSpec struct {
		pair string
		spot *big.Int
	}
	prices := []string{
		"90000", "3000", "150", "650", "0.18", "1.45", "18", "3.2", "0.55", "24",
		"12.5", "0.008", "420", "8.7", "0.31", "67", "2.1", "0.95", "110", "34",
	}
	var mkts []mktSpec
	seedSV, _ := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(10)
	for i, code := range protocol.SeedCryptoPerpBaseCodes {
		pair := protocol.OraclePerpPair(code)
		pRat, _ := new(big.Rat).SetString(prices[i%len(prices)])
		pRat.Mul(pRat, new(big.Rat).SetInt(protocol.OracleWAD))
		spot := new(big.Int).Quo(pRat.Num(), pRat.Denom())
		setupV11MultiPosMarket(t, seedSV, pair, code, 10, spot, 100, 50)
		seedSV.Del(keys.KeyFutureInsuranceFund(pair))
		mkts = append(mkts, mktSpec{pair: pair, spot: spot})
	}
	var addrs []string
	for i := 0; i < 19; i++ {
		addr := fmt.Sprintf("0x%040x", i+1)
		addrs = append(addrs, addr)
		fundV11Account(seedSV, addr, 1_000_000)
	}
	SetBalance(seedSV, protocol.BuybackPoolAccount, assetid.ETHDAI, &pb.TokenBalance{Balance: "0"})
	commitOrderExpiryRealView(t, mgr, cache, 10, seedSV)

	rng := rand.New(rand.NewSource(7))
	oracleScale := new(big.Int).Mul(protocol.OracleWAD, PriceScale)
	txSeq := 0
	var results []makerReserveBlockResult
	for h := uint64(11); h <= 15; h++ {
		sv, io := newOrderExpiryRealView(mgr, cache, protocol.Local20ChainID)
		sv.BindExecutionHeight(h)
		receipts := sha256.New()
		encoder := json.NewEncoder(receipts)
		fills := 0
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		started := time.Now()
		for i := 0; i < 2000; i++ {
			txSeq++
			m := mkts[rng.Intn(len(mkts))]
			from := addrs[rng.Intn(len(addrs))]
			side := future.Long
			offsetBPS := int64(-20) + rng.Int63n(51)
			if rng.Intn(2) == 1 {
				side = future.Short
				offsetBPS = int64(-30) + rng.Int63n(51)
			}
			price := new(big.Int).Mul(m.spot, big.NewInt(10_000+offsetBPS))
			price.Quo(price, big.NewInt(10_000))
			targetDAI := int64(50 + rng.Intn(151))
			qty := new(big.Int).Mul(big.NewInt(targetDAI), oracleScale)
			qty.Quo(qty, price)
			snap := sv.Snapshot()
			rc, err := execFutureOrderTx(t, sv, fmt.Sprintf("tx_%d", txSeq), from, m.pair, side, qty, price, 5, false, "", h)
			if err != nil {
				require.NoError(t, sv.Revert(snap))
				t.Fatalf("block %d order %d: %v", h, txSeq, err)
			}
			if rc == nil || rc.Status != "SUCCEED" {
				t.Fatalf("block %d order %d: unexpected receipt %+v", h, txSeq, rc)
			}
			if err := encoder.Encode(rc); err != nil {
				t.Fatal(err)
			}
			for _, event := range rc.Events {
				if event.Kind == EventOrderMatched {
					fills++
				}
			}
			if releaseHistory {
				releaseStateViewHistory(sv)
			}
		}
		elapsed := time.Since(started)
		runtime.ReadMemStats(&after)
		require.Positive(t, fills)
		                                                                     
		AuditGlobalConservationDiff(sv.Diff(), h, mgr.Get)
		diff, root := commitOrderExpiryRealView(t, mgr, cache, h, sv)
		require.Len(t, root, 32)
		results = append(results, makerReserveBlockResult{root: root, receipts: receipts.Sum(nil), fills: fills})
		t.Logf("release=%v height=%d orders=2000 fills=%d loop=%s bytes=%d allocs=%d gets=%d batches=%d keys=%d scans=%d rows=%d diff=%d",
			releaseHistory, h, fills, elapsed, after.TotalAlloc-before.TotalAlloc, after.Mallocs-before.Mallocs,
			io.gets, io.batches, io.batchKeys, io.scans, io.scanRows, len(diff))
	}
	return results
}
