package main

import (
	"bytes"
	"dex/cmd/explorer/indexdb"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
)

const (
	explorerAdminBroadcastMaxNodes = 64
	defaultOrderBookDepth          = 50
	maxOrderBookDepth              = 200
)

type aggregatedFutureOrderBookEntry struct {
	Price  string `json:"price"`
	Amount string `json:"amount"`
	Filled string `json:"filled"`
	Side   string `json:"side"`
}

type aggregatedFutureOrderBookResponse struct {
	Pair       string                           `json:"pair"`
	Bids       []aggregatedFutureOrderBookEntry `json:"bids"`
	Asks       []aggregatedFutureOrderBookEntry `json:"asks"`
	Aggregated bool                             `json:"aggregated"`
}

func parseOrderBookDepth(raw string) int {
	depth := defaultOrderBookDepth
	if raw = strings.TrimSpace(raw); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			depth = n
		}
	}
	if depth > maxOrderBookDepth {
		return maxOrderBookDepth
	}
	return depth
}

func encodeAggregatedFutureOrderBook(pair string, bids, asks []indexdb.DepthBookLevel) (json.RawMessage, error) {
	bidEntries := make([]aggregatedFutureOrderBookEntry, len(bids))
	for i, l := range bids {
		bidEntries[i] = aggregatedFutureOrderBookEntry{Price: l.Price, Amount: l.Base, Filled: "0", Side: "BUY"}
	}
	askEntries := make([]aggregatedFutureOrderBookEntry, len(asks))
	for i, l := range asks {
		askEntries[i] = aggregatedFutureOrderBookEntry{Price: l.Price, Amount: l.Base, Filled: "0", Side: "SELL"}
	}
	raw, err := json.Marshal(aggregatedFutureOrderBookResponse{
		Pair:       pair,
		Bids:       bidEntries,
		Asks:       askEntries,
		Aggregated: true,
	})
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

                                                                                                      
func (s *server) getFutureOrderBookLocal(pair string, depth int) (json.RawMessage, bool) {
	if s == nil || s.indexDB == nil || strings.TrimSpace(pair) == "" {
		return nil, false
	}
	bids, asks, _, ready, err := s.indexDB.GetFutureOrderBookTop(pair, depth)
	if err != nil || !ready {
		return nil, false
	}
	raw, err := encodeAggregatedFutureOrderBook(pair, bids, asks)
	if err != nil {
		return nil, false
	}
	return raw, true
}

                                                                                                                 
                                                                                                 
func aggregateRawFutureOrderBook(raw []byte, fallbackPair string, depth int) []byte {
	if len(raw) == 0 {
		return raw
	}
	type rawOrder struct {
		Price  string `json:"price"`
		Amount string `json:"amount"`
		Filled string `json:"filled"`
	}
	type rawBook struct {
		Pair       string     `json:"pair"`
		Bids       []rawOrder `json:"bids"`
		Asks       []rawOrder `json:"asks"`
		Aggregated bool       `json:"aggregated"`
	}
	var env struct {
		Error string          `json:"error"`
		Data  json.RawMessage `json:"data"`
	}
	payload := raw
	if json.Unmarshal(raw, &env) == nil {
		if env.Error != "" {
			return raw
		}
		if len(env.Data) > 0 {
			payload = env.Data
		}
	}
	var book rawBook
	if err := json.Unmarshal(payload, &book); err != nil || book.Aggregated || (len(book.Bids) == 0 && len(book.Asks) == 0) {
		return raw
	}
	aggSide := func(orders []rawOrder, side string, desc bool) []aggregatedFutureOrderBookEntry {
		type lvl struct {
			price decimal.Decimal
			qty   decimal.Decimal
			text  string
		}
		byPrice := make(map[string]*lvl)
		for _, o := range orders {
			p, err := decimal.NewFromString(o.Price)
			if err != nil || !p.IsPositive() {
				continue
			}
			amt, err := decimal.NewFromString(o.Amount)
			if err != nil {
				continue
			}
			if o.Filled != "" {
				if filled, err := decimal.NewFromString(o.Filled); err == nil {
					amt = amt.Sub(filled)
				}
			}
			if !amt.IsPositive() {
				continue
			}
			key := p.String()
			if cur, ok := byPrice[key]; ok {
				cur.qty = cur.qty.Add(amt)
			} else {
				byPrice[key] = &lvl{price: p, qty: amt, text: o.Price}
			}
		}
		levels := make([]*lvl, 0, len(byPrice))
		for _, l := range byPrice {
			levels = append(levels, l)
		}
		sort.Slice(levels, func(i, j int) bool {
			if desc {
				return levels[i].price.GreaterThan(levels[j].price)
			}
			return levels[i].price.LessThan(levels[j].price)
		})
		if depth > 0 && len(levels) > depth {
			levels = levels[:depth]
		}
		out := make([]aggregatedFutureOrderBookEntry, len(levels))
		for i, l := range levels {
			out[i] = aggregatedFutureOrderBookEntry{Price: l.text, Amount: l.qty.String(), Filled: "0", Side: side}
		}
		return out
	}
	pair := book.Pair
	if pair == "" {
		pair = fallbackPair
	}
	encoded, err := json.Marshal(aggregatedFutureOrderBookResponse{
		Pair:       pair,
		Bids:       aggSide(book.Bids, "BUY", true),
		Asks:       aggSide(book.Asks, "SELL", false),
		Aggregated: true,
	})
	if err != nil {
		return raw
	}
	return encoded
}

func (s *server) handleFutureOrderBook(w http.ResponseWriter, r *http.Request) {
	pair := strings.TrimSpace(r.URL.Query().Get("pair"))
	depth := parseOrderBookDepth(r.URL.Query().Get("depth"))
	if pair != "" {
		if raw, ok := s.getFutureOrderBookLocal(pair, depth); ok {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(raw)
			return
		}
	}
	                                                                                                  
	node := s.pickNode(r.URL.Query().Get("node"))
	if node == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "missing node parameter"})
		return
	}
	endpoint := &url.URL{Scheme: "https", Host: node, Path: "/future/orderbook", RawQuery: boundedExplorerProxyQuery(r.URL.Query()).Encode()}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint.String(), nil)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	resp, err := s.nodeDo(req)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "node unavailable: " + err.Error()})
		return
	}
	defer resp.Body.Close()
	body, err := readResponseBody(resp)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if resp.StatusCode == http.StatusOK {
		body = aggregateRawFutureOrderBook(body, pair, depth)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}

                                                           
                                                                        
