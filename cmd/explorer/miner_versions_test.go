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
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dex/config"
	"dex/keys"
	"dex/minerlifecycle"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

func marshalHeightResp(t *testing.T, resp *pb.HeightResponse) []byte {
	t.Helper()
	b, err := proto.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal HeightResponse: %v", err)
	}
	return b
}

func TestMinerVersionSSRFProtectionAndEndpointValidation(t *testing.T) {
	blockedEndpoints := []string{
		"",
		"127.0.0.1:19000",
		"[::1]:19000",
		"[::ffff:127.0.0.1]:19000",
		"[::ffff:10.0.0.1]:19000",
		"[::ffff:169.254.169.254]:80",
		"10.0.0.1:19000",
		"172.16.0.1:19000",
		"192.168.1.1:19000",
		"[fc00::1]:19000",
		"[fd12:3456::1]:19000",
		"100.64.0.1:19000",
		"100.127.255.254:19000",
		"169.254.169.254:80",
		"[fe80::1]:19000",
		"[fe80::1%eth0]:19000",
		"0.0.0.0:19000",
		"224.0.0.1:19000",
		"240.0.0.1:19000",
		"192.0.0.1:19000",
		"192.0.2.1:19000",
		"198.18.0.1:19000",
		"198.51.100.1:19000",
		"203.0.113.1:19000",
		"[64:ff9b::1]:19000",
		"[64:ff9b:1::1]:19000",
		"[100::1]:19000",
		"[2001:db8::1]:19000",
		"[ff02::1]:19000",
		"localhost:19000",
		"sub.localhost:19000",
		"node.local:19000",
		"meta.internal:19000",
		"metadata:80",
		"2130706433:19000",
		"0177.0.0.1:19000",
		"https://8.8.8.8:19000",
		"8.8.8.8:19000/heightquery",
		"8.8.8.8:19000?x=1",
		"8.8.8.8:19000#frag",
		"user@8.8.8.8:19000",
		"8.8.8.8:0",
		"8.8.8.8:65536",
		"8.8.8.8:080",
		"8.8.8.8:19000 ",
		strings.Repeat("a", 250) + ".example.com:19000",
	}
	for _, ep := range blockedEndpoints {
		if _, _, err := validateProbeEndpoint(ep); err == nil {
			t.Fatalf("expected endpoint %q to be rejected", ep)
		}
	}

	allowedEndpoints := []string{
		"8.8.8.8:19000",
		"1.1.1.1:443",
		"[2606:4700:4700::1111]:19000",
		"miner-1.frostbit.io:19000",
	}
	for _, ep := range allowedEndpoints {
		if _, _, err := validateProbeEndpoint(ep); err != nil {
			t.Fatalf("expected public endpoint %q to pass, got %v", ep, err)
		}
	}

	                                                                                   
	_, err := dialPublicMinerProbe(context.Background(), "tcp", "rebind.example.org:19000", func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{
			netip.MustParseAddr("127.0.0.1"),
			netip.MustParseAddr("10.0.0.5"),
			netip.MustParseAddr("169.254.169.254"),
			netip.MustParseAddr("::ffff:192.168.1.2"),
		}, nil
	})
	if !errors.Is(err, errMinerVersionBlockedIP) {
		t.Fatalf("expected errMinerVersionBlockedIP for private DNS answer, got %v", err)
	}

	                                                                             
	for _, target := range []string{"127.0.0.1:19000", "[::1]:19000", "[::ffff:127.0.0.1]:19000", "169.254.169.254:80", "10.1.2.3:19000"} {
		if err := minerProbeDialControl("tcp4", target, nil); !errors.Is(err, errMinerVersionBlockedIP) {
			t.Fatalf("control hook failed to reject %s: %v", target, err)
		}
	}
	if err := minerProbeDialControl("udp", "8.8.8.8:19000", nil); !errors.Is(err, errMinerVersionBlockedNetwork) {
		t.Fatalf("control hook failed to reject udp: %v", err)
	}
	if err := minerProbeDialControl("tcp4", "8.8.8.8:19000", nil); err != nil {
		t.Fatalf("control hook rejected public ip: %v", err)
	}
}

