package db

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/types"

	"github.com/cockroachdb/pebble"
	"google.golang.org/protobuf/proto"
)

func pendingTestManager(t *testing.T, dir string, queue bool) *Manager {
	t.Helper()
	m, e := NewManager(dir, logs.NewNodeLogger("history-pending", 0))
	if e != nil {
		t.Fatal(e)
	}
	if queue {
		m.InitWriteQueue(128, time.Hour)
	}
	t.Cleanup(m.Close)
	return m
}

func pendingTestState(t *testing.T, m *Manager, h uint64, id string, nonce uint64) []byte {
	t.Helper()
	raw, e := proto.Marshal(&pb.Account{Address: "pending-history-owner", Nonce: nonce})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = m.SyncFinalizedStateUpdatesForBlock(h, id, []interface{}{finalizedIdentityWriteOp{key: keys.KeyAccount("pending-history-owner"), value: raw}}, false); e != nil {
		t.Fatal(e)
	}
	return raw
}

func assertPendingStateUnchanged(t *testing.T, m *Manager, fingerprint, account []byte) {
	t.Helper()
	if !bytes.Equal(fingerprint, m.GetStateFingerprint()) {
		t.Fatal("history recovery changed StateDB root")
	}
	raw, e := m.Get(keys.KeyAccount("pending-history-owner"))
	if e != nil || !bytes.Equal(raw, account) {
		t.Fatalf("history recovery changed nonce/account: %x %v", raw, e)
	}
}

func assertPendingMissing(t *testing.T, m *Manager) {
	t.Helper()
	_, closer, e := m.runtimeDB.Get([]byte(keys.KeyHistoryPendingBundle()))
	if closer != nil {
		closer.Close()
	}
	if !errors.Is(e, pebble.ErrNotFound) {
		t.Fatalf("pending journal remains: %v", e)
	}
}

func TestHistoryPendingUncommittedRestartDoesNotPublish(t *testing.T) {
	dir := t.TempDir()
	m := pendingTestManager(t, dir, true)
	account := pendingTestState(t, m, 1, "parent-1", 5)
	root := append([]byte(nil), m.GetStateFingerprint()...)
	bundle := historyPruneBundle(t, 2, "parent-1")
	before := atomic.LoadUint64(&m.writeQueueEnqueueTotal)
	if e := m.PrepareHistoryPending(1, bundle); e != nil {
		t.Fatal(e)
	}
	if atomic.LoadUint64(&m.writeQueueEnqueueTotal) != before {
		t.Fatal("pending prepare used asynchronous queue")
	}
	if e := m.ClearHistoryPending(2, bundle.Block.BlockHash); e == nil {
		t.Fatal("cleared uncommitted preparation")
	}
	m.Close()
	m = pendingTestManager(t, dir, false)
	if got, e := m.RecoverHistoryPendingBundle(1); e != nil || !proto.Equal(got, bundle) {
		t.Fatal("discarded journal did not request local cache reset", got, e)
	}
	assertPendingMissing(t, m)
	for _, key := range []string{keys.KeyBlockData(bundle.Block.BlockHash), keys.KeyBlockReadModel(bundle.Block.BlockHash), keys.KeyVMCommitHeight(2)} {
		if _, e := m.GetKV(key); !errors.Is(e, pebble.ErrNotFound) {
			t.Fatalf("uncommitted history published %s: %v", key, e)
		}
	}
	assertPendingStateUnchanged(t, m, root, account)
}

