package vm

import (
	"fmt"
	"math/big"
	"time"

	"dex/assetid"
	"dex/buyback"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

type buybackBlockHookStats struct {
	Duration      time.Duration
	EMADuration   time.Duration
	IOCDuration   time.Duration
	BurnDuration  time.Duration
	Executed      bool
	Skipped       bool
	FBBurned      string
	DAISpent      string
}

type rentRecycleSweepStats struct {
	Duration  time.Duration
	FBBurned  string
	DAIMoved  string
}

func loadBuybackConfig(sv StateView, chainID uint64) (*pb.BuybackConfig, error) {
	raw, exists, err := sv.Get(keys.KeyBuybackConfig())
	if err != nil {
		return nil, err
	}
	if !exists || len(raw) == 0 {
		return buyback.DefaultBuybackConfig(chainID), nil
	}
	var cfg pb.BuybackConfig
	if err := proto.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("decode buyback config: %w", err)
	}
	return &cfg, nil
}

func saveBuybackConfig(sv StateView, cfg *pb.BuybackConfig) error {
	raw, err := proto.Marshal(cfg)
	if err != nil {
		return err
	}
	sv.Set(keys.KeyBuybackConfig(), raw)
	return nil
}

func loadBuybackState(sv StateView) (*pb.BuybackState, error) {
	raw, exists, err := sv.Get(keys.KeyBuybackState())
	if err != nil {
		return nil, err
	}
	if !exists || len(raw) == 0 {
		return &pb.BuybackState{
			TotalDaiSpent:        "0",
			TotalFbBurnedBuyback: "0",
			TotalFbBurnedRent:    "0",
			TotalDaiFromFuture:   "0",
			TotalDaiFromRent:     "0",
		}, nil
	}
	var st pb.BuybackState
	if err := proto.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("decode buyback state: %w", err)
	}
	return &st, nil
}

func saveBuybackState(sv StateView, st *pb.BuybackState) error {
	raw, err := proto.Marshal(st)
	if err != nil {
		return err
	}
	sv.Set(keys.KeyBuybackState(), raw)
	return nil
}

func addDecimalString(a string, delta *big.Int) string {
	base, _ := parseBigIntOrZero(a)
	if delta != nil && delta.Sign() > 0 {
		base.Add(base, delta)
	}
	return base.String()
}

                                                                                                                                          
func burnAccountFBFromAvailable(sv StateView, account string, amount *big.Int, height uint64, ref string) error {
	if amount == nil || amount.Sign() <= 0 {
		return nil
	}
	tokKey := keys.KeyToken(assetid.FB)
	tokRaw, exists, err := sv.Get(tokKey)
	if err != nil || !exists || len(tokRaw) == 0 {
		return fmt.Errorf("FB token metadata not found for burn")
	}
	var tok pb.Token
	if err := unmarshalProtoCompat(tokRaw, &tok); err != nil {
		return fmt.Errorf("decode FB token: %w", err)
	}
	supply, err := parseBalanceStrict("FB totalSupply", tok.TotalSupply)
	if err != nil {
		return err
	}
	nextSupply, err := SafeSub(supply, amount)
	if err != nil {
		return fmt.Errorf("FB totalSupply underflow on burn: supply=%s burn=%s", supply, amount)
	}
	if err := NewLedger(sv).Move(MoveRequest{
		Account: account, Token: assetid.FB, Amount: amount,
		From: BucketAvailable, To: BucketExternal,
		Reason: "v11_fb_burn", Height: height, Ref: ref,
	}); err != nil {
		return fmt.Errorf("deduct FB for burn from %s: %w", account, err)
	}
	tok.TotalSupply = nextSupply.String()
	updatedTok, err := MarshalProto(&tok)
	if err != nil {
		return err
	}
	sv.Set(tokKey, updatedTok)
	return nil
}

