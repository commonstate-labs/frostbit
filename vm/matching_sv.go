package vm

import (
	"dex/db"
	"dex/future"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
	"fmt"
	"math/big"
	"strings"

	"google.golang.org/protobuf/proto"
)

type futureMatchOutcome struct {
	trades   []TradeResult
	forceIOC bool
	events   []Event
}

type inMatchMakerTracker struct {
	addedNewPos    map[string]uint64
	consumedOppQty map[string]*big.Int
}

func newInMatchMakerTracker() *inMatchMakerTracker {
	return &inMatchMakerTracker{
		addedNewPos:    make(map[string]uint64),
		consumedOppQty: make(map[string]*big.Int),
	}
}

func (t *inMatchMakerTracker) record(owner string, opensNewPos bool, closeUsed *big.Int) {
	if owner == "" {
		return
	}
	if opensNewPos {
		t.addedNewPos[owner]++
	}
	if closeUsed != nil && closeUsed.Sign() > 0 {
		if t.consumedOppQty[owner] == nil {
			t.consumedOppQty[owner] = new(big.Int)
		}
		t.consumedOppQty[owner].Add(t.consumedOppQty[owner], closeUsed)
	}
}

                                 
type TradeResult struct {
	MakerOrderID      string                                  
	Quantity          *big.Int                
	Price             *big.Int                                  
	MakerFilled       bool                                      
	MakerRemainBefore *big.Int                                                                             
	MakerOwner        string                           
	MakerSide         int32                         
	MakerLeverage     uint64                        
}

                                                          
type OrderIndexKeyFn func(pair string, side pb.OrderSide, isFilled bool) string

                                                   
type OrderStateKeyFn func(orderID string) string

                                                                                     
                                                                                               
                                                                                                                   
type MarketKind int

const (
	MarketSpot   MarketKind = iota                                                     
	MarketFuture                                                       
)

type makerIndexCandidate struct {
	indexKey  string
	orderID   string
	stateKey  string
	stateData []byte
}

type makerOrderSnapshot struct {
	remain   *big.Int
	price    *big.Int
	owner    string
	side     int32
	leverage uint64
	future   *pb.FutureOrderState
	spot     *pb.OrderState
}

                                                                             
                                                                             
                                                                          
                                                                             
func futureMakerPredatesHeight(maker *makerOrderSnapshot, currentHeight uint64) bool {
	if currentHeight == 0 {
		return true
	}
	return maker != nil && maker.future != nil && maker.future.CreateHeight < currentHeight
}

                                                                          
                                                                               
                                                                                
                                                                         
func makerRentCanTrade(sv StateView, owner string, matchHeight, liquidationHeight uint64) (bool, error) {
	if liquidationHeight != 0 || matchHeight == 0 || !rent.IsRentManagedAccount(owner) {
		return true, nil
	}
	settlement, err := settleRentOwner(sv, owner, matchHeight)
	if err != nil {
		return false, err
	}
	return settlement == nil || settlement.Projection == nil || !settlement.Projection.NeedsFunding, nil
}

                                                                            
                                                                       
                                                                         
                                                                          
                                                                             
                                          
func futureMakerReserveCoversTrade(sv StateView, pair, takerOwner string, maker *makerOrderSnapshot, tradeQty *big.Int, forceStandalone bool) bool {
	if maker == nil || maker.future == nil || maker.owner == "" || maker.leverage == 0 ||
		maker.remain == nil || maker.remain.Sign() <= 0 || tradeQty == nil || tradeQty.Sign() <= 0 ||
		tradeQty.Cmp(maker.remain) > 0 || maker.price == nil || maker.price.Sign() <= 0 {
		return false
	}
	makerSide := future.Side(maker.side)
	if makerSide != future.Long && makerSide != future.Short {
		return false
	}

	selfTrade := takerOwner != "" && maker.owner == takerOwner
	standalone := selfTrade || forceStandalone
	openQty := new(big.Int).Set(tradeQty)
	if !standalone {
		_, dynamicOpenQty, err := futureTradeExposureSplit(sv, maker.owner, pair, makerSide, tradeQty)
		if err != nil {
			return false
		}
		openQty = dynamicOpenQty
	}
	fillRequired := future.CalcRequiredMargin(tradeQty, maker.price, maker.leverage)
	if !standalone {
		var err error
		fillRequired, err = futureMakerOpenMarginNeeded(sv, maker.owner, pair, makerSide, openQty, maker.price, maker.leverage)
		if err != nil {
			return false
		}
	}
	remainAfter := new(big.Int).Sub(maker.remain, tradeQty) // safe-math-ok: 调用前已限制 tradeQty <= maker.remain，只读预检余量
	remainderRequired := future.CalcRequiredMargin(remainAfter, maker.price, maker.leverage)

	data, exists, err := sv.Get(keys.KeyFutureOrderReservedMargin(maker.future.OrderId))
	if err != nil {
		return false
	}
	reserved := future.CalcRequiredMargin(maker.remain, maker.price, maker.leverage)
	versionedAllocation := false
	if exists {
		allocation, versioned, decodeErr := decodeFutureReservedMarginAllocation(data)
		if decodeErr != nil {
			return false
		}
		reserved = new(big.Int).Set(allocation.Remaining)
		versionedAllocation = versioned
		if versioned {
			expectedRemain := new(big.Int).Sub(allocation.BaselineQty, allocation.ConsumedQty) // safe-math-ok: 只读预检要求结果与 maker 剩余量严格一致
			if expectedRemain.Cmp(maker.remain) != 0 || allocation.MakerPrice.Cmp(maker.price) != 0 || allocation.MakerLeverage != maker.leverage {
				return false
			}
			nextOpen := new(big.Int).Add(allocation.OpenConsumedQty, openQty) // safe-math-ok: 下一步明确拒绝累计开仓量超过 BaselineQty
			if nextOpen.Cmp(allocation.BaselineQty) > 0 {
				return false
			}
			previousTarget := future.CalcRequiredMargin(allocation.OpenConsumedQty, allocation.MakerPrice, allocation.MakerLeverage)
			nextTarget := future.CalcRequiredMargin(nextOpen, allocation.MakerPrice, allocation.MakerLeverage)
			orderDelta := new(big.Int).Sub(nextTarget, previousTarget) // safe-math-ok: 随后显式拒绝负的累计保证金差额
			if orderDelta.Sign() < 0 {
				return false
			}
			if orderDelta.Cmp(fillRequired) > 0 {
				fillRequired = orderDelta
			}
		}
	}
	                                                                            
	                                                                          
	                                                                           
	if !versionedAllocation {
		legacyOrderDelta := future.CalcRequiredMargin(openQty, maker.price, maker.leverage)
		if legacyOrderDelta.Cmp(fillRequired) > 0 {
			fillRequired = legacyOrderDelta
		}
	}
	cfg, cfgErr := loadFutureMarketConfig(sv, pair)
	if cfgErr != nil || cfg == nil || cfg.QuoteToken == "" {
		return false
	}
	actualFrozen := parseBigOrZero(GetBalance(sv, maker.owner, cfg.QuoteToken).OrderFrozenBalance)
	if actualFrozen.Cmp(reserved) < 0 {
		return false
	}
	totalRequired := new(big.Int).Add(fillRequired, remainderRequired) // safe-math-ok: 只读资金需求，返回前必须不超过 reserved
	return reserved.Cmp(totalRequired) >= 0
}

                                                                            
                                                                           
                                                                             
                                                                              
                             
func futureMakerTradeExecutable(sv StateView, pair, takerOwner string, maker *makerOrderSnapshot, tradeQty *big.Int, forceStandalone bool) bool {
	if maker == nil || maker.price == nil {
		return false
	}
	if notional, err := QuoteFromBasePrice(tradeQty, maker.price); err != nil || notional.Sign() == 0 {
		return false
	}
	if !futureMakerOppositeCloseSolvent(sv, pair, maker, tradeQty, forceStandalone) {
		return false
	}
	return futureMakerReserveCoversTrade(sv, pair, takerOwner, maker, tradeQty, forceStandalone)
}

func futureMakerOppositeCloseSolvent(sv StateView, pair string, maker *makerOrderSnapshot, tradeQty *big.Int, forceStandalone bool) bool {
	if maker == nil || maker.owner == "" || maker.price == nil || maker.price.Sign() <= 0 || tradeQty == nil || tradeQty.Sign() <= 0 {
		return false
	}
	makerSide := future.Side(maker.side)
	if makerSide != future.Long && makerSide != future.Short {
		return false
	}
	store := &svPositionStore{sv: sv}
	opposite, err := store.GetPositionByOwnerAndPairSide(maker.owner, pair, makerSide.Opposite())
	if err != nil {
		return false
	}
	if opposite == nil || opposite.Status != future.StatusOpen || opposite.Quantity == nil || opposite.Quantity.Sign() <= 0 {
		return true
	}
	eng := newFutureEngine(sv, 0)
	pending, err := eng.PreviewPendingFundingStrict(opposite)
	if err != nil {
		return false
	}
	projMargin := future.ProjectedPositionMargin(opposite.Margin, pending)
	if projMargin.Sign() <= 0 {
		return false
	}
	if forceStandalone {
		cfg, cfgErr := loadFutureMarketConfig(sv, pair)
		if cfgErr != nil || cfg == nil {
			return false
		}
		return !future.ShouldLiquidatePosition(opposite, projMargin, maker.price, cfg.MaintenanceMarginRateOrDefault())
	}
	return !future.PreviewPositionCloseBankrupt(opposite, pending, tradeQty, maker.price)
}

