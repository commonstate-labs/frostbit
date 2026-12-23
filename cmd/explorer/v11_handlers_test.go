package main

import (
	"bytes"
	"dex/assetid"
	"dex/cmd/explorer/indexdb"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/utils"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestV11ReadonlyProxiesAndSSRFWhitelist(t *testing.T) {
	const allowedNode = "node-v11.example:6000"
	seenPaths := map[string]string{}
	client := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != allowedNode {
			t.Fatalf("unexpected upstream host: %s", req.URL.Host)
		}
		seenPaths[req.URL.Path] = req.URL.RawQuery
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
			Request:    req,
		}, nil
	})}
	srv := &server{
		gateway:      newNodeGateway(client, []string{allowedNode}, 2),
		defaultNodes: []string{allowedNode},
		timeout:      time.Second,
	}
	mux := http.NewServeMux()
	registerExplorerPublicRoutes(mux, srv, &wsHub{})

	cases := []struct {
		apiPath  string
		query    string
		nodePath string
		wantQ    string
	}{
		{"/api/session/list", "owner=0x1111111111111111111111111111111111111111&node=" + allowedNode, "/session/list", "owner=0x1111111111111111111111111111111111111111"},
		{"/api/session/get", "id=" + strings.Repeat("a", 32) + "&node=" + allowedNode, "/session/get", "id=" + strings.Repeat("a", 32)},
		{"/api/oracle/markets", "node=" + allowedNode, "/oracle/markets", ""},
		{"/api/oracle/feeds", "node=" + allowedNode, "/oracle/feeds", ""},
		{"/api/buyback/summary", "node=" + allowedNode, "/buyback/summary", ""},
		{"/api/buyback/history", "limit=20&node=" + allowedNode, "/buyback/history", "limit=20"},
		{"/api/gov/params", "node=" + allowedNode, "/gov/params", ""},
		{"/api/gov/proposals", "status=open&limit=10&node=" + allowedNode, "/gov/proposals", "limit=10&status=open"},
		{"/api/gov/proposal", "id=1&include_votes=1&node=" + allowedNode, "/gov/proposal", "id=1&include_votes=1"},
	}

	for _, tc := range cases {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, tc.apiPath+"?"+tc.query, nil))
		require.Equal(t, http.StatusOK, rr.Code, tc.apiPath)
		require.Equal(t, tc.wantQ, seenPaths[tc.nodePath], tc.apiPath)

		                                                                       
		bad := httptest.NewRecorder()
		mux.ServeHTTP(bad, httptest.NewRequest(http.MethodGet, tc.apiPath+"?node=evil.internal:9999", nil))
		require.Equal(t, http.StatusBadRequest, bad.Code, tc.apiPath)
	}
}

func TestV11SessionSubmitTxRelayAndGates(t *testing.T) {
	const allowedNode = "node-v11.example:6000"
	km := utils.NewKeyManager()
	require.NoError(t, km.InitKey(strings.Repeat("0", 63)+"7"))
	sessionAddr := protocol.SessionAddressFromID(strings.Repeat("ab", 16))

	validTx := &pb.AnyTx{
		Content: &pb.AnyTx_OrderTx{
			OrderTx: &pb.OrderTx{
				Base:       &pb.BaseMessage{FromAddress: sessionAddr, ChainId: 50120, Nonce: 1, Fee: "1000"},
				BaseToken:  assetid.FB,
				QuoteToken: assetid.ETHDAI,
				Op:         pb.OrderOp_ADD,
				Side:       pb.OrderSide_BUY,
				Amount:     "100000000",
				Price:      "200000000",
			},
		},
	}
	txID, err := txverify.SignSessionWithPrivateKey(validTx, strings.Repeat("0", 63)+"7")
	require.NoError(t, err)
	validRaw, err := proto.Marshal(validTx)
	require.NoError(t, err)

	var relayed [][]byte
	client := &http.Client{Transport: explorerRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(req.Body)
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, "/tx", req.URL.Path)
		require.Equal(t, "1", req.Header.Get("X-DEX-Wait-Admission"))
		relayed = append(relayed, body)
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Request: req}, nil
	})}
	srv := &server{
		gateway:      newNodeGateway(client, []string{allowedNode}, 1),
		defaultNodes: []string{allowedNode},
		timeout:      time.Second,
	}
	mux := http.NewServeMux()
	registerExplorerPublicRoutes(mux, srv, &wsHub{})

	post := func(node, b64 string) sessionSubmitTxResponse {
		payload, _ := json.Marshal(walletSubmitTxRequest{Node: node, Tx: b64})
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/session/submittx", bytes.NewReader(payload)))
		var resp sessionSubmitTxResponse
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
		return resp
	}

	                                       
	resp := post(allowedNode, base64.StdEncoding.EncodeToString(validRaw))
	require.True(t, resp.Ok, resp.Error)
	require.Equal(t, txID, resp.TxID)
	require.Len(t, relayed, 1)
	require.True(t, bytes.Equal(validRaw, relayed[0]))

	                                       
	badNode := post("169.254.169.254:80", base64.StdEncoding.EncodeToString(validRaw))
	require.False(t, badNode.Ok)
	require.Contains(t, badNode.Error, "no node available")

	                                                                         
	forbiddenTx := &pb.AnyTx{
		Content: &pb.AnyTx_Transaction{
			Transaction: &pb.Transaction{
				Base:         &pb.BaseMessage{FromAddress: sessionAddr, ChainId: 50120, Nonce: 2, Fee: "1000"},
				To:           "0x" + strings.Repeat("2", 40),
				TokenAddress: assetid.FB,
				Amount:       "100",
			},
		},
	}
	forbiddenRaw, _ := proto.Marshal(forbiddenTx)
	forbidResp := post(allowedNode, base64.StdEncoding.EncodeToString(forbiddenRaw))
	require.False(t, forbidResp.Ok)
	require.Contains(t, forbidResp.Error, "not allowed")

	                                      
	evmTx := &pb.AnyTx{
		Content: &pb.AnyTx_OrderTx{
			OrderTx: &pb.OrderTx{
				Base: &pb.BaseMessage{FromAddress: km.GetAddress(), ChainId: 50120, Nonce: 1, Fee: "1000"},
			},
		},
	}
	evmRaw, _ := proto.Marshal(evmTx)
	nonSessionResp := post(allowedNode, base64.StdEncoding.EncodeToString(evmRaw))
	require.False(t, nonSessionResp.Ok)
	require.Contains(t, nonSessionResp.Error, "session:<id>")
	require.Len(t, relayed, 1)
}

