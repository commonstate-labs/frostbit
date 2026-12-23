package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"time"

	"dex/queryevents"
)

type previewAnchor struct {
	height uint64
	id     string
}

func (h *wsHub) notePreviewTip(height uint64, id string) {
	for {
		old := h.previewTip.Load()
		if old != nil && old.height >= height {
			return
		}
		if h.previewTip.CompareAndSwap(old, &previewAnchor{height, id}) {
			h.triggerPreview()
			return
		}
	}
}

func (h *wsHub) triggerPreview() {
	select {
	case h.previewWake <- struct{}{}:
	default:
	}
}

type previewParams struct {
	Node       string   `json:"node"`
	Pair       string   `json:"pair"`
	Optimistic string   `json:"optimistic"`
	Tickets    []string `json:"preview_tickets"`
}

func previewSubscription(key subKey) (previewParams, bool) {
	var p previewParams
	switch key.topic {
	case "orderbook", "futures", "my_orders", "my_future_orders":
	default:
		return p, false
	}
	if json.Unmarshal([]byte(key.params), &p) != nil || p.Optimistic != "1" || p.Node == "" ||
		!(queryevents.PreviewMarket{Pair: p.Pair}).Valid() {
		return p, false
	}
	if isPublicWSTopic(key.topic) {
		return p, len(p.Tickets) == 0
	}
	if len(p.Tickets) == 0 || len(p.Tickets) > 8 {
		return p, false
	}
	for i, ticket := range p.Tickets {
		if len(ticket) != 32 || slices.Contains(p.Tickets[:i], ticket) {
			return p, false
		}
		if _, err := hex.DecodeString(ticket); err != nil {
			return p, false
		}
	}
	return p, true
}

type previewKey struct {
	node string
	queryevents.PreviewMarket
}

type previewGroup struct {
	key     subKey
	params  previewParams
	clients []*wsClient
}

                                                                             
                                                                              
func (h *wsHub) previewGroups() map[previewKey][]*previewGroup {
	bySub := make(map[subKey]*previewGroup)
	h.subMu.Lock()
	for k := range h.subRefs {
		if p, ok := previewSubscription(k); ok {
			bySub[k] = &previewGroup{key: k, params: p}
		}
	}
	h.subMu.Unlock()
	if len(bySub) == 0 {
		return nil
	}
	out := make(map[previewKey][]*previewGroup)
	resolved := make(map[string]string)
	for k, g := range bySub {
		raw := g.params.Node
		node, known := resolved[raw]
		if !known {
			target := raw
			if isAutoNodeToken(target) {
				if d := h.srv.walletDeployment; d != nil {
					target = d.WalletNode
				} else if len(h.srv.defaultNodes) > 0 {
					target = h.srv.defaultNodes[0]
				}
			}
			node = h.srv.pickNode(target)
			resolved[raw] = node
		}
		if node == "" {
			continue
		}
		future := k.topic == "futures" || k.topic == "my_future_orders"
		key := previewKey{node, queryevents.PreviewMarket{Pair: g.params.Pair, Future: future}}
		out[key] = append(out[key], g)
	}
	h.mu.RLock()
	for c := range h.clients {
		c.mu.Lock()
		for _, topic := range []string{"orderbook", "futures", "my_orders", "my_future_orders"} {
			if raw, ok := c.subs[topic]; ok {
				if g := bySub[subKey{topic, string(raw)}]; g != nil {
					g.clients = append(g.clients, c)
				}
			}
		}
		c.mu.Unlock()
	}
	h.mu.RUnlock()
	return out
}

func (s *server) fetchMarketPreview(ctx context.Context, node string, markets []queryevents.PreviewMarket) *queryevents.MarketPreview {
	body, _ := json.Marshal(markets)
	endpoint := url.URL{Scheme: "https", Host: node, Path: "/tx/market-preview"}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.nodeDo(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > queryevents.MaxPreviewBytes {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, queryevents.MaxPreviewBytes+1))
	var result queryevents.MarketPreview
	if err != nil || len(raw) > queryevents.MaxPreviewBytes || json.Unmarshal(raw, &result) != nil ||
		result.Height == 0 || result.BlockID == "" || len(result.Books) > len(markets) || ctx.Err() != nil {
		return nil
	}
	seen := make(map[queryevents.PreviewMarket]bool, len(result.Books))
	for _, b := range result.Books {
		if len(b.Bids) > queryevents.PreviewDepth || len(b.Asks) > queryevents.PreviewDepth || len(b.Fills) > 12 ||
			!slices.Contains(markets, b.PreviewMarket) || seen[b.PreviewMarket] {
			return nil
		}
		seen[b.PreviewMarket] = true
	}
	return &result
}