type v11MakerEval struct {
	execOK           bool
	shouldLazyCancel bool
	takerDustStop    bool
	cancelCode       string
	opensNewPos      bool
	closeUsed        *big.Int
}

                                                                                                                     
                                                                      
                                                                                                                                            
                                                                                                                          
func evaluateFutureMakerV11(
	sv StateView,
	pair, takerOwner string,
	maker *makerOrderSnapshot,
	tradeQty *big.Int,
	matchHeight, liquidationHeight uint64,
	skipSelfTrade bool,
	tracker *inMatchMakerTracker,
) (v11MakerEval, error) {
	if maker == nil || maker.future == nil || maker.owner == "" || maker.leverage == 0 ||
		maker.remain == nil || maker.remain.Sign() <= 0 || maker.price == nil || maker.price.Sign() <= 0 ||
		tradeQty == nil || tradeQty.Sign() <= 0 || tradeQty.Cmp(maker.remain) > 0 {
		return v11MakerEval{shouldLazyCancel: true, cancelCode: "malformed"}, nil
	}
	makerSide := future.Side(maker.side)
	if makerSide != future.Long && makerSide != future.Short {
		return v11MakerEval{shouldLazyCancel: true, cancelCode: "invalid_side"}, nil
	}
	makerFullNotional, fullErr := QuoteFromBasePrice(maker.remain, maker.price)
	if fullErr != nil || makerFullNotional == nil || makerFullNotional.Sign() == 0 {
		return v11MakerEval{shouldLazyCancel: true, cancelCode: "zero_notional"}, nil
	}
	tradeNotional, trErr := QuoteFromBasePrice(tradeQty, maker.price)
	if trErr != nil || tradeNotional == nil || tradeNotional.Sign() == 0 {
		                                                                                                                                        
		return v11MakerEval{takerDustStop: true}, nil
	}
	if skipSelfTrade && takerOwner != "" && maker.owner == takerOwner {
		return v11MakerEval{}, nil
	}
	rentEligible, rentErr := makerRentCanTrade(sv, maker.owner, matchHeight, liquidationHeight)
	if rentErr != nil {
		return v11MakerEval{}, rentErr
	}
	if !rentEligible {
		return v11MakerEval{shouldLazyCancel: true, cancelCode: "rent_suspended"}, nil
	}

	selfTrade := takerOwner != "" && maker.owner == takerOwner
	store := &svPositionStore{sv: sv, height: matchHeight}
	eng := newFutureEngine(sv, matchHeight)
	cfg, cfgErr := loadFutureMarketConfigAt(sv, pair, matchHeight)
	if cfgErr != nil || cfg == nil || cfg.QuoteToken == "" {
		return v11MakerEval{shouldLazyCancel: true, cancelCode: "missing_config"}, nil
	}
	maxLev := cfg.MaxLeverageOrDefault()

	closeQty := new(big.Int)
	openQty := new(big.Int).Set(tradeQty)
	if !selfTrade {
		oppCount, cntErr := store.GetOpenPositionCount(maker.owner, pair, makerSide.Opposite())
		if cntErr != nil {
			return v11MakerEval{}, cntErr
		}
		if oppCount > 0 {
			alreadyClosed := new(big.Int)
			if tracker != nil && tracker.consumedOppQty[maker.owner] != nil {
				alreadyClosed.Set(tracker.consumedOppQty[maker.owner])
			}
			needScan, addErr := SafeAdd(alreadyClosed, tradeQty)
			if addErr != nil {
				return v11MakerEval{}, addErr
			}
			opps, oppErr := store.GetOpenPositionsFIFO(maker.owner, pair, makerSide.Opposite(), needScan)
			if oppErr != nil {
				return v11MakerEval{}, oppErr
			}
			skipRem := new(big.Int).Set(alreadyClosed)
			remClose := new(big.Int).Set(tradeQty)
			for _, opp := range opps {
				if remClose.Sign() <= 0 {
					break
				}
				if opp == nil || opp.Status != future.StatusOpen || opp.Quantity == nil || opp.Quantity.Sign() <= 0 {
					continue
				}
				availQty := new(big.Int).Set(opp.Quantity)
				if skipRem.Sign() > 0 {
					if skipRem.Cmp(availQty) >= 0 {
						skipRem.Sub(skipRem, availQty)
						continue
					}
					availQty.Sub(availQty, skipRem)
					skipRem.SetInt64(0)
				}
				segQty := new(big.Int).Set(remClose)
				if segQty.Cmp(availQty) > 0 {
					segQty.Set(availQty)
				}
				pending, pErr := eng.PreviewPendingFundingStrict(opp)
				if pErr != nil {
					return v11MakerEval{}, pErr
				}
				if future.PreviewPositionCloseBankrupt(opp, pending, segQty, maker.price) {
					return v11MakerEval{shouldLazyCancel: true, cancelCode: "bankrupt_close"}, nil
				}
				closeQty.Add(closeQty, segQty)
				remClose.Sub(remClose, segQty)
			}
			openQty.Sub(tradeQty, closeQty)
		}
	}

	                                                                 
	data, exists, gErr := sv.Get(keys.KeyFutureOrderReservedMargin(maker.future.OrderId))
	if gErr != nil {
		return v11MakerEval{}, gErr
	}
	var allocation *futureReservedMarginAllocation
	versioned := false
	if exists && len(data) > 0 {
		var decErr error
		allocation, versioned, decErr = decodeFutureReservedMarginAllocation(data)
		if decErr != nil {
			return v11MakerEval{shouldLazyCancel: true, cancelCode: "corrupt_reserve"}, nil
		}
	} else {
		allocation = &futureReservedMarginAllocation{
			Remaining:     future.CalcRequiredMargin(maker.remain, maker.price, maker.leverage),
			MakerPrice:    new(big.Int).Set(maker.price),
			MakerLeverage: maker.leverage,
		}
	}

	opensNewPos := false
	if openQty.Sign() > 0 {
		                                                                                                                                   
		canMerge := false
		if allocation.OpenedPositionID != "" {
			bound, bErr := store.GetPosition(allocation.OpenedPositionID)
			if bErr != nil {
				return v11MakerEval{}, bErr
			}
			if bound != nil && bound.Status == future.StatusOpen && bound.Owner == maker.owner && bound.Pair == pair && bound.Side == makerSide {
				if pending, pErr := eng.PreviewPendingFundingStrict(bound); pErr == nil {
					if future.ProjectedPositionMargin(bound.Margin, pending).Sign() > 0 {
						canMerge = true
					}
				}
			}
		}
		if !canMerge {
			sameCount, cntErr := store.GetOpenPositionCount(maker.owner, pair, makerSide)
			if cntErr != nil {
				return v11MakerEval{}, cntErr
			}
			var pendingAdded uint64
			if tracker != nil {
				pendingAdded = tracker.addedNewPos[maker.owner]
			}
			if sameCount+pendingAdded >= protocol.MaxOpenFuturePositionsPerMarket {
				return v11MakerEval{shouldLazyCancel: true, cancelCode: "max_positions_reached"}, nil
			}
			opensNewPos = true
		}
	}

	                                                                                              
	var nextOpen *big.Int
	if versioned {
		expectedRemain, subErr := SafeSub(allocation.BaselineQty, allocation.ConsumedQty)
		if subErr != nil || expectedRemain.Cmp(maker.remain) != 0 || allocation.MakerPrice.Cmp(maker.price) != 0 || allocation.MakerLeverage != maker.leverage {
			return v11MakerEval{shouldLazyCancel: true, cancelCode: "allocation_mismatch"}, nil
		}
		var addErr error
		nextOpen, addErr = SafeAdd(allocation.OpenConsumedQty, openQty)
		if addErr != nil || nextOpen.Cmp(allocation.BaselineQty) > 0 {
			return v11MakerEval{shouldLazyCancel: true, cancelCode: "allocation_overflow"}, nil
		}
	}
	actualFrozen := parseBigOrZero(GetBalance(sv, maker.owner, cfg.QuoteToken).OrderFrozenBalance)
	if actualFrozen.Cmp(allocation.Remaining) < 0 {
		return v11MakerEval{shouldLazyCancel: true, cancelCode: "frozen_shortfall"}, nil
	}
	if openQty.Sign() > 0 {
		minMaxLevMargin := future.CalcRequiredMargin(openQty, maker.price, maxLev)
		var orderDelta *big.Int
		if versioned {
			consumedMargin, subErr := SafeSub(allocation.BaselineReserve, allocation.Remaining)
			if subErr != nil {
				return v11MakerEval{shouldLazyCancel: true, cancelCode: "corrupt_reserve"}, nil
			}
			nextT := future.CalcRequiredMargin(nextOpen, allocation.MakerPrice, allocation.MakerLeverage)
			orderDelta, subErr = SafeSub(nextT, consumedMargin)
			if subErr != nil {
				orderDelta = new(big.Int)
			}
		} else {
			orderDelta = future.CalcRequiredMargin(openQty, maker.price, maker.leverage)
		}
		consume := new(big.Int).Set(orderDelta)
		if minMaxLevMargin.Cmp(consume) > 0 {
			consume.Set(minMaxLevMargin)
		}
		if consume.Cmp(allocation.Remaining) > 0 {
			return v11MakerEval{shouldLazyCancel: true, cancelCode: "insufficient_margin"}, nil
		}
	}

	return v11MakerEval{
		execOK:      true,
		opensNewPos: opensNewPos,
		closeUsed:   closeQty,
	}, nil
}

