package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"dex/txpool"
)

                                                                            
                                                                     
func (hm *HandlerManager) HandleTxPendingStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if len(r.URL.RawQuery) > 160 || r.ContentLength > 0 || r.ContentLength < -1 {
		http.Error(w, "invalid pending status request", http.StatusBadRequest)
		return
	}
	                                                                         
	                                                                            
	                                                                           
	                                                                     
	if r.Body != nil && r.Body != http.NoBody {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1))
		if err != nil || len(body) != 0 {
			http.Error(w, "pending status request body must be empty", http.StatusBadRequest)
			return
		}
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	ids := query["tx_id"]
	if err != nil || len(query) != 1 || len(ids) != 1 || !validPendingStatusTxID(ids[0]) {
		http.Error(w, "one bounded tx_id is required", http.StatusBadRequest)
		return
	}
	txID := ids[0]
	result := txpool.PendingTransactionStatus{State: "unknown", TxID: txID, Reason: "unavailable"}
	if hm != nil && hm.txPool != nil && hm.dbManager != nil {
		result = observePendingTransaction(txID, hm.dbManager.GetLatestBlockHeight, hm.txPool.InspectPendingTransaction)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func validPendingStatusTxID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func observePendingTransaction(txID string, height func() (uint64, error), inspect func(string) txpool.PendingTransactionStatus) txpool.PendingTransactionStatus {
	unknown := func(reason string) txpool.PendingTransactionStatus {
		return txpool.PendingTransactionStatus{State: "unknown", TxID: txID, Reason: reason}
	}
	before, err := height()
	if err != nil {
		return unknown("height_unavailable")
	}
	result := inspect(txID)
	after, err := height()
	if err != nil {
		return unknown("height_unavailable")
	}
	if before != after {
		return unknown("height_changed")
	}
	result.ObservedHeight = strconv.FormatUint(after, 10)
	return result
}
