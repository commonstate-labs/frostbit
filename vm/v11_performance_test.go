package vm

import (
	"fmt"
	"math"
	"math/big"
	"runtime"
	"sync"
	"testing"
	"time"

	"dex/assetid"
	"dex/future"
	"dex/keys"
	oracleconsensus "dex/oracle/consensus"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/utils"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

                                                                                                                          
                                                                                                                                                 
func TestV11MixedSignature2MiBBlockParallelVerifyPerformance(t *testing.T) {
	const (
		blockBudgetBytes = 2 << 20         
		headerReserve    = 2 << 10                                                
	)
	secpKey, secpAddr := newSecpKey(t)
	pqKey, pqAddr := newPQKey(t)

	mkSecpTx := func(nonce uint64) *pb.AnyTx {
		return signSecpTx(t, secpKey, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{FromAddress: secpAddr, ChainId: protocol.ProductionChainID, Nonce: nonce, Fee: "1000"},
			To:   secpAddr, TokenAddress: assetid.FB, Amount: "1",
		}}})
	}
	mkPQTx := func(nonce uint64) *pb.AnyTx {
		return signPQTx(t, pqKey, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{FromAddress: pqAddr, ChainId: protocol.ProductionChainID, Nonce: nonce, Fee: "1000"},
			To:   pqAddr, TokenAddress: assetid.FB, Amount: "1",
		}}})
	}
	secpBytes := proto.Size(mkSecpTx(0))
	pqBytes := proto.Size(mkPQTx(0))
	t.Logf("wire tx size: secp256k1=%dB, ML-DSA-65=%dB (ratio=%.1fx)", secpBytes, pqBytes, float64(pqBytes)/float64(secpBytes))

	workers := runtime.GOMAXPROCS(0)
	if workers > 8 {
		workers = 8
	}
	if workers < 1 {
		workers = 1
	}

	profiles := []struct {
		name    string
		pqRatio float64
	}{
		{"100%_secp", 0.0},
		{"80_secp_20_PQ", 0.2},
		{"50_secp_50_PQ", 0.5},
		{"100%_PQ", 1.0},
	}

	for pIdx, p := range profiles {
		t.Run(p.name, func(t *testing.T) {
			                                                                                                                                                                       
			var planPQ []bool
			estBytes := headerReserve
			for i := 0; ; i++ {
				wantPQ := p.pqRatio > 0 && (p.pqRatio >= 1.0 || (i%10) < int(math.Round(p.pqRatio*10)))
				addSz := secpBytes + 4                                     
				if wantPQ {
					addSz = pqBytes + 4
				}
				if estBytes+addSz > blockBudgetBytes {
					break
				}
				planPQ = append(planPQ, wantPQ)
				estBytes += addSz
			}
			evalCount := len(planPQ)
			scaleFactor := 1.0
			if evalCount > 1000 {
				scaleFactor = float64(len(planPQ)) / 1000.0
				evalCount = 1000
			}
			nonceBase := uint64((pIdx + 1) * 100000)
			evalTxs := make([]*pb.AnyTx, evalCount)
			uniqTxIDs := make(map[string]struct{}, evalCount)
			for i := 0; i < evalCount; i++ {
				if planPQ[i] {
					evalTxs[i] = mkPQTx(nonceBase + uint64(i))
				} else {
					evalTxs[i] = mkSecpTx(nonceBase + uint64(i))
				}
				uniqTxIDs[evalTxs[i].GetTxId()] = struct{}{}
			}
			require.Len(t, uniqTxIDs, evalCount, "all benchmark txs must have distinct tx_ids to bypass signature cache")
			if evalCount == len(planPQ) {
				blk := &pb.Block{
					BlockHash: "perf-2mib-block",
					Header: &pb.BlockHeader{
						Height: protocol.ProductionV11ActivationHeight, PrevBlockHash: "parent", Miner: secpAddr, Timestamp: 1765720000,
					},
					Body: evalTxs,
				}
				wireBlockSize := proto.Size(blk)
				require.LessOrEqual(t, wireBlockSize, blockBudgetBytes, "encoded pb.Block must fit within 2 MiB")
			}

			start := time.Now()
			var wg sync.WaitGroup
			chunk := (len(evalTxs) + workers - 1) / workers
			errCh := make(chan error, workers)
			for w := 0; w < workers; w++ {
				s := w * chunk
				if s >= len(evalTxs) {
					break
				}
				e := s + chunk
				if e > len(evalTxs) {
					e = len(evalTxs)
				}
				wg.Add(1)
				go func(slice []*pb.AnyTx) {
					defer wg.Done()
					for _, tx := range slice {
						if err := txverify.VerifyAtHeight(tx, protocol.ProductionChainID, protocol.ProductionV11ActivationHeight); err != nil {
							errCh <- err
							return
						}
					}
				}(evalTxs[s:e])
			}
			wg.Wait()
			close(errCh)
			for err := range errCh {
				require.NoError(t, err)
			}
			elapsed := time.Since(start)
			estFull := time.Duration(float64(elapsed) * scaleFactor)
			perCorePerTx := time.Duration(float64(elapsed) * float64(workers) / float64(evalCount))
			t.Logf("profile=%s 2MiB_txs=%d estBytes=%d workers=%d evalTxs=%d elapsed=%s est2MiB=%s perCorePerTx=%s",
				p.name, len(planPQ), estBytes, workers, len(evalTxs), elapsed, estFull, perCorePerTx)
			if p.pqRatio >= 1.0 {
				require.Less(t, estFull, 15*time.Millisecond, "100% PQ uncached 2 MiB parallel verify exceeded 15ms target")
				require.Less(t, perCorePerTx, 1500*time.Microsecond, "ML-DSA-65 per-core verify latency exceeded 1.5ms/tx")
			} else {
				require.Less(t, estFull, 500*time.Millisecond, "mixed/secp uncached 2 MiB parallel verify exceeded 500ms ceiling")
			}
		})
	}
}

                                                                                                                            
                                                         
                                                                                                  
                                                                                                                                             
                                                                                        
func TestV11OracleScale128MarketsQuietAndSettlementIOBounds(t *testing.T) {
	const (
		numValidators = 100
		numFeeds      = 128
		numMarkets    = 128
	)
	mgr := newOrderExpiryPerfManager(t, "v11-oracle-128")
	seedSV, _ := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(10)
	seedSV.BindExecutionTimestamp(1765720050)

	                                                                
	valAddrs := seedGovPerfMiners(t, seedSV, numValidators)
	gcfg := oracleconsensus.DefaultGlobalConfig(protocol.ProductionChainID)
	gcfg.RoundIntervalBlocks = 6                                                                      
	require.NoError(t, saveOracleGlobalConfig(seedSV, gcfg))
	                                                                            
	mkFeed := func(fid string) {
		raw := mustMarshalProto(t, &pb.OracleFeed{
			FeedId: fid, Version: 1, BaseSymbol: "A", QuoteSymbol: "USD",
			SourceIds: []string{"s1", "s2", "s3"}, MinSources: 3,
			MaxSourceSpreadBps: 300, MaxValidatorDevBps: 200, MaxJumpBps: 1000, JumpConfirmRounds: 2,
			MaxSourceAgeSec: 120, MaxStaleBlocks: 100, Enabled: true,
		})
		seedSV.Set(keys.KeyOracleFeed(fid), raw)
		require.NoError(t, saveOracleFeedState(seedSV, &pb.OracleFeedState{
			FeedId: fid, PriceWad: protocol.OracleWAD.String(), Valid: true, UpdatedHeight: 10, UpdatedRound: 1,
		}))
	}
	for i := 0; i < numFeeds; i++ {
		mkFeed(fmt.Sprintf("FEED_%03d", i))
	}
	                                                                                       
	for i := 0; i < numMarkets; i++ {
		code := fmt.Sprintf("A%03d", i)
		pair := protocol.OraclePerpPair(code)
		fid := fmt.Sprintf("FEED_%03d", 1+(i-2)%(numFeeds-1))
		if i < 2 {
			fid = "FEED_000"
		}
		mkt := &pb.OracleMarket{
			Pair: pair, Version: 1, BaseCode: code, QuoteToken: assetid.ETHDAI,
			FeedId: fid,
			Status: pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE, Schedule: oracleconsensus.Crypto24x7Schedule(),
			MaxLeverage: 10, MmRateBps: 500, OiCap: "100000000000000000000000000",
			InsuranceFloor: "0", InsuranceOiBps: 500,
		}
		require.NoError(t, registerNewOracleMarket(seedSV, mkt, 10, 1765720050))
		require.NoError(t, saveOracleMarketRuntime(seedSV, &pb.OracleMarketRuntimeState{
			Pair: pair, SessionMode: pb.OracleSessionMode_ORACLE_SESSION_NORMAL,
			Protection: pb.OracleProtectionReason_ORACLE_PROTECT_NONE,
			AnchorIndexWad: protocol.OracleWAD.String(), InternalRefWad: protocol.OracleWAD.String(), LastPriceHeight: 10,
		}))
		seedSV.Set(keys.KeySpotLastPrice(pair), protocol.OracleWAD.Bytes())
	}
	commitOrderExpiryRealView(t, mgr, nil, 10, seedSV)

	                                                                                      
	quietSV, quietIO := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
	quietSV.BindExecutionHeight(10)
	quietSV.BindExecutionTimestamp(1765720055)
	for n := 0; n < 1000; n++ {
		k := fmt.Sprintf("v11_noise_%04d", n)
		quietSV.Set(k, []byte{1})
		if n%2 == 0 {
			quietSV.Del(k)
		}
	}
	quietIO.reset()
	changedQ, statsQ, err := processOracleBlockHooks(quietSV, 10, 1765720055, nil, nil)
	require.NoError(t, err)
	require.Empty(t, changedQ)
	require.False(t, statsQ.RoundSettled)
	require.Zero(t, statsQ.MarketsUpdated)
	for _, pfx := range quietIO.prefixes {
		require.NotEqual(t, keys.KeyOracleMarketPrefix(), pfx, "quiet block must NOT scan all oracle markets")
		require.NotEqual(t, keys.KeyOracleFeedPrefix(), pfx, "quiet block must NOT scan all oracle feeds")
		require.NotEqual(t, keys.KeyLivenessMinerPrefix(), pfx, "quiet block must NOT scan liveness miners")
	}
	t.Logf("V=100 F=128 M=128 quiet block: scans=%d gets=%d duration=%s", quietIO.scans, quietIO.gets, statsQ.Duration)

	                                                                                                          
	                                                                                                                    
	settleSV, settleIO := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
	settleSV.BindExecutionHeight(11)
	settleSV.BindExecutionTimestamp(1765720060)
	                                                                                                          
	newP := new(big.Int).Div(new(big.Int).Mul(big.NewInt(105), protocol.OracleWAD), big.NewInt(100))
	for _, va := range valAddrs {
		rep := &pb.OracleReportTx{
			Round: 1,
			Quotes: []*pb.OracleFeedQuote{
				{FeedId: "FEED_000", FeedVersion: 1, PriceWad: newP.String(), SourceCount: 3},
			},
		}
		settleSV.Set(keys.KeyOracleRoundReport(1, va), mustMarshalProto(t, rep))
	}
	settleIO.reset()
	changedS, statsS, err := processOracleBlockHooks(settleSV, 11, 1765720060, nil, nil)
	require.NoError(t, err)
	require.True(t, statsS.RoundSettled)
	require.Equal(t, numValidators, statsS.ReportsScanned)
	require.Equal(t, numFeeds, statsS.FeedsEvaluated)
	                                                                                                          
	for _, pfx := range settleIO.prefixes {
		require.NotEqual(t, keys.KeyOracleMarketPrefix(), pfx, "settlement must NOT full-scan KeyOracleMarketPrefix")
	}
	require.Equal(t, 2, statsS.MarketsUpdated, "only the 2 markets subscribed to FEED_000 should update out of 128")
	require.Len(t, changedS, 2)
	require.True(t, changedS[protocol.OraclePerpPair("A000")])
	require.True(t, changedS[protocol.OraclePerpPair("A001")])
	t.Logf("V=100 F=128 M=128 settlement block: reports=%d feeds=%d marketsUpd=%d scans=%d duration=%s",
		statsS.ReportsScanned, statsS.FeedsEvaluated, statsS.MarketsUpdated, settleIO.scans, statsS.Duration)

	                                                                                               
	oiSV, oiIO := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
	oiSV.BindExecutionHeight(13)
	trader := "0x0000000000000000000000000000000000000abc"
	giveBalance(t, oiSV, trader, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(10000), protocol.OracleWAD))
	oiIO.reset()
	_, rc, err := (&FutureOrderTxHandler{}).DryRun(&pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{TxId: "oi-check-1", FromAddress: trader, ExecutedHeight: 13, ChainId: protocol.Local20ChainID},
		Pair: protocol.OraclePerpPair("A000"), Side: int32(future.Long), Quantity: "100000000", Price: protocol.OracleWAD.String(), Leverage: 5,
	}}}, oiSV)
	require.NoError(t, err)
	require.Equal(t, "SUCCEED", rc.Status, rc.Error)
	for _, pfx := range oiIO.prefixes {
		require.NotEqual(t, keys.KeyFuturePairPositionPrefix(protocol.OraclePerpPair("A000")), pfx, "OI cap check must be O(1), never scan positions")
	}
}