func lazyCancelFutureMakerInMatch(sv StateView, orderID, indexKey string, maker *makerOrderSnapshot, matchHeight uint64, reason string) (Event, bool, error) {
	var state *pb.FutureOrderState
	if raw, ok, err := sv.Get(keys.KeyFutureOrderState(orderID)); err != nil {
		return Event{}, false, err
	} else if ok && len(raw) > 0 {
		var st pb.FutureOrderState
		if uErr := proto.Unmarshal(raw, &st); uErr == nil && st.Status == pb.FutureOrderStatus_FUTURE_ORDER_OPEN {
			state = &st
		}
	}
	if state == nil && maker != nil && maker.future != nil && maker.future.Status == pb.FutureOrderStatus_FUTURE_ORDER_OPEN {
		state = maker.future
	}
	if state == nil {
		if indexKey != "" {
			sv.Del(indexKey)
		}
		return Event{}, false, nil
	}
	refund, quoteToken, err := cancelFutureOpenOrderState(sv, state, matchHeight, "future_order_margin_unfreeze")
	if err != nil {
		return Event{}, false, err
	}
	owner := futureOrderStateOwner(state)
	return Event{
		Kind: EventOrderCancelled,
		Payload: map[string]string{
			"order_id":      state.OrderId,
			"owner":         owner,
			"pair":          state.Pair,
			"refund_margin": refund.String(),
			"token":         quoteToken,
			"reason":        "lazy_cancel_" + reason,
		},
	}, true, nil
}

func futureMakerExposureKey(maker *makerOrderSnapshot) string {
	if maker == nil {
		return ""
	}
	return maker.owner + "\x00" + fmt.Sprintf("%d", maker.side)
}

type stateViewBatchGetter interface {
	GetMany(keys []string) (map[string][]byte, error)
}

                                                                                     
  
            
                                                           
                                                           
                                                                       
                                                
                                                                                
                                                            
func matchOrderFromSV(
	sv StateView,
	prefixFn OrderIndexKeyFn,
	stateKeyFn OrderStateKeyFn,
	pair string,
	takerSide pb.OrderSide,
	takerQty *big.Int,
	takerPrice *big.Int,
	isMarket bool,
	batchSize int,
	kind MarketKind,
	maxSlippageBps uint32,
	takerOwner string,
	skipSelfTrade bool,
	matchHeight uint64,
	liquidationHeight uint64,
	scanLimits ...int,
) ([]TradeResult, error) {
	out, err := matchOrderFromSVDetailed(sv, prefixFn, stateKeyFn, pair, takerSide, takerQty, takerPrice, isMarket, batchSize, kind, maxSlippageBps, takerOwner, skipSelfTrade, matchHeight, liquidationHeight, scanLimits...)
	return out.trades, err
}

