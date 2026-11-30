package consensus

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"dex/interfaces"
	"dex/liveness"
	"dex/sender"
	"dex/types"
)

func installSendFailurePoll(qm *QueryManager, reqID uint32, height uint64, seq uint32, peers []types.NodeID, realResponders []types.NodeID) string {
	key := fmt.Sprintf("sf-poll-%d", reqID)
	sampledSet := make(map[types.NodeID]struct{}, len(peers))
	for _, p := range peers {
		sampledSet[p] = struct{}{}
	}
	poll := &Poll{
		requestID:    reqID,
		queryKey:     key,
		height:       height,
		seqID:        seq,
		vrfSeed:      []byte("seed"),
		queryNonce:   queryManagerTestNonce(byte(reqID)),
		sampledPeers: peers,
		sampledSet:   sampledSet,
	}
	for _, r := range realResponders {
		poll.respondedPeers.Store(r, struct{}{})
		poll.realRespondedPeers.Store(r, struct{}{})
	}
	qm.activePolls.Store(reqID, poll)
	return key
}

                                                                                               
                                                                                                  
                                                                                                           
func TestSendFailureOfflineDetectionAndZeroRealReplyUnknown(t *testing.T) {
	remoteErrs := []struct {
		name string
		err  error
	}{
		{"refused", errors.New("connect: connection refused")},
		{"peer_health", sender.ErrPeerHealthSkipped},
		{"timeout", context.DeadlineExceeded},
	}
	for _, tc := range remoteErrs {
		t.Run("remote_"+tc.name, func(t *testing.T) {
			reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"dead": 7, "up": 8})}
			qm := &QueryManager{nodeID: "req", engine: &queryManagerSigEngine{}, livenessReporter: reporter}
			for seq := uint32(1); seq <= 8; seq++ {
				key := installSendFailurePoll(qm, seq, 10, seq, []types.NodeID{"dead", "up"}, []types.NodeID{"up"})
				qm.handleQuerySendFailure(seq, "dead", tc.err)
				qm.cleanupPollsByQueryKeys([]string{key}, "success")
			}
			sampled, offline, online := reporter.GetLivenessReportsAt(11)
			if !reflect.DeepEqual(sampled, []uint32{7, 8}) || !reflect.DeepEqual(offline, []uint32{7}) || len(online) != 0 {
				t.Fatalf("remote %s failure did not report offline: sampled=%v offline=%v online=%v", tc.name, sampled, offline, online)
			}
			if ring := qm.pollStats["dead"]; ring == nil || !ring.offlineActive || ring.miss != 8 {
				t.Fatalf("unexpected ring for dead peer: %+v", ring)
			}
		})
	}

	t.Run("all_send_failures_zero_real_replies_is_unknown", func(t *testing.T) {
		reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"p1": 1, "p2": 2})}
		reporter.ReportLivenessAt(interfaces.LivenessObservationSource{Height: 10, SeqID: 0}, nil, nil, []string{"p1", "p2"})
		qm := &QueryManager{nodeID: "req", engine: &queryManagerSigEngine{}, livenessReporter: reporter}
		key := installSendFailurePoll(qm, 1, 10, 1, []types.NodeID{"p1", "p2"}, nil)
		qm.handleQuerySendFailure(1, "p1", sender.ErrPeerHealthSkipped)
		qm.handleQuerySendFailure(1, "p2", errors.New("connect: connection refused"))
		qm.cleanupPollsByQueryKeys([]string{key}, "success")
		if len(qm.pollStats) != 0 {
			t.Fatalf("zero-real-reply poll mutated pollStats: %+v", qm.pollStats)
		}
		sampled, offline, online := reporter.GetLivenessReportsAt(11)
		if len(sampled)+len(offline)+len(online) != 0 {
			t.Fatalf("zero-real-reply poll leaked reports or kept stale online: %v/%v/%v", sampled, offline, online)
		}
	})
}

                                                                                                                              
                                                                                              
