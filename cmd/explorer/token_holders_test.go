package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dex/cmd/explorer/indexdb"
	"dex/keys"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

func TestTokenHoldersHandlerValidationAndNotReady(t *testing.T) {
	s := &server{}
	for _, test := range []struct {
		method, url string
		status      int
		code        string
	}{
		{http.MethodPost, "/api/token/holders?asset_id=FB", 405, "METHOD_NOT_ALLOWED"},
		{http.MethodGet, "/api/token/holders", 400, "INVALID_QUERY"},
		{http.MethodGet, "/api/token/holders?asset_id=FB&limit=201", 400, "INVALID_QUERY"},
		{http.MethodGet, "/api/token/holders?asset_id=FB&limit=0", 400, "INVALID_QUERY"},
		{http.MethodGet, "/api/token/holders?asset_id=FB&limit=abc", 400, "INVALID_QUERY"},
		{http.MethodGet, "/api/token/holders?asset_id=FB&asset_id=BTC", 400, "INVALID_QUERY"},
		{http.MethodGet, "/api/token/holders?asset_id=FB&node=http://other", 400, "INVALID_QUERY"},
		{http.MethodGet, "/api/token/holders?asset_id=FB&cursor=" + strings.Repeat("x", 2049), 409, "INVALID_CURSOR"},
		{http.MethodGet, "/api/token/holders?asset_id=FB", 503, "HOLDERS_NOT_READY"},
	} {
		r := httptest.NewRequest(test.method, test.url, nil)
		w := httptest.NewRecorder()
		s.handleTokenHolders(w, r)
		var body map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != test.status || body["code"] != test.code {
			t.Fatalf("%s %s: status=%d body=%s", test.method, test.url, w.Code, w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("holder state was cacheable")
		}
	}
}

func TestTokenHoldersHandlerCurrentPageAndInvalidCursor(t *testing.T) {
	idb, err := indexdb.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer idb.Close()
	baseline := &indexdb.HolderStatePage{ProjectionVersion: 1, Height: 1, BlockID: "block-1", StateRoot: "0x" + strings.Repeat("01", 32), Family: "balance"}
	for _, owner := range []string{"0x0000000000000000000000000000000000000001", "0x0000000000000000000000000000000000000002"} {
		raw, err := proto.Marshal(&pb.TokenBalanceRecord{Address: owner, Token: "FB", Balance: &pb.TokenBalance{Balance: "300000000"}})
		if err != nil {
			t.Fatal(err)
		}
		baseline.Items = append(baseline.Items, indexdb.HolderStateItem{Key: keys.KeyBalance(owner, "FB"), ValueBase64: base64.StdEncoding.EncodeToString(raw)})
	}
	if err := idb.BeginHolderBaseline("http://local20", baseline); err != nil {
		t.Fatal(err)
	}
	if err := idb.ImportHolderBaselinePage("http://local20", "", baseline); err != nil {
		t.Fatal(err)
	}
	claims := *baseline
	claims.Family = "claim_total"
	claims.Items = nil
	if err := idb.ImportHolderBaselinePage("http://local20", "", &claims); err != nil {
		t.Fatal(err)
	}
	if err := idb.IndexBlock(&pb.Block{BlockHash: "block-1", Header: &pb.BlockHeader{Height: 1}}); err != nil {
		t.Fatal(err)
	}
	s := &server{indexDB: idb}
	w := httptest.NewRecorder()
	s.handleTokenHolders(w, httptest.NewRequest(http.MethodGet, "/api/token/holders?asset_id=FB&limit=1", nil))
	var page indexdb.TokenHoldersPage
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || !page.HasMore || len(page.Items) != 1 || page.Items[0].Total != "300000000" || page.Items[0].ClaimTotal != "0" || page.SourceNode != "http://local20" {
		t.Fatalf("page=%+v status=%d", page, w.Code)
	}
	w = httptest.NewRecorder()
	s.handleTokenHolders(w, httptest.NewRequest(http.MethodGet, "/api/token/holders?asset_id=FB&limit=1&cursor="+page.NextCursor, nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"next_cursor":""`) {
		t.Fatalf("terminal page status=%d body=%s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	s.handleTokenHolders(w, httptest.NewRequest(http.MethodGet, "/api/token/holders?asset_id=BTC&cursor="+page.NextCursor, nil))
	if w.Code != 409 {
		t.Fatalf("cross asset cursor status=%d body=%s", w.Code, w.Body.String())
	}
}
