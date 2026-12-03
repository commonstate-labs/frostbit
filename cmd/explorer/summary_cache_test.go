package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dex/cmd/explorer/indexdb"
	"dex/pb"

	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/proto"
)

func protoHTTPResponse(req *http.Request, msg proto.Message) *http.Response {
	body, _ := proto.Marshal(msg)
	return &http.Response{
		StatusCode:    http.StatusOK,
		ContentLength: int64(len(body)),
		Body:          io.NopCloser(bytes.NewReader(body)),
		Header:        http.Header{"Content-Type": []string{"application/x-protobuf"}},
		Request:       req,
	}
}

func TestCollectNodeSummaryConcurrencyAndDegradedShortCircuit(t *testing.T) {
	var statusCalls, heightCalls atomic.Int32
	var mode atomic.Int32                                                       
	client := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/status":
			statusCalls.Add(1)
		case "/heightquery":
			heightCalls.Add(1)
		}
		switch mode.Load() {
		case 0:
			select {
			case <-time.After(100 * time.Millisecond):
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
			if req.URL.Path == "/status" {
				return protoHTTPResponse(req, &pb.StatusResponse{Status: "running", IsMiner: true, LivenessState: 1}), nil
			}
			return protoHTTPResponse(req, &pb.HeightResponse{CurrentHeight: 12, LastAcceptedHeight: 12}), nil
		case 1:
			if req.URL.Path == "/heightquery" {
				select {
				case <-time.After(50 * time.Millisecond):
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
			}
			return nil, errors.New("tls: failed to verify certificate")
		case 2:
			if req.URL.Path == "/status" {
				return &http.Response{StatusCode: http.StatusInternalServerError, Body: io.NopCloser(strings.NewReader("boom")), Header: make(http.Header), Request: req}, nil
			}
			return protoHTTPResponse(req, &pb.HeightResponse{CurrentHeight: 15, LastAcceptedHeight: 15}), nil
		default:
			if req.URL.Path == "/status" {
				return protoHTTPResponse(req, &pb.StatusResponse{Status: "running"}), nil
			}
			return protoHTTPResponse(req, &pb.HeightResponse{CurrentHeight: 20, LastAcceptedHeight: 20}), nil
		}
	})}
	node := "node-0.example:19000"
	srv := &server{gateway: newNodeGateway(client, []string{node}, 8), timeout: time.Second, defaultNodes: []string{node}}

	                                                                                          
	start := time.Now()
	s, errs := srv.collectNodeSummary(context.Background(), node, false)
	if elapsed := time.Since(start); elapsed >= 180*time.Millisecond {
		t.Fatalf("healthy collectNodeSummary took %v, expected concurrent <180ms", elapsed)
	}
	if len(errs) != 0 || s.LastAcceptedHeight != 12 || statusCalls.Load() != 1 || heightCalls.Load() != 1 {
		t.Fatalf("unexpected healthy result: s=%+v errs=%v status=%d height=%d", s, errs, statusCalls.Load(), heightCalls.Load())
	}

	                                                                                                                            
	mode.Store(1)
	s, errs = srv.collectNodeSummary(context.Background(), node, false)
	if len(errs) != 1 || !strings.Contains(s.Error, "failed to verify certificate") || !srv.gateway.IsNodeDegraded(node) {
		t.Fatalf("expected single transport error and degraded state: s=%+v errs=%v degraded=%v", s, errs, srv.gateway.IsNodeDegraded(node))
	}
	scBefore, hcBefore := statusCalls.Load(), heightCalls.Load()
	s, errs = srv.collectNodeSummary(context.Background(), node, false)
	if len(errs) != 1 || statusCalls.Load()-scBefore != 1 || heightCalls.Load()-hcBefore != 0 {
		t.Fatalf("degraded node should short-circuit heightquery: dStatus=%d dHeight=%d errs=%v", statusCalls.Load()-scBefore, heightCalls.Load()-hcBefore, errs)
	}

	                                                                                                    
	mode.Store(3)
	scBefore, hcBefore = statusCalls.Load(), heightCalls.Load()
	s, errs = srv.collectNodeSummary(context.Background(), node, false)
	if len(errs) != 0 || s.LastAcceptedHeight != 20 || srv.gateway.IsNodeDegraded(node) || statusCalls.Load()-scBefore != 1 || heightCalls.Load()-hcBefore != 1 {
		t.Fatalf("recovered node mismatch: s=%+v errs=%v degraded=%v", s, errs, srv.gateway.IsNodeDegraded(node))
	}

	                                                       
	mode.Store(2)
	scBefore, hcBefore = statusCalls.Load(), heightCalls.Load()
	s, errs = srv.collectNodeSummary(context.Background(), node, false)
	if len(errs) != 1 || s.LastAcceptedHeight != 15 || statusCalls.Load()-scBefore != 1 || heightCalls.Load()-hcBefore != 1 {
		t.Fatalf("HTTP 500 should not short-circuit heightquery: s=%+v errs=%v dStatus=%d dHeight=%d", s, errs, statusCalls.Load()-scBefore, heightCalls.Load()-hcBefore)
	}
}

