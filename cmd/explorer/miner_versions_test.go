package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