func (s *server) handleFutureProxy(nodePath string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		node := s.pickNode(r.URL.Query().Get("node"))
		if node == "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "missing node parameter"})
			return
		}

		endpoint := &url.URL{Scheme: "https", Host: node, Path: nodePath, RawQuery: boundedExplorerProxyQuery(r.URL.Query()).Encode()}

		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint.String(), nil)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}

		resp, err := s.nodeDo(req)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			json.NewEncoder(w).Encode(map[string]string{"error": "node unavailable: " + err.Error()})
			return
		}
		writeBoundedNodeResponse(w, resp)
	}
}

func boundedExplorerProxyQuery(values url.Values) url.Values {
	query := make(url.Values, len(values))
	for key, value := range values {
		query[key] = append([]string(nil), value...)
	}
	query.Del("node")
	clamp := func(key string, fallback, maximum int) {
		raw := query.Get(key)
		if raw == "" {
			return
		}
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 {
			query.Set(key, strconv.Itoa(fallback))
			return
		}
		if value > maximum {
			query.Set(key, strconv.Itoa(maximum))
		}
	}
	clamp("limit", 100, explorerMarketTradesMaxLimit)
	clamp("count", 100, 500)
	clamp("offset", 0, explorerTxHistoryMaxOffset)
	return query
}

                                                                               
func (s *server) handleSimulatorConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	                                             
	if r.Method == http.MethodPost {
		                                                                     
		                                                                       
		body, err := io.ReadAll(io.LimitReader(r.Body, explorerAdminBodyLimit+1))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		if int64(len(body)) > explorerAdminBodyLimit {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			json.NewEncoder(w).Encode(map[string]string{"error": "request body exceeds Explorer admin limit"})
			return
		}
		nodes := s.defaultNodes
		if len(nodes) > explorerAdminBroadcastMaxNodes {
			nodes = nodes[:explorerAdminBroadcastMaxNodes]
		}
		for _, node := range nodes {
			nodeURL := fmt.Sprintf("https://%s/simulator/config", node)
			req, err := http.NewRequestWithContext(r.Context(), "POST", nodeURL, bytes.NewReader(body))
			if err != nil {
				continue
			}
			req.Header.Set("Content-Type", "application/json")
			resp, err := s.nodeDo(req)
			if err == nil {
				resp.Body.Close()
			}
		}
	}

	                                             
	node := r.URL.Query().Get("node")
	node = s.pickNode(node)
	if node == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": "no node available"})
		return
	}
	nodeURL := fmt.Sprintf("https://%s/simulator/config", node)
	req, err := http.NewRequestWithContext(r.Context(), "GET", nodeURL, nil)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	resp, err := s.nodeDo(req)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		json.NewEncoder(w).Encode(map[string]string{"error": "node unavailable: " + err.Error()})
		return
	}
	writeBoundedNodeResponse(w, resp)
}
