package vm

import (
	"crypto/ecdsa"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"strconv"
	"testing"
	"time"

	"dex/assetid"
	"dex/buyback"
	"dex/config"
	"dex/db"
	"dex/formal/itftrace"
	"dex/future"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	oracleconsensus "dex/oracle/consensus"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
	"dex/txverify"
	"dex/utils"

	"github.com/ethereum/go-ethereum/crypto"
	"google.golang.org/protobuf/proto"
)

const formalV11OracleBuybackITFEnv = "DEX_FORMAL_ITF_ORACLE_BUYBACK_V11"

                                                                   

type formalV11Env struct {
	t        *testing.T
	chainID  uint64
	mgr      *db.Manager
	exec     *Executor
	height   uint64
	parent   string
	proposer string
	nonces   map[string]uint64
}

func newFormalV11Env(t *testing.T, name string, chainID uint64, seedFn func(sv StateView, proposer string)) *formalV11Env {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1                                   
	cfg.Database.StateDB.CheckpointEvery = 1_000_000
	mgr, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger(name, 0), cfg)
	if err != nil {
		t.Fatalf("new db manager: %v", err)
	}
	t.Cleanup(func() { mgr.Close() })
	mgr.InitWriteQueue(512, time.Hour)

	reg := NewHandlerRegistry()
	if err := RegisterDefaultHandlers(reg); err != nil {
		t.Fatalf("register handlers: %v", err)
	}
	exec := NewExecutor(mgr, reg, nil)
	exec.SetNetworkChainID(chainID)
	exec.SetExplorerObserver(false)

	proposer := "0x0000000000000000000000000000000000000f11"
	sv := NewStateView(mgr.Get, mgr.Scan)
	sv.(*overlayStateView).BindNetworkChainID(chainID)

	initFB := new(big.Int).Mul(big.NewInt(10_000_000), big.NewInt(1e8))
	initDAI := new(big.Int).Mul(big.NewInt(100_000_000), protocol.OracleWAD)

	sv.Set(keys.KeyToken(assetid.FB), mustMarshalProto(t, &pb.Token{
		Address: assetid.FB, TotalSupply: initFB.String(), Owner: "0x0", Type: pb.TokenType_TOKEN_NATIVE,
	}))
	sv.Set(keys.KeyToken(assetid.ETHDAI), mustMarshalProto(t, &pb.Token{
		Address: assetid.ETHDAI, TotalSupply: initDAI.String(), Owner: "0x0",
		Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: "eth", NativeContract: "0x6b175474e89094c44da98b954eedeac495271d0f",
	}))
	if rcpt := protocol.TokenMetadataReceiptValue(chainID); rcpt != "" {
		sv.Set(keys.KeyTokenMetadataUpgradeReceipt(), []byte(rcpt))
	}
	sv.Set(keys.KeyAccount(proposer), mustMarshalProto(t, &pb.Account{Address: proposer}))
	rent.MarkOwnerInitialized(sv, proposer)
	SetBalance(sv, proposer, assetid.FB, &pb.TokenBalance{Balance: initFB.String()})
	SetBalance(sv, proposer, assetid.ETHDAI, &pb.TokenBalance{Balance: initDAI.String()})

	if seedFn != nil {
		seedFn(sv, proposer)
	}
	diff := sv.Diff()
	if _, err := mgr.SyncStateUpdates(0, writeOpsAsInterfaces(diff)); err != nil {
		t.Fatalf("seed sync: %v", err)
	}
	if err := mgr.ForceFlush(); err != nil {
		t.Fatalf("seed flush: %v", err)
	}

	return &formalV11Env{
		t:        t,
		chainID:  chainID,
		mgr:      mgr,
		exec:     exec,
		height:   0,
		parent:   "genesis",
		proposer: proposer,
		nonces:   make(map[string]uint64),
	}
}

func formalV11TransferFromProposer(sv StateView, proposer, addr, token string, amt *big.Int) {
	if _, exists, _ := sv.Get(keys.KeyAccount(addr)); !exists {
		raw, _ := MarshalProto(&pb.Account{Address: addr})
		sv.Set(keys.KeyAccount(addr), raw)
		if protocol.IsCanonicalUserAddress(addr, true) {
			rent.MarkOwnerInitialized(sv, addr)
		}
	}
	pRec := GetBalance(sv, proposer, token)
	pCur, _ := parseBalanceStrict("proposer", pRec.Balance)
	pRec.Balance = new(big.Int).Sub(pCur, amt).String()
	SetBalance(sv, proposer, token, pRec)

	uRec := GetBalance(sv, addr, token)
	uCur, _ := parseBalanceStrict("user", uRec.Balance)
	uRec.Balance = new(big.Int).Add(uCur, amt).String()
	SetBalance(sv, addr, token, uRec)
}

func formalV11SeedMiner(t *testing.T, sv StateView, proposer string, idx uint32, addr string, weightMul uint64) {
	t.Helper()
	stake := weightMul * protocol.MinMinerStakeRaw
	sv.Set(keys.KeyAccount(addr), mustMarshalProto(t, &pb.Account{Address: addr, Index: uint64(idx), IsMiner: true}))
	rent.MarkOwnerInitialized(sv, addr)
	raw, err := json.Marshal(&liveness.MinerInfo{
		Index: idx, Address: addr, State: liveness.StateActive, Stake: stake, MaturedStake: stake,
	})
	if err != nil {
		t.Fatal(err)
	}
	sv.Set(keys.KeyLivenessMiner(idx), raw)
	formalV11TransferFromProposer(sv, proposer, addr, assetid.FB, new(big.Int).Mul(big.NewInt(500), big.NewInt(1e8)))
}

func formalV11GenKey(t *testing.T) (*ecdsa.PrivateKey, string) {
	t.Helper()
	priv, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	addr, err := utils.AddressFromSecp256k1PubKey(crypto.CompressPubkey(&priv.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	return priv, addr
}

func formalV11Sign(t *testing.T, priv *ecdsa.PrivateKey, tx *pb.AnyTx) *pb.AnyTx {
	t.Helper()
	if _, err := txverify.SignWithPrivateKey(tx, fmt.Sprintf("%064x", priv.D)); err != nil {
		t.Fatalf("sign tx: %v", err)
	}
	return tx
}

func (e *formalV11Env) nextNonce(addr string) uint64 {
	n := e.nonces[addr]
	e.nonces[addr] = n + 1
	return n
}

func (e *formalV11Env) commitNext(tsSec int64, txs ...*pb.AnyTx) map[string]*Receipt {
	e.t.Helper()
	e.height++
	h := e.height
	if tsSec == 0 {
		tsSec = 1704124800 + int64(h)*5                                                          
	}
	blockID := fmt.Sprintf("fv11-c%d-h%d", e.chainID, h)
	blk := &pb.Block{
		BlockHash: blockID,
		Header: &pb.BlockHeader{
			Height:        h,
			PrevBlockHash: e.parent,
			Miner:         e.proposer,
			Timestamp:     tsSec,
			StateRoot:     e.mgr.GetStateFingerprint(),
		},
		Body: txs,
	}
	if err := e.exec.CommitFinalizedBlock(blk); err != nil {
		e.t.Fatalf("CommitFinalizedBlock h=%d: %v", h, err)
	}
	e.parent = blockID
	return e.exec.TakeCommittedReceipts(blockID)
}

func (e *formalV11Env) advanceTo(targetHeight uint64, baseTs int64) {
	e.t.Helper()
	for e.height < targetHeight {
		ts := baseTs
		if ts > 0 {
			ts += int64(e.height+1) * 5
		}
		e.commitNext(ts)
	}
}

func (e *formalV11Env) bal(addr, token string) *big.Int {
	sv := NewStateView(e.mgr.Get, e.mgr.Scan)
	v, err := parseBalanceStrict("bal", GetBalance(sv, addr, token).Balance)
	if err != nil {
		e.t.Fatalf("parse bal %s/%s: %v", addr, token, err)
	}
	return v
}

func (e *formalV11Env) frozenBal(addr, token string) *big.Int {
	sv := NewStateView(e.mgr.Get, e.mgr.Scan)
	rec := GetBalance(sv, addr, token)
	if rec.OrderFrozenBalance == "" {
		return new(big.Int)
	}
	v, err := parseBalanceStrict("frozen", rec.OrderFrozenBalance)
	if err != nil {
		e.t.Fatalf("parse frozen %s/%s: %v", addr, token, err)
	}
	return v
}

func (e *formalV11Env) supply(token string) *big.Int {
	raw, err := e.mgr.Get(keys.KeyToken(token))
	if err != nil {
		e.t.Fatalf("read token %s: %v", token, err)
	}
	var tok pb.Token
	if err := unmarshalProtoCompat(raw, &tok); err != nil {
		e.t.Fatal(err)
	}
	v, err := parseBalanceStrict("supply", tok.TotalSupply)
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

func (e *formalV11Env) insurance(pair string) *big.Int {
	sv := NewStateView(e.mgr.Get, e.mgr.Scan)
	b, err := (&svInsuranceFund{sv: sv}).GetBalance(pair)
	if err != nil {
		e.t.Fatal(err)
	}
	return b
}

func (e *formalV11Env) marketRT(pair string) *pb.OracleMarketRuntimeState {
	sv := NewStateView(e.mgr.Get, e.mgr.Scan)
	rt, ok, err := loadOracleMarketRuntime(sv, pair)
	if err != nil || !ok {
		e.t.Fatalf("load market runtime %s ok=%v err=%v", pair, ok, err)
	}
	return rt
}

func (e *formalV11Env) buybackState() *pb.BuybackState {
	sv := NewStateView(e.mgr.Get, e.mgr.Scan)
	st, err := loadBuybackState(sv)
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

                                                                                                                   
func formalV11BuildRouteAReportTx(
	t *testing.T,
	priv *ecdsa.PrivateKey,
	addr string,
	chainID, round uint64,
	tsSec int64,
	quotes ...*pb.OracleFeedQuote,
) *pb.AnyTx {
	t.Helper()
	sorted := make([]*pb.OracleFeedQuote, len(quotes))
	copy(sorted, quotes)
	for i := 0; i < len(sorted); i++ {
		if sorted[i].MinSourceTs == 0 {
			sorted[i].MinSourceTs = tsSec - 5
		}
		if sorted[i].MaxSourceTs == 0 {
			sorted[i].MaxSourceTs = tsSec
		}
		if sorted[i].FeedVersion == 0 {
			sorted[i].FeedVersion = 1
		}
		if sorted[i].SourceCount == 0 {
			sorted[i].SourceCount = 3
		}
	}
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			if sorted[j].FeedId < sorted[i].FeedId {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	return formalV11Sign(t, priv, &pb.AnyTx{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{
		Base:   &pb.BaseMessage{FromAddress: addr, ChainId: chainID, Nonce: 0, Fee: "1000"},
		Round:  round,
		Quotes: sorted,
	}}})
}

func formalV11Quote(feedID string, priceWad *big.Int) *pb.OracleFeedQuote {
	return &pb.OracleFeedQuote{
		FeedId: feedID, FeedVersion: 1, PriceWad: priceWad.String(), SourceCount: 3, SourceSpreadBps: 10,
	}
}

                                                                                                                               

func TestFormalOracleBuybackV11MigrationAndPreActivationGate(t *testing.T) {
	if protocol.V11Active(protocol.ProductionChainID, protocol.ProductionV11ActivationHeight-1) {
		t.Fatalf("mainnet 51025 must NOT be v1.1 active at H=%d", protocol.ProductionV11ActivationHeight-1)
	}
	if !protocol.V11Active(protocol.ProductionChainID, protocol.ProductionV11ActivationHeight) {
		t.Fatalf("mainnet 51025 must be v1.1 active at H=%d", protocol.ProductionV11ActivationHeight)
	}
	v0Key, v0Addr := formalV11GenKey(t)
	svPre := NewStateView(
		func(string) ([]byte, error) { return nil, nil },
		func(string) (map[string][]byte, error) { return map[string][]byte{}, nil },
	)
	svPre.(*overlayStateView).BindNetworkChainID(protocol.ProductionChainID)
	svPre.(*overlayStateView).BindExecutionHeight(protocol.ProductionV11ActivationHeight - 1)
	svPre.Set(keys.KeyAccount(v0Addr), mustMarshalProto(t, &pb.Account{Address: v0Addr, Index: 1, IsMiner: true}))
	mRaw, _ := json.Marshal(&liveness.MinerInfo{Index: 1, Address: v0Addr, State: liveness.StateActive, Stake: 10 * protocol.MinMinerStakeRaw, MaturedStake: 10 * protocol.MinMinerStakeRaw})
	svPre.Set(keys.KeyLivenessMiner(1), mRaw)

	repPre := &pb.AnyTx{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{
		Base:  &pb.BaseMessage{TxId: "pre-rep", FromAddress: v0Addr, ExecutedHeight: protocol.ProductionV11ActivationHeight - 1, ChainId: protocol.ProductionChainID, Fee: "1000"},
		Round: 1,
	}}}
	if _, rc, err := (&OracleReportTxHandler{}).DryRun(repPre, svPre); err == nil || rc.Status == "SUCCEED" {
		t.Fatalf("mainnet H=%d must reject OracleReportTx", protocol.ProductionV11ActivationHeight-1)
	}

	traderKey, traderAddr := formalV11GenKey(t)
	one := protocol.OracleWAD
	legacyEmptyPair := utils.GeneratePairKey("LEGACY", assetid.ETHDAI)
	legacyInsAmt := new(big.Int).Mul(big.NewInt(120), one)
	histRentFB := big.NewInt(3_000_000_000)         
	histRentDAI := new(big.Int).Mul(big.NewInt(80), one)

	env := newFormalV11Env(t, "fv11-mig-routeA", protocol.Local20ChainID, func(sv StateView, proposer string) {
		formalV11SeedMiner(t, sv, proposer, 1, v0Addr, 10)
		formalV11TransferFromProposer(sv, proposer, traderAddr, assetid.FB, big.NewInt(50_000_000_000))
		formalV11TransferFromProposer(sv, proposer, traderAddr, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(100_000), one))
		formalV11TransferFromProposer(sv, proposer, rent.RecycleFundAccount, assetid.FB, histRentFB)
		formalV11TransferFromProposer(sv, proposer, rent.RecycleFundAccount, assetid.ETHDAI, histRentDAI)

		encID, err := protocol.EncodeMarketIdentity("LEGACY", assetid.ETHDAI)
		if err != nil {
			t.Fatal(err)
		}
		sv.Set(keys.KeyFutureMarketConfig(legacyEmptyPair), encID)
		pRec := GetBalance(sv, proposer, assetid.ETHDAI)
		pCur, _ := parseBalanceStrict("proposer", pRec.Balance)
		pRec.Balance = new(big.Int).Sub(pCur, legacyInsAmt).String()
		SetBalance(sv, proposer, assetid.ETHDAI, pRec)
		if err := (&svInsuranceFund{sv: sv}).SetBalance(legacyEmptyPair, legacyInsAmt); err != nil {
			t.Fatal(err)
		}
	})

	                                                     
	repH1 := formalV11BuildRouteAReportTx(t, v0Key, v0Addr, protocol.Local20ChainID, 0, 1704124805,
		formalV11Quote(protocol.OracleCryptoFeedID("BTC"), new(big.Int).Mul(big.NewInt(60000), one)))
	rcs1 := env.commitNext(1704124805, repH1)
	if rcs1[repH1.GetTxId()].Status == "SUCCEED" {
		t.Fatalf("H=1 pre-v1.1 OracleReportTx unexpectedly succeeded")
	}

	supplyBeforeH2 := env.supply(assetid.FB)
	env.commitNext(1704124810)                                                                    

	                                                                                                                                  
	if env.bal(rent.RecycleFundAccount, assetid.FB).Sign() != 0 || env.bal(rent.RecycleFundAccount, assetid.ETHDAI).Sign() != 0 {
		t.Fatalf("migrateV11 did not sweep historical rent recycle fund")
	}
	wantPool := new(big.Int).Add(histRentDAI, legacyInsAmt)
	if got := env.bal(protocol.BuybackPoolAccount, assetid.ETHDAI); got.Cmp(wantPool) != 0 {
		t.Fatalf("migrateV11 buyback pool DAI=%s want=%s", got, wantPool)
	}
	rewH2 := CalculateBlockRewardForChain(protocol.Local20ChainID, 2)
	wantSupplyH2 := new(big.Int).Sub(new(big.Int).Add(supplyBeforeH2, rewH2), histRentFB)
	if got := env.supply(assetid.FB); got.Cmp(wantSupplyH2) != 0 {
		t.Fatalf("migrateV11 FB TotalSupply=%s want=%s", got, wantSupplyH2)
	}
	if _, exists, _ := NewStateView(env.mgr.Get, env.mgr.Scan).Get(keys.KeyFutureMarketConfig(legacyEmptyPair)); exists {
		t.Fatalf("empty legacy future market was not cleaned during migrateV11")
	}

	                                                                                  
	svH2 := NewStateView(env.mgr.Get, env.mgr.Scan)
	srcs, _ := svH2.Scan(keys.KeyOracleSourcePrefix())
	feeds, _ := svH2.Scan(keys.KeyOracleFeedPrefix())
	mkts, _ := svH2.Scan(keys.KeyOracleMarketPrefix())
	if len(srcs) != 192 || len(feeds) != 33 || len(mkts) != 33 {
		t.Fatalf("Route A migrated counts mismatch: srcs=%d feeds=%d mkts=%d (want 192,33,33)", len(srcs), len(feeds), len(mkts))
	}
	for _, code := range protocol.SeedCryptoPerpBaseCodes {
		m, ok, _ := loadOracleMarket(svH2, protocol.OraclePerpPair(code))
		if !ok || m.Status != pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE {
			t.Fatalf("crypto seed market %s expected ACTIVE, got ok=%v m=%+v", code, ok, m)
		}
	}
	for _, code := range protocol.SeedUSEquityPerpBaseCodes {
		m, ok, _ := loadOracleMarket(svH2, protocol.OraclePerpPair(code))
		if !ok || m.Status != pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE || m.ActivateHeight != 2 {
			t.Fatalf("US equity seed market %s expected ACTIVE@2, got ok=%v m=%+v", code, ok, m)
		}
	}
	                                                                                                    
	legacyMkt := proto.Clone(oracleconsensus.PresetUSEquityMarketTemplate("NVDA", 2, nil)).(*pb.OracleMarket)
	legacyMkt.BaseCode = "TEST"
	legacyMkt.Pair = protocol.OraclePerpPair("TEST")
	legacyMkt.Status = pb.OracleMarketStatus(1)
	if err := validateGovOracleActionsHook(svH2, protocol.Local20ChainID, 2, []*pb.GovOracleAction{{
		Kind: pb.GovOracleActionKind_GOV_ORACLE_CREATE_MARKET, Market: legacyMkt,
	}}); err == nil {
		t.Fatalf("CREATE_MARKET with reserved status=1 must be rejected")
	}
	if err := validateGovOracleActionsHook(svH2, protocol.Local20ChainID, 2, []*pb.GovOracleAction{{
		Kind: pb.GovOracleActionKind(5), TargetPair: protocol.OraclePerpPair("NVDA"),
	}}); err == nil {
		t.Fatalf("reserved GovOracleActionKind(5) must be rejected")
	}
	for _, flag := range []string{"legacy", "halted"} {
		badMkt := proto.Clone(oracleconsensus.PresetUSEquityMarketTemplate("NVDA", 2, nil)).(*pb.OracleMarket)
		badMkt.BaseCode, badMkt.Pair = "TEST2", protocol.OraclePerpPair("TEST2")
		if flag == "legacy" {
			badMkt.LegacyUnpermissioned = true
		} else {
			badMkt.HaltedByGov = true
		}
		if err := validateGovOracleActionsHook(svH2, protocol.Local20ChainID, 2, []*pb.GovOracleAction{{
			Kind: pb.GovOracleActionKind_GOV_ORACLE_CREATE_MARKET, Market: badMkt,
		}}); err == nil {
			t.Fatalf("CREATE_MARKET with %s=true must be rejected", flag)
		}
	}

	                                    
	unregPair := protocol.OraclePerpPair("SHIB")
	unregOrder := formalV11Sign(t, traderKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: traderAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(traderAddr), Fee: "1000"},
		Pair: unregPair, Side: int32(future.Long), Quantity: "100000000", Price: new(big.Int).Mul(big.NewInt(1), one).String(), Leverage: 5,
	}}})
	rcs3 := env.commitNext(1704124815, unregOrder)
	if rcs3[unregOrder.GetTxId()].Status == "SUCCEED" {
		t.Fatalf("unpermissioned perpetual market %s must be rejected after v1.1", unregPair)
	}
}

                                                                                                                                                                                

