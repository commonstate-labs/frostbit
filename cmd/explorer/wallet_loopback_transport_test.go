package main

import (
	"context"
	"dex/config"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func walletLoopbackTestAddresses() []net.Addr {
	return []net.Addr{&net.IPNet{IP: net.ParseIP("192.168.1.4"), Mask: net.CIDRMask(24, 32)}}
}

func TestLocal20WalletLoopbackProfileAndTargets(t *testing.T) {
	for _, tc := range []struct {
		chain  uint64
		listen string
		want   bool
	}{
		{50120, "127.0.0.1:22558", true}, {50120, "localhost:22558", true},
		{50120, "[::1]:22558", true}, {50120, "0.0.0.0:22558", false},
		{50120, "192.168.1.4:22558", false}, {50120, "127.0.0.1:22548", false},
		{50121, "127.0.0.1:22558", false}, {50120, "127.0.0.1:022558", false},
	} {
		if got := local20WalletLoopbackProfile(tc.chain, tc.listen); got != tc.want {
			t.Errorf("chain=%d listen=%q enabled=%v want=%v", tc.chain, tc.listen, got, tc.want)
		}
	}
	nodes := []string{"192.168.1.4:24600", "192.168.1.4:24621", "192.168.1.4:24622", "192.168.1.5:24600", "192.168.1.4:024600", "127.0.0.1:24600", "https://192.168.1.4:24600"}
	next := explorerRoundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("unexpected request") })
	if got := newLocal20WalletLoopbackTransport(next, nodes, nil, time.Second); got != nil {
		t.Fatal("enabled for non-local assigned IP")
	}
	if got := newLocal20WalletLoopbackTransport(next, nodes[2:], walletLoopbackTestAddresses(), time.Second); got != nil {
		t.Fatal("enabled without an exact configured endpoint")
	}
	tr := newLocal20WalletLoopbackTransport(next, nodes, walletLoopbackTestAddresses(), time.Second)
	defer tr.local.CloseIdleConnections()
	if len(tr.endpoints) != 2 || tr.local.Proxy != nil || tr.local.MaxConnsPerHost != 4 || tr.local.MaxIdleConns != 22 {
		t.Fatal("unexpected targets or unbounded transport")
	}
	for _, node := range nodes {
		target, err := tr.loopbackTarget("tcp", node)
		want := node == nodes[0] || node == nodes[1]
		if (err == nil) != want {
			t.Errorf("target %q err=%v", node, err)
		}
		if want && target != "127.0.0.1:"+strings.Split(node, ":")[1] {
			t.Fatalf("dial target escaped loopback: %q", target)
		}
	}
	if _, err := tr.loopbackTarget("udp", nodes[0]); err == nil {
		t.Fatal("UDP target accepted")
	}
	if _, err := tr.loopbackTarget("tcp", "192.168.1.4:24601"); err == nil {
		t.Fatal("unconfigured endpoint accepted")
	}
}

func TestLocal20WalletLoopbackOnlyExactRoutesAndNoFallback(t *testing.T) {
	var fallback atomic.Int32
	next := explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		fallback.Add(1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("original")), Header: make(http.Header)}, nil
	})
	tr := newLocal20WalletLoopbackTransport(next, []string{"192.168.1.4:24600"}, walletLoopbackTestAddresses(), time.Second)
	defer tr.local.CloseIdleConnections()
	dialErr := errors.New("loopback listener unavailable")
	var local atomic.Int32
	tr.local.DialContext = func(context.Context, string, string) (net.Conn, error) { local.Add(1); return nil, dialErr }
	for _, tc := range []struct {
		method, url string
		wantLocal   bool
	}{
		{"GET", "https://192.168.1.4:24600/local20/evm/nonce?address=0x123", true},
		{"POST", "https://192.168.1.4:24600/local20/evm/submit", true},
		{"POST", "https://192.168.1.4:24600/local20/evm/nonce", false},
		{"GET", "https://192.168.1.4:24600/getblock", false},
		{"GET", "https://192.168.1.4:24601/local20/evm/nonce", false},
		{"GET", "https://192.168.1.4:24600/local20/evm/%6eonce", false},
		{"GET", "http://192.168.1.4:24600/local20/evm/nonce", false},
		{"GET", "https://user@192.168.1.4:24600/local20/evm/nonce", false},
	} {
		beforeLocal, beforeFallback := local.Load(), fallback.Load()
		req, _ := http.NewRequest(tc.method, tc.url, nil)
		resp, err := tr.RoundTrip(req)
		if tc.wantLocal {
			if !errors.Is(err, dialErr) || local.Load() != beforeLocal+1 || fallback.Load() != beforeFallback {
				t.Fatalf("failed local request fell back: %s %v", tc.url, err)
			}
		} else {
			if err != nil || local.Load() != beforeLocal || fallback.Load() != beforeFallback+1 {
				t.Fatalf("request escaped original transport: %s %v", tc.url, err)
			}
			resp.Body.Close()
		}
	}
}

func TestLocal20WalletLoopbackPreservesGatewayAndTLS(t *testing.T) {
	t.Setenv("DEX_EXPLORER_NODE_CA_FILE", "")
	t.Setenv(config.ExplorerServiceTokenEnv, "local20-wallet-transport-test-token")
	var hits atomic.Int32
	node := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Host != "192.168.1.4:24600" || r.Header.Get(config.ExplorerServiceHeader) != "explorer" || r.Header.Get(config.ExplorerServiceTokenHeader) != "local20-wallet-transport-test-token" {
			t.Error("host or gateway service credentials changed")
		}
		io.WriteString(w, `{"pending":"3"}`)
	}))
	defer node.Close()
	next := explorerRoundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected fallback")
		return nil, errors.New("fallback")
	})
	tr := newLocal20WalletLoopbackTransport(next, []string{"192.168.1.4:24600"}, walletLoopbackTestAddresses(), time.Second)
	defer tr.local.CloseIdleConnections()
	tr.local.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if target, err := tr.loopbackTarget(network, address); err != nil || target != "127.0.0.1:24600" {
			t.Errorf("wrong fixed dial target %s %v", target, err)
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", node.Listener.Addr().String())
	}
	client := &http.Client{Transport: tr}
	gateway := newNodeGateway(client, []string{"192.168.1.4:24600"}, 1)
	req, _ := http.NewRequest("GET", "https://192.168.1.4:24600/local20/evm/nonce", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	                                                                                                
	if len(gateway.writeGlobal) != 1 || hits.Load() != 1 {
		t.Fatal("gateway was bypassed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	blocked := req.Clone(ctx)
	if _, err = client.Do(blocked); !errors.Is(err, context.DeadlineExceeded) || hits.Load() != 1 {
		t.Fatalf("global concurrency limit bypassed: %v hits=%d", err, hits.Load())
	}
	resp.Body.Close()
	if len(gateway.writeGlobal) != 0 {
		t.Fatal("gateway slot leaked")
	}
	foreign, _ := http.NewRequest("GET", "https://192.168.1.4:24601/local20/evm/nonce", nil)
	if _, err = client.Do(foreign); !errors.Is(err, errExplorerNodeNotAllowed) || hits.Load() != 1 {
		t.Fatalf("unconfigured endpoint bypassed gateway: %v", err)
	}
}
