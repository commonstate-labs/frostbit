package consensus

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"dex/config"
	"dex/db"
	"dex/interfaces"
	"dex/liveness"
	"dex/logs"
	"dex/txpool"
	"dex/types"
	"dex/utils"
)

                                                                       
                                                                    
type sourceOnlyReporter struct {
	*liveness.LocalReporter
	sources []interfaces.LivenessObservationSource
	drains  []uint64
}

func (r *sourceOnlyReporter) ReportSampled([]string)            { panic("legacy sample sink") }
func (r *sourceOnlyReporter) ReportOffline([]string)            { panic("legacy offline sink") }
func (r *sourceOnlyReporter) ReportLiveness([]string, []string) { panic("legacy atomic sink") }
func (r *sourceOnlyReporter) ReportLivenessWithOnline([]string, []string, []string) {
	panic("legacy online sink")
}
func (r *sourceOnlyReporter) GetSampledReports() []uint32              { panic("legacy sample drain") }
func (r *sourceOnlyReporter) GetOfflineReports() []uint32              { panic("legacy offline drain") }
func (r *sourceOnlyReporter) GetLivenessReports() ([]uint32, []uint32) { panic("legacy atomic drain") }
func (r *sourceOnlyReporter) GetLivenessReportsWithOnline() ([]uint32, []uint32, []uint32) {
	panic("legacy online drain")
}
func (r *sourceOnlyReporter) ReportLivenessAt(source interfaces.LivenessObservationSource, sampled, offline, online []string) {
	r.sources = append(r.sources, source)
	r.LocalReporter.ReportLivenessAt(source, sampled, offline, online)
}
func (r *sourceOnlyReporter) GetLivenessReportsAt(height uint64) ([]uint32, []uint32, []uint32) {
	r.drains = append(r.drains, height)
	return r.LocalReporter.GetLivenessReportsAt(height)
}

