package db

import (
	"dex/assetid"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/witness"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/cockroachdb/pebble"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestWitnessHistoryRealRestartReplaysCommittedSources(t *testing.T) {
	path := t.TempDir()
	m, err := NewManager(path, logs.NewNodeLogger("history-restart", 0))
	require.NoError(t, err)
	s := historyFixture(4)
	s.Height = 1
	s.BlockID = "committed"
	raw, _ := json.Marshal(s)
	_, err = m.SyncFinalizedStateUpdatesForBlock(1, "committed", []interface{}{syncTestOp{key: witness.HistorySourceKey(s.Request.RequestId), val: raw}}, false)
	require.NoError(t, err)
	m.Close()                                    
	m, err = NewManager(path, logs.NewNodeLogger("history-restart", 0))
	require.NoError(t, err)
	defer m.Close()
	p, err := m.QueryWitnessHistory(witness.HistoryFilter{Owner: historyOwner}, "", 20)
	require.NoError(t, err)
	require.Len(t, p.Items, 1)
	require.Equal(t, s.Request.RequestId, p.Items[0].RequestID)
}

func TestWitnessHistoryRecoveryDoesNotPublishUncommittedAttempt(t *testing.T) {
	m := newQueryPruneTestManager(t)
	s := historyFixture(0)
	s.Height = 1
	s.BlockID = "failed-attempt"
	raw, _ := json.Marshal(s)
	require.NoError(t, m.prepareWitnessHistoryPending(1, s.BlockID, []interface{}{syncTestOp{key: witness.HistorySourceKey(s.Request.RequestId), val: raw}}))
	_, err := m.SyncFinalizedStateUpdatesForBlock(1, "actual-finalized-block", nil, false)
	require.NoError(t, err)
	require.NoError(t, m.recoverWitnessHistoryPending())
	p, err := m.QueryWitnessHistory(witness.HistoryFilter{Owner: historyOwner}, "", 20)
	require.NoError(t, err)
	require.Empty(t, p.Items)
}

func TestWitnessHistoryCheckpointTerminalMarkerReconcilesRetainedCase(t *testing.T) {
	m := newQueryPruneTestManager(t)
	s := historyFixture(9)
	s.Request.Status = pb.RechargeRequestStatus_RECHARGE_VOTING
	historyWrite(t, m, s)
	raw, _ := proto.Marshal(&pb.RechargeRequest{RequestId: s.Request.RequestId, Status: pb.RechargeRequestStatus_RECHARGE_REJECTED, FinalizeHeight: 100})
	_, err := m.SyncStateUpdates(100, []interface{}{syncTestOp{key: keys.KeyRechargeRequest(s.Request.RequestId), val: raw}})
	require.NoError(t, err)
	require.NoError(t, m.markWitnessHistoryCheckpoint(100))
	require.NoError(t, m.RebuildWitnessHistory())
	p, err := m.QueryWitnessHistory(witness.HistoryFilter{Owner: historyOwner, Mine: "closed"}, "", 20)
	require.NoError(t, err)
	require.Len(t, p.Items, 1)
	require.Equal(t, "rejected", p.Items[0].Stage)
	require.Equal(t, uint64(100), p.Items[0].FinalizeHeight)
	require.Equal(t, "100", p.Items[0].Amount)
	p, err = m.QueryWitnessHistory(witness.HistoryFilter{Owner: historyOwner, Mine: "todo"}, "", 20)
	require.NoError(t, err)
	require.Empty(t, p.Items)
}

func TestWitnessHistoryQueueCoalescingRetainsSilentParticipants(t *testing.T) {
	m := newQueryPruneTestManager(t)
	s := historyFixture(7)
	s.Request.Status = pb.RechargeRequestStatus_RECHARGE_VOTING
	var tasks []WriteTask
	for _, owner := range []string{"old-silent", "new-selected"} {
		s.Request.SelectedWitnesses = []string{owner}
		raw, _ := json.Marshal(s)
		tasks = append(tasks, WriteTask{Op: OpSet, Key: []byte(witness.HistorySourceKey(s.Request.RequestId)), Value: raw})
	}
	_, err := m.flushPebbleTasks(keys.StorageQuery, tasks, 1000, 4<<20)
	require.NoError(t, err)
	p, err := m.QueryWitnessHistory(witness.HistoryFilter{Owner: "old-silent"}, "", 20)
	require.NoError(t, err)
	require.Len(t, p.Items, 1)
	require.Equal(t, "waiting", p.Items[0].Mine)
	p, err = m.QueryWitnessHistory(witness.HistoryFilter{Owner: "new-selected", Mine: "todo"}, "", 20)
	require.NoError(t, err)
	require.Len(t, p.Items, 1)
}

func TestWitnessHistoryLocal20ColdFanoutScale(t *testing.T) {
	m := newQueryPruneTestManager(t)
	sources := map[string][]byte{}
	members := make([]string, 20)
	for i := range members {
		members[i] = fmt.Sprintf("0x%040x", i+1)
	}
	var journal []interface{}
	for i := 0; i < 1000; i++ {
		s := historyFixture(i)
		s.Request.SelectedWitnesses = members
		s.Height = 1
		s.BlockID = "load-block"
		raw, _ := json.Marshal(s)
		key := witness.HistorySourceKey(s.Request.RequestId)
		sources[key] = raw
		journal = append(journal, syncTestOp{key: key, val: raw})
	}
	start := time.Now()
	require.NoError(t, m.prepareWitnessHistoryPending(1, "load-block", journal))
	t.Logf("1000 cases x 20 members: journal prepare %s", time.Since(start))
	store, _ := m.dbForStorageClass(keys.StorageQuery)
	start = time.Now()
	commits, err := persistWitnessHistorySources(store, sources, false, 4<<20)
	require.NoError(t, err)
	t.Logf("1000 cases x 20 members: cold fanout %s, commits=%d", time.Since(start), commits)
	p, err := m.QueryWitnessHistory(witness.HistoryFilter{Owner: members[19], Role: "witness", Mine: "closed"}, "", 20)
	require.NoError(t, err)
	require.Len(t, p.Items, 20)
	require.Equal(t, 21, p.Scanned)
	require.Equal(t, 20, p.ReadKeys)
}

const historyOwner = "0x1111111111111111111111111111111111111111"

func historyFixture(i int) witness.HistorySource {
	r := &pb.RechargeRequest{RequestId: fmt.Sprintf("case-%06d", i), NativeChain: "ETH", NativeTxHash: fmt.Sprintf("native-%06d", i), Amount: "100", TokenAddress: assetid.FB, CreateHeight: uint64(i + 1), SelectedWitnesses: []string{historyOwner}, Status: pb.RechargeRequestStatus_RECHARGE_FINALIZED, FinalizeHeight: uint64(i + 10)}
	return witness.HistorySource{Request: r}
}
func historyWrite(t *testing.T, m *Manager, sources ...witness.HistorySource) {
	t.Helper()
	for _, s := range sources {
		raw, err := json.Marshal(s)
		require.NoError(t, err)
		m.EnqueueSet(witness.HistorySourceKey(s.Request.RequestId), string(raw))
	}
	require.NoError(t, m.ForceFlush())
}

func TestWitnessHistoryPaginationBoundariesAndScale(t *testing.T) {
	m := newQueryPruneTestManager(t)
	require.Equal(t, keys.StorageQuery, keys.StorageClassForKey(witness.HistorySourceKey("x")))
	require.False(t, keys.IsStatefulKey(witness.HistorySourceKey("x")))
	require.False(t, keys.IsPrunableQueryHistoryKey(witness.HistorySourceKey("x")))
	start := time.Now()
	sources := map[string][]byte{}
	for i := 0; i < 10000; i++ {
		s := historyFixture(i)
		if i%1000 == 0 {
			s.Request.NativeChain = "BTC"
		}
		raw, _ := json.Marshal(s)
		sources[witness.HistorySourceKey(s.Request.RequestId)] = raw
	}
	store, err := m.dbForStorageClass(keys.StorageQuery)
	require.NoError(t, err)
	commits, err := persistWitnessHistorySources(store, sources, false, 4<<20)
	require.NoError(t, err)
	t.Logf("10000 cases indexed in %s, cold commits=%d", time.Since(start), commits)
	for _, size := range []int{19, 20, 21, 99, 100} {
		f := witness.HistoryFilter{Owner: historyOwner}
		seen := map[string]bool{}
		cursor := ""
		pages := 0
		start = time.Now()
		for {
			p, e := m.QueryWitnessHistory(f, cursor, size)
			require.NoError(t, e)
			require.LessOrEqual(t, p.Scanned, size+1)
			require.LessOrEqual(t, p.ReadKeys, size)
			for _, r := range p.Items {
				require.False(t, seen[r.RequestID])
				seen[r.RequestID] = true
			}
			pages++
			if !p.HasMore {
				break
			}
			require.NotEmpty(t, p.NextCursor)
			cursor = p.NextCursor
		}
		require.Len(t, seen, 10000)
		t.Logf("pageSize=%d pages=%d total=%s; per-page scan<=%d row seeks<=%d", size, pages, time.Since(start), size+1, size)
	}
	f := witness.HistoryFilter{Owner: historyOwner, Role: "witness", Stage: "finalized", Chain: "btc", Mine: "closed"}
	p, err := m.QueryWitnessHistory(f, "", 20)
	require.NoError(t, err)
	require.Len(t, p.Items, 10)
	require.Equal(t, 10, p.Scanned)
	require.Equal(t, 10, p.ReadKeys)
	for _, n := range []int{19, 20, 21, 99, 100, 101} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			owner := fmt.Sprintf("owner-%d", n)
			ss := []witness.HistorySource{}
			for i := 0; i < n; i++ {
				s := historyFixture(i + 20000 + n*1000)
				s.Request.SelectedWitnesses = []string{owner}
				ss = append(ss, s)
			}
			historyWrite(t, m, ss...)
			p, e := m.QueryWitnessHistory(witness.HistoryFilter{Owner: owner}, "", 20)
			require.NoError(t, e)
			require.Len(t, p.Items, min(n, 20))
			require.Equal(t, n > 20, p.HasMore)
		})
	}
}

