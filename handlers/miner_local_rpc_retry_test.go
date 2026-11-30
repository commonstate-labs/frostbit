package handlers

import (
	"bytes"
	"context"
	"dex/assetid"
	"dex/config"
	"dex/db"
	"dex/interfaces"
	"dex/keys"
	"dex/lifecycle"
	"dex/logs"
	"dex/pb"
	"dex/stats"
	"dex/txpool"
	"dex/txverify"
	"dex/utils"
	"dex/vm"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

type localMinerRetryFixture struct {
	manager *db.Manager
	pool    *txpool.TxPool
	key     *utils.KeyManager
	hm      *HandlerManager
}

func newLocalMinerRetryFixture(t testing.TB, validator txpool.TxValidator) localMinerRetryFixture {
	t.Helper()
	logger := logs.NewNodeLogger("local-miner-retry", 0)
	manager, err := db.NewManager(t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	manager.InitWriteQueue(256, time.Millisecond)
	cfg := config.DefaultConfig()
	cfg.TxPool.AppliedBloomEstimatedItems = 1000
	if validator == nil {
		validator = localMinerValidator{}
	}
	pool, err := txpool.NewTxPoolWithConfig(manager, validator, "", logger, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Stop() })
	key := utils.NewKeyManager()
	if err := key.InitKeyRandom(); err != nil {
		t.Fatal(err)
	}
	address := key.GetAddress()
	for k, msg := range map[string]proto.Message{
		keys.KeyAccount(address):             &pb.Account{Address: address},
		keys.KeyBalance(address, assetid.FB): &pb.TokenBalanceRecord{Address: address, Token: assetid.FB, Balance: &pb.TokenBalance{Balance: "10000000000"}},
	} {
		raw, _ := proto.Marshal(msg)
		manager.EnqueueSet(k, string(raw))
	}
	if err := manager.ForceFlushHot(); err != nil {
		t.Fatal(err)
	}
	if err := pool.Start(); err != nil {
		t.Fatal(err)
	}
	return localMinerRetryFixture{manager, pool, key, &HandlerManager{address: address, txPool: pool, Stats: stats.NewStats()}}
}

func (f localMinerRetryFixture) transaction(t testing.TB, op pb.OrderOp, nonce uint64, fee string) *pb.AnyTx {
	t.Helper()
	m := &pb.MinerTx{Base: &pb.BaseMessage{FromAddress: f.key.GetAddress(), ChainId: 1, Nonce: nonce, Fee: fee}, Op: op}
	if op == pb.OrderOp_ADD {
		m.Base.PublicKeys = &pb.PublicKeys{Keys: map[int32][]byte{int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): f.key.PublicKeyBytes()}}
		m.Amount, m.RewardAddress, m.Endpoint = "3200000000", f.key.GetAddress(), "192.0.2.1:6000"
		var err error
		m.BlsPublicKey, err = f.key.BLSPublicKeyBytes()
		if err != nil {
			t.Fatal(err)
		}
		digest, err := vm.MinerRegistrationPoPDigest(m)
		if err != nil {
			t.Fatal(err)
		}
		m.BlsProof, err = f.key.SignBLS(digest)
		if err != nil {
			t.Fatal(err)
		}
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: m}}
	if _, err := txverify.SignWithKeyManager(tx, f.key); err != nil {
		t.Fatal(err)
	}
	return tx
}

func localMinerRetryRequest(ctx context.Context, h http.Handler, tx *pb.AnyTx) *httptest.ResponseRecorder {
	raw, _ := proto.Marshal(tx)
	r := httptest.NewRequest(http.MethodPost, "/miner/tx", bytes.NewReader(raw)).WithContext(ctx)
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Content-Type", "application/x-protobuf")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestLocalMinerRPCRetryRebroadcastsExactAdmittedTransaction(t *testing.T) {
	for _, op := range []pb.OrderOp{pb.OrderOp_ADD, pb.OrderOp_REMOVE} {
		t.Run(op.String(), func(t *testing.T) {
			f := newLocalMinerRetryFixture(t, nil)
			tx := f.transaction(t, op, 0, "1000")
			var sent []*pb.AnyTx
			h := f.hm.localMinerRPCHandler(1, func(tx *pb.AnyTx) { sent = append(sent, tx) })
			for attempt := 0; attempt < 2; attempt++ {
				w := localMinerRetryRequest(context.Background(), h, tx)
				if w.Code != http.StatusOK {
					t.Fatalf("attempt=%d code=%d body=%s", attempt, w.Code, w.Body.String())
				}
			}
			if len(sent) != 2 || !proto.Equal(sent[0], tx) || !proto.Equal(sent[1], tx) {
				t.Fatalf("lost first delivery was not retried exactly: sends=%d", len(sent))
			}
			pending := f.pool.GetTransactionById(tx.GetTxId())
			if pending == nil || sent[1] == pending || !proto.Equal(pending, tx) {
				t.Fatal("retry must send a clone of the unchanged admitted transaction")
			}
			status, err := f.pool.AccountPendingStatus(f.key.GetAddress())
			if err != nil || status.Count != 1 || status.NextNonce != 1 || status.FinalizedNonce != 0 || status.Bytes != int64(proto.Size(tx)) {
				t.Fatalf("retry changed pending/nonce/byte reservations: %+v err=%v", status, err)
			}
			                                                                      
			                                                                     
			second := f.transaction(t, pb.OrderOp_REMOVE, 1, "9999999000")
			if w := localMinerRetryRequest(context.Background(), h, second); w.Code != http.StatusOK {
				t.Fatalf("retry duplicated fee reservation: code=%d body=%s", w.Code, w.Body.String())
			}
			if w := localMinerRetryRequest(context.Background(), h, f.transaction(t, pb.OrderOp_REMOVE, 2, "1000")); w.Code == http.StatusOK {
				t.Fatal("fee reservations were not enforced")
			}
			account, err := f.manager.GetAccount(f.key.GetAddress())
			if err != nil || account.Nonce != 0 || f.pool.PendingLen() != 2 {
				t.Fatal("submission altered finalized nonce or duplicated pending entries")
			}
		})
	}
}

