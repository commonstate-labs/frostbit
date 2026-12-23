package handlers

import (
	"dex/future"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"encoding/json"
	"math/big"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
)

func isValidOrderQueryAddress(addr string) bool {
	return protocol.IsCanonicalAccountAddress(addr) || protocol.IsSessionAddress(addr)
}

func isValidOrderStatusFilter(status string, allowed []string) bool {
	return status == "" || status == "all" || slices.Contains(allowed, status)
}

func (hm *HandlerManager) batchResolveRecentOrders(recentToPrimary map[string]string) (map[string][]byte, error) {
	if len(recentToPrimary) == 0 {
		return map[string][]byte{}, nil
	}
	seen := make(map[string]struct{}, len(recentToPrimary))
	uniq := make([]string, 0, len(recentToPrimary))
	for _, pk := range recentToPrimary {
		if pk == "" {
			continue
		}
		if _, dup := seen[pk]; !dup {
			seen[pk] = struct{}{}
			uniq = append(uniq, pk)
		}
	}
	fetched, err := hm.dbManager.GetKVs(uniq)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(recentToPrimary))
	for rk, pk := range recentToPrimary {
		if data := fetched[pk]; len(data) > 0 {
			out[rk] = data
		}
	}
	return out, nil
}

                                  
type MyOrderEntry struct {
	OrderID      string `json:"order_id"`
	Pair         string `json:"pair"`
	BaseToken    string `json:"base_token"`
	QuoteToken   string `json:"quote_token"`
	Side         string `json:"side"`
	Price        string `json:"price"`
	Amount       string `json:"amount"`
	FilledBase   string `json:"filled_base"`
	FilledQuote  string `json:"filled_quote"`
	IsFilled     bool   `json:"is_filled"`
	Status       string `json:"status"`
	Owner        string `json:"owner"`
	CreateHeight uint64 `json:"create_height"`
}

                                      
type MyOrdersResponse struct {
	Orders           []MyOrderEntry `json:"orders"`
	SessionAddresses []string       `json:"session_addresses,omitempty"`
	Error            string         `json:"error,omitempty"`
}

                                                   
                                                              
func (hm *HandlerManager) HandleMyOrders(w http.ResponseWriter, r *http.Request) {
	addr := r.URL.Query().Get("address")
	if addr == "" {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(MyOrdersResponse{Error: "missing address parameter"})
		return
	}

	pairFilter := r.URL.Query().Get("pair")
	statusFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))                             
	if !isValidOrderStatusFilter(statusFilter, keys.SpotAccountOrderStatusKeys()) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(MyOrdersResponse{Error: "invalid status filter"})
		return
	}
	includeSessions := r.URL.Query().Get("include_sessions") == "1"
	limit := 100
	if l, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && l > 0 {
		limit = l
	}
	if limit > 500 {
		limit = 500
	}

	targets := []string{addr}
	var sessionAddresses []string
	if includeSessions {
		sessionAddresses = sessionAddressesFromRefs(listOwnerSessions(hm.dbManager, addr))
		targets = append(targets, sessionAddresses...)
	}

	orders := make([]MyOrderEntry, 0, limit)
	seen := make(map[string]struct{})
	for _, targetAddr := range targets {
		indexData, err := hm.scanSpotAccountOrderIndex(targetAddr, pairFilter, statusFilter, limit)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(MyOrdersResponse{Error: "scan failed: " + err.Error()})
			return
		}
		sortedKeys := make([]string, 0, len(indexData))
		for k := range indexData {
			sortedKeys = append(sortedKeys, k)
		}
		sort.Strings(sortedKeys)
		for _, k := range sortedKeys {
			var state pb.OrderState
			if err := proto.Unmarshal(indexData[k], &state); err != nil || state.OrderId == "" || state.Owner != targetAddr {
				continue
			}
			if _, dup := seen[state.OrderId]; dup {
				continue
			}
			pair := state.BaseToken + "_" + state.QuoteToken
			if pairFilter != "" && pair != pairFilter {
				continue
			}
			statusStr := orderStateStatusStr(state.Status)
			if statusFilter != "" && statusFilter != "all" && statusStr != statusFilter {
				continue
			}
			sideStr := "buy"
			if state.Side == pb.OrderSide_SELL {
				sideStr = "sell"
			}
			seen[state.OrderId] = struct{}{}
			orders = append(orders, MyOrderEntry{
				OrderID:      state.OrderId,
				Pair:         pair,
				BaseToken:    state.BaseToken,
				QuoteToken:   state.QuoteToken,
				Side:         sideStr,
				Price:        state.Price,
				Amount:       state.Amount,
				FilledBase:   state.FilledBase,
				FilledQuote:  state.FilledQuote,
				IsFilled:     state.IsFilled,
				Status:       statusStr,
				Owner:        state.Owner,
				CreateHeight: state.CreateHeight,
			})
		}
	}

	                                                                                                                         
	sort.Slice(orders, func(i, j int) bool {
		if orders[i].CreateHeight != orders[j].CreateHeight {
			return orders[i].CreateHeight > orders[j].CreateHeight
		}
		return orders[i].OrderID < orders[j].OrderID
	})
	if len(orders) > limit {
		orders = orders[:limit]
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(MyOrdersResponse{Orders: orders, SessionAddresses: sessionAddresses})
}

