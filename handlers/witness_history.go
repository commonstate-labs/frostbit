package handlers

import (
	"dex/db"
	"dex/utils"
	"dex/witness"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

var witnessHistorySearch = regexp.MustCompile(`^[A-Za-z0-9_:-]{1,256}$`)
var witnessHistoryChain = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

func (hm *HandlerManager) HandleWitnessHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	q := r.URL.Query()
	allowed := map[string]bool{"owner": true, "role": true, "stage": true, "chain": true, "mine": true, "search": true, "cursor": true, "limit": true}
	for k, v := range q {
		if !allowed[k] || len(v) != 1 {
			http.Error(w, "invalid query parameter", 400)
			return
		}
	}
	f := witness.HistoryFilter{Owner: strings.ToLower(q.Get("owner")), Role: q.Get("role"), Stage: q.Get("stage"), Chain: strings.ToLower(q.Get("chain")), Mine: q.Get("mine"), Search: strings.TrimSpace(q.Get("search"))}
	member := func(v string, values ...string) bool {
		if v == "" {
			return true
		}
		for _, s := range values {
			if v == s {
				return true
			}
		}
		return false
	}
	if !utils.IsDexAddress(f.Owner) || !member(f.Role, "witness", "arbitrator", "court") || !member(f.Stage, "pending", "witness", "publicity", "arbitration", "court", "finalized", "rejected", "shelved") || !member(f.Mine, "todo", "voted", "waiting", "closed") || f.Chain != "" && !witnessHistoryChain.MatchString(f.Chain) || f.Search != "" && !witnessHistorySearch.MatchString(f.Search) {
		http.Error(w, "invalid history filter", 400)
		return
	}
	limit := 20
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > 100 {
			http.Error(w, "invalid limit", 400)
			return
		}
		limit = n
	}
	page, err := hm.dbManager.QueryWitnessHistory(f, q.Get("cursor"), limit)
	if err != nil {
		code := http.StatusServiceUnavailable
		if errors.Is(err, db.ErrWitnessHistoryCursor) {
			code = http.StatusBadRequest
		}
		http.Error(w, err.Error(), code)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(page)
}

                                                                             
func (hm *HandlerManager) HandleWitnessHistoryDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	q := r.URL.Query()
	owner := strings.ToLower(q.Get("owner"))
	id := q.Get("request_id")
	if len(q) != 2 || len(q["owner"]) != 1 || len(q["request_id"]) != 1 || !utils.IsDexAddress(owner) || !witnessHistorySearch.MatchString(id) {
		http.Error(w, "invalid history detail query", 400)
		return
	}
	src, err := hm.dbManager.WitnessHistoryDetail(owner, id)
	if err != nil {
		http.Error(w, "history detail unavailable: "+err.Error(), 503)
		return
	}
	if src == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(src)
}
