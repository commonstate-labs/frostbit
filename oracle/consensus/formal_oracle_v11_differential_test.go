package consensus

import (
	"encoding/json"
	"fmt"
	"math/big"
	"math/rand"
	"os"
	"strconv"
	"testing"

	"dex/buyback"
	"dex/formal/itftrace"
	"dex/pb"
	"dex/protocol"
)

const formalV11OracleBuybackITFEnv = "DEX_FORMAL_ITF_ORACLE_BUYBACK_V11"

                                                                                                                

type itfBig struct {
	V string `json:"#bigint"`
}

func (b itfBig) Int64() int64 {
	v, err := strconv.ParseInt(b.V, 10, 64)
	if err != nil {
		panic("invalid itf bigint: " + b.V)
	}
	return v
}

type itfOracleAgg struct {
	Valid       bool   `json:"valid"`
	WPart       itfBig `json:"wPart"`
	WInlier     itfBig `json:"wInlier"`
	Median      itfBig `json:"median"`
	JumpPending bool   `json:"jumpPending"`
	Issue       itfBig `json:"issue"`
}

type itfFeedState struct {
	Valid            bool   `json:"valid"`
	Price            itfBig `json:"price"`
	UpdatedHeight    itfBig `json:"updatedHeight"`
	JumpStreak       itfBig `json:"jumpStreak"`
	PendingJumpPrice itfBig `json:"pendingJumpPrice"`
	LastIssue        itfBig `json:"lastIssue"`
}

type itfPerpMarket struct {
	Is24x7          bool   `json:"is24x7"`
	Mode            itfBig `json:"mode"`
	Protection      itfBig `json:"protection"`
	HaltedByGov     bool   `json:"haltedByGov"`
	GovStatus       itfBig `json:"govStatus"`
	Anchor          itfBig `json:"anchor"`
	InternalRef     itfBig `json:"internalRef"`
	PrevInternalRef itfBig `json:"prevInternalRef"`
	ThinBookHalted  bool   `json:"thinBookHalted"`
	LastDepth       itfBig `json:"lastDepth"`
	LastSpreadBps   itfBig `json:"lastSpreadBps"`
	ReopenStreak    itfBig `json:"reopenStreak"`
	LastPriceHeight itfBig `json:"lastPriceHeight"`
	MarkPrice       itfBig `json:"markPrice"`
	HasValidMark    bool   `json:"hasValidMark"`
	MaxLeverage     itfBig `json:"maxLeverage"`
	MmRateBps       itfBig `json:"mmRateBps"`
	InsFloor        itfBig `json:"insFloor"`
	PosQty          itfBig `json:"posQty"`
	PosEntryPrice   itfBig `json:"posEntryPrice"`
	PosMarginDai    itfBig `json:"posMarginDai"`
}

type itfModelState struct {
	Height             itfBig        `json:"height"`
	Edge               itfBig        `json:"edge"`
	LastOp             itfBig        `json:"lastOp"`
	V11Active          bool          `json:"v11Active"`
	LastTargetMkt      itfBig        `json:"lastTargetMkt"`
	LastHonestLo       itfBig        `json:"lastHonestLo"`
	LastHonestHi       itfBig        `json:"lastHonestHi"`
	LastAgg            itfOracleAgg  `json:"lastAgg"`
	FeedA              itfFeedState  `json:"feedA"`
	MktA               itfPerpMarket `json:"mktA"`
	FeedB              itfFeedState  `json:"feedB"`
	MktB               itfPerpMarket `json:"mktB"`
	InsuranceDai       itfBig        `json:"insuranceDai"`
	InsShortfall       itfBig        `json:"insShortfall"`
	OiNotional         itfBig        `json:"oiNotional"`
	BuybackPoolDai     itfBig        `json:"buybackPoolDai"`
	SpotRefEma         itfBig        `json:"spotRefEma"`
	AnchorSamples      itfBig        `json:"anchorSamples"`
	AnchorLastHeight   itfBig        `json:"anchorLastHeight"`
	InitTotalDai       itfBig        `json:"initTotalDai"`
	UserTakerDai       itfBig        `json:"userTakerDai"`
	UserMakerDai       itfBig        `json:"userMakerDai"`
	UserRefDai         itfBig        `json:"userRefDai"`
	BuybackFrozenDai   itfBig        `json:"buybackFrozenDai"`
	RentRecycleDai     itfBig        `json:"rentRecycleDai"`
	RentUserDai        itfBig        `json:"rentUserDai"`
	LegacyMarketInsDai itfBig        `json:"legacyMarketInsDai"`
	InitTotalFb        itfBig        `json:"initTotalFb"`
	TotalSupplyFb      itfBig        `json:"totalSupplyFb"`
	CumBurnedFb        itfBig        `json:"cumBurnedFb"`
	ValidatorFb        itfBig        `json:"validatorFb"`
	RuntimeFeePoolFb   itfBig        `json:"runtimeFeePoolFb"`
}

func decodeModelState(t *testing.T, st itftrace.State) itfModelState {
	t.Helper()
	raw, err := json.Marshal(st.Values)
	if err != nil {
		t.Fatalf("marshal itf state: %v", err)
	}
	var out itfModelState
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal itf state: %v", err)
	}
	return out
}

func wadOf(scaled int64) *big.Int {
	                                                                               
	return new(big.Int).Mul(big.NewInt(scaled), big.NewInt(1_000_000_000_000_000))
}

func daiOf(n int64) *big.Int {
	return new(big.Int).Mul(big.NewInt(n), protocol.OracleWAD)
}

func mapModelProtection(p int64) pb.OracleProtectionReason {
	switch p {
	case 0:
		return pb.OracleProtectionReason_ORACLE_PROTECT_NONE
	case 1:
		return pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START
	case 2:
		return pb.OracleProtectionReason_ORACLE_PROTECT_MARKET_HALTED
	case 3:
		return pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE
	case 4:
		return pb.OracleProtectionReason_ORACLE_PROTECT_FEED_DISAGREEMENT
	case 5:
		return pb.OracleProtectionReason_ORACLE_PROTECT_THIN_BOOK_CLOSED
	default:
		return pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START
	}
}

                                                                                                      

