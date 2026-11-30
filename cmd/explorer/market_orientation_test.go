package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMarketOrientationProxyUsesAllowedNode(t *testing.T) {
	calls := 0
	srv := frostUTXOProxyTestServer(explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		q := req.URL.Query()
		if req.Method != http.MethodGet || req.URL.Host != "node.example:6000" || req.URL.Path != "/market/orientation" || len(q) != 2 || q.Get("asset_a") != "br_b" || q.Get("asset_b") != "br_a" {
			t.Fatalf("unexpected upstream request: %s %s", req.Method, req.URL)
		}
		body, status := `{"pair":"br_a_br_b","base_token":"br_a","quote_token":"br_b","tokens":[{"address":"br_a","icon_url":"https://untrusted.example/icon"},{"address":"br_b"}]}`, http.StatusOK
		if calls > 1 {
			body, status = `{"error":"both market assets must be registered"}`, http.StatusNotFound
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	}))
	for _, status := range []int{http.StatusOK, http.StatusNotFound} {
		w := httptest.NewRecorder()
		srv.handleMarketOrientation(w, httptest.NewRequest(http.MethodGet, "/api/market/orientation?node=node-0&asset_a=br_b&asset_b=br_a", nil))
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "untrusted.example") {
			t.Fatalf("status=%d expected=%d body=%s", w.Code, status, w.Body.String())
		}
		if status == http.StatusOK && !strings.Contains(w.Body.String(), `"pair":"br_a_br_b"`) {
			t.Fatalf("lost canonical market: %s", w.Body.String())
		}
	}
	for _, query := range []string{"node=unlisted.example:6000&asset_a=br_b&asset_b=br_a", "node=node-0&asset_a=br_b&asset_b=br_b", "node=node-0&asset_a=br_b&asset_b=br_a&asset_b=x"} {
		w := httptest.NewRecorder()
		srv.handleMarketOrientation(w, httptest.NewRequest(http.MethodGet, "/api/market/orientation?"+query, nil))
		if w.Code != http.StatusBadRequest {
			t.Errorf("query=%s status=%d", query, w.Code)
		}
	}
	if calls != 2 || len(srv.gateway.global) != 0 || len(srv.gateway.perNode["node.example:6000"]) != 0 {
		t.Fatalf("unexpected calls or leaked gateway slots: calls=%d", calls)
	}
}
