package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dex/pb"

	"google.golang.org/protobuf/proto"
)

func TestWalletSubmitWaitsForAdmissionAndReturnsNodeError(t *testing.T) {
	txBytes, err := proto.Marshal(&pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{TxId: "tx-conflict"}, To: "recipient", TokenAddress: "FB", Amount: "1",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/tx" {
			t.Fatalf("node path = %q", req.URL.Path)
		}
		if got := req.Header.Get("X-DEX-Wait-Admission"); got != "1" {
			t.Fatalf("wait admission header = %q", got)
		}
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Status:     "500 Internal Server Error",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("Failed to submit tx: txpool admission rejected: account nonce already pending\n")),
			Request:    req,
		}, nil
	})}
	srv := &server{
		client:       client,
		timeout:      time.Second,
		defaultNodes: []string{"node.example:19000"},
		allowedNodes: map[string]struct{}{"node.example:19000": {}},
	}
	body, err := json.Marshal(walletSubmitTxRequest{Node: "node.example:19000", Tx: base64.StdEncoding.EncodeToString(txBytes)})
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	srv.handleWalletSubmitTx(recorder, httptest.NewRequest(http.MethodPost, "/api/wallet/submittx", bytes.NewReader(body)))

	var response walletSubmitTxResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Ok || response.TxID != "" || !strings.Contains(response.Error, "account nonce already pending") {
		t.Fatalf("response = %+v", response)
	}
}

func TestWalletSubmitReturnsDecodedTxID(t *testing.T) {
	txBytes, err := proto.Marshal(&pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{TxId: "0xreal-tx-id"}, To: "recipient", TokenAddress: "FB", Amount: "1",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("ok")), Request: req}, nil
	})}
	srv := &server{
		client:       client,
		timeout:      time.Second,
		defaultNodes: []string{"node.example:19000"},
		allowedNodes: map[string]struct{}{"node.example:19000": {}},
	}
	body := `{"node":"node.example:19000","tx":"` + base64.StdEncoding.EncodeToString(txBytes) + `","tx_id":"0xforged"}`
	rec := httptest.NewRecorder()
	srv.handleWalletSubmitTx(rec, httptest.NewRequest(http.MethodPost, "/api/wallet/submittx", strings.NewReader(body)))
	var resp walletSubmitTxResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Ok || resp.Error != "" || resp.TxID != "0xreal-tx-id" {
		t.Fatalf("response = %+v", resp)
	}
}

func TestWalletNoncePendingNoncePolicy(t *testing.T) {
	const (
		evmAddr     = "0xf1b0000000000000000000000000000000000001"
		sessionAddr = "session:0123456789abcdef0123456789abcdef"
		nodeAddr    = "127.0.0.1:19000"
		publicHost  = "frostbit.io"
	)
	newSrv := func(rt func(*http.Request) (*http.Response, error)) *server {
		return &server{
			client:       &http.Client{Transport: explorerRoundTripFunc(rt)},
			timeout:      time.Second,
			chainID:      51025,
			serviceToken: "0123456789abcdef0123456789abcdef",
			defaultNodes: []string{nodeAddr},
			allowedNodes: map[string]struct{}{nodeAddr: {}},
			walletDeployment: &local20WalletDeployment{
				SchemaVersion: 1, ChainID: 51025, PublicOrigin: "https://" + publicHost,
				WalletNode: nodeAddr, publicHost: publicHost,
			},
		}
	}
	call := func(srv *server, addr string) (int, map[string]any, string) {
		body, _ := json.Marshal(walletNonceRequest{Address: addr})
		req := httptest.NewRequest(http.MethodPost, "https://"+publicHost+"/api/wallet/nonce", bytes.NewReader(body))
		req.Host = publicHost
		rec := httptest.NewRecorder()
		srv.handleWalletNonce(rec, req)
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return rec.Code, out, rec.Body.String()
	}

	                                                                                        
	var paths []string
	srv := newSrv(func(req *http.Request) (*http.Response, error) {
		paths = append(paths, req.URL.Path)
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"latest":"0","pending":"0"}`)), Request: req}, nil
	})
	code, out, raw := call(srv, evmAddr)
	if code != 200 || len(paths) != 1 || paths[0] != "/local20/evm/nonce" || !strings.Contains(raw, `"pending_nonce":0`) || out["nonce"] != float64(0) {
		t.Fatalf("evm zero pending: code=%d paths=%v raw=%s", code, paths, raw)
	}

	                                                                                       
	for _, reply := range []struct {
		status int
		body   string
	}{
		{http.StatusNotFound, "not found"},
		{http.StatusForbidden, "forbidden"},
		{http.StatusOK, `{"latest":"5","pending":"4"}`},
		{http.StatusOK, `not-json`},
	} {
		paths = nil
		srv = newSrv(func(req *http.Request) (*http.Response, error) {
			paths = append(paths, req.URL.Path)
			if req.URL.Path == "/local20/evm/nonce" {
				return &http.Response{StatusCode: reply.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(reply.body)), Request: req}, nil
			}
			encoded, _ := proto.Marshal(&pb.GetAccountResponse{Account: &pb.Account{Address: evmAddr, Nonce: 5}})
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(encoded)), Request: req}, nil
		})
		_, out, raw = call(srv, evmAddr)
		if len(paths) != 2 || paths[0] != "/local20/evm/nonce" || paths[1] != "/getaccount" || strings.Contains(raw, "pending_nonce") || out["nonce"] != float64(5) {
			t.Fatalf("fallback (%d %s): paths=%v raw=%s", reply.status, reply.body, paths, raw)
		}
	}

	                                                                                  
	paths = nil
	srv = newSrv(func(req *http.Request) (*http.Response, error) {
		paths = append(paths, req.URL.Path)
		encoded, _ := proto.Marshal(&pb.GetAccountResponse{Account: &pb.Account{Address: sessionAddr, Nonce: 3}})
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(encoded)), Request: req}, nil
	})
	_, out, raw = call(srv, sessionAddr)
	if len(paths) != 1 || paths[0] != "/getaccount" || strings.Contains(raw, "pending_nonce") || out["nonce"] != float64(3) {
		t.Fatalf("session nonce: paths=%v raw=%s", paths, raw)
	}
}

func TestWalletNonceRequireRemoteUsesConfiguredNode(t *testing.T) {
	client := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "node.example:19000" || req.URL.Path != "/getaccount" {
			t.Fatalf("node URL = %s", req.URL.String())
		}
		encoded, err := proto.Marshal(&pb.GetAccountResponse{Account: &pb.Account{Address: "0xf1b0000000000000000000000000000000000001", Nonce: 9}})
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(bytes.NewReader(encoded)),
			Request:    req,
		}, nil
	})}
	srv := &server{
		client:       client,
		timeout:      time.Second,
		chainID:      7,
		defaultNodes: []string{"node.example:19000"},
		allowedNodes: map[string]struct{}{"node.example:19000": {}},
	}
	body, err := json.Marshal(walletNonceRequest{Address: "0xf1b0000000000000000000000000000000000001", RequireRemote: true})
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	srv.handleWalletNonce(recorder, httptest.NewRequest(http.MethodPost, "/api/wallet/nonce", bytes.NewReader(body)))

	var response walletNonceResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Error != "" || response.Nonce != 9 || response.ChainID != 7 {
		t.Fatalf("response = %+v", response)
	}
}