func TestFormalOracleBuybackV11ConsensusITFReplay(t *testing.T) {
	tracePath := os.Getenv(formalV11OracleBuybackITFEnv)
	if tracePath == "" {
		runStandaloneEquivalentConsensusTrace(t)
		return
	}
	trace, err := itftrace.Load(tracePath)
	if err != nil {
		t.Fatalf("load ITF trace %s: %v", tracePath, err)
	}
	if len(trace.States) != 50 {
		t.Fatalf("expected 50 ITF states (49 edges), got %d", len(trace.States))
	}

	                                                                                
	feedACfg := &pb.OracleFeed{
		FeedId: "USEQ_AAPL_USD", MinSources: 3, MaxValidatorDevBps: 500,
		MaxJumpBps: 1000, JumpConfirmRounds: 2, MaxStaleBlocks: 3, Enabled: true,
	}
	feedBCfg := &pb.OracleFeed{
		FeedId: "CRYPTO_BTC_USDT", MinSources: 3, MaxValidatorDevBps: 500,
		MaxJumpBps: 1000, JumpConfirmRounds: 2, MaxStaleBlocks: 3, Enabled: true,
	}
	schedA := &pb.OracleMarketSchedule{
		Is_24X7:                false,
		OpenWindows:            USEquityMarketSchedule(nil).OpenWindows,
		ReopenConfirmRounds:    2,
		ClosedMaxDevBps:        500,        
		ClosedMaxStepBps:       200,      
		ClosedEmaWindow:        2,                          
		ClosedTradeWeightBps:   5000,
		ClosedImpactNotional:   daiOf(10).String(),
		ClosedMinDepth:         daiOf(100).String(),
		ClosedMaxSpreadBps:     200,
		ClosedMinTradeNotional: daiOf(1).String(),
		ClosedTradeOutlierBps:  10000,
	}
	mktA := &pb.OracleMarket{
		Pair: protocol.OraclePerpPair("AAPL"), BaseCode: "AAPL", QuoteToken: "ETH.DAI",
		FeedId: feedACfg.FeedId, Status: pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE,
		Schedule: schedA,
	}
	mktB := &pb.OracleMarket{
		Pair: protocol.OraclePerpPair("BTC"), BaseCode: "BTC", QuoteToken: "ETH.DAI",
		FeedId: feedBCfg.FeedId, Status: pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE,
		Schedule: Crypto24x7Schedule(),
	}
	bbCfg := &pb.BuybackConfig{
		Enabled: true, IntervalBlocks: 2, MinQuotePerExec: "200", MaxQuotePerExec: "1200",
		MaxSlippageBps: 500, MaxMakersPerExec: 64, EmaWindowBlocks: 3, MinAnchorVolDai: "1000",
		MinAnchorSamples: 1, EmaSampleClampBps: 1000,
	}
	bbState := &pb.BuybackState{}

	var (
		feedASt, feedBSt *pb.OracleFeedState
		rtA, rtB         *pb.OracleMarketRuntimeState
	)
	const openTs int64 = 1704124800                                                                       
	const closedTs int64 = 1704150000                                         

	weights := []uint64{10, 7, 6, 4, 3}
	mkQuotes := func(prices [5]int64, reported [5]bool) []ValidatorQuote {
		var qs []ValidatorQuote
		for i := 0; i < 5; i++ {
			if reported[i] {
				qs = append(qs, ValidatorQuote{
					Validator: fmt.Sprintf("v%d", i), Weight: weights[i], PriceWad: wadOf(prices[i]),
				})
			}
		}
		return qs
	}

	prev := decodeModelState(t, trace.States[0])
	replayed := 0
	for i := 1; i < len(trace.States); i++ {
		cur := decodeModelState(t, trace.States[i])
		edge := i - 1
		h := uint64(cur.Height.Int64())

		                                          
		sumDai := cur.UserTakerDai.Int64() + cur.UserMakerDai.Int64() + cur.UserRefDai.Int64() +
			cur.InsuranceDai.Int64() + cur.BuybackPoolDai.Int64() + cur.BuybackFrozenDai.Int64() +
			cur.RentRecycleDai.Int64() + cur.RentUserDai.Int64() + cur.LegacyMarketInsDai.Int64() +
			cur.MktA.PosMarginDai.Int64() + cur.MktB.PosMarginDai.Int64()
		if sumDai != cur.InitTotalDai.Int64() {
			t.Fatalf("edge %d model DAI conservation mismatch: sum=%d init=%d", edge, sumDai, cur.InitTotalDai.Int64())
		}
		if cur.TotalSupplyFb.Int64()+cur.CumBurnedFb.Int64() != cur.InitTotalFb.Int64() {
			t.Fatalf("edge %d model FB supply conservation mismatch", edge)
		}

		                                                  
		mktA.HaltedByGov = cur.MktA.HaltedByGov
		mktB.HaltedByGov = cur.MktB.HaltedByGov

		switch cur.LastOp.Int64() {
		case 2:                                                                          
			var (
				res       AggregateFeedResult
				targetMkt = cur.LastTargetMkt.Int64()
			)
			switch edge {
			case 4:                                                                    
				res = AggregateFeedRound(feedACfg, feedASt, mkQuotes([5]int64{1000, 1010, 5000, 1005, 5000}, [5]bool{true, true, true, true, true}), 30, uint64(edge), h)
				feedASt = res.State
				rtA = AdvanceMarketSession(rtA, SessionAdvanceInput{
					Market: mktA, BlockTsSec: openTs, Height: h,
					ExtPriceValid: res.Applied, ExtPriceWad: res.AppliedPriceWad, ExtIssue: res.Issue,
				})
			case 5:                                
				res = AggregateFeedRound(feedBCfg, feedBSt, mkQuotes([5]int64{1000, 1000, 1000, 1000, 1000}, [5]bool{true, true, true, true, true}), 30, uint64(edge), h)
				feedBSt = res.State
				rtB = AdvanceMarketSession(rtB, SessionAdvanceInput{
					Market: mktB, BlockTsSec: openTs, Height: h,
					ExtPriceValid: res.Applied, ExtPriceWad: res.AppliedPriceWad, ExtIssue: res.Issue,
				})
			case 6:                           
				res = AggregateFeedRound(feedACfg, feedASt, mkQuotes([5]int64{1000, 1000, 1000, 1000, 1000}, [5]bool{false, true, true, true, true}), 30, uint64(edge), h)
				feedASt = res.State
			case 7:                                
				res = AggregateFeedRound(feedACfg, feedASt, mkQuotes([5]int64{1200, 1200, 1200, 1200, 1200}, [5]bool{true, true, true, true, true}), 30, uint64(edge), h)
				feedASt = res.State
			case 8:                                 
				res = AggregateFeedRound(feedACfg, feedASt, mkQuotes([5]int64{800, 800, 800, 800, 800}, [5]bool{true, true, true, true, true}), 30, uint64(edge), h)
				feedASt = res.State
			}
			if edge >= 4 && edge <= 8 {
				prodValid := res.Applied || res.JumpPending
				if prodValid != cur.LastAgg.Valid || int64(res.ParticipatingW) != cur.LastAgg.WPart.Int64() || res.JumpPending != cur.LastAgg.JumpPending {
					t.Fatalf("edge %d oracle agg mismatch: prod=(valid=%v,wPart=%d,pending=%v) model=(valid=%v,wPart=%d,pending=%v)",
						edge, prodValid, res.ParticipatingW, res.JumpPending, cur.LastAgg.Valid, cur.LastAgg.WPart.Int64(), cur.LastAgg.JumpPending)
				}
				if prodValid && res.RawMedianWad.Cmp(wadOf(cur.LastAgg.Median.Int64())) != 0 {
					t.Fatalf("edge %d median mismatch: prod=%s model=%s", edge, res.RawMedianWad, wadOf(cur.LastAgg.Median.Int64()))
				}
				                                                                           
				if targetMkt == 0 && rtB != nil && rtB.Protection != mapModelProtection(cur.MktB.Protection.Int64()) {
					t.Fatalf("edge %d mktA round polluted mktB protection: prod=%v model=%v", edge, rtB.Protection, mapModelProtection(cur.MktB.Protection.Int64()))
				}
			}

		case 4:                                                                                                       
			rtA = AdvanceMarketSession(rtA, SessionAdvanceInput{
				Market: mktA, BlockTsSec: closedTs, Height: h,
			})
			if rtA.SessionMode != pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED {
				t.Fatalf("edge %d expected SCHEDULED_CLOSED, got %v", edge, rtA.SessionMode)
			}
			if rtA.ThinBookHalted != cur.MktA.ThinBookHalted {
				t.Fatalf("edge %d thinBookHalted mismatch: prod=%v model=%v", edge, rtA.ThinBookHalted, cur.MktA.ThinBookHalted)
			}
			if rtA.Protection != mapModelProtection(cur.MktA.Protection.Int64()) {
				t.Fatalf("edge %d mktA protection mismatch: prod=%v model=%v", edge, rtA.Protection, mapModelProtection(cur.MktA.Protection.Int64()))
			}

		case 5:                                                                                                                
			anchorBI := wadOf(prev.MktA.Anchor.Int64())
			prevRefBI := wadOf(prev.MktA.InternalRef.Int64())
			var bids, asks []OrderBookLevel
			var trades []ClosedTradeSample
			switch edge {
			case 10:
				bids = []OrderBookLevel{{PriceWad: wadOf(1995), Qty: MulDivHalfUp(daiOf(200), ContractQtyScale, wadOf(1995))}}
				asks = []OrderBookLevel{{PriceWad: wadOf(2005), Qty: MulDivHalfUp(daiOf(200), ContractQtyScale, wadOf(2005))}}
				trades = []ClosedTradeSample{{PriceWad: wadOf(2000), Notional: daiOf(20)}}
			case 11:
				bids = []OrderBookLevel{{PriceWad: wadOf(985), Qty: MulDivHalfUp(daiOf(50), ContractQtyScale, wadOf(985))}}
				asks = []OrderBookLevel{{PriceWad: wadOf(1015), Qty: MulDivHalfUp(daiOf(50), ContractQtyScale, wadOf(1015))}}
			case 32:
				bids = []OrderBookLevel{{PriceWad: wadOf(1038), Qty: MulDivHalfUp(daiOf(200), ContractQtyScale, wadOf(1038))}}
				asks = []OrderBookLevel{{PriceWad: wadOf(1042), Qty: MulDivHalfUp(daiOf(200), ContractQtyScale, wadOf(1042))}}
				trades = []ClosedTradeSample{{PriceWad: wadOf(1040), Notional: daiOf(20)}}
			}
			cr := ComputeClosedInternalRef(schedA, anchorBI, prevRefBI, bids, asks, trades)
			refBefore := rtA.InternalRefWad
			rtA = AdvanceMarketSession(rtA, SessionAdvanceInput{
				Market: mktA, BlockTsSec: closedTs, Height: h,
				HasClosedTick: true, ClosedRef: &cr,
			})
			if edge == 10 {
				if cr.ThinBook {
					t.Fatalf("edge 10 unexpected thin book")
				}
				scaledRef := new(big.Int).Quo(cr.NextRefWad, big.NewInt(1_000_000_000_000_000)).Int64()
				if scaledRef != cur.MktA.InternalRef.Int64() {
					t.Fatalf("edge 10 closed ref=%d want model=%d", scaledRef, cur.MktA.InternalRef.Int64())
				}
			} else if edge == 11 {
				if !cr.ThinBook || !rtA.ThinBookHalted || rtA.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_THIN_BOOK_CLOSED {
					t.Fatalf("edge 11 expected thin book halt, got cr=%+v rtA=%+v", cr, rtA)
				}
				                                                                      
				if pB := DeriveMarketPermissions(mktB, rtB); !pB.CanOpenNewRisk {
					t.Fatalf("edge 11 mktA thin book leaked into mktB perms: %+v", pB)
				}
			} else if edge == 32 {
				                                                                            
				if rtA.InternalRefWad != refBefore || rtA.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_MARKET_HALTED {
					t.Fatalf("edge 32 HaltedByGov must freeze closed internalRef and keep MARKET_HALTED: before=%s after=%+v", refBefore, rtA)
				}
			}

		case 6:                   
			rtA = AdvanceMarketSession(rtA, SessionAdvanceInput{
				Market: mktA, BlockTsSec: openTs, Height: h, ExtPriceValid: false,
			})
			if rtA.SessionMode != pb.OracleSessionMode_ORACLE_SESSION_REOPEN_CONFIRM {
				t.Fatalf("edge %d expected REOPEN_CONFIRM, got %v", edge, rtA.SessionMode)
			}

		case 7:                   
			rtA = AdvanceMarketSession(rtA, SessionAdvanceInput{
				Market: mktA, BlockTsSec: openTs, Height: h,
				ExtPriceValid: true, ExtPriceWad: wadOf(1010),
			})
			wantMode := pb.OracleSessionMode(cur.MktA.Mode.Int64())
			if rtA.SessionMode != wantMode || int64(rtA.ReopenConfirmStreak) != cur.MktA.ReopenStreak.Int64() {
				t.Fatalf("edge %d reopen mismatch: prod=(mode=%v,streak=%d) model=(mode=%v,streak=%d)",
					edge, rtA.SessionMode, rtA.ReopenConfirmStreak, wantMode, cur.MktA.ReopenStreak.Int64())
			}

		case 10:                                                                     
			if edge == 30 {
				rtA = AdvanceMarketSession(rtA, SessionAdvanceInput{
					Market: mktA, BlockTsSec: openTs, Height: h, ExtPriceValid: true, ExtPriceWad: wadOf(1010),
				})
				if rtA.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_MARKET_HALTED {
					t.Fatalf("edge 30 mktA halt failed: %+v", rtA)
				}
				if pB := DeriveMarketPermissions(mktB, rtB); !pB.CanOpenNewRisk {
					t.Fatalf("edge 30 mktA halt polluted mktB: %+v", pB)
				}
			}

		case 11:                                                
			deltaIns := cur.InsuranceDai.Int64() - prev.InsuranceDai.Int64()
			deltaBuy := cur.BuybackPoolDai.Int64() - prev.BuybackPoolDai.Int64()
			net := deltaIns + deltaBuy
			target := buyback.ComputeInsuranceTarget(big.NewInt(prev.MktA.InsFloor.Int64()), big.NewInt(prev.OiNotional.Int64()), big.NewInt(prev.OiNotional.Int64()), buyback.PriceScale, 1000)
			gotIns, gotBuy := buyback.SplitNetTakerFee(
				big.NewInt(net), big.NewInt(prev.InsuranceDai.Int64()),
				big.NewInt(prev.InsShortfall.Int64()), target, true,
			)
			if gotIns.Int64() != deltaIns || gotBuy.Int64() != deltaBuy {
				t.Fatalf("edge %d buyback split mismatch: prod=(%d,%d) model=(%d,%d)",
					edge, gotIns.Int64(), gotBuy.Int64(), deltaIns, deltaBuy)
			}

		case 14:                                                               
			if cur.AnchorSamples.Int64() > prev.AnchorSamples.Int64() {
				ok := buyback.UpdateSpotRefEMA(bbState, bbCfg, h, big.NewInt(100), big.NewInt(1000))
				if !ok || bbState.SpotRefEmaWad != strconv.FormatInt(cur.SpotRefEma.Int64(), 10) {
					t.Fatalf("edge %d user spot EMA mismatch: ok=%v ema=%s model=%d", edge, ok, bbState.SpotRefEmaWad, cur.SpotRefEma.Int64())
				}
			}

		case 15:                                                                          
			emaBefore := bbState.SpotRefEmaWad
			plan := buyback.PlanPeriodicBuyback(big.NewInt(prev.BuybackPoolDai.Int64()), bbCfg, bbState, h)
			if !plan.ShouldExec {
				t.Fatalf("edge %d expected buyback plan executable, skip=%s", edge, plan.SkipReason)
			}
			wantLimit := (prev.SpotRefEma.Int64() * 10500) / 10000
			if plan.LimitPrice.Int64() != wantLimit {
				t.Fatalf("edge %d limitPrice=%d want=%d", edge, plan.LimitPrice.Int64(), wantLimit)
			}
			if bbState.SpotRefEmaWad != emaBefore {
				t.Fatalf("edge %d buyback polluted EMA", edge)
			}

		case 16:                                                    
			plan := buyback.PlanPeriodicBuyback(big.NewInt(prev.BuybackPoolDai.Int64()), bbCfg, bbState, h)
			if plan.ShouldExec {
				t.Fatalf("edge %d expected buyback skipped on empty anchor, got exec=%+v", edge, plan)
			}

		case 19:                                                                                         
			if edge == 45 {
				bFresh := feedBSt != nil && feedBSt.Valid && (h-feedBSt.UpdatedHeight <= feedBCfg.MaxStaleBlocks)
				rtB = AdvanceMarketSession(rtB, SessionAdvanceInput{
					Market: mktB, BlockTsSec: openTs, Height: h,
					ExtPriceValid: bFresh, ExtIssue: pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE,
				})
				if bFresh || rtB.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE {
					t.Fatalf("edge 45 stale edge missed on mktB: fresh=%v rtB=%+v", bFresh, rtB)
				}
			}
		}

		replayed++
		prev = cur
	}
	if replayed != 49 {
		t.Fatalf("replayed %d ITF edges, want 49", replayed)
	}
}

