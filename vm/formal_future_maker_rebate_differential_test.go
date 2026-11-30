package vm

import (
	"dex/assetid"
	"dex/db"
	"dex/formal/itftrace"
	"dex/future"
	"dex/keys"
	"dex/pb"
	"dex/referral"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const formalFutureRebateITFDir = "DEX_FORMAL_ITF_FUTURE_MAKER_REBATE"

var formalFutureRebateOwners = [4]string{
	"0x1111111111111111111111111111111111111111",                                    
	"0x2222222222222222222222222222222222222222",                                              
	"0x3333333333333333333333333333333333333333",              
	"0x4444444444444444444444444444444444444444",                           
}

type formalFutureInteger struct {
	Value string `json:"#bigint"`
}

func (i formalFutureInteger) number(t *testing.T) int64 {
	t.Helper()
	v, err := strconv.ParseInt(i.Value, 10, 64)
	require.NoError(t, err)
	return v
}

type formalFutureMap struct {
	Rows [][2]formalFutureInteger `json:"#map"`
}

func (m formalFutureMap) get(t *testing.T, owner int) int64 {
	t.Helper()
	for _, row := range m.Rows {
		if row[0].number(t) == int64(owner) {
			return row[1].number(t)
		}
	}
	t.Fatalf("missing owner %d in future model map", owner)
	return 0
}

type formalFutureModelState struct {
	Balances            formalFutureMap     `json:"balances"`
	Insurance           formalFutureInteger `json:"insurance"`
	Referrers           formalFutureMap     `json:"referrers"`
	TotalActualFee      formalFutureInteger `json:"totalActualFee"`
	TotalMakerRebate    formalFutureInteger `json:"totalMakerRebate"`
	TotalReferrerRebate formalFutureInteger `json:"totalReferrerRebate"`
	TotalInsuranceFee   formalFutureInteger `json:"totalInsuranceFee"`
	LastTxRolledBack    bool                `json:"lastTxRolledBack"`
	LastTxKind          formalFutureInteger `json:"lastTxKind"`
	LastTxFeeSum        formalFutureInteger `json:"lastTxFeeSum"`
	LastTxRebateSum     formalFutureInteger `json:"lastTxRebateSum"`
}

func loadFormalFutureRebateTrace(t *testing.T, name string, expectedStates int) []formalFutureModelState {
	t.Helper()
	dir := os.Getenv(formalFutureRebateITFDir)
	if dir == "" {
		t.Skip(formalFutureRebateITFDir + " is set by formal/formal_future_maker_rebate.ps1")
	}
	paths, err := filepath.Glob(filepath.Join(dir, name+"_*.itf.json"))
	require.NoError(t, err)
	require.Len(t, paths, 1)
	trace, err := itftrace.Load(paths[0])
	require.NoError(t, err)
	require.Len(t, trace.States, expectedStates)
	out := make([]formalFutureModelState, len(trace.States))
	for idx, row := range trace.States {
		raw, err := json.Marshal(row.Values)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &out[idx]))
	}
	return out
}

func assertFormalFutureStateMatches(t *testing.T, sv StateView, pair string, want formalFutureModelState) {
	t.Helper()
	for idx, addr := range formalFutureRebateOwners {
		bal := GetBalance(sv, addr, "USDT")
		got, ok := new(big.Int).SetString(bal.Balance, 10)
		require.True(t, ok, "parse balance %s", bal.Balance)
		require.Equal(t, want.Balances.get(t, idx), got.Int64(), "owner %d (%s) USDT balance mismatch", idx, addr)
	}
	insBal, err := (&svInsuranceFund{sv: sv}).GetBalance(pair)
	require.NoError(t, err)
	require.Equal(t, want.Insurance.number(t), insBal.Int64(), "insurance fund mismatch")
}

type formalFutureStepFill struct {
	maker    int            
	notional int64
}

type formalFutureTxStep struct {
	kind  int                                         
	fills []formalFutureStepFill
}

