package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dex/keys"
	"dex/minerlifecycle"
)

const distributionURL = "/api/miner/distribution"

func minerLocationTestServer(t testing.TB, reply func(*http.Request) []byte) (*server, *testMinerLocationDB) {
	t.Helper()
	m, db := newTestMinerLocations(t)
	const node = "node.example:19000"
	s := &server{
		timeout: time.Second, defaultNodes: []string{node}, allowedNodes: map[string]struct{}{node: {}},
		minerLocations: m,
		client: &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(reply(req))), Request: req}, nil
		})},
	}
	return s, db
}

func minerLocationTestPage(start, total int) minerlifecycle.ListResult {
	page := minerlifecycle.ListResult{
		SchemaVersion: 1, ChainID: "51025", NodeAddress: makeWarmupTestAddr(0), ObservedHeight: "100", ObservedBlockID: "block-100",
		Consistent: true, State: "all", Items: []minerlifecycle.ListItem{},
	}
	end := min(start+minerlifecycle.MaxListLimit, total)
	for i := start; i < end; i++ {
		page.Items = append(page.Items, minerlifecycle.ListItem{
			Address: makeWarmupTestAddr(i), Endpoint: fmt.Sprintf("8.8.%d.%d:19000", i/256, i%256),
			State: "active", IsMiner: true, MinerLocked: "3200000000", JoinHeight: "1", ExitHeight: "0",
		})
	}
	if end < total {
		page.HasMore = true
		page.NextCursor = minerlifecycle.EncodeListCursor(keys.KeyLivenessMiner(uint32(10000 + end)))
	}
	return page
}

