package main

import (
	"dex/protocol"
	"encoding/json"
	"net/http"
	"net/url"
)

type marketOrientationResponse struct {
	Pair       string             `json:"pair"`
	BaseToken  string             `json:"base_token"`
	QuoteToken string             `json:"quote_token"`
	Tokens     []tradingPairToken `json:"tokens"`
}

func (s *server) handleMarketOrientation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSONStatus(w, http.StatusMethodNotAllowed, APIError{Error: "method not allowed"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if len(r.URL.RawQuery) > 25*1024 {
		writeJSONStatus(w, http.StatusBadRequest, APIError{Error: "market query exceeds limit"})
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 3 || len(query["node"]) != 1 || len(query["asset_a"]) != 1 || len(query["asset_b"]) != 1 {
		writeJSONStatus(w, http.StatusBadRequest, APIError{Error: "node, asset_a and asset_b are required"})
		return
	}
	if _, err := protocol.NewMarketIdentity(query.Get("asset_a"), query.Get("asset_b")); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, APIError{Error: err.Error()})
		return
	}
	rawNode := query.Get("node")
	node := s.pickNode(rawNode)
	if node == "" {
		writeJSONStatus(w, http.StatusBadRequest, APIError{Error: "missing or disallowed node parameter"})
		return
	}
	iconNode := tokenIconNodeParam(rawNode, node)
	query.Del("node")
	endpoint := url.URL{Scheme: "https", Host: node, Path: "/market/orientation", RawQuery: query.Encode()}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint.String(), nil)
	if err != nil {
		writeJSONStatus(w, http.StatusInternalServerError, APIError{Error: "failed to create market request"})
		return
	}
	resp, err := s.nodeDo(req)
	if err != nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, APIError{Error: "market node unavailable"})
		return
	}
	if resp.StatusCode != http.StatusOK {
		writeBoundedNodeResponse(w, resp)
		return
	}
	defer resp.Body.Close()
	body, err := readResponseBody(resp)
	if err != nil {
		writeJSONStatus(w, http.StatusBadGateway, APIError{Error: "unable to read market response"})
		return
	}
	var result marketOrientationResponse
	if json.Unmarshal(body, &result) != nil || len(result.Tokens) != 2 {
		writeJSONStatus(w, http.StatusBadGateway, APIError{Error: "invalid market response"})
		return
	}
	for i, token := range result.Tokens {
		result.Tokens[i] = tokenWithIconURL(iconNode, token)
	}
	writeJSON(w, result)
}