func TestLocalSendFailureIsUnknownAndRealChitWinsSamePoll(t *testing.T) {
	localErrs := []error{
		errors.New("send queue control queue full or stopped"),
		errors.New("send task expired in control queue after 10s"),
		errors.New("send queue stopped"),
		errors.New("failed to sign PullQuery: key missing"),
	}
	reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"peer": 7, "up": 8})}
	qm := &QueryManager{nodeID: "req", engine: &queryManagerSigEngine{}, livenessReporter: reporter}
	reporter.ReportLivenessAt(interfaces.LivenessObservationSource{Height: 10, SeqID: 0}, nil, nil, []string{"peer"})
	for i, err := range localErrs {
		seq := uint32(i + 1)
		key := installSendFailurePoll(qm, seq, 10, seq, []types.NodeID{"peer", "up"}, []types.NodeID{"up"})
		qm.handleQuerySendFailure(seq, "peer", err)
		qm.cleanupPollsByQueryKeys([]string{key}, "success")
	}
	if qm.pollStats["peer"] != nil {
		t.Fatalf("local send failures polluted pollStats: %+v", qm.pollStats["peer"])
	}
	sampled, offline, online := reporter.GetLivenessReportsAt(11)
	if !reflect.DeepEqual(sampled, []uint32{8}) || len(offline) != 0 || len(online) != 0 {
		t.Fatalf("local failure leaked sampled/offline or retained old online: %v/%v/%v", sampled, offline, online)
	}

	                                                                                   
	ClearNodePublicKeys()
	SetNodePublicKeyResolver(nil)
	t.Cleanup(func() { ClearNodePublicKeys(); SetNodePublicKeyResolver(nil) })
	keyMgr := newTestKeyManager(t)
	SetNodePublicKeyResolver(func(node string) ([]byte, bool) { return keyMgr.PublicKeyBytes(), node == "peer" })
	nonce := queryManagerTestNonce(77)
	poll := &Poll{
		requestID: 99, queryKey: "local-then-real", height: 12, seqID: 2,
		vrfSeed: []byte("seed"), queryNonce: nonce,
		sampledPeers: []types.NodeID{"peer", "up"},
		sampledSet:   map[types.NodeID]struct{}{"peer": {}, "up": {}},
	}
	poll.respondedPeers.Store(types.NodeID("up"), struct{}{})
	poll.realRespondedPeers.Store(types.NodeID("up"), struct{}{})
	qm.activePolls.Store(uint32(99), poll)
	qm.handleQuerySendFailure(99, "peer", errors.New("send queue control queue full or stopped"))
	sig, err := keyMgr.Sign(queryManagerTestChitDigest(99, "req", "peer", "", 12, "", 0, nonce))
	if err != nil {
		t.Fatal(err)
	}
	qm.HandleChit(types.Message{From: "peer", RequestID: 99, PreferredIDHeight: 12, QueryNonce: nonce, ChitSignature: sig})
	qm.cleanupPollsByQueryKeys([]string{"local-then-real"}, "success")
	sampled, offline, online = reporter.GetLivenessReportsAt(13)
	if !reflect.DeepEqual(sampled, []uint32{7, 8}) || len(offline) != 0 || !reflect.DeepEqual(online, []uint32{7}) {
		t.Fatalf("real chit did not beat local send failure: %v/%v/%v", sampled, offline, online)
	}
	if ring := qm.pollStats["peer"]; ring == nil || ring.miss != 0 || ring.count != 1 {
		t.Fatalf("real chit recorded as miss: %+v", ring)
	}
}

                                                                                                        
                                                                    
