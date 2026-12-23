package vm

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"dex/db"
	"dex/keys"
	"dex/liveness"
	"dex/protocol"
	"dex/witness"

	"github.com/stretchr/testify/require"
)

func TestHistoryRuntimeReloadSparseLivenessFromStateDB(t *testing.T) {
	x, wrapped, _, _ := newHistoryPendingVMFixture(t, true, 0)
	t.Cleanup(x.WitnessService.Stop)
	m := wrapped.Manager
	tracker := liveness.NewTracker(liveness.DefaultConfig())
	tracker.SetStore(m)
	x.LivenessTracker = tracker

	                                                                      
	                                                                 
	seed := NewStateView(m.Get, m.Scan)
	global, err := json.Marshal(liveness.GlobalInfo{NextIndex: 3, ActiveCount: 2, WindowSize: 20, LastProcessedHeight: 2})
	require.NoError(t, err)
	seed.Set(keys.KeyLivenessGlobal(), global)
	seedActiveMinerInView(t, seed, 0, "miner-0", protocol.MinMinerStakeRaw)
	seedActiveMinerInView(t, seed, 2, "miner-2", protocol.MinMinerStakeRaw)
	_, err = m.SyncFinalizedStateUpdatesForBlock(2, "sparse-liveness", writeOpsAsInterfaces(seed.Diff()), false)
	require.NoError(t, err)
	root := bytes.Clone(m.GetStateFingerprint())
	for range 2 {
		require.NoError(t, x.RefreshHistoryRuntime())
		require.False(t, x.historyRecoveryNeeded)
		require.Equal(t, []string{"miner-0", "miner-2"}, tracker.GetActiveMiners())
		require.Equal(t, []uint64{0, 2}, m.IndexMgr.SnapshotIndices())
		require.Equal(t, root, m.GetStateFingerprint())
		height, ok, err := m.GetFinalizedStateHeight()
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, uint64(2), height)
	}
}

type historyWitnessReloadDB struct {
	*db.Manager
	failPrefix string
	corrupt    bool
}

func (d *historyWitnessReloadDB) Scan(prefix string) (map[string][]byte, error) {
	if prefix == d.failPrefix {
		if d.corrupt {
			return map[string][]byte{prefix + "broken": {0xff, 0xff}}, nil
		}
		return nil, errors.New("injected witness recovery read failure")
	}
	return d.Manager.Scan(prefix)
}

func TestHistoryRuntimeWitnessReloadFailureStaysRetryable(t *testing.T) {
	for _, prefix := range []string{keys.KeyWitnessInfoPrefix(), keys.KeyRechargeRequestPrefix(), keys.KeyChallengeRecordPrefix()} {
		for _, corrupt := range []bool{false, true} {
			x, manager, _, _ := newHistoryPendingVMFixture(t, true, 0)
			reader := &historyWitnessReloadDB{Manager: manager.Manager, failPrefix: prefix, corrupt: corrupt}
			x.DB = reader
			x.SetWitnessService(witness.NewService(witness.DefaultConfig()))
			if err := x.RefreshHistoryRuntime(); err == nil {
				t.Fatalf("prefix %s corrupt=%v reported successful rebuild", prefix, corrupt)
			}
			if !x.historyRecoveryNeeded {
				t.Fatal("failed reload lost its retry marker")
			}
			reader.failPrefix = ""
			x.mu.Lock()
			err := x.recoverHistoryPending()
			x.mu.Unlock()
			if err != nil || x.historyRecoveryNeeded {
				t.Fatalf("read recovery did not clear marker: %v", err)
			}
		}
	}
}
