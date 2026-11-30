package incentive

import (
	"context"
	"sort"

	"github.com/shopspring/decimal"
)

                                                                                     
func CollectAllTrades(ctx context.Context, src TradeSource, epochID string, market MarketConfig, pageSize int) ([]TradeFill, error) {
	if pageSize <= 0 {
		pageSize = 500
	}
	var all []TradeFill
	cursor := ""
	for {
		page, err := src.ListTrades(ctx, epochID, market, cursor, pageSize)
		if err != nil {
			return nil, err
		}
		all = append(all, page.Trades...)
		if !page.HasMore {
			return all, nil
		}
		if page.NextCursor == "" || page.NextCursor == cursor {
			return nil, ErrStalledCursor
		}
		cursor = page.NextCursor
	}
}

type makerAccumulator struct {
	rawVol     decimal.Decimal
	selfVol    decimal.Decimal
	byTaker    map[string]decimal.Decimal
	fees       map[string]decimal.Decimal
	gasFB      decimal.Decimal
}

                                                                                                       
                                                                                         
func CleanMakerTrades(trades []TradeFill, cfg WashTradeConfig) map[string]MakerTradeStats {
	excluded := normalizeAddressSet(cfg.ExcludedAddresses)
	seenIDs := make(map[string]struct{}, len(trades))
	accs := make(map[string]*makerAccumulator)

	for _, t := range trades {
		if t.TradeID != "" {
			if _, dup := seenIDs[t.TradeID]; dup {
				continue
			}
			seenIDs[t.TradeID] = struct{}{}
		}
		maker := NormalizeAddress(t.MakerAddress)
		if maker == "" || isExcluded(maker, excluded) {
			continue
		}
		notional := t.Notional
		if notional.Sign() <= 0 {
			notional = t.Price.Mul(t.BaseAmount)
		}
		if notional.Sign() <= 0 {
			continue
		}

		acc := accs[maker]
		if acc == nil {
			acc = &makerAccumulator{
				byTaker: make(map[string]decimal.Decimal),
				fees:    make(map[string]decimal.Decimal),
			}
			accs[maker] = acc
		}

		taker := NormalizeAddress(t.TakerAddress)
		if t.IsLiquidation {
			if cfg.ExcludeLiquidations {
				continue
			}
			taker = LiquidationTakerID
		} else {
			if taker == "" {
				continue
			}
			if maker == taker {
				acc.selfVol = acc.selfVol.Add(notional)
				continue
			}
		}

		acc.rawVol = acc.rawVol.Add(notional)
		acc.byTaker[taker] = acc.byTaker[taker].Add(notional)
		if t.MakerFee.Sign() > 0 && t.FeeToken != "" {
			acc.fees[t.FeeToken] = acc.fees[t.FeeToken].Add(t.MakerFee)
		}
		if t.MakerGasFB.Sign() > 0 {
			acc.gasFB = acc.gasFB.Add(t.MakerGasFB)
		}
	}

	out := make(map[string]MakerTradeStats, len(accs))
	for owner, acc := range accs {
		stats := MakerTradeStats{
			Owner:             owner,
			ValidVolume:       acc.rawVol,
			RawVolume:         acc.rawVol,
			SelfTradeVolume:   acc.selfVol,
			UniqueTakers:      len(acc.byTaker),
			EligibleMakerFees: make(map[string]decimal.Decimal, len(acc.fees)),
			EligibleGasFB:     acc.gasFB,
		}
		if acc.rawVol.Sign() > 0 && cfg.Concentration.Enabled && acc.rawVol.GreaterThanOrEqual(cfg.Concentration.MinVolumeForCheck) {
			applyConcentrationPolicy(&stats, acc, cfg.Concentration)
		} else {
			for tok, fee := range acc.fees {
				stats.EligibleMakerFees[tok] = fee
			}
		}
		out[owner] = stats
	}
	return out
}

func applyConcentrationPolicy(stats *MakerTradeStats, acc *makerAccumulator, cc ConcentrationConfig) {
	action := cc.Action
	if action == "" {
		action = ConcentrationCap
	}

	violatesMinTakers := cc.MinUniqueTakers > 0 && len(acc.byTaker) < cc.MinUniqueTakers
	validVol := acc.rawVol
	violatesShare := false

	if cc.MaxTopTakerShare.Sign() > 0 && cc.MaxTopTakerShare.LessThan(decOne) {
		capped := capCounterpartyVolumes(acc.byTaker, cc.MaxTopTakerShare)
		if capped.LessThan(acc.rawVol) {
			violatesShare = true
			validVol = capped
		}
	}

	if violatesMinTakers {
		validVol = decZero
	}
	if (violatesMinTakers || violatesShare) && action == ConcentrationDisqualify {
		stats.Disqualified = true
		validVol = decZero
	}

	stats.ValidVolume = validVol
	stats.CappedVolume = acc.rawVol.Sub(validVol)

	if validVol.Sign() <= 0 {
		stats.EligibleGasFB = decZero
		return
	}
	if validVol.Equal(acc.rawVol) {
		for tok, fee := range acc.fees {
			stats.EligibleMakerFees[tok] = fee
		}
		return
	}
	ratio := validVol.DivRound(acc.rawVol, ScoreScale)
	for tok, fee := range acc.fees {
		stats.EligibleMakerFees[tok] = fee.Mul(ratio).Round(ScoreScale)
	}
	stats.EligibleGasFB = acc.gasFB.Mul(ratio).Round(ScoreScale)
}

                                                                                            
                                           
func capCounterpartyVolumes(byTaker map[string]decimal.Decimal, maxShare decimal.Decimal) decimal.Decimal {
	k := len(byTaker)
	if k == 0 {
		return decZero
	}
	vols := make([]decimal.Decimal, 0, k)
	total := decZero
	for _, v := range byTaker {
		if v.Sign() > 0 {
			vols = append(vols, v)
			total = total.Add(v)
		}
	}
	k = len(vols)
	if k == 0 {
		return decZero
	}
	sort.Slice(vols, func(i, j int) bool { return vols[i].GreaterThan(vols[j]) })

	if vols[0].DivRound(total, ScoreScale).LessThanOrEqual(maxShare) {
		return total
	}
	                                                                                                  
	if decimal.NewFromInt(int64(k)).Mul(maxShare).LessThan(decOne) {
		return decZero
	}

	                                                        
	suffix := make([]decimal.Decimal, k+1)
	for i := k - 1; i >= 0; i-- {
		suffix[i] = suffix[i+1].Add(vols[i])
	}
	for c := 1; c <= k; c++ {
		cDec := decimal.NewFromInt(int64(c))
		denom := decOne.Sub(cDec.Mul(maxShare))
		if denom.Sign() <= 0 {
			return decZero
		}
		tail := suffix[c]
		capEach := tail.Mul(maxShare).DivRound(denom, ScoreScale)
		if c == k || vols[c].LessThanOrEqual(capEach) {
			return tail.Add(cDec.Mul(capEach)).Round(ScoreScale)
		}
	}
	return decZero
}