func TestReporterFreshnessSignedResponsesReachProposal(t *testing.T) {
	for _, probe := range []bool{false, true} {
		for _, targetHeight := range []uint64{10, 11, 12} {
			t.Run(fmt.Sprintf("probe=%t/proposal=%d", probe, targetHeight), func(t *testing.T) {
				ClearNodePublicKeys()
				SetNodePublicKeyResolver(nil)
				t.Cleanup(func() { ClearNodePublicKeys(); SetNodePublicKeyResolver(nil) })
				key := newTestKeyManager(t)
				SetNodePublicKeyResolver(func(peer string) ([]byte, bool) { return key.PublicKeyBytes(), peer == "peer" })
				reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"peer": 7})}
				engine := &queryManagerSigEngine{}
				qm := &QueryManager{nodeID: "requester", engine: engine, livenessReporter: reporter}
				nonce := queryManagerTestNonce(91)
				if probe {
					qm.probeSessions.Store(uint32(7), &probationProbeSession{requestID: 7, height: 10, seqID: 2, vrfSeed: []byte("seed"), queryNonce: nonce, targets: map[types.NodeID]struct{}{"peer": {}}})
				} else {
					qm.activePolls.Store(uint32(7), &Poll{requestID: 7, height: 10, seqID: 2, vrfSeed: []byte("seed"), queryNonce: nonce, sampledPeers: []types.NodeID{"peer"}, sampledSet: map[types.NodeID]struct{}{"peer": {}}})
				}
				signature, err := key.Sign(queryManagerTestChitDigest(7, "requester", "peer", "", 10, "", 0, nonce))
				if err != nil {
					t.Fatal(err)
				}
				qm.HandleChit(types.Message{From: "peer", RequestID: 7, PreferredIDHeight: 10, QueryNonce: nonce, ChitSignature: signature})
				wantSource := interfaces.LivenessObservationSource{Height: 10, SeqID: 2}
				if !reflect.DeepEqual(reporter.sources, []interfaces.LivenessObservationSource{wantSource}) {
					t.Fatalf("query origin lost: %v", reporter.sources)
				}
				logger := logs.NewNodeLogger("fresh-proposer", 100)
				database, err := db.NewManager(filepath.Join(t.TempDir(), "node"), logger)
				if err != nil {
					t.Fatal(err)
				}
				defer database.Close()
				pool, err := txpool.NewTxPool(database, &mockTxValidator{}, "fresh-proposer", logger)
				if err != nil {
					t.Fatal(err)
				}
				keyManager := utils.NewKeyManager()
				if err := keyManager.InitKeyRandom(); err != nil {
					t.Fatal(err)
				}
				cfg := config.DefaultConfig()
				proposer := &RealBlockProposer{maxBlocksPerHeight: 2, maxTxsPerBlock: cfg.TxPool.MaxTxsPerBlock, maxTxsLimitPerBlock: cfg.TxPool.MaxTxsLimitPerBlock,
					pool: pool, dbManager: database, vrfProvider: utils.NewVRFProvider(), windowConfig: cfg.Window,
					livenessTracker: &mockLivenessTrackerForSyncReports{}, livenessReporter: reporter, keyMgr: keyManager, selfAddress: keyManager.GetAddress()}
				block, err := proposer.ProposeBlock("freshness-parent", targetHeight, types.NodeID(keyManager.GetAddress()), len(cfg.Window.Stages)-1)
				if err != nil {
					t.Fatal(err)
				}
				defer clearCachedBlockForTest(block.ID)
				if !reflect.DeepEqual(reporter.drains, []uint64{targetHeight}) {
					t.Fatalf("target height lost: %v", reporter.drains)
				}
				if targetHeight <= 11 {
					if !reflect.DeepEqual(block.Header.SampledReports, []uint32{7}) || !reflect.DeepEqual(block.Header.OnlineReports, []uint32{7}) || len(block.Header.OfflineReports) != 0 {
						t.Fatalf("fresh authenticated response lost: %+v", block.Header)
					}
				} else if len(block.Header.SampledReports)+len(block.Header.OnlineReports)+len(block.Header.OfflineReports) != 0 {
					t.Fatal("stale response reached new proposal")
				}
				cached, exists := GetCachedBlock(block.ID)
				if !exists {
					t.Fatal("proposal not cached")
				}
				if err := ValidateBlockCommitment(cached); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestReporterFreshnessProbeUnknownInvalidatesWithoutSample(t *testing.T) {
	for _, mode := range []string{"pending", "failed", "delivered", "responded"} {
		t.Run(mode, func(t *testing.T) {
			reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"peer": 7})}
			                                                                    
			                                                                      
			reporter.ReportLivenessAt(interfaces.LivenessObservationSource{Height: 10, SeqID: 0}, nil, nil, []string{"peer"})
			qm := &QueryManager{livenessReporter: reporter}
			session := &probationProbeSession{requestID: 4, height: 10, seqID: 1, targets: map[types.NodeID]struct{}{"peer": {}}}
			switch mode {
			case "failed":
				session.failed.Store(types.NodeID("peer"), struct{}{})
			case "delivered":
				session.delivered.Store(types.NodeID("peer"), struct{}{})
			case "responded":
				session.responded.Store(types.NodeID("peer"), struct{}{})
				qm.reportLivenessOnline(interfaces.LivenessObservationSource{Height: 10, SeqID: 1}, "peer")
			}
			qm.probeSessions.Store(uint32(4), session)
			qm.finishProbationProbe(session)
			sampled, offline, online := reporter.GetLivenessReportsAt(11)
			switch mode {
			case "pending", "failed":
				if len(sampled)+len(offline)+len(online) != 0 {
					t.Fatalf("unproven delivery became evidence: %v/%v/%v", sampled, offline, online)
				}
			case "delivered":
				if !reflect.DeepEqual(sampled, []uint32{7}) || !reflect.DeepEqual(offline, []uint32{7}) || len(online) != 0 {
					t.Fatalf("new timeout did not replace old online: %v/%v/%v", sampled, offline, online)
				}
			case "responded":
				if !reflect.DeepEqual(sampled, []uint32{7}) || !reflect.DeepEqual(online, []uint32{7}) || len(offline) != 0 {
					t.Fatalf("same-source response lost: %v/%v/%v", sampled, offline, online)
				}
			}
		})
	}
}

