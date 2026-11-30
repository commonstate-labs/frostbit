package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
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
