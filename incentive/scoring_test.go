package incentive

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func TestScoreOrderSpreadAndExponents(t *testing.T) {
	ref := d("1000")
	baseCfg := MarketConfig{
		Pair:             "BTC_ETH.USDT",
		MarketType:       MarketSpot,
		MaxSpread:        d("0.005"),        
		MinOrderNotional: d("50"),
	}

	cases := []struct {
		name  string
		price string
		qty   string
		exp   int32
		want  string
	}{
		{"zero_spread_full_score", "1000", "1", 2, "1000"},
		{"half_spread_p1", "997.5", "1", 1, "498.75"},
		{"half_spread_p2", "997.5", "1", 2, "249.375"},
		{"half_spread_p3", "997.5", "1", 3, "124.6875"},
		{"tight_1000u_at_5bps", "999.5", "1.000500250125062531", 2, "810"},
		{"wide_10000u_at_40bps", "996", "10.040160642570281124", 2, "400"},
		{"at_exact_max_spread_zero", "995", "10", 2, "0"},
		{"beyond_max_spread_zero_no_neg_square", "980", "10", 2, "0"},
		{"way_beyond_2x_max_spread_zero", "900", "10", 2, "0"},
		{"bid_above_ref_capped_by_abs_spread", "1002.5", "1", 2, "250.625"},
		{"bid_far_above_ref_zero", "1010", "1", 2, "0"},
		{"below_min_notional_zero", "1000", "0.049", 2, "0"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := baseCfg
			cfg.DecayExponent = tc.exp
			got := ScoreOrder(OrderSnapshot{
				Owner:         "0xAlice",
				Price:         d(tc.price),
				RemainingBase: d(tc.qty),
			}, ref, cfg)
			require.True(t, got.Sub(d(tc.want)).Abs().LessThan(d("0.0001")), "got=%s want=%s", got, tc.want)
		})
	}
}

func TestScoreOrderPerpLeverageCap(t *testing.T) {
	ref := d("100")
	cfg := MarketConfig{
		Pair:             "ETH_ETH.USDT",
		MarketType:       MarketPerp,
		MaxSpread:        d("0.01"),
		DecayExponent:    2,
		MinOrderNotional: d("100"),
		CapLeverage:      d("10"),
	}

	                                                                                    
	highLev := ScoreOrder(OrderSnapshot{
		Owner: "0xmm", Price: d("100"), RemainingBase: d("50"), FrozenMargin: d("100"), Leverage: d("50"),
	}, ref, cfg)
	require.True(t, highLev.Equal(d("1000")), "got=%s", highLev)

	                                                                                         
	lowLev := ScoreOrder(OrderSnapshot{
		Owner: "0xmm", Price: d("100"), RemainingBase: d("5"), FrozenMargin: d("100"), Leverage: d("5"),
	}, ref, cfg)
	require.True(t, lowLev.Equal(d("500")), "got=%s", lowLev)

	                                                                             
	derived := ScoreOrder(OrderSnapshot{
		Owner: "0xmm", Price: d("100"), RemainingBase: d("50"), Leverage: d("50"),
	}, ref, cfg)
	require.True(t, derived.Equal(d("1000")), "got=%s", derived)

	                                                                                              
	belowMinAfterCap := ScoreOrder(OrderSnapshot{
		Owner: "0xmm", Price: d("100"), RemainingBase: d("2"), FrozenMargin: d("5"), Leverage: d("40"),
	}, ref, cfg)
	require.True(t, belowMinAfterCap.IsZero(), "got=%s", belowMinAfterCap)

	                                                             
	closeOrder := ScoreOrder(OrderSnapshot{
		Owner: "0xmm", Price: d("100"), RemainingBase: d("10"), Leverage: d("10"), IsClose: true,
	}, ref, cfg)
	require.True(t, closeOrder.IsZero())
}

