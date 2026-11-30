package main

import (
	"bytes"
	"context"
	"dex/minerlifecycle"
	"dex/minerrpc"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/utils"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/proto"
)

func TestMinerCLIGovProposeVoteAndPreValidation(t *testing.T) {
	km := utils.NewKeyManager()
	if err := km.InitKeyRandom(); err != nil {
		t.Fatal(err)
	}
	addr := km.GetAddress()
	token := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	var submitted []*pb.AnyTx
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/gov/params":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"chain_id":               protocol.Local20ChainID,
				"height":                 10,
				"active":                 true,
				"activation_height":      1,
				"voting_window_blocks":   50,
				"execution_delay_blocks": 5,
				"params": map[string]string{
					"min_runtime_fee_raw":           "1000",
					"spot_no_fill_order_ttl_blocks": "1000",
				},
				"overrides": []any{},
			})
		case "/gov/proposal":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proposal": map[string]any{
					"proposal_id": 7,
					"status":      "voting",
				},
			})
		case "/miner/status":
			_ = json.NewEncoder(w).Encode(minerlifecycle.Status{
				SchemaVersion:  1,
				ChainID:        "50120",
				Address:        addr,
				NodeAddress:    addr,
				ObservedHeight: "10",
				Consistent:     true,
				Account:        minerlifecycle.Account{Exists: true, IsMiner: true, FinalizedNonce: "3"},
				Pending:        minerlifecycle.Pending{Available: true, FinalizedNonce: "3", NextNonce: "4"},
			})
		case "/miner/tx":
			raw, _ := io.ReadAll(r.Body)
			var tx pb.AnyTx
			if err := proto.Unmarshal(raw, &tx); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if err := txverify.Verify(&tx, protocol.Local20ChainID); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			submitted = append(submitted, &tx)
			out, _ := proto.Marshal(&pb.StatusResponse{Status: "ok"})
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(out)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	if err := minerrpc.EnsurePrivateDirectory(stateDir); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "miner-cli.json")
	if err := minerrpc.Write(cfgPath, minerrpc.Manifest{
		SchemaVersion: minerrpc.SchemaVersion,
		Address:       addr,
		ChainID:       protocol.Local20ChainID,
		NodeURL:       srv.URL,
		Endpoint:      "127.0.0.1:7000",
		Token:         token,
		StateDir:      stateDir,
	}); err != nil {
		t.Fatal(err)
	}

	runner := lifecycleRunner{
		client: srv.Client(),
		loadKey: func(lifecycleOptions) (*utils.KeyManager, error) {
			return km, nil
		},
	}

	                                               
	var out, errBuf bytes.Buffer
	if code := runner.runGov(context.Background(), []string{"gov-params", "--config", cfgPath, "--json"}, &out, &errBuf); code != 0 {
		t.Fatalf("gov-params failed: code=%d stderr=%s", code, errBuf.String())
	}

	                                                                                             
	out.Reset()
	errBuf.Reset()
	if code := runner.runGov(context.Background(), []string{
		"gov-propose", "--config", cfgPath, "--title", "bad", "--set", "total_supply_cap=1",
	}, &out, &errBuf); code == 0 {
		t.Fatalf("forbidden param should fail local pre-validation")
	}
	if len(submitted) != 0 {
		t.Fatalf("failed pre-validation must not submit tx")
	}

	                                                                   
	out.Reset()
	errBuf.Reset()
	if code := runner.runGov(context.Background(), []string{
		"gov-propose", "--config", cfgPath, "--title", "raise-ttl",
		"--set", "spot_no_fill_order_ttl_blocks=2500", "--json",
	}, &out, &errBuf); code != 0 {
		t.Fatalf("gov-propose failed: code=%d stderr=%s", code, errBuf.String())
	}
	if len(submitted) != 1 || submitted[0].GetGovProposalTx() == nil || submitted[0].GetBase().Nonce != 4 {
		t.Fatalf("expected 1 verified GovProposalTx with nonce=4, got %d", len(submitted))
	}

	                                                                
	out.Reset()
	errBuf.Reset()
	if code := runner.runGov(context.Background(), []string{
		"gov-vote", "--config", cfgPath, "--id", "7", "--vote", "yes", "--json",
	}, &out, &errBuf); code != 0 {
		t.Fatalf("gov-vote failed: code=%d stderr=%s", code, errBuf.String())
	}
	if len(submitted) != 2 || submitted[1].GetGovVoteTx() == nil || submitted[1].GetGovVoteTx().ProposalId != 7 || submitted[1].GetGovVoteTx().Option != pb.GovVoteOption_GOV_VOTE_YES {
		t.Fatalf("expected verified GovVoteTx on id=7 YES")
	}
}
