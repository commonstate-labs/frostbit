package config

import (
	"strings"
	"testing"

	"dex/assetid"
	"dex/protocol"
)

func TestFBExchangeNativeAssetsMatchGenesisSeeds(t *testing.T) {
	assets := FBExchangeNativeAssets()
	if len(assets) != 6 {
		t.Fatalf("expected 6 native assets, got %d", len(assets))
	}

	wantOrder := []struct {
		chain    string
		symbol   string
		assetID  string
		decimals uint32
		priceUSD string
	}{
		{"btc", "BTC", assetid.BTC, 8, "60500"},
		{"eth", "ETH", assetid.ETH, 18, "1685"},
		{"bnb", "BNB", assetid.BNB, 18, "550"},
		{"base", "ETH", assetid.BASE, 18, "1685"},
		{"arb", "ETH", assetid.ARB, 18, "1685"},
		{"trx", "TRX", assetid.TRX, 6, "0.30"},
	}

	seedByChain := make(map[string]protocol.TokenMetadataSeed)
	for _, seed := range protocol.Local20TokenMetadataSeeds() {
		if seed.Address == assetid.FB || seed.NativeContract != "" {
			continue
		}
		seedByChain[seed.NativeChain] = seed
	}
	if len(seedByChain) != 6 {
		t.Fatalf("expected 6 genesis native seeds, got %d", len(seedByChain))
	}

	for i, want := range wantOrder {
		got := assets[i]
		if got.Chain != want.chain || got.Symbol != want.symbol || got.AssetID != want.assetID || got.Decimals != want.decimals || got.PriceUSD != want.priceUSD {
			t.Fatalf("asset[%d] = %+v, want %+v", i, got, want)
		}
		seed, ok := seedByChain[got.Chain]
		if !ok {
			t.Fatalf("missing genesis native seed for chain %s", got.Chain)
		}
		if seed.Address != got.AssetID || seed.Symbol != got.Symbol || seed.Decimals != got.Decimals {
			t.Fatalf("chain %s mismatch with genesis seed: got %+v seed %+v", got.Chain, got, seed)
		}
		if lookedUp, found := LookupFBExchangeNativeAsset(strings.ToUpper(got.Chain)); !found || lookedUp != got {
			t.Fatalf("LookupFBExchangeNativeAsset(%q) = (%+v, %t), want (%+v, true)", strings.ToUpper(got.Chain), lookedUp, found, got)
		}
	}

	if _, found := LookupFBExchangeNativeAsset("sol"); found {
		t.Fatal("unexpected lookup hit for unsupported chain")
	}

	                                           
	assets[0].PriceUSD = "1"
	if fresh, _ := LookupFBExchangeNativeAsset("btc"); fresh.PriceUSD != "60500" {
		t.Fatalf("catalog mutated through returned slice: %+v", fresh)
	}
}
