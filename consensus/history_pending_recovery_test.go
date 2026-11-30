package consensus

import (
	"context"
	"dex/assetid"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/txpool"
	"dex/txverify"
	"dex/types"
	"dex/utils"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

                                                                              
                                                                                 
type pendingRecoveryStateDB struct {
	*db.Manager
	failAfterState atomic.Bool
	commits        atomic.Int64
}

func (d *pendingRecoveryStateDB) SyncFinalizedStateUpdatesForBlock(height uint64, id string, ops []interface{}, checkpoint bool) (int, error) {
	d.commits.Add(1)
	n, err := d.Manager.SyncFinalizedStateUpdatesForBlock(height, id, ops, checkpoint)
	if err == nil && d.failAfterState.CompareAndSwap(true, false) {
		return n, errors.New("injected crash after StateDB before history sidecar")
	}
	return n, err
}

func pendingRecoveryNonce(t *testing.T, manager *db.Manager, owner string) uint64 {
	t.Helper()
	raw, err := manager.Get(keys.KeyAccount(owner))
	require.NoError(t, err)
	account := new(pb.Account)
	require.NoError(t, proto.Unmarshal(raw, account))
	return account.Nonce
}

func assertPendingRecoveryHistory(t *testing.T, manager *db.Manager, block *pb.Block) {
	t.Helper()
	raw, err := manager.GetKV(keys.KeyBlockData(block.BlockHash))
	require.NoError(t, err)
	finalized := new(pb.Block)
	require.NoError(t, proto.Unmarshal(raw, finalized))
	require.Equal(t, block.BlockHash, finalized.BlockHash)
	for _, tx := range finalized.Body {
		require.Equal(t, pb.Status_SUCCEED, tx.GetBase().Status)
		require.Equal(t, block.Header.Height, tx.GetBase().ExecutedHeight)
	}
	raw, err = manager.GetKV(keys.KeyBlockReadModel(block.BlockHash))
	require.NoError(t, err)
	model := new(pb.BlockReadModel)
	require.NoError(t, proto.Unmarshal(raw, model))
	require.NoError(t, db.ValidateObserverBlock(1, &pb.GetBlockResponse{Block: finalized, ReadModel: model}))
	raw, err = manager.GetKV(keys.KeyVMCommitHeight(block.Header.Height))
	require.NoError(t, err)
	require.Equal(t, block.BlockHash, string(raw))
	raw, _ = manager.GetKV(keys.KeyHistoryPendingBundle())
	require.Empty(t, raw, "the repaired durable records must clear its pending journal")
}

func TestHistoryPendingRealStoreRestartRepairsBothCommittedCrashWindows(t *testing.T) {
	for _, afterState := range []bool{true, false} {
		name := "after_vm_before_saveblock"
		if afterState {
			name = "after_statedb_before_sidecar"
		}
		t.Run(name, func(t *testing.T) {
			manager, store, key, cfg := newObserverStoreFixture(t)
			block := observerTestBlock(t, store, key, 3)
			wrapper := &pendingRecoveryStateDB{Manager: manager}
			wrapper.failAfterState.Store(afterState)
			store.vmExecutor.DB = wrapper
			                                                                
			                                                                   
			err := store.vmExecutor.CommitFinalizedBlock(block)
			if afterState {
				require.ErrorContains(t, err, "after StateDB")
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, int64(1), wrapper.commits.Load())
			_, accepted := store.GetLastAccepted()
			require.Equal(t, uint64(598), accepted)
			raw, _ := manager.GetKV(keys.KeyBlockData(block.BlockHash))
			require.Empty(t, raw, "fixture must interrupt before SaveBlock")
			raw, _ = manager.GetKV(keys.KeyHistoryPendingBundle())
			require.NotEmpty(t, raw)
			root := append([]byte(nil), manager.GetStateFingerprint()...)
			require.Equal(t, uint64(3), pendingRecoveryNonce(t, manager, key.GetAddress()))
			dir := manager.DataDirectory()
			manager.Close()
			clearCachedBlockForTest(block.BlockHash)
			restarted, err := db.NewManagerWithConfig(dir, logs.NewNodeLogger("history-pending-restart", 0), cfg)
			require.NoError(t, err)
			restarted.InitWriteQueue(4096, time.Hour)
			t.Cleanup(restarted.Close)
			recovered := NewRealBlockStore(types.NodeID(key.GetAddress()), restarted, nil, cfg).(*RealBlockStore)
			require.NoError(t, recovered.RecoveryError())
			id, height := recovered.GetLastAccepted()
			require.Equal(t, uint64(599), height)
			require.Equal(t, block.BlockHash, id)
			assertPendingRecoveryHistory(t, restarted, block)
			require.Equal(t, root, restarted.GetStateFingerprint())
			require.Equal(t, uint64(3), pendingRecoveryNonce(t, restarted, key.GetAddress()))
			require.ErrorIs(t, recovered.SetFinalized(599, block.BlockHash), ErrAlreadyFinalized)
			require.Equal(t, root, restarted.GetStateFingerprint())
		})
	}
}

func pendingRecoveryFinalizedEvents(bus *frontierCoreTestEventBus) int {
	bus.mu.Lock()
	defer bus.mu.Unlock()
	n := 0
	for _, event := range bus.events {
		if event.Type() == types.EventBlockFinalized {
			n++
		}
	}
	return n
}

func TestHistoryPendingRealStoreRetryAndBackgroundRepairWithoutReplay(t *testing.T) {
	for _, background := range []bool{false, true} {
		name := "same_process_retry"
		if background {
			name = "background_without_new_block"
		}
		t.Run(name, func(t *testing.T) {
			manager, store, key, _ := newObserverStoreFixture(t)
			                                                                       
			                                                                   
			                                                                     
			baseline := observerTestBlock(t, store, key, 0)
			require.NoError(t, store.SetFinalized(baseline.Header.Height, baseline.BlockHash))
			block := observerTestBlock(t, store, key, 3)
			height := block.Header.Height
			wrapper := &pendingRecoveryStateDB{Manager: manager}
			wrapper.failAfterState.Store(true)
			store.vmExecutor.DB = wrapper
			bus := &frontierCoreTestEventBus{}
			store.SetEventBus(bus)
			require.ErrorContains(t, store.SetFinalized(height, block.BlockHash), "after StateDB")
			require.Zero(t, pendingRecoveryFinalizedEvents(bus))
			root := append([]byte(nil), manager.GetStateFingerprint()...)
			candidate, exists := store.Get(block.BlockHash)
			require.True(t, exists)
			err := store.ValidateCandidatePreStateRoot(candidate)
			require.Error(t, err)
			require.NotErrorIs(t, err, ErrInvalidCandidatePreStateRoot, "interrupted applied state is a temporary local error, not an invalid candidate")
			_, exists = store.Get(block.BlockHash)
			require.True(t, exists, "the correctly committed candidate must not be discarded")

			                                                                    
			                                                                         
			probe := keys.KeyFuturePosition("pending-recovery-cache-probe")
			cached, handled, err := store.vmExecutor.HotState.Get(probe, func(string) ([]byte, error) { return []byte("stale"), nil })
			require.NoError(t, err)
			require.True(t, handled)
			require.Equal(t, []byte("stale"), cached)
			if background {
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan struct{})
				go func() { defer close(done); store.runObserverRecovery(ctx) }()
				t.Cleanup(func() { cancel(); <-done })
				require.Eventually(t, func() bool {
					_, accepted := store.GetLastAccepted()
					return accepted == height
				}, 4*time.Second, 10*time.Millisecond)
			} else {
				require.ErrorIs(t, store.SetFinalized(height, block.BlockHash), ErrAlreadyFinalized)
			}
			require.Equal(t, int64(1), wrapper.commits.Load())
			require.Equal(t, 1, pendingRecoveryFinalizedEvents(bus))
			require.Equal(t, root, manager.GetStateFingerprint())
			require.Equal(t, uint64(3), pendingRecoveryNonce(t, manager, key.GetAddress()))
			assertPendingRecoveryHistory(t, manager, block)
			cached, handled, err = store.vmExecutor.HotState.Get(probe, manager.Get)
			require.ErrorContains(t, err, "not found", "cache reset must read the authoritative absent value")
			require.True(t, handled)
			require.Empty(t, cached, "post-crash execution must not use a stale hot-state value")
			require.ErrorIs(t, store.SetFinalized(height, block.BlockHash), ErrAlreadyFinalized)
			require.Equal(t, 1, pendingRecoveryFinalizedEvents(bus), "deduplicated recovery must not publish finality twice")

			next := pendingRecoveryNextTransfer(t, store, key, 3)
			require.NoError(t, store.SetFinalized(height+1, next.BlockHash))
			require.Equal(t, int64(2), wrapper.commits.Load())
			require.Equal(t, 2, pendingRecoveryFinalizedEvents(bus))
			require.Equal(t, uint64(4), pendingRecoveryNonce(t, manager, key.GetAddress()))
			assertPendingRecoveryHistory(t, manager, next)
		})
	}
}

