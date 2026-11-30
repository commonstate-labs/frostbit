package incentive

import (
	"fmt"
	"math/big"
	"math/rand"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func assertConservation(t *testing.T, st EpochSettlement) {
	t.Helper()
	sumUsers := new(big.Int)
	for _, u := range st.Users {
		require.GreaterOrEqual(t, u.TotalPayoutRaw.Sign(), 0)
		require.Equal(t, 0, new(big.Int).Add(u.BookPayoutRaw, u.VolumePayoutRaw).Cmp(u.TotalPayoutRaw))
		sumUsers.Add(sumUsers, u.TotalPayoutRaw)
	}
	require.Equal(t, 0, sumUsers.Cmp(st.DistributedRaw), "sum(users)=%s distributed=%s", sumUsers, st.DistributedRaw)
	require.LessOrEqual(t, st.DistributedRaw.Cmp(st.TotalPoolRaw), 0)
	check := new(big.Int).Add(st.DistributedRaw, st.UnallocatedRaw)
	check.Add(check, st.DustRemainderRaw)
	require.Equal(t, 0, check.Cmp(st.TotalPoolRaw), "dist+unalloc+dust=%s pool=%s", check, st.TotalPoolRaw)
}

func requireBigEq(t *testing.T, want int64, got *big.Int) {
	t.Helper()
	require.Equal(t, 0, big.NewInt(want).Cmp(got), "want=%d got=%s", want, got)
}

func TestSettleEpochLinearAndProductModes(t *testing.T) {
	books := map[string]decimal.Decimal{
		"0xalice": d("750"),
		"0xbob":   d("250"),
		"0xwall":  d("10000"),                               
	}
	trades := map[string]MakerTradeStats{
		"0xalice": {
			Owner:             "0xalice",
			ValidVolume:       d("300"),
			EligibleMakerFees: map[string]decimal.Decimal{"ETH.USDT": d("1.0")},
			EligibleGasFB:     d("0.5"),
		},
		"0xbob": {
			Owner:         "0xbob",
			ValidVolume:   d("100"),
			EligibleGasFB: d("0.5"),
		},
	}

	                                          
	pool := big.NewInt(1_000_000_000)         
	linCfg := SettlementConfig{
		Mode:            ModeLinearSplit,
		TotalPoolRaw:    pool,
		BookPoolRatio:   d("0.8"),
		VolumePoolRatio: d("0.2"),
		RemainderPolicy: RemainderKeepInTreasury,
		Rebate: RebateConfig{
			MakerFeeRebateRate:  d("1"),
			GasRebateRate:       d("1"),
			MaxTotalGasRebateFB: d("0.6"),                                                 
		},
	}
	resLin, err := SettleEpoch("ep-1", books, trades, linCfg)
	require.NoError(t, err)
	assertConservation(t, resLin)
	requireBigEq(t, 60_000_000, resLin.TotalGasRebateRaw)
	require.Equal(t, "0xalice", resLin.Users[0].Owner)
	require.Equal(t, "0xbob", resLin.Users[1].Owner)
	require.Equal(t, "0xwall", resLin.Users[2].Owner)
	requireBigEq(t, 150_000_000, resLin.Users[0].VolumePayoutRaw)               
	requireBigEq(t, 50_000_000, resLin.Users[1].VolumePayoutRaw)                
	requireBigEq(t, 0, resLin.Users[2].VolumePayoutRaw)

	                                                            
	prodCfg := SettlementConfig{
		Mode:            ModeProductBoost,
		TotalPoolRaw:    pool,
		BookHalfExp:     2,
		VolumeHalfExp:   2,
		RemainderPolicy: RemainderLargestRemainder,
	}
	resProd, err := SettleEpoch("ep-1", books, trades, prodCfg)
	require.NoError(t, err)
	assertConservation(t, resProd)
	requireBigEq(t, 0, resProd.DustRemainderRaw)
	                                                                                
	requireBigEq(t, 900_000_000, resProd.Users[0].TotalPayoutRaw)
	requireBigEq(t, 100_000_000, resProd.Users[1].TotalPayoutRaw)
	requireBigEq(t, 0, resProd.Users[2].TotalPayoutRaw)
}

func TestSettleEpochUnallocatedAndTinyPoolConservation(t *testing.T) {
	                                                                                     
	books := map[string]decimal.Decimal{"0xa": d("1"), "0xb": d("1e9")}
	cfg := SettlementConfig{
		Mode:              ModeLinearSplit,
		TotalPoolRaw:      big.NewInt(7),                                             
		BookPoolRatio:     d("0.8"),
		VolumePoolRatio:   d("0.2"),
		UnallocatedPolicy: UnallocatedReturnToTreasury,
		RemainderPolicy:   RemainderKeepInTreasury,
	}
	res, err := SettleEpoch("ep-tiny", books, nil, cfg)
	require.NoError(t, err)
	assertConservation(t, res)
	requireBigEq(t, 2, res.UnallocatedRaw)                      

	cfg.UnallocatedPolicy = UnallocatedRollToOtherPool
	cfg.RemainderPolicy = RemainderLargestRemainder
	resRoll, err := SettleEpoch("ep-roll", books, nil, cfg)
	require.NoError(t, err)
	assertConservation(t, resRoll)
	requireBigEq(t, 0, resRoll.UnallocatedRaw)
	requireBigEq(t, 7, resRoll.DistributedRaw)

	                                                                                            
	ten := make(map[string]decimal.Decimal, 10)
	for i := range 10 {
		ten[fmt.Sprintf("0x%02d", i)] = d("1")
	}
	resTen, err := SettleEpoch("ep-ten", ten, nil, SettlementConfig{
		Mode:            ModeLinearSplit,
		TotalPoolRaw:    big.NewInt(7),
		BookPoolRatio:   d("1"),
		VolumePoolRatio: d("0"),
		RemainderPolicy: RemainderLargestRemainder,
	})
	require.NoError(t, err)
	assertConservation(t, resTen)
	requireBigEq(t, 7, resTen.DistributedRaw)
	for i := range 7 {
		requireBigEq(t, 1, resTen.Users[i].TotalPayoutRaw)
	}
	for i := 7; i < 10; i++ {
		requireBigEq(t, 0, resTen.Users[i].TotalPayoutRaw)
	}
}

func TestSettleEpochDeterminismAndScale(t *testing.T) {
	                                                       
	rng := rand.New(rand.NewSource(42))
	baseBooks := make(map[string]decimal.Decimal, 50)
	baseTrades := make(map[string]MakerTradeStats, 50)
	for i := range 50 {
		owner := fmt.Sprintf("0x%04x", i)
		baseBooks[owner] = decimal.NewFromInt(int64(rng.Intn(10000) + 1))
		baseTrades[owner] = MakerTradeStats{Owner: owner, ValidVolume: decimal.NewFromInt(int64(rng.Intn(5000) + 1))}
	}
	cfg := SettlementConfig{
		Mode:            ModeProductBoost,
		TotalPoolRaw:    big.NewInt(987_654_321),
		BookHalfExp:     1,
		VolumeHalfExp:   1,
		RemainderPolicy: RemainderLargestRemainder,
	}
	first, err := SettleEpoch("ep-det", baseBooks, baseTrades, cfg)
	require.NoError(t, err)
	assertConservation(t, first)

	for range 100 {
		got, err := SettleEpoch("ep-det", baseBooks, baseTrades, cfg)
		require.NoError(t, err)
		require.Equal(t, len(first.Users), len(got.Users))
		for i := range first.Users {
			require.Equal(t, first.Users[i].Owner, got.Users[i].Owner)
			require.Equal(t, 0, first.Users[i].TotalPayoutRaw.Cmp(got.Users[i].TotalPayoutRaw))
		}
	}

	                                             
	const U, O, M = 1000, 1000, 50000
	snap := OrderBookSnapshot{SnapshotID: "scale-1", Pair: "BTC_ETH.USDT", MarketType: MarketSpot}
	for i := range O {
		owner := fmt.Sprintf("0x%04x", i%U)
		snap.Bids = append(snap.Bids, OrderSnapshot{Owner: owner, Side: SideBuy, Price: d("99.9"), RemainingBase: d("1")})
		snap.Asks = append(snap.Asks, OrderSnapshot{Owner: owner, Side: SideSell, Price: d("100.1"), RemainingBase: d("1")})
	}
	mCfg := MarketConfig{Pair: "BTC_ETH.USDT", MarketType: MarketSpot, MaxSpread: d("0.01"), DecayExponent: 2}
	snapRes, err := ScoreSnapshot(snap, RefPriceQuote{Pair: mCfg.Pair, Price: d("100")}, mCfg)
	require.NoError(t, err)
	require.Len(t, snapRes.UserScores, U)

	fills := make([]TradeFill, M)
	for i := range M {
		fills[i] = TradeFill{
			TradeID:      fmt.Sprintf("tr-%d", i),
			MakerAddress: fmt.Sprintf("0x%04x", i%U),
			TakerAddress: fmt.Sprintf("0xt%04x", i%20),
			Notional:     d("10"),
		}
	}
	cleaned := CleanMakerTrades(fills, WashTradeConfig{
		Concentration: ConcentrationConfig{Enabled: true, MinUniqueTakers: 2, MaxTopTakerShare: d("0.5"), Action: ConcentrationCap},
	})
	bookTotals := make(map[string]decimal.Decimal, U)
	for u, us := range snapRes.UserScores {
		bookTotals[u] = us.Score
	}
	scaleSettle, err := SettleEpoch("ep-scale", bookTotals, cleaned, SettlementConfig{
		Mode:            ModeLinearSplit,
		TotalPoolRaw:    big.NewInt(100_000_000_000),
		BookPoolRatio:   d("0.8"),
		VolumePoolRatio: d("0.2"),
		RemainderPolicy: RemainderLargestRemainder,
	})
	require.NoError(t, err)
	assertConservation(t, scaleSettle)
	require.Len(t, scaleSettle.Users, U)
}
