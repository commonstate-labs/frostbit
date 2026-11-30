package handlers

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dex/config"
	"dex/txpool"

	"github.com/quic-go/quic-go/http3"
)

func TestPendingStatusRouteAuthenticationAndBounds(t *testing.T) {
	t.Setenv(config.ExplorerServiceTokenEnv, "pending-status-test-token")
	hm := &HandlerManager{cfg: config.DefaultConfig()}
	mux := http.NewServeMux()
	hm.RegisterRoutes(mux)
	for _, tc := range []struct {
		name, method, path, token, body string
		want                            int
	}{
		{"no token", "GET", "/tx/pending-status?tx_id=0x123", "", "", 403},
		{"wrong token", "GET", "/tx/pending-status?tx_id=0x123", "wrong", "", 403},
		{"valid", "GET", "/tx/pending-status?tx_id=0x123", "pending-status-test-token", "", 200},
		{"missing", "GET", "/tx/pending-status", "pending-status-test-token", "", 400},
		{"duplicate", "GET", "/tx/pending-status?tx_id=a&tx_id=b", "pending-status-test-token", "", 400},
		{"extra", "GET", "/tx/pending-status?tx_id=a&owner=b", "pending-status-test-token", "", 400},
		{"overlong", "GET", "/tx/pending-status?tx_id=" + strings.Repeat("a", 129), "pending-status-test-token", "", 400},
		{"encoded separators", "GET", "/tx/pending-status?tx_id=a%2Fb", "pending-status-test-token", "", 400},
		{"body", "GET", "/tx/pending-status?tx_id=a", "pending-status-test-token", "x", 400},
		{"method", "POST", "/tx/pending-status?tx_id=a", "pending-status-test-token", "", 405},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			r.Header.Set(config.ExplorerServiceHeader, "explorer")
			r.Header.Set(config.ExplorerServiceTokenHeader, tc.token)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if tc.want == 200 {
				var s txpool.PendingTransactionStatus
				if json.Unmarshal(w.Body.Bytes(), &s) != nil || s.State != "unknown" || s.TxID != "0x123" {
					t.Fatal(w.Body.String())
				}
				if w.Body.Len() > 512 || w.Header().Get("Cache-Control") != "no-store" {
					t.Fatal("response budget/cache")
				}
			}
		})
	}
}

func TestPendingStatusHeightObservation(t *testing.T) {
	for _, mode := range []string{"stable", "changed", "first-error", "second-error"} {
		t.Run(mode, func(t *testing.T) {
			reads, inspections := 0, 0
			s := observePendingTransaction("tx", func() (uint64, error) {
				reads++
				if mode == "first-error" && reads == 1 || mode == "second-error" && reads == 2 {
					return 0, errors.New("offline")
				}
				if mode == "changed" && reads == 2 {
					return 5, nil
				}
				return 4, nil
			}, func(id string) txpool.PendingTransactionStatus {
				inspections++
				return txpool.PendingTransactionStatus{State: "waiting_previous", TxID: id, TxNonce: "3", FinalizedNonce: "0", PendingFirstGapNonce: "0"}
			})
			if mode == "stable" {
				if s.State != "waiting_previous" || s.ObservedHeight != "4" || reads != 2 || inspections != 1 {
					t.Fatalf("%+v reads=%d inspections=%d", s, reads, inspections)
				}
			} else if s.State != "unknown" || s.TxNonce != "" || s.ObservedHeight != "" {
				t.Fatalf("false snapshot %+v", s)
			}
			if mode == "first-error" && inspections != 0 {
				t.Fatal("inspection after invalid height")
			}
		})
	}
}

type pendingStatusBodyProbe struct {
	reader io.Reader
	bytes  int
}

func (b *pendingStatusBodyProbe) Read(p []byte) (int, error) {
	n, err := b.reader.Read(p)
	b.bytes += n
	return n, err
}
func (*pendingStatusBodyProbe) Close() error { return nil }

type pendingStatusBodyError struct{}

func (pendingStatusBodyError) Read([]byte) (int, error) { return 0, errors.New("stream unavailable") }

