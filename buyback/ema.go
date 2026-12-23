package buyback

import (
	"math"
	"math/big"

	"dex/pb"
)

const (
	SkipDisabled            = "buyback_disabled"
	SkipInvalidConfig       = "invalid_config"
	SkipNotInterval         = "not_buyback_interval"
	SkipNoState             = "missing_buyback_state"
	SkipInvalidRefEMA       = "invalid_ref_ema"
	SkipInsufficientSamples = "insufficient_anchor_samples"
	SkipBelowMinQuote       = "below_min_quote"
	SkipZeroMaxBaseQty      = "zero_max_base_qty"
)

                                                                                                                     
                                                                                                                          
                                                                                      
                                                                                                 
func UpdateSpotRefEMA(state *pb.BuybackState, cfg *pb.BuybackConfig, height uint64, userBlockVWAP, userBlockVolDAI *big.Int) bool {
	if state == nil || cfg == nil || userBlockVWAP == nil || userBlockVWAP.Sign() <= 0 || userBlockVolDAI == nil || userBlockVolDAI.Sign() <= 0 {
		return false
	}
	minVol, err := parseCanonicalPositiveBigInt(cfg.MinAnchorVolDai)
	if err != nil || userBlockVolDAI.Cmp(minVol) < 0 {
		return false
	}
	if cfg.EmaWindowBlocks == 0 || cfg.EmaSampleClampBps == 0 || cfg.EmaSampleClampBps > MaxEmaSampleClampBps {
		return false
	}

	var prevEMA *big.Int
	if state.SpotRefEmaWad != "" {
		if parsed, err := parseCanonicalNonNegBigInt(state.SpotRefEmaWad); err == nil && parsed.Sign() > 0 {
			prevEMA = parsed
		}
	}

	var nextEMA *big.Int
	if prevEMA == nil {
		nextEMA = new(big.Int).Set(userBlockVWAP)
	} else {
		lo := new(big.Int).Mul(prevEMA, big.NewInt(int64(BPS-cfg.EmaSampleClampBps)))
		lo.Quo(lo, bpsBig)
		if lo.Sign() <= 0 {
			lo.Set(bigOne)
		}
		hi := new(big.Int).Mul(prevEMA, big.NewInt(int64(BPS+cfg.EmaSampleClampBps)))
		hi.Quo(hi, bpsBig)
		if hi.Cmp(lo) < 0 {
			hi.Set(lo)
		}

		clamped := new(big.Int).Set(userBlockVWAP)
		if clamped.Cmp(lo) < 0 {
			clamped.Set(lo)
		} else if clamped.Cmp(hi) > 0 {
			clamped.Set(hi)
		}

		n := int64(cfg.EmaWindowBlocks)
		num := new(big.Int).Mul(clamped, big.NewInt(2))
		if n > 1 {
			num.Add(num, new(big.Int).Mul(prevEMA, big.NewInt(n-1)))
		}
		nextEMA = num.Quo(num, big.NewInt(n+1))
		if nextEMA.Sign() <= 0 {
			nextEMA.Set(bigOne)
		}
	}

	state.SpotRefEmaWad = nextEMA.String()
	if state.AnchorSampleCount < math.MaxUint32 {
		state.AnchorSampleCount++
	}
	if height >= state.LastAnchorHeight {
		state.LastAnchorHeight = height
	}
	return true
}

                                                                                      
                                                                                                           
func CheckAnchorReliable(state *pb.BuybackState, cfg *pb.BuybackConfig) (refEMA *big.Int, ok bool, skipReason string) {
	if cfg == nil {
		return nil, false, SkipInvalidConfig
	}
	if !cfg.Enabled {
		return nil, false, SkipDisabled
	}
	if state == nil {
		return nil, false, SkipNoState
	}
	ema, err := parseCanonicalPositiveBigInt(state.SpotRefEmaWad)
	if err != nil {
		return nil, false, SkipInvalidRefEMA
	}
	if cfg.MinAnchorSamples == 0 {
		return nil, false, SkipInvalidConfig
	}
	if state.AnchorSampleCount < cfg.MinAnchorSamples {
		return nil, false, SkipInsufficientSamples
	}
	return ema, true, ""
}