func TestV11AccountTypeAndPQAddressSupport(t *testing.T) {
	evmAddr := "0x" + strings.Repeat("1", 40)
	pqAddr, ok := protocol.EncodePQAddress(protocol.PQAddressVersionMLDSA65, [32]byte{1, 2, 3, 4})
	require.True(t, ok)
	sessionAddr := protocol.SessionAddressFromID(strings.Repeat("cd", 16))

	require.Equal(t, "evm", convertAccountToInfo(&pb.Account{Address: evmAddr}, nil, nil, nil, nil).AccountType)
	require.Equal(t, "pq", convertAccountToInfo(&pb.Account{Address: pqAddr}, nil, nil, nil, nil).AccountType)
	require.Equal(t, "session", convertAccountToInfo(&pb.Account{Address: sessionAddr}, nil, nil, nil, nil).AccountType)
	require.Equal(t, "", convertAccountToInfo(&pb.Account{Address: protocol.BuybackPoolAccount}, nil, nil, nil, nil).AccountType)

	                                                            
	km := utils.NewKeyManager()
	require.NoError(t, km.InitKey(strings.Repeat("0", 63)+"9"))
	groupPubHex := hex.EncodeToString(km.PublicKeyBytes())
	guardianPub := km.PublicKeyBytes()

	srv := newFrostWithdrawV2TestServer([]string{walletWitnessTestNode}, func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/frost/vault/group_pubkey":
			if req.URL.Query().Get("vault_id") == "0" {
				return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.GetVaultGroupPubKeyResponse{
					VaultId: 0, Status: "ACTIVE", GroupPubkey: groupPubHex, KeyEpoch: 1,
				})
			}
			return frostWithdrawV2ProtoResponse(req, http.StatusNotFound, &pb.GetVaultGroupPubKeyResponse{})
		case "/frost/vault/config":
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.FrostVaultConfig{
				BtcNetwork: "mainnet", GuardianPubkey: guardianPub,
			})
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})

	reqBody, _ := json.Marshal(depositAddressRequest{Node: walletWitnessTestNode, Chain: "BTC", ReceiverAddress: pqAddr})
	rr := httptest.NewRecorder()
	srv.handleWalletDepositAddress(rr, httptest.NewRequest(http.MethodPost, "/api/wallet/deposit-address", bytes.NewReader(reqBody)))
	var depResp depositAddressResponse
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &depResp))
	require.Empty(t, depResp.Error)
	require.True(t, strings.HasPrefix(depResp.DepositAddress, "bc1p"), depResp.DepositAddress)

	                                                   
	badBody, _ := json.Marshal(depositAddressRequest{Node: walletWitnessTestNode, Chain: "BTC", ReceiverAddress: sessionAddr})
	badRR := httptest.NewRecorder()
	srv.handleWalletDepositAddress(badRR, httptest.NewRequest(http.MethodPost, "/api/wallet/deposit-address", bytes.NewReader(badBody)))
	var badDep depositAddressResponse
	require.NoError(t, json.Unmarshal(badRR.Body.Bytes(), &badDep))
	require.NotEmpty(t, badDep.Error)
}

