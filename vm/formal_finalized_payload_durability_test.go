package vm_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"dex/assetid"
	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/vm"

	"github.com/cockroachdb/pebble"
	"google.golang.org/protobuf/proto"
)

type payloadBarrierDB struct {
	*runtimeAheadRecoveryDB
	events                []string
	payloads              map[string]*pb.Block
	deletedPayloads       []string
	failPersistErr        error
	failSyncBeforeApply   error
	failSyncAfterIdentity error
}

func newPayloadBarrierDB(tip uint64, tipBlockID string) *payloadBarrierDB {
	base := &runtimeAheadRecoveryDB{finalizedCrashBoundaryDB: newFinalizedCrashBoundaryDB(), tip: tip}
	if tip > 0 && tipBlockID != "" {
		base.stateBlocks[tip] = tipBlockID
	}
	return &payloadBarrierDB{
		runtimeAheadRecoveryDB: base,
		payloads:               make(map[string]*pb.Block),
	}
}

func (d *payloadBarrierDB) PersistFinalizedBlockPayload(block *pb.Block) (int, error) {
	d.events = append(d.events, "persist_payload")
	if d.failPersistErr != nil {
		return 0, d.failPersistErr
	}
	cloned, ok := proto.Clone(block).(*pb.Block)
	if !ok || cloned == nil {
		return 0, errors.New("clone block failed")
	}
	raw, err := proto.Marshal(cloned)
	if err != nil {
		return 0, err
	}
	d.payloads[block.BlockHash] = cloned
	return len(raw), nil
}

func (d *payloadBarrierDB) DeleteUncommittedBlockPayload(blockID string) error {
	d.events = append(d.events, "delete_payload")
	d.deletedPayloads = append(d.deletedPayloads, blockID)
	delete(d.payloads, blockID)
	return nil
}

func (d *payloadBarrierDB) SyncFinalizedStateUpdatesForBlock(height uint64, blockID string, updates []interface{}, forceCheckpoint bool) (int, error) {
	d.events = append(d.events, "sync_state")
	if d.failSyncBeforeApply != nil {
		return 0, d.failSyncBeforeApply
	}
	n, err := d.runtimeAheadRecoveryDB.SyncFinalizedStateUpdatesForBlock(height, blockID, updates, forceCheckpoint)
	if err != nil {
		return n, err
	}
	if d.failSyncAfterIdentity != nil {
		return n, d.failSyncAfterIdentity
	}
	return n, nil
}

func payloadBarrierFixture(t *testing.T) (*payloadBarrierDB, *vm.Executor, *pb.Block) {
	t.Helper()
	store := newPayloadBarrierDB(652, "block-652")
	account, _ := proto.Marshal(&pb.Account{Address: "payload-alice"})
	balance, _ := proto.Marshal(&pb.TokenBalanceRecord{Balance: &pb.TokenBalance{Balance: "1000000", MinerLockedBalance: "0"}})
	store.data[keys.KeyAccount("payload-alice")] = account
	store.data[keys.KeyBalance("payload-alice", assetid.FB)] = balance
	tx := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{TxId: "payload-transfer-653", FromAddress: "payload-alice", Fee: "1000"},
		To:   "payload-bob", TokenAddress: assetid.FB, Amount: "250",
	}}}
	block := &pb.Block{
		BlockHash: "block-653-payload",
		Header:    &pb.BlockHeader{Height: 653, PrevBlockHash: "block-652"},
		Body:      []*pb.AnyTx{tx},
	}
	registry := vm.NewHandlerRegistry()
	if err := vm.RegisterDefaultHandlers(registry); err != nil {
		t.Fatal(err)
	}
	return store, vm.NewExecutor(store, registry, vm.NewSpecExecLRU(16)), block
}

func readPayloadFixtureAlice(t *testing.T, store *payloadBarrierDB) (uint64, string) {
	t.Helper()
	accountRaw, _ := store.Get(keys.KeyAccount("payload-alice"))
	var account pb.Account
	if err := proto.Unmarshal(accountRaw, &account); err != nil {
		t.Fatal(err)
	}
	balanceRaw, _ := store.Get(keys.KeyBalance("payload-alice", assetid.FB))
	var balance pb.TokenBalanceRecord
	if err := proto.Unmarshal(balanceRaw, &balance); err != nil {
		t.Fatal(err)
	}
	return account.Nonce, balance.GetBalance().GetBalance()
}