func TestV11DisabledFeedCloseScheduleIOBounds(t *testing.T) {
	const closeTs = int64(1765832400)                    
	for _, n := range []int{31, 32, 33, 128} {
		t.Run(fmt.Sprintf("markets=%d", n), func(t *testing.T) {
			mgr := newOrderExpiryPerfManager(t, "v11-disabled-close")
			seed, _ := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
			schedule := oracleconsensus.USEquityMarketSchedule(nil)
			for i := 0; i < n; i++ {
				fid := fmt.Sprintf("FEED_%03d", i)
				pair := protocol.OraclePerpPair(fmt.Sprintf("A%03d", i))
				seed.Set(keys.KeyOracleFeed(fid), mustMarshalProto(t, &pb.OracleFeed{FeedId: fid, Version: 2, Enabled: false}))
				require.NoError(t, saveOracleMarket(seed, &pb.OracleMarket{
					Pair: pair, FeedId: fid, Status: pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE, Schedule: schedule,
				}))
				require.NoError(t, saveOracleMarketRuntime(seed, &pb.OracleMarketRuntimeState{
					Pair: pair, Protection: pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE,
					AnchorIndexWad: protocol.OracleWAD.String(), InternalRefWad: protocol.OracleWAD.String(),
					LastPriceHeight: 21, NextScheduleCheckTs: closeTs,
				}))
				syncOracleMarketScheduleDue(seed, pair, 0, closeTs)
			}
			commitOrderExpiryRealView(t, mgr, nil, 23, seed)
			sv, io := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
			sv.BindExecutionHeight(24)
			for i := 0; i < 1000; i++ {
				k := fmt.Sprintf("v11_noise_%04d", i)
				sv.Set(k, []byte{1})
				if i%2 == 0 {
					sv.Del(k)
				}
			}
			io.reset()
			changed, stats, err := processOracleBlockHooks(sv, 24, closeTs, nil, nil)
			require.NoError(t, err)
			t.Logf("due=%d updated=%d books=%d scans=%d gets=%d duration=%s", stats.ScheduleDueMarkets,
				stats.MarketsUpdated, stats.ClosedBookRefreshed, io.scans, io.gets, stats.Duration)
			require.Empty(t, changed)
			require.Equal(t, n, stats.ScheduleDueMarkets)
			require.Equal(t, n, stats.MarketsUpdated)
			require.Zero(t, stats.ClosedBookRefreshed)
			require.LessOrEqual(t, io.scans, 2+n/32)                                                     
			require.LessOrEqual(t, io.gets, 1+4*n)                                              
		})
	}
}

                                                                                                         
                                                                                                                                            
