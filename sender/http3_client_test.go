package sender

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go/http3"
)

func mustSelfSignedTLSConfig(t *testing.T, nextProtos []string) *tls.Config {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		MinVersion:   tls.VersionTLS13,
		MaxVersion:   tls.VersionTLS13,
		NextProtos:   nextProtos,
	}
}

func startDualStackTestServer(t *testing.T, handler http.Handler, udpBlackhole bool) (addr string, closeUDP func()) {
	t.Helper()
	tcpLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := tcpLn.Addr().(*net.TCPAddr).Port
	udpConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: port})
	if err != nil {
		_ = tcpLn.Close()
		t.Skipf("could not bind matching udp port %d: %v", port, err)
	}

	tcpTLS := mustSelfSignedTLSConfig(t, []string{"http/1.1"})
	tcpSrv := &http.Server{Handler: handler, TLSConfig: tcpTLS}
	go func() { _ = tcpSrv.ServeTLS(tcpLn, "", "") }()
	t.Cleanup(func() { _ = tcpSrv.Close() })

	if udpBlackhole {
		                                                                                                    
		go func() {
			buf := make([]byte, 2048)
			for {
				if _, _, err := udpConn.ReadFromUDP(buf); err != nil {
					return
				}
			}
		}()
		t.Cleanup(func() { _ = udpConn.Close() })
		return tcpLn.Addr().String(), func() { _ = udpConn.Close() }
	}

	h3TLS := mustSelfSignedTLSConfig(t, []string{"h3", "h3-29", "h3-28", "h3-27"})
	h3Srv := &http3.Server{Handler: handler, TLSConfig: h3TLS}
	go func() { _ = h3Srv.Serve(udpConn) }()
	t.Cleanup(func() {
		_ = h3Srv.Close()
		_ = udpConn.Close()
	})
	return tcpLn.Addr().String(), func() { _ = h3Srv.Close(); _ = udpConn.Close() }
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func okResponse(req *http.Request, body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

func TestP2PHTTPClientRejectsRedirects(t *testing.T) {
	client := createHttp3Client(nil, "", "")
	if client.CheckRedirect == nil {
		t.Fatal("P2P HTTP client has no redirect policy")
	}
	request, err := http.NewRequest(http.MethodGet, "https://127.0.0.1/internal", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.CheckRedirect(request, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("redirect policy error = %v, want http.ErrUseLastResponse", err)
	}
}

func TestLocalIPv4UDPAddrUsesOnlyARealLocalBindAddress(t *testing.T) {
	if got := localIPv4UDPAddr("0.0.0.0:6000"); got != nil {
		t.Fatalf("wildcard local bind = %v, want OS-selected address", got)
	}
	got := localIPv4UDPAddr("192.168.1.10:6000")
	if got == nil || !got.IP.Equal(net.ParseIP("192.168.1.10")) || got.Port != 0 {
		t.Fatalf("numeric local bind = %v, want 192.168.1.10:0", got)
	}
}

func TestTCPTransportSecurityDefaultsAndIPv4Enforcement(t *testing.T) {
	tr := newP2PTCPTransport(net.ParseIP("127.0.0.1"))
	if tr.Proxy != nil {
		t.Fatal("TCP fallback transport must set Proxy: nil")
	}
	if !tr.DisableCompression {
		t.Fatal("TCP fallback transport must disable transparent gzip decompression")
	}
	if tr.ForceAttemptHTTP2 || tr.TLSNextProto == nil || len(tr.TLSNextProto) != 0 {
		t.Fatal("TCP fallback transport must lock HTTP/1.1")
	}
	if tr.TLSClientConfig == nil || tr.TLSClientConfig.MinVersion != tls.VersionTLS13 || tr.TLSClientConfig.MaxVersion != tls.VersionTLS13 {
		t.Fatalf("TCP TLS version policy invalid: %+v", tr.TLSClientConfig)
	}
	if len(tr.TLSClientConfig.NextProtos) != 1 || tr.TLSClientConfig.NextProtos[0] != "http/1.1" {
		t.Fatalf("TCP NextProtos = %v, want [http/1.1]", tr.TLSClientConfig.NextProtos)
	}
	if tr.MaxConnsPerHost != tcpMaxConnsPerHost || tr.MaxIdleConnsPerHost != tcpMaxIdleConnsPerHost || tr.MaxIdleConns != tcpMaxIdleConns {
		t.Fatalf("TCP pool caps = (%d,%d,%d), want (%d,%d,%d)", tr.MaxConnsPerHost, tr.MaxIdleConnsPerHost, tr.MaxIdleConns, tcpMaxConnsPerHost, tcpMaxIdleConnsPerHost, tcpMaxIdleConns)
	}
	if _, _, err := resolveIPv4Addr(context.Background(), "[::1]:19000"); err == nil {
		t.Fatal("expected IPv6 loopback to be rejected")
	}
	if _, _, err := resolveIPv4Addr(context.Background(), "[2a12:89c0:4:3cc::1]:19000"); err == nil {
		t.Fatal("expected public IPv6 to be rejected")
	}
	ip, port, err := resolveIPv4Addr(context.Background(), "127.0.0.1:19000")
	if err != nil || !ip.Equal(net.ParseIP("127.0.0.1")) || port != 19000 {
		t.Fatalf("resolveIPv4Addr = (%v,%d,%v)", ip, port, err)
	}
}

func TestHTTP3FallbackToTCPEndToEndOnUDPBlackhole(t *testing.T) {
	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.ProtoMajor != 1 || r.TLS == nil || r.TLS.Version != tls.VersionTLS13 {
			http.Error(w, fmt.Sprintf("unexpected proto=%s tls=%v", r.Proto, r.TLS), http.StatusBadRequest)
			return
		}
		if r.Header.Get("X-Node-Address") != "0xself" || r.Header.Get("Accept-Encoding") != "gzip" {
			http.Error(w, "missing required p2p headers", http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Encoding", "gzip")
		var gzBuf bytes.Buffer
		gz := gzip.NewWriter(&gzBuf)
		_, _ = gz.Write(body)
		_ = gz.Close()
		_, _ = w.Write(gzBuf.Bytes())
	})
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://127.0.0.1:1/forbidden", http.StatusFound)
	})

	addr, _ := startDualStackTestServer(t, mux, true)
	client := createHttp3ClientWithOptions(nil, "0xself", "127.0.0.1:0", http3ClientOptions{
		quicDialTimeout: 150 * time.Millisecond,
		fallbackTTL:     time.Minute,
	})
	t.Cleanup(client.CloseIdleConnections)

	payload := []byte("signed-accepted-frontier-payload")
	req1, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://"+addr+"/echo", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	resp1, err := client.Do(req1)
	if err != nil {
		t.Fatalf("first request on UDP blackhole failed: %v", err)
	}
	defer resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK || resp1.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("unexpected response status=%d encoding=%q", resp1.StatusCode, resp1.Header.Get("Content-Encoding"))
	}
	rawCompressed, err := io.ReadAll(resp1.Body)
	if err != nil {
		t.Fatal(err)
	}
	                                                                                          
	gzr, err := gzip.NewReader(bytes.NewReader(rawCompressed))
	if err != nil {
		t.Fatalf("expected raw gzip response (no transparent decompression): %v", err)
	}
	decoded, err := io.ReadAll(gzr)
	_ = gzr.Close()
	if err != nil || !bytes.Equal(decoded, payload) {
		t.Fatalf("decoded=%q err=%v, want %q", decoded, err, payload)
	}

	                                                                                                     
	start := time.Now()
	req2, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://"+addr+"/echo", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatalf("second cached TCP request failed: %v", err)
	}
	_ = resp2.Body.Close()
	if elapsed := time.Since(start); elapsed >= 120*time.Millisecond {
		t.Fatalf("cached TCP request took %v, expected immediate bypass of 150ms QUIC dial", elapsed)
	}

	                                                           
	req3, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://"+addr+"/redirect", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp3, err := client.Do(req3)
	if err != nil {
		t.Fatalf("redirect probe failed: %v", err)
	}
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusFound {
		t.Fatalf("redirect status=%d, want 302 without following", resp3.StatusCode)
	}
	if hits.Load() != 2 {
		t.Fatalf("echo hits=%d, want 2", hits.Load())
	}
}

