package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dex/assetid"
	"dex/cmd/explorer/indexdb"
	"dex/pb"
	"dex/queryevents"
)

func TestMinerEarningsRouteContractAndValidation(t *testing.T) {
	const miner = "0x1111111111111111111111111111111111111111"
	idb, err := indexdb.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idb.Close() })
	idb.BindHolderSource("node-source")
	srv := &server{indexDB: idb}
	mux := http.NewServeMux()
	registerExplorerPublicRoutes(mux, srv, &wsHub{})
	request := func(method, query string) *httptest.ResponseRecorder {
		t.Helper()
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(method, "/api/miner/earnings?"+query, nil))
		if rr.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("earnings must not be cached across source changes")
		}
		return rr
	}
	base := "address=" + miner
	if rr := request(http.MethodGet, base); rr.Code != 503 || !strings.Contains(rr.Body.String(), "EARNINGS_NOT_READY") {
		t.Fatalf("empty index: %d %s", rr.Code, rr.Body.String())
	}
	block := &pb.Block{BlockHash: "block-1", Header: &pb.BlockHeader{Height: 1, PrevBlockHash: "genesis", Miner: "v1_node_" + miner}}
	projection := queryevents.MinerEarningsProjection{Version: 1, Height: 1, BlockID: block.BlockHash, Proposer: miner, Rewards: []queryevents.MinerReward{{Miner: miner, RewardAddress: miner, AssetID: assetid.FB, Kind: queryevents.MinerRewardBlockProposer, Amount: "9007199254740993"}}}
	raw, err := json.Marshal(projection)
	if err != nil {
		t.Fatal(err)
	}
	model := &pb.BlockReadModel{SchemaVersion: pb.BlockReadModelSchemaVersion, Height: 1, BlockId: block.BlockHash, ParentId: "genesis", Mutations: []*pb.ReadModelMutation{{Key: queryevents.MinerEarningsKey, Op: pb.ReadModelMutationOp_READ_MODEL_MUTATION_PUT, Retention: pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED, Value: raw}}}
	if err = pb.SealBlockReadModel(model); err != nil {
		t.Fatal(err)
	}
	if err = idb.IndexBlockWithReadModel(block, model); err != nil {
		t.Fatal(err)
	}
	for _, view := range []string{"summary", "blocks", "rewards"} {
		rr := request(http.MethodGet, base+"&view="+view)
		var page indexdb.MinerEarningsPage
		if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &page) != nil {
			t.Fatalf("%s: %d %s", view, rr.Code, rr.Body.String())
		}
		if page.SourceNode != "node-source" || page.ProducedBlocks != "1" || page.FB.Total != "9007199254740993" || page.IndexedHeight != "1" || len(page.Items) != 1 {
			t.Fatalf("%s contract: %+v", view, page)
		}
	}
	for _, query := range []string{base + "&node=other", base + "&limit=0", base + "&limit=101", base + "&limit=", base + "&limit=20&limit=20", base + "&view=other", base + "&height=1", base + "&view=rewards&height=01", "address=not-a-miner", base + "&unknown=x", base + "&bad=%ZZ", base + "&cursor=" + strings.Repeat("a", 4096)} {
		if rr := request(http.MethodGet, query); rr.Code != 400 {
			t.Fatalf("invalid query %q: %d %s", query, rr.Code, rr.Body.String())
		}
	}
	if rr := request(http.MethodGet, base+"&cursor=broken"); rr.Code != 409 || !strings.Contains(rr.Body.String(), "INVALID_CURSOR") {
		t.Fatalf("cursor: %d %s", rr.Code, rr.Body.String())
	}
	if rr := request(http.MethodPost, base); rr.Code != 405 || rr.Header().Get("Allow") != "GET" {
		t.Fatalf("method: %d", rr.Code)
	}
	if got := explorerBudgetForRoute("/api/miner/earnings").class; got != explorerWorkHeavy {
		t.Fatalf("earnings route has unbounded work class %d", got)
	}
	idb.BindHolderSource("node-new-source")
	if rr := request(http.MethodGet, base); rr.Code != 503 {
		t.Fatalf("old source leaked: %d %s", rr.Code, rr.Body.String())
	}
}
