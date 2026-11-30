package vm

import (
	"crypto/sha256"
	"dex/protocol"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

                                                                             
                                                                             
                                                                             
                                                                            
const formalMetadataReceiptManifest = `
{"Address":"0x0000000000000000000000000000000000000000000000000000000000000001","NativeChain":"","NativeContract":"","Type":2,"Version":1,"Name":"Frostbit","Symbol":"FB","Decimals":8}
{"Address":"0x0000000000000000000000000000000000000000000000000000000000000003","NativeChain":"btc","NativeContract":"","Type":1,"Version":1,"Name":"Bitcoin","Symbol":"BTC","Decimals":8}
{"Address":"0x0000000000000000000000000000000000000000000000000000000000000002","NativeChain":"eth","NativeContract":"","Type":1,"Version":1,"Name":"Ether","Symbol":"ETH","Decimals":18}
{"Address":"0x0000000000000000000000000000000000000000000000000000000000000004","NativeChain":"bnb","NativeContract":"","Type":1,"Version":1,"Name":"BNB","Symbol":"BNB","Decimals":18}
{"Address":"0x0000000000000000000000000000000000000000000000000000000000000006","NativeChain":"base","NativeContract":"","Type":1,"Version":1,"Name":"Ether (Base)","Symbol":"ETH","Decimals":18}
{"Address":"0x0000000000000000000000000000000000000000000000000000000000000007","NativeChain":"arb","NativeContract":"","Type":1,"Version":1,"Name":"Ether (Arbitrum)","Symbol":"ETH","Decimals":18}
{"Address":"0x0000000000000000000000000000000000000000000000000000000000000005","NativeChain":"trx","NativeContract":"","Type":1,"Version":1,"Name":"TRON","Symbol":"TRX","Decimals":6}
{"Address":"0x000000000000000000000001dac17f958d2ee523a2206206994597c13d831ec7","NativeChain":"eth","NativeContract":"0xdAC17F958D2ee523a2206206994597C13D831ec7","Type":1,"Version":1,"Name":"Tether USD (Ethereum)","Symbol":"USDT","Decimals":6}
{"Address":"0x000000000000000000000001a0b86991c6218b36c1d19d4a2e9eb0ce3606eb48","NativeChain":"eth","NativeContract":"0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48","Type":1,"Version":1,"Name":"USD Coin (Ethereum)","Symbol":"USDC","Decimals":6}
{"Address":"0x00000000000000002b6653dca614f803b6fd780986a42c78ec9c7f77e6ded13c","NativeChain":"trx","NativeContract":"TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t","Type":1,"Version":1,"Name":"Tether USD (TRON)","Symbol":"USDT","Decimals":6}
{"Address":"0x000000000000000000002105833589fcd6edb6e08f4c7c32d4f71b54bda02913","NativeChain":"base","NativeContract":"0x833589fCD6eDb6E08f4c7C32D4f71b54bdA02913","Type":1,"Version":1,"Name":"USD Coin (Base)","Symbol":"USDC","Decimals":6}
{"Address":"0x00000000000000000000a4b1fd086bc7cd5c481dcc9c85ebe478a1c0b69fcbb9","NativeChain":"arb","NativeContract":"0xFd086bC7CD5C481DCC9C85ebE478A1C0b69FCbb9","Type":1,"Version":1,"Name":"Tether USD (Arbitrum)","Symbol":"USDT","Decimals":6}
{"Address":"0x00000000000000000000a4b1af88d065e77c8cc2239327c5edb3a432268e5831","NativeChain":"arb","NativeContract":"0xaf88d065e77c8cC2239327C5EDb3A432268e5831","Type":1,"Version":1,"Name":"USD Coin (Arbitrum)","Symbol":"USDC","Decimals":6}
{"Address":"0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f","NativeChain":"eth","NativeContract":"0x6B175474E89094C44Da98b954EedeAC495271d0F","Type":1,"Version":1,"Name":"Dai Stablecoin (Ethereum)","Symbol":"DAI","Decimals":18}
{"Address":"0x0000000000000000000000388ac76a51cc950d9822d68b83fe1ad97b32cd580d","NativeChain":"bnb","NativeContract":"0x8AC76a51cc950d9822D68b83fE1Ad97B32Cd580d","Type":1,"Version":1,"Name":"USD Coin (BNB)","Symbol":"USDC","Decimals":18}
{"Address":"0x00000000000000000000003855d398326f99059ff775485246999027b3197955","NativeChain":"bnb","NativeContract":"0x55d398326f99059fF775485246999027B3197955","Type":1,"Version":1,"Name":"Tether USD (BNB)","Symbol":"USDT","Decimals":18}
`

type formalMetadataReceiptRecord struct {
	Address, NativeChain, NativeContract string
	Type, Version                        int
	Name, Symbol                         string
	Decimals                             int
}

func TestFormalTokenMetadataReceiptFixedManifest(t *testing.T) {
	lines := strings.Split(strings.TrimSpace(formalMetadataReceiptManifest), "\n")
	require.Len(t, lines, 16)
	seeds := protocol.Local20TokenMetadataSeeds()
	require.Len(t, seeds, len(lines), "fixed migration workset changed")
	seen := make(map[string]formalMetadataReceiptRecord, len(lines))
	for i, line := range lines {
		var expected formalMetadataReceiptRecord
		require.NoError(t, json.Unmarshal([]byte(line), &expected))
		seed := seeds[i]
		actual := formalMetadataReceiptRecord{
			Address: seed.Address, NativeChain: seed.NativeChain, NativeContract: seed.NativeContract,
			Type: int(seed.Type), Version: int(seed.Version), Name: seed.Name, Symbol: seed.Symbol, Decimals: int(seed.Decimals),
		}
		require.Equal(t, expected, actual, "seed %d must preserve identity, metadata and manifest order", i)
		require.NotContains(t, seen, expected.Address)
		seen[expected.Address] = expected
	}

	                                                                          
	                                                                   
	raw, err := os.ReadFile(filepath.Join("..", "config", "genesis.json"))
	require.NoError(t, err)
	var genesis struct {
		Tokens []struct {
			Address        string `json:"address"`
			Type           string `json:"type"`
			NativeChain    string `json:"native_chain"`
			NativeContract string `json:"native_contract"`
		} `json:"tokens"`
	}
	require.NoError(t, json.Unmarshal(raw, &genesis))
	require.Len(t, genesis.Tokens, 16)
	for _, token := range genesis.Tokens {
		expected, exists := seen[token.Address]
		require.True(t, exists, "genesis asset outside fixed metadata manifest: %s", token.Address)
		tokenType := "BRIDGED"
		if expected.Type == 2 {
			tokenType = "SYSTEM"
		}
		require.Equal(t, tokenType, token.Type, token.Address)
		require.Equal(t, expected.NativeChain, token.NativeChain, token.Address)
		require.Equal(t, expected.NativeContract, token.NativeContract, "exact genesis contract spelling: %s", token.Address)
		delete(seen, token.Address)
	}
	require.Empty(t, seen, "genesis must contain every allowlisted identity once")
}

func TestFormalTokenMetadataReceiptIndependentDigest(t *testing.T) {
	                                                                         
	                                                                         
	                                                                         
	var preimage []byte
	for _, line := range strings.Split(strings.TrimSpace(formalMetadataReceiptManifest), "\n") {
		raw := []byte(line)
		n := uint32(len(raw))
		preimage = append(preimage, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
		preimage = append(preimage, raw...)
	}
	digest := sha256.Sum256(preimage)
	require.EqualValues(t, 50120, protocol.Local20ChainID)
	require.EqualValues(t, 51025, protocol.ProductionChainID)
	expectedLocal20 := fmt.Sprintf("chain=50120;height=%d;metadata_version=1;assets_sha256=%x",
		protocol.Local20TokenMetadataActivationHeight, digest)
	expectedProd := fmt.Sprintf("chain=51025;height=%d;metadata_version=1;assets_sha256=%x",
		protocol.ProductionTokenMetadataActivationHeight, digest)
	require.Equal(t, expectedLocal20, protocol.Local20TokenMetadataReceiptValue(),
		"receipt must bind exact chain, activation height, version, ordered identities and metadata")
	require.Equal(t, expectedLocal20, protocol.TokenMetadataReceiptValue(protocol.Local20ChainID))
	require.Equal(t, expectedProd, protocol.TokenMetadataReceiptValue(protocol.ProductionChainID),
		"production 51025 receipt must bind chain=51025, height=1, version=1 and fixed manifest digest")
	require.NotEqual(t, expectedLocal20, expectedProd)
	require.Empty(t, protocol.TokenMetadataReceiptValue(0))
	require.Empty(t, protocol.TokenMetadataReceiptValue(99999))
	require.EqualValues(t, 1, protocol.TokenMetadataActivationHeight(protocol.ProductionChainID))
	require.Zero(t, protocol.TokenMetadataActivationHeight(99999))
	t.Logf("independent manifest SHA256=%x (%d bytes)", digest, len(preimage))
}