func TestV11SessionExpiryMonotonicCursorPaginationBounds(t *testing.T) {
	page := protocol.SessionExpiryScanPage
	owner := "0x0000000000000000000000000000000000000777"
	sessKey, _ := newSecpKey(t)
	sessPub := crypto.CompressPubkey(&sessKey.PublicKey)

	for _, n := range []int{page - 1, page, page + 1, page * 3} {
		t.Run(fmt.Sprintf("N=%d", n), func(t *testing.T) {
			mgr := newOrderExpiryPerfManager(t, fmt.Sprintf("v11-sess-exp-%d", n))
			seedSV, _ := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
			seedSV.BindExecutionHeight(10)
			seedSV.Set(keys.KeyAccount(owner), mustMarshalProto(t, &pb.Account{Address: owner}))
			perSessFB := big.NewInt(10_000)
			for i := 0; i < n; i++ {
				sid := fmt.Sprintf("%032x", i+1)
				saddr := protocol.SessionAddressFromID(sid)
				rec := &pb.SessionRecord{
					SessionId: sid, SessionAddress: saddr, Owner: owner,
					SessionAlgo: pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX, SessionPublicKey: sessPub,
					AllowedPairs: []string{protocol.OraclePerpPair("BTC")}, MaxLeverage: 5,
					CreateHeight: 10, ExpiresAtHeight: 20, Status: pb.SessionStatus_SESSION_STATUS_ACTIVE,
				}
				require.NoError(t, saveSessionRecord(seedSV, rec))
				seedSV.Set(keys.KeyOwnerSession(owner, sid), []byte{1})
				seedSV.Set(keys.KeySessionExpiry(20, sid), []byte{1})
				SetBalance(seedSV, saddr, assetid.FB, &pb.TokenBalance{Balance: perSessFB.String()})
			}
			                                                                                        
			commitOrderExpiryRealView(t, mgr, nil, 10, seedSV)

			sv, io := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
			sv.BindExecutionHeight(20)
			                                                                              
			sv.Del(keys.KeySessionExpiry(20, fmt.Sprintf("%032x", 999999)))
			io.reset()

			stats, err := processSessionBlockHooks(sv, 20, nil)
			require.NoError(t, err)
			require.Equal(t, n, stats.ExpiredCount)
			require.Equal(t, n, stats.DeletedCount)

			                                                                                           
			wantPages := n/page + 1
			require.Equal(t, wantPages, stats.ExpiryScanPage, "N=%d pages=%d want %d", n, stats.ExpiryScanPage, wantPages)

			                                                                                                       
			wantBatches := (n + page - 1) / page
			require.GreaterOrEqual(t, io.batches, wantBatches, "session expiry must batch-prefetch SessionRecord via GetMany")
			require.GreaterOrEqual(t, io.batchKeys, n, "session expiry batch prefetch must cover all due sessions")
			require.Greater(t, stats.Duration, time.Duration(0), "session hook named return Duration must be non-zero")
			wantOwnerFB := new(big.Int).Mul(big.NewInt(int64(n)), perSessFB)
			gotOwnerFB, _ := parseBalanceStrict("ownerFB", GetBalance(sv, owner, assetid.FB).Balance)
			require.Equal(t, wantOwnerFB.String(), gotOwnerFB.String())
			t.Logf("N=%d session expiry: pages=%d (want=%d) batches=%d batchKeys=%d gets=%d scans=%d duration=%s",
				n, stats.ExpiryScanPage, wantPages, io.batches, io.batchKeys, io.gets, io.scans, stats.Duration)
		})
	}
}

                                                                                                                                                    
                                             