func TestHTTP3PreferredWhenUDPIsHealthy(t *testing.T) {
	var tcpHits, h3Hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 3 {
			h3Hits.Add(1)
		} else {
			tcpHits.Add(1)
		}
		_, _ = w.Write([]byte("ok"))
	})
	addr, _ := startDualStackTestServer(t, mux, false)
	client := createHttp3ClientWithOptions(nil, "0xself", "127.0.0.1:0", http3ClientOptions{
		quicDialTimeout: 2 * time.Second,
	})
	t.Cleanup(client.CloseIdleConnections)

	for i := 0; i < 3; i++ {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://"+addr+"/ok", bytes.NewReader([]byte("hi")))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("healthy HTTP/3 request %d failed: %v", i, err)
		}
		_ = resp.Body.Close()
	}
	if h3Hits.Load() != 3 || tcpHits.Load() != 0 {
		t.Fatalf("h3Hits=%d tcpHits=%d, want 3/0", h3Hits.Load(), tcpHits.Load())
	}
	rt := client.Transport.(*headerRoundTripper).rt.(*fallbackRoundTripper)
	if rt.table.len() != 0 {
		t.Fatalf("fallback table len=%d, want 0 for healthy HTTP/3", rt.table.len())
	}
}

func TestFallbackNeverDoubleSendsOnPostDialErrorsOrUnresettableBodyOrParentCancel(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	t.Run("post-dial timeout or HTTP status never falls back to TCP", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			h3   roundTripFunc
		}{
			{"post-dial timeout", func(req *http.Request) (*http.Response, error) {
				return nil, errors.New("stream read timeout after handshake")
			}},
			{"http 403", func(req *http.Request) (*http.Response, error) {
				resp := okResponse(req, "forbidden")
				resp.StatusCode = http.StatusForbidden
				return resp, nil
			}},
			{"http 429", func(req *http.Request) (*http.Response, error) {
				resp := okResponse(req, "rate limited")
				resp.StatusCode = http.StatusTooManyRequests
				return resp, nil
			}},
			{"http 500", func(req *http.Request) (*http.Response, error) {
				resp := okResponse(req, "server err")
				resp.StatusCode = http.StatusInternalServerError
				return resp, nil
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var tcpCalls atomic.Int32
				client := createHttp3ClientWithOptions(nil, "0xself", "", http3ClientOptions{
					now:         func() time.Time { return now },
					h3Transport: tc.h3,
					tcpTransport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						tcpCalls.Add(1)
						return okResponse(req, "tcp"), nil
					}),
				})
				req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://10.0.0.1:19000/pullquery", bytes.NewReader([]byte("x")))
				resp, _ := client.Do(req)
				if resp != nil {
					_ = resp.Body.Close()
				}
				if tcpCalls.Load() != 0 {
					t.Fatalf("expected 0 TCP fallback calls, got %d", tcpCalls.Load())
				}
				rt := client.Transport.(*headerRoundTripper).rt.(*fallbackRoundTripper)
				if rt.table.len() != 0 {
					t.Fatalf("post-dial failure must not pollute fallback table: len=%d", rt.table.len())
				}
			})
		}
	})

	t.Run("unresettable body never retries over TCP", func(t *testing.T) {
		var tcpCalls atomic.Int32
		client := createHttp3ClientWithOptions(nil, "0xself", "", http3ClientOptions{
			now: func() time.Time { return now },
			h3Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return nil, &quicDialError{err: context.DeadlineExceeded, at: now}
			}),
			tcpTransport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				tcpCalls.Add(1)
				return okResponse(req, "tcp"), nil
			}),
		})
		                                                                                    
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://10.0.0.2:19000/tx", io.NopCloser(strings.NewReader("once")))
		if req.GetBody != nil {
			t.Fatal("expected nil GetBody")
		}
		if _, err := client.Do(req); err == nil {
			t.Fatal("expected error for unresettable body")
		}
		if tcpCalls.Load() != 0 {
			t.Fatalf("expected 0 TCP calls for unresettable body, got %d", tcpCalls.Load())
		}
	})

	t.Run("parent ctx canceled aborts without TCP or table pollution", func(t *testing.T) {
		var tcpCalls atomic.Int32
		ctx, cancel := context.WithCancel(context.Background())
		client := createHttp3ClientWithOptions(nil, "0xself", "", http3ClientOptions{
			now: func() time.Time { return now },
			h3Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				cancel()
				return nil, &quicDialError{err: context.Canceled, at: now}
			}),
			tcpTransport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				tcpCalls.Add(1)
				return okResponse(req, "tcp"), nil
			}),
		})
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://10.0.0.3:19000/pullquery", bytes.NewReader([]byte("x")))
		if _, err := client.Do(req); !errors.Is(err, context.Canceled) {
			t.Fatalf("err=%v, want context.Canceled", err)
		}
		if tcpCalls.Load() != 0 {
			t.Fatalf("canceled ctx must not dial TCP: calls=%d", tcpCalls.Load())
		}
		rt := client.Transport.(*headerRoundTripper).rt.(*fallbackRoundTripper)
		if rt.table.len() != 0 {
			t.Fatalf("canceled ctx must not pollute fallback table: len=%d", rt.table.len())
		}
	})
}

