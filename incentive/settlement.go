package incentive

import (
	"fmt"
	"math/big"
	"sort"

	"github.com/shopspring/decimal"
)

func (c SettlementConfig) validateAndDefaults() (SettlementConfig, error) {
	out := c
	if out.TotalPoolRaw == nil || out.TotalPoolRaw.Sign() < 0 {
		return out, fmt.Errorf("%w: total pool must be non-negative", ErrInvalidSettlement)
	}
	if out.RewardDecimals <= 0 {
		out.RewardDecimals = DefaultRewardDecimals
	}
	if out.Mode == "" {
		out.Mode = ModeLinearSplit
	}
	if out.UnallocatedPolicy == "" {
		out.UnallocatedPolicy = UnallocatedReturnToTreasury
	}
	if out.RemainderPolicy == "" {
		out.RemainderPolicy = RemainderKeepInTreasury
	}
	if out.MinMakerVolume.Sign() < 0 {
		return out, fmt.Errorf("%w: negative min maker volume", ErrInvalidSettlement)
	}

	switch out.Mode {
	case ModeLinearSplit:
		if out.BookPoolRatio.Sign() < 0 || out.VolumePoolRatio.Sign() < 0 || !out.BookPoolRatio.Add(out.VolumePoolRatio).Equal(decOne) {
			return out, fmt.Errorf("%w: linear split ratios must be >= 0 and sum to 1", ErrInvalidSettlement)
		}
	case ModeProductBoost:
		if out.BookHalfExp == 0 && out.VolumeHalfExp == 0 {
			out.BookHalfExp, out.VolumeHalfExp = 2, 2
		}
		if out.BookHalfExp < 0 || out.BookHalfExp > MaxHalfExponent || out.VolumeHalfExp < 0 || out.VolumeHalfExp > MaxHalfExponent {
			return out, fmt.Errorf("%w: half exponents out of range", ErrInvalidSettlement)
		}
	default:
		return out, fmt.Errorf("%w: unknown mode %q", ErrInvalidSettlement, out.Mode)
	}
	if out.Rebate.MakerFeeRebateRate.Sign() < 0 || out.Rebate.MakerFeeRebateRate.GreaterThan(decOne) ||
		out.Rebate.GasRebateRate.Sign() < 0 || out.Rebate.GasRebateRate.GreaterThan(decOne) {
		return out, fmt.Errorf("%w: rebate rate must be in [0, 1]", ErrInvalidSettlement)
	}
	return out, nil
}

                                                                                  
                                                                                                                    
