package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dex/cmd/explorer/indexdb"
	"dex/pb"
)

func TestHandleUserActivityIncludesFinalizedTransfers(t *testing.T) {
	idb, err := indexdb.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idb.Close() })
	from, to := "0xcb73fffab80793641be51b39e5cb8cadf7d192bf", "0xb97795ad51a8102b1f11df86fe765a45b9e3adf5"
	txID := "0x" + strings.Repeat("a", 64)
	block := &pb.Block{Header: &pb.BlockHeader{Height: 1}, BlockHash: "block-1", Body: []*pb.AnyTx{{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{TxId: txID, FromAddress: from, Status: pb.Status_SUCCEED}, To: to, TokenAddress: "FB", Amount: "300000000",
	}}}}}
	model := &pb.BlockReadModel{SchemaVersion: pb.BlockReadModelSchemaVersion, Height: 1, BlockId: block.BlockHash}
	if err := pb.SealBlockReadModel(model); err != nil {
		t.Fatal(err)
	}
	if err := idb.IndexBlockWithReadModel(block, model); err != nil {
		t.Fatal(err)
	}
	srv := &server{indexDB: idb}
	for _, tc := range []struct{ owner, kind string }{{from, "TRANSFER_OUT"}, {to, "TRANSFER_IN"}} {
		for _, filter := range []string{"", tc.kind} {
			rec := httptest.NewRecorder()
			srv.handleUserActivity(rec, httptest.NewRequest(http.MethodGet, "/api/user/activity?address="+tc.owner+"&kind="+filter+"&limit=50", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			var page indexdb.UserActivityPage
			if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			if len(page.Items) != 1 || page.Total != 1 || !strings.Contains(string(page.Items[0].Record), tc.kind) || !strings.Contains(string(page.Items[0].Record), txID) {
				t.Fatalf("response=%s", rec.Body.String())
			}
		}
	}
}
