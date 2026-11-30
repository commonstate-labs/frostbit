package main

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"dex/cmd/explorer/indexdb"
)

                                                                             
                                                  
func (s *server) handleAssetTransactions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	fail := func(status int, code, message string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		writeJSON(w, map[string]string{"code": code, "error": message})
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		fail(http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "GET required")
		return
	}
	if len(r.URL.RawQuery) > 4096 {
		fail(http.StatusBadRequest, "INVALID_QUERY", "query is too long")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		fail(http.StatusBadRequest, "INVALID_QUERY", "invalid query encoding")
		return
	}
	for key, values := range query {
		if len(values) != 1 || (key != "asset_id" && key != "cursor" && key != "limit") {
			fail(http.StatusBadRequest, "INVALID_QUERY", "invalid or repeated query parameter")
			return
		}
	}
	limit := indexdb.HolderPageDefault
	if raw, ok := query["limit"]; ok {
		if len(raw[0]) > 3 || raw[0] == "" {
			err = indexdb.ErrInvalidHolderQuery
		} else {
			limit, err = strconv.Atoi(raw[0])
		}
	}
	asset, cursor := query.Get("asset_id"), query.Get("cursor")
	if err != nil || limit < 1 || limit > indexdb.HolderPageMaximum || !indexdb.ValidHolderAssetID(asset) {
		fail(http.StatusBadRequest, "INVALID_QUERY", "asset_id and limit (1..200) are required to be valid")
		return
	}
	if len(cursor) > 2048 {
		fail(http.StatusConflict, "INVALID_CURSOR", "invalid transaction cursor; restart from the first page")
		return
	}
	if s.indexDB == nil {
		fail(http.StatusServiceUnavailable, "TRANSACTIONS_NOT_READY", "asset transaction cache is not available")
		return
	}
	page, err := s.indexDB.GetAssetTransactionsPage(r.Context(), asset, cursor, limit)
	if err != nil {
		switch {
		case errors.Is(err, indexdb.ErrInvalidHolderCursor):
			fail(http.StatusConflict, "INVALID_CURSOR", "transaction cursor expired or belongs to another asset; restart from the first page")
		case errors.Is(err, indexdb.ErrInvalidHolderQuery):
			fail(http.StatusBadRequest, "INVALID_QUERY", "invalid asset transaction query")
		default:
			fail(http.StatusServiceUnavailable, "TRANSACTIONS_NOT_READY", "asset transaction cache is not available or still building")
		}
		return
	}
	writeJSON(w, struct {
		*indexdb.AssetTransactionsPage
		historyView
	}{page, s.historyView()})
}