func TestWSSummaryWarmupInstantPushSWRAndBlockHeightDedup(t *testing.T) {
	var height atomic.Uint64
	height.Store(100)
	var rpcs atomic.Int32
	client := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		rpcs.Add(1)
		h := height.Load()
		switch req.URL.Path {
		case "/status":
			return protoHTTPResponse(req, &pb.StatusResponse{Status: "running", IsMiner: true, LivenessState: 1}), nil
		case "/heightquery":
			return protoHTTPResponse(req, &pb.HeightResponse{CurrentHeight: h, LastAcceptedHeight: h}), nil
		}
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("404")), Header: make(http.Header), Request: req}, nil
	})}
	nodes := []string{"n0.example:19000", "n1.example:19000"}
	var nowMu sync.Mutex
	curNow := time.Unix(1000, 0)
	sc := newSummaryCache(len(nodes))
	sc.now = func() time.Time { nowMu.Lock(); defer nowMu.Unlock(); return curNow }
	srv := &server{
		gateway:      newNodeGateway(client, nodes, 16),
		timeout:      time.Second,
		defaultNodes: nodes,
		summaryCache: sc,
	}
	hub := newWSHub(srv, 4, 4, 8, 4)
	srv.wsHub = hub
	go hub.run()
	<-hub.startedCh
	t.Cleanup(hub.Stop)

	                                                
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, ok, _ := srv.tryCachedSummary(nodes, false); ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, _, ok, _ := srv.tryCachedSummary(nodes, false); !ok {
		t.Fatal("summary warmup did not populate cache")
	}
	warmRPCs := rpcs.Load()

	                                                                                   
	httpSrv := httptest.NewServer(http.HandlerFunc(hub.handleWS))
	t.Cleanup(httpSrv.Close)
	wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	subParams, _ := json.Marshal(summarySubParams{Nodes: nodes, IncludeBlock: false})
	if err := conn.WriteJSON(wsMsg{Action: "sub", Topic: wsSummaryTopic, Params: subParams}); err != nil {
		t.Fatal(err)
	}
	readSummary := func(wantHeight uint64) summaryResponse {
		t.Helper()
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		var push struct {
			Topic string          `json:"topic"`
			Data  summaryResponse `json:"data"`
		}
		if err := conn.ReadJSON(&push); err != nil {
			t.Fatalf("read summary push: %v", err)
		}
		if push.Topic != wsSummaryTopic || len(push.Data.Nodes) != len(nodes) || push.Data.Nodes[0].LastAcceptedHeight != wantHeight {
			t.Fatalf("unexpected summary push: %+v wantHeight=%d", push, wantHeight)
		}
		return push.Data
	}
	readSummary(100)
	if got := rpcs.Load(); got != warmRPCs {
		t.Fatalf("instant summary sub triggered %d extra RPCs, want 0", got-warmRPCs)
	}

	                                                                                                                                               
	height.Store(101)
	nowMu.Lock()
	curNow = curNow.Add(summaryFreshTTL + time.Second)
	nowMu.Unlock()
	conn2, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn2.Close() })
	if err := conn2.WriteJSON(wsMsg{Action: "sub", Topic: wsSummaryTopic, Params: subParams}); err != nil {
		t.Fatal(err)
	}
	_ = conn2.SetReadDeadline(time.Now().Add(2 * time.Second))
	var firstPush, secondPush struct {
		Topic string          `json:"topic"`
		Data  summaryResponse `json:"data"`
	}
	if err := conn2.ReadJSON(&firstPush); err != nil || firstPush.Data.Nodes[0].LastAcceptedHeight != 100 {
		t.Fatalf("SWR immediate stale push mismatch: err=%v push=%+v", err, firstPush)
	}
	if err := conn2.ReadJSON(&secondPush); err != nil || secondPush.Data.Nodes[0].LastAcceptedHeight != 101 {
		t.Fatalf("SWR async refresh push mismatch: err=%v push=%+v", err, secondPush)
	}
	                                           
	readSummary(101)

	                                                                                                        
	height.Store(102)
	nowMu.Lock()
	curNow = curNow.Add(2 * time.Second)
	nowMu.Unlock()
	before102 := rpcs.Load()
	hub.OnSummaryBlockHeight(102)
	hub.OnBlockDirty(indexdb.BlockDirtySet{Height: 102})
	if _, _, ok, _ := srv.tryCachedSummary(nodes, false); !ok {
		t.Fatal("OnBlockDirty must never create a summary cache vacuum")
	}
	readSummary(102)
	time.Sleep(80 * time.Millisecond)
	if delta := rpcs.Load() - before102; delta != int32(len(nodes)*2) {
		t.Fatalf("same height 102 triggered %d RPCs, want %d (single deduped refresh)", delta, len(nodes)*2)
	}
}

