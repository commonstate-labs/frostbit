package txpool

import (
	"dex/interfaces"
	"dex/keys"
	"dex/pb"
	"dex/utils"
	"errors"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

type stubSyncPressure struct{ catchUp bool }

func (s stubSyncPressure) SyncPressureState() interfaces.SyncPressureState {
	return interfaces.SyncPressureState{CatchUp: s.catchUp, Reason: "syncing"}
}

func TestMaintainPendingRebroadcastsStalledExecutableTxOnly(t *testing.T) {
	pool := newAdmissionPool(t, nil, "")
	user := utils.GenerateTestIdentity(45001)
	setAdmissionAccount(t, pool, user.Address, 0, "10000000")

	tx0 := admissionTransfer(t, user, 0, "1")
	tx1 := admissionTransfer(t, user, 1, "1")
	if err := pool.StoreAnyTx(tx0); err != nil {
		t.Fatalf("store tx0: %v", err)
	}
	if err := pool.StoreAnyTx(tx1); err != nil {
		t.Fatalf("store tx1: %v", err)
	}

	var mu sync.Mutex
	var got []string
	pool.SetRebroadcast(func(tx *pb.AnyTx) {
		mu.Lock()
		got = append(got, tx.GetTxId())
		mu.Unlock()
	})

	now := time.Now()
	                                                  
	pool.maintainPending(now.Add(pendingRebroadcastInterval - time.Second))
	if len(got) != 0 {
		t.Fatalf("expected no rebroadcast before interval, got %v", got)
	}

	                                         
	pool.SetSyncPressureReader(stubSyncPressure{catchUp: true})
	pool.maintainPending(now.Add(pendingRebroadcastInterval + time.Second))
	if len(got) != 0 {
		t.Fatalf("expected no rebroadcast under catch-up pressure, got %v", got)
	}

	                                                                                             
	pool.SetSyncPressureReader(stubSyncPressure{catchUp: false})
	pool.maintainPending(now.Add(pendingRebroadcastInterval + time.Second))
	if len(got) != 1 || got[0] != tx0.GetTxId() {
		t.Fatalf("expected only nonce 0 (%s) rebroadcast, got %v", tx0.GetTxId(), got)
	}

	                                                
	pool.maintainPending(now.Add(pendingRebroadcastInterval + 2*time.Second))
	if len(got) != 1 {
		t.Fatalf("expected cooldown suppression, got %v", got)
	}
}

func TestRestoredPendingTxRebroadcastsImmediatelyOnRestart(t *testing.T) {
	pool := newAdmissionPool(t, nil, "")
	user := utils.GenerateTestIdentity(45002)
	setAdmissionAccount(t, pool, user.Address, 0, "10000000")

	tx0 := admissionTransfer(t, user, 0, "1")
	if err := pool.dbManager.SavePendingAnyTx(tx0); err != nil {
		t.Fatalf("save pending: %v", err)
	}
	if err := pool.dbManager.ForceFlushHot(); err != nil {
		t.Fatalf("flush pending: %v", err)
	}

	restored, err := NewTxPoolWithConfig(pool.dbManager, realAdmissionValidator{}, "", pool.Logger, pool.cfg)
	if err != nil {
		t.Fatalf("reopen pool: %v", err)
	}
	t.Cleanup(func() { _ = restored.Stop() })
	if restored.PendingLen() != 1 {
		t.Fatalf("expected 1 restored pending tx, got %d", restored.PendingLen())
	}

	var got []string
	restored.SetRebroadcast(func(tx *pb.AnyTx) { got = append(got, tx.GetTxId()) })
	restored.maintainPending(time.Now())
	if len(got) != 1 || got[0] != tx0.GetTxId() {
		t.Fatalf("expected immediate rebroadcast of restored pending tx %s, got %v", tx0.GetTxId(), got)
	}
}

func TestDuplicateSubmitRebroadcastsAfterCooldown(t *testing.T) {
	pool := newAdmissionPool(t, nil, "")
	user := utils.GenerateTestIdentity(45003)
	setAdmissionAccount(t, pool, user.Address, 0, "10000000")

	tx0 := admissionTransfer(t, user, 0, "1")
	if err := pool.StoreAnyTx(tx0); err != nil {
		t.Fatalf("store tx0: %v", err)
	}

	calls := 0
	                                                                       
	if err := pool.SubmitTx(tx0, "127.0.0.1", func(string) { calls++ }); err != nil {
		t.Fatalf("immediate dup submit: %v", err)
	}
	if calls != 0 {
		t.Fatalf("expected cooldown to suppress immediate dup rebroadcast, calls=%d", calls)
	}

	                                                                       
	pool.mu.Lock()
	pool.pendingAdmissions[tx0.GetTxId()].lastBroadcast = time.Now().Add(-pendingRetryRebroadcastCooldown - time.Second)
	pool.mu.Unlock()
	if err := pool.SubmitTx(tx0, "127.0.0.1", func(string) { calls++ }); err != nil {
		t.Fatalf("post-cooldown dup submit: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected 1 rebroadcast callback after cooldown, calls=%d", calls)
	}
}

func TestDuplicateSubmitSuppressesProtocolAndCatchUpRebroadcast(t *testing.T) {
	pool := newAdmissionPool(t, nil, "")
	user := utils.GenerateTestIdentity(45004)
	setAdmissionAccount(t, pool, user.Address, 0, "10000000")

	                                                          
	transfer := admissionTransfer(t, user, 0, "1")
	if err := pool.StoreAnyTx(transfer); err != nil {
		t.Fatalf("store transfer: %v", err)
	}
	pool.SetSyncPressureReader(stubSyncPressure{catchUp: true})
	pool.mu.Lock()
	pool.pendingAdmissions[transfer.GetTxId()].lastBroadcast = time.Now().Add(-pendingRetryRebroadcastCooldown - time.Second)
	pool.mu.Unlock()
	calls := 0
	if err := pool.SubmitTx(transfer, "127.0.0.1", func(string) { calls++ }); err != nil {
		t.Fatalf("catch-up dup transfer submit: %v", err)
	}
	if calls != 0 {
		t.Fatalf("expected catch-up to suppress dup transfer rebroadcast, calls=%d", calls)
	}

	                                                                                                      
	pool.SetSyncPressureReader(stubSyncPressure{catchUp: false})
	past := time.Now().Add(-pendingRetryRebroadcastCooldown - time.Second)
	future := time.Now().Add(time.Minute)
	protos := []*pb.AnyTx{
		admissionProtocol(t, user, 200),
		{Content: &pb.AnyTx_FrostGuardianSignatureTx{FrostGuardianSignatureTx: &pb.FrostGuardianSignatureTx{Base: &pb.BaseMessage{TxId: "dup-guardian", FromAddress: user.Address}}}},
		{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{Base: &pb.BaseMessage{TxId: "dup-oracle", FromAddress: user.Address}, Round: 50}}},
	}
	for _, tx := range protos {
		id := tx.GetTxId()
		pool.mu.Lock()
		pool.pendingAnyTxCache.Add(id, tx)
		pool.pendingAdmissions[id] = &pendingAdmission{owner: user.Address, expires: future, lastBroadcast: past}
		pool.mu.Unlock()
		if err := pool.SubmitTx(tx, "127.0.0.1", func(string) { calls++ }); err != nil {
			t.Fatalf("dup protocol submit %s: %v", id, err)
		}
	}
	if calls != 0 {
		t.Fatalf("expected protocol txs to suppress 3s dup rebroadcast, calls=%d", calls)
	}
}