func TestLocalMinerRPCRetryRejectsSameIDTamperingWithoutSpendingBudget(t *testing.T) {
	f := newLocalMinerRetryFixture(t, nil)
	tx := f.transaction(t, pb.OrderOp_ADD, 0, "1000")
	var count atomic.Int32
	h := f.hm.localMinerRPCHandler(1, func(*pb.AnyTx) { count.Add(1) })
	if w := localMinerRetryRequest(context.Background(), h, tx); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	for _, mutate := range []func(*pb.AnyTx){
		func(v *pb.AnyTx) { v.GetMinerTx().Amount = "6400000000" },
		func(v *pb.AnyTx) { v.GetBase().Signature[0] ^= 1 },
		func(v *pb.AnyTx) { v.GetBase().Fee = "2000" },
		func(v *pb.AnyTx) { v.GetBase().FromAddress = "0x1111111111111111111111111111111111111111" },
		func(v *pb.AnyTx) { v.GetBase().ChainId = 2 },
		func(v *pb.AnyTx) { v.Content = &pb.AnyTx_Transaction{Transaction: &pb.Transaction{Base: v.GetBase()}} },
	} {
		forged := proto.Clone(tx).(*pb.AnyTx)
		mutate(forged)
		if w := localMinerRetryRequest(context.Background(), h, forged); w.Code != http.StatusForbidden {
			t.Fatalf("same-ID forgery response=%d body=%s", w.Code, w.Body.String())
		}
	}
	if count.Load() != 1 || f.pool.PendingLen() != 1 || !proto.Equal(f.pool.GetTransactionById(tx.GetTxId()), tx) {
		t.Fatal("forged retry changed or rebroadcast the admitted transaction")
	}
	if w := localMinerRetryRequest(context.Background(), h, tx); w.Code != http.StatusOK || count.Load() != 2 {
		t.Fatal("invalid retry consumed valid retry budget")
	}
}

func TestLocalMinerRPCRetryDoesNotReinsertFinalizedTransaction(t *testing.T) {
	f := newLocalMinerRetryFixture(t, nil)
	tx := f.transaction(t, pb.OrderOp_REMOVE, 0, "1000")
	var count atomic.Int32
	h := f.hm.localMinerRPCHandler(1, func(*pb.AnyTx) { count.Add(1) })
	if w := localMinerRetryRequest(context.Background(), h, tx); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	f.pool.RemoveAppliedAnyTxs([]string{tx.GetTxId()})
	if w := localMinerRetryRequest(context.Background(), h, tx); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	if count.Load() != 1 || f.pool.PendingLen() != 0 {
		t.Fatal("already-finalized retry was reinserted or broadcast")
	}
}

func TestLocalMinerRPCRetryConcurrentBudgetIsBounded(t *testing.T) {
	f := newLocalMinerRetryFixture(t, nil)
	tx := f.transaction(t, pb.OrderOp_REMOVE, 0, "1000")
	var count, limited atomic.Int32
	h := f.hm.localMinerRPCHandler(1, func(*pb.AnyTx) { count.Add(1) })
	if w := localMinerRetryRequest(context.Background(), h, tx); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	start := time.Now()
	var workers sync.WaitGroup
	for i := 0; i < 64; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			w := localMinerRetryRequest(context.Background(), h, tx)
			switch w.Code {
			case http.StatusOK:
			case http.StatusTooManyRequests:
				limited.Add(1)
				if w.Header().Get("Retry-After") != "1" {
					t.Error("missing bounded retry hint")
				}
			default:
				t.Errorf("retry response=%d body=%s", w.Code, w.Body.String())
			}
		}()
	}
	workers.Wait()
	maxSends := int32(2 + int(time.Since(start)/time.Second))
	if count.Load() < 2 || count.Load() > maxSends || limited.Load() == 0 || count.Load()+limited.Load() != 65 || f.pool.PendingLen() != 1 {
		t.Fatalf("unbounded or lost retries: sends=%d limited=%d max=%d", count.Load(), limited.Load(), maxSends)
	}
}