func matchOrderFromSVDetailed(
	sv StateView,
	prefixFn OrderIndexKeyFn,
	stateKeyFn OrderStateKeyFn,
	pair string,
	takerSide pb.OrderSide,
	takerQty *big.Int,
	takerPrice *big.Int,
	isMarket bool,
	batchSize int,
	kind MarketKind,
	maxSlippageBps uint32,
	takerOwner string,
	skipSelfTrade bool,
	matchHeight uint64,
	liquidationHeight uint64,
	scanLimits ...int,
) (futureMatchOutcome, error) {
	writeMakerState := kind == MarketFuture
	                                                                                    
	var worstBuy, worstSell *big.Int
	if isMarket && maxSlippageBps > 0 && takerPrice != nil && takerPrice.Sign() > 0 {
		delta := new(big.Int).Mul(takerPrice, big.NewInt(int64(maxSlippageBps))) // safe-math-ok: 滑点价格公式的高精度分子，随后除以 10000
		delta.Quo(delta, big.NewInt(10_000))
		worstBuy = new(big.Int).Add(takerPrice, delta) // safe-math-ok: 只读市价单买入价格上界，不写资金余额；BUY 最多接受到这个价
		worstSell = new(big.Int).Sub(takerPrice, delta) // safe-math-ok: 只读卖出价格下界，随后将负值归零；SELL 最少接受到这个价
		if worstSell.Sign() < 0 {
			worstSell = new(big.Int)
		}
	}
	if takerQty == nil || takerQty.Sign() <= 0 {
		return futureMatchOutcome{}, nil
	}
	if batchSize <= 0 {
		batchSize = 200
	}

	                                    
	var counterSide pb.OrderSide
	var useReverse bool
	if takerSide == pb.OrderSide_BUY {
		counterSide = pb.OrderSide_SELL
		useReverse = false                                 
	} else {
		counterSide = pb.OrderSide_BUY
		useReverse = true                                
	}
	counterPrefix := prefixFn(pair, counterSide, false)
	takerPriceKey := priceKeyFromBigInt(takerPrice)
	worstBuyKey := priceKeyFromBigInt(worstBuy)
	worstSellKey := priceKeyFromBigInt(worstSell)

	if kind == MarketFuture {
		if out, ok, err := matchFutureOrderFromSnapshots(sv, stateKeyFn, pair, takerSide, takerQty, batchSize, counterPrefix, takerPriceKey, worstBuyKey, worstSellKey, isMarket, useReverse, takerOwner, skipSelfTrade, matchHeight, liquidationHeight); ok || err != nil {
			return out, err
		}
	}

	remain := new(big.Int).Set(takerQty)
	var out futureMatchOutcome
	touchedMakerExposure := make(map[string]struct{})
	v11Multi := kind == MarketFuture && isMultiPositionV11(sv, matchHeight)
	canLazyCancel := v11Multi && liquidationHeight == 0
	tracker := newInMatchMakerTracker()
	lazyCancelCount := 0
	startAfter := ""
	scanBudget := 0
	if len(scanLimits) > 0 {
		scanBudget = scanLimits[0]
	}
	scanned := 0

	                                                                                                                         
	keyVisitor, hasKeyVisitor := sv.(orderedKeyVisitor)
	step := batchSize
	if step > 8 {
		step = 8
	}
	for remain.Sign() > 0 {
		limit := batchSize
		if kind != MarketFuture && hasKeyVisitor {
			limit = step
		}
		if scanBudget > 0 {
			if scanned >= scanBudget {
				break
			}
			if limit > scanBudget-scanned {
				limit = scanBudget - scanned
			}
		}

		matchedInBatch := false
		advancedInBatch := false
		stopAtPriceBoundary := false
		lastScannedKey := ""
		scannedInBatch := 0
		var candidates []makerIndexCandidate
		var stateKeys []string

		if kind != MarketFuture && hasKeyVisitor {
			candidates = make([]makerIndexCandidate, 0, limit)
			stateKeys = make([]string, 0, limit)
			seenStateKeys := make(map[string]struct{}, limit)
			var badKeys []string
			err := keyVisitor.VisitOrderedKeysAfter(counterPrefix, startAfter, limit, useReverse, func(indexKey string) bool {
				scannedInBatch++
				lastScannedKey = indexKey
				orderID := extractOrderIDFromKey(indexKey)
				priceKey := extractPriceKeyFromKey(indexKey)
				if orderID == "" || priceKey == "" {
					badKeys = append(badKeys, indexKey)
					return scannedInBatch < limit
				}
				if orderbookPriceBoundaryExceeded(takerSide, isMarket, priceKey, takerPriceKey, worstBuyKey, worstSellKey) {
					stopAtPriceBoundary = true
					return false
				}
				stateKey := stateKeyFn(orderID)
				if _, ok := seenStateKeys[stateKey]; !ok {
					seenStateKeys[stateKey] = struct{}{}
					stateKeys = append(stateKeys, stateKey)
				}
				candidates = append(candidates, makerIndexCandidate{indexKey: indexKey, orderID: orderID, stateKey: stateKey})
				return scannedInBatch < limit
			})
			if err != nil {
				return futureMatchOutcome{}, err
			}
			if scannedInBatch == 0 {
				break
			}
			scanned += scannedInBatch
			for _, badKey := range badKeys {
				sv.Del(badKey)
				advancedInBatch = true
			}
		} else {
			var (
				indexKeys  []string
				indexPairs []KVPair
				err        error
			)
			if kind == MarketFuture {
				indexPairs, err = scanStateViewOrderedAfter(sv, counterPrefix, startAfter, limit, useReverse)
				indexKeys = make([]string, 0, len(indexPairs))
				for _, p := range indexPairs {
					indexKeys = append(indexKeys, p.Key)
				}
			} else {
				indexKeys, err = scanStateViewOrderedKeysAfter(sv, counterPrefix, startAfter, limit, useReverse)
			}
			if err != nil {
				return futureMatchOutcome{}, err
			}
			if len(indexKeys) == 0 {
				break
			}
			                                                                     
			                                                                       
			if scanBudget > 0 && len(indexKeys) > limit {
				indexKeys = indexKeys[:limit]
			}
			scannedInBatch = len(indexKeys)
			scanned += scannedInBatch
			candidates = make([]makerIndexCandidate, 0, len(indexKeys))
			stateKeys = make([]string, 0, len(indexKeys))
			seenStateKeys := make(map[string]struct{}, len(indexKeys))

			for i, indexKey := range indexKeys {
				if remain.Sign() <= 0 {
					break
				}
				lastScannedKey = indexKey

				orderID := extractOrderIDFromKey(indexKey)
				priceKey := extractPriceKeyFromKey(indexKey)
				if orderID == "" || priceKey == "" {
					sv.Del(indexKey)
					advancedInBatch = true
					continue
				}
				if orderbookPriceBoundaryExceeded(takerSide, isMarket, priceKey, takerPriceKey, worstBuyKey, worstSellKey) {
					stopAtPriceBoundary = true
					break
				}

				stateKey := stateKeyFn(orderID)
				c := makerIndexCandidate{indexKey: indexKey, orderID: orderID, stateKey: stateKey}
				if kind == MarketFuture {
					if i < len(indexPairs) {
						c.stateData = indexPairs[i].Value
					}
				} else if _, ok := seenStateKeys[stateKey]; !ok {
					seenStateKeys[stateKey] = struct{}{}
					stateKeys = append(stateKeys, stateKey)
				}
				candidates = append(candidates, c)
			}
		}
		var stateDataByKey map[string][]byte
		if kind != MarketFuture && len(stateKeys) > 0 {
			var err error
			stateDataByKey, err = getStateMany(sv, stateKeys)
			if err != nil {
				return futureMatchOutcome{}, err
			}
		}

		for _, c := range candidates {
			if remain.Sign() <= 0 {
				break
			}
			stateData := c.stateData
			if kind != MarketFuture {
				stateData = stateDataByKey[c.stateKey]
			}
			if len(stateData) == 0 {
				sv.Del(c.indexKey)
				advancedInBatch = true
				continue
			}

			maker, err := parseMakerOrderSnapshot(stateData, kind)
			if err != nil && scanBudget > 0 {
				return futureMatchOutcome{}, fmt.Errorf("rent maker %s: %w", c.orderID, err)
			}
			if err != nil || maker == nil || maker.remain.Sign() <= 0 || maker.price == nil || maker.price.Sign() <= 0 {
				sv.Del(c.indexKey)
				advancedInBatch = true
				continue
			}
			if !futureMakerPredatesHeight(maker, liquidationHeight) {
				advancedInBatch = true
				continue
			}

			tradeQty := new(big.Int).Set(remain)
			if tradeQty.Cmp(maker.remain) > 0 {
				tradeQty.Set(maker.remain)
			}
			makerNewRemain := new(big.Int).Sub(maker.remain, tradeQty) // safe-math-ok: 上方已钳位 tradeQty <= maker.remain
			makerFilled := makerNewRemain.Sign() == 0
			exposureKey := futureMakerExposureKey(maker)

			var v11Eval v11MakerEval
			if v11Multi {
				v11Eval, err = evaluateFutureMakerV11(sv, pair, takerOwner, maker, tradeQty, matchHeight, liquidationHeight, skipSelfTrade, tracker)
				if err != nil {
					return futureMatchOutcome{}, err
				}
				if v11Eval.takerDustStop {
					out.forceIOC = true
					stopAtPriceBoundary = true
					break
				}
				if !v11Eval.execOK {
					if canLazyCancel && v11Eval.shouldLazyCancel {
						if lazyCancelCount < protocol.MaxLazyCancelPerFutureMatch {
							ev, emitted, cErr := lazyCancelFutureMakerInMatch(sv, c.orderID, c.indexKey, maker, matchHeight, v11Eval.cancelCode)
							if cErr != nil {
								return futureMatchOutcome{}, cErr
							}
							if emitted {
								out.events = append(out.events, ev)
							}
							lazyCancelCount++
							advancedInBatch = true
							continue
						}
						out.forceIOC = true
						stopAtPriceBoundary = true
						break
					}
					advancedInBatch = true
					continue
				}
			} else {
				if skipSelfTrade && takerOwner != "" && maker.owner == takerOwner {
					advancedInBatch = true
					continue
				}
				rentEligible, rentErr := makerRentCanTrade(sv, maker.owner, matchHeight, liquidationHeight)
				if rentErr != nil {
					return futureMatchOutcome{}, rentErr
				}
				if !rentEligible {
					advancedInBatch = true
					continue
				}
				_, forceStandalone := touchedMakerExposure[exposureKey]
				if kind == MarketFuture {
					if !futureMakerTradeExecutable(sv, pair, takerOwner, maker, tradeQty, forceStandalone) {
						advancedInBatch = true
						continue
					}
				} else if notional, nerr := QuoteFromBasePrice(tradeQty, maker.price); nerr != nil || notional.Sign() == 0 {
					advancedInBatch = true
					continue
				}
			}
			if writeMakerState {
				if err := updateMakerOrderSnapshotState(sv, stateKeyFn, kind, c.indexKey, c.orderID, maker, tradeQty, maker.price, makerFilled, matchHeight); err != nil {
					continue
				}
			}
			if makerFilled {
				sv.Del(c.indexKey)
				advancedInBatch = true
			}
			if v11Multi {
				tracker.record(maker.owner, v11Eval.opensNewPos, v11Eval.closeUsed)
			} else if kind == MarketFuture && exposureKey != "" {
				touchedMakerExposure[exposureKey] = struct{}{}
			}

			out.trades = append(out.trades, TradeResult{
				MakerOrderID:      c.orderID,
				Quantity:          tradeQty,
				Price:             new(big.Int).Set(maker.price),
				MakerFilled:       makerFilled,
				MakerRemainBefore: new(big.Int).Set(maker.remain),
				MakerOwner:        maker.owner,
				MakerSide:         maker.side,
				MakerLeverage:     maker.leverage,
			})
			remain.Sub(remain, tradeQty)
			matchedInBatch = true
		}

		if stopAtPriceBoundary {
			break
		}
		if !matchedInBatch && !advancedInBatch {
			break
		}
		if scannedInBatch < limit {
			break
		}
		if lastScannedKey == "" || lastScannedKey == startAfter {
			break
		}
		startAfter = lastScannedKey
		if step < batchSize {
			step *= 2
			if step > batchSize {
				step = batchSize
			}
		}
	}

	return out, nil
}

