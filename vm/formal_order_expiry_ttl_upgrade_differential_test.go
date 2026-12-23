package vm

import (
	"bytes"
	"dex/assetid"
	"dex/config"
	"dex/db"
	"dex/formal/itftrace"
	"dex/future"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
	"dex/utils"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

const formalOrderExpiryTTLITFEnv = "DEX_FORMAL_ITF_ORDER_EXPIRY_TTL"

                                                                              
                                                                          
func independentOrderExpiryOracle(chainID, anchorHeight uint64) (due uint64, ttl uint64, ok bool) {
	const (
		prodChainID uint64 = 51025
		oldTTL      uint64 = 1000
		newTTL      uint64 = 518400
		actHeight   uint64 = 8000
	)
	ttl = oldTTL
	if chainID == prodChainID && anchorHeight >= actHeight {
		ttl = newTTL
	}
	if anchorHeight == 0 {
		return 0, ttl, false
	}
	sum := new(big.Int).Add(new(big.Int).SetUint64(anchorHeight), new(big.Int).SetUint64(ttl))
	maxU64 := new(big.Int).SetUint64(math.MaxUint64)
	if sum.Cmp(maxU64) > 0 {
		return 0, ttl, false
	}
	return sum.Uint64(), ttl, true
}

func TestFormalOrderExpiryTTLUpgradeProtocolMatrix(t *testing.T) {
	                                               
	if protocol.DefaultNoFillOrderTTLBlocks != 1000 ||
		protocol.ProductionNoFillOrderTTLBlocks != 518400 ||
		protocol.ProductionNoFillOrderTTLActivationHeight != 8000 ||
		future.DefaultNoFillOrderTTLBlocks != 1000 ||
		DefaultSpotNoFillOrderTTLBlocks != 1000 {
		t.Fatalf("constant mismatch: default=%d prod=%d act=%d future=%d spot=%d",
			protocol.DefaultNoFillOrderTTLBlocks,
			protocol.ProductionNoFillOrderTTLBlocks,
			protocol.ProductionNoFillOrderTTLActivationHeight,
			future.DefaultNoFillOrderTTLBlocks,
			DefaultSpotNoFillOrderTTLBlocks)
	}

	chains := []uint64{0, 1, protocol.Local20ChainID, protocol.ProductionChainID, 51520, 99999}
	heights := []uint64{
		0, 1, 2, 4946, 7000, 7998, 7999, 8000, 8001, 9000, 526400,
		math.MaxUint64 - 518401, math.MaxUint64 - 518400, math.MaxUint64 - 518399,
		math.MaxUint64 - 1001, math.MaxUint64 - 1000, math.MaxUint64 - 999,
		math.MaxUint64,
	}

	for _, c := range chains {
		wantAct := uint64(0)
		if c == 51025 {
			wantAct = 8000
		}
		if gotAct := protocol.NoFillOrderTTLActivationHeight(c); gotAct != wantAct {
			t.Fatalf("chain=%d activation=%d want=%d", c, gotAct, wantAct)
		}

		for _, h := range heights {
			wantDue, wantTTL, wantOK := independentOrderExpiryOracle(c, h)
			wantActive := c == 51025 && h >= 8000
			if gotActive := protocol.NoFillOrderTTLUpgradeActive(c, h); gotActive != wantActive {
				t.Fatalf("chain=%d h=%d active=%v want=%v", c, h, gotActive, wantActive)
			}
			if gotTTL := protocol.NoFillOrderTTLBlocksAt(c, h); gotTTL != wantTTL {
				t.Fatalf("chain=%d h=%d ttl=%d want=%d", c, h, gotTTL, wantTTL)
			}
			gotDue, gotOK := protocol.NoFillOrderDueHeightAt(c, h)
			if gotDue != wantDue || gotOK != wantOK {
				t.Fatalf("chain=%d h=%d due=(%d,%v) want=(%d,%v)", c, h, gotDue, gotOK, wantDue, wantOK)
			}
		}

		                                                                                    
		monoAnchors := []uint64{1, 2, 7998, 7999, 8000, 8001, math.MaxUint64 - 518401, math.MaxUint64 - 1001}
		for _, a := range monoAnchors {
			t1 := protocol.NoFillOrderTTLBlocksAt(c, a)
			t2 := protocol.NoFillOrderTTLBlocksAt(c, a+1)
			if t1 > t2 {
				t.Fatalf("chain=%d ttl decreased across %d->%d: %d>%d", c, a, a+1, t1, t2)
			}
			d1, ok1 := protocol.NoFillOrderDueHeightAt(c, a)
			d2, ok2 := protocol.NoFillOrderDueHeightAt(c, a+1)
			if ok1 && ok2 && d1 >= d2 {
				t.Fatalf("chain=%d due not strictly increasing across %d->%d: %d>=%d", c, a, a+1, d1, d2)
			}
		}
	}
}

                                                                    

type formalOrderExpiryEnv struct {
	t       *testing.T
	mgr     *db.Manager
	exec    *Executor
	chainID uint64
	pair    string
	price   *big.Int
	nonces  map[string]uint64
	feeRaw  string
}

func newFormalOrderExpiryEnv(t *testing.T, name string, chainID uint64, enableHot bool) *formalOrderExpiryEnv {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	cfg.Database.StateDB.CheckpointEvery = 1_000_000
	mgr, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger(name, 0), cfg)
	if err != nil {
		t.Fatalf("new db manager: %v", err)
	}
	t.Cleanup(func() { mgr.Close() })
	mgr.InitWriteQueue(1024, time.Hour)

	pair := utils.GeneratePairKey("BTC", "USDT")
	price := big.NewInt(1000 * 1e8)                   
	maker := formalMakerAddr
	taker := formalTakerAddr
	proposer := formalProposerAddr

	initFB := new(big.Int).Mul(big.NewInt(1000), big.NewInt(1e8))
	initBTC := new(big.Int).Mul(big.NewInt(1000), big.NewInt(1e8))
	initUSDT := new(big.Int).Mul(big.NewInt(10_000_000), big.NewInt(1e8))

	seed := NewStateView(nil, nil)
	seed.Set(keys.KeyToken(assetid.FB), mustMarshalProto(t, &pb.Token{
		Address: assetid.FB, TotalSupply: new(big.Int).Mul(initFB, big.NewInt(3)).String(),
		Owner: "0x0", Type: pb.TokenType_TOKEN_SYSTEM,
	}))
	seed.Set(keys.KeyToken("BTC"), mustMarshalProto(t, &pb.Token{
		Address: "BTC", TotalSupply: new(big.Int).Mul(initBTC, big.NewInt(3)).String(),
		Owner: "0x0", Type: pb.TokenType_TOKEN_BRIDGED,
	}))
	seed.Set(keys.KeyToken("USDT"), mustMarshalProto(t, &pb.Token{
		Address: "USDT", TotalSupply: new(big.Int).Mul(initUSDT, big.NewInt(3)).String(),
		Owner: "0x0", Type: pb.TokenType_TOKEN_BRIDGED,
	}))
	seedSpotMarketConfigForTest(t, seed, "BTC", "USDT")
	seed.Set(keys.KeySpotLastPrice(pair), price.Bytes())
	seed.Set(keys.KeyFutureMarkPrice(pair), price.Bytes())
	if receipt := protocol.TokenMetadataReceiptValue(chainID); receipt != "" {
		seed.Set(keys.KeyTokenMetadataUpgradeReceipt(), []byte(receipt))
	}
	for _, addr := range []string{maker, taker, proposer} {
		seed.Set(keys.KeyAccount(addr), mustMarshalProto(t, &pb.Account{Address: addr}))
		rent.MarkOwnerInitialized(seed, addr)
		SetBalance(seed, addr, assetid.FB, &pb.TokenBalance{Balance: initFB.String()})
		SetBalance(seed, addr, "BTC", &pb.TokenBalance{Balance: initBTC.String()})
		SetBalance(seed, addr, "USDT", &pb.TokenBalance{Balance: initUSDT.String()})
	}
	if _, err := mgr.SyncStateUpdates(1, writeOpsAsInterfaces(seed.Diff())); err != nil {
		t.Fatalf("seed sync: %v", err)
	}
	if err := mgr.ForceFlush(); err != nil {
		t.Fatalf("seed flush: %v", err)
	}

	reg := NewHandlerRegistry()
	reg.Register(&OrderTxHandler{})
	reg.Register(&FutureOrderTxHandler{})
	reg.Register(&FutureOrderCancelTxHandler{})
	exec := NewExecutor(mgr, reg, nil)
	exec.SetNetworkChainID(chainID)
	if !enableHot {
		exec.HotState = nil
	}
	return &formalOrderExpiryEnv{
		t:       t,
		mgr:     mgr,
		exec:    exec,
		chainID: chainID,
		pair:    pair,
		price:   price,
		nonces:  map[string]uint64{maker: 0, taker: 0},
		feeRaw:  strconv.FormatInt(protocol.MinRuntimeFeeRaw, 10),
	}
}

