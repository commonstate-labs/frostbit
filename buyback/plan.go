package buyback

import (
	"math/big"

	"dex/pb"
)

                                                                                 
type BuybackPlan struct {
	ShouldExec bool                                        
	SkipReason string                                                  
	BudgetDAI  *big.Int                                                                           
	RefEMA     *big.Int                                      
	LimitPrice *big.Int                                                                                 
	MaxBaseQty *big.Int                                                                                            
	MaxMakers  uint32                                              
}

                                                                                                                      
func PlanPeriodicBuyback(poolBalDAI *big.Int, cfg *pb.BuybackConfig, state *pb.BuybackState, height uint64) BuybackPlan {
	if cfg == nil {
		return BuybackPlan{SkipReason: SkipInvalidConfig}
	}
	if !cfg.Enabled {
		return BuybackPlan{SkipReason: SkipDisabled}
	}
	if err := ValidateBuybackConfig(cfg); err != nil {
		return BuybackPlan{SkipReason: SkipInvalidConfig}
	}
	if height == 0 || height%cfg.IntervalBlocks != 0 {
		return BuybackPlan{SkipReason: SkipNotInterval}
	}
	refEMA, ok, reason := CheckAnchorReliable(state, cfg)
	if !ok {
		return BuybackPlan{SkipReason: reason}
	}
	minQuote, err := parseCanonicalPositiveBigInt(cfg.MinQuotePerExec)
	if err != nil {
		return BuybackPlan{SkipReason: SkipInvalidConfig}
	}
	maxQuote, err := parseCanonicalPositiveBigInt(cfg.MaxQuotePerExec)
	if err != nil {
		return BuybackPlan{SkipReason: SkipInvalidConfig}
	}
	if poolBalDAI == nil || poolBalDAI.Cmp(minQuote) < 0 {
		return BuybackPlan{SkipReason: SkipBelowMinQuote, RefEMA: refEMA}
	}

	budget := minBig(poolBalDAI, maxQuote)
	limitPrice := new(big.Int).Mul(refEMA, big.NewInt(int64(BPS+cfg.MaxSlippageBps)))
	limitPrice.Quo(limitPrice, bpsBig)
	if limitPrice.Sign() <= 0 {
		return BuybackPlan{SkipReason: SkipInvalidRefEMA, RefEMA: refEMA}
	}
	maxBaseQty := new(big.Int).Mul(budget, PriceScale)
	maxBaseQty.Quo(maxBaseQty, limitPrice)
	if maxBaseQty.Sign() <= 0 {
		return BuybackPlan{
			SkipReason: SkipZeroMaxBaseQty,
			BudgetDAI:  budget,
			RefEMA:     refEMA,
			LimitPrice: limitPrice,
		}
	}

	return BuybackPlan{
		ShouldExec: true,
		BudgetDAI:  budget,
		RefEMA:     refEMA,
		LimitPrice: limitPrice,
		MaxBaseQty: maxBaseQty,
		MaxMakers:  cfg.MaxMakersPerExec,
	}
}
