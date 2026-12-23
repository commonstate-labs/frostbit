package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dex/config"
	"dex/queryevents"
)

func TestMarketPreviewSharedFeedAndPrivateDelivery(t *testing.T) {
	const token = "local-explorer-preview-test-token"
	const ticket = "11111111111111111111111111111111"
	const pair = "FB_ETH.DAI"
	t.Setenv(config.ExplorerServiceTokenEnv, token)
	market := queryevents.PreviewMarket{Pair: pair}
	var fetches atomic.Uint64
	var failFetch atomic.Bool
	node := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failFetch.Load() {
			http.Error(w, "preview unavailable", http.StatusServiceUnavailable)
			return
		}
		var markets []queryevents.PreviewMarket
		if r.URL.Path != "/tx/market-preview" || r.Method != http.MethodPost || r.Header.Get(config.ExplorerServiceTokenHeader) != token ||
			json.NewDecoder(r.Body).Decode(&markets) != nil || len(markets) != 1 || markets[0] != market {
			t.Error("expected one service-authenticated request for one market")
			http.Error(w, "bad request", 400)
			return
		}
		seq := fetches.Add(1)
		bids := []queryevents.PreviewLevel{{Price: "100", Amount: "8"}, {Price: "90", Amount: "4"}}
		if seq > 1 {
			bids = bids[1:]
		}
		_ = json.NewEncoder(w).Encode(queryevents.MarketPreview{
			Height: 21, BlockID: "parent", Revision: seq,
			Books: []queryevents.PreviewBook{{PreviewMarket: market, Bids: bids, Asks: []queryevents.PreviewLevel{{Price: "120", Amount: "1"}}}},
			Orders: map[string]queryevents.PreviewOrder{
				ticket: {PreviewMarket: market, TxID: "my-order", Available: map[string]string{"FB": "12345"}},
			},
		})
	}))
	defer node.Close()
	nodes := []string{strings.TrimPrefix(node.URL, "https://")}
	s := &server{defaultNodes: nodes, gateway: newNodeGateway(node.Client(), nodes, 4)}
	h := newWSHub(s, 8, 4, 16, 1)
	defer h.cancel()
	add := func(topic, ticket string) *wsClient {
		c := &wsClient{hub: h, subs: make(map[string]json.RawMessage), send: make(chan wsOutboundMessage, 1)}
		params := map[string]any{"node": "auto", "pair": pair, "optimistic": "1"}
		if ticket != "" {
			params["address"] = "trader"
			params["preview_tickets"] = []string{ticket}
		}
		raw, _ := json.Marshal(params)
		if ok, _ := h.replaceSubscriptionLocked(c, topic, raw); !ok {
			t.Fatal("subscription rejected")
		}
		h.clients[c] = struct{}{}
		return c
	}
	read := func(c *wsClient, private bool) previewFrame {
		t.Helper()
		select {
		case msg := <-c.send:
			defer msg.release()
			var wire struct{ Data previewFrame }
			if err := json.Unmarshal(msg.data, &wire); err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(msg.data, []byte(ticket)) || (!private && (len(wire.Data.Orders) > 0 || bytes.Contains(msg.data, []byte("my-order")))) {
				t.Fatal("private order or ticket leaked")
			}
			return wire.Data
		default:
			t.Fatal("no frame queued")
			return previewFrame{}
		}
	}
	public := add("orderbook", "")
	mine := add("my_orders", ticket)
	other := add("my_orders", strings.Repeat("2", 32))
	h.notePreviewTip(21, "parent")
	current := h.refreshPreviews(h.previewGroups(), nil, 1)
	if fetches.Load() != 1 || read(public, false).Kind != "snapshot" || len(read(other, false).Orders) != 0 {
		t.Fatal("missing shared snapshot")
	}
	order := read(mine, true)
	if len(order.Orders) != 1 || order.Orders[0].Available["FB"] != "12345" || len(order.Bids)+len(order.Asks)+len(order.Fills) != 0 {
		t.Fatal("private projection mixed with public depth")
	}
	late := add("orderbook", "")
	current = h.refreshPreviews(h.previewGroups(), current, 2)
	delta := read(public, false)
	if fetches.Load() != 2 || delta.Kind != "delta" || delta.Previous != 1 || len(delta.Bids) != 1 ||
		delta.Bids[0].Amount != "0" || delta.Bids[0].Price != "100" || read(late, false).Kind != "snapshot" {
		t.Fatal("expected a tombstone and a separate late-join snapshot")
	}
	failFetch.Store(true)
	kept := h.refreshPreviews(h.previewGroups(), current, 3)
	if len(kept) != 1 {
		t.Fatalf("transient 503 should retain active preview, got %d", len(kept))
	}
	select {
	case msg := <-public.send:
		msg.release()
		t.Fatalf("transient 503 must not emit finalized frame: %s", msg.data)
	default:
	}
	for k, v := range kept {
		v.refreshed = time.Now().Add(-3 * time.Second)
		kept[k] = v
	}
	if len(h.refreshPreviews(h.previewGroups(), kept, 4)) != 0 || read(public, false).Kind != "finalized" {
		t.Fatal("expired preview must emit finalized frame on 503")
	}
	failFetch.Store(false)
	restored := h.refreshPreviews(h.previewGroups(), nil, 5)
	if len(restored) != 1 || read(public, false).Kind != "snapshot" {
		t.Fatal("did not restore preview after recovery")
	}
	h.notePreviewTip(22, "next")
	if len(h.refreshPreviews(h.previewGroups(), restored, 6)) != 0 || read(public, false).Kind != "finalized" {
		t.Fatal("did not withdraw stale preview")
	}
}
