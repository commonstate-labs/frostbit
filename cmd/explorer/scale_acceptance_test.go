package main

import (
	"context"
	"dex/cmd/explorer/indexdb"
	"dex/pb"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/proto"
)

func TestNodeGatewayHealthBalancingWriteIsolationAndNo3sTruncate(t *testing.T) {
	var hitsA, hitsB, hitsC atomic.Int32
	client := &http.Client{
		Timeout: 100 * time.Millisecond,                                               
		Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/heightquery":
				var h uint64
				switch req.URL.Host {
				case "node-a:19000":
					h = 100
				case "node-b:19000":
					h = 101                
				case "node-c:19000":
					h = 90                                       
				}
				raw, _ := proto.Marshal(&pb.HeightResponse{LastAcceptedHeight: h})
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw))), Header: make(http.Header), Request: req}, nil
			case "/slowread":
				<-req.Context().Done()
				return nil, req.Context().Err()
			case "/tx":
				                                                                                                       
				select {
				case <-time.After(220 * time.Millisecond):
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok")), Header: make(http.Header), Request: req}, nil
			}
			switch req.URL.Host {
			case "node-a:19000":
				hitsA.Add(1)
			case "node-b:19000":
				hitsB.Add(1)
			case "node-c:19000":
				hitsC.Add(1)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok")), Header: make(http.Header), Request: req}, nil
		}),
	}
	gw := newNodeGateway(client, []string{"node-a:19000", "node-b:19000", "node-c:19000"}, 2)
	gw.probeAllNodes(context.Background())

	                                                                                           
	seen := map[string]int{}
	for i := 0; i < 10; i++ {
		n, ok := gw.Resolve("auto")
		if !ok {
			t.Fatal("Resolve(auto) failed")
		}
		seen[n]++
	}
	if seen["node-a:19000"] == 0 || seen["node-b:19000"] == 0 || seen["node-c:19000"] != 0 {
		t.Fatalf("balanced selection = %+v, want only node-a and node-b", seen)
	}

	                                                                                                             
	readCtx, cancelReads := context.WithCancel(context.Background())
	defer cancelReads()
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequestWithContext(readCtx, http.MethodGet, "https://node-a:19000/slowread", nil)
			_, _ = gw.Do(req)
		}()
	}
	deadline := time.Now().Add(time.Second)
	for len(gw.global) < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(gw.global) != 2 {
		t.Fatalf("read global slots not saturated: %d", len(gw.global))
	}
	txCtx, cancelTx := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelTx()
	txReq, _ := http.NewRequestWithContext(txCtx, http.MethodPost, "https://node-a:19000/tx", strings.NewReader("tx"))
	resp, err := gw.Do(txReq)
	if err != nil {
		t.Fatalf("write /tx blocked or truncated by 100ms timeout: %v", err)
	}
	_ = resp.Body.Close()
	cancelReads()
	wg.Wait()

	                                                   
	gw.StartHealthProbe(20 * time.Millisecond)
	time.Sleep(30 * time.Millisecond)
	gw.Stop()
}