const (
	formalMakerAddr    = "0x1111111111111111111111111111111111111111"
	formalTakerAddr    = "0x2222222222222222222222222222222222222222"
	formalProposerAddr = "0x3333333333333333333333333333333333333333"
)

func (e *formalOrderExpiryEnv) nextBase(txID, from string, height, txChainID uint64) *pb.BaseMessage {
	n := e.nonces[from]
	e.nonces[from] = n + 1
	return &pb.BaseMessage{
		TxId:           txID,
		FromAddress:    from,
		Nonce:          n,
		Fee:            e.feeRaw,
		ExecutedHeight: height,
		ChainId:        txChainID,
	}
}

func (e *formalOrderExpiryEnv) spotAddTx(txID, from string, side pb.OrderSide, qty *big.Int, height, txChainID uint64) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
		Base: e.nextBase(txID, from, height, txChainID),
		Op:   pb.OrderOp_ADD, BaseToken: "BTC", QuoteToken: "USDT",
		Side: side, Amount: qty.String(), Price: e.price.String(),
	}}}
}

func (e *formalOrderExpiryEnv) spotCancelTx(txID, from, targetOrderID string, height, txChainID uint64) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
		Base: e.nextBase(txID, from, height, txChainID),
		Op:   pb.OrderOp_REMOVE, OpTargetId: targetOrderID,
	}}}
}

func (e *formalOrderExpiryEnv) futOrderTx(txID, from string, side future.Side, qty *big.Int, height, txChainID uint64) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base: e.nextBase(txID, from, height, txChainID),
		Pair: e.pair, Side: int32(side), Quantity: qty.String(), Price: e.price.String(), Leverage: 10,
	}}}
}

func (e *formalOrderExpiryEnv) futCancelTx(txID, from, orderID string, height, txChainID uint64) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_FutureOrderCancelTx{FutureOrderCancelTx: &pb.FutureOrderCancelTx{
		Base:    e.nextBase(txID, from, height, txChainID),
		OrderId: orderID,
	}}}
}

func (e *formalOrderExpiryEnv) commitBlock(height uint64, txs []*pb.AnyTx, expectSucceed []bool) {
	e.t.Helper()
	blk := &pb.Block{
		BlockHash: fmt.Sprintf("formal-exp-c%d-h%d-n%d", e.chainID, height, len(txs)),
		Header:    &pb.BlockHeader{Height: height, Miner: formalProposerAddr, Timestamp: 1700000000 + int64(height%1_000_000)*5},
		Body:      txs,
	}
	res, err := e.exec.buildSpecResultWithView(blk, false, false)
	if err != nil {
		e.t.Fatalf("buildSpecResultWithView chain=%d h=%d: %v", e.chainID, height, err)
	}
	if !res.Valid {
		e.t.Fatalf("invalid block chain=%d h=%d reason=%s", e.chainID, height, res.Reason)
	}
	AuditGlobalConservationDiff(res.Diff, height, e.mgr.Get)
	if _, err := e.mgr.SyncStateUpdates(height, writeOpsAsInterfaces(res.Diff)); err != nil {
		e.t.Fatalf("SyncStateUpdates chain=%d h=%d: %v", e.chainID, height, err)
	}
	if e.exec.HotState != nil {
		e.exec.HotState.ApplyDiff(res.Diff)
	}
	if err := e.mgr.ForceFlush(); err != nil {
		e.t.Fatalf("ForceFlush chain=%d h=%d: %v", e.chainID, height, err)
	}
	receipts := make(map[string]*Receipt, len(res.Receipts))
	for _, rc := range res.Receipts {
		if rc != nil {
			receipts[rc.TxID] = rc
		}
	}
	for i, tx := range txs {
		txID := tx.GetTxId()
		rc := receipts[txID]
		if rc == nil {
			e.t.Fatalf("missing receipt for tx=%s at h=%d", txID, height)
		}
		wantOK := true
		if i < len(expectSucceed) {
			wantOK = expectSucceed[i]
		}
		if wantOK && rc.Status != "SUCCEED" {
			e.t.Fatalf("tx=%s at h=%d failed: status=%s err=%s", txID, height, rc.Status, rc.Error)
		}
		if !wantOK && rc.Status == "SUCCEED" {
			e.t.Fatalf("tx=%s at h=%d unexpectedly succeeded", txID, height)
		}
	}
}

func (e *formalOrderExpiryEnv) keyExists(k string) bool {
	val, err := e.mgr.Get(k)
	return err == nil && len(val) > 0
}

func (e *formalOrderExpiryEnv) scanPrefix(prefix string) map[string][]byte {
	e.t.Helper()
	rows, err := e.mgr.Scan(prefix)
	if err != nil {
		e.t.Fatalf("scan %q: %v", prefix, err)
	}
	return rows
}

func (e *formalOrderExpiryEnv) readBalance(addr, token string) (avail, frozen *big.Int) {
	e.t.Helper()
	raw, err := e.mgr.Get(keys.KeyBalance(addr, token))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			return new(big.Int), new(big.Int)
		}
		e.t.Fatalf("read balance %s/%s: %v", addr, token, err)
	}
	var rec pb.TokenBalanceRecord
	if err := proto.Unmarshal(raw, &rec); err != nil {
		e.t.Fatalf("unmarshal balance %s/%s: %v", addr, token, err)
	}
	parse := func(s string) *big.Int {
		if s == "" {
			return new(big.Int)
		}
		v, ok := new(big.Int).SetString(s, 10)
		if !ok {
			e.t.Fatalf("invalid balance string %q", s)
		}
		return v
	}
	if rec.Balance == nil {
		return new(big.Int), new(big.Int)
	}
	return parse(rec.Balance.Balance), parse(rec.Balance.OrderFrozenBalance)
}