func (hm *HandlerManager) scanSpotAccountOrderIndex(addr, pairFilter, statusFilter string, limit int) (map[string][]byte, error) {
	if pairFilter == "" {
		statuses := keys.SpotAccountOrderStatusKeys()
		if statusFilter != "" && statusFilter != "all" {
			statuses = []string{statusFilter}
		}
		recentToPrimary := make(map[string]string)
		for _, status := range statuses {
			part, err := hm.dbManager.ScanKVWithLimit(keys.KeySpotAccountOrderRecentPrefix(addr, status), limit)
			if err != nil {
				return nil, err
			}
			for recentKey, primaryKey := range part {
				recentToPrimary[recentKey] = string(primaryKey)
			}
		}
		return hm.batchResolveRecentOrders(recentToPrimary)
	}
	if statusFilter != "" && statusFilter != "all" {
		return hm.dbManager.ScanKVWithLimit(keys.KeySpotAccountOrderPrefix(addr, pairFilter, statusFilter), limit)
	}
	out := make(map[string][]byte)
	for _, status := range keys.SpotAccountOrderStatusKeys() {
		part, err := hm.dbManager.ScanKVWithLimit(keys.KeySpotAccountOrderPrefix(addr, pairFilter, status), limit)
		if err != nil {
			return nil, err
		}
		for k, v := range part {
			out[k] = v
		}
	}
	return out, nil
}

func orderStateStatusStr(s pb.OrderStateStatus) string {
	switch s {
	case pb.OrderStateStatus_ORDER_OPEN:
		return "open"
	case pb.OrderStateStatus_ORDER_FILLED:
		return "filled"
	case pb.OrderStateStatus_ORDER_CANCELLED:
		return "cancelled"
	default:
		return "unknown"
	}
}

                                              
type FutureMyOrderEntry struct {
	OrderID      string `json:"order_id"`
	Pair         string `json:"pair"`
	Side         string `json:"side"`
	Price        string `json:"price"`
	Amount       string `json:"amount"`
	FilledBase   string `json:"filled_base"`
	FilledQuote  string `json:"filled_quote"`                                                                   
	Leverage     uint64 `json:"leverage"`
	IsClose      bool   `json:"is_close"`
	Status       string `json:"status"`
	Owner        string `json:"owner"`
	CreateHeight uint64 `json:"create_height"`
}

                                                  
type FutureMyOrdersResponse struct {
	Orders           []FutureMyOrderEntry `json:"orders"`
	SessionAddresses []string             `json:"session_addresses,omitempty"`
	Error            string               `json:"error,omitempty"`
}

                                                                     
                                                                     