func TestV11BuybackPeriodicIOCBoundedMakersPerformance(t *testing.T) {
	mgr := newOrderExpiryPerfManager(t, "v11-buyback-ioc-200")
	seedSV, _ := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(10)

	fbDaiPair := utils.GeneratePairKey(assetid.FB, assetid.ETHDAI)
	price := new(big.Int).Mul(big.NewInt(2), protocol.OracleWAD)
	seedSV.Set(keys.KeyToken(assetid.FB), mustMarshalProto(t, &pb.Token{
		Address: assetid.FB, TotalSupply: "1000000000000000", Type: pb.TokenType_TOKEN_NATIVE,
	}))
	seedSV.Set(keys.KeyToken(assetid.ETHDAI), mustMarshalProto(t, &pb.Token{
		Address: assetid.ETHDAI, TotalSupply: "100000000000000000000000000", Type: pb.TokenType_TOKEN_BRIDGED,
	}))
	encSpot, err := protocol.EncodeMarketIdentity(assetid.FB, assetid.ETHDAI)
	require.NoError(t, err)
	seedSV.Set(keys.KeySpotMarketConfig(fbDaiPair), encSpot)
	ensureBuybackPoolAccount(seedSV)
	SetBalance(seedSV, protocol.BuybackPoolAccount, assetid.ETHDAI, &pb.TokenBalance{
		Balance: new(big.Int).Mul(big.NewInt(10000), protocol.OracleWAD).String(),
	})
	bcfg := &pb.BuybackConfig{
		Enabled: true, IntervalBlocks: 10,
		MaxQuotePerExec: new(big.Int).Mul(big.NewInt(5000), protocol.OracleWAD).String(),
		MinQuotePerExec: new(big.Int).Mul(big.NewInt(10), protocol.OracleWAD).String(),
		MaxSlippageBps: 500, EmaWindowBlocks: 10, EmaSampleClampBps: 500,
		MinAnchorVolDai: "1", MinAnchorSamples: 2, MaxMakersPerExec: 64,
	}
	require.NoError(t, saveBuybackConfig(seedSV, bcfg))
	require.NoError(t, saveBuybackState(seedSV, &pb.BuybackState{
		SpotRefEmaWad: price.String(), LastAnchorHeight: 19, AnchorSampleCount: 3,
		TotalDaiSpent: "0", TotalFbBurnedBuyback: "0", TotalFbBurnedRent: "0", TotalDaiFromFuture: "0", TotalDaiFromRent: "0",
	}))

	                                                                                                                                         
	                                                                                                                                   
	orderH := &OrderTxHandler{}
	for i := 0; i < 200; i++ {
		maker := fmt.Sprintf("0x%040x", i+100)
		seedSV.Set(keys.KeyAccount(maker), mustMarshalProto(t, &pb.Account{Address: maker}))
		SetBalance(seedSV, maker, assetid.FB, &pb.TokenBalance{Balance: "2000000000"})
		_, rc, dErr := orderH.DryRun(&pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
			Base: &pb.BaseMessage{TxId: fmt.Sprintf("ask-%03d", i), FromAddress: maker, ExecutedHeight: 10, ChainId: protocol.Local20ChainID},
			BaseToken: assetid.FB, QuoteToken: assetid.ETHDAI, Op: pb.OrderOp_ADD, Side: pb.OrderSide_SELL,
			Amount: "100000000", Price: price.String(),
		}}}, seedSV)
		require.NoError(t, dErr)
		require.Equal(t, "SUCCEED", rc.Status, rc.Error)
	}
	commitOrderExpiryRealView(t, mgr, nil, 10, seedSV)

	sv, io := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
	sv.BindExecutionHeight(20)
	io.reset()
	var spotFees spotFeeTotals
	stats, err := processBuybackBlockHooks(sv, 20, true, nil, &spotFees)
	require.NoError(t, err)
	if !stats.Executed {
		recRaw, ok, _ := sv.Get(keys.KeyBuybackRecord(20, 0))
		var rec pb.BuybackRecord
		if ok {
			_ = proto.Unmarshal(recRaw, &rec)
		}
		t.Fatalf("expected buyback executed, got stats=%+v rec=%+v", stats, &rec)
	}

	                                                                                                          
	remAsks, err := sv.Scan(keys.KeyOrderPriceIndexPrefix(fbDaiPair, pb.OrderSide_SELL, false))
	require.NoError(t, err)
	require.Len(t, remAsks, 200-64, "buyback IOC must cap maker fills strictly at MaxMakersPerExec=64")
	remBids, err := sv.Scan(keys.KeyOrderPriceIndexPrefix(fbDaiPair, pb.OrderSide_BUY, false))
	require.NoError(t, err)
	require.Empty(t, remBids, "buyback IOC must leave zero resting buy orders")
	t.Logf("200-maker orderbook buyback IOC (capped 64): fbBurned=%s daiSpent=%s scans=%d duration=%s",
		stats.FBBurned, stats.DAISpent, io.scans, stats.Duration)
}

                                                                                                                   
                                                                                                                                                          
