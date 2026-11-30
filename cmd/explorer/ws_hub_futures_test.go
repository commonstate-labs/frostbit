package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dex/cmd/explorer/indexdb"
	"dex/cmd/explorer/syncer"
	"dex/future"
	"dex/keys"
	"dex/pb"

	"google.golang.org/protobuf/proto"
)

func TestFetchFuturesDataExposesUpstreamFailures(t *testing.T) {
	hub := &wsHub{srv: &server{allowedNodes: map[string]struct{}{}}}
	params, err := json.Marshal(futuresSubParams{Node: "blocked.example:443", Pair: "BTC_ARB.USDT"})
	if err != nil {
		t.Fatal(err)
	}

	raw := hub.fetchFuturesData(context.Background(), params)
	if len(raw) == 0 {
		t.Fatal("expected a futures payload with explicit upstream errors")
	}

	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	for _, source := range []string{"market", "orderbook", "trades"} {
		var failure map[string]string
		if err := json.Unmarshal(payload[source], &failure); err != nil {
			t.Fatal(err)
		}
		message := failure["error"]
		if !strings.Contains(message, source) || !strings.Contains(message, "upstream request failed") {
			t.Fatalf("%s error = %q, want an explicit source-specific upstream error", source, message)
		}
	}
	assertFuturesContext(t, payload, "blocked.example:443", "BTC_ARB.USDT")
}