func (hm *HandlerManager) HandleFutureMyOrders(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	addr := strings.TrimSpace(r.URL.Query().Get("address"))
	if addr == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(FutureMyOrdersResponse{Error: "missing address parameter"})
		return
	}
	if !isValidOrderQueryAddress(addr) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(FutureMyOrdersResponse{Error: "invalid address parameter"})
		return
	}

	pairFilter := r.URL.Query().Get("pair")
	statusFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
	if !isValidOrderStatusFilter(statusFilter, keys.FutureAccountOrderStatusKeys()) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(FutureMyOrdersResponse{Error: "invalid status filter"})
		return
	}
	includeSessions := r.URL.Query().Get("include_sessions") == "1"
	limit := 100
	if l, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && l > 0 {
		limit = l
	}
	if limit > 500 {
		limit = 500
	}

	targets := []string{addr}
	var sessionAddresses []string
	if includeSessions {
		sessionAddresses = sessionAddressesFromRefs(listOwnerSessions(hm.dbManager, addr))
		targets = append(targets, sessionAddresses...)
	}

	orders := make([]FutureMyOrderEntry, 0, limit)
	seen := make(map[string]struct{})
	for _, targetAddr := range targets {
		indexData, err := hm.scanFutureAccountOrderIndex(targetAddr, pairFilter, statusFilter, limit)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(FutureMyOrdersResponse{Error: "scan failed: " + err.Error()})
			return
		}
		                                                                              
		sortedKeys := make([]string, 0, len(indexData))
		for k := range indexData {
			sortedKeys = append(sortedKeys, k)
		}
		sort.Strings(sortedKeys)
		for _, k := range sortedKeys {
			var state pb.FutureOrderState
			if err := proto.Unmarshal(indexData[k], &state); err != nil || state.OrderId == "" {
				continue
			}
			if _, dup := seen[state.OrderId]; dup {
				continue
			}
			if pairFilter != "" && state.Pair != pairFilter {
				continue
			}
			statusStr := futureOrderStatusStr(state.Status)
			if statusFilter != "" && statusFilter != "all" && statusStr != statusFilter {
				continue
			}
			sideStr := "buy"
			if state.Side == 2 {
				sideStr = "sell"
			}
			owner := state.OwnerAddress
			if owner == "" {
				owner = state.Owner
			}
			seen[state.OrderId] = struct{}{}
			orders = append(orders, FutureMyOrderEntry{
				OrderID:      state.OrderId,
				Pair:         state.Pair,
				Side:         sideStr,
				Price:        state.Price,
				Amount:       state.Amount,
				FilledBase:   state.FilledBase,
				FilledQuote:  ensureFilledQuoteFallback(&state),
				Leverage:     state.Leverage,
				IsClose:      state.IsClose,
				Status:       statusStr,
				Owner:        owner,
				CreateHeight: state.CreateHeight,
			})
		}
	}

	sort.Slice(orders, func(i, j int) bool {
		if orders[i].CreateHeight != orders[j].CreateHeight {
			return orders[i].CreateHeight > orders[j].CreateHeight
		}
		return orders[i].OrderID < orders[j].OrderID
	})
	if len(orders) > limit {
		orders = orders[:limit]
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(FutureMyOrdersResponse{Orders: orders, SessionAddresses: sessionAddresses})
}

                                                                            
func (hm *HandlerManager) scanFutureAccountOrderIndex(addr, pairFilter, statusFilter string, limit int) (map[string][]byte, error) {
	if pairFilter == "" {
		statuses := keys.FutureAccountOrderStatusKeys()
		if statusFilter != "" && statusFilter != "all" {
			statuses = []string{statusFilter}
		}
		recentToPrimary := make(map[string]string)
		for _, status := range statuses {
			part, err := hm.dbManager.ScanKVWithLimit(keys.KeyFutureAccountOrderRecentPrefix(addr, status), limit)
			if err != nil {
				return nil, err
			}
			for recentKey, primaryKey := range part {
				recentToPrimary[recentKey] = string(primaryKey)
			}
		}
		return hm.batchResolveRecentOrders(recentToPrimary)
	}
	if statusFilter != "" && statusFilter != "all" {
		return hm.dbManager.ScanKVWithLimit(keys.KeyFutureAccountOrderPrefix(addr, pairFilter, statusFilter), limit)
	}
	out := make(map[string][]byte)
	for _, status := range keys.FutureAccountOrderStatusKeys() {
		part, err := hm.dbManager.ScanKVWithLimit(keys.KeyFutureAccountOrderPrefix(addr, pairFilter, status), limit)
		if err != nil {
			return nil, err
		}
		for k, v := range part {
			out[k] = v
		}
	}
	return out, nil
}

                                                                                                       
                                                  
                                                                 
func ensureFilledQuoteFallback(state *pb.FutureOrderState) string {
	if state.FilledQuote != "" && state.FilledQuote != "0" {
		return state.FilledQuote
	}
	filled, ok1 := new(big.Int).SetString(state.FilledBase, 10)
	price, ok2 := new(big.Int).SetString(state.Price, 10)
	if !ok1 || !ok2 || filled == nil || price == nil {
		return "0"
	}
	return future.CalcNotional(filled, price).String()
}

func futureOrderStatusStr(s pb.FutureOrderStatus) string {
	switch s {
	case pb.FutureOrderStatus_FUTURE_ORDER_OPEN:
		return "open"
	case pb.FutureOrderStatus_FUTURE_ORDER_FILLED:
		return "filled"
	case pb.FutureOrderStatus_FUTURE_ORDER_CANCELLED:
		return "cancelled"
	case pb.FutureOrderStatus_FUTURE_ORDER_CLOSED:
		return "closed"
	case pb.FutureOrderStatus_FUTURE_ORDER_LIQUIDATED:
		return "liquidated"
	default:
		return "unknown"
	}
}