func writeBuybackHistoryRecord(sv StateView, height uint64, seq uint32, rec *pb.BuybackRecord) {
	if rec == nil {
		return
	}
	if raw, err := proto.Marshal(rec); err == nil {
		sv.Set(keys.KeyBuybackRecord(height, seq), raw)
	}
}

                                                                                                                                        
                                                                                                                                                
                                                                                                                    
func depositFutureNetTakerFeeWithBuybackSplit(sv StateView, pair string, net *big.Int, height uint64, txID string) error {
	if net == nil || net.Sign() <= 0 {
		return nil
	}
	chainID := networkChainIDFromView(sv)
	ins := &svInsuranceFund{sv: sv}
	fallbackDepositAll := func() error {
		bal, _ := ins.GetBalance(pair)
		if bal == nil {
			bal = new(big.Int)
		}
		next, err := SafeAdd(bal, net)
		if err != nil {
			return fmt.Errorf("insurance fund add overflow pair=%s: %w", pair, err)
		}
		return ins.SetBalance(pair, next)
	}
	if !protocol.V11Active(chainID, height) {
		return fallbackDepositAll()
	}
	                                                                                
	mktRaw, exists, err := sv.Get(keys.KeyOracleMarket(pair))
	if err != nil || !exists || len(mktRaw) == 0 {
		return fallbackDepositAll()
	}
	var mkt pb.OracleMarket
	if err := proto.Unmarshal(mktRaw, &mkt); err != nil || mkt.QuoteToken != assetid.ETHDAI || mkt.LegacyUnpermissioned {
		return fallbackDepositAll()
	}

	insBal, _ := ins.GetBalance(pair)
	if insBal == nil {
		insBal = new(big.Int)
	}
	shortfall, _ := ins.GetShortfall(pair)
	if shortfall == nil {
		shortfall = new(big.Int)
	}
	markPrice, mpErr := (&svMarkPriceProvider{sv: sv}).GetMarkPrice(pair)
	hasValidMark := mpErr == nil && markPrice != nil && markPrice.Sign() > 0
	longQ, shortQ, _, _ := loadFutureMarketOI(sv, pair)
	floorBI, _ := parseBigIntOrZero(mkt.InsuranceFloor)
	oiBps := mkt.InsuranceOiBps
	if oiBps == 0 {
		oiBps = 100
	}
	target := buyback.ComputeInsuranceTarget(floorBI, longQ, shortQ, markPrice, oiBps)
	toIns, toBuy := buyback.SplitNetTakerFee(net, insBal, shortfall, target, hasValidMark)

	if toIns.Sign() > 0 {
		nextIns, err := SafeAdd(insBal, toIns)
		if err != nil {
			return fmt.Errorf("insurance fund split add overflow pair=%s: %w", pair, err)
		}
		if err := ins.SetBalance(pair, nextIns); err != nil {
			return err
		}
	}
	if toBuy.Sign() > 0 {
		if err := NewLedger(sv).Move(MoveRequest{
			Account: protocol.BuybackPoolAccount, Token: assetid.ETHDAI, Amount: toBuy,
			From: BucketFeePool, To: BucketAvailable,
			Reason: "future_net_fee_to_buyback_pool", Height: height, TxID: txID, Ref: pair,
		}); err != nil {
			return err
		}
		st, err := loadBuybackState(sv)
		if err != nil {
			return err
		}
		st.TotalDaiFromFuture = addDecimalString(st.TotalDaiFromFuture, toBuy)
		if err := saveBuybackState(sv, st); err != nil {
			return err
		}
	}
	return nil
}

                                                                             
                                                                                                                               
                                                                                                      
                                                                            
