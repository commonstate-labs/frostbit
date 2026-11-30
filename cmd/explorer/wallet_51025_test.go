package main

import (
	"bytes"
	"dex/assetid"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/crypto"
	"google.golang.org/protobuf/proto"
)

func TestWalletActionsAndWitness51025PublicDomain(t *testing.T) {
	key, err := crypto.HexToECDSA(strings.Repeat("02", 32))
	if err != nil {
		t.Fatal(err)
	}
	account := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
	sign := func(d [32]byte) string {
		sig, err := crypto.Sign(d[:], key)
		if err != nil {
			t.Fatal(err)
		}
		sig[64] += 27
		return "0x" + hex.EncodeToString(sig)
	}
	d := &local20WalletDeployment{
		SchemaVersion: 1, ChainID: protocol.ProductionChainID,
		PublicOrigin:        "https://explorer.frostbit.org",
		WalletNode:          "203.0.113.10:6000",
		NativeEndpoint:      "https://127.0.0.1:6000",
		ExpectedNodeAddress: "0x18e543e347cf217dc43efda22667e40c22e56732",
		RPCListen:           "127.0.0.1:22556",
	}
	if err := d.validate(protocol.ProductionChainID, "127.0.0.1:22558", []string{d.WalletNode}); err != nil {
		t.Fatal(err)
	}
	defer d.close()

	var relayed pb.AnyTx
	client := &http.Client{Transport: explorerRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/local20/evm/nonce":
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"pending":"7"}`))}, nil
		case "/heightquery":
			raw, _ := proto.Marshal(&pb.HeightResponse{LastAcceptedHeight: 50, Address: d.ExpectedNodeAddress})
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(raw))}, nil
		case "/witness/config":
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"min_stake_amount":"3200000000"}`))}, nil
		case "/account/balances/page":
			raw, _ := json.Marshal(map[string]any{"balances": map[string]*pb.TokenBalance{assetid.FB: {Balance: "10000000000"}}})
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(raw))}, nil
		case "/getaccountbalances":
			raw, _ := proto.Marshal(&pb.GetAccountBalancesResponse{Balances: map[string]*pb.TokenBalance{assetid.FB: {Balance: "10000000000"}}})
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(raw))}, nil
		case "/tx":
			body, _ := io.ReadAll(r.Body)
			if err := proto.Unmarshal(body, &relayed); err != nil {
				t.Fatal(err)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok"))}, nil
		default:
			t.Fatalf("unexpected node path: %s", r.URL.Path)
			return nil, nil
		}
	})}
	s := &server{
		chainID:          protocol.ProductionChainID,
		walletDeployment: d,
		client:           client,
		gateway:          newNodeGateway(client, []string{d.WalletNode}, 4),
		timeout:          5 * time.Second,
		defaultNodes:     []string{d.WalletNode},
		allowedNodes:     map[string]struct{}{d.WalletNode: {}},
	}
	post := func(path string, payload any, handler http.HandlerFunc) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(payload)
		r := httptest.NewRequest(http.MethodPost, d.PublicOrigin+path, bytes.NewReader(raw))
		r.Host = "explorer.frostbit.org"
		r.Header.Set("Origin", d.PublicOrigin)
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}

	                                              
	fields := map[string]string{"to": "0x1234567890abcdef1234567890abcdef12345678", "asset": assetid.FB, "amount": "500"}
	prep := post("/api/wallet/action/prepare", map[string]any{"node": "auto", "account": account, "action": "transfer", "fields": fields}, s.handleWalletActionPrepare)
	if prep.Code != 200 {
		t.Fatalf("action prepare failed: %d %s", prep.Code, prep.Body.String())
	}
	var quote struct {
		Nonce string `json:"nonce"`
		Until string `json:"valid_until_height"`
	}
	_ = json.Unmarshal(prep.Body.Bytes(), &quote)
	intent := txverify.Local20WalletActionIntent{Account: account, Action: "transfer", Fields: fields, Nonce: quote.Nonce, ValidUntilHeight: quote.Until}
	                                          
	badDigest, _ := txverify.WalletActionDigestForChain(protocol.Local20ChainID, intent)
	if w := post("/api/wallet/action/submit", map[string]any{"node": "auto", "intent": intent, "signature": sign(badDigest)}, s.handleWalletActionSubmit); w.Code != 400 {
		t.Fatalf("50120 signature accepted on 51025: %d %s", w.Code, w.Body.String())
	}
	goodDigest, _ := txverify.WalletActionDigestForChain(protocol.ProductionChainID, intent)
	if w := post("/api/wallet/action/submit", map[string]any{"node": "auto", "intent": intent, "signature": sign(goodDigest)}, s.handleWalletActionSubmit); w.Code != 200 {
		t.Fatalf("51025 action submit failed: %d %s", w.Code, w.Body.String())
	}
	if err := txverify.VerifyAtHeight(&relayed, protocol.ProductionChainID, 51); err != nil {
		t.Fatalf("relayed 51025 action failed verification: %v", err)
	}

	                                                     
	wprep := post("/api/wallet/witness/prepare", map[string]any{"node": "auto", "address": account, "amount": "3200000000"}, s.handleWalletWitnessPrepare)
	if wprep.Code != 200 {
		t.Fatalf("witness prepare failed: %d %s", wprep.Code, wprep.Body.String())
	}
	var wres struct {
		Intent    txverify.Local20WitnessStakeIntent `json:"intent"`
		TypedData struct {
			Domain struct {
				Name    string `json:"name"`
				ChainID uint64 `json:"chainId"`
			} `json:"domain"`
		} `json:"typed_data"`
	}
	_ = json.Unmarshal(wprep.Body.Bytes(), &wres)
	if wres.TypedData.Domain.ChainID != protocol.ProductionChainID || wres.TypedData.Domain.Name != "FrostBit" {
		t.Fatalf("unexpected 51025 witness typed data domain: %+v", wres.TypedData.Domain)
	}
}
