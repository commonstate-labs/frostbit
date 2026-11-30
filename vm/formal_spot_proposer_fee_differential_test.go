package vm

import (
	"dex/assetid"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"dex/db"
	"dex/formal/itftrace"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"

	"github.com/stretchr/testify/require"
)

const (
	formalSpotFeeITFDir = "DEX_FORMAL_ITF_SPOT_PROPOSER_FEE"
	                                                                          
	                                                                                  
	formalSpotFeeGenesisHeight uint64 = 1
)

var formalSpotFeeOwners = [5]string{
	"spot-fee-buyer",
	"spot-fee-seller",
	"spot-fee-hot",
	"spot-fee-cold",
	"spot-fee-maker2",
}

type formalSpotInteger struct {
	Value string `json:"#bigint"`
}

func (i formalSpotInteger) number(t *testing.T) int64 {
	t.Helper()
	value, err := strconv.ParseInt(i.Value, 10, 64)
	require.NoError(t, err)
	return value
}

type formalSpotMoney struct {
	Rows [][2]formalSpotInteger `json:"#map"`
}

func (m formalSpotMoney) get(t *testing.T, owner int) string {
	t.Helper()
	for _, row := range m.Rows {
		if row[0].number(t) == int64(owner) {
			require.NotEmpty(t, row[1].Value)
			return row[1].Value
		}
	}
	t.Fatalf("missing owner %d in model money map", owner)
	return ""
}

type formalSpotBook struct {
	Base, Quote, BaseFrozen, QuoteFrozen formalSpotMoney
}

type formalSpotModel struct {
	Book                              formalSpotBook
	Reward, RefundedQuote             formalSpotInteger
	DueTakerBase, DueTakerQuote       formalSpotInteger
	DueRebateBase, DueRebateQuote     formalSpotInteger
	DueProposerBase, DueProposerQuote formalSpotInteger
	PaidBase, PaidQuote, PaidTo       formalSpotInteger
	Proposer, Rejected                bool
}

func loadFormalSpotFeeTrace(t *testing.T, name string, expectedStates int) []formalSpotModel {
	t.Helper()
	dir := os.Getenv(formalSpotFeeITFDir)
	if dir == "" {
		t.Skip(formalSpotFeeITFDir + " is set by formal/formal_spot_proposer_fee.ps1")
	}
	paths, err := filepath.Glob(filepath.Join(dir, name+"_*.itf.json"))
	require.NoError(t, err)
	require.Len(t, paths, 1)
	trace, err := itftrace.Load(paths[0])
	require.NoError(t, err)
	require.Len(t, trace.States, expectedStates)
	states := make([]formalSpotModel, len(trace.States))
	for index, row := range trace.States {
		raw, err := json.Marshal(row.Values)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &states[index]))
	}
	return states
}

type formalSpotFeeRollbackHandler struct{ OrderTxHandler }

func (handler *formalSpotFeeRollbackHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	_, receipt, err := handler.OrderTxHandler.DryRun(tx, sv)
	if err != nil {
		return nil, receipt, err
	}
	return nil, receipt, errors.New("formal late spot settlement rejection")
}

type formalSpotFeeCapture struct {
	t        *testing.T
	expected []formalSpotModel
	count    int
	status   string
}

func (capture *formalSpotFeeCapture) capturePostTransactions(StateView, *pb.Block, []*Receipt) error {
	return nil
}

