package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dex/assetid"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

func TestSpotSearchEntireRegistryAndPageCache(t *testing.T) {
	checkSearchEntireRegistryAndPageCache(t, "spot", (*server).handleSpotMarketSearch)
}

func TestFutureSearchEntireRegistryAndPageCache(t *testing.T) {
	checkSearchEntireRegistryAndPageCache(t, "future", (*server).handleFutureMarketSearch)
}

func checkSearchEntireRegistryAndPageCache(t *testing.T, kind string, handle func(*server, http.ResponseWriter, *http.Request)) {
	t.Helper()
	const count = 4097
	var pages, tokenRequests atomic.Int32
	var pairs []tradingPairInfo
	for i := 0; i < count; i++ {
		base := fmt.Sprintf("0x10%062x", i)
		pairs = append(pairs, tradingPairInfo{Pair: base + "_" + assetid.FB, BaseToken: base, QuoteToken: assetid.FB})
	}
	last := pairs[len(pairs)-1]
	metadata := func(name, symbol string) *pb.TokenMetadata {
		return &pb.TokenMetadata{Version: 1, Decimals: proto.Uint32(6), Name: name, Symbol: symbol}
	}
	tokenRows := []tradingPairToken{
		{Address: last.BaseToken, Type: "native", Metadata: metadata("远端资产", "TAIL")},
		{Address: assetid.FB, Type: "system", Metadata: metadata("Frostbit", "FB")},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/listtokens", func(w http.ResponseWriter, r *http.Request) {
		tokenRequests.Add(1)
		_ = json.NewEncoder(w).Encode(tokenRows)
	})
	mux.HandleFunc("/"+kind+"/markets", func(w http.ResponseWriter, r *http.Request) {
		pages.Add(1)
		offset, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
		n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		end := min(len(pairs), offset+n)
		m := map[string]any{"markets": pairs[offset:end]}
		if end < len(pairs) {
			m["next_cursor"] = strconv.Itoa(end)
		}
		_ = json.NewEncoder(w).Encode(m)
	})
	node := httptest.NewTLSServer(mux)
	defer node.Close()
	address := strings.TrimPrefix(node.URL, "https://")
	s := &server{client: node.Client(), timeout: time.Minute, defaultNodes: []string{address}, spotAssets: []spotListedAsset{{AssetID: assetid.FB, Label: "FB", Source: "Frostbit"}}}
	search := func(query, cursor string, limit int) (int, spotSearchResult) {
		q := url.Values{"q": {query}, "node": {address}, "limit": {strconv.Itoa(limit)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		w := httptest.NewRecorder()
		handle(s, w, httptest.NewRequest("GET", "/api/"+kind+"/markets/search?"+q.Encode(), nil))
		var result spotSearchResult
		if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil {
			t.Fatal(e)
		}
		if w.Code != 200 && cursor == "" {
			t.Fatalf("search HTTP=%d: %s", w.Code, w.Body.String())
		}
		return w.Code, result
	}
	for _, query := range []string{"tail", "远端", "FB/TAIL", last.BaseToken, last.Pair} {
		_, result := search(query, "", 10)
		if len(result.Pairs) != 1 || result.Pairs[0] != last || len(result.Tokens) != 2 {
			t.Fatalf("%q -> %+v", query, result)
		}
	}
	_, first := search("FB", "", 100)
	if len(first.Pairs) != 100 || first.NextCursor == "" {
		t.Fatalf("first page rows=%d cursor=%q", len(first.Pairs), first.NextCursor)
	}
	_, second := search("FB", first.NextCursor, 100)
	if len(second.Pairs) != 100 || second.Pairs[0].Pair != pairs[100].Pair {
		t.Fatalf("wrong second page %+v", second.Pairs[:1])
	}
	if code, _ := search("TAIL", first.NextCursor, 100); code != 400 {
		t.Fatalf("cross-query cursor HTTP=%d", code)
	}
	if pages.Load() != (count+spotDirectoryNodePage-1)/spotDirectoryNodePage || tokenRequests.Load() != 1 {
		t.Fatalf("market prefix page reads=%d; token downloads=%d", pages.Load(), tokenRequests.Load())
	}
}

func TestSpotSearchSameSymbolAndExactContract(t *testing.T) {
	d := &spotMarketDirectory{terms: make(map[string]*marketPostings), assets: make(map[string]*marketSearchAsset)}
	tokens := newTradingTokenDirectory()
	fake := "0x" + strings.Repeat("a", 64)
	trxContract := "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t"
	for _, token := range []tradingPairToken{
		{Address: fake, Type: "native", Metadata: &pb.TokenMetadata{Version: 1, Decimals: proto.Uint32(6), Symbol: "USDT", Name: assetid.TRXUSDT}},
		{Address: assetid.TRXUSDT, Type: "bridged", NativeChain: "trx", NativeContract: trxContract},
	} {
		if err := tokens.add(token); err != nil {
			t.Fatal(err)
		}
	}
	list := map[string]spotListedAsset{assetid.FB: {AssetID: assetid.FB, Label: "FB"}, assetid.TRXUSDT: {AssetID: assetid.TRXUSDT, Label: "TRX.USDT", Source: "TRON"}}
	for _, sides := range [][2]string{{assetid.FB, fake}, {assetid.TRXUSDT, assetid.FB}} {
		err := d.add(tradingPairInfo{Pair: sides[0] + "_" + sides[1], BaseToken: sides[0], QuoteToken: sides[1]}, tokens, list)
		if err != nil {
			t.Fatal(err)
		}
	}
	first, err := d.page(marketDirectorySource{node: "node", kind: "spot"}, searchQueryKey("USDT"), "", 1)
	if err != nil || len(first.Pairs) != 1 || first.Pairs[0].BaseToken != assetid.TRXUSDT || first.NextCursor == "" {
		t.Fatalf("listed match should precede lookalikes: %+v %v", first, err)
	}
	second, err := d.page(marketDirectorySource{node: "node", kind: "spot"}, searchQueryKey("USDT"), first.NextCursor, 1)
	if err != nil || len(second.Pairs) != 1 || second.Pairs[0].QuoteToken != fake || second.NextCursor != "" {
		t.Fatalf("unlisted match skipped: %+v %v", second, err)
	}
	for _, q := range []string{assetid.TRXUSDT, "id:" + assetid.TRXUSDT, trxContract, "trx:" + trxContract, "TRON", "TRX.USDT/FB"} {
		result, err := d.page(marketDirectorySource{node: "node", kind: "spot"}, searchQueryKey(q), "", 10)
		if err != nil || len(result.Pairs) != 1 || result.Pairs[0].BaseToken != assetid.TRXUSDT {
			t.Fatalf("identity lookup %q -> %+v %v", q, result, err)
		}
	}
	result, _ := d.page(marketDirectorySource{node: "node", kind: "spot"}, searchQueryKey(strings.ToLower(trxContract)), "", 10)
	if len(result.Pairs) != 0 {
		t.Fatal("TRON contracts are case-sensitive")
	}
}

func BenchmarkSpotSearchLongTail(b *testing.B) {
	for _, n := range []int{4097, 65536} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			d := &spotMarketDirectory{terms: make(map[string]*marketPostings), assets: make(map[string]*marketSearchAsset)}
			tokens := newTradingTokenDirectory()
			listed := map[string]spotListedAsset{assetid.FB: {AssetID: assetid.FB, Label: "FB", Source: "Frostbit"}}
			var last string
			for i := range n {
				last = fmt.Sprintf("0x10%062x", i)
				p := tradingPairInfo{Pair: last + "_" + assetid.FB, BaseToken: last, QuoteToken: assetid.FB}
				if err := d.add(p, tokens, listed); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(d.bytes)/(1<<20), "index-MiB")
			b.Run("search", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					page, err := d.page(marketDirectorySource{node: "node", kind: "spot"}, searchQueryKey(last), "", 25)
					if err != nil || len(page.Pairs) != 1 {
						b.Fatalf("rows=%d err=%v", len(page.Pairs), err)
					}
				}
			})
			b.Run("scan", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					count := 0
					for _, p := range d.pairs {
						if p.BaseToken == last || p.QuoteToken == last {
							count++
						}
					}
					if count != 1 {
						b.Fatal(count)
					}
				}
			})
		})
	}
}

