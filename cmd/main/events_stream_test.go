package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dex/config"

	"github.com/gorilla/websocket"
)

const eventsStreamTestToken = "events-stream-test-secret"

func newEventsStreamTestServer(t *testing.T, hub *eventsHub) (*httptest.Server, string) {
	t.Helper()
	t.Setenv(config.ExplorerServiceTokenEnv, eventsStreamTestToken)
	server := httptest.NewServer(http.HandlerFunc(hub.handleWS))
	t.Cleanup(func() {
		hub.closeAll()
		server.Close()
	})
	return server, "ws" + strings.TrimPrefix(server.URL, "http")
}

func eventsStreamAuthHeader() http.Header {
	header := make(http.Header)
	header.Set(config.ExplorerServiceHeader, "explorer")
	header.Set(config.ExplorerServiceTokenHeader, eventsStreamTestToken)
	return header
}

func eventsClientCounts(hub *eventsHub) (active, reserved int) {
	hub.mu.RLock()
	defer hub.mu.RUnlock()
	return len(hub.clients), hub.reserved
}

func waitForEventsClientCount(t *testing.T, hub *eventsHub, want int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		active, _ := eventsClientCounts(hub)
		if active == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for events client count=%d, got %d", want, active)
		}
		time.Sleep(time.Millisecond)
	}
}

func dialEventsStream(t *testing.T, wsURL string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, eventsStreamAuthHeader())
	if err != nil {
		t.Fatalf("dial events stream: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func readEventsStreamMsg(t *testing.T, conn *websocket.Conn) eventsStreamMsg {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	_, payload, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read events stream message: %v", err)
	}
	var msg eventsStreamMsg
	if err := json.Unmarshal(payload, &msg); err != nil {
		t.Fatalf("unmarshal events stream message: %v", err)
	}
	return msg
}

func TestEventsStreamRejectsMissingExplorerToken(t *testing.T) {
	hub := newEventsHub()
	_, wsURL := newEventsStreamTestServer(t, hub)

	conn, response, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if conn != nil {
		_ = conn.Close()
		t.Fatal("unauthenticated websocket connection unexpectedly succeeded")
	}
	if err == nil {
		t.Fatal("unauthenticated websocket dial unexpectedly returned no error")
	}
	if response == nil || response.StatusCode != http.StatusForbidden {
		if response == nil {
			t.Fatal("unauthenticated websocket response is nil")
		}
		t.Fatalf("unauthenticated websocket status=%d, want %d", response.StatusCode, http.StatusForbidden)
	}
	_ = response.Body.Close()
	if active, reserved := eventsClientCounts(hub); active != 0 || reserved != 0 {
		t.Fatalf("unauthenticated request changed hub counts: active=%d reserved=%d", active, reserved)
	}
}

func TestEventsStreamMultiClientBroadcast(t *testing.T) {
	hub := newEventsHub()
	_, wsURL := newEventsStreamTestServer(t, hub)

	conns := []*websocket.Conn{
		dialEventsStream(t, wsURL),
		dialEventsStream(t, wsURL),
		dialEventsStream(t, wsURL),
	}
	waitForEventsClientCount(t, hub, len(conns))

	want := eventsStreamMsg{Type: "block_finalized", Height: 42, BlockID: "blk-42", TxCount: 3}
	hub.broadcast(want)

	for i, conn := range conns {
		got := readEventsStreamMsg(t, conn)
		if got.Type != want.Type || got.Height != want.Height || got.BlockID != want.BlockID || got.TxCount != want.TxCount {
			t.Fatalf("client[%d] got %+v, want %+v", i, got, want)
		}
	}
}

