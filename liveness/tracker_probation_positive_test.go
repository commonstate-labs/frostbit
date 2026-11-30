package liveness

import (
	"bytes"
	"fmt"
	"reflect"
	"testing"

	"dex/keys"
)

func newPositiveProbationFixture(t *testing.T, cfg Config) (*Tracker, *mockStore) {
	t.Helper()
	tr, sv := newTrackerWithStore(cfg)
	if _, err := tr.RegisterMinerAtHeight(sv, "candidate", cfg.MinStake, 1); err != nil {
		t.Fatal(err)
	}
	return tr, sv
}

func TestProbationTwoNegativeReportersAndSampleOnlyCannotPromote(t *testing.T) {
	tr, sv := newPositiveProbationFixture(t, DefaultConfig())
	for h := uint64(12); h <= 20; h++ {
		tr.ProcessBlockWithReporter(sv, h, fmt.Sprintf("honest-%d", h%2), []uint32{0}, []uint32{0})
	}
	tr.ProcessBlockWithReporter(sv, 21, "sample-only-liar", []uint32{0}, nil)
	if tr.GetSampleCountForTest(0) != 10 || tr.GetOfflineCountForTest(0) != 9 {
		t.Fatal("counterexample did not contain ten samples and nine negative observations")
	}
	if tr.IsActive("candidate") {
		t.Fatal("negative evidence and a sampled-only assertion authorized membership")
	}
}

func TestProbationPositiveSampleAndReporterBoundaries(t *testing.T) {
	for _, onlineCount := range []int{7, 8, 9} {
		for _, reporterCount := range []int{2, 3, 4} {
			t.Run(fmt.Sprintf("online%d/reporters%d", onlineCount, reporterCount), func(t *testing.T) {
				tr, sv := newPositiveProbationFixture(t, DefaultConfig())
				for i := 0; i < 10; i++ {
					reporter := fmt.Sprintf("positive-%d", i%reporterCount)
					var online []uint32
					if i < onlineCount {
						online = []uint32{0}
					} else {
						reporter = fmt.Sprintf("unknown-%d", i)
					}
					tr.ProcessBlockWithOnlineReporter(sv, uint64(i+12), reporter, []uint32{0}, nil, online)
				}
				if got, want := tr.IsActive("candidate"), onlineCount >= 8 && reporterCount >= 3; got != want {
					t.Fatalf("active=%v want=%v, online=%d reporters=%d", got, want, onlineCount, reporterCount)
				}
			})
		}
	}
}

func TestProbationPositiveAgeBoundary(t *testing.T) {
	for _, age := range []uint64{19, 20, 21} {
		t.Run(fmt.Sprint(age), func(t *testing.T) {
			tr, sv := newPositiveProbationFixture(t, DefaultConfig())
			for h := uint64(5); h <= 14; h++ {
				tr.ProcessBlockWithOnlineReporter(sv, h, fmt.Sprintf("reporter-%d", h%3), []uint32{0}, nil, []uint32{0})
			}
			tr.ProcessBlockWithOnlineReporter(sv, age+1, "reporter-0", nil, nil, nil)
			if got, want := tr.IsActive("candidate"), age >= 20; got != want {
				t.Fatalf("age=%d active=%v want=%v", age, got, want)
			}
		})
	}
}

func TestProbationIndependentNegativeRatioStillVetoes(t *testing.T) {
	for _, positives := range []int{11, 12} {
		t.Run(fmt.Sprint(positives), func(t *testing.T) {
			tr, sv := newPositiveProbationFixture(t, DefaultConfig())
			for i := 0; i < positives+3; i++ {
				var online, offline []uint32
				if i < positives {
					online = []uint32{0}
				} else {
					offline = []uint32{0}
				}
				tr.ProcessBlockWithOnlineReporter(sv, uint64(i+2), fmt.Sprintf("reporter-%d", i%3), []uint32{0}, offline, online)
			}
			tr.ProcessBlockWithOnlineReporter(sv, 21, "reporter-0", nil, nil, nil)
			if got, want := tr.IsActive("candidate"), positives == 12; got != want {
				t.Fatalf("positives=%d offline=3 active=%v want=%v", positives, got, want)
			}
		})
	}
}

func TestProbationLegacyReportsNeedFreshPositiveEvidence(t *testing.T) {
	cfg := DefaultConfig()
	tr, sv := newPositiveProbationFixture(t, cfg)
	for h := uint64(2); h <= 11; h++ {
		tr.ProcessBlockWithReporter(sv, h, fmt.Sprintf("reporter-%d", h%3), []uint32{0}, nil)
	}
	tr.ProcessBlockWithReporter(sv, 21, "reporter-0", nil, nil)
	tr.ReloadFromDB()
	if tr.IsActive("candidate") || tr.onlineCount[0] != 0 || len(tr.onlineReporterRefs[0]) != 0 {
		t.Fatal("reload inferred online from legacy sampled-only reports")
	}
	for h := uint64(22); h <= 29; h++ {
		tr.ProcessBlockWithOnlineReporter(sv, h, fmt.Sprintf("reporter-%d", h%3), []uint32{0}, nil, []uint32{0})
		if h < 29 && tr.IsActive("candidate") {
			t.Fatalf("promoted with fewer than eight fresh positives at %d", h)
		}
	}
	if !tr.IsActive("candidate") {
		t.Fatal("fresh qualifying positive evidence failed to promote")
	}
}

func TestProbationPositiveExpiryReplayAndRecovery(t *testing.T) {
	cfg := defaultTestCfg()
	cfg.MinSamples = 100                                                                    
	cfg.WindowFloor, cfg.WindowCeil = 5, 5
	tr, sv := newPositiveProbationFixture(t, cfg)
	for i, reporter := range []string{"a", "b", "a", "c"} {
		tr.ProcessBlockWithOnlineReporter(sv, uint64(i+2), reporter, []uint32{0}, nil, []uint32{0})
	}
	before := append([]byte(nil), sv.data[keys.KeyLivenessReport(5)]...)
	tr.ProcessBlockWithReporter(sv, 5, "c", []uint32{0}, nil)
	if tr.onlineCount[0] != 4 || !bytes.Equal(before, sv.data[keys.KeyLivenessReport(5)]) {
		t.Fatal("same-height replay lost or duplicated explicit positives")
	}
	reloaded := NewTracker(cfg)
	reloaded.SetStore(sv)
	if !reflect.DeepEqual(tr.onlineCount, reloaded.onlineCount) || !reflect.DeepEqual(tr.onlineReporterRefs, reloaded.onlineReporterRefs) {
		t.Fatal("restart did not reconstruct positive counts and reporter references")
	}
	tr.ProcessBlockWithReporter(sv, 7, "a", nil, nil)
	if tr.onlineCount[0] != 3 || tr.onlineReporterRefs[0]["a"] != 1 {
		t.Fatalf("first expiry count=%d refs=%v", tr.onlineCount[0], tr.onlineReporterRefs[0])
	}
	tr.ProcessBlockWithReporter(sv, 9, "a", nil, nil)
	if tr.onlineCount[0] != 1 || len(tr.onlineReporterRefs[0]) != 1 || tr.onlineReporterRefs[0]["c"] != 1 {
		t.Fatalf("multi-height expiry count=%d refs=%v", tr.onlineCount[0], tr.onlineReporterRefs[0])
	}
	tr.ProcessBlockWithReporter(sv, 10, "a", nil, nil)
	if len(tr.onlineCount) != 0 || len(tr.onlineReporterRefs) != 0 {
		t.Fatal("expired positive evidence remained live")
	}
}