func TestSpotSearchBoundedContinuationBeyondCacheBudgets(t *testing.T) {
	const count = 3*spotDirectoryNodePage + 5
	pairs := make([]tradingPairInfo, count)
	for i := range pairs {
		id := fmt.Sprintf("0x10%062x", i)
		pairs[i] = tradingPairInfo{Pair: id + "_" + assetid.FB, BaseToken: id, QuoteToken: assetid.FB}
	}
	fake, real, tail := pairs[0].BaseToken, pairs[len(pairs)-2].BaseToken, pairs[len(pairs)-1].BaseToken
	metadata := func(id, symbol string) tradingPairToken {
		return tradingPairToken{Address: id, Type: "native", Metadata: &pb.TokenMetadata{Version: 1, Decimals: proto.Uint32(6), Symbol: symbol, Name: symbol}}
	}
	var reads, tokenDownloads atomic.Int32
	node := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/spot/markets" {
			tokenDownloads.Add(1)
			http.Error(w, "only page-local assets are available", 501)
			return
		}
		reads.Add(1)
		q := r.URL.Query()
		if q.Get("include_tokens") != "1" {
			t.Error("missing page-local identity request")
		}
		n, _ := strconv.Atoi(q.Get("limit"))
		if n != spotDirectoryNodePage {
			t.Errorf("unexpected node page size %d", n)
			return
		}
		start, _ := strconv.Atoi(q.Get("cursor"))
		if start > len(pairs) {
			http.Error(w, "invalid start", 400)
			return
		}
		end := min(len(pairs), start+n)
		page := spotDirectoryResponse{Markets: pairs[start:end], Tokens: []tradingPairToken{}}
		for _, p := range page.Markets {
			switch p.BaseToken {
			case fake, real:
				page.Tokens = append(page.Tokens, metadata(p.BaseToken, "USD"))
			case tail:
				page.Tokens = append(page.Tokens, metadata(tail, "END"))
			}
		}
		if end < len(pairs) {
			page.NextCursor = strconv.Itoa(end)
		}
		_ = json.NewEncoder(w).Encode(page)
	}))
	defer node.Close()
	address := strings.TrimPrefix(node.URL, "https://")
	s := &server{client: node.Client(), defaultNodes: []string{address}, timeout: 3 * time.Second, spotAssets: []spotListedAsset{{AssetID: real, Label: "USD"}, {AssetID: assetid.FB, Label: "FB"}}}
	for _, b := range []struct {
		weight int64
		pages  int
	}{{1, 100}, {spotDirectoryMaxBytes, 1}} {
		before := reads.Load()
		if _, err := s.buildMarketDirectory(t.Context(), marketDirectorySource{node: address, kind: "spot"}, b.weight, b.pages); !errors.Is(err, errMarketDirectoryBudget) || reads.Load()-before != 1 {
			t.Fatalf("cache budget %+v read %d pages: %v", b, reads.Load()-before, err)
		}
	}
	s.spotMarketScanUntil.Store(address, time.Now().Add(time.Hour))
	request := func(q, cursor string, limit int) (int, spotSearchResult) {
		before := reads.Load()
		params := url.Values{"node": {address}, "q": {q}, "cursor": {cursor}, "limit": {strconv.Itoa(limit)}}
		w := httptest.NewRecorder()
		s.handleSpotMarketSearch(w, httptest.NewRequest("GET", "/api/spot/markets/search?"+params.Encode(), nil))
		if delta := reads.Load() - before; delta > spotSearchScanPages {
			t.Fatalf("one request read %d upstream pages", delta)
		}
		var result spotSearchResult
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return w.Code, result
	}
	for _, tc := range []struct {
		q    string
		want []string
	}{{tail, []string{tail}}, {"EN", []string{tail}}, {pairs[count-1].Pair, []string{tail}}, {"USD", []string{real, fake}}, {"BAD", nil}} {
		var got []string
		cursor := ""
		for calls := 0; ; calls++ {
			status, result := request(tc.q, cursor, 1)
			if status != 200 || calls > 10 {
				t.Fatalf("q=%s page=%d status=%d cursor=%q", tc.q, calls, status, cursor)
			}
			if calls == 0 && (result.NextCursor == "" || len(result.Pairs) != 0) {
				t.Fatalf("missing continuation for empty first page: %+v", result)
			}
			for _, p := range result.Pairs {
				if len(result.Tokens) != 2 {
					t.Fatalf("missing pair identities: %+v", result)
				}
				got = append(got, p.BaseToken)
			}
			if result.NextCursor == "" {
				break
			}
			if result.NextCursor == cursor {
				t.Fatal("stalled browser cursor")
			}
			if code, _ := request("different", result.NextCursor, 1); code != 400 {
				t.Fatalf("cross-query cursor HTTP=%d", code)
			}
			cursor = result.NextCursor
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("q=%q got=%v want=%v", tc.q, got, tc.want)
		}
	}

	                                                                           
	                                                                     
	oldCursor := fmt.Sprintf("%s0:%s", (marketDirectorySource{node: address, kind: "spot"}).pagePrefix(searchQueryKey("FB")), pairs[spotDirectoryNodePage+3].Pair)
	code, next := request("FB", oldCursor, 1)
	if code != 200 || len(next.Pairs) != 1 || next.Pairs[0] != pairs[spotDirectoryNodePage+4] || next.NextCursor == "" {
		t.Fatalf("indexed to streaming cursor: %+v", next)
	}
	_, again := request("FB", next.NextCursor, 1)
	if len(again.Pairs) != 1 || again.Pairs[0] != pairs[spotDirectoryNodePage+5] {
		t.Fatalf("in-page resume: %+v", again)
	}
	if tokenDownloads.Load() != 0 {
		t.Fatalf("fetched the entire token directory %d times", tokenDownloads.Load())
	}
}