func TestEventsStreamEnforcesMaxClientsWithoutEvictingExisting(t *testing.T) {
	hub := newEventsHub()
	hub.maxClients = 2
	_, wsURL := newEventsStreamTestServer(t, hub)

	first := dialEventsStream(t, wsURL)
	second := dialEventsStream(t, wsURL)
	waitForEventsClientCount(t, hub, 2)

	third, resp, err := websocket.DefaultDialer.Dial(wsURL, eventsStreamAuthHeader())
	if third != nil {
		_ = third.Close()
		t.Fatal("over-capacity websocket connection unexpectedly succeeded")
	}
	if err == nil || resp == nil {
		t.Fatalf("over-capacity dial err=%v resp=%v, want 503 response", err, resp)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("over-capacity status=%d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("over-capacity Cache-Control=%q, want no-store", got)
	}
	if active, reserved := eventsClientCounts(hub); active != 2 || reserved != 0 {
		t.Fatalf("hub counts after rejection: active=%d reserved=%d, want active=2 reserved=0", active, reserved)
	}

	want := eventsStreamMsg{Type: "block_finalized", Height: 99, BlockID: "blk-99"}
	hub.broadcast(want)
	for i, conn := range []*websocket.Conn{first, second} {
		got := readEventsStreamMsg(t, conn)
		if got.Height != want.Height || got.BlockID != want.BlockID {
			t.Fatalf("existing client[%d] got %+v, want %+v", i, got, want)
		}
	}
}

func TestEventsStreamSingleDisconnectKeepsOthers(t *testing.T) {
	hub := newEventsHub()
	_, wsURL := newEventsStreamTestServer(t, hub)

	first := dialEventsStream(t, wsURL)
	second := dialEventsStream(t, wsURL)
	waitForEventsClientCount(t, hub, 2)

	_ = first.Close()
	waitForEventsClientCount(t, hub, 1)

	want := eventsStreamMsg{Type: "sync_complete", Count: 5}
	hub.broadcast(want)
	got := readEventsStreamMsg(t, second)
	if got.Type != want.Type || got.Count != want.Count {
		t.Fatalf("remaining client got %+v, want %+v", got, want)
	}
}

func TestEventsStreamFailedUpgradeKeepsExistingAndReleasesSlot(t *testing.T) {
	hub := newEventsHub()
	hub.maxClients = 2
	server, wsURL := newEventsStreamTestServer(t, hub)

	first := dialEventsStream(t, wsURL)
	waitForEventsClientCount(t, hub, 1)

	req, err := http.NewRequest(http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatalf("build failed-upgrade request: %v", err)
	}
	for key, values := range eventsStreamAuthHeader() {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("send failed-upgrade request: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("failed-upgrade status=%d, want %d", resp.StatusCode, http.StatusBadRequest)
	}
	if active, reserved := eventsClientCounts(hub); active != 1 || reserved != 0 {
		t.Fatalf("hub counts after failed upgrade: active=%d reserved=%d, want active=1 reserved=0", active, reserved)
	}

	                                                                        
	second := dialEventsStream(t, wsURL)
	waitForEventsClientCount(t, hub, 2)
	hub.broadcast(eventsStreamMsg{Type: "block_finalized", Height: 7})
	for i, conn := range []*websocket.Conn{first, second} {
		if got := readEventsStreamMsg(t, conn); got.Height != 7 {
			t.Fatalf("client[%d] got height=%d, want 7", i, got.Height)
		}
	}
}

func TestEventsStreamCloseAllRejectsLaterConnections(t *testing.T) {
	hub := newEventsHub()
	_, wsURL := newEventsStreamTestServer(t, hub)

	first := dialEventsStream(t, wsURL)
	second := dialEventsStream(t, wsURL)
	waitForEventsClientCount(t, hub, 2)

	hub.closeAll()
	if active, reserved := eventsClientCounts(hub); active != 0 || reserved != 0 {
		t.Fatalf("closeAll left hub counts active=%d reserved=%d", active, reserved)
	}
	for i, conn := range []*websocket.Conn{first, second} {
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		if _, _, err := conn.ReadMessage(); err == nil {
			t.Fatalf("closeAll left client[%d] open", i)
		}
	}

	later, resp, err := websocket.DefaultDialer.Dial(wsURL, eventsStreamAuthHeader())
	if later != nil {
		_ = later.Close()
		t.Fatal("events stream accepted a connection after closeAll")
	}
	if err == nil || resp == nil {
		t.Fatalf("post-closeAll dial err=%v resp=%v, want 503 response", err, resp)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("post-closeAll status=%d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
	if active, reserved := eventsClientCounts(hub); active != 0 || reserved != 0 {
		t.Fatalf("post-closeAll hub counts active=%d reserved=%d", active, reserved)
	}
}
