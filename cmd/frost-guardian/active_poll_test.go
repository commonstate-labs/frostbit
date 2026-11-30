package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"dex/frost/guardian"
	"dex/pb"
	"dex/txverify"
	"google.golang.org/protobuf/proto"
)

func TestActivePollerSignsSubmitsAndDeduplicates(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "guardian.json")
	btcHex, acctHex, err := guardian.GenerateKeyFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	rawKeys, err := os.ReadFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	var kf guardian.KeyFile
	if err := json.Unmarshal(rawKeys, &kf); err != nil {
		t.Fatal(err)
	}
	btcPub, _ := hex.DecodeString(btcHex)
	acctPub, _ := hex.DecodeString(acctHex)

	msgBTC := sha256.Sum256([]byte("btc-withdraw-sighash"))
	msgETH := sha256.Sum256([]byte("eth-withdraw-sighash"))
	reqBTC := guardian.Request{Chain: "btc", VaultID: 0, Epoch: 1, JobID: "job-btc-1", TemplateHash: bytes.Repeat([]byte{0x11}, 32)}
	reqETH := guardian.Request{Chain: "eth", VaultID: 0, Epoch: 1, JobID: "job-eth-1", TemplateHash: bytes.Repeat([]byte{0x22}, 32)}

	var mu sync.Mutex
	var submittedTxs []*pb.AnyTx

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/frost/guardian/pending":
			if r.Method != http.MethodGet {
				http.Error(w, "GET required", http.StatusMethodNotAllowed)
				return
			}
			_ = json.NewEncoder(w).Encode(guardian.PendingResponse{
				NetworkChainID: 51025,
				Requests:       []guardian.Request{reqBTC, reqETH},
			})
		case "/frost/guardian/intent":
			var req guardian.Request
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			intent := guardian.Intent{Request: req}
			if req.Chain == "btc" {
				intent.SignAlgo = int32(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340)
				intent.PublicKey = btcPub
				intent.Messages = [][]byte{msgBTC[:]}
			} else {
				intent.SignAlgo = int32(pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128)
				intent.PublicKey = acctPub
				intent.Messages = [][]byte{msgETH[:]}
			}
			_ = json.NewEncoder(w).Encode(intent)
		case "/tx":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			var anyTx pb.AnyTx
			if err := pb.UnmarshalSanitize(body, &anyTx); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if err := txverify.Verify(&anyTx, 51025); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			submittedTxs = append(submittedTxs, &anyTx)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := guardian.NewHTTPClient(server.URL)
	signer, err := guardian.NewSigner(kf, btcPub, acctPub, client)
	if err != nil {
		t.Fatal(err)
	}

	dedup := make(map[string]time.Time)
	t0 := time.Now()
	n, err := pollPendingOnce(context.Background(), client, signer, dedup, t0)
	if err != nil || n != 2 {
		t.Fatalf("first poll n=%d err=%v", n, err)
	}
	                                                     
	n, err = pollPendingOnce(context.Background(), client, signer, dedup, t0.Add(time.Second))
	if err != nil || n != 0 {
		t.Fatalf("dedup poll n=%d err=%v", n, err)
	}
	                                                    
	n, err = pollPendingOnce(context.Background(), client, signer, dedup, t0.Add(guardianSubmitTTL+time.Second))
	if err != nil || n != 2 {
		t.Fatalf("retry poll after TTL n=%d err=%v", n, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(submittedTxs) != 4 {
		t.Fatalf("expected 4 total submitted txs, got %d", len(submittedTxs))
	}
	g0 := submittedTxs[0].GetFrostGuardianSignatureTx()
	g1 := submittedTxs[1].GetFrostGuardianSignatureTx()
	if g0 == nil || g0.Chain != "btc" || len(g0.Signatures) != 1 || len(g0.Signatures[0]) != 64 {
		t.Fatalf("unexpected BTC guardian tx: %+v", g0)
	}
	if g1 == nil || g1.Chain != "eth" || len(g1.Signatures) != 1 || len(g1.Signatures[0]) != 96 {
		t.Fatalf("unexpected ETH guardian tx: %+v", g1)
	}
	                                        
	if _, err := proto.Marshal(submittedTxs[0]); err != nil {
		t.Fatal(err)
	}
}

func TestServeRejectsBothListenAndPollDisabled(t *testing.T) {
	err := run([]string{"serve", "--keys", "k.json", "--frost-config", "f.json", "--node-url", "https://127.0.0.1:19000", "--listen=", "--poll-interval=0"})
	if err == nil {
		t.Fatal("expected error when both --listen and --poll-interval are disabled")
	}
}