func TestHistoryPendingCommittedCrashWindowsRecoverWithoutStateReplay(t *testing.T) {
	for _, stage := range []string{"state-identity-durable", "model-durable", "records-durable", "before-clear"} {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			m := pendingTestManager(t, dir, true)
			pendingTestState(t, m, 1, "parent-1", 5)
			bundle := historyPruneBundle(t, 2, "parent-1")
			                                                                  
			bundle.ReadModel.Mutations = []*pb.ReadModelMutation{{Ordinal: 0, Key: keys.KeyAccount("pending-history-owner"), Value: []byte("must never replay")}}
			if e := pb.SealBlockReadModel(bundle.ReadModel); e != nil {
				t.Fatal(e)
			}
			if e := m.PrepareHistoryPending(1, bundle); e != nil {
				t.Fatal(e)
			}
			account := pendingTestState(t, m, 2, bundle.Block.BlockHash, 6)
			root := append([]byte(nil), m.GetStateFingerprint()...)
			m.historyPendingMu.Lock()
			got, e := m.recoverHistoryPendingBundleLocked(1, func(at string) error {
				if at == stage {
					return fmt.Errorf("crash after %s", at)
				}
				return nil
			})
			m.historyPendingMu.Unlock()
			if e == nil || got != nil {
				t.Fatal("crash injection missed")
			}
			_, pending, e := m.readHistoryPending()
			if e != nil || pending == nil {
				t.Fatal("crash lost pending record", e)
			}
			assertPendingStateUnchanged(t, m, root, account)
			m.Close()
			m = pendingTestManager(t, dir, true)
			if got, e := m.RecoverHistoryPendingBundle(1); e != nil || !proto.Equal(got, bundle) {
				t.Fatal("restored journal missing original bundle", e)
			}
			if e := m.verifyHistoryPendingRecords(bundle); e != nil {
				t.Fatal(e)
			}
			assertPendingMissing(t, m)
			assertPendingStateUnchanged(t, m, root, account)
			if got, e := m.RecoverHistoryPendingBundle(1); e != nil || got != nil {
				t.Fatal("empty journal triggered cache reset", got, e)
			}
			if e := m.ClearHistoryPending(2, bundle.Block.BlockHash); e != nil {
				t.Fatal(e)
			}
		})
	}
}

func TestHistoryPendingIdentityAndHeightFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		pendingHeight, stateHeight uint64
		stateID                    string
	}{{"ahead", 2, 3, "later"}, {"behind", 4, 1, "parent"}, {"conflict", 2, 2, "other-block"}} {
		t.Run(tc.name, func(t *testing.T) {
			m := pendingTestManager(t, t.TempDir(), true)
			pendingTestState(t, m, tc.stateHeight, tc.stateID, 9)
			bundle := historyPruneBundle(t, tc.pendingHeight, "parent")
			raw, e := encodeObserverJournal(1, bundle)
			if e != nil {
				t.Fatal(e)
			}
			if e := m.runtimeDB.Set([]byte(keys.KeyHistoryPendingBundle()), raw, pebble.Sync); e != nil {
				t.Fatal(e)
			}
			if e := m.RecoverHistoryPending(1); e == nil {
				t.Fatal("inconsistent StateDB history accepted")
			}
			_, pending, e := m.readHistoryPending()
			if e != nil || !bytes.Equal(raw, pending) {
				t.Fatal("failed recovery discarded journal", e)
			}
			if _, e := m.GetKV(keys.KeyBlockData(bundle.Block.BlockHash)); !errors.Is(e, pebble.ErrNotFound) {
				t.Fatal("conflict published block", e)
			}
		})
	}
}

func TestHistoryPendingQueueInitializationAndConcurrentIdempotency(t *testing.T) {
	m := pendingTestManager(t, t.TempDir(), false)
	pendingTestState(t, m, 1, "parent", 5)
	bundle := historyPruneBundle(t, 2, "parent")
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e := m.PrepareHistoryPending(1, bundle); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	pendingTestState(t, m, 2, bundle.Block.BlockHash, 6)
	if e := m.RecoverHistoryPending(1); e == nil {
		t.Fatal("uninitialized queue did not fail")
	}
	if e := m.ClearHistoryPending(2, "different-id"); e == nil {
		t.Fatal("wrong identity cleared journal")
	}
	m.InitWriteQueue(128, time.Hour)
	if e := m.RecoverHistoryPending(1); e != nil {
		t.Fatal(e)
	}
	assertPendingMissing(t, m)
}

