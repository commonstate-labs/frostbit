package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"dex/assetid"
	"dex/config"
	"dex/protocol"
)

                                                                            
                                                                                
type spotListedAsset struct {
	AssetID         string  `json:"asset_id"`
	Label           string  `json:"label"`
	Source          string  `json:"source"`
	Decimals        *uint32 `json:"decimals,omitempty"`
	VerificationURL string  `json:"verification_url,omitempty"`
}

func genesisSpotAssets(genesis *config.GenesisConfig) []spotListedAsset {
	metadata := make(map[string]protocol.TokenMetadataSeed)
	for _, seed := range protocol.Local20TokenMetadataSeeds() {
		metadata[seed.Address] = seed
	}
	networks := map[string]string{
		"": "Frostbit", "eth": "Ethereum", "trx": "TRON", "btc": "Bitcoin",
		"bnb": "BNB Chain", "base": "Base", "arb": "Arbitrum",
	}
	assets := make([]spotListedAsset, 0, len(genesis.Tokens))
	for _, token := range genesis.Tokens {
		source := networks[token.NativeChain]
		if source == "" {
			source = token.NativeChain
		}
		entry := spotListedAsset{AssetID: token.Address, Label: token.Address, Source: source}
		if seed, ok := metadata[token.Address]; ok {
			entry.Label = seed.Symbol
			if seed.NativeContract != "" || (seed.NativeChain != "" && !strings.EqualFold(seed.Symbol, seed.NativeChain)) {
				entry.Label = strings.ToUpper(seed.NativeChain) + "." + seed.Symbol
			}
			entry.Decimals = &seed.Decimals
		}
		assets = append(assets, entry)
	}
	return assets
}

const maxSpotListAssets = 256

func loadSpotAssetWhitelist(genesis *config.GenesisConfig, path string) ([]spotListedAsset, error) {
	assets := genesisSpotAssets(genesis)
	if path == "" {
		return assets, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	const maxBytes = 256 << 10
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, fmt.Errorf("spot asset list exceeds %d bytes", maxBytes)
	}
	var cfg struct {
		ChainID        uint64            `json:"chain_id"`
		IncludeGenesis *bool             `json:"include_genesis"`
		Assets         []spotListedAsset `json:"assets"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return nil, err
	}
	if dec.Decode(new(any)) != io.EOF || cfg.ChainID != genesis.EffectiveChainID() {
		return nil, fmt.Errorf("expected a single spot asset list for chain %d", genesis.EffectiveChainID())
	}
	if cfg.IncludeGenesis != nil && !*cfg.IncludeGenesis {
		assets = nil
	}
	positions := make(map[string]int, len(assets))
	for i, item := range assets {
		positions[item.AssetID] = i
	}
	seen := make(map[string]bool, len(cfg.Assets))
	for _, item := range cfg.Assets {
		item.Label = strings.TrimSpace(item.Label)
		item.Source = strings.TrimSpace(item.Source)
		if !assetid.Valid(item.AssetID) || seen[item.AssetID] || item.Label == "" || item.Source == "" ||
			len(item.Label) > 128 || len(item.Source) > 256 || (item.Decimals != nil && *item.Decimals > 18) {
			return nil, fmt.Errorf("invalid or duplicated spot asset %q", item.AssetID)
		}
		seen[item.AssetID] = true
		if item.VerificationURL != "" {
			u, err := url.Parse(item.VerificationURL)
			if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(item.VerificationURL) > 2048 {
				return nil, fmt.Errorf("invalid verification URL for %s", item.AssetID)
			}
		}
		if i, ok := positions[item.AssetID]; ok {
			assets[i] = item
		} else {
			assets = append(assets, item)
		}
	}
	if len(assets) > maxSpotListAssets {
		return nil, fmt.Errorf("spot asset list exceeds %d entries", maxSpotListAssets)
	}
	if assets == nil {
		assets = []spotListedAsset{}
	}
	return assets, nil
}

func (s *server) spotAssetWhitelist() []spotListedAsset {
	if s.spotAssets != nil {
		return s.spotAssets
	}
	return []spotListedAsset{}
}
