package main

import (
	"bytes"
	"context"
	"dex/cmd/explorer/indexdb"
	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

const pendingTestTxID = "0x75fcc9e430d9466234add01e0a6ed3c2677ccfae0e9f6eda4bc6db3c6d92a350"
const pendingTestNode = "192.168.1.34:6000"

func pendingTestTx(nonce uint64) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{TxId: pendingTestTxID, FromAddress: "0xb97795ad51a8102b1f11df86fe765a45b9e3adf5", Nonce: nonce, Status: pb.Status_PENDING},
		To:   "0xcb73fffab80793641be51b39e5cb8cadf7d192bf", TokenAddress: "FB", Amount: "1000000",
	}}}
}

func pendingTestStatus() nodeTxPendingStatus {
	return nodeTxPendingStatus{State: "waiting_previous", TxID: pendingTestTxID, TxNonce: "3", FinalizedNonce: "0", PendingFirstGapNonce: "0", ObservedHeight: "12345"}
}

func pendingTestJSON(req *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, ContentLength: int64(len(body)), Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}
}

func queryPendingTest(t *testing.T, srv *server, ctx context.Context) txResponse {
	t.Helper()
	body, _ := json.Marshal(txRequest{Node: "node-0", TxID: pendingTestTxID})
	req := httptest.NewRequest(http.MethodPost, "/api/tx", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.handleTx(rec, req)
	var result txResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("invalid response: %v", err)
	}
	return result
}

func TestTxPendingDiagnosticsNodeEvidence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		modify  func(*nodeTxPendingStatus)
		body    string
		code    int
		chunked bool
		nonce   uint64
		want    string
	}{
		{name: "missing first nonce", want: "waiting_previous"},
		{name: "predecessors already queued", modify: func(s *nodeTxPendingStatus) { s.State, s.PendingFirstGapNonce = "pending", "4" }, want: "pending"},
		{name: "unknown pool evidence", modify: func(s *nodeTxPendingStatus) {
			*s = nodeTxPendingStatus{State: "unknown", TxID: pendingTestTxID, Reason: "not_in_pool"}
		}, want: "unknown"},
		{name: "mismatched transaction", modify: func(s *nodeTxPendingStatus) { s.TxID = "other" }, want: "unknown"},
		{name: "mismatched nonce", modify: func(s *nodeTxPendingStatus) { s.TxNonce = "4" }, want: "unknown"},
		{name: "unknown enum", modify: func(s *nodeTxPendingStatus) { s.State = "queued" }, want: "unknown"},
		{name: "false gap", modify: func(s *nodeTxPendingStatus) { s.PendingFirstGapNonce = "4" }, want: "unknown"},
		{name: "hidden gap", modify: func(s *nodeTxPendingStatus) { s.State = "pending" }, want: "unknown"},
		{name: "membership contradicts gap", modify: func(s *nodeTxPendingStatus) { s.State, s.PendingFirstGapNonce = "pending", "3" }, want: "unknown"},
		{name: "finalized ahead of gap", modify: func(s *nodeTxPendingStatus) { s.FinalizedNonce = "1" }, want: "unknown"},
		{name: "already consumed nonce", modify: func(s *nodeTxPendingStatus) { s.State, s.FinalizedNonce, s.PendingFirstGapNonce = "pending", "4", "5" }, want: "unknown"},
		{name: "leading zero", modify: func(s *nodeTxPendingStatus) { s.FinalizedNonce = "00" }, want: "unknown"},
		{name: "overflow", modify: func(s *nodeTxPendingStatus) { s.ObservedHeight = "18446744073709551616" }, want: "unknown"},
		{name: "negative", modify: func(s *nodeTxPendingStatus) { s.ObservedHeight = "-1" }, want: "unknown"},
		{name: "numeric JSON", body: `{"state":"waiting_previous","tx_nonce":3}`, want: "unknown"},
		{name: "trailing JSON", body: `{}` + `{}`, want: "unknown"},
		{name: "node unavailable", code: http.StatusServiceUnavailable, want: "unknown"},
		{name: "bounded response", body: strings.Repeat(" ", txPendingDiagnosticResponseLimit+1), want: "unknown"},
		{name: "bounded chunked response", body: strings.Repeat(" ", txPendingDiagnosticResponseLimit+1), chunked: true, want: "unknown"},
		{name: "exact uint64 strings", nonce: 9007199254740993, modify: func(s *nodeTxPendingStatus) { s.TxNonce, s.ObservedHeight = "9007199254740993", "18446744073709551615" }, want: "waiting_previous"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			txNonce := uint64(3)
			if tc.nonce != 0 {
				txNonce = tc.nonce
			}
			tx := pendingTestTx(txNonce)
			status := pendingTestStatus()
			if tc.modify != nil {
				tc.modify(&status)
			}
			encoded, _ := json.Marshal(status)
			body := string(encoded)
			if tc.body != "" {
				body = tc.body
			}
			var paths []string
			srv := newFrostWithdrawV2TestServer([]string{pendingTestNode}, func(req *http.Request) (*http.Response, error) {
				paths = append(paths, req.URL.Path)
				if req.URL.Host != pendingTestNode || req.Header.Get(config.ExplorerServiceHeader) != "explorer" || req.Header.Get(config.ExplorerServiceTokenHeader) != "test-service-token" {
					t.Fatal("node gateway identity or canonical node lost")
				}
				switch req.URL.Path {
				case "/getdata":
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, tx)
				case "/gettxreceipt":
					return pendingTestJSON(req, http.StatusNotFound, "no receipt"), nil
				case "/tx/pending-status":
					if req.Method != http.MethodGet || req.URL.Query().Get("tx_id") != pendingTestTxID || len(req.URL.Query()) != 1 {
						t.Fatal("invalid diagnostic request")
					}
					code := tc.code
					if code == 0 {
						code = http.StatusOK
					}
					resp := pendingTestJSON(req, code, body)
					if tc.chunked {
						resp.ContentLength = -1
					}
					return resp, nil
				default:
					t.Fatalf("unexpected node path %s", req.URL.Path)
					return nil, errors.New("unexpected path")
				}
			})
			srv.gateway.serviceToken = "test-service-token"
			result := queryPendingTest(t, srv, context.Background())
			if result.Error != "" || result.Transaction == nil || result.Transaction.Status != "PENDING" {
				t.Fatalf("lost detail: %+v", result)
			}
			diag := result.Transaction.PendingDiagnostics
			if diag == nil || diag.State != tc.want || diag.Node != pendingTestNode {
				t.Fatalf("diagnostics: %+v", diag)
			}
			if tc.want == "unknown" && (diag.TxNonce != "" || diag.FinalizedNonce != "" || diag.PendingFirstGapNonce != "" || diag.ObservedHeight != "") {
				t.Fatalf("unknown leaked unverified evidence: %+v", diag)
			}
			if tc.want != "unknown" && (diag.TxNonce != strconv.FormatUint(txNonce, 10) || diag.ObservedHeight != status.ObservedHeight) {
				t.Fatalf("lost exact integers: %+v", diag)
			}
			if !reflect.DeepEqual(paths, []string{"/getdata", "/gettxreceipt", "/tx/pending-status"}) {
				t.Fatalf("unbounded node calls: %v", paths)
			}
			if len(srv.gateway.global) != 0 || len(srv.gateway.perNode[pendingTestNode]) != 0 {
				t.Fatal("gateway slot leaked")
			}
		})
	}
}

