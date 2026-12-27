package handlers

import (
	"bytes"
	"dex/assetid"
	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/lifecycle"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/stats"
	"dex/txpool"
	"dex/txverify"
	"dex/utils"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

func TestValidateTxBatchTransactionCountBoundariesAndUnvalidatedFallback(t *testing.T) {
	if err := validateTxBatchTransactionCount(config.DefaultMaxTxBatchTransactions, nil); err != nil {
		t.Fatalf("default boundary must be allowed: %v", err)
	}
	if err := validateTxBatchTransactionCount(config.DefaultMaxTxBatchTransactions+1, nil); err == nil {
		t.Fatal("default boundary + 1 must be rejected")
	}

	for _, configured := range []int{0, -1} {
		cfg := config.DefaultConfig()
		cfg.Server.MaxTxBatchTransactions = configured
		if err := validateTxBatchTransactionCount(config.DefaultMaxTxBatchTransactions, cfg); err != nil {
			t.Fatalf("configured limit %d must safely fall back to the default: %v", configured, err)
		}
		if err := validateTxBatchTransactionCount(config.DefaultMaxTxBatchTransactions+1, cfg); err == nil {
			t.Fatalf("configured limit %d must reject above the fallback default", configured)
		}
	}
}

func TestHandleTxBatchRejectsTooManyTransactionsBeforeSubmit(t *testing.T) {
	cfg := config.DefaultConfig()
	hm := &HandlerManager{
		cfg:   cfg,
		Stats: stats.NewStats(),
		                                                                       
		                                                                      
		txPool: nil,
	}
	batch := &pb.BatchGetShortTxResponse{
		Transactions: make([]*pb.AnyTx, config.DefaultMaxTxBatchTransactions+1),
	}
	for i := range batch.Transactions {
		batch.Transactions[i] = &pb.AnyTx{}
	}
	body, err := proto.Marshal(batch)
	if err != nil {
		t.Fatalf("marshal tx batch: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/txbatch", bytes.NewReader(body))
	req.RemoteAddr = "203.0.113.10:1234"
	recorder := httptest.NewRecorder()
	hm.HandleTxBatch(recorder, req)

	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d; body=%q", recorder.Code, http.StatusRequestEntityTooLarge, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "5001") || !strings.Contains(recorder.Body.String(), "5000") {
		t.Fatalf("limit response must include count and limit, got %q", recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "Failed to submit tx batch") {
		t.Fatalf("oversized batch reached SubmitTx: %q", recorder.Body.String())
	}
}

func TestHandleTxBatchHonorsConfiguredLowerLimitBeforeSubmit(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Server.MaxTxBatchTransactions = 1
	hm := &HandlerManager{cfg: cfg, Stats: stats.NewStats()}
	batch := &pb.BatchGetShortTxResponse{Transactions: []*pb.AnyTx{{}, {}}}
	body, err := proto.Marshal(batch)
	if err != nil {
		t.Fatalf("marshal tx batch: %v", err)
	}

	recorder := httptest.NewRecorder()
	hm.HandleTxBatch(recorder, httptest.NewRequest(http.MethodPost, "/txbatch", bytes.NewReader(body)))

	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d; body=%q", recorder.Code, http.StatusRequestEntityTooLarge, recorder.Body.String())
	}
}

type oracleProdValidator struct{}

func (oracleProdValidator) CheckAnyTx(tx *pb.AnyTx) error {
	return txverify.Verify(tx, protocol.ProductionChainID)
}

func TestHandleTxBatchSkipsOracleAdmissionRejections(t *testing.T) {
	prev := pb.GetDefaultChainID()
	pb.SetDefaultChainID(protocol.ProductionChainID)
	t.Cleanup(func() { pb.SetDefaultChainID(prev) })

	logger := logs.NewNodeLogger("txbatch-skip-test", 0)
	mgr, err := db.NewManager(t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mgr.Close() })
	mgr.InitWriteQueue(256, time.Millisecond)

	key := utils.NewKeyManager()
	if err := key.InitKeyRandom(); err != nil {
		t.Fatal(err)
	}
	addr := key.GetAddress()
	const actH = protocol.ProductionV11ActivationHeight
	mgr.EnqueueSet(keys.KeyLatestHeight(), fmt.Sprint(actH-1))                                  
	for k, msg := range map[string]proto.Message{
		keys.KeyAccount(addr):             &pb.Account{Address: addr, IsMiner: true, Index: 0},
		keys.KeyBalance(addr, assetid.FB): &pb.TokenBalanceRecord{Address: addr, Token: assetid.FB, Balance: &pb.TokenBalance{Balance: "10000000000"}},
	} {
		raw, _ := proto.Marshal(msg)
		mgr.EnqueueSet(k, string(raw))
	}
	minerRaw, _ := json.Marshal(&liveness.MinerInfo{Address: addr, State: liveness.StateActive, Stake: 3_200_000_000, MaturedStake: 3_200_000_000})
	mgr.EnqueueSet(keys.KeyLivenessMiner(0), string(minerRaw))
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	cfg := config.DefaultConfig()
	cfg.TxPool.AppliedBloomEstimatedItems = 1000
	pool, err := txpool.NewTxPoolWithConfig(mgr, oracleProdValidator{}, addr, logger, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Stop() })
	if err := pool.Start(); err != nil {
		t.Fatal(err)
	}

	signReport := func(round uint64) *pb.AnyTx {
		tx := &pb.AnyTx{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{
			Base:  &pb.BaseMessage{FromAddress: addr, ChainId: protocol.ProductionChainID, Fee: fmt.Sprint(protocol.MinRuntimeFeeRaw)},
			Round: round,
		}}}
		if _, err := txverify.SignWithSigner(tx, key); err != nil {
			t.Fatal(err)
		}
		return tx
	}

	stale := signReport(actH - 1)
	valid1 := signReport(actH)
	future := signReport(actH + 4)
	valid2 := signReport(actH + 1)
	body, err := proto.Marshal(&pb.BatchGetShortTxResponse{Transactions: []*pb.AnyTx{stale, valid1, future, valid2}})
	if err != nil {
		t.Fatal(err)
	}

	hm := &HandlerManager{address: addr, cfg: cfg, Stats: stats.NewStats(), txPool: pool}
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/txbatch", bytes.NewReader(body))
	req.RemoteAddr = "198.51.100.1:19000"
	hm.HandleTxBatch(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d want 200 body=%q", rr.Code, rr.Body.String())
	}
	var resp pb.StatusResponse
	if err := proto.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Info != "Tx batch received: 2 rejected: 2" {
		t.Fatalf("info=%q want %q", resp.Info, "Tx batch received: 2 rejected: 2")
	}
	if !pool.HasTransaction(valid1.GetTxId()) || !pool.HasTransaction(valid2.GetTxId()) {
		t.Fatal("healthy reports after rejected oracle tx must be admitted")
	}
	if pool.HasTransaction(stale.GetTxId()) || pool.HasTransaction(future.GetTxId()) {
		t.Fatal("rejected oracle reports must not be admitted")
	}

	                                     
	var es lifecycle.EmergencyStop
	es.Stop("maintenance")
	pool.SetEmergencyStop(&es)
	rr2 := httptest.NewRecorder()
	hm.HandleTxBatch(rr2, httptest.NewRequest(http.MethodPost, "/txbatch", bytes.NewReader(body)))
	if rr2.Code != http.StatusInternalServerError {
		t.Fatalf("emergency stop status=%d want 500", rr2.Code)
	}
}