func runStandaloneEquivalentConsensusTrace(t *testing.T) {
	t.Helper()
	feed := &pb.OracleFeed{FeedId: "CRYPTO_BTC_USDT", MinSources: 3, MaxValidatorDevBps: 500, MaxJumpBps: 1000, JumpConfirmRounds: 2}
	res := AggregateFeedRound(feed, nil, []ValidatorQuote{
		{Validator: "v0", Weight: 10, PriceWad: wadOf(1000)},
		{Validator: "v1", Weight: 7, PriceWad: wadOf(1010)},
		{Validator: "v2", Weight: 6, PriceWad: wadOf(5000)},
		{Validator: "v3", Weight: 4, PriceWad: wadOf(1005)},
		{Validator: "v4", Weight: 3, PriceWad: wadOf(5000)},
	}, 30, 1, 2)
	if !res.Applied || res.RawMedianWad.Cmp(wadOf(1000)) < 0 || res.RawMedianWad.Cmp(wadOf(1010)) > 0 {
		t.Fatalf("standalone byzantine tight bound failed: %+v", res)
	}
}

                                                                                                                                              

func TestFormalOracleBuybackV11ByzantineWeightedMedianAndJumpMatrix(t *testing.T) {
	feed := &pb.OracleFeed{
		FeedId:             "CRYPTO_BTC_USDT",
		MinSources:         3,
		MaxValidatorDevBps: 500,       
		MaxJumpBps:         1000,       
		JumpConfirmRounds:  2,
		MaxStaleBlocks:     100,
	}

	                                                                     
	if w := resolveValidatorWeight(99, 0); w != protocol.MaxConsensusWeight {
		t.Fatalf("weight cap failed: got %d want %d", w, protocol.MaxConsensusWeight)
	}
	if hasStrictTwoThirds(20, 30) {
		t.Fatalf("20/30 == 2/3 must fail strict > 2/3")
	}
	if !hasStrictTwoThirds(21, 30) {
		t.Fatalf("21/30 > 2/3 must pass strict > 2/3")
	}
	res20 := AggregateFeedRound(feed, nil, []ValidatorQuote{
		{Validator: "v1", Weight: 7, PriceWad: wadOf(1000)},
		{Validator: "v2", Weight: 6, PriceWad: wadOf(1000)},
		{Validator: "v3", Weight: 4, PriceWad: wadOf(1000)},
		{Validator: "v4", Weight: 3, PriceWad: wadOf(1000)},
	}, 30, 1, 10)
	if res20.Applied || res20.Issue != pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE {
		t.Fatalf("wPart=20/30 must be rejected as FEED_STALE, got %+v", res20)
	}

	                                                                                     
	resSplit := AggregateFeedRound(feed, nil, []ValidatorQuote{
		{Validator: "v0", Weight: 10, PriceWad: wadOf(900)},
		{Validator: "v1", Weight: 7, PriceWad: wadOf(1050)},
		{Validator: "v2", Weight: 6, PriceWad: wadOf(1050)},
		{Validator: "v3", Weight: 4, PriceWad: wadOf(1050)},
		{Validator: "v4", Weight: 3, PriceWad: wadOf(1050)},
	}, 30, 2, 12)
	if resSplit.Applied || resSplit.Issue != pb.OracleProtectionReason_ORACLE_PROTECT_FEED_DISAGREEMENT || resSplit.InlierW != 20 {
		t.Fatalf("wInlier=20/30 must be rejected as DISAGREEMENT, got %+v", resSplit)
	}

	                                                                                                 
	rng := rand.New(rand.NewSource(20261218))
	for trial := 0; trial < 2000; trial++ {
		n := 5 + rng.Intn(8)
		var (
			totalW, byzW uint64
			qs           []ValidatorQuote
			honestLo     *big.Int
			honestHi     *big.Int
		)
		wList := make([]uint64, n)
		for i := 0; i < n; i++ {
			wList[i] = uint64(1 + rng.Intn(10))
			totalW += wList[i]
		}
		baseHonest := int64(5000 + rng.Intn(50000))
		for i := 0; i < n; i++ {
			isByz := rng.Intn(3) == 0 && 3*(byzW+wList[i]) < totalW
			var p *big.Int
			if isByz {
				byzW += wList[i]
				if rng.Intn(2) == 0 {
					p = wadOf(1)
				} else {
					p = wadOf(9_999_999)
				}
			} else {
				delta := int64(rng.Intn(40))
				p = wadOf(baseHonest + delta)
				if honestLo == nil || p.Cmp(honestLo) < 0 {
					honestLo = new(big.Int).Set(p)
				}
				if honestHi == nil || p.Cmp(honestHi) > 0 {
					honestHi = new(big.Int).Set(p)
				}
			}
			qs = append(qs, ValidatorQuote{Validator: fmt.Sprintf("val_%02d", i), Weight: wList[i], PriceWad: p})
		}
		res := AggregateFeedRound(feed, nil, qs, totalW, uint64(trial+1), uint64(trial+10))
		if res.Applied {
			if !hasStrictTwoThirds(res.ParticipatingW, totalW) || !hasStrictTwoThirds(res.InlierW, totalW) {
				t.Fatalf("trial %d applied without strict >2/3 quorum: %+v", trial, res)
			}
			if res.AppliedPriceWad.Cmp(honestLo) < 0 || res.AppliedPriceWad.Cmp(honestHi) > 0 {
				t.Fatalf("trial %d byzantine median escaped [%s,%s]: got=%s", trial, honestLo, honestHi, res.AppliedPriceWad)
			}
		}
	}

	                                              
	resDup := AggregateFeedRound(feed, nil, []ValidatorQuote{
		{Validator: "v0", Weight: 10, PriceWad: wadOf(1000)},
		{Validator: "v0", Weight: 10, PriceWad: wadOf(9999)},
		{Validator: "v0", Weight: 10, PriceWad: wadOf(9999)},
	}, 30, 3, 14)
	if resDup.Applied || resDup.ParticipatingW != 10 {
		t.Fatalf("duplicate validator quotes were not deduplicated: %+v", resDup)
	}

	                                                    
	initRes := AggregateFeedRound(feed, nil, []ValidatorQuote{
		{Validator: "v0", Weight: 10, PriceWad: wadOf(1000)},
		{Validator: "v1", Weight: 10, PriceWad: wadOf(1000)},
		{Validator: "v2", Weight: 10, PriceWad: wadOf(1000)},
	}, 30, 4, 16)
	up1 := AggregateFeedRound(feed, initRes.State, []ValidatorQuote{
		{Validator: "v0", Weight: 10, PriceWad: wadOf(1200)},
		{Validator: "v1", Weight: 10, PriceWad: wadOf(1200)},
		{Validator: "v2", Weight: 10, PriceWad: wadOf(1200)},
	}, 30, 5, 18)
	if !up1.JumpPending || up1.Applied || up1.State.PendingJumpStreak != 1 || up1.State.PendingJumpDir != 1 {
		t.Fatalf("first +20%% jump must pend with dir=+1 streak=1: %+v", up1)
	}
	down1 := AggregateFeedRound(feed, up1.State, []ValidatorQuote{
		{Validator: "v0", Weight: 10, PriceWad: wadOf(800)},
		{Validator: "v1", Weight: 10, PriceWad: wadOf(800)},
		{Validator: "v2", Weight: 10, PriceWad: wadOf(800)},
	}, 30, 6, 20)
	if !down1.JumpPending || down1.Applied || down1.State.PendingJumpStreak != 1 || down1.State.PendingJumpDir != -1 {
		t.Fatalf("reverse -20%% jump must reset streak=1 dir=-1: %+v", down1)
	}
	down2 := AggregateFeedRound(feed, down1.State, []ValidatorQuote{
		{Validator: "v0", Weight: 10, PriceWad: wadOf(800)},
		{Validator: "v1", Weight: 10, PriceWad: wadOf(800)},
		{Validator: "v2", Weight: 10, PriceWad: wadOf(800)},
	}, 30, 7, 22)
	if !down2.Applied || down2.JumpPending || down2.AppliedPriceWad.Cmp(wadOf(800)) != 0 {
		t.Fatalf("second consecutive -20%% jump must apply 800: %+v", down2)
	}

	                                  
	for _, bad := range []string{"http://api.binance.com/x", "https://127.0.0.1/x", "https://169.254.169.254/latest", "https://foo.local/x", "https://" + "u:p@" + "api.binance.com/x", "https://api.binance.com:8443/x"} {
		if _, err := ExtractHTTPSHost(bad); err == nil {
			t.Fatalf("anti-SSRF failed to reject %q", bad)
		}
	}
	if CountIndependentUpstreams([]*pb.OracleSource{
		{SourceId: "s1", CanonicalUpstreamId: "binance"},
		{SourceId: "s2", CanonicalUpstreamId: "agg", IsAggregator: true, UnderlyingUpstreams: []string{"binance", "okx"}},
		{SourceId: "s3", CanonicalUpstreamId: "bybit"},
	}) != 2 {
		t.Fatalf("CountIndependentUpstreams must exclude aggregator overlapping direct binance (want 2)")
	}

	                                                                                                                                                
	reg, err := DefaultSeedRegistry(protocol.ProductionChainID, protocol.ProductionV11ActivationHeight, BuiltinJSONQuoteV1Wasm())
	if err != nil {
		t.Fatalf("DefaultSeedRegistry failed: %v", err)
	}
	if len(reg.Modules) != 1 || len(reg.Sources) != 192 || len(reg.Feeds) != 33 || len(reg.Markets) != 33 {
		t.Fatalf("Route A seed counts mismatch: mods=%d srcs=%d feeds=%d mkts=%d (want 1,192,33,33)",
			len(reg.Modules), len(reg.Sources), len(reg.Feeds), len(reg.Markets))
	}
	srcByID := make(map[string]*pb.OracleSource, len(reg.Sources))
	for _, s := range reg.Sources {
		if err := ValidateOracleSource(s); err != nil {
			t.Fatalf("seed source %s invalid: %v", s.SourceId, err)
		}
		srcByID[s.SourceId] = s
	}
	for _, f := range reg.Feeds {
		if err := ValidateOracleFeed(f, func(id string) (*pb.OracleSource, bool) { s, ok := srcByID[id]; return s, ok }); err != nil {
			t.Fatalf("seed feed %s invalid: %v", f.FeedId, err)
		}
	}
	activeCnt := 0
	for _, m := range reg.Markets {
		if err := ValidateOracleMarket(m); err != nil {
			t.Fatalf("seed market %s invalid: %v", m.Pair, err)
		}
		if m.Status != pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE {
			t.Fatalf("Route A seed market %s expected ACTIVE, got %v", m.Pair, m.Status)
		}
		activeCnt++
	}
	if activeCnt != 33 {
		t.Fatalf("Route A seed statuses mismatch: active=%d (want 33)", activeCnt)
	}
}

                                                                                                                                                    