func (h *wsHub) validPreviewBase(result *queryevents.MarketPreview) bool {
	if result == nil || result.Height < h.latestHeight.Load() {
		return false
	}
	if tip := h.previewTip.Load(); tip != nil {
		if result.Height < tip.height || result.Height == tip.height && tip.id != "" && result.BlockID != tip.id {
			return false
		}
	}
	if db := h.srv.indexDB; db != nil {
		height, err := db.GetSyncHeight()
		if err != nil || height > result.Height {
			return false
		}
		if height == result.Height {
			hash, err := db.GetBlockHash(height)
			return err == nil && hash == result.BlockID
		}
	}
	return true
}

                                                                             
func previewChanges(before, after []queryevents.PreviewLevel) []queryevents.PreviewLevel {
	old := make(map[string]string, len(before))
	for _, l := range before {
		old[l.Price] = l.Amount
	}
	var changes []queryevents.PreviewLevel
	for _, l := range after {
		if old[l.Price] != l.Amount {
			changes = append(changes, l)
		}
		delete(old, l.Price)
	}
	for _, l := range before {
		if _, removed := old[l.Price]; removed {
			changes = append(changes, queryevents.PreviewLevel{Price: l.Price, Amount: "0"})
		}
	}
	return changes
}

type previewFrame struct {
	Kind       string                     `json:"kind"`
	Node       string                     `json:"node"`
	Pair       string                     `json:"pair"`
	Height     uint64                     `json:"base_height"`
	Hash       string                     `json:"base_hash,omitempty"`
	Seq        uint64                     `json:"pool_seq"`
	Revision   uint64                     `json:"revision"`
	Previous   uint64                     `json:"previous,omitempty"`
	Optimistic bool                       `json:"optimistic"`
	Bids       []queryevents.PreviewLevel `json:"bids,omitempty"`
	Asks       []queryevents.PreviewLevel `json:"asks,omitempty"`
	Fills      []queryevents.PreviewLevel `json:"fills,omitempty"`
	Orders     []queryevents.PreviewOrder `json:"order_updates,omitempty"`
}

type activePreview struct {
	book      queryevents.PreviewBook
	frame     previewFrame
	refreshed time.Time
}

func (h *wsHub) runMarketPreviews() {
	                                                                       
	                                                                      
	fallback := time.NewTicker(time.Second)
	defer fallback.Stop()
	var revision uint64
	var current map[previewKey]activePreview
	for {
		select {
		case <-h.stopCh:
			return
		case <-h.previewWake:
		case <-fallback.C:
		}
		groups := h.previewGroups()
		revision++
		current = h.refreshPreviews(groups, current, revision)
		if len(groups) != 0 {
			select {
			case <-h.stopCh:
				return
			case <-time.After(40 * time.Millisecond):
			}
		}
	}
}