func SettleEpoch(
	epochID string,
	bookScores map[string]decimal.Decimal,
	cleanedTrades map[string]MakerTradeStats,
	cfg SettlementConfig,
) (EpochSettlement, error) {
	cfg, err := cfg.validateAndDefaults()
	if err != nil {
		return EpochSettlement{}, err
	}

	normBooks := make(map[string]decimal.Decimal, len(bookScores))
	allOwners := make(map[string]struct{}, len(bookScores)+len(cleanedTrades))
	for addr, s := range bookScores {
		if u := NormalizeAddress(addr); u != "" {
			if s.Sign() > 0 {
				normBooks[u] = normBooks[u].Add(s)
				allOwners[u] = struct{}{}
			}
		}
	}
	normTrades := make(map[string]MakerTradeStats, len(cleanedTrades))
	for addr, st := range cleanedTrades {
		if u := NormalizeAddress(addr); u != "" {
			st.Owner = u
			normTrades[u] = st
			allOwners[u] = struct{}{}
		}
	}

	eligVol := make(map[string]decimal.Decimal, len(normTrades))
	for u, st := range normTrades {
		if st.Disqualified || st.ValidVolume.Sign() <= 0 || st.ValidVolume.LessThan(cfg.MinMakerVolume) {
			continue
		}
		eligVol[u] = st.ValidVolume
	}

	bookPayouts := make(map[string]*big.Int)
	volPayouts := make(map[string]*big.Int)
	distributed := new(big.Int)
	unallocated := new(big.Int)
	dust := new(big.Int)

	switch cfg.Mode {
	case ModeLinearSplit:
		bookPool := mulRatioFloor(cfg.TotalPoolRaw, cfg.BookPoolRatio)
		volPool := new(big.Int).Sub(cfg.TotalPoolRaw, bookPool)

		if cfg.UnallocatedPolicy == UnallocatedRollToOtherPool {
			hasBook, hasVol := len(normBooks) > 0, len(eligVol) > 0
			if !hasBook && hasVol {
				volPool.Add(volPool, bookPool)
				bookPool.SetInt64(0)
			} else if hasBook && !hasVol {
				bookPool.Add(bookPool, volPool)
				volPool.SetInt64(0)
			}
		}

		bp, bd, bu, br := allocatePool(bookPool, normBooks, cfg.RemainderPolicy)
		vp, vd, vu, vr := allocatePool(volPool, eligVol, cfg.RemainderPolicy)
		bookPayouts, volPayouts = bp, vp
		distributed.Add(bd, vd)
		unallocated.Add(bu, vu)
		dust.Add(br, vr)

	case ModeProductBoost:
		weights := make(map[string]decimal.Decimal, len(allOwners))
		for u := range allOwners {
			b, v := normBooks[u], eligVol[u]
			if (cfg.BookHalfExp > 0 && b.Sign() <= 0) || (cfg.VolumeHalfExp > 0 && v.Sign() <= 0) {
				continue
			}
			w := DecimalPowHalf(b, cfg.BookHalfExp).Mul(DecimalPowHalf(v, cfg.VolumeHalfExp)).Round(ScoreScale)
			if w.Sign() > 0 {
				weights[u] = w
			}
		}
		bp, bd, bu, br := allocatePool(cfg.TotalPoolRaw, weights, cfg.RemainderPolicy)
		bookPayouts = bp
		distributed, unallocated, dust = bd, bu, br
	}

	feeRebates, gasRebates, totalGasRaw := computeRebates(normTrades, cfg)

	owners := make([]string, 0, len(allOwners))
	for u := range allOwners {
		owners = append(owners, u)
	}
	sort.Strings(owners)

	users := make([]UserSettlement, 0, len(owners))
	for _, u := range owners {
		bp := zeroOrClone(bookPayouts[u])
		vp := zeroOrClone(volPayouts[u])
		tot := new(big.Int).Add(bp, vp)
		gr := zeroOrClone(gasRebates[u])
		fr := feeRebates[u]
		if tot.Sign() == 0 && gr.Sign() == 0 && len(fr) == 0 && normBooks[u].Sign() == 0 && normTrades[u].ValidVolume.Sign() == 0 {
			continue
		}
		users = append(users, UserSettlement{
			Owner:           u,
			BookScore:       normBooks[u],
			MakerVolume:     normTrades[u].ValidVolume,
			BookPayoutRaw:   bp,
			VolumePayoutRaw: vp,
			TotalPayoutRaw:  tot,
			FeeRebates:      fr,
			GasRebateRaw:    gr,
		})
	}

	return EpochSettlement{
		EpochID:           epochID,
		Mode:              cfg.Mode,
		TotalPoolRaw:      new(big.Int).Set(cfg.TotalPoolRaw),
		DistributedRaw:    distributed,
		UnallocatedRaw:    unallocated,
		DustRemainderRaw:  dust,
		TotalGasRebateRaw: totalGasRaw,
		Users:             users,
	}, nil
}

func mulRatioFloor(pool *big.Int, ratio decimal.Decimal) *big.Int {
	if pool.Sign() <= 0 || ratio.Sign() <= 0 {
		return new(big.Int)
	}
	return decimal.NewFromBigInt(pool, 0).Mul(ratio).Floor().BigInt()
}

func decimalToRawFloor(v decimal.Decimal, decimals int32) *big.Int {
	if v.Sign() <= 0 {
		return new(big.Int)
	}
	return v.Shift(decimals).Floor().BigInt()
}

func zeroOrClone(v *big.Int) *big.Int {
	if v == nil {
		return new(big.Int)
	}
	return new(big.Int).Set(v)
}