func TestFormalOracleBuybackV11IsolationGovHaltAndClosedSessionMatrix(t *testing.T) {
	const openTs int64 = 1704124800                                                  
	const closedTs int64 = 1704150000                           

	sched := USEquityMarketSchedule(nil)
	sched.ReopenConfirmRounds = 2
	mktA := &pb.OracleMarket{
		Pair: protocol.OraclePerpPair("AAPL"), BaseCode: "AAPL", QuoteToken: "ETH.DAI",
		FeedId: protocol.OracleUSEquityFeedID("AAPL"), Status: pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE,
		Schedule: sched,
	}
	mktB := &pb.OracleMarket{
		Pair: protocol.OraclePerpPair("BTC"), BaseCode: "BTC", QuoteToken: "ETH.DAI",
		FeedId: protocol.OracleCryptoFeedID("BTC"), Status: pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE,
		Schedule: Crypto24x7Schedule(),
	}

	                                                                                                                    
	rtB := AdvanceMarketSession(nil, SessionAdvanceInput{
		Market: mktB, BlockTsSec: openTs, Height: 10, ExtPriceValid: true, ExtPriceWad: wadOf(60000),
	})
	if rtB.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_NONE {
		t.Fatalf("healthy mktB must have PROTECT_NONE, got %+v", rtB)
	}
	for _, faultProt := range []pb.OracleProtectionReason{
		pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START,
		pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE,
		pb.OracleProtectionReason_ORACLE_PROTECT_FEED_DISAGREEMENT,
		pb.OracleProtectionReason_ORACLE_PROTECT_THIN_BOOK_CLOSED,
		pb.OracleProtectionReason_ORACLE_PROTECT_MARKET_HALTED,
	} {
		rtAFault := &pb.OracleMarketRuntimeState{
			Pair: mktA.Pair, Protection: faultProt,
			AnchorIndexWad: wadOf(200).String(), InternalRefWad: wadOf(200).String(), LastPriceHeight: 10,
		}
		pA := DeriveMarketPermissions(mktA, rtAFault)
		pB := DeriveMarketPermissions(mktB, rtB)
		if pA.CanOpenNewRisk || !pA.CanCancel || !pA.CanAddMargin {
			t.Fatalf("faulted mktA (%v) perms invalid: %+v", faultProt, pA)
		}
		if !pB.CanOpenNewRisk || !pB.CanLiquidate || !pB.CanSettleFunding {
			t.Fatalf("mktA fault (%v) must NOT affect mktB perms: %+v", faultProt, pB)
		}
	}

	                                                                                                                                     
	haltedA := &pb.OracleMarket{
		Pair: mktA.Pair, BaseCode: mktA.BaseCode, QuoteToken: mktA.QuoteToken,
		FeedId: mktA.FeedId, Status: pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE,
		Schedule: sched, HaltedByGov: true,
	}
	healthyClosedRef := &ClosedRefResult{NextRefWad: wadOf(1040), ThinBook: false}
	for _, tc := range []struct {
		mode pb.OracleSessionMode
		ts   int64
	}{
		{pb.OracleSessionMode_ORACLE_SESSION_NORMAL, openTs},
		{pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED, closedTs},
		{pb.OracleSessionMode_ORACLE_SESSION_REOPEN_CONFIRM, openTs},
	} {
		rt := &pb.OracleMarketRuntimeState{
			Pair: haltedA.Pair, SessionMode: tc.mode, Protection: pb.OracleProtectionReason_ORACLE_PROTECT_NONE,
			AnchorIndexWad: wadOf(1000).String(), InternalRefWad: wadOf(1000).String(), LastPriceHeight: 10,
			ThinBookHalted: false,
		}
		adv := AdvanceMarketSession(rt, SessionAdvanceInput{
			Market: haltedA, BlockTsSec: tc.ts, Height: 11,
			ExtPriceValid: true, ExtPriceWad: wadOf(1020),
			HasClosedTick: tc.mode == pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED,
			ClosedRef:     healthyClosedRef,
		})
		if adv.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_MARKET_HALTED {
			t.Fatalf("HaltedByGov must override mode=%v with MARKET_HALTED, got %+v", tc.mode, adv)
		}
		if tc.mode == pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED && adv.InternalRefWad != wadOf(1000).String() {
			t.Fatalf("HaltedByGov in SCHEDULED_CLOSED must freeze InternalRefWad=1000, got %s", adv.InternalRefWad)
		}
		perms := DeriveMarketPermissions(haltedA, adv)
		if perms.CanOpenNewRisk || perms.CanLiquidate || perms.CanSettleFunding || !perms.CanCancel || !perms.CanAddMargin {
			t.Fatalf("HaltedByGov perms violated in mode=%v: %+v", tc.mode, perms)
		}
	}

	                                                                                                                          
	rt := &pb.OracleMarketRuntimeState{
		Pair: mktA.Pair, SessionMode: pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED,
		AnchorIndexWad: wadOf(1000).String(), InternalRefWad: wadOf(1000).String(), LastPriceHeight: 10,
		ThinBookHalted: true, Protection: pb.OracleProtectionReason_ORACLE_PROTECT_THIN_BOOK_CLOSED,
	}
	rt = AdvanceMarketSession(rt, SessionAdvanceInput{
		Market: mktA, BlockTsSec: openTs, Height: 11, ExtPriceValid: false,
	})
	if rt.SessionMode != pb.OracleSessionMode_ORACLE_SESSION_REOPEN_CONFIRM {
		t.Fatalf("expected REOPEN_CONFIRM, got %v", rt.SessionMode)
	}
	rt = AdvanceMarketSession(rt, SessionAdvanceInput{
		Market: mktA, BlockTsSec: closedTs, Height: 12, HasClosedTick: false,
	})
	if rt.SessionMode != pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED || !rt.ThinBookHalted ||
		rt.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_THIN_BOOK_CLOSED {
		t.Fatalf("REOPEN_CONFIRM -> SCHEDULED_CLOSED must fail-closed thin_book_halted=true, got %+v", rt)
	}
	perms := DeriveMarketPermissions(mktA, rt)
	if perms.CanOpenNewRisk || perms.CanLiquidate || perms.CanSettleFunding || !perms.CanCancel || !perms.CanAddMargin {
		t.Fatalf("fail-closed fallback perms violated: %+v", perms)
	}

	                                                                                                                                      
	anchor := wadOf(1000)
	curRef := new(big.Int).Set(anchor)
	loBound := new(big.Int).Quo(new(big.Int).Mul(anchor, big.NewInt(int64(BpsDenom)-int64(sched.ClosedMaxDevBps))), bigBpsDenom)
	hiBound := new(big.Int).Quo(new(big.Int).Mul(anchor, big.NewInt(int64(BpsDenom)+int64(sched.ClosedMaxDevBps))), bigBpsDenom)
	for step := 0; step < 200; step++ {
		target := int64(3000)
		if step >= 100 {
			target = 200
		}
		bidP := wadOf(target - 1)
		askP := wadOf(target + 1)
		qty := MulDivHalfUp(daiOf(50000), ContractQtyScale, bidP)
		cr := ComputeClosedInternalRef(
			sched, anchor, curRef,
			[]OrderBookLevel{{PriceWad: bidP, Qty: qty}},
			[]OrderBookLevel{{PriceWad: askP, Qty: qty}},
			[]ClosedTradeSample{
				{PriceWad: wadOf(999999), Notional: daiOf(10000), IsSelfTrade: true},
				{PriceWad: wadOf(999999), Notional: daiOf(10000), IsSelfTrade: false},
			},
		)
		if cr.ThinBook || cr.HasVwap {
			t.Fatalf("step %d unexpected thin=%v hasVwap=%v", step, cr.ThinBook, cr.HasVwap)
		}
		if cr.NextRefWad.Cmp(loBound) < 0 || cr.NextRefWad.Cmp(hiBound) > 0 {
			t.Fatalf("step %d closed ref %s outside [%s, %s]", step, cr.NextRefWad, loBound, hiBound)
		}
		maxStep := new(big.Int).Quo(new(big.Int).Mul(curRef, big.NewInt(int64(sched.ClosedMaxStepBps))), bigBpsDenom)
		if maxStep.Sign() <= 0 {
			maxStep.SetInt64(1)
		}
		if diff := new(big.Int).Abs(new(big.Int).Sub(cr.NextRefWad, curRef)); diff.Cmp(maxStep) > 0 {
			t.Fatalf("step %d step delta %s > maxStep %s", step, diff, maxStep)
		}
		curRef = cr.NextRefWad
	}

	                                                                                                                               
	tightSched := USEquityMarketSchedule(nil)
	tightSched.ClosedEmaWindow = 2
	tightSched.ClosedMaxStepBps = 50
	bidHigh, askHigh := wadOf(1049), wadOf(1051)
	qtyHigh := MulDivHalfUp(daiOf(50000), ContractQtyScale, bidHigh)
	crTight := ComputeClosedInternalRef(
		tightSched, anchor, anchor,
		[]OrderBookLevel{{PriceWad: bidHigh, Qty: qtyHigh}},
		[]OrderBookLevel{{PriceWad: askHigh, Qty: qtyHigh}},
		nil,
	)
	if crTight.ThinBook || crTight.NextRefWad.Cmp(wadOf(1005)) != 0 {
		t.Fatalf("tight closed step clamp violated: thin=%v ref=%s want=%s", crTight.ThinBook, crTight.NextRefWad, wadOf(1005))
	}

	                                                                                                                  
	const (
		closed = pb.OracleSessionMode_ORACLE_SESSION_SCHEDULED_CLOSED
		reopen = pb.OracleSessionMode_ORACLE_SESSION_REOPEN_CONFIRM
		stale  = pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE
	)
	old := &pb.OracleMarketRuntimeState{
		Pair: mktA.Pair, SessionMode: closed, AnchorIndexWad: anchor.String(), InternalRefWad: anchor.String(), LastPriceHeight: 10,
	}
	tick := SessionAdvanceInput{
		Market: mktA, BlockTsSec: closedTs, Height: 14, ExtIssue: stale, HasClosedTick: true, ClosedRef: &crTight,
	}
	expired := AdvanceMarketSession(old, tick)
	if p := DeriveMarketPermissions(mktA, expired); expired.SessionMode != closed || expired.Protection != pb.OracleProtectionReason_ORACLE_PROTECT_NONE ||
		expired.InternalRefWad != crTight.NextRefWad.String() || expired.LastPriceHeight != tick.Height || !p.CanOpenNewRisk || !p.CanLiquidate || !p.CanSettleFunding {
		t.Fatalf("natural expiry blocked healthy closed tick: rt=%+v perms=%+v", expired, p)
	}
	unavailable := func(prev *pb.OracleMarketRuntimeState, in SessionAdvanceInput, mode pb.OracleSessionMode, reason pb.OracleProtectionReason) *pb.OracleMarketRuntimeState {
		t.Helper()
		ref, height := prev.GetInternalRefWad(), prev.GetLastPriceHeight()
		in.FeedUnavailable = true
		got := AdvanceMarketSession(prev, in)
		p := DeriveMarketPermissions(in.Market, got)
		if got.SessionMode != mode || got.Protection != reason || got.ReopenConfirmStreak != 0 || got.NextScheduleCheckTs <= in.BlockTsSec ||
			got.InternalRefWad != ref || got.LastPriceHeight != height ||
			p != (MarketPermissions{CanCancel: true, CanAddMargin: true, CanClosePosition: true}) {
			t.Fatalf("FeedUnavailable: want mode=%v protection=%v frozen prev=%+v, got=%+v perms=%+v", mode, reason, prev, got, p)
		}
		return got
	}
	held := unavailable(old, tick, closed, stale)
	unavailable(nil, tick, closed, pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START)
	unavailable(rt, tick, closed, pb.OracleProtectionReason_ORACLE_PROTECT_THIN_BOOK_CLOSED)
	                                                                                       
	tick.ExtIssue = pb.OracleProtectionReason_ORACLE_PROTECT_COLD_START
	entering := &pb.OracleMarketRuntimeState{Pair: mktA.Pair, AnchorIndexWad: anchor.String(), InternalRefWad: wadOf(1001).String(), LastPriceHeight: 10}
	frozen := unavailable(entering, SessionAdvanceInput{
		Market: mktA, BlockTsSec: openTs, Height: 13, ExtPriceValid: true, ExtPriceWad: wadOf(1010),
	}, pb.OracleSessionMode_ORACLE_SESSION_NORMAL, stale)
	unavailable(frozen, tick, closed, stale)
	tick.Market = haltedA
	unavailable(old, tick, closed, pb.OracleProtectionReason_ORACLE_PROTECT_MARKET_HALTED)

	                                                                                                                                    
	for _, h := range []uint64{15, 17} {
		quote := SessionAdvanceInput{
			Market: mktA, BlockTsSec: openTs + 86400, Height: h, ExtPriceValid: true, ExtPriceWad: wadOf(1010), ExtPriceHeight: h,
		}
		held = unavailable(held, quote, reopen, stale)
		quote.Height, quote.ExtPriceHeight = h+1, h+1
		held = AdvanceMarketSession(held, quote)
		if held.SessionMode != reopen || held.ReopenConfirmStreak != 1 || held.Protection != stale || held.LastPriceHeight != h+1 {
			t.Fatalf("first fresh round after FeedUnavailable at %d must restart confirmation: %+v", h, held)
		}
	}
}

                                                                                                                        