func TestMinerVersionProber_HeaderIsolationRedirectIdentityAndSanitize(t *testing.T) {
	minerA := "0x" + strings.Repeat("a", 40)
	minerB := "0x" + strings.Repeat("b", 40)
	minerC := "0x" + strings.Repeat("c", 40)
	minerD := "0x" + strings.Repeat("d", 40)
	minerE := "0x" + strings.Repeat("e", 40)

	var seenRequests atomic.Int32
	prober := newMinerVersionProber(nil)
	prober.client = &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			seenRequests.Add(1)
			                                                       
			for _, forbidden := range []string{config.ExplorerServiceHeader, config.ExplorerServiceTokenHeader, "Authorization", "Cookie"} {
				if req.Header.Get(forbidden) != "" {
					t.Errorf("probe leaked forbidden header %s", forbidden)
				}
			}
			switch req.URL.Host {
			case "8.8.8.1:19000":
				                                        
				h := make(http.Header)
				h.Set("Location", "http://127.0.0.1:22556/admin")
				return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
			case "8.8.8.2:19000":
				                                
				wire := marshalHeightResp(t, &pb.HeightResponse{Address: minerA, DexVersion: "v9.9.9", BuildCommit: "abcdef0"})
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(wire)), Request: req}, nil
			case "1.1.1.1:19000":
				                                 
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(bytes.Repeat([]byte{'x'}, minerVersionMaxResponseBytes+16))), Request: req}, nil
			case "1.0.0.1:19000":
				                                                                                
				wire := marshalHeightResp(t, &pb.HeightResponse{Address: minerD, DexVersion: "v1.0<script>", BuildCommit: "abcdef0"})
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(wire)), Request: req}, nil
			case "4.2.2.1:19000":
				                                                            
				wire := marshalHeightResp(t, &pb.HeightResponse{Address: minerE})
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(wire)), Request: req}, nil
			default:
				return nil, errors.New("unexpected host")
			}
		}),
	}
	prober.Start()
	defer prober.Stop()

	prober.LookupOrEnqueue(minerA, "8.8.8.1:19000")
	prober.LookupOrEnqueue(minerB, "8.8.8.2:19000")
	prober.LookupOrEnqueue(minerC, "1.1.1.1:19000")
	prober.LookupOrEnqueue(minerD, "1.0.0.1:19000")
	prober.LookupOrEnqueue(minerE, "4.2.2.1:19000")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if prober.CacheStats().Entries >= 5 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if prober.CacheStats().Entries != 5 {
		t.Fatalf("expected 5 cached probe outcomes, got %d", prober.CacheStats().Entries)
	}
	for _, tc := range []struct {
		addr, ep  string
		reachable bool
	}{
		{minerA, "8.8.8.1:19000", false},
		{minerB, "8.8.8.2:19000", false},
		{minerC, "1.1.1.1:19000", false},
		{minerD, "1.0.0.1:19000", true},
		{minerE, "4.2.2.1:19000", true},
	} {
		rec, ok := prober.cache.Get(tc.addr)
		if !ok || rec.reachable != tc.reachable {
			t.Fatalf("addr=%s ok=%v rec=%+v want reachable=%v", tc.addr, ok, rec, tc.reachable)
		}
		if _, hasVer := prober.LookupOrEnqueue(tc.addr, tc.ep); hasVer {
			t.Fatalf("addr=%s should not expose version, got rec=%+v", tc.addr, rec)
		}
	}
	if seenRequests.Load() != 5 {
		t.Fatalf("negative/positive cache failed to prevent repeat probes: calls=%d want 5", seenRequests.Load())
	}
}

func TestMinerVersionProber_DedupEndpointChangeSWRAndStop(t *testing.T) {
	miner := "0x" + strings.Repeat("1", 40)
	var mu sync.Mutex
	now := time.Unix(1_700_000_000, 0)
	currentNow := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	var onChanges atomic.Int32
	var calls atomic.Int32
	var version atomic.Value
	version.Store("v1.0.0")
	gate := make(chan struct{})

	prober := newMinerVersionProber(func() { onChanges.Add(1) })
	prober.now = currentNow
	prober.client = &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		n := calls.Add(1)
		if n == 1 {
			<-gate
		}
		wire := marshalHeightResp(t, &pb.HeightResponse{
			Address:     miner,
			DexVersion:  version.Load().(string),
			BuildCommit: "ABCDEF0123",
		})
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(wire)), Request: req}, nil
	})}
	prober.Start()
	defer prober.Stop()

	                                             
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			prober.LookupOrEnqueue(miner, "8.8.8.8:19000")
		}()
	}
	wg.Wait()
	close(gate)

	waitUntil := func(cond func() bool, msg string) {
		t.Helper()
		dl := time.Now().Add(2 * time.Second)
		for time.Now().Before(dl) {
			if cond() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(msg)
	}

	waitUntil(func() bool {
		info, ok := prober.LookupOrEnqueue(miner, "8.8.8.8:19000")
		return ok && info.DexVersion == "v1.0.0" && info.BuildCommit == "abcdef0123"
	}, "expected initial version v1.0.0")
	if calls.Load() != 1 || onChanges.Load() != 1 {
		t.Fatalf("calls=%d onChanges=%d want 1/1", calls.Load(), onChanges.Load())
	}

	                                                                                                          
	advance(minerVersionFreshTTL + time.Second)
	info, ok := prober.LookupOrEnqueue(miner, "8.8.8.8:19000")
	if !ok || info.DexVersion != "v1.0.0" {
		t.Fatalf("SWR should immediately serve stale version, got ok=%v info=%+v", ok, info)
	}
	waitUntil(func() bool { return calls.Load() == 2 }, "expected background SWR refresh")
	time.Sleep(20 * time.Millisecond)
	if onChanges.Load() != 1 {
		t.Fatalf("unchanged version must not invalidate cache: onChanges=%d", onChanges.Load())
	}

	                                                                                                               
	version.Store("v1.1.0")
	if _, ok := prober.LookupOrEnqueue(miner, "8.8.4.4:19000"); ok {
		t.Fatal("endpoint change must not reuse old cached version")
	}
	waitUntil(func() bool {
		info, ok := prober.LookupOrEnqueue(miner, "8.8.4.4:19000")
		return ok && info.DexVersion == "v1.1.0"
	}, "expected new endpoint version v1.1.0")
	if onChanges.Load() != 2 {
		t.Fatalf("version upgrade should invalidate list cache once: onChanges=%d", onChanges.Load())
	}

	                                                     
	slowProber := newMinerVersionProber(nil)
	started := make(chan struct{})
	slowProber.client = &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		select {
		case <-started:
		default:
			close(started)
		}
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}
	slowProber.Start()
	slowProber.LookupOrEnqueue(miner, "8.8.8.8:19000")
	<-started
	stopDone := make(chan struct{})
	go func() {
		slowProber.Stop()
		close(stopDone)
	}()
	select {
	case <-stopDone:
	case <-time.After(time.Second):
		t.Fatal("Stop() hung waiting for in-flight slow probe")
	}
}

