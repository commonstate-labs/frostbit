package incentive

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestCleanMakerTradesAntiWashAndRebates(t *testing.T) {
	cfg := WashTradeConfig{
		ExcludedAddresses:   map[string]struct{}{"0xOfficial": {}},
		ExcludeLiquidations: false,
		Concentration: ConcentrationConfig{
			Enabled:           true,
			MinVolumeForCheck: d("50"),
			MinUniqueTakers:   2,
			MaxTopTakerShare:  d("0.6"),
			Action:            ConcentrationCap,
		},
	}

	trades := []TradeFill{
		                                            
		{TradeID: "t1", MakerAddress: "0xAlice", TakerAddress: "0xT1", Notional: d("90"), MakerFee: d("0.018"), FeeToken: "ETH.USDT", MakerGasFB: d("0.01")},
		{TradeID: "t1", MakerAddress: "0xAlice", TakerAddress: "0xT1", Notional: d("90"), MakerFee: d("0.018"), FeeToken: "ETH.USDT", MakerGasFB: d("0.01")},
		{TradeID: "t2", MakerAddress: "0xalice", TakerAddress: "0xT2", Notional: d("10"), MakerFee: d("0.002"), FeeToken: "ETH.USDT", MakerGasFB: d("0.01")},
		                                                                            
		{TradeID: "t3", MakerAddress: "0xAlice", TakerAddress: "0xALICE", Notional: d("500"), MakerFee: d("0.1"), FeeToken: "ETH.USDT", MakerGasFB: d("0.5")},
		                                                                  
		{TradeID: "t4", MakerAddress: "0xBob", TakerAddress: "0xColluder", Notional: d("200"), MakerFee: d("0.04"), FeeToken: "ETH.USDT", MakerGasFB: d("0.02")},
		                                      
		{TradeID: "t5", MakerAddress: "0xOFFICIAL", TakerAddress: "0xT1", Notional: d("1000")},
		                                                          
		{TradeID: "t6", MakerAddress: "0xCarol", TakerAddress: "0xCarol", Notional: d("30"), IsLiquidation: true, MakerFee: d("0.006"), FeeToken: "ETH.USDT"},
	}

	stats := CleanMakerTrades(trades, cfg)
	require.NotContains(t, stats, "0xofficial")

	                                                                                                                            
	alice := stats["0xalice"]
	require.True(t, alice.SelfTradeVolume.Equal(d("500")))
	require.True(t, alice.RawVolume.Equal(d("100")))
	require.True(t, alice.ValidVolume.Equal(d("25")), "got=%s", alice.ValidVolume)
	require.True(t, alice.CappedVolume.Equal(d("75")))
	                                                                              
	require.True(t, alice.EligibleMakerFees["ETH.USDT"].Equal(d("0.005")), "got=%s", alice.EligibleMakerFees["ETH.USDT"])
	require.True(t, alice.EligibleGasFB.Equal(d("0.005")), "got=%s", alice.EligibleGasFB)

	                                                          
	bob := stats["0xbob"]
	require.True(t, bob.ValidVolume.IsZero())
	require.True(t, bob.EligibleGasFB.IsZero())
	require.Empty(t, bob.EligibleMakerFees)

	                                                                    
	carol := stats["0xcarol"]
	require.True(t, carol.ValidVolume.Equal(d("30")))
	require.Equal(t, 1, carol.UniqueTakers)

	                                                 
	cfg.Concentration.Action = ConcentrationDisqualify
	statsDisq := CleanMakerTrades(trades, cfg)
	require.True(t, statsDisq["0xalice"].Disqualified)
	require.True(t, statsDisq["0xalice"].ValidVolume.IsZero())
}

func TestCapCounterpartyMultiTopTakers(t *testing.T) {
	                                                                                             
	got := capCounterpartyVolumes(map[string]decimal.Decimal{
		"a": d("45"), "b": d("45"), "c": d("10"),
	}, d("0.4"))
	require.True(t, got.Equal(d("50")), "got=%s", got)

	                                                                               
	impossible := capCounterpartyVolumes(map[string]decimal.Decimal{
		"a": d("50"), "b": d("50"),
	}, d("0.4"))
	require.True(t, impossible.IsZero())
}

type pagedTradeSource struct {
	pages []TradePage
	calls int
}

func (p *pagedTradeSource) ListTrades(_ context.Context, _ string, _ MarketConfig, _ string, _ int) (TradePage, error) {
	page := p.pages[p.calls]
	p.calls++
	return page, nil
}

func TestCollectAllTradesCursorPagination(t *testing.T) {
	src := &pagedTradeSource{pages: []TradePage{
		{Trades: []TradeFill{{TradeID: "1"}}, NextCursor: "c1", HasMore: true},
		{Trades: []TradeFill{{TradeID: "2"}}, NextCursor: "", HasMore: false},
	}}
	all, err := CollectAllTrades(context.Background(), src, "ep-1", MarketConfig{}, 1)
	require.NoError(t, err)
	require.Len(t, all, 2)

	                                                               
	stalled := &pagedTradeSource{pages: []TradePage{
		{Trades: []TradeFill{{TradeID: "1"}}, NextCursor: "same", HasMore: true},
		{Trades: []TradeFill{{TradeID: "2"}}, NextCursor: "same", HasMore: true},
	}}
	_, err = CollectAllTrades(context.Background(), stalled, "ep-1", MarketConfig{}, 1)
	require.ErrorIs(t, err, ErrStalledCursor)
}