func (h *wsHub) refreshPreviews(groups map[previewKey][]*previewGroup, current map[previewKey]activePreview, revision uint64) map[previewKey]activePreview {
	if len(groups) == 0 {
		return nil
	}
	keys := make([]previewKey, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.node != b.node {
			return a.node < b.node
		}
		if a.Pair != b.Pair {
			return a.Pair < b.Pair
		}
		return !a.Future && b.Future
	})
	                                                           
	next := make(map[previewKey]activePreview)
	ctx, cancel := context.WithTimeout(h.ctx, 750*time.Millisecond)
	defer cancel()
	for batch := 0; len(keys) > 0; batch++ {
		node := keys[0].node
		n := 0
		var markets []queryevents.PreviewMarket
		for n < len(keys) && keys[n].node == node {
			if n < queryevents.MaxPreviewMarkets {
				markets = append(markets, keys[n].PreviewMarket)
			}
			n++
		}
		var result *queryevents.MarketPreview
		books := make(map[queryevents.PreviewMarket]queryevents.PreviewBook)
		if batch < 4 && ctx.Err() == nil {
			result = h.srv.fetchMarketPreview(ctx, node, markets)
			if h.validPreviewBase(result) {
				for _, book := range result.Books {
					books[book.PreviewMarket] = book
				}
			}
		}
		for _, k := range keys[:n] {
			prev := current[k]
			book, found := books[k.PreviewMarket]
			if result == nil && batch < 4 && !prev.refreshed.IsZero() && time.Since(prev.refreshed) < 2500*time.Millisecond &&
				prev.frame.Height >= h.latestHeight.Load() {
				if tip := h.previewTip.Load(); tip == nil || prev.frame.Height > tip.height ||
					(prev.frame.Height == tip.height && (tip.id == "" || prev.frame.Hash == tip.id)) {
					next[k] = prev
					continue
				}
			}
			if !found || result.Height < prev.frame.Height || (result.Height == prev.frame.Height &&
				(result.BlockID != prev.frame.Hash || result.Revision < prev.frame.Seq)) {
				for _, g := range groups[k] {
					h.pushPreview(g, previewFrame{Kind: "finalized", Node: g.params.Node, Pair: k.Pair, Height: h.latestHeight.Load()}, nil)
				}
				continue
			}
			frame := previewFrame{Kind: "snapshot", Pair: k.Pair, Height: result.Height, Hash: result.BlockID, Seq: result.Revision,
				Revision: revision, Optimistic: true, Bids: book.Bids, Asks: book.Asks, Fills: book.Fills}
			active := activePreview{book: book, frame: frame, refreshed: time.Now()}
			var delta *previewFrame
			if prev.frame.Height == frame.Height && prev.frame.Hash == frame.Hash && time.Since(prev.refreshed) < time.Second {
				if prev.frame.Seq == frame.Seq {
					active = prev
				} else {
					d := frame
					d.Kind, d.Previous = "delta", prev.frame.Revision
					d.Bids, d.Asks = previewChanges(prev.book.Bids, book.Bids), previewChanges(prev.book.Asks, book.Asks)
					if len(d.Bids)+len(d.Asks) < len(book.Bids)+len(book.Asks) {
						delta = &d
					}
				}
			}
			next[k] = active
			for _, g := range groups[k] {
				full := active.frame
				full.Node = g.params.Node
				if !isPublicWSTopic(g.key.topic) {
					                                                               
					                                                                 
					full.Bids, full.Asks, full.Fills = nil, nil, nil
					for _, ticket := range g.params.Tickets {
						if order, ok := result.Orders[ticket]; ok && order.PreviewMarket == k.PreviewMarket {
							full.Orders = append(full.Orders, order)
						}
					}
					h.pushPreview(g, full, nil)
					continue
				}
				if delta != nil {
					delta.Node = full.Node
				}
				h.pushPreview(g, full, delta)
			}
		}
		keys = keys[n:]
	}
	return next
}

                                                                              
                                                                             
func (h *wsHub) pushPreview(g *previewGroup, full previewFrame, delta *previewFrame) {
	var snapshot, change []byte
	for _, c := range g.clients {
		c.mu.Lock()
		topic := g.key.topic
		last := c.previewRevision[topic]
		if string(c.subs[topic]) != g.key.params || last == full.Revision {
			c.mu.Unlock()
			continue
		}
		msg, frame := &snapshot, &full
		if delta != nil && last == delta.Previous {
			msg, frame = &change, delta
		}
		if *msg == nil {
			*msg, _ = json.Marshal(wsPush{Topic: topic, Data: frame})
		}
		release, ok := h.reserveOutbound(len(*msg))
		if ok && c.enqueueOutbound(wsOutboundMessage{data: *msg, release: release}) {
			if c.previewRevision == nil {
				c.previewRevision = make(map[string]uint64)
			}
			c.previewRevision[topic] = full.Revision
			h.pushedMsgs.Add(1)
		} else {
			h.droppedMsgs.Add(1)
		}
		c.mu.Unlock()
	}
}
