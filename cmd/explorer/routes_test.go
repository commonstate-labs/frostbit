package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dex/pb"
	"dex/txverify"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

var removedPublicControlPaths = []string{
	"/api/simulator/auth/status", "/api/simulator/auth/challenge",
	"/api/simulator/auth/verify", "/api/simulator/auth/logout",
	"/api/simulator/config", "/api/node/pause", "/api/debug/toggle_miner",
	"/api/operator/node/diagnostics", "/api/node/diagnostics", "/api/orderbook/debug",
	"/api/node/details", "/api/pendingblocks",
}

func TestPublicRoutesDoNotExposeOperatorControls(t *testing.T) {
	var upstream atomic.Int64
	for _, count := range []int{21, 22, 23, 1025} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			nodes := make([]string, count)
			for i := range nodes {
				nodes[i] = fmt.Sprintf("node-%d.example:6000", i)
			}
			client := &http.Client{Transport: explorerRoundTripFunc(func(*http.Request) (*http.Response, error) {
				upstream.Add(1)
				return nil, fmt.Errorf("removed control reached upstream")
			})}
			srv := &server{gateway: newNodeGateway(client, nodes, 2), defaultNodes: nodes}
			mux := http.NewServeMux()
			registerExplorerPublicRoutes(mux, srv, &wsHub{})
			mux.HandleFunc("/", func(http.ResponseWriter, *http.Request) { t.Fatal("API request reached static file serving") })
			for _, path := range removedPublicControlPaths {
				for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodOptions} {
					req := httptest.NewRequest(method, path+"?node=node-0.example:6000&op=join", strings.NewReader(`{"paused":true}`))
					                                                           
					                                           
					req.Header.Set("X-Explorer-CSRF-Token", "old-session")
					req.Header.Set("X-Explorer-Admin-Token", "private-token")
					req.AddCookie(&http.Cookie{Name: "frostbit_simulator_session_dev", Value: "old-session"})
					rr := httptest.NewRecorder()
					mux.ServeHTTP(rr, req)
					if rr.Code != http.StatusNotFound {
						t.Fatalf("%s %s: status=%d, want 404", method, path, rr.Code)
					}
				}
			}
		})
	}
	if got := upstream.Load(); got != 0 {
		t.Fatalf("removed routes caused %d upstream calls, want zero at every node scale", got)
	}
}

func TestPublicRoutesRetainMinerCLIAndUserWalletAPIs(t *testing.T) {
	mux := http.NewServeMux()
	registerExplorerPublicRoutes(mux, &server{}, &wsHub{})
	for _, path := range []string{
		"/api/future/markets/hot", "/api/future/markets/search",
		"/api/miner/status", "/api/address", "/api/wallet/nonce", "/api/wallet/submittx", "/api/wallet/receipt",
		"/api/wallet/action/prepare", "/api/wallet/action/submit", "/api/wallet/deposit-address",
		"/api/wallet/witness/prepare", "/api/wallet/witness/submit", "/api/summary", "/api/orderbook",
	} {
		if _, pattern := mux.Handler(httptest.NewRequest(http.MethodGet, path, nil)); pattern != path {
			t.Fatalf("required public route %s registered as %q", path, pattern)
		}
	}
}

func TestPublicWebSocketRejectsRetiredNodeDiagnostics(t *testing.T) {
	client := &http.Client{Transport: explorerRoundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("retired WebSocket topic reached upstream")
		return nil, fmt.Errorf("unexpected upstream")
	})}
	srv := &server{gateway: newNodeGateway(client, []string{"node.example:6000"}, 1), timeout: time.Second}
	hub := &wsHub{srv: srv}
	for _, topic := range []string{"pending_blocks", "node_details", "node_diagnostics"} {
		if isAllowedWSTopic(topic) {
			t.Fatalf("private diagnostic topic %q is public", topic)
		}
		if payload := hub.fetchTopicData(topic, []byte(`{"node":"node.example:6000"}`)); len(payload.data) != 0 {
			t.Fatalf("private diagnostic topic %q returned payload", topic)
		}
	}
	if !isAllowedWSTopic("summary") || !isAllowedWSTopic("recent_blocks") {
		t.Fatal("public network monitoring topics were removed")
	}
}

func TestPublicMinerStatusNeedsNoWalletAndCannotMutate(t *testing.T) {
	const node = "node.example:6000"
	address := "0x" + strings.Repeat("1", 40)
	calls := 0
	client := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != http.MethodGet || req.URL.Path != "/miner/status" || req.URL.Query().Get("address") != address {
			t.Fatalf("unexpected upstream: %s %s", req.Method, req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"consistent":true}`)), Request: req}, nil
	})}
	srv := &server{gateway: newNodeGateway(client, []string{node}, 1), defaultNodes: []string{node}, timeout: time.Second}
	mux := http.NewServeMux()
	registerExplorerPublicRoutes(mux, srv, &wsHub{})
	for _, tc := range []struct {
		method, query string
		status        int
	}{
		{http.MethodGet, "?address=" + address, http.StatusOK},
		{http.MethodPost, "?address=" + address, http.StatusMethodNotAllowed},
		{http.MethodGet, "?address=" + address + "&op=stop", http.StatusBadRequest},
	} {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(tc.method, "/api/miner/status"+tc.query, nil))
		if rr.Code != tc.status {
			t.Fatalf("%s %s: %d %s", tc.method, tc.query, rr.Code, rr.Body.String())
		}
	}
	if calls != 1 {
		t.Fatalf("status/mutation upstream calls=%d, want one read", calls)
	}
}

func TestPublicWalletRelaysLocallySignedMinerTxUnchanged(t *testing.T) {
	km := utils.NewKeyManager()
	if err := km.InitKey(strings.Repeat("0", 63) + "1"); err != nil {
		t.Fatal(err)
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: &pb.MinerTx{
		Base: &pb.BaseMessage{FromAddress: km.GetAddress(), ChainId: 50120, Nonce: 7, Fee: "1000"}, Op: pb.OrderOp_REMOVE,
	}}}
	if _, err := txverify.SignWithKeyManager(tx, km); err != nil {
		t.Fatal(err)
	}
	raw, err := proto.Marshal(tx)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	client := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		body, _ := io.ReadAll(req.Body)
		if req.Method != http.MethodPost || req.URL.Path != "/tx" || !bytes.Equal(body, raw) || req.Header.Get("X-DEX-Wait-Admission") != "1" {
			t.Fatalf("signed transaction changed or admission wait missing: %s %s", req.Method, req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Request: req}, nil
	})}
	srv := &server{gateway: newNodeGateway(client, []string{"node.example:6000"}, 1), defaultNodes: []string{"node.example:6000"}, timeout: time.Second}
	mux := http.NewServeMux()
	registerExplorerPublicRoutes(mux, srv, &wsHub{})
	payload, _ := json.Marshal(walletSubmitTxRequest{Node: "node.example:6000", Tx: base64.StdEncoding.EncodeToString(raw)})
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/wallet/submittx", bytes.NewReader(payload)))
	var response walletSubmitTxResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil || !response.Ok || calls != 1 {
		t.Fatalf("CLI transaction relay failed: status=%d body=%s calls=%d", rr.Code, rr.Body.String(), calls)
	}
}