func (capture *formalSpotFeeCapture) capturePostTransaction(sv StateView, b *pb.Block, _ int, tx *pb.AnyTx, receipt *Receipt) error {
	capture.count++
	prev := capture.expected[capture.count-1]
	expected := capture.expected[capture.count]
	require.Equal(capture.t, capture.status, receipt.Status, receipt.Error)
	require.Equal(capture.t, "1000", receipt.Fee)
	assertFormalSpotBook(capture.t, sv, expected.Book)

	var refund, rebateBase, rebateQuote int64
	for _, entry := range formalSpotLedgerEntries(capture.t, sv, b.Header.Height) {
		if entry.TxID == tx.GetTxId() {
			switch entry.Reason {
			case "spot_trade_buyer_refund_diff":
				value, err := strconv.ParseInt(entry.Amount, 10, 64)
				require.NoError(capture.t, err)
				refund += value
			case "spot_trade_maker_rebate":
				value, err := strconv.ParseInt(entry.Amount, 10, 64)
				require.NoError(capture.t, err)
				if entry.Token == "BTC" {
					rebateBase += value
				} else if entry.Token == "USDT" {
					rebateQuote += value
				}
			}
		}
		require.NotEqual(capture.t, "spot_trade_fee_reward", entry.Reason, "same-block txs must not see the fee income")
	}
	require.Equal(capture.t, expected.RefundedQuote.number(capture.t)-prev.RefundedQuote.number(capture.t), refund)
	require.Equal(capture.t, expected.DueRebateBase.number(capture.t)-prev.DueRebateBase.number(capture.t), rebateBase, "spot maker BTC rebate ledger mismatch")
	require.Equal(capture.t, expected.DueRebateQuote.number(capture.t)-prev.DueRebateQuote.number(capture.t), rebateQuote, "spot maker USDT rebate ledger mismatch")

	                                                                                                            
	var evTakerBase, evRebateBase, evMinerBase int64
	var evTakerQuote, evRebateQuote, evMinerQuote int64
	for _, ev := range receipt.Events {
		if ev.Kind != EventOrderMatched {
			continue
		}
		feeStr, hasFee := ev.Payload["spot_taker_fee"]
		require.True(capture.t, hasFee, "ordinary spot fill must emit spot_taker_fee by default from genesis")
		tf, err := strconv.ParseInt(feeStr, 10, 64)
		require.NoError(capture.t, err)
		mr, err := strconv.ParseInt(ev.Payload["spot_maker_rebate"], 10, 64)
		require.NoError(capture.t, err)
		pf, err := strconv.ParseInt(ev.Payload["spot_miner_fee"], 10, 64)
		require.NoError(capture.t, err)
		require.Equal(capture.t, tf, mr+pf, "per-fill event zero-sum violated")
		require.GreaterOrEqual(capture.t, mr, int64(0))
		require.LessOrEqual(capture.t, mr, tf)
		require.Equal(capture.t, tf > 0, pf >= 1, "per-fill takerFee>0 <=> proposerFee>=1 violated")
		switch ev.Payload["spot_taker_fee_token"] {
		case "BTC":
			evTakerBase += tf
			evRebateBase += mr
			evMinerBase += pf
		case "USDT":
			evTakerQuote += tf
			evRebateQuote += mr
			evMinerQuote += pf
		}
	}
	require.Equal(capture.t, expected.DueTakerBase.number(capture.t)-prev.DueTakerBase.number(capture.t), evTakerBase)
	require.Equal(capture.t, expected.DueRebateBase.number(capture.t)-prev.DueRebateBase.number(capture.t), evRebateBase)
	require.Equal(capture.t, expected.DueProposerBase.number(capture.t)-prev.DueProposerBase.number(capture.t), evMinerBase)
	require.Equal(capture.t, expected.DueTakerQuote.number(capture.t)-prev.DueTakerQuote.number(capture.t), evTakerQuote)
	require.Equal(capture.t, expected.DueRebateQuote.number(capture.t)-prev.DueRebateQuote.number(capture.t), evRebateQuote)
	require.Equal(capture.t, expected.DueProposerQuote.number(capture.t)-prev.DueProposerQuote.number(capture.t), evMinerQuote)
	return nil
}

func assertFormalSpotBook(t *testing.T, sv StateView, book formalSpotBook) {
	t.Helper()
	for index, owner := range formalSpotFeeOwners {
		for _, asset := range []struct {
			token             string
			available, frozen formalSpotMoney
		}{
			{"BTC", book.Base, book.BaseFrozen},
			{"USDT", book.Quote, book.QuoteFrozen},
		} {
			balance := GetBalance(sv, owner, asset.token)
			require.Equal(t, asset.available.get(t, index), balance.Balance, "%s %s available", owner, asset.token)
			require.Equal(t, asset.frozen.get(t, index), balance.OrderFrozenBalance, "%s %s frozen", owner, asset.token)
		}
	}
}