func TestFormalFinalizedPayloadOrderAndBarrier(t *testing.T) {
	store, executor, block := payloadBarrierFixture(t)
	if err := executor.CommitFinalizedBlock(block); err != nil {
		t.Fatalf("commit finalized block failed: %v", err)
	}
	wantEvents := []string{"persist_payload", "sync_state"}
	if !reflect.DeepEqual(store.events, wantEvents) {
		t.Fatalf("payloadDurableBeforeStateLive violated: events=%v want=%v", store.events, wantEvents)
	}
	persisted, ok := store.payloads[block.BlockHash]
	if !ok || persisted == nil || len(persisted.Body) != 1 {
		t.Fatalf("persisted payload missing or incomplete: %+v", persisted)
	}
	persistedBase := persisted.Body[0].GetBase()
	if persistedBase.GetStatus() != pb.Status_SUCCEED || persistedBase.GetExecutedHeight() != 653 {
		t.Fatalf("persisted payload missing materialized receipt metadata: status=%v height=%d",
			persistedBase.GetStatus(), persistedBase.GetExecutedHeight())
	}
	if persisted == block || block.Body[0].GetBase().GetStatus() != pb.Status_PENDING {
		t.Fatalf("MaterializeFinalizedPBBlock did not isolate status from input block: status=%v",
			block.Body[0].GetBase().GetStatus())
	}
	taken := executor.TakeCommittedBlock(block.BlockHash)
	if taken == nil || taken.BlockHash != block.BlockHash || taken.Body[0].GetBase().GetExecutedHeight() != 653 {
		t.Fatalf("TakeCommittedBlock returned unexpected block: %+v", taken)
	}
	if again := executor.TakeCommittedBlock(block.BlockHash); again != nil {
		t.Fatalf("TakeCommittedBlock was not one-shot: %+v", again)
	}
	nonce, bal := readPayloadFixtureAlice(t, store)
	if nonce != 1 || bal != "998750" {
		t.Fatalf("unexpected post-commit alice state: nonce=%d balance=%s", nonce, bal)
	}
}

func TestFormalFinalizedPayloadFailureBlocksStateCommit(t *testing.T) {
	store, executor, block := payloadBarrierFixture(t)
	store.failPersistErr = errors.New("injected archive payload sync failure")
	err := executor.CommitFinalizedBlock(block)
	if err == nil || !strings.Contains(err.Error(), "persist finalized block payload before state commit") {
		t.Fatalf("expected payload barrier error, got %v", err)
	}
	if store.blockSyncCalls != 0 || store.tip != 652 {
		t.Fatalf("payloadDurableBeforeStateDurable violated: syncCalls=%d tip=%d", store.blockSyncCalls, store.tip)
	}
	if _, committed, _ := store.FinalizedStateBlockID(653); committed {
		t.Fatal("StateDB recorded block identity after payload sync failure")
	}
	nonce, bal := readPayloadFixtureAlice(t, store)
	if nonce != 0 || bal != "1000000" {
		t.Fatalf("StateDB mutated after payload failure: nonce=%d balance=%s", nonce, bal)
	}
}

func TestFormalFinalizedPayloadCleanupAndWalRetryIsolation(t *testing.T) {
	t.Run("state-commit-failed-before-apply", func(t *testing.T) {
		store, executor, block := payloadBarrierFixture(t)
		store.failSyncBeforeApply = errors.New("injected pre-apply state error")
		err := executor.CommitFinalizedBlock(block)
		if err == nil || !strings.Contains(err.Error(), "sync finalized state failed") {
			t.Fatalf("expected state sync error, got %v", err)
		}
		if len(store.deletedPayloads) != 1 || store.deletedPayloads[0] != block.BlockHash {
			t.Fatalf("uncommitted orphan payload was not cleaned up: deleted=%v", store.deletedPayloads)
		}
		if _, exists := store.payloads[block.BlockHash]; exists {
			t.Fatal("orphan payload remained after pre-apply state failure")
		}
		if store.tip != 652 {
			t.Fatalf("tip moved on pre-apply failure: %d", store.tip)
		}
		store.failSyncBeforeApply = nil
		if err := executor.CommitFinalizedBlock(block); err != nil {
			t.Fatalf("retry after pre-apply cleanup failed: %v", err)
		}
		if _, exists := store.payloads[block.BlockHash]; !exists || store.tip != 653 {
			t.Fatalf("retry did not commit cleanly: payload=%t tip=%d", exists, store.tip)
		}
	})

	t.Run("wal-sync-failed-after-identity-visible", func(t *testing.T) {
		store, executor, block := payloadBarrierFixture(t)
		store.failSyncAfterIdentity = errors.New("injected StateDB WAL sync failure")
		err := executor.CommitFinalizedBlock(block)
		if err == nil || !strings.Contains(err.Error(), "WAL sync failure") {
			t.Fatalf("expected WAL sync error, got %v", err)
		}
		if len(store.deletedPayloads) != 0 {
			t.Fatalf("must not delete payload once StateDB identity is visible: deleted=%v", store.deletedPayloads)
		}
		if _, exists := store.payloads[block.BlockHash]; !exists {
			t.Fatal("payload disappeared after post-identity WAL sync failure")
		}
		store.failSyncAfterIdentity = nil
		store.recoverErr = errors.New("injected recovery WAL sync failure")
		if err := executor.CommitFinalizedBlock(block); err == nil || !strings.Contains(err.Error(), "recovery WAL sync failure") {
			t.Fatalf("expected recovery barrier failure, got %v", err)
		}
		store.recoverErr = nil
		if err := executor.CommitFinalizedBlock(block); err != nil {
			t.Fatalf("retry after WAL recovery failed: %v", err)
		}
		if store.blockSyncCalls != 1 || store.recoveryCalls != 1 {
			t.Fatalf("noDuplicateEffects violated: blockSyncCalls=%d recoveryCalls=%d", store.blockSyncCalls, store.recoveryCalls)
		}
		if _, exists := store.payloads[block.BlockHash]; !exists {
			t.Fatal("payload missing after idempotent WAL sync retry")
		}
		nonce, bal := readPayloadFixtureAlice(t, store)
		if nonce != 1 || bal != "998750" {
			t.Fatalf("duplicate execution on WAL retry: nonce=%d balance=%s", nonce, bal)
		}
	})
}

