package vm

import (
	"dex/assetid"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/witness"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestWitnessHistoryProjectionProductionOverlayAndScale(t *testing.T) {
	for _, n := range []int{19, 20, 21, 127, 128, 129, 1000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			m, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("witness-history", 0))
			require.NoError(t, err)
			defer m.Close()
			m.InitWriteQueue(10000, time.Hour)
			members := make([]string, 20)
			for i := range members {
				members[i] = fmt.Sprintf("miner-%d", i)
			}
			var initial []interface{}
			for i := 0; i < n; i++ {
				id := fmt.Sprintf("case-%d", i)
				r := &pb.RechargeRequest{RequestId: id, SelectedWitnesses: members, Status: pb.RechargeRequestStatus_RECHARGE_ARBITRATION, ChallengeId: "ch-" + id, CreateHeight: 1}
				raw, _ := proto.Marshal(r)
				initial = append(initial, &WriteOp{Key: keys.KeyRechargeRequest(id), Value: raw})
			}
			_, err = m.SyncStateUpdates(1, initial)
			require.NoError(t, err)
			gets, batches, readKeys, scans := 0, 0, 0, 0
			sv := NewStateViewWithLimitScanOrderedAndBatch(func(k string) ([]byte, error) { gets++; return m.Get(k) }, func(ks []string) (map[string][]byte, error) { batches++; readKeys += len(ks); return m.GetKVs(ks) }, func(p string) (map[string][]byte, error) { scans++; return m.Scan(p) }, nil, nil, nil, nil)
			                                                                                  
			for i := 0; i < 6000; i++ {
				k := keys.KeyBalance(fmt.Sprintf("noise-%d", i), assetid.FB)
				if i%2 == 0 {
					sv.Del(k)
				} else {
					sv.Set(k, []byte{1})
				}
			}
			for i := 0; i < n; i++ {
				id := fmt.Sprintf("case-%d", i)
				c := &pb.ChallengeRecord{ChallengeId: "ch-" + id, RequestId: id, Arbitrators: members, Status: pb.ChallengeStatus_CHALLENGE_ACTIVE, BallotRound: 5}
				raw, _ := proto.Marshal(c)
				sv.Set(keys.KeyChallengeRecord(c.ChallengeId), raw)
				sv.Del(keys.KeyArchiveChallengeRecord(c.ChallengeId))
			}
			diff := sv.Diff()
			diff = append(diff, diff...)                                                           
			start := time.Now()
			projected, err := witnessHistoryDiff(sv, diff, 2, "block-2")
			require.NoError(t, err)
			require.Len(t, projected, n)
			require.Equal(t, 0, scans)
			require.Equal(t, 0, gets)
			require.LessOrEqual(t, batches, 2)
			require.LessOrEqual(t, readKeys, n*4)
			var src witness.HistorySource
			require.NoError(t, json.Unmarshal(projected[0].Value, &src))
			require.Equal(t, uint64(5), src.Challenge.BallotRound)
			require.Len(t, witness.HistoryRows(src), 20)
			t.Logf("cases=%d participants=20 unrelatedOps=6000 diff=%d duration=%s batches=%d keys=%d scans=%d", n, len(diff), time.Since(start), batches, readKeys, scans)
			                                                                                     
			if n == 20 {
				ops := make([]interface{}, len(projected))
				for i := range projected {
					ops[i] = &projected[i]
				}
				root := m.GetStateFingerprint()
				_, err = m.SyncFinalizedStateUpdatesForBlock(2, "block-2", ops, false)
				require.NoError(t, err)
				for _, op := range projected {
					m.EnqueueSet(op.Key, string(op.Value))
				}
				require.NoError(t, m.ForceFlush())
				require.Equal(t, root, m.GetStateFingerprint())
				p, e := m.QueryWitnessHistory(witness.HistoryFilter{Owner: members[0], Mine: "todo"}, "", 20)
				require.NoError(t, e)
				require.Len(t, p.Items, 20)
			}
		})
	}
}

func TestWitnessHistoryUsesFullTerminalOverlayArchive(t *testing.T) {
	sv := NewStateView(func(string) ([]byte, error) { return nil, nil }, nil)
	r := &pb.RechargeRequest{RequestId: "closed", Status: pb.RechargeRequestStatus_RECHARGE_FINALIZED, SelectedWitnesses: []string{"w"}, ChallengeId: "ch"}
	raw, _ := proto.Marshal(r)
	sv.Set(keys.KeyArchiveRechargeRequest("closed"), raw)
	marker, _ := proto.Marshal(&pb.RechargeRequest{RequestId: "closed", Status: pb.RechargeRequestStatus_RECHARGE_FINALIZED})
	sv.Set(keys.KeyRechargeRequest("closed"), marker)
	c := &pb.ChallengeRecord{ChallengeId: "ch", RequestId: "closed", Finalized: true, Status: pb.ChallengeStatus_CHALLENGE_FINALIZED, FinalCourt: []string{"w"}, BallotRound: 9}
	raw, _ = proto.Marshal(c)
	sv.Set(keys.KeyArchiveChallengeRecord("ch"), raw)
	sv.Del(keys.KeyChallengeRecord("ch"))
	projected, err := witnessHistoryDiff(sv, sv.Diff(), 10, "block-10")
	require.NoError(t, err)
	require.Len(t, projected, 1)
	var src witness.HistorySource
	require.NoError(t, json.Unmarshal(projected[0].Value, &src))
	rows := witness.HistoryRows(src)
	require.Len(t, rows, 1)
	require.Equal(t, []string{"witness", "court"}, rows[0].Roles)
	require.Equal(t, "closed", rows[0].Mine)
}