func formalSpotLedgerEntries(t *testing.T, sv StateView, height uint64) []LedgerEntry {
	t.Helper()
	var entries []LedgerEntry
	for _, owner := range formalSpotFeeOwners {
		rows, err := sv.Scan(keys.KeyUserActivityHeightPrefix(owner, height))
		require.NoError(t, err)
		for _, raw := range rows {
			var entry LedgerEntry
			require.NoError(t, json.Unmarshal(raw, &entry))
			entries = append(entries, entry)
		}
	}
	return entries
}

func assertFormalSpotPayout(t *testing.T, sv StateView, state formalSpotModel, height uint64) {
	t.Helper()
	want := map[string]string{}
	for token, amount := range map[string]formalSpotInteger{"BTC": state.PaidBase, "USDT": state.PaidQuote} {
		if amount.number(t) > 0 {
			want[token] = amount.Value
		}
	}
	for _, entry := range formalSpotLedgerEntries(t, sv, height) {
		if entry.Reason != "spot_trade_fee_reward" {
			continue
		}
		require.Equal(t, formalSpotFeeOwners[state.PaidTo.number(t)], entry.Account)
		require.Equal(t, want[entry.Token], entry.Amount, "exactly one credit per fee asset")
		delete(want, entry.Token)
	}
	require.Empty(t, want)
}

func seedFormalSpotFeeBook(t *testing.T, state formalSpotModel) StateView {
	t.Helper()
	sv := newMemStateView()
	for _, token := range []string{"BTC", "USDT", assetid.FB} {
		sv.Set(keys.KeyToken(token), mustMarshalProto(t, &pb.Token{Address: token, TotalSupply: "1000000000"}))
	}
	for index, owner := range formalSpotFeeOwners {
		acct := &pb.Account{Address: owner}
		if index == 2 && state.Reward.number(t) >= 0 {
			acct.RewardAddress = formalSpotFeeOwners[state.Reward.number(t)]
		}
		sv.Set(keys.KeyAccount(owner), mustMarshalProto(t, acct))
		SetBalance(sv, owner, assetid.FB, &pb.TokenBalance{Balance: "20000"})
		SetBalance(sv, owner, "BTC", &pb.TokenBalance{
			Balance: state.Book.Base.get(t, index), OrderFrozenBalance: state.Book.BaseFrozen.get(t, index),
		})
		SetBalance(sv, owner, "USDT", &pb.TokenBalance{
			Balance: state.Book.Quote.get(t, index), OrderFrozenBalance: state.Book.QuoteFrozen.get(t, index),
		})
	}
	return sv
}

func newFormalSpotFeeExecutor(t *testing.T, fixture StateView, rollback bool) (*Executor, *db.Manager) {
	t.Helper()
	manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("formal-spot", 0))
	require.NoError(t, err)
	t.Cleanup(manager.Close)
	manager.InitWriteQueue(256, 20*time.Millisecond)
	_, err = manager.SyncStateUpdates(0, writeOpsAsInterfaces(fixture.Diff()))
	require.NoError(t, err)
	registry := NewHandlerRegistry()
	var handler TxHandler = &OrderTxHandler{}
	if rollback {
		handler = &formalSpotFeeRollbackHandler{}
	}
	require.NoError(t, registry.Register(handler))
	executor := NewExecutor(manager, registry, nil)
	                                                                        
	                                                                    
	otherMiner := formalSpotFeeOwners[1]
	executor.LivenessTracker = &staticActiveLivenessTracker{
		miners: []string{otherMiner}, active: map[string]bool{otherMiner: true},
	}
	                                                                                         
	executor.SetNetworkChainID(9951025)
	return executor, manager
}

func formalSpotFeeOrder(owner int, side pb.OrderSide, id string, nonce uint64, quantity, price int64) *pb.OrderTx {
	return &pb.OrderTx{
		Base: &pb.BaseMessage{TxId: id, FromAddress: formalSpotFeeOwners[owner], Nonce: nonce, Fee: "1000"},
		Op:   pb.OrderOp_ADD, BaseToken: "BTC", QuoteToken: "USDT", Side: side,
		Amount: strconv.FormatInt(quantity, 10), Price: strconv.FormatInt(price, 10),
	}
}

