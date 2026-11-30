package protocol

import (
	"fmt"

	"dex/assetid"
)

                                                                      
                                                                           
                                                                           
const maxMarketPricePrecisionGap = 2

const fallbackMarketAssetDecimals = 8

var marketBuiltinDecimals = func() map[string]uint32 {
	seeds := Local20TokenMetadataSeeds()
	decimals := make(map[string]uint32, len(seeds))
	for _, seed := range seeds {
		decimals[seed.Address] = seed.Decimals
	}
	return decimals
}()

                                                                               
                                                                                
                                                                              
func MarketAssetDecimals(id string, declared *uint32) uint32 {
	if decimals, known := marketBuiltinDecimals[id]; known {
		return decimals
	}
	if declared != nil && *declared <= 18 {
		return *declared
	}
	return fallbackMarketAssetDecimals
}

                                                                             
                                                                               
func CanonicalMarketIdentity(a, b string, aDecimals, bDecimals uint32) (MarketIdentity, error) {
	if aDecimals > 18 || bDecimals > 18 {
		return MarketIdentity{}, fmt.Errorf("market asset decimals exceed 18")
	}
	aStable, bStable := isMarketStablecoin(a), isMarketStablecoin(b)
	swap := false
	switch {
	case aDecimals > bDecimals+maxMarketPricePrecisionGap:
		swap = true
	case bDecimals > aDecimals+maxMarketPricePrecisionGap:
	case aStable != bStable:
		swap = aStable
	case a == assetid.FB || b == assetid.FB:
		swap = b == assetid.FB
	default:
		swap = a > b
	}
	if swap {
		a, b = b, a
	}
	return NewMarketIdentity(a, b)
}

                                                                              
                                                                  
func isMarketStablecoin(id string) bool {
	switch id {
	case assetid.ETHUSDT, assetid.ETHUSDC, assetid.ETHDAI, assetid.TRXUSDT, assetid.BASEUSDC,
		assetid.ARBUSDT, assetid.ARBUSDC, assetid.BNBUSDC, assetid.BNBUSDT:
		return true
	default:
		return false
	}
}
