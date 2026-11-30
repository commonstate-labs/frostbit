package vm

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"dex/db"
	"dex/keys"
	"dex/liveness"
	"dex/protocol"
)

func exportProbationCheckpoint(t *testing.T, m *db.Manager, height uint64) string {
	t.Helper()
	if err := m.EnsureStateCheckpoint(height); err != nil {
		t.Fatal(err)
	}
	files, _, err := m.ListStateCheckpointFiles(height)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("empty checkpoint")
	}
	dir := t.TempDir()
	for _, file := range files {
		path := filepath.Join(dir, filepath.FromSlash(file.Name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		out, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		for offset := int64(0); offset < file.Size; {
			limit := min(int64(65536), file.Size-offset)
			n, err := m.WriteStateCheckpointChunk(height, file.Name, offset, limit, out)
			if err != nil || n != limit {
				out.Close()
				t.Fatalf("checkpoint chunk bytes=%d want=%d err=%v", n, limit, err)
			}
			offset += n
		}
		if err := out.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

                                                                          
                                                                              
func TestProbationSnapshotDynamicWindowStateRoots(t *testing.T) {
	for _, minimum := range []uint64{0, protocol.ProductionMinerProbationBlocks} {
		t.Run(fmt.Sprint(minimum), func(t *testing.T) {
			a := newProbationTimingFixture(t, 299)
			a.tracker.SetProbationMinBlocks(minimum)
			seed, _ := a.view(t, false)
			idx, err := a.tracker.RegisterMinerAtHeight(seed, "snapshot-candidate", protocol.MinMinerStakeRaw, 1)
			if err != nil {
				t.Fatal(err)
			}
			a.commit(t, 1, seed)
			if a.tracker.GetWindowSize() != 20 {
				t.Fatal("N=300 must yield W=20")
			}
			for h := uint64(11); h <= 20; h++ {
				sv, _ := a.view(t, false)
				a.tracker.ProcessBlockWithOnlineReporter(sv, h, fmt.Sprintf("miner-%05d", h%3), []uint32{idx}, nil, []uint32{idx})
				if h == 20 {
					for i := 0; i < 15; i++ {
						if _, err := a.tracker.RegisterMinerAtHeight(sv, fmt.Sprintf("later-%d", i), protocol.MinMinerStakeRaw, h); err != nil {
							t.Fatal(err)
						}
					}
				}
				a.commit(t, h, sv)
			}
			if a.tracker.GetWindowSize() != 21 {
				t.Fatal("N=315 must yield W=21")
			}
			checkpoint := exportProbationCheckpoint(t, a.manager, 20)
			root := append([]byte(nil), a.manager.GetStateFingerprint()...)
			peers := []*custodyTimingFixture{a}
			for i := 0; i < 2; i++ {
				m := newProbationLifecycleDB(t)
				tr := liveness.NewTracker(liveness.DefaultConfig())
				tr.SetStore(m)
				                                                               
				                                                           
				if _, err := tr.RegisterMinerAtHeight(nil, "stale-pre-install", protocol.MinMinerStakeRaw, 0); err != nil {
					t.Fatal(err)
				}
				if err := m.InstallStateCheckpointDir(context.Background(), 0, 20, checkpoint, root, "probation-anchor-20"); err != nil {
					t.Fatal(err)
				}
				tr.ReloadFromDB()
				tr.SetProbationMinBlocks(minimum)
				if tr.IsRegistered("stale-pre-install") || !bytes.Equal(root, m.GetStateFingerprint()) {
					t.Fatal("checkpoint install/reload retained stale state")
				}
				if i == 1 {
					tr = liveness.NewTracker(liveness.DefaultConfig())
					tr.SetStore(m)
					tr.SetProbationMinBlocks(minimum)
				}
				peers = append(peers, &custodyTimingFixture{manager: m, tracker: tr, n: 299})
			}
			heights := []uint64{21, 22}
			if minimum != 0 {
				for h := uint64(17272); h <= 17281; h++ {
					heights = append(heights, h)
				}
			}
			for _, h := range heights {
				var firstDiff []WriteOp
				for i, f := range peers {
					sv, _ := f.view(t, false)
					var reports []uint32
					if h >= 17272 {
						reports = []uint32{idx}
					}
					f.tracker.ProcessBlockWithOnlineReporter(sv, h, fmt.Sprintf("miner-%05d", h%3), reports, nil, reports)
					if i == 0 {
						firstDiff = sv.Diff()
					} else if !reflect.DeepEqual(firstDiff, sv.Diff()) {
						t.Fatalf("height %d peer %d write bytes differ", h, i)
					}
					f.commit(t, h, sv)
					if !bytes.Equal(a.manager.GetStateFingerprint(), f.manager.GetStateFingerprint()) {
						t.Fatalf("height %d peer %d roots differ", h, i)
					}
					want := (minimum == 0 && h >= 22) || (minimum != 0 && h == 17281)
					if f.tracker.IsActive("snapshot-candidate") != want {
						t.Fatalf("height %d minimum %d wrong activation", h, minimum)
					}
				}
			}
			                                                                  
			for _, f := range peers {
				if raw, err := f.manager.Get(keys.KeyLivenessCounter(idx)); err != nil || len(raw) == 0 {
					t.Fatalf("missing candidate evidence: %v", err)
				}
			}
			t.Logf("minimum=%d checkpoint export/install + stale-tracker reload + fresh tracker: equal writes and roots through W20->21 and activation", minimum)
		})
	}
}