func TestResourceGuardFiveLanesAndHeavyShortWait(t *testing.T) {
	if got := explorerBudgetForRoute("/api/ws").class; got != explorerWorkWS {
		t.Fatalf("/api/ws class=%v, want ws", got)
	}
	if got := explorerBudgetForRoute("/api/orderbook").class; got != explorerWorkRead {
		t.Fatalf("/api/orderbook class=%v, want read", got)
	}
	if got := explorerBudgetForRoute("/api/wallet/deposit-address").class; got != explorerWorkDepositAddress {
		t.Fatalf("/api/wallet/deposit-address class=%v, want deposit_address", got)
	}

	guard := newResourceGuard(16)
	guard.gates[explorerWorkHeavy] = make(chan struct{}, 1)
	guard.heavyWait = 200 * time.Millisecond

	entered := make(chan struct{})
	h := guard.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/summary" {
			select {
			case <-entered:
			default:
				close(entered)
				time.Sleep(60 * time.Millisecond)
			}
		}
		w.WriteHeader(http.StatusOK)
	}))

	                                                                                                              
	var firstCode int
	done := make(chan struct{})
	go func() {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/summary", nil)
		req.RemoteAddr = "10.0.0.1:1000"
		h.ServeHTTP(rr, req)
		firstCode = rr.Code
		close(done)
	}()
	<-entered

	                                                       
	wsRR := httptest.NewRecorder()
	wsReq := httptest.NewRequest(http.MethodGet, "/api/ws", nil)
	wsReq.RemoteAddr = "10.0.0.2:1000"
	h.ServeHTTP(wsRR, wsReq)
	if wsRR.Code != http.StatusOK {
		t.Fatalf("/api/ws blocked by heavy: %d", wsRR.Code)
	}

	secondRR := httptest.NewRecorder()
	secondReq := httptest.NewRequest(http.MethodGet, "/api/summary", nil)
	secondReq.RemoteAddr = "10.0.0.3:1000"
	h.ServeHTTP(secondRR, secondReq)
	<-done
	if firstCode != http.StatusOK || secondRR.Code != http.StatusOK {
		t.Fatalf("heavy short wait failed: first=%d second=%d", firstCode, secondRR.Code)
	}

	                                                              
	for i := 0; i < 5; i++ {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/wallet/deposit-address", nil)
		req.RemoteAddr = "10.0.0.9:1000"
		h.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("deposit-address #%d status=%d, want 200", i+1, rr.Code)
		}
	}
	rr6 := httptest.NewRecorder()
	req6 := httptest.NewRequest(http.MethodPost, "/api/wallet/deposit-address", nil)
	req6.RemoteAddr = "10.0.0.9:1000"
	h.ServeHTTP(rr6, req6)
	if rr6.Code != http.StatusTooManyRequests {
		t.Fatalf("deposit-address #6 status=%d, want 429", rr6.Code)
	}
}

func TestCDNCacheHeadersStaticBlockTxAndBalancePagingAndMetrics(t *testing.T) {
	                         
	webDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(webDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "assets", "app.abc123.js"), []byte("console.log(1)"), 0o644); err != nil {
		t.Fatal(err)
	}
	staticHandler := explorerStaticHandler(webDir)
	rrAsset := httptest.NewRecorder()
	staticHandler.ServeHTTP(rrAsset, httptest.NewRequest(http.MethodGet, "/assets/app.abc123.js", nil))
	if got := rrAsset.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Fatalf("/assets Cache-Control=%q, want immutable", got)
	}

	                                                                                        
	const nodeHost = "obs.local:19000"
	const owner = "0x1111111111111111111111111111111111111111"
	txFinal := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{TxId: "tx-ok", FromAddress: owner, Status: pb.Status_SUCCEED, ExecutedHeight: 12},
	}}}
	txPending := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{TxId: "tx-pending", FromAddress: owner, Status: pb.Status_PENDING},
	}}}
	client := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/getblock":
			raw, _ := proto.Marshal(&pb.GetBlockResponse{Block: &pb.Block{BlockHash: "blk-12", Header: &pb.BlockHeader{Height: 12}}})
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw))), Header: make(http.Header), Request: req}, nil
		case "/getdata":
			body, _ := io.ReadAll(req.Body)
			var q pb.GetData
			_ = proto.Unmarshal(body, &q)
			var payload []byte
			if q.TxId == "tx-ok" {
				payload, _ = proto.Marshal(txFinal)
			} else {
				payload, _ = proto.Marshal(txPending)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(payload))), Header: make(http.Header), Request: req}, nil
		case "/gettxreceipt":
			body, _ := io.ReadAll(req.Body)
			var q pb.GetData
			_ = proto.Unmarshal(body, &q)
			if q.TxId == "tx-ok" {
				raw, _ := proto.Marshal(&pb.Receipt{TxId: "tx-ok", Status: "SUCCEED", BlockHeight: 12})
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw))), Header: make(http.Header), Request: req}, nil
			}
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("not found")), Header: make(http.Header), Request: req}, nil
		case "/account/balances/page":
			cur := req.URL.Query().Get("cursor")
			page := map[string]*pb.TokenBalance{}
			next := ""
			switch cur {
			case "":
				for i := 0; i < 256; i++ {
					page[fmt.Sprintf("tok-%04d", i)] = &pb.TokenBalance{Balance: "1"}
				}
				next = "tok-0255"
			case "tok-0255":
				for i := 256; i < 512; i++ {
					page[fmt.Sprintf("tok-%04d", i)] = &pb.TokenBalance{Balance: "1"}
				}
				next = "tok-0511"
			case "tok-0511":
				for i := 512; i < 522; i++ {
					page[fmt.Sprintf("tok-%04d", i)] = &pb.TokenBalance{Balance: "1"}
				}
			}
			raw, _ := json.Marshal(map[string]any{"balances": page, "next_cursor": next})
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw))), Header: make(http.Header), Request: req}, nil
		}
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("nf")), Header: make(http.Header), Request: req}, nil
	})}
	gw := newNodeGateway(client, []string{nodeHost}, 8)
	guard := newResourceGuard(16)
	srv := &server{client: client, gateway: gw, guard: guard, timeout: time.Second, defaultNodes: []string{nodeHost}, allowedNodes: map[string]struct{}{nodeHost: {}}}
	srv.wsHub = newWSHub(srv, 100, 12, 100, 2)

	rrBlk := httptest.NewRecorder()
	srv.handleBlock(rrBlk, httptest.NewRequest(http.MethodGet, "/api/block?height=12", nil))
	if !strings.Contains(rrBlk.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("GET /api/block Cache-Control=%q, want immutable", rrBlk.Header().Get("Cache-Control"))
	}
	rrTxOK := httptest.NewRecorder()
	srv.handleTx(rrTxOK, httptest.NewRequest(http.MethodGet, "/api/tx?tx_id=tx-ok", nil))
	if !strings.Contains(rrTxOK.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("GET finalized /api/tx Cache-Control=%q, want immutable", rrTxOK.Header().Get("Cache-Control"))
	}
	rrTxPend := httptest.NewRecorder()
	srv.handleTx(rrTxPend, httptest.NewRequest(http.MethodGet, "/api/tx?tx_id=tx-pending", nil))
	if rrTxPend.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GET pending /api/tx Cache-Control=%q, want no-store", rrTxPend.Header().Get("Cache-Control"))
	}

	bals, complete, err := srv.fetchAccountBalancesPaged(context.Background(), "auto", owner)
	if err != nil || !complete || len(bals) != 522 {
		t.Fatalf("paged balances len=%d complete=%v err=%v", len(bals), complete, err)
	}

	rrMet := httptest.NewRecorder()
	srv.handleMetrics(rrMet, httptest.NewRequest(http.MethodGet, "/api/metrics", nil))
	if rrMet.Code != http.StatusOK || !strings.Contains(rrMet.Body.String(), `"gateway"`) || !strings.Contains(rrMet.Body.String(), `"ws"`) {
		t.Fatalf("metrics response unexpected: %d %s", rrMet.Code, rrMet.Body.String())
	}
}

