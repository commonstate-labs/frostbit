package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
)

                                                                         
                                                                          
type recentBlocksTestNode struct {
	mu          sync.Mutex
	rows        []blockHeaderInfo
	reportedTip uint64                                                         
	requests    []int
	rawHits     int
	offline     bool
	before      func(context.Context)
}

func recentBlockRows(tip int, chain string) []blockHeaderInfo {
	rows := make([]blockHeaderInfo, tip)
	for i := range rows {
		h := tip - i
		rows[i] = blockHeaderInfo{Height: uint64(h), BlockHash: fmt.Sprintf("%s-%d", chain, h), Miner: "miner", TxCount: 5000, Accumulated: "75", Timestamp: int64(1700000000 + h)}
	}
	return rows
}

func (n *recentBlocksTestNode) set(rows []blockHeaderInfo) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.rows = rows
}

func (n *recentBlocksTestNode) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/getrecentblocks" {
		http.NotFound(w, r)
		return
	}
	n.mu.Lock()
	n.rawHits++
	rows, offline, tip := n.rows, n.offline, n.reportedTip
	n.mu.Unlock()
	if offline {
		http.Error(w, "node unavailable", http.StatusServiceUnavailable)
		return
	}
	var req recentBlocksRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Count <= 0 {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	n.mu.Lock()
	n.requests = append(n.requests, req.Count)
	n.mu.Unlock()
	if n.before != nil {
		n.before(r.Context())
	}
	page := make([]blockHeaderInfo, 0, req.Count)
	if len(rows) > 0 {
		if tip == 0 {
			tip = rows[0].Height
		}
		for _, row := range rows {
			if tip-row.Height >= uint64(req.Count) {
				break
			}
			page = append(page, row)
		}
	}
	writeJSON(w, recentBlocksResponse{Blocks: page})
}

func (n *recentBlocksTestNode) start(t testing.TB) (string, *http.Client) {
	t.Helper()
	upstream := httptest.NewTLSServer(http.HandlerFunc(n.serve))
	t.Cleanup(upstream.Close)
	return strings.TrimPrefix(upstream.URL, "https://"), upstream.Client()
}

func (n *recentBlocksTestNode) checkCalls(t *testing.T, want ...int) {
	t.Helper()
	n.mu.Lock()
	defer n.mu.Unlock()
	if !slices.Equal(n.requests, want) {
		t.Fatalf("upstream request counts %v, want %v", n.requests, want)
	}
	n.requests = nil
}

func requestRecentPage(t *testing.T, s *server, node string, count int) []blockHeaderInfo {
	t.Helper()
	body, err := json.Marshal(recentBlocksRequest{Node: node, Count: count})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.handleRecentBlocks(rec, httptest.NewRequest(http.MethodPost, "/api/recentblocks", bytes.NewReader(body)))
	var page recentBlocksResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || page.Error != "" {
		t.Fatalf("recent blocks: err=%v response=%s", err, rec.Body.String())
	}
	return page.Blocks
}

func checkRecentPage(t *testing.T, got, want []blockHeaderInfo) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d rows, want %d", len(got), len(want))
	}
	for i, row := range want {
		if row.BlockReward == "" {
			row.BlockReward = row.Accumulated
		}
		if got[i] != row {
			t.Fatalf("row %d: got %+v, want %+v", i, got[i], row)
		}
	}
}

func TestRecentBlocksCacheAcrossRoutesAndRequestSizes(t *testing.T) {
	rows := recentBlockRows(180, "a")
	n := &recentBlocksTestNode{rows: rows}
	node, client := n.start(t)
	s := recentTxTestServer(node, client, nil)
	s.recentBlocks.now = func() time.Time { return time.Unix(100, 0) }
	for _, count := range []int{0, 99, 100, 101, 1, -1} {
		want := count
		if want <= 0 || want > 100 {
			want = 100
		}
		checkRecentPage(t, requestRecentPage(t, s, node, count), rows[:want])
	}
	hub := &wsHub{srv: s}
	params, _ := json.Marshal(recentBlocksRequest{Node: node, Count: 100})
	var page recentBlocksResponse
	if err := json.Unmarshal(hub.fetchTopicData("recent_blocks", params).data, &page); err != nil {
		t.Fatal(err)
	}
	checkRecentPage(t, page.Blocks, rows[:100])
	rec := httptest.NewRecorder()
	s.handleNodeDetails(rec, httptest.NewRequest(http.MethodGet, "/api/node?address="+node, nil))
	var details nodeDetails
	if err := json.Unmarshal(rec.Body.Bytes(), &details); err != nil {
		t.Fatal(err)
	}
	checkRecentPage(t, details.RecentBlocks, rows[:50])
	n.checkCalls(t, 100)
}