func matchFutureOrderFromSnapshots(
	sv StateView,
	stateKeyFn OrderStateKeyFn,
	pair string,
	takerSide pb.OrderSide,
	takerQty *big.Int,
	batchSize int,
	counterPrefix string,
	takerPriceKey string,
	worstBuyKey string,
	worstSellKey string,
	isMarket bool,
	useReverse bool,
	takerOwner string,
	skipSelfTrade bool,
	matchHeight uint64,
	liquidationHeight uint64,
) (futureMatchOutcome, bool, error) {
	if visitor, ok := sv.(futureOrderbookSnapshotVisitor); ok {
		if out, used, err := matchFutureOrderFromSnapshotVisitor(sv, visitor, stateKeyFn, pair, takerSide, takerQty, batchSize, counterPrefix, takerPriceKey, worstBuyKey, worstSellKey, isMarket, useReverse, takerOwner, skipSelfTrade, matchHeight, liquidationHeight); used || err != nil {
			return out, used, err
		}
	}
	scanner, ok := sv.(futureOrderbookSnapshotScanner)
	if !ok {
		return futureMatchOutcome{}, false, nil
	}
	remain := new(big.Int).Set(takerQty)
	var out futureMatchOutcome
	touchedMakerExposure := make(map[string]struct{})
	v11Multi := isMultiPositionV11(sv, matchHeight)
	canLazyCancel := v11Multi && liquidationHeight == 0
	tracker := newInMatchMakerTracker()
	lazyCancelCount := 0
	startAfter := ""
	for remain.Sign() > 0 {
		entries, ok, err := scanner.ScanFutureOrderbookSnapshots(counterPrefix, startAfter, batchSize, useReverse)
		if err != nil || !ok {
			return futureMatchOutcome{}, ok, err
		}
		if len(entries) == 0 {
			break
		}

		matchedInBatch := false
		advancedInBatch := false
		stopAtPriceBoundary := false
		var lastScanned futureOrderbookEntry
		lastScannedSet := false

		for _, entry := range entries {
			if remain.Sign() <= 0 {
				break
			}
			lastScanned = entry
			lastScannedSet = true
			priceKey := entry.priceKey
			if entry.orderID == "" || priceKey == "" {
				sv.Del(entry.indexKey(counterPrefix))
				advancedInBatch = true
				continue
			}
			if !isMarket {
				if takerSide == pb.OrderSide_BUY && takerPriceKey != "" && priceKey > takerPriceKey {
					stopAtPriceBoundary = true
					break
				}
				if takerSide == pb.OrderSide_SELL && takerPriceKey != "" && priceKey < takerPriceKey {
					stopAtPriceBoundary = true
					break
				}
			} else {
				if takerSide == pb.OrderSide_BUY && worstBuyKey != "" && priceKey > worstBuyKey {
					stopAtPriceBoundary = true
					break
				}
				if takerSide == pb.OrderSide_SELL && worstSellKey != "" && priceKey < worstSellKey {
					stopAtPriceBoundary = true
					break
				}
			}

			maker, err := entry.snapshot.makerSnapshot(pair, priceKey)
			if err != nil || maker == nil || maker.remain.Sign() <= 0 || maker.price == nil || maker.price.Sign() <= 0 {
				sv.Del(entry.indexKey(counterPrefix))
				advancedInBatch = true
				continue
			}
			if !futureMakerPredatesHeight(maker, liquidationHeight) {
				advancedInBatch = true
				continue
			}

			tradeQty := new(big.Int).Set(remain)
			if tradeQty.Cmp(maker.remain) > 0 {
				tradeQty.Set(maker.remain)
			}
			makerNewRemain := new(big.Int).Sub(maker.remain, tradeQty) // safe-math-ok: 上方已钳位 tradeQty <= maker.remain
			makerFilled := makerNewRemain.Sign() == 0
			exposureKey := futureMakerExposureKey(maker)
			indexKey := entry.indexKey(counterPrefix)

			var v11Eval v11MakerEval
			if v11Multi {
				v11Eval, err = evaluateFutureMakerV11(sv, pair, takerOwner, maker, tradeQty, matchHeight, liquidationHeight, skipSelfTrade, tracker)
				if err != nil {
					return futureMatchOutcome{}, true, err
				}
				if v11Eval.takerDustStop {
					out.forceIOC = true
					stopAtPriceBoundary = true
					break
				}
				if !v11Eval.execOK {
					if canLazyCancel && v11Eval.shouldLazyCancel {
						if lazyCancelCount < protocol.MaxLazyCancelPerFutureMatch {
							ev, emitted, cErr := lazyCancelFutureMakerInMatch(sv, entry.orderID, indexKey, maker, matchHeight, v11Eval.cancelCode)
							if cErr != nil {
								return futureMatchOutcome{}, true, cErr
							}
							if emitted {
								out.events = append(out.events, ev)
							}
							lazyCancelCount++
							advancedInBatch = true
							continue
						}
						out.forceIOC = true
						stopAtPriceBoundary = true
						break
					}
					advancedInBatch = true
					continue
				}
			} else {
				if skipSelfTrade && takerOwner != "" && maker.owner == takerOwner {
					advancedInBatch = true
					continue
				}
				rentEligible, rentErr := makerRentCanTrade(sv, maker.owner, matchHeight, liquidationHeight)
				if rentErr != nil {
					return futureMatchOutcome{}, true, rentErr
				}
				if !rentEligible {
					advancedInBatch = true
					continue
				}
				_, forceStandalone := touchedMakerExposure[exposureKey]
				if !futureMakerTradeExecutable(sv, pair, takerOwner, maker, tradeQty, forceStandalone) {
					advancedInBatch = true
					continue
				}
			}
			if err := updateMakerOrderSnapshotState(sv, stateKeyFn, MarketFuture, indexKey, entry.orderID, maker, tradeQty, maker.price, makerFilled, matchHeight); err != nil {
				continue
			}
			if makerFilled {
				sv.Del(indexKey)
				advancedInBatch = true
			}
			if v11Multi {
				tracker.record(maker.owner, v11Eval.opensNewPos, v11Eval.closeUsed)
			} else if exposureKey != "" {
				touchedMakerExposure[exposureKey] = struct{}{}
			}

			out.trades = append(out.trades, TradeResult{
				MakerOrderID:      entry.orderID,
				Quantity:          tradeQty,
				Price:             new(big.Int).Set(maker.price),
				MakerFilled:       makerFilled,
				MakerRemainBefore: new(big.Int).Set(maker.remain),
				MakerOwner:        maker.owner,
				MakerSide:         maker.side,
				MakerLeverage:     maker.leverage,
			})
			remain.Sub(remain, tradeQty)
			matchedInBatch = true
		}

		if stopAtPriceBoundary {
			break
		}
		if !matchedInBatch && !advancedInBatch {
			break
		}
		if len(entries) < batchSize {
			break
		}
		if !lastScannedSet {
			break
		}
		lastScannedKey := lastScanned.indexKey(counterPrefix)
		if lastScannedKey == "" || lastScannedKey == startAfter {
			break
		}
		startAfter = lastScannedKey
	}
	return out, true, nil
}

