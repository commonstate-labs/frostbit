package reporter_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"dex/assetid"
	"dex/db"
	"dex/future"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/oracle/fetch"
	"dex/oracle/reporter"
	"dex/oracle/wasm"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/utils"
	"dex/vm"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

                                                                                              
                                                                                                                            
                                                                                                                          
                                                                                                                              
                                                                                                                                       
                                                                                                                    
func TestP0ReporterWasmVMContinuousBlocksAutoOpen(t *testing.T) {
	ctx := context.Background()
	sb := wasm.NewSandbox(ctx)
	defer func() { _ = sb.Close(ctx) }()

	                                                                                      
	mkSrv := func(body string) (*httptest.Server, string) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		u, _ := url.Parse(srv.URL)
		return srv, u.Hostname()
	}
	nowBase := int64(1765720000)
	s1, h1 := mkSrv(`{"price":"95000.00"}`)
	defer s1.Close()
	s2, h2 := mkSrv(fmt.Sprintf(`{"data":[{"last":"95010.00","ts":"%d000"}]}`, nowBase+10))
	defer s2.Close()
	s3, h3 := mkSrv(fmt.Sprintf(`{"data":{"price":"95020.00","time":%d000}}`, nowBase+10))
	defer s3.Close()

	                                                                                                                                     
	v1KM := utils.NewKeyManager()
	require.NoError(t, v1KM.InitKey(strings.Repeat("0", 63)+"1"))
	v1Addr := v1KM.GetAddress()
	v2KM := utils.NewKeyManager()
	require.NoError(t, v2KM.InitKey(strings.Repeat("0", 63)+"2"))
	v2Addr := v2KM.GetAddress()
	v3PQPriv, _, _, v3PQAddr, err := utils.GenerateMLDSA65Key()
	require.NoError(t, err)

	makerKM := utils.NewKeyManager()
	require.NoError(t, makerKM.InitKey(strings.Repeat("0", 63)+"3"))
	makerAddr := makerKM.GetAddress()
	takerKM := utils.NewKeyManager()
	require.NoError(t, takerKM.InitKey(strings.Repeat("0", 63)+"4"))
	takerAddr := takerKM.GetAddress()

	proposer := "0x0000000000000000000000000000000000000f01"
	oneWad := protocol.OracleWAD

	mgr, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("p0-e2e", 0))
	require.NoError(t, err)
	defer mgr.Close()
	mgr.InitWriteQueue(256, 256)

	                                             
	initOps := make([]interface{}, 0, 32)
	addOp := func(k string, v []byte) {
		initOps = append(initOps, &vm.WriteOp{Key: k, Value: v, Category: "seed"})
	}
	mustM := func(m proto.Message) []byte {
		b, mErr := proto.Marshal(m)
		require.NoError(t, mErr)
		return b
	}
	addOp(keys.KeyToken(assetid.FB), mustM(&pb.Token{Address: assetid.FB, TotalSupply: "1000000000000000", Type: pb.TokenType_TOKEN_NATIVE}))
	addOp(keys.KeyToken(assetid.ETHDAI), mustM(&pb.Token{Address: assetid.ETHDAI, TotalSupply: new(big.Int).Mul(big.NewInt(10_000_000), oneWad).String(), Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: "eth", NativeContract: "0x6b175474e89094c44da98b954eedeac495271d0f"}))
	addOp(keys.KeyTokenMetadataUpgradeReceipt(), []byte(protocol.TokenMetadataReceiptValue(protocol.Local20ChainID)))
	addOp(keys.KeyAccount(proposer), mustM(&pb.Account{Address: proposer}))
	addOp(keys.KeyBalance(proposer, assetid.FB), mustM(&pb.TokenBalanceRecord{Balance: &pb.TokenBalance{Balance: "750000000000000"}}))
	addOp(keys.KeyBalance(proposer, assetid.ETHDAI), mustM(&pb.TokenBalanceRecord{Balance: &pb.TokenBalance{Balance: new(big.Int).Mul(big.NewInt(9_000_000), oneWad).String()}}))
	for i, addr := range []string{v1Addr, v2Addr, v3PQAddr} {
		addOp(keys.KeyAccount(addr), mustM(&pb.Account{Address: addr, Index: uint64(i + 1), IsMiner: true}))
		addOp(keys.KeyBalance(addr, assetid.FB), mustM(&pb.TokenBalanceRecord{Balance: &pb.TokenBalance{Balance: "50000000000000"}}))
		mRaw, _ := json.Marshal(&liveness.MinerInfo{Index: uint32(i + 1), Address: addr, State: liveness.StateActive, Stake: 320_000_000_000, MaturedStake: 320_000_000_000})
		addOp(keys.KeyLivenessMiner(uint32(i+1)), mRaw)
	}
	for _, addr := range []string{makerAddr, takerAddr} {
		addOp(keys.KeyAccount(addr), mustM(&pb.Account{Address: addr}))
		addOp(keys.KeyBalance(addr, assetid.FB), mustM(&pb.TokenBalanceRecord{Balance: &pb.TokenBalance{Balance: "50000000000000"}}))
		addOp(keys.KeyBalance(addr, assetid.ETHDAI), mustM(&pb.TokenBalanceRecord{Balance: &pb.TokenBalance{Balance: new(big.Int).Mul(big.NewInt(500_000), oneWad).String()}}))
	}
	_, err = mgr.SyncStateUpdates(0, initOps)
	require.NoError(t, err)
	require.NoError(t, mgr.ForceFlush())

	reg := vm.NewHandlerRegistry()
	require.NoError(t, vm.RegisterDefaultHandlers(reg))
	exec := vm.NewExecutor(mgr, reg, nil)
	exec.SetNetworkChainID(protocol.Local20ChainID)
	exec.SetExplorerObserver(false)

	parent := "genesis"
	curHeight := uint64(0)
	commitBlock := func(h uint64, ts int64, txs ...*pb.AnyTx) map[string]*vm.Receipt {
		for _, tx := range txs {
			require.NoError(t, txverify.VerifyAtHeight(tx, protocol.Local20ChainID, h))
		}
		blk := &pb.Block{
			BlockHash: fmt.Sprintf("blk-%d", h),
			Header: &pb.BlockHeader{
				Height: h, PrevBlockHash: parent, Miner: proposer, Timestamp: ts, StateRoot: mgr.GetStateFingerprint(),
			},
			Body: txs,
		}
		require.NoError(t, exec.CommitFinalizedBlock(blk))
		parent = blk.BlockHash
		curHeight = h
		return exec.TakeCommittedReceipts(blk.BlockHash)
	}

	                            
	commitBlock(1, nowBase+5)
	commitBlock(2, nowBase+10)

	                                                                                                                  
	modRaw, err := mgr.Get(keys.KeyOracleModule(protocol.OracleBuiltinModuleJSONQuoteV1))
	require.NoError(t, err)
	var mod pb.OracleModule
	require.NoError(t, proto.Unmarshal(modRaw, &mod))

	mockSources := []*pb.OracleSource{
		{SourceId: "mock_bn", CanonicalUpstreamId: "binance", ModuleId: mod.ModuleId, AllowedHosts: []string{h1}, Endpoints: []*pb.OracleSourceEndpoint{{RegionTag: "global", UrlTemplate: s1.URL}}, ParseSpec: []byte("price=price"), Enabled: true},
		{SourceId: "mock_okx", CanonicalUpstreamId: "okx", ModuleId: mod.ModuleId, AllowedHosts: []string{h2}, Endpoints: []*pb.OracleSourceEndpoint{{RegionTag: "global", UrlTemplate: s2.URL}}, ParseSpec: []byte("price=data.0.last;ts=data.0.ts;ts_scale=ms"), Enabled: true},
		{SourceId: "mock_kc", CanonicalUpstreamId: "kucoin", ModuleId: mod.ModuleId, AllowedHosts: []string{h3}, Endpoints: []*pb.OracleSourceEndpoint{{RegionTag: "global", UrlTemplate: s3.URL}}, ParseSpec: []byte("price=data.price;ts=data.time;ts_scale=ms"), Enabled: true},
	}
	btcFeedID := protocol.OracleCryptoFeedID("BTC")
	btcFeed := &pb.OracleFeed{
		FeedId: btcFeedID, Version: 1, AssetClass: pb.OracleAssetClass_ORACLE_ASSET_CRYPTO,
		BaseSymbol: "BTC", QuoteSymbol: "USDT",
		SourceIds: []string{"mock_bn", "mock_okx", "mock_kc"}, MinSources: 3,
		MaxSourceSpreadBps: 300, MaxValidatorDevBps: 200, MaxJumpBps: 1000, JumpConfirmRounds: 2,
		MaxSourceAgeSec: 120, MaxStaleBlocks: 20, Enabled: true,
	}
	patchOps := []interface{}{&vm.WriteOp{Key: keys.KeyOracleFeed(btcFeedID), Value: mustM(btcFeed), Category: "oracle"}}
	for _, s := range mockSources {
		patchOps = append(patchOps, &vm.WriteOp{Key: keys.KeyOracleSource(s.SourceId), Value: mustM(s), Category: "oracle"})
	}
	_, err = mgr.SyncStateUpdates(2, patchOps)
	require.NoError(t, err)
	require.NoError(t, mgr.ForceFlush())

	                                                                 
	pqSigner, err := reporter.NewMLDSA65Signer(v3PQPriv)
	require.NoError(t, err)
	signers := []reporter.TxSigner{
		reporter.NewSecp256k1Signer(v1Addr, v1KM),
		reporter.NewSecp256k1Signer(v2Addr, v2KM),
		pqSigner,
	}
	var mempool []*pb.AnyTx
	reps := make([]*reporter.Reporter, 0, len(signers))
	for _, sg := range signers {
		r, rErr := reporter.NewReporter(reporter.Config{
			Signer:  sg,
			Fetcher: fetch.NewFetcher(fetch.Config{AllowInsecureTestEndpoints: true}),
			Sandbox: sb,
			NowFunc: func() time.Time { return time.Unix(nowBase+10, 0) },
			SnapshotProvider: func(_ context.Context) (*reporter.RegistrySnapshot, error) {
				metaRaw, mErr := mgr.Get(keys.KeyOracleMeta())
				if mErr != nil {
					return nil, mErr
				}
				var gcfg pb.OracleGlobalConfig
				require.NoError(t, proto.Unmarshal(metaRaw, &gcfg))
				srcs := map[string]*pb.OracleSource{}
				for _, s := range mockSources {
					srcs[s.SourceId] = s
				}
				return &reporter.RegistrySnapshot{
					ChainID:      protocol.Local20ChainID,
					Height:       curHeight,
					BlockTsSec:   nowBase + 10,
					GlobalConfig: &gcfg,
					Modules:      map[string]*pb.OracleModule{mod.ModuleId: &mod},
					Sources:      srcs,
					Feeds:        []*pb.OracleFeed{btcFeed},
				}, nil
			},
			TxSubmitter: func(_ context.Context, tx *pb.AnyTx) error {
				mempool = append(mempool, tx)
				return nil
			},
		})
		require.NoError(t, rErr)
		reps = append(reps, r)
	}

	pollReporters := func() []*pb.AnyTx {
		mempool = nil
		for _, r := range reps {
			_, runErr := r.RunOnce(ctx)
			require.NoError(t, runErr)
		}
		out := append([]*pb.AnyTx(nil), mempool...)
		mempool = nil
		return out
	}

	btcPair := protocol.OraclePerpPair("BTC")
	wantPrice := new(big.Int).Mul(big.NewInt(95010), oneWad).String()

	                                                                                                                        
	for h := uint64(3); h <= 9; h++ {
		txs := pollReporters()
		rcs := commitBlock(h, nowBase+int64(h*5), txs...)
		for _, tx := range txs {
			require.Equal(t, "SUCCEED", rcs[tx.GetTxId()].Status, "height=%d err=%s", h, rcs[tx.GetTxId()].Error)
			require.Equal(t, "0", rcs[tx.GetTxId()].Fee, "oracle reporter fee must be refunded on succeed")
		}
		if h == 3 {
			                                                                                              
			stRaw, gErr := mgr.Get(keys.KeyOracleFeedState(btcFeedID))
			require.NoError(t, gErr)
			var st pb.OracleFeedState
			require.NoError(t, proto.Unmarshal(stRaw, &st))
			require.True(t, st.Valid, "BTC feed MUST be valid immediately after H=3 settlement")
			require.Equal(t, uint64(3), st.UpdatedHeight)
			require.Equal(t, wantPrice, st.PriceWad)

			rtRaw, gErr := mgr.Get(keys.KeyOracleMarketRuntime(btcPair))
			require.NoError(t, gErr)
			var rt pb.OracleMarketRuntimeState
			require.NoError(t, proto.Unmarshal(rtRaw, &rt))
			require.Equal(t, pb.OracleProtectionReason_ORACLE_PROTECT_NONE, rt.Protection, "BTC market MUST leave COLD_START at H=3")
		}
	}

	                                                                                                               
	stRaw9, err := mgr.Get(keys.KeyOracleFeedState(btcFeedID))
	require.NoError(t, err)
	var st9 pb.OracleFeedState
	require.NoError(t, proto.Unmarshal(stRaw9, &st9))
	require.True(t, st9.Valid)
	require.Equal(t, uint64(9), st9.UpdatedHeight)
	require.Equal(t, uint64(4), st9.UpdatedRound)

	sellTx := &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: 0, Fee: "1000"},
		Pair: btcPair, Side: int32(future.Short), Quantity: "100000000", Price: wantPrice, Leverage: 10,
	}}}
	_, err = txverify.SignWithKeyManager(sellTx, makerKM)
	require.NoError(t, err)
	buyTx := &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: takerAddr, ChainId: protocol.Local20ChainID, Nonce: 0, Fee: "1000"},
		Pair: btcPair, Side: int32(future.Long), Quantity: "100000000", Price: wantPrice, Leverage: 10,
	}}}
	_, err = txverify.SignWithKeyManager(buyTx, takerKM)
	require.NoError(t, err)

	rcs10 := commitBlock(10, nowBase+50, sellTx, buyTx)
	require.Equal(t, "SUCCEED", rcs10[sellTx.GetTxId()].Status, rcs10[sellTx.GetTxId()].Error)
	require.Equal(t, "SUCCEED", rcs10[buyTx.GetTxId()].Status, rcs10[buyTx.GetTxId()].Error)
}