func TestSameHeightSustainedOfflineNotOverwrittenByLaterPolls(t *testing.T) {
	reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"victim": 7, "up": 8})}
	qm := &QueryManager{nodeID: "req", engine: &queryManagerSigEngine{}, livenessReporter: reporter}
	for seq := uint32(1); seq <= 15; seq++ {
		key := installSendFailurePoll(qm, seq, 20, seq, []types.NodeID{"victim", "up"}, []types.NodeID{"up"})
		qm.handleQuerySendFailure(seq, "victim", sender.ErrPeerHealthSkipped)
		qm.cleanupPollsByQueryKeys([]string{key}, "success")
	}
	sampled, offline, online := reporter.GetLivenessReportsAt(21)
	if !reflect.DeepEqual(sampled, []uint32{7, 8}) || !reflect.DeepEqual(offline, []uint32{7}) || len(online) != 0 {
		t.Fatalf("same-height offline overwritten: sampled=%v offline=%v online=%v", sampled, offline, online)
	}
}

                                                                                                             
func TestSlowHealthyNodeEarlyExitNeverReportsOffline(t *testing.T) {
	for _, missEvery := range []int{5, 3} {                                
		t.Run(fmt.Sprintf("miss_every_%d", missEvery), func(t *testing.T) {
			reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"slow": 7, "up": 8})}
			qm := &QueryManager{nodeID: "req", engine: &queryManagerSigEngine{}, livenessReporter: reporter}
			for seq := uint32(1); seq <= 400; seq++ {
				responded := int(seq)%missEvery != 0
				key := installFreshnessPoll(qm, seq, uint64(10+seq/15), seq, responded)
				qm.cleanupPollsByQueryKeys([]string{key}, "success")
				if ring := qm.pollStats["slow"]; ring != nil && ring.offlineActive {
					t.Fatalf("slow healthy peer entered offlineActive at seq=%d: %+v", seq, ring)
				}
			}
			_, offline, _ := reporter.GetLivenessReportsAt(50)
			if len(offline) != 0 {
				t.Fatalf("slow healthy peer reported offline: %v", offline)
			}
		})
	}
	t.Run("miss_45_percent", func(t *testing.T) {
		reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"slow": 7, "up": 8})}
		qm := &QueryManager{nodeID: "req", engine: &queryManagerSigEngine{}, livenessReporter: reporter}
		for seq := uint32(1); seq <= 400; seq++ {
			                                                                                            
			pos := int((seq - 1) % 20)
			responded := !(pos%2 == 1 && pos < 18)
			key := installFreshnessPoll(qm, seq, uint64(10+seq/15), seq, responded)
			qm.cleanupPollsByQueryKeys([]string{key}, "success")
			if ring := qm.pollStats["slow"]; ring != nil && ring.offlineActive {
				t.Fatalf("45%% early-exit healthy peer entered offlineActive at seq=%d: %+v", seq, ring)
			}
		}
	})
}

                                                                                                                  
                                                                                             