func TestFormalOracleBuybackV11OracleIsolationStaleEdgeAndClosedHaltVM(t *testing.T) {
	                                                                                                      
	for _, tc := range []struct {
		h, iv     uint64
		wantRound uint64
		wantSettl bool
	}{
		{2, 2, 1, false}, {3, 2, 1, true}, {4, 2, 2, false}, {5, 2, 2, true},
		{6, 6, 1, false}, {10, 6, 1, false}, {11, 6, 1, true}, {12, 6, 2, false},
	} {
		if got := protocol.OracleRoundForHeight(tc.h, tc.iv); got != tc.wantRound {
			t.Fatalf("OracleRoundForHeight(%d,%d)=%d want %d", tc.h, tc.iv, got, tc.wantRound)
		}
		if got := protocol.IsOracleRoundSettlementHeight(tc.h, tc.iv); got != tc.wantSettl {
			t.Fatalf("IsOracleRoundSettlementHeight(%d,%d)=%v want %v", tc.h, tc.iv, got, tc.wantSettl)
		}
	}

	weights := []uint64{10, 7, 6, 4, 3}                 
	vKeys := make([]*ecdsa.PrivateKey, 5)
	vAddrs := make([]string, 5)
	for i := 0; i < 5; i++ {
		vKeys[i], vAddrs[i] = formalV11GenKey(t)
	}
	makerKey, makerAddr := formalV11GenKey(t)
	takerKey, takerAddr := formalV11GenKey(t)

	one := protocol.OracleWAD
	btcPair := protocol.OraclePerpPair("BTC")
	ethPair := protocol.OraclePerpPair("ETH")
	aaplPair := protocol.OraclePerpPair("NVDA")
	btcFeed := protocol.OracleCryptoFeedID("BTC")
	ethFeed := protocol.OracleCryptoFeedID("ETH")

	env := newFormalV11Env(t, "fv11-iso-vm", protocol.Local20ChainID, func(sv StateView, proposer string) {
		for i := 0; i < 5; i++ {
			formalV11SeedMiner(t, sv, proposer, uint32(i+1), vAddrs[i], weights[i])
		}
		for _, a := range []string{makerAddr, takerAddr} {
			formalV11TransferFromProposer(sv, proposer, a, assetid.FB, big.NewInt(50_000_000_000))
			formalV11TransferFromProposer(sv, proposer, a, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(500_000), one))
		}
	})

	const openTs int64 = 1704124800                                           
	const closedTs int64 = 1704150000                                         
	env.commitNext(openTs)                  
	env.commitNext(openTs + 5)                                                        

	                                                                                                                                       
	v0BeforeEmpty := env.bal(vAddrs[0], assetid.FB)
	emptyRep := formalV11BuildRouteAReportTx(t, vKeys[0], vAddrs[0], protocol.Local20ChainID, 1, openTs+10)                   
	coldOpen := formalV11Sign(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Short), Quantity: "100000000", Price: new(big.Int).Mul(big.NewInt(60000), one).String(), Leverage: 5,
	}}})
	rcs3 := env.commitNext(openTs+10, emptyRep, coldOpen)
	if rcs3[emptyRep.GetTxId()].Status == "SUCCEED" {
		t.Fatalf("empty OracleReportTx (0 quotes) must be rejected")
	}
	if got := env.bal(vAddrs[0], assetid.FB); got.Cmp(new(big.Int).Sub(v0BeforeEmpty, big.NewInt(1000))) != 0 {
		t.Fatalf("empty OracleReportTx must NOT refund runtime fee: got=%s want=%s", got, new(big.Int).Sub(v0BeforeEmpty, big.NewInt(1000)))
	}
	if rcs3[coldOpen.GetTxId()].Status == "SUCCEED" {
		t.Fatalf("cold-start BTC must block new risk")
	}

	                                                                                            
	                                                                                                                       
	                                                                                                               
	                                                                        
	                                                                                                                           
	                                                                                                                            
	p60000 := new(big.Int).Mul(big.NewInt(60000), one)
	p60050 := new(big.Int).Mul(big.NewInt(60050), one)
	p60100 := new(big.Int).Mul(big.NewInt(60100), one)
	pEvil := new(big.Int).Mul(big.NewInt(999999), one)
	pEth2000 := new(big.Int).Mul(big.NewInt(2000), one)
	pEth3000 := new(big.Int).Mul(big.NewInt(3000), one)

	v0FBBefore := env.bal(vAddrs[0], assetid.FB)
	v1FBBefore := env.bal(vAddrs[1], assetid.FB)
	r4_0 := formalV11BuildRouteAReportTx(t, vKeys[0], vAddrs[0], protocol.Local20ChainID, 2, openTs+15, formalV11Quote(btcFeed, p60000), formalV11Quote(ethFeed, pEth2000))
	r4_0dup := formalV11BuildRouteAReportTx(t, vKeys[0], vAddrs[0], protocol.Local20ChainID, 2, openTs+16, formalV11Quote(btcFeed, p60000), formalV11Quote(ethFeed, pEth2000))
	r4_1 := formalV11BuildRouteAReportTx(t, vKeys[1], vAddrs[1], protocol.Local20ChainID, 2, openTs+15, formalV11Quote(btcFeed, p60100), formalV11Quote(ethFeed, pEth3000))
	r4_2 := formalV11BuildRouteAReportTx(t, vKeys[2], vAddrs[2], protocol.Local20ChainID, 2, openTs+15, formalV11Quote(btcFeed, pEvil), formalV11Quote(ethFeed, pEth3000))
	rcs4 := env.commitNext(openTs+15, r4_0, r4_0dup, r4_1, r4_2)                                              

	if rcs4[r4_0.GetTxId()].Status != "SUCCEED" || rcs4[r4_0.GetTxId()].Fee != "0" {
		t.Fatalf("v0 oracle report must succeed and refund fee, got %+v", rcs4[r4_0.GetTxId()])
	}
	if rcs4[r4_0dup.GetTxId()].Status == "SUCCEED" {
		t.Fatalf("duplicate oracle report in same round must be rejected")
	}
	if got := env.bal(vAddrs[0], assetid.FB); got.Cmp(new(big.Int).Sub(v0FBBefore, big.NewInt(1000))) != 0 {
		t.Fatalf("v0 balance mismatch (1 refunded + 1 failed dup): got=%s want=%s", got, new(big.Int).Sub(v0FBBefore, big.NewInt(1000)))
	}
	if got := env.bal(vAddrs[1], assetid.FB); got.Cmp(v1FBBefore) != 0 {
		t.Fatalf("v1 runtime fee not refunded on successful report: got=%s want=%s", got, v1FBBefore)
	}
	                                                                                                                       
	if rt4 := env.marketRT(btcPair); rt4.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START {
		t.Fatalf("H=4 first block of round 2 must NOT settle prematurely, got %+v", rt4)
	}

	                                                                    
	r5_3 := formalV11BuildRouteAReportTx(t, vKeys[3], vAddrs[3], protocol.Local20ChainID, 2, openTs+20, formalV11Quote(btcFeed, p60050), formalV11Quote(ethFeed, pEth3000))
	r5_4 := formalV11BuildRouteAReportTx(t, vKeys[4], vAddrs[4], protocol.Local20ChainID, 2, openTs+20, formalV11Quote(btcFeed, pEvil), formalV11Quote(ethFeed, pEth3000))
	rcs5Rep := env.commitNext(openTs+20, r5_3, r5_4)                                 
	if rcs5Rep[r5_3.GetTxId()].Status != "SUCCEED" || rcs5Rep[r5_4.GetTxId()].Status != "SUCCEED" {
		t.Fatalf("H=5 tail-block reports failed: r3=%+v r4=%+v", rcs5Rep[r5_3.GetTxId()], rcs5Rep[r5_4.GetTxId()])
	}

	                                                                                                                                                        
	btcRT5 := env.marketRT(btcPair)
	ethRT5 := env.marketRT(ethPair)
	if btcRT5.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_NONE || btcRT5.LastPriceHeight != 5 {
		t.Fatalf("BTC must be PROTECT_NONE at tail block H=5 after cross-block round 2, got %+v", btcRT5)
	}
	gotBtc5, _ := oracleconsensus.ParsePositiveBigInt(btcRT5.InternalRefWad)
	if gotBtc5.Cmp(p60000) < 0 || gotBtc5.Cmp(p60100) > 0 {
		t.Fatalf("BTC price %s escaped honest interval [%s,%s]", gotBtc5, p60000, p60100)
	}
	if ethRT5.Protection == pb.OracleProtectionReason_ORACLE_PROTECT_NONE {
		t.Fatalf("ETH disagreement must stay protected, got %+v", ethRT5)
	}

	                                                                                                                              
	makerSell := formalV11Sign(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Short), Quantity: "100000000", Price: p60050.String(), Leverage: 5,
	}}})
	takerBuy := formalV11Sign(t, takerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: takerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(takerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Long), Quantity: "50000000", Price: p60050.String(), Leverage: 5,
	}}})
	ethBlocked := formalV11Sign(t, takerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: takerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(takerAddr), Fee: "1000"},
		Pair: ethPair, Side: int32(future.Long), Quantity: "100000000", Price: pEth3000.String(), Leverage: 5,
	}}})
	rcs6 := env.commitNext(openTs+25, makerSell, takerBuy, ethBlocked)
	if rcs6[makerSell.GetTxId()].Status != "SUCCEED" || rcs6[takerBuy.GetTxId()].Status != "SUCCEED" {
		t.Fatalf("healthy BTC open failed while ETH faulted: m=%+v t=%+v", rcs6[makerSell.GetTxId()], rcs6[takerBuy.GetTxId()])
	}
	if rcs6[ethBlocked.GetTxId()].Status == "SUCCEED" {
		t.Fatalf("faulted ETH must block new risk")
	}
	sv6 := NewStateView(env.mgr.Get, env.mgr.Scan)
	takerPositions, err := (&svPositionStore{sv: sv6}).GetPositionsByOwner(takerAddr)
	if err != nil || len(takerPositions) != 1 {
		t.Fatalf("expected 1 open BTC position for taker, got %d err=%v", len(takerPositions), err)
	}
	takerPosID := takerPositions[0].ID

	                                                                                                                
	                                                                                                                                           
	                                                                             
	                                                                                                    
	                                                                                                            
	                                                                                                  
	env.advanceTo(24, openTs)
	env.commitNext(openTs+125,
		formalV11BuildRouteAReportTx(t, vKeys[0], vAddrs[0], protocol.Local20ChainID, 12, openTs+125, formalV11Quote(ethFeed, pEth3000)),
		formalV11BuildRouteAReportTx(t, vKeys[1], vAddrs[1], protocol.Local20ChainID, 12, openTs+125, formalV11Quote(ethFeed, pEth3000)),
		formalV11BuildRouteAReportTx(t, vKeys[2], vAddrs[2], protocol.Local20ChainID, 12, openTs+125, formalV11Quote(ethFeed, pEth3000)),
	)                                
	if rt := env.marketRT(btcPair); rt.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_NONE {
		t.Fatalf("H=25 (age=20 == MaxStaleBlocks) BTC should still be fresh PROTECT_NONE, got %+v", rt)
	}
	env.commitNext(openTs + 130)                          
	env.commitNext(openTs+135,
		formalV11BuildRouteAReportTx(t, vKeys[0], vAddrs[0], protocol.Local20ChainID, 13, openTs+135, formalV11Quote(ethFeed, pEth3000)),
		formalV11BuildRouteAReportTx(t, vKeys[1], vAddrs[1], protocol.Local20ChainID, 13, openTs+135, formalV11Quote(ethFeed, pEth3000)),
		formalV11BuildRouteAReportTx(t, vKeys[2], vAddrs[2], protocol.Local20ChainID, 13, openTs+135, formalV11Quote(ethFeed, pEth3000)),
	)                                                                                                     
	if rt := env.marketRT(btcPair); rt.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE {
		t.Fatalf("H=27 (age=22 > 20) prevFresh->!nowFresh stale edge missed! got %+v", rt)
	}
	if rt := env.marketRT(ethPair); rt.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_NONE {
		t.Fatalf("H=27 healthy ETH must stay PROTECT_NONE while BTC is stale, got %+v", rt)
	}

	                                                                                                                                                                        
	btcBlockedOpen := formalV11Sign(t, takerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: takerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(takerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Long), Quantity: "10000000", Price: p60050.String(), Leverage: 5,
	}}})
	btcCancel := formalV11Sign(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderCancelTx{FutureOrderCancelTx: &pb.FutureOrderCancelTx{
		Base:    &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		OrderId: makerSell.GetTxId(),
	}}})
	btcAddMargin := formalV11Sign(t, takerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureAddMarginTx{FutureAddMarginTx: &pb.FutureAddMarginTx{
		Base:       &pb.BaseMessage{FromAddress: takerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(takerAddr), Fee: "1000"},
		PositionId: takerPosID,
		Amount:     new(big.Int).Mul(big.NewInt(100), one).String(),
	}}})
	ethHealthyOpen := formalV11Sign(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		Pair: ethPair, Side: int32(future.Short), Quantity: "100000000", Price: pEth3000.String(), Leverage: 5,
	}}})
	rcs28 := env.commitNext(openTs+140, btcBlockedOpen, btcCancel, btcAddMargin, ethHealthyOpen)
	if rcs28[btcBlockedOpen.GetTxId()].Status == "SUCCEED" {
		t.Fatalf("stale BTC must block new risk")
	}
	if rcs28[btcCancel.GetTxId()].Status != "SUCCEED" {
		t.Fatalf("stale BTC must NEVER block cancel: %+v", rcs28[btcCancel.GetTxId()])
	}
	if rcs28[btcAddMargin.GetTxId()].Status != "SUCCEED" {
		t.Fatalf("stale BTC must NEVER block add_margin: %+v", rcs28[btcAddMargin.GetTxId()])
	}
	if rcs28[ethHealthyOpen.GetTxId()].Status != "SUCCEED" {
		t.Fatalf("healthy ETH must trade freely while BTC is stale: %+v", rcs28[ethHealthyOpen.GetTxId()])
	}

	                                                                                     
	                                                                              
	                                                                                                                  
	svTrad := NewStateView(env.mgr.Get, env.mgr.Scan)
	svTrad.(*overlayStateView).BindNetworkChainID(protocol.Local20ChainID)
	svTrad.(*overlayStateView).BindExecutionHeight(29)
	aaplMkt, okA, _ := loadOracleMarket(svTrad, aaplPair)
	if !okA || aaplMkt == nil {
		t.Fatalf("seeded NVDA market missing")
	}
	aaplMkt.Schedule.ReopenConfirmRounds = 2
	_ = saveOracleMarket(svTrad, aaplMkt)
	aaplPrice := new(big.Int).Mul(big.NewInt(200), one)
	_ = saveOracleMarketRuntime(svTrad, &pb.OracleMarketRuntimeState{
		Pair: aaplPair, SessionMode: pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED,
		Protection: pb.OracleProtectionReason_ORACLE_PROTECT_THIN_BOOK_CLOSED,
		AnchorIndexWad: aaplPrice.String(), InternalRefWad: aaplPrice.String(),
		LastPriceHeight: 29, ThinBookHalted: true, NextScheduleCheckTs: openTs,
	})
	syncOracleMarketScheduleDue(svTrad, aaplPair, 0, openTs)

	if _, _, err := processOracleBlockHooks(svTrad, 30, openTs, nil, nil); err != nil {
		t.Fatalf("processOracleBlockHooks reopen start: %v", err)
	}
	rtA, _, _ := loadOracleMarketRuntime(svTrad, aaplPair)
	if rtA.SessionMode != pb.OracleSessionMode_ORACLE_SESSION_REOPEN_CONFIRM {
		t.Fatalf("expected REOPEN_CONFIRM, got %+v", rtA)
	}
	syncOracleMarketScheduleDue(svTrad, aaplPair, rtA.NextScheduleCheckTs, closedTs)
	if _, _, err := processOracleBlockHooks(svTrad, 32, closedTs, nil, nil); err != nil {
		t.Fatalf("processOracleBlockHooks fallback to closed: %v", err)
	}
	rtB, _, _ := loadOracleMarketRuntime(svTrad, aaplPair)
	if rtB.SessionMode != pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED || !rtB.ThinBookHalted ||
		rtB.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_THIN_BOOK_CLOSED {
		t.Fatalf("VM hook REOPEN_CONFIRM -> SCHEDULED_CLOSED must fail-closed thin_book_halted=true, got %+v", rtB)
	}

	                                                                                                                                    
	aaplMkt.HaltedByGov = true
	_ = saveOracleMarket(svTrad, aaplMkt)
	if _, _, err := processOracleBlockHooks(svTrad, 34, closedTs+5, nil, map[string]bool{aaplPair: true}); err != nil {
		t.Fatalf("processOracleBlockHooks halted closed tick: %v", err)
	}
	rtC, _, _ := loadOracleMarketRuntime(svTrad, aaplPair)
	if rtC.SessionMode != pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED ||
		rtC.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_MARKET_HALTED ||
		rtC.InternalRefWad != aaplPrice.String() {
		t.Fatalf("HaltedByGov must override SCHEDULED_CLOSED and freeze internalRef, got %+v", rtC)
	}
}

                                                                                                                                                          