func TestSummaryRESTSingleflightCancelBoundsAndWorkloadRegression(t *testing.T) {
	                                                                                            
	var statusCalls, heightCalls atomic.Int32
	gate := make(chan struct{})
	client := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/status":
			statusCalls.Add(1)
			<-gate
			return protoHTTPResponse(req, &pb.StatusResponse{Status: "running"}), nil
		case "/heightquery":
			heightCalls.Add(1)
			return protoHTTPResponse(req, &pb.HeightResponse{CurrentHeight: 50, LastAcceptedHeight: 50}), nil
		}
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("404")), Header: make(http.Header), Request: req}, nil
	})}
	node := "single.example:19000"
	srv := &server{
		gateway:      newNodeGateway(client, []string{node}, 16),
		timeout:      2 * time.Second,
		defaultNodes: []string{node},
		summaryCache: newSummaryCache(1),
	}
	cancelCtx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	canceledReq := httptest.NewRequest(http.MethodGet, "/api/summary", nil).WithContext(cancelCtx)
	canceledRec := httptest.NewRecorder()
	srv.handleSummary(canceledRec, canceledReq)

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			srv.handleSummary(rec, httptest.NewRequest(http.MethodGet, "/api/summary", nil))
			if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("code=%d cache-control=%q", rec.Code, rec.Header().Get("Cache-Control"))
			}
		}()
	}
	time.Sleep(30 * time.Millisecond)
	close(gate)
	wg.Wait()
	if statusCalls.Load() != 1 || heightCalls.Load() != 1 {
		t.Fatalf("50 concurrent cold requests triggered status=%d height=%d, want 1/1", statusCalls.Load(), heightCalls.Load())
	}

	                                                                       
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			srv.handleSummary(rec, httptest.NewRequest(http.MethodGet, "/api/summary", nil))
			if rec.Code != http.StatusOK {
				t.Errorf("hot hit status=%d", rec.Code)
			}
		}()
	}
	wg.Wait()
	if statusCalls.Load() != 1 || heightCalls.Load() != 1 {
		t.Fatalf("100 hot requests triggered extra RPCs: status=%d height=%d", statusCalls.Load(), heightCalls.Load())
	}
	stats := srv.summaryCache.Stats()
	if stats.Entries != 1 || stats.UsedBytes <= 0 || stats.UsedBytes > summaryCacheMaxBytes || stats.Inflight != 0 {
		t.Fatalf("unexpected summary cache stats: %+v", stats)
	}

	                                                                                                                         
	nodes20 := make([]string, 20)
	for i := range nodes20 {
		nodes20[i] = fmt.Sprintf("node-%02d.example:19000", i)
	}
	var seenMu sync.Mutex
	seenHosts := make(map[string]int)
	client20 := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		seenMu.Lock()
		seenHosts[req.URL.Host]++
		seenMu.Unlock()
		if req.URL.Path == "/status" {
			return protoHTTPResponse(req, &pb.StatusResponse{Status: "running"}), nil
		}
		return protoHTTPResponse(req, &pb.HeightResponse{CurrentHeight: 1, LastAcceptedHeight: 1}), nil
	})}
	srv20 := &server{
		gateway:      newNodeGateway(client20, nodes20, 32),
		timeout:      time.Second,
		defaultNodes: nodes20,
		summaryCache: newSummaryCache(len(nodes20)),
	}
	hub20 := newWSHub(srv20, 4, 4, 8, 4)
	srv20.wsHub = hub20
	hub20.refreshAndBroadcastSummary()
	if len(seenHosts) != wsSummaryWarmMaxNodes {
		t.Fatalf("unsubscribed warmup touched %d nodes, want %d", len(seenHosts), wsSummaryWarmMaxNodes)
	}
	for i := wsSummaryWarmMaxNodes; i < len(nodes20); i++ {
		if seenHosts[nodes20[i]] != 0 {
			t.Fatalf("warmup unexpectedly queried tail node %s", nodes20[i])
		}
	}

	                                                                           
	nodes5 := nodes20[:5]
	var total5 atomic.Int32
	var badDegraded atomic.Bool
	client5 := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		total5.Add(1)
		if req.URL.Host == nodes5[3] && badDegraded.Load() {
			return nil, errors.New("tls: bad certificate")
		}
		if req.URL.Path == "/status" {
			return protoHTTPResponse(req, &pb.StatusResponse{Status: "running"}), nil
		}
		return protoHTTPResponse(req, &pb.HeightResponse{CurrentHeight: 1, LastAcceptedHeight: 1}), nil
	})}
	srv5 := &server{gateway: newNodeGateway(client5, nodes5, 16), timeout: time.Second, defaultNodes: nodes5}
	srv5.collectSummary(context.Background(), nodes5, false)
	if got := total5.Load(); got != 10 {
		t.Fatalf("5 healthy nodes RPCs=%d, want 10", got)
	}
	badDegraded.Store(true)
	srv5.gateway.recordRequestFailure(nodes5[3], "tls: bad certificate")
	total5.Store(0)
	srv5.collectSummary(context.Background(), nodes5, false)
	if got := total5.Load(); got != 9 {
		t.Fatalf("4 healthy + 1 degraded node RPCs=%d, want 9", got)
	}
}

