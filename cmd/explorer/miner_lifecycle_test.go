package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dex/assetid"
	"dex/cmd/explorer/indexdb"
	"dex/pb"
	"dex/queryevents"
)

func TestMinerLifecycleProxyUsesOnlyConfiguredNode(t *testing.T) {
	address := "0x" + strings.Repeat("1", 40)
	calls := 0
	srv := &server{timeout: time.Second, defaultNodes: []string{"node.example:19000"}, allowedNodes: map[string]struct{}{"node.example:19000": {}}, client: &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != http.MethodGet || req.URL.Host != "node.example:19000" || req.URL.Path != "/miner/status" || req.URL.Query().Get("address") != address {
			t.Fatalf("unexpected node request %v", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"consistent":true}`)), Request: req}, nil
	})}}
	for _, query := range []string{"?node=node.example:19000&address=" + address, "?address=" + address} {
		w := httptest.NewRecorder()
		srv.handleMinerLifecycle(w, httptest.NewRequest(http.MethodGet, "/api/miner/status"+query, nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"consistent":true`) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	for _, query := range []string{"?node=127.0.0.1:1&address=" + address, "?address=" + address + "&op=stop", "?address=" + address + "&address=" + address, "?address=invalid"} {
		w := httptest.NewRecorder()
		srv.handleMinerLifecycle(w, httptest.NewRequest(http.MethodGet, "/api/miner/status"+query, nil))
		if w.Code != 400 {
			t.Fatal(query, w.Code)
		}
	}
	if calls != 2 {
		t.Fatalf("disallowed requests reached node: %d", calls)
	}
	srv.client.Transport = explorerRoundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	w := httptest.NewRecorder()
	srv.handleMinerLifecycle(w, httptest.NewRequest(http.MethodGet, "/api/miner/status?address="+address, nil))
	if w.Code != 503 {
		t.Fatal("offline node must fail closed", w.Code)
	}
}

func TestMinerListProxyCacheAndGovernance(t *testing.T) {
	if got := explorerBudgetForRoute("/api/miner/list").class; got != explorerWorkHeavy {
		t.Fatalf("/api/miner/list work class=%v want heavy", got)
	}
	var calls atomic.Int32
	gate := make(chan struct{})
	srv := &server{
		timeout:      time.Second,
		defaultNodes: []string{"node.example:19000"},
		allowedNodes: map[string]struct{}{"node.example:19000": {}},
		client: &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			if req.Method != http.MethodGet || req.URL.Host != "node.example:19000" || req.URL.Path != "/miner/list" {
				t.Fatalf("unexpected node request %v", req.URL)
			}
			<-gate
			body := `{"consistent":true,"state":"all","items":[],"has_more":false}`
			if req.URL.Query().Get("state") == "probation" {
				body = `{"consistent":false,"state":"probation","items":[],"error":"state changed"}`
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
		})},
	}

	                                                                  
	for _, query := range []string{"?state=bad", "?limit=0", "?limit=51", "?cursor=!!!", "?node=127.0.0.1:1", "?foo=1", "?state=all&state=active"} {
		w := httptest.NewRecorder()
		srv.handleMinerList(w, httptest.NewRequest(http.MethodGet, "/api/miner/list"+query, nil))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("query %s code=%d want 400", query, w.Code)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid requests reached node: %d", calls.Load())
	}

	                                                                              
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			srv.handleMinerList(w, httptest.NewRequest(http.MethodGet, "/api/miner/list?state=all&limit=25", nil))
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"consistent":true`) {
				t.Errorf("unexpected response: %d %s", w.Code, w.Body.String())
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(gate)
	wg.Wait()
	                                    
	w := httptest.NewRecorder()
	srv.handleMinerList(w, httptest.NewRequest(http.MethodGet, "/api/miner/list?state=all&limit=25", nil))
	if w.Code != http.StatusOK || calls.Load() != 1 {
		t.Fatalf("expected single upstream call via singleflight+cache, got calls=%d code=%d", calls.Load(), w.Code)
	}

	                                               
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		srv.handleMinerList(w, httptest.NewRequest(http.MethodGet, "/api/miner/list?state=probation", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("probation code=%d", w.Code)
		}
	}
	if calls.Load() != 3 {
		t.Fatalf("inconsistent response should not be cached; calls=%d want 3", calls.Load())
	}

	                                          
	srv.client.Transport = explorerRoundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	wFail := httptest.NewRecorder()
	srv.handleMinerList(wFail, httptest.NewRequest(http.MethodGet, "/api/miner/list?state=exiting", nil))
	if wFail.Code != http.StatusServiceUnavailable {
		t.Fatalf("offline node code=%d want 503", wFail.Code)
	}
}

func TestMinerLifecycleNetworkOnlyShortCacheAndInvalidation(t *testing.T) {
	var calls atomic.Int32
	gate := make(chan struct{})
	var body atomic.Value
	body.Store(`{"schema_version":1,"observed_height":"100","consistent":true,"network":{"active_count":4,"probation_count":0,"exiting_count":0,"processed_height":"100"}}`)
	srv := &server{
		timeout:      time.Second,
		defaultNodes: []string{"node.example:19000"},
		allowedNodes: map[string]struct{}{"node.example:19000": {}},
		client: &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			select {
			case <-gate:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body.Load().(string))), Request: req}, nil
		})},
	}

	                                                                                                    
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			srv.handleMinerLifecycle(w, httptest.NewRequest(http.MethodGet, "/api/miner/status?node=node.example:19000&address=", nil))
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"observed_height":"100"`) {
				t.Errorf("unexpected response: %d %s", w.Code, w.Body.String())
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(gate)
	wg.Wait()
	wHit := httptest.NewRecorder()
	srv.handleMinerLifecycle(wHit, httptest.NewRequest(http.MethodGet, "/api/miner/status?node=node.example:19000&address=", nil))
	if wHit.Code != http.StatusOK || calls.Load() != 1 {
		t.Fatalf("expected 1 coalesced+cached upstream call, got calls=%d code=%d", calls.Load(), wHit.Code)
	}

	                                       
	body.Store(`{"schema_version":1,"observed_height":"101","consistent":true,"network":{"active_count":4,"probation_count":0,"exiting_count":0,"processed_height":"101"}}`)
	srv.invalidateMinerNetworkStatusCache()
	wNext := httptest.NewRecorder()
	srv.handleMinerLifecycle(wNext, httptest.NewRequest(http.MethodGet, "/api/miner/status?node=node.example:19000&address=", nil))
	if wNext.Code != http.StatusOK || !strings.Contains(wNext.Body.String(), `"observed_height":"101"`) || calls.Load() != 2 {
		t.Fatalf("expected refresh after invalidation: calls=%d body=%s", calls.Load(), wNext.Body.String())
	}

	                                                   
	addr := "0x" + strings.Repeat("2", 40)
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		srv.handleMinerLifecycle(w, httptest.NewRequest(http.MethodGet, "/api/miner/status?node=node.example:19000&address="+addr, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("personal status code=%d", w.Code)
		}
	}
	if calls.Load() != 4 {
		t.Fatalf("personal address status must bypass cache: calls=%d want 4", calls.Load())
	}

	                                                        
	srv.invalidateMinerNetworkStatusCache()
	body.Store(`{"schema_version":1,"observed_height":"102","consistent":true,"network":{"active_count":4,"processed_height":"101"}}`)
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		srv.handleMinerLifecycle(w, httptest.NewRequest(http.MethodGet, "/api/miner/status?node=node.example:19000&address=", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("mismatched height code=%d", w.Code)
		}
	}
	if calls.Load() != 6 {
		t.Fatalf("mismatched processed_height must not be cached: calls=%d want 6", calls.Load())
	}

	                                                        
	srv.client.Transport = explorerRoundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	wErr := httptest.NewRecorder()
	srv.handleMinerLifecycle(wErr, httptest.NewRequest(http.MethodGet, "/api/miner/status?node=node.example:19000&address=", nil))
	if wErr.Code != http.StatusServiceUnavailable {
		t.Fatalf("offline network status must fail closed with 503, got %d", wErr.Code)
	}
}

