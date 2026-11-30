package main

import (
	"dex/cmd/explorer/indexdb"
	"dex/pb"
	"net/http/httptest"
	"testing"
)

func TestAssetTransactionsAPI(t *testing.T) {
	idb, err := indexdb.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer idb.Close()
	s := &server{indexDB: idb}
	check := func(query string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		s.handleAssetTransactions(w, httptest.NewRequest("GET", "/api/token/transactions"+query, nil))
		if w.Code != want {
			t.Fatalf("%s %d: %s", query, w.Code, w.Body.String())
		}
	}
	check("?asset_id=FB", 503)
	if err = idb.ResetAssetTransactions("node", 1); err != nil {
		t.Fatal(err)
	}
	b := &pb.Block{BlockHash: "block-1", Header: &pb.BlockHeader{Height: 1}, Body: []*pb.AnyTx{{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{Base: &pb.BaseMessage{TxId: "0x123", Status: pb.Status_SUCCEED}, TokenAddress: "FB", Amount: "3"}}}}}
	if err = idb.IndexBlock(b); err != nil {
		t.Fatal(err)
	}
	check("?asset_id=FB&limit=1", 200)
	check("?asset_id=BTC", 200)
	check("", 400)
	check("?asset_id=FB&limit=201", 400)
	check("?asset_id=FB&asset_id=BTC", 400)
	check("?asset_id=FB&node=other", 400)
	check("?asset_id=FB&cursor=bad", 409)
}
