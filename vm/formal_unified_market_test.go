package vm

import (
	"bytes"
	"crypto/sha256"
	"dex/assetid"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dex/db"
	"dex/formal/itftrace"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const (
	formalMarketBTC   = assetid.BTC
	formalMarketDAI   = assetid.ETHDAI
	formalMarketUSDT  = assetid.ETHUSDT
	formalMarketETH   = assetid.ETH
	formalMarketPair  = formalMarketBTC + "_" + formalMarketDAI
	formalMarketBack  = formalMarketDAI + "_" + formalMarketBTC
	formalMarketChain = uint64(9950120)
)

func TestFormalUnifiedMarketDirection(t *testing.T) {
	                                                                 
	                                                                   
	for _, tc := range []struct {
		name, a, b, base string
		da, db           uint32
	}{
		{"stable quote", formalMarketBTC, formalMarketDAI, formalMarketBTC, 8, 18},
		{"precision overrides stable quote", formalMarketETH, formalMarketUSDT, formalMarketUSDT, 18, 6},
		{"threshold uses stable quote", "0x01", formalMarketUSDT, "0x01", 8, 6},
		{"above threshold overrides", "0x01", formalMarketUSDT, formalMarketUSDT, 9, 6},
		{"FB preferred base", "0x01", assetid.FB, assetid.FB, 8, 8},
		{"FB precision override", assetid.FB, "0x01", "0x01", 8, 0},
		{"full ID tie break", "0x02", "0x01", "0x01", 8, 8},
		{"stable tie break", formalMarketDAI, formalMarketUSDT, formalMarketDAI, 18, 18},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := protocol.CanonicalMarketIdentity(tc.a, tc.b, tc.da, tc.db)
			require.NoError(t, err)
			require.Equal(t, tc.base, got.BaseToken, "market base differs from policy vector")
			reverse, err := protocol.CanonicalMarketIdentity(tc.b, tc.a, tc.db, tc.da)
			require.NoError(t, err)
			require.Equal(t, got, reverse)
		})
	}

	for _, ids := range [][2]string{{"0x01", "0x02"}, {assetid.FB, "0x01"}, {assetid.FB, formalMarketUSDT}, {formalMarketDAI, formalMarketUSDT}} {
		for da := uint32(0); da <= 18; da++ {
			for db := uint32(0); db <= 18; db++ {
				direction, err := protocol.CanonicalMarketIdentity(ids[0], ids[1], da, db)
				require.NoError(t, err)
				reverse, err := protocol.CanonicalMarketIdentity(ids[1], ids[0], db, da)
				require.NoError(t, err)
				require.Equal(t, direction, reverse, "operand order changed direction")
				if direction.BaseToken == ids[1] {
					require.LessOrEqual(t, int(db)-int(da), 2)
				} else {
					require.LessOrEqual(t, int(da)-int(db), 2)
				}
			}
		}
	}

	require.EqualValues(t, 8, protocol.MarketAssetDecimals(formalMarketBTC, proto.Uint32(18)), "forged built-in metadata changed precision")
	require.EqualValues(t, 18, protocol.MarketAssetDecimals(formalMarketDAI, proto.Uint32(0)), "forged built-in metadata changed precision")
	require.EqualValues(t, 8, protocol.MarketAssetDecimals("0x01", nil))
	require.EqualValues(t, 0, protocol.MarketAssetDecimals("0x01", proto.Uint32(0)))
	_, err := protocol.CanonicalMarketIdentity("0x01", "0x01", 8, 8)
	require.Error(t, err)
}

type formalMarketModel struct {
	Op                formalSpotInteger
	Accepted, Reverse bool
	Book              struct {
		Markets struct {
			Entries []json.RawMessage `json:"#set"`
		}
		Resting, Traded                                              bool
		SellerBase, SellerFrozen, SellerQuote, BuyerBase, BuyerQuote formalSpotInteger
	}
}

func loadFormalMarketTrace(t *testing.T) []formalMarketModel {
	t.Helper()
	dir := os.Getenv("DEX_FORMAL_ITF_UNIFIED_MARKET")
	if dir == "" {
		t.Skip("DEX_FORMAL_ITF_UNIFIED_MARKET is set by formal/formal_unified_market.ps1")
	}
	paths, err := filepath.Glob(filepath.Join(dir, "reverseCrossCancelTest_*.itf.json"))
	require.NoError(t, err)
	require.Len(t, paths, 1)
	trace, err := itftrace.Load(paths[0])
	require.NoError(t, err)
	require.Len(t, trace.States, 7)
	states := make([]formalMarketModel, len(trace.States))
	for i, state := range trace.States {
		require.Contains(t, state.Values, "book")
		raw, err := json.Marshal(state.Values)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &states[i]))
	}
	return states
}

