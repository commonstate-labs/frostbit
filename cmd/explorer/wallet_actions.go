package main

import (
	"context"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"encoding/hex"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
)

const walletActionJSONLimit = 16 << 10

type walletActionPrepareRequest struct {
	Node    string            `json:"node"`
	Account string            `json:"account"`
	Action  string            `json:"action"`
	Fields  map[string]string `json:"fields"`
}

type walletActionSubmitRequest struct {
	Node      string                             `json:"node"`
	Intent    txverify.Local20WalletActionIntent `json:"intent"`
	Signature string                             `json:"signature"`
}

func (s *server) handleWalletActionPrepare(w http.ResponseWriter, r *http.Request) {
	if !s.checkLocal20WalletRequest(w, r) {
		return
	}
	var req walletActionPrepareRequest
	if !readLocal20WalletRequest(w, r, &req, walletActionJSONLimit) {
		return
	}
	node, allowed := s.resolveLocal20WalletNode(r.Host, req.Node)
	if !allowed {
		walletWitnessError(w, http.StatusBadRequest, "an approved Local20 node is required")
		return
	}
	req.Node = node
	intent := txverify.Local20WalletActionIntent{
		Account: req.Account, Action: req.Action, Fields: req.Fields, Nonce: "0", ValidUntilHeight: "1",
	}
	if _, err := txverify.WalletActionDigestForChain(s.chainID, intent); err != nil {
		walletWitnessError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.effectiveSubmitTimeout())
	defer cancel()
	height, status, msg := s.validateWalletWitnessPassEvidence(ctx, req.Node, intent)
	if status != 0 {
		walletWitnessError(w, status, msg)
		return
	}
	requiresNonce, _ := txverify.Local20WalletActionRequiresNonce(req.Action)
	if requiresNonce {
		var nonce struct {
			Pending string `json:"pending"`
		}
		if err := s.readWalletWitnessNodeJSON(ctx, req.Node, "/local20/evm/nonce", url.Values{"address": {req.Account}}, &nonce); err != nil {
			walletWitnessError(w, http.StatusBadGateway, "could not read authoritative pending nonce")
			return
		}
		intent.Nonce = nonce.Pending
	}
	if height == nil {
		var err error
		height, err = s.fetchHeight(ctx, req.Node)
		if err != nil {
			walletWitnessError(w, http.StatusBadGateway, "could not read finalized height")
			return
		}
	}
	if height.GetLastAcceptedHeight() > math.MaxUint64-pb.Local20WitnessStakeWindow {
		walletWitnessError(w, http.StatusBadGateway, "could not read finalized height")
		return
	}
	if !protocol.V11Active(s.chainID, height.GetLastAcceptedHeight()+1) {
		isV11 := strings.HasPrefix(req.Action, "session_") || protocol.IsCanonicalPQAddress(strings.TrimSpace(req.Account))
		for _, v := range req.Fields {
			if isV11 || protocol.IsCanonicalPQAddress(strings.TrimSpace(v)) {
				isV11 = true
				break
			}
		}
		if isV11 {
			walletWitnessError(w, http.StatusBadRequest, "v1.1 features are not active at this chain or block height")
			return
		}
	}
	intent.ValidUntilHeight = strconv.FormatUint(height.GetLastAcceptedHeight()+pb.Local20WitnessStakeWindow, 10)
	if _, err := txverify.WalletActionDigestForChain(s.chainID, intent); err != nil {
		walletWitnessError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, map[string]string{"nonce": intent.Nonce, "valid_until_height": intent.ValidUntilHeight})
}