func TestFormalFutureMakerRebateITFDifferential(t *testing.T) {
	const pair = "BTC_USDT"
	const height uint64 = 100

	cases := []struct {
		trace string
		steps []formalFutureTxStep
	}{
		{
			trace: "noMakerFillTest",
			steps: []formalFutureTxStep{{kind: 0, fills: []formalFutureStepFill{{maker: -1, notional: 20000}}}},
		},
		{
			trace: "normalMultiMakerFillTest",
			steps: []formalFutureTxStep{{kind: 0, fills: []formalFutureStepFill{
				{maker: 1, notional: 20000},
				{maker: 2, notional: 6667},
			}}},
		},
		{
			trace: "selfTradeNoPreSpendTest",
			steps: []formalFutureTxStep{{kind: 0, fills: []formalFutureStepFill{{maker: 0, notional: 10000}}}},
		},
		{
			trace: "secondFillInsufficientAtomicRollbackTest",
			steps: []formalFutureTxStep{{kind: 0, fills: []formalFutureStepFill{
				{maker: 1, notional: 10000},
				{maker: 2, notional: 10000},
			}}},
		},
		{
			trace: "threePartyCollusionNoArbitrageTest",
			steps: []formalFutureTxStep{{kind: 0, fills: []formalFutureStepFill{{maker: 0, notional: 40000}}}},
		},
		{
			trace: "unboundSelfTradeCostTest",
			steps: []formalFutureTxStep{{kind: 0, fills: []formalFutureStepFill{{maker: 0, notional: 40000}}}},
		},
		{
			trace: "makerEqualsReferrerOverlapTest",
			steps: []formalFutureTxStep{{kind: 0, fills: []formalFutureStepFill{{maker: 1, notional: 20000}}}},
		},
		{
			trace: "liquidationAndAdlZeroFeeTest",
			steps: []formalFutureTxStep{
				{kind: 1, fills: []formalFutureStepFill{{maker: 1, notional: 40000}, {maker: 2, notional: 20000}}},
				{kind: 2, fills: []formalFutureStepFill{{maker: -1, notional: 40000}}},
				{kind: 3, fills: []formalFutureStepFill{{maker: 1, notional: 40000}}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.trace, func(t *testing.T) {
			trace := loadFormalFutureRebateTrace(t, tc.trace, len(tc.steps)+1)
			initial := trace[0]

			seed := newMemStateView()
			seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
			for idx, addr := range formalFutureRebateOwners {
				SetBalance(seed, addr, "USDT", &pb.TokenBalance{Balance: strconv.FormatInt(initial.Balances.get(t, idx), 10)})
				refIdx := initial.Referrers.get(t, idx)
				if refIdx >= 0 {
					refStore := &svReferrerStore{sv: seed}
					require.NoError(t, refStore.SetReferrer(addr, formalFutureRebateOwners[refIdx]))
				}
			}
			require.NoError(t, (&svInsuranceFund{sv: seed}).SetBalance(pair, big.NewInt(initial.Insurance.number(t))))

			sv := newMemStateView()
			for _, op := range seed.Diff() {
				if !op.Del {
					sv.Set(op.Key, append([]byte(nil), op.Value...))
				}
			}
			assertFormalFutureStateMatches(t, sv, pair, initial)

			var cumActual, cumMaker, cumRef, cumIns int64
			for stepIdx, step := range tc.steps {
				want := trace[stepIdx+1]
				snap := sv.Snapshot()
				txID := fmt.Sprintf("formal-fut-%s-%d", tc.trace, stepIdx)
				refEng := newReferralEngine(sv, height, txID)

				var stepActual, stepMaker, stepRef, stepIns int64
				rolledBack := false
				if step.kind == 0 {
					for fillIdx, fl := range step.fills {
						makerAddr := ""
						if fl.maker >= 0 {
							makerAddr = formalFutureRebateOwners[fl.maker]
						}
						res, err := refEng.CalcAndDistributeTradeFee(
							formalFutureRebateOwners[0], makerAddr, pair, "USDT", big.NewInt(fl.notional),
						)
						if err != nil {
							require.NoError(t, sv.Revert(snap))
							rolledBack = true
							stepActual, stepMaker, stepRef, stepIns = 0, 0, 0, 0
							break
						}
						if res != nil {
							writeTradingFeeRecord(sv, res, pair, big.NewInt(fl.notional), height, txID, fillIdx)
							stepActual += res.ActualFee.Int64()
							stepMaker += res.MakerRebate.Int64()
							stepRef += res.ReferrerRebate.Int64()
							stepIns += res.InsuranceAmount.Int64()
						}
					}
				}
				require.Equal(t, want.LastTxRolledBack, rolledBack, "step %d rollback mismatch", stepIdx)
				cumActual += stepActual
				cumMaker += stepMaker
				cumRef += stepRef
				cumIns += stepIns
				require.Equal(t, want.TotalActualFee.number(t), cumActual)
				require.Equal(t, want.TotalMakerRebate.number(t), cumMaker)
				require.Equal(t, want.TotalReferrerRebate.number(t), cumRef)
				require.Equal(t, want.TotalInsuranceFee.number(t), cumIns)
				require.Equal(t, want.LastTxFeeSum.number(t), stepActual)
				require.Equal(t, want.LastTxRebateSum.number(t), stepMaker+stepRef)
				assertFormalFutureStateMatches(t, sv, pair, want)
				assertStrictConservation(t, seed, sv, height)
			}
		})
	}
}

type failingReferrerStore struct{ err error }

func (f failingReferrerStore) GetReferrer(string) (string, bool, error) { return "", false, f.err }
func (f failingReferrerStore) SetReferrer(string, string) error         { return f.err }

func TestFormalFutureMakerRebateArithmeticAndInv7Matrix(t *testing.T) {
	const pair = "BTC_USDT"
	const height uint64 = 100

	runSplit := func(notional int64, hasRef, hasMaker bool) (full, actual, refReb, makerReb, ins int64, res *referral.FeeResult) {
		sv := newMemStateView()
		sv.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		SetBalance(sv, formalFutureRebateOwners[0], "USDT", &pb.TokenBalance{Balance: "1000000000"})
		if hasRef {
			require.NoError(t, (&svReferrerStore{sv: sv}).SetReferrer(formalFutureRebateOwners[0], formalFutureRebateOwners[3]))
		}
		maker := ""
		if hasMaker {
			maker = formalFutureRebateOwners[1]
		}
		eng := newReferralEngine(sv, height, "arith")
		r, err := eng.CalcAndDistributeTradeFee(formalFutureRebateOwners[0], maker, pair, "USDT", big.NewInt(notional))
		require.NoError(t, err)
		if r == nil {
			return 0, 0, 0, 0, 0, nil
		}
		return r.FullFee.Int64(), r.ActualFee.Int64(), r.ReferrerRebate.Int64(), r.MakerRebate.Int64(), r.InsuranceAmount.Int64(), r
	}

	                                                                                                   
	type wantSplit struct {
		notional int64
		hasRef   bool
		hasMaker bool
		full     int64
		actual   int64
		refReb   int64
		makerReb int64
		ins      int64
		wantNil  bool
	}
	exact := []wantSplit{
		{0, false, true, 0, 0, 0, 0, 0, true},
		{1, false, true, 0, 0, 0, 0, 0, true},
		{1999, false, true, 0, 0, 0, 0, 0, true},
		{2000, false, true, 1, 1, 0, 0, 1, false},
		{3334, false, true, 1, 1, 0, 0, 1, false},
		{3334, true, true, 0, 0, 0, 0, 0, true},                                                          
		{4000, true, true, 2, 1, 0, 1, 0, false},
		{6667, false, true, 3, 3, 0, 1, 2, false},
		{6667, true, true, 3, 2, 0, 1, 1, false},
		{8000, true, true, 4, 3, 0, 2, 1, false},
		{10000, false, true, 5, 5, 0, 3, 2, false},
		{10000, true, true, 5, 4, 1, 3, 0, false},
		{16000, true, true, 8, 7, 1, 4, 2, false},
		{19999, true, true, 9, 8, 1, 5, 2, false},
		{20000, true, true, 10, 9, 2, 6, 1, false},
		{30000, true, true, 15, 13, 3, 9, 1, false},
		{32000, true, true, 16, 14, 3, 9, 2, false},
		{40000, false, true, 20, 20, 0, 12, 8, false},         
		{40000, true, true, 20, 18, 4, 12, 2, false},            
		{20000, true, false, 10, 9, 2, 0, 7, false},                                     
	}
	for _, tc := range exact {
		ff, af, rr, mr, ins, r := runSplit(tc.notional, tc.hasRef, tc.hasMaker)
		if tc.wantNil {
			require.Nil(t, r, "expected nil result for notional=%d hasRef=%v hasMaker=%v", tc.notional, tc.hasRef, tc.hasMaker)
		} else {
			require.NotNil(t, r, "expected non-nil result for notional=%d hasRef=%v hasMaker=%v", tc.notional, tc.hasRef, tc.hasMaker)
		}
		require.Equal(t, [5]int64{tc.full, tc.actual, tc.refReb, tc.makerReb, tc.ins}, [5]int64{ff, af, rr, mr, ins},
			"split mismatch notional=%d hasRef=%v hasMaker=%v", tc.notional, tc.hasRef, tc.hasMaker)
	}

	                                                                                         
	for _, hr := range []bool{false, true} {
		for _, hm := range []bool{false, true} {
			type row struct{ ff, af, rr, mr, ins int64 }
			rows := make([]row, 41)
			for F := int64(0); F <= 40; F++ {
				ff, af, rr, mr, ins, _ := runSplit(2000*F, hr, hm)
				rows[F] = row{ff, af, rr, mr, ins}
				                 
				require.Equal(t, af, rr+mr+ins, "inv6 zero-sum F=%d hr=%v hm=%v", F, hr, hm)
				                                
				require.True(t, ff >= af && af >= 0 && rr >= 0 && mr >= 0 && ins >= 0, "inv7a F=%d hr=%v hm=%v", F, hr, hm)
				                                           
				if !hr && F >= 1 {
					require.GreaterOrEqual(t, ins, int64(1), "inv7c unbound positive insurance F=%d hm=%v", F, hm)
				}
				                                                                  
				if hr && hm {
					require.GreaterOrEqual(t, ins, F/10, "inv7c lower bound floor(F/10) F=%d", F)
				}
			}
			for F1 := 0; F1 <= 40; F1++ {
				if hr && hm && F1+10 <= 40 {
					require.Equal(t, rows[F1].ins+1, rows[F1+10].ins, "inv7c period +10 F=%d", F1)
				}
				for F2 := F1; F2 <= 40; F2++ {
					                                                          
					require.LessOrEqual(t, rows[F1].ff, rows[F2].ff, "inv7b fullFee F1=%d F2=%d", F1, F2)
					require.LessOrEqual(t, rows[F1].af, rows[F2].af, "inv7b actualFee F1=%d F2=%d", F1, F2)
					require.LessOrEqual(t, rows[F1].rr, rows[F2].rr, "inv7b referrerRebate F1=%d F2=%d", F1, F2)
					require.LessOrEqual(t, rows[F1].mr, rows[F2].mr, "inv7b makerRebate F1=%d F2=%d", F1, F2)
					                                                                          
					if !hr || !hm {
						require.LessOrEqual(t, rows[F1].ins, rows[F2].ins, "inv7c strict mono F1=%d F2=%d hr=%v hm=%v", F1, F2, hr, hm)
					} else {
						require.GreaterOrEqual(t, rows[F2].ins, rows[F1].ins-1, "inv7c max drop 1 F1=%d F2=%d", F1, F2)
						if F2 >= F1+8 {
							require.GreaterOrEqual(t, rows[F2].ins, rows[F1].ins, "inv7c step-8 non-decrease F1=%d F2=%d", F1, F2)
						}
					}
				}
			}
		}
	}

	                                                                                              
	require.NoError(t, referral.DefaultConfig.Validate())
	badDiscount := referral.DefaultConfig
	badDiscount.RefereeDiscountRate = 9000
	badDiscount.ReferrerRebateRate = 2000
	require.Error(t, badDiscount.Validate(), "discount + referrer > BPS must fail Validate")
	badMaker := referral.DefaultConfig
	badMaker.MakerRebateRate = 4                                   
	require.Error(t, badMaker.Validate(), "makerRebate exceeding budget must fail Validate")

	                                                                                                                  
	svMaker := newMemStateView()
	svMaker.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
	SetBalance(svMaker, formalFutureRebateOwners[1], "USDT", &pb.TokenBalance{Balance: "100000"})
	makerRes, err := newReferralEngine(svMaker, height, "role-maker").CalcAndDistributeFeeWithRole(
		formalFutureRebateOwners[1], pair, "USDT", big.NewInt(40000), referral.RoleMaker,
	)
	require.NoError(t, err)
	require.Nil(t, makerRes, "RoleMaker with MakerFeeRate=0 must charge zero fee")
	require.Equal(t, "100000", GetBalance(svMaker, formalFutureRebateOwners[1], "USDT").Balance)

	                                                                                          
	svErr := newMemStateView()
	svErr.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
	SetBalance(svErr, formalFutureRebateOwners[0], "USDT", &pb.TokenBalance{Balance: "100000"})
	injected := errors.New("injected referrer storage failure")
	errEng := referral.NewEngine(
		failingReferrerStore{err: injected},
		&svReferralBalanceAccessor{sv: svErr, height: height, txID: "err-ref"},
		&svInsuranceFundDepositor{sv: svErr},
		referral.DefaultConfig,
	)
	resErr, err := errEng.CalcAndDistributeTradeFee(formalFutureRebateOwners[0], formalFutureRebateOwners[1], pair, "USDT", big.NewInt(20000))
	require.ErrorIs(t, err, injected, "GetReferrer error must propagate fail-closed")
	require.Nil(t, resErr)
	require.Equal(t, "100000", GetBalance(svErr, formalFutureRebateOwners[0], "USDT").Balance, "error path must not deduct taker")
}

func addFormalAvailableUSDT(t *testing.T, sv StateView, owner string, amount *big.Int) {
	t.Helper()
	require.NoError(t, addBalance(sv, owner, "USDT", amount))
}

func fundFormalFutureRentExemption(t *testing.T, sv StateView) {
	t.Helper()
	                                                                                                                     
	for _, owner := range formalFutureRebateOwners {
		SetBalance(sv, owner, assetid.FB, &pb.TokenBalance{Balance: "20000000000"})
	}
}

func seedFormalFutureBookOrderExact(
	t *testing.T, sv StateView, pair, orderID, owner string,
	side future.Side, price, qty *big.Int, lev uint64,
) {
	t.Helper()
	obSide := pb.OrderSide_BUY
	if side == future.Short {
		obSide = pb.OrderSide_SELL
	}
	st := &pb.FutureOrderState{
		OrderId: orderID, Owner: owner, OwnerAddress: owner, Pair: pair,
		Side: int32(side), Price: price.String(), Amount: qty.String(),
		FilledBase: "0", FilledQuote: "0", Leverage: lev,
		Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN, CreateHeight: 1,
	}
	writeFutureOrderState(t, sv, st)
	req := future.CalcRequiredMargin(qty, price, lev)
	reserveFutureOrderMarginForTest(t, sv, owner, "USDT", orderID, req)
	pk, err := db.PriceToKey128(price.String())
	require.NoError(t, err)
	data, err := proto.Marshal(st)
	require.NoError(t, err)
	sv.Set(keys.KeyFutureOrderPriceIndex(pair, obSide, false, pk, orderID), data)
}

func TestFormalFutureMakerRebateEndToEndVM(t *testing.T) {
	const pair = "BTC_USDT"
	const height uint64 = 100
	scale := future.PriceScale.Int64()

	                                                                                                                                                  
	t.Run("multi_maker_with_referrer_and_ledger_audit", func(t *testing.T) {
		seed := newMemStateView()
		fundFormalFutureRentExemption(t, seed)
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		price := big.NewInt(1 * scale)                   
		seed.Set(keys.KeyFutureMarkPrice(pair), price.Bytes())
		require.NoError(t, (&svReferrerStore{sv: seed}).SetReferrer(formalFutureRebateOwners[0], formalFutureRebateOwners[3]))

		                                                                          
		                                                                          
		seedFormalFutureBookOrderExact(t, seed, pair, "m1", formalFutureRebateOwners[1], future.Short, price, big.NewInt(20000), 10)
		seedFormalFutureBookOrderExact(t, seed, pair, "m2", formalFutureRebateOwners[2], future.Short, price, big.NewInt(6667), 10)
		                                               
		totalQty := big.NewInt(26667)
		reqMargin := future.CalcRequiredMargin(totalQty, price, 10)
		takerExtra := big.NewInt(100)
		addFormalAvailableUSDT(t, seed, formalFutureRebateOwners[0], new(big.Int).Add(reqMargin, takerExtra))

		sv := newMemStateView()
		for _, op := range seed.Diff() {
			if !op.Del {
				sv.Set(op.Key, append([]byte(nil), op.Value...))
			}
		}

		                                                                             
		require.NoError(t, NewLedger(sv).Move(MoveRequest{
			Account: formalFutureRebateOwners[0], Token: "USDT", Amount: reqMargin,
			From: BucketAvailable, To: BucketMargin, Reason: "future_order_margin_freeze",
			Height: height, TxID: "tx-multi", Ref: "tx-multi",
		}))

		res, err := NewFutureMatchEngine(sv, height).OpenOrder(
			formalFutureRebateOwners[0], pair, "USDT", future.Long, totalQty, price, 10, false, 0, reqMargin,
			&pb.BaseMessage{TxId: "tx-multi", FromAddress: formalFutureRebateOwners[0], ExecutedHeight: height},
		)
		require.NoError(t, err)
		require.NotNil(t, res)
		require.Equal(t, totalQty.String(), res.MatchedQty.String(), "expected full match against m1 and m2")
		require.Equal(t, "89", GetBalance(sv, formalFutureRebateOwners[0], "USDT").Balance)               
		require.Equal(t, "6", GetBalance(sv, formalFutureRebateOwners[1], "USDT").Balance)
		require.Equal(t, "1", GetBalance(sv, formalFutureRebateOwners[2], "USDT").Balance)
		require.Equal(t, "2", GetBalance(sv, formalFutureRebateOwners[3], "USDT").Balance)
		insBal, err := (&svInsuranceFund{sv: sv}).GetBalance(pair)
		require.NoError(t, err)
		require.Equal(t, "2", insBal.String())

		                                                                                               
		feeEvents := 0
		for _, ev := range res.Events {
			if ev.Kind != EventFeeCharged {
				continue
			}
			feeEvents++
			require.Equal(t, "taker", ev.Payload["role"])
			require.NotEmpty(t, ev.Payload["maker"])
		}
		require.Equal(t, 2, feeEvents)

		                                                         
		rec0Raw, exists, err := sv.Get(keys.KeyTradingFeeRecord(formalFutureRebateOwners[0], height, "tx-multi", 0))
		require.NoError(t, err)
		require.True(t, exists)
		var rec0 pb.TradingFeeRecord
		require.NoError(t, proto.Unmarshal(rec0Raw, &rec0))
		require.Equal(t, formalFutureRebateOwners[1], rec0.Maker)
		require.Equal(t, "6", rec0.MakerRebate)
		require.Equal(t, "2", rec0.ReferrerRebate)
		require.Equal(t, "1", rec0.InsuranceAmount)

		                                      
		reasonTotals := map[string]int64{}
		for _, owner := range formalFutureRebateOwners {
			rows, err := sv.Scan(keys.KeyUserActivityHeightPrefix(owner, height))
			require.NoError(t, err)
			for _, raw := range rows {
				var entry LedgerEntry
				require.NoError(t, json.Unmarshal(raw, &entry))
				if entry.TxID == "tx-multi" {
					v, err := strconv.ParseInt(entry.Amount, 10, 64)
					require.NoError(t, err)
					reasonTotals[entry.Reason] += v
				}
			}
		}
		require.Equal(t, int64(11), reasonTotals[referral.ReasonTakerFee])
		require.Equal(t, int64(7), reasonTotals[referral.ReasonMakerRebate])
		require.Equal(t, int64(2), reasonTotals[referral.ReasonReferrerRebate])
		assertStrictConservation(t, seed, sv, height)
	})

	                                                         
	                                                                                                             
	                                                                                           
	                                                                  
	                                                                                                             
	                                                               
	t.Run("self_trade_no_prespend_atomic_rollback", func(t *testing.T) {
		seed := newMemStateView()
		fundFormalFutureRentExemption(t, seed)
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		price := big.NewInt(1 * scale)
		seed.Set(keys.KeyFutureMarkPrice(pair), price.Bytes())
		require.NoError(t, (&svReferrerStore{sv: seed}).SetReferrer(formalFutureRebateOwners[0], formalFutureRebateOwners[3]))

		qty := big.NewInt(10000)
		                                                                                                                     
		seedFormalPlanAPosition(t, seed, pair, "self_existing_long", formalFutureRebateOwners[0], future.Long, 10000, 10003, 10000*2*scale, 0)
		                                                                                                     
		seedFormalFutureBookOrderExact(t, seed, pair, "self-m-long", formalFutureRebateOwners[0], future.Long, price, qty, 10)
		                                                                                                             
		reqMargin := future.CalcRequiredMargin(qty, price, 10)
		                                                                                                                                           
		_ = reqMargin

		sv := newMemStateView()
		for _, op := range seed.Diff() {
			if !op.Del {
				sv.Set(op.Key, append([]byte(nil), op.Value...))
			}
		}
		snap := sv.Snapshot()
		_, err := NewFutureMatchEngine(sv, height).OpenOrder(
			formalFutureRebateOwners[0], pair, "USDT", future.Short, qty, price, 10, false, 0, new(big.Int),
			&pb.BaseMessage{TxId: "tx-self-fail", FromAddress: formalFutureRebateOwners[0], ExecutedHeight: height},
		)
		require.Error(t, err, "self-trade with post-PnL Available=3 < actualFee=4 must fail even though 3 + makerRebate(3) >= 4")
		require.NoError(t, sv.Revert(snap))
		require.Equal(t, snapshotMapFromSV(seed), snapshotMapFromSV(sv), "failed self-trade must leave state byte-identical")
	})

	                                                                                                                  
	t.Run("second_fill_insufficient_atomic_rollback", func(t *testing.T) {
		seed := newMemStateView()
		fundFormalFutureRentExemption(t, seed)
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		price := big.NewInt(1 * scale)
		seed.Set(keys.KeyFutureMarkPrice(pair), price.Bytes())
		require.NoError(t, (&svReferrerStore{sv: seed}).SetReferrer(formalFutureRebateOwners[0], formalFutureRebateOwners[3]))

		seedFormalFutureBookOrderExact(t, seed, pair, "rb-m1", formalFutureRebateOwners[1], future.Short, price, big.NewInt(10000), 10)
		seedFormalFutureBookOrderExact(t, seed, pair, "rb-m2", formalFutureRebateOwners[2], future.Short, price, big.NewInt(10000), 10)
		totalQty := big.NewInt(20000)
		reqMargin := future.CalcRequiredMargin(totalQty, price, 10)
		                                                                                            
		addFormalAvailableUSDT(t, seed, formalFutureRebateOwners[0], new(big.Int).Add(reqMargin, big.NewInt(4)))

		sv := newMemStateView()
		for _, op := range seed.Diff() {
			if !op.Del {
				sv.Set(op.Key, append([]byte(nil), op.Value...))
			}
		}
		snap := sv.Snapshot()
		require.NoError(t, NewLedger(sv).Move(MoveRequest{
			Account: formalFutureRebateOwners[0], Token: "USDT", Amount: reqMargin,
			From: BucketAvailable, To: BucketMargin, Reason: "future_order_margin_freeze",
			Height: height, TxID: "tx-rb-fill2", Ref: "tx-rb-fill2",
		}))

		_, err := NewFutureMatchEngine(sv, height).OpenOrder(
			formalFutureRebateOwners[0], pair, "USDT", future.Long, totalQty, price, 10, false, 0, reqMargin,
			&pb.BaseMessage{TxId: "tx-rb-fill2", FromAddress: formalFutureRebateOwners[0], ExecutedHeight: height},
		)
		require.Error(t, err, "insufficient balance on second fill must fail")
		require.NoError(t, sv.Revert(snap))
		require.Equal(t, snapshotMapFromSV(seed), snapshotMapFromSV(sv), "fill-2 failure must revert fill-1 rebates and insurance")
	})

	                                                                                                                                
	t.Run("three_party_collusion_no_arbitrage", func(t *testing.T) {
		seed := newMemStateView()
		fundFormalFutureRentExemption(t, seed)
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		price := big.NewInt(1 * scale)
		seed.Set(keys.KeyFutureMarkPrice(pair), price.Bytes())
		require.NoError(t, (&svReferrerStore{sv: seed}).SetReferrer(formalFutureRebateOwners[0], formalFutureRebateOwners[3]))

		qty := big.NewInt(40000)                                                                                   
		seedFormalFutureBookOrderExact(t, seed, pair, "col-m", formalFutureRebateOwners[0], future.Short, price, qty, 10)
		reqMargin := future.CalcRequiredMargin(qty, price, 10)
		addFormalAvailableUSDT(t, seed, formalFutureRebateOwners[0], new(big.Int).Add(reqMargin, big.NewInt(100)))
		addFormalAvailableUSDT(t, seed, formalFutureRebateOwners[3], big.NewInt(10))

		sv := newMemStateView()
		for _, op := range seed.Diff() {
			if !op.Del {
				sv.Set(op.Key, append([]byte(nil), op.Value...))
			}
		}
		require.NoError(t, NewLedger(sv).Move(MoveRequest{
			Account: formalFutureRebateOwners[0], Token: "USDT", Amount: reqMargin,
			From: BucketAvailable, To: BucketMargin, Reason: "future_order_margin_freeze",
			Height: height, TxID: "tx-collude", Ref: "tx-collude",
		}))

		_, err := NewFutureMatchEngine(sv, height).OpenOrder(
			formalFutureRebateOwners[0], pair, "USDT", future.Long, qty, price, 10, false, 0, reqMargin,
			&pb.BaseMessage{TxId: "tx-collude", FromAddress: formalFutureRebateOwners[0], ExecutedHeight: height},
		)
		require.NoError(t, err)
		                                                                                                               
		                                                      
		                                                                                                                                        
		require.Equal(t, "8094", GetBalance(sv, formalFutureRebateOwners[0], "USDT").Balance)
		require.Equal(t, "14", GetBalance(sv, formalFutureRebateOwners[3], "USDT").Balance)
		insBal, err := (&svInsuranceFund{sv: sv}).GetBalance(pair)
		require.NoError(t, err)
		require.Equal(t, "2", insBal.String())
		assertStrictConservation(t, seed, sv, height)
	})

	                                                                                                       
	t.Run("liquidation_orderbook_zero_fee_zero_rebate", func(t *testing.T) {
		seed := newMemStateView()
		fundFormalFutureRentExemption(t, seed)
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		seed.Set(keys.KeySpotLastPrice(pair), big.NewInt(50000*scale).Bytes())
		markPrice := big.NewInt(49_100 * scale)
		seed.Set(keys.KeyFutureMarkPrice(pair), markPrice.Bytes())
		require.NoError(t, (&svReferrerStore{sv: seed}).SetReferrer(formalFutureRebateOwners[0], formalFutureRebateOwners[3]))
		require.NoError(t, (&svReferrerStore{sv: seed}).SetReferrer(formalFutureRebateOwners[1], formalFutureRebateOwners[3]))
		giveBalance(t, seed, formalFutureRebateOwners[0], "USDT", big.NewInt(1_000_000_000))
		giveBalance(t, seed, formalFutureRebateOwners[3], "USDT", big.NewInt(100))

		aliceMargin := future.CalcRequiredMargin(big.NewInt(scale), big.NewInt(50000*scale), 50)
		writeFuturePosition(t, seed, &pb.FuturePositionState{
			PositionId: "liq_ob_pos", Owner: formalFutureRebateOwners[0], Pair: pair,
			Side: int32(future.Long), EntryPrice: big.NewInt(50000 * scale).String(),
			Quantity: big.NewInt(scale).String(), Margin: aliceMargin.String(),
			Status: int32(future.StatusOpen), OpenHeight: 1,
		})
		bobPrice := big.NewInt(49_200 * scale)
		seedFormalFutureBookOrderExact(t, seed, pair, "liq_bob_bid", formalFutureRebateOwners[1], future.Long, bobPrice, big.NewInt(scale), 10)
		bobAvailBefore := GetBalance(seed, formalFutureRebateOwners[1], "USDT").Balance

		sv := newMemStateView()
		for _, op := range seed.Diff() {
			if !op.Del {
				sv.Set(op.Key, append([]byte(nil), op.Value...))
			}
		}
		results := tryOrderbookLiquidate(sv, pair, height, newFutureEngine(sv, height))
		require.Len(t, results, 1)
		require.Equal(t, "1000000000", GetBalance(sv, formalFutureRebateOwners[0], "USDT").Balance, "liquidated user available balance must not pay trading fee")
		require.Equal(t, bobAvailBefore, GetBalance(sv, formalFutureRebateOwners[1], "USDT").Balance, "orderbook liquidation maker must not receive maker rebate")
		require.Equal(t, "100", GetBalance(sv, formalFutureRebateOwners[3], "USDT").Balance, "referrer must not receive rebate on liquidation")
		for _, owner := range formalFutureRebateOwners {
			feeRows, err := sv.Scan(keys.KeyTradingFeePrefix(owner))
			require.NoError(t, err)
			require.Empty(t, feeRows, "orderbook liquidation must write zero TradingFeeRecord")
			refRows, err := sv.Scan(keys.KeyReferralRebateRecordPrefix(owner))
			require.NoError(t, err)
			require.Empty(t, refRows, "orderbook liquidation must write zero ReferralRebateRecord")
		}
		assertStrictConservation(t, seed, sv, height)
	})

	t.Run("liquidation_markprice_and_adl_zero_fee_zero_rebate", func(t *testing.T) {
		seed := newMemStateView()
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		                                                                             
		markPrice := big.NewInt(80 * scale)
		seed.Set(keys.KeyFutureMarkPrice(pair), markPrice.Bytes())
		require.NoError(t, (&svReferrerStore{sv: seed}).SetReferrer(formalFutureRebateOwners[0], formalFutureRebateOwners[3]))
		require.NoError(t, (&svReferrerStore{sv: seed}).SetReferrer(formalFutureRebateOwners[1], formalFutureRebateOwners[3]))
		giveBalance(t, seed, formalFutureRebateOwners[0], "USDT", big.NewInt(50000))
		giveBalance(t, seed, formalFutureRebateOwners[1], "USDT", big.NewInt(50000))
		giveBalance(t, seed, formalFutureRebateOwners[3], "USDT", big.NewInt(100))

		                                                                                                                   
		seedFormalPlanAPosition(t, seed, pair, "mark_liq_long", formalFutureRebateOwners[0], future.Long, 10, 50, 10*100*scale, 0)
		seedFormalPlanAPosition(t, seed, pair, "adl_opp_short", formalFutureRebateOwners[1], future.Short, 10, 200, 10*100*scale, 0)

		sv := newMemStateView()
		for _, op := range seed.Diff() {
			if !op.Del {
				sv.Set(op.Key, append([]byte(nil), op.Value...))
			}
		}
		eng := newFutureEngine(sv, height)
		liqResults, adlResults, err := eng.CheckAndProcessLiquidations(pair)
		require.NoError(t, err)
		require.Len(t, liqResults, 1)
		require.NotEmpty(t, adlResults, "expected ADL to trigger alongside markPrice liquidation")

		require.Equal(t, "50000", GetBalance(sv, formalFutureRebateOwners[0], "USDT").Balance, "markPrice liquidation must not charge trading fee")
		require.Equal(t, "100", GetBalance(sv, formalFutureRebateOwners[3], "USDT").Balance, "markPrice liquidation & ADL must not pay referrer rebate")
		for _, owner := range formalFutureRebateOwners {
			feeRows, err := sv.Scan(keys.KeyTradingFeePrefix(owner))
			require.NoError(t, err)
			require.Empty(t, feeRows, "markPrice liquidation & ADL must write zero TradingFeeRecord")
			refRows, err := sv.Scan(keys.KeyReferralRebateRecordPrefix(owner))
			require.NoError(t, err)
			require.Empty(t, refRows, "markPrice liquidation & ADL must write zero ReferralRebateRecord")
			actRows, err := sv.Scan(keys.KeyUserActivityHeightPrefix(owner, height))
			require.NoError(t, err)
			for _, raw := range actRows {
				var entry LedgerEntry
				require.NoError(t, json.Unmarshal(raw, &entry))
				require.NotEqual(t, referral.ReasonTakerFee, entry.Reason)
				require.NotEqual(t, referral.ReasonMakerRebate, entry.Reason)
				require.NotEqual(t, referral.ReasonReferrerRebate, entry.Reason)
			}
		}
		assertStrictConservation(t, seed, sv, height)
	})
}