func TestSpotSearchColdRequestServesPageWhileBuilding(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	returned := make(chan struct{})
	node := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			defer close(returned)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		id := fmt.Sprintf("0x10%062x", 1)
		_ = json.NewEncoder(w).Encode(spotDirectoryResponse{Markets: []tradingPairInfo{{Pair: id + "_" + assetid.FB, BaseToken: id, QuoteToken: assetid.FB}}, Tokens: []tradingPairToken{}})
	}))
	defer node.Close()
	defer func() { close(release); <-returned }()
	address := strings.TrimPrefix(node.URL, "https://")
	s := &server{client: node.Client(), defaultNodes: []string{address}, timeout: 2 * time.Second, spotAssets: []spotListedAsset{{AssetID: assetid.FB, Label: "FB"}}}
	w := httptest.NewRecorder()
	s.handleSpotMarketSearch(w, httptest.NewRequest("GET", "/api/spot/markets/search?node="+address, nil))
	var result spotSearchResult
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || len(result.Pairs) != 1 || calls.Load() != 2 {
		t.Fatalf("cold search HTTP=%d rows=%d upstream calls=%d", w.Code, len(result.Pairs), calls.Load())
	}
}

func TestMarketSearchScopesRegistryCacheAndBothCursorModes(t *testing.T) {
	const count = 2
	var spotReads, futureReads atomic.Int32
	makePage := func(start int) spotDirectoryResponse {
		page := spotDirectoryResponse{Tokens: []tradingPairToken{}}
		for i := range count {
			base := fmt.Sprintf("0x10%062x", start+i)
			page.Markets = append(page.Markets, tradingPairInfo{Pair: base + "_" + assetid.FB, BaseToken: base, QuoteToken: assetid.FB})
		}
		return page
	}
	spot, future := makePage(1), makePage(3)
	mux := http.NewServeMux()
	serve := func(page spotDirectoryResponse, calls *atomic.Int32) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.URL.Query().Get("include_tokens") != "1" || r.URL.Query().Get("limit") != strconv.Itoa(spotDirectoryNodePage) {
				t.Error("missing bounded market + token request")
			}
			_ = json.NewEncoder(w).Encode(page)
		}
	}
	mux.HandleFunc("/spot/markets", serve(spot, &spotReads))
	mux.HandleFunc("/future/markets", serve(future, &futureReads))
	node := httptest.NewTLSServer(mux)
	defer node.Close()
	addr := strings.TrimPrefix(node.URL, "https://")
	s := &server{client: node.Client(), defaultNodes: []string{addr}, timeout: 3 * time.Second}
	request := func(handler http.HandlerFunc, cursor string) (int, spotSearchResult) {
		t.Helper()
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest("GET", "/?"+url.Values{"cursor": {cursor}, "limit": {"1"}}.Encode(), nil))
		var result spotSearchResult
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return w.Code, result
	}
	check := func(handler http.HandlerFunc, cursor string, want tradingPairInfo) string {
		t.Helper()
		code, page := request(handler, cursor)
		if code != 200 || len(page.Pairs) != 1 || page.Pairs[0] != want {
			t.Fatalf("wrong scoped page %d %+v, want %+v", code, page, want)
		}
		return page.NextCursor
	}
	spotCursor := check(s.handleSpotMarketSearch, "", spot.Markets[0])
	futureCursor := check(s.handleFutureMarketSearch, "", future.Markets[0])
	if spotCursor == "" || futureCursor == "" || spotCursor == futureCursor {
		t.Fatal("missing or shared scope cursor")
	}
	if code, _ := request(s.handleSpotMarketSearch, futureCursor); code != 400 {
		t.Fatal("spot accepted indexed future cursor")
	}
	if code, _ := request(s.handleFutureMarketSearch, spotCursor); code != 400 {
		t.Fatal("future accepted indexed spot cursor")
	}
	check(s.handleSpotMarketSearch, spotCursor, spot.Markets[1])
	check(s.handleFutureMarketSearch, futureCursor, future.Markets[1])
	if spotReads.Load() != 1 || futureReads.Load() != 1 {
		t.Fatalf("cache isolation spot=%d future=%d", spotReads.Load(), futureReads.Load())
	}
	                                                                     
	source := marketDirectorySource{node: addr, kind: "future"}
	s.spotMarketScanUntil.Store(source.cacheKey(), time.Now().Add(time.Hour))
	streamCursor := check(s.handleFutureMarketSearch, "", future.Markets[0])
	if streamCursor == "" || streamCursor == futureCursor {
		t.Fatal("expected a streaming continuation")
	}
	check(s.handleFutureMarketSearch, streamCursor, future.Markets[1])
	if code, _ := request(s.handleSpotMarketSearch, streamCursor); code != 400 {
		t.Fatal("spot accepted streaming future cursor")
	}
	check(s.handleSpotMarketSearch, "", spot.Markets[0])
	if spotReads.Load() != 1 || futureReads.Load() != 3 {
		t.Fatalf("fallback isolation spot=%d future=%d", spotReads.Load(), futureReads.Load())
	}
}

