package main

import (
	"context"
	"dex/assetid"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"google.golang.org/protobuf/proto"
)

const walletWitnessJSONLimit = 4 << 10

type walletWitnessPrepareRequest struct {
	Node    string `json:"node"`
	Address string `json:"address"`
	Amount  string `json:"amount"`
}

type walletWitnessSubmitRequest struct {
	Node      string                             `json:"node"`
	Intent    txverify.Local20WitnessStakeIntent `json:"intent"`
	Signature string                             `json:"signature"`
}

func walletWitnessError(w http.ResponseWriter, status int, message string) {
	writeJSONStatus(w, status, map[string]string{"error": message})
}

func (s *server) checkLocal20WalletRequest(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	if !protocol.ExternalWalletActive(s.chainID) {
		walletWitnessError(w, http.StatusNotFound, "external wallet transactions are unavailable on this chain")
		return false
	}
	if s.walletDeployment != nil {
		if !s.walletDeployment.acceptsRequest(r) {
			walletWitnessError(w, http.StatusForbidden, "the configured wallet origin is required")
			return false
		}
	} else if !isLoopbackRemote(r.RemoteAddr) || !isLoopbackListenAddress(r.Host) {
		walletWitnessError(w, http.StatusForbidden, "a loopback Explorer connection is required")
		return false
	}
	if s.walletDeployment == nil {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != scheme+"://"+r.Host {
			walletWitnessError(w, http.StatusForbidden, "a same-origin Explorer request is required")
			return false
		}
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		walletWitnessError(w, http.StatusMethodNotAllowed, "method not allowed")
		return false
	}
	return true
}

func readLocal20WalletRequest(w http.ResponseWriter, r *http.Request, destination any, limit int64) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(destination)
	if err == nil {
		err = decoder.Decode(&struct{}{})
		if errors.Is(err, io.EOF) {
			return true
		}
	}
	var oversized *http.MaxBytesError
	if errors.As(err, &oversized) {
		walletWitnessError(w, http.StatusRequestEntityTooLarge, "wallet request is too large")
	} else {
		walletWitnessError(w, http.StatusBadRequest, "invalid wallet request")
	}
	return false
}

func (s *server) isLocal20WalletNode(explorerHost, node string) bool {
	if s.walletDeployment != nil {
		return explorerHost == s.walletDeployment.publicHost && node == s.walletDeployment.WalletNode && s.pickNode(node) == node
	}
	_, explorerPort, err := net.SplitHostPort(explorerHost)
	if err != nil {
		return false
	}
	var first, last int
	nodeHost := "127.0.0.1"
	switch explorerPort {
	case "18548":
		first, last = 16000, 16019
	case "22548":
		first, last = 22600, 22603
	case "22558":
		                                                                       
		                                                         
		nodeHost, first, last = "192.168.1.4", 24600, 24621
	default:
		return false
	}
	host, port, err := net.SplitHostPort(node)
	if err != nil || host != nodeHost {
		return false
	}
	number, err := strconv.Atoi(port)
	return err == nil && number >= first && number <= last && strconv.Itoa(number) == port && s.pickNode(node) == node
}

func walletWitnessAmount(raw string) *big.Int {
	if len(raw) == 0 || len(raw) > 78 {
		return nil
	}
	amount, ok := new(big.Int).SetString(raw, 10)
	if !ok || amount.Sign() < 0 || amount.BitLen() > 256 || amount.String() != raw {
		return nil
	}
	return amount
}

func (s *server) readWalletWitnessNodeJSON(ctx context.Context, node, path string, query url.Values, destination any) error {
	endpoint := url.URL{Scheme: "https", Host: node, Path: path, RawQuery: query.Encode()}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	response, err := s.nodeDo(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return &nodeHTTPStatusError{StatusCode: response.StatusCode, Message: readNodeErrorMessage(response)}
	}
	body, err := readResponseBody(response)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, destination)
}

