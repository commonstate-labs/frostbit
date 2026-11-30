package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"dex/minerlifecycle"
	"dex/pb"
)

                                                                             
                                                                         
func (hm *HandlerManager) HandleMinerLifecycle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	for key, values := range r.URL.Query() {
		if (key != "address" && key != "tx_id") || len(values) != 1 {
			http.Error(w, "unsupported or duplicate query parameter", http.StatusBadRequest)
			return
		}
	}
	address, txID := r.URL.Query().Get("address"), r.URL.Query().Get("tx_id")
	if address == "" {
		address = hm.address
	}
	if !minerlifecycle.ValidAddress(address) || !minerlifecycle.ValidTxID(txID) {
		http.Error(w, "invalid address or tx_id", http.StatusBadRequest)
		return
	}
	if hm.dbManager == nil || hm.consensusManager == nil {
		http.Error(w, "finalized runtime unavailable", http.StatusServiceUnavailable)
		return
	}
	opts := minerlifecycle.Options{ChainID: pb.GetDefaultChainID(), NodeAddress: hm.address,
		Accepted: func() (string, uint64) {
			id, height := hm.consensusManager.GetLastAccepted()
			return string(id), height
		},
		Pending: func(owner string) (minerlifecycle.Pending, error) {
			if hm.txPool == nil {
				return minerlifecycle.Pending{}, fmt.Errorf("transaction pool unavailable")
			}
			status, err := hm.txPool.AccountPendingStatus(owner)
			if err != nil {
				return minerlifecycle.Pending{}, err
			}
			return minerlifecycle.Pending{Available: true, FinalizedNonce: strconv.FormatUint(status.FinalizedNonce, 10), NextNonce: strconv.FormatUint(status.NextNonce, 10), Count: status.Count, Full: status.Full()}, nil
		},
	}
	if hm.peerGate != nil {
		if tracker, ok := hm.peerGate.livenessTracker.(interface{ FreezeBlocksFor(bool) uint64 }); ok {
			opts.FreezeBlocks = tracker.FreezeBlocksFor(false)
			opts.KickedFreezeBlocks = tracker.FreezeBlocksFor(true)
		} else if tracker, ok := hm.peerGate.livenessTracker.(interface{ FreezeBlocks() uint64 }); ok {
			opts.FreezeBlocks = tracker.FreezeBlocks()
		}
	}
	result := hm.minerLifecycle.Read(hm.dbManager, address, txID, opts)
	_ = json.NewEncoder(w).Encode(result)
}

                                                                                
func (hm *HandlerManager) HandleMinerList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	for key, values := range q {
		if (key != "state" && key != "limit" && key != "cursor") || len(values) != 1 {
			http.Error(w, "unsupported or duplicate query parameter", http.StatusBadRequest)
			return
		}
	}
	state := q.Get("state")
	if state == "" {
		state = "all"
	}
	if !minerlifecycle.ValidListState(state) {
		http.Error(w, "invalid state filter", http.StatusBadRequest)
		return
	}
	limit := minerlifecycle.DefaultListLimit
	if rawLimit := q.Get("limit"); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n < 1 || n > minerlifecycle.MaxListLimit {
			http.Error(w, "invalid limit", http.StatusBadRequest)
			return
		}
		limit = n
	}
	cursor := q.Get("cursor")
	if _, err := minerlifecycle.DecodeListCursor(state, cursor); err != nil {
		http.Error(w, "invalid cursor", http.StatusBadRequest)
		return
	}
	if hm.dbManager == nil || hm.consensusManager == nil {
		http.Error(w, "finalized runtime unavailable", http.StatusServiceUnavailable)
		return
	}
	opts := minerlifecycle.ListOptions{
		Options: minerlifecycle.Options{
			ChainID:     pb.GetDefaultChainID(),
			NodeAddress: hm.address,
			Accepted: func() (string, uint64) {
				id, height := hm.consensusManager.GetLastAccepted()
				return string(id), height
			},
		},
		State:  state,
		Limit:  limit,
		Cursor: cursor,
	}
	result := hm.minerLifecycle.List(hm.dbManager, opts)
	_ = json.NewEncoder(w).Encode(result)
}