func TestFormalOracleBuybackV11GovHighRiskDelayHaltSplitAndDelistVM(t *testing.T) {
	highRiskKinds := []pb.GovOracleActionKind{
		pb.GovOracleActionKind_GOV_ORACLE_UPSERT_MODULE,
		pb.GovOracleActionKind_GOV_ORACLE_UPSERT_SOURCE,
		pb.GovOracleActionKind_GOV_ORACLE_UPSERT_FEED,
		pb.GovOracleActionKind_GOV_ORACLE_CREATE_MARKET,
		pb.GovOracleActionKind_GOV_ORACLE_UPDATE_MARKET_RISK,
		pb.GovOracleActionKind_GOV_ORACLE_TRANSITION_DELIST,
		pb.GovOracleActionKind_GOV_ORACLE_CORPORATE_SPLIT,
		pb.GovOracleActionKind_GOV_ORACLE_UPDATE_GLOBAL_CFG,
		pb.GovOracleActionKind_GOV_ORACLE_UPDATE_BUYBACK_CFG,
	}
	for _, k := range highRiskKinds {
		if !protocol.IsHighRiskGovOracleAction(k) {
			t.Fatalf("kind %v MUST be classified as high-risk", k)
		}
	}
	if got := protocol.GovExecutionDelayForRisk(protocol.ProductionChainID, true); got < 17280 {
		t.Fatalf("mainnet high-risk exec delay=%d < 17280", got)
	}
	if got := protocol.GovExecutionDelayForRisk(protocol.ProductionChainID, false); got != 100 {
		t.Fatalf("mainnet normal exec delay=%d want 100", got)
	}
	if got := protocol.GovExecutionDelayForRisk(protocol.Local20ChainID, true); got != 20 {
		t.Fatalf("local20 high-risk exec delay=%d want 20", got)
	}

	v1Key, v1Addr := formalV11GenKey(t)
	v2Key, v2Addr := formalV11GenKey(t)
	v3Key, v3Addr := formalV11GenKey(t)
	makerKey, makerAddr := formalV11GenKey(t)
	takerKey, takerAddr := formalV11GenKey(t)

	one := protocol.OracleWAD
	btcPair := protocol.OraclePerpPair("BTC")
	ethPair := protocol.OraclePerpPair("ETH")
	btcFeed := protocol.OracleCryptoFeedID("BTC")
	btcP := new(big.Int).Mul(big.NewInt(60000), one)

	env := newFormalV11Env(t, "fv11-gov-vm", protocol.Local20ChainID, func(sv StateView, proposer string) {
		formalV11SeedMiner(t, sv, proposer, 1, v1Addr, 10)
		formalV11SeedMiner(t, sv, proposer, 2, v2Addr, 10)
		formalV11SeedMiner(t, sv, proposer, 3, v3Addr, 10)
		for _, a := range []string{makerAddr, takerAddr} {
			formalV11TransferFromProposer(sv, proposer, a, assetid.FB, big.NewInt(50_000_000_000))
			formalV11TransferFromProposer(sv, proposer, a, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(500_000), one))
		}
	})

	const ts0 int64 = 1704124800
	env.commitNext(ts0)            
	env.commitNext(ts0 + 5)               
	env.commitNext(ts0 + 10)       
	                                                                                                                          
	env.commitNext(ts0+15,
		formalV11BuildRouteAReportTx(t, v1Key, v1Addr, protocol.Local20ChainID, 2, ts0+15, formalV11Quote(btcFeed, btcP)),
	)                   
	env.commitNext(ts0+20,
		formalV11BuildRouteAReportTx(t, v2Key, v2Addr, protocol.Local20ChainID, 2, ts0+20, formalV11Quote(btcFeed, btcP)),
		formalV11BuildRouteAReportTx(t, v3Key, v3Addr, protocol.Local20ChainID, 2, ts0+20, formalV11Quote(btcFeed, btcP)),
	)                                 

	                                             
	mSell := formalV11Sign(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Short), Quantity: "150000000", Price: btcP.String(), Leverage: 5,
	}}})
	tBuy := formalV11Sign(t, takerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: takerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(takerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Long), Quantity: "100000000", Price: btcP.String(), Leverage: 5,
	}}})
	rcs6 := env.commitNext(ts0+25, mSell, tBuy)
	if rcs6[mSell.GetTxId()].Status != "SUCCEED" || rcs6[tBuy.GetTxId()].Status != "SUCCEED" {
		t.Fatalf("open BTC positions failed: m=%+v t=%+v", rcs6[mSell.GetTxId()], rcs6[tBuy.GetTxId()])
	}

	                                                                                                        
	badUnhalt := formalV11Sign(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "illegal unhalt",
		OracleActions: []*pb.GovOracleAction{{
			Kind: pb.GovOracleActionKind_GOV_ORACLE_EMERGENCY_HALT, TargetPair: ethPair, HaltFlag: false,
		}},
	}}})
	mixedCfg := buyback.DefaultBuybackConfig(protocol.Local20ChainID)
	mixedCfg.MaxSlippageBps = 300
	mixedProp := formalV11Sign(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "mixed halt + buyback cfg",
		OracleActions: []*pb.GovOracleAction{
			{Kind: pb.GovOracleActionKind_GOV_ORACLE_EMERGENCY_HALT, TargetPair: ethPair, HaltFlag: true},
			{Kind: pb.GovOracleActionKind_GOV_ORACLE_UPDATE_BUYBACK_CFG, BuybackCfg: mixedCfg},
		},
	}}})
	haltOnlyProp := formalV11Sign(t, v2Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v2Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v2Addr), Fee: "1000"},
		Title: "halt ETH only",
		OracleActions: []*pb.GovOracleAction{{
			Kind: pb.GovOracleActionKind_GOV_ORACLE_EMERGENCY_HALT, TargetPair: ethPair, HaltFlag: true,
		}},
	}}})
	rcs7 := env.commitNext(ts0+30, badUnhalt, mixedProp, haltOnlyProp)
	if rcs7[badUnhalt.GetTxId()].Status == "SUCCEED" {
		t.Fatalf("EMERGENCY_HALT halt_flag=false must be rejected")
	}
	if rcs7[mixedProp.GetTxId()].Status != "SUCCEED" || rcs7[haltOnlyProp.GetTxId()].Status != "SUCCEED" {
		t.Fatalf("valid proposals failed: mixed=%+v halt=%+v", rcs7[mixedProp.GetTxId()], rcs7[haltOnlyProp.GetTxId()])
	}

	readProp := func(id uint64) *pb.GovProposal {
		raw, err := env.mgr.Get(keys.KeyGovProposal(id))
		if err != nil {
			t.Fatalf("read prop %d: %v", id, err)
		}
		var p pb.GovProposal
		_ = proto.Unmarshal(raw, &p)
		return &p
	}
	if p1 := readProp(1); p1.ExecDelayBlocks != protocol.Local20GovHighRiskExecDelayBlocks {
		t.Fatalf("mixed proposal delay=%d want high-risk=%d", p1.ExecDelayBlocks, protocol.Local20GovHighRiskExecDelayBlocks)
	}
	if p2 := readProp(2); p2.ExecDelayBlocks != protocol.Local20GovExecutionDelayBlocks {
		t.Fatalf("halt-only proposal delay=%d want normal=%d", p2.ExecDelayBlocks, protocol.Local20GovExecutionDelayBlocks)
	}

	                                                               
	mkVote := func(k *ecdsa.PrivateKey, addr string, pid uint64) *pb.AnyTx {
		return formalV11Sign(t, k, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
			Base: &pb.BaseMessage{FromAddress: addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(addr), Fee: "1000"},
			ProposalId: pid, Option: pb.GovVoteOption_GOV_VOTE_YES,
		}}})
	}
	env.commitNext(ts0+35,
		mkVote(v1Key, v1Addr, 1), mkVote(v2Key, v2Addr, 1), mkVote(v3Key, v3Addr, 1),
		mkVote(v1Key, v1Addr, 2), mkVote(v2Key, v2Addr, 2), mkVote(v3Key, v3Addr, 2),
	)

	                                                                                                      
	env.advanceTo(13, ts0)
	sv13 := NewStateView(env.mgr.Get, env.mgr.Scan)
	ethMkt13, _, _ := loadOracleMarket(sv13, ethPair)
	if !ethMkt13.HaltedByGov {
		t.Fatalf("H=13 ETH must be HaltedByGov=true")
	}
	if env.marketRT(btcPair).Protection != pb.OracleProtectionReason_ORACLE_PROTECT_NONE {
		t.Fatalf("ETH emergency halt must NOT pollute BTC runtime")
	}
	if bbCfg13, _ := loadBuybackConfig(sv13, protocol.Local20ChainID); bbCfg13.MaxSlippageBps != 500 {
		t.Fatalf("H=13 high-risk mixed proposal executed prematurely: slip=%d", bbCfg13.MaxSlippageBps)
	}

	                                                                                                                                              
	unhaltSafe := proto.Clone(ethMkt13).(*pb.OracleMarket)
	unhaltSafe.HaltedByGov = false
	badSafeUnhalt := formalV11Sign(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "illegal safe unhalt",
		OracleActions: []*pb.GovOracleAction{{
			Kind: pb.GovOracleActionKind_GOV_ORACLE_UPDATE_MARKET_SAFE, Market: unhaltSafe,
		}},
	}}})
	btcMkt13, _, _ := loadOracleMarket(sv13, btcPair)
	lowerFloorSafe := proto.Clone(btcMkt13).(*pb.OracleMarket)
	lowerFloorSafe.InsuranceFloor = "1"
	badSafeLowerFloor := formalV11Sign(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "illegal safe lower insurance floor",
		OracleActions: []*pb.GovOracleAction{{
			Kind: pb.GovOracleActionKind_GOV_ORACLE_UPDATE_MARKET_SAFE, Market: lowerFloorSafe,
		}},
	}}})
	usCur := oracleconsensus.PresetUSEquityMarketTemplate("NVDA", 13, nil)
	for _, tc := range []struct {
		name   string
		mutate func(*pb.OracleMarket)
	}{
		{"lower_ins_oi_bps", func(m *pb.OracleMarket) { m.InsuranceOiBps = 100 }},
		{"relax_24x7", func(m *pb.OracleMarket) { m.Schedule.Is_24X7 = true }},
		{"drop_schedule", func(m *pb.OracleMarket) { m.Schedule = nil }},
		{"lower_reopen_rounds", func(m *pb.OracleMarket) { m.Schedule.ReopenConfirmRounds = 1 }},
		{"loosen_closed_dev", func(m *pb.OracleMarket) { m.Schedule.ClosedMaxDevBps = 900 }},
		{"zero_closed_outlier", func(m *pb.OracleMarket) { m.Schedule.ClosedTradeOutlierBps = 0 }},
		{"change_open_windows", func(m *pb.OracleMarket) { m.Schedule.OpenWindows[0].EndWeekMinute++ }},
		{"add_holiday", func(m *pb.OracleMarket) {
			m.Schedule.Holidays = []*pb.OracleHolidayRange{{StartTs: 1, EndTs: 2}}
		}},
		{"change_closed_ema", func(m *pb.OracleMarket) { m.Schedule.ClosedEmaWindow = 2 }},
		{"change_closed_weight", func(m *pb.OracleMarket) { m.Schedule.ClosedTradeWeightBps = 1000 }},
		{"change_closed_impact", func(m *pb.OracleMarket) { m.Schedule.ClosedImpactNotional = "1" }},
	} {
		cand := proto.Clone(usCur).(*pb.OracleMarket)
		tc.mutate(cand)
		if err := validateOracleMarketSafeUpdate(usCur, cand); err == nil {
			t.Fatalf("validateOracleMarketSafeUpdate failed to reject %s", tc.name)
		}
	}
	const delayedSplitEffH uint64 = 40
	splitProp := formalV11Sign(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "BTC 4:1 delayed split at H=40",
		OracleActions: []*pb.GovOracleAction{{
			Kind:           pb.GovOracleActionKind_GOV_ORACLE_CORPORATE_SPLIT,
			CorporateSplit: &pb.OracleCorporateSplitAction{Pair: btcPair, Numerator: "4", Denominator: "1", EffectiveHeight: delayedSplitEffH},
		}},
	}}})
	rcs14 := env.commitNext(ts0+70, badSafeUnhalt, badSafeLowerFloor, splitProp)
	if rcs14[badSafeUnhalt.GetTxId()].Status == "SUCCEED" {
		t.Fatalf("UPDATE_MARKET_SAFE must NOT unhalt HaltedByGov market")
	}
	if rcs14[badSafeLowerFloor.GetTxId()].Status == "SUCCEED" {
		t.Fatalf("UPDATE_MARKET_SAFE must NOT lower insurance_floor")
	}
	if rcs14[splitProp.GetTxId()].Status != "SUCCEED" {
		t.Fatalf("split proposal failed: %+v", rcs14[splitProp.GetTxId()])
	}
	                                                                        
	env.commitNext(ts0+75, mkVote(v1Key, v1Addr, 3), mkVote(v2Key, v2Addr, 3), mkVote(v3Key, v3Addr, 3))

	svPreSplit := NewStateView(env.mgr.Get, env.mgr.Scan)
	posPreSplit, err := (&svPositionStore{sv: svPreSplit}).GetAllOpenPositions(btcPair)
	if err != nil || len(posPreSplit) != 2 {
		t.Fatalf("expected 2 open BTC positions before split, got %d", len(posPreSplit))
	}
	marginBeforeByID := map[string]*big.Int{}
	for _, p := range posPreSplit {
		marginBeforeByID[p.ID] = new(big.Int).Set(p.Margin)
	}

	env.advanceTo(28, ts0)                              
	if bbCfg28, _ := loadBuybackConfig(NewStateView(env.mgr.Get, env.mgr.Scan), protocol.Local20ChainID); bbCfg28.MaxSlippageBps != 300 {
		t.Fatalf("H=28 mixed high-risk proposal did not take effect: slip=%d", bbCfg28.MaxSlippageBps)
	}

	                                                                                                                               
	env.advanceTo(35, ts0)
	sv35 := NewStateView(env.mgr.Get, env.mgr.Scan)
	pending35, hasPending35, err := loadOraclePendingSplit(sv35, btcPair)
	if err != nil || !hasPending35 || pending35 == nil || pending35.EffectiveHeight != delayedSplitEffH {
		t.Fatalf("H=35 delayed split must persist KeyOraclePendingSplit(eff=%d), got ok=%v act=%+v err=%v", delayedSplitEffH, hasPending35, pending35, err)
	}
	if _, dueExists, _ := sv35.Get(keys.KeyOracleLifecycleDue(delayedSplitEffH, btcPair)); !dueExists {
		t.Fatalf("H=35 missing KeyOracleLifecycleDue(%d, %s)", delayedSplitEffH, btcPair)
	}
	posAt35, _ := (&svPositionStore{sv: sv35}).GetAllOpenPositions(btcPair)
	for _, p := range posAt35 {
		if p.Quantity.String() != "100000000" {
			t.Fatalf("H=35 delayed split applied prematurely before EffectiveHeight=%d: pos %s qty=%s", delayedSplitEffH, p.ID, p.Quantity)
		}
	}

	                                                                                                          
	dupSplitProp := formalV11Sign(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "duplicate concurrent pending split",
		OracleActions: []*pb.GovOracleAction{{
			Kind:           pb.GovOracleActionKind_GOV_ORACLE_CORPORATE_SPLIT,
			CorporateSplit: &pb.OracleCorporateSplitAction{Pair: btcPair, Numerator: "2", Denominator: "1", EffectiveHeight: 80},
		}},
	}}})
	rcs36 := env.commitNext(ts0+180, dupSplitProp)
	if rcs36[dupSplitProp.GetTxId()].Status == "SUCCEED" {
		t.Fatalf("concurrent second pending corporate split for %s must be rejected", btcPair)
	}

	                                                      
	env.advanceTo(delayedSplitEffH-1, ts0)
	for _, p := range func() []*future.Position {
		ps, _ := (&svPositionStore{sv: NewStateView(env.mgr.Get, env.mgr.Scan)}).GetAllOpenPositions(btcPair)
		return ps
	}() {
		if p.Quantity.String() != "100000000" {
			t.Fatalf("H=%d delayed split applied 1 block early: qty=%s", delayedSplitEffH-1, p.Quantity)
		}
	}

	                                                                                                                                              
	env.advanceTo(delayedSplitEffH, ts0)
	svPostSplit := NewStateView(env.mgr.Get, env.mgr.Scan)
	if _, stillPending, _ := loadOraclePendingSplit(svPostSplit, btcPair); stillPending {
		t.Fatalf("H=%d KeyOraclePendingSplit was not deleted after execution", delayedSplitEffH)
	}
	if _, dueLeft, _ := svPostSplit.Get(keys.KeyOracleLifecycleDue(delayedSplitEffH, btcPair)); dueLeft {
		t.Fatalf("H=%d KeyOracleLifecycleDue was not deleted after execution", delayedSplitEffH)
	}
	posPostSplit, err := (&svPositionStore{sv: svPostSplit}).GetAllOpenPositions(btcPair)
	if err != nil || len(posPostSplit) != 2 {
		t.Fatalf("expected 2 open BTC positions after split, got %d", len(posPostSplit))
	}
	for _, p := range posPostSplit {
		if p.Margin.Cmp(marginBeforeByID[p.ID]) != 0 {
			t.Fatalf("corporate split violated ΔMargin == 0 on pos %s: before=%s after=%s", p.ID, marginBeforeByID[p.ID], p.Margin)
		}
		if p.Quantity.String() != "400000000" {
			t.Fatalf("split pos %s qty=%s want 400000000", p.ID, p.Quantity)
		}
		if p.MarginBasisAmount.Cmp(p.Margin) != 0 || p.MarginBasisClosed.Sign() != 0 {
			t.Fatalf("split pos %s margin basis not reset: basis=%s/%s margin=%s", p.ID, p.MarginBasisAmount, p.MarginBasisClosed, p.Margin)
		}
	}
	if _, exists, _ := svPostSplit.Get(keys.KeyOracleFeedState(btcFeed)); exists {
		t.Fatalf("corporate split must invalidate KeyOracleFeedState(%s)", btcFeed)
	}
	if rtPost := env.marketRT(btcPair); rtPost.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START || rtPost.LastPriceHeight != 0 {
		t.Fatalf("corporate split must reset runtime to COLD_START with LastPriceHeight=0, got %+v", rtPost)
	}
	longOI, shortOI, okOI, _ := loadFutureMarketOI(svPostSplit, btcPair)
	if !okOI || longOI.String() != "400000000" || shortOI.String() != "400000000" {
		t.Fatalf("split OI mismatch: long=%s short=%s ok=%v", longOI, shortOI, okOI)
	}

	                                                                                                                                                          
	                                                                                                               
	svMark := NewStateView(env.mgr.Get, env.mgr.Scan)
	settlePrice := new(big.Int).Mul(big.NewInt(16000), one)
	svMark.Set(keys.KeyFutureMarkPrice(btcPair), settlePrice.Bytes())
	if _, err := env.mgr.SyncStateUpdates(env.height, writeOpsAsInterfaces(svMark.Diff())); err != nil {
		t.Fatal(err)
	}
	if env.exec.HotState != nil {
		env.exec.HotState.ApplyDiff(svMark.Diff())
	}
	poolBeforeDelist := env.bal(protocol.BuybackPoolAccount, assetid.ETHDAI)
	insBeforeDelist := env.insurance(btcPair)
	const orphanSplitEffH uint64 = 95
	const delistSettleH uint64 = 70
	orphanSplitProp := formalV11Sign(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "BTC pending split superseded by delist",
		OracleActions: []*pb.GovOracleAction{{
			Kind:           pb.GovOracleActionKind_GOV_ORACLE_CORPORATE_SPLIT,
			CorporateSplit: &pb.OracleCorporateSplitAction{Pair: btcPair, Numerator: "2", Denominator: "1", EffectiveHeight: orphanSplitEffH},
		}},
	}}})
	delistProp := formalV11Sign(t, v2Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v2Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v2Addr), Fee: "1000"},
		Title: "Delist BTC before pending split",
		OracleActions: []*pb.GovOracleAction{{
			Kind: pb.GovOracleActionKind_GOV_ORACLE_TRANSITION_DELIST, TargetPair: btcPair, TargetHeight: delistSettleH,
		}},
	}}})
	rcs41 := env.commitNext(ts0+205, orphanSplitProp, delistProp)
	if rcs41[orphanSplitProp.GetTxId()].Status != "SUCCEED" || rcs41[delistProp.GetTxId()].Status != "SUCCEED" {
		t.Fatalf("proposals 4/5 failed: p4=%+v p5=%+v", rcs41[orphanSplitProp.GetTxId()], rcs41[delistProp.GetTxId()])
	}
	                                                                                                                              
	env.commitNext(ts0+210,
		mkVote(v1Key, v1Addr, 4), mkVote(v2Key, v2Addr, 4), mkVote(v3Key, v3Addr, 4),
		mkVote(v1Key, v1Addr, 5), mkVote(v2Key, v2Addr, 5), mkVote(v3Key, v3Addr, 5),
	)
	env.advanceTo(62, ts0)
	sv62 := NewStateView(env.mgr.Get, env.mgr.Scan)
	if _, hasPend62, _ := loadOraclePendingSplit(sv62, btcPair); !hasPend62 {
		t.Fatalf("H=62 expected pending split before delist settlement")
	}
	if _, due95, _ := sv62.Get(keys.KeyOracleLifecycleDue(orphanSplitEffH, btcPair)); !due95 {
		t.Fatalf("H=62 expected lifecycle due for pending split at H=%d", orphanSplitEffH)
	}

	env.advanceTo(delistSettleH, ts0)

	svDelisted := NewStateView(env.mgr.Get, env.mgr.Scan)
	if posDelisted, _ := (&svPositionStore{sv: svDelisted}).GetAllOpenPositions(btcPair); len(posDelisted) != 0 {
		t.Fatalf("delisting left %d open positions", len(posDelisted))
	}
	if lOI, sOI, _, _ := loadFutureMarketOI(svDelisted, btcPair); lOI.Sign() != 0 || sOI.Sign() != 0 {
		t.Fatalf("delisting left non-zero OI: (%s,%s)", lOI, sOI)
	}
	if env.insurance(btcPair).Sign() != 0 {
		t.Fatalf("delisting left non-zero insurance fund")
	}
	if _, pendLeft, _ := loadOraclePendingSplit(svDelisted, btcPair); pendLeft {
		t.Fatalf("delisting left orphan KeyOraclePendingSplit for %s", btcPair)
	}
	if _, dueLeft, _ := svDelisted.Get(keys.KeyOracleLifecycleDue(orphanSplitEffH, btcPair)); dueLeft {
		t.Fatalf("delisting left orphan KeyOracleLifecycleDue(%d, %s)", orphanSplitEffH, btcPair)
	}
	if insBeforeDelist.Sign() > 0 && env.bal(protocol.BuybackPoolAccount, assetid.ETHDAI).Cmp(poolBeforeDelist) <= 0 {
		t.Fatalf("delisting residual insurance fund was not swept to buyback pool")
	}
	if mktDelisted, _, _ := loadOracleMarket(svDelisted, btcPair); mktDelisted.Status != pb.OracleMarketStatus_ORACLE_MARKET_DELISTED {
		t.Fatalf("expected DELISTED, got %v", mktDelisted.Status)
	}
	for _, k := range []string{
		keys.KeyFutureMarkPrice(btcPair),
		keys.KeyFutureSettleMarkPrice(btcPair),
		keys.KeyFutureSpotEMA(btcPair),
		keys.KeyFutureEMA(btcPair),
		keys.KeyFutureEMAHeights(btcPair),
		keys.KeyFutureLastPrice(btcPair),
		keys.KeyFutureCumulativeFunding(btcPair),
		keys.KeyFutureFundingRate(btcPair),
		keys.KeySpotLastPrice(btcPair),
		keys.KeyFutureLiqIndexBackfillDone(btcPair),
	} {
		if _, exists, _ := svDelisted.Get(k); exists {
			t.Fatalf("delisting did not delete consensus key %s", k)
		}
	}
}

                                                                                                                                               