func TestWSHubStopCancelsSlowSummaryWarmupCleanly(t *testing.T) {
	started := make(chan struct{})
	var once sync.Once
	client := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		once.Do(func() { close(started) })
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}
	node := "slow.example:19000"
	srv := &server{
		gateway:      newNodeGateway(client, []string{node}, 4),
		timeout:      10 * time.Second,
		defaultNodes: []string{node},
		summaryCache: newSummaryCache(1),
	}
	hub := newWSHub(srv, 2, 2, 4, 2)
	srv.wsHub = hub
	go hub.run()
	<-hub.startedCh
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("summary warmup did not start")
	}
	stopDone := make(chan struct{})
	go func() {
		hub.Stop()
		close(stopDone)
	}()
	select {
	case <-stopDone:
	case <-time.After(2 * time.Second):
		t.Fatal("hub.Stop blocked on slow summary warmup")
	}
}

func TestPublicNodesExcludesLoopbackInMixedTopologyAndPreservesLocalNetworks(t *testing.T) {
	                                        
	for _, raw := range []string{
		"127.0.0.1:19000", "127.0.0.2:19000", "[::1]:19000", "::1",
		"[0:0:0:0:0:0:0:1]:19000", "[::1%lo]:19000", "[::ffff:127.0.0.1]:19000",
		"localhost:19000", "LOCALHOST.:19000", "sub.localhost:19000",
		"0.0.0.0:19000", "[::]:19000", "[::ffff:0.0.0.0]:19000",
	} {
		if !isLoopbackExplorerNode(raw) {
			t.Fatalf("isLoopbackExplorerNode(%q) = false, want true", raw)
		}
	}
	for _, raw := range []string{
		"192.168.1.34:6000", "10.0.0.5:19000", "203.0.113.10:19000",
		"node-0.example:19000", "localhost-node.example:19000",
	} {
		if isLoopbackExplorerNode(raw) {
			t.Fatalf("isLoopbackExplorerNode(%q) = true, want false", raw)
		}
	}

	                                                                                                                                             
	mixed := []string{
		"127.0.0.1:19000",
		"203.0.113.1:19000", "203.0.113.2:19000", "203.0.113.3:19000",
		"203.0.113.4:19000", "203.0.113.5:19000", "203.0.113.6:19000", "203.0.113.7:19000",
	}
	var seenMu sync.Mutex
	seenHosts := make(map[string]int)
	client := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		seenMu.Lock()
		seenHosts[req.URL.Host]++
		seenMu.Unlock()
		if req.URL.Path == "/status" {
			return protoHTTPResponse(req, &pb.StatusResponse{Status: "running"}), nil
		}
		return protoHTTPResponse(req, &pb.HeightResponse{CurrentHeight: 88, LastAcceptedHeight: 88}), nil
	})}
	srv := &server{
		gateway:      newNodeGateway(client, mixed, 16),
		timeout:      time.Second,
		defaultNodes: mixed,
		count:        len(mixed),
		summaryCache: newSummaryCache(len(mixed)),
	}
	hub := newWSHub(srv, 4, 4, 8, 4)
	srv.wsHub = hub

	recNodes := httptest.NewRecorder()
	srv.handleNodes(recNodes, httptest.NewRequest(http.MethodGet, "/api/nodes", nil))
	var nodesResp nodesResponse
	if err := json.Unmarshal(recNodes.Body.Bytes(), &nodesResp); err != nil {
		t.Fatal(err)
	}
	if nodesResp.Count != 7 || len(nodesResp.Nodes) != 7 || nodesResp.Nodes[0] != "203.0.113.1:19000" {
		t.Fatalf("unexpected /api/nodes: %+v", nodesResp)
	}
	for _, n := range nodesResp.Nodes {
		if isLoopbackExplorerNode(n) {
			t.Fatalf("/api/nodes leaked loopback %q", n)
		}
	}

	                                                                                                 
	hub.refreshAndBroadcastSummary()
	if len(seenHosts) != 6 || seenHosts["127.0.0.1:19000"] != 0 || seenHosts["203.0.113.7:19000"] != 0 {
		t.Fatalf("warmup hosts=%v, want exact first 6 non-loopback nodes", seenHosts)
	}
	if srv.isSummaryWarmNode("127.0.0.1:19000") || srv.isSummaryWarmNode("203.0.113.7:19000") || !srv.isSummaryWarmNode("203.0.113.6:19000") {
		t.Fatal("isSummaryWarmNode did not align with first 6 public nodes")
	}

	                                                                     
	recSum := httptest.NewRecorder()
	srv.handleSummary(recSum, httptest.NewRequest(http.MethodGet, "/api/summary", nil))
	var sumResp summaryResponse
	if err := json.Unmarshal(recSum.Body.Bytes(), &sumResp); err != nil {
		t.Fatal(err)
	}
	if len(sumResp.Selected) != 7 || sumResp.Selected[0] != "203.0.113.1:19000" {
		t.Fatalf("default /api/summary selected=%v, want 7 public nodes", sumResp.Selected)
	}
	if wsNodes := hub.resolveSummaryNodes(nil); len(wsNodes) != 7 || wsNodes[0] != "203.0.113.1:19000" {
		t.Fatalf("WS default summary nodes=%v, want 7 public nodes", wsNodes)
	}

	                                                                              
	if resolved, ok := srv.gateway.Resolve("auto"); !ok || resolved == "" {
		t.Fatalf("auto resolution broken: %q %v", resolved, ok)
	}
	if srv.pickNode("127.0.0.1:19000") != "127.0.0.1:19000" || srv.pickNode("127.0.0.1:19999") != "" {
		t.Fatal("loopback allowlist boundary broken")
	}
	recExplicit := httptest.NewRecorder()
	srv.handleSummary(recExplicit, httptest.NewRequest(http.MethodGet, "/api/summary?nodes=127.0.0.1:19000", nil))
	var expResp summaryResponse
	if err := json.Unmarshal(recExplicit.Body.Bytes(), &expResp); err != nil || len(expResp.Selected) != 1 || expResp.Selected[0] != "127.0.0.1:19000" {
		t.Fatalf("explicit allowlisted loopback failed: err=%v resp=%+v", err, expResp)
	}

	                                                         
	for _, localNodes := range [][]string{
		{"127.0.0.1:16000", "[::1]:16001", "localhost:16002"},
		{"127.0.0.1:19000"},
	} {
		localSrv := &server{defaultNodes: localNodes, count: len(localNodes)}
		rec := httptest.NewRecorder()
		localSrv.handleNodes(rec, httptest.NewRequest(http.MethodGet, "/api/nodes", nil))
		var resp nodesResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Count != len(localNodes) || len(resp.Nodes) != len(localNodes) {
			t.Fatalf("pure-loopback local network should retain all nodes: got %+v want %v", resp, localNodes)
		}
	}
}