func TestMinerVersionProber_QueueFullNonBlocking(t *testing.T) {
	prober := newMinerVersionProber(nil)
	prober.started.Store(true)                                                              
	for i := 0; i < minerVersionProbeQueueSize+50; i++ {
		addr := "0x" + strings.Repeat("0", 36) + string([]byte{
			"0123456789abcdef"[(i>>12)&0xf],
			"0123456789abcdef"[(i>>8)&0xf],
			"0123456789abcdef"[(i>>4)&0xf],
			"0123456789abcdef"[i&0xf],
		})
		prober.LookupOrEnqueue(addr, "8.8.8.8:19000")
	}
	if got := len(prober.queue); got != minerVersionProbeQueueSize {
		t.Fatalf("queue len=%d want %d", got, minerVersionProbeQueueSize)
	}
	prober.mu.Lock()
	pendingLen := len(prober.pending)
	prober.mu.Unlock()
	if pendingLen != minerVersionProbeQueueSize {
		t.Fatalf("pending len=%d want %d", pendingLen, minerVersionProbeQueueSize)
	}
}

func TestMinerVersionIntegration_ListStatusLocal20AndMetrics(t *testing.T) {
	minerA := "0x" + strings.Repeat("a", 40)
	minerLocal := "0x" + strings.Repeat("b", 40)
	ordinary := "0x" + strings.Repeat("c", 40)

	var probeCalls atomic.Int32
	srv := &server{
		timeout:      time.Second,
		defaultNodes: []string{"127.0.0.1:6000"},
		allowedNodes: map[string]struct{}{"127.0.0.1:6000": {}},
	}
	prober := newMinerVersionProber(srv.invalidateMinerListCache)
	prober.client = &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		probeCalls.Add(1)
		if req.URL.Host == "8.8.8.8:19000" {
			wire := marshalHeightResp(t, &pb.HeightResponse{Address: minerA, DexVersion: "v1.4.2", BuildCommit: "1234abcd"})
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(wire)), Request: req}, nil
		}
		return nil, errors.New("unexpected probe host " + req.URL.Host)
	})}
	prober.Start()
	defer prober.Stop()
	srv.minerVersions = prober

	                                                                                                   
	gwClient := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/heightquery":
			wire := marshalHeightResp(t, &pb.HeightResponse{LastAcceptedHeight: 100, Address: minerLocal, DexVersion: "dev", BuildCommit: "deadbeef"})
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(wire)), Request: req}, nil
		case "/miner/list":
			body := `{"schema_version":1,"chain_id":"51025","observed_height":"100","consistent":true,"state":"all","items":[{"address":"` + minerA + `","state":"active","is_miner":true,"miner_locked":"3200000000","join_height":"1","exit_height":"0","kicked":false,"endpoint":"8.8.8.8:19000","custody_duty_count":0,"has_custody_duty":false},{"address":"` + minerLocal + `","state":"active","is_miner":true,"miner_locked":"3200000000","join_height":"1","exit_height":"0","kicked":false,"endpoint":"127.0.0.1:6000","custody_duty_count":0,"has_custody_duty":false}],"has_more":false,"scan_truncated":false}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
		case "/miner/status":
			addr := req.URL.Query().Get("address")
			var body string
			switch addr {
			case minerA:
				body = `{"schema_version":1,"chain_id":"51025","address":"` + minerA + `","observed_height":"100","consistent":true,"account":{"exists":true,"is_miner":true,"endpoint":"8.8.8.8:19000","finalized_nonce":"1","miner_locked":"3200000000"},"liveness":{"state":"active","join_height":"1","exit_height":"0","kicked":false},"exit":{"phase":"mining","blockers":[]},"custody":{"complete":true,"duties":[]},"mining_and_custody_clear":false}`
			case ordinary:
				body = `{"schema_version":1,"chain_id":"51025","address":"` + ordinary + `","observed_height":"100","consistent":true,"account":{"exists":true,"is_miner":false,"endpoint":"8.8.4.4:19000","finalized_nonce":"1","miner_locked":"0"},"exit":{"phase":"not_registered","blockers":[]},"custody":{"complete":true,"duties":[]},"mining_and_custody_clear":true}`
			default:
				return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":"not found"}`)), Request: req}, nil
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
		default:
			return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		}
	})}
	srv.client = gwClient
	gw := newNodeGateway(gwClient, []string{"127.0.0.1:6000"}, 4)
	gw.SetOnHeightProbe(func(node string, hr *pb.HeightResponse) {
		prober.RecordObserved(hr.GetAddress(), node, hr.GetDexVersion(), hr.GetBuildCommit())
	})
	gw.probeSingleNode(context.Background(), "127.0.0.1:6000")
	srv.gateway = gw

	                                                                                                             
	w1 := httptest.NewRecorder()
	srv.handleMinerList(w1, httptest.NewRequest(http.MethodGet, "/api/miner/list?state=all&limit=25", nil))
	if w1.Code != http.StatusOK {
		t.Fatalf("list1 code=%d body=%s", w1.Code, w1.Body.String())
	}
	if !strings.Contains(w1.Body.String(), `"dex_version":"dev"`) || !strings.Contains(w1.Body.String(), `"build_commit":"deadbeef"`) {
		t.Fatalf("expected Local20 observed version in list1, got %s", w1.Body.String())
	}

	                                                                  
	dl := time.Now().Add(2 * time.Second)
	var list2Body string
	for time.Now().Before(dl) {
		w2 := httptest.NewRecorder()
		srv.handleMinerList(w2, httptest.NewRequest(http.MethodGet, "/api/miner/list?state=all&limit=25", nil))
		list2Body = w2.Body.String()
		if strings.Contains(list2Body, `"dex_version":"v1.4.2"`) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !strings.Contains(list2Body, `"dex_version":"v1.4.2"`) || !strings.Contains(list2Body, `"build_commit":"1234abcd"`) {
		t.Fatalf("expected minerA version after background probe invalidation, got %s", list2Body)
	}

	                                    
	wDetail := httptest.NewRecorder()
	srv.handleMinerLifecycle(wDetail, httptest.NewRequest(http.MethodGet, "/api/miner/status?address="+minerA, nil))
	if wDetail.Code != http.StatusOK || !strings.Contains(wDetail.Body.String(), `"dex_version":"v1.4.2"`) {
		t.Fatalf("detail response missing version: %d %s", wDetail.Code, wDetail.Body.String())
	}

	                                                                           
	beforeCalls := probeCalls.Load()
	wOrd := httptest.NewRecorder()
	srv.handleMinerLifecycle(wOrd, httptest.NewRequest(http.MethodGet, "/api/miner/status?address="+ordinary, nil))
	time.Sleep(30 * time.Millisecond)
	if wOrd.Code != http.StatusOK || strings.Contains(wOrd.Body.String(), "dex_version") || probeCalls.Load() != beforeCalls {
		t.Fatalf("ordinary non-miner must not trigger version probe: code=%d calls=%d->%d body=%s", wOrd.Code, beforeCalls, probeCalls.Load(), wOrd.Body.String())
	}

	                                                            
	wMetrics := httptest.NewRecorder()
	srv.handleMetrics(wMetrics, httptest.NewRequest(http.MethodGet, "/api/metrics", nil))
	if wMetrics.Code != http.StatusOK {
		t.Fatalf("metrics code=%d", wMetrics.Code)
	}
	var snap map[string]any
	if err := json.Unmarshal(wMetrics.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode metrics: %v", err)
	}
	caches, _ := snap["caches"].(map[string]any)
	mv, _ := caches["miner_version"].(map[string]any)
	if mv == nil || mv["entries"].(float64) < 2 {
		t.Fatalf("expected caches.miner_version entries>=2, got %+v", caches)
	}
}