func TestRecentBlocksCacheFollowsFinalizedTip(t *testing.T) {
	rows := recentBlockRows(110, "a")
	n := &recentBlocksTestNode{rows: rows}
	node, client := n.start(t)
	s := recentTxTestServer(node, client, nil)
	now := time.Unix(100, 0)
	s.recentBlocks.now = func() time.Time { return now }
	const count = 10
	checkRecentPage(t, requestRecentPage(t, s, node, count), rows[:count])
	n.checkCalls(t, count)
	now = now.Add(recentBlocksFreshTTL + time.Millisecond)
	checkRecentPage(t, requestRecentPage(t, s, node, count), rows[:count])
	n.checkCalls(t, 2)

	for _, tc := range []struct {
		tip   int
		chain string
		want  []int
	}{
		{111, "a", []int{2}},                        
		{115, "a", []int{2, 5}},                                  
		{115, "b", []int{2, 10}},                                  
		{103, "b", []int{2, 10}},          
		{150, "b", []int{2, 10}},                                  
	} {
		rows = recentBlockRows(tc.tip, tc.chain)
		n.set(rows)
		s.noteRecentBlockFinalized(rows[0].Height, rows[0].BlockHash)
		checkRecentPage(t, requestRecentPage(t, s, node, count), rows[:count])
		n.checkCalls(t, tc.want...)
	}
	                                                                      
	rows = slices.Clone(rows)
	rows[7].Timestamp++
	rows[7].BlockReward = "99"
	n.set(rows)
	now = now.Add(recentBlocksWindowTTL + time.Second)
	checkRecentPage(t, requestRecentPage(t, s, node, count), rows[:count])
	n.checkCalls(t, count)
}

func TestRecentBlocksCacheRepairsIncompleteWindowAndGrows(t *testing.T) {
	rows := recentBlockRows(120, "a")
	gapped := slices.Concat(rows[:1], rows[2:])
	n := &recentBlocksTestNode{rows: gapped}
	node, client := n.start(t)
	s := recentTxTestServer(node, client, nil)
	now := time.Unix(100, 0)
	s.recentBlocks.now = func() time.Time { return now }
	checkRecentPage(t, requestRecentPage(t, s, node, 100), gapped[:99])
	checkRecentPage(t, requestRecentPage(t, s, node, 100), gapped[:99])
	n.checkCalls(t, 100)
	                                                                      
	                                                                    
	checkRecentPage(t, requestRecentPage(t, s, node, 2), rows[:1])
	n.set(rows)
	now = now.Add(recentBlocksFreshTTL + time.Second)
	checkRecentPage(t, requestRecentPage(t, s, node, 2), rows[:2])
	checkRecentPage(t, requestRecentPage(t, s, node, 100), rows[:100])
}

func TestRecentBlocksCacheMissingTipDoesNotLeakOlderHeight(t *testing.T) {
	rows := recentBlockRows(120, "a")
	n := &recentBlocksTestNode{rows: rows[1:], reportedTip: 120}
	node, client := n.start(t)
	s := recentTxTestServer(node, client, nil)
	checkRecentPage(t, requestRecentPage(t, s, node, 100), rows[1:100])
	checkRecentPage(t, requestRecentPage(t, s, node, 1), nil)
	n.checkCalls(t, 100, 1)
}