func TestV11HookNamedReturnDurationNonZero(t *testing.T) {
	slowSV := func() *overlayStateView {
		slept := false
		sv := NewStateView(func(string) ([]byte, error) {
			if !slept {
				slept = true
				time.Sleep(2 * time.Millisecond)
			}
			return nil, nil
		}, func(string) (map[string][]byte, error) {
			if !slept {
				slept = true
				time.Sleep(2 * time.Millisecond)
			}
			return nil, nil
		}).(*overlayStateView)
		sv.BindNetworkChainID(protocol.Local20ChainID)
		return sv
	}

	_, oStats, err := processOracleBlockHooks(slowSV(), 10, 1765720050, nil, nil)
	require.NoError(t, err)
	require.GreaterOrEqual(t, oStats.Duration, time.Millisecond, "processOracleBlockHooks Duration must be populated via named return")

	sStats, err := processSessionBlockHooks(slowSV(), 10, nil)
	require.NoError(t, err)
	require.GreaterOrEqual(t, sStats.Duration, time.Millisecond, "processSessionBlockHooks Duration must be populated via named return")

	var spotFees spotFeeTotals
	bStats, err := processBuybackBlockHooks(slowSV(), 10, true, nil, &spotFees)
	require.NoError(t, err)
	require.GreaterOrEqual(t, bStats.Duration, time.Millisecond, "processBuybackBlockHooks Duration must be populated via named return")

	rStats, err := processRentRecycleSweepToBuyback(slowSV(), 10, "rent_sweep")
	require.NoError(t, err)
	require.GreaterOrEqual(t, rStats.Duration, time.Millisecond, "processRentRecycleSweepToBuyback Duration must be populated via named return")
}

                                                            
                                                                                                                                                                          
                                                                                                                  
                                                                                                                                
                                                                                                                   
func TestV11OracleUnlimitedOpenOiCapAndSafeMonotonic(t *testing.T) {
	base := oracleconsensus.PresetUSEquityMarketTemplate("AAPL", 10, nil)
	                                                 
	for _, tc := range []struct {
		name   string
		curCap string
		newCap string
		wantOK bool
	}{
		{"finite_lower", "1000", "500", true},
		{"finite_equal", "1000", "1000", true},
		{"finite_raise", "1000", "1001", false},
		{"finite_to_empty", "1000", "", false},
		{"finite_to_zero", "1000", "0", false},
		{"empty_to_finite", "", "1000", true},
		{"zero_to_finite", "0", "1000", true},
		{"empty_to_zero", "", "0", true},
		{"zero_to_empty", "0", "", true},
	} {
		cur := proto.Clone(base).(*pb.OracleMarket)
		cur.OiCap = tc.curCap
		next := proto.Clone(base).(*pb.OracleMarket)
		next.OiCap = tc.newCap
		require.NoError(t, oracleconsensus.ValidateOracleMarket(next), tc.name)
		err := validateOracleMarketSafeUpdate(cur, next)
		if tc.wantOK {
			require.NoError(t, err, tc.name)
		} else {
			require.Error(t, err, tc.name)
		}
	}

	                                                                                                                    
	mgr := newOrderExpiryPerfManager(t, "v11-oracle-unlimited-oi")
	seedSV, _ := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(10)
	pair := protocol.OraclePerpPair("TEST")
	mkt := &pb.OracleMarket{
		Pair: pair, Version: 1, BaseCode: "TEST", QuoteToken: assetid.ETHDAI, FeedId: "USEQ_TEST_USD",
		Status: pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE, Schedule: oracleconsensus.USEquityMarketSchedule(nil),
		MaxLeverage: 10, MmRateBps: 500, OiCap: "", InsuranceFloor: "0", InsuranceOiBps: 500,
	}
	require.NoError(t, oracleconsensus.ValidateOracleMarket(mkt))
	require.NoError(t, registerNewOracleMarket(seedSV, mkt, 10, 1765720050))
	require.NoError(t, saveOracleMarketRuntime(seedSV, &pb.OracleMarketRuntimeState{
		Pair: pair, SessionMode: pb.OracleSessionMode_ORACLE_SESSION_NORMAL,
		Protection: pb.OracleProtectionReason_ORACLE_PROTECT_NONE,
		AnchorIndexWad: protocol.OracleWAD.String(), InternalRefWad: protocol.OracleWAD.String(), LastPriceHeight: 10,
	}))
	seedSV.Set(keys.KeySpotLastPrice(pair), protocol.OracleWAD.Bytes())
	trader := "0x0000000000000000000000000000000000000def"
	giveBalance(t, seedSV, trader, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(10_000_000), protocol.OracleWAD))
	commitOrderExpiryRealView(t, mgr, nil, 10, seedSV)

	openSVWithTrace := func(capVal string, mode pb.OracleSessionMode) (StateView, map[string]int, []string) {
		reads := map[string]int{}
		var scans []string
		sv := NewStateView(func(k string) ([]byte, error) {
			reads[k]++
			return mgr.Get(k)
		}, func(p string) (map[string][]byte, error) {
			scans = append(scans, p)
			return mgr.Scan(p)
		}).(*overlayStateView)
		sv.BindNetworkChainID(protocol.Local20ChainID)
		sv.BindExecutionHeight(13)
		cur := proto.Clone(mkt).(*pb.OracleMarket)
		cur.OiCap = capVal
		sv.Set(keys.KeyOracleMarket(pair), mustMarshalProto(t, cur))
		require.NoError(t, saveOracleMarketRuntime(sv, &pb.OracleMarketRuntimeState{
			Pair: pair, SessionMode: mode,
			Protection: pb.OracleProtectionReason_ORACLE_PROTECT_NONE,
			AnchorIndexWad: protocol.OracleWAD.String(), InternalRefWad: protocol.OracleWAD.String(), LastPriceHeight: 13,
		}))
		return sv, reads, scans
	}
	mkOrder := func(id, qty string, lev uint64) *pb.AnyTx {
		return &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{TxId: id, FromAddress: trader, ExecutedHeight: 13, ChainId: protocol.Local20ChainID},
			Pair: pair, Side: int32(future.Long), Quantity: qty, Price: protocol.OracleWAD.String(), Leverage: lev,
		}}}
	}
	                                                                      
	bigQty := "100000000000000"
	for _, capVal := range []string{"", "0"} {
		sv, reads, scans := openSVWithTrace(capVal, pb.OracleSessionMode_ORACLE_SESSION_NORMAL)
		_, rc, err := (&FutureOrderTxHandler{}).DryRun(mkOrder("open-ok-"+capVal, bigQty, 10), sv)
		require.NoError(t, err)
		require.Equal(t, "SUCCEED", rc.Status, "cap=%q err=%s", capVal, rc.Error)
		require.Zero(t, reads[keys.KeyFutureMarketOI(pair)], "unlimited open OI must skip KeyFutureMarketOI read")
		require.NotContains(t, scans, keys.KeyFuturePairPositionPrefix(pair))
		                        
		_, rcLev, _ := (&FutureOrderTxHandler{}).DryRun(mkOrder("open-lev-"+capVal, "100000000", 11), sv)
		require.Equal(t, "FAILED", rcLev.Status)
		require.Contains(t, rcLev.Error, "leverage")
	}

	                                                                                 
	closedSV, _, _ := openSVWithTrace("", pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED)
	_, rcClosedLev, _ := (&FutureOrderTxHandler{}).DryRun(mkOrder("closed-lev", "100000000", 6), closedSV)
	require.Equal(t, "FAILED", rcClosedLev.Status)
	require.Contains(t, rcClosedLev.Error, "leverage")
	_, rcClosedOI, _ := (&FutureOrderTxHandler{}).DryRun(mkOrder("closed-oi", bigQty, 5), closedSV)
	require.Equal(t, "FAILED", rcClosedOI.Status)
	require.Contains(t, rcClosedOI.Error, "open interest cap")
}
