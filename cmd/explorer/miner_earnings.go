package main

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"dex/cmd/explorer/indexdb"
)

                                                                             
                                                                           
func (s *server) handleMinerEarnings(w http.ResponseWriter, r *http.Request) {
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
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		fail(http.StatusBadRequest, "INVALID_QUERY", "invalid query encoding")
		return
	}
	for key, values := range q {
		if len(values) != 1 || (key != "address" && key != "view" && key != "height" && key != "cursor" && key != "limit") {
			fail(http.StatusBadRequest, "INVALID_QUERY", "invalid or repeated query parameter")
			return
		}
	}
	limit := 20
	if values, ok := q["limit"]; ok {
		if len(values[0]) > 3 || values[0] == "" {
			err = indexdb.ErrInvalidMinerEarningsQuery
		} else {
			limit, err = strconv.Atoi(values[0])
		}
	}
	if err != nil || limit < 1 || limit > indexdb.MinerEarningsPageMaximum {
		fail(http.StatusBadRequest, "INVALID_QUERY", "limit must be in 1..100")
		return
	}
	view := q.Get("view")
	if view == "" {
		view = "summary"
	}
	if s.indexDB == nil {
		fail(http.StatusServiceUnavailable, "EARNINGS_NOT_READY", "miner earnings have not been indexed yet")
		return
	}
	page, err := s.indexDB.GetMinerEarningsPage(r.Context(), q.Get("address"), view, q.Get("height"), q.Get("cursor"), limit)
	if err != nil {
		switch {
		case errors.Is(err, indexdb.ErrInvalidMinerEarningsQuery):
			fail(http.StatusBadRequest, "INVALID_QUERY", "invalid miner earnings query")
		case errors.Is(err, indexdb.ErrInvalidMinerEarningsCursor):
			fail(http.StatusConflict, "INVALID_CURSOR", "cursor expired or belongs to another miner or view; restart from the first page")
		default:
			fail(http.StatusServiceUnavailable, "EARNINGS_NOT_READY", "miner earnings are unavailable for the current indexed source")
		}
		return
	}
	writeJSON(w, struct {
		*indexdb.MinerEarningsPage
		historyView
	}{page, s.historyView()})
}