func TestRecentBlocksCacheTipAdvancesDuringOverlapRead(t *testing.T) {
	n := &recentBlocksTestNode{rows: recentBlockRows(100, "a")}
	newRows := recentBlockRows(106, "a")
	var armed atomic.Bool
	n.before = func(context.Context) {
		if armed.Swap(false) {
			n.set(newRows)
		}
	}
	node, client := n.start(t)
	s := recentTxTestServer(node, client, nil)
	checkRecentPage(t, requestRecentPage(t, s, node, 10), n.rows[:10])
	n.set(recentBlockRows(104, "a"))
	armed.Store(true)
	s.noteRecentBlockFinalized(104, "a-104")
	                                                                  
	                                                                   
	checkRecentPage(t, requestRecentPage(t, s, node, 10), newRows[:10])
	n.checkCalls(t, 10, 2, 5, 10)
}

func TestRecentBlocksCacheSharesFillAfterCallerCancels(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	n := &recentBlocksTestNode{rows: recentBlockRows(100, "a"), before: func(ctx context.Context) {
		once.Do(func() { close(started) })
		select {
		case <-release:
		case <-ctx.Done():
		}
	}}
	node, client := n.start(t)
	s := recentTxTestServer(node, client, nil)
	s.timeout = 5 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	leader := make(chan error, 1)
	go func() {
		_, err := s.fetchRecentBlockHeaders(ctx, node, 100)
		leader <- err
	}()
	select {
	case <-started:
	case <-time.After(s.timeout):
		t.Fatal("cold request did not reach node")
	}
	cancel()
	if err := <-leader; !errors.Is(err, context.Canceled) {
		t.Fatalf("first browser: %v", err)
	}
	const visitors = 20
	finished := make(chan error, visitors)
	for i := 0; i < visitors; i++ {
		go func() {
			blocks, err := s.fetchRecentBlockHeaders(context.Background(), node, 100)
			if err == nil && len(blocks) != 100 {
				err = fmt.Errorf("wrong page size: %d", len(blocks))
			}
			finished <- err
		}()
	}
	close(release)
	for i := 0; i < visitors; i++ {
		if err := <-finished; err != nil {
			t.Fatal(err)
		}
	}
	n.checkCalls(t, 100)
}

func TestRecentBlocksCacheKeepsNodeAndLocalFallbackSeparate(t *testing.T) {
	a := &recentBlocksTestNode{rows: recentBlockRows(8, "a"), offline: true}
	b := &recentBlocksTestNode{rows: recentBlockRows(8, "b")}
	nodeA, client := a.start(t)
	nodeB, _ := b.start(t)
	s := recentTxTestServer(nodeA, client, nil)
	s.allowedNodes[nodeB] = struct{}{}
	mgr, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("recent-blocks-test", 0))
	if err != nil {
		t.Fatal(err)
	}
	mgr.InitWriteQueue(32, time.Hour)
	t.Cleanup(mgr.Close)
	s.nodeDB = mgr
	for h := 0; h <= 3; h++ {
		if err := mgr.SaveBlock(&pb.Block{Header: &pb.BlockHeader{Height: uint64(h)}, BlockHash: fmt.Sprintf("local-%d", h), AccumulatedReward: "7"}); err != nil {
			t.Fatal(err)
		}
	}
	reward, err := db.ProtoMarshal(&pb.BlockReward{BlockReward: "42"})
	if err != nil {
		t.Fatal(err)
	}
	mgr.EnqueueSet(keys.KeyBlockReward(2), string(reward))
	mgr.EnqueueSet("finalization_chits_2", `{"finalized_at":1700000002}`)
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	                                                                   
	for _, source := range []string{"", nodeA} {
		page := requestRecentPage(t, s, source, 3)
		if len(page) != 4 || page[0].BlockHash != "local-0" || page[3].BlockHash != "local-3" {
			t.Fatalf("source %q returned wrong local range: %+v", source, page)
		}
		if page[2].Timestamp != 1700000002 || page[2].BlockReward != "42" || page[1].BlockReward != "7" {
			t.Fatalf("source %q returned wrong local metadata: %+v", source, page)
		}
	}
	a.mu.Lock()
	a.offline = false
	a.mu.Unlock()
	checkRecentPage(t, requestRecentPage(t, s, nodeA, 3), a.rows[:3])
	checkRecentPage(t, requestRecentPage(t, s, nodeB, 3), b.rows[:3])
	checkRecentPage(t, requestRecentPage(t, s, nodeA, 3), a.rows[:3])
	a.checkCalls(t, 3)
	b.checkCalls(t, 3)
}