type formalSpotMakerLot struct {
	owner int
	qty   int64
	price int64
}

func TestFormalSpotProposerFeeITFDifferential(t *testing.T) {
	cases := []struct {
		trace string
		mode  string
		count int
	}{
		{"twoFillLimitBuyTest", "buy", 1},
		{"takerSellHotFallbackTest", "sell", 1},
		{"noProposerTest", "buy", 1},
		{"failedTransactionTest", "rollback", 1},
		{"selfTradeRewardAliasTest", "self", 1},
		{"selfTradeNonProposerCostTest", "self-non-proposer", 1},
		{"multiMakerFillTest", "multi-maker", 1},
		{"multiOrderAggregationTest", "buy", 2},
	}
	for _, tc := range cases {
		t.Run(tc.trace+"/"+tc.mode, func(t *testing.T) {
			wantStates := tc.count + 2
			if tc.mode == "rollback" {
				wantStates--                                                                   
			}
			trace := loadFormalSpotFeeTrace(t, tc.trace, wantStates)
			initial, final := trace[0], trace[len(trace)-1]
			fixture := seedFormalSpotFeeBook(t, initial)

			var body []*pb.AnyTx
			for index := 0; index < tc.count; index++ {
				owner, side, quantity, price := 0, pb.OrderSide_BUY, int64(7500), int64(300000000)
				makerSide := pb.OrderSide_SELL
				makerLots := []formalSpotMakerLot{
					{owner: 1, qty: 5001, price: 200000000},
					{owner: 1, qty: 2499, price: 200000000},
				}
				switch tc.mode {
				case "sell":
					owner, side, quantity, price = 1, pb.OrderSide_SELL, 5001, 200000000
					makerSide = pb.OrderSide_BUY
					makerLots = []formalSpotMakerLot{{owner: 0, qty: 5001, price: 200000000}}
				case "self":
					quantity = 5001
					makerLots = []formalSpotMakerLot{{owner: 0, qty: 5001, price: 200000000}}
				case "self-non-proposer":
					quantity, price = 12500, 200000000
					makerLots = []formalSpotMakerLot{
						{owner: 0, qty: 10000, price: 100000000},
						{owner: 0, qty: 2500, price: 100000000},
					}
				case "multi-maker":
					quantity, price = 12500, 300000000
					makerLots = []formalSpotMakerLot{
						{owner: 1, qty: 10000, price: 200000000},
						{owner: 4, qty: 2500, price: 200000000},
					}
				}
				for lot, m := range makerLots {
					id := fmt.Sprintf("spot-maker-%03d-%03d", index, lot)
					placeSpotMaker(t, fixture, id, formalSpotFeeOwners[m.owner], makerSide, big.NewInt(m.price), big.NewInt(m.qty))
				}
				order := formalSpotFeeOrder(owner, side, fmt.Sprintf("spot-taker-%d", index), uint64(index), quantity, price)
				body = append(body, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: order}})
			}
			executor, manager := newFormalSpotFeeExecutor(t, fixture, tc.mode == "rollback")
			base := NewStateView(manager.Get, manager.Scan)
			assertFormalSpotBook(t, base, initial.Book)
			height := formalSpotFeeGenesisHeight
			block := &pb.Block{
				BlockHash: "formal-spot-" + tc.trace,
				Header:    &pb.BlockHeader{Height: height, PrevBlockHash: "spot-parent", StateRoot: manager.GetStateFingerprint()},
				Body:      body,
			}
			if initial.Proposer {
				block.Header.Miner = keys.KeyNode() + formalSpotFeeOwners[2]
			}
			status := "SUCCEED"
			if tc.mode == "rollback" {
				status = "FAILED"
			}
			capture := &formalSpotFeeCapture{t: t, expected: trace, status: status}
			result, err := executor.buildDetachedProposal(block, capture)
			if tc.mode == "rollback" {
				require.Zero(t, capture.count, "business rejections continue before the success-only step capture")
				require.NoError(t, err)
				require.Len(t, result.Receipts, 1)
				require.Equal(t, "FAILED", result.Receipts[0].Status)
				require.Equal(t, "1000", result.Receipts[0].Fee)
				require.Contains(t, result.Receipts[0].Error, "formal late spot settlement rejection")
			} else {
				require.Equal(t, tc.count, capture.count)
			}
			assertFormalSpotBook(t, base, initial.Book)
			if final.Rejected {
				require.ErrorContains(t, err, "spot trading fees require a block proposer")
				require.ErrorContains(t, executor.CommitFinalizedBlock(block), "spot trading fees require a block proposer")
				committed, _ := executor.IsBlockCommitted(height)
				require.False(t, committed)
				assertFormalSpotBook(t, base, final.Book)
				return
			}
			require.NoError(t, err)
			require.True(t, result.Valid, result.Reason)
			detached := NewStateView(manager.Get, manager.Scan)
			applyWriteOpsToStateView(detached, result.Diff)
			assertFormalSpotBook(t, detached, final.Book)
			assertFormalSpotPayout(t, detached, final, height)
			rewardData, exists, err := detached.Get(keys.KeyBlockReward(height))
			require.NoError(t, err)
			require.True(t, exists)
			var reward pb.BlockReward
			require.NoError(t, unmarshalProtoCompat(rewardData, &reward))
			require.Equal(t, strconv.Itoa(tc.count*1000), reward.TotalFees, "block reward fee remains the FB runtime fee")
			require.NotEqual(t, "0", reward.OtherMinersReward, "the independent FB split still pays active miners")
			require.NoError(t, executor.CommitFinalizedBlock(block))
			require.NoError(t, executor.CommitFinalizedBlock(block))                                       
			assertFormalSpotBook(t, NewStateView(manager.Get, manager.Scan), final.Book)
		})
	}
}