func TestHistoryPendingPrepareDoesNotOverwriteCommittedRecords(t *testing.T) {
	m := pendingTestManager(t, filepath.Join(t.TempDir(), "data"), true)
	pendingTestState(t, m, 1, "parent", 1)
	first := historyPruneBundle(t, 2, "parent")
	if e := m.PrepareHistoryPending(1, first); e != nil {
		t.Fatal(e)
	}
	pendingTestState(t, m, 2, first.Block.BlockHash, 2)
	second := historyPruneBundle(t, 3, first.Block.BlockHash)
	if e := m.PrepareHistoryPending(1, second); e != nil {
		t.Fatal(e)
	}
	if e := m.verifyHistoryPendingRecords(first); e != nil {
		t.Fatal(e)
	}
	_, raw, e := m.readHistoryPending()
	if e != nil {
		t.Fatal(e)
	}
	got, e := decodeObserverJournal(1, raw)
	if e != nil || !proto.Equal(got, second) {
		t.Fatal("new journal replaced unrecovered prior records", e)
	}
}

func TestHistoryPendingClearRequiresActualDurableRecords(t *testing.T) {
	m := pendingTestManager(t, t.TempDir(), true)
	pendingTestState(t, m, 1, "parent", 1)
	bundle := historyPruneBundle(t, 2, "parent")
	if e := m.PrepareHistoryPending(1, bundle); e != nil {
		t.Fatal(e)
	}
	pendingTestState(t, m, 2, bundle.Block.BlockHash, 2)
	if e := m.ClearHistoryPending(2, bundle.Block.BlockHash); e == nil {
		t.Fatal("clear accepted missing durable records")
	}
	if e := m.SaveBlock(bundle.Block); e != nil {
		t.Fatal(e)
	}
	if e := m.ClearHistoryPending(2, bundle.Block.BlockHash); e == nil {
		t.Fatal("block cache was mistaken for durable records")
	}
	if e := m.RecoverHistoryPending(1); e != nil {
		t.Fatal(e)
	}
	assertPendingMissing(t, m)
}

func pendingProductionBundle(t testing.TB) *pb.GetBlockResponse {
	t.Helper()
	hash := sha256.Sum256(nil)
	block := &pb.Block{Header: &pb.BlockHeader{Height: 2, PrevBlockHash: "parent", StateRoot: bytes.Repeat([]byte{1}, 32)}}
	for i := 0; i < 5000; i++ {
		id := fmt.Sprintf("tx-%064d", i)
		block.Body = append(block.Body, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{Base: &pb.BaseMessage{TxId: id}}}})
		h := sha256.New()
		h.Write(hash[:])
		h.Write([]byte(id))
		copy(hash[:], h.Sum(nil))
	}
	block.Header.TxsHash = hex.EncodeToString(hash[:])
	header := types.BlockHeader{Height: 2, ParentID: "parent", StateRoot: string(block.Header.StateRoot), TxHash: block.Header.TxsHash}
	block.BlockHash = header.ComputeIDForChain(1)
	model := &pb.BlockReadModel{Height: 2, BlockId: block.BlockHash, ParentId: "parent", SchemaVersion: pb.BlockReadModelSchemaVersion}
	for i := 0; i < 45000; i++ {
		model.Mutations = append(model.Mutations, &pb.ReadModelMutation{Ordinal: uint32(i), Key: fmt.Sprintf("future_pos_history_owner_%020d", i), Value: bytes.Repeat([]byte{byte(i)}, 256)})
	}
	if e := pb.SealBlockReadModel(model); e != nil {
		t.Fatal(e)
	}
	return &pb.GetBlockResponse{Block: block, ReadModel: model}
}

func TestHistoryPendingProductionSizeUsesSingleSynchronousSlot(t *testing.T) {
	m := pendingTestManager(t, t.TempDir(), false)
	account := pendingTestState(t, m, 1, "parent", 5)
	root := append([]byte(nil), m.GetStateFingerprint()...)
	bundle := pendingProductionBundle(t)
	before := atomic.LoadUint64(&m.writeQueueEnqueueTotal)
	start := time.Now()
	if e := m.PrepareHistoryPending(1, bundle); e != nil {
		t.Fatal(e)
	}
	elapsed := time.Since(start)
	_, raw, e := m.readHistoryPending()
	if e != nil {
		t.Fatal(e)
	}
	if len(raw) != proto.Size(bundle) {
		t.Fatal("journal size mismatch")
	}
	if atomic.LoadUint64(&m.writeQueueEnqueueTotal) != before {
		t.Fatal("per-mutation queue writes introduced")
	}
	assertPendingStateUnchanged(t, m, root, account)
	if e := m.RecoverHistoryPending(1); e != nil {
		t.Fatal(e)
	}
	assertPendingStateUnchanged(t, m, root, account)
	t.Logf("5000 tx / 45000 mutations: %d bytes, prepare=%s; one synced runtime Set, queue writes=0, StateDB mutations=0, prefix scans=0", len(raw), elapsed)
}