func TestCertSignEvictionAndAdmissionRespectLastAssembledOnly(t *testing.T) {
	pool := newAdmissionPool(t, nil, "")
	miner := utils.GenerateTestIdentity(45005)
	setAdmissionAccount(t, pool, miner.Address, 0, "10000000")

	cert100 := admissionProtocol(t, miner, 100)
	cert200 := admissionProtocol(t, miner, 200)
	if err := pool.StoreAnyTx(cert100); err != nil {
		t.Fatalf("store cert100: %v", err)
	}
	if err := pool.StoreAnyTx(cert200); err != nil {
		t.Fatalf("store cert200: %v", err)
	}

	rawGlobal, _ := proto.Marshal(&pb.CertGlobalState{LastCheckpoint: 200, LastAssembledCert: 100})
	pool.dbManager.EnqueueSet(keys.KeyCertGlobal(), string(rawGlobal))
	pool.dbManager.EnqueueSet(keys.KeyCertCertificate(100), "cert-100")
	if err := pool.dbManager.ForceFlushHot(); err != nil {
		t.Fatalf("flush cert100: %v", err)
	}

	var got []string
	pool.SetRebroadcast(func(tx *pb.AnyTx) { got = append(got, tx.GetTxId()) })
	now := time.Now().Add(pendingRebroadcastInterval + time.Second)
	pool.maintainPending(now)

	if pool.HasTransaction(cert100.GetTxId()) {
		t.Fatalf("expected certified cp=100 to be evicted")
	}
	if !pool.HasTransaction(cert200.GetTxId()) {
		t.Fatalf("cp=200 must be retained when only LastCheckpoint=200 and LastAssembledCert=100")
	}
	if len(got) != 1 || got[0] != cert200.GetTxId() {
		t.Fatalf("expected only pending uncertified cp=200 rebroadcast, got %v", got)
	}
	if pool.lastAssembledCert.Load() != 100 {
		t.Fatalf("expected lastAssembledCert=100, got %d", pool.lastAssembledCert.Load())
	}

	pool.dbManager.EnqueueSet(keys.KeyCertCertificate(200), "cert-200")
	if err := pool.dbManager.ForceFlushHot(); err != nil {
		t.Fatalf("flush cert200: %v", err)
	}
	late200 := admissionProtocol(t, utils.GenerateTestIdentity(45006), 200)
	setAdmissionAccount(t, pool, late200.GetBase().GetFromAddress(), 0, "10000000")
	if err := pool.StoreAnyTx(late200); !errors.Is(err, ErrPendingAdmission) {
		t.Fatalf("expected late cp=200 admission rejected, got %v", err)
	}
	got = nil
	pool.maintainPending(now.Add(pendingRebroadcastInterval + time.Second))
	if pool.HasTransaction(cert200.GetTxId()) || len(got) != 0 {
		t.Fatalf("expected cp=200 evicted without rebroadcast, has=%v got=%v", pool.HasTransaction(cert200.GetTxId()), got)
	}
	assertAdmissionEmpty(t, pool)

	                                                              
	if err := pool.dbManager.SavePendingAnyTx(late200); err != nil {
		t.Fatalf("save pending late200: %v", err)
	}
	if err := pool.dbManager.ForceFlushHot(); err != nil {
		t.Fatalf("flush pending: %v", err)
	}
	restored, err := NewTxPoolWithConfig(pool.dbManager, realAdmissionValidator{}, "", pool.Logger, pool.cfg)
	if err != nil {
		t.Fatalf("reopen pool: %v", err)
	}
	t.Cleanup(func() { _ = restored.Stop() })
	if restored.PendingLen() != 0 {
		t.Fatalf("expected restored pool to drop certified cp=200 tx, got %d", restored.PendingLen())
	}
}

func TestMaintainPendingSkipsCertGlobalReadWithoutCertSignTx(t *testing.T) {
	pool := newAdmissionPool(t, nil, "")
	user := utils.GenerateTestIdentity(45007)
	setAdmissionAccount(t, pool, user.Address, 0, "10000000")
	if err := pool.StoreAnyTx(admissionTransfer(t, user, 0, "1")); err != nil {
		t.Fatalf("store transfer: %v", err)
	}
	rawGlobal, _ := proto.Marshal(&pb.CertGlobalState{LastCheckpoint: 900, LastAssembledCert: 800})
	pool.dbManager.EnqueueSet(keys.KeyCertGlobal(), string(rawGlobal))
	if err := pool.dbManager.ForceFlushHot(); err != nil {
		t.Fatalf("flush cert global: %v", err)
	}
	pool.maintainPending(time.Now())
	if pool.lastAssembledCert.Load() != 0 {
		t.Fatalf("expected no KeyCertGlobal read without pending CertSignTx, got %d", pool.lastAssembledCert.Load())
	}
}