func TestFormalSpotProposerFeeIntraBlockUnspendableDifferential(t *testing.T) {
	trace := loadFormalSpotFeeTrace(t, "intraBlockProposerFeeUnspendableTest", 3)
	initial, afterBuy, final := trace[0], trace[1], trace[2]
	fixture := seedFormalSpotFeeBook(t, initial)
	placeSpotMaker(t, fixture, "spot-maker-sell-10k", formalSpotFeeOwners[1], pb.OrderSide_SELL, big.NewInt(100000000), big.NewInt(10000))
	placeSpotMaker(t, fixture, "spot-maker-buy-9996", formalSpotFeeOwners[1], pb.OrderSide_BUY, big.NewInt(100000000), big.NewInt(9996))
	executor, manager := newFormalSpotFeeExecutor(t, fixture, false)

	height := formalSpotFeeGenesisHeight
	block := &pb.Block{
		BlockHash: "formal-spot-intrablock-unspendable",
		Header: &pb.BlockHeader{
			Height:        height,
			PrevBlockHash: "spot-parent",
			StateRoot:     manager.GetStateFingerprint(),
			Miner:         keys.KeyNode() + formalSpotFeeOwners[2],
		},
		Body: []*pb.AnyTx{
			{Content: &pb.AnyTx_OrderTx{OrderTx: formalSpotFeeOrder(0, pb.OrderSide_BUY, "tx-buy-10k", 0, 10000, 100000000)}},
			                                                                                                
			{Content: &pb.AnyTx_OrderTx{OrderTx: formalSpotFeeOrder(0, pb.OrderSide_SELL, "tx-sell-9996-early", 1, 9996, 100000000)}},
		},
	}

	result, err := executor.buildDetachedProposal(block, nil)
	require.NoError(t, err)
	require.True(t, result.Valid, result.Reason)
	require.Len(t, result.Receipts, 2)
	require.Equal(t, "SUCCEED", result.Receipts[0].Status, result.Receipts[0].Error)
	require.Equal(t, "FAILED", result.Receipts[1].Status, "same-block tx must not spend pending proposer fee")
	require.Equal(t, "9995", afterBuy.Book.Base.get(t, 0))

	detached := NewStateView(manager.Get, manager.Scan)
	applyWriteOpsToStateView(detached, result.Diff)
	assertFormalSpotBook(t, detached, final.Book)
	assertFormalSpotPayout(t, detached, final, height)
	require.Equal(t, "9996", GetBalance(detached, formalSpotFeeOwners[0], "BTC").Balance)
	require.NoError(t, executor.CommitFinalizedBlock(block))
}