func BenchmarkHistoryPendingPrepare5000Tx(b *testing.B) {
	m, e := NewManager(b.TempDir(), logs.NewNodeLogger("pending-bench", 0))
	if e != nil {
		b.Fatal(e)
	}
	defer m.Close()
	if _, e = m.SyncFinalizedStateUpdatesForBlock(1, "parent", nil, false); e != nil {
		b.Fatal(e)
	}
	bundle := pendingProductionBundle(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if e := m.PrepareHistoryPending(1, bundle); e != nil {
			b.Fatal(e)
		}
		b.StopTimer()
		if e := m.RecoverHistoryPending(1); e != nil {
			b.Fatal(e)
		}
		b.StartTimer()
	}
}

func BenchmarkHistoryPendingClear5000Tx(b *testing.B) {
	m, err := NewManager(b.TempDir(), logs.NewNodeLogger("pending-clear-bench", 0))
	if err != nil {
		b.Fatal(err)
	}
	defer m.Close()
	m.InitWriteQueue(128, time.Hour)
	bundle := pendingProductionBundle(b)
	height, id := bundle.Block.Header.Height, bundle.Block.BlockHash
	if _, err := m.SyncFinalizedStateUpdatesForBlock(height, id, nil, false); err != nil {
		b.Fatal(err)
	}
	if err := m.SaveBlock(bundle.Block); err != nil {
		b.Fatal(err)
	}
	model, err := ProtoMarshal(bundle.ReadModel)
	if err != nil {
		b.Fatal(err)
	}
	m.EnqueueSet(keys.KeyBlockReadModel(id), string(model))
	m.EnqueueSet(keys.KeyVMCommitHeight(height), id)
	if err := m.ForceFlush(); err != nil {
		b.Fatal(err)
	}
	raw, err := encodeObserverJournal(1, bundle)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		if err := m.runtimeDB.Set([]byte(keys.KeyHistoryPendingBundle()), raw, pebble.Sync); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if err := m.ClearHistoryPending(height, id); err != nil {
			b.Fatal(err)
		}
	}
}

func TestHistoryPendingRejectsFutureStateIdentityWithoutDeletingJournal(t *testing.T) {
	for _, matching := range []bool{false, true} {
		t.Run(fmt.Sprint(matching), func(t *testing.T) {
			m := pendingTestManager(t, t.TempDir(), true)
			pendingTestState(t, m, 1, "parent", 1)
			bundle := historyPruneBundle(t, 2, "parent")
			if e := m.PrepareHistoryPending(1, bundle); e != nil {
				t.Fatal(e)
			}
			id := "inconsistent-future-id"
			if matching {
				id = bundle.Block.BlockHash
			}
			pendingTestState(t, m, 2, id, 2)
			                                                                    
			                                                               
			account := pendingTestState(t, m, 1, "parent", 1)
			root := append([]byte(nil), m.GetStateFingerprint()...)
			if h, _, e := m.GetFinalizedStateHeight(); e != nil || h != 1 {
				t.Fatal(h, e)
			}
			if _, exists, e := m.FinalizedStateBlockID(2); e != nil || !exists {
				t.Fatal(exists, e)
			}
			_, before, e := m.readHistoryPending()
			if e != nil {
				t.Fatal(e)
			}
			if got, e := m.RecoverHistoryPendingBundle(1); e == nil || got != nil {
				t.Fatal("future StateDB identity was treated as uncommitted", got, e)
			}
			_, after, e := m.readHistoryPending()
			if e != nil || !bytes.Equal(before, after) {
				t.Fatal("inconsistent pending journal discarded", e)
			}
			assertPendingStateUnchanged(t, m, root, account)
			if _, e := m.GetKV(keys.KeyBlockData(bundle.Block.BlockHash)); !errors.Is(e, pebble.ErrNotFound) {
				t.Fatal("inconsistent history published", e)
			}
		})
	}
}
