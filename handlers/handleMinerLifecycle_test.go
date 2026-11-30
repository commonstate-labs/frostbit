package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMinerLifecycleRejectsMutationAndAmbiguousIdentity(t *testing.T) {
	address := "0x" + strings.Repeat("1", 40)
	hm := &HandlerManager{address: address}
	for _, tc := range []struct {
		method, query string
		code          int
	}{
		{http.MethodPost, "?address=" + address, http.StatusMethodNotAllowed},
		{http.MethodGet, "?address=bad", http.StatusBadRequest},
		{http.MethodGet, "?address=" + address + "&address=" + address, http.StatusBadRequest},
		{http.MethodGet, "?address=" + address + "&op=stop", http.StatusBadRequest},
		{http.MethodGet, "?address=" + address + "&tx_id=bad", http.StatusBadRequest},
		{http.MethodGet, "?address=" + address, http.StatusServiceUnavailable},
	} {
		w := httptest.NewRecorder()
		hm.HandleMinerLifecycle(w, httptest.NewRequest(tc.method, "/miner/status"+tc.query, nil))
		if w.Code != tc.code {
			t.Fatalf("%s %s code=%d want=%d", tc.method, tc.query, w.Code, tc.code)
		}
	}
}

func TestMinerListValidatesQueryAndMethod(t *testing.T) {
	address := "0x" + strings.Repeat("1", 40)
	hm := &HandlerManager{address: address}
	for _, tc := range []struct {
		method, query string
		code          int
	}{
		{http.MethodPost, "", http.StatusMethodNotAllowed},
		{http.MethodGet, "?state=unknown", http.StatusBadRequest},
		{http.MethodGet, "?limit=0", http.StatusBadRequest},
		{http.MethodGet, "?limit=51", http.StatusBadRequest},
		{http.MethodGet, "?limit=abc", http.StatusBadRequest},
		{http.MethodGet, "?cursor=!!!", http.StatusBadRequest},
		{http.MethodGet, "?state=all&state=active", http.StatusBadRequest},
		{http.MethodGet, "?foo=bar", http.StatusBadRequest},
		{http.MethodGet, "?state=active&limit=10", http.StatusServiceUnavailable},
	} {
		w := httptest.NewRecorder()
		hm.HandleMinerList(w, httptest.NewRequest(tc.method, "/miner/list"+tc.query, nil))
		if w.Code != tc.code {
			t.Fatalf("%s %s code=%d want=%d", tc.method, tc.query, w.Code, tc.code)
		}
	}
}
