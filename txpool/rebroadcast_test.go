package txpool

import (
	"dex/interfaces"
	"dex/pb"
	"dex/utils"
	"sync"
	"testing"
	"time"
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