func TestWitnessHistoryLifecycleRolesAndRebuild(t *testing.T) {
	m := newQueryPruneTestManager(t)
	root := m.GetStateFingerprint()
	s := historyFixture(1)
	s.Request.Status = pb.RechargeRequestStatus_RECHARGE_VOTING
	s.Request.Round = 1
	s.Request.DeadlineHeight = 20
	historyWrite(t, m, s)
	s.Request.Status = pb.RechargeRequestStatus_RECHARGE_ARBITRATION
	s.Request.SelectedWitnesses = nil
	s.Challenge = &pb.ChallengeRecord{ChallengeId: "ch", RequestId: s.Request.RequestId, Status: pb.ChallengeStatus_CHALLENGE_ACTIVE, ArbitrationStage: pb.ArbitrationStage_ARBITRATION_FINAL_COURT, Arbitrators: []string{historyOwner}, BallotRound: 9007199254740993, DeadlineHeight: 50}
	historyWrite(t, m, s)
	p, err := m.QueryWitnessHistory(witness.HistoryFilter{Owner: historyOwner, Role: "witness", Stage: "court", Mine: "todo"}, "", 20)
	require.NoError(t, err)
	require.Len(t, p.Items, 1)
	require.Equal(t, []string{"witness", "court"}, p.Items[0].Roles)
	require.Equal(t, "9007199254740993", p.Items[0].BallotRound)
	s.Request.Status = pb.RechargeRequestStatus_RECHARGE_FINALIZED
	s.Challenge.Finalized = true
	historyWrite(t, m, s)
	p, err = m.QueryWitnessHistory(witness.HistoryFilter{Owner: historyOwner, Mine: "todo"}, "", 20)
	require.NoError(t, err)
	require.Empty(t, p.Items)
	p, err = m.QueryWitnessHistory(witness.HistoryFilter{Owner: historyOwner, Mine: "closed", Search: s.Request.NativeTxHash}, "", 20)
	require.NoError(t, err)
	require.Len(t, p.Items, 1)
	                                                                                         
	require.NoError(t, m.RebuildWitnessHistory())
	require.NoError(t, m.RebuildWitnessHistory())
	p, err = m.QueryWitnessHistory(witness.HistoryFilter{Owner: historyOwner, Role: "witness", Mine: "closed"}, "", 20)
	require.NoError(t, err)
	require.Len(t, p.Items, 1)
	require.False(t, p.Coverage.Partial)
	detail, err := m.WitnessHistoryDetail(historyOwner, s.Request.RequestId)
	require.NoError(t, err)
	require.NotNil(t, detail)
	require.Equal(t, uint64(9007199254740993), detail.Challenge.BallotRound)
	detail, err = m.WitnessHistoryDetail("foreign", s.Request.RequestId)
	require.NoError(t, err)
	require.Nil(t, detail)
	require.Equal(t, root, m.GetStateFingerprint())
}