func TestFormalOracleBuybackV11WaterlineIocEmaAndPhase2RentSweepVM(t *testing.T) {
	v1Key, v1Addr := formalV11GenKey(t)
	v2Key, v2Addr := formalV11GenKey(t)
	v3Key, v3Addr := formalV11GenKey(t)
	makerKey, makerAddr := formalV11GenKey(t)
	takerKey, takerAddr := formalV11GenKey(t)
	_, rentUserAddr := formalV11GenKey(t)

	one := protocol.OracleWAD
	btcPair := protocol.OraclePerpPair("BTC")
	btcFeed := protocol.OracleCryptoFeedID("BTC")
	fbDaiPair := utils.GeneratePairKey(assetid.FB, assetid.ETHDAI)
	btcP := new(big.Int).Mul(big.NewInt(60000), one)
	fbPrice := new(big.Int).Mul(big.NewInt(2), one)
	fbPriceHi := new(big.Int).Mul(big.NewInt(3), one)

	env := newFormalV11Env(t, "fv11-buyback-vm", protocol.Local20ChainID, func(sv StateView, proposer string) {
		formalV11SeedMiner(t, sv, proposer, 1, v1Addr, 10)
		formalV11SeedMiner(t, sv, proposer, 2, v2Addr, 10)
		formalV11SeedMiner(t, sv, proposer, 3, v3Addr, 10)
		for _, a := range []string{makerAddr, takerAddr} {
			formalV11TransferFromProposer(sv, proposer, a, assetid.FB, big.NewInt(200_000_000_000))
			formalV11TransferFromProposer(sv, proposer, a, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(500_000), one))
		}
		formalV11TransferFromProposer(sv, proposer, rentUserAddr, assetid.FB, big.NewInt(850))
		formalV11TransferFromProposer(sv, proposer, rentUserAddr, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(25), one))
	})

	const ts0 int64 = 1704124800
	env.commitNext(ts0)            
	env.commitNext(ts0 + 5)               
	env.commitNext(ts0 + 10)       
	                                                                                                       
	env.commitNext(ts0+15,
		formalV11BuildRouteAReportTx(t, v1Key, v1Addr, protocol.Local20ChainID, 2, ts0+15, formalV11Quote(btcFeed, btcP)),
		formalV11BuildRouteAReportTx(t, v2Key, v2Addr, protocol.Local20ChainID, 2, ts0+15, formalV11Quote(btcFeed, btcP)),
		formalV11BuildRouteAReportTx(t, v3Key, v3Addr, protocol.Local20ChainID, 2, ts0+15, formalV11Quote(btcFeed, btcP)),
	)
	if rt4 := env.marketRT(btcPair); rt4.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START {
		t.Fatalf("H=4 first block must stay COLD_START before tail settlement, got %+v", rt4)
	}
	env.commitNext(ts0 + 20)                                 
	if rt5 := env.marketRT(btcPair); rt5.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_NONE {
		t.Fatalf("H=5 tail block must settle BTC to PROTECT_NONE, got %+v", rt5)
	}
	env.commitNext(ts0 + 25)       

	                                                                                
	svSF := NewStateView(env.mgr.Get, env.mgr.Scan)
	if err := (&svInsuranceFund{sv: svSF}).AddShortfall(btcPair, new(big.Int).Mul(big.NewInt(100), one)); err != nil {
		t.Fatal(err)
	}
	if _, err := env.mgr.SyncStateUpdates(env.height, writeOpsAsInterfaces(svSF.Diff())); err != nil {
		t.Fatal(err)
	}
	if env.exec.HotState != nil {
		env.exec.HotState.ApplyDiff(svSF.Diff())
	}
	poolBeforeSF := env.bal(protocol.BuybackPoolAccount, assetid.ETHDAI)
	insBeforeSF := env.insurance(btcPair)
	sfMaker := formalV11Sign(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Short), Quantity: "100000000", Price: btcP.String(), Leverage: 10,
	}}})
	sfTaker := formalV11Sign(t, takerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: &pb.BaseMessage{FromAddress: takerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(takerAddr), Fee: "1000"},
		Pair: btcPair, Side: int32(future.Long), Quantity: "100000000", Price: btcP.String(), Leverage: 10,
	}}})
	rcsSF := env.commitNext(ts0+30, sfMaker, sfTaker)       
	if rcsSF[sfMaker.GetTxId()].Status != "SUCCEED" || rcsSF[sfTaker.GetTxId()].Status != "SUCCEED" {
		t.Fatalf("shortfall trade failed: m=%+v t=%+v", rcsSF[sfMaker.GetTxId()], rcsSF[sfTaker.GetTxId()])
	}
	if env.bal(protocol.BuybackPoolAccount, assetid.ETHDAI).Cmp(poolBeforeSF) != 0 {
		t.Fatalf("shortfall > 0 leaked fee into buyback pool")
	}
	if env.insurance(btcPair).Cmp(insBeforeSF) <= 0 {
		t.Fatalf("shortfall > 0 must route 100%% net fee to insurance fund")
	}

	                                                                                                                                        
	svClr := NewStateView(env.mgr.Get, env.mgr.Scan)
	svClr.Del(keys.KeyFutureInsuranceShortfall(btcPair))
	if _, err := env.mgr.SyncStateUpdates(env.height, writeOpsAsInterfaces(svClr.Diff())); err != nil {
		t.Fatal(err)
	}
	if env.exec.HotState != nil {
		env.exec.HotState.ApplyDiff(svClr.Diff())
	}
	poolBeforeSplit := env.bal(protocol.BuybackPoolAccount, assetid.ETHDAI)
	insBeforeSplit := env.insurance(btcPair)

	env.commitNext(ts0+35,       
		formalV11Sign(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
			Pair: btcPair, Side: int32(future.Short), Quantity: "100000000", Price: btcP.String(), Leverage: 10,
		}}}),
		formalV11Sign(t, takerKey, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: &pb.BaseMessage{FromAddress: takerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(takerAddr), Fee: "1000"},
			Pair: btcPair, Side: int32(future.Long), Quantity: "100000000", Price: btcP.String(), Leverage: 10,
		}}}),
		formalV11Sign(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
			Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
			BaseToken: assetid.FB, QuoteToken: assetid.ETHDAI, Op: pb.OrderOp_ADD, Side: pb.OrderSide_SELL,
			Amount: "10000000000", Price: fbPrice.String(),
		}}}),
		formalV11Sign(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
			Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
			BaseToken: assetid.FB, QuoteToken: assetid.ETHDAI, Op: pb.OrderOp_ADD, Side: pb.OrderSide_SELL,
			Amount: "10000000000", Price: fbPriceHi.String(),
		}}}),
		formalV11Sign(t, takerKey, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
			Base: &pb.BaseMessage{FromAddress: takerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(takerAddr), Fee: "1000"},
			BaseToken: assetid.FB, QuoteToken: assetid.ETHDAI, Op: pb.OrderOp_ADD, Side: pb.OrderSide_BUY,
			Amount: "5000000000", Price: fbPrice.String(),
		}}}),
	)
	gotInsDelta := new(big.Int).Sub(env.insurance(btcPair), insBeforeSplit)
	gotBuyDelta := new(big.Int).Sub(env.bal(protocol.BuybackPoolAccount, assetid.ETHDAI), poolBeforeSplit)
	wantHalf := new(big.Int).Mul(big.NewInt(6), one)
	if gotInsDelta.Cmp(wantHalf) != 0 || gotBuyDelta.Cmp(wantHalf) != 0 {
		t.Fatalf("low-waterline 50/50 split mismatch: ins=%s buy=%s want=(%s,%s)", gotInsDelta, gotBuyDelta, wantHalf, wantHalf)
	}
	if st8 := env.buybackState(); st8.SpotRefEmaWad != fbPrice.String() || st8.AnchorSampleCount != 1 {
		t.Fatalf("expected EMA=2 DAI sample=1 at H=8, got %+v", st8)
	}

	                                                                                                           
	fbPriceSelf := new(big.Int).Quo(new(big.Int).Mul(big.NewInt(18), one), big.NewInt(10))
	selfSell := formalV11Sign(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		BaseToken: assetid.FB, QuoteToken: assetid.ETHDAI, Op: pb.OrderOp_ADD, Side: pb.OrderSide_SELL,
		Amount: "1000000000", Price: fbPriceSelf.String(),
	}}})
	selfBuy := formalV11Sign(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		BaseToken: assetid.FB, QuoteToken: assetid.ETHDAI, Op: pb.OrderOp_ADD, Side: pb.OrderSide_BUY,
		Amount: "1000000000", Price: fbPriceSelf.String(),
	}}})
	rcs9 := env.commitNext(ts0+40, selfSell, selfBuy)
	if rcs9[selfSell.GetTxId()].Status != "SUCCEED" || rcs9[selfBuy.GetTxId()].Status != "SUCCEED" {
		t.Fatalf("self-trade txs failed")
	}
	if st9 := env.buybackState(); st9.SpotRefEmaWad != fbPrice.String() || st9.AnchorSampleCount != 1 {
		t.Fatalf("self-trade polluted SpotRefEmaWad: %+v", st9)
	}

	                                                                                                                        
	svPrep10 := NewStateView(env.mgr.Get, env.mgr.Scan)
	formalV11TransferFromProposer(svPrep10, env.proposer, protocol.BuybackPoolAccount, assetid.ETHDAI, new(big.Int).Mul(big.NewInt(150), one))
	rentStateRaw, err := json.Marshal(&rent.RentState{
		Version: 1, Owner: rentUserAddr, LastSettledHeight: 1, LastAccruedHeight: 1,
		ExpireHeight: 10, NominalFB: "850",
	})
	if err != nil {
		t.Fatal(err)
	}
	svPrep10.Set(keys.KeyRentState(rentUserAddr), rentStateRaw)
	svPrep10.Set(keys.KeyRentExpiry(10, rentUserAddr), []byte(rentUserAddr))
	if _, err := env.mgr.SyncStateUpdates(env.height, writeOpsAsInterfaces(svPrep10.Diff())); err != nil {
		t.Fatal(err)
	}
	if env.exec.HotState != nil {
		env.exec.HotState.ApplyDiff(svPrep10.Diff())
	}

	supplyBefore10 := env.supply(assetid.FB)
	proposerFBBefore10 := env.bal(env.proposer, assetid.FB)
	makerFBBefore10 := env.bal(makerAddr, assetid.FB)
	poolBefore10 := env.bal(protocol.BuybackPoolAccount, assetid.ETHDAI)
	stBefore10 := env.buybackState()

	                                                                                                                                             
	env.commitNext(ts0 + 45)

	stAfter10 := env.buybackState()
	if stAfter10.SpotRefEmaWad != stBefore10.SpotRefEmaWad ||
		stAfter10.AnchorSampleCount != stBefore10.AnchorSampleCount ||
		stAfter10.LastAnchorHeight != stBefore10.LastAnchorHeight {
		t.Fatalf("buyback IOC polluted spot ref EMA: before=%+v after=%+v", stBefore10, stAfter10)
	}
	wantSpent := new(big.Int).Mul(big.NewInt(100), one)
	grossFB := big.NewInt(5_000_000_000)
	wantTakerFee := new(big.Int).Quo(new(big.Int).Mul(grossFB, big.NewInt(5)), big.NewInt(10000))
	wantMakerReb := new(big.Int).Quo(new(big.Int).Mul(wantTakerFee, big.NewInt(4)), big.NewInt(5))
	wantPropFee := new(big.Int).Sub(wantTakerFee, wantMakerReb)
	wantBuybackBurn := new(big.Int).Sub(grossFB, wantTakerFee)

	if stAfter10.TotalDaiSpent != wantSpent.String() || stAfter10.TotalFbBurnedBuyback != wantBuybackBurn.String() {
		t.Fatalf("buyback totals mismatch: spent=%s burned=%s want=(%s,%s)", stAfter10.TotalDaiSpent, stAfter10.TotalFbBurnedBuyback, wantSpent, wantBuybackBurn)
	}
	if gotMakerDelta := new(big.Int).Sub(env.bal(makerAddr, assetid.FB), makerFBBefore10); gotMakerDelta.Cmp(wantMakerReb) != 0 {
		t.Fatalf("spot maker 4bps rebate=%s want=%s", gotMakerDelta, wantMakerReb)
	}
	rew10 := CalculateBlockRewardForChain(protocol.Local20ChainID, 10)
	if gotPropDelta := new(big.Int).Sub(env.bal(env.proposer, assetid.FB), proposerFBBefore10); gotPropDelta.Cmp(new(big.Int).Add(rew10, wantPropFee)) != 0 {
		t.Fatalf("proposer FB delta=%s want=%s", gotPropDelta, new(big.Int).Add(rew10, wantPropFee))
	}
	if env.bal(protocol.BuybackPoolAccount, assetid.FB).Sign() != 0 || env.frozenBal(protocol.BuybackPoolAccount, assetid.ETHDAI).Sign() != 0 {
		t.Fatalf("buyback pool left FB or frozen ETH.DAI dust")
	}
	if buyOrders, _ := env.mgr.Scan(keys.KeyOrderPriceIndexPrefix(fbDaiPair, pb.OrderSide_BUY, false)); len(buyOrders) != 0 {
		t.Fatalf("buyback IOC left %d resting buy orders", len(buyOrders))
	}
	if env.bal(rent.RecycleFundAccount, assetid.FB).Sign() != 0 || env.bal(rent.RecycleFundAccount, assetid.ETHDAI).Sign() != 0 {
		t.Fatalf("Phase 2 rent recycle fund not fully swept")
	}
	rentSweptDAI := new(big.Int).Mul(big.NewInt(25), one)
	rentBurnedFB := big.NewInt(850)
	wantPoolAfter10 := new(big.Int).Add(new(big.Int).Sub(poolBefore10, wantSpent), rentSweptDAI)
	if gotPool := env.bal(protocol.BuybackPoolAccount, assetid.ETHDAI); gotPool.Cmp(wantPoolAfter10) != 0 {
		t.Fatalf("buyback pool DAI=%s want=%s", gotPool, wantPoolAfter10)
	}
	wantSupply10 := new(big.Int).Sub(new(big.Int).Sub(new(big.Int).Add(supplyBefore10, rew10), wantBuybackBurn), rentBurnedFB)
	if gotSup := env.supply(assetid.FB); gotSup.Cmp(wantSupply10) != 0 {
		t.Fatalf("FB TotalSupply=%s want=%s", gotSup, wantSupply10)
	}

	                                                                                                                                     
	                                                                                                                                                     
	                                                                                                                                                        
	                                                                                                         
	restockSell := formalV11Sign(t, makerKey, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
		Base: &pb.BaseMessage{FromAddress: makerAddr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(makerAddr), Fee: "1000"},
		BaseToken: assetid.FB, QuoteToken: assetid.ETHDAI, Op: pb.OrderOp_ADD, Side: pb.OrderSide_SELL,
		Amount: "2000000000", Price: fbPrice.String(),
	}}})
	rcs11 := env.commitNext(ts0+50, restockSell)
	if rcs11[restockSell.GetTxId()].Status != "SUCCEED" {
		t.Fatalf("H=11 restock sell order failed: %+v", rcs11[restockSell.GetTxId()])
	}

	svLongGap := NewStateView(env.mgr.Get, env.mgr.Scan)
	svLongGap.(*overlayStateView).BindNetworkChainID(protocol.Local20ChainID)
	bbCfgLong, _ := loadBuybackConfig(svLongGap, protocol.Local20ChainID)
	longGapH := stAfter10.LastAnchorHeight + 100020
	if rem := longGapH % bbCfgLong.IntervalBlocks; rem != 0 {
		longGapH += bbCfgLong.IntervalBlocks - rem
	}
	svLongGap.(*overlayStateView).BindExecutionHeight(longGapH)

	supplyBeforeLong := env.supply(assetid.FB)
	poolBeforeLong := env.bal(protocol.BuybackPoolAccount, assetid.ETHDAI)
	var longSpotFees spotFeeTotals
	statsLong, err := processBuybackBlockHooks(svLongGap, longGapH, true, nil, &longSpotFees)
	if err != nil || statsLong.Skipped || !statsLong.Executed {
		t.Fatalf("long quiet gap buyback at H=%d must execute under Plan A, got stats=%+v err=%v", longGapH, statsLong, err)
	}
	if err := longSpotFees.pay(svLongGap, env.proposer, env.proposer, longGapH); err != nil {
		t.Fatalf("pay spot fees for long-gap buyback: %v", err)
	}
	AuditGlobalConservationDiff(svLongGap.Diff(), longGapH, env.mgr.Get)

	wantLongSpent := new(big.Int).Mul(big.NewInt(40), one)                                                       
	longGrossFB := big.NewInt(2_000_000_000)
	longTakerFee := new(big.Int).Quo(new(big.Int).Mul(longGrossFB, big.NewInt(5)), big.NewInt(10000))
	wantLongBurn := new(big.Int).Sub(longGrossFB, longTakerFee)
	if statsLong.DAISpent != wantLongSpent.String() || statsLong.FBBurned != wantLongBurn.String() {
		t.Fatalf("long-gap buyback stats mismatch: spent=%s burned=%s want=(%s,%s)", statsLong.DAISpent, statsLong.FBBurned, wantLongSpent, wantLongBurn)
	}
	gotPoolLong, _ := parseBalanceStrict("longPool", GetBalance(svLongGap, protocol.BuybackPoolAccount, assetid.ETHDAI).Balance)
	if gotPoolLong.Cmp(new(big.Int).Sub(poolBeforeLong, wantLongSpent)) != 0 {
		t.Fatalf("long-gap pool DAI=%s want=%s", gotPoolLong, new(big.Int).Sub(poolBeforeLong, wantLongSpent))
	}
	rawTokLong, _, _ := svLongGap.Get(keys.KeyToken(assetid.FB))
	var tokLong pb.Token
	_ = unmarshalProtoCompat(rawTokLong, &tokLong)
	gotSupLong, _ := parseBalanceStrict("longSup", tokLong.TotalSupply)
	if gotSupLong.Cmp(new(big.Int).Sub(supplyBeforeLong, wantLongBurn)) != 0 {
		t.Fatalf("long-gap FB TotalSupply=%s want=%s", gotSupLong, new(big.Int).Sub(supplyBeforeLong, wantLongBurn))
	}
	                                                                                                        
	stLong, _ := loadBuybackState(svLongGap)
	if pLowBal := buyback.PlanPeriodicBuyback(big.NewInt(1), bbCfgLong, stLong, longGapH); pLowBal.ShouldExec || pLowBal.SkipReason != buyback.SkipBelowMinQuote {
		t.Fatalf("below min quote at long-gap H=%d must return SkipBelowMinQuote, got %+v", longGapH, pLowBal)
	}
}

                                                                                       