func processBuybackBlockHooks(sv StateView, height uint64, hasProposer bool, priceFeed *blockPriceFeedCollector, spotFees *spotFeeTotals) (stats buybackBlockHookStats, err error) {
	chainID := networkChainIDFromView(sv)
	if height == 0 || !protocol.V11Active(chainID, height) {
		return stats, nil
	}
	startAt := time.Now()
	defer func() { stats.Duration = time.Since(startAt) }()

	cfg, err := loadBuybackConfig(sv, chainID)
	if err != nil {
		return stats, err
	}
	st, err := loadBuybackState(sv)
	if err != nil {
		return stats, err
	}
	stateDirty := false

	                                                                                                            
	emaAt := time.Now()
	fbDaiPair := utils.GeneratePairKey(assetid.FB, assetid.ETHDAI)
	if priceFeed != nil {
		if vwap, volDAI := priceFeed.spotPairVWAPAndQuoteVolume(fbDaiPair); vwap != nil && volDAI != nil && volDAI.Sign() > 0 {
			if buyback.UpdateSpotRefEMA(st, cfg, height, vwap, volDAI) {
				stateDirty = true
			}
		}
	}
	stats.EMADuration = time.Since(emaAt)

	                                                                                                  
	if !hasProposer || cfg.IntervalBlocks == 0 || height%cfg.IntervalBlocks != 0 {
		if stateDirty {
			if err := saveBuybackState(sv, st); err != nil {
				return stats, err
			}
		}
		return stats, nil
	}

	poolBalRec := GetBalance(sv, protocol.BuybackPoolAccount, assetid.ETHDAI)
	poolBalDAI, err := parseBalanceStrict("buyback pool ETH.DAI", poolBalRec.Balance)
	if err != nil {
		return stats, err
	}
	plan := buyback.PlanPeriodicBuyback(poolBalDAI, cfg, st, height)
	if !plan.ShouldExec {
		stats.Skipped = true
		if plan.SkipReason != "" && plan.SkipReason != buyback.SkipBelowMinQuote && plan.SkipReason != buyback.SkipNotInterval {
			writeBuybackHistoryRecord(sv, height, 0, &pb.BuybackRecord{
				Height:     height,
				Kind:       "buyback_ioc",
				DaiSpent:   "0",
				FbBurned:   "0",
				RefEmaWad:  st.SpotRefEmaWad,
				SkipReason: plan.SkipReason,
			})
		}
		if stateDirty {
			if err := saveBuybackState(sv, st); err != nil {
				return stats, err
			}
		}
		return stats, nil
	}

	                                                             
	iocAt := time.Now()
	ensureBuybackPoolAccount(sv)
	daiBefore := new(big.Int).Set(poolBalDAI)
	fbBefore, err := parseBalanceStrict("buyback pool FB before", GetBalance(sv, protocol.BuybackPoolAccount, assetid.FB).Balance)
	if err != nil {
		return stats, err
	}
	ord := &pb.OrderTx{
		Base: &pb.BaseMessage{
			TxId:           fmt.Sprintf("buyback_ioc_%d", height),
			FromAddress:    protocol.BuybackPoolAccount,
			ExecutedHeight: height,
			ChainId:        chainID,
		},
		BaseToken:  assetid.FB,
		QuoteToken: assetid.ETHDAI,
		Op:         pb.OrderOp_ADD,
		Side:       pb.OrderSide_BUY,
		Amount:     plan.MaxBaseQty.String(),
		Price:      plan.LimitPrice.String(),
		IsMarket:   false,
	}
	makerLimit := int(cfg.MaxMakersPerExec)
	if makerLimit <= 0 || makerLimit > 64 {
		makerLimit = 64
	}
	rc, iocErr := (&OrderTxHandler{}).executeBuybackIOC(ord, sv, makerLimit)
	stats.IOCDuration = time.Since(iocAt)
	if iocErr != nil {
		return stats, fmt.Errorf("buyback IOC at height %d: %w", height, iocErr)
	}
	if rc != nil && rc.Status != "SUCCEED" {
		stats.Skipped = true
		writeBuybackHistoryRecord(sv, height, 0, &pb.BuybackRecord{
			Height:        height,
			Kind:          "buyback_ioc",
			DaiSpent:      "0",
			FbBurned:      "0",
			RefEmaWad:     plan.RefEMA.String(),
			LimitPriceWad: plan.LimitPrice.String(),
			SkipReason:    "ioc_failed:" + rc.Error,
		})
		if stateDirty {
			if err := saveBuybackState(sv, st); err != nil {
				return stats, err
			}
		}
		return stats, nil
	}
	if rc != nil && rc.spotTradingFees != nil && rc.Status == "SUCCEED" {
		if spotFees != nil {
			spotFees.add(rc.spotTradingFees.baseToken, &rc.spotTradingFees.base)
			spotFees.add(rc.spotTradingFees.quoteToken, &rc.spotTradingFees.quote)
		}
		rc.spotTradingFees = nil
	}

	                                                            
	burnAt := time.Now()
	fbAfter, err := parseBalanceStrict("buyback pool FB after", GetBalance(sv, protocol.BuybackPoolAccount, assetid.FB).Balance)
	if err != nil {
		return stats, err
	}
	fbBought, err := SafeSub(fbAfter, fbBefore)
	if err != nil {
		fbBought = new(big.Int)
	}
	daiAfterRec := GetBalance(sv, protocol.BuybackPoolAccount, assetid.ETHDAI)
	daiAfter, err := parseBalanceStrict("buyback pool ETH.DAI after", daiAfterRec.Balance)
	if err != nil {
		return stats, err
	}
	daiSpent, err := SafeSub(daiBefore, daiAfter)
	if err != nil {
		daiSpent = new(big.Int)
	}
	if fbBought.Sign() > 0 {
		if err := burnAccountFBFromAvailable(sv, protocol.BuybackPoolAccount, fbBought, height, ord.Base.TxId); err != nil {
			return stats, err
		}
		stats.Executed = true
		stats.FBBurned = fbBought.String()
		stats.DAISpent = daiSpent.String()
		st.LastExecHeight = height
		st.TotalDaiSpent = addDecimalString(st.TotalDaiSpent, daiSpent)
		st.TotalFbBurnedBuyback = addDecimalString(st.TotalFbBurnedBuyback, fbBought)
		stateDirty = true

		avgPrice := new(big.Int)
		if fbBought.Sign() > 0 && daiSpent.Sign() > 0 {
			avgPrice.Mul(daiSpent, PriceScale) // safe-math-ok: 仅写入历史均价展示字段，不参与余额或账本变更
			avgPrice.Quo(avgPrice, fbBought)
		}
		writeBuybackHistoryRecord(sv, height, 0, &pb.BuybackRecord{
			Height:          height,
			Kind:            "buyback_ioc",
			DaiSpent:        daiSpent.String(),
			FbBurned:        fbBought.String(),
			RefEmaWad:       plan.RefEMA.String(),
			LimitPriceWad:   plan.LimitPrice.String(),
			AvgExecPriceWad: avgPrice.String(),
		})
	} else {
		stats.Skipped = true
		writeBuybackHistoryRecord(sv, height, 0, &pb.BuybackRecord{
			Height:        height,
			Kind:          "buyback_ioc",
			DaiSpent:      "0",
			FbBurned:      "0",
			RefEmaWad:     plan.RefEMA.String(),
			LimitPriceWad: plan.LimitPrice.String(),
			SkipReason:    "no_liquidity_within_limit",
		})
	}
	stats.BurnDuration = time.Since(burnAt)

	if stateDirty {
		if err := saveBuybackState(sv, st); err != nil {
			return stats, err
		}
	}
	return stats, nil
}

