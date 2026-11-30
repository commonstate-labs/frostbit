package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"dex/assetid"
	"dex/config"

	"github.com/btcsuite/btcd/btcutil/base58"
)

const (
	testValidBTCMainnetAddr = "bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3t4"
	testValidBTCTestnetAddr = "tb1qw508d6qejxtdg4y5r3zarvary0c5xw7kxpjzsx"
	testValidEVMAddr        = "0x1111111111111111111111111111111111111111"
	testValidTronAddr       = "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t"
)

func buildValidFBExchangeConfig6Chains() fbExchangeFileConfig {
	return fbExchangeFileConfig{
		Version:    1,
		ChainID:    "51025",
		Enabled:    true,
		MinFB:      "100000000",
		MemoPrefix: "FB:",
		Chains: map[string]fbExchangeChainConfig{
			"btc":  {ReceiveAddress: testValidBTCMainnetAddr, Network: "mainnet"},
			"eth":  {ReceiveAddress: testValidEVMAddr, EVMChainID: "1"},
			"bnb":  {ReceiveAddress: testValidEVMAddr, EVMChainID: "56"},
			"base": {ReceiveAddress: testValidEVMAddr, EVMChainID: "8453"},
			"arb":  {ReceiveAddress: testValidEVMAddr, EVMChainID: "42161"},
			"trx":  {ReceiveAddress: testValidTronAddr, TronNetwork: "mainnet"},
		},
	}
}

func mustMarshalJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	return raw
}