func makeWarmupTestAddr(i int) string {
	return fmt.Sprintf("0x%040x", i+1)
}

func TestMinerVersionWarmup_ColdStartFirstListHitAndFilter(t *testing.T) {
	genesisAddr := makeWarmupTestAddr(1)
	activeAddr := makeWarmupTestAddr(2)
	probationAddr := makeWarmupTestAddr(3)
	exitingAddr := makeWarmupTestAddr(4)

	var probedHosts sync.Map
	var probeCalls atomic.Int32
	var listRequested atomic.Bool
	srv := &server{
		timeout:      time.Second,
		defaultNodes: []string{"127.0.0.1:6000"},
		allowedNodes: map[string]struct{}{"127.0.0.1:6000": {}},
	}
	prober := newMinerVersionProber(srv.invalidateMinerListCache)
	prober.warmupInitialDelay = 10 * time.Millisecond
	prober.warmupInterval = time.Hour
	prober.warmupRetryBase = 20 * time.Millisecond
	prober.client = &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		probeCalls.Add(1)
		probedHosts.Store(req.URL.Host, true)
		switch req.URL.Host {
		case "8.8.8.1:19000":
			wire := marshalHeightResp(t, &pb.HeightResponse{Address: activeAddr, DexVersion: "v1.0.5", BuildCommit: "aaa1111"})
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(wire)), Request: req}, nil
		case "8.8.8.2:19000":
			wire := marshalHeightResp(t, &pb.HeightResponse{Address: probationAddr, DexVersion: "v1.0.6", BuildCommit: "bbb2222"})
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(wire)), Request: req}, nil
		case "8.8.4.4:19000":
			if !listRequested.Load() {
				t.Errorf("exiting miner %s probed during warmup", req.URL.Host)
			}
			return nil, errors.New("exiting miner offline")
		default:
			t.Errorf("unexpected public probe to %s", req.URL.Host)
			return nil, errors.New("unexpected probe host " + req.URL.Host)
		}
	})}

	listBody := `{"schema_version":1,"chain_id":"51025","observed_height":"100","consistent":true,"state":"all","items":[` +
		`{"address":"` + genesisAddr + `","state":"active","is_miner":true,"miner_locked":"3200000000","join_height":"0","exit_height":"0","kicked":false,"endpoint":"127.0.0.1:6000"},` +
		`{"address":"` + activeAddr + `","state":"active","is_miner":true,"miner_locked":"3200000000","join_height":"10","exit_height":"0","kicked":false,"endpoint":"8.8.8.1:19000"},` +
		`{"address":"` + probationAddr + `","state":"probation","is_miner":true,"miner_locked":"3200000000","join_height":"20","exit_height":"0","kicked":false,"endpoint":"8.8.8.2:19000"},` +
		`{"address":"` + exitingAddr + `","state":"exiting","is_miner":false,"miner_locked":"3200000000","join_height":"5","exit_height":"80","kicked":false,"endpoint":"8.8.4.4:19000"}` +
		`],"has_more":false,"scan_truncated":false}`
	gwClient := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/heightquery":
			wire := marshalHeightResp(t, &pb.HeightResponse{LastAcceptedHeight: 100, Address: genesisAddr, DexVersion: "v1.0.5", BuildCommit: "0000000"})
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(wire)), Request: req}, nil
		case "/miner/list":
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(listBody)), Request: req}, nil
		default:
			return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		}
	})}
	srv.client = gwClient
	gw := newNodeGateway(gwClient, []string{"127.0.0.1:6000"}, 4)
	gw.SetOnHeightProbe(func(node string, hr *pb.HeightResponse) {
		prober.RecordObserved(hr.GetAddress(), node, hr.GetDexVersion(), hr.GetBuildCommit())
	})
	gw.probeSingleNode(context.Background(), "127.0.0.1:6000")
	srv.gateway = gw
	srv.minerVersions = prober
	prober.SetWarmupFetcher(srv.fetchWarmupMinerVersions)
	prober.Start()
	defer prober.Stop()

	                                                                                
	dl := time.Now().Add(2 * time.Second)
	for time.Now().Before(dl) {
		if prober.CacheStats().Entries >= 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if prober.CacheStats().Entries != 3 {
		t.Fatalf("expected 3 cached versions (genesis+active+probation), got %d", prober.CacheStats().Entries)
	}
	                                                                                                   
	if probeCalls.Load() != 2 {
		t.Fatalf("expected exactly 2 warmup public probes, got %d", probeCalls.Load())
	}
	if _, hit := probedHosts.Load("8.8.4.4:19000"); hit {
		t.Fatal("exiting miner must not be probed during warmup")
	}

	                                                                                         
	listRequested.Store(true)
	w := httptest.NewRecorder()
	srv.handleMinerList(w, httptest.NewRequest(http.MethodGet, "/api/miner/list?state=all&limit=25", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("first list code=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Items []struct {
			Address     string `json:"address"`
			DexVersion  string `json:"dex_version"`
			BuildCommit string `json:"build_commit"`
		} `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	got := make(map[string]string, len(resp.Items))
	for _, it := range resp.Items {
		got[it.Address] = it.DexVersion + "|" + it.BuildCommit
	}
	if got[genesisAddr] != "v1.0.5|0000000" || got[activeAddr] != "v1.0.5|aaa1111" || got[probationAddr] != "v1.0.6|bbb2222" {
		t.Fatalf("unexpected first-hit versions: %+v", got)
	}
}

func TestMinerVersionWarmup_PeriodicSWRRefreshAndListCacheInvalidation(t *testing.T) {
	minerAddr := makeWarmupTestAddr(10)
	var mu sync.Mutex
	now := time.Unix(1_700_000_000, 0)
	currentNow := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	var version atomic.Value
	version.Store("v1.0.0")
	var probeCalls atomic.Int32
	var listFetches atomic.Int32

	srv := &server{
		timeout:      time.Second,
		defaultNodes: []string{"127.0.0.1:6000"},
		allowedNodes: map[string]struct{}{"127.0.0.1:6000": {}},
	}
	prober := newMinerVersionProber(srv.invalidateMinerListCache)
	prober.now = currentNow
	prober.warmupInitialDelay = 5 * time.Millisecond
	prober.warmupInterval = 25 * time.Millisecond
	prober.warmupRetryBase = 10 * time.Millisecond
	prober.client = &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		probeCalls.Add(1)
		wire := marshalHeightResp(t, &pb.HeightResponse{
			Address:     minerAddr,
			DexVersion:  version.Load().(string),
			BuildCommit: "1234567",
		})
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(wire)), Request: req}, nil
	})}

	listBody := `{"schema_version":1,"chain_id":"51025","observed_height":"100","consistent":true,"state":"all","items":[{"address":"` + minerAddr + `","state":"active","is_miner":true,"miner_locked":"3200000000","join_height":"1","exit_height":"0","kicked":false,"endpoint":"8.8.8.8:19000"}],"has_more":false,"scan_truncated":false}`
	srv.client = &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		listFetches.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(listBody)), Request: req}, nil
	})}
	srv.minerVersions = prober
	prober.SetWarmupFetcher(srv.fetchWarmupMinerVersions)
	prober.Start()
	defer prober.Stop()

	waitUntil := func(cond func() bool, msg string) {
		t.Helper()
		dl := time.Now().Add(2 * time.Second)
		for time.Now().Before(dl) {
			if cond() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(msg)
	}

	waitUntil(func() bool { return probeCalls.Load() == 1 && prober.CacheStats().Entries == 1 }, "expected initial warmup probe")

	                                                  
	w1 := httptest.NewRecorder()
	srv.handleMinerList(w1, httptest.NewRequest(http.MethodGet, "/api/miner/list?state=all&limit=25", nil))
	if w1.Code != http.StatusOK || !strings.Contains(w1.Body.String(), `"dex_version":"v1.0.0"`) {
		t.Fatalf("expected cached v1.0.0, got %d %s", w1.Code, w1.Body.String())
	}

	                                                                  
	fetchesBefore := listFetches.Load()
	waitUntil(func() bool { return listFetches.Load() >= fetchesBefore+2 }, "expected subsequent warmup rounds")
	if probeCalls.Load() != 1 {
		t.Fatalf("expected no duplicate public probes inside freshTTL, got %d", probeCalls.Load())
	}

	                                                                                              
	version.Store("v1.1.0")
	advance(minerVersionFreshTTL + time.Second)
	waitUntil(func() bool {
		rec, ok := prober.cache.Get(minerAddr)
		return ok && rec.dexVersion == "v1.1.0"
	}, "expected background warmup SWR refresh to v1.1.0")

	w2 := httptest.NewRecorder()
	srv.handleMinerList(w2, httptest.NewRequest(http.MethodGet, "/api/miner/list?state=all&limit=25", nil))
	if w2.Code != http.StatusOK || !strings.Contains(w2.Body.String(), `"dex_version":"v1.1.0"`) {
		t.Fatalf("expected invalidated list cache to serve v1.1.0, got %d %s", w2.Code, w2.Body.String())
	}
}

func TestMinerVersionWarmup_BoundedPaginationCursorGuardAndQueueBackpressure(t *testing.T) {
	                                               
	t.Run("max pages cap", func(t *testing.T) {
		var pages atomic.Int32
		srv := &server{
			timeout:      time.Second,
			defaultNodes: []string{"127.0.0.1:6000"},
			allowedNodes: map[string]struct{}{"127.0.0.1:6000": {}},
			client: &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				idx := int(pages.Add(1))
				nextCur := minerlifecycle.EncodeListCursor(keys.KeyLivenessMiner(uint32(idx)))
				body := fmt.Sprintf(`{"consistent":true,"has_more":true,"next_cursor":%q,"items":[{"address":%q,"state":"active","endpoint":"8.8.8.8:19000"}]}`, nextCur, makeWarmupTestAddr(idx))
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			})},
		}
		emitted := 0
		err := srv.fetchWarmupMinerVersions(context.Background(), func(string, string) bool {
			emitted++
			return true
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if pages.Load() != minerVersionWarmupMaxPages || emitted != minerVersionWarmupMaxPages {
			t.Fatalf("pages=%d emitted=%d want %d", pages.Load(), emitted, minerVersionWarmupMaxPages)
		}
	})

	                                                 
	t.Run("max items cap", func(t *testing.T) {
		var pages atomic.Int32
		srv := &server{
			timeout:      time.Second,
			defaultNodes: []string{"127.0.0.1:6000"},
			allowedNodes: map[string]struct{}{"127.0.0.1:6000": {}},
			client: &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				p := int(pages.Add(1))
				var items []string
				for i := 0; i < 120; i++ {
					items = append(items, fmt.Sprintf(`{"address":%q,"state":"active","endpoint":"8.8.8.8:19000"}`, makeWarmupTestAddr(p*1000+i)))
				}
				nextCur := minerlifecycle.EncodeListCursor(keys.KeyLivenessMiner(uint32(p)))
				body := fmt.Sprintf(`{"consistent":true,"has_more":true,"next_cursor":%q,"items":[%s]}`, nextCur, strings.Join(items, ","))
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			})},
		}
		emitted := 0
		if err := srv.fetchWarmupMinerVersions(context.Background(), func(string, string) bool {
			emitted++
			return true
		}); err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if emitted != minerVersionWarmupMaxItems {
			t.Fatalf("emitted=%d want %d", emitted, minerVersionWarmupMaxItems)
		}
		if pages.Load() != 9 {                       
			t.Fatalf("pages=%d want 9", pages.Load())
		}
	})

	                                                       
	for _, tc := range []struct {
		name string
		body func(page int) string
	}{
		{
			name: "invalid cursor",
			body: func(int) string {
				return `{"consistent":true,"has_more":true,"next_cursor":"not-a-valid-cursor","items":[{"address":"` + makeWarmupTestAddr(1) + `","state":"active","endpoint":"8.8.8.8:19000"}]}`
			},
		},
		{
			name: "duplicate cursor",
			body: func(page int) string {
				dupCur := minerlifecycle.EncodeListCursor(keys.KeyLivenessMiner(1))
				return fmt.Sprintf(`{"consistent":true,"has_more":true,"next_cursor":%q,"items":[{"address":%q,"state":"active","endpoint":"8.8.8.8:19000"}]}`, dupCur, makeWarmupTestAddr(page))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pages atomic.Int32
			srv := &server{
				timeout:      time.Second,
				defaultNodes: []string{"127.0.0.1:6000"},
				allowedNodes: map[string]struct{}{"127.0.0.1:6000": {}},
				client: &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
					p := int(pages.Add(1))
					return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.body(p))), Request: req}, nil
				})},
			}
			err := srv.fetchWarmupMinerVersions(context.Background(), func(string, string) bool { return true })
			if !errors.Is(err, errMinerVersionWarmupInvalidCursor) {
				t.Fatalf("expected errMinerVersionWarmupInvalidCursor, got %v", err)
			}
			if pages.Load() > 2 {
				t.Fatalf("cursor guard failed to stop quickly: pages=%d", pages.Load())
			}
		})
	}

	                                                                                     
	t.Run("queue full backpressure", func(t *testing.T) {
		var pages atomic.Int32
		srv := &server{
			timeout:      time.Second,
			defaultNodes: []string{"127.0.0.1:6000"},
			allowedNodes: map[string]struct{}{"127.0.0.1:6000": {}},
			client: &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				p := int(pages.Add(1))
				var items []string
				for i := 0; i < 50; i++ {
					items = append(items, fmt.Sprintf(`{"address":%q,"state":"active","endpoint":"8.8.8.8:19000"}`, makeWarmupTestAddr(p*100+i)))
				}
				nextCur := minerlifecycle.EncodeListCursor(keys.KeyLivenessMiner(uint32(p)))
				body := fmt.Sprintf(`{"consistent":true,"has_more":true,"next_cursor":%q,"items":[%s]}`, nextCur, strings.Join(items, ","))
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			})},
		}
		prober := newMinerVersionProber(nil)
		prober.ctx, prober.cancel = context.WithCancel(context.Background())
		defer prober.cancel()
		prober.started.Store(true)                                                                   
		prober.warmupFetch = srv.fetchWarmupMinerVersions

		err := prober.runWarmupRound()
		if !errors.Is(err, errMinerVersionWarmupQueueFull) {
			t.Fatalf("expected errMinerVersionWarmupQueueFull, got %v", err)
		}
		                                                                                                         
		if got := pages.Load(); got != 6 {
			t.Fatalf("expected paging to stop immediately at page 6, got %d", got)
		}
	})
}

func TestMinerVersionWarmup_FailoverConsistencyRetryRecoveryAndBackoff(t *testing.T) {
	                              
	p := newMinerVersionProber(nil)
	wantBackoff := []time.Duration{15 * time.Second, 30 * time.Second, 60 * time.Second, 120 * time.Second, 180 * time.Second, 180 * time.Second}
	for i, want := range wantBackoff {
		if got := p.warmupBackoff(i + 1); got != want {
			t.Fatalf("backoff(%d)=%v want %v", i+1, got, want)
		}
	}

	                                                   
	emptySrv := &server{timeout: time.Second}
	if err := emptySrv.fetchWarmupMinerVersions(context.Background(), func(string, string) bool { return true }); !errors.Is(err, errMinerVersionWarmupNoNode) {
		t.Fatalf("expected errMinerVersionWarmupNoNode, got %v", err)
	}

	                                                                                                           
	minerAddr := makeWarmupTestAddr(77)
	var node1Calls, node2Calls atomic.Int32
	failoverSrv := &server{
		timeout:      time.Second,
		defaultNodes: []string{"127.0.0.1:6001", "127.0.0.1:6002"},
		allowedNodes: map[string]struct{}{"127.0.0.1:6001": {}, "127.0.0.1:6002": {}},
		client: &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Host {
			case "127.0.0.1:6001":
				node1Calls.Add(1)
				return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("busy")), Request: req}, nil
			case "127.0.0.1:6002":
				if node2Calls.Add(1) == 1 {
					return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"consistent":false,"items":[]}`)), Request: req}, nil
				}
				body := `{"consistent":true,"has_more":false,"items":[{"address":"` + minerAddr + `","state":"active","endpoint":"8.8.8.8:19000"}]}`
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			default:
				return nil, errors.New("unexpected host")
			}
		})},
	}
	var gotAddrs []string
	if err := failoverSrv.fetchWarmupMinerVersions(context.Background(), func(addr, _ string) bool {
		gotAddrs = append(gotAddrs, addr)
		return true
	}); err != nil {
		t.Fatalf("expected failover + consistency retry to succeed, got %v", err)
	}
	if node1Calls.Load() != 1 || node2Calls.Load() != 2 || len(gotAddrs) != 1 || gotAddrs[0] != minerAddr {
		t.Fatalf("unexpected failover state: n1=%d n2=%d addrs=%v", node1Calls.Load(), node2Calls.Load(), gotAddrs)
	}

	                                                      
	var midN1, midN2 atomic.Int32
	midFailSrv := &server{
		timeout:      time.Second,
		defaultNodes: []string{"127.0.0.1:6001", "127.0.0.1:6002"},
		allowedNodes: map[string]struct{}{"127.0.0.1:6001": {}, "127.0.0.1:6002": {}},
		client: &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "127.0.0.1:6002" {
				midN2.Add(1)
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"consistent":true,"items":[]}`)), Request: req}, nil
			}
			if midN1.Add(1) == 1 {
				cur := minerlifecycle.EncodeListCursor(keys.KeyLivenessMiner(1))
				body := fmt.Sprintf(`{"consistent":true,"has_more":true,"next_cursor":%q,"items":[{"address":%q,"state":"active","endpoint":"8.8.8.8:19000"}]}`, cur, minerAddr)
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			}
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("err")), Request: req}, nil
		})},
	}
	if err := midFailSrv.fetchWarmupMinerVersions(context.Background(), func(string, string) bool { return true }); err == nil {
		t.Fatal("expected error when page 2 fails")
	}
	if midN1.Load() != 2 || midN2.Load() != 0 {
		t.Fatalf("page>0 failure must not failover to second node: n1=%d n2=%d", midN1.Load(), midN2.Load())
	}

	                                                                        
	var ready atomic.Bool
	var attempts atomic.Int32
	recoverSrv := &server{
		timeout:      time.Second,
		defaultNodes: []string{"127.0.0.1:6000"},
		allowedNodes: map[string]struct{}{"127.0.0.1:6000": {}},
		client: &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if attempts.Add(1) >= 2 {
				ready.Store(true)
			}
			if !ready.Load() {
				return nil, errors.New("connection refused")
			}
			body := `{"consistent":true,"has_more":false,"items":[{"address":"` + minerAddr + `","state":"active","endpoint":"8.8.8.8:19000"}]}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
		})},
	}
	prober := newMinerVersionProber(nil)
	prober.warmupInitialDelay = 5 * time.Millisecond
	prober.warmupRetryBase = 15 * time.Millisecond
	prober.warmupInterval = time.Hour
	prober.client = &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		wire := marshalHeightResp(t, &pb.HeightResponse{Address: minerAddr, DexVersion: "v1.2.3"})
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(wire)), Request: req}, nil
	})}
	prober.SetWarmupFetcher(recoverSrv.fetchWarmupMinerVersions)
	prober.Start()
	defer prober.Stop()

	dl := time.Now().Add(2 * time.Second)
	for time.Now().Before(dl) {
		if rec, ok := prober.cache.Get(minerAddr); ok && rec.dexVersion == "v1.2.3" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected warmup recovery after upstream became ready (attempts=%d)", attempts.Load())
}