func TestWitnessHistoryCursorAndInsertIsolation(t *testing.T) {
	m := newQueryPruneTestManager(t)
	for i := 0; i < 25; i++ {
		historyWrite(t, m, historyFixture(i))
	}
	f := witness.HistoryFilter{Owner: historyOwner}
	p, err := m.QueryWitnessHistory(f, "", 20)
	require.NoError(t, err)
	for _, bad := range []string{"bad", p.NextCursor + "!"} {
		_, e := m.QueryWitnessHistory(f, bad, 20)
		require.ErrorIs(t, e, ErrWitnessHistoryCursor)
	}
	other := f
	other.Role = "witness"
	_, err = m.QueryWitnessHistory(other, p.NextCursor, 20)
	require.ErrorIs(t, err, ErrWitnessHistoryCursor)
	other = f
	other.Owner = "foreign"
	_, err = m.QueryWitnessHistory(other, p.NextCursor, 20)
	require.ErrorIs(t, err, ErrWitnessHistoryCursor)
	historyWrite(t, m, historyFixture(100))
	next, err := m.QueryWitnessHistory(f, p.NextCursor, 20)
	require.NoError(t, err)
	require.Len(t, next.Items, 5)
	require.False(t, next.HasMore)
	require.NoError(t, m.RebuildWitnessHistory())
	_, err = m.QueryWitnessHistory(f, p.NextCursor, 20)
	require.ErrorIs(t, err, ErrWitnessHistoryCursor)
}

