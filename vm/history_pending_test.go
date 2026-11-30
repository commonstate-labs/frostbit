package vm

import (
	"dex/assetid"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"dex/config"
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

                                                                           
                                                                                  
type historyPendingBoundaryDB struct {
	*db.Manager
	failPrepare, failBeforeState, failAfterState bool
	prepares, recoveries, stateCommits           int
	gets, scans, batchGets                       int
	preparedBytes                                int
	prepareTime                                  time.Duration
	bundle                                       *pb.GetBlockResponse
}

func (d *historyPendingBoundaryDB) PrepareHistoryPending(chainID uint64, bundle *pb.GetBlockResponse) error {
	d.prepares++
	if d.failPrepare {
		return errors.New("injected pending journal failure")
	}
	start := time.Now()
	err := d.Manager.PrepareHistoryPending(chainID, bundle)
	d.prepareTime += time.Since(start)
	if err == nil {
		d.bundle = bundle
	}
	return err
}

func (d *historyPendingBoundaryDB) RecoverHistoryPendingBundle(chainID uint64) (*pb.GetBlockResponse, error) {
	d.recoveries++
	return d.Manager.RecoverHistoryPendingBundle(chainID)
}

func (d *historyPendingBoundaryDB) SyncFinalizedStateUpdatesForBlock(height uint64, blockID string, updates []interface{}, forceCheckpoint bool) (int, error) {
	d.stateCommits++
	if d.failBeforeState {
		return 0, errors.New("injected before StateDB commit")
	}
	n, err := d.Manager.SyncFinalizedStateUpdatesForBlock(height, blockID, updates, forceCheckpoint)
	if err == nil && d.failAfterState {
		return n, errors.New("injected after StateDB commit before sidecar")
	}
	return n, err
}

func (d *historyPendingBoundaryDB) Get(key string) ([]byte, error) {
	d.gets++
	return d.Manager.Get(key)
}

func (d *historyPendingBoundaryDB) Scan(prefix string) (map[string][]byte, error) {
	d.scans++
	return d.Manager.Scan(prefix)
}

func (d *historyPendingBoundaryDB) GetKVs(keys []string) (map[string][]byte, error) {
	d.batchGets++
	return d.Manager.GetKVs(keys)
}

                                                                               
                                                  
func sealHistoryPendingTestBlock(block *pb.Block, chainID uint64) {
	b := block.Header
	b.TxsHash = txpool.ComputeTxsHash(block.Body)
	header := types.BlockHeader{Height: b.Height, ParentID: b.PrevBlockHash, Timestamp: b.Timestamp,
		StateRoot: string(b.StateRoot), TxHash: b.TxsHash, Proposer: strings.TrimPrefix(b.Miner, keys.KeyNode()),
		Miner: b.Miner, Window: int(b.Window), VRFProof: b.VrfProof, VRFOutput: b.VrfOutput,
		PublicKey: b.PublicKey, OfflineReports: b.OfflineReports, SampledReports: b.SampledReports, OnlineReports: b.OnlineReports}
	block.BlockHash = header.ComputeIDForChain(chainID)
}

func newHistoryPendingVMFixture(t *testing.T, observer bool, txCount int) (*Executor, *historyPendingBoundaryDB, *pb.Block, string) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	manager, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("history-pending-vm", 0), cfg)
	require.NoError(t, err)
	manager.InitWriteQueue(4096, time.Hour)
	t.Cleanup(manager.Close)
	key := utils.NewKeyManager()
	require.NoError(t, key.InitKey(strings.Repeat("31", 32)))
	owner, receiver := key.GetAddress(), "0x1234567890abcdef1234567890abcdef12345678"
	seed := NewStateView(nil, nil)
	for _, address := range []string{owner, receiver} {
		seed.Set(keys.KeyAccount(address), mustMarshalProto(t, &pb.Account{Address: address}))
		SetBalance(seed, address, assetid.FB, &pb.TokenBalance{Balance: "1000000000000"})
	}
	seed.Set(keys.KeyToken(assetid.FB), mustMarshalProto(t, &pb.Token{Address: assetid.FB, TotalSupply: "2000000000000"}))
	_, err = manager.SyncFinalizedStateUpdatesForBlock(1, "pending-parent", writeOpsAsInterfaces(seed.Diff()), false)
	require.NoError(t, err)
	wrapped := &historyPendingBoundaryDB{Manager: manager}
	registry := NewHandlerRegistry()
	require.NoError(t, RegisterDefaultHandlers(registry))
	x := NewExecutor(wrapped, registry, nil)
	x.SetNetworkChainID(1)
	x.SetExplorerObserver(observer)
	x.LivenessTracker = &staticActiveLivenessTracker{miners: []string{owner}, active: map[string]bool{owner: true}}
	block := &pb.Block{Header: &pb.BlockHeader{Height: 2, PrevBlockHash: "pending-parent", Miner: keys.KeyNode() + owner, StateRoot: manager.GetStateFingerprint()}}
	for i := 0; i < txCount; i++ {
		tx := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{FromAddress: owner, ChainId: 1, Nonce: uint64(i), Fee: "1000", Status: pb.Status_PENDING},
			To:   receiver, TokenAddress: assetid.FB, Amount: "100",
		}}}
		_, err := txverify.SignWithKeyManager(tx, key)
		require.NoError(t, err)
		block.Body = append(block.Body, tx)
	}
	sealHistoryPendingTestBlock(block, 1)
	return x, wrapped, block, owner
}