func TestFormalSpotProposerFeeInternalRentExemptionDifferential(t *testing.T) {
	trace := loadFormalSpotFeeTrace(t, "internalRentTest", 3)
	initial, final := trace[0], trace[len(trace)-1]
	fixture := seedFormalSpotFeeBook(t, initial)
	placeSpotMaker(t, fixture, "legacy-rent-maker", formalSpotFeeOwners[1], pb.OrderSide_SELL, big.NewInt(200000000), big.NewInt(5001))
	_, manager := newFormalSpotFeeExecutor(t, fixture, false)
	height := formalSpotFeeGenesisHeight
	sv := NewStateView(manager.Get, manager.Scan)
	order := formalSpotFeeOrder(0, pb.OrderSide_BUY, "internal-rent-conversion", 0, 5001, 200000000)
	order.Base.ExecutedHeight, order.IsMarket, order.MaxSlippageBps = height, true, 100
	_, receipt, err := (&OrderTxHandler{}).handleAddOrderWithLimits(order, sv, big.NewInt(200000000), 32)
	require.NoError(t, err)
	require.Equal(t, "SUCCEED", receipt.Status)
	assertFormalSpotBook(t, sv, final.Book)
	assertFormalSpotPayout(t, sv, final, height)
	require.Nil(t, receipt.spotTradingFees, "internal rent conversion must remain fee-exempt")
	                                                                     
	AuditGlobalConservationDiff(sv.Diff(), height, manager.Get)
}

func TestFormalSpotProposerFeeArithmeticBoundaryMatrix(t *testing.T) {
	                                                                                                 
	_ = loadFormalSpotFeeTrace(t, "boundaryGrossValuesTest", 1)
	type wantRow struct {
		gross, takerFee, makerRebate, proposerFee int64
	}
	boundaries := []wantRow{
		{0, 0, 0, 0},
		{1, 0, 0, 0},
		{1999, 0, 0, 0},
		{2000, 1, 0, 1},
		{2500, 1, 0, 1},
		{4999, 2, 1, 1},
		{5000, 2, 1, 1},
		{10000, 5, 4, 1},
	}
	var tf, mr, pf, makerFee big.Int
	for _, b := range boundaries {
		gross := big.NewInt(b.gross)
		protocol.SpotTradingFee(&makerFee, gross, true)
		require.Zero(t, makerFee.Sign(), "spot maker fee must be zero at gross=%d", b.gross)
		protocol.SplitSpotTakerFee(&tf, &mr, &pf, gross)
		require.Equal(t, b.takerFee, tf.Int64(), "takerFee gross=%d", b.gross)
		require.Equal(t, b.makerRebate, mr.Int64(), "makerRebate gross=%d", b.gross)
		require.Equal(t, b.proposerFee, pf.Int64(), "proposerFee gross=%d", b.gross)
	}
	var prevTF, prevMR, prevPF int64 = -1, -1, -1
	for g := int64(0); g <= 50000; g++ {
		gross := big.NewInt(g)
		protocol.SpotTradingFee(&makerFee, gross, true)
		require.Zero(t, makerFee.Sign(), "spot maker fee must be zero at gross=%d", g)
		protocol.SplitSpotTakerFee(&tf, &mr, &pf, gross)
		tfi, mri, pfi := tf.Int64(), mr.Int64(), pf.Int64()
		require.Equal(t, tfi, mri+pfi, "zero-sum gross=%d", g)
		require.True(t, 0 <= mri && mri <= tfi, "bounds gross=%d", g)
		require.Equal(t, tfi > 0, pfi >= 1, "proposer iff gross=%d", g)
		require.True(t, tfi >= prevTF && mri >= prevMR && pfi >= prevPF, "monotonicity gross=%d", g)
		prevTF, prevMR, prevPF = tfi, mri, pfi
	}
}
