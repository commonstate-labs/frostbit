package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func walletRPCCORSFixture(t *testing.T) (*local20WalletDeployment, *server, http.Handler, *atomic.Int32) {
	t.Helper()
	d := validatedWalletDeployment(t)
	hits := &atomic.Int32{}
	d.rpcClient.Transport = explorerRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		if r.URL.Host != d.RPCListen || r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" {
			t.Error("RPC proxy leaked browser identity or changed target")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":1,"result":"0xc3c8"}`))}, nil
	})
	s := &server{chainID: 50120, walletDeployment: d}
	mux := http.NewServeMux()
	mux.HandleFunc("/rpc", s.handleWalletRPC)
	mux.HandleFunc("/rpc/", s.handleWalletRPC)
	mux.HandleFunc("/api/wallet/action/prepare", func(w http.ResponseWriter, r *http.Request) {
		if s.checkLocal20WalletRequest(w, r) {
			_, _ = io.WriteString(w, "allowed")
		}
	})
	mux.HandleFunc("/api/wallet/network", s.handleWalletNetwork)
	mux.HandleFunc("/api/nodes", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "monitor") })
	return d, s, s.withPublicCORS(newResourceGuard(64), mux), hits
}

func TestWalletRPCExtensionOriginAndPNAMatrix(t *testing.T) {
	d, _, handler, hits := walletRPCCORSFixture(t)
	for _, tc := range []struct {
		origin  string
		allowed bool
	}{
		{"", true}, {d.PublicOrigin, true},
		{"chrome-extension://nkbihfbeogaeaoehlefnkodbefgpgknn", true},
		{"chrome-extension://mcohilncbfahbmgdjkbpemcciiolgcge", true},
		{"http://evil.example", false}, {"null", false},
		{"chrome-extension://aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", false},
		{"chrome-extension://nkbihfbeogaeaoehlefnkodbefgpgknn/", false},
		{"chrome-extension://nkbihfbeogaeaoehlefnkodbefgpgknn.attacker", false},
		{"chrome-extension://nkbihfbeogaeaoehlefnkodbefgpgknn?x=1", false},
	} {
		for _, method := range []string{http.MethodPost, http.MethodOptions} {
			before := hits.Load()
			r := httptest.NewRequest(method, d.PublicOrigin+"/rpc", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"eth_chainId","params":[]}`))
			r.Header.Set("Origin", tc.origin)
			if method == http.MethodOptions {
				r.Header.Set("Access-Control-Request-Method", "POST")
				r.Header.Set("Access-Control-Request-Headers", "content-type")
				r.Header.Set("Access-Control-Request-Private-Network", "true")
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			want := 403
			if tc.allowed {
				want = 200
				if method == http.MethodOptions {
					want = 204
				}
			}
			if w.Code != want {
				t.Fatalf("%s origin=%q status=%d body=%s", method, tc.origin, w.Code, w.Body.String())
			}
			if tc.allowed && tc.origin != "" && w.Header().Get("Access-Control-Allow-Origin") != tc.origin {
				t.Fatal("missing exact RPC allow-origin")
			}
			if tc.allowed && method == http.MethodOptions {
				if w.Header().Get("Access-Control-Allow-Private-Network") != "true" || !strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "Access-Control-Request-Private-Network") {
					t.Fatal("RPC PNA preflight response incomplete")
				}
			} else if w.Header().Get("Access-Control-Allow-Private-Network") != "" {
				t.Fatal("PNA granted without successful preflight")
			}
			wantHits := before
			if tc.allowed && method == http.MethodPost {
				wantHits++
			}
			if hits.Load() != wantHits {
				t.Fatal("preflight or rejected request contacted RPC")
			}
		}
	}
}

func TestWalletRPCExtensionExceptionDoesNotApplyToPageAPIs(t *testing.T) {
	d, s, handler, hits := walletRPCCORSFixture(t)
	for _, origin := range []string{"chrome-extension://nkbihfbeogaeaoehlefnkodbefgpgknn", "chrome-extension://mcohilncbfahbmgdjkbpemcciiolgcge"} {
		for _, target := range []string{"/api/wallet/action/prepare", "/api/wallet/network", "/api/nodes", "/rpc-other"} {
			for _, method := range []string{http.MethodPost, http.MethodOptions} {
				r := httptest.NewRequest(method, d.PublicOrigin+target, strings.NewReader(`{}`))
				r.Header.Set("Origin", origin)
				r.Header.Set("Access-Control-Request-Method", "POST")
				r.Header.Set("Access-Control-Request-Private-Network", "true")
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != 403 || w.Header().Get("Access-Control-Allow-Private-Network") != "" {
					t.Fatalf("extension escaped RPC scope %s status=%d", target, w.Code)
				}
			}
		}
		r := httptest.NewRequest("POST", d.PublicOrigin+"/api/wallet/action/prepare", nil)
		r.Header.Set("Origin", origin)
		if s.checkLocal20WalletRequest(httptest.NewRecorder(), r) {
			t.Fatal("wallet action handler accepted extension Origin")
		}
	}
	r := httptest.NewRequest("OPTIONS", d.PublicOrigin+"/api/wallet/action/prepare", nil)
	r.Header.Set("Origin", d.PublicOrigin)
	r.Header.Set("Access-Control-Request-Method", "POST")
	r.Header.Set("Access-Control-Request-Private-Network", "true")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 204 || w.Header().Get("Access-Control-Allow-Private-Network") != "" {
		t.Fatal("page API PNA policy changed")
	}
	if hits.Load() != 0 {
		t.Fatal("non-RPC rejection contacted RPC")
	}
}

func TestWalletRPCPreflightValidatesHeadersMethodAndHost(t *testing.T) {
	d, _, handler, hits := walletRPCCORSFixture(t)
	for _, origin := range []string{"", d.PublicOrigin, "chrome-extension://nkbihfbeogaeaoehlefnkodbefgpgknn"} {
		for _, tc := range []struct{ method, headers, host string }{
			{"DELETE", "content-type", d.publicHost},
			{"POST", "content-type, authorization", d.publicHost},
			{"POST", "X-Explorer-Service-Token", d.publicHost},
			{"POST", "content-type", "127.0.0.1:22558"},
			{"POST", "content-type", "attacker.example:22558"},
		} {
			r := httptest.NewRequest("OPTIONS", d.PublicOrigin+"/rpc", nil)
			r.Host = tc.host
			r.Header.Set("Origin", origin)
			r.Header.Set("X-Forwarded-Host", d.publicHost)
			r.Header.Set("X-Forwarded-For", "127.0.0.1")
			r.Header.Set("Access-Control-Request-Method", tc.method)
			r.Header.Set("Access-Control-Request-Headers", tc.headers)
			r.Header.Set("Access-Control-Request-Private-Network", "true")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != 403 || w.Header().Get("Access-Control-Allow-Private-Network") != "" {
				t.Fatalf("invalid preflight accepted: %+v status=%d", tc, w.Code)
			}
		}
	}
	for _, private := range []string{"", "false", "True", "true"} {
		r := httptest.NewRequest("OPTIONS", d.PublicOrigin+"/rpc", nil)
		r.Header.Set("Origin", d.PublicOrigin)
		r.Header.Set("Access-Control-Request-Method", "POST")
		r.Header.Set("Access-Control-Request-Private-Network", private)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 204 || (w.Header().Get("Access-Control-Allow-Private-Network") == "true") != (private == "true") {
			t.Fatalf("PNA header request=%q response=%v status=%d", private, w.Header(), w.Code)
		}
	}
	if hits.Load() != 0 {
		t.Fatal("preflight contacted upstream")
	}
}
