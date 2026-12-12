package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"dex/minerlifecycle"
)

const (
	minerListCacheTTL          = 4 * time.Second
	minerNetworkStatusCacheTTL = 2 * time.Second
	minerListMaxBodyBytes      = 2 << 20
	minerListCacheEntries      = 64
	minerListCacheMaxBytes     = 2 << 20
	minerListCacheMaxFlight    = 8
)

func (s *server) minerListCacheInstance() *boundedTTLCache[[]byte] {
	s.minerListCacheOnce.Do(func() {
		if s.minerListCache == nil {
			s.minerListCache = newBoundedTTLCache[[]byte](minerListCacheEntries, minerListCacheMaxBytes, minerListCacheMaxFlight)
		}
	})
	return s.minerListCache
}

func (s *server) invalidateMinerNetworkStatusCache() {
	if s == nil || s.minerListCache == nil {
		return
	}
	s.minerListCache.DeleteFunc(func(key string) bool { return strings.HasPrefix(key, "status|") })
}

func (s *server) invalidateMinerListCache() {
	if s == nil || s.minerListCache == nil {
		return
	}
	s.minerListCache.DeleteFunc(func(key string) bool { return strings.HasPrefix(key, "list|") })
}

type minerListEarningsAvailable struct {
	Available      bool              `json:"available"`
	Generation     string            `json:"generation"`
	SourceNode     string            `json:"source_node"`
	FirstHeight    string            `json:"first_height"`
	IndexedHeight  string            `json:"indexed_height"`
	IndexedBlockID string            `json:"indexed_block_id"`
	Partial        bool              `json:"partial"`
	MissingBlocks  string            `json:"missing_blocks"`
	Totals         map[string]string `json:"totals"`
}

func (s *server) enrichMinerListEarnings(ctx context.Context, raw []byte, addrs []string) []byte {
	var envelope map[string]json.RawMessage
	if json.Unmarshal(raw, &envelope) != nil || envelope == nil {
		return raw
	}
	earningsRaw := json.RawMessage(`{"available":false}`)
	if s != nil && s.indexDB != nil {
		if batch, err := s.indexDB.GetMinerFBEarningsBatch(ctx, addrs); err == nil && batch != nil {
			if b, merr := json.Marshal(minerListEarningsAvailable{
				Available:      true,
				Generation:     batch.Generation,
				SourceNode:     batch.SourceNode,
				FirstHeight:    batch.FirstHeight,
				IndexedHeight:  batch.IndexedHeight,
				IndexedBlockID: batch.IndexedBlockID,
				Partial:        batch.Partial,
				MissingBlocks:  batch.MissingBlocks,
				Totals:         batch.Totals,
			}); merr == nil {
				earningsRaw = b
			}
		}
	}
	envelope["earnings"] = earningsRaw
	merged, err := json.Marshal(envelope)
	if err != nil || len(merged) > minerListMaxBodyBytes {
		return raw
	}
	return merged
}

                                                                              
                                                                           
                                                                                    
                                                                                     
                                          
func (s *server) handleMinerLifecycle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	for key, values := range q {
		if (key != "node" && key != "address" && key != "tx_id") || len(values) != 1 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "unsupported or duplicate query parameter"})
			return
		}
	}
	address, txID := q.Get("address"), q.Get("tx_id")
	if (address != "" && !minerlifecycle.ValidAddress(address)) || !minerlifecycle.ValidTxID(txID) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid address or tx_id"})
		return
	}
	node, ok := s.resolveNode(q.Get("node"))
	if !ok {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "configured node is required"})
		return
	}
	endpoint := &url.URL{Scheme: "https", Host: node, Path: "/miner/status", RawQuery: url.Values{"address": {address}, "tx_id": {txID}}.Encode()}
	ctx, cancel := context.WithTimeout(r.Context(), s.timeoutOrDefault())
	defer cancel()
	if address == "" && txID == "" {
		body, err := s.minerListCacheInstance().GetOrLoadWithTTL(ctx, "status|"+node, func(_ context.Context) ([]byte, int64, time.Duration, error) {
			fillCtx, fillCancel := context.WithTimeout(s.summaryFillBaseCtx(), s.timeoutOrDefault())
			defer fillCancel()
			req, err := http.NewRequestWithContext(fillCtx, http.MethodGet, endpoint.String(), nil)
			if err != nil {
				return nil, 0, 0, &minerListFetchError{status: http.StatusBadGateway, msg: "failed to build node request"}
			}
			resp, err := s.nodeDo(req)
			if err != nil {
				return nil, 0, 0, &minerListFetchError{status: http.StatusServiceUnavailable, msg: "configured node unavailable"}
			}
			defer resp.Body.Close()
			raw, err := io.ReadAll(io.LimitReader(resp.Body, minerListMaxBodyBytes+1))
			if err != nil {
				return nil, 0, 0, &minerListFetchError{status: http.StatusBadGateway, msg: "failed to read node response"}
			}
			if len(raw) > minerListMaxBodyBytes {
				return nil, 0, 0, &minerListFetchError{status: http.StatusBadGateway, msg: "node response exceeds limit"}
			}
			if resp.StatusCode != http.StatusOK {
				return nil, 0, 0, &minerListFetchError{status: resp.StatusCode, rawBody: raw}
			}
			var parsed struct {
				ObservedHeight string `json:"observed_height"`
				Consistent     bool   `json:"consistent"`
				Error          string `json:"error"`
				Network        *struct {
					ProcessedHeight string `json:"processed_height"`
				} `json:"network"`
			}
			ttl := time.Duration(0)
			if json.Unmarshal(raw, &parsed) == nil && parsed.Consistent && parsed.Error == "" &&
				parsed.ObservedHeight != "" && parsed.Network != nil && parsed.Network.ProcessedHeight == parsed.ObservedHeight {
				ttl = minerNetworkStatusCacheTTL
			}
			return raw, int64(len(raw)), ttl, nil
		})
		if err != nil {
			var fe *minerListFetchError
			if errors.As(err, &fe) {
				if fe.rawBody != nil {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(fe.status)
					_, _ = w.Write(fe.rawBody)
					return
				}
				writeJSONStatus(w, fe.status, map[string]string{"error": fe.msg})
				return
			}
			if errors.Is(err, errExplorerCacheBusy) {
				writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": "miner status query busy, retry shortly"})
				return
			}
			writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": "configured node unavailable"})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		writeJSONStatus(w, http.StatusBadGateway, map[string]string{"error": "failed to build node request"})
		return
	}
	resp, err := s.nodeDo(req)
	if err != nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": "configured node unavailable"})
		return
	}
	writeBoundedNodeResponse(w, resp)
}

