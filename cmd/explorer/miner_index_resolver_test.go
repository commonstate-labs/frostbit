package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dex/cmd/explorer/indexdb"
	"dex/minerlifecycle"
	"dex/pb"

	"google.golang.org/protobuf/proto"
)

type mockMinerNode struct {
	mu                sync.Mutex
	blocks            map[uint64]*pb.Block
	ipEntries         []*pb.MinerIPEntry
	ipMapStatus       int
	ipMapRawOverride  []byte
	exitingPages      map[string]minerlifecycle.ListResult
	exitingStatus     int
	accounts          map[string]*pb.GetAccountResponse
	discoveryCalls    atomic.Int32
	exitingListCalls  atomic.Int32
	accountCalls      atomic.Int32
	discoveryBlockCh  chan struct{}
	discoveryEntered  chan struct{}
}

func newMockMinerNode(t *testing.T) (*mockMinerNode, *httptest.Server, string) {
	t.Helper()
	m := &mockMinerNode{
		blocks:        make(map[uint64]*pb.Block),
		exitingPages:  make(map[string]minerlifecycle.ListResult),
		accounts:      make(map[string]*pb.GetAccountResponse),
		ipMapStatus:   http.StatusOK,
		exitingStatus: http.StatusOK,
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/getblock":
			body, _ := io.ReadAll(r.Body)
			var req pb.GetBlockRequest
			_ = proto.Unmarshal(body, &req)
			m.mu.Lock()
			blk := m.blocks[req.Height]
			m.mu.Unlock()
			if blk == nil {
				http.NotFound(w, r)
				return
			}
			raw, _ := proto.Marshal(&pb.GetBlockResponse{Block: blk})
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(raw)
		case "/getchits":
			http.NotFound(w, r)
		case "/discovery/miner_ips":
			m.discoveryCalls.Add(1)
			m.mu.Lock()
			entered := m.discoveryEntered
			blockCh := m.discoveryBlockCh
			status := m.ipMapStatus
			override := m.ipMapRawOverride
			entries := append([]*pb.MinerIPEntry(nil), m.ipEntries...)
			m.mu.Unlock()
			if entered != nil {
				select {
				case entered <- struct{}{}:
				default:
				}
			}
			if blockCh != nil {
				<-blockCh
			}
			if status != http.StatusOK {
				http.Error(w, "upstream error", status)
				return
			}
			w.Header().Set("Content-Type", "application/x-protobuf")
			if override != nil {
				_, _ = w.Write(override)
				return
			}
			raw, _ := proto.Marshal(&pb.GetMinerIPMapResponse{Entries: entries})
			_, _ = w.Write(raw)
		case "/miner/list":
			m.exitingListCalls.Add(1)
			m.mu.Lock()
			status := m.exitingStatus
			page, ok := m.exitingPages[r.URL.Query().Get("cursor")]
			m.mu.Unlock()
			if status != http.StatusOK {
				http.Error(w, "forbidden", status)
				return
			}
			if !ok {
				page = minerlifecycle.ListResult{SchemaVersion: 1, Consistent: true, State: "exiting", Items: []minerlifecycle.ListItem{}}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(page)
		case "/getaccount":
			m.accountCalls.Add(1)
			body, _ := io.ReadAll(r.Body)
			var req pb.GetAccountRequest
			_ = proto.Unmarshal(body, &req)
			m.mu.Lock()
			resp := m.accounts[req.Address]
			m.mu.Unlock()
			if resp == nil {
				resp = &pb.GetAccountResponse{Error: "account not found: not found"}
			}
			raw, _ := proto.Marshal(resp)
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(raw)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return m, srv, strings.TrimPrefix(srv.URL, "https://")
}

func makeBlockWithOfflineReports(height uint64, reports ...uint32) *pb.Block {
	return &pb.Block{
		BlockHash: fmt.Sprintf("block-%d-hash", height),
		Header: &pb.BlockHeader{
			Height:         height,
			OfflineReports: reports,
		},
	}
}

func requestBlockHTTP(t *testing.T, s *server, method, node string, height uint64) (*httptest.ResponseRecorder, blockResponse) {
	t.Helper()
	var req *http.Request
	if method == http.MethodGet {
		req = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/block?node=%s&height=%d", node, height), nil)
	} else {
		body, _ := json.Marshal(blockRequest{Node: node, Height: height})
		req = httptest.NewRequest(http.MethodPost, "/api/block", bytes.NewReader(body))
	}
	rec := httptest.NewRecorder()
	s.handleBlock(rec, req)
	var resp blockResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode block response: %v (%s)", err, rec.Body.String())
	}
	return rec, resp
}

func TestHandleBlockResolvesActiveAndPersistsAcrossRestart(t *testing.T) {
	const addr0 = "0x0000000000000000000000000000000000000000"
	const addr4 = "0x0000000000000000000000000000000000000004"

	m, srv, nodeAddr := newMockMinerNode(t)
	m.blocks[10] = makeBlockWithOfflineReports(10, 0, 4)
	m.ipEntries = []*pb.MinerIPEntry{
		{Index: 0, Address: addr0},
		{Index: 4, Address: addr4},
	}

	idb, err := indexdb.New(filepath.Join(t.TempDir(), "indexdb"))
	if err != nil {
		t.Fatalf("open indexdb: %v", err)
	}
	defer idb.Close()

	s := &server{
		client:       srv.Client(),
		timeout:      2 * time.Second,
		defaultNodes: []string{nodeAddr},
		allowedNodes: map[string]struct{}{nodeAddr: {}},
		indexDB:      idb,
	}

	rec, resp := requestBlockHTTP(t, s, http.MethodGet, nodeAddr, 10)
	if resp.Error != "" || resp.Block == nil || len(resp.Block.OfflineReports) != 2 {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.Block.OfflineReports[0].Index != 0 || resp.Block.OfflineReports[0].Address != addr0 {
		t.Fatalf("report[0] = %+v, want index=0 addr=%s", resp.Block.OfflineReports[0], addr0)
	}
	if resp.Block.OfflineReports[1].Index != 4 || resp.Block.OfflineReports[1].Address != addr4 {
		t.Fatalf("report[1] = %+v, want index=4 addr=%s", resp.Block.OfflineReports[1], addr4)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("Cache-Control = %q, want immutable when all reports resolved", cc)
	}
	if m.discoveryCalls.Load() != 1 {
		t.Fatalf("discovery calls = %d, want 1", m.discoveryCalls.Load())
	}

	                                                                                                   
	m.mu.Lock()
	m.ipEntries = nil
	m.mu.Unlock()
	restarted := &server{
		client:       srv.Client(),
		timeout:      2 * time.Second,
		defaultNodes: []string{nodeAddr},
		allowedNodes: map[string]struct{}{nodeAddr: {}},
		indexDB:      idb,
	}
	_, resp2 := requestBlockHTTP(t, restarted, http.MethodGet, nodeAddr, 10)
	if resp2.Block == nil || resp2.Block.OfflineReports[0].Address != addr0 || resp2.Block.OfflineReports[1].Address != addr4 {
		t.Fatalf("restarted response = %+v", resp2)
	}
	if m.discoveryCalls.Load() != 1 {
		t.Fatalf("restarted server hit node discovery (calls=%d), want 0 extra calls", m.discoveryCalls.Load())
	}

	                                                                        
	postRec, _ := requestBlockHTTP(t, restarted, http.MethodPost, nodeAddr, 10)
	if cc := postRec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("POST Cache-Control = %q, want no-store", cc)
	}
}

func TestMinerIndexResolverSingleflightCoalescing(t *testing.T) {
	const addr4 = "0x0000000000000000000000000000000000000004"
	m, srv, nodeAddr := newMockMinerNode(t)
	m.blocks[20] = makeBlockWithOfflineReports(20, 4)
	m.ipEntries = []*pb.MinerIPEntry{{Index: 4, Address: addr4}}
	m.discoveryEntered = make(chan struct{}, 1)
	m.discoveryBlockCh = make(chan struct{})

	s := &server{
		client:       srv.Client(),
		timeout:      3 * time.Second,
		defaultNodes: []string{nodeAddr},
		allowedNodes: map[string]struct{}{nodeAddr: {}},
	}

	const workers = 20
	var wg sync.WaitGroup
	wg.Add(workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			_, resp := requestBlockHTTP(t, s, http.MethodGet, nodeAddr, 20)
			if resp.Block == nil || len(resp.Block.OfflineReports) != 1 || resp.Block.OfflineReports[0].Address != addr4 {
				errs <- fmt.Errorf("unexpected response: %+v", resp)
			}
		}()
	}

	select {
	case <-m.discoveryEntered:
	case <-time.After(3 * time.Second):
		close(m.discoveryBlockCh)
		t.Fatal("timed out waiting for discovery call")
	}
	time.Sleep(30 * time.Millisecond)
	close(m.discoveryBlockCh)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if calls := m.discoveryCalls.Load(); calls != 1 {
		t.Fatalf("concurrent discovery calls = %d, want 1", calls)
	}
}

