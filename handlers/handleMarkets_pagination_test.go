package handlers

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"testing"

	"dex/assetid"
	"dex/interfaces"
	"dex/keys"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

func TestMarketPageUsesStableSeekBeyondLegacyMaximum(t *testing.T) {
	for _, prefix := range []string{keys.KeySpotMarketConfigPrefix(), keys.KeyFutureMarketConfigPrefix()} {
		t.Run(prefix, func(t *testing.T) { checkMarketPageSeek(t, prefix) })
	}
}

func checkMarketPageSeek(t *testing.T, prefix string) {
	t.Helper()
	all := []interfaces.KVPair{{Key: prefix}}                                          
	for i := 0; i < marketDirectoryLimit+1; i++ {
		all = append(all, marketConfigTestRow(t, prefix, fmt.Sprintf("0x10%062x", i), assetid.ETHUSDT))
	}
	const pageSize = 256
	for _, n := range []int{pageSize - 1, pageSize, pageSize + 1, marketDirectoryLimit + 1} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			data := all[:n+1]
			var lastKey, cursor string
			var matches []string
			var scans, reads int
			for {
				q := url.Values{"limit": {strconv.Itoa(pageSize)}, "cursor": {cursor}}
				w := httptest.NewRecorder()
				handleMarketPage(w, httptest.NewRequest(http.MethodGet, "/?"+q.Encode(), nil), prefix, func(p, after string, limit int, reverse bool) ([]interfaces.KVPair, error) {
					scans++
					if p != prefix || after != lastKey || limit != pageSize+1 || reverse {
						t.Fatalf("bad page request prefix=%s, after=%s last=%s, limit=%d", p, after, lastKey, limit)
					}
					i := sort.Search(len(data), func(i int) bool { return data[i].Key > after })
					rows := data[i:min(i+limit, len(data))]
					reads += len(rows)
					if len(rows) > pageSize {
						lastKey = rows[pageSize-1].Key
					}
					return rows, nil
				}, nil)
				var page registeredMarketPage
				if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || w.Code != 200 {
					t.Fatalf("page HTTP=%d err=%v", w.Code, err)
				}
				for _, row := range page.Markets {
					matches = append(matches, row.Pair)
				}
				if page.NextCursor == "" {
					break
				}
				if page.NextCursor == cursor {
					t.Fatal("stalled cursor")
				}
				cursor = page.NextCursor
			}
			if len(matches) != n || scans != (len(data)+pageSize-1)/pageSize || reads != len(data)+scans-1 {
				t.Fatalf("markets=%d scans=%d reads=%d", len(matches), scans, reads)
			}
			for i, pair := range matches {
				if prefix+pair != data[i+1].Key {
					t.Fatalf("row %d skipped or duplicated", i)
				}
			}
		})
	}
}

func TestMarketPageHydratesDistinctAssetsInOneBatch(t *testing.T) {
	for _, prefix := range []string{keys.KeySpotMarketConfigPrefix(), keys.KeyFutureMarketConfigPrefix()} {
		t.Run(prefix, func(t *testing.T) { checkMarketPageHydration(t, prefix) })
	}
}

func checkMarketPageHydration(t *testing.T, prefix string) {
	t.Helper()
	rows := []interfaces.KVPair{marketConfigTestRow(t, prefix, assetid.ETHUSDT, assetid.FB), marketConfigTestRow(t, prefix, assetid.TRXUSDT, assetid.FB)}
	var reads int
	w := httptest.NewRecorder()
	handleMarketPage(w, httptest.NewRequest("GET", "/?limit=2&include_tokens=1", nil), prefix, func(p, after string, n int, reverse bool) ([]interfaces.KVPair, error) { return rows, nil }, func(ids []string) (map[string][]byte, error) {
		reads++
		if len(ids) != 3 || !sort.StringsAreSorted(ids) {
			t.Fatalf("bulk token keys %v", ids)
		}
		data, err := proto.Marshal(&pb.Token{Address: assetid.FB})
		if err != nil {
			t.Fatal(err)
		}
		return map[string][]byte{keys.KeyToken(assetid.FB): data}, nil
	})
	var page registeredMarketPage
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || reads != 1 || len(page.Markets) != 2 || page.Tokens == nil || len(*page.Tokens) != 1 || (*page.Tokens)[0].Address != assetid.FB {
		t.Fatalf("HTTP %d page %+v reads %d", w.Code, page, reads)
	}
}

func TestMarketPageRejectsAnotherRegistryCursorBeforeScan(t *testing.T) {
	spot, future := keys.KeySpotMarketConfigPrefix(), keys.KeyFutureMarketConfigPrefix()
	for _, pair := range [][2]string{{spot, future}, {future, spot}} {
		cursor := base64.RawURLEncoding.EncodeToString([]byte(pair[1] + assetid.BTC + "_" + assetid.ETHUSDC))
		w := httptest.NewRecorder()
		handleMarketPage(w, httptest.NewRequest("GET", "/?cursor="+cursor, nil), pair[0], nil, nil)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("cursor from %s accepted by %s: HTTP %d", pair[1], pair[0], w.Code)
		}
	}
}