func seedFormalMarket(t *testing.T, sv StateView, seller, buyer string) {
	t.Helper()
	for _, token := range []*pb.Token{
		{Address: formalMarketBTC, Metadata: &pb.TokenMetadata{Symbol: "DAI", Decimals: proto.Uint32(18)}, TotalSupply: "20"},
		{Address: formalMarketDAI, Metadata: &pb.TokenMetadata{Symbol: "BTC", Decimals: proto.Uint32(0)}, TotalSupply: "70"},
		{Address: assetid.FB, TotalSupply: "200000000000"},
	} {
		sv.Set(keys.KeyToken(token.Address), mustMarshalProto(t, token))
	}
	for i, owner := range []string{seller, buyer} {
		sv.Set(keys.KeyAccount(owner), mustMarshalProto(t, &pb.Account{Address: owner}))
		SetBalance(sv, owner, assetid.FB, &pb.TokenBalance{Balance: "2000000000"})
		SetBalance(sv, owner, formalMarketBTC, &pb.TokenBalance{Balance: "10"})
		SetBalance(sv, owner, formalMarketDAI, &pb.TokenBalance{Balance: []string{"20", "50"}[i]})
	}
}

func newFormalMarketOrder(t *testing.T, secret byte, nonce uint64, op int64, reverse bool, target string) *pb.AnyTx {
	t.Helper()
	private, err := crypto.ToECDSA(append(make([]byte, 31), secret))
	require.NoError(t, err)
	order := &pb.OrderTx{
		Base: &pb.BaseMessage{
			ChainId: formalMarketChain, FromAddress: strings.ToLower(crypto.PubkeyToAddress(private.PublicKey).Hex()),
			Fee: "1000", Nonce: nonce,
			PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): crypto.CompressPubkey(&private.PublicKey),
			}},
		},
		Op: pb.OrderOp_ADD, BaseToken: formalMarketBTC, QuoteToken: formalMarketDAI,
		Side: pb.OrderSide_SELL, Amount: "2", Price: "300000000",
	}
	if reverse {
		order.BaseToken, order.QuoteToken = order.QuoteToken, order.BaseToken
	}
	switch op {
	case 0:
	case 1:
		order.Side = pb.OrderSide_BUY
	case 2:
		order.Op, order.OpTargetId = pb.OrderOp_REMOVE, target
	default:
		t.Fatalf("unmapped order operation %d", op)
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: order}}
	order.Base.TxId = tx.GenerateTxID()
	hash := sha256.Sum256([]byte(order.Base.TxId))
	signature, err := crypto.Sign(hash[:], private)
	require.NoError(t, err)
	order.Base.Signature = signature[:64]
	require.NoError(t, txverify.VerifyAtHeight(tx, formalMarketChain, 1), "fixture needs a valid signature before VM admission")
	return tx
}

func assertFormalMarketBook(t *testing.T, sv StateView, seller, buyer string, expected formalMarketModel) {
	t.Helper()
	model := expected.Book
	for _, check := range []struct {
		owner, token, available, frozen string
	}{
		{seller, formalMarketBTC, model.SellerBase.Value, model.SellerFrozen.Value},
		{seller, formalMarketDAI, model.SellerQuote.Value, "0"},
		{buyer, formalMarketBTC, model.BuyerBase.Value, "0"},
		{buyer, formalMarketDAI, model.BuyerQuote.Value, "0"},
	} {
		balance := GetBalance(sv, check.owner, check.token)
		require.Equal(t, check.available, balance.Balance, "available %s %s", check.owner, check.token)
		frozen := balance.OrderFrozenBalance
		if frozen == "" {
			frozen = "0"
		}
		require.Equal(t, check.frozen, frozen, "frozen %s %s", check.owner, check.token)
	}
	markets, err := sv.Scan(keys.KeySpotMarketConfigPrefix())
	require.NoError(t, err)
	require.Len(t, markets, len(model.Markets.Entries), "different number of market configurations")
	if len(markets) > 0 {
		identity, err := protocol.DecodeMarketIdentity(formalMarketPair, markets[keys.KeySpotMarketConfig(formalMarketPair)])
		require.NoError(t, err)
		require.Equal(t, formalMarketBTC, identity.BaseToken)
		require.Equal(t, formalMarketDAI, identity.QuoteToken)
	}
	for _, pair := range []string{formalMarketPair, formalMarketBack} {
		for _, side := range []pb.OrderSide{pb.OrderSide_BUY, pb.OrderSide_SELL} {
			rows, err := sv.Scan(keys.KeyOrderPriceIndexPrefix(pair, side, false))
			require.NoError(t, err)
			if model.Resting && pair == formalMarketPair && side == pb.OrderSide_SELL {
				require.Len(t, rows, 1, "canonical resting maker")
			} else {
				require.Empty(t, rows, "unexpected resting maker in %s", pair)
			}
		}
	}
}