type vmITFBig struct {
	V string `json:"#bigint"`
}

func (b vmITFBig) Int64() int64 {
	v, err := strconv.ParseInt(b.V, 10, 64)
	if err != nil {
		panic("invalid vm itf bigint: " + b.V)
	}
	return v
}

type vmITFState struct {
	Height        vmITFBig `json:"height"`
	Edge          vmITFBig `json:"edge"`
	LastOp        vmITFBig `json:"lastOp"`
	V11Active     bool     `json:"v11Active"`
	TotalSupplyFb vmITFBig `json:"totalSupplyFb"`
	CumBurnedFb   vmITFBig `json:"cumBurnedFb"`
	InitTotalFb   vmITFBig `json:"initTotalFb"`
}

func TestFormalOracleBuybackV11ITFEndToEndReplayVM(t *testing.T) {
	tracePath := os.Getenv(formalV11OracleBuybackITFEnv)
	if tracePath == "" {
		if protocol.V11Active(protocol.ProductionChainID, protocol.ProductionV11ActivationHeight-1) {
			t.Fatalf("mainnet v1.1 activated early")
		}
		if protocol.GovExecutionDelayForRisk(protocol.ProductionChainID, true) < 17280 {
			t.Fatalf("mainnet high-risk delay < 17280")
		}
		return
	}
	trace, err := itftrace.Load(tracePath)
	if err != nil {
		t.Fatalf("load VM ITF trace %s: %v", tracePath, err)
	}
	if len(trace.States) != 50 {
		t.Fatalf("VM ITF state count=%d want 50 (49 edges)", len(trace.States))
	}

	decode := func(st itftrace.State) vmITFState {
		raw, err := json.Marshal(st.Values)
		if err != nil {
			t.Fatal(err)
		}
		var out vmITFState
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	vKey, vAddr := formalV11GenKey(t)
	sv := NewStateView(
		func(string) ([]byte, error) { return nil, nil },
		func(string) (map[string][]byte, error) { return map[string][]byte{}, nil },
	)
	sv.(*overlayStateView).BindNetworkChainID(protocol.Local20ChainID)
	sv.(*overlayStateView).BindExecutionHeight(1)
	one := protocol.OracleWAD
	sv.Set(keys.KeyToken(assetid.FB), mustMarshalProto(t, &pb.Token{Address: assetid.FB, TotalSupply: "100000000000", Type: pb.TokenType_TOKEN_NATIVE}))
	sv.Set(keys.KeyToken(assetid.ETHDAI), mustMarshalProto(t, &pb.Token{Address: assetid.ETHDAI, TotalSupply: new(big.Int).Mul(big.NewInt(100000), one).String(), Type: pb.TokenType_TOKEN_BRIDGED}))
	sv.Set(keys.KeyAccount(vAddr), mustMarshalProto(t, &pb.Account{Address: vAddr, Index: 1, IsMiner: true}))
	mRaw, _ := json.Marshal(&liveness.MinerInfo{Index: 1, Address: vAddr, State: liveness.StateActive, Stake: 10 * protocol.MinMinerStakeRaw, MaturedStake: 10 * protocol.MinMinerStakeRaw})
	sv.Set(keys.KeyLivenessMiner(1), mRaw)
	SetBalance(sv, vAddr, assetid.FB, &pb.TokenBalance{Balance: "99999997000"})
	SetBalance(sv, rent.RecycleFundAccount, assetid.FB, &pb.TokenBalance{Balance: "3000"})
	SetBalance(sv, vAddr, assetid.ETHDAI, &pb.TokenBalance{Balance: new(big.Int).Mul(big.NewInt(99920), one).String()})
	SetBalance(sv, rent.RecycleFundAccount, assetid.ETHDAI, &pb.TokenBalance{Balance: new(big.Int).Mul(big.NewInt(80), one).String()})

	btcPair := protocol.OraclePerpPair("BTC")
	aaplPair := protocol.OraclePerpPair("NVDA")
	replayed := 0
	for i := 1; i < len(trace.States); i++ {
		cur := decode(trace.States[i])
		edge := i - 1
		h := uint64(cur.Height.Int64())
		sv.(*overlayStateView).BindExecutionHeight(h)

		if cur.TotalSupplyFb.Int64()+cur.CumBurnedFb.Int64() != cur.InitTotalFb.Int64() {
			t.Fatalf("edge %d ITF FB conservation broken", edge)
		}
		if cur.V11Active && !protocol.V11Active(protocol.Local20ChainID, h) {
			t.Fatalf("edge %d model v11Active=true but production inactive at h=%d", edge, h)
		}

		switch cur.LastOp.Int64() {
		case 1:                             
			if err := migrateV11(sv, protocol.Local20ChainID, h); err != nil {
				t.Fatalf("edge %d migrateV11 failed: %v", edge, err)
			}
			if GetBalance(sv, rent.RecycleFundAccount, assetid.FB).Balance != "0" {
				t.Fatalf("edge %d migrateV11 did not burn recycle FB", edge)
			}
			if GetBalance(sv, protocol.BuybackPoolAccount, assetid.ETHDAI).Balance != new(big.Int).Mul(big.NewInt(80), one).String() {
				t.Fatalf("edge %d migrateV11 did not sweep recycle DAI", edge)
			}

		case 3:                                                                                
			emptyTx := &pb.AnyTx{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{
				Base:  &pb.BaseMessage{TxId: "itf-empty-rep", FromAddress: vAddr, ExecutedHeight: h, ChainId: protocol.Local20ChainID, Fee: "1000"},
				Round: h / protocol.Local20OracleRoundIntervalBlocks,
			}}}
			if _, rc, err := (&OracleReportTxHandler{}).DryRun(emptyTx, sv); err == nil || rc.Status == "SUCCEED" {
				t.Fatalf("edge %d empty OracleReportTx unexpectedly succeeded", edge)
			}

		case 8:                 
			switch edge {
			case 17, 18:
				if !protocol.IsHighRiskGovOracleAction(pb.GovOracleActionKind_GOV_ORACLE_UPDATE_BUYBACK_CFG) {
					t.Fatalf("edge %d UPDATE_BUYBACK_CFG must be high-risk", edge)
				}
				if edge == 18 {
					cfg := buyback.DefaultBuybackConfig(protocol.Local20ChainID)
					cfg.MaxSlippageBps = 200
					tx := formalV11Sign(t, vKey, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
						Base:  &pb.BaseMessage{TxId: "itf-p1", FromAddress: vAddr, ExecutedHeight: h, ChainId: protocol.Local20ChainID, Fee: "1000"},
						Title: "itf mixed high-risk",
						OracleActions: []*pb.GovOracleAction{{
							Kind: pb.GovOracleActionKind_GOV_ORACLE_UPDATE_BUYBACK_CFG, BuybackCfg: cfg,
						}},
					}}})
					if _, rc, err := (&GovProposalTxHandler{}).DryRun(tx, sv); err != nil || rc.Status != "SUCCEED" {
						t.Fatalf("edge 18 high-risk proposal rejected: rc=%+v err=%v", rc, err)
					}
				}
			case 20:
				tx := formalV11Sign(t, vKey, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
					Base:  &pb.BaseMessage{TxId: "itf-p2", FromAddress: vAddr, ExecutedHeight: h, ChainId: protocol.Local20ChainID, Fee: "1000"},
					Title: "itf emergency halt",
					OracleActions: []*pb.GovOracleAction{{
						Kind: pb.GovOracleActionKind_GOV_ORACLE_EMERGENCY_HALT, TargetPair: aaplPair, HaltFlag: true,
					}},
				}}})
				if _, rc, err := (&GovProposalTxHandler{}).DryRun(tx, sv); err != nil || rc.Status != "SUCCEED" {
					t.Fatalf("edge 20 emergency halt rejected: rc=%+v err=%v", rc, err)
				}
			case 33:                                             
				tx := formalV11Sign(t, vKey, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
					Base:  &pb.BaseMessage{TxId: "itf-bad-unhalt", FromAddress: vAddr, ExecutedHeight: h, ChainId: protocol.Local20ChainID, Fee: "1000"},
					Title: "itf illegal unhalt",
					OracleActions: []*pb.GovOracleAction{{
						Kind: pb.GovOracleActionKind_GOV_ORACLE_EMERGENCY_HALT, TargetPair: aaplPair, HaltFlag: false,
					}},
				}}})
				if _, rc, err := (&GovProposalTxHandler{}).DryRun(tx, sv); err == nil || rc.Status == "SUCCEED" {
					t.Fatalf("edge 33 illegal unhalt unexpectedly accepted")
				}
			case 35:                                                              
				mCur, _, _ := loadOracleMarket(sv, btcPair)
				mBad := proto.Clone(mCur).(*pb.OracleMarket)
				mBad.InsuranceFloor = "1"
				tx := formalV11Sign(t, vKey, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
					Base:  &pb.BaseMessage{TxId: "itf-bad-floor", FromAddress: vAddr, ExecutedHeight: h, ChainId: protocol.Local20ChainID, Fee: "1000"},
					Title: "itf illegal lower floor",
					OracleActions: []*pb.GovOracleAction{{
						Kind: pb.GovOracleActionKind_GOV_ORACLE_UPDATE_MARKET_SAFE, Market: mBad,
					}},
				}}})
				if _, rc, err := (&GovProposalTxHandler{}).DryRun(tx, sv); err == nil || rc.Status == "SUCCEED" {
					t.Fatalf("edge 35 illegal UPDATE_MARKET_SAFE lower floor unexpectedly accepted")
				}
			}

		case 9:                                                                                       
			if edge == 19 || edge == 21 {
				pid := uint64(1)
				wantDelay := protocol.Local20GovHighRiskExecDelayBlocks
				if edge == 21 {
					pid = 2
					wantDelay = protocol.Local20GovExecutionDelayBlocks
				}
				vtx := formalV11Sign(t, vKey, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
					Base: &pb.BaseMessage{TxId: fmt.Sprintf("itf-v-%d", pid), FromAddress: vAddr, ExecutedHeight: h, ChainId: protocol.Local20ChainID, Fee: "1000"},
					ProposalId: pid, Option: pb.GovVoteOption_GOV_VOTE_YES,
				}}})
				if _, rc, err := (&GovVoteTxHandler{}).DryRun(vtx, sv); err != nil || rc.Status != "SUCCEED" {
					t.Fatalf("edge %d gov vote failed: rc=%+v err=%v", edge, rc, err)
				}
				rawP, _, _ := sv.Get(keys.KeyGovProposal(pid))
				var gp pb.GovProposal
				_ = proto.Unmarshal(rawP, &gp)
				if gp.Status != pb.GovProposalStatus_GOV_PROPOSAL_LOCKED || gp.ExecuteHeight != h+wantDelay {
					t.Fatalf("edge %d prop %d lock mismatch: status=%v execH=%d want=%d", edge, pid, gp.Status, gp.ExecuteHeight, h+wantDelay)
				}
			}
		}

		replayed++
	}
	if replayed != 49 {
		t.Fatalf("replayed %d VM ITF edges, want 49", replayed)
	}
}

                                                                                                                                                          

