package main

import (
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestWalletWitnessVotePrepareAndSubmitEvidenceGate(t *testing.T) {
	key, err := crypto.ToECDSA(append(make([]byte, 31), 0x41))
	require.NoError(t, err)
	account := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())

	signIntent := func(t *testing.T, intent txverify.Local20WalletActionIntent) string {
		t.Helper()
		digest, err := txverify.Local20WalletActionDigest(intent)
		require.NoError(t, err)
		sig, err := crypto.Sign(digest[:], key)
		require.NoError(t, err)
		sig[64] += 27
		return "0x" + hex.EncodeToString(sig)
	}
	evidenceHashes := func(chain string) (string, string) {
		h1, h2 := strings.Repeat("11", 32), strings.Repeat("22", 32)
		if chain == "btc" || chain == "trx" {
			return h1, h2
		}
		return "0x" + h1, "0x" + h2
	}
	makeFields := func(requestID, vote, rh, rha, refh, reha string) map[string]string {
		return map[string]string{
			"requestId": requestID, "round": "0", "vote": vote, "reason": "",
			"rechargeBlockHeight": rh, "rechargeBlockHash": rha,
			"referenceBlockHeight": refh, "referenceBlockHash": reha,
		}
	}

	                                                                 
	for _, chain := range []string{"btc", "eth", "bnb", "base", "arb", "trx"} {
		t.Run("valid_pass_"+chain, func(t *testing.T) {
			k := protocol.RechargeEvidenceDepthK(chain)
			h1, h2 := evidenceHashes(chain)
			reqID := "req-" + chain
			fields := makeFields(reqID, "PASS", "100", h1, strconv.FormatUint(100+k-1, 10), h2)
			var relayed pb.AnyTx
			var witnessLookups int
			srv := newFrostWithdrawV2TestServer([]string{walletWitnessTestNode}, func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/witness/requests":
					witnessLookups++
					require.Equal(t, reqID, req.URL.Query().Get("request_id"))
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.RechargeRequestList{
						Requests: []*pb.RechargeRequest{{RequestId: reqID, NativeChain: chain}},
					})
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
				Node: walletWitnessTestNode, Account: account, Action: "witness_vote", Fields: fields,
			}))
			require.Equal(t, http.StatusOK, prep.Code, prep.Body.String())

			intent := txverify.Local20WalletActionIntent{Account: account, Action: "witness_vote", Fields: fields}
			require.NoError(t, json.Unmarshal(prep.Body.Bytes(), &intent))
			sig := signIntent(t, intent)

			sub := httptest.NewRecorder()
			srv.handleWalletActionSubmit(sub, walletWitnessTestRequest(t, "/api/wallet/action/submit", walletActionSubmitRequest{
				Node: walletWitnessTestNode, Intent: intent, Signature: sig,
			}))
			require.Equal(t, http.StatusOK, sub.Code, sub.Body.String())
			require.Equal(t, 2, witnessLookups)
			v := relayed.GetWitnessVoteTx().GetVote()
			require.Equal(t, uint64(100), v.RechargeBlockHeight)
			require.Equal(t, h1, v.RechargeBlockHash)
			require.Equal(t, 100+k-1, v.ReferenceBlockHeight)
			require.Equal(t, h2, v.ReferenceBlockHash)
		})
	}

	                                                                                                         
	for _, tc := range []struct {
		name       string
		chain      string
		rh, refh   string
		h1, h2     string
		found      bool
		lookupErr  bool
		wantStatus int
	}{
		{"btc_depth_k_minus_1", "btc", "100", "100", strings.Repeat("11", 32), strings.Repeat("22", 32), true, false, http.StatusBadRequest},
		{"base_depth_k_minus_1", "base", "100", "162", "0x" + strings.Repeat("11", 32), "0x" + strings.Repeat("22", 32), true, false, http.StatusBadRequest},
		{"btc_with_0x_prefix", "btc", "100", "101", "0x" + strings.Repeat("11", 32), "0x" + strings.Repeat("22", 32), true, false, http.StatusBadRequest},
		{"eth_without_0x_prefix", "eth", "100", "163", strings.Repeat("11", 32), strings.Repeat("22", 32), true, false, http.StatusBadRequest},
		{"request_not_found", "btc", "100", "101", strings.Repeat("11", 32), strings.Repeat("22", 32), false, false, http.StatusBadRequest},
		{"node_lookup_error_fail_closed", "btc", "100", "101", strings.Repeat("11", 32), strings.Repeat("22", 32), false, true, http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fields := makeFields("req-bad", "PASS", tc.rh, tc.h1, tc.refh, tc.h2)
			srv := newFrostWithdrawV2TestServer([]string{walletWitnessTestNode}, func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != "/witness/requests" {
					t.Fatalf("unexpected upstream request %s (must not reach heightquery or /tx)", req.URL.Path)
				}
				if tc.lookupErr {
					return nil, errors.New("upstream unreachable")
				}
				list := &pb.RechargeRequestList{}
				if tc.found {
					list.Requests = []*pb.RechargeRequest{{RequestId: "req-bad", NativeChain: tc.chain}}
				}
				return frostWithdrawV2ProtoResponse(req, http.StatusOK, list)
			})
			srv.chainID = txverify.Local20EVMChainID

			prep := httptest.NewRecorder()
			srv.handleWalletActionPrepare(prep, walletWitnessTestRequest(t, "/api/wallet/action/prepare", walletActionPrepareRequest{
				Node: walletWitnessTestNode, Account: account, Action: "witness_vote", Fields: fields,
			}))
			require.Equal(t, tc.wantStatus, prep.Code, prep.Body.String())

			intent := txverify.Local20WalletActionIntent{
				Account: account, Action: "witness_vote", Fields: fields, Nonce: "0", ValidUntilHeight: "60",
			}
			sig := signIntent(t, intent)
			sub := httptest.NewRecorder()
			srv.handleWalletActionSubmit(sub, walletWitnessTestRequest(t, "/api/wallet/action/submit", walletActionSubmitRequest{
				Node: walletWitnessTestNode, Intent: intent, Signature: sig,
			}))
			require.Equal(t, tc.wantStatus, sub.Code, sub.Body.String())
		})
	}

	                                                        
	for _, vote := range []string{"FAIL", "ABSTAIN"} {
		t.Run("non_pass_no_extra_rpc_"+vote, func(t *testing.T) {
			fields := makeFields("req-nonpass", vote, "0", "", "0", "")
			srv := newFrostWithdrawV2TestServer([]string{walletWitnessTestNode}, func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/heightquery":
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.HeightResponse{LastAcceptedHeight: 50})
				case "/tx":
					return walletWitnessTestJSON(req, http.StatusOK, "")
				default:
					t.Fatalf("non-PASS must not call %s", req.URL.Path)
					return nil, nil
				}
			})
			srv.chainID = txverify.Local20EVMChainID

			prep := httptest.NewRecorder()
			srv.handleWalletActionPrepare(prep, walletWitnessTestRequest(t, "/api/wallet/action/prepare", walletActionPrepareRequest{
				Node: walletWitnessTestNode, Account: account, Action: "witness_vote", Fields: fields,
			}))
			require.Equal(t, http.StatusOK, prep.Code, prep.Body.String())

			intent := txverify.Local20WalletActionIntent{Account: account, Action: "witness_vote", Fields: fields}
			require.NoError(t, json.Unmarshal(prep.Body.Bytes(), &intent))
			sig := signIntent(t, intent)

			sub := httptest.NewRecorder()
			srv.handleWalletActionSubmit(sub, walletWitnessTestRequest(t, "/api/wallet/action/submit", walletActionSubmitRequest{
				Node: walletWitnessTestNode, Intent: intent, Signature: sig,
			}))
			require.Equal(t, http.StatusOK, sub.Code, sub.Body.String())
		})
	}
}