func TestFallbackTTLSingleFlightProbeAndRecovery(t *testing.T) {
	var mu sync.Mutex
	curNow := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return curNow
	}
	advance := func(d time.Duration) {
		mu.Lock()
		curNow = curNow.Add(d)
		mu.Unlock()
	}

	var h3Calls, tcpCalls atomic.Int32
	var h3Fail atomic.Bool
	h3Fail.Store(true)
	probeStarted := make(chan struct{}, 1)
	releaseProbe := make(chan struct{})
	var blockProbe atomic.Bool

	client := createHttp3ClientWithOptions(nil, "0xself", "", http3ClientOptions{
		fallbackTTL: 5 * time.Minute,
		now:         nowFn,
		h3Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			h3Calls.Add(1)
			if blockProbe.Load() {
				select {
				case probeStarted <- struct{}{}:
				default:
				}
				select {
				case <-releaseProbe:
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
			}
			if h3Fail.Load() {
				return nil, &quicDialError{err: context.DeadlineExceeded, at: nowFn()}
			}
			return okResponse(req, "h3"), nil
		}),
		tcpTransport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			tcpCalls.Add(1)
			return okResponse(req, "tcp"), nil
		}),
	})

	doReq := func(ctx context.Context) (string, error) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://203.0.113.79:19000/acceptedfrontier", bytes.NewReader([]byte("q")))
		resp, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b), nil
	}

	                                                                             
	if body, err := doReq(context.Background()); err != nil || body != "tcp" {
		t.Fatalf("initial fallback=(%q,%v), want (tcp,nil)", body, err)
	}
	if h3Calls.Load() != 1 || tcpCalls.Load() != 1 {
		t.Fatalf("after initial fallback h3=%d tcp=%d", h3Calls.Load(), tcpCalls.Load())
	}

	                                                                                              
	advance(6 * time.Minute)
	blockProbe.Store(true)
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := doReq(context.Background()); err != nil {
				errs <- err
			}
		}()
	}
	<-probeStarted
	time.Sleep(20 * time.Millisecond)
	close(releaseProbe)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent probe request failed: %v", err)
	}
	if h3Calls.Load() != 2 {
		t.Fatalf("expected exactly 1 single-flight probe (total h3=2), got %d", h3Calls.Load())
	}
	if tcpCalls.Load() != 33 {
		t.Fatalf("expected 31 direct TCP + 1 probe fallback TCP (total tcp=33), got %d", tcpCalls.Load())
	}

	                                                                                      
	advance(6 * time.Minute)
	releaseProbe = make(chan struct{})
	cancelCtx, cancel := context.WithCancel(context.Background())
	go func() {
		<-probeStarted
		cancel()
	}()
	if _, err := doReq(cancelCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled probe err=%v, want context.Canceled", err)
	}

	                                                                                                            
	blockProbe.Store(false)
	h3Fail.Store(false)
	if body, err := doReq(context.Background()); err != nil || body != "h3" {
		t.Fatalf("recovery probe=(%q,%v), want (h3,nil)", body, err)
	}
	rt := client.Transport.(*headerRoundTripper).rt.(*fallbackRoundTripper)
	if rt.table.len() != 0 {
		t.Fatalf("expected table cleared after recovery, len=%d", rt.table.len())
	}
}

