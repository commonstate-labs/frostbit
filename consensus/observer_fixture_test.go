package consensus

import (
	"dex/assetid"
	"strings"
	"testing"
	"time"

	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/txpool"
	"dex/txverify"
	"dex/types"
	"dex/utils"
	"dex/vm"

	"google.golang.org/protobuf/proto"
)

const observerTestReceiver = "0x1234567890abcdef1234567890abcdef12345678"

func newObserverStoreFixture(t *testing.T) (*db.Manager, *RealBlockStore, *utils.KeyManager, *config.Config) {
	t.Helper()
	oldChain, oldCacheHeight := pb.GetDefaultChainID(), blockCacheAcceptedHeight.Load()
	pb.SetDefaultChainID(1)
	t.Cleanup(func() { pb.SetDefaultChainID(oldChain); blockCacheAcceptedHeight.Store(oldCacheHeight) })
	cfg := config.DefaultConfig()
	cfg.ExplorerObserver = true
	cfg.Database.StateDB.ShardHexWidth = 1
	cfg.Window = config.WindowConfig{Enabled: true, Stages: []config.WindowStage{{Probability: 1}}}
	manager, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("observer-finalize", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	manager.InitWriteQueue(4096, time.Hour)
	t.Cleanup(manager.Close)
	key := utils.NewKeyManager()
	if err := key.InitKey(strings.Repeat("31", 32)); err != nil {
		t.Fatal(err)
	}
	state := proposalValidationStateForMiner(t, key.GetAddress(), proposalValidationBLSKey(t, key), liveness.StateActive)
	put := func(k string, value proto.Message) {
		t.Helper()
		raw, err := proto.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		state[k] = raw
	}
	put(keys.KeyAccount(observerTestReceiver), &pb.Account{Address: observerTestReceiver})
	for _, owner := range []string{key.GetAddress(), observerTestReceiver} {
		put(keys.KeyBalance(owner, assetid.FB), &pb.TokenBalanceRecord{Token: assetid.FB, Balance: &pb.TokenBalance{Balance: "1000000000000"}})
	}
	put(keys.KeyToken(assetid.FB), &pb.Token{Address: assetid.FB, TotalSupply: "2000000000000"})
	ops := make([]interface{}, 0, len(state))
	for k, v := range state {
		ops = append(ops, &vm.WriteOp{Key: k, Value: v})
	}
	parent := &pb.Block{BlockHash: "observer-tip-598", Header: &pb.BlockHeader{Height: 598, Miner: key.GetAddress(), TxsHash: emptyTxsHash}}
	if _, err := manager.SyncFinalizedStateUpdatesForBlock(598, parent.BlockHash, ops, false); err != nil {
		t.Fatal(err)
	}
	if err := manager.SaveBlock(parent); err != nil {
		t.Fatal(err)
	}
	manager.EnqueueSet(keys.KeyVMCommitHeight(598), parent.BlockHash)
	if err := manager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	store := NewRealBlockStore(types.NodeID(key.GetAddress()), manager, nil, cfg).(*RealBlockStore)
	if err := store.RecoveryError(); err != nil {
		t.Fatal(err)
	}
	return manager, store, key, cfg
}

func observerTestBlock(t *testing.T, store *RealBlockStore, key *utils.KeyManager, txCount int) *pb.Block {
	t.Helper()
	parent, height := store.GetLastAccepted()
	height++
	output, proof, err := key.GenerateVRF(height, 0, parent, types.NodeID(key.GetAddress()))
	if err != nil {
		t.Fatal(err)
	}
	block := &pb.Block{Header: &pb.BlockHeader{Height: height, PrevBlockHash: parent, Timestamp: int64(height),
		Miner: keys.KeyNode() + key.GetAddress(), PublicKey: proposalValidationBLSKey(t, key),
		VrfProof: proof, VrfOutput: output, StateRoot: store.dbManager.GetStateFingerprint()}}
	for i := 0; i < txCount; i++ {
		tx := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{FromAddress: key.GetAddress(), ChainId: 1, Nonce: uint64(i), Fee: "1000", Status: pb.Status_PENDING},
			To:   observerTestReceiver, TokenAddress: assetid.FB, Amount: "100",
		}}}
		if _, err := txverify.SignWithKeyManager(tx, key); err != nil {
			t.Fatal(err)
		}
		block.Body = append(block.Body, tx)
	}
	block.Header.TxsHash = txpool.ComputeTxsHash(block.Body)
	converted, err := (&ConsensusAdapter{}).DBBlockToConsensus(block)
	if err != nil {
		t.Fatal(err)
	}
	block.BlockHash = converted.Header.ComputeIDForChain(1)
	block.MinerSignature, err = signBlockProposal(key, block.BlockHash)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clearCachedBlockForTest(block.BlockHash) })
	SetBlockCacheAcceptedHeight(height - 1)
	if !CacheBlock(block) {
		t.Fatal("could not cache complete block")
	}
	converted, err = (&ConsensusAdapter{}).DBBlockToConsensus(block)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(converted); err != nil {
		t.Fatal(err)
	}
	return block
}