func minerGET(h http.HandlerFunc, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestMinerDistributionCityAggregation(t *testing.T) {
	endpoints := []string{"8.8.8.8:80", "[::ffff:8.8.8.8]:443", "8.8.4.4:80", "9.9.9.9:80", "1.1.1.1:80", "10.0.0.1:80", "node.example:80", "", "[2606:4700:4700::1111]:80"}
	page := minerLocationTestPage(0, len(endpoints))
	for i, endpoint := range endpoints {
		page.Items[i].Endpoint = endpoint
	}
	page.Items[1].State, page.Items[2].State = "probation", "exiting"
	body, _ := json.Marshal(page)
	var upstream atomic.Int32
	s, db := minerLocationTestServer(t, func(*http.Request) []byte { upstream.Add(1); return body })
	db.lookup = func(ip net.IP) minerLocationRecord {
		switch ip.String() {
		case "8.8.8.8":
			return testCityRecord("US", "Springfield", 39.798, -89.644)
		case "8.8.4.4":
			return testCityRecord("US", "Springfield", 39.812, -89.599)
		case "9.9.9.9":
			return testCityRecord("US", "Springfield", 42.102, -72.597)
		case "1.1.1.1":
			return testCityRecord("CA", "Springfield", 42.102, -72.597)
		default:
			return testCityRecord("HK", "", 0, 0)
		}
	}
	const want = `{"observed_height":"100","total":9,"unknown":3,"countries":{"CA":1,"HK":1,"US":4},"cities":[{"country_code":"US","city":"Springfield","lat":39.8,"lon":-89.6,"count":3},{"country_code":"US","city":"Springfield","lat":42.1,"lon":-72.6,"count":1},{"country_code":"CA","city":"Springfield","lat":42.1,"lon":-72.6,"count":1}]}`
	for range 2 {
		w := minerGET(s.handleMinerDistribution, distributionURL)
		if w.Code != 200 || w.Body.String() != want || upstream.Load() != 1 || db.calls != 5 {
			t.Fatalf("expected grouped city counts only: requests=%d lookups=%d body=%s", upstream.Load(), db.calls, w.Body.String())
		}
	}
}

func TestMinerListAndDetailSkipDistribution(t *testing.T) {
	page := minerLocationTestPage(0, 1)
	item := page.Items[0]
	body, _ := json.Marshal(page)
	s, db := minerLocationTestServer(t, func(*http.Request) []byte { return body })
	s.minerVersions = newMinerVersionProber(nil)
	defer s.minerVersions.Stop()
	s.minerVersions.RecordObserved(item.Address, item.Endpoint, "v1", "deadbeef")
	check := func(w *httptest.ResponseRecorder) {
		t.Helper()
		raw := w.Body.String()
		if w.Code != 200 || !strings.Contains(raw, item.Endpoint) || !strings.Contains(raw, `"dex_version":"v1"`) ||
			strings.Contains(raw, "ip_location") || strings.Contains(raw, "distribution") || db.calls != 0 || s.minerLocations.distributions.Len() != 0 {
			t.Fatalf("unexpected metadata: %d %s lookups=%d", w.Code, raw, db.calls)
		}
	}
	check(minerGET(s.handleMinerList, "/api/miner/list"))
	body, _ = json.Marshal(minerlifecycle.Status{Consistent: true, Address: item.Address, Account: minerlifecycle.Account{IsMiner: true, Endpoint: item.Endpoint}})
	check(minerGET(s.handleMinerLifecycle, "/api/miner/status?address="+item.Address))
	s.minerLocations = nil
	if w := minerGET(s.handleMinerDistribution, distributionURL); w.Code != 503 {
		t.Fatalf("missing DB status=%d", w.Code)
	}
}

func TestMinerDistributionMaxCitiesAndEscapedNames(t *testing.T) {
	const total = minerDistributionMaxPages * minerlifecycle.MaxListLimit
	for _, escaped := range []bool{false, true} {
		offset := 0
		s, db := minerLocationTestServer(t, func(r *http.Request) []byte {
			p := minerLocationTestPage(offset, total)
			offset += len(p.Items)
			raw, _ := json.Marshal(p)
			return raw
		})
		db.lookup = func(ip net.IP) minerLocationRecord {
			fill := "x"
			if escaped {
				fill = "<"
			}
			name := fmt.Sprintf("Place-%04d", int(ip[2])*256+int(ip[3]))
			return testCityRecord("DE", name+strings.Repeat(fill, 128-len(name)), 50.63, 8.317)
		}
		w := minerGET(s.handleMinerDistribution, distributionURL)
		var got minerDistribution
		if w.Code != 200 || w.Body.Len() > 1<<20 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Countries["DE"] != total ||
			got.Total != total || got.Unknown != 0 || db.calls != total {
			t.Fatalf("bad distribution: status=%d bytes=%d countries=%v db reads=%d", w.Code, w.Body.Len(), got.Countries, db.calls)
		}
		if (!escaped && len(got.Cities) != total) || (escaped && got.Cities != nil) {
			t.Fatalf("partial city list: escaped=%t points=%d", escaped, len(got.Cities))
		}
	}
}

func TestMinerDistributionPaginationAndCache(t *testing.T) {
	const max = minerlifecycle.MaxListLimit * minerDistributionMaxPages
	for _, n := range []int{0, 49, 50, 51, max, max + 1} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			var calls atomic.Int32
			next := ""
			s, db := minerLocationTestServer(t, func(r *http.Request) []byte {
				offset := int(calls.Add(1)-1) * minerlifecycle.MaxListLimit
				q := r.URL.Query()
				if r.URL.Host != "node.example:19000" || r.URL.Path != "/miner/list" || q.Get("state") != "all" || q.Get("limit") != "50" || q.Get("cursor") != next {
					t.Errorf("wrong page: %s", r.URL)
				}
				p := minerLocationTestPage(offset, n)
				next = p.NextCursor
				raw, _ := json.Marshal(p)
				return raw
			})
			for range 2 {
				w := minerGET(s.handleMinerDistribution, distributionURL)
				if n > max {
					if w.Code != 503 || strings.Contains(w.Body.String(), "countries") {
						t.Fatalf("partial counts exposed: %d %s", w.Code, w.Body.String())
					}
					continue
				}
				var result minerDistribution
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Total != n || result.Unknown != 0 ||
					result.Countries == nil || result.Countries["US"] != n || result.ObservedHeight != "100" {
					t.Fatalf("bad distribution: %d %s", w.Code, w.Body.String())
				}
			}
			pages := min(minerDistributionMaxPages, (n+49)/50)
			if n == 0 {
				pages = 1
			}
			if int(calls.Load()) != pages || db.calls != min(n, max) {
				t.Fatalf("node requests=%d DB calls=%d", calls.Load(), db.calls)
			}
		})
	}
}

func TestMinerDistributionRejectsBrokenSnapshot(t *testing.T) {
	for name, mutate := range map[string]func(*minerlifecycle.ListResult){
		"height":         func(p *minerlifecycle.ListResult) { p.ObservedHeight = "101" },
		"block":          func(p *minerlifecycle.ListResult) { p.ObservedBlockID = "other" },
		"chain":          func(p *minerlifecycle.ListResult) { p.ChainID = "50120" },
		"node":           func(p *minerlifecycle.ListResult) { p.NodeAddress = makeWarmupTestAddr(1) },
		"network":        func(p *minerlifecycle.ListResult) { p.Network = &minerlifecycle.Network{ProcessedHeight: "99"} },
		"duplicate":      func(p *minerlifecycle.ListResult) { p.Items[0].Address = makeWarmupTestAddr(0) },
		"invalid":        func(p *minerlifecycle.ListResult) { p.Items[0].Address = "bad" },
		"truncated":      func(p *minerlifecycle.ListResult) { p.ScanTruncated = true },
		"unstable":       func(p *minerlifecycle.ListResult) { p.Consistent = false },
		"missing cursor": func(p *minerlifecycle.ListResult) { p.HasMore = true },
		"backward cursor": func(p *minerlifecycle.ListResult) {
			p.HasMore = true
			p.NextCursor = minerlifecycle.EncodeListCursor(keys.KeyLivenessMiner(10001))
		},
		"oversize": func(p *minerlifecycle.ListResult) { p.Items = make([]minerlifecycle.ListItem, 51) },
	} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			s, _ := minerLocationTestServer(t, func(r *http.Request) []byte {
				p := minerLocationTestPage(0, 51)
				if calls.Add(1) > 1 {
					p = minerLocationTestPage(50, 51)
					mutate(&p)
				}
				raw, _ := json.Marshal(p)
				return raw
			})
			for range 2 {
				w := minerGET(s.handleMinerDistribution, distributionURL)
				if w.Code != 503 || strings.Contains(w.Body.String(), "countries") || calls.Load() != 2 {
					t.Fatalf("expected unavailable plus cooldown: requests=%d %d %s", calls.Load(), w.Code, w.Body.String())
				}
			}
		})
	}
}

