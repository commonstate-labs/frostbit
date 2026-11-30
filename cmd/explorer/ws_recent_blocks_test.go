package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dex/cmd/explorer/indexdb"

	"github.com/gorilla/websocket"
)

func openRecentBlocksSocket(t *testing.T, hub *wsHub) *websocket.Conn {
	t.Helper()
	go hub.run()
	<-hub.startedCh
	httpServer := httptest.NewServer(http.HandlerFunc(hub.handleWS))
	t.Cleanup(httpServer.Close)
	t.Cleanup(hub.Stop)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(httpServer.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func subscribeRecentBlocks(t *testing.T, conn *websocket.Conn, node string) {
	t.Helper()
	params, err := json.Marshal(recentBlocksRequest{Node: node, Count: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(wsMsg{Action: "sub", Topic: wsRecentBlocksTopic, Params: params}); err != nil {
		t.Fatal(err)
	}
}

func readRecentBlockHash(t *testing.T, conn *websocket.Conn, want string) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(wsRecentBlocksRefreshInterval + 3*time.Second)); err != nil {
		t.Fatal(err)
	}
	var push struct {
		Topic string               `json:"topic"`
		Data  recentBlocksResponse `json:"data"`
	}
	if err := conn.ReadJSON(&push); err != nil {
		t.Fatal(err)
	}
	if push.Topic != wsRecentBlocksTopic || push.Data.Error != "" || len(push.Data.Blocks) != 1 || push.Data.Blocks[0].BlockHash != want {
		t.Fatalf("expected recent blocks from %q, got %+v", want, push)
	}
}

func TestWSRecentBlocksArriveDuringSlowSummaryAndOnReentry(t *testing.T) {
	summaryStarted, releaseSummary := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var blockCalls atomic.Int32
	node := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			once.Do(func() { close(summaryStarted) })
			select {
			case <-releaseSummary:
			case <-r.Context().Done():
			}
		case "/getrecentblocks":
			blockCalls.Add(1)
			_, _ = w.Write([]byte(`{"blocks":[{"height":10,"block_hash":"tip"}]}`))
		}
	}))
	t.Cleanup(node.Close)
	address := strings.TrimPrefix(node.URL, "https://")
	srv := &server{client: node.Client(), timeout: 10 * time.Second, defaultNodes: []string{address}}
	conn := openRecentBlocksSocket(t, newWSHub(srv, 1, 2, 2, 2))
	t.Cleanup(func() { close(releaseSummary) })
	if err := conn.WriteJSON(wsMsg{Action: "sub", Topic: "summary"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-summaryStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("summary did not reach upstream")
	}

	subscribeRecentBlocks(t, conn, address)
	readRecentBlockHash(t, conn, "tip")
	if err := conn.WriteJSON(wsMsg{Action: "unsub", Topic: wsRecentBlocksTopic}); err != nil {
		t.Fatal(err)
	}
	subscribeRecentBlocks(t, conn, address)
	readRecentBlockHash(t, conn, "tip")
	if got := blockCalls.Load(); got != 1 {
		t.Fatalf("two subscriptions made %d upstream reads, want one", got)
	}
}

