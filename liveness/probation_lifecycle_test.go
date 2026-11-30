package liveness

import (
	"bytes"
	"fmt"
	"reflect"
	"testing"

	"dex/protocol"
)

func cloneProbationStore(s *mockStore) *mockStore {
	copy := newMockStore()
	for k, v := range s.data {
		copy.Set(k, v)
	}
	return copy
}

func TestProbationLifecycleTopupPreservesAgeAndEvidence(t *testing.T) {
	tr, sv := newPositiveProbationFixture(t, DefaultConfig())
	tr.SetProbationMinBlocks(protocol.ProductionMinerProbationBlocks)
	for h := uint64(17270); h <= 17275; h++ {
		tr.ProcessBlockWithOnlineReporter(sv, h, fmt.Sprintf("r-%d", h%3), []uint32{0}, nil, []uint32{0})
	}
	before := tr.GetMinerByAddress("candidate")
	beforeRefs := map[string]int{}
	for r, n := range tr.onlineReporterRefs[0] {
		beforeRefs[r] = n
	}
	idx, err := tr.RegisterMinerAtHeight(sv, "candidate", protocol.MinMinerStakeRaw+100, 17275)
	if err != nil {
		t.Fatal(err)
	}
	after := tr.GetMinerByAddress("candidate")
	if idx != before.Index || after.JoinHeight != before.JoinHeight || after.State != StateProbation || tr.onlineCount[idx] != 6 || !reflect.DeepEqual(beforeRefs, tr.onlineReporterRefs[idx]) {
		t.Fatalf("topup changed probation identity/history: before=%+v after=%+v online=%d refs=%v", before, after, tr.onlineCount[idx], tr.onlineReporterRefs[idx])
	}
	peerStore := cloneProbationStore(sv)
	peer := NewTracker(DefaultConfig())
	peer.SetStore(peerStore)
	peer.SetProbationMinBlocks(protocol.ProductionMinerProbationBlocks)
	for h := uint64(17276); h <= 17281; h++ {
		for _, item := range []struct {
			tr *Tracker
			sv *mockStore
		}{{tr, sv}, {peer, peerStore}} {
			item.tr.ProcessBlockWithOnlineReporter(item.sv, h, fmt.Sprintf("r-%d", h%3), []uint32{idx}, nil, []uint32{idx})
			if item.tr.IsActive("candidate") != (h == 17281) {
				t.Fatalf("topup changed activation boundary at %d", h)
			}
		}
		if !bytes.Equal(snapshotStore(sv), snapshotStore(peerStore)) {
			t.Fatalf("topup recovery diverged at %d", h)
		}
	}
}

func TestProbationLifecycleReregisterGetsFreshIdentity(t *testing.T) {
	for _, unregister := range []bool{false, true} {
		t.Run(fmt.Sprintf("explicit-unregister-%v", unregister), func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.WindowFloor, cfg.WindowCeil = 200, 200
			tr, sv := newPositiveProbationFixture(t, cfg)
			tr.SetProbationMinBlocks(protocol.ProductionMinerProbationBlocks)
			for h := uint64(90); h <= 99; h++ {
				tr.ProcessBlockWithOnlineReporter(sv, h, fmt.Sprintf("r-%d", h%3), []uint32{0}, nil, []uint32{0})
			}
			if err := tr.RemoveMiner(sv, "candidate", 100); err != nil {
				t.Fatal(err)
			}
			if _, err := tr.RegisterMinerAtHeight(sv, "candidate", cfg.MinStake, 199); err == nil {
				t.Fatal("rejoin before freeze boundary")
			}
			if unregister {
				if err := tr.UnregisterMiner(sv, "candidate"); err != nil {
					t.Fatal(err)
				}
			}
			idx, err := tr.RegisterMinerAtHeight(sv, "candidate", cfg.MinStake, 200)
			if err != nil {
				t.Fatal(err)
			}
			m := tr.GetMinerByAddress("candidate")
			if idx == 0 || m.JoinHeight != 200 || m.State != StateProbation || tr.sampleCount[idx] != 0 || tr.onlineCount[idx] != 0 || len(tr.onlineReporterRefs[idx]) != 0 || len(tr.reportHistory) == 0 {
				t.Fatalf("rejoin inherited old identity/history: %+v", m)
			}
			tr.ReloadFromDB()
			if tr.sampleCount[0] != 0 || tr.onlineCount[0] != 0 || tr.sampleCount[idx] != 0 {
				t.Fatal("reload resurrected old identity evidence")
			}
			                                                                     
			                                                                  
			for h := uint64(17470); h <= 17479; h++ {
				tr.ProcessBlockWithOnlineReporter(sv, h, fmt.Sprintf("r-%d", h%3), []uint32{idx}, nil, []uint32{idx})
			}
			if tr.IsActive("candidate") {
				t.Fatal("new registration reused old probation age")
			}
			tr.ProcessBlockWithOnlineReporter(sv, 17480, "r-0", []uint32{idx}, nil, []uint32{idx})
			if !tr.IsActive("candidate") {
				t.Fatal("new identity failed to complete its own probation")
			}
		})
	}
}

