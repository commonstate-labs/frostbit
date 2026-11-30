package main

import (
	"bytes"
	"context"
	"dex/pb"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

                                                                               
type nodeHTTPStatusError struct {
	StatusCode int
	Message    string
}

func (e *nodeHTTPStatusError) Error() string {
	return fmt.Sprintf("status %d: %s", e.StatusCode, e.Message)
}

type txPendingDiagnostics struct {
	State                string `json:"state"`
	Node                 string `json:"node"`
	TxNonce              string `json:"tx_nonce,omitempty"`
	FinalizedNonce       string `json:"finalized_nonce,omitempty"`
	PendingFirstGapNonce string `json:"pending_first_gap_nonce,omitempty"`
	ObservedHeight       string `json:"observed_height,omitempty"`
}

type nodeTxPendingStatus struct {
	State                string `json:"state"`
	TxID                 string `json:"tx_id"`
	TxNonce              string `json:"tx_nonce"`
	FinalizedNonce       string `json:"finalized_nonce"`
	PendingFirstGapNonce string `json:"pending_first_gap_nonce"`
	ObservedHeight       string `json:"observed_height"`
	Reason               string `json:"reason"`
}

const txPendingDiagnosticResponseLimit = 4 << 10

func unknownTxPendingDiagnostics(node string) *txPendingDiagnostics {
	return &txPendingDiagnostics{State: "unknown", Node: node}
}

                                                                                
                                                                                
func (s *server) fetchTxPendingDiagnostics(ctx context.Context, node string, tx *pb.AnyTx) *txPendingDiagnostics {
	unknown := unknownTxPendingDiagnostics(node)
	if tx == nil || tx.GetBase() == nil || ctx.Err() != nil {
		return unknown
	}
	endpoint := &url.URL{Scheme: "https", Host: node, Path: "/tx/pending-status", RawQuery: url.Values{"tx_id": {tx.GetTxId()}}.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return unknown
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.nodeDo(req)
	if err != nil {
		return unknown
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > txPendingDiagnosticResponseLimit {
		return unknown
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, txPendingDiagnosticResponseLimit+1))
	if err != nil || len(body) > txPendingDiagnosticResponseLimit || ctx.Err() != nil {
		return unknown
	}
	var status nodeTxPendingStatus
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&status) != nil || decoder.Decode(new(any)) != io.EOF || status.TxID != tx.GetTxId() {
		return unknown
	}
	if status.State != "waiting_previous" && status.State != "pending" {
		return unknown
	}
	txNonce, txOK := parseCanonicalNonce(status.TxNonce)
	finalized, finalizedOK := parseCanonicalNonce(status.FinalizedNonce)
	gap, gapOK := parseCanonicalNonce(status.PendingFirstGapNonce)
	_, heightOK := parseCanonicalNonce(status.ObservedHeight)
	if !txOK || !finalizedOK || !gapOK || !heightOK || txNonce != tx.GetBase().Nonce || finalized > gap || finalized > txNonce {
		return unknown
	}
	                                                                     
	                                                                  
	if (status.State == "waiting_previous") != (gap < txNonce) || gap == txNonce {
		return unknown
	}
	return &txPendingDiagnostics{
		State: status.State, Node: node, TxNonce: status.TxNonce,
		FinalizedNonce: status.FinalizedNonce, PendingFirstGapNonce: status.PendingFirstGapNonce,
		ObservedHeight: status.ObservedHeight,
	}
}

func parseCanonicalNonce(raw string) (uint64, bool) {
	value, err := strconv.ParseUint(raw, 10, 64)
	return value, err == nil && strconv.FormatUint(value, 10) == raw
}
