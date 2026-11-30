package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"

	"dex/frost/guardian"
	frostruntime "dex/frost/runtime"
	"dex/frost/runtime/adapters"
)

                                                                             
                                                                             
func (hm *HandlerManager) BindFrostGuardianNetwork(networkChainID uint64) error {
	if hm == nil || hm.dbManager == nil || networkChainID == 0 {
		return fmt.Errorf("guardian finalized network identity unavailable")
	}
	reader := adapters.NewNetworkStateDBReader(hm.dbManager, networkChainID)
	if hm.frostGuardianReader.CompareAndSwap(nil, reader) {
		return nil
	}
	if hm.frostGuardianReader.Load().NetworkChainID() != networkChainID {
		return fmt.Errorf("guardian network identity is already bound")
	}
	return nil
}

                                                                               
                                                                              
func (hm *HandlerManager) HandleFrostGuardianIntent(w http.ResponseWriter, r *http.Request) {
	request, err := guardian.DecodeRequest(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	reader := hm.frostGuardianReader.Load()
	if reader == nil || reader.NetworkChainID() == 0 {
		http.Error(w, "finalized network identity unavailable", http.StatusServiceUnavailable)
		return
	}
	var intent *guardian.Intent
	if frostruntime.IsCanonicalGuardianRequest(request) {
		intent, err = frostruntime.ResolveCanonicalGuardianIntent(reader, request)
	} else {
		intent, err = frostruntime.ResolveGuardianIntent(reader, request)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(intent)
}

                                                                             
                                                  
func (hm *HandlerManager) HandleFrostGuardianPending(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET required", http.StatusMethodNotAllowed)
		return
	}
	reader := hm.frostGuardianReader.Load()
	if reader == nil || reader.NetworkChainID() == 0 {
		http.Error(w, "finalized network identity unavailable", http.StatusServiceUnavailable)
		return
	}
	requests, err := frostruntime.ListPendingGuardianRequests(reader)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(guardian.PendingResponse{NetworkChainID: reader.NetworkChainID(), Requests: requests})
}
