package handlers

import (
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/ethereum/go-ethereum/common"
)

func local20EVMRoute(method string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !protocol.ExternalWalletActive(pb.GetDefaultChainID()) {
			http.NotFound(w, r)
			return
		}
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || !net.ParseIP(host).IsLoopback() || !explorerServiceAuthorized(r, true) {
			http.Error(w, "local Explorer service required", http.StatusForbidden)
			return
		}
		if r.Method != method {
			w.Header().Set("Allow", method)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		next(w, r)
	}
}

func (hm *HandlerManager) handleLocal20EVMNonce(w http.ResponseWriter, r *http.Request) {
	address := r.URL.Query().Get("address")
	if len(address) != 42 || !strings.HasPrefix(address, "0x") || !common.IsHexAddress(address) {
		http.Error(w, "invalid 0x address", http.StatusBadRequest)
		return
	}
	status, err := hm.txPool.AccountPendingStatus(strings.ToLower(address))
	if err != nil {
		http.Error(w, "could not read account nonce", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"latest":  strconv.FormatUint(status.FinalizedNonce, 10),
		"pending": strconv.FormatUint(status.NextNonce, 10),
	})
}

func (hm *HandlerManager) handleLocal20EVMSubmit(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, pb.MaxLocal20EVMRawTxSize))
	if err != nil {
		http.Error(w, "invalid or oversized raw transaction", http.StatusBadRequest)
		return
	}
	_, height := hm.consensusManager.GetLastAccepted()
	if height == ^uint64(0) {
		http.Error(w, "finalized block height cannot advance", http.StatusServiceUnavailable)
		return
	}
	tx, err := txverify.ProjectLocal20EVMTransferAtHeight(raw, pb.GetDefaultChainID(), height+1)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	id := tx.GetTxId()
	err = hm.txPool.SubmitTxAndWait(r.Context(), tx, "127.0.0.1", func(string) {
		hm.senderManager.BroadcastTx(tx)
	})
	if err != nil && hm.txPool.GetTransactionById(id) == nil {
		                                                                              
		if _, receiptErr := hm.dbManager.GetTxReceipt(id); receiptErr != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"hash": id})
}