func TestFetchFuturesDataRejectsInvalidUpstreamJSON(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/future/market", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not-json"))
	})
	mux.HandleFunc("/future/orderbook", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"bids":[],"asks":[]}`))
	})
	mux.HandleFunc("/future/trades", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	node := httptest.NewTLSServer(mux)
	t.Cleanup(node.Close)
	address := strings.TrimPrefix(node.URL, "https://")
	hub := &wsHub{srv: &server{
		client:       node.Client(),
		allowedNodes: map[string]struct{}{address: {}},
	}}
	params, err := json.Marshal(futuresSubParams{Node: address, Pair: "BTC_ARB.USDT"})
	if err != nil {
		t.Fatal(err)
	}

	raw := hub.fetchFuturesData(context.Background(), params)
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	var marketError map[string]string
	if err := json.Unmarshal(payload["market"], &marketError); err != nil {
		t.Fatalf("decode market error: %v", err)
	}
	if !strings.Contains(marketError["error"], "market upstream request failed") {
		t.Fatalf("market error = %q, want invalid JSON exposed as an upstream failure", marketError["error"])
	}
	if string(payload["orderbook"]) != `{"bids":[],"asks":[]}` {
		t.Fatalf("orderbook payload = %s, want valid payload preserved", payload["orderbook"])
	}
	if string(payload["trades"]) != `[]` {
		t.Fatalf("trades payload = %s, want valid payload preserved", payload["trades"])
	}
	assertFuturesContext(t, payload, address, "BTC_ARB.USDT")
}

func assertFuturesContext(t *testing.T, payload map[string]json.RawMessage, node, pair string) {
	t.Helper()
	for key, want := range map[string]string{"node": node, "pair": pair} {
		var got string
		if err := json.Unmarshal(payload[key], &got); err != nil || got != want {
			t.Fatalf("futures context %s = %q, err=%v; want %q", key, got, err, want)
		}
	}
}

func TestFuturesBroadcastSharesFetchAndCanRefreshUnchangedSnapshot(t *testing.T) {
	for _, clientCount := range []int{1, 19, 100} {
		t.Run(strconv.Itoa(clientCount), func(t *testing.T) {
			var requests atomic.Int32
			node := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.URL.Query().Get("pair") != "FB_ETH.USDT" {
					t.Errorf("upstream pair = %q", r.URL.Query().Get("pair"))
				}
				_, _ = w.Write([]byte(`{"pair":"FB_ETH.USDT","mark_price":"123"}`))
			}))
			t.Cleanup(node.Close)
			address := strings.TrimPrefix(node.URL, "https://")
			params, err := json.Marshal(futuresSubParams{Node: address, Pair: "FB_ETH.USDT"})
			if err != nil {
				t.Fatal(err)
			}
			key := subKey{"futures", string(params)}
			hub := &wsHub{
				srv:     &server{client: node.Client(), allowedNodes: map[string]struct{}{address: {}}},
				clients: make(map[*wsClient]struct{}), subRefs: map[subKey]int{key: clientCount},
			}
			clients := make([]*wsClient, clientCount)
			for i := range clients {
				clients[i] = &wsClient{subs: map[string]json.RawMessage{"futures": params}, send: make(chan wsOutboundMessage, 1)}
				hub.clients[clients[i]] = struct{}{}
				t.Cleanup(clients[i].closeOutbound)
			}
			hub.broadcastTopic("futures")
			if got := requests.Load(); got != 3 {
				t.Fatalf("%d clients made %d upstream requests, want 3", clientCount, got)
			}
			for _, client := range clients {
				select {
				case message := <-client.send:
					message.release()
					var push struct {
						Data map[string]json.RawMessage `json:"data"`
					}
					if err := json.Unmarshal(message.data, &push); err != nil {
						t.Fatal(err)
					}
					assertFuturesContext(t, push.Data, address, "FB_ETH.USDT")
				default:
					t.Fatal("missing initial snapshot")
				}
			}
			hub.broadcastTopic("futures")
			for _, client := range clients {
				if len(client.send) != 0 {
					t.Fatal("unchanged snapshot was not deduplicated")
				}
			}
			                                                                    
			delete(clients[0].lastHash, "futures")
			hub.broadcastTopic("futures")
			if got := requests.Load(); got != 9 || len(hub.subRefs) != 1 {
				t.Fatalf("three broadcasts: requests=%d, groups=%d; want 9 and 1", got, len(hub.subRefs))
			}
			for i, client := range clients {
				want := 0
				if i == 0 {
					want = 1
				}
				if len(client.send) != want {
					t.Fatalf("client %d queued %d messages, want %d", i, len(client.send), want)
				}
			}
		})
	}
}

func TestFetchClosedPositionsUsesLocalReadModelCursorAndRequestID(t *testing.T) {
	idb, err := indexdb.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idb.Close() })
	for key, value := range map[string]string{
		indexdb.KeyReadModelSchemaVersion: strconv.FormatUint(uint64(pb.BlockReadModelSchemaVersion), 10),
		indexdb.KeyReadModelBaseHeight:    "1",
		indexdb.KeyReadModelTipHeight:     "12",
	} {
		if err := idb.Set(key, value); err != nil {
			t.Fatal(err)
		}
	}
	for _, state := range []*pb.FuturePositionState{
		{PositionId: "newer", Owner: "alice", Pair: "FB_ETH.USDT", Side: int32(future.Long), Status: int32(future.StatusClosed), CloseHeight: 12},
		{PositionId: "older", Owner: "alice", Pair: "FB_ETH.USDT", Side: int32(future.Long), Status: int32(future.StatusClosed), CloseHeight: 11},
	} {
		raw, err := proto.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if err := idb.Set(keys.KeyFuturePositionHistory(state.PositionId), string(raw)); err != nil {
			t.Fatal(err)
		}
		if err := idb.Set(keys.KeyFuturePositionHistoryOwnerIndex(state.Owner, state.Status, state.CloseHeight, state.PositionId), state.PositionId); err != nil {
			t.Fatal(err)
		}
	}

	historySyncer := syncer.New(idb, "https://observer.example", time.Second, 51025)
	hub := &wsHub{srv: &server{indexDB: idb, syncer: historySyncer, allowedNodes: map[string]struct{}{}}}
	firstParams := json.RawMessage(`{"address":"alice","status":"closed","limit":"1","request_id":"page-1","node":"unreachable.invalid"}`)
	first := hub.fetchTopicData("my_closed_positions", firstParams)
	var firstPage struct {
		RequestID   string                        `json:"request_id"`
		Positions   []explorerFuturePositionEntry `json:"positions"`
		HasMore     bool                          `json:"has_more"`
		NextCursor  string                        `json:"next_cursor"`
		HistorySync syncer.HistorySyncStatus      `json:"history_sync"`
	}
	if err := json.Unmarshal(first.data, &firstPage); err != nil {
		t.Fatalf("decode first WebSocket page: %v; payload=%s", err, first.data)
	}
	if firstPage.RequestID != "page-1" || len(firstPage.Positions) != 1 || firstPage.Positions[0].PositionID != "newer" || !firstPage.HasMore || firstPage.NextCursor == "" {
		t.Fatalf("unexpected first WebSocket page: %+v", firstPage)
	}
	if !firstPage.HistorySync.Enabled || firstPage.HistorySync.State != "pending" {
		t.Fatalf("closed history omitted its current synchronization state: %+v", firstPage.HistorySync)
	}

	secondParams, err := json.Marshal(map[string]string{
		"owner":      "alice",
		"status":     "closed",
		"cursor":     firstPage.NextCursor,
		"limit":      "1",
		"request_id": "page-2",
	})
	if err != nil {
		t.Fatal(err)
	}
	second := hub.fetchTopicData("my_closed_positions", secondParams)
	var secondPage struct {
		RequestID string                        `json:"request_id"`
		Positions []explorerFuturePositionEntry `json:"positions"`
		HasMore   bool                          `json:"has_more"`
	}
	if err := json.Unmarshal(second.data, &secondPage); err != nil {
		t.Fatalf("decode second WebSocket page: %v; payload=%s", err, second.data)
	}
	if secondPage.RequestID != "page-2" || len(secondPage.Positions) != 1 || secondPage.Positions[0].PositionID != "older" || secondPage.HasMore {
		t.Fatalf("unexpected second WebSocket page: %+v", secondPage)
	}
	if !isAllowedWSTopic("my_closed_positions") {
		t.Fatal("closed-position WebSocket topic is not admitted")
	}

	bounded := hub.fetchTopicData("my_closed_positions", []byte(`{"address":"alice","limit":"500","request_id":"bounded"}`))
	var boundedPage struct {
		Limit int `json:"limit"`
	}
	if err := json.Unmarshal(bounded.data, &boundedPage); err != nil {
		t.Fatalf("decode bounded WebSocket page: %v; payload=%s", err, bounded.data)
	}
	if boundedPage.Limit != wsClosedPositionsPageLimit {
		t.Fatalf("WebSocket page limit = %d, want %d", boundedPage.Limit, wsClosedPositionsPageLimit)
	}

}

func TestFetchClosedPositionsPushesReadModelErrorsWithRequestID(t *testing.T) {
	idb, err := indexdb.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idb.Close() })

	historySyncer := syncer.New(idb, "https://observer.example", time.Second, 51025)
	hub := &wsHub{srv: &server{indexDB: idb, syncer: historySyncer}}
	payload := hub.fetchTopicData("my_closed_positions", []byte(`{"address":"alice","request_id":"initial"}`))
	var response struct {
		RequestID   string                   `json:"request_id"`
		Code        string                   `json:"code"`
		Error       string                   `json:"error"`
		HistorySync syncer.HistorySyncStatus `json:"history_sync"`
	}
	if err := json.Unmarshal(payload.data, &response); err != nil {
		t.Fatalf("decode WebSocket error: %v; payload=%s", err, payload.data)
	}
	if response.RequestID != "initial" || response.Code != "READ_MODEL_UNAVAILABLE" || response.Error == "" {
		t.Fatalf("unexpected WebSocket error payload: %+v", response)
	}
	if !response.HistorySync.Enabled || response.HistorySync.State != "pending" {
		t.Fatalf("index initialization error omitted synchronization status: %+v", response.HistorySync)
	}

	missingOwner := hub.fetchTopicData("my_closed_positions", []byte(`{"request_id":"missing-owner"}`))
	if err := json.Unmarshal(missingOwner.data, &response); err != nil {
		t.Fatalf("decode missing-owner error: %v; payload=%s", err, missingOwner.data)
	}
	if response.RequestID != "missing-owner" || response.Code != "INVALID_PARAMS" || response.Error == "" {
		t.Fatalf("unexpected missing-owner payload: %+v", response)
	}
	if !response.HistorySync.Enabled {
		t.Fatal("invalid request omitted synchronization status")
	}
}

func TestFetchOpenPositionsPreservesEmptyResultAndRequestID(t *testing.T) {
	requests := 0
	node := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/future/positions" || r.URL.Query().Get("owner") != "alice" || r.URL.Query().Get("status") != "OPEN" || r.URL.Query().Get("limit") != "500" {
			t.Errorf("unexpected positions query: %s", r.URL)
		}
		if r.URL.Query().Get("request_id") != "" {
			t.Error("browser request ID must not be forwarded to the node")
		}
		_, _ = w.Write([]byte(`{"positions":[],"total":0,"offset":0,"limit":500}`))
	}))
	t.Cleanup(node.Close)
	address := strings.TrimPrefix(node.URL, "https://")
	hub := &wsHub{srv: &server{client: node.Client(), defaultNodes: []string{address}, allowedNodes: map[string]struct{}{address: {}}}}
	for _, id := range []string{"initial", "refresh"} {
		params, _ := json.Marshal(map[string]string{"address": "alice", "request_id": id, "limit": "9999"})
		payload := hub.fetchTopicData("my_positions", params)
		var response struct {
			RequestID string            `json:"request_id"`
			Positions []json.RawMessage `json:"positions"`
			Error     string            `json:"error"`
			Total     int               `json:"total"`
		}
		if err := json.Unmarshal(payload.data, &response); err != nil {
			t.Fatal(err)
		}
		if response.RequestID != id || response.Positions == nil || len(response.Positions) != 0 || response.Error != "" || response.Total != 0 {
			t.Fatalf("unexpected current positions payload: %s", payload.data)
		}
	}
	if requests != 2 {
		t.Fatalf("explicit refresh made %d node queries, want 2", requests)
	}
}

func TestFetchOpenPositionsAlwaysPushesCorrelatedFailure(t *testing.T) {
	for _, tc := range []struct {
		name, body, encoding, code string
		status                     int
	}{
		{name: "http failure", status: http.StatusServiceUnavailable, body: "temporarily unavailable", code: "NODE_REQUEST_FAILED"},
		{name: "invalid JSON", body: "not-json", code: "INVALID_NODE_RESPONSE"},
		{name: "null object", body: "null", code: "INVALID_NODE_RESPONSE"},
		{name: "array object", body: "[]", code: "INVALID_NODE_RESPONSE"},
		{name: "missing positions", body: "{}", code: "INVALID_NODE_RESPONSE"},
		{name: "null positions", body: `{"positions":null}`, code: "INVALID_NODE_RESPONSE"},
		{name: "invalid positions", body: `{"positions":{}}`, code: "INVALID_NODE_RESPONSE"},
		{name: "node business error", body: `{"error":"position lookup failed"}`, code: "NODE_REQUEST_FAILED"},
		{name: "bad compressed body", body: "not-gzip", encoding: "gzip", code: "INVALID_NODE_RESPONSE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.encoding != "" {
					w.Header().Set("Content-Encoding", tc.encoding)
				}
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(node.Close)
			address := strings.TrimPrefix(node.URL, "https://")
			hub := &wsHub{srv: &server{client: node.Client(), allowedNodes: map[string]struct{}{address: {}}}}
			params, _ := json.Marshal(map[string]string{"node": address, "address": "alice", "request_id": "request-2"})
			assertOpenPositionsFailure(t, hub.fetchTopicData("my_positions", params).data, "request-2", tc.code)
		})
	}
}

func TestFetchOpenPositionsPushesAdmissionTimeoutAndNetworkErrors(t *testing.T) {
	hub := &wsHub{srv: &server{allowedNodes: map[string]struct{}{}}}
	assertOpenPositionsFailure(t, hub.fetchTopicData("my_positions", []byte(`{"request_id":"no-owner"}`)).data, "no-owner", "INVALID_PARAMS")
	assertOpenPositionsFailure(t, hub.fetchTopicData("my_positions", []byte(`{"address":"alice","node":"blocked.example:443","request_id":"blocked"}`)).data, "blocked", "NODE_UNAVAILABLE")

	node := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(node.Close)
	address := strings.TrimPrefix(node.URL, "https://")
	hub = &wsHub{srv: &server{client: node.Client(), timeout: 25 * time.Millisecond, allowedNodes: map[string]struct{}{address: {}}}}
	params, _ := json.Marshal(map[string]string{"node": address, "address": "alice", "request_id": "timeout"})
	assertOpenPositionsFailure(t, hub.fetchTopicData("my_positions", params).data, "timeout", "NODE_TIMEOUT")
	node.Close()
	params, _ = json.Marshal(map[string]string{"node": address, "address": "alice", "request_id": "offline"})
	assertOpenPositionsFailure(t, hub.fetchTopicData("my_positions", params).data, "offline", "NODE_UNAVAILABLE")
}

func assertOpenPositionsFailure(t *testing.T, payload json.RawMessage, requestID, code string) {
	t.Helper()
	var response struct {
		RequestID string `json:"request_id"`
		Code      string `json:"code"`
		Error     string `json:"error"`
	}
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatalf("invalid error payload: %s: %v", payload, err)
	}
	if response.RequestID != requestID || response.Code != code || response.Error == "" {
		t.Fatalf("unexpected error payload: %s; want request %q code %q", payload, requestID, code)
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(payload, &fields)
	if _, exists := fields["positions"]; exists {
		t.Fatalf("error masquerades as a successful positions result: %s", payload)
	}
}

func TestWithWSRequestIDRejectsNonObjectPayload(t *testing.T) {
	for _, raw := range []string{"null", "[]", "true", "not-json"} {
		if got := withWSRequestID([]byte(raw), "request"); got != nil {
			t.Fatalf("non-object %q produced payload %s", raw, got)
		}
	}
}