func pendingVMNonce(t *testing.T, manager *db.Manager, owner string) uint64 {
	t.Helper()
	raw, err := manager.Get(keys.KeyAccount(owner))
	require.NoError(t, err)
	account := new(pb.Account)
	require.NoError(t, proto.Unmarshal(raw, account))
	return account.Nonce
}

func assertPendingVMHistory(t *testing.T, manager *db.Manager, block *pb.Block) {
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
}

func TestHistoryPendingVMRejectsUncommittedJournalAndRetries(t *testing.T) {
	x, manager, block, owner := newHistoryPendingVMFixture(t, true, 3)
	root := append([]byte(nil), manager.GetStateFingerprint()...)
	manager.failBeforeState = true
	require.ErrorContains(t, x.CommitFinalizedBlock(block), "before StateDB commit")
	require.Equal(t, 1, manager.prepares)
	raw, err := manager.GetKV(keys.KeyHistoryPendingBundle())
	require.NoError(t, err)
	require.NotEmpty(t, raw, "the complete journal must precede the state commit")
	require.Equal(t, root, manager.GetStateFingerprint())
	require.Zero(t, pendingVMNonce(t, manager.Manager, owner))
	for _, key := range []string{keys.KeyBlockData(block.BlockHash), keys.KeyBlockReadModel(block.BlockHash), keys.KeyVMCommitHeight(2)} {
		raw, _ = manager.GetKV(key)
		require.Empty(t, raw, "uncommitted execution must not publish %s", key)
	}
	require.NoError(t, manager.Manager.RecoverHistoryPending(1))
	raw, _ = manager.GetKV(keys.KeyHistoryPendingBundle())
	require.Empty(t, raw)
	for _, key := range []string{keys.KeyBlockData(block.BlockHash), keys.KeyBlockReadModel(block.BlockHash), keys.KeyVMCommitHeight(2)} {
		raw, _ = manager.GetKV(key)
		require.Empty(t, raw, "discard must not authorize history")
	}
	manager.failBeforeState = false
	require.NoError(t, x.CommitFinalizedBlock(block))
	require.Equal(t, uint64(3), pendingVMNonce(t, manager.Manager, owner))
	require.NoError(t, manager.Manager.RecoverHistoryPending(1))
	assertPendingVMHistory(t, manager.Manager, block)
}

func TestHistoryPendingVMPrepareFailureCannotAdvanceState(t *testing.T) {
	x, manager, block, owner := newHistoryPendingVMFixture(t, true, 1)
	root := append([]byte(nil), manager.GetStateFingerprint()...)
	manager.failPrepare = true
	require.ErrorContains(t, x.CommitFinalizedBlock(block), "pending journal failure")
	require.Zero(t, manager.stateCommits)
	require.Equal(t, root, manager.GetStateFingerprint())
	require.Zero(t, pendingVMNonce(t, manager.Manager, owner))
}