func TestScoreSnapshotBilateralAndGuards(t *testing.T) {
	now := time.Unix(1700000000, 0)
	cfg := MarketConfig{
		Pair:              "FB_ETH.USDT",
		MarketType:        MarketSpot,
		MaxSpread:         d("0.01"),
		DecayExponent:     2,
		MaxBookSpread:     d("0.02"),
		MaxRefPriceAge:    10 * time.Second,
		ExcludedAddresses: map[string]struct{}{"0xOfFiCiAl": {}},
	}

	                                                                                           
	                                                                                                             
	snap := OrderBookSnapshot{
		SnapshotID: "snap-1",
		Pair:       cfg.Pair,
		MarketType: MarketSpot,
		ObservedAt: now,
		Bids: []OrderSnapshot{
			{Owner: "0xOFFICIAL", Side: SideBuy, Price: d("99.9"), RemainingBase: d("100")},
			{Owner: "0xBalanced", Side: SideBuy, Price: d("99.5"), RemainingBase: d("20.10050251256281407")},                                     
			{Owner: "0xImbal", Side: SideBuy, Price: d("99.5"), RemainingBase: d("402.010050251256281407")},                                        
			{Owner: "0xOneSide", Side: SideBuy, Price: d("99.5"), RemainingBase: d("1000")},
		},
		Asks: []OrderSnapshot{
			{Owner: "0xofficial", Side: SideSell, Price: d("100.1"), RemainingBase: d("100")},
			{Owner: "0xbalanced", Side: SideSell, Price: d("100.5"), RemainingBase: d("19.900497512437810945")},                                     
			{Owner: "0ximbal", Side: SideSell, Price: d("100.5"), RemainingBase: d("0.039800995024875622")},                                     
		},
	}
	quote := RefPriceQuote{Pair: cfg.Pair, Price: d("100"), ObservedAt: now.Add(-5 * time.Second)}

	res, err := ScoreSnapshot(snap, quote, cfg)
	require.NoError(t, err)
	require.True(t, res.Valid)
	require.NotContains(t, res.UserScores, "0xofficial")
	require.NotContains(t, res.UserScores, "0xoneside")
	require.True(t, res.UserScores["0xbalanced"].Score.Sub(d("500")).Abs().LessThan(d("0.0001")), "got=%s", res.UserScores["0xbalanced"].Score)
	require.True(t, res.UserScores["0ximbal"].Score.Sub(d("100")).Abs().LessThan(d("0.0001")), "got=%s", res.UserScores["0ximbal"].Score)

	                                              
	staleRes, err := ScoreSnapshot(snap, RefPriceQuote{Pair: cfg.Pair, Price: d("100"), ObservedAt: now.Add(-11 * time.Second)}, cfg)
	require.NoError(t, err)
	require.False(t, staleRes.Valid)
	require.Equal(t, "stale_ref_price", staleRes.InvalidReason)
	require.Empty(t, staleRes.UserScores)

	                                     
	crossed := snap
	crossed.Bids = []OrderSnapshot{{Owner: "0xa", Price: d("101"), RemainingBase: d("1")}}
	crossed.Asks = []OrderSnapshot{{Owner: "0xa", Price: d("100"), RemainingBase: d("1")}}
	crossedRes, err := ScoreSnapshot(crossed, quote, cfg)
	require.NoError(t, err)
	require.False(t, crossedRes.Valid)
	require.Equal(t, "crossed_book", crossedRes.InvalidReason)

	                                                 
	wide := snap
	wide.Bids = []OrderSnapshot{{Owner: "0xa", Price: d("98.995"), RemainingBase: d("10")}}
	wide.Asks = []OrderSnapshot{{Owner: "0xa", Price: d("101.005"), RemainingBase: d("10")}}                               
	wideRes, err := ScoreSnapshot(wide, quote, cfg)
	require.NoError(t, err)
	require.False(t, wideRes.Valid)
	require.Equal(t, "book_spread_exceeded", wideRes.InvalidReason)
}