func BenchmarkRecentBlockHeaders(b *testing.B) {
	for _, cached := range []bool{false, true} {
		name := "uncached"
		if cached {
			name = "cached"
		}
		b.Run(name, func(b *testing.B) {
			rows := recentBlockRows(100, "bench")
			for i := range rows {
				rows[i].Miner = fmt.Sprintf("0x%040x", i%20)
				rows[i].StateRoot = fmt.Sprintf("%064x", i+1)
				rows[i].BlockHash = fmt.Sprintf("block-%d-%s-w0-%064x", rows[i].Height, rows[i].Miner, i+1)
			}
			n := &recentBlocksTestNode{rows: rows}
			node, client := n.start(b)
			s := recentTxTestServer(node, client, nil)
			s.recentBlocks.now = func() time.Time { return time.Unix(100, 0) }
			read := s.loadRecentBlockHeaders
			if cached {
				read = s.fetchRecentBlockHeaders
			}
			if _, err := read(context.Background(), node, 100); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				page, err := read(context.Background(), node, 100)
				if err != nil || len(page) != 100 {
					b.Fatalf("page size %d, error %v", len(page), err)
				}
			}
			b.StopTimer()
			n.mu.Lock()
			calls := len(n.requests) - 1                            
			n.mu.Unlock()
			b.ReportMetric(float64(calls)/float64(b.N), "node-requests/op")
		})
	}
}

func newAutoRecentBlocksTestServer(t testing.TB, nodes []*recentBlocksTestNode, heights []uint64) (*server, []string) {
	t.Helper()
	addrs := make([]string, len(nodes))
	for i, n := range nodes {
		addr, _ := n.start(t)
		addrs[i] = addr
	}
	client := &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		Timeout:   5 * time.Second,
	}
	gw := newNodeGateway(client, addrs, 64)
	gw.healthMu.Lock()
	for i, addr := range addrs {
		if i < len(heights) && heights[i] > 0 {
			st := gw.health[addr]
			st.probed = true
			st.healthy = true
			st.finalizedHeight = heights[i]
		}
	}
	gw.healthMu.Unlock()
	allowed := make(map[string]struct{}, len(addrs))
	for _, a := range addrs {
		allowed[a] = struct{}{}
	}
	return &server{
		client:       client,
		gateway:      gw,
		timeout:      3 * time.Second,
		defaultNodes: addrs,
		allowedNodes: allowed,
	}, addrs
}

