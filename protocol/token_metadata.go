package protocol

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"

	"dex/assetid"
)

                                                                       
                                                                     
const (
	Local20TokenMetadataActivationHeight    uint64 = 1
	ProductionTokenMetadataActivationHeight uint64 = 1
)

func TokenMetadataActivationHeight(chainID uint64) uint64 {
	switch chainID {
	case Local20ChainID:
		return Local20TokenMetadataActivationHeight
	case ProductionChainID:
		return ProductionTokenMetadataActivationHeight
	default:
		return 0
	}
}

func TokenMetadataActive(chainID, height uint64) bool {
	h := TokenMetadataActivationHeight(chainID)
	return h > 0 && height >= h
}

                                                                               
                                                                              
type TokenMetadataSeed struct {
	Address, NativeChain, NativeContract string
	Type                                 int32
	Version                              uint32
	Name, Symbol                         string
	Decimals                             uint32
}

func Local20TokenMetadataSeeds() []TokenMetadataSeed {
	seed := func(id, chain, contract, name, symbol string, decimals uint32) TokenMetadataSeed {
		typeID := int32(1)
		if id == assetid.FB {
			typeID = 2
		}
		return TokenMetadataSeed{Address: id, Type: typeID, NativeChain: chain, NativeContract: contract,
			Version: 1, Name: name, Symbol: symbol, Decimals: decimals}
	}
	return []TokenMetadataSeed{
		seed(assetid.FB, "", "", "Frostbit", "FB", 8),
		seed(assetid.BTC, "btc", "", "Bitcoin", "BTC", 8),
		seed(assetid.ETH, "eth", "", "Ether", "ETH", 18),
		seed(assetid.BNB, "bnb", "", "BNB", "BNB", 18),
		seed(assetid.BASE, "base", "", "Ether (Base)", "ETH", 18),
		seed(assetid.ARB, "arb", "", "Ether (Arbitrum)", "ETH", 18),
		seed(assetid.TRX, "trx", "", "TRON", "TRX", 6),
		seed(assetid.ETHUSDT, "eth", "0xdAC17F958D2ee523a2206206994597C13D831ec7", "Tether USD (Ethereum)", "USDT", 6),
		seed(assetid.ETHUSDC, "eth", "0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48", "USD Coin (Ethereum)", "USDC", 6),
		seed(assetid.TRXUSDT, "trx", "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t", "Tether USD (TRON)", "USDT", 6),
		seed(assetid.BASEUSDC, "base", "0x833589fCD6eDb6E08f4c7C32D4f71b54bdA02913", "USD Coin (Base)", "USDC", 6),
		seed(assetid.ARBUSDT, "arb", "0xFd086bC7CD5C481DCC9C85ebE478A1C0b69FCbb9", "Tether USD (Arbitrum)", "USDT", 6),
		seed(assetid.ARBUSDC, "arb", "0xaf88d065e77c8cC2239327C5EDb3A432268e5831", "USD Coin (Arbitrum)", "USDC", 6),
		seed(assetid.ETHDAI, "eth", "0x6B175474E89094C44Da98b954EedeAC495271d0F", "Dai Stablecoin (Ethereum)", "DAI", 18),
		seed(assetid.BNBUSDC, "bnb", "0x8AC76a51cc950d9822D68b83fE1Ad97B32Cd580d", "USD Coin (BNB)", "USDC", 18),
		seed(assetid.BNBUSDT, "bnb", "0x55d398326f99059fF775485246999027B3197955", "Tether USD (BNB)", "USDT", 18),
	}
}

var tokenMetadataSeedsDigest = func() []byte {
	hash := sha256.New()
	for _, token := range Local20TokenMetadataSeeds() {
		raw, err := json.Marshal(token)
		if err != nil {
			panic(err)
		}
		_, _ = hash.Write(binary.BigEndian.AppendUint32(nil, uint32(len(raw))))
		_, _ = hash.Write(raw)
	}
	return hash.Sum(nil)
}()

var tokenMetadataReceipts = map[uint64]string{
	Local20ChainID:    fmt.Sprintf("chain=%d;height=%d;metadata_version=1;assets_sha256=%x", Local20ChainID, Local20TokenMetadataActivationHeight, tokenMetadataSeedsDigest),
	ProductionChainID: fmt.Sprintf("chain=%d;height=%d;metadata_version=1;assets_sha256=%x", ProductionChainID, ProductionTokenMetadataActivationHeight, tokenMetadataSeedsDigest),
}

func TokenMetadataReceiptValue(chainID uint64) string { return tokenMetadataReceipts[chainID] }

func Local20TokenMetadataReceiptValue() string { return tokenMetadataReceipts[Local20ChainID] }
