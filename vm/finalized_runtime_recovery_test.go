package vm_test

import (
	"dex/assetid"
	"errors"
	"strings"
	"testing"

	"dex/keys"
	"dex/pb"
	"dex/vm"

	"google.golang.org/protobuf/proto"
)

type runtimeAheadRecoveryDB struct {
	*finalizedCrashBoundaryDB
	tip        uint64
	recoverErr error
}

func (db *runtimeAheadRecoveryDB) GetFinalizedStateHeight() (uint64, bool, error) {
	return db.tip, true, nil
}

func (db *runtimeAheadRecoveryDB) SyncFinalizedStateUpdatesForBlock(height uint64, blockID string, updates []interface{}, forceCheckpoint bool) (int, error) {
	n, err := db.finalizedCrashBoundaryDB.SyncFinalizedStateUpdatesForBlock(height, blockID, updates, forceCheckpoint)
	if err == nil {
		db.tip = height
	}
	return n, err
}

func (db *runtimeAheadRecoveryDB) RecoverFinalizedStateCommit(height uint64, blockID string, forceCheckpoint bool) error {
	if db.recoverErr != nil {
		return db.recoverErr
	}
	return db.finalizedCrashBoundaryDB.RecoverFinalizedStateCommit(height, blockID, forceCheckpoint)
}

func runtimeAheadRecoveryFixture(t *testing.T) (*runtimeAheadRecoveryDB, *vm.Executor, *pb.Block) {
	t.Helper()
	db := &runtimeAheadRecoveryDB{finalizedCrashBoundaryDB: newFinalizedCrashBoundaryDB(), tip: 652}
	db.stateBlocks[652] = "block-652"
	account, _ := proto.Marshal(&pb.Account{Address: "recovery-alice"})
	balance, _ := proto.Marshal(&pb.TokenBalanceRecord{Balance: &pb.TokenBalance{Balance: "1000000", MinerLockedBalance: "0"}})
	db.data[keys.KeyAccount("recovery-alice")] = account
	db.data[keys.KeyBalance("recovery-alice", assetid.FB)] = balance
	tx := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{TxId: "recovery-transfer", FromAddress: "recovery-alice", Fee: "1000"},
		To:   "recovery-bob", TokenAddress: assetid.FB, Amount: "100",
	}}}
	block := &pb.Block{BlockHash: "block-653-original", Header: &pb.BlockHeader{Height: 653, PrevBlockHash: "block-652"}, Body: []*pb.AnyTx{tx}}
	db.data[keys.KeyVMCommitHeight(653)] = []byte(block.BlockHash)
	db.data[keys.KeyVMAppliedTx(tx.GetTxId())] = []byte("SUCCEED")
	registry := vm.NewHandlerRegistry()
	if err := vm.RegisterDefaultHandlers(registry); err != nil {
		t.Fatal(err)
	}
	return db, vm.NewExecutor(db, registry, vm.NewSpecExecLRU(16)), block
}

func assertRuntimeRecoveryFunds(t *testing.T, db *runtimeAheadRecoveryDB) {
	t.Helper()
	accountRaw, _ := db.Get(keys.KeyAccount("recovery-alice"))
	var account pb.Account
	if err := proto.Unmarshal(accountRaw, &account); err != nil {
		t.Fatal(err)
	}
	balanceRaw, _ := db.Get(keys.KeyBalance("recovery-alice", assetid.FB))
	var balance pb.TokenBalanceRecord
	if err := proto.Unmarshal(balanceRaw, &balance); err != nil {
		t.Fatal(err)
	}
	if account.Nonce != 1 || balance.GetBalance().GetBalance() != "998900" {
		t.Fatalf("replay changed nonce/funds incorrectly: nonce=%d balance=%s", account.Nonce, balance.GetBalance().GetBalance())
	}
}

func TestFinalizedRuntimeAheadReplaysOriginalBlock(t *testing.T) {
	db, executor, block := runtimeAheadRecoveryFixture(t)
	if committed, _ := executor.IsBlockCommitted(653); committed {
		t.Fatal("runtime-ahead height reported StateDB committed")
	}
	if err := executor.CommitFinalizedBlock(block); err != nil {
		t.Fatal(err)
	}
	if db.blockSyncCalls != 1 || db.tip != 653 {
		t.Fatalf("actual StateDB executions=%d tip=%d", db.blockSyncCalls, db.tip)
	}
	assertRuntimeRecoveryFunds(t, db)
	if raw, _ := db.Get(keys.KeyBlockReadModel(block.BlockHash)); len(raw) == 0 {
		t.Fatal("runtime-ahead replay skipped metadata rebuild")
	}
	if err := executor.CommitFinalizedBlock(block); err != nil {
		t.Fatal(err)
	}
	if db.blockSyncCalls != 1 {
		t.Fatal("idempotent retry executed state twice")
	}
	assertRuntimeRecoveryFunds(t, db)
}

func TestFinalizedRuntimeAheadRejectsConflictBeforeExecution(t *testing.T) {
	db, executor, block := runtimeAheadRecoveryFixture(t)
	block.BlockHash = "different-block"
	if err := executor.CommitFinalizedBlock(block); err == nil || !strings.Contains(err.Error(), "different hash") {
		t.Fatalf("conflict accepted: %v", err)
	}
	if db.blockSyncCalls != 0 || db.tip != 652 {
		t.Fatal("conflict changed StateDB")
	}
}

func TestFinalizedSameIdentityRetriesDurabilityBarrier(t *testing.T) {
	db, executor, block := runtimeAheadRecoveryFixture(t)
	db.failHotFlush = true
	if err := executor.CommitFinalizedBlock(block); err == nil {
		t.Fatal("injected hot flush failure accepted")
	}
	assertRuntimeRecoveryFunds(t, db)
	db.recoverErr = errors.New("injected StateDB WAL sync failure")
	if err := executor.CommitFinalizedBlock(block); err == nil || !strings.Contains(err.Error(), "WAL sync failure") {
		t.Fatalf("same identity bypassed durability retry: %v", err)
	}
	db.recoverErr = nil
	db.failHotFlush = false
	if err := executor.CommitFinalizedBlock(block); err != nil {
		t.Fatal(err)
	}
	if db.blockSyncCalls != 1 || db.recoveryCalls != 1 {
		t.Fatalf("executions=%d recovery=%d", db.blockSyncCalls, db.recoveryCalls)
	}
	assertRuntimeRecoveryFunds(t, db)
}