func TestWitnessHistoryPendingRecoveryAndInterruptedRebuild(t *testing.T) {
	m := newQueryPruneTestManager(t)
	s := historyFixture(1)
	s.Height = 1
	s.BlockID = "block-1"
	raw, _ := json.Marshal(s)
	updates := []interface{}{syncTestOp{key: witness.HistorySourceKey(s.Request.RequestId), val: raw}}
	                                                                     
	require.NoError(t, m.prepareWitnessHistoryPending(1, "block-1", updates))
	require.NoError(t, m.recoverWitnessHistoryPending())
	detail, err := m.WitnessHistoryDetail(historyOwner, s.Request.RequestId)
	require.NoError(t, err)
	require.Nil(t, detail)
	                                                                             
	_, err = m.SyncFinalizedStateUpdatesForBlock(1, "block-1", updates, false)
	require.NoError(t, err)
	require.NoError(t, m.recoverWitnessHistoryPending())
	detail, err = m.WitnessHistoryDetail(historyOwner, s.Request.RequestId)
	require.NoError(t, err)
	require.NotNil(t, detail)
	require.NoError(t, m.recoverWitnessHistoryPending())
	runtimeStore, _ := m.dbForStorageClass(keys.StorageRuntime)
	_, closer, err := runtimeStore.Get([]byte(witnessPendingKey(s)))
	if closer != nil {
		closer.Close()
	}
	require.ErrorIs(t, err, pebble.ErrNotFound)
	                                                                                       
	store, _ := m.dbForStorageClass(keys.StorageQuery)
	c := witness.HistoryCoverage{Version: 0, CompleteFromHeight: 1, Generation: 3}
	raw, _ = json.Marshal(c)
	require.NoError(t, store.Set([]byte(witness.HistoryMetadataKey()), raw, pebble.Sync))
	_, err = m.QueryWitnessHistory(witness.HistoryFilter{Owner: historyOwner}, "", 20)
	require.Error(t, err)
	require.NoError(t, m.rebuildWitnessHistoryLocked(false))
	p, err := m.QueryWitnessHistory(witness.HistoryFilter{Owner: historyOwner}, "", 20)
	require.NoError(t, err)
	require.Len(t, p.Items, 1)
	require.Equal(t, uint64(4), p.Coverage.Generation)
	require.NoError(t, m.markWitnessHistoryCheckpoint(100))
	require.NoError(t, m.rebuildWitnessHistoryLocked(false))
	p, err = m.QueryWitnessHistory(witness.HistoryFilter{Owner: historyOwner}, "", 20)
	require.NoError(t, err)
	require.True(t, p.Coverage.Partial)
	require.Equal(t, uint64(101), p.Coverage.CompleteFromHeight)
}

func TestWitnessHistoryBootstrapCanonicalArchivesAndActive(t *testing.T) {
	m := newQueryPruneTestManager(t)
	s := historyFixture(1)
	raw, err := proto.Marshal(s.Request)
	require.NoError(t, err)
	m.EnqueueSet(keys.KeyArchiveRechargeRequest(s.Request.RequestId), string(raw))
	s = historyFixture(2)
	s.Request.Status = pb.RechargeRequestStatus_RECHARGE_VOTING
	raw, err = proto.Marshal(s.Request)
	require.NoError(t, err)
	_, err = m.SyncStateUpdates(10, []interface{}{syncTestOp{key: keys.KeyRechargeRequest(s.Request.RequestId), val: raw}})
	require.NoError(t, err)
	store, _ := m.dbForStorageClass(keys.StorageQuery)
	require.NoError(t, store.Delete([]byte(witness.HistoryMetadataKey()), pebble.Sync))
	require.NoError(t, m.RebuildWitnessHistory())
	p, err := m.QueryWitnessHistory(witness.HistoryFilter{Owner: historyOwner}, "", 20)
	require.NoError(t, err)
	require.Len(t, p.Items, 2)
	require.True(t, p.Coverage.Partial)
	require.Equal(t, uint64(11), p.Coverage.CompleteFromHeight)
}
