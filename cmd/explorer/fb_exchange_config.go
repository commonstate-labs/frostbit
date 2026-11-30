package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"strconv"
	"strings"

	"dex/assetid"
	"dex/config"
	"dex/frost/chain/btc"
	"dex/frost/chain/evm"

	"github.com/btcsuite/btcd/btcutil/base58"
)

const (
	fbExchangeConfigEnv      = "DEX_FB_EXCHANGE_CONFIG"
	fbExchangeConfigVersion  = 1
	fbExchangeMemoPrefix     = "FB:"
	fbExchangeFBDecimals     = 8
	fbExchangeMinFBUnits     = 100_000_000                     
	maxFBExchangeConfigBytes = 64 << 10
)

var (
	fbExchangeDisabledJSON = []byte(`{"enabled":false}`)
	fbExchangeMinFBBig     = big.NewInt(fbExchangeMinFBUnits)
)

type fbExchangeChainConfig struct {
	ReceiveAddress string `json:"receive_address"`
	Network        string `json:"network,omitempty"`
	EVMChainID     string `json:"evm_chain_id,omitempty"`
	TronNetwork    string `json:"tron_network,omitempty"`
}

type fbExchangeFileConfig struct {
	Version    int                              `json:"version"`
	ChainID    string                           `json:"chain_id"`
	Enabled    bool                             `json:"enabled"`
	MinFB      string                           `json:"min_fb"`
	MemoPrefix string                           `json:"memo_prefix"`
	Chains     map[string]fbExchangeChainConfig `json:"chains"`
}

type fbExchangePublicResponse struct {
	Version    int                              `json:"version"`
	ChainID    string                           `json:"chain_id"`
	Enabled    bool                             `json:"enabled"`
	FBAssetID  string                           `json:"fb_asset_id"`
	FBDecimals uint32                           `json:"fb_decimals"`
	MinFB      string                           `json:"min_fb"`
	MemoPrefix string                           `json:"memo_prefix"`
	Chains     map[string]fbExchangeChainConfig `json:"chains"`
	Assets     []config.FBExchangeNativeAsset   `json:"assets"`
}

func loadFBExchangeConfigJSON(path string) ([]byte, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return fbExchangeDisabledJSON, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxFBExchangeConfigBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFBExchangeConfigBytes {
		return nil, fmt.Errorf("FB exchange config exceeds %d bytes", maxFBExchangeConfigBytes)
	}
	return parseAndMarshalFBExchangeConfig(data)
}

func parseAndMarshalFBExchangeConfig(data []byte) ([]byte, error) {
	var cfg fbExchangeFileConfig
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return nil, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("FB exchange config must contain a single JSON object")
	}
	if cfg.Version != fbExchangeConfigVersion {
		return nil, fmt.Errorf("unsupported FB exchange config version %d", cfg.Version)
	}
	if !isPositiveUint64Decimal(cfg.ChainID) {
		return nil, fmt.Errorf("invalid FB exchange chain_id %q", cfg.ChainID)
	}
	if cfg.MemoPrefix != fbExchangeMemoPrefix {
		return nil, fmt.Errorf("invalid FB exchange memo_prefix %q", cfg.MemoPrefix)
	}
	if !cfg.Enabled {
		return fbExchangeDisabledJSON, nil
	}
	if err := validateFBExchangeMinFB(cfg.MinFB); err != nil {
		return nil, err
	}
	if err := validateFBExchangeChains(cfg.Chains); err != nil {
		return nil, err
	}
	return json.Marshal(fbExchangePublicResponse{
		Version:    cfg.Version,
		ChainID:    cfg.ChainID,
		Enabled:    true,
		FBAssetID:  assetid.FB,
		FBDecimals: fbExchangeFBDecimals,
		MinFB:      cfg.MinFB,
		MemoPrefix: cfg.MemoPrefix,
		Chains:     cfg.Chains,
		Assets:     deriveFBExchangePublicAssets(cfg.Chains),
	})
}

func deriveFBExchangePublicAssets(chains map[string]fbExchangeChainConfig) []config.FBExchangeNativeAsset {
	catalog := config.FBExchangeNativeAssets()
	assets := make([]config.FBExchangeNativeAsset, 0, len(chains))
	for _, asset := range catalog {
		if _, enabled := chains[asset.Chain]; enabled {
			assets = append(assets, asset)
		}
	}
	return assets
}

func validateFBExchangeMinFB(raw string) error {
	if !isCanonicalPositiveInt(raw) {
		return fmt.Errorf("invalid min_fb %q", raw)
	}
	v, ok := new(big.Int).SetString(raw, 10)
	if !ok || v.Cmp(fbExchangeMinFBBig) < 0 {
		return fmt.Errorf("min_fb %q must be >= %d", raw, fbExchangeMinFBUnits)
	}
	return nil
}

func validateFBExchangeChains(chains map[string]fbExchangeChainConfig) error {
	if len(chains) == 0 {
		return fmt.Errorf("FB exchange chains must enable at least one chain")
	}
	for name, ch := range chains {
		addr := ch.ReceiveAddress
		if addr == "" || strings.TrimSpace(addr) != addr {
			return fmt.Errorf("invalid receive_address for chain %q", name)
		}
		switch name {
		case "btc":
			if ch.Network == "" || strings.TrimSpace(ch.Network) != ch.Network || ch.EVMChainID != "" || ch.TronNetwork != "" {
				return fmt.Errorf("invalid btc chain config")
			}
			if _, _, err := btc.NormalizeAddressForNetwork(addr, ch.Network); err != nil {
				return fmt.Errorf("invalid btc receive_address: %w", err)
			}
		case "eth", "bnb", "base", "arb":
			if !isPositiveUint64Decimal(ch.EVMChainID) || ch.Network != "" || ch.TronNetwork != "" {
				return fmt.Errorf("invalid %s chain config", name)
			}
			if !strings.HasPrefix(addr, "0x") {
				return fmt.Errorf("invalid %s receive_address %q", name, addr)
			}
			if _, err := evm.NormalizeAddress(addr, false); err != nil {
				return fmt.Errorf("invalid %s receive_address: %w", name, err)
			}
		case "trx":
			if ch.TronNetwork == "" || strings.TrimSpace(ch.TronNetwork) != ch.TronNetwork || ch.Network != "" || ch.EVMChainID != "" {
				return fmt.Errorf("invalid trx chain config")
			}
			if !isValidTronAddress(addr) {
				return fmt.Errorf("invalid trx receive_address %q", addr)
			}
		default:
			return fmt.Errorf("unsupported FB exchange chain %q", name)
		}
	}
	return nil
}

func isValidTronAddress(addr string) bool {
	if len(addr) != 34 || addr[0] != 'T' {
		return false
	}
	payload, version, err := base58.CheckDecode(addr)
	return err == nil && version == 0x41 && len(payload) == 20 && [20]byte(payload) != [20]byte{}
}

func isCanonicalPositiveInt(s string) bool {
	if len(s) == 0 || s[0] < '1' || s[0] > '9' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isPositiveUint64Decimal(s string) bool {
	if !isCanonicalPositiveInt(s) {
		return false
	}
	v, err := strconv.ParseUint(s, 10, 64)
	return err == nil && v > 0
}

func (s *server) handleFBExchangeConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	payload := s.fbExchangeConfigJSON
	if len(payload) == 0 {
		payload = fbExchangeDisabledJSON
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}