func independentBuybackSplitOracle(net, insBal, shortfall, target int64, hasValidMark bool) (int64, int64) {
	if net <= 0 {
		return 0, 0
	}
	if shortfall > 0 || !hasValidMark {
		return net, 0
	}
	if insBal >= target {
		return 0, net
	}
	gap := target - insBal
	half := (net + 1) / 2
	if half < gap {
		return half, net - half
	}
	return gap, net - gap
}

func TestFormalOracleBuybackV11BuybackSplitPlanAndEmaMatrix(t *testing.T) {
	                                                                
	rng := rand.New(rand.NewSource(20261218))
	for i := 0; i < 1000; i++ {
		net := int64(rng.Intn(5000))
		insBal := int64(rng.Intn(1200))
		target := int64(100 + rng.Intn(1000))
		shortfall := int64(0)
		if rng.Intn(4) == 0 {
			shortfall = int64(1 + rng.Intn(500))
		}
		hasMark := rng.Intn(5) != 0

		gotIns, gotBuy := buyback.SplitNetTakerFee(
			big.NewInt(net), big.NewInt(insBal), big.NewInt(shortfall), big.NewInt(target), hasMark,
		)
		wantIns, wantBuy := independentBuybackSplitOracle(net, insBal, shortfall, target, hasMark)
		if gotIns.Int64() != wantIns || gotBuy.Int64() != wantBuy || gotIns.Int64()+gotBuy.Int64() != net {
			t.Fatalf("split trial %d mismatch: got=(%d,%d) want=(%d,%d) net=%d", i, gotIns.Int64(), gotBuy.Int64(), wantIns, wantBuy, net)
		}
	}

	                                                                                                                                                      
	cfg := buyback.DefaultBuybackConfig(protocol.Local20ChainID)                                              
	st := &pb.BuybackState{SpotRefEmaWad: daiOf(2).String(), AnchorSampleCount: 1, LastAnchorHeight: 100}

	                                                                   
	stNoEma := &pb.BuybackState{SpotRefEmaWad: "", AnchorSampleCount: 1, LastAnchorHeight: 100}
	if pNoEma := buyback.PlanPeriodicBuyback(daiOf(500), cfg, stNoEma, 100); pNoEma.ShouldExec || pNoEma.SkipReason != buyback.SkipInvalidRefEMA {
		t.Fatalf("empty SpotRefEmaWad must skip with SkipInvalidRefEMA, got %+v", pNoEma)
	}
	                                                                       
	stLowSamples := &pb.BuybackState{SpotRefEmaWad: daiOf(2).String(), AnchorSampleCount: 0, LastAnchorHeight: 100}
	if pLow := buyback.PlanPeriodicBuyback(daiOf(500), cfg, stLowSamples, 100); pLow.ShouldExec || pLow.SkipReason != buyback.SkipInsufficientSamples {
		t.Fatalf("insufficient anchor samples must skip with SkipInsufficientSamples, got %+v", pLow)
	}
	                                                                                                                                                                  
	longGapH := st.LastAnchorHeight + 100020
	if rem := longGapH % cfg.IntervalBlocks; rem != 0 {
		longGapH += cfg.IntervalBlocks - rem
	}
	pLong := buyback.PlanPeriodicBuyback(daiOf(500), cfg, st, longGapH)
	if !pLong.ShouldExec {
		t.Fatalf("long quiet gap h=%d must execute under Plan A (no anchor_stale), skip=%s", longGapH, pLong.SkipReason)
	}
	wantLimit := new(big.Int).Quo(new(big.Int).Mul(daiOf(2), big.NewInt(10500)), big.NewInt(10000))
	if pLong.LimitPrice.Cmp(wantLimit) != 0 {
		t.Fatalf("limitPrice=%s want=%s", pLong.LimitPrice, wantLimit)
	}
	                                                        
	if pSmall := buyback.PlanPeriodicBuyback(big.NewInt(1), cfg, st, longGapH); pSmall.ShouldExec || pSmall.SkipReason != buyback.SkipBelowMinQuote {
		t.Fatalf("below min quote must skip with SkipBelowMinQuote, got %+v", pSmall)
	}
	                                   
	maxQ, _ := new(big.Int).SetString(cfg.MaxQuotePerExec, 10)
	if pCap := buyback.PlanPeriodicBuyback(new(big.Int).Mul(maxQ, big.NewInt(10)), cfg, st, 100); !pCap.ShouldExec || pCap.BudgetDAI.Cmp(maxQ) != 0 {
		t.Fatalf("budget cap failed: got=%+v want=%s", pCap, maxQ)
	}

	                                                                                       
	emaSt := &pb.BuybackState{}
	if buyback.UpdateSpotRefEMA(emaSt, cfg, 10, daiOf(5), big.NewInt(1)) {
		t.Fatalf("dust volume below MinAnchorVolDai must be ignored")
	}
	if !buyback.UpdateSpotRefEMA(emaSt, cfg, 10, daiOf(2), daiOf(10)) || emaSt.SpotRefEmaWad != daiOf(2).String() {
		t.Fatalf("initial EMA seed failed: %+v", emaSt)
	}
	if !buyback.UpdateSpotRefEMA(emaSt, cfg, 11, daiOf(100), daiOf(10)) {
		t.Fatalf("second EMA update failed")
	}
	clampedHi := new(big.Int).Quo(new(big.Int).Mul(daiOf(2), big.NewInt(11000)), big.NewInt(10000))
	if gotEma, _ := ParsePositiveBigInt(emaSt.SpotRefEmaWad); gotEma.Cmp(clampedHi) > 0 {
		t.Fatalf("EMA breached +10%% sample clamp: got=%s max=%s", gotEma, clampedHi)
	}
}