func TestLoadFBExchangeConfigValid6Chains(t *testing.T) {
	cfg := buildValidFBExchangeConfig6Chains()
	                                                         
	cfg.MinFB = "99999999999999999999999999999"

	path := filepath.Join(t.TempDir(), "fb-exchange.json")
	if err := os.WriteFile(path, mustMarshalJSON(t, cfg), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	raw, err := loadFBExchangeConfigJSON(path)
	if err != nil {
		t.Fatalf("load valid 6-chain config failed: %v", err)
	}
	if strings.Contains(string(raw), `"contract"`) || strings.Contains(string(raw), `"is_stablecoin"`) {
		t.Fatalf("public config must not emit contract or is_stablecoin: %s", raw)
	}

	var resp fbExchangePublicResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !resp.Enabled || resp.Version != 1 || resp.ChainID != "51025" || resp.MemoPrefix != "FB:" {
		t.Fatalf("unexpected header fields: %+v", resp)
	}
	if resp.FBAssetID != assetid.FB || resp.FBDecimals != 8 {
		t.Fatalf("unexpected FB metadata: id=%q decimals=%d", resp.FBAssetID, resp.FBDecimals)
	}
	if resp.MinFB != cfg.MinFB || len(resp.Chains) != 6 {
		t.Fatalf("unexpected fields: min_fb=%q chains=%d", resp.MinFB, len(resp.Chains))
	}
	wantAssets := []config.FBExchangeNativeAsset{
		{Chain: "btc", Symbol: "BTC", AssetID: assetid.BTC, Decimals: 8, PriceUSD: "60500"},
		{Chain: "eth", Symbol: "ETH", AssetID: assetid.ETH, Decimals: 18, PriceUSD: "1685"},
		{Chain: "bnb", Symbol: "BNB", AssetID: assetid.BNB, Decimals: 18, PriceUSD: "550"},
		{Chain: "base", Symbol: "ETH", AssetID: assetid.BASE, Decimals: 18, PriceUSD: "1685"},
		{Chain: "arb", Symbol: "ETH", AssetID: assetid.ARB, Decimals: 18, PriceUSD: "1685"},
		{Chain: "trx", Symbol: "TRX", AssetID: assetid.TRX, Decimals: 6, PriceUSD: "0.30"},
	}
	if !reflect.DeepEqual(resp.Assets, wantAssets) {
		t.Fatalf("derived assets mismatch:\ngot:  %+v\nwant: %+v", resp.Assets, wantAssets)
	}
}

func TestLoadFBExchangeConfigChainSubsetDerivation(t *testing.T) {
	cfg := fbExchangeFileConfig{
		Version:    1,
		ChainID:    "51025",
		Enabled:    true,
		MinFB:      "100000000",
		MemoPrefix: "FB:",
		Chains: map[string]fbExchangeChainConfig{
			"trx": {ReceiveAddress: testValidTronAddr, TronNetwork: "mainnet"},
			"eth": {ReceiveAddress: testValidEVMAddr, EVMChainID: "1"},
		},
	}
	raw, err := parseAndMarshalFBExchangeConfig(mustMarshalJSON(t, cfg))
	if err != nil {
		t.Fatalf("parse subset config failed: %v", err)
	}
	var resp fbExchangePublicResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	want := []config.FBExchangeNativeAsset{
		{Chain: "eth", Symbol: "ETH", AssetID: assetid.ETH, Decimals: 18, PriceUSD: "1685"},
		{Chain: "trx", Symbol: "TRX", AssetID: assetid.TRX, Decimals: 6, PriceUSD: "0.30"},
	}
	if !reflect.DeepEqual(resp.Assets, want) {
		t.Fatalf("subset derived assets mismatch:\ngot:  %+v\nwant: %+v", resp.Assets, want)
	}
}

func TestLoadFBExchangeConfigDisabledAndMissing(t *testing.T) {
	raw, err := loadFBExchangeConfigJSON("")
	if err != nil || string(raw) != `{"enabled":false}` {
		t.Fatalf("empty path: raw=%s err=%v", raw, err)
	}
	raw, err = loadFBExchangeConfigJSON("   ")
	if err != nil || string(raw) != `{"enabled":false}` {
		t.Fatalf("blank path: raw=%s err=%v", raw, err)
	}

	disabledPath := filepath.Join(t.TempDir(), "disabled.json")
	if err := os.WriteFile(disabledPath, []byte(`{"version":1,"chain_id":"51025","enabled":false,"memo_prefix":"FB:"}`), 0o600); err != nil {
		t.Fatalf("write disabled config: %v", err)
	}
	raw, err = loadFBExchangeConfigJSON(disabledPath)
	if err != nil || string(raw) != `{"enabled":false}` {
		t.Fatalf("disabled config: raw=%s err=%v", raw, err)
	}

	if _, err := loadFBExchangeConfigJSON(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("expected error for missing file")
	}

	oversizedPath := filepath.Join(t.TempDir(), "oversized.json")
	if err := os.WriteFile(oversizedPath, bytes.Repeat([]byte(" "), maxFBExchangeConfigBytes+1), 0o600); err != nil {
		t.Fatalf("write oversized config: %v", err)
	}
	if _, err := loadFBExchangeConfigJSON(oversizedPath); err == nil {
		t.Fatal("expected error for config exceeding 64 KiB")
	}
}

func TestFBExchangeConfigValidationRejections(t *testing.T) {
	tronZero := base58.CheckEncode(make([]byte, 20), 0x41)
	tronBadVersion := base58.CheckEncode(bytes.Repeat([]byte{0x11}, 20), 0x42)

	mutate := func(fn func(*fbExchangeFileConfig)) []byte {
		cfg := buildValidFBExchangeConfig6Chains()
		fn(&cfg)
		return mustMarshalJSON(t, cfg)
	}

	cases := []struct {
		name string
		raw  []byte
	}{
		{
			name: "legacy assets field rejected",
			raw:  []byte(`{"version":1,"chain_id":"51025","enabled":true,"min_fb":"100000000","memo_prefix":"FB:","chains":{"btc":{"receive_address":"` + testValidBTCMainnetAddr + `","network":"mainnet"}},"assets":[]}`),
		},
		{
			name: "contract field rejected",
			raw:  []byte(`{"version":1,"chain_id":"51025","enabled":true,"min_fb":"100000000","memo_prefix":"FB:","chains":{"eth":{"receive_address":"` + testValidEVMAddr + `","evm_chain_id":"1","contract":"` + testValidEVMAddr + `"}}}`),
		},
		{
			name: "is_stablecoin field rejected",
			raw:  []byte(`{"version":1,"chain_id":"51025","enabled":false,"memo_prefix":"FB:","is_stablecoin":true}`),
		},
		{
			name: "price_usd field rejected",
			raw:  []byte(`{"version":1,"chain_id":"51025","enabled":true,"min_fb":"100000000","memo_prefix":"FB:","chains":{"btc":{"receive_address":"` + testValidBTCMainnetAddr + `","network":"mainnet","price_usd":"60500"}}}`),
		},
		{
			name: "unknown top-level field",
			raw:  []byte(`{"version":1,"chain_id":"51025","enabled":false,"memo_prefix":"FB:","extra":1}`),
		},
		{
			name: "trailing json token",
			raw:  []byte(`{"version":1,"chain_id":"51025","enabled":false,"memo_prefix":"FB:"}{}`),
		},
		{
			name: "bad version",
			raw:  mutate(func(c *fbExchangeFileConfig) { c.Version = 2 }),
		},
		{
			name: "zero chain_id",
			raw:  mutate(func(c *fbExchangeFileConfig) { c.ChainID = "0" }),
		},
		{
			name: "leading zero chain_id",
			raw:  mutate(func(c *fbExchangeFileConfig) { c.ChainID = "051025" }),
		},
		{
			name: "bad memo_prefix",
			raw:  mutate(func(c *fbExchangeFileConfig) { c.MemoPrefix = "DEX:" }),
		},
		{
			name: "min_fb below 1 FB",
			raw:  mutate(func(c *fbExchangeFileConfig) { c.MinFB = "99999999" }),
		},
		{
			name: "min_fb zero",
			raw:  mutate(func(c *fbExchangeFileConfig) { c.MinFB = "0" }),
		},
		{
			name: "min_fb negative",
			raw:  mutate(func(c *fbExchangeFileConfig) { c.MinFB = "-100000000" }),
		},
		{
			name: "min_fb leading zero",
			raw:  mutate(func(c *fbExchangeFileConfig) { c.MinFB = "0100000000" }),
		},
		{
			name: "empty chains",
			raw:  mutate(func(c *fbExchangeFileConfig) { c.Chains = map[string]fbExchangeChainConfig{} }),
		},
		{
			name: "unsupported chain key",
			raw: mutate(func(c *fbExchangeFileConfig) {
				c.Chains["sol"] = fbExchangeChainConfig{ReceiveAddress: testValidEVMAddr, EVMChainID: "1"}
			}),
		},
		{
			name: "invalid btc address",
			raw: mutate(func(c *fbExchangeFileConfig) {
				c.Chains["btc"] = fbExchangeChainConfig{ReceiveAddress: "bc1qinvalidaddress", Network: "mainnet"}
			}),
		},
		{
			name: "btc address network mismatch",
			raw: mutate(func(c *fbExchangeFileConfig) {
				c.Chains["btc"] = fbExchangeChainConfig{ReceiveAddress: testValidBTCTestnetAddr, Network: "mainnet"}
			}),
		},
		{
			name: "btc empty network",
			raw: mutate(func(c *fbExchangeFileConfig) {
				c.Chains["btc"] = fbExchangeChainConfig{ReceiveAddress: testValidBTCMainnetAddr, Network: ""}
			}),
		},
		{
			name: "evm zero address",
			raw: mutate(func(c *fbExchangeFileConfig) {
				c.Chains["eth"] = fbExchangeChainConfig{ReceiveAddress: "0x0000000000000000000000000000000000000000", EVMChainID: "1"}
			}),
		},
		{
			name: "evm bad checksum mixed case",
			raw: mutate(func(c *fbExchangeFileConfig) {
				c.Chains["eth"] = fbExchangeChainConfig{ReceiveAddress: "0xdac17f958d2ee523a2206206994597c13d831EC7", EVMChainID: "1"}
			}),
		},
		{
			name: "evm invalid chain id",
			raw: mutate(func(c *fbExchangeFileConfig) {
				c.Chains["eth"] = fbExchangeChainConfig{ReceiveAddress: testValidEVMAddr, EVMChainID: "0"}
			}),
		},
		{
			name: "tron bad checksum",
			raw: mutate(func(c *fbExchangeFileConfig) {
				c.Chains["trx"] = fbExchangeChainConfig{ReceiveAddress: "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6u", TronNetwork: "mainnet"}
			}),
		},
		{
			name: "tron zero address",
			raw: mutate(func(c *fbExchangeFileConfig) {
				c.Chains["trx"] = fbExchangeChainConfig{ReceiveAddress: tronZero, TronNetwork: "mainnet"}
			}),
		},
		{
			name: "tron wrong version byte",
			raw: mutate(func(c *fbExchangeFileConfig) {
				c.Chains["trx"] = fbExchangeChainConfig{ReceiveAddress: tronBadVersion, TronNetwork: "mainnet"}
			}),
		},
		{
			name: "tron empty network",
			raw: mutate(func(c *fbExchangeFileConfig) {
				c.Chains["trx"] = fbExchangeChainConfig{ReceiveAddress: testValidTronAddr, TronNetwork: ""}
			}),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseAndMarshalFBExchangeConfig(tc.raw); err == nil {
				t.Fatalf("case %q unexpectedly succeeded", tc.name)
			}
		})
	}
}

