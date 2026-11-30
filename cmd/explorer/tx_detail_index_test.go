package main

import (
	"bytes"
	"dex/cmd/explorer/indexdb"
	"dex/pb"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestHandleTxUsesRetainedExplorerSummary(t *testing.T) {
	const (
		node = "127.0.0.1:22600"
		txID = "0x31bd85fbd5d1b0a5966589464be8e0b80ec4bc7a4f3db284f01cd870a85df760"
		from = "0xcb73fffab80793641be51b39e5cb8cadf7d192bf"
		to   = "0xb97795ad51a8102b1f11df86fe765a45b9e3adf5"
	)
	tx := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{TxId: txID, FromAddress: from, Status: pb.Status_SUCCEED, Fee: "1008", ExecutedHeight: 32},
		To:   to, Amount: "100000000", TokenAddress: "FB",
	}}}
	for _, tc := range []struct {
		name, requestedNode string
		indexed, raw        bool
		indexOverride       string
		wantError           string
		wantPaths           []string
	}{
		{name: "pruned raw transaction", requestedNode: node, indexed: true, wantPaths: []string{"/getdata"}},
		{name: "no selected node", indexed: true},
		{name: "full response takes priority", requestedNode: node, raw: true, indexOverride: "{", wantPaths: []string{"/getdata", "/gettxreceipt"}},
		{name: "not indexed", requestedNode: node, wantError: "status 404:", wantPaths: []string{"/getdata"}},
		{name: "corrupt index", requestedNode: node, indexOverride: "{", wantError: "failed to read transaction index", wantPaths: []string{"/getdata"}},
		{name: "mismatched index", requestedNode: node, indexOverride: `{"tx_id":"other","height":32}`, wantError: "invalid transaction index record", wantPaths: []string{"/getdata"}},
		{name: "disallowed node", requestedNode: "127.0.0.1:16000", indexed: true, wantError: "node is not allowed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idb, err := indexdb.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = idb.Close() })
			if tc.indexed {
				if err := idb.IndexBlock(&pb.Block{Header: &pb.BlockHeader{Height: 32}, Body: []*pb.AnyTx{tx}}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.indexOverride != "" {
				if err := idb.Set(indexdb.KeyTxDetail(txID), tc.indexOverride); err != nil {
					t.Fatal(err)
				}
			}
			var paths []string
			srv := newFrostWithdrawV2TestServer([]string{node}, func(req *http.Request) (*http.Response, error) {
				paths = append(paths, req.URL.Path)
				if req.URL.Path == "/getdata" && tc.raw {
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, tx)
				}
				if req.URL.Path == "/gettxreceipt" && tc.raw {
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.Receipt{TxId: txID, Fee: "999"})
				}
				return walletWitnessTestJSON(req, http.StatusNotFound, "transaction unavailable")
			})
			srv.indexDB = idb
			body, err := json.Marshal(txRequest{Node: tc.requestedNode, TxID: txID})
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			srv.handleTx(rec, httptest.NewRequest(http.MethodPost, "/api/tx", bytes.NewReader(body)))
			var result txResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(paths, tc.wantPaths) {
				t.Fatalf("node requests %v, want %v", paths, tc.wantPaths)
			}
			if tc.wantError != "" {
				if result.Transaction != nil || !strings.HasPrefix(result.Error, tc.wantError) {
					t.Fatalf("unexpected error response: %s", rec.Body)
				}
				return
			}
			info := result.Transaction
			if result.Error != "" || info == nil || info.TxID != txID || info.TxType != "Transaction" || info.FromAddress != from ||
				info.ToAddress != to || info.Value != "100000000" || info.Status != "SUCCEED" || info.ExecutedHeight != 32 {
				t.Fatalf("invalid transaction: %s", rec.Body)
			}
			if tc.raw {
				if info.IndexedSummary || info.Details["token_address"] != "FB" || info.Fee != "999" {
					t.Fatalf("lost full transaction or receipt: %s", rec.Body)
				}
			} else if !info.IndexedSummary || info.Index == nil || *info.Index != 0 || info.Fee != "1008" || info.Nonce == nil || *info.Nonce != 0 || info.Details != nil {
				t.Fatalf("invalid indexed summary: %s", rec.Body)
			}
		})
	}
}