func TestWalletWitnessVoteActivationHeightSwitch(t *testing.T) {
	key, err := crypto.ToECDSA(append(make([]byte, 31), 0x42))
	require.NoError(t, err)
	account := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
	act := protocol.ProductionFinalizedEvidenceDepthHeight
	h1, h2 := "0x"+strings.Repeat("11", 32), "0x"+strings.Repeat("22", 32)
	makeFields := func(requestID, rh, refh string) map[string]string {
		return map[string]string{
			"requestId": requestID, "round": "0", "vote": "PASS", "reason": "",
			"rechargeBlockHeight": rh, "rechargeBlockHash": h1,
			"referenceBlockHeight": refh, "referenceBlockHash": h2,
		}
	}
	for _, tc := range []struct {
		name            string
		chainID, height uint64
		chain           string
		rh, refh        string
		wantStatus      int
		wantHeightCalls int
	}{
		{"prod_pre_eth_depth_1_reject", protocol.ProductionChainID, act - 1, "eth", "100", "100", http.StatusBadRequest, 1},
		{"prod_post_eth_depth_1_accept", protocol.ProductionChainID, act, "eth", "100", "100", http.StatusOK, 1},
		{"prod_post_bnb_depth_1_accept", protocol.ProductionChainID, act, "bnb", "100", "100", http.StatusOK, 1},
		{"prod_post_arb_depth_1_accept", protocol.ProductionChainID, act, "arb", "100", "100", http.StatusOK, 1},
		{"prod_post_base_depth_1_reject_no_height_rpc", protocol.ProductionChainID, act, "base", "100", "100", http.StatusBadRequest, 0},
		{"local20_eth_depth_1_accept", protocol.Local20ChainID, 50, "eth", "100", "100", http.StatusOK, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var heightCalls int
			srv := newFrostWithdrawV2TestServer([]string{walletWitnessTestNode}, func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/witness/requests":
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.RechargeRequestList{
						Requests: []*pb.RechargeRequest{{RequestId: "req-act", NativeChain: tc.chain}},
					})
				case "/heightquery":
					heightCalls++
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.HeightResponse{LastAcceptedHeight: tc.height})
				default:
					t.Fatalf("unexpected path %s", req.URL.Path)
					return nil, nil
				}
			})
			srv.chainID = tc.chainID
			prep := httptest.NewRecorder()
			srv.handleWalletActionPrepare(prep, walletWitnessTestRequest(t, "/api/wallet/action/prepare", walletActionPrepareRequest{
				Node: walletWitnessTestNode, Account: account, Action: "witness_vote", Fields: makeFields("req-act", tc.rh, tc.refh),
			}))
			require.Equal(t, tc.wantStatus, prep.Code, prep.Body.String())
			require.Equal(t, tc.wantHeightCalls, heightCalls)
		})
	}
}
