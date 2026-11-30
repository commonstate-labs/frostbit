package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"dex/db"
	"dex/pb"
)

func (hm *HandlerManager) HandleAccountBalancePage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "GET required", http.StatusMethodNotAllowed)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "invalid query", http.StatusBadRequest)
		return
	}
	for key, values := range query {
		if (key != "address" && key != "cursor" && key != "limit") || len(values) != 1 {
			http.Error(w, "invalid account balance page parameters", http.StatusBadRequest)
			return
		}
	}
	limit := 128
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil {
			http.Error(w, "invalid limit", http.StatusBadRequest)
			return
		}
	}
	if hm.dbManager == nil {
		http.Error(w, "state database unavailable", http.StatusServiceUnavailable)
		return
	}
	balances, next, err := hm.dbManager.AccountBalancePage(query.Get("address"), query.Get("cursor"), limit)
	if errors.Is(err, db.ErrAccountBalancePageQuery) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, "could not read account balances", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Balances   map[string]*pb.TokenBalance `json:"balances"`
		NextCursor string                      `json:"next_cursor,omitempty"`
	}{balances, next})
}