func TestV11SessionWalletActionsPassthrough(t *testing.T) {
	key, err := crypto.ToECDSA(append(make([]byte, 31), 0x55))
	require.NoError(t, err)
	account := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
	sessKM := utils.NewKeyManager()
	require.NoError(t, sessKM.InitKey(strings.Repeat("0", 63)+"8"))
	sessPubHex := "0x" + hex.EncodeToString(sessKM.PublicKeyBytes())
	sid := strings.Repeat("12", 16)

	actions := []struct {
		name   string
		fields map[string]string
	}{
		{
			name: "session_create",
			fields: map[string]string{
				"sessionAlgo":     "SIGN_ALGO_ECDSA_SECP256K1_DEX",
				"sessionPubKey":   sessPubHex,
				"allowedPairs":    assetid.FB + "_" + assetid.ETHDAI,
				"maxLeverage":     "10",
				"expiresAtHeight": "500",
				"initialFunds":    assetid.FB + ":10000000",
			},
		},
		{
			name:   "session_fund",
			fields: map[string]string{"sessionId": sid, "funds": assetid.ETHDAI + ":1000000000000000000"},
		},
		{
			name:   "session_withdraw",
			fields: map[string]string{"sessionId": sid, "funds": ""},
		},
		{
			name:   "session_revoke",
			fields: map[string]string{"sessionId": sid},
		},
	}

	for _, tc := range actions {
		t.Run(tc.name, func(t *testing.T) {
			var relayed pb.AnyTx
			srv := newFrostWithdrawV2TestServer([]string{walletWitnessTestNode}, func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/local20/evm/nonce":
					return walletWitnessTestJSON(req, http.StatusOK, `{"pending":"3"}`)
				case "/heightquery":
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.HeightResponse{LastAcceptedHeight: 50})
				case "/tx":
					body, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					require.NoError(t, proto.Unmarshal(body, &relayed))
					require.NoError(t, txverify.VerifyAtHeight(&relayed, txverify.Local20EVMChainID, 51))
					return walletWitnessTestJSON(req, http.StatusOK, "")
				default:
					t.Fatalf("unexpected path %s", req.URL.Path)
					return nil, nil
				}
			})
			srv.chainID = txverify.Local20EVMChainID

			prep := httptest.NewRecorder()
			srv.handleWalletActionPrepare(prep, walletWitnessTestRequest(t, "/api/wallet/action/prepare", walletActionPrepareRequest{
				Node: walletWitnessTestNode, Account: account, Action: tc.name, Fields: tc.fields,
			}))
			require.Equal(t, http.StatusOK, prep.Code, prep.Body.String())

			intent := txverify.Local20WalletActionIntent{Account: account, Action: tc.name, Fields: tc.fields}
			require.NoError(t, json.Unmarshal(prep.Body.Bytes(), &intent))
			digest, err := txverify.Local20WalletActionDigest(intent)
			require.NoError(t, err)
			sig, err := crypto.Sign(digest[:], key)
			require.NoError(t, err)
			sig[64] += 27

			sub := httptest.NewRecorder()
			srv.handleWalletActionSubmit(sub, walletWitnessTestRequest(t, "/api/wallet/action/submit", walletActionSubmitRequest{
				Node: walletWitnessTestNode, Intent: intent, Signature: "0x" + hex.EncodeToString(sig),
			}))
			require.Equal(t, http.StatusOK, sub.Code, sub.Body.String())
			require.NotEmpty(t, relayed.GetTxId())
		})
	}
}

