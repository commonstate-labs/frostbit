package incentive

import (
	"math/big"

	"github.com/shopspring/decimal"
)

                                                                                         
                                                                         
func DecimalSqrt(v decimal.Decimal) decimal.Decimal {
	if v.Sign() <= 0 {
		return decZero
	}
	scaled := v.Shift(ScoreScale * 2).Floor().BigInt()
	if scaled.Sign() <= 0 {
		return decZero
	}
	return decimal.NewFromBigInt(new(big.Int).Sqrt(scaled), -ScoreScale)
}

func powInt(base decimal.Decimal, exp int32) decimal.Decimal {
	res := decOne
	for range exp {
		res = res.Mul(base).Round(ScoreScale)
	}
	return res
}

                                                                                                  
func DecimalPowHalf(v decimal.Decimal, halfExp int32) decimal.Decimal {
	if halfExp == 0 {
		return decOne
	}
	if v.Sign() <= 0 {
		return decZero
	}
	res := powInt(v, halfExp/2)
	if halfExp%2 == 1 {
		res = res.Mul(DecimalSqrt(v)).Round(ScoreScale)
	}
	return res
}

                                                                  
  
                                                                                   
  
                                                                                                     
                                                             
func ScoreOrder(order OrderSnapshot, refPrice decimal.Decimal, cfg MarketConfig) decimal.Decimal {
	return scoreOrder(order, refPrice, cfg, normalizeAddressSet(cfg.ExcludedAddresses))
}

func scoreOrder(order OrderSnapshot, refPrice decimal.Decimal, cfg MarketConfig, excluded map[string]struct{}) decimal.Decimal {
	if refPrice.Sign() <= 0 || order.Price.Sign() <= 0 || order.RemainingBase.Sign() <= 0 || cfg.MaxSpread.Sign() <= 0 {
		return decZero
	}
	owner := NormalizeAddress(order.Owner)
	if owner == "" || isExcluded(owner, excluded) {
		return decZero
	}

	notional := order.Price.Mul(order.RemainingBase)
	scoredNotional := notional
	if cfg.MarketType == MarketPerp {
		margin := effectivePerpMargin(order, notional)
		if margin.Sign() <= 0 {
			return decZero
		}
		if cfg.CapLeverage.Sign() > 0 {
			if capNotional := margin.Mul(cfg.CapLeverage); capNotional.LessThan(scoredNotional) {
				scoredNotional = capNotional
			}
		}
	}
	if cfg.MinOrderNotional.Sign() > 0 && scoredNotional.LessThan(cfg.MinOrderNotional) {
		return decZero
	}

	spread := order.Price.Sub(refPrice).Abs().DivRound(refPrice, ScoreScale)
	if spread.GreaterThanOrEqual(cfg.MaxSpread) {
		return decZero
	}

	exp := cfg.DecayExponent
	if exp <= 0 {
		exp = DefaultDecayExponent
	}
	factor := decOne.Sub(spread.DivRound(cfg.MaxSpread, ScoreScale))
	return scoredNotional.Mul(powInt(factor, exp)).Round(ScoreScale)
}

func effectivePerpMargin(order OrderSnapshot, notional decimal.Decimal) decimal.Decimal {
	if order.FrozenMargin.Sign() > 0 {
		return order.FrozenMargin
	}
	if !order.IsClose && order.Leverage.Sign() > 0 {
		return notional.DivRound(order.Leverage, ScoreScale)
	}
	return decZero
}

                                                                                                          
                                                       
func ScoreSnapshot(snap OrderBookSnapshot, refQuote RefPriceQuote, cfg MarketConfig) (SnapshotResult, error) {
	if err := cfg.Validate(); err != nil {
		return SnapshotResult{}, err
	}
	res := SnapshotResult{
		SnapshotID:  snap.SnapshotID,
		Pair:        snap.Pair,
		MarketType:  snap.MarketType,
		BlockHeight: snap.BlockHeight,
		ObservedAt:  snap.ObservedAt,
		RefPrice:    refQuote.Price,
		UserScores:  make(map[string]UserSnapshotScore),
	}
	if refQuote.Price.Sign() <= 0 {
		res.InvalidReason = "invalid_ref_price"
		return res, nil
	}
	if cfg.MaxRefPriceAge > 0 {
		age := snap.ObservedAt.Sub(refQuote.ObservedAt)
		if age < 0 {
			age = -age
		}
		if age > cfg.MaxRefPriceAge {
			res.InvalidReason = "stale_ref_price"
			return res, nil
		}
	}

	bestBid, hasBid := bestPrice(snap.Bids, true)
	bestAsk, hasAsk := bestPrice(snap.Asks, false)
	res.BestBid, res.BestAsk = bestBid, bestAsk

	if hasBid && hasAsk && bestBid.GreaterThanOrEqual(bestAsk) {
		res.InvalidReason = "crossed_book"
		return res, nil
	}
	if cfg.MaxBookSpread.Sign() > 0 {
		if !hasBid || !hasAsk {
			res.InvalidReason = "one_sided_book"
			return res, nil
		}
		mid := bestBid.Add(bestAsk).DivRound(decTwo, ScoreScale)
		if mid.Sign() <= 0 || bestAsk.Sub(bestBid).DivRound(mid, ScoreScale).GreaterThan(cfg.MaxBookSpread) {
			res.InvalidReason = "book_spread_exceeded"
			return res, nil
		}
	}

	res.Valid = true
	excluded := normalizeAddressSet(cfg.ExcludedAddresses)
	bidScores := aggregateSideScores(snap.Bids, SideBuy, refQuote.Price, cfg, excluded)
	askScores := aggregateSideScores(snap.Asks, SideSell, refQuote.Price, cfg, excluded)

	for owner, bScore := range bidScores {
		aScore, ok := askScores[owner]
		if !ok || bScore.Sign() <= 0 || aScore.Sign() <= 0 {
			continue
		}
		if geo := DecimalSqrt(bScore.Mul(aScore)); geo.Sign() > 0 {
			res.UserScores[owner] = UserSnapshotScore{
				Owner:    owner,
				BidScore: bScore,
				AskScore: aScore,
				Score:    geo,
			}
		}
	}
	return res, nil
}

func bestPrice(orders []OrderSnapshot, isBid bool) (decimal.Decimal, bool) {
	var best decimal.Decimal
	found := false
	for _, o := range orders {
		if o.Price.Sign() <= 0 || o.RemainingBase.Sign() <= 0 {
			continue
		}
		if !found || (isBid && o.Price.GreaterThan(best)) || (!isBid && o.Price.LessThan(best)) {
			best, found = o.Price, true
		}
	}
	return best, found
}

func aggregateSideScores(orders []OrderSnapshot, expected OrderSide, refPrice decimal.Decimal, cfg MarketConfig, excluded map[string]struct{}) map[string]decimal.Decimal {
	out := make(map[string]decimal.Decimal)
	for _, o := range orders {
		if o.Side != "" && o.Side != expected {
			continue
		}
		if s := scoreOrder(o, refPrice, cfg, excluded); s.Sign() > 0 {
			owner := NormalizeAddress(o.Owner)
			out[owner] = out[owner].Add(s)
		}
	}
	return out
}