func TestRecoveryResetsStaleOfflineHistoryAndPreventBackfire(t *testing.T) {
	reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"peer": 7, "up": 8})}
	qm := &QueryManager{nodeID: "req", engine: &queryManagerSigEngine{}, livenessReporter: reporter}
	var id uint32
	for seq := uint32(1); seq <= 40; seq++ {
		id++
		key := installFreshnessPoll(qm, id, 10, seq, false)
		qm.cleanupPollsByQueryKeys([]string{key}, "success")
	}
	if !qm.pollStats["peer"].offlineActive || qm.pollStats["peer"].miss != 40 {
		t.Fatalf("expected saturated offline ring, got %+v", qm.pollStats["peer"])
	}
	                                                                                           
	id++
	qm.reportLivenessOnline(interfaces.LivenessObservationSource{Height: 11, SeqID: 1}, "peer")
	key := installFreshnessPoll(qm, id, 11, 1, true)
	qm.cleanupPollsByQueryKeys([]string{key}, "success")
	ring := qm.pollStats["peer"]
	if ring.offlineActive || ring.count != 1 || ring.miss != 0 {
		t.Fatalf("recovery reply did not reset stale offline ring: %+v", ring)
	}
	                                                                              
	for seq := uint32(2); seq <= 4; seq++ {
		id++
		key = installFreshnessPoll(qm, id, 11, seq, false)
		qm.cleanupPollsByQueryKeys([]string{key}, "success")
		if ring.offlineActive {
			t.Fatalf("early-exit miss %d backfired into offlineActive: %+v", seq, ring)
		}
	}
	_, offline, _ := reporter.GetLivenessReportsAt(12)
	if len(offline) != 0 {
		t.Fatalf("recovery backfired into offline report: %v", offline)
	}
	                                                                                                             
	id++
	key = installFreshnessPoll(qm, id, 12, 1, false)
	qm.cleanupPollsByQueryKeys([]string{key}, "success")
	if !ring.offlineActive {
		t.Fatalf("peer that died immediately after 1 reply failed to re-enter offlineActive: %+v", ring)
	}
	_, offline, _ = reporter.GetLivenessReportsAt(13)
	if !reflect.DeepEqual(offline, []uint32{7}) {
		t.Fatalf("expected offline=[7] after re-dying, got %v", offline)
	}
}

                                                                                                   
                                                                                 
                                                                                                          
func TestEndToEndActiveOfflineMarksGraceKicksAndRecovers(t *testing.T) {
	t.Run("mark_and_kick", func(t *testing.T) {
		const numMiners = 12
		const graceBlocks uint64 = 30
		cfg := liveness.DefaultConfig()
		cfg.OfflineGraceBlocks = graceBlocks
		tracker := liveness.NewTracker(cfg)
		sv := &liveness.DirectWriter{}

		addrs := make([]string, numMiners)
		qms := make([]*QueryManager, numMiners)
		reporters := make([]*liveness.LocalReporter, numMiners)
		for i := 0; i < numMiners; i++ {
			addrs[i] = fmt.Sprintf("miner-%02d", i)
			if _, err := tracker.RegisterMinerAtHeight(sv, addrs[i], cfg.MinStake, 0); err != nil {
				t.Fatal(err)
			}
		}
		for i := 0; i < numMiners; i++ {
			reporters[i] = liveness.NewLocalReporter(tracker)
			qms[i] = &QueryManager{nodeID: types.NodeID(addrs[i]), engine: &queryManagerSigEngine{}, livenessReporter: reporters[i]}
		}

		victimIdx := numMiners - 1
		victimAddr := addrs[victimIdx]
		var reqSeq uint32
		runBlock := func(height uint64, victimAlive bool) ([]uint32, []uint32, []uint32) {
			for i := 0; i < numMiners; i++ {
				if !victimAlive && i == victimIdx {
					continue
				}
				peers := make([]types.NodeID, 0, numMiners-1)
				responders := make([]types.NodeID, 0, numMiners-1)
				for j := 0; j < numMiners; j++ {
					if j == i {
						continue
					}
					peers = append(peers, types.NodeID(addrs[j]))
					if j != victimIdx || victimAlive {
						responders = append(responders, types.NodeID(addrs[j]))
					}
				}
				for s := uint32(1); s <= 8; s++ {
					reqSeq++
					key := installSendFailurePoll(qms[i], reqSeq, height-1, s, peers, responders)
					for _, r := range responders {
						qms[i].reportLivenessOnline(interfaces.LivenessObservationSource{Height: height - 1, SeqID: s}, r)
					}
					if !victimAlive {
						qms[i].handleQuerySendFailure(reqSeq, types.NodeID(victimAddr), sender.ErrPeerHealthSkipped)
					}
					qms[i].cleanupPollsByQueryKeys([]string{key}, "success")
				}
			}
			proposer := int(height) % (numMiners - 1)
			sampled, offline, online := reporters[proposer].GetLivenessReportsAt(height)
			tracker.ProcessBlockWithOnlineReporter(sv, height, addrs[proposer], sampled, offline, online)
			return sampled, offline, online
		}

		for h := uint64(1); h <= 6; h++ {
			runBlock(h, true)
		}
		if m := tracker.GetMinerByAddress(victimAddr); m.OfflineSinceHeight != 0 || m.State != liveness.StateActive {
			t.Fatalf("warm-up corrupted victim: %+v", m)
		}

		var markedAt uint64
		for h := uint64(7); h <= 26; h++ {
			runBlock(h, false)
			if m := tracker.GetMinerByAddress(victimAddr); m.OfflineSinceHeight != 0 && markedAt == 0 {
				markedAt = m.OfflineSinceHeight
			}
		}
		if markedAt == 0 || markedAt > 26 {
			t.Fatalf("victim OfflineSinceHeight not marked within 20 blocks: %+v", tracker.GetMinerByAddress(victimAddr))
		}
		if m := tracker.GetMinerByAddress(victimAddr); m.State != liveness.StateActive {
			t.Fatalf("victim kicked prematurely before grace: %+v", m)
		}

		offlineHeaders, sampledHeaders := 0, 0
		for h := uint64(27); h <= 46; h++ {
			sampled, offline, _ := runBlock(h, false)
			for _, idx := range sampled {
				if idx == uint32(victimIdx) {
					sampledHeaders++
				}
			}
			for _, idx := range offline {
				if idx == uint32(victimIdx) {
					offlineHeaders++
				}
			}
		}
		if sampledHeaders < 18 || float64(offlineHeaders)/float64(sampledHeaders) < 0.95 {
			t.Fatalf("steady-state offline ratio too low: %d/%d", offlineHeaders, sampledHeaders)
		}
		for i := 0; i < numMiners-1; i++ {
			if m := tracker.GetMinerByAddress(addrs[i]); m.OfflineSinceHeight != 0 || m.State != liveness.StateActive {
				t.Fatalf("healthy miner %s harmed: %+v", addrs[i], m)
			}
		}
		for h := uint64(47); h <= markedAt+graceBlocks+2; h++ {
			runBlock(h, false)
		}
		m := tracker.GetMinerByAddress(victimAddr)
		if m.State != liveness.StateFrozen || !m.Kicked {
			t.Fatalf("victim not kicked after grace (%d+%d): %+v", markedAt, graceBlocks, m)
		}
	})
	t.Run("mark_and_recover", func(t *testing.T) {
		const numMiners = 12
		cfg := liveness.DefaultConfig()
		cfg.OfflineGraceBlocks = 100
		tracker := liveness.NewTracker(cfg)
		sv := &liveness.DirectWriter{}
		addrs := make([]string, numMiners)
		qms := make([]*QueryManager, numMiners)
		reporters := make([]*liveness.LocalReporter, numMiners)
		for i := 0; i < numMiners; i++ {
			addrs[i] = fmt.Sprintf("miner-%02d", i)
			if _, err := tracker.RegisterMinerAtHeight(sv, addrs[i], cfg.MinStake, 0); err != nil {
				t.Fatal(err)
			}
			reporters[i] = liveness.NewLocalReporter(tracker)
			qms[i] = &QueryManager{nodeID: types.NodeID(addrs[i]), engine: &queryManagerSigEngine{}, livenessReporter: reporters[i]}
		}
		victimIdx := numMiners - 1
		victimAddr := addrs[victimIdx]
		var reqSeq uint32
		step := func(h uint64, alive bool) {
			for i := 0; i < numMiners-1; i++ {
				peers := make([]types.NodeID, 0, numMiners-1)
				resp := make([]types.NodeID, 0, numMiners-1)
				for j := 0; j < numMiners; j++ {
					if j == i {
						continue
					}
					peers = append(peers, types.NodeID(addrs[j]))
					if j != victimIdx || alive {
						resp = append(resp, types.NodeID(addrs[j]))
					}
				}
				for s := uint32(1); s <= 8; s++ {
					reqSeq++
					key := installSendFailurePoll(qms[i], reqSeq, h-1, s, peers, resp)
					for _, r := range resp {
						qms[i].reportLivenessOnline(interfaces.LivenessObservationSource{Height: h - 1, SeqID: s}, r)
					}
					if !alive {
						qms[i].handleQuerySendFailure(reqSeq, types.NodeID(victimAddr), sender.ErrPeerHealthSkipped)
					}
					qms[i].cleanupPollsByQueryKeys([]string{key}, "success")
				}
			}
			p := int(h) % (numMiners - 1)
			s, f, o := reporters[p].GetLivenessReportsAt(h)
			tracker.ProcessBlockWithOnlineReporter(sv, h, addrs[p], s, f, o)
		}
		for h := uint64(1); h <= 6; h++ {
			step(h, true)
		}
		for h := uint64(7); h <= 26; h++ {
			step(h, false)
		}
		if tracker.GetMinerByAddress(victimAddr).OfflineSinceHeight == 0 {
			t.Fatal("expected OfflineSinceHeight > 0 before recovery")
		}
		step(27, true)
		if m := tracker.GetMinerByAddress(victimAddr); m.OfflineSinceHeight != 0 || m.State != liveness.StateActive {
			t.Fatalf("recovery did not clear OfflineSinceHeight immediately: %+v", m)
		}
	})
}
