package vm

import (
	"dex/assetid"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/queryevents"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestExplorerObserverStateViewWorkAndRollback(t *testing.T) {
	for _, n := range []int{255, 256, 257, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.Database.StateDB.ShardHexWidth = 1
			manager, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("observer-cost", 0), cfg)
			require.NoError(t, err)
			defer manager.Close()
			seed := NewStateView(nil, nil)
			SetBalance(seed, "alice", assetid.FB, &pb.TokenBalance{Balance: "100000000000"})
			_, err = manager.SyncStateUpdates(0, writeOpsAsInterfaces(seed.Diff()))
			require.NoError(t, err)
			var ordinary []WriteOp
			for _, enabled := range []bool{false, true} {
				gets, scans := 0, 0
				view := NewStateView(func(key string) ([]byte, error) { gets++; return manager.Get(key) }, func(prefix string) (map[string][]byte, error) { scans++; return manager.Scan(prefix) })
				view.(*overlayStateView).BindActivityObservation(enabled)
				                                                                         
				for i := 0; i < n; i++ {
					key := fmt.Sprintf("observer_overlay_%d", i)
					view.Set(key, []byte{1})
					view.Del(key)
				}
				start := time.Now()
				for i := 0; i < n; i++ {
					snapshot := view.Snapshot()
					require.NoError(t, NewLedger(view).Move(MoveRequest{Account: "alice", Token: assetid.FB, Amount: big.NewInt(1), From: BucketAvailable, To: BucketOrderFrozen, Reason: "spot_order_freeze_sell", Height: 1, TxID: fmt.Sprint(i)}))
					if i%10 == 0 {
						view.Revert(snapshot)
					}
				}
				diff := view.Diff()
				state := conservationAuditDiff(diff)
				if !enabled {
					ordinary = state
				} else {
					require.Equal(t, ordinary, state)
				}
				activity := 0
				for _, op := range diff {
					if strings.HasPrefix(op.Key, keys.KeyUserActivityFamilyPrefix()) && !op.Del {
						activity++
					}
				}
				if enabled {
					require.Equal(t, n-(n+9)/10, activity)
				} else {
					require.Zero(t, activity)
				}
				require.Zero(t, scans, "message allocation must not scan node KV")
				require.LessOrEqual(t, gets, 2, "observation must not add per-event reads")
				t.Logf("observer=%v operations=%d stateDiff=%d messages=%d gets=%d scans=%d elapsed=%s", enabled, n, len(state), activity, gets, scans, time.Since(start))
			}
		})
	}
}

func TestExplorerObserverFinalizedRootAndReceiptParity(t *testing.T) {
	key, err := crypto.ToECDSA(append(make([]byte, 31), 0x31))
	require.NoError(t, err)
	owner := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
	receiver := strings.ToLower(formalEVMReceiver.Hex())
	height := protocol.Local20EVMFeeActivationHeight
	block := &pb.Block{BlockHash: "observer-finalized", Header: &pb.BlockHeader{Height: height, PrevBlockHash: "parent"}}
	for i := 0; i < 101; i++ {
		signed, e := types.SignNewTx(key, types.NewLondonSigner(big.NewInt(formalEVMChain)), &types.LegacyTx{Nonce: uint64(i), To: &formalEVMReceiver, Value: big.NewInt(120000000000), Gas: 25000, GasPrice: big.NewInt(400000000)})
		require.NoError(t, e)
		raw, e := signed.MarshalBinary()
		require.NoError(t, e)
		block.Body = append(block.Body, formalEVMNativeEnvelope(t, formalEVMGoodEnvelope(), raw, signed, owner, 1000))
	}
	                                                                              
	replay := proto.Clone(block.Body[0]).(*pb.AnyTx)
	replay.GetBase().TxId = "nonce-failure"
	block.Body = append(block.Body, replay)
	var root []byte
	var financial map[string]string
	for _, enabled := range []bool{false, true} {
		cfg := config.DefaultConfig()
		cfg.Database.StateDB.ShardHexWidth = 1
		manager, e := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("observer-final", 0), cfg)
		require.NoError(t, e)
		defer manager.Close()
		manager.InitWriteQueue(4096, time.Hour)
		seed := NewStateView(nil, nil)
		formalMetadataSeedGenesis(t, seed, "200000000000000")
		for _, address := range []string{owner, receiver} {
			seed.Set(keys.KeyAccount(address), mustMarshalProto(t, &pb.Account{Address: address}))
			SetBalance(seed, address, assetid.FB, &pb.TokenBalance{Balance: "100000000000000"})
		}
		_, e = manager.SyncStateUpdates(height-1, writeOpsAsInterfaces(seed.Diff()))
		require.NoError(t, e)
		registry := NewHandlerRegistry()
		require.NoError(t, RegisterDefaultHandlers(registry))
		executor := NewExecutor(manager, registry, nil)
		executor.SetNetworkChainID(formalEVMChain)
		executor.SetExplorerObserver(enabled)
		b := proto.Clone(block).(*pb.Block)
		b.Header.StateRoot = manager.GetStateFingerprint()
		sealHistoryPendingTestBlock(b, formalEVMChain)
		started := time.Now()
		require.NoError(t, executor.CommitFinalizedBlock(b))
		manager.ForceFlush()
		elapsed := time.Since(started)
		current := map[string]string{}
		for id, receipt := range executor.TakeCommittedReceipts(b.BlockHash) {
			current["receipt/"+id] = receipt.Status + "|" + receipt.Fee + "|" + receipt.Error
			fbVal, _ := manager.Get(keys.KeyVMTxFBBalance(id))
			if enabled {
				require.NotEmpty(t, receipt.FBBalanceAfter)
				if id != "nonce-failure" {
					require.Equal(t, receipt.FBBalanceAfter, string(fbVal))
				}
			} else {
				require.Empty(t, receipt.FBBalanceAfter)
				require.Empty(t, fbVal)
			}
		}
		for _, address := range []string{owner, receiver} {
			v, e := manager.Get(keys.KeyBalance(address, assetid.FB))
			require.NoError(t, e)
			current[address] = string(v)
			v, e = manager.Get(keys.KeyAccount(address))
			require.NoError(t, e)
			current[address+"nonce"] = string(v)
		}
		if !enabled {
			root = append([]byte(nil), manager.GetStateFingerprint()...)
			financial = current
		} else {
			require.Equal(t, root, manager.GetStateFingerprint())
			require.Equal(t, financial, current)
		}
		raw, _ := manager.Get(keys.KeyBlockReadModel(b.BlockHash))
		if enabled {
			require.NotEmpty(t, raw)
		} else {
			require.Empty(t, raw)
		}
		t.Logf("observer=%v tx=%d finalized=%s root=%x", enabled, len(b.Body), elapsed, manager.GetStateFingerprint())
	}
}