func TestMinerIndexResolverExitingProbeBoundsAndZeroIndexSafety(t *testing.T) {
	const exitingAddr = "0x00000000000000000000000000000000000000e7"
	const nonMinerAddr = "0x00000000000000000000000000000000000000ff"

	m, srv, nodeAddr := newMockMinerNode(t)
	m.blocks[30] = makeBlockWithOfflineReports(30, 0, 7)
	m.exitingPages[""] = minerlifecycle.ListResult{
		SchemaVersion: 1, Consistent: true, State: "exiting", HasMore: true, NextCursor: "page2",
		Items: []minerlifecycle.ListItem{{Address: nonMinerAddr, State: "exiting"}},
	}
	m.exitingPages["page2"] = minerlifecycle.ListResult{
		SchemaVersion: 1, Consistent: true, State: "exiting", HasMore: false,
		Items: []minerlifecycle.ListItem{{Address: exitingAddr, State: "exiting"}},
	}
	                                                                               
	m.accounts[nonMinerAddr] = &pb.GetAccountResponse{Account: &pb.Account{Address: nonMinerAddr, Index: 0}, Liveness: nil}
	m.accounts[exitingAddr] = &pb.GetAccountResponse{
		Account:  &pb.Account{Address: exitingAddr, Index: 7},
		Liveness: &pb.MinerLivenessInfo{Index: 7, State: 2, StateName: "frozen"},
	}

	s := &server{
		client:       srv.Client(),
		timeout:      2 * time.Second,
		defaultNodes: []string{nodeAddr},
		allowedNodes: map[string]struct{}{nodeAddr: {}},
	}

	rec, resp := requestBlockHTTP(t, s, http.MethodGet, nodeAddr, 30)
	if resp.Block == nil || len(resp.Block.OfflineReports) != 2 {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.Block.OfflineReports[0].Address != "" {
		t.Fatalf("index #0 was polluted by non-miner account: %+v", resp.Block.OfflineReports[0])
	}
	if resp.Block.OfflineReports[1].Address != exitingAddr {
		t.Fatalf("exiting index #7 = %q, want %s", resp.Block.OfflineReports[1].Address, exitingAddr)
	}
	                                                                       
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store when partially unresolved", cc)
	}

	                                                                   
	m2, srv2, node2 := newMockMinerNode(t)
	m2.blocks[31] = makeBlockWithOfflineReports(31, 999)
	for p := 0; p < 6; p++ {
		cur := ""
		if p > 0 {
			cur = "p" + strconv.Itoa(p)
		}
		items := make([]minerlifecycle.ListItem, 0, 20)
		for j := 0; j < 20; j++ {
			addr := fmt.Sprintf("0x%040x", p*100+j+1)
			items = append(items, minerlifecycle.ListItem{Address: addr, State: "exiting"})
			m2.accounts[addr] = &pb.GetAccountResponse{Account: &pb.Account{Address: addr}}
		}
		m2.exitingPages[cur] = minerlifecycle.ListResult{
			SchemaVersion: 1, Consistent: true, State: "exiting",
			HasMore: true, NextCursor: "p" + strconv.Itoa(p+1), Items: items,
		}
	}
	s2 := &server{
		client:       srv2.Client(),
		timeout:      2 * time.Second,
		defaultNodes: []string{node2},
		allowedNodes: map[string]struct{}{node2: {}},
	}
	_, _ = requestBlockHTTP(t, s2, http.MethodGet, node2, 31)
	if pages := m2.exitingListCalls.Load(); pages != minerIndexMaxExitingPages {
		t.Fatalf("exiting list pages = %d, want cap %d", pages, minerIndexMaxExitingPages)
	}
	if probes := m2.accountCalls.Load(); probes != minerIndexMaxExitingProbes {
		t.Fatalf("account probes = %d, want cap %d", probes, minerIndexMaxExitingProbes)
	}
}