func TestFormalFinalizedPayloadRealPebbleWriteAhead(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	mgr, err := db.NewManagerWithConfig(dir, logs.NewNodeLogger("formal-vm-payload", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	mgrClosed := false
	defer func() {
		if !mgrClosed {
			mgr.Close()
		}
	}()
	mgr.InitWriteQueue(10000, time.Hour)

	alice := "0x1111111111111111111111111111111111111111"
	bob := "0x2222222222222222222222222222222222222222"
	aliceAcc, _ := proto.Marshal(&pb.Account{Address: alice})
	aliceBal, _ := proto.Marshal(&pb.TokenBalanceRecord{Balance: &pb.TokenBalance{Balance: "100000000", MinerLockedBalance: "0"}})
	bobAcc, _ := proto.Marshal(&pb.Account{Address: bob})
	bobBal, _ := proto.Marshal(&pb.TokenBalanceRecord{Balance: &pb.TokenBalance{Balance: "100000000", MinerLockedBalance: "0"}})
	fbTok, _ := proto.Marshal(&pb.Token{Address: assetid.FB, TotalSupply: "200000000"})
	for k, v := range map[string][]byte{
		keys.KeyAccount(alice):            aliceAcc,
		keys.KeyBalance(alice, assetid.FB): aliceBal,
		keys.KeyAccount(bob):              bobAcc,
		keys.KeyBalance(bob, assetid.FB):  bobBal,
		keys.KeyToken(assetid.FB):         fbTok,
	} {
		mgr.EnqueueSet(k, string(v))
	}
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	registry := vm.NewHandlerRegistry()
	if err := vm.RegisterDefaultHandlers(registry); err != nil {
		t.Fatal(err)
	}
	executor := vm.NewExecutor(mgr, registry, vm.NewSpecExecLRU(16))
	tx := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{TxId: "real-pebble-tx-1", FromAddress: alice, Fee: "1000"},
		To:   bob, TokenAddress: assetid.FB, Amount: "500",
	}}}
	block := &pb.Block{
		BlockHash: "block-1-real-pebble-payload",
		Header:    &pb.BlockHeader{Height: 1, PrevBlockHash: "genesis", StateRoot: mgr.GetStateFingerprint()},
		Body:      []*pb.AnyTx{tx},
	}
	if err := executor.CommitFinalizedBlock(block); err != nil {
		t.Fatalf("real Pebble CommitFinalizedBlock failed: %v", err)
	}
	                                                                         
	mgr.Close()
	mgrClosed = true

	archiveDB, err := pebble.Open(filepath.Join(dir, "archive"), &pebble.Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer archiveDB.Close()

	raw, closer, err := archiveDB.Get([]byte(keys.KeyBlockData(block.BlockHash)))
	if err != nil {
		t.Fatalf("write-ahead KeyBlockData missing from physical archiveDB: %v", err)
	}
	var persisted pb.Block
	unmarshalErr := proto.Unmarshal(raw, &persisted)
	_ = closer.Close()
	if unmarshalErr != nil {
		t.Fatalf("unmarshal KeyBlockData failed: %v", unmarshalErr)
	}
	if persisted.BlockHash != block.BlockHash || len(persisted.Body) != 1 ||
		persisted.Body[0].GetBase().GetStatus() != pb.Status_SUCCEED ||
		persisted.Body[0].GetBase().GetExecutedHeight() != 1 {
		t.Fatalf("persisted archive block mismatch: %+v", &persisted)
	}
	for _, indexKey := range []string{
		keys.KeyHeightBlocks(1),
		keys.KeyBlockIDToHeight(block.BlockHash),
		keys.KeyLatestHeight(),
	} {
		if _, c, getErr := archiveDB.Get([]byte(indexKey)); getErr == nil {
			_ = c.Close()
			t.Fatalf("PersistFinalizedBlockPayload unexpectedly wrote archive index key %s", indexKey)
		} else if !errors.Is(getErr, pebble.ErrNotFound) {
			t.Fatalf("unexpected error reading %s: %v", indexKey, getErr)
		}
	}
}
