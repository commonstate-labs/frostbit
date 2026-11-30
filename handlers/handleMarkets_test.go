package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"dex/assetid"
	"dex/interfaces"
	"dex/keys"
	"dex/protocol"
)

func marketConfigTestRow(t *testing.T, prefix, base, quote string) interfaces.KVPair {
	t.Helper()
	encoded, err := protocol.EncodeMarketIdentity(base, quote)
	if err != nil {
		t.Fatal(err)
	}
	return interfaces.KVPair{Key: prefix + base + "_" + quote, Value: encoded}
}

func handleSpotMarketsWithScan(w http.ResponseWriter, scan futureOrderedScanFunc) {
	writeMarketDirectory(w, scan, "spot", keys.KeySpotMarketConfigPrefix())
}

func handleFutureMarketsWithScan(w http.ResponseWriter, scan futureOrderedScanFunc) {
	writeMarketDirectory(w, scan, "future", keys.KeyFutureMarketConfigPrefix())
}

func TestHandleSpotMarketsReturnsRegisteredPairs(t *testing.T) {
	testExplicitMarketDirectory(t, keys.KeySpotMarketConfigPrefix(), handleSpotMarketsWithScan)
}

func testExplicitMarketDirectory(t *testing.T, prefix string, handle func(http.ResponseWriter, futureOrderedScanFunc)) {
	t.Helper()
	fb := marketConfigTestRow(t, prefix, assetid.FB, assetid.ETHUSDT)
	eth := marketConfigTestRow(t, prefix, assetid.ETH, assetid.ETHUSDC)
	btcPair := assetid.BTC + "_" + assetid.ETHUSDC
	invalid := []interfaces.KVPair{
		{Key: prefix},
		{Key: prefix + btcPair},
		{Key: prefix + btcPair, Value: []byte(btcPair)},
		{Key: prefix + btcPair, Value: fb.Value},
		{Key: prefix + btcPair, Value: []byte{255}},
		marketConfigTestRow(t, keys.KeySpotLastPricePrefix(), assetid.BTC, assetid.ETHUSDC),
		marketConfigTestRow(t, prefix, "BTC", "USDT"),
		marketConfigTestRow(t, prefix, assetid.FB, "0x"+strings.ToUpper(assetid.ETHUSDC[2:])),
		marketConfigTestRow(t, prefix, "0x"+strings.Repeat("0", 64), assetid.ETHUSDC),
	}
	fbEntry := marketDirectoryEntry{Pair: assetid.FB + "_" + assetid.ETHUSDT, BaseToken: assetid.FB, QuoteToken: assetid.ETHUSDT}
	ethEntry := marketDirectoryEntry{Pair: assetid.ETH + "_" + assetid.ETHUSDC, BaseToken: assetid.ETH, QuoteToken: assetid.ETHUSDC}
	for _, tc := range []struct {
		name string
		rows []interfaces.KVPair
		want futureMarketsResponse
	}{
		{"only invalid rows", invalid, futureMarketsResponse{Pairs: []string{}, Markets: []marketDirectoryEntry{}}},
		{"sorted unique registrations", append(invalid, eth, interfaces.KVPair{Key: fb.Key}, fb, eth), futureMarketsResponse{
			Pairs: []string{fbEntry.Pair, ethEntry.Pair}, Markets: []marketDirectoryEntry{fbEntry, ethEntry},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			scans := 0
			handle(w, func(gotPrefix string, limit int, reverse bool) ([]interfaces.KVPair, error) {
				scans++
				if gotPrefix != prefix || limit != marketDirectoryLimit+1 || reverse {
					t.Fatalf("invalid directory scan: prefix=%q limit=%d reverse=%v", gotPrefix, limit, reverse)
				}
				return tc.rows, nil
			})
			var got futureMarketsResponse
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if scans != 1 || w.Code != http.StatusOK || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("scans=%d status=%d directory=%+v want=%+v", scans, w.Code, got, tc.want)
			}
		})
	}
}

func TestMarketDirectoryBounds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		prefix string
		handle func(http.ResponseWriter, futureOrderedScanFunc)
	}{
		{"spot", keys.KeySpotMarketConfigPrefix(), handleSpotMarketsWithScan},
		{"future", keys.KeyFutureMarketConfigPrefix(), handleFutureMarketsWithScan},
	} {
		rows := make([]interfaces.KVPair, marketDirectoryLimit+1)
		for i := range rows {
			rows[i] = marketConfigTestRow(t, tc.prefix, fmt.Sprintf("0x10%062x", i), assetid.ETHUSDT)
		}
		for _, n := range []int{marketDirectoryLimit - 1, marketDirectoryLimit, marketDirectoryLimit + 1} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, n), func(t *testing.T) {
				w := httptest.NewRecorder()
				scans := 0
				tc.handle(w, func(prefix string, limit int, reverse bool) ([]interfaces.KVPair, error) {
					scans++
					if prefix != tc.prefix || limit != marketDirectoryLimit+1 || reverse {
						t.Fatalf("invalid directory scan: prefix=%q limit=%d reverse=%v", prefix, limit, reverse)
					}
					return rows[:n], nil
				})
				if scans != 1 {
					t.Fatalf("scans=%d, want 1", scans)
				}
				if n > marketDirectoryLimit {
					if w.Code != http.StatusRequestEntityTooLarge {
						t.Fatalf("overflow status=%d", w.Code)
					}
					return
				}
				var got futureMarketsResponse
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if w.Code != http.StatusOK || len(got.Pairs) != n || len(got.Markets) != n {
					t.Fatalf("status=%d pairs=%d markets=%d want %d", w.Code, len(got.Pairs), len(got.Markets), n)
				}
			})
		}
	}
}
