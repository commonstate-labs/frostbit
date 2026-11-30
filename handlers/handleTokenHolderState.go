package handlers

import (
	"context"
	statedb "dex/stateDB"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"time"
)

type holderStateRequest struct {
	CheckpointHeight uint64 `json:"checkpoint_height"`
	Family           string `json:"family"`
	Cursor           string `json:"cursor"`
	Limit            int    `json:"limit"`
}

                                                                              
                                                                                 
func (hm *HandlerManager) HandleTokenHolderState(w http.ResponseWriter, r *http.Request) {
	if hm.Stats != nil {
		hm.Stats.RecordAPICall("HandleTokenHolderState")
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !hm.allowArchiveDataRequest(r) {
		http.Error(w, "authenticated archive service required", http.StatusForbidden)
		return
	}
	var req holderStateRequest
	if err := decodeArchiveJSONRequest(w, r, &req, false); err != nil {
		http.Error(w, "invalid holder state request", http.StatusBadRequest)
		return
	}
	_, familyErr := statedb.HolderCheckpointFamilyPrefix(req.Family)
	if familyErr != nil || req.Limit < 0 || req.Limit > statedb.HolderCheckpointMaxLimit || len(req.Cursor) > statedb.HolderCheckpointCursorMaxBytes ||
		(req.CheckpointHeight == 0 && ((req.Family != "balance" && req.Family != "spot_open_order" && req.Family != "future_open_order") || req.Cursor != "")) {
		http.Error(w, "invalid holder state parameters", http.StatusBadRequest)
		return
	}
	release, ok := hm.acquireArchiveDataServe(r)
	if !ok {
		http.Error(w, "archive service capacity exhausted", http.StatusServiceUnavailable)
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		http.Error(w, "holder state request canceled", http.StatusServiceUnavailable)
		return
	}
	if hm.dbManager == nil {
		http.Error(w, "state database unavailable", http.StatusServiceUnavailable)
		return
	}
	if req.CheckpointHeight == 0 {
		height, exists, err := hm.dbManager.GetFinalizedStateHeight()
		if err != nil || !exists || height == 0 {
			http.Error(w, "finalized state unavailable", http.StatusServiceUnavailable)
			return
		}
		if hm.consensusManager != nil {
			_, accepted := hm.consensusManager.GetLastAccepted()
			if accepted != height {
				http.Error(w, "finalization is advancing; retry bootstrap", http.StatusServiceUnavailable)
				return
			}
		}
		if err := hm.dbManager.EnsureStateCheckpoint(height); err != nil {
			http.Error(w, "checkpoint unavailable; retry bootstrap", http.StatusServiceUnavailable)
			return
		}
		req.CheckpointHeight = height
	}
	page, err := hm.dbManager.PageHolderCheckpoint(ctx, req.CheckpointHeight, req.Family, req.Cursor, req.Limit)
	if err != nil {
		if errors.Is(err, statedb.ErrInvalidHolderCheckpointQuery) {
			http.Error(w, "invalid holder state cursor", http.StatusBadRequest)
		} else if errors.Is(err, statedb.ErrNotFound) || os.IsNotExist(err) {
			http.Error(w, "checkpoint expired; restart bootstrap", http.StatusGone)
		} else {
			http.Error(w, "checkpoint unavailable; restart bootstrap", http.StatusServiceUnavailable)
		}
		return
	}
	encoded, err := json.Marshal(page)
	if err != nil || len(encoded) > statedb.HolderCheckpointMaxBytes {
		http.Error(w, "holder state response too large", http.StatusServiceUnavailable)
		return
	}
	if !hm.authorizeArchiveDataRequest(r) {
		http.Error(w, "service peer contribution proof required", http.StatusForbidden)
		return
	}
	defer beginArchiveResponse(w)()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(encoded)
}