func TestWSHubSingleSubSingleflightRequestIDIsolationDirtyBroadcastAndNoBanOnCapacity(t *testing.T) {
	var obCalls, posCalls atomic.Int32
	node := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/orderbook":
			obCalls.Add(1)
			time.Sleep(15 * time.Millisecond)
			_, _ = w.Write([]byte(`{"pair":"FB_ETH.USDT","bids":[{"price":"100","amount":"5","total":"5"}],"asks":[]}`))
		case "/trades":
			_, _ = w.Write([]byte(`[]`))
		case "/future/positions":
			posCalls.Add(1)
			_, _ = w.Write([]byte(`{"positions":[],"total":0,"offset":0,"limit":500}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(node.Close)
	addr := strings.TrimPrefix(node.URL, "https://")
	srv := &server{client: node.Client(), timeout: 3 * time.Second, defaultNodes: []string{addr}, allowedNodes: map[string]struct{}{addr: {}}}

	                                                                                                  
	hub := newWSHub(srv, 64, 12, 2, 4)
	hub.maxPrivateGroups = 1
	hub.maxPublicGroups = 2
	go hub.run()
	<-hub.startedCh
	t.Cleanup(hub.Stop)

	httpSrv := httptest.NewServer(http.HandlerFunc(hub.handleWS))
	t.Cleanup(httpSrv.Close)
	wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http")

	dial := func() *websocket.Conn {
		c, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
		if err != nil {
			t.Fatalf("dial ws: %v", err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}

	                                                                                                                             
	c1, c2 := dial(), dial()
	_ = c1.WriteJSON(wsMsg{Action: "sub", Topic: "my_positions", Params: json.RawMessage(`{"node":"` + addr + `","address":"0xaaaa","request_id":"req-A"}`)})
	_ = c2.WriteJSON(wsMsg{Action: "sub", Topic: "my_positions", Params: json.RawMessage(`{"node":"` + addr + `","address":"0xaaaa","request_id":"req-B"}`)})

	readPush := func(c *websocket.Conn) map[string]any {
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		var m map[string]any
		if err := c.ReadJSON(&m); err != nil {
			t.Fatalf("read ws push: %v", err)
		}
		return m
	}
	p1, p2 := readPush(c1), readPush(c2)
	if d1, _ := p1["data"].(map[string]any); d1["request_id"] != "req-A" {
		t.Fatalf("c1 request_id = %v, want req-A", p1)
	}
	if d2, _ := p2["data"].(map[string]any); d2["request_id"] != "req-B" {
		t.Fatalf("c2 request_id = %v, want req-B", p2)
	}
	if st := hub.Stats(); st.PrivateGroups != 1 {
		t.Fatalf("private groups = %d, want 1 (shared across different request_id)", st.PrivateGroups)
	}

	                                                                                                                                      
	c3 := dial()
	for i := 0; i < wsAbuseThreshold+3; i++ {
		_ = c3.WriteJSON(wsMsg{Action: "sub", Topic: "my_positions", Params: json.RawMessage(`{"node":"` + addr + `","address":"0xbbbb","request_id":"req-overflow"}`)})
		errFrame := readPush(c3)
		if errFrame["code"] != "CAPACITY_REACHED" {
			t.Fatalf("overflow frame = %+v, want CAPACITY_REACHED", errFrame)
		}
	}
	                                                                  
	c4 := dial()
	_ = c3.WriteJSON(wsMsg{Action: "sub", Topic: "orderbook", Params: json.RawMessage(`{"node":"` + addr + `","pair":"FB_ETH.USDT"}`)})
	_ = c4.WriteJSON(wsMsg{Action: "sub", Topic: "orderbook", Params: json.RawMessage(`{"node":"` + addr + `","pair":"FB_ETH.USDT"}`)})
	_ = readPush(c3)
	_ = readPush(c4)
	                                                                                                       
	if got := obCalls.Load(); got > 2 {
		t.Fatalf("orderbook calls = %d, expected singleflight coalescing", got)
	}

	                                                                                                       
	beforePos := posCalls.Load()
	beforeOB := obCalls.Load()
	hub.OnBlockDirty(indexdb.BlockDirtySet{
		Height:    88,
		SpotPairs: map[string]struct{}{"FB_ETH.USDT": {}},
	})
	                           
	time.Sleep(100 * time.Millisecond)
	if obCalls.Load() <= beforeOB {
		t.Fatalf("dirty spot pair did not trigger orderbook refresh")
	}
	if posCalls.Load() != beforePos {
		t.Fatalf("clean private group unexpectedly refreshed: before=%d after=%d", beforePos, posCalls.Load())
	}
	if h := hub.Stats().LatestHeight; h != 88 {
		t.Fatalf("hub latestHeight=%d, want 88", h)
	}
}

func TestAggregateRawFutureOrderBookFallbackStripsOwnerAndMergesLevels(t *testing.T) {
	raw := []byte(`{"data":{"pair":"FB_ETH.USDT","bids":[{"order_id":"b1","owner":"0xdead","price":"100","amount":"50","filled":"10"},{"order_id":"b2","owner":"0xbeef","price":"100","amount":"30","filled":"0"},{"order_id":"b3","owner":"0xcafe","price":"99","amount":"20","filled":"0"}],"asks":[{"order_id":"a1","owner":"0x1111","price":"101","amount":"40","filled":"5"}]}}`)
	out := aggregateRawFutureOrderBook(raw, "FB_ETH.USDT", 1)
	if strings.Contains(string(out), `"owner"`) {
		t.Fatalf("aggregated fallback leaked owner: %s", string(out))
	}
	var got aggregatedFutureOrderBookResponse
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !got.Aggregated || len(got.Bids) != 1 || got.Bids[0].Price != "100" || got.Bids[0].Amount != "70" || len(got.Asks) != 1 || got.Asks[0].Amount != "35" {
		t.Fatalf("unexpected aggregated book: %+v", got)
	}
}