func TestRecentBlocksAutoStickyCacheAndSingleflight(t *testing.T) {
	const nodeCount = 20
	rows150 := recentBlockRows(150, "chain")
	nodes := make([]*recentBlocksTestNode, nodeCount)
	heights := make([]uint64, nodeCount)
	for i := range nodes {
		nodes[i] = &recentBlocksTestNode{rows: rows150}
		heights[i] = 150
	}
	s, _ := newAutoRecentBlocksTestServer(t, nodes, heights)
	now := time.Unix(200, 0)
	s.recentBlocks.now = func() time.Time { return now }

	                                                                                                 
	const concurrency = 50
	var wg sync.WaitGroup
	errs := make(chan error, concurrency)
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := s.fetchRecentBlockHeaders(context.Background(), "auto", 100)
			if err != nil {
				errs <- err
				return
			}
			if len(got) != 100 || got[0].Height != 150 || got[99].Height != 51 {
				errs <- fmt.Errorf("unexpected page: len=%d first=%+v", len(got), got[0])
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	nodes[0].checkCalls(t, 100)
	for i := 1; i < nodeCount; i++ {
		nodes[i].checkCalls(t)
	}

	                                                                                              
	rows151 := recentBlockRows(151, "chain")
	for _, n := range nodes {
		n.set(rows151)
	}
	s.noteRecentBlockFinalized(151, rows151[0].BlockHash)
	checkRecentPage(t, requestRecentPage(t, s, "auto", 100), rows151[:100])
	nodes[0].checkCalls(t, 2)
	for i := 1; i < nodeCount; i++ {
		nodes[i].checkCalls(t)
	}

	                                                                             
	now = now.Add(recentBlocksFreshTTL + time.Second)
	checkRecentPage(t, requestRecentPage(t, s, "auto", 100), rows151[:100])
	nodes[0].checkCalls(t, 2)
	for i := 1; i < nodeCount; i++ {
		nodes[i].checkCalls(t)
	}
}

func TestRecentBlocksAutoStickyLagSwitchAndFailover(t *testing.T) {
	n0 := &recentBlocksTestNode{rows: recentBlockRows(100, "chain")}
	n1 := &recentBlocksTestNode{rows: recentBlockRows(100, "chain")}
	n2 := &recentBlocksTestNode{rows: recentBlockRows(100, "chain")}
	s, addrs := newAutoRecentBlocksTestServer(t, []*recentBlocksTestNode{n0, n1, n2}, []uint64{100, 100, 100})
	now := time.Unix(300, 0)
	s.recentBlocks.now = func() time.Time { return now }

	                      
	checkRecentPage(t, requestRecentPage(t, s, "auto", 10), n0.rows[:10])
	n0.checkCalls(t, 10)
	n1.checkCalls(t)
	n2.checkCalls(t)

	                                                      
	s.gateway.healthMu.Lock()
	s.gateway.health[addrs[1]].finalizedHeight = 101
	s.gateway.healthMu.Unlock()
	now = now.Add(recentBlocksFreshTTL + time.Second)
	checkRecentPage(t, requestRecentPage(t, s, "auto", 10), n0.rows[:10])
	n0.checkCalls(t, 2)
	n1.checkCalls(t)

	                                                                   
	rows102 := recentBlockRows(102, "chain")
	n1.set(rows102)
	n2.set(rows102)
	s.gateway.healthMu.Lock()
	s.gateway.health[addrs[1]].finalizedHeight = 102
	s.gateway.health[addrs[2]].finalizedHeight = 102
	s.gateway.healthMu.Unlock()
	now = now.Add(recentBlocksFreshTTL + time.Second)
	checkRecentPage(t, requestRecentPage(t, s, "auto", 10), rows102[:10])
	n0.checkCalls(t)
	n1.checkCalls(t, 2, 3)

	                                                                                                    
	n1.mu.Lock()
	n1.offline = true
	n1.rawHits = 0
	n1.mu.Unlock()
	now = now.Add(recentBlocksFreshTTL + time.Second)
	checkRecentPage(t, requestRecentPage(t, s, "auto", 10), rows102[:10])
	n1.mu.Lock()
	n1Hits := n1.rawHits
	n1.mu.Unlock()
	if n1Hits != 1 {
		t.Fatalf("failing node n1 received %d raw HTTP calls, want 1 (no proto retry)", n1Hits)
	}
	n2.checkCalls(t, 2)

	                                                          
	now = now.Add(recentBlocksFreshTTL + time.Second)
	checkRecentPage(t, requestRecentPage(t, s, "auto", 10), rows102[:10])
	n2.checkCalls(t, 2)
	n0.checkCalls(t)

	                                                                                  
	if _, err := s.fetchRecentBlockHeaders(context.Background(), addrs[1], 10); err == nil {
		t.Fatal("explicit offline node should fail without cross-node failover")
	}
	if _, err := s.fetchRecentBlockHeaders(context.Background(), "192.0.2.99:9999", 10); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("disallowed node err=%v, want node is not allowed", err)
	}

	                                                                                                             
	n0.set(rows102)
	s.gateway.healthMu.Lock()
	s.gateway.health[addrs[0]].finalizedHeight = 102
	s.gateway.health[addrs[1]].healthy = false
	s.gateway.healthMu.Unlock()
	n2.mu.Lock()
	n2.before = func(ctx context.Context) { <-ctx.Done() }
	n2.mu.Unlock()
	s.timeout = 2 * time.Second
	now = now.Add(recentBlocksFreshTTL + time.Second)
	start := time.Now()
	checkRecentPage(t, requestRecentPage(t, s, "auto", 10), rows102[:10])
	if elapsed := time.Since(start); elapsed >= s.timeout {
		t.Fatalf("blackhole failover took %v, want < %v", elapsed, s.timeout)
	}
	n0.checkCalls(t, 2)
}
