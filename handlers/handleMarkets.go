package handlers

import (
	"dex/assetid"
	"dex/interfaces"
	"dex/keys"
	"dex/protocol"
	"encoding/base64"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

const marketDirectoryLimit = 4096

type marketDirectoryEntry struct {
	Pair       string `json:"pair"`
	BaseToken  string `json:"base_token"`
	QuoteToken string `json:"quote_token"`
}

                                                     
func (hm *HandlerManager) HandleSpotMarkets(w http.ResponseWriter, r *http.Request) {
	hm.handleRegisteredMarkets(w, r, "spot", keys.KeySpotMarketConfigPrefix())
}

func (hm *HandlerManager) handleRegisteredMarkets(w http.ResponseWriter, r *http.Request, kind, prefix string) {
	q := r.URL.Query()
	if q.Has("limit") || q.Has("cursor") {
		handleMarketPage(w, r, prefix, hm.dbManager.ScanKVWithLimitOrderedAfter, hm.dbManager.GetKVs)
		return
	}
	writeMarketDirectory(w, hm.dbManager.ScanKVWithLimitOrdered, kind, prefix)
}

type registeredMarketPage struct {
	Markets    []marketDirectoryEntry `json:"markets"`
	NextCursor string                 `json:"next_cursor,omitempty"`
	Tokens     *[]tokenSummary        `json:"tokens,omitempty"`
}

func handleMarketPage(w http.ResponseWriter, r *http.Request, prefix string, scan tokenOrderedScanAfterFunc, getMany func([]string) (map[string][]byte, error)) {
	const maxCursorBytes = 12 << 10
	q := r.URL.Query()
	limit := 256
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > marketDirectoryLimit {
			writeJSONStatusError(w, http.StatusBadRequest, "invalid market page limit")
			return
		}
		limit = n
	}
	includeTokens := q.Get("include_tokens") == "1"
	if q.Has("include_tokens") && (!includeTokens || limit > 512) {
		writeJSONStatusError(w, http.StatusBadRequest, "include_tokens=1 requires a page limit of at most 512")
		return
	}
	startAfter := ""
	if cursor := q.Get("cursor"); cursor != "" {
		if len(cursor) > maxCursorBytes {
			writeJSONStatusError(w, http.StatusBadRequest, "invalid market cursor")
			return
		}
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || !strings.HasPrefix(string(raw), prefix) {
			writeJSONStatusError(w, http.StatusBadRequest, "invalid market cursor")
			return
		}
		startAfter = string(raw)
	}
	rows, err := scan(prefix, startAfter, limit+1, false)
	if err != nil {
		writeJSONStatusError(w, http.StatusInternalServerError, "scan registered markets: "+err.Error())
		return
	}
	page := registeredMarketPage{}
	if len(rows) > limit {
		rows = rows[:limit]
		                                                                     
		page.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(rows[limit-1].Key))
	}
	page.Markets = make([]marketDirectoryEntry, 0, len(rows))
	for _, row := range rows {
		if market, ok := decodeMarketDirectoryEntry(prefix, row); ok {
			page.Markets = append(page.Markets, market)
		}
	}
	if includeTokens {
		ids := make([]string, 0, 2*len(page.Markets))
		for _, m := range page.Markets {
			ids = append(ids, m.BaseToken, m.QuoteToken)
		}
		tokens, err := readSpotTokenSummaries(ids, getMany)
		if err != nil {
			writeJSONStatusError(w, http.StatusInternalServerError, "cannot read page asset identities")
			return
		}
		page.Tokens = &tokens
	}
	writeJSONData(w, page)
}

func decodeMarketDirectoryEntry(prefix string, row interfaces.KVPair) (marketDirectoryEntry, bool) {
	pair, ok := strings.CutPrefix(row.Key, prefix)
	if !ok {
		return marketDirectoryEntry{}, false
	}
	identity, err := protocol.DecodeMarketIdentity(pair, row.Value)
	if err != nil || !assetid.Valid(identity.BaseToken) || !assetid.Valid(identity.QuoteToken) {
		return marketDirectoryEntry{}, false
	}
	return marketDirectoryEntry{Pair: pair, BaseToken: identity.BaseToken, QuoteToken: identity.QuoteToken}, true
}

func writeMarketDirectory(w http.ResponseWriter, scan futureOrderedScanFunc, kind, prefix string) {
	rows, err := scan(prefix, marketDirectoryLimit+1, false)
	if err != nil {
		writeJSONError(w, "scan "+kind+" markets error: "+err.Error())
		return
	}
	if len(rows) > marketDirectoryLimit {
		writeJSONStatusError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("%s market directory exceeds hard limit %d", kind, marketDirectoryLimit))
		return
	}

	byPair := make(map[string]marketDirectoryEntry, len(rows))
	pairs := make([]string, 0, len(rows))
	for _, row := range rows {
		market, ok := decodeMarketDirectoryEntry(prefix, row)
		if !ok {
			continue
		}
		if _, exists := byPair[market.Pair]; exists {
			continue
		}
		byPair[market.Pair] = market
		pairs = append(pairs, market.Pair)
	}
	sort.Strings(pairs)
	markets := make([]marketDirectoryEntry, 0, len(pairs))
	for _, pair := range pairs {
		markets = append(markets, byPair[pair])
	}
	writeJSONData(w, futureMarketsResponse{Pairs: pairs, Markets: markets})
}