func TestMarketDiscoveryMissingMetadataDoesNotClaimNativeOrigin(t *testing.T) {
	tokens := newTradingTokenDirectory()
	if err := tokens.add(tradingPairToken{Address: assetid.BTC}); err != nil {
		t.Fatal(err)
	}
	pair := tradingPairInfo{Pair: assetid.BTC + "_" + assetid.ETHUSDC, BaseToken: assetid.BTC, QuoteToken: assetid.ETHUSDC}
	d := &spotMarketDirectory{assets: make(map[string]*marketSearchAsset), terms: make(map[string]*marketPostings)}
	if err := d.add(pair, tokens, nil); err != nil {
		t.Fatal(err)
	}
	rows := tokensReferencedByPairs(tokens, []tradingPairInfo{pair})
	if len(rows) != 2 {
		t.Fatalf("missing market sides: %+v", rows)
	}
	for _, row := range rows {
		if row.Type != "unknown" || row.NativeChain != "" || d.assets[row.Address].token.Type != "unknown" {
			t.Fatalf("unconfirmed origin in hot/search metadata for %s: %+v, %+v", row.Address, row, d.assets[row.Address].token)
		}
	}
}

func TestFutureMarketDirectoryMergesOracleMarketsAcrossMultiplePages(t *testing.T) {
	p1Base := fmt.Sprintf("0x10%062x", 1)
	p2Base := fmt.Sprintf("0x20%062x", 2)
	page1Pair := tradingPairInfo{Pair: p1Base + "_" + assetid.ETHDAI, BaseToken: p1Base, QuoteToken: assetid.ETHDAI}
	page2Pair := tradingPairInfo{Pair: p2Base + "_" + assetid.ETHDAI, BaseToken: p2Base, QuoteToken: assetid.ETHDAI}
	daiTok := tradingPairToken{Address: assetid.ETHDAI, Type: "bridged", Metadata: &pb.TokenMetadata{Version: 1, Decimals: proto.Uint32(18), Symbol: "DAI", Name: "ETH.DAI"}}

	mux := http.NewServeMux()
	mux.HandleFunc("/future/markets", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cursor") == "" {
			_ = json.NewEncoder(w).Encode(spotDirectoryResponse{Markets: []tradingPairInfo{page1Pair}, Tokens: []tradingPairToken{daiTok}, NextCursor: "p2"})
			return
		}
		_ = json.NewEncoder(w).Encode(spotDirectoryResponse{Markets: []tradingPairInfo{page2Pair}, Tokens: []tradingPairToken{daiTok}})
	})
	mux.HandleFunc("/oracle/markets", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"markets": []oracleDirectoryMarket{
			{Pair: "AAPL_" + assetid.ETHDAI, BaseCode: "AAPL", QuoteToken: assetid.ETHDAI, Status: "ORACLE_MARKET_ACTIVE"},
			{Pair: "BTC_" + assetid.ETHDAI, BaseCode: "BTC", QuoteToken: assetid.ETHDAI, Status: "ORACLE_MARKET_ACTIVE"},
			{Pair: "OLD_" + assetid.ETHDAI, BaseCode: "OLD", QuoteToken: assetid.ETHDAI, Status: "ORACLE_MARKET_DELISTED"},
		}})
	})
	node := httptest.NewTLSServer(mux)
	defer node.Close()
	addr := strings.TrimPrefix(node.URL, "https://")
	s := &server{client: node.Client(), timeout: time.Second, defaultNodes: []string{addr}}
	d, err := s.buildMarketDirectory(t.Context(), marketDirectorySource{node: addr, kind: "future"}, spotDirectoryMaxBytes, 10)
	if err != nil {
		t.Fatalf("buildMarketDirectory failed: %v", err)
	}
	want := []string{page1Pair.Pair, page2Pair.Pair, "AAPL_" + assetid.ETHDAI, "BTC_" + assetid.ETHDAI}
	got := make([]string, len(d.pairs))
	for i, p := range d.pairs {
		got[i] = p.Pair
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got pairs=%v, want=%v", got, want)
	}
}
