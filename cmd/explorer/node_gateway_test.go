package main

import (
	"dex/config"
	"io"
	"net/http"
	"strings"
	"testing"
)

type explorerRoundTripFunc func(*http.Request) (*http.Response, error)

func (f explorerRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestNodeGatewayAuthenticatesExplorerServiceRequests(t *testing.T) {
	const token = "test-explorer-service-secret"
	t.Setenv(config.ExplorerServiceTokenEnv, token)

	var gotService, gotToken string
	client := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		gotService = req.Header.Get(config.ExplorerServiceHeader)
		gotToken = req.Header.Get(config.ExplorerServiceTokenHeader)
		return &http.Response{
			StatusCode:    http.StatusOK,
			ContentLength: 2,
			Body:          io.NopCloser(strings.NewReader("ok")),
			Header:        make(http.Header),
			Request:       req,
		}, nil
	})}
	gateway := newNodeGateway(client, []string{"node.example:443"}, 1)
	req, err := http.NewRequest(http.MethodGet, "https://node.example:443/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := gateway.Do(req)
	if err != nil {
		t.Fatalf("gateway.Do: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("close response: %v", err)
	}
	if gotService != "explorer" || gotToken != token {
		t.Fatalf("service headers=%q/%q, want explorer and configured token", gotService, gotToken)
	}
}

func TestNodeGatewayPrefersLoopbackAndFallsBackToPublic(t *testing.T) {
	setHealth := func(gw *nodeGateway, node string, height uint64, healthy bool) {
		gw.healthMu.Lock()
		gw.health[node] = &nodeHealthState{probed: true, healthy: healthy, finalizedHeight: height}
		gw.healthMu.Unlock()
	}

	t.Run("mixed topology prefers caught-up loopback", func(t *testing.T) {
		gw := newNodeGateway(&http.Client{}, []string{"203.0.113.1:19000", "203.0.113.2:19000", "127.0.0.1:19000"}, 4)
		setHealth(gw, "203.0.113.1:19000", 100, true)
		setHealth(gw, "203.0.113.2:19000", 100, true)
		setHealth(gw, "127.0.0.1:19000", 98, true)                                             

		for i := 0; i < 6; i++ {
			got, ok := gw.Resolve("auto")
			if !ok || got != "127.0.0.1:19000" {
				t.Fatalf("pick %d = %q/%v, want 127.0.0.1:19000", i, got, ok)
			}
		}
	})

	t.Run("lagging or unhealthy loopback falls back to public", func(t *testing.T) {
		gw := newNodeGateway(&http.Client{}, []string{"127.0.0.1:19000", "203.0.113.1:19000", "203.0.113.2:19000"}, 4)
		setHealth(gw, "127.0.0.1:19000", 97, true)                                        
		setHealth(gw, "203.0.113.1:19000", 100, true)
		setHealth(gw, "203.0.113.2:19000", 100, true)

		seen := map[string]int{}
		for i := 0; i < 6; i++ {
			got, ok := gw.Resolve("")
			if !ok || isLoopbackExplorerNode(got) {
				t.Fatalf("lagging loopback should not be picked: %q/%v", got, ok)
			}
			seen[got]++
		}
		if seen["203.0.113.1:19000"] != 3 || seen["203.0.113.2:19000"] != 3 {
			t.Fatalf("public fallback distribution=%v, want 3/3", seen)
		}

		                                                                      
		setHealth(gw, "127.0.0.1:19000", 100, false)
		for i := 0; i < 4; i++ {
			got, ok := gw.Resolve("auto")
			if !ok || isLoopbackExplorerNode(got) {
				t.Fatalf("unhealthy loopback picked: %q/%v", got, ok)
			}
		}
	})

	t.Run("all-loopback cluster keeps round-robin behavior", func(t *testing.T) {
		gw := newNodeGateway(&http.Client{}, []string{"127.0.0.1:19000", "127.0.0.1:19001", "127.0.0.1:19002"}, 4)
		setHealth(gw, "127.0.0.1:19000", 50, true)
		setHealth(gw, "127.0.0.1:19001", 50, true)
		setHealth(gw, "127.0.0.1:19002", 50, true)

		seen := map[string]int{}
		for i := 0; i < 6; i++ {
			got, ok := gw.Resolve("auto")
			if !ok {
				t.Fatalf("pick %d failed", i)
			}
			seen[got]++
		}
		if seen["127.0.0.1:19000"] != 2 || seen["127.0.0.1:19001"] != 2 || seen["127.0.0.1:19002"] != 2 {
			t.Fatalf("all-loopback RR=%v, want 2/2/2", seen)
		}
	})

	t.Run("OrderedStickyNodes and HealthyOrderedNodes prioritize caught-up loopback while keeping public fallback", func(t *testing.T) {
		gw := newNodeGateway(&http.Client{}, []string{"203.0.113.1:19000", "203.0.113.2:19000", "127.0.0.1:19000"}, 4)
		setHealth(gw, "203.0.113.1:19000", 100, true)
		setHealth(gw, "203.0.113.2:19000", 99, true)
		setHealth(gw, "127.0.0.1:19000", 99, true)

		sticky := gw.OrderedStickyNodes("", 1, 3)
		if len(sticky) != 3 || sticky[0] != "127.0.0.1:19000" || sticky[1] != "203.0.113.1:19000" || sticky[2] != "203.0.113.2:19000" {
			t.Fatalf("OrderedStickyNodes=%v, want [127.0.0.1:19000 203.0.113.1:19000 203.0.113.2:19000]", sticky)
		}

		ordered, skipped := gw.HealthyOrderedNodes("", 3)
		if skipped != 0 || len(ordered) != 3 || ordered[0] != "127.0.0.1:19000" || ordered[1] != "203.0.113.1:19000" || ordered[2] != "203.0.113.2:19000" {
			t.Fatalf("HealthyOrderedNodes=%v skipped=%d, want loopback first with public fallback", ordered, skipped)
		}

		                                                                                          
		setHealth(gw, "127.0.0.1:19000", 95, true)
		stickyLag := gw.OrderedStickyNodes("", 1, 3)
		if len(stickyLag) != 3 || stickyLag[0] != "203.0.113.1:19000" || stickyLag[1] != "203.0.113.2:19000" || stickyLag[2] != "127.0.0.1:19000" {
			t.Fatalf("lagging OrderedStickyNodes=%v", stickyLag)
		}
		orderedLag, _ := gw.HealthyOrderedNodes("", 3)
		if len(orderedLag) != 3 || orderedLag[0] != "203.0.113.1:19000" || orderedLag[1] != "203.0.113.2:19000" || orderedLag[2] != "127.0.0.1:19000" {
			t.Fatalf("lagging HealthyOrderedNodes=%v", orderedLag)
		}
	})
}
