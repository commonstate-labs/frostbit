package config

import (
	"slices"
	"strings"

	"dex/assetid"
)

                                                                             
                                                                           
type FBExchangeNativeAsset struct {
	Chain    string `json:"chain"`
	Symbol   string `json:"symbol"`
	AssetID  string `json:"asset_id"`
	Decimals uint32 `json:"decimals"`
	PriceUSD string `json:"price_usd"`
}

var fbExchangeNativeAssets = []FBExchangeNativeAsset{
	{Chain: "btc", Symbol: "BTC", AssetID: assetid.BTC, Decimals: 8, PriceUSD: "60500"},
	{Chain: "eth", Symbol: "ETH", AssetID: assetid.ETH, Decimals: 18, PriceUSD: "1685"},
	{Chain: "bnb", Symbol: "BNB", AssetID: assetid.BNB, Decimals: 18, PriceUSD: "550"},
	{Chain: "base", Symbol: "ETH", AssetID: assetid.BASE, Decimals: 18, PriceUSD: "1685"},
	{Chain: "arb", Symbol: "ETH", AssetID: assetid.ARB, Decimals: 18, PriceUSD: "1685"},
	{Chain: "trx", Symbol: "TRX", AssetID: assetid.TRX, Decimals: 6, PriceUSD: "0.30"},
}

                                                                           
                                                       
func FBExchangeNativeAssets() []FBExchangeNativeAsset {
	return slices.Clone(fbExchangeNativeAssets)
}

                                                                               
func LookupFBExchangeNativeAsset(chain string) (FBExchangeNativeAsset, bool) {
	key := strings.ToLower(strings.TrimSpace(chain))
	for _, asset := range fbExchangeNativeAssets {
		if asset.Chain == key {
			return asset, true
		}
	}
	return FBExchangeNativeAsset{}, false
}