func ensureBuybackPoolAccount(sv StateView) {
	key := keys.KeyAccount(protocol.BuybackPoolAccount)
	if _, exists, err := sv.Get(key); err == nil && !exists {
		if raw, mErr := MarshalProto(&pb.Account{Address: protocol.BuybackPoolAccount}); mErr == nil {
			sv.Set(key, raw)
		}
	}
}

                                                                                                                
                                                                                                                            
func processRentRecycleSweepToBuyback(sv StateView, height uint64, kind string) (stats rentRecycleSweepStats, err error) {
	if height == 0 || !protocol.V11Active(networkChainIDFromView(sv), height) {
		return stats, nil
	}
	startAt := time.Now()
	defer func() { stats.Duration = time.Since(startAt) }()

	fbBal, err := parseBalanceStrict("recycle fund FB", GetBalance(sv, rent.RecycleFundAccount, assetid.FB).Balance)
	if err != nil {
		return stats, err
	}
	daiBal, err := parseBalanceStrict("recycle fund ETH.DAI", GetBalance(sv, rent.RecycleFundAccount, assetid.ETHDAI).Balance)
	if err != nil {
		return stats, err
	}
	if fbBal.Sign() == 0 && daiBal.Sign() == 0 {
		return stats, nil
	}

	if fbBal.Sign() > 0 {
		if err := burnAccountFBFromAvailable(sv, rent.RecycleFundAccount, fbBal, height, fmt.Sprintf("%s_%d", kind, height)); err != nil {
			return stats, err
		}
		stats.FBBurned = fbBal.String()
	}
	if daiBal.Sign() > 0 {
		ensureBuybackPoolAccount(sv)
		ledger := NewLedger(sv)
		if err := ledger.Move(MoveRequest{
			Account: rent.RecycleFundAccount, Token: assetid.ETHDAI, Amount: daiBal,
			From: BucketAvailable, To: BucketExternal,
			Reason: kind + "_dai_out", Height: height, Ref: kind,
		}); err != nil {
			return stats, err
		}
		if err := ledger.Move(MoveRequest{
			Account: protocol.BuybackPoolAccount, Token: assetid.ETHDAI, Amount: daiBal,
			From: BucketExternal, To: BucketAvailable,
			Reason: kind + "_dai_in", Height: height, Ref: kind,
		}); err != nil {
			return stats, err
		}
		stats.DAIMoved = daiBal.String()
	}

	st, err := loadBuybackState(sv)
	if err != nil {
		return stats, err
	}
	st.TotalFbBurnedRent = addDecimalString(st.TotalFbBurnedRent, fbBal)
	st.TotalDaiFromRent = addDecimalString(st.TotalDaiFromRent, daiBal)
	if err := saveBuybackState(sv, st); err != nil {
		return stats, err
	}
	writeBuybackHistoryRecord(sv, height, 1, &pb.BuybackRecord{
		Height:   height,
		Kind:     kind,
		DaiSpent: daiBal.String(),
		FbBurned: fbBal.String(),
	})
	return stats, nil
}
