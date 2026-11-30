package main

import (
	"bytes"
	"context"
	"dex/config"
	"dex/pb"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

func walletDeploymentFixture() *local20WalletDeployment {
	return &local20WalletDeployment{SchemaVersion: 1, ChainID: 50120, PublicOrigin: "http://192.168.1.34:22558", WalletNode: "192.168.1.34:6000", NativeEndpoint: "https://127.0.0.1:6000", ExpectedNodeAddress: "0x18e543e347cf217dc43efda22667e40c22e56732", RPCListen: "127.0.0.1:22556"}
}

func validatedWalletDeployment(t *testing.T) *local20WalletDeployment {
	t.Helper()
	d := walletDeploymentFixture()
	if err := d.validate(50120, "0.0.0.0:22558", []string{d.WalletNode}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.close)
	return d
}

func TestWalletDeploymentRejectsInvalidConfiguration(t *testing.T) {
	for name, mutate := range map[string]func(*local20WalletDeployment){
		"schema":                 func(d *local20WalletDeployment) { d.SchemaVersion = 2 },
		"chain":                  func(d *local20WalletDeployment) { d.ChainID++ },
		"public hostname":        func(d *local20WalletDeployment) { d.PublicOrigin = "http://localhost:22558" },
		"public IP":              func(d *local20WalletDeployment) { d.PublicOrigin = "http://8.8.8.8:22558" },
		"public userinfo":        func(d *local20WalletDeployment) { d.PublicOrigin = "http://user@192.168.1.34:22558" },
		"public path":            func(d *local20WalletDeployment) { d.PublicOrigin += "/" },
		"public query":           func(d *local20WalletDeployment) { d.PublicOrigin += "?" },
		"public port":            func(d *local20WalletDeployment) { d.PublicOrigin = "http://192.168.1.34:022558" },
		"other node":             func(d *local20WalletDeployment) { d.WalletNode = "192.168.1.9:6000" },
		"node URL":               func(d *local20WalletDeployment) { d.WalletNode = "https://" + d.WalletNode },
		"native LAN":             func(d *local20WalletDeployment) { d.NativeEndpoint = "https://192.168.1.34:6000" },
		"native other loopback":  func(d *local20WalletDeployment) { d.NativeEndpoint = "https://127.0.0.2:6000" },
		"native mapped loopback": func(d *local20WalletDeployment) { d.NativeEndpoint = "https://[::ffff:127.0.0.1]:6000" },
		"native plain HTTP":      func(d *local20WalletDeployment) { d.NativeEndpoint = "http://127.0.0.1:6000" },
		"native wrong port":      func(d *local20WalletDeployment) { d.NativeEndpoint = "https://127.0.0.1:25600" },
		"native userinfo":        func(d *local20WalletDeployment) { d.NativeEndpoint = "https://user@127.0.0.1:6000" },
		"native query":           func(d *local20WalletDeployment) { d.NativeEndpoint += "?x=y" },
		"RPC wildcard":           func(d *local20WalletDeployment) { d.RPCListen = "0.0.0.0:22556" },
		"RPC other loopback":     func(d *local20WalletDeployment) { d.RPCListen = "127.0.0.2:22556" },
		"RPC mapped loopback":    func(d *local20WalletDeployment) { d.RPCListen = "[::ffff:127.0.0.1]:22556" },
		"RPC hostname":           func(d *local20WalletDeployment) { d.RPCListen = "localhost:22556" },
		"RPC port":               func(d *local20WalletDeployment) { d.RPCListen = "127.0.0.1:022556" },
		"RPC collides":           func(d *local20WalletDeployment) { d.RPCListen = "127.0.0.1:6000" },
		"invalid address":        func(d *local20WalletDeployment) { d.ExpectedNodeAddress = "0x" + strings.Repeat("z", 40) },
	} {
		t.Run(name, func(t *testing.T) {
			d := walletDeploymentFixture()
			mutate(d)
			if err := d.validate(50120, "0.0.0.0:22558", []string{"192.168.1.34:6000", "192.168.1.9:6000"}); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
	for _, listen := range []string{"127.0.0.1:22558", "0.0.0.0:22559"} {
		d := walletDeploymentFixture()
		if err := d.validate(50120, listen, []string{d.WalletNode}); err == nil {
			t.Fatal("mismatched listener accepted")
		}
	}
	d := walletDeploymentFixture()
	if err := d.validate(50120, "0.0.0.0:22558", nil); err == nil {
		t.Fatal("unconfigured node accepted")
	}
}

func TestWalletDeploymentFileStrictAndBounded(t *testing.T) {
	raw, _ := json.Marshal(walletDeploymentFixture())
	for name, contents := range map[string][]byte{
		"valid":     raw,
		"unknown":   []byte(strings.Replace(string(raw), `"schema_version":1`, `"schema_version":1,"token":"secret"`, 1)),
		"trailing":  append(append([]byte{}, raw...), []byte(" {}")...),
		"oversized": bytes.Repeat([]byte{' '}, walletDeploymentConfigLimit+1),
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "wallet.json")
			if err := os.WriteFile(file, contents, 0600); err != nil {
				t.Fatal(err)
			}
			d, err := loadLocal20WalletDeployment(file, 50120, "0.0.0.0:22558", []string{"192.168.1.34:6000"})
			if (err == nil) != (name == "valid") {
				t.Fatalf("result %v", err)
			}
			if d != nil {
				d.close()
			}
		})
	}
	for _, size := range []int{walletDeploymentConfigLimit - 1, walletDeploymentConfigLimit, walletDeploymentConfigLimit + 1} {
		file := filepath.Join(t.TempDir(), "wallet.json")
		padded := append(append([]byte{}, raw...), bytes.Repeat([]byte{' '}, size-len(raw))...)
		if err := os.WriteFile(file, padded, 0600); err != nil {
			t.Fatal(err)
		}
		d, err := loadLocal20WalletDeployment(file, 50120, "0.0.0.0:22558", []string{"192.168.1.34:6000"})
		if (err == nil) != (size <= walletDeploymentConfigLimit) {
			t.Fatalf("config bytes=%d err=%v", size, err)
		}
		if d != nil {
			d.close()
		}
	}
}

func TestWalletDeploymentExactIPv6LoopbackAccepted(t *testing.T) {
	d := walletDeploymentFixture()
	d.NativeEndpoint = "https://[::1]:6000"
	d.RPCListen = "[::1]:22556"
	if err := d.validate(50120, "0.0.0.0:22558", []string{d.WalletNode}); err != nil {
		t.Fatal(err)
	}
	d.close()
}

func TestWalletDeploymentPublicIPCanonicalAndPrivate(t *testing.T) {
	for _, tc := range []struct {
		host  string
		valid bool
	}{
		{"10.1.2.3", true}, {"172.16.0.1", true}, {"172.31.255.254", true}, {"192.168.1.34", true}, {"127.0.0.2", true},
		{"::1", true}, {"fc00::1", true}, {"fdff::1", true},
		{"8.8.8.8", false}, {"172.15.1.2", false}, {"172.32.1.2", false}, {"fe80::1", false},
		{"::ffff:192.168.1.34", false}, {"::ffff:c0a8:122", false}, {"0:0:0:0:0:0:0:1", false},
		{"FD00::1", false}, {"fc00::1%eth0", false},
	} {
		t.Run(tc.host, func(t *testing.T) {
			d := walletDeploymentFixture()
			d.PublicOrigin = "http://" + net.JoinHostPort(tc.host, "22558")
			d.WalletNode = net.JoinHostPort(tc.host, "6000")
			err := d.validate(50120, ":22558", []string{d.WalletNode})
			if (err == nil) != tc.valid {
				t.Fatalf("host=%s valid=%v err=%v", tc.host, tc.valid, err)
			}
			if err == nil {
				d.close()
			}
		})
	}
}

func TestWalletDeploymentRequestIdentityAndPublicFields(t *testing.T) {
	d := validatedWalletDeployment(t)
	s := &server{chainID: 50120, walletDeployment: d, defaultNodes: []string{d.WalletNode}}
	for _, tc := range []struct {
		host, origin string
		want         int
	}{
		{d.publicHost, d.PublicOrigin, 200}, {d.publicHost, "", 200},
		{"127.0.0.1:22558", d.PublicOrigin, 403}, {"evil.example:22558", d.PublicOrigin, 403},
		{d.publicHost, "http://evil.example", 403}, {d.publicHost, "null", 403},
	} {
		r := httptest.NewRequest("GET", d.PublicOrigin+"/api/wallet/network", nil)
		r.Host = tc.host
		r.RemoteAddr = "192.168.1.4:54321"
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("X-Forwarded-Host", d.publicHost)
		r.Header.Set("X-Forwarded-For", "127.0.0.1")
		w := httptest.NewRecorder()
		s.handleWalletNetwork(w, r)
		if w.Code != tc.want {
			t.Fatalf("host=%s origin=%s status=%d", tc.host, tc.origin, w.Code)
		}
		if w.Code == 200 {
			var public map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &public); err != nil {
				t.Fatal(err)
			}
			if len(public) != 7 || public["rpc_url"] != d.PublicOrigin+"/rpc" || public["wallet_node"] != d.WalletNode || public["network_name"] != "FrostBit Local20" {
				t.Fatalf("unexpected public configuration %v", public)
			}
			if strings.Contains(w.Body.String(), "127.0.0.1") || strings.Contains(w.Body.String(), "token") {
				t.Fatal("internal configuration leaked")
			}
		}
	}
	for _, raw := range []string{"", d.WalletNode} {
		if node, ok := s.resolveLocal20WalletNode(d.publicHost, raw); !ok || node != d.WalletNode {
			t.Fatal("pinned wallet target not resolved")
		}
	}
	if _, ok := s.resolveLocal20WalletNode(d.publicHost, "192.168.1.9:6000"); ok {
		t.Fatal("observation node changed transaction target")
	}
}