func TestReporterFreshnessOrdinaryAllUnknownInvalidatesWithoutSample(t *testing.T) {
	for _, sameSource := range []bool{false, true} {
		t.Run(fmt.Sprint(sameSource), func(t *testing.T) {
			reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"peer": 7})}
			seq := uint32(1)
			if sameSource {
				seq = 2
			}
			reporter.ReportLivenessAt(interfaces.LivenessObservationSource{Height: 10, SeqID: seq}, nil, nil, []string{"peer"})
			qm := &QueryManager{livenessReporter: reporter}
			qm.activePolls.Store(uint32(1), &Poll{requestID: 1, queryKey: "unknown", height: 10, seqID: 2, sampledPeers: []types.NodeID{"peer"}})
			qm.cleanupPollsByQueryKeys([]string{"unknown"}, "unknown-test")
			sampled, offline, online := reporter.GetLivenessReportsAt(11)
			if len(qm.pollStats) != 0 || len(offline) != 0 {
				t.Fatal("unconfirmed poll changed sampling statistics")
			}
			if sameSource {
				if !reflect.DeepEqual(sampled, []uint32{7}) || !reflect.DeepEqual(online, []uint32{7}) {
					t.Fatal("same-source UNKNOWN erased a real reply")
				}
			} else if len(sampled)+len(online) != 0 {
				t.Fatal("newer UNKNOWN retained old positive or invented a sample")
			}
		})
	}
}

func installFreshnessPoll(qm *QueryManager, id uint32, height uint64, seq uint32, targetResponded bool) string {
	key := fmt.Sprintf("poll-%d", id)
	poll := &Poll{requestID: id, queryKey: key, height: height, seqID: seq, sampledPeers: []types.NodeID{"peer", "up"}}
	poll.respondedPeers.Store(types.NodeID("up"), struct{}{})
	poll.realRespondedPeers.Store(types.NodeID("up"), struct{}{})
	if targetResponded {
		poll.respondedPeers.Store(types.NodeID("peer"), struct{}{})
		poll.realRespondedPeers.Store(types.NodeID("peer"), struct{}{})
	}
	qm.activePolls.Store(id, poll)
	return key
}

func TestReporterFreshnessOrdinaryCleanupSourceAndSparseRing(t *testing.T) {
	reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"peer": 7, "up": 8})}
	qm := &QueryManager{livenessReporter: reporter}
	                                                                        
	                                                                             
	                                               
	for i := uint32(0); i < pollStatsMinSamples+2; i++ {
		height := uint64(1000*i + 10)
		key := installFreshnessPoll(qm, i+1, height, i+2, false)
		qm.cleanupPollsByQueryKeys([]string{key}, "sparse-test")
		sampled, offline, online := reporter.GetLivenessReportsAt(height + 1)
		if !reflect.DeepEqual(sampled, []uint32{7, 8}) || len(online) != 0 {
			t.Fatalf("actual sample missing: %v/%v/%v", sampled, offline, online)
		}
		if (i >= pollStatsMinSamples-1) != reflect.DeepEqual(offline, []uint32{7}) {
			t.Fatalf("sparse miss threshold changed at i=%d: %v", i, offline)
		}
	}
	ring := qm.pollStats["peer"]
	watermark := ring.lastSource
	if ring.count != pollStatsMinSamples+2 || ring.miss != pollStatsMinSamples+2 || !ring.offlineActive || watermark.Height != 6010 {
		t.Fatalf("unexpected persistent offline ring state: %+v", ring)
	}
	                                                                                
	for i, source := range []interfaces.LivenessObservationSource{{Height: 3000, SeqID: 9}, watermark} {
		key := installFreshnessPoll(qm, uint32(20+i), source.Height, source.SeqID, false)
		qm.cleanupPollsByQueryKeys([]string{key}, "late-test")
	}
	if ring.count != pollStatsMinSamples+2 || ring.lastSource != watermark {
		t.Fatal("late cleanup mutated persistent ring statistics")
	}
	if s, f, o := reporter.GetLivenessReportsAt(6011); len(s)+len(f)+len(o) != 0 {
		t.Fatal("late cleanup resurrected drained reports")
	}
}

func TestReporterFreshnessCleanupLatestResponseCannotReportOffline(t *testing.T) {
	for _, latestResponded := range []bool{false, true} {
		t.Run(fmt.Sprint(latestResponded), func(t *testing.T) {
			reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"peer": 7, "up": 8})}
			qm := &QueryManager{livenessReporter: reporter}
			reporter.ReportLivenessAt(interfaces.LivenessObservationSource{Height: 8, SeqID: 99}, nil, nil, []string{"peer"})
			var keys []string
			                                                                     
			                                                                        
			for seq := uint32(5); seq > 0; seq-- {
				keys = append(keys, installFreshnessPoll(qm, seq, 10, seq, latestResponded && seq == 5))
			}
			qm.cleanupPollsByQueryKeys(keys, "unordered-test")
			_, offline, online := reporter.GetLivenessReportsAt(11)
			if len(online) != 0 || (!latestResponded) != reflect.DeepEqual(offline, []uint32{7}) {
				t.Fatalf("latest observation ignored: offline=%v online=%v", offline, online)
			}
			if latestResponded && (qm.pollStats["peer"].count != 5 || qm.pollStats["peer"].miss != 4) {
				t.Fatal("sample history discarded because the newest reply succeeded")
			}
			if got := reporter.sources[len(reporter.sources)-1]; got != (interfaces.LivenessObservationSource{Height: 10, SeqID: 5}) {
				t.Fatalf("cleanup retimestamped origin: %+v", got)
			}
		})
	}
}

