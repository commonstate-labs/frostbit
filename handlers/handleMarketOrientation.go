package handlers

import (
	"dex/keys"
	"dex/protocol"
	"dex/vm"
	"net/http"
	"net/url"
)

const maxMarketOrientationQuery = 25 * 1024

type marketOrientationResponse struct {
	marketDirectoryEntry
	Tokens []tokenSummary `json:"tokens"`
}

                                                                             
                                                                 
func (hm *HandlerManager) HandleMarketOrientation(w http.ResponseWriter, r *http.Request) {
	handleMarketOrientation(w, r, hm.dbManager.GetKVs)
}

func handleMarketOrientation(w http.ResponseWriter, r *http.Request, getMany func([]string) (map[string][]byte, error)) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSONStatusError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if len(r.URL.RawQuery) > maxMarketOrientationQuery {
		writeJSONStatusError(w, http.StatusBadRequest, "market query exceeds limit")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 2 || len(query["asset_a"]) != 1 || len(query["asset_b"]) != 1 {
		writeJSONStatusError(w, http.StatusBadRequest, "asset_a and asset_b are required")
		return
	}
	a, b := query.Get("asset_a"), query.Get("asset_b")
	if _, err := protocol.NewMarketIdentity(a, b); err != nil {
		writeJSONStatusError(w, http.StatusBadRequest, err.Error())
		return
	}
	aKey, bKey := keys.KeyToken(a), keys.KeyToken(b)
	rows, err := getMany([]string{aKey, bKey})
	if err != nil {
		writeJSONStatusError(w, http.StatusInternalServerError, "unable to read market assets")
		return
	}
	if rows[aKey] == nil || rows[bKey] == nil {
		writeJSONStatusError(w, http.StatusNotFound, "both market assets must be registered")
		return
	}
	aToken, err := vm.DecodeMarketAsset(a, rows[aKey])
	if err != nil {
		writeJSONStatusError(w, http.StatusInternalServerError, "invalid registered market asset")
		return
	}
	bToken, err := vm.DecodeMarketAsset(b, rows[bKey])
	if err != nil {
		writeJSONStatusError(w, http.StatusInternalServerError, "invalid registered market asset")
		return
	}
	market, err := vm.ResolveMarketAssets(aToken, bToken)
	if err != nil {
		writeJSONStatusError(w, http.StatusInternalServerError, "invalid registered market assets")
		return
	}
	if market.BaseToken == b {
		aToken, bToken = bToken, aToken
	}
	writeJSONData(w, marketOrientationResponse{
		marketDirectoryEntry: marketDirectoryEntry{Pair: market.Pair, BaseToken: market.BaseToken, QuoteToken: market.QuoteToken},
		Tokens:               []tokenSummary{summarizeToken(aToken), summarizeToken(bToken)},
	})
}