func TestWSRecentBlocksDiscardsResponseAfterNodeSwitch(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	oldNode := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = w.Write([]byte(`{"blocks":[{"height":10,"block_hash":"old-node"}]}`))
	}))
	t.Cleanup(oldNode.Close)
	newNode := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"blocks":[{"height":10,"block_hash":"new-node"}]}`))
	}))
	t.Cleanup(newNode.Close)
	oldAddress, newAddress := strings.TrimPrefix(oldNode.URL, "https://"), strings.TrimPrefix(newNode.URL, "https://")
	hub := newWSHub(&server{client: oldNode.Client(), timeout: 10 * time.Second}, 1, 1, 1, 2)
	conn := openRecentBlocksSocket(t, hub)
	t.Cleanup(func() { unblock.Do(func() { close(release) }) })

	subscribeRecentBlocks(t, conn, oldAddress)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("old node fetch did not start")
	}
	subscribeRecentBlocks(t, conn, newAddress)
	                                                                        
	                                                                        
	pong := make(chan struct{})
	conn.SetPongHandler(func(string) error { close(pong); return nil })
	if err := conn.WriteControl(websocket.PingMessage, []byte("switched"), time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	go func() {
		select {
		case <-pong:
		case <-release:
		}
		unblock.Do(func() { close(release) })
	}()
	readRecentBlockHash(t, conn, "new-node")
}

func TestWSRecentBlocksRefreshesLaggingNodeWithoutAnotherEvent(t *testing.T) {
	for _, workers := range []int{1, 2} {
		t.Run(fmt.Sprintf("workers=%d", workers), func(t *testing.T) {
			t.Parallel()
			var tip atomic.Uint64
			tip.Store(10)
			node := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				height := tip.Load()
				_ = json.NewEncoder(w).Encode(recentBlocksResponse{Blocks: []blockHeaderInfo{{
					Height: height, BlockHash: fmt.Sprintf("block-%d", height),
				}}})
			}))
			t.Cleanup(node.Close)
			address := strings.TrimPrefix(node.URL, "https://")
			srv := &server{client: node.Client(), timeout: 10 * time.Second}
			hub := newWSHub(srv, 1, 1, 1, workers)
			conn := openRecentBlocksSocket(t, hub)
			                                                                     
			                                                               
			srv.noteRecentBlockFinalized(11, "block-11")
			subscribeRecentBlocks(t, conn, address)
			readRecentBlockHash(t, conn, "block-10")
			tip.Store(11)
			readRecentBlockHash(t, conn, "block-11")
		})
	}
}

func TestWSRecentBlocksRetriesAfterFullQueue(t *testing.T) {
	h := &wsHub{outboundSlots: make(chan struct{}, 1)}
	key := subKey{topic: wsRecentBlocksTopic, params: "{}"}
	client := &wsClient{
		subs: map[string]json.RawMessage{key.topic: json.RawMessage(key.params)},
		send: make(chan wsOutboundMessage, 1),
	}
	push := func(data string) { h.pushGroup(key, []*wsClient{client}, topicPayload{data: json.RawMessage(data)}) }
	client.send <- wsOutboundMessage{}
	push(`{"blocks":[]}`)
	if len(h.outboundSlots) != 0 || len(client.lastHash) != 0 {
		t.Fatal("full client queue kept a reservation or marked the frame as delivered")
	}
	<-client.send
	push(`{"blocks":[]}`)
	select {
	case msg := <-client.send:
		msg.release()
	default:
		t.Fatal("client missed the retry")
	}
	push(`{"blocks":[]}`)
	if len(client.send) != 0 {
		t.Fatal("unchanged block list was queued twice")
	}
	client.closeOutbound()
	push(`{"blocks":[{"height":1}]}`)
	if len(h.outboundSlots) != 0 || len(client.send) != 0 {
		t.Fatal("closed client retained an outbound reservation or accepted a frame")
	}
}

func TestWSRecentBlocksAutoHotCacheFastPathAndNoHeadOfLineBlocking(t *testing.T) {
	rows := recentBlockRows(100, "hot")
	n0 := &recentBlocksTestNode{rows: rows}
	n1 := &recentBlocksTestNode{rows: rows}
	slowStarted, releaseSlow := make(chan struct{}), make(chan struct{})
	var slowOnce sync.Once
	slowNode := &recentBlocksTestNode{
		rows: rows,
		before: func(ctx context.Context) {
			slowOnce.Do(func() { close(slowStarted) })
			select {
			case <-releaseSlow:
			case <-ctx.Done():
			}
		},
	}
	t.Cleanup(func() { close(releaseSlow) })
	s, addrs := newAutoRecentBlocksTestServer(t, []*recentBlocksTestNode{n0, n1, slowNode}, []uint64{100, 100, 100})
	hub := newWSHub(s, 8, 4, 8, 4)

	connA := openRecentBlocksSocket(t, hub)
	rawAuto, _ := json.Marshal(recentBlocksRequest{Node: "auto", Count: 100})
	if err := connA.WriteJSON(wsMsg{Action: "sub", Topic: wsRecentBlocksTopic, Params: rawAuto}); err != nil {
		t.Fatal(err)
	}
	var pushA struct {
		Topic string               `json:"topic"`
		Data  recentBlocksResponse `json:"data"`
	}
	_ = connA.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := connA.ReadJSON(&pushA); err != nil || len(pushA.Data.Blocks) != 100 {
		t.Fatalf("client A initial push err=%v len=%d", err, len(pushA.Data.Blocks))
	}
	n0.checkCalls(t, 100)
	n1.checkCalls(t)

	                                                        
	srvHTTP := httptest.NewServer(http.HandlerFunc(hub.handleWS))
	t.Cleanup(srvHTTP.Close)
	wsURL := "ws" + strings.TrimPrefix(srvHTTP.URL, "http")
	connB, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connB.Close() })
	rawSlow, _ := json.Marshal(recentBlocksRequest{Node: addrs[2], Count: 100})
	if err := connB.WriteJSON(wsMsg{Action: "sub", Topic: wsRecentBlocksTopic, Params: rawSlow}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-slowStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("slow explicit node fetch did not start")
	}

	                                                                                                             
	connC, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connC.Close() })
	start := time.Now()
	if err := connC.WriteJSON(wsMsg{Action: "sub", Topic: wsRecentBlocksTopic, Params: rawAuto}); err != nil {
		t.Fatal(err)
	}
	var pushC struct {
		Topic string               `json:"topic"`
		Data  recentBlocksResponse `json:"data"`
	}
	_ = connC.SetReadDeadline(time.Now().Add(time.Second))
	if err := connC.ReadJSON(&pushC); err != nil || len(pushC.Data.Blocks) != 100 {
		t.Fatalf("client C fast-path push err=%v len=%d", err, len(pushC.Data.Blocks))
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("hot-cache fast path took %v, expected immediate memory hit", elapsed)
	}
	n0.checkCalls(t)
	n1.checkCalls(t)
}

func TestWSRecentBlocksAllFailedDoesNotPoisonTopicCache(t *testing.T) {
	rows := recentBlockRows(10, "ok")
	n0 := &recentBlocksTestNode{rows: rows, offline: true}
	n1 := &recentBlocksTestNode{rows: rows, offline: true}
	n2 := &recentBlocksTestNode{rows: rows, offline: true}
	s, _ := newAutoRecentBlocksTestServer(t, []*recentBlocksTestNode{n0, n1, n2}, []uint64{10, 10, 10})
	hub := newWSHub(s, 4, 4, 8, 4)

	go hub.run()
	<-hub.startedCh
	t.Cleanup(hub.Stop)
	httpServer := httptest.NewServer(http.HandlerFunc(hub.handleWS))
	t.Cleanup(httpServer.Close)
	wsURL := "ws" + strings.TrimPrefix(httpServer.URL, "http")

	connA, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connA.Close() })
	subscribeRecentBlocks(t, connA, "auto")
	_ = connA.SetReadDeadline(time.Now().Add(3 * time.Second))
	var errPush struct {
		Topic string               `json:"topic"`
		Data  recentBlocksResponse `json:"data"`
	}
	if err := connA.ReadJSON(&errPush); err != nil || errPush.Data.Error == "" {
		t.Fatalf("expected error push when all nodes fail, got err=%v push=%+v", err, errPush)
	}

	                                                                                 
	n0.mu.Lock()
	n0.offline = false
	n0.mu.Unlock()
	connB, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connB.Close() })
	subscribeRecentBlocks(t, connB, "auto")
	readRecentBlockHash(t, connB, "ok-10")
}

func TestWSRecentBlocksOnBlockDirtyDedupAndFallback(t *testing.T) {
	n0 := &recentBlocksTestNode{rows: recentBlockRows(100, "a")}
	s, _ := newAutoRecentBlocksTestServer(t, []*recentBlocksTestNode{n0}, []uint64{100})
	hub := newWSHub(s, 4, 4, 8, 4)
	conn := openRecentBlocksSocket(t, hub)

	subscribeRecentBlocks(t, conn, "auto")
	readRecentBlockHash(t, conn, "a-100")
	n0.checkCalls(t, 1)

	                                               
	n0.set(recentBlockRows(101, "a"))
	s.noteRecentBlockFinalized(101, "a-101")
	hub.InvalidateRecentBlocksCache()
	hub.TriggerRecentBlocks()
	readRecentBlockHash(t, conn, "a-101")
	n0.checkCalls(t, 1)

	                                                                                       
	hub.OnBlockDirty(indexdb.BlockDirtySet{Height: 101})
	time.Sleep(120 * time.Millisecond)
	n0.checkCalls(t)

	                                                                                                             
	n0.set(recentBlockRows(102, "a"))
	fallbackStart := time.Now()
	hub.OnBlockDirty(indexdb.BlockDirtySet{Height: 102})
	readRecentBlockHash(t, conn, "a-102")
	if elapsed := time.Since(fallbackStart); elapsed >= time.Second {
		t.Fatalf("OnBlockDirty fallback took %v, expected immediate trigger (<1s)", elapsed)
	}
	n0.checkCalls(t, 1)
}

func TestWSRecentBlocksAutoNoRedundantPushAcrossDistinctTimestamps(t *testing.T) {
	rows0 := recentBlockRows(10, "chain")
	rows1 := recentBlockRows(10, "chain")
	for i := range rows1 {
		rows1[i].Timestamp += 777                                             
	}
	n0 := &recentBlocksTestNode{rows: rows0}
	n1 := &recentBlocksTestNode{rows: rows1}
	s, _ := newAutoRecentBlocksTestServer(t, []*recentBlocksTestNode{n0, n1}, []uint64{10, 10})
	now := time.Unix(500, 0)
	s.recentBlocks.now = func() time.Time { return now }
	hub := newWSHub(s, 4, 4, 8, 4)
	conn := openRecentBlocksSocket(t, hub)

	rawParams, _ := json.Marshal(recentBlocksRequest{Node: "auto", Count: 2})
	if err := conn.WriteJSON(wsMsg{Action: "sub", Topic: wsRecentBlocksTopic, Params: rawParams}); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var first struct {
		Topic string               `json:"topic"`
		Data  recentBlocksResponse `json:"data"`
	}
	if err := conn.ReadJSON(&first); err != nil || len(first.Data.Blocks) != 2 {
		t.Fatalf("first push err=%v len=%d", err, len(first.Data.Blocks))
	}
	n0.checkCalls(t, 2)
	n1.checkCalls(t)

	                                                                                             
	for i := 0; i < 4; i++ {
		now = now.Add(recentBlocksFreshTTL + time.Second)
		hub.broadcastTopic(wsRecentBlocksTopic)
	}
	n0.checkCalls(t, 2, 2, 2, 2)
	n1.checkCalls(t)
	_ = conn.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	var extra map[string]any
	if err := conn.ReadJSON(&extra); err == nil {
		t.Fatalf("expected 0 redundant WS frames when unchanged, got %+v", extra)
	}
}