func TestPendingStatusUnknownLengthBody(t *testing.T) {
	for _, tc := range []struct {
		name           string
		reader         io.Reader
		want, consumed int
	}{
		{"empty EOF", strings.NewReader(""), 200, 0},
		{"one byte", strings.NewReader("x"), 400, 1},
		{"bounded long body", strings.NewReader(strings.Repeat("x", 1<<20)), 400, 1},
		{"read error", pendingStatusBodyError{}, 400, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &pendingStatusBodyProbe{reader: tc.reader}
			r := httptest.NewRequest(http.MethodGet, "/tx/pending-status?tx_id=test", nil)
			r.Body = body
			r.ContentLength = -1
			w := httptest.NewRecorder()
			(&HandlerManager{}).HandleTxPendingStatus(w, r)
			if w.Code != tc.want || body.bytes != tc.consumed {
				t.Fatalf("status=%d read=%d", w.Code, body.bytes)
			}
		})
	}
}

                                                                           
                                                                            
                                                                        
func TestPendingStatusHTTP3EmptyAndStreamingBodies(t *testing.T) {
	t.Setenv(config.ExplorerServiceTokenEnv, "pending-http3-service-token")
	gateConfig := config.DefaultPeerGateConfig()
	gateConfig.EnforceLoopback = true
	gateConfig.MaxInflight, gateConfig.ConsensusReserve = 2, 1
	hm := newTrafficGuardTestManager(t, gateConfig)
	hm.cfg.Server.HTTPTimeout = 200 * time.Millisecond
	mux := http.NewServeMux()
	hm.RegisterRoutes(mux)
	bounded := hm.WrapTraffic(mux, mux)
	lengths := make(chan int64, 8)
	started, finished := make(chan struct{}), make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lengths <- r.ContentLength
		if r.Header.Get("X-Test-Slow") == "1" {
			r.Body = &ingressReadSignal{ReadCloser: r.Body, started: started}
			defer close(finished)
		}
		bounded.ServeHTTP(w, r)
	})
	certificate := httptest.NewTLSServer(http.NotFoundHandler())
	tlsConfig := certificate.TLS.Clone()
	certificate.Close()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http3.Server{TLSConfig: tlsConfig, Handler: handler}
	serveDone := make(chan struct{})
	go func() { _ = server.Serve(conn); close(serveDone) }()
	t.Cleanup(func() { _ = server.Close(); _ = conn.Close(); <-serveDone })
	transport := &http3.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	t.Cleanup(func() { _ = transport.Close() })
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	endpoint := "https://" + conn.LocalAddr().String() + "/tx/pending-status?tx_id=test"
	request := func(body io.Reader) *http.Request {
		r, err := http.NewRequest(http.MethodGet, endpoint, body)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set(config.ExplorerServiceHeader, "explorer")
		r.Header.Set(config.ExplorerServiceTokenHeader, "pending-http3-service-token")
		return r
	}
	check := func(r *http.Request, want int) {
		t.Helper()
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("status=%d want=%d", resp.StatusCode, want)
		}
		if length := <-lengths; length != -1 {
			t.Fatalf("expected actual HTTP3 unknown length, got %d", length)
		}
	}
	check(request(nil), http.StatusOK)
	check(request(io.NopCloser(strings.NewReader(""))), http.StatusOK)
	check(request(io.NopCloser(strings.NewReader("x"))), http.StatusBadRequest)
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	r := request(reader)
	r.Header.Set("X-Test-Slow", "1")
	clientDone := make(chan struct{})
	go func() {
		if response, err := client.Do(r); err == nil {
			_ = response.Body.Close()
		}
		close(clientDone)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("slow request never reached empty-body check")
	}
	select {
	case <-finished:
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("slow body outlived stream deadline")
	}
	_ = writer.Close()
	<-clientDone
	if length := <-lengths; length != -1 {
		t.Fatalf("slow ContentLength=%d", length)
	}
	if len(hm.peerGate.totalInflight) != 0 || len(hm.peerGate.unverifiedInflight) != 0 {
		t.Fatal("slow body leaked admission slots")
	}
	check(request(nil), http.StatusOK)
}