type delayedLocalMinerValidator struct {
	entered chan struct{}
	release chan struct{}
}

func (v delayedLocalMinerValidator) CheckAnyTx(tx *pb.AnyTx) error {
	close(v.entered)
	<-v.release
	return txverify.Verify(tx, 1)
}

func TestLocalMinerRPCAdmissionAfterCallerCancellationStillBroadcasts(t *testing.T) {
	v := delayedLocalMinerValidator{make(chan struct{}), make(chan struct{})}
	f := newLocalMinerRetryFixture(t, v)
	tx := f.transaction(t, pb.OrderOp_REMOVE, 0, "1000")
	sent := make(chan *pb.AnyTx, 1)
	h := f.hm.localMinerRPCHandler(1, func(tx *pb.AnyTx) { sent <- tx })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- localMinerRetryRequest(ctx, h, tx) }()
	<-v.entered
	cancel()
	w := <-done
	close(v.release)
	if w.Code == http.StatusOK {
		t.Fatal("cancelled caller was reported admitted before validation completed")
	}
	select {
	case actual := <-sent:
		if !proto.Equal(actual, tx) || f.pool.PendingLen() != 1 {
			t.Fatal("late admission changed or lost original transaction")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("late admission lost its original onAdded broadcast")
	}
}

type localMinerRetryPressure struct{}

func (localMinerRetryPressure) SyncPressureState() interfaces.SyncPressureState {
	return interfaces.SyncPressureState{CatchUp: true, Reason: "retry-test"}
}

func TestLocalMinerRPCRetryKeepsAdmissionPressureAndEmergencyStop(t *testing.T) {
	f := newLocalMinerRetryFixture(t, nil)
	tx := f.transaction(t, pb.OrderOp_REMOVE, 0, "1000")
	var count atomic.Int32
	h := f.hm.localMinerRPCHandler(1, func(*pb.AnyTx) { count.Add(1) })
	f.pool.SetSyncPressureReader(localMinerRetryPressure{})
	if w := localMinerRetryRequest(context.Background(), h, tx); w.Code != http.StatusTooManyRequests || f.pool.PendingLen() != 0 {
		t.Fatal("first submission bypassed catch-up backpressure")
	}
	f.pool.SetSyncPressureReader(nil)
	if w := localMinerRetryRequest(context.Background(), h, tx); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	stop := lifecycle.New()
	stop.Stop("test")
	f.pool.SetEmergencyStop(stop)
	if w := localMinerRetryRequest(context.Background(), h, tx); w.Code == http.StatusOK || count.Load() != 1 {
		t.Fatal("pending retry bypassed emergency stop")
	}
}

func TestLocalMinerRetryDoesNotChangePublicDuplicateHandling(t *testing.T) {
	f := newLocalMinerRetryFixture(t, nil)
	tx := f.transaction(t, pb.OrderOp_REMOVE, 0, "1000")
	if err := f.pool.SubmitTxAndWait(context.Background(), tx, "", nil); err != nil {
		t.Fatal(err)
	}
	                                                                       
	                                                                       
	for _, path := range []string{"/tx", "/txbatch"} {
		var raw []byte
		var handler http.HandlerFunc
		if path == "/tx" {
			raw, _ = proto.Marshal(tx)
			handler = f.hm.HandleTx
		} else {
			raw, _ = proto.Marshal(&pb.BatchGetShortTxResponse{Transactions: []*pb.AnyTx{tx}})
			handler = f.hm.HandleTxBatch
		}
		r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		r.RemoteAddr = "192.0.2.1:12345"
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != http.StatusOK || f.pool.PendingLen() != 1 {
			t.Fatalf("public duplicate changed: path=%s code=%d", path, w.Code)
		}
	}
	if err := f.pool.SubmitTxAndWait(context.Background(), tx, "192.0.2.1", func(string) {
		t.Error("ordinary duplicate submission invoked the initial broadcast callback")
	}); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkLocalMinerRPCPendingRetry(b *testing.B) {
	f := newLocalMinerRetryFixture(b, nil)
	tx := f.transaction(b, pb.OrderOp_ADD, 0, "1000")
	h := f.hm.localMinerRPCHandler(1, func(*pb.AnyTx) {})
	if w := localMinerRetryRequest(context.Background(), h, tx); w.Code != http.StatusOK {
		b.Fatal(w.Body.String())
	}
	b.ReportAllocs()
	b.ReportMetric(float64(proto.Size(tx)), "tx_bytes")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := localMinerRetryRequest(context.Background(), h, tx)
		if w.Code != http.StatusOK && w.Code != http.StatusTooManyRequests {
			b.Fatal(w.Body.String())
		}
	}
}