func TestMinerListEarningsEnrichmentAndCacheBoundaries(t *testing.T) {
	minerA := "0x" + strings.Repeat("a", 40)
	minerB := "0x" + strings.Repeat("b", 40)
	minerZero := "0x" + strings.Repeat("c", 40)

	var calls atomic.Int32
	var listBody atomic.Value
	listBody.Store(`{"schema_version":1,"chain_id":"51025","observed_height":"10","consistent":true,"state":"all","items":[{"address":"` + minerA + `"},{"address":"` + minerB + `"},{"address":"` + minerZero + `"}],"has_more":false,"scan_truncated":false}`)

	idb, err := indexdb.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idb.Close() })
	idb.BindHolderSource("source-A")

	srv := &server{
		timeout:      time.Second,
		indexDB:      idb,
		defaultNodes: []string{"node.example:19000"},
		allowedNodes: map[string]struct{}{"node.example:19000": {}},
		client: &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(listBody.Load().(string))), Request: req}, nil
		})},
	}

	getList := func(query string) (int, map[string]any) {
		t.Helper()
		w := httptest.NewRecorder()
		srv.handleMinerList(w, httptest.NewRequest(http.MethodGet, "/api/miner/list"+query, nil))
		var resp map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode %d %s: %v", w.Code, w.Body.String(), err)
		}
		return w.Code, resp
	}

	                                                                                                   
	code, resp := getList("?state=all&limit=25")
	earnings, _ := resp["earnings"].(map[string]any)
	if code != 200 || earnings == nil || earnings["available"] != false || calls.Load() != 1 {
		t.Fatalf("unready index: code=%d calls=%d resp=%v", code, calls.Load(), resp)
	}
	code2, _ := getList("?state=all&limit=25")
	if code2 != 200 || calls.Load() != 1 {
		t.Fatalf("unready index should remain cached: code=%d calls=%d", code2, calls.Load())
	}

	                                                                                                         
	block := &pb.Block{BlockHash: "block-1", Header: &pb.BlockHeader{Height: 1, PrevBlockHash: "genesis", Miner: "v1_node_" + minerA}}
	proj := queryevents.MinerEarningsProjection{
		Version: 1, Height: 1, BlockID: block.BlockHash, Proposer: minerA,
		Rewards: []queryevents.MinerReward{
			{Miner: minerA, RewardAddress: minerA, AssetID: assetid.FB, Kind: queryevents.MinerRewardBlockProposer, Amount: "9007199254740993"},
			{Miner: minerB, RewardAddress: minerB, AssetID: assetid.FB, Kind: queryevents.MinerRewardBlockActive, Amount: "2500"},
		},
	}
	rawProj, _ := json.Marshal(proj)
	model := &pb.BlockReadModel{SchemaVersion: pb.BlockReadModelSchemaVersion, Height: 1, BlockId: block.BlockHash, ParentId: "genesis", Mutations: []*pb.ReadModelMutation{{Key: queryevents.MinerEarningsKey, Op: pb.ReadModelMutationOp_READ_MODEL_MUTATION_PUT, Retention: pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED, Value: rawProj}}}
	if err := pb.SealBlockReadModel(model); err != nil {
		t.Fatal(err)
	}
	if err := idb.IndexBlockWithReadModel(block, model); err != nil {
		t.Fatal(err)
	}
	srv.invalidateMinerListCache()

	code, resp = getList("?state=all&limit=25")
	earnings, _ = resp["earnings"].(map[string]any)
	totals, _ := earnings["totals"].(map[string]any)
	if code != 200 || calls.Load() != 2 || earnings["available"] != true || earnings["partial"] != false ||
		earnings["indexed_height"] != "1" || earnings["source_node"] != "source-A" ||
		totals[minerA] != "9007199254740993" || totals[minerB] != "2500" || totals[minerZero] != "0" {
		t.Fatalf("enriched response mismatch: code=%d calls=%d resp=%v", code, calls.Load(), resp)
	}

	                                                                                               
	idb.BindHolderSource("source-B")
	code, resp = getList("?state=all&limit=25")
	earnings, _ = resp["earnings"].(map[string]any)
	if code != 200 || calls.Load() != 3 || earnings["available"] != false || earnings["totals"] != nil {
		t.Fatalf("source switch leaked stale earnings: code=%d calls=%d resp=%v", code, calls.Load(), resp)
	}

	                                                                                 
	listBody.Store(`{"schema_version":1,"chain_id":"51025","observed_height":"10","consistent":false,"state":"probation","items":[],"error":"snapshot changed"}`)
	code, resp = getList("?state=probation&limit=25")
	if code != 200 || resp["earnings"] != nil {
		t.Fatalf("inconsistent snapshot must not attach earnings: code=%d resp=%v", code, resp)
	}

	                                                                       
	srvNoDB := &server{timeout: time.Second, defaultNodes: srv.defaultNodes, allowedNodes: srv.allowedNodes, client: srv.client}
	listBody.Store(`{"schema_version":1,"chain_id":"51025","observed_height":"10","consistent":true,"state":"all","items":[{"address":"` + minerA + `"}],"has_more":false,"scan_truncated":false}`)
	w := httptest.NewRecorder()
	srvNoDB.handleMinerList(w, httptest.NewRequest(http.MethodGet, "/api/miner/list?state=all&limit=25", nil))
	var noDBResp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &noDBResp); err != nil {
		t.Fatal(err)
	}
	if e, _ := noDBResp["earnings"].(map[string]any); w.Code != 200 || e == nil || e["available"] != false {
		t.Fatalf("nil indexDB response=%d %v", w.Code, noDBResp)
	}
}