func matchFutureOrderFromSnapshotVisitor(
	sv StateView,
	scanner futureOrderbookSnapshotVisitor,
	stateKeyFn OrderStateKeyFn,
	pair string,
	takerSide pb.OrderSide,
	takerQty *big.Int,
	batchSize int,
	counterPrefix string,
	takerPriceKey string,
	worstBuyKey string,
	worstSellKey string,
	isMarket bool,
	useReverse bool,
	takerOwner string,
	skipSelfTrade bool,
	matchHeight uint64,
	liquidationHeight uint64,
) (futureMatchOutcome, bool, error) {
	remain := new(big.Int).Set(takerQty)
	var out futureMatchOutcome
	touchedMakerExposure := make(map[string]struct{})
	v11Multi := isMultiPositionV11(sv, matchHeight)
	canLazyCancel := v11Multi && liquidationHeight == 0
	tracker := newInMatchMakerTracker()
	lazyCancelCount := 0
	startAfter := ""
	step := batchSize
	if step > 8 {
		step = 8
	}
	entries := make([]futureOrderbookEntry, 0, step)
	for remain.Sign() > 0 {
		entries = entries[:0]
		scannedInBatch := 0
		stopAtPriceBoundary := false
		ok, err := scanner.VisitFutureOrderbookSnapshots(counterPrefix, startAfter, step, useReverse, func(entry futureOrderbookEntry) bool {
			if entry.orderID != "" && entry.priceKey != "" &&
				orderbookPriceBoundaryExceeded(takerSide, isMarket, entry.priceKey, takerPriceKey, worstBuyKey, worstSellKey) {
				stopAtPriceBoundary = true
				return false
			}
			if len(entry.snapshot.raw) > 0 {
				entry.snapshot.raw = append([]byte(nil), entry.snapshot.raw...)
			}
			entries = append(entries, entry)
			scannedInBatch++
			return scannedInBatch < step
		})
		if err != nil || !ok {
			return futureMatchOutcome{}, ok, err
		}
		if len(entries) == 0 {
			break
		}

		matchedInBatch := false
		advancedInBatch := false
		var lastScanned futureOrderbookEntry
		lastScannedSet := false
		pendingOps := make([]WriteOp, 0, len(entries)*3)

		for _, entry := range entries {
			if remain.Sign() <= 0 {
				break
			}
			lastScanned = entry
			lastScannedSet = true
			priceKey := entry.priceKey
			if entry.orderID == "" || priceKey == "" {
				pendingOps = append(pendingOps, WriteOp{Key: entry.indexKey(counterPrefix), Del: true})
				advancedInBatch = true
				continue
			}
			if orderbookPriceBoundaryExceeded(takerSide, isMarket, priceKey, takerPriceKey, worstBuyKey, worstSellKey) {
				stopAtPriceBoundary = true
				break
			}

			maker, err := entry.snapshot.makerSnapshot(pair, priceKey)
			if err != nil || maker == nil || maker.remain.Sign() <= 0 || maker.price == nil || maker.price.Sign() <= 0 {
				pendingOps = append(pendingOps, WriteOp{Key: entry.indexKey(counterPrefix), Del: true})
				advancedInBatch = true
				continue
			}
			if !futureMakerPredatesHeight(maker, liquidationHeight) {
				advancedInBatch = true
				continue
			}

			tradeQty := new(big.Int).Set(remain)
			if tradeQty.Cmp(maker.remain) > 0 {
				tradeQty.Set(maker.remain)
			}
			makerNewRemain := new(big.Int).Sub(maker.remain, tradeQty) // safe-math-ok: 上方已钳位 tradeQty <= maker.remain
			makerFilled := makerNewRemain.Sign() == 0
			exposureKey := futureMakerExposureKey(maker)
			indexKey := entry.indexKey(counterPrefix)

			var v11Eval v11MakerEval
			if v11Multi {
				v11Eval, err = evaluateFutureMakerV11(sv, pair, takerOwner, maker, tradeQty, matchHeight, liquidationHeight, skipSelfTrade, tracker)
				if err != nil {
					return futureMatchOutcome{}, true, err
				}
				if v11Eval.takerDustStop {
					out.forceIOC = true
					stopAtPriceBoundary = true
					break
				}
				if !v11Eval.execOK {
					if canLazyCancel && v11Eval.shouldLazyCancel {
						if lazyCancelCount < protocol.MaxLazyCancelPerFutureMatch {
							if len(pendingOps) > 0 {
								applyStateViewOps(sv, pendingOps)
								pendingOps = pendingOps[:0]
							}
							ev, emitted, cErr := lazyCancelFutureMakerInMatch(sv, entry.orderID, indexKey, maker, matchHeight, v11Eval.cancelCode)
							if cErr != nil {
								return futureMatchOutcome{}, true, cErr
							}
							if emitted {
								out.events = append(out.events, ev)
							}
							lazyCancelCount++
							advancedInBatch = true
							continue
						}
						out.forceIOC = true
						stopAtPriceBoundary = true
						break
					}
					advancedInBatch = true
					continue
				}
			} else {
				if skipSelfTrade && takerOwner != "" && maker.owner == takerOwner {
					advancedInBatch = true
					continue
				}
				rentEligible, rentErr := makerRentCanTrade(sv, maker.owner, matchHeight, liquidationHeight)
				if rentErr != nil {
					return futureMatchOutcome{}, true, rentErr
				}
				if !rentEligible {
					advancedInBatch = true
					continue
				}
				_, forceStandalone := touchedMakerExposure[exposureKey]
				if !futureMakerTradeExecutable(sv, pair, takerOwner, maker, tradeQty, forceStandalone) {
					advancedInBatch = true
					continue
				}
			}
			ops, err := prepareMakerOrderSnapshotStateUpdate(sv, stateKeyFn, MarketFuture, indexKey, entry.orderID, maker, tradeQty, maker.price, makerFilled, matchHeight)
			if err != nil {
				continue
			}
			pendingOps = append(pendingOps, ops...)
			if makerFilled {
				pendingOps = append(pendingOps, WriteOp{Key: indexKey, Del: true})
				advancedInBatch = true
			}
			if v11Multi {
				tracker.record(maker.owner, v11Eval.opensNewPos, v11Eval.closeUsed)
			} else if exposureKey != "" {
				touchedMakerExposure[exposureKey] = struct{}{}
			}

			out.trades = append(out.trades, TradeResult{
				MakerOrderID:      entry.orderID,
				Quantity:          tradeQty,
				Price:             new(big.Int).Set(maker.price),
				MakerFilled:       makerFilled,
				MakerRemainBefore: new(big.Int).Set(maker.remain),
				MakerOwner:        maker.owner,
				MakerSide:         maker.side,
				MakerLeverage:     maker.leverage,
			})
			remain.Sub(remain, tradeQty)
			matchedInBatch = true
		}
		applyStateViewOps(sv, pendingOps)
		if stopAtPriceBoundary {
			break
		}
		if !matchedInBatch && !advancedInBatch {
			break
		}
		if scannedInBatch < step {
			break
		}
		if !lastScannedSet {
			break
		}
		lastScannedKey := lastScanned.indexKey(counterPrefix)
		if lastScannedKey == "" || lastScannedKey == startAfter {
			break
		}
		startAfter = lastScannedKey
		if step < batchSize {
			step *= 2
			if step > batchSize {
				step = batchSize
			}
		}
	}
	return out, true, nil
}

func orderbookPriceBoundaryExceeded(takerSide pb.OrderSide, isMarket bool, priceKey, takerPriceKey, worstBuyKey, worstSellKey string) bool {
	if !isMarket {
		if takerSide == pb.OrderSide_BUY && takerPriceKey != "" && priceKey > takerPriceKey {
			return true
		}
		return takerSide == pb.OrderSide_SELL && takerPriceKey != "" && priceKey < takerPriceKey
	}
	if takerSide == pb.OrderSide_BUY && worstBuyKey != "" && priceKey > worstBuyKey {
		return true
	}
	return takerSide == pb.OrderSide_SELL && worstSellKey != "" && priceKey < worstSellKey
}

                                                         
                                 
func extractOrderIDFromKey(indexKey string) string {
	_, after, ok := strings.Cut(indexKey, "|order_id:")
	if !ok || strings.Contains(after, "|order_id:") {
		return ""
	}
	return after
}

func priceKeyFromBigInt(price *big.Int) string {
	if price == nil || price.Sign() <= 0 {
		return ""
	}
	key, err := db.PriceToKey128(price.String())
	if err != nil {
		return ""
	}
	return key
}

func getStateMany(sv StateView, stateKeys []string) (map[string][]byte, error) {
	if len(stateKeys) == 0 {
		return nil, nil
	}
	if getter, ok := sv.(stateViewBatchGetter); ok {
		return getter.GetMany(stateKeys)
	}
	out := make(map[string][]byte, len(stateKeys))
	for _, stateKey := range stateKeys {
		data, exists, err := sv.Get(stateKey)
		if err != nil {
			return nil, err
		}
		if exists && len(data) > 0 {
			out[stateKey] = data
		}
	}
	return out, nil
}

func extractPriceKeyFromKey(indexKey string) string {
	priceStart := strings.Index(indexKey, "|price:")
	if priceStart < 0 {
		return ""
	}
	priceStart += len("|price:")
	priceEnd := strings.Index(indexKey[priceStart:], "|")
	if priceEnd < 0 {
		return ""
	}
	priceKey := indexKey[priceStart : priceStart+priceEnd]
	if len(priceKey) != 67 {
		return ""
	}
	return priceKey
}

                                                    
                                               
func extractPriceFromKey(indexKey string) *big.Int {
	priceKey67 := extractPriceKeyFromKey(indexKey)
	if priceKey67 == "" {
		return nil
	}
	return priceIntFromKey128(priceKey67)
}

func priceIntFromKey128(priceKey67 string) *big.Int {
	if len(priceKey67) != 67 {
		return nil
	}
	raw := strings.TrimLeft(priceKey67[:34], "0")
	if raw == "" {
		return new(big.Int)
	}
	price, ok := new(big.Int).SetString(raw, 10)
	if !ok {
		return nil
	}
	return price
}

func parsePositiveIntString(s string) (*big.Int, bool) {
	v, ok := new(big.Int).SetString(s, 10)
	return v, ok && v.Sign() > 0
}