type minerListFetchError struct {
	status  int
	msg     string
	rawBody []byte
}

func (e *minerListFetchError) Error() string { return e.msg }

func (s *server) handleMinerList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	for key, values := range q {
		if (key != "node" && key != "state" && key != "limit" && key != "cursor") || len(values) != 1 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "unsupported or duplicate query parameter"})
			return
		}
	}
	state := q.Get("state")
	if state == "" {
		state = "all"
	}
	if !minerlifecycle.ValidListState(state) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid state filter"})
		return
	}
	limit := minerlifecycle.DefaultListLimit
	if rawLimit := q.Get("limit"); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n < 1 || n > minerlifecycle.MaxListLimit {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid limit"})
			return
		}
		limit = n
	}
	cursor := q.Get("cursor")
	if _, err := minerlifecycle.DecodeListCursor(state, cursor); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid cursor"})
		return
	}
	node, ok := s.resolveNode(q.Get("node"))
	if !ok {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "configured node is required"})
		return
	}
	holderSource := ""
	if s.indexDB != nil {
		holderSource = s.indexDB.HolderSource()
	}
	cacheKey := fmt.Sprintf("list|%s|%s|%d|%s|%s", node, state, limit, cursor, holderSource)
	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()
	body, err := s.minerListCacheInstance().GetOrLoadWithTTL(ctx, cacheKey, func(loadCtx context.Context) ([]byte, int64, time.Duration, error) {
		params := url.Values{"state": {state}, "limit": {strconv.Itoa(limit)}}
		if cursor != "" {
			params.Set("cursor", cursor)
		}
		endpoint := &url.URL{Scheme: "https", Host: node, Path: "/miner/list", RawQuery: params.Encode()}
		req, err := http.NewRequestWithContext(loadCtx, http.MethodGet, endpoint.String(), nil)
		if err != nil {
			return nil, 0, 0, &minerListFetchError{status: http.StatusBadGateway, msg: "failed to build node request"}
		}
		resp, err := s.nodeDo(req)
		if err != nil {
			return nil, 0, 0, &minerListFetchError{status: http.StatusServiceUnavailable, msg: "configured node unavailable"}
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, minerListMaxBodyBytes+1))
		if err != nil {
			return nil, 0, 0, &minerListFetchError{status: http.StatusBadGateway, msg: "failed to read node response"}
		}
		if len(raw) > minerListMaxBodyBytes {
			return nil, 0, 0, &minerListFetchError{status: http.StatusBadGateway, msg: "node response exceeds limit"}
		}
		if resp.StatusCode != http.StatusOK {
			status := http.StatusBadGateway
			if resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusBadRequest {
				status = resp.StatusCode
			}
			return nil, 0, 0, &minerListFetchError{status: status, msg: "configured node unavailable"}
		}
		var parsed struct {
			Consistent bool   `json:"consistent"`
			Error      string `json:"error"`
			Items      []struct {
				Address string `json:"address"`
			} `json:"items"`
		}
		ttl := time.Duration(0)
		if json.Unmarshal(raw, &parsed) == nil && parsed.Consistent && parsed.Error == "" {
			addrs := make([]string, 0, len(parsed.Items))
			for _, item := range parsed.Items {
				if minerlifecycle.ValidAddress(item.Address) {
					addrs = append(addrs, item.Address)
				}
			}
			raw = s.enrichMinerListEarnings(loadCtx, raw, addrs)
			ttl = minerListCacheTTL
		}
		return raw, int64(len(raw)), ttl, nil
	})
	if err != nil {
		var fe *minerListFetchError
		if errors.As(err, &fe) {
			writeJSONStatus(w, fe.status, map[string]string{"error": fe.msg})
			return
		}
		if errors.Is(err, errExplorerCacheBusy) {
			writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": "miner list query busy, retry shortly"})
			return
		}
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": "configured node unavailable"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