func pendingRecoveryNextTransfer(t *testing.T, store *RealBlockStore, key *utils.KeyManager, nonce uint64) *pb.Block {
	t.Helper()
	parent, height := store.GetLastAccepted()
	height++
	output, proof, err := key.GenerateVRF(height, 0, parent, types.NodeID(key.GetAddress()))
	require.NoError(t, err)
	block := &pb.Block{Header: &pb.BlockHeader{Height: height, PrevBlockHash: parent, Timestamp: int64(height),
		Miner: keys.KeyNode() + key.GetAddress(), PublicKey: proposalValidationBLSKey(t, key),
		VrfProof: proof, VrfOutput: output, StateRoot: store.dbManager.GetStateFingerprint()}}
	tx := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{FromAddress: key.GetAddress(), ChainId: 1, Nonce: nonce, Fee: "1000", Status: pb.Status_PENDING},
		To:   observerTestReceiver, TokenAddress: assetid.FB, Amount: "100",
	}}}
	_, err = txverify.SignWithKeyManager(tx, key)
	require.NoError(t, err)
	block.Body = []*pb.AnyTx{tx}
	block.Header.TxsHash = txpool.ComputeTxsHash(block.Body)
	converted, err := (&ConsensusAdapter{}).DBBlockToConsensus(block)
	require.NoError(t, err)
	block.BlockHash = converted.Header.ComputeIDForChain(1)
	block.MinerSignature, err = signBlockProposal(key, block.BlockHash)
	require.NoError(t, err)
	t.Cleanup(func() { clearCachedBlockForTest(block.BlockHash) })
	require.True(t, CacheBlock(block))
	converted, err = (&ConsensusAdapter{}).DBBlockToConsensus(block)
	require.NoError(t, err)
	_, err = store.Add(converted)
	require.NoError(t, err)
	return block
}