func parseMakerOrderSnapshot(stateData []byte, kind MarketKind) (*makerOrderSnapshot, error) {
	switch kind {
	case MarketFuture:
		var fos pb.FutureOrderState
		if err := proto.Unmarshal(stateData, &fos); err != nil {
			return nil, err
		}
		if fos.OrderId == "" || fos.Status != pb.FutureOrderStatus_FUTURE_ORDER_OPEN {
			return nil, fmt.Errorf("future order not open")
		}
		amount, ok := parsePositiveIntString(fos.Amount)
		if !ok {
			return nil, fmt.Errorf("invalid amount")
		}
		filled := new(big.Int)
		if fos.FilledBase != "" {
			filled.SetString(fos.FilledBase, 10)
		}
		remain := new(big.Int).Sub(amount, filled) // safe-math-ok: 订单余量解析后立即拒绝非正值，不增加资产
		if remain.Sign() <= 0 {
			return nil, fmt.Errorf("fully filled")
		}
		price, ok := parsePositiveIntString(fos.Price)
		if !ok {
			return nil, fmt.Errorf("invalid price")
		}
		owner := fos.Owner
		if owner == "" {
			owner = fos.OwnerAddress
		}
		return &makerOrderSnapshot{
			remain: remain, price: price, owner: owner,
			side: fos.Side, leverage: fos.Leverage, future: &fos,
		}, nil
	case MarketSpot:
		var os pb.OrderState
		if err := proto.Unmarshal(stateData, &os); err != nil {
			return nil, err
		}
		if os.OrderId == "" || os.Status != pb.OrderStateStatus_ORDER_OPEN {
			return nil, fmt.Errorf("spot order not open")
		}
		amount, ok := parsePositiveIntString(os.Amount)
		if !ok {
			return nil, fmt.Errorf("invalid amount")
		}
		filled := new(big.Int)
		if os.FilledBase != "" {
			filled.SetString(os.FilledBase, 10)
		}
		remain := new(big.Int).Sub(amount, filled) // safe-math-ok: 订单余量解析后立即拒绝非正值，不增加资产
		if remain.Sign() <= 0 {
			return nil, fmt.Errorf("fully filled")
		}
		price, ok := parsePositiveIntString(os.Price)
		if !ok {
			return nil, fmt.Errorf("invalid price")
		}
		return &makerOrderSnapshot{
			remain: remain, price: price, owner: os.Owner,
			side: int32(os.Side), spot: &os,
		}, nil
	default:
		return nil, fmt.Errorf("unknown market kind: %d", kind)
	}
}

                                                                     
                                                                                                
                                                                                                                
func parseMakerRemainQty(stateData []byte, kind MarketKind) (*big.Int, error) {
	switch kind {
	case MarketFuture:
		var fos pb.FutureOrderState
		if err := proto.Unmarshal(stateData, &fos); err != nil {
			return nil, err
		}
		if fos.OrderId == "" || fos.Status != pb.FutureOrderStatus_FUTURE_ORDER_OPEN {
			return nil, fmt.Errorf("future order not open")
		}
		amount, ok := new(big.Int).SetString(fos.Amount, 10)
		if !ok || amount.Sign() <= 0 {
			return nil, fmt.Errorf("invalid amount")
		}
		filled := new(big.Int)
		if fos.FilledBase != "" {
			filled.SetString(fos.FilledBase, 10)
		}
		remain := new(big.Int).Sub(amount, filled) // safe-math-ok: 订单余量解析后立即拒绝非正值，不增加资产
		if remain.Sign() <= 0 {
			return nil, fmt.Errorf("fully filled")
		}
		return remain, nil
	case MarketSpot:
		var os pb.OrderState
		if err := proto.Unmarshal(stateData, &os); err != nil {
			return nil, err
		}
		if os.OrderId == "" || os.Status != pb.OrderStateStatus_ORDER_OPEN {
			return nil, fmt.Errorf("spot order not open")
		}
		amount, ok := new(big.Int).SetString(os.Amount, 10)
		if !ok || amount.Sign() <= 0 {
			return nil, fmt.Errorf("invalid amount")
		}
		filled := new(big.Int)
		if os.FilledBase != "" {
			filled.SetString(os.FilledBase, 10)
		}
		remain := new(big.Int).Sub(amount, filled) // safe-math-ok: 订单余量解析后立即拒绝非正值，不增加资产
		if remain.Sign() <= 0 {
			return nil, fmt.Errorf("fully filled")
		}
		return remain, nil
	default:
		return nil, fmt.Errorf("unknown market kind: %d", kind)
	}
}

                                                                                                                               
func parseMakerOwner(stateData []byte, kind MarketKind) string {
	switch kind {
	case MarketFuture:
		var fos pb.FutureOrderState
		if err := proto.Unmarshal(stateData, &fos); err != nil {
			return ""
		}
		if fos.Owner != "" {
			return fos.Owner
		}
		return fos.OwnerAddress
	case MarketSpot:
		var os pb.OrderState
		if err := proto.Unmarshal(stateData, &os); err != nil {
			return ""
		}
		return os.Owner
	}
	return ""
}

func parseMakerTradeMeta(stateData []byte, kind MarketKind) (owner string, side int32, leverage uint64) {
	switch kind {
	case MarketFuture:
		var fos pb.FutureOrderState
		if err := proto.Unmarshal(stateData, &fos); err != nil {
			return "", 0, 0
		}
		owner = fos.Owner
		if owner == "" {
			owner = fos.OwnerAddress
		}
		return owner, fos.Side, fos.Leverage
	case MarketSpot:
		return parseMakerOwner(stateData, kind), 0, 0
	default:
		return "", 0, 0
	}
}

func updateMakerOrderSnapshotState(sv StateView, stateKeyFn OrderStateKeyFn, kind MarketKind, indexKey, orderID string, maker *makerOrderSnapshot, tradeQty, tradePrice *big.Int, filled bool, matchHeight uint64) error {
	ops, err := prepareMakerOrderSnapshotStateUpdate(sv, stateKeyFn, kind, indexKey, orderID, maker, tradeQty, tradePrice, filled, matchHeight)
	if err != nil {
		return err
	}
	applyStateViewOps(sv, ops)
	return nil
}

func applyStateViewOps(sv StateView, ops []WriteOp) {
	for _, op := range ops {
		if op.Del {
			sv.Del(op.Key)
		} else {
			sv.Set(op.Key, op.Value)
		}
	}
}

func appendFutureOrderExpiryRefreshOps(sv StateView, ops []WriteOp, st *pb.FutureOrderState, filled bool, matchHeight uint64) []WriteOp {
	if st == nil || st.IsClose {
		return ops
	}
	chainID := networkChainIDFromView(sv)
	oldExpiryHeight := futureOrderCurrentExpiryHeight(chainID, st)
	newExpiryHeight := oldExpiryHeight
	if filled || !futureOrderIsOpen(st) {
		newExpiryHeight = 0
	} else if matchHeight > 0 {
		newExpiryHeight = futureOrderExpiryDueHeightFromView(sv, matchHeight)
	}
	st.ExpiryHeight = newExpiryHeight
	if oldExpiryHeight == newExpiryHeight {
		return ops
	}
	if expiryKey, ok := futureOrderExpiryKeyByDueHeight(st, oldExpiryHeight); ok {
		ops = append(ops, WriteOp{Key: expiryKey, Del: true})
	}
	if newExpiryHeight != 0 {
		if expiryKey, ok := futureOrderExpiryKeyByDueHeight(st, newExpiryHeight); ok {
			ops = append(ops, WriteOp{Key: expiryKey, Value: futureOrderExpiryValue(st)})
		}
	}
	return ops
}

func syncFutureOrderExpiryAfterFill(sv StateView, st *pb.FutureOrderState, filled bool, matchHeight uint64) {
	ops := appendFutureOrderExpiryRefreshOps(sv, nil, st, filled, matchHeight)
	applyStateViewOps(sv, ops)
}

func prepareMakerOrderSnapshotStateUpdate(sv StateView, stateKeyFn OrderStateKeyFn, kind MarketKind, indexKey, orderID string, maker *makerOrderSnapshot, tradeQty, tradePrice *big.Int, filled bool, matchHeight uint64) ([]WriteOp, error) {
	if kind != MarketFuture || maker == nil || maker.future == nil {
		return nil, fmt.Errorf("unsupported maker snapshot update")
	}
	stateKey := stateKeyFn(orderID)
	fos := maker.future
	oldHistoryKey := keys.KeyFutureAccountOrderFromState(fos)
	ops := make([]WriteOp, 0, 5)
	oldFilled := new(big.Int)
	if fos.FilledBase != "" {
		oldFilled.SetString(fos.FilledBase, 10)
	}
	newFilled, err := SafeAdd(oldFilled, tradeQty)
	if err != nil {
		return nil, fmt.Errorf("future FilledBase overflow order=%s: %w", orderID, err)
	}
	fos.FilledBase = newFilled.String()
	oldQuote := new(big.Int)
	if fos.FilledQuote != "" {
		oldQuote.SetString(fos.FilledQuote, 10)
	}
	tradeQuote, qerr := QuoteFromBasePrice(tradeQty, tradePrice)
	if qerr != nil {
		return nil, qerr
	}
	newQuote, err := SafeAdd(oldQuote, tradeQuote)
	if err != nil {
		return nil, fmt.Errorf("future FilledQuote overflow order=%s: %w", orderID, err)
	}
	fos.FilledQuote = newQuote.String()
	if filled {
		fos.Status = pb.FutureOrderStatus_FUTURE_ORDER_FILLED
	}
	ops = appendFutureOrderExpiryRefreshOps(sv, ops, fos, filled, matchHeight)
	data, err := proto.Marshal(fos)
	if err != nil {
		return nil, err
	}
	if filled {
		ops = append(ops, WriteOp{Key: stateKey, Del: true})
		if indexKey != "" {
			ops = append(ops, WriteOp{Key: indexKey, Del: true})
		}
		if sid, ok := protocol.SessionIDFromAddress(futureOrderOwner(fos)); ok {
			ops = append(ops, WriteOp{Key: keys.KeySessionOpenFutureOrder(sid, fos.OrderId), Del: true})
		}
	} else {
		ops = append(ops, WriteOp{Key: stateKey, Value: data})
		ops = append(ops, WriteOp{Key: keys.KeyRentOwnerMarker(futureOrderOwner(fos), rent.OwnerMarkerFutureOrder), Value: []byte{1}, Category: "rent_owner_marker"})
		if indexKey != "" {
			ops = append(ops, WriteOp{Key: indexKey, Value: data})
		}
	}
	newHistoryKey := keys.KeyFutureAccountOrderFromState(fos)
	if oldHistoryKey != "" && oldHistoryKey != newHistoryKey {
		ops = append(ops, WriteOp{Key: oldHistoryKey, Del: true})
	}
	if newHistoryKey != "" {
		ops = append(ops, WriteOp{Key: newHistoryKey, Value: data})
	}
	return ops, nil
}

                                                                                    
                                                                                                  