func TestStaleOrphanedDialErrorRetriesOnceAndAvoidsFalseFallback(t *testing.T) {
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	var calls, tcpCalls atomic.Int32
	client := createHttp3ClientWithOptions(nil, "0xself", "", http3ClientOptions{
		now: func() time.Time { return base },
		h3Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if calls.Add(1) == 1 {
				                                                                         
				return nil, &quicDialError{err: context.DeadlineExceeded, at: base.Add(-time.Second)}
			}
			body, _ := io.ReadAll(req.Body)
			return okResponse(req, "h3:"+string(body)), nil
		}),
		tcpTransport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			tcpCalls.Add(1)
			return okResponse(req, "tcp"), nil
		}),
	})
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://10.0.0.9:19000/pullquery", bytes.NewReader([]byte("fresh")))
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("stale dialErr retry failed: %v", err)
	}
	defer resp.Body.Close()
	got, _ := io.ReadAll(resp.Body)
	if string(got) != "h3:fresh" || calls.Load() != 2 || tcpCalls.Load() != 0 {
		t.Fatalf("got=%q h3=%d tcp=%d, want (h3:fresh, 2, 0)", got, calls.Load(), tcpCalls.Load())
	}
	rt := client.Transport.(*headerRoundTripper).rt.(*fallbackRoundTripper)
	if rt.table.len() != 0 {
		t.Fatalf("stale dialErr must not trigger TCP fallback: len=%d", rt.table.len())
	}
}