func TestProbationLifecycleDynamicWindowAndRecovery(t *testing.T) {
	for _, minimum := range []uint64{0, protocol.ProductionMinerProbationBlocks} {
		t.Run(fmt.Sprint(minimum), func(t *testing.T) {
			tr, sv := newPositiveProbationFixture(t, DefaultConfig())
			tr.SetProbationMinBlocks(minimum)
			for i := 1; i < 300; i++ {
				if _, err := tr.RegisterMinerAtHeight(sv, fmt.Sprintf("genesis-%d", i), protocol.MinMinerStakeRaw, 0); err != nil {
					t.Fatal(err)
				}
			}
			if tr.GetWindowSize() != 20 {
				t.Fatal("expected W=20 at N=300")
			}
			for h := uint64(11); h <= 20; h++ {
				tr.ProcessBlockWithOnlineReporter(sv, h, fmt.Sprintf("r-%d", h%3), []uint32{0}, nil, []uint32{0})
			}
			for i := 300; i < 315; i++ {
				if _, err := tr.RegisterMinerAtHeight(sv, fmt.Sprintf("joiner-%d", i), protocol.MinMinerStakeRaw, 20); err != nil {
					t.Fatal(err)
				}
			}
			if tr.GetWindowSize() != 21 {
				t.Fatal("expected W=21 at N=315")
			}
			peerStore := cloneProbationStore(sv)
			peer := NewTracker(DefaultConfig())
			peer.SetStore(peerStore)
			peer.SetProbationMinBlocks(minimum)
			for h := uint64(21); h <= 22; h++ {
				for _, item := range []struct {
					tr *Tracker
					sv *mockStore
				}{{tr, sv}, {peer, peerStore}} {
					item.tr.ProcessBlockWithOnlineReporter(item.sv, h, "r-0", nil, nil, nil)
					if item.tr.IsActive("candidate") != (minimum == 0 && h == 22) {
						t.Fatalf("wrong membership minimum=%d height=%d", minimum, h)
					}
				}
				if !bytes.Equal(snapshotStore(sv), snapshotStore(peerStore)) {
					t.Fatal("dynamic growth recovery diverged")
				}
			}
		})
	}
}

func TestProbationLifecycleWindowShrinkExpiresPositiveEvidence(t *testing.T) {
	tr, sv := newPositiveProbationFixture(t, DefaultConfig())
	for i := 1; i < 315; i++ {
		if _, err := tr.RegisterMinerAtHeight(sv, fmt.Sprintf("miner-%d", i), protocol.MinMinerStakeRaw, 0); err != nil {
			t.Fatal(err)
		}
	}
	if tr.GetWindowSize() != 21 {
		t.Fatal("expected W=21")
	}
	for h := uint64(11); h <= 21; h++ {
		var online []uint32
		if h <= 18 {
			online = []uint32{0}
		}
		tr.ProcessBlockWithOnlineReporter(sv, h, fmt.Sprintf("r-%d", h%3), []uint32{0}, nil, online)
	}
	if tr.IsActive("candidate") {
		t.Fatal("age 20 bypassed W21")
	}
	peerStore := cloneProbationStore(sv)
	peer := NewTracker(DefaultConfig())
	peer.SetStore(peerStore)
	for _, item := range []struct {
		tr *Tracker
		sv *mockStore
	}{{tr, sv}, {peer, peerStore}} {
		for i := 300; i < 315; i++ {
			if err := item.tr.RemoveMiner(item.sv, fmt.Sprintf("miner-%d", i), 30); err != nil {
				t.Fatal(err)
			}
		}
		if item.tr.GetWindowSize() != 20 {
			t.Fatal("expected W=20 after departures")
		}
		item.tr.ProcessBlockWithOnlineReporter(item.sv, 31, "r-0", nil, nil, nil)
		if item.tr.onlineCount[0] != 7 || item.tr.sampleCount[0] != 10 || item.tr.IsActive("candidate") {
			t.Fatalf("shrink retained expired positive: online=%d sampled=%d", item.tr.onlineCount[0], item.tr.sampleCount[0])
		}
	}
	for h := uint64(32); h <= 39; h++ {
		for _, item := range []struct {
			tr *Tracker
			sv *mockStore
		}{{tr, sv}, {peer, peerStore}} {
			item.tr.ProcessBlockWithOnlineReporter(item.sv, h, fmt.Sprintf("r-%d", h%3), []uint32{0}, nil, []uint32{0})
		}
		if !bytes.Equal(snapshotStore(sv), snapshotStore(peerStore)) {
			t.Fatal("shrink/reload diverged")
		}
	}
	if !tr.IsActive("candidate") {
		t.Fatal("fresh replacement evidence did not promote")
	}
}