func TestFormalUnifiedMarketITF(t *testing.T) {
	trace := loadFormalMarketTrace(t)
	seed := newMemStateView()
	seller := formalWalletActionAddress(t, 0x61)
	buyer := formalWalletActionAddress(t, 0x62)
	seedFormalMarket(t, seed, seller, buyer)
	manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("formal-unified-market", 0))
	require.NoError(t, err)
	t.Cleanup(manager.Close)
	manager.InitWriteQueue(256, 20*time.Millisecond)
	_, err = manager.SyncStateUpdates(0, writeOpsAsInterfaces(seed.Diff()))
	require.NoError(t, err)

	handler := &OrderTxHandler{}
	overlay := NewStateViewWithLimitScanOrderedAndBatch(
		manager.Get, manager.GetKVs, manager.Scan, nil, nil,
		manager.ScanKVWithLimitOrdered, manager.ScanKVWithLimitOrderedAfter,
	)
	assertFormalMarketBook(t, overlay, seller, buyer, trace[0])
	nonces := map[byte]uint64{}
	var body []*pb.AnyTx
	var maker string
	for index, state := range trace[1:] {
		op := state.Op.number(t)
		secret := byte(0x61)
		if op == 1 {
			secret = 0x62
		}
		tx := newFormalMarketOrder(t, secret, nonces[secret], op, state.Reverse, maker)
		if index == 0 {
			changed := proto.Clone(tx).(*pb.AnyTx)
			ord := changed.GetOrderTx()
			ord.BaseToken, ord.QuoteToken = ord.QuoteToken, ord.BaseToken
			ord.Base.TxId = changed.GenerateTxID()
			require.Error(t, txverify.VerifyAtHeight(changed, formalMarketChain, 1),
				"the signature must bind the submitted direction even when the txID is recomputed")
		}
		nonces[secret]++
		body = append(body, tx)
		detached := proto.Clone(tx).(*pb.AnyTx)
		detached.GetBase().ExecutedHeight = 1
		before := overlay.Diff()
		_, receipt, err := handler.DryRun(detached, overlay)
		if state.Accepted {
			require.NoError(t, err)
			require.Equal(t, "SUCCEED", receipt.Status, receipt.Error)
			if op == 0 {
				maker = tx.GetTxId()
			}
		} else {
			require.Equal(t, "FAILED", receipt.Status, "reverse market order unexpectedly succeeded")
			require.Equal(t, before, overlay.Diff(), "reverse rejection changed business state at edge %d", index)
		}
		assertFormalMarketBook(t, overlay, seller, buyer, state)
	}

	registry := NewHandlerRegistry()
	require.NoError(t, registry.Register(handler))
	executor := NewExecutor(manager, registry, nil)
	executor.SetNetworkChainID(formalMarketChain)
	block := &pb.Block{
		BlockHash: "formal-unified-market",
		Header:    &pb.BlockHeader{Height: 1, PrevBlockHash: "formal-parent", StateRoot: manager.GetStateFingerprint(), Miner: keys.KeyNode() + seller},
		Body:      body,
	}
	spec, err := executor.BuildSpecResult(block)
	require.NoError(t, err)
	require.True(t, spec.Valid, spec.Reason)
	require.Len(t, spec.Receipts, len(body))
	for index, receipt := range spec.Receipts {
		if trace[index+1].Accepted {
			require.Equal(t, "SUCCEED", receipt.Status, receipt.Error)
		} else {
			require.Equal(t, "FAILED", receipt.Status, "reverse market order unexpectedly succeeded")
			require.Equal(t, "1000", receipt.Fee, "VM business rejection preserves runtime fee policy")
		}
	}
	require.NoError(t, executor.CommitFinalizedBlock(block))
	durable := NewStateView(manager.Get, manager.Scan)
	assertFormalMarketBook(t, durable, seller, buyer, trace[len(trace)-1])
	price, found, err := durable.Get(keys.KeySpotLastPrice(formalMarketPair))
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "300000000", new(big.Int).SetBytes(price).String(), "one matched price in canonical quote units")
	_, found, err = durable.Get(keys.KeySpotLastPrice(formalMarketBack))
	require.NoError(t, err)
	require.False(t, found)
	root := bytes.Clone(manager.GetStateFingerprint())
	require.Len(t, root, 32)
	require.NoError(t, executor.CommitFinalizedBlock(block))
	require.Equal(t, root, manager.GetStateFingerprint(), "finalized replay changed state root")

	peer, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("formal-unified-peer", 0))
	require.NoError(t, err)
	t.Cleanup(peer.Close)
	peer.InitWriteQueue(256, 20*time.Millisecond)
	_, err = peer.SyncStateUpdates(0, writeOpsAsInterfaces(seed.Diff()))
	require.NoError(t, err)
	other := NewExecutor(peer, registry, nil)
	other.SetNetworkChainID(formalMarketChain)
	require.NoError(t, other.CommitFinalizedBlock(proto.Clone(block).(*pb.Block)))
	require.Equal(t, root, peer.GetStateFingerprint(), "independent block replay changed state root")
	assertFormalMarketBook(t, NewStateView(peer.Get, peer.Scan), seller, buyer, trace[len(trace)-1])
}