func (s *server) handleWalletActionSubmit(w http.ResponseWriter, r *http.Request) {
	if !s.checkLocal20WalletRequest(w, r) {
		return
	}
	var req walletActionSubmitRequest
	if !readLocal20WalletRequest(w, r, &req, walletActionJSONLimit) {
		return
	}
	node, allowed := s.resolveLocal20WalletNode(r.Host, req.Node)
	if !allowed {
		walletWitnessError(w, http.StatusBadRequest, "an approved Local20 node is required")
		return
	}
	req.Node = node
	if len(req.Signature) != 132 || !strings.HasPrefix(req.Signature, "0x") {
		walletWitnessError(w, http.StatusBadRequest, "invalid wallet signature encoding")
		return
	}
	signature, err := hex.DecodeString(req.Signature[2:])
	if err != nil {
		walletWitnessError(w, http.StatusBadRequest, "invalid wallet signature encoding")
		return
	}
	if signature[64] <= 1 {
		signature[64] += 27
	}
	tx, err := txverify.BuildWalletActionForChain(s.chainID, req.Intent, signature)
	if err != nil {
		walletWitnessError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.effectiveSubmitTimeout())
	defer cancel()
	height, status, msg := s.validateWalletWitnessPassEvidence(ctx, req.Node, req.Intent)
	if status != 0 {
		walletWitnessError(w, status, msg)
		return
	}
	if height == nil {
		height, err = s.fetchHeight(ctx, req.Node)
		if err != nil {
			walletWitnessError(w, http.StatusBadGateway, "could not read finalized height")
			return
		}
	}
	txID := tx.GetTxId()
	result := map[string]string{"tx_id": txID}
	until, latest := pb.TxLastValidHeight(tx), height.GetLastAcceptedHeight()
	if latest == ^uint64(0) || (txverify.IsV11GatedTransaction(tx) && !protocol.V11Active(s.chainID, latest+1)) {
		walletWitnessError(w, http.StatusBadRequest, "v1.1 features are not active at this chain or block height")
		return
	}
	if until <= latest || until-latest > pb.Local20WitnessStakeWindow {
		if !s.knownLocal20WalletTx(ctx, req.Node, txID) {
			walletWitnessError(w, http.StatusConflict, "wallet action expired or outside the Local20 validity window")
			return
		}
	} else {
		raw, err := proto.Marshal(tx)
		if err != nil {
			walletWitnessError(w, http.StatusInternalServerError, "could not encode wallet action")
			return
		}
		ticket, err := s.relayWalletWithPreview(ctx, req.Node, raw, tx.GetOrderTx() != nil || tx.GetFutureOrderTx() != nil || tx.GetFutureOrderCancelTx() != nil)
		if err != nil && !s.knownLocal20WalletTx(ctx, req.Node, txID) {
			walletWitnessError(w, http.StatusConflict, err.Error())
			return
		}
		if ticket != "" {
			w.Header().Set("Cache-Control", "no-store")
			result["preview_ticket"] = ticket
		}
	}
	writeJSON(w, result)
}

func (s *server) validateWalletWitnessPassEvidence(ctx context.Context, node string, intent txverify.Local20WalletActionIntent) (*pb.HeightResponse, int, string) {
	if intent.Action != "witness_vote" || intent.Fields["vote"] != "PASS" {
		return nil, 0, ""
	}
	requestID := strings.TrimSpace(intent.Fields["requestId"])
	if requestID == "" {
		return nil, http.StatusBadRequest, "missing witness request id"
	}
	var resp pb.RechargeRequestList
	if err := s.fetchProto(ctx, node, "/witness/requests?request_id="+url.QueryEscape(requestID), nil, &resp); err != nil {
		return nil, http.StatusBadGateway, "could not read witness request for evidence validation"
	}
	var target *pb.RechargeRequest
	for _, item := range resp.Requests {
		if item != nil && item.RequestId == requestID {
			target = item
			break
		}
	}
	if target == nil {
		return nil, http.StatusBadRequest, "witness request not found"
	}
	rechargeHeight, err1 := strconv.ParseUint(intent.Fields["rechargeBlockHeight"], 10, 64)
	referenceHeight, err2 := strconv.ParseUint(intent.Fields["referenceBlockHeight"], 10, 64)
	if err1 != nil || err2 != nil {
		return nil, http.StatusBadRequest, "invalid evidence block height"
	}
	rechargeHash, referenceHash := intent.Fields["rechargeBlockHash"], intent.Fields["referenceBlockHash"]
	legacyK := protocol.RechargeEvidenceDepthK(target.NativeChain)
	if legacyK == 0 {
		return nil, http.StatusBadRequest, "recharge evidence is unsupported for chain " + strconv.Quote(target.NativeChain)
	}
	if err := protocol.ValidateRechargeEvidenceShape(rechargeHeight, rechargeHash, referenceHeight, referenceHash); err != nil {
		return nil, http.StatusBadRequest, err.Error()
	}
	if err := protocol.CanonicalExternalBlockHash(target.NativeChain, rechargeHash); err != nil {
		return nil, http.StatusBadRequest, err.Error()
	}
	if err := protocol.CanonicalExternalBlockHash(target.NativeChain, referenceHash); err != nil {
		return nil, http.StatusBadRequest, err.Error()
	}
	depth := referenceHeight - rechargeHeight + 1
	var heightResp *pb.HeightResponse
	var currentHeight uint64
	if depth < legacyK && protocol.IsFinalizedEvidenceDepthChain(target.NativeChain) && protocol.FinalizedEvidenceDepthActivationHeight(s.chainID) > 0 {
		h, err := s.fetchHeight(ctx, node)
		if err != nil {
			return nil, http.StatusBadGateway, "could not read finalized height"
		}
		heightResp, currentHeight = h, h.GetLastAcceptedHeight()
	}
	if err := protocol.ValidateRechargeEvidenceAt(s.chainID, currentHeight, target.NativeChain, rechargeHeight, rechargeHash, referenceHeight, referenceHash); err != nil {
		return nil, http.StatusBadRequest, err.Error()
	}
	return heightResp, 0, ""
}
