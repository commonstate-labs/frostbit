package main

import (
	"context"
	"dex/pb"
	"dex/protocol"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"

	"google.golang.org/protobuf/proto"
)

type sessionSubmitTxResponse struct {
	Ok            bool   `json:"ok"`
	TxID          string `json:"tx_id,omitempty"`
	PreviewTicket string `json:"preview_ticket,omitempty"`
	Error         string `json:"error,omitempty"`
}

func classifyAccountType(address string) string {
	switch {
	case protocol.IsCanonicalPQAddress(address):
		return "pq"
	case protocol.IsSessionAddress(address):
		return "session"
	case protocol.IsCanonicalEVMAddress(address):
		return "evm"
	default:
		return ""
	}
}

                                                   
                                                                                                
                                                                                                                  
func (s *server) handleSessionSubmitTx(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req walletSubmitTxRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, sessionSubmitTxResponse{Error: "invalid request: " + err.Error()})
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeJSON(w, sessionSubmitTxResponse{Error: "invalid request: unexpected trailing JSON data"})
		return
	}
	if !s.pinConfiguredWalletRequest(w, r, &req.Node) {
		return
	}

	txBytes, err := base64.StdEncoding.DecodeString(req.Tx)
	if err != nil {
		writeJSON(w, sessionSubmitTxResponse{Error: "invalid base64: " + err.Error()})
		return
	}
	var anyTx pb.AnyTx
	if err := proto.Unmarshal(txBytes, &anyTx); err != nil {
		writeJSON(w, sessionSubmitTxResponse{Error: "invalid AnyTx protobuf: " + err.Error()})
		return
	}
	if !protocol.IsSessionAddress(anyTx.GetBase().GetFromAddress()) {
		writeJSON(w, sessionSubmitTxResponse{Error: "session submit requires a canonical session:<id> from_address"})
		return
	}
	if !protocol.IsSessionAllowedTxKind(anyTx.GetKind()) {
		writeJSON(w, sessionSubmitTxResponse{Error: "transaction kind is not allowed for session keys"})
		return
	}

	node := s.pickNode(req.Node)
	if node == "" {
		writeJSON(w, sessionSubmitTxResponse{Error: "no node available"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.effectiveSubmitTimeout())
	defer cancel()
	ticket, err := s.relayWalletWithPreview(ctx, node, txBytes, true)
	if err != nil {
		writeJSON(w, sessionSubmitTxResponse{Error: err.Error()})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, sessionSubmitTxResponse{Ok: true, TxID: anyTx.GetTxId(), PreviewTicket: ticket})
}