func TestFormalOracleBuybackV11LegacyDelistAndThreeBranchInsuranceVM(t *testing.T) {
	v1Key, v1Addr := formalV11GenKey(t)
	v2Key, v2Addr := formalV11GenKey(t)
	v3Key, v3Addr := formalV11GenKey(t)
	_, longAddr := formalV11GenKey(t)
	_, shortAddr := formalV11GenKey(t)

	one := protocol.OracleWAD
	legDAIPair := utils.GeneratePairKey("LEGDAI", assetid.ETHDAI)
	legFBPair := utils.GeneratePairKey("LEGFB", assetid.FB)
	legUSDTPair := utils.GeneratePairKey("LEGUSDT", assetid.ETHUSDT)

	insDAI := new(big.Int).Mul(big.NewInt(200), one)
	insFB := big.NewInt(500_000_000)        
	insUSDT := big.NewInt(300_000_000)                             

	seedLegacyWithPositions := func(sv StateView, proposer, base, quote, pair string, margin, entryP, markP, insAmt *big.Int) {
		encID, err := protocol.EncodeMarketIdentity(base, quote)
		if err != nil {
			t.Fatal(err)
		}
		sv.Set(keys.KeyFutureMarketConfig(pair), encID)
		sv.Set(keys.KeyFutureMarkPrice(pair), markP.Bytes())

		                                                                                     
		pRec := GetBalance(sv, proposer, quote)
		pCur, _ := parseBalanceStrict("proposer", pRec.Balance)
		deduct := new(big.Int).Add(new(big.Int).Mul(margin, big.NewInt(2)), insAmt)
		pRec.Balance = new(big.Int).Sub(pCur, deduct).String()
		SetBalance(sv, proposer, quote, pRec)

		posStore := &svPositionStore{sv: sv}
		for i, ownerSide := range []struct {
			owner string
			side  future.Side
		}{{longAddr, future.Long}, {shortAddr, future.Short}} {
			if err := posStore.SetPosition(&future.Position{
				ID: fmt.Sprintf("leg-%s-%d", base, i), Owner: ownerSide.owner, Pair: pair, Side: ownerSide.side,
				EntryPrice: new(big.Int).Set(entryP), Quantity: big.NewInt(100_000_000),
				Margin: new(big.Int).Set(margin), Status: future.StatusOpen, OpenHeight: 0,
			}); err != nil {
				t.Fatal(err)
			}
		}
		if err := (&svInsuranceFund{sv: sv}).SetBalance(pair, insAmt); err != nil {
			t.Fatal(err)
		}
		if err := saveFutureMarketOI(sv, pair, big.NewInt(100_000_000), big.NewInt(100_000_000)); err != nil {
			t.Fatal(err)
		}
	}

	env := newFormalV11Env(t, "fv11-legacy-delist", protocol.Local20ChainID, func(sv StateView, proposer string) {
		formalV11SeedMiner(t, sv, proposer, 1, v1Addr, 10)
		formalV11SeedMiner(t, sv, proposer, 2, v2Addr, 10)
		formalV11SeedMiner(t, sv, proposer, 3, v3Addr, 10)
		for _, a := range []string{longAddr, shortAddr} {
			formalV11TransferFromProposer(sv, proposer, a, assetid.FB, big.NewInt(50_000_000_000))
		}
		                                                    
		initUSDT := big.NewInt(1_000_000_000_000)
		sv.Set(keys.KeyToken(assetid.ETHUSDT), mustMarshalProto(t, &pb.Token{
			Address: assetid.ETHUSDT, TotalSupply: initUSDT.String(), Owner: "0x0",
			Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: "eth", NativeContract: "0xdac17f958d2ee523a2206206994597c13d831ec7",
		}))
		SetBalance(sv, proposer, assetid.ETHUSDT, &pb.TokenBalance{Balance: initUSDT.String()})

		                                                                                                                                                       
		seedLegacyWithPositions(sv, proposer, "LEGDAI", assetid.ETHDAI, legDAIPair,
			new(big.Int).Mul(big.NewInt(1000), one), new(big.Int).Mul(big.NewInt(100), one), new(big.Int).Mul(big.NewInt(120), one), insDAI)
		seedLegacyWithPositions(sv, proposer, "LEGFB", assetid.FB, legFBPair,
			big.NewInt(10_000_000_000), big.NewInt(1_000_000_000), big.NewInt(1_200_000_000), insFB)
		seedLegacyWithPositions(sv, proposer, "LEGUSDT", assetid.ETHUSDT, legUSDTPair,
			big.NewInt(1_000_000_000), big.NewInt(100_000_000), big.NewInt(120_000_000), insUSDT)
	})

	const ts0 int64 = 1704124800
	env.commitNext(ts0)           
	env.commitNext(ts0 + 5)                                                                                                    
	sv2 := NewStateView(env.mgr.Get, env.mgr.Scan)
	for _, pair := range []string{legDAIPair, legFBPair, legUSDTPair} {
		m, ok, err := loadOracleMarket(sv2, pair)
		if err != nil || !ok || m == nil || !m.LegacyUnpermissioned || m.Status != pb.OracleMarketStatus_ORACLE_MARKET_REDUCE_ONLY {
			t.Fatalf("H=2 legacy market %s expected LegacyUnpermissioned+REDUCE_ONLY, got ok=%v m=%+v err=%v", pair, ok, m, err)
		}
	}

	                                                                                                                           
	const settleH uint64 = 28
	delistAll := formalV11Sign(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "Scheduled delist 3 legacy markets",
		OracleActions: []*pb.GovOracleAction{
			{Kind: pb.GovOracleActionKind_GOV_ORACLE_TRANSITION_DELIST, TargetPair: legDAIPair, TargetHeight: settleH},
			{Kind: pb.GovOracleActionKind_GOV_ORACLE_TRANSITION_DELIST, TargetPair: legFBPair, TargetHeight: settleH},
			{Kind: pb.GovOracleActionKind_GOV_ORACLE_TRANSITION_DELIST, TargetPair: legUSDTPair, TargetHeight: settleH},
		},
	}}})
	rcs3 := env.commitNext(ts0+10, delistAll)
	if rcs3[delistAll.GetTxId()].Status != "SUCCEED" {
		t.Fatalf("legacy delist proposal failed: %+v", rcs3[delistAll.GetTxId()])
	}
	mkVote := func(k *ecdsa.PrivateKey, addr string, pid uint64) *pb.AnyTx {
		return formalV11Sign(t, k, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
			Base: &pb.BaseMessage{FromAddress: addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(addr), Fee: "1000"},
			ProposalId: pid, Option: pb.GovVoteOption_GOV_VOTE_YES,
		}}})
	}
	env.commitNext(ts0+15, mkVote(v1Key, v1Addr, 1), mkVote(v2Key, v2Addr, 1), mkVote(v3Key, v3Addr, 1))                   

	                                                                                                 
	env.advanceTo(settleH-1, ts0)
	sv27 := NewStateView(env.mgr.Get, env.mgr.Scan)
	for _, pair := range []string{legDAIPair, legFBPair, legUSDTPair} {
		m, _, _ := loadOracleMarket(sv27, pair)
		if m.Status != pb.OracleMarketStatus_ORACLE_MARKET_REDUCE_ONLY || m.SettleHeight != settleH {
			t.Fatalf("H=27 legacy market %s unexpected state: status=%v settleH=%d", pair, m.Status, m.SettleHeight)
		}
	}

	poolDAIBefore := env.bal(protocol.BuybackPoolAccount, assetid.ETHDAI)
	supplyFBBefore := env.supply(assetid.FB)
	recycleUSDTBefore := env.bal(rent.RecycleFundAccount, assetid.ETHUSDT)

	                                                                                                                                                                      
	env.commitNext(ts0 + int64(settleH)*5)

	sv28 := NewStateView(env.mgr.Get, env.mgr.Scan)
	for _, pair := range []string{legDAIPair, legFBPair, legUSDTPair} {
		m, _, _ := loadOracleMarket(sv28, pair)
		if m.Status != pb.OracleMarketStatus_ORACLE_MARKET_DELISTED {
			t.Fatalf("H=28 legacy market %s was NOT delisted (stuck in %v)", pair, m.Status)
		}
		if openPos, _ := (&svPositionStore{sv: sv28}).GetAllOpenPositions(pair); len(openPos) != 0 {
			t.Fatalf("H=28 legacy market %s left %d open positions", pair, len(openPos))
		}
		for _, staleKey := range []string{
			keys.KeyFutureInsuranceFund(pair),
			keys.KeyFutureInsuranceShortfall(pair),
			keys.KeyFutureMarketOI(pair),
		} {
			if _, exists, _ := sv28.Get(staleKey); exists {
				t.Fatalf("H=28 legacy delist did not delete key %s", staleKey)
			}
		}
	}

	                                             
	                                                
	if got := new(big.Int).Sub(env.bal(protocol.BuybackPoolAccount, assetid.ETHDAI), poolDAIBefore); got.Cmp(insDAI) != 0 {
		t.Fatalf("branch 1 ETH.DAI residual insurance delta=%s want=%s", got, insDAI)
	}
	                                                                                       
	rew28 := CalculateBlockRewardForChain(protocol.Local20ChainID, settleH)
	wantSupply28 := new(big.Int).Sub(new(big.Int).Add(supplyFBBefore, rew28), insFB)
	if got := env.supply(assetid.FB); got.Cmp(wantSupply28) != 0 {
		t.Fatalf("branch 2 FB residual insurance burn TotalSupply=%s want=%s", got, wantSupply28)
	}
	                                                                         
	if got := new(big.Int).Sub(env.bal(rent.RecycleFundAccount, assetid.ETHUSDT), recycleUSDTBefore); got.Cmp(insUSDT) != 0 {
		t.Fatalf("branch 3 non-DAI/FB ETH.USDT residual insurance delta=%s want=%s", got, insUSDT)
	}
}