func TestWalletDeploymentRejectsWrongTargetBeforeIO(t *testing.T) {
	d := validatedWalletDeployment(t)
	client := &http.Client{Transport: explorerRoundTripFunc(func(*http.Request) (*http.Response, error) { t.Fatal("invalid target reached node"); return nil, nil })}
	s := &server{chainID: 50120, walletDeployment: d, client: client, gateway: newNodeGateway(client, []string{d.WalletNode, "192.168.1.9:6000"}, 1)}
	for _, handler := range []http.HandlerFunc{s.handleWalletActionPrepare, s.handleWalletActionSubmit, s.handleWalletWitnessPrepare, s.handleWalletWitnessSubmit, s.handleWalletSubmitTx, s.handleWalletNonce, s.handleWalletReceipt} {
		r := httptest.NewRequest("POST", d.PublicOrigin+"/api/wallet/test", strings.NewReader(`{"node":"192.168.1.9:6000"}`))
		r.RemoteAddr = "192.168.1.4:1234"
		r.Header.Set("Origin", d.PublicOrigin)
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != 400 {
			t.Fatalf("wrong target status=%d body=%s", w.Code, w.Body.String())
		}
	}
}

func TestWalletDeploymentVerifiesLocalIdentityThroughGateway(t *testing.T) {
	d := validatedWalletDeployment(t)
	t.Setenv(config.ExplorerServiceTokenEnv, "wallet-deployment-unit-test-token")
	var calls atomic.Int32
	var address atomic.Value
	address.Store(d.ExpectedNodeAddress)
	native := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/heightquery" || r.Header.Get(config.ExplorerServiceTokenHeader) != "wallet-deployment-unit-test-token" {
			t.Error("native identity request missing service boundary")
		}
		raw, _ := proto.Marshal(&pb.HeightResponse{Address: address.Load().(string), LastAcceptedHeight: 123})
		_, _ = w.Write(raw)
	}))
	defer native.Close()
	client := &http.Client{Transport: explorerRoundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("identity validation escaped loopback")
		return nil, nil
	})}
	closeTransport, err := installLocal20WalletLoopback(client, 50120, "0.0.0.0:22558", []string{d.WalletNode}, time.Second, d)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTransport()
	tr := client.Transport.(*local20WalletLoopbackTransport)
	tr.local.DialContext = func(ctx context.Context, network, target string) (net.Conn, error) {
		if target != d.WalletNode {
			t.Errorf("unexpected target %s", target)
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", native.Listener.Addr().String())
	}
	gateway := newNodeGateway(client, []string{d.WalletNode}, 1)
	s := &server{client: client, gateway: gateway, walletDeployment: d, timeout: time.Second, serviceToken: config.ExplorerServiceToken()}
	if err := s.verifyWalletDeployment(context.Background()); err != nil {
		t.Fatal(err)
	}
	address.Store("0x" + strings.Repeat("1", 40))
	if err := s.verifyWalletDeployment(context.Background()); err == nil {
		t.Fatal("unexpected local identity accepted")
	}
	if calls.Load() != 2 || len(gateway.global) != 0 {
		t.Fatal("identity check repeated scans or leaked gateway slot")
	}
}

