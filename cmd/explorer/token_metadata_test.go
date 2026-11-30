package main

import (
	"dex/assetid"
	"dex/pb"
	"dex/txverify"
	"encoding/json"
	"google.golang.org/protobuf/proto"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestIssueTokenRequiredMetadataHTTP(t *testing.T) {
	const account = "0x7e5f4552091a69125d5dfcb7b8c2659029395bdf"
	for _, tc := range []struct {
		name, field, value, message string
	}{
		{"missing description", "description", "", "description"},
		{"blank description", "description", " \t\n\u00a0\u3000\ufeff", "description"},
		{"missing icon", "iconURI", "", "icon"},
		{"blank icon", "iconURI", "   ", "icon"},
		{"missing digest", "iconSHA256", "0x", "SHA-256"},
	} {
		for _, submit := range []bool{false, true} {
			name := "prepare/"
			if submit {
				name = "submit/"
			}
			t.Run(name+tc.name, func(t *testing.T) {
				fields := map[string]string{
					"totalSupply": "100", "canMint": "true", "canBurn": "true", "canFreeze": "true",
					"metadataVersion": "1", "name": "Token", "symbol": "SAME", "decimals": "0",
					"description": "Issuer description", "iconURI": "https://example.com/icon.png", "iconSHA256": "0x" + strings.Repeat("ab", 32),
				}
				fields[tc.field] = tc.value
				                                                          
				if tc.field == "iconURI" && tc.value == "" {
					fields["iconSHA256"] = "0x"
				}
				calls := 0
				srv := newFrostWithdrawV2TestServer([]string{walletWitnessTestNode}, func(req *http.Request) (*http.Response, error) {
					calls++
					t.Fatalf("invalid metadata reached upstream: %s", req.URL)
					return nil, nil
				})
				srv.chainID = txverify.Local20EVMChainID
				rec := httptest.NewRecorder()
				if submit {
					srv.handleWalletActionSubmit(rec, walletWitnessTestRequest(t, "/api/wallet/action/submit", walletActionSubmitRequest{
						Node:      walletWitnessTestNode,
						Intent:    txverify.Local20WalletActionIntent{Account: account, Action: "issue_token", Fields: fields, Nonce: "0", ValidUntilHeight: "60"},
						Signature: "0x" + strings.Repeat("00", 65),
					}))
				} else {
					srv.handleWalletActionPrepare(rec, walletWitnessTestRequest(t, "/api/wallet/action/prepare", walletActionPrepareRequest{
						Node: walletWitnessTestNode, Account: account, Action: "issue_token", Fields: fields,
					}))
				}
				if rec.Code != http.StatusBadRequest || calls != 0 || !strings.Contains(rec.Body.String(), tc.message) {
					t.Fatalf("status=%d calls=%d body=%s", rec.Code, calls, rec.Body)
				}
			})
		}
	}
}

func TestTokenMetadataDirectoryBudgetAndRoundTrip(t *testing.T) {
	metadata := &pb.TokenMetadata{Version: 1, Name: "Token", Symbol: "TKN", Decimals: proto.Uint32(0), Description: strings.Repeat("d", 1024), IconUri: "https://example.com/icon", IconSha256: make([]byte, 32)}
	base := tradingPairToken{Address: "id", Type: "native"}
	plain := newTradingTokenDirectory()
	if err := plain.add(base); err != nil {
		t.Fatal(err)
	}
	base.Metadata = metadata
	rich := newTradingTokenDirectory()
	if err := rich.add(base); err != nil {
		t.Fatal(err)
	}
	want := int64(192 + len(metadata.Name) + len(metadata.Symbol) + len(metadata.Description) + len(metadata.IconUri) + len(metadata.IconSha256))
	if rich.estimatedBytes-plain.estimatedBytes != want {
		t.Fatal("metadata payload not budgeted")
	}
	raw, err := json.Marshal(tradingTokenDirectoryPage{Tokens: []tradingPairToken{base}})
	if err != nil {
		t.Fatal(err)
	}
	decoded, _, err := decodeTradingTokenDirectoryPage(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(decoded.Tokens[0].Metadata, metadata) || !strings.Contains(string(raw), `"decimals":0`) {
		t.Fatal("metadata/presence not preserved")
	}
	if !strings.Contains(string(raw), `"icon_sha256":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="`) {
		t.Fatal("digest JSON is not base64")
	}
	rich.estimatedBytes = tradingTokenDirectoryMaxEstimatedBytes - want
	base.Address = "other"
	if err := rich.add(base); err == nil {
		t.Fatal("metadata can exceed directory memory budget")
	}
}

func TestTokenMetadataExactAPIAndDirectoryAgree(t *testing.T) {
	metadata := &pb.TokenMetadata{Version: 1, Name: "<token>", Symbol: "SAME", Decimals: proto.Uint32(0), Description: "chain text", IconUri: "https://example.com/a", IconSha256: make([]byte, 32)}
	token := &pb.Token{Address: "issued-id", Metadata: metadata}
	mux := http.NewServeMux()
	mux.HandleFunc("/gettoken", func(w http.ResponseWriter, r *http.Request) {
		raw, err := proto.Marshal(&pb.GetTokenResponse{Token: token})
		if err != nil {
			t.Fatal(err)
		}
		w.Write(raw)
	})
	mux.HandleFunc("/listtokens", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(tradingTokenDirectoryPage{Tokens: []tradingPairToken{{Address: token.Address, Type: "native", Metadata: metadata}}})
	})
	node := httptest.NewTLSServer(mux)
	defer node.Close()
	addr := strings.TrimPrefix(node.URL, "https://")
	s := &server{client: node.Client(), timeout: time.Second, defaultNodes: []string{addr}}
	exact := httptest.NewRecorder()
	s.handleTokenQuery(exact, httptest.NewRequest(http.MethodGet, "/api/token?node="+url.QueryEscape(addr)+"&addr=issued-id", nil))
	var result struct {
		Token struct {
			Metadata *pb.TokenMetadata `json:"metadata"`
		} `json:"token"`
	}
	if err := json.Unmarshal(exact.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	directory := httptest.NewRecorder()
	s.handleTokens(directory, httptest.NewRequest(http.MethodGet, "/api/tokens?node="+url.QueryEscape(addr)+"&addresses=issued-id", nil))
	var page tradingTokenDirectoryPage
	if err := json.Unmarshal(directory.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Tokens) != 1 || !proto.Equal(metadata, result.Token.Metadata) || !proto.Equal(metadata, page.Tokens[0].Metadata) {
		t.Fatalf("exact=%s directory=%s", exact.Body.String(), directory.Body.String())
	}
}

func TestTokenQueryBySourceUsesOneRegisteredIdentity(t *testing.T) {
	const contract = "0xdAC17F958D2ee523a2206206994597C13D831ec7"
	token := &pb.Token{Address: assetid.ETHUSDT, Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: "eth", NativeContract: contract}
	calls := 0
	s := newFrostWithdrawV2TestServer([]string{"node.example:443"}, func(req *http.Request) (*http.Response, error) {
		calls++
		data, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		var lookup pb.GetTokenRequest
		if err := proto.Unmarshal(data, &lookup); err != nil || lookup.TokenAddress != token.Address || req.URL.Path != "/gettoken" {
			t.Fatalf("unexpected source lookup: path=%s id=%s err=%v", req.URL.Path, lookup.TokenAddress, err)
		}
		return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.GetTokenResponse{Token: token})
	})
	lookup := func(params string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handleTokenQuery(rec, httptest.NewRequest(http.MethodGet, "/api/token?node=node-0&"+params, nil))
		return rec
	}
	params := "native_chain=ETH&native_contract=" + strings.ToLower(contract)
	resp := lookup(params)
	if calls != 1 || !strings.Contains(resp.Body.String(), assetid.ETHUSDT) || !strings.Contains(resp.Body.String(), contract) {
		t.Fatalf("calls=%d response=%s", calls, resp.Body.String())
	}
	token.Type = pb.TokenType_TOKEN_NATIVE
	if rec := lookup(params); rec.Code != http.StatusNotFound || calls != 2 {
		t.Fatalf("wrong type returned: status=%d calls=%d", rec.Code, calls)
	}
	if rec := lookup(params + "&addr=" + assetid.ETHUSDT); rec.Code != http.StatusBadRequest || calls != 2 {
		t.Fatalf("ambiguous input: status=%d calls=%d", rec.Code, calls)
	}
}