func TestOracleReportRejectsZeroMinSourceTsAndImmediateSplitNoRewrite(t *testing.T) {
	v1Key, v1Addr := formalV11GenKey(t)
	v2Key, v2Addr := formalV11GenKey(t)
	v3Key, v3Addr := formalV11GenKey(t)
	one := protocol.OracleWAD
	btcPair := protocol.OraclePerpPair("BTC")
	btcFeed := protocol.OracleCryptoFeedID("BTC")
	btcP := new(big.Int).Mul(big.NewInt(60000), one)

	env := newFormalV11Env(t, "fv11-split-ts", protocol.Local20ChainID, func(sv StateView, proposer string) {
		formalV11SeedMiner(t, sv, proposer, 1, v1Addr, 10)
		formalV11SeedMiner(t, sv, proposer, 2, v2Addr, 10)
		formalV11SeedMiner(t, sv, proposer, 3, v3Addr, 10)
	})
	const ts0 int64 = 1704124800
	env.commitNext(ts0)           
	env.commitNext(ts0 + 5)              

	                                                          
	svZero := NewStateView(env.mgr.Get, env.mgr.Scan)
	svZero.(*overlayStateView).BindNetworkChainID(protocol.Local20ChainID)
	svZero.(*overlayStateView).BindExecutionTimestamp(ts0 + 10)
	zeroTx := &pb.AnyTx{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{
		Base:   &pb.BaseMessage{TxId: "zero-ts", FromAddress: v1Addr, ExecutedHeight: 3, ChainId: protocol.Local20ChainID, Fee: "1000"},
		Round:  1,
		Quotes: []*pb.OracleFeedQuote{{FeedId: btcFeed, FeedVersion: 1, PriceWad: btcP.String(), SourceCount: 3, SourceSpreadBps: 10, MinSourceTs: 0, MaxSourceTs: ts0 + 10}},
	}}}
	if _, rc, err := (&OracleReportTxHandler{}).DryRun(zeroTx, svZero); err == nil || rc.Status == "SUCCEED" {
		t.Fatalf("OracleReportTx with MinSourceTs=0 must be rejected")
	}

	                                                                                                
	env.commitNext(ts0 + 10)       
	env.commitNext(ts0+15,
		formalV11BuildRouteAReportTx(t, v1Key, v1Addr, protocol.Local20ChainID, 2, ts0+15, formalV11Quote(btcFeed, btcP)),
		formalV11BuildRouteAReportTx(t, v2Key, v2Addr, protocol.Local20ChainID, 2, ts0+15, formalV11Quote(btcFeed, btcP)),
		formalV11BuildRouteAReportTx(t, v3Key, v3Addr, protocol.Local20ChainID, 2, ts0+15, formalV11Quote(btcFeed, btcP)),
	)       
	                                                                                                             
	splitProp := formalV11Sign(t, v1Key, &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base:  &pb.BaseMessage{FromAddress: v1Addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(v1Addr), Fee: "1000"},
		Title: "immediate split at settlement block",
		OracleActions: []*pb.GovOracleAction{{
			Kind:           pb.GovOracleActionKind_GOV_ORACLE_CORPORATE_SPLIT,
			CorporateSplit: &pb.OracleCorporateSplitAction{Pair: btcPair, Numerator: "2", Denominator: "1"},
		}},
	}}})
	env.commitNext(ts0+20, splitProp)                               
	mkVote := func(k *ecdsa.PrivateKey, addr string, pid uint64) *pb.AnyTx {
		return formalV11Sign(t, k, &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
			Base: &pb.BaseMessage{FromAddress: addr, ChainId: protocol.Local20ChainID, Nonce: env.nextNonce(addr), Fee: "1000"},
			ProposalId: pid, Option: pb.GovVoteOption_GOV_VOTE_YES,
		}}})
	}
	env.commitNext(ts0+25, mkVote(v1Key, v1Addr, 1), mkVote(v2Key, v2Addr, 1), mkVote(v3Key, v3Addr, 1))                       
	env.advanceTo(25, ts0)
	                                                                        
	env.commitNext(ts0+125,
		formalV11BuildRouteAReportTx(t, v1Key, v1Addr, protocol.Local20ChainID, 12, ts0+125, formalV11Quote(btcFeed, btcP)),
		formalV11BuildRouteAReportTx(t, v2Key, v2Addr, protocol.Local20ChainID, 12, ts0+125, formalV11Quote(btcFeed, btcP)),
		formalV11BuildRouteAReportTx(t, v3Key, v3Addr, protocol.Local20ChainID, 12, ts0+125, formalV11Quote(btcFeed, btcP)),
	)
	                                                                                                                                                                           
	svSame := NewStateView(env.mgr.Get, env.mgr.Scan)
	svSame.(*overlayStateView).BindNetworkChainID(protocol.Local20ChainID)
	svSame.(*overlayStateView).BindExecutionHeight(27)
	                                  
	for _, addr := range []string{v1Addr, v2Addr, v3Addr} {
		raw, _ := proto.Marshal(&pb.OracleReportTx{Round: 13, Quotes: []*pb.OracleFeedQuote{formalV11Quote(btcFeed, btcP)}})
		svSame.Set(keys.KeyOracleRoundReport(13, addr), raw)
	}
	if err := applyCorporateSplitToMarket(svSame, &pb.OracleCorporateSplitAction{Pair: btcPair, Numerator: "2", Denominator: "1"}, 27, false); err != nil {
		t.Fatalf("immediate split at settlement block failed: %v", err)
	}
	if _, _, err := processOracleBlockHooks(svSame, 27, ts0+135, nil, nil); err != nil {
		t.Fatalf("processOracleBlockHooks at split settlement block failed: %v", err)
	}
	if _, exists, _ := svSame.Get(keys.KeyOracleFeedState(btcFeed)); exists {
		t.Fatalf("same-block old oracle report overwrote KeyOracleFeedState after immediate split!")
	}
	if rt, _, _ := loadOracleMarketRuntime(svSame, btcPair); rt.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START {
		t.Fatalf("market must stay COLD_START after immediate split at settlement block, got %+v", rt)
	}
}