func allocatePool(pool *big.Int, weights map[string]decimal.Decimal, policy RemainderPolicy) (map[string]*big.Int, *big.Int, *big.Int, *big.Int) {
	payouts := make(map[string]*big.Int)
	if pool == nil || pool.Sign() <= 0 {
		return payouts, new(big.Int), new(big.Int), new(big.Int)
	}

	type entry struct {
		owner string
		wDec  decimal.Decimal
		wInt  *big.Int
		rem   *big.Int
	}
	entries := make([]entry, 0, len(weights))
	minExp := -ScoreScale
	for u, w := range weights {
		if w.Sign() <= 0 {
			continue
		}
		if w.Exponent() < minExp {
			minExp = w.Exponent()
		}
		entries = append(entries, entry{owner: u, wDec: w})
	}
	if len(entries) == 0 {
		return payouts, new(big.Int), new(big.Int).Set(pool), new(big.Int)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].owner < entries[j].owner })

	shift := -minExp
	totalW := new(big.Int)
	for i := range entries {
		entries[i].wInt = entries[i].wDec.Shift(shift).Floor().BigInt()
		totalW.Add(totalW, entries[i].wInt)
	}
	if totalW.Sign() <= 0 {
		return payouts, new(big.Int), new(big.Int).Set(pool), new(big.Int)
	}

	distributed := new(big.Int)
	for i := range entries {
		num := new(big.Int).Mul(pool, entries[i].wInt)
		q, rem := new(big.Int).QuoRem(num, totalW, new(big.Int))
		payouts[entries[i].owner] = q
		entries[i].rem = rem
		distributed.Add(distributed, q)
	}

	remainder := new(big.Int).Sub(pool, distributed)
	if policy == RemainderLargestRemainder && remainder.Sign() > 0 {
		sort.Slice(entries, func(i, j int) bool {
			if cmp := entries[i].rem.Cmp(entries[j].rem); cmp != 0 {
				return cmp > 0
			}
			return entries[i].owner < entries[j].owner
		})
		one := big.NewInt(1)
		n := int(remainder.Int64())                                                    
		for i := 0; i < n && i < len(entries); i++ {
			payouts[entries[i].owner].Add(payouts[entries[i].owner], one)
			distributed.Add(distributed, one)
			remainder.Sub(remainder, one)
		}
	}
	return payouts, distributed, new(big.Int), remainder
}

func computeRebates(trades map[string]MakerTradeStats, cfg SettlementConfig) (map[string]map[string]decimal.Decimal, map[string]*big.Int, *big.Int) {
	feeRebates := make(map[string]map[string]decimal.Decimal)
	rawGasByUser := make(map[string]*big.Int)
	totalGas := new(big.Int)

	for owner, st := range trades {
		if st.Disqualified {
			continue
		}
		if cfg.Rebate.MakerFeeRebateRate.Sign() > 0 && len(st.EligibleMakerFees) > 0 {
			m := make(map[string]decimal.Decimal, len(st.EligibleMakerFees))
			for tok, fee := range st.EligibleMakerFees {
				r := fee.Mul(cfg.Rebate.MakerFeeRebateRate).Round(ScoreScale)
				if capTok, ok := cfg.Rebate.MaxFeeRebatePerUser[tok]; ok && capTok.Sign() > 0 && r.GreaterThan(capTok) {
					r = capTok
				}
				if r.Sign() > 0 {
					m[tok] = r
				}
			}
			if len(m) > 0 {
				feeRebates[owner] = m
			}
		}
		if cfg.Rebate.GasRebateRate.Sign() > 0 && st.EligibleGasFB.Sign() > 0 {
			gFB := st.EligibleGasFB.Mul(cfg.Rebate.GasRebateRate)
			if cfg.Rebate.MaxGasRebateFBPerUser.Sign() > 0 && gFB.GreaterThan(cfg.Rebate.MaxGasRebateFBPerUser) {
				gFB = cfg.Rebate.MaxGasRebateFBPerUser
			}
			if raw := decimalToRawFloor(gFB, cfg.RewardDecimals); raw.Sign() > 0 {
				rawGasByUser[owner] = raw
				totalGas.Add(totalGas, raw)
			}
		}
	}

	if cfg.Rebate.MaxTotalGasRebateFB.Sign() > 0 {
		capTotal := decimalToRawFloor(cfg.Rebate.MaxTotalGasRebateFB, cfg.RewardDecimals)
		if totalGas.Cmp(capTotal) > 0 {
			weights := make(map[string]decimal.Decimal, len(rawGasByUser))
			for u, g := range rawGasByUser {
				weights[u] = decimal.NewFromBigInt(g, 0)
			}
			rawGasByUser, totalGas, _, _ = allocatePool(capTotal, weights, RemainderKeepInTreasury)
		}
	}
	return feeRebates, rawGasByUser, totalGas
}
