package main

import (
	"dex/assetid"
	"dex/pb"
	"dex/txverify"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestWalletAssetTransferPrepareAndSubmit(t *testing.T) {
	const account = "0x7e5f4552091a69125d5dfcb7b8c2659029395bdf"
	fields := map[string]string{"to": "0x" + strings.Repeat("2", 40), "asset": assetid.ETHUSDT, "amount": "1250000"}
	                                                                                             
	const signature = "0x7f0ce013303e291a4f286dfd9a58b9ab32020cf5befc3805f21a884f3123921e0884cf6ed11dd3270b8812d0e2805adb8a55fbd65e4f3725db1fe02ec698920c1b"
	var paths []string
	var relayed pb.AnyTx
	srv := newFrostWithdrawV2TestServer([]string{walletWitnessTestNode}, func(req *http.Request) (*http.Response, error) {
		paths = append(paths, req.URL.Path)
		switch req.URL.Path {
		case "/local20/evm/nonce":
			require.Equal(t, account, req.URL.Query().Get("address"))
			return walletWitnessTestJSON(req, http.StatusOK, `{"pending":"9"}`)
		case "/heightquery":
			return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.HeightResponse{LastAcceptedHeight: 42})
		case "/tx":
			require.Equal(t, "1", req.Header.Get("X-DEX-Wait-Admission"))
			body, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.NoError(t, proto.Unmarshal(body, &relayed))
			require.NoError(t, txverify.VerifyAtHeight(&relayed, txverify.Local20EVMChainID, 43))
			return walletWitnessTestJSON(req, http.StatusOK, "")
		default:
			t.Fatalf("unexpected upstream request %s", req.URL.Path)
			return nil, nil
		}
	})
	srv.chainID = txverify.Local20EVMChainID
	prepared := httptest.NewRecorder()
	srv.handleWalletActionPrepare(prepared, walletWitnessTestRequest(t, "/api/wallet/action/prepare", walletActionPrepareRequest{
		Node: walletWitnessTestNode, Account: account, Action: "transfer", Fields: fields,
	}))
	require.Equal(t, http.StatusOK, prepared.Code, prepared.Body.String())
	intent := txverify.Local20WalletActionIntent{Account: account, Action: "transfer", Fields: fields}
	require.NoError(t, json.Unmarshal(prepared.Body.Bytes(), &intent))

	submitted := httptest.NewRecorder()
	srv.handleWalletActionSubmit(submitted, walletWitnessTestRequest(t, "/api/wallet/action/submit", walletActionSubmitRequest{
		Node: walletWitnessTestNode, Intent: intent, Signature: signature,
	}))
	require.Equal(t, http.StatusOK, submitted.Code, submitted.Body.String())
	require.JSONEq(t, `{"tx_id":"`+relayed.GetTxId()+`"}`, submitted.Body.String())
	transfer := relayed.GetTransaction()
	require.NotNil(t, transfer)
	require.Equal(t, fields["to"], transfer.To)
	require.Equal(t, fields["asset"], transfer.TokenAddress)
	require.Equal(t, fields["amount"], transfer.Amount)
	require.Equal(t, []string{"/local20/evm/nonce", "/heightquery", "/heightquery", "/tx"}, paths)
}