func TestV11IndexDBExtractSessionAndOracleTxs(t *testing.T) {
	sid := strings.Repeat("ef", 16)
	wantSessionAddr := protocol.SessionAddressFromID(sid)

	tests := []struct {
		tx       *pb.AnyTx
		wantType string
		wantTo   string
	}{
		{
			tx:       &pb.AnyTx{Content: &pb.AnyTx_SessionCreateTx{SessionCreateTx: &pb.SessionCreateTx{AllowedPairs: []string{"BTC_" + assetid.ETHDAI}}}},
			wantType: "SessionCreate",
			wantTo:   "",
		},
		{
			tx:       &pb.AnyTx{Content: &pb.AnyTx_SessionFundTx{SessionFundTx: &pb.SessionFundTx{SessionId: sid, Funds: []*pb.SessionTokenAmount{{Token: assetid.FB, Amount: "100"}}}}},
			wantType: "SessionFund",
			wantTo:   wantSessionAddr,
		},
		{
			tx:       &pb.AnyTx{Content: &pb.AnyTx_SessionWithdrawTx{SessionWithdrawTx: &pb.SessionWithdrawTx{SessionId: sid}}},
			wantType: "SessionWithdraw",
			wantTo:   wantSessionAddr,
		},
		{
			tx:       &pb.AnyTx{Content: &pb.AnyTx_SessionRevokeTx{SessionRevokeTx: &pb.SessionRevokeTx{SessionId: sid}}},
			wantType: "SessionRevoke",
			wantTo:   wantSessionAddr,
		},
		{
			tx:       &pb.AnyTx{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{Round: 42, Quotes: []*pb.OracleFeedQuote{{FeedId: "CRYPTO_BTC_USDT", PriceWad: "1000000000000000000"}}}}},
			wantType: "OracleReport",
			wantTo:   "",
		},
	}

	for _, tc := range tests {
		require.Equal(t, tc.wantType, indexdb.ExtractTxType(tc.tx))
		to, val := indexdb.ExtractToAndValue(tc.tx)
		require.Equal(t, tc.wantTo, to)
		if tc.wantType != "SessionRevoke" {
			require.NotEmpty(t, val)
		}
	}
}

func TestV11CrossLangVectors(t *testing.T) {
	var d [32]byte
	for i := range d {
		d[i] = byte(i + 1)
	}
	pqAddr, ok := protocol.EncodePQAddress(protocol.PQAddressVersionMLDSA65, d)
	require.True(t, ok)

	km := utils.NewKeyManager()
	require.NoError(t, km.InitKey(strings.Repeat("0", 63)+"1"))
	owner := "0x1111111111111111111111111111111111111111"
	sid := protocol.DeriveSessionID(50120, owner, 7, byte(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), km.PublicKeyBytes())
	sessAddr := protocol.SessionAddressFromID(sid)

	orderTx := &pb.AnyTx{
		Content: &pb.AnyTx_OrderTx{
			OrderTx: &pb.OrderTx{
				Base: &pb.BaseMessage{
					FromAddress: sessAddr,
					ChainId:     50120,
					Nonce:       3,
					Fee:         "1000",
					PublicKeys: &pb.PublicKeys{
						Keys: map[int32][]byte{
							int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
						},
					},
				},
				BaseToken:  assetid.FB,
				QuoteToken: assetid.ETHDAI,
				Op:         pb.OrderOp_ADD,
				Side:       pb.OrderSide_SELL,
				Amount:     "100000000",
				Price:      "2500000000000000000",
			},
		},
	}
	orderTxID := orderTx.GenerateTxID()

	futTx := &pb.AnyTx{
		Content: &pb.AnyTx_FutureOrderTx{
			FutureOrderTx: &pb.FutureOrderTx{
				Base: &pb.BaseMessage{
					FromAddress: sessAddr,
					ChainId:     51025,
					Nonce:       9,
					Fee:         "1000",
					PublicKeys: &pb.PublicKeys{
						Keys: map[int32][]byte{
							int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
						},
					},
				},
				Pair:     "BTC_" + assetid.ETHDAI,
				Side:     1,
				Quantity: "50000000",
				Price:    "9000000000000",
				Leverage: 10,
			},
		},
	}
	futTxID := futTx.GenerateTxID()

	require.Equal(t, "pq1qqypqxpq9qcrsszg2pvxq6rs0zqg3yyc5z5tpwxqergd3c8g7rusq35ne53", pqAddr)
	require.Equal(t, "9e3d7d06db38eb8e889ad3aa60e63de9", sid)
	require.Equal(t, "0x8671421584d52872e4dc49c436e176f0a9ebd693853d11472be9f9f7c4a6ce95", orderTxID)
	require.Equal(t, "0x5cfb23c0da44f2ba6d108b5cfe5bdb9d632c284a56a93f58a645e63cd92b1c7f", futTxID)
}

func TestV11SessionSubmitTxRejectsUnknownAndTrailingJSON(t *testing.T) {
	const allowedNode = "node-v11.example:6000"
	srv := &server{defaultNodes: []string{allowedNode}, timeout: time.Second}
	mux := http.NewServeMux()
	registerExplorerPublicRoutes(mux, srv, &wsHub{})
	for _, body := range []string{
		`{"node":"node-v11.example:6000","tx":"AAAA","extra":1}`,
		`{"node":"node-v11.example:6000","tx":"AAAA"} {"trailing":true}`,
	} {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/session/submittx", strings.NewReader(body)))
		var resp sessionSubmitTxResponse
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
		require.False(t, resp.Ok, body)
		require.Contains(t, resp.Error, "invalid request", body)
	}
}