func TestPeerFallbackTableBoundedAgainstOOMAndEvictsExpiredFirst(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	tbl := newPeerFallbackTable(1024, 5*time.Minute, func() time.Time { return now })

	                                                                                               
	for i := 0; i < 100; i++ {
		tbl.markTCP(fmt.Sprintf("198.51.100.%d:19000", i))
	}
	now = now.Add(6 * time.Minute)
	for i := 0; i < 1400; i++ {
		tbl.markTCP(fmt.Sprintf("203.0.%d.%d:19000", i/250, i%250))
	}
	if tbl.len() > 1024 {
		t.Fatalf("fallback table exceeded bound: len=%d > 1024", tbl.len())
	}
	for i := 0; i < 100; i++ {
		if route := tbl.decide(fmt.Sprintf("198.51.100.%d:19000", i)); route != routeQUIC {
			t.Fatalf("expired entry %d should have been evicted first, got route=%v", i, route)
		}
	}
}

func TestTCPFallbackUnavailableErrorIntegratesWithPeerHealth(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	client := createHttp3ClientWithOptions(nil, "0xself", "", http3ClientOptions{
		now: func() time.Time { return now },
		h3Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return nil, &quicDialError{err: context.DeadlineExceeded, at: now}
		}),
		tcpTransport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return nil, errors.New("dial tcp4 203.0.113.79:19000: connect: connection refused")
		}),
	})
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://203.0.113.79:19000/pullquery", bytes.NewReader([]byte("x")))
	_, err := client.Do(req)
	if !isPeerUnavailableSendError(err) {
		t.Fatalf("expected TCP unreachable error to feed peerHealthTracker, got %v", err)
	}
}