func TestMinerIndexResolverCooldowns403DegradeOversizedAndFullRefresh(t *testing.T) {
	const addr4 = "0x0000000000000000000000000000000000000004"

	m, srv, nodeAddr := newMockMinerNode(t)
	m.blocks[40] = makeBlockWithOfflineReports(40, 4, 888)
	m.blocks[41] = makeBlockWithOfflineReports(41, 777)
	m.blocks[42] = makeBlockWithOfflineReports(42)                                     
	m.ipEntries = []*pb.MinerIPEntry{{Index: 4, Address: addr4}}
	m.exitingStatus = http.StatusForbidden

	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	clock := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		nowMu.Lock()
		now = now.Add(d)
		nowMu.Unlock()
	}

	s := &server{
		client:        srv.Client(),
		timeout:       2 * time.Second,
		defaultNodes:  []string{nodeAddr},
		allowedNodes:  map[string]struct{}{nodeAddr: {}},
		minerIndexNow: clock,
	}

	                                                                            
	recEmpty, _ := requestBlockHTTP(t, s, http.MethodGet, nodeAddr, 42)
	if cc := recEmpty.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("empty offline_reports Cache-Control = %q, want immutable", cc)
	}
	if m.discoveryCalls.Load() != 0 {
		t.Fatalf("unexpected discovery call on empty offline_reports")
	}

	                                                                          
	rec40, resp40 := requestBlockHTTP(t, s, http.MethodGet, nodeAddr, 40)
	if resp40.Block == nil || resp40.Block.OfflineReports[0].Address != addr4 || resp40.Block.OfflineReports[1].Address != "" {
		t.Fatalf("resp40 = %+v", resp40)
	}
	if cc := rec40.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("partial resolution Cache-Control = %q, want no-store", cc)
	}
	if m.discoveryCalls.Load() != 1 || m.exitingListCalls.Load() != 1 {
		t.Fatalf("calls = discovery:%d exiting:%d, want 1/1", m.discoveryCalls.Load(), m.exitingListCalls.Load())
	}

	                                                                                            
	for i := 0; i < 10; i++ {
		_, _ = requestBlockHTTP(t, s, http.MethodGet, nodeAddr, 41)
	}
	if m.discoveryCalls.Load() != 1 || m.exitingListCalls.Load() != 1 {
		t.Fatalf("cooldown bypassed: discovery=%d exiting=%d", m.discoveryCalls.Load(), m.exitingListCalls.Load())
	}

	                                                                                                
	advance(minerIndexRefreshCooldown + time.Second)
	_, _ = requestBlockHTTP(t, s, http.MethodGet, nodeAddr, 41)
	if m.discoveryCalls.Load() != 2 || m.exitingListCalls.Load() != 1 {
		t.Fatalf("after 31s calls = discovery:%d exiting:%d, want 2/1", m.discoveryCalls.Load(), m.exitingListCalls.Load())
	}

	                                                                                              
	advance(minerIndexExitingCooldown + time.Second)
	m.mu.Lock()
	m.ipMapRawOverride = bytes.Repeat([]byte("a"), minerIPMapMaxBodyBytes+16)
	m.mu.Unlock()
	_, _ = requestBlockHTTP(t, s, http.MethodGet, nodeAddr, 41)
	callsAfterOversized := m.discoveryCalls.Load()
	_, _ = requestBlockHTTP(t, s, http.MethodGet, nodeAddr, 41)
	if m.discoveryCalls.Load() != callsAfterOversized {
		t.Fatalf("error cooldown not applied after oversized response: %d -> %d", callsAfterOversized, m.discoveryCalls.Load())
	}

	                                                                                                 
	idb, err := indexdb.New(filepath.Join(t.TempDir(), "indexdb"))
	if err != nil {
		t.Fatalf("open indexdb: %v", err)
	}
	defer idb.Close()
	m3, srv3, node3 := newMockMinerNode(t)
	m3.blocks[50] = makeBlockWithOfflineReports(50, 4)
	m3.ipEntries = []*pb.MinerIPEntry{{Index: 4, Address: addr4}}
	m3.discoveryEntered = make(chan struct{}, 1)
	m3.discoveryBlockCh = make(chan struct{})
	s3 := &server{
		client:       srv3.Client(),
		timeout:      2 * time.Second,
		defaultNodes: []string{node3},
		allowedNodes: map[string]struct{}{node3: {}},
		indexDB:      idb,
	}
	done := make(chan blockResponse, 1)
	go func() {
		_, r := requestBlockHTTP(t, s3, http.MethodGet, node3, 50)
		done <- r
	}()
	select {
	case <-m3.discoveryEntered:
	case <-time.After(3 * time.Second):
		close(m3.discoveryBlockCh)
		t.Fatal("timed out waiting for discovery call before FullRefresh")
	}
	s3.invalidateMinerIndexCacheForDirty(indexdb.BlockDirtySet{FullRefresh: true})
	close(m3.discoveryBlockCh)
	r := <-done
	if r.Block == nil || r.Block.OfflineReports[0].Address != "" {
		t.Fatalf("stale pre-reset result leaked into response: %+v", r)
	}
	if persisted, err := idb.GetMinerIndexAddresses([]uint32{4}); err != nil || len(persisted) != 0 {
		t.Fatalf("stale pre-reset mapping persisted to indexdb: %+v, err=%v", persisted, err)
	}
	if snap, ok := s3.minerIndexCacheInstance().Get(node3); ok || snap != nil {
		t.Fatalf("stale pre-reset snapshot cached in memory: %+v", snap)
	}
}
