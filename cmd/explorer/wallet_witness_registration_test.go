package main

import (
	"bytes"
	"dex/assetid"
	"dex/pb"
	"dex/txverify"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
)

const walletWitnessTestNode = "127.0.0.1:16000"

func walletWitnessTestRequest(t *testing.T, path string, payload any) *http.Request {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18548"+path, bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Origin", "http://127.0.0.1:18548")
	return req
}

func walletWitnessTestJSON(req *http.Request, status int, raw string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(raw)), Request: req}, nil
}

func TestWalletWitnessPrepareUsesNativeBalanceAndAuthoritativeNonce(t *testing.T) {
	const displayAddress = "0x7E5F4552091A69125d5DfCb7b8C2659029395Bdf"
	const account = "0x7e5f4552091a69125d5dfcb7b8c2659029395bdf"
	for _, tc := range []struct {
		name, amount, available, locked string
		wantStatus, wantCalls           int
	}{
		{"ready", "3200000000", "3200001000", "0", http.StatusOK, 4},
		{"below minimum", "3199999999", "3200001000", "0", http.StatusConflict, 1},
		{"fee unavailable", "3200000000", "3200000999", "0", http.StatusConflict, 2},
		{"already locked", "3200000000", "6400001000", "3200000000", http.StatusConflict, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			srv := newFrostWithdrawV2TestServer([]string{walletWitnessTestNode}, func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.Host != walletWitnessTestNode {
					t.Fatalf("unexpected upstream host: %s", req.URL.Host)
				}
				switch req.URL.Path {
				case "/witness/config":
					return walletWitnessTestJSON(req, http.StatusOK, `{"min_stake_amount":"3200000000"}`)
				case "/account/balances/page":
					if req.Method != http.MethodGet || req.URL.Query().Get("address") != account {
						t.Fatalf("invalid account balance page query: %s %s", req.Method, req.URL)
					}
					body, _ := json.Marshal(map[string]any{
						"balances": map[string]*pb.TokenBalance{assetid.FB: {
							Balance: tc.available, WitnessLockedBalance: tc.locked, MinerLockedBalance: "999999999999",
						}},
					})
					return walletWitnessTestJSON(req, http.StatusOK, string(body))
				case "/getaccountbalances":
					raw, err := io.ReadAll(req.Body)
					var query pb.GetAccountBalancesRequest
					if err != nil || proto.Unmarshal(raw, &query) != nil || query.GetAddress() != account {
						t.Fatalf("invalid account balance query: %s", raw)
					}
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.GetAccountBalancesResponse{
						Balances: map[string]*pb.TokenBalance{assetid.FB: {
							Balance: tc.available, WitnessLockedBalance: tc.locked, MinerLockedBalance: "999999999999",
						}},
					})
				case "/local20/evm/nonce":
					if req.Method != http.MethodGet || req.URL.Query().Get("address") != account {
						t.Fatalf("invalid pending nonce query: %s %s", req.Method, req.URL)
					}
					return walletWitnessTestJSON(req, http.StatusOK, `{"latest":"9","pending":"9007199254740993"}`)
				case "/heightquery":
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.HeightResponse{LastAcceptedHeight: 42, CurrentHeight: 45})
				default:
					t.Fatalf("unexpected upstream path: %s", req.URL)
					return nil, nil
				}
			})
			srv.chainID = txverify.Local20EVMChainID
			rec := httptest.NewRecorder()
			srv.handleWalletWitnessPrepare(rec, walletWitnessTestRequest(t, "/api/wallet/witness/prepare", walletWitnessPrepareRequest{
				Node: walletWitnessTestNode, Address: displayAddress, Amount: tc.amount,
			}))
			if rec.Code != tc.wantStatus || calls != tc.wantCalls {
				t.Fatalf("status=%d calls=%d body=%s", rec.Code, calls, rec.Body)
			}
			if rec.Code != http.StatusOK {
				return
			}
			var prepared struct {
				Intent    txverify.Local20WitnessStakeIntent `json:"intent"`
				TypedData struct {
					Domain struct {
						ChainID uint64 `json:"chainId"`
					} `json:"domain"`
					Message map[string]string `json:"message"`
				} `json:"typed_data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &prepared); err != nil {
				t.Fatal(err)
			}
			want := txverify.Local20WitnessStakeIntent{
				Account: account, Amount: "3200000000", Fee: "1000", Nonce: "9007199254740993", ValidUntilHeight: "102",
			}
			if prepared.Intent != want || prepared.TypedData.Domain.ChainID != txverify.Local20EVMChainID || prepared.TypedData.Message["nonce"] != want.Nonce ||
				prepared.TypedData.Message["stakeFB"] != "32.00000000" ||
				prepared.TypedData.Message["feeFB"] != "0.00001000" || prepared.TypedData.Message["validUntilHeight"] != want.ValidUntilHeight {
				t.Fatalf("unexpected wallet signing data: %s", rec.Body)
			}
		})
	}
}

func TestWalletWitnessRoutesRejectRequestsOutsideLocalScope(t *testing.T) {
	for _, tc := range []struct {
		name, node string
		mutate     func(*server, *http.Request)
		status     int
	}{
		{"chain", walletWitnessTestNode, func(s *server, _ *http.Request) { s.chainID = 1 }, http.StatusNotFound},
		{"remote", walletWitnessTestNode, func(_ *server, r *http.Request) { r.RemoteAddr = "203.0.113.1:54321" }, http.StatusForbidden},
		{"host", walletWitnessTestNode, func(_ *server, r *http.Request) { r.Host = "untrusted.example:18548" }, http.StatusForbidden},
		{"origin", walletWitnessTestNode, func(_ *server, r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:18549") }, http.StatusForbidden},
		{"method", walletWitnessTestNode, func(_ *server, r *http.Request) { r.Method = http.MethodGet }, http.StatusMethodNotAllowed},
		{"node alias", "node-0", func(*server, *http.Request) {}, http.StatusBadRequest},
		{"unconfigured", "127.0.0.1:16001", func(*server, *http.Request) {}, http.StatusBadRequest},
		{"wrong port", "127.0.0.1:16020", func(*server, *http.Request) {}, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newFrostWithdrawV2TestServer([]string{walletWitnessTestNode, "127.0.0.1:16020"}, func(req *http.Request) (*http.Response, error) {
				t.Fatalf("unexpected upstream request: %s", req.URL)
				return nil, nil
			})
			srv.chainID = txverify.Local20EVMChainID
			rec := httptest.NewRecorder()
			req := walletWitnessTestRequest(t, "/api/wallet/witness/prepare", walletWitnessPrepareRequest{
				Node: tc.node, Address: "0x7e5f4552091a69125d5dfcb7b8c2659029395bdf", Amount: "3200000000",
			})
			tc.mutate(srv, req)
			srv.handleWalletWitnessPrepare(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status=%d want=%d body=%s", rec.Code, tc.status, rec.Body)
			}
		})
	}
}

func TestWalletNodeRoutingIsScopedToExplorerInstance(t *testing.T) {
	srv := newFrostWithdrawV2TestServer([]string{
		walletWitnessTestNode, "127.0.0.1:22600", "127.0.0.1:22603", "127.0.0.1:22604",
		"192.168.1.4:24600", "192.168.1.4:24621", "192.168.1.4:24622", "192.168.1.5:24600",
	}, func(req *http.Request) (*http.Response, error) {
		t.Fatalf("node routing performed network I/O: %s", req.URL)
		return nil, nil
	})
	for _, tc := range []struct {
		explorerHost, node string
		want               bool
	}{
		{"127.0.0.1:18548", walletWitnessTestNode, true},
		{"127.0.0.1:22548", "127.0.0.1:22600", true},
		{"localhost:22548", "127.0.0.1:22603", true},
		{"127.0.0.1:22548", walletWitnessTestNode, false},
		{"127.0.0.1:18548", "127.0.0.1:22600", false},
		{"127.0.0.1:22548", "127.0.0.1:22601", false},
		{"127.0.0.1:22548", "127.0.0.1:22604", false},
		{"127.0.0.1:22548", "127.0.0.1:022600", false},
		{"127.0.0.1:22549", "127.0.0.1:22600", false},
		{"127.0.0.1:22558", "192.168.1.4:24600", true},
		{"localhost:22558", "192.168.1.4:24621", true},
		{"127.0.0.1:22558", "192.168.1.4:24601", false},                  
		{"127.0.0.1:22558", "192.168.1.4:24622", false},
		{"127.0.0.1:22558", "192.168.1.5:24600", false},
		{"127.0.0.1:22558", "127.0.0.1:24600", false},
		{"127.0.0.1:22558", "127.0.0.1:22600", false},
		{"127.0.0.1:22558", "192.168.1.4:024600", false},
		{"127.0.0.1:22558", "https://192.168.1.4:24600", false},
		{"127.0.0.1:22548", "192.168.1.4:24600", false},
		{"127.0.0.1:22559", "192.168.1.4:24600", false},
	} {
		if got := srv.isLocal20WalletNode(tc.explorerHost, tc.node); got != tc.want {
			t.Errorf("host %s node %s: allowed=%v want %v", tc.explorerHost, tc.node, got, tc.want)
		}
	}
}

func TestWalletWitnessSubmitAuthenticatesRelaysAndRetriesWithoutClaimingReceiptSuccess(t *testing.T) {
	intent := txverify.Local20WitnessStakeIntent{
		Account: "0x7e5f4552091a69125d5dfcb7b8c2659029395bdf",
		Amount:  "3200000000", Fee: "1000", Nonce: "9", ValidUntilHeight: "100",
	}
	                                                                    
	sig, err := hex.DecodeString("e2bf98af70ecf2d8c0b4f0336a2ec32d14d33d503c0ef28eded95363b98ce13d4afc7b3b20a244a9ba4924cf18d6f21268ceb9e0344964580d2c9be9b5e436131b")
	if err != nil {
		t.Fatal(err)
	}
	sig[64] -= 27
	wireSignature := "0x" + hex.EncodeToString(sig)
	sig[64] += 27
	expected, err := txverify.BuildLocal20WitnessStake(intent, sig)
	if err != nil {
		t.Fatal(err)
	}
	txID := expected.GetTxId()

	for _, tc := range []struct {
		name                     string
		height                   uint64
		pending, failed, altered bool
		wantStatus, wantCalls    int
	}{
		{"first admission", 40, false, false, false, http.StatusOK, 2},
		{"pending retry", 41, true, false, false, http.StatusOK, 3},
		{"expired with failed receipt", 100, false, true, false, http.StatusOK, 3},
		{"expired without receipt", 100, false, false, false, http.StatusConflict, 3},
		{"altered signed intent", 40, false, false, true, http.StatusBadRequest, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			srv := newFrostWithdrawV2TestServer([]string{walletWitnessTestNode}, func(req *http.Request) (*http.Response, error) {
				calls++
				switch req.URL.Path {
				case "/heightquery":
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.HeightResponse{LastAcceptedHeight: tc.height})
				case "/tx":
					if wait := req.Header.Get("X-DEX-Wait-Admission"); tc.height >= 100 || req.Method != http.MethodPost || wait != "1" {
						t.Fatalf("unexpected relay: %s %s wait=%q", req.Method, req.URL, wait)
					}
					raw, err := io.ReadAll(req.Body)
					var tx pb.AnyTx
					if err != nil || proto.Unmarshal(raw, &tx) != nil || !proto.Equal(&tx, expected) {
						t.Fatalf("relay payload mismatch: %s", tx.String())
					}
					if tc.pending {
						return walletWitnessTestJSON(req, http.StatusConflict, "account nonce already pending")
					}
					return walletWitnessTestJSON(req, http.StatusOK, "")
				case "/getdata":
					if tc.pending {
						return frostWithdrawV2ProtoResponse(req, http.StatusOK, expected)
					}
					return walletWitnessTestJSON(req, http.StatusNotFound, "transaction not found")
				case "/gettxreceipt":
					if tc.failed {
						return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.Receipt{TxId: txID, Status: "FAILED"})
					}
					return walletWitnessTestJSON(req, http.StatusNotFound, "receipt not found")
				default:
					t.Fatalf("unexpected upstream request: %s", req.URL)
					return nil, nil
				}
			})
			srv.chainID = txverify.Local20EVMChainID
			req := walletWitnessSubmitRequest{Node: walletWitnessTestNode, Intent: intent, Signature: wireSignature}
			if tc.altered {
				req.Intent.Amount = "3200000001"
			}
			rec := httptest.NewRecorder()
			srv.handleWalletWitnessSubmit(rec, walletWitnessTestRequest(t, "/api/wallet/witness/submit", req))
			if rec.Code != tc.wantStatus || calls != tc.wantCalls {
				t.Fatalf("status=%d calls=%d body=%s", rec.Code, calls, rec.Body)
			}
			if rec.Code == http.StatusOK && rec.Body.String() != `{"tx_id":"`+txID+`"}`+"\n" {
				t.Fatalf("unexpected response: %s", rec.Body)
			}
		})
	}
}