func TestMinerDistributionPublicRoute(t *testing.T) {
	if explorerBudgetForRoute(distributionURL).class != explorerWorkHeavy {
		t.Fatal("expected heavy budget")
	}
	var calls atomic.Int32
	gate := make(chan struct{})
	s, _ := minerLocationTestServer(t, func(r *http.Request) []byte {
		calls.Add(1)
		<-gate
		raw, _ := json.Marshal(minerLocationTestPage(0, 1))
		return raw
	})
	s.allowedNodes["other.example:19000"] = struct{}{}
	mux := http.NewServeMux()
	registerExplorerPublicRoutes(mux, s, &wsHub{})
	for _, query := range []string{"?ip=8.8.8.8", "?node=unknown.example:19000", "?node=&node="} {
		if w := minerGET(mux.ServeHTTP, distributionURL+query); w.Code != 400 {
			t.Fatal(w.Code, query)
		}
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, distributionURL, nil))
	if w.Code != 405 || calls.Load() != 0 {
		t.Fatal(w.Code, calls.Load())
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if w := minerGET(mux.ServeHTTP, distributionURL); w.Code != 200 {
				t.Errorf("%d %s", w.Code, w.Body.String())
			}
		})
	}
	close(gate)
	wg.Wait()
	if w := minerGET(mux.ServeHTTP, distributionURL+"?node=other.example:19000"); w.Code != 200 || calls.Load() != 2 {
		t.Fatalf("singleflight or per-node cache failed: %d requests=%d", w.Code, calls.Load())
	}
}

func TestMinerDistributionShutdownCancelsSharedFill(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, _ := minerLocationTestServer(t, func(r *http.Request) []byte {
		cancel()
		<-r.Context().Done()
		if r.Context().Err() != context.Canceled {
			t.Error("shared fill outlived server")
		}
		return nil
	})
	s.wsHub = &wsHub{ctx: ctx}
	if w := minerGET(s.handleMinerDistribution, distributionURL); w.Code != 503 || s.minerLocations.distributions.Stats().Inflight != 0 {
		t.Fatalf("shutdown did not release cache fill: %d", w.Code)
	}
}

func minerDistributionBenchServer(b *testing.B, reply func(*http.Request) []byte) *server {
	s, _ := minerLocationTestServer(b, reply)
	if path := os.Getenv("DEX_TEST_MINER_GEOIP_DB"); path != "" {
		m, err := openMinerLocations(path)
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = m.Close() })
		s.minerLocations = m
	}
	return s
}

func BenchmarkMinerDistributionMaxPages(b *testing.B) {
	const total = minerlifecycle.MaxListLimit * minerDistributionMaxPages
	pages := make(map[string][]byte)
	cursor := ""
	for start := 0; start < total; start += minerlifecycle.MaxListLimit {
		p := minerLocationTestPage(start, total)
		pages[cursor], _ = json.Marshal(p)
		cursor = p.NextCursor
	}
	var requests atomic.Int64
	s := minerDistributionBenchServer(b, func(r *http.Request) []byte {
		requests.Add(1)
		return pages[r.URL.Query().Get("cursor")]
	})
	for _, mode := range []string{"cold", "cached"} {
		b.Run(mode, func(b *testing.B) {
			if w := minerGET(s.handleMinerDistribution, distributionURL); w.Code != 200 {
				b.Fatal(w.Body.String())
			}
			requests.Store(0)
			b.ReportAllocs()
			for b.Loop() {
				if mode == "cold" {
					s.minerLocations.distributions.Delete(s.defaultNodes[0])
					s.minerLocations.cache.Purge()
				}
				if w := minerGET(s.handleMinerDistribution, distributionURL); w.Code != 200 {
					b.Fatal(w.Body.String())
				}
			}
			b.ReportMetric(float64(requests.Load())/float64(b.N), "requests/op")
		})
	}
}