func TestWalletRPCBoundedFixedProxy(t *testing.T) {
	d := validatedWalletDeployment(t)
	var hits atomic.Int32
	d.rpcClient.Transport = explorerRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		if r.URL.Host != d.RPCListen || r.URL.Path != "/" || len(r.Header) != 2 || r.Header.Get(config.ExplorerServiceTokenHeader) != "" {
			t.Fatal("browser changed RPC target or forwarded credentials")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":1,"result":"0xc3c8"}`))}, nil
	})
	s := &server{walletDeployment: d}
	r := httptest.NewRequest("POST", d.PublicOrigin+"/rpc", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"eth_chainId","params":[]}`))
	r.Header.Set("Authorization", "browser-secret")
	r.Header.Set(config.ExplorerServiceTokenHeader, "browser-injected")
	w := httptest.NewRecorder()
	s.handleWalletRPC(w, r)
	if w.Code != 200 || hits.Load() != 1 {
		t.Fatalf("valid RPC rejected %d %s", w.Code, w.Body.String())
	}
	for _, count := range []int{walletRPCBatchLimit - 1, walletRPCBatchLimit} {
		body := "[" + strings.TrimSuffix(strings.Repeat(`{"jsonrpc":"2.0","id":1,"method":"eth_chainId","params":[]},`, count), ",") + "]"
		r := httptest.NewRequest("POST", d.PublicOrigin+"/rpc", strings.NewReader(body))
		w := httptest.NewRecorder()
		s.handleWalletRPC(w, r)
		if w.Code != 200 {
			t.Fatalf("batch size=%d status=%d", count, w.Code)
		}
	}
	for _, tc := range []struct {
		target, body string
		status       int
	}{
		{"/rpc?target=http://example.com", `{}`, 404}, {"/rpc/local20/evm/submit", `{}`, 404},
		{"/rpc", strings.Repeat("x", walletRPCBodyLimit+1), 413}, {"/rpc", `[]`, 400},
		{"/rpc", "[" + strings.TrimSuffix(strings.Repeat("{},", walletRPCBatchLimit+1), ",") + "]", 400},
	} {
		r := httptest.NewRequest("POST", d.PublicOrigin+tc.target, strings.NewReader(tc.body))
		w := httptest.NewRecorder()
		s.handleWalletRPC(w, r)
		if w.Code != tc.status {
			t.Fatalf("%s status=%d", tc.target, w.Code)
		}
	}
	if hits.Load() != 3 {
		t.Fatal("rejected RPC caused upstream I/O")
	}
	for _, size := range []int{walletRPCResponseLimit - 1, walletRPCResponseLimit, walletRPCResponseLimit + 1} {
		d.rpcClient.Transport = explorerRoundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(strings.Repeat("x", size)))}, nil
		})
		r := httptest.NewRequest("GET", d.PublicOrigin+"/rpc", nil)
		w := httptest.NewRecorder()
		s.handleWalletRPC(w, r)
		want := 200
		if size > walletRPCResponseLimit {
			want = 502
		}
		if w.Code != want {
			t.Fatalf("size=%d status=%d", size, w.Code)
		}
	}
}

func TestWalletRPCCancellationAndGuard(t *testing.T) {
	d := validatedWalletDeployment(t)
	var calls atomic.Int32
	d.rpcClient.Transport = explorerRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	s := &server{walletDeployment: d}
	guard := newResourceGuard(1)
	handler := s.withPublicCORS(guard, http.HandlerFunc(s.handleWalletRPC))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequest("POST", d.PublicOrigin+"/rpc", strings.NewReader(`{}`)).WithContext(ctx)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 502 || len(guard.global) != 0 {
		t.Fatalf("cancelled proxy leaked guard: status=%d slots=%d", w.Code, len(guard.global))
	}
	for _, origin := range []string{"http://evil.example", "null"} {
		r := httptest.NewRequest("OPTIONS", d.PublicOrigin+"/rpc", nil)
		r.Header.Set("Origin", origin)
		r.Header.Set("Access-Control-Request-Method", "POST")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal("foreign preflight accepted")
		}
	}
	if calls.Load() > 1 {
		t.Fatal("origin rejection called RPC")
	}
	d.rpcClient.Transport = explorerRoundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	guard.global <- struct{}{}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", d.PublicOrigin+"/rpc", nil))
	<-guard.global
	if w.Code != 503 {
		t.Fatal("RPC bypassed public concurrency guard")
	}
}

func TestWalletDeploymentPublicHTTPS51025(t *testing.T) {
	base := func() *local20WalletDeployment {
		return &local20WalletDeployment{
			SchemaVersion: 1, ChainID: 51025,
			PublicOrigin:        "https://explorer.frostbit.org",
			WalletNode:          "203.0.113.10:6000",
			NativeEndpoint:      "https://127.0.0.1:6000",
			ExpectedNodeAddress: "0x18e543e347cf217dc43efda22667e40c22e56732",
			RPCListen:           "127.0.0.1:22556",
		}
	}
	for _, tc := range []struct {
		name   string
		listen string
		mutate func(*local20WalletDeployment)
		valid  bool
	}{
		{"https default 443 loopback", "127.0.0.1:22558", func(*local20WalletDeployment) {}, true},
		{"https ipv6 loopback", "[::1]:22558", func(*local20WalletDeployment) {}, true},
		{"https explicit non-privileged port", "127.0.0.1:22558", func(d *local20WalletDeployment) { d.PublicOrigin = "https://explorer.frostbit.org:8443" }, true},
		{"http domain rejected", "127.0.0.1:22558", func(d *local20WalletDeployment) { d.PublicOrigin = "http://explorer.frostbit.org" }, false},
		{"explicit 443 rejected", "127.0.0.1:22558", func(d *local20WalletDeployment) { d.PublicOrigin = "https://explorer.frostbit.org:443" }, false},
		{"uppercase fqdn rejected", "127.0.0.1:22558", func(d *local20WalletDeployment) { d.PublicOrigin = "https://Explorer.frostbit.org" }, false},
		{"trailing dot rejected", "127.0.0.1:22558", func(d *local20WalletDeployment) { d.PublicOrigin = "https://explorer.frostbit.org." }, false},
		{"single label rejected", "127.0.0.1:22558", func(d *local20WalletDeployment) { d.PublicOrigin = "https://localhost" }, false},
		{"non-loopback listener rejected", "0.0.0.0:22558", func(*local20WalletDeployment) {}, false},
		{"non-loopback native rejected", "127.0.0.1:22558", func(d *local20WalletDeployment) { d.NativeEndpoint = "https://203.0.113.10:6000" }, false},
		{"unsupported chain rejected", "127.0.0.1:22558", func(d *local20WalletDeployment) { d.ChainID = 99999 }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := base()
			tc.mutate(d)
			err := d.validate(d.ChainID, tc.listen, []string{d.WalletNode})
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v err=%v", tc.valid, err)
			}
			if err == nil {
				d.close()
			}
		})
	}
	d := base()
	if err := d.validate(51025, "127.0.0.1:22558", []string{d.WalletNode}); err != nil {
		t.Fatal(err)
	}
	defer d.close()
	s := &server{chainID: 51025, walletDeployment: d, defaultNodes: []string{d.WalletNode}}
	r := httptest.NewRequest("GET", d.PublicOrigin+"/api/wallet/network", nil)
	r.Host = "explorer.frostbit.org"
	r.Header.Set("Origin", d.PublicOrigin)
	w := httptest.NewRecorder()
	s.handleWalletNetwork(w, r)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var pub map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &pub); err != nil {
		t.Fatal(err)
	}
	if pub["chain_id"] != float64(51025) || pub["network_name"] != "FrostBit" || pub["rpc_url"] != "https://explorer.frostbit.org/rpc" {
		t.Fatalf("unexpected 51025 network response: %v", pub)
	}
	                                                            
	forged := httptest.NewRequest("GET", d.PublicOrigin+"/api/wallet/network", nil)
	forged.Host = "127.0.0.1:22558"
	forged.Header.Set("X-Forwarded-Host", "explorer.frostbit.org")
	forged.Header.Set("X-Forwarded-Proto", "https")
	forged.Header.Set("Origin", d.PublicOrigin)
	fw := httptest.NewRecorder()
	s.handleWalletNetwork(fw, forged)
	if fw.Code != 403 {
		t.Fatalf("forged Host accepted: status=%d", fw.Code)
	}
}
