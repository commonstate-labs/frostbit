package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"

	"dex/cmd/explorer/syncer"
	"dex/protocol"
)

                                                                           
                                                                     
type historyView struct {
	HistorySync *syncer.HistorySyncStatus `json:"history_sync,omitempty"`
}

func (s *server) historyView() historyView {
	if s.syncer == nil {
		return historyView{}
	}
	progress := s.syncer.GetHistoryStatus()
	return historyView{HistorySync: &progress}
}

func (v historyView) partial() bool {
	h := v.HistorySync
	return h != nil && h.Enabled && (h.BaseHeight > 1 || h.GapCount != 0 || h.GapHeight != 0 || h.IndexedHeight < h.ChainHeight || h.State == "pending" || h.State == "blocked")
}

func (v historyView) catchingUp() bool {
	h := v.HistorySync
	return h != nil && h.Enabled && (h.IndexedHeight < h.ChainHeight || h.State == "blocked" || h.State == "pending")
}

type orderHistoryPage[T any] struct {
	historyView
	Orders                []T      `json:"orders"`
	SessionAddresses      []string `json:"session_addresses,omitempty"`
	Partial               bool     `json:"partial,omitempty"`
	OpenOrdersUnverified  bool     `json:"open_orders_unverified,omitempty"`
	NodeOrdersUnavailable bool     `json:"node_orders_unavailable,omitempty"`
}

                                                                                                                                               
func (s *server) fetchOwnerSessionAddresses(ctx context.Context, requestedNode, owner string) []string {
	if s == nil || !protocol.IsCanonicalAccountAddress(owner) {
		return nil
	}
	node := s.pickNode(requestedNode)
	if node == "" {
		return nil
	}
	q := url.Values{"owner": {owner}}
	endpoint := url.URL{Scheme: "https", Host: node, Path: "/session/list", RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil
	}
	resp, err := s.nodeDo(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	raw, err := readResponseBody(resp)
	if err != nil {
		return nil
	}
	var payload struct {
		Sessions []struct {
			SessionAddress string `json:"session_address"`
			Status         string `json:"status"`
		} `json:"sessions"`
	}
	if json.Unmarshal(raw, &payload) != nil || len(payload.Sessions) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(payload.Sessions))
	out := make([]string, 0, minInt(len(payload.Sessions), protocol.MaxSessionsPerOwner))
	for _, item := range payload.Sessions {
		if item.Status != "active" && item.Status != "closing" {
			continue
		}
		if !protocol.IsSessionAddress(item.SessionAddress) {
			continue
		}
		if _, dup := seen[item.SessionAddress]; dup {
			continue
		}
		seen[item.SessionAddress] = struct{}{}
		out = append(out, item.SessionAddress)
		if len(out) >= protocol.MaxSessionsPerOwner {
			break
		}
	}
	sort.Strings(out)
	return out
}

                                                                          
                                                                               
func (s *server) nodeFutureOrderPage(ctx context.Context, requestedNode, address, pair, status string, limit int) ([]explorerFutureOrderEntry, error) {
	orders, _, err := s.nodeFutureOrderPageWithSessions(ctx, requestedNode, address, pair, status, limit, false)
	return orders, err
}

func (s *server) nodeFutureOrderPageWithSessions(ctx context.Context, requestedNode, address, pair, status string, limit int, includeSessions bool) ([]explorerFutureOrderEntry, []string, error) {
	node := s.pickNode(requestedNode)
	if node == "" || pair == "" {
		return nil, nil, errors.New("order node or market unavailable")
	}
	q := url.Values{"address": {address}, "pair": {pair}, "status": {status}, "limit": {strconv.Itoa(limit)}}
	if includeSessions {
		q.Set("include_sessions", "1")
	}
	endpoint := url.URL{Scheme: "https", Host: node, Path: "/future/myorders", RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	resp, err := s.nodeDo(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("order node returned HTTP %d", resp.StatusCode)
	}
	raw, err := readResponseBody(resp)
	if err != nil {
		return nil, nil, err
	}
	var result struct {
		Orders           []explorerFutureOrderEntry `json:"orders"`
		SessionAddresses []string                   `json:"session_addresses"`
		Error            string                     `json:"error"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, nil, err
	}
	if result.Error != "" || result.Orders == nil || len(result.Orders) > limit {
		return nil, nil, errors.New("invalid node order page")
	}
	allowedOwners := map[string]struct{}{address: {}}
	var validSessions []string
	if includeSessions {
		for _, sa := range result.SessionAddresses {
			if protocol.IsSessionAddress(sa) && len(validSessions) < protocol.MaxSessionsPerOwner {
				allowedOwners[sa] = struct{}{}
				validSessions = append(validSessions, sa)
			}
		}
	}
	for _, row := range result.Orders {
		if _, ok := allowedOwners[row.Owner]; !ok || row.Pair != pair || row.OrderID == "" || !readModelStatusMatches(status, row.Status) {
			return nil, nil, errors.New("unexpected node order identity or market")
		}
	}
	return result.Orders, validSessions, nil
}

                                                                          
                                                                        
func mergePartialFutureOrders(indexed, live []explorerFutureOrderEntry, limit int) []explorerFutureOrderEntry {
	orders := make(map[string]explorerFutureOrderEntry, len(indexed)+len(live))
	for _, row := range indexed {
		if row.Status != "open" {
			orders[row.OrderID] = row
		}
	}
	for _, row := range live {
		if _, known := orders[row.OrderID]; !known {
			orders[row.OrderID] = row
		}
	}
	out := make([]explorerFutureOrderEntry, 0, len(orders))
	for _, row := range orders {
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreateHeight != out[j].CreateHeight {
			return out[i].CreateHeight > out[j].CreateHeight
		}
		return out[i].OrderID < out[j].OrderID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