func TestHistoryPendingVMCommittedStateRetriesBeforeIdempotency(t *testing.T) {
	x, manager, block, owner := newHistoryPendingVMFixture(t, true, 3)
	manager.failAfterState = true
	require.ErrorContains(t, x.CommitFinalizedBlock(block), "after StateDB commit")
	root := append([]byte(nil), manager.GetStateFingerprint()...)
	require.NotEqual(t, block.Header.StateRoot, root, "a stale pre-state gate would reject this committed block")
	require.Equal(t, uint64(3), pendingVMNonce(t, manager.Manager, owner))
	raw, _ := manager.GetKV(keys.KeyBlockReadModel(block.BlockHash))
	require.Empty(t, raw, "injection must interrupt before the sidecar")
	manager.failAfterState = false
	require.NoError(t, x.CommitFinalizedBlock(block))
	require.Equal(t, 1, manager.prepares)
	require.Equal(t, 1, manager.stateCommits, "recovery must never execute the transaction/state batch twice")
	assertPendingVMHistory(t, manager.Manager, block)
	require.Equal(t, root, manager.GetStateFingerprint())
	require.Equal(t, uint64(3), pendingVMNonce(t, manager.Manager, owner))
	raw, _ = manager.GetKV(keys.KeyHistoryPendingBundle())
	require.Empty(t, raw)

	                                                                             
	                                                                     
	require.NoError(t, manager.Manager.PrepareHistoryPending(1, manager.bundle))
	require.NoError(t, x.CommitFinalizedBlock(block))
	require.Equal(t, 1, manager.stateCommits)
	assertPendingVMHistory(t, manager.Manager, block)
	require.Equal(t, root, manager.GetStateFingerprint())
	raw, _ = manager.GetKV(keys.KeyHistoryPendingBundle())
	require.Empty(t, raw)
}

func TestHistoryPendingVMRealStateDBPerformanceAndOrdinaryZeroIO(t *testing.T) {
	for _, count := range []int{255, 256, 257, 5000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			var ordinaryRoot []byte
			var ordinaryReads [3]int
			for _, observer := range []bool{false, true} {
				x, manager, block, owner := newHistoryPendingVMFixture(t, observer, count)
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				start := time.Now()
				require.NoError(t, x.CommitFinalizedBlock(block))
				elapsed := time.Since(start)
				runtime.ReadMemStats(&after)
				manager.preparedBytes = proto.Size(manager.bundle)
				require.Equal(t, uint64(count), pendingVMNonce(t, manager.Manager, owner))
				require.Equal(t, 1, manager.stateCommits)
				if observer {
					require.Equal(t, ordinaryRoot, manager.GetStateFingerprint())
					require.Equal(t, ordinaryReads, [3]int{manager.gets, manager.scans, manager.batchGets}, "history must not add execution-prefix scans or per-transaction reads")
					require.Equal(t, 1, manager.prepares, "one durable slot per block, never per transaction")
					require.Equal(t, 1, manager.recoveries)
					require.LessOrEqual(t, manager.preparedBytes, count*1024+4096, "journal size must remain linear in this workload")
					require.GreaterOrEqual(t, len(manager.bundle.ReadModel.Mutations), count)
					require.LessOrEqual(t, len(manager.bundle.ReadModel.Mutations), count+32)
					for _, tx := range manager.bundle.Block.Body {
						require.Equal(t, pb.Status_SUCCEED, tx.GetBase().Status)
					}
				} else {
					ordinaryRoot = append([]byte(nil), manager.GetStateFingerprint()...)
					ordinaryReads = [3]int{manager.gets, manager.scans, manager.batchGets}
					require.Zero(t, manager.prepares)
					require.Zero(t, manager.recoveries, "ordinary miners must not read the pending journal at commit")
					raw, _ := manager.GetKV(keys.KeyHistoryPendingBundle())
					require.Empty(t, raw)
				}
				t.Logf("observer=%v tx=%d stateBatches=%d gets=%d scans=%d batchGets=%d pendingWrites=%d pendingReads=%d pendingBytes=%d pendingEncodeAndFsync=%s total=%s allocatedBytes=%d allocations=%d", observer, count, manager.stateCommits, manager.gets, manager.scans, manager.batchGets, manager.prepares, manager.recoveries, manager.preparedBytes, manager.prepareTime, elapsed, after.TotalAlloc-before.TotalAlloc, after.Mallocs-before.Mallocs)
			}
		})
	}
}