func updateMakerOrderState(sv StateView, stateKeyFn OrderStateKeyFn, kind MarketKind, orderID string, stateData []byte, tradeQty, tradePrice *big.Int, filled bool, matchHeight uint64) error {
	stateKey := stateKeyFn(orderID)

	switch kind {
	case MarketFuture:
		var fos pb.FutureOrderState
		if err := proto.Unmarshal(stateData, &fos); err != nil || fos.OrderId == "" {
			return fmt.Errorf("cannot unmarshal future order state for %s", orderID)
		}
		oldHistoryKey := keys.KeyFutureAccountOrderFromState(&fos)
		oldFilled := new(big.Int)
		if fos.FilledBase != "" {
			oldFilled.SetString(fos.FilledBase, 10)
		}
		newFilled, err := SafeAdd(oldFilled, tradeQty)
		if err != nil {
			return fmt.Errorf("future FilledBase overflow order=%s: %w", orderID, err)
		}
		fos.FilledBase = newFilled.String()
		                                                                                              
		oldQuote := new(big.Int)
		if fos.FilledQuote != "" {
			oldQuote.SetString(fos.FilledQuote, 10)
		}
		tradeQuote, qerr := QuoteFromBasePrice(tradeQty, tradePrice)
		if qerr != nil {
			return qerr
		}
		newQuote, err := SafeAdd(oldQuote, tradeQuote)
		if err != nil {
			return fmt.Errorf("future FilledQuote overflow order=%s: %w", orderID, err)
		}
		fos.FilledQuote = newQuote.String()
		if filled {
			fos.Status = pb.FutureOrderStatus_FUTURE_ORDER_FILLED
		}
		syncFutureOrderExpiryAfterFill(sv, &fos, filled, matchHeight)
		data, err := proto.Marshal(&fos)
		if err != nil {
			return err
		}
		if filled {
			sv.Del(stateKey)
			if sid, ok := protocol.SessionIDFromAddress(futureOrderOwner(&fos)); ok {
				sv.Del(keys.KeySessionOpenFutureOrder(sid, fos.OrderId))
			}
		} else {
			sv.Set(stateKey, data)
			rent.MarkOwnerActivity(sv, futureOrderOwner(&fos), rent.OwnerMarkerFutureOrder)
		}
		                                                                                                   
		                                                            
		newHistoryKey := keys.KeyFutureAccountOrderFromState(&fos)
		if oldHistoryKey != "" && oldHistoryKey != newHistoryKey {
			sv.Del(oldHistoryKey)
		}
		if newHistoryKey != "" {
			sv.Set(newHistoryKey, data)
		}
		return nil
	case MarketSpot:
		                                                                                                                   
		var os pb.OrderState
		if err := proto.Unmarshal(stateData, &os); err != nil || os.OrderId == "" {
			return fmt.Errorf("cannot unmarshal spot order state for %s", orderID)
		}
		oldFilled := new(big.Int)
		if os.FilledBase != "" {
			oldFilled.SetString(os.FilledBase, 10)
		}
		newFilled, err := SafeAdd(oldFilled, tradeQty)
		if err != nil {
			return fmt.Errorf("spot FilledBase overflow order=%s: %w", orderID, err)
		}
		os.FilledBase = newFilled.String()

		                                                              
		                                                                                          
		                                                    

		if filled {
			os.IsFilled = true
			os.Status = pb.OrderStateStatus_ORDER_FILLED
		}
		data, err := proto.Marshal(&os)
		if err != nil {
			return err
		}
		sv.Set(stateKey, data)
		return nil
	default:
		return fmt.Errorf("unknown market kind: %d", kind)
	}
}

                                                                                                                 
                                                                                                                            
                                                                                                 
                                                                                        
func MatchSpotOrder(sv StateView, pair string, takerSide pb.OrderSide, takerQty, takerPrice *big.Int, isMarket bool, maxSlippageBps uint32, takerOwner string) ([]TradeResult, error) {
	return MatchSpotOrderAtHeight(sv, pair, takerSide, takerQty, takerPrice, isMarket, maxSlippageBps, takerOwner, 0)
}

func MatchSpotOrderAtHeight(sv StateView, pair string, takerSide pb.OrderSide, takerQty, takerPrice *big.Int, isMarket bool, maxSlippageBps uint32, takerOwner string, matchHeight uint64) ([]TradeResult, error) {
	return matchOrderFromSV(sv, keys.KeyOrderPriceIndexPrefix, keys.KeyOrderState, pair, takerSide, takerQty, takerPrice, isMarket, 200, MarketSpot, maxSlippageBps, takerOwner, false, matchHeight, 0)
}

                                                                         
func MatchFutureOrder(sv StateView, pair string, takerSide pb.OrderSide, takerQty, takerPrice *big.Int, isMarket bool, maxSlippageBps uint32, takerOwner string) ([]TradeResult, error) {
	return MatchFutureOrderAtHeight(sv, pair, takerSide, takerQty, takerPrice, isMarket, maxSlippageBps, takerOwner, 0)
}

func matchFutureOrderDetailedAtHeight(sv StateView, pair string, takerSide pb.OrderSide, takerQty, takerPrice *big.Int, isMarket bool, maxSlippageBps uint32, takerOwner string, skipSelfTrade bool, matchHeight, liquidationHeight uint64) (futureMatchOutcome, error) {
	return matchOrderFromSVDetailed(sv, keys.KeyFutureOrderPriceIndexPrefix, keys.KeyFutureOrderState, pair, takerSide, takerQty, takerPrice, isMarket, 200, MarketFuture, maxSlippageBps, takerOwner, skipSelfTrade, matchHeight, liquidationHeight)
}

func MatchFutureOrderAtHeight(sv StateView, pair string, takerSide pb.OrderSide, takerQty, takerPrice *big.Int, isMarket bool, maxSlippageBps uint32, takerOwner string, matchHeight uint64) ([]TradeResult, error) {
	out, err := matchFutureOrderDetailedAtHeight(sv, pair, takerSide, takerQty, takerPrice, isMarket, maxSlippageBps, takerOwner, false, matchHeight, 0)
	return out.trades, err
}

                                                                              
                                                                            
                                                                           
                         
func MatchFutureReduceOnlyOrderAtHeight(sv StateView, pair string, takerSide pb.OrderSide, takerQty, takerPrice *big.Int, isMarket bool, maxSlippageBps uint32, takerOwner string, matchHeight uint64) ([]TradeResult, error) {
	return matchOrderFromSV(sv, keys.KeyFutureOrderPriceIndexPrefix, keys.KeyFutureOrderState, pair, takerSide, takerQty, takerPrice, isMarket, 200, MarketFuture, maxSlippageBps, takerOwner, true, matchHeight, 0)
}

                                                       
                                                                                                  
                                                                                                                 
                                                                                                               
func MatchFutureOrderForLiquidation(sv StateView, pair string, takerSide pb.OrderSide, takerQty, takerPrice *big.Int, isMarket bool, maxSlippageBps uint32, liquidatedOwner string) ([]TradeResult, error) {
	return MatchFutureOrderForLiquidationAtHeight(sv, pair, takerSide, takerQty, takerPrice, isMarket, maxSlippageBps, liquidatedOwner, 0)
}

                                                                             
                                                                            
                                                                               
func MatchFutureOrderForLiquidationAtHeight(sv StateView, pair string, takerSide pb.OrderSide, takerQty, takerPrice *big.Int, isMarket bool, maxSlippageBps uint32, liquidatedOwner string, matchHeight uint64) ([]TradeResult, error) {
	return matchOrderFromSV(sv, keys.KeyFutureOrderPriceIndexPrefix, keys.KeyFutureOrderState, pair, takerSide, takerQty, takerPrice, isMarket, 200, MarketFuture, maxSlippageBps, liquidatedOwner, liquidatedOwner != "", matchHeight, matchHeight)
}