func TestReporterFreshnessCleanupTouchesOnlySampledPeers(t *testing.T) {
	for _, n := range []int{20, 22, 255, 256, 257, 10000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"peer": 7, "up": 8})}
			qm := &QueryManager{livenessReporter: reporter, pollStats: make(map[types.NodeID]*peerPollRing, n)}
			for i := 0; i < n; i++ {
				stats := &peerPollRing{}
				for seq := uint32(1); seq <= pollStatsMinSamples; seq++ {
					stats.observe(interfaces.LivenessObservationSource{Height: 1, SeqID: seq}, true)
				}
				qm.pollStats[types.NodeID(fmt.Sprintf("dormant-%d", i))] = stats
			}
			started := time.Now()
			key := installFreshnessPoll(qm, 1, 10, 1, false)
			qm.cleanupPollsByQueryKeys([]string{key}, "bounded-test")
			elapsed := time.Since(started)
			if len(reporter.sources) != 1 {
				t.Fatalf("unobserved peers republished: %d batches", len(reporter.sources))
			}
			sampled, offline, online := reporter.GetLivenessReportsAt(11)
			if !reflect.DeepEqual(sampled, []uint32{7, 8}) || len(offline)+len(online) != 0 {
				t.Fatalf("unobserved statistics produced reports: %v/%v/%v", sampled, offline, online)
			}
			for i := 0; i < n; i++ {
				if qm.pollStats[types.NodeID(fmt.Sprintf("dormant-%d", i))].count != pollStatsMinSamples {
					t.Fatal("unrelated sampling window was cleared")
				}
			}
			t.Logf("dormantPeers=%d actualSamples=2 reportBatches=1 elapsed=%s StateDB/KV IO=0", n, elapsed)
		})
	}
}

func TestReporterFreshnessPersistentOfflineRingBoundedAndResetsOnReply(t *testing.T) {
	reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"peer": 7, "up": 8})}
	qm := &QueryManager{livenessReporter: reporter}
	var requestID uint32
	for seq := uint32(1); seq <= 100; seq++ {
		requestID++
		key := installFreshnessPoll(qm, requestID, 10, seq, false)
		qm.cleanupPollsByQueryKeys([]string{key}, "sustained-offline")
		_, offline, _ := reporter.GetLivenessReportsAt(11)
		if (seq >= pollStatsMinSamples) != reflect.DeepEqual(offline, []uint32{7}) {
			t.Fatalf("seq=%d unexpected offline=%v", seq, offline)
		}
	}
	ring := qm.pollStats["peer"]
	if ring.count != pollStatsWindow || ring.miss != pollStatsWindow || !ring.offlineActive {
		t.Fatalf("offline ring not bounded at window=%d: %+v", pollStatsWindow, ring)
	}
	                                                                           
	                                                                                   
	requestID++
	key := installFreshnessPoll(qm, requestID, 10000, 1, true)
	qm.cleanupPollsByQueryKeys([]string{key}, "recovery-after-jump")
	if ring.offlineActive || ring.count != 1 || ring.miss != 0 {
		t.Fatalf("real reply did not reset offline ring: %+v", ring)
	}
	if qm.pollStats["up"].count != pollStatsWindow {
		t.Fatal("sparse nonempty sample history was incorrectly expired")
	}
	requestID++
	key = installFreshnessPoll(qm, requestID, 10, requestID, false)
	qm.cleanupPollsByQueryKeys([]string{key}, "old-after-jump")
	if ring.count != 1 || ring.miss != 0 || ring.offlineActive || qm.pollStatsHeight != 10000 {
		t.Fatalf("old cleanup revived offline state or lowered floor: %+v height=%d", ring, qm.pollStatsHeight)
	}
}