func TestMinerVersionWarmup_StopCancelsBlockedFetchImmediately(t *testing.T) {
	t.Run("blocked upstream request", func(t *testing.T) {
		started := make(chan struct{})
		srv := &server{
			timeout:      5 * time.Second,
			defaultNodes: []string{"127.0.0.1:6000"},
			allowedNodes: map[string]struct{}{"127.0.0.1:6000": {}},
			client: &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				select {
				case <-started:
				default:
					close(started)
				}
				<-req.Context().Done()
				return nil, req.Context().Err()
			})},
		}
		prober := newMinerVersionProber(nil)
		prober.warmupInitialDelay = 5 * time.Millisecond
		prober.warmupInterval = time.Hour
		prober.SetWarmupFetcher(srv.fetchWarmupMinerVersions)
		prober.Start()

		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("warmup fetch did not start")
		}

		stopDone := make(chan struct{})
		startStop := time.Now()
		go func() {
			prober.Stop()
			close(stopDone)
		}()
		select {
		case <-stopDone:
			if elapsed := time.Since(startStop); elapsed > 500*time.Millisecond {
				t.Fatalf("Stop() took too long: %v", elapsed)
			}
		case <-time.After(time.Second):
			t.Fatal("Stop() hung waiting for blocked warmup fetch")
		}
	})

	t.Run("consistency retry wait", func(t *testing.T) {
		inconsistentSeen := make(chan struct{})
		srv := &server{
			timeout:      5 * time.Second,
			defaultNodes: []string{"127.0.0.1:6000"},
			allowedNodes: map[string]struct{}{"127.0.0.1:6000": {}},
			client: &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				select {
				case <-inconsistentSeen:
				default:
					close(inconsistentSeen)
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"consistent":false,"items":[]}`)), Request: req}, nil
			})},
		}
		prober := newMinerVersionProber(nil)
		prober.warmupInitialDelay = 5 * time.Millisecond
		prober.warmupInterval = time.Hour
		prober.SetWarmupFetcher(srv.fetchWarmupMinerVersions)
		prober.Start()

		select {
		case <-inconsistentSeen:
		case <-time.After(time.Second):
			t.Fatal("inconsistent response was not observed")
		}

		startStop := time.Now()
		prober.Stop()
		if elapsed := time.Since(startStop); elapsed > 100*time.Millisecond {
			t.Fatalf("Stop() did not interrupt consistency retry wait immediately: %v", elapsed)
		}
	})
}
