package vm_test

import (
	"dex/assetid"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/vm"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCommitFinalizedBlockMirrorsStateIntoStateDB(t *testing.T) {
	tmpDir := t.TempDir()
	dbMgr, err := db.NewManager(tmpDir, logs.NewNodeLogger("test", 0))
	require.NoError(t, err)
	defer dbMgr.Close()
	dbMgr.InitWriteQueue(64, 20*time.Millisecond)

	registry := vm.NewHandlerRegistry()
	require.NoError(t, vm.RegisterDefaultHandlers(registry))
	executor := vm.NewExecutor(dbMgr, registry, nil)

	alice := "alice_state_mirror"
	bob := "bob_state_mirror"
	createE2ETestAccount(t, dbMgr, alice, map[string]string{assetid.FB: "100"})
	createE2ETestAccount(t, dbMgr, bob, map[string]string{assetid.FB: "0"})
	require.NoError(t, dbMgr.ForceFlush())

	tx := &pb.AnyTx{
		Content: &pb.AnyTx_Transaction{
			Transaction: &pb.Transaction{
				Base: &pb.BaseMessage{
					TxId:        "tx_state_mirror_1",
					FromAddress: alice,
					Status:      pb.Status_PENDING,
				},
				To:           bob,
				TokenAddress: assetid.FB,
				Amount:       "10",
			},
		},
	}

	block := &pb.Block{
		BlockHash: "block_state_mirror_1",
		Header: &pb.BlockHeader{
			Height:    1,
			StateRoot: dbMgr.GetStateFingerprint(),
		},
		Body: []*pb.AnyTx{tx},
	}
	require.NoError(t, executor.CommitFinalizedBlock(block))

	statefulKeys := []string{
		keys.KeyAccount(alice),
		keys.KeyAccount(bob),
		keys.KeyBalance(alice, assetid.FB),
		keys.KeyBalance(bob, assetid.FB),
	}
	for _, key := range statefulKeys {
		_, err := dbMgr.GetKV(key)
		require.Error(t, err, "stateful key should not be persisted in KV main DB")

		stateVal, exists, err := dbMgr.GetState(key)
		require.NoError(t, err)
		require.True(t, exists, "stateDB should contain key %s", key)

		getVal, err := dbMgr.Get(key)
		require.NoError(t, err)
		require.Equal(t, getVal, stateVal, "stateDB value mismatch for key %s", key)
	}
}

func TestCommitFinalizedBlockRejectsPreStateRootMismatch(t *testing.T) {
	tmpDir := t.TempDir()
	dbMgr, err := db.NewManager(tmpDir, logs.NewNodeLogger("test", 0))
	require.NoError(t, err)
	defer dbMgr.Close()
	dbMgr.InitWriteQueue(64, 20*time.Millisecond)

	registry := vm.NewHandlerRegistry()
	require.NoError(t, vm.RegisterDefaultHandlers(registry))
	executor := vm.NewExecutor(dbMgr, registry, nil)

	alice := "alice_bad_pre_state"
	bob := "bob_bad_pre_state"
	createE2ETestAccount(t, dbMgr, alice, map[string]string{assetid.FB: "100"})
	createE2ETestAccount(t, dbMgr, bob, map[string]string{assetid.FB: "0"})
	require.NoError(t, dbMgr.ForceFlush())

	wrongRoot := append([]byte(nil), dbMgr.GetStateFingerprint()...)
	require.NotEmpty(t, wrongRoot)
	wrongRoot[0] ^= 0xff

	tx := &pb.AnyTx{
		Content: &pb.AnyTx_Transaction{
			Transaction: &pb.Transaction{
				Base: &pb.BaseMessage{
					TxId:        "tx_bad_pre_state",
					FromAddress: alice,
					Status:      pb.Status_PENDING,
				},
				To:           bob,
				TokenAddress: assetid.FB,
				Amount:       "10",
			},
		},
	}
	block := &pb.Block{
		BlockHash: "block_bad_pre_state",
		Header: &pb.BlockHeader{
			Height:    1,
			StateRoot: wrongRoot,
		},
		Body: []*pb.AnyTx{tx},
	}

	require.ErrorContains(t, executor.CommitFinalizedBlock(block), "pre-state root mismatch")
	committed, _ := executor.IsBlockCommitted(1)
	require.False(t, committed)
	require.Equal(t, "0", getE2EBalance(t, dbMgr, bob, assetid.FB).Balance)
}
