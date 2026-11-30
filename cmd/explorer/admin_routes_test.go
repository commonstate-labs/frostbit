package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dex/config"
)

func TestExplorerAdminListenIsLoopbackOnly(t *testing.T) {
	for _, addr := range []string{"", "127.0.0.1:8081", "[::1]:8081", "localhost:8081"} {
		if err := validateExplorerAdminListenAddress(addr); err != nil {
			t.Fatalf("loopback %q: %v", addr, err)
		}
	}
	for _, addr := range []string{":8081", "0.0.0.0:8081", "[::]:8081", "192.168.1.4:8081", "198.51.100.1:8081", "admin.example:8081"} {
		if err := validateExplorerAdminListenAddress(addr); err == nil {
			t.Fatalf("non-loopback admin bind %q accepted", addr)
		}
	}
}

func TestExplorerAdminGuardRejectsRemoteEvenWithToken(t *testing.T) {
	for _, tc := range []struct {
		remote, configured, supplied string
		want                         int
	}{
		{"198.51.100.1:1234", "", "", 403},
		{"198.51.100.1:1234", "secret", "secret", 403},
		{"127.0.0.1:1234", "secret", "", 403},
		{"127.0.0.1:1234", "secret", "wrong", 403},
		{"127.0.0.1:1234", "secret", "secret", 204},
		{"127.0.0.1:1234", "", "", 204},
	} {
		called := false
		handler := newResourceGuard(4).WrapAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			if _, ok := r.Context().Deadline(); !ok {
				t.Fatal("admin deadline missing")
			}
			w.WriteHeader(http.StatusNoContent)
		}), tc.configured)
		req := httptest.NewRequest(http.MethodPost, "/api/node/pause", strings.NewReader(`{"paused":true}`))
		req.RemoteAddr = tc.remote
		req.Header.Set("X-Explorer-Admin-Token", tc.supplied)
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != tc.want || called != (tc.want == 204) || rr.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("remote=%s configured=%t tokenMatch=%t: status=%d called=%t", tc.remote, tc.configured != "", tc.configured == tc.supplied, rr.Code, called)
		}
	}
}

func TestPrivateAdminRoutesRetainOperationsWithoutMinerSigning(t *testing.T) {
	t.Setenv(config.ExplorerServiceTokenEnv, "test-service-token")
	const node = "node.example:6000"
	calls := 0
	client := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Host != node || req.Header.Get(config.ExplorerServiceTokenHeader) != "test-service-token" {
			t.Fatal("private operation bypassed configured authenticated node gateway")
		}
		if req.URL.Path != "/pause" && req.URL.Path != "/simulator/config" {
			t.Fatalf("unexpected private operation %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"ok":true,"paused":true}`)), Request: req}, nil
	})}
	srv := &server{gateway: newNodeGateway(client, []string{node}, 1), defaultNodes: []string{node}, timeout: time.Second}
	mux := http.NewServeMux()
	registerExplorerAdminRoutes(mux, srv)
	handler := newResourceGuard(4).WrapAdmin(mux, "private-token")
	for _, path := range []string{"/api/node/pause", "/api/simulator/config"} {
		req := httptest.NewRequest(http.MethodPost, path+"?node="+node, strings.NewReader(`{"paused":true}`))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("X-Explorer-Admin-Token", "private-token")
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", path, rr.Code, rr.Body.String())
		}
	}
	                                                                         
	if calls != 3 {
		t.Fatalf("private operations upstream calls=%d, want 3", calls)
	}
	for _, path := range []string{"/api/node/diagnostics", "/api/orderbook/debug", "/api/node/details", "/api/pendingblocks"} {
		if _, pattern := mux.Handler(httptest.NewRequest(http.MethodGet, path, nil)); pattern != path {
			t.Fatalf("private diagnostic route %s missing", path)
		}
	}
	for _, path := range []string{"/api/debug/toggle_miner", "/api/simulator/auth/challenge"} {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, path, nil))
		if rr.Code != http.StatusNotFound || calls != 3 {
			t.Fatalf("private signing/auth route survived: %s status=%d calls=%d", path, rr.Code, calls)
		}
	}
}

func TestPrivateAdminRejectsBrowserRequests(t *testing.T) {
	for _, headers := range []http.Header{
		{"Origin": []string{"https://untrusted.example"}},
		{"Origin": []string{"http://127.0.0.1:8081"}},
		{"Sec-Fetch-Site": []string{"cross-site"}},
		{"Sec-Fetch-Site": []string{"same-origin"}},
	} {
		handler := newResourceGuard(4).WrapAdmin(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Fatal("browser reached private admin handler")
		}), "")
		req := httptest.NewRequest(http.MethodPost, "/api/simulator/config", strings.NewReader("{}"))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header = headers
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("browser headers=%v: status=%d", headers, rr.Code)
		}
	}
}

func TestPrivateAdminGuardBodyAndConcurrencyBudgets(t *testing.T) {
	guard := newResourceGuard(4)
	entered := make(chan struct{})
	release := make(chan struct{})
	guard.gates[explorerWorkAdmin] = make(chan struct{}, 1)
	handler := guard.WrapAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		close(entered)
		<-release
		w.WriteHeader(http.StatusNoContent)
	}), "")
	request := func(body string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/api/node/pause", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1234"
		return req
	}
	oversized := httptest.NewRecorder()
	handler.ServeHTTP(oversized, request(strings.Repeat("x", int(explorerAdminBodyLimit)+1)))
	if oversized.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("admin body limit status=%d", oversized.Code)
	}
	done := make(chan struct{})
	go func() { defer close(done); handler.ServeHTTP(httptest.NewRecorder(), request("{}")) }()
	<-entered
	blocked := httptest.NewRecorder()
	handler.ServeHTTP(blocked, request("{}"))
	close(release)
	<-done
	if blocked.Code != http.StatusServiceUnavailable {
		t.Fatalf("admin concurrency limit status=%d", blocked.Code)
	}
}

func TestPrivateNodePauseRejectsMissingNodeAndReportsGatewayErrors(t *testing.T) {
	srv := &server{client: &http.Client{Transport: explorerRoundTripFunc(func(*http.Request) (*http.Response, error) { return nil, fmt.Errorf("offline") })}}
	missing := httptest.NewRecorder()
	srv.handleNodePause(missing, httptest.NewRequest(http.MethodGet, "/api/node/pause", nil))
	if missing.Code != http.StatusBadRequest {
		t.Fatalf("missing node status=%d body=%s", missing.Code, missing.Body.String())
	}
	unavailable := httptest.NewRecorder()
	srv.handleNodePause(unavailable, httptest.NewRequest(http.MethodGet, "/api/node/pause?node=node.example:6000", nil).WithContext(context.Background()))
	if unavailable.Code != http.StatusBadGateway {
		t.Fatalf("unavailable node status=%d body=%s", unavailable.Code, unavailable.Body.String())
	}
}