func (e *formalOrderExpiryEnv) spotExpiryHeightsForOrder(orderID string) []uint64 {
	rows := e.scanPrefix("v1_order_expiry_")
	var out []uint64
	for k, v := range rows {
		if string(v) == orderID || strings.HasSuffix(k, "_"+orderID) {
			parts := strings.Split(strings.TrimPrefix(k, "v1_order_expiry_"), "_")
			if len(parts) > 0 {
				if h, err := strconv.ParseUint(parts[0], 10, 64); err == nil {
					out = append(out, h)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (e *formalOrderExpiryEnv) futExpiryHeightsForOrder(orderID string) []uint64 {
	rows := e.scanPrefix("v1_future_order_expiry_")
	var out []uint64
	for k := range rows {
		if strings.HasSuffix(k, "_"+orderID) {
			parts := strings.Split(strings.TrimPrefix(k, "v1_future_order_expiry_"), "_")
			if len(parts) > 0 {
				if h, err := strconv.ParseUint(parts[0], 10, 64); err == nil {
					out = append(out, h)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func assertUint64Slice(t *testing.T, label string, got, want []uint64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s expiry keys=%v want=%v", label, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s expiry keys=%v want=%v", label, got, want)
		}
	}
}

func assertMapsEqual(t *testing.T, label string, a, b map[string][]byte) {
	t.Helper()
	if len(a) != len(b) {
		t.Fatalf("%s map len mismatch: hot=%d cold=%d", label, len(a), len(b))
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || !bytes.Equal(va, vb) {
			t.Fatalf("%s key %q mismatch: ok=%v hot=%x cold=%x", label, k, ok, va, vb)
		}
	}
}

func TestFormalOrderExpiryTTLUpgradeExecutorCrossBoundaryAndIsolation(t *testing.T) {
	act := protocol.ProductionNoFillOrderTTLActivationHeight
	oldTTL := protocol.DefaultNoFillOrderTTLBlocks
	newTTL := protocol.ProductionNoFillOrderTTLBlocks

	t.Run("Mainnet51025_Historical_CrossBoundary_Activation_And_Conservation", func(t *testing.T) {
		env := newFormalOrderExpiryEnv(t, "formal-exp-51025", protocol.ProductionChainID, true)
		unit := big.NewInt(1e8)
		doubleUnit := big.NewInt(2 * 1e8)

		makerBTCInit, makerBTCFrozen0 := env.readBalance(formalMakerAddr, "BTC")
		makerUSDTInit, makerUSDTFrozen0 := env.readBalance(formalMakerAddr, "USDT")
		if makerBTCFrozen0.Sign() != 0 || makerUSDTFrozen0.Sign() != 0 {
			t.Fatalf("unexpected initial frozen balances")
		}

		                                                                                                                  
		env.commitBlock(6998, []*pb.AnyTx{
			env.spotAddTx("s_hist", formalMakerAddr, pb.OrderSide_SELL, unit, 6998, protocol.ProductionChainID),
			env.futOrderTx("f_hist", formalMakerAddr, future.Short, unit, 6998, protocol.Local20ChainID),
		}, nil)
		assertUint64Slice(t, "s_hist", env.spotExpiryHeightsForOrder("s_hist"), []uint64{6998 + oldTTL})
		assertUint64Slice(t, "f_hist", env.futExpiryHeightsForOrder("f_hist"), []uint64{6998 + oldTTL})

		                                                                                     
		env.commitBlock(6998+oldTTL, nil, nil)
		if env.keyExists(keys.KeyOrderState("s_hist")) || env.keyExists(keys.KeyFutureOrderState("f_hist")) {
			t.Fatalf("historical orders must expire at %d", 6998+oldTTL)
		}
		assertUint64Slice(t, "s_hist after expiry", env.spotExpiryHeightsForOrder("s_hist"), nil)
		assertUint64Slice(t, "f_hist after expiry", env.futExpiryHeightsForOrder("f_hist"), nil)

		                                                                                          
		                                                                                                                 
		higherAsk := new(big.Int).Add(env.price, big.NewInt(10*1e8))
		sCrossTx := &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
			Base: env.nextBase("s_cross", formalMakerAddr, act-1, protocol.ProductionChainID),
			Op:   pb.OrderOp_ADD, BaseToken: "BTC", QuoteToken: "USDT",
			Side: pb.OrderSide_SELL, Amount: unit.String(), Price: higherAsk.String(),
		}}}
		env.commitBlock(act-1, []*pb.AnyTx{
			sCrossTx,
			env.spotAddTx("s_cross_cancel", formalMakerAddr, pb.OrderSide_SELL, unit, act-1, protocol.ProductionChainID),
			env.spotAddTx("s_cross_fill", formalMakerAddr, pb.OrderSide_SELL, doubleUnit, act-1, protocol.ProductionChainID),
			env.futOrderTx("f_cross", formalMakerAddr, future.Short, unit, act-1, 0),
		}, nil)
		crossDue := act - 1 + oldTTL
		for _, id := range []string{"s_cross", "s_cross_cancel", "s_cross_fill"} {
			assertUint64Slice(t, id, env.spotExpiryHeightsForOrder(id), []uint64{crossDue})
		}
		assertUint64Slice(t, "f_cross", env.futExpiryHeightsForOrder("f_cross"), []uint64{crossDue})

		                                                                       
		                                                                                                            
		env.commitBlock(act, []*pb.AnyTx{
			env.spotAddTx("s_new", formalMakerAddr, pb.OrderSide_SELL, unit, act, protocol.Local20ChainID),
			env.futOrderTx("f_new", formalMakerAddr, future.Short, unit, act, protocol.Local20ChainID),
			env.spotCancelTx("cancel_s_cross", formalMakerAddr, "s_cross_cancel", act, protocol.ProductionChainID),
			env.spotAddTx("taker_partial_s", formalTakerAddr, pb.OrderSide_BUY, unit, act, protocol.ProductionChainID),
		}, nil)
		newDue := act + newTTL
		assertUint64Slice(t, "s_new", env.spotExpiryHeightsForOrder("s_new"), []uint64{newDue})
		assertUint64Slice(t, "f_new", env.futExpiryHeightsForOrder("f_new"), []uint64{newDue})
		assertUint64Slice(t, "s_cross_cancel", env.spotExpiryHeightsForOrder("s_cross_cancel"), nil)
		assertUint64Slice(t, "s_cross untouched", env.spotExpiryHeightsForOrder("s_cross"), []uint64{crossDue})
		                                                                                                
		if !env.keyExists(keys.KeyOrderState("s_cross_fill")) {
			t.Fatalf("expected s_cross_fill to remain OPEN after partial fill")
		}
		assertUint64Slice(t, "s_cross_fill partial-matched", env.spotExpiryHeightsForOrder("s_cross_fill"), nil)

		                                                                                     
		env.commitBlock(act+1, []*pb.AnyTx{
			env.spotCancelTx("cancel_s_cross_fill", formalMakerAddr, "s_cross_fill", act+1, protocol.ProductionChainID),
		}, nil)

		                                                                                                                         
		env.commitBlock(crossDue, nil, nil)
		if env.keyExists(keys.KeyOrderState("s_cross")) {
			t.Fatalf("cross-boundary zero-fill spot order s_cross must expire at %d (not extended to 518400)", crossDue)
		}
		if env.keyExists(keys.KeyFutureOrderState("f_cross")) {
			t.Fatalf("cross-boundary zero-fill future order f_cross must expire at %d (not extended to 518400)", crossDue)
		}
		if !env.keyExists(keys.KeyOrderState("s_new")) || !env.keyExists(keys.KeyFutureOrderState("f_new")) {
			t.Fatalf("upgraded orders at H=%d must stay OPEN at %d", act, crossDue)
		}

		                                                                                  
		env.commitBlock(act+oldTTL, nil, nil)
		if !env.keyExists(keys.KeyOrderState("s_new")) || !env.keyExists(keys.KeyFutureOrderState("f_new")) {
			t.Fatalf("upgraded orders must not expire at legacy +1000 height %d", act+oldTTL)
		}

		                                                                                                                        
		env.commitBlock(newDue, nil, nil)
		if env.keyExists(keys.KeyOrderState("s_new")) || env.keyExists(keys.KeyFutureOrderState("f_new")) {
			t.Fatalf("upgraded orders must expire at %d", newDue)
		}
		if rem := env.scanPrefix("v1_order_expiry_"); len(rem) != 0 {
			t.Fatalf("leaked spot expiry keys after final expiry: %v", rem)
		}
		if rem := env.scanPrefix("v1_future_order_expiry_"); len(rem) != 0 {
			t.Fatalf("leaked future expiry keys after final expiry: %v", rem)
		}
		                                                                                                 
		totalBTC := new(big.Int)
		totalUSDT := new(big.Int)
		for _, addr := range []string{formalMakerAddr, formalTakerAddr, formalProposerAddr} {
			bA, bF := env.readBalance(addr, "BTC")
			uA, uF := env.readBalance(addr, "USDT")
			if bF.Sign() != 0 || uF.Sign() != 0 {
				t.Fatalf("account %s still has order frozen after all expiries: btcF=%s usdtF=%s", addr, bF, uF)
			}
			totalBTC.Add(totalBTC, bA)
			totalUSDT.Add(totalUSDT, uA)
		}
		if wantBTC := new(big.Int).Mul(makerBTCInit, big.NewInt(3)); totalBTC.Cmp(wantBTC) != 0 {
			t.Fatalf("total BTC conservation mismatch: got=%s want=%s", totalBTC, wantBTC)
		}
		if wantUSDT := new(big.Int).Mul(makerUSDTInit, big.NewInt(3)); totalUSDT.Cmp(wantUSDT) != 0 {
			t.Fatalf("total USDT conservation mismatch: got=%s want=%s", totalUSDT, wantUSDT)
		}
	})

	t.Run("Local20_50120_Isolation_And_SpoofedTxChainID", func(t *testing.T) {
		defer protocol.SetUpgradeScheduleForTest(protocol.Local20ChainID, []protocol.Upgrade{
			{Version: 2, ActivationHeight: protocol.Local20EVMFeeActivationHeight, ID: protocol.UpgradeLocal20EVMFee},
		})()
		env := newFormalOrderExpiryEnv(t, "formal-exp-50120", protocol.Local20ChainID, true)
		unit := big.NewInt(1e8)
		makerBTCInit, _ := env.readBalance(formalMakerAddr, "BTC")
		makerUSDTInit, _ := env.readBalance(formalMakerAddr, "USDT")

		                                                                                      
		env.commitBlock(act, []*pb.AnyTx{
			env.spotAddTx("l20_spot", formalMakerAddr, pb.OrderSide_SELL, unit, act, protocol.ProductionChainID),
			env.futOrderTx("l20_fut", formalMakerAddr, future.Short, unit, act, protocol.ProductionChainID),
		}, nil)
		assertUint64Slice(t, "l20_spot", env.spotExpiryHeightsForOrder("l20_spot"), []uint64{act + oldTTL})
		assertUint64Slice(t, "l20_fut", env.futExpiryHeightsForOrder("l20_fut"), []uint64{act + oldTTL})

		env.commitBlock(act+oldTTL, nil, nil)
		if env.keyExists(keys.KeyOrderState("l20_spot")) || env.keyExists(keys.KeyFutureOrderState("l20_fut")) {
			t.Fatalf("local20 orders must expire at %d", act+oldTTL)
		}
		if rem := env.scanPrefix("v1_order_expiry_"); len(rem) != 0 {
			t.Fatalf("local20 leaked spot expiry keys: %d", len(rem))
		}
		if rem := env.scanPrefix("v1_future_order_expiry_"); len(rem) != 0 {
			t.Fatalf("local20 leaked future expiry keys: %d", len(rem))
		}
		btcAfter, btcF := env.readBalance(formalMakerAddr, "BTC")
		usdtAfter, usdtF := env.readBalance(formalMakerAddr, "USDT")
		if btcAfter.Cmp(makerBTCInit) != 0 || btcF.Sign() != 0 || usdtAfter.Cmp(makerUSDTInit) != 0 || usdtF.Sign() != 0 {
			t.Fatalf("local20 unfreeze conservation mismatch: btc=(%s,%s) usdt=(%s,%s)", btcAfter, btcF, usdtAfter, usdtF)
		}
	})

	t.Run("OverflowFailClosed_And_IsCloseImmunity", func(t *testing.T) {
		sv := newMemStateView()
		sv.(*overlayStateView).BindNetworkChainID(protocol.ProductionChainID)
		pair := utils.GeneratePairKey("BTC", "USDT")
		maxLegal := math.MaxUint64 - newTTL
		firstOverflow := maxLegal + 1

		                                                                       
		fLegal := &pb.FutureOrderState{
			OrderId: "fut_max_legal", Owner: formalMakerAddr, OwnerAddress: formalMakerAddr,
			Pair: pair, Side: int32(future.Short), Price: "100000000000", Amount: "600000000",
			FilledBase: "0", Leverage: 10, Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN, CreateHeight: maxLegal,
		}
		if err := writeFutureOrderSnapshot(sv, fLegal); err != nil {
			t.Fatal(err)
		}
		if fLegal.ExpiryHeight != math.MaxUint64 {
			t.Fatalf("maxLegal expiry=%d want=%d", fLegal.ExpiryHeight, uint64(math.MaxUint64))
		}
		if _, exists, _ := sv.Get(keys.KeyFutureOrderExpiry(math.MaxUint64, fLegal.OrderId)); !exists {
			t.Fatalf("missing MaxUint64 expiry key for maxLegal order")
		}

		                                                                                                                       
		syncFutureOrderExpiryAfterFill(sv, fLegal, false, firstOverflow)
		if fLegal.ExpiryHeight != 0 {
			t.Fatalf("overflow refresh expiry=%d want=0", fLegal.ExpiryHeight)
		}
		if kvs, _ := sv.Scan("v1_future_order_expiry_"); len(kvs) != 0 {
			t.Fatalf("overflow refresh leaked expiry keys: %v", kvs)
		}

		                                                                                    
		sOver := &pb.OrderState{
			OrderId: "spot_over", Owner: formalMakerAddr, BaseToken: "BTC", QuoteToken: "USDT",
			Side: pb.OrderSide_SELL, Price: "100000000000", Amount: "100000000", FilledBase: "0",
			Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: firstOverflow,
		}
		if err := writeSpotOrderSnapshot(sv, sOver); err != nil {
			t.Fatal(err)
		}
		if kvs, _ := sv.Scan("v1_order_expiry_"); len(kvs) != 0 {
			t.Fatalf("overflow spot order unexpectedly wrote expiry key: %v", kvs)
		}

		                                                                                                
		fClose := &pb.FutureOrderState{
			OrderId: "fut_close_open", Owner: formalMakerAddr, OwnerAddress: formalMakerAddr,
			Pair: pair, Side: int32(future.Long), Price: "100000000000", Amount: "100000000",
			FilledBase: "0", Leverage: 10, IsClose: true, Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN,
			CreateHeight: act, ExpiryHeight: act + newTTL,
		}
		if err := writeFutureOrderSnapshot(sv, fClose); err != nil {
			t.Fatal(err)
		}
		if fClose.ExpiryHeight != 0 {
			t.Fatalf("IsClose order must normalize ExpiryHeight to 0, got %d", fClose.ExpiryHeight)
		}
		if err := expireFutureOrders(sv, act+newTTL); err != nil {
			t.Fatal(err)
		}
		if _, exists, _ := sv.Get(keys.KeyFutureOrderState(fClose.OrderId)); !exists {
			t.Fatalf("IsClose order must remain OPEN after expiry hook")
		}
	})
}

func TestFormalOrderExpiryTTLUpgradeHotColdExecutorEquivalence(t *testing.T) {
	act := protocol.ProductionNoFillOrderTTLActivationHeight
	oldTTL := protocol.DefaultNoFillOrderTTLBlocks
	newTTL := protocol.ProductionNoFillOrderTTLBlocks

	hotEnv := newFormalOrderExpiryEnv(t, "formal-hot-exec", protocol.ProductionChainID, true)
	coldEnv := newFormalOrderExpiryEnv(t, "formal-cold-exec", protocol.ProductionChainID, false)

	commitBoth := func(height uint64, buildTxs func(e *formalOrderExpiryEnv) []*pb.AnyTx) {
		t.Helper()
		hotEnv.commitBlock(height, buildTxs(hotEnv), nil)
		coldEnv.commitBlock(height, buildTxs(coldEnv), nil)

		hotFP := hotEnv.mgr.GetStateFingerprint()
		coldFP := coldEnv.mgr.GetStateFingerprint()
		if !bytes.Equal(hotFP, coldFP) {
			t.Fatalf("height=%d hot/cold StateDB fingerprint diverged: hot=%x cold=%x", height, hotFP, coldFP)
		}
		assertMapsEqual(t, fmt.Sprintf("h=%d future_expiry", height),
			hotEnv.scanPrefix("v1_future_order_expiry_"), coldEnv.scanPrefix("v1_future_order_expiry_"))
		assertMapsEqual(t, fmt.Sprintf("h=%d future_state", height),
			hotEnv.scanPrefix("v1_future_orderstate_"), coldEnv.scanPrefix("v1_future_orderstate_"))
		assertMapsEqual(t, fmt.Sprintf("h=%d future_book", height),
			hotEnv.scanPrefix("v1_future_pair:"), coldEnv.scanPrefix("v1_future_pair:"))
	}

	                                                                                    
	                                                                                                   
	commitBoth(7500, func(e *formalOrderExpiryEnv) []*pb.AnyTx {
		primary := e.futOrderTx("cross_maker", formalMakerAddr, future.Short, big.NewInt(10*1e8), 7500, protocol.ProductionChainID)
		higherPrice := new(big.Int).Add(e.price, big.NewInt(100*1e8))
		untouched := &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
			Base: e.nextBase("cross_zero", formalMakerAddr, 7500, protocol.ProductionChainID),
			Pair: e.pair, Side: int32(future.Short), Quantity: big.NewInt(2 * 1e8).String(), Price: higherPrice.String(), Leverage: 10,
		}}}
		return []*pb.AnyTx{primary, untouched}
	})
	assertUint64Slice(t, "cross_maker H=7500", hotEnv.futExpiryHeightsForOrder("cross_maker"), []uint64{7500 + oldTTL})

	                                                                                       
	commitBoth(7600, func(e *formalOrderExpiryEnv) []*pb.AnyTx {
		return []*pb.AnyTx{e.futOrderTx("fill_r1", formalTakerAddr, future.Long, big.NewInt(2*1e8), 7600, protocol.ProductionChainID)}
	})
	due1 := uint64(7600) + oldTTL
	assertUint64Slice(t, "cross_maker H=7600", hotEnv.futExpiryHeightsForOrder("cross_maker"), []uint64{due1})

	                                                                                                                
	h2 := act + 100
	commitBoth(h2, func(e *formalOrderExpiryEnv) []*pb.AnyTx {
		return []*pb.AnyTx{
			e.futOrderTx("fill_r2a", formalTakerAddr, future.Long, big.NewInt(2*1e8), h2, protocol.Local20ChainID),
			e.futOrderTx("fill_r2b", formalTakerAddr, future.Long, big.NewInt(2*1e8), h2, protocol.ProductionChainID),
		}
	})
	due2 := h2 + newTTL
	assertUint64Slice(t, "cross_maker H=8100", hotEnv.futExpiryHeightsForOrder("cross_maker"), []uint64{due2})

	                                                                                  
	                                                                                                                
	h3 := act + 105
	commitBoth(h3, func(e *formalOrderExpiryEnv) []*pb.AnyTx {
		return []*pb.AnyTx{e.futOrderTx("fill_r4", formalTakerAddr, future.Long, big.NewInt(2*1e8), h3, protocol.ProductionChainID)}
	})
	due3 := h3 + newTTL
	assertUint64Slice(t, "cross_maker H=8105", hotEnv.futExpiryHeightsForOrder("cross_maker"), []uint64{due3})

	                                                                                       
	bookPrefix := keys.KeyFutureOrderPriceIndexPrefix(hotEnv.pair, pb.OrderSide_SELL, false)
	snaps, ok, err := hotEnv.exec.HotState.ScanFutureOrderbookSnapshots(bookPrefix, "", 16, false, hotEnv.mgr.Scan)
	if err != nil || !ok || len(snaps) == 0 {
		t.Fatalf("expected warm HotStateCache future book snapshots: ok=%v len=%d err=%v", ok, len(snaps), err)
	}
	foundHotMaker := false
	for _, entry := range snaps {
		if entry.orderID == "cross_maker" {
			foundHotMaker = true
			if entry.snapshot.expiryHeight != due3 {
				t.Fatalf("hot snapshot expiryHeight=%d want=%d", entry.snapshot.expiryHeight, due3)
			}
		}
	}
	if !foundHotMaker {
		t.Fatalf("cross_maker missing from HotStateCache future book")
	}

	                                                                              
	commitBoth(7500+oldTTL, func(_ *formalOrderExpiryEnv) []*pb.AnyTx { return nil })
	if hotEnv.keyExists(keys.KeyFutureOrderState("cross_zero")) {
		t.Fatalf("cross_zero must expire at %d", 7500+oldTTL)
	}
	if !hotEnv.keyExists(keys.KeyFutureOrderState("cross_maker")) {
		t.Fatalf("cross_maker must remain open at %d", 7500+oldTTL)
	}

	                                                                                     
	commitBoth(due1, func(_ *formalOrderExpiryEnv) []*pb.AnyTx { return nil })
	if !hotEnv.keyExists(keys.KeyFutureOrderState("cross_maker")) {
		t.Fatalf("cross_maker must remain open at stale due1=%d", due1)
	}

	                                                                                                                 
	commitBoth(due1+5, func(e *formalOrderExpiryEnv) []*pb.AnyTx {
		return []*pb.AnyTx{e.futOrderTx("fill_r5_final", formalTakerAddr, future.Long, big.NewInt(2*1e8), due1+5, protocol.ProductionChainID)}
	})
	if rem := hotEnv.scanPrefix("v1_future_order_expiry_"); len(rem) != 0 {
		t.Fatalf("expected 0 remaining future expiry keys after terminal fill, got %d", len(rem))
	}
}

                                                              

type itfOrderSlot struct {
	Status       int64
	CreateHeight int64
	Amount       int64
	Filled       int64
	IsClose      bool
	ExpiryHeight int64
}

type itfExpirySlot struct {
	K1    int64
	K2    int64
	Extra int64
}

type itfOrderExpiryState struct {
	NetChainID   int64
	Height       int64
	LastOp       int64
	LastId       int64
	LastTxChain  int64
	LastQty      int64
	LastIsClose  bool
	LastAccepted bool
	Edge         int64
	Spot1        itfOrderSlot
	Spot2        itfOrderSlot
	SpotExp1     itfExpirySlot
	SpotExp2     itfExpirySlot
	ColdFut1     itfOrderSlot
	ColdFut2     itfOrderSlot
	ColdExp1     itfExpirySlot
	ColdExp2     itfExpirySlot
	HotFut1      itfOrderSlot
	HotFut2      itfOrderSlot
	HotExp1      itfExpirySlot
	HotExp2      itfExpirySlot
}

func decodeITFOrderSlot(t *testing.T, st itftrace.State, name string) itfOrderSlot {
	t.Helper()
	raw, err := st.Raw(name)
	if err != nil {
		t.Fatalf("ITF raw %s: %v", name, err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal %s: %v", name, err)
	}
	getInt := func(k string) int64 {
		v, ok := m[k]
		if !ok {
			return 0
		}
		n, err := itftrace.DecodeBigInt(v)
		if err != nil {
			t.Fatalf("decode %s.%s: %v", name, k, err)
		}
		return n
	}
	var isClose bool
	if v, ok := m["isClose"]; ok {
		_ = json.Unmarshal(v, &isClose)
	}
	return itfOrderSlot{
		Status:       getInt("status"),
		CreateHeight: getInt("createHeight"),
		Amount:       getInt("amount"),
		Filled:       getInt("filled"),
		IsClose:      isClose,
		ExpiryHeight: getInt("expiryHeight"),
	}
}

func decodeITFExpirySlot(t *testing.T, st itftrace.State, name string) itfExpirySlot {
	t.Helper()
	raw, err := st.Raw(name)
	if err != nil {
		t.Fatalf("ITF raw %s: %v", name, err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal %s: %v", name, err)
	}
	getInt := func(k string) int64 {
		n, err := itftrace.DecodeBigInt(m[k])
		if err != nil {
			t.Fatalf("decode %s.%s: %v", name, k, err)
		}
		return n
	}
	return itfExpirySlot{K1: getInt("k1"), K2: getInt("k2"), Extra: getInt("extra")}
}

func decodeITFOrderExpiryState(t *testing.T, st itftrace.State) itfOrderExpiryState {
	t.Helper()
	return itfOrderExpiryState{
		NetChainID:   mustITFInt(t, st, "netChainID"),
		Height:       mustITFInt(t, st, "height"),
		LastOp:       mustITFInt(t, st, "lastOp"),
		LastId:       mustITFInt(t, st, "lastId"),
		LastTxChain:  mustITFInt(t, st, "lastTxChainID"),
		LastQty:      mustITFInt(t, st, "lastQty"),
		LastIsClose:  mustITFBool(t, st, "lastIsClose"),
		LastAccepted: mustITFBool(t, st, "lastAccepted"),
		Edge:         mustITFInt(t, st, "edge"),
		Spot1:        decodeITFOrderSlot(t, st, "spot1"),
		Spot2:        decodeITFOrderSlot(t, st, "spot2"),
		SpotExp1:     decodeITFExpirySlot(t, st, "spotExp1"),
		SpotExp2:     decodeITFExpirySlot(t, st, "spotExp2"),
		ColdFut1:     decodeITFOrderSlot(t, st, "coldFut1"),
		ColdFut2:     decodeITFOrderSlot(t, st, "coldFut2"),
		ColdExp1:     decodeITFExpirySlot(t, st, "coldExp1"),
		ColdExp2:     decodeITFExpirySlot(t, st, "coldExp2"),
		HotFut1:      decodeITFOrderSlot(t, st, "hotFut1"),
		HotFut2:      decodeITFOrderSlot(t, st, "hotFut2"),
		HotExp1:      decodeITFExpirySlot(t, st, "hotExp1"),
		HotExp2:      decodeITFExpirySlot(t, st, "hotExp2"),
	}
}

func TestFormalOrderExpiryTTLUpgradeITFDifferential(t *testing.T) {
	pattern := strings.TrimSpace(os.Getenv(formalOrderExpiryTTLITFEnv))
	if pattern == "" {
		t.Skipf("%s is not set; run via formal/formal_order_expiry_ttl_upgrade.ps1", formalOrderExpiryTTLITFEnv)
	}
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) == 0 {
		t.Fatalf("no ITF files matched %q (err=%v)", pattern, err)
	}
	trace, err := itftrace.Load(matches[0])
	if err != nil {
		t.Fatalf("load ITF %s: %v", matches[0], err)
	}
	if len(trace.States) != 40 {
		t.Fatalf("expected 40 ITF states (init + 39 edges), got %d", len(trace.States))
	}

	                                                                                        
	                                                                                        
	mapProdHeight := func(phase int, modelH int64) uint64 {
		switch phase {
		case 0:                                         
			m := map[int64]uint64{
				1: 6999, 2: 7000, 3: 7999, 4: 8000, 5: 8999,
				6: 9000, 7: 9001, 8: 9002, 9: 526400, 10: 526401, 11: 527400,
			}
			return m[modelH]
		case 1:                                        
			m := map[int64]uint64{4: 8000, 5: 8001, 6: 9000, 7: 9001, 8: 9002}
			return m[modelH]
		default:                                                     
			switch modelH {
			case 15:
				return math.MaxUint64 - protocol.ProductionNoFillOrderTTLBlocks
			case 16:
				return math.MaxUint64 - protocol.ProductionNoFillOrderTTLBlocks + 1
			case 20:
				return math.MaxUint64
			default:
				return 0
			}
		}
	}

	phase := 0
	hotEnv := newFormalOrderExpiryEnv(t, "itf-hot-p0", protocol.ProductionChainID, true)
	coldEnv := newFormalOrderExpiryEnv(t, "itf-cold-p0", protocol.ProductionChainID, false)
	var overflowSV StateView
	var overflowSpotOrder map[int64]*pb.OrderState
	var overflowFutOrder map[int64]*pb.FutureOrderState

	spotOrderID := map[int64]string{}
	futOrderID := map[int64]string{}
	                                                                                      
	spotSlotPrice := func(e *formalOrderExpiryEnv, slot int64) *big.Int {
		if slot == 1 {
			return new(big.Int).Set(e.price)
		}
		return new(big.Int).Add(e.price, big.NewInt(10*1e8))
	}
	futSlotPrice := func(e *formalOrderExpiryEnv, slot int64) *big.Int {
		if slot == 1 {
			return new(big.Int).Set(e.price)
		}
		return new(big.Int).Add(e.price, big.NewInt(10*1e8))
	}

	unit := big.NewInt(1e8)
	scaleQty := func(q int64) *big.Int { return new(big.Int).Mul(big.NewInt(q), unit) }

	                                                                                                         
	var hotPending, coldPending []*pb.AnyTx
	var pendingExpect []bool
	pendingHeight := uint64(0)
	var pendingIsCloseOrder *pb.FutureOrderState

	flushBlock := func(blockH uint64) {
		t.Helper()
		if phase == 2 {
			return
		}
		if pendingIsCloseOrder != nil {
			                                                                                             
			for _, env := range []*formalOrderExpiryEnv{hotEnv, coldEnv} {
				sv := NewStateView(env.mgr.Get, env.mgr.Scan)
				sv.(*overlayStateView).BindNetworkChainID(env.chainID)
				cp := proto.Clone(pendingIsCloseOrder).(*pb.FutureOrderState)
				if err := writeFutureOrderSnapshot(sv, cp); err != nil {
					t.Fatal(err)
				}
				if cp.ExpiryHeight != 0 {
					t.Fatalf("ITF IsClose order expiry=%d want=0", cp.ExpiryHeight)
				}
				diff := sv.Diff()
				if _, err := env.mgr.SyncStateUpdates(blockH, writeOpsAsInterfaces(diff)); err != nil {
					t.Fatal(err)
				}
				if env.exec.HotState != nil {
					env.exec.HotState.ApplyDiff(diff)
				}
			}
			pendingIsCloseOrder = nil
		}
		hotEnv.commitBlock(blockH, hotPending, pendingExpect)
		coldEnv.commitBlock(blockH, coldPending, pendingExpect)
		if !bytes.Equal(hotEnv.mgr.GetStateFingerprint(), coldEnv.mgr.GetStateFingerprint()) {
			t.Fatalf("phase=%d h=%d hot/cold StateDB fingerprint diverged", phase, blockH)
		}
		assertMapsEqual(t, fmt.Sprintf("itf p=%d h=%d fut_expiry", phase, blockH),
			hotEnv.scanPrefix("v1_future_order_expiry_"), coldEnv.scanPrefix("v1_future_order_expiry_"))
		hotPending, coldPending, pendingExpect = nil, nil, nil
		pendingHeight = 0
	}

	verifyPhaseABState := func(edge int64, cur itfOrderExpiryState) {
		t.Helper()
		if cur.HotFut1 != cur.ColdFut1 || cur.HotFut2 != cur.ColdFut2 ||
			cur.HotExp1 != cur.ColdExp1 || cur.HotExp2 != cur.ColdExp2 {
			t.Fatalf("edge %d ITF model itself diverged hot/cold", edge)
		}
		checkSpot := func(slot int64, ms itfOrderSlot, me itfExpirySlot) {
			id := spotOrderID[slot]
			if id == "" {
				return
			}
			exists := hotEnv.keyExists(keys.KeyOrderState(id))
			if (ms.Status == 1) != exists {
				t.Fatalf("edge %d spot[%d] (%s) open=%v want=%v (model status=%d)", edge, slot, id, exists, ms.Status == 1, ms.Status)
			}
			var wantKeys []uint64
			if me.K1 > 0 {
				wantKeys = []uint64{mapProdHeight(phase, me.K1)}
			}
			assertUint64Slice(t, fmt.Sprintf("edge %d spot[%d](%s)", edge, slot, id), hotEnv.spotExpiryHeightsForOrder(id), wantKeys)
		}
		checkFut := func(slot int64, mf itfOrderSlot, me itfExpirySlot) {
			id := futOrderID[slot]
			if id == "" {
				return
			}
			exists := hotEnv.keyExists(keys.KeyFutureOrderState(id))
			if (mf.Status == 1) != exists {
				t.Fatalf("edge %d fut[%d] (%s) open=%v want=%v (model status=%d)", edge, slot, id, exists, mf.Status == 1, mf.Status)
			}
			var wantKeys []uint64
			if me.K1 > 0 {
				wantKeys = []uint64{mapProdHeight(phase, me.K1)}
			}
			assertUint64Slice(t, fmt.Sprintf("edge %d fut[%d](%s) hot", edge, slot, id), hotEnv.futExpiryHeightsForOrder(id), wantKeys)
			assertUint64Slice(t, fmt.Sprintf("edge %d fut[%d](%s) cold", edge, slot, id), coldEnv.futExpiryHeightsForOrder(id), wantKeys)
		}
		checkSpot(1, cur.Spot1, cur.SpotExp1)
		checkSpot(2, cur.Spot2, cur.SpotExp2)
		checkFut(1, cur.ColdFut1, cur.ColdExp1)
		checkFut(2, cur.ColdFut2, cur.ColdExp2)
	}

	prev := decodeITFOrderExpiryState(t, trace.States[0])
	edgesReplayed := 0

	for i := 1; i < len(trace.States); i++ {
		cur := decodeITFOrderExpiryState(t, trace.States[i])
		if cur.Edge != int64(i) {
			t.Fatalf("state %d edge=%d want=%d", i, cur.Edge, i)
		}
		edge := cur.Edge
		op := cur.LastOp
		txChain := uint64(cur.LastTxChain)

		if op == 8 {                     
			if len(hotPending) > 0 {
				flushBlock(pendingHeight)
			}
			phase++
			spotOrderID = map[int64]string{}
			futOrderID = map[int64]string{}
			if phase == 1 {
				hotEnv = newFormalOrderExpiryEnv(t, "itf-hot-p1", uint64(cur.NetChainID), true)
				coldEnv = newFormalOrderExpiryEnv(t, "itf-cold-p1", uint64(cur.NetChainID), false)
			} else {
				overflowSV = newMemStateView()
				overflowSV.(*overlayStateView).BindNetworkChainID(uint64(cur.NetChainID))
				overflowSpotOrder = map[int64]*pb.OrderState{}
				overflowFutOrder = map[int64]*pb.FutureOrderState{}
			}
			edgesReplayed++
			prev = cur
			continue
		}

		if phase == 2 {
			                                                                                  
			prodH := mapProdHeight(phase, prev.Height)
			switch op {
			case 1:                 
				id := fmt.Sprintf("over_s%d_e%d", cur.LastId, edge)
				st := &pb.OrderState{
					OrderId: id, Owner: formalMakerAddr, BaseToken: "BTC", QuoteToken: "USDT",
					Side: pb.OrderSide_SELL, Price: "100000000000", Amount: scaleQty(cur.LastQty).String(),
					FilledBase: "0", Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: prodH,
				}
				if err := writeSpotOrderSnapshot(overflowSV, st); err != nil {
					t.Fatalf("edge %d overflow place spot: %v", edge, err)
				}
				overflowSpotOrder[cur.LastId] = st
				expSlot := cur.SpotExp1
				if cur.LastId == 2 {
					expSlot = cur.SpotExp2
				}
				wantDue := mapProdHeight(phase, expSlot.K1)
				if wantDue > 0 {
					if _, ok, _ := overflowSV.Get(keys.KeyOrderExpiry(wantDue, id)); !ok {
						t.Fatalf("edge %d overflow spot missing expected legal due key %d", edge, wantDue)
					}
				} else if kvs, _ := overflowSV.Scan("v1_order_expiry_"); len(kvs) > 1 {
					t.Fatalf("edge %d overflow spot unexpectedly wrote expiry key: %v", edge, kvs)
				}
			case 4:                
				id := fmt.Sprintf("over_f%d_e%d", cur.LastId, edge)
				st := &pb.FutureOrderState{
					OrderId: id, Owner: formalMakerAddr, OwnerAddress: formalMakerAddr,
					Pair: "BTC_USDT", Side: int32(future.Short), Price: "100000000000",
					Amount: scaleQty(cur.LastQty).String(), FilledBase: "0", Leverage: 10,
					Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN, CreateHeight: prodH,
				}
				if err := writeFutureOrderSnapshot(overflowSV, st); err != nil {
					t.Fatalf("edge %d overflow place fut: %v", edge, err)
				}
				overflowFutOrder[cur.LastId] = st
				expSlot := cur.ColdExp1
				if cur.LastId == 2 {
					expSlot = cur.ColdExp2
				}
				wantDue := mapProdHeight(phase, expSlot.K1)
				if st.ExpiryHeight != wantDue {
					t.Fatalf("edge %d overflow fut expiry=%d want=%d", edge, st.ExpiryHeight, wantDue)
				}
			case 5:                
				st := overflowFutOrder[cur.LastId]
				syncFutureOrderExpiryAfterFill(overflowSV, st, false, prodH)
				if st.ExpiryHeight != 0 {
					t.Fatalf("edge %d overflow fut refresh expiry=%d want=0", edge, st.ExpiryHeight)
				}
				if kvs, _ := overflowSV.Scan("v1_future_order_expiry_"); len(kvs) != 0 {
					t.Fatalf("edge %d overflow fut refresh leaked keys: %v", edge, kvs)
				}
			case 7:                
				processSpotBlockHooks(overflowSV, prodH)
				if err := expireFutureOrders(overflowSV, prodH); err != nil {
					t.Fatal(err)
				}
			default:
				t.Fatalf("edge %d unexpected phase-2 op %d", edge, op)
			}
			edgesReplayed++
			prev = cur
			continue
		}

		                                                                          
		blockH := mapProdHeight(phase, prev.Height)
		pendingHeight = blockH

		switch op {
		case 1:                 
			id := fmt.Sprintf("itf_p%d_s%d_e%d", phase, cur.LastId, edge)
			spotOrderID[cur.LastId] = id
			mk := func(e *formalOrderExpiryEnv) *pb.AnyTx {
				return &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
					Base: e.nextBase(id, formalMakerAddr, blockH, txChain),
					Op:   pb.OrderOp_ADD, BaseToken: "BTC", QuoteToken: "USDT",
					Side: pb.OrderSide_SELL, Amount: scaleQty(cur.LastQty).String(),
					Price: spotSlotPrice(e, cur.LastId).String(),
				}}}
			}
			hotPending = append(hotPending, mk(hotEnv))
			coldPending = append(coldPending, mk(coldEnv))
			pendingExpect = append(pendingExpect, true)

		case 2:                 
			id := fmt.Sprintf("itf_p%d_ms%d_e%d", phase, cur.LastId, edge)
			mk := func(e *formalOrderExpiryEnv) *pb.AnyTx {
				return &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
					Base: e.nextBase(id, formalTakerAddr, blockH, txChain),
					Op:   pb.OrderOp_ADD, BaseToken: "BTC", QuoteToken: "USDT",
					Side: pb.OrderSide_BUY, Amount: scaleQty(cur.LastQty).String(),
					Price: spotSlotPrice(e, cur.LastId).String(),
				}}}
			}
			hotPending = append(hotPending, mk(hotEnv))
			coldPending = append(coldPending, mk(coldEnv))
			pendingExpect = append(pendingExpect, true)

		case 3:                  
			id := fmt.Sprintf("itf_p%d_cs%d_e%d", phase, cur.LastId, edge)
			target := spotOrderID[cur.LastId]
			hotPending = append(hotPending, hotEnv.spotCancelTx(id, formalMakerAddr, target, blockH, txChain))
			coldPending = append(coldPending, coldEnv.spotCancelTx(id, formalMakerAddr, target, blockH, txChain))
			pendingExpect = append(pendingExpect, cur.LastAccepted)

		case 4:                
			id := fmt.Sprintf("itf_p%d_f%d_e%d", phase, cur.LastId, edge)
			futOrderID[cur.LastId] = id
			if cur.LastIsClose {
				pendingIsCloseOrder = &pb.FutureOrderState{
					OrderId: id, Owner: formalMakerAddr, OwnerAddress: formalMakerAddr,
					Pair: hotEnv.pair, Side: int32(future.Long), Price: futSlotPrice(hotEnv, cur.LastId).String(),
					Amount: scaleQty(cur.LastQty).String(), FilledBase: "0", Leverage: 10,
					IsClose: true, Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN, CreateHeight: blockH,
				}
			} else {
				mk := func(e *formalOrderExpiryEnv) *pb.AnyTx {
					return &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
						Base: e.nextBase(id, formalMakerAddr, blockH, txChain),
						Pair: e.pair, Side: int32(future.Short), Quantity: scaleQty(cur.LastQty).String(),
						Price: futSlotPrice(e, cur.LastId).String(), Leverage: 10,
					}}}
				}
				hotPending = append(hotPending, mk(hotEnv))
				coldPending = append(coldPending, mk(coldEnv))
				pendingExpect = append(pendingExpect, true)
			}

		case 5:                
			id := fmt.Sprintf("itf_p%d_mf%d_e%d", phase, cur.LastId, edge)
			mk := func(e *formalOrderExpiryEnv) *pb.AnyTx {
				return &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
					Base: e.nextBase(id, formalTakerAddr, blockH, txChain),
					Pair: e.pair, Side: int32(future.Long), Quantity: scaleQty(cur.LastQty).String(),
					Price: futSlotPrice(e, cur.LastId).String(), Leverage: 10,
				}}}
			}
			hotPending = append(hotPending, mk(hotEnv))
			coldPending = append(coldPending, mk(coldEnv))
			pendingExpect = append(pendingExpect, true)

		case 6:                 
			id := fmt.Sprintf("itf_p%d_cf%d_e%d", phase, cur.LastId, edge)
			target := futOrderID[cur.LastId]
			hotPending = append(hotPending, hotEnv.futCancelTx(id, formalMakerAddr, target, blockH, txChain))
			coldPending = append(coldPending, coldEnv.futCancelTx(id, formalMakerAddr, target, blockH, txChain))
			pendingExpect = append(pendingExpect, cur.LastAccepted)

		case 7:                                                                                            
			flushBlock(blockH)
			verifyPhaseABState(edge, cur)

		default:
			t.Fatalf("edge %d unexpected op %d", edge, op)
		}

		                                                                                           
		if i+1 < len(trace.States) && op != 7 {
			next := decodeITFOrderExpiryState(t, trace.States[i+1])
			if next.LastOp == 8 {
				flushBlock(blockH)
				verifyPhaseABState(edge, cur)
			}
		}

		edgesReplayed++
		prev = cur
	}

	if edgesReplayed != 39 {
		t.Fatalf("expected 39 ITF edges replayed, got %d", edgesReplayed)
	}
}