func TestExplorerObserverLedgerValidationSameInBothModes(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		sv := NewStateView(nil, nil)
		sv.(*overlayStateView).BindActivityObservation(enabled)
		for _, entry := range []LedgerEntry{
			{Account: "alice", Token: assetid.FB, Amount: "bad", From: BucketAvailable, To: BucketExternal, Reason: "fee"},
			{Account: "alice", Token: assetid.FB, Amount: "1", From: BucketUnspecified, To: BucketUnspecified, Reason: "fee"},
			{Account: "alice", Token: assetid.FB, Amount: "1", From: BucketAvailable, To: BucketExternal},
		} {
			require.Error(t, NewLedger(sv).Post(entry))
		}
		require.Empty(t, sv.Diff())
	}
}

func TestExplorerObserverReceiptAndArchivedWithdrawFacts(t *testing.T) {
	block := &pb.Block{BlockHash: "observer-facts", Header: &pb.BlockHeader{Height: 9}}
	old := &pb.FrostWithdrawState{WithdrawId: "withdraw", Requester: "alice", BtcProtocolVersion: 3, BtcRefundedAmount: "10", Status: "SIGNING"}
	current := &pb.FrostWithdrawState{WithdrawId: "withdraw", Requester: "alice", BtcProtocolVersion: 3, BtcRefundedAmount: "30", Status: "PARTIALLY_CANCELLED", Asset: "BTC", CancelTxId: "cancel"}
	model, err := buildBlockReadModel(block, []WriteOp{
		{Key: keys.KeyFrostWithdraw("withdraw"), Del: true, OldValue: mustMarshalProto(t, old), OldExists: true},
		{Key: keys.KeyFrostPermanentWithdraw("withdraw"), Value: mustMarshalProto(t, current)},
		{Key: keys.KeyArchiveFrostWithdraw("withdraw"), Value: mustMarshalProto(t, current)},
	}, []*Receipt{{TxID: "fee", Status: "SUCCEED", Fee: "0", observedFeeCharged: "1000"}})
	require.NoError(t, err)
	facts := readModelMutationMap(model)
	var event queryevents.Event
	require.NoError(t, json.Unmarshal(facts[queryevents.StateEventPrefix+"refund/withdraw"].Value, &event))
	require.Equal(t, "20", event.Amount)
	var receipt queryevents.Receipt
	require.NoError(t, json.Unmarshal(facts[queryevents.ReceiptPrefix+"00000000000000000000"].Value, &receipt))
	require.Equal(t, "1000", receipt.Fee)
}
