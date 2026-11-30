package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPartialOrderHistoryKeepsVerifiedRowsAndCurrentNodePage(t *testing.T) {
	old := []explorerFutureOrderEntry{
		{OrderID: "old-open", Status: "open", CreateHeight: 285},
		{OrderID: "terminal", Status: "filled", CreateHeight: 288},
		{OrderID: "updated", Status: "open", CreateHeight: 289},
	}
	fresh := []explorerFutureOrderEntry{
		{OrderID: "new-open", Status: "open", CreateHeight: 400},
		{OrderID: "terminal", Status: "open", CreateHeight: 288},
		{OrderID: "updated", Status: "cancelled", CreateHeight: 289},
	}
	got := mergePartialFutureOrders(old, fresh, 3)
	if len(got) != 3 || got[0].OrderID != "new-open" || got[1].Status != "cancelled" || got[2].Status != "filled" {
		t.Fatalf("unexpected merged page: %+v", got)
	}
	got = mergePartialFutureOrders(old, nil, 5)
	if len(got) != 1 || got[0].OrderID != "terminal" {
		t.Fatalf("stale open survived: %+v", got)
	}
}

func TestPartialNodeOrderPageValidatesEnvelopeAndScope(t *testing.T) {
	for _, tc := range []struct {
		body string
		good bool
	}{
		{`{"orders":[{"owner":"alice","pair":"FB_USDT","order_id":"x","status":"open"}]}`, true},
		{`{"orders":[]}`, true}, {`{}`, false}, {`{"orders":[],"error":"read failure"}`, false},
		{`{"orders":[{"owner":"other","pair":"FB_USDT","order_id":"x","status":"open"}]}`, false},
		{`{"orders":[{"owner":"alice","pair":"FB_USDC","order_id":"x","status":"open"}]}`, false},
		{`{"orders":[{"owner":"alice","pair":"FB_USDT","order_id":"x","status":"filled"}]}`, false},
	} {
		up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/future/myorders" || r.URL.Query().Get("address") != "alice" || r.URL.Query().Get("limit") != "1" {
				t.Errorf("unexpected request: %s", r.URL)
			}
			fmt.Fprint(w, tc.body)
		}))
		host := strings.TrimPrefix(up.URL, "https://")
		s := &server{client: up.Client(), allowedNodes: map[string]struct{}{host: {}}}
		_, err := s.nodeFutureOrderPage(context.Background(), host, "alice", "FB_USDT", "open", 1)
		up.Close()
		if (err == nil) != tc.good {
			t.Fatalf("body=%s err=%v", tc.body, err)
		}
	}
}