func TestFBExchangeConfigHTTPRoute(t *testing.T) {
	t.Run("unconfigured returns disabled json", func(t *testing.T) {
		mux := http.NewServeMux()
		registerExplorerPublicRoutes(mux, &server{}, &wsHub{})

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/fb-exchange/config", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
			t.Fatalf("Content-Type=%q", got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("Cache-Control=%q", got)
		}
		if rec.Body.String() != `{"enabled":false}` {
			t.Fatalf("body=%s", rec.Body.String())
		}
	})

	t.Run("enabled serves pre-serialized config and rejects non-GET", func(t *testing.T) {
		raw, err := parseAndMarshalFBExchangeConfig(mustMarshalJSON(t, buildValidFBExchangeConfig6Chains()))
		if err != nil {
			t.Fatalf("prepare config: %v", err)
		}
		mux := http.NewServeMux()
		registerExplorerPublicRoutes(mux, &server{fbExchangeConfigJSON: raw}, &wsHub{})

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/fb-exchange/config", nil))
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), raw) {
			t.Fatalf("status=%d body mismatch", rec.Code)
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
			t.Fatalf("Content-Type=%q", got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("Cache-Control=%q", got)
		}

		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodHead} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(method, "/api/fb-exchange/config", nil))
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("method=%s status=%d", method, rec.Code)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("method=%s Cache-Control=%q", method, got)
			}
			if got := rec.Header().Get("Allow"); got != http.MethodGet {
				t.Fatalf("method=%s Allow=%q", method, got)
			}
		}

		                                                               
		rec404 := httptest.NewRecorder()
		mux.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/witness/recharge_subsidy", nil))
		if rec404.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for removed /api/witness/recharge_subsidy, got %d", rec404.Code)
		}
	})
}