func TestFormalUnifiedMarketSameSymbolCannotAcquireStablePriority(t *testing.T) {
	                                                                      
	                                                                                      
	userAsset := "0x" + strings.Repeat("1", 64)
	otherAsset := "0x" + strings.Repeat("f", 64)
	sv := newMemStateView()
	seller, buyer := formalWalletActionAddress(t, 0x61), formalWalletActionAddress(t, 0x62)
	seedFormalMarket(t, sv, seller, buyer)
	for _, token := range []*pb.Token{
		{Address: userAsset, Metadata: &pb.TokenMetadata{Symbol: "USDT", Decimals: proto.Uint32(8)}, TotalSupply: "10"},
		{Address: formalMarketUSDT, Metadata: &pb.TokenMetadata{Symbol: "USDT", Decimals: proto.Uint32(6)}, TotalSupply: "50"},
		{Address: otherAsset, Metadata: &pb.TokenMetadata{Symbol: "OTHER", Decimals: proto.Uint32(8)}, TotalSupply: "20"},
	} {
		sv.Set(keys.KeyToken(token.Address), mustMarshalProto(t, token))
	}
	realMarket, err := loadCanonicalMarketAssets(sv, formalMarketUSDT, otherAsset)
	require.NoError(t, err)
	require.Equal(t, formalMarketUSDT, realMarket.QuoteToken)
	SetBalance(sv, seller, userAsset, &pb.TokenBalance{Balance: "10"})
	order := newFormalMarketOrder(t, 0x61, 0, 0, false, "")
	order.GetOrderTx().BaseToken, order.GetOrderTx().QuoteToken = userAsset, otherAsset
	_, receipt, err := (&OrderTxHandler{}).DryRun(order, sv)
	require.NoError(t, err)
	require.Equal(t, "SUCCEED", receipt.Status, receipt.Error)
	_, found, err := sv.Get(keys.KeySpotMarketConfig(userAsset + "_" + otherAsset))
	require.NoError(t, err)
	require.True(t, found)
}

func TestFormalUnifiedMarketFutureAnchor(t *testing.T) {
	for _, tc := range []struct {
		name, pair  string
		base, quote string
		price       int64
		accept      bool
	}{
		{"reverse price alone", formalMarketBack, "", "", 300000000, false},
		{"reverse identity and price", formalMarketBack, formalMarketDAI, formalMarketBTC, 300000000, false},
		{"canonical identity without price", formalMarketPair, formalMarketBTC, formalMarketDAI, 0, false},
		{"canonical identity and price", formalMarketPair, formalMarketBTC, formalMarketDAI, 300000000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sv := newMemStateView()
			seller, buyer := formalWalletActionAddress(t, 0x61), formalWalletActionAddress(t, 0x62)
			seedFormalMarket(t, sv, seller, buyer)
			if tc.price > 0 {
				sv.Set(keys.KeySpotLastPrice(tc.pair), big.NewInt(tc.price).Bytes())
			}
			if tc.base != "" {
				raw, err := protocol.EncodeMarketIdentity(tc.base, tc.quote)
				require.NoError(t, err)
				sv.Set(keys.KeySpotMarketConfig(tc.pair), raw)
			}
			before := sv.Diff()
			tx := &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
				Base: &pb.BaseMessage{FromAddress: buyer, TxId: fmt.Sprintf("formal-%s", tc.name), ExecutedHeight: 1},
				Pair: tc.pair, Side: 1, Quantity: "2", Price: "300000000", Leverage: 1,
			}}}
			_, receipt, err := (&FutureOrderTxHandler{}).DryRun(tx, sv)
			if tc.accept {
				require.NoError(t, err)
				require.Equal(t, "SUCCEED", receipt.Status, receipt.Error)
				_, found, err := sv.Get(keys.KeyFutureMarketConfig(tc.pair))
				require.NoError(t, err)
				require.True(t, found)
			} else {
				require.Equal(t, "FAILED", receipt.Status, "invalid spot anchor admitted a futures market")
				require.Equal(t, before, sv.Diff(), "invalid spot anchor changed business state")
			}
		})
	}
}