func TestTxPendingDiagnosticsSkipsFinalizedAndProtocol(t *testing.T) {
	for _, tc := range []struct {
		name, receiptStatus      string
		rawStatus                pb.Status
		protocol, wrongReceiptID bool
	}{
		{name: "confirmed receipt wins", receiptStatus: "SUCCEED"},
		{name: "failed receipt wins", receiptStatus: "FAILED"},
		{name: "raw finalized", rawStatus: pb.Status_SUCCEED},
		{name: "protocol nonce exempt", protocol: true},
		{name: "unrelated receipt cannot finalize", receiptStatus: "SUCCEED", wrongReceiptID: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := pendingTestTx(3)
			if tc.rawStatus != pb.Status_PENDING {
				tx.GetBase().Status = tc.rawStatus
			}
			if tc.protocol {
				tx.Content = &pb.AnyTx_CertSignTx{CertSignTx: &pb.CertSignTx{Base: tx.GetBase()}}
			}
			calls := 0
			srv := newFrostWithdrawV2TestServer([]string{pendingTestNode}, func(req *http.Request) (*http.Response, error) {
				calls++
				switch req.URL.Path {
				case "/getdata":
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, tx)
				case "/gettxreceipt":
					receipt := &pb.Receipt{TxId: pendingTestTxID, Status: tc.receiptStatus, BlockHeight: 23456}
					if tc.wrongReceiptID {
						receipt.TxId = "other"
					}
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, receipt)
				case "/tx/pending-status":
					if !tc.wrongReceiptID {
						t.Fatal("unnecessary diagnostic call")
					}
					return pendingTestJSON(req, http.StatusOK, `{"state":"unknown","tx_id":"`+pendingTestTxID+`"}`), nil
				default:
					t.Fatal("unexpected path")
					return nil, errors.New("unexpected")
				}
			})
			result := queryPendingTest(t, srv, context.Background())
			if result.Error != "" || result.Transaction == nil {
				t.Fatalf("detail: %+v", result)
			}
			if tc.receiptStatus != "" && !tc.wrongReceiptID && (result.Transaction.Status != tc.receiptStatus || result.Transaction.ExecutedHeight != 23456) {
				t.Fatalf("receipt not authoritative: %+v", result.Transaction)
			}
			wantCalls := 2
			if tc.wrongReceiptID {
				wantCalls = 3
			} else if result.Transaction.PendingDiagnostics != nil {
				t.Fatal("unexpected pending diagnostics")
			}
			if calls != wantCalls {
				t.Fatalf("calls=%d want=%d", calls, wantCalls)
			}
		})
	}
}

func TestTxPendingDiagnosticsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := newFrostWithdrawV2TestServer([]string{pendingTestNode}, func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/getdata":
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, pendingTestTx(3))
		case "/gettxreceipt":
			return pendingTestJSON(req, http.StatusNotFound, "no receipt"), nil
		case "/tx/pending-status":
			cancel()
			<-req.Context().Done()
			return nil, req.Context().Err()
		default:
			t.Fatal("unexpected path")
			return nil, errors.New("unexpected")
		}
	})
	result := queryPendingTest(t, srv, ctx)
	if result.Transaction == nil || result.Transaction.PendingDiagnostics == nil || result.Transaction.PendingDiagnostics.State != "unknown" {
		t.Fatalf("cancelled response: %+v", result)
	}
	if len(srv.gateway.global) != 0 || len(srv.gateway.perNode[pendingTestNode]) != 0 {
		t.Fatal("cancelled request leaked gateway slots")
	}
}

func TestTxPendingNotFoundAndIndexedFallback(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		indexed   bool
		errorCode string
	}{
		{name: "not found is not cancelled", status: http.StatusNotFound, errorCode: "transaction_not_found"},
		{name: "upstream failure is not absence", status: http.StatusServiceUnavailable},
		{name: "historical index is not pool evidence", status: http.StatusNotFound, indexed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			srv := newFrostWithdrawV2TestServer([]string{pendingTestNode}, func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.Path != "/getdata" {
					t.Fatal("history fallback triggered pending/receipt call")
				}
				return pendingTestJSON(req, tc.status, "lookup failed"), nil
			})
			if tc.indexed {
				idb, err := indexdb.New(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = idb.Close() })
				tx := pendingTestTx(3)
				tx.GetBase().Status, tx.GetBase().ExecutedHeight = pb.Status_SUCCEED, 2
				if err := idb.IndexBlock(&pb.Block{Header: &pb.BlockHeader{Height: 2}, Body: []*pb.AnyTx{tx}}); err != nil {
					t.Fatal(err)
				}
				srv.indexDB = idb
			}
			result := queryPendingTest(t, srv, context.Background())
			if result.ErrorCode != tc.errorCode || calls != 1 {
				t.Fatalf("error code=%q calls=%d", result.ErrorCode, calls)
			}
			if tc.indexed && (result.Transaction == nil || !result.Transaction.IndexedSummary || result.Transaction.PendingDiagnostics != nil) {
				t.Fatalf("index fallback: %+v", result)
			}
		})
	}
}

func TestTxPendingLocalRawFallbackIsNotPoolEvidence(t *testing.T) {
	manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("pending-detail-test", 0))
	if err != nil {
		t.Fatal(err)
	}
	manager.InitWriteQueue(32, time.Hour)
	t.Cleanup(manager.Close)
	raw, err := proto.Marshal(pendingTestTx(3))
	if err != nil {
		t.Fatal(err)
	}
	manager.EnqueueSet(keys.KeyTxRaw(pendingTestTxID), string(raw))
	if err := manager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	var paths []string
	srv := newFrostWithdrawV2TestServer([]string{pendingTestNode}, func(req *http.Request) (*http.Response, error) {
		paths = append(paths, req.URL.Path)
		if req.URL.Path == "/tx/pending-status" {
			t.Fatal("local raw fallback triggered live pool diagnostics")
		}
		return pendingTestJSON(req, http.StatusNotFound, "not found"), nil
	})
	srv.nodeDB = manager
	result := queryPendingTest(t, srv, context.Background())
	if result.Error != "" || result.Transaction == nil || result.Transaction.PendingDiagnostics == nil || result.Transaction.PendingDiagnostics.State != "unknown" {
		t.Fatalf("local raw fallback: %+v", result)
	}
	if !reflect.DeepEqual(paths, []string{"/getdata", "/gettxreceipt"}) {
		t.Fatalf("unexpected requests: %v", paths)
	}
}
