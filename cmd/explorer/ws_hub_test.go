package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"dex/cmd/explorer/indexdb"
	"dex/keys"
	"dex/pb"

	"google.golang.org/protobuf/proto"
)

func TestWSHubIncludeSessionsDirtyWakeIsolationAndCleanup(t *testing.T) {
	const (
		alice    = "0x1111111111111111111111111111111111111111"
		bob      = "0x2222222222222222222222222222222222222222"
		aliceSes = "session:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		bobSes   = "session:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		spotPair = "FB_ETH.DAI"
		futPair  = "BTC_ETH.DAI"
	)

	idb, err := indexdb.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idb.Close() })

	                                                                   
	for _, st := range []*pb.OrderState{
		{OrderId: "so-main", Owner: alice, BaseToken: "FB", QuoteToken: "ETH.DAI", Status: pb.OrderStateStatus_ORDER_OPEN, Side: pb.OrderSide_BUY, Price: "100", Amount: "2", CreateHeight: 10},
		{OrderId: "so-sess", Owner: aliceSes, BaseToken: "FB", QuoteToken: "ETH.DAI", Status: pb.OrderStateStatus_ORDER_OPEN, Side: pb.OrderSide_SELL, Price: "101", Amount: "3", CreateHeight: 12},
	} {
		raw, _ := proto.Marshal(st)
		if err := idb.Set(keys.KeySpotAccountOrderFromState(st), string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	for _, st := range []*pb.FutureOrderState{
		{OrderId: "fo-main", Owner: alice, OwnerAddress: alice, Pair: futPair, Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN, Side: 1, Price: "200", Amount: "1", Leverage: 5, CreateHeight: 20},
		{OrderId: "fo-sess", Owner: aliceSes, OwnerAddress: aliceSes, Pair: futPair, Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN, Side: 2, Price: "205", Amount: "4", Leverage: 10, CreateHeight: 22},
	} {
		raw, _ := proto.Marshal(st)
		if err := idb.Set(keys.KeyFutureAccountOrderFromState(st), string(raw)); err != nil {
			t.Fatal(err)
		}
	}

	var posCalls atomic.Int32
	var sawIncludeSessions atomic.Bool
	node := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/future/positions":
			n := posCalls.Add(1)
			if r.URL.Query().Get("include_sessions") == "1" {
				sawIncludeSessions.Store(true)
			}
			owner := r.URL.Query().Get("owner")
			if strings.EqualFold(owner, alice) && r.URL.Query().Get("include_sessions") == "1" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"positions":         []map[string]any{{"position_id": "p1", "owner": aliceSes, "status": "OPEN", "session_status": "active", "quantity": n}},
					"session_addresses": []string{aliceSes},
				})
				return
			}
			if strings.EqualFold(owner, bob) && r.URL.Query().Get("include_sessions") == "1" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"positions":         []map[string]any{},
					"session_addresses": []string{bobSes},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"positions": []any{}})
		case "/session/list":
			owner := r.URL.Query().Get("owner")
			if strings.EqualFold(owner, alice) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"owner":    alice,
					"sessions": []map[string]any{{"session_id": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "session_address": aliceSes, "status": "active"}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"owner": owner, "sessions": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(node.Close)

	nodeAddr := strings.TrimPrefix(node.URL, "https://")
	srv := &server{
		client:       node.Client(),
		allowedNodes: map[string]struct{}{nodeAddr: {}},
		indexDB:      idb,
	}
	hub := newWSHub(srv, 16, 12, 64, 2)

	makeClient := func() *wsClient {
		c := &wsClient{
			hub:      hub,
			subs:     make(map[string]json.RawMessage),
			reqIDs:   make(map[string]string),
			lastHash: make(map[string]uint64),
			send:     make(chan wsOutboundMessage, 8),
			done:     make(chan struct{}),
		}
		hub.register(c)
		t.Cleanup(func() { hub.unregister(c) })
		return c
	}

	cAlice := makeClient()
	cAlicePlain := makeClient()
	cBob := makeClient()

	aliceParams, _ := canonicalWSParams(json.RawMessage(`{"node":"` + nodeAddr + `","address":"` + alice + `","status":"OPEN","include_sessions":"1"}`))
	alicePlainParams, _ := canonicalWSParams(json.RawMessage(`{"node":"` + nodeAddr + `","address":"` + alice + `","status":"OPEN"}`))
	bobParams, _ := canonicalWSParams(json.RawMessage(`{"node":"` + nodeAddr + `","address":"` + bob + `","status":"OPEN","include_sessions":"1"}`))

	for _, pair := range []struct {
		c *wsClient
		p json.RawMessage
	}{
		{cAlice, aliceParams},
		{cAlicePlain, alicePlainParams},
		{cBob, bobParams},
	} {
		pair.c.mu.Lock()
		admitted, _ := hub.replaceSubscriptionLocked(pair.c, "my_positions", pair.p)
		pair.c.mu.Unlock()
		if !admitted {
			t.Fatal("expected subscription admission")
		}
		if len(pair.c.subs) != 1 {
			t.Fatalf("client subscription count=%d, want 1 (no topic inflation)", len(pair.c.subs))
		}
	}

	                                                                                                 
	_ = hub.fetchTopicData("my_positions", aliceParams)
	_ = hub.fetchTopicData("my_positions", bobParams)
	if !sawIncludeSessions.Load() {
		t.Fatal("expected upstream /future/positions to receive include_sessions=1")
	}

	hub.subMu.Lock()
	_, hasAliceSess := hub.ownerSessions[strings.ToLower(alice)][aliceSes]
	_, hasBobSess := hub.ownerSessions[strings.ToLower(bob)][bobSes]
	hub.subMu.Unlock()
	if !hasAliceSess || !hasBobSess {
		t.Fatalf("ownerSessions missing expected mappings: alice=%v bob=%v", hasAliceSess, hasBobSess)
	}

	                                                                                            
	dirty := &indexdb.BlockDirtySet{
		Addresses: map[string]struct{}{aliceSes: {}},
	}
	hub.subMu.Lock()
	matchAlice := hub.subKeyMatchesDirtyLocked(subKey{"my_positions", string(aliceParams)}, dirty)
	matchAlicePlain := hub.subKeyMatchesDirtyLocked(subKey{"my_positions", string(alicePlainParams)}, dirty)
	matchBob := hub.subKeyMatchesDirtyLocked(subKey{"my_positions", string(bobParams)}, dirty)
	hub.subMu.Unlock()
	if !matchAlice || matchAlicePlain || matchBob {
		t.Fatalf("dirty match unexpected: alice=%v alicePlain=%v bob=%v", matchAlice, matchAlicePlain, matchBob)
	}

	hub.broadcastSelected("", dirty)
	if len(cAlice.send) != 1 {
		t.Fatalf("cAlice received %d pushes, want 1", len(cAlice.send))
	}
	if len(cAlicePlain.send) != 0 || len(cBob.send) != 0 {
		t.Fatalf("unexpected wakeups: cAlicePlain=%d cBob=%d", len(cAlicePlain.send), len(cBob.send))
	}

	                                                                                                      
	spotParams, _ := canonicalWSParams(json.RawMessage(`{"node":"` + nodeAddr + `","address":"` + alice + `","pair":"` + spotPair + `","status":"open","include_sessions":"1"}`))
	futParams, _ := canonicalWSParams(json.RawMessage(`{"node":"` + nodeAddr + `","address":"` + alice + `","pair":"` + futPair + `","status":"open","include_sessions":"1"}`))
	cAlice.mu.Lock()
	hub.replaceSubscriptionLocked(cAlice, "my_orders", spotParams)
	hub.replaceSubscriptionLocked(cAlice, "my_future_orders", futParams)
	cAlice.mu.Unlock()
	spotPayload := hub.fetchTopicData("my_orders", spotParams)
	futPayload := hub.fetchTopicData("my_future_orders", futParams)
	for name, raw := range map[string]string{"my_orders": string(spotPayload.data), "my_future_orders": string(futPayload.data)} {
		if !strings.Contains(raw, aliceSes) || !strings.Contains(raw, `"session_addresses"`) {
			t.Fatalf("%s payload missing session aggregation: %s", name, raw)
		}
	}

	                                                                                                         
	hub.unregister(cAlice)
	hub.subMu.Lock()
	_, stillHasAlice := hub.ownerSessions[strings.ToLower(alice)]
	aliceRefCnt := hub.ownerSessionSubCount[strings.ToLower(alice)]
	_, stillHasBob := hub.ownerSessions[strings.ToLower(bob)]
	hub.subMu.Unlock()
	if stillHasAlice || aliceRefCnt != 0 {
		t.Fatalf("expected alice ownerSessions cleanup on unsubscribe: exists=%v count=%d", stillHasAlice, aliceRefCnt)
	}
	if !stillHasBob {
		t.Fatal("bob ownerSessions should remain intact while bob is still subscribed")
	}
}