func (s *server) handleWalletWitnessPrepare(w http.ResponseWriter, r *http.Request) {
	if !s.checkLocal20WalletRequest(w, r) {
		return
	}
	var req walletWitnessPrepareRequest
	if !readLocal20WalletRequest(w, r, &req, walletWitnessJSONLimit) {
		return
	}
	node, allowed := s.resolveLocal20WalletNode(r.Host, req.Node)
	if !allowed {
		walletWitnessError(w, http.StatusBadRequest, "an approved Local20 node is required")
		return
	}
	req.Node = node
	if len(req.Address) != 42 || !strings.HasPrefix(req.Address, "0x") || !common.IsHexAddress(req.Address) {
		walletWitnessError(w, http.StatusBadRequest, "invalid witness account")
		return
	}
	account := strings.ToLower(req.Address)
	amount := walletWitnessAmount(req.Amount)
	if amount == nil || amount.Sign() <= 0 {
		walletWitnessError(w, http.StatusBadRequest, "invalid witness stake amount")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()

	var witnessConfig struct {
		MinStake string `json:"min_stake_amount"`
	}
	if err := s.readWalletWitnessNodeJSON(ctx, req.Node, "/witness/config", nil, &witnessConfig); err != nil {
		walletWitnessError(w, http.StatusBadGateway, "could not read node witness configuration")
		return
	}
	minStake := walletWitnessAmount(witnessConfig.MinStake)
	if minStake == nil {
		walletWitnessError(w, http.StatusBadGateway, "node returned an invalid minimum witness stake")
		return
	}
	if amount.Cmp(minStake) < 0 {
		walletWitnessError(w, http.StatusConflict, "witness stake is below the node minimum")
		return
	}
	balances, err := s.fetchAccountBalances(ctx, req.Node, account)
	if err != nil {
		walletWitnessError(w, http.StatusBadGateway, "could not read available FB")
		return
	}
	fb := balances[assetid.FB]
	available := big.NewInt(0)
	                                                                        
	if raw := fb.GetBalance(); raw != "" {
		available = walletWitnessAmount(raw)
	}
	if available == nil {
		walletWitnessError(w, http.StatusBadGateway, "node returned an invalid available FB balance")
		return
	}
	if raw := fb.GetWitnessLockedBalance(); raw != "" && raw != "0" {
		if walletWitnessAmount(raw) == nil {
			walletWitnessError(w, http.StatusBadGateway, "node returned an invalid witness locked balance")
			return
		}
		walletWitnessError(w, http.StatusConflict, "witness already registered")
		return
	}
	required := new(big.Int).Add(amount, big.NewInt(protocol.MinRuntimeFeeRaw))
	if available.Cmp(required) < 0 {
		walletWitnessError(w, http.StatusConflict, "insufficient available FB for stake and fee")
		return
	}

	var nonce struct {
		Pending string `json:"pending"`
	}
	if err := s.readWalletWitnessNodeJSON(ctx, req.Node, "/local20/evm/nonce", url.Values{"address": {account}}, &nonce); err != nil {
		walletWitnessError(w, http.StatusBadGateway, "could not read authoritative pending nonce")
		return
	}
	height, err := s.fetchHeight(ctx, req.Node)
	if err != nil || height.GetLastAcceptedHeight() > math.MaxUint64-pb.Local20WitnessStakeWindow {
		walletWitnessError(w, http.StatusBadGateway, "could not read finalized height")
		return
	}
	intent := txverify.Local20WitnessStakeIntent{
		Account: account, Amount: req.Amount, Fee: strconv.FormatInt(protocol.MinRuntimeFeeRaw, 10),
		Nonce: nonce.Pending, ValidUntilHeight: strconv.FormatUint(height.GetLastAcceptedHeight()+pb.Local20WitnessStakeWindow, 10),
	}
	typedData, err := txverify.WitnessStakeTypedDataForChain(s.chainID, intent)
	if err != nil {
		walletWitnessError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, map[string]any{"intent": intent, "typed_data": typedData})
}

func (s *server) handleWalletWitnessSubmit(w http.ResponseWriter, r *http.Request) {
	if !s.checkLocal20WalletRequest(w, r) {
		return
	}
	var req walletWitnessSubmitRequest
	if !readLocal20WalletRequest(w, r, &req, walletWitnessJSONLimit) {
		return
	}
	node, allowed := s.resolveLocal20WalletNode(r.Host, req.Node)
	if !allowed {
		walletWitnessError(w, http.StatusBadRequest, "an approved Local20 node is required")
		return
	}
	req.Node = node
	if len(req.Signature) != 132 || !strings.HasPrefix(req.Signature, "0x") {
		walletWitnessError(w, http.StatusBadRequest, "invalid witness wallet signature encoding")
		return
	}
	signature, err := hex.DecodeString(req.Signature[2:])
	if err != nil {
		walletWitnessError(w, http.StatusBadRequest, "invalid witness wallet signature encoding")
		return
	}
	if signature[64] <= 1 {
		signature[64] += 27
	}
	tx, err := txverify.BuildWitnessStakeForChain(s.chainID, req.Intent, signature)
	if err != nil {
		walletWitnessError(w, http.StatusBadRequest, err.Error())
		return
	}
	txID := tx.GetTxId()

	ctx, cancel := context.WithTimeout(r.Context(), s.effectiveSubmitTimeout())
	defer cancel()
	height, err := s.fetchHeight(ctx, req.Node)
	if err != nil {
		walletWitnessError(w, http.StatusBadGateway, "could not read finalized height")
		return
	}
	until := tx.GetWitnessStakeTx().GetValidUntilHeight()
	latest := height.GetLastAcceptedHeight()
	if until <= latest || until-latest > pb.Local20WitnessStakeWindow {
		if !s.knownLocal20WalletTx(ctx, req.Node, txID) {
			walletWitnessError(w, http.StatusConflict, "witness registration expired or outside the Local20 validity window")
			return
		}
	} else {
		raw, err := proto.Marshal(tx)
		if err != nil {
			walletWitnessError(w, http.StatusInternalServerError, "could not encode witness registration")
			return
		}
		if err := s.relayWalletTx(ctx, req.Node, raw); err != nil && !s.knownLocal20WalletTx(ctx, req.Node, txID) {
			walletWitnessError(w, http.StatusConflict, err.Error())
			return
		}
	}
	                                                                       
	writeJSON(w, map[string]string{"tx_id": txID})
}

func (s *server) knownLocal20WalletTx(ctx context.Context, node, txID string) bool {
	if tx, err := s.fetchTxByID(ctx, node, txID); err == nil && tx.GetTxId() == txID {
		return true
	}
	receipt, err := s.fetchReceipt(ctx, node, txID)
	return err == nil && receipt.GetTxId() == txID
}
