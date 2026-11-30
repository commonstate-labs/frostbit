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
	"time"

	"dex/minerlifecycle"
)

const (
	minerListCacheTTL       = 4 * time.Second
	minerListMaxBodyBytes   = 2 << 20
	minerListCacheEntries   = 64
	minerListCacheMaxBytes  = 2 << 20
	minerListCacheMaxFlight = 8
)

func (s *server) minerListCacheInstance() *boundedTTLCache[[]byte] {
	s.minerListCacheOnce.Do(func() {
		if s.minerListCache == nil {
			s.minerListCache = newBoundedTTLCache[[]byte](minerListCacheEntries, minerListCacheMaxBytes, minerListCacheMaxFlight)
		}
	})
	return s.minerListCache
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
	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()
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
	status int
	msg    string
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
	cacheKey := fmt.Sprintf("%s|%s|%d|%s", node, state, limit, cursor)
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
		}
		ttl := time.Duration(0)
		if json.Unmarshal(raw, &parsed) == nil && parsed.Consistent && parsed.Error == "" {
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
