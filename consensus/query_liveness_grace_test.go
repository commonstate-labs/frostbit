package consensus

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dex/interfaces"
	"dex/liveness"
	"dex/pb"
	"dex/sender"
	"dex/types"
	"dex/utils"
)

type graceTestTracker struct {
	interfaces.LivenessTracker
	active map[string]bool
}

func (t *graceTestTracker) IsActive(address string) bool { return t.active[address] }
func (t *graceTestTracker) IsFrozen(string) bool         { return false }
func (t *graceTestTracker) GetMinerState(address string) int {
	if t.active[address] {
		return 1
	}
	return 0
}
func (t *graceTestTracker) GetActiveMiners() []string {
	out := make([]string, 0, len(t.active))
	for addr, ok := range t.active {
		if ok {
			out = append(out, addr)
		}
	}
	return out
}
func (t *graceTestTracker) GetActiveCount() int { return len(t.GetActiveMiners()) }

type raceSafeGraceEngine struct {
	submitted atomic.Int64
}

func (e *raceSafeGraceEngine) Start(context.Context) error { return nil }
func (e *raceSafeGraceEngine) RegisterQuery(types.NodeID, uint32, string, uint64, uint32, []byte, map[types.NodeID]int) string {
	return "q"
}
func (e *raceSafeGraceEngine) SubmitChit(types.NodeID, string, string, []byte) { e.submitted.Add(1) }
func (e *raceSafeGraceEngine) GetActiveQueryCount() int                        { return 0 }
func (e *raceSafeGraceEngine) GetPreference(uint64) string                     { return "" }

func signGraceChit(t *testing.T, key *utils.KeyManager, reqID uint32, requester, responder, preferred string, height uint64, seqID uint32, acceptedHeight uint64, nonce []byte) []byte {
	t.Helper()
	digest := ComputeChitDigest(ChitDigestContext{
		ChainID:        pb.GetDefaultChainID(),
		RequestID:      reqID,
		Requester:      requester,
		Responder:      responder,
		PreferredBlock: preferred,
		QueryHeight:    height,
		AcceptedHeight: acceptedHeight,
		VRFSeed:        []byte("seed"),
		SeqID:          seqID,
		QueryNonce:     nonce,
	})
	sig, err := key.Sign(digest)
	if err != nil {
		t.Fatalf("sign chit failed: %v", err)
	}
	return sig
}

func installGracePoll(qm *QueryManager, reqID uint32, height uint64, seqID uint32, startTime time.Time, peers, responded []types.NodeID) (string, []byte) {
	key := fmt.Sprintf("grace-poll-%d", reqID)
	nonce := queryManagerTestNonce(byte(reqID))
	sampledSet := make(map[types.NodeID]struct{}, len(peers))
	for _, p := range peers {
		sampledSet[p] = struct{}{}
	}
	poll := &Poll{
		requestID:    reqID,
		queryKey:     key,
		startTime:    startTime,
		height:       height,
		seqID:        seqID,
		vrfSeed:      []byte("seed"),
		queryNonce:   nonce,
		sampledPeers: peers,
		sampledSet:   sampledSet,
	}
	for _, r := range responded {
		poll.respondedPeers.Store(r, struct{}{})
		poll.realRespondedPeers.Store(r, struct{}{})
	}
	qm.activePolls.Store(reqID, poll)
	return key, nonce
}

func livenessSessionCount(qm *QueryManager) int {
	qm.livenessMu.RLock()
	defer qm.livenessMu.RUnlock()
	return len(qm.livenessSessions)
}

func waitLivenessSessionsEmpty(t *testing.T, qm *QueryManager, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if livenessSessionCount(qm) == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("livenessSessions did not drain within %v (remaining=%d)", timeout, livenessSessionCount(qm))
}

                                                                                                                                             
func TestQueryLivenessGraceSlowHealthyPeerZeroFalseOffline(t *testing.T) {
	ClearNodePublicKeys()
	SetNodePublicKeyResolver(nil)
	t.Cleanup(func() { ClearNodePublicKeys(); SetNodePublicKeyResolver(nil) })

	slowKey := newTestKeyManager(t)
	SetNodePublicKeyResolver(func(peer string) ([]byte, bool) {
		return slowKey.PublicKeyBytes(), peer == "slow"
	})

	reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"fast1": 1, "fast2": 2, "slow": 3})}
	engine := &raceSafeGraceEngine{}
	transport := &captureTransport{}
	store := &queryManagerSigStore{blocks: map[string]*types.Block{}, acceptedHeight: 9}
	qm := &QueryManager{
		nodeID:           "us1",
		engine:           engine,
		transport:        transport,
		store:            store,
		config:           &ConsensusConfig{QueryTimeout: 1500 * time.Millisecond},
		livenessReporter: reporter,
		livenessTracker:  &graceTestTracker{active: map[string]bool{"us1": true, "fast1": true, "fast2": true, "slow": true}},
	}
	defer qm.closeAllLivenessSessions()

	peers := []types.NodeID{"fast1", "fast2", "slow"}
	for seq := uint32(1); seq <= 20; seq++ {
		key, nonce := installGracePoll(qm, seq, 10, seq, time.Now(), peers, []types.NodeID{"fast1", "fast2"})
		qm.cleanupPollsByQueryKeys([]string{key}, "success")
		if got := livenessSessionCount(qm); got != 1 {
			t.Fatalf("seq=%d expected 1 liveness session after early close, got %d", seq, got)
		}
		sig := signGraceChit(t, slowKey, seq, "us1", "slow", "block-10-unseen", 10, seq, 99, nonce)
		qm.HandleChit(types.Message{
			From:              "slow",
			RequestID:         seq,
			PreferredID:       "block-10-unseen",
			PreferredIDHeight: 10,
			AcceptedHeight:    99,
			QueryNonce:        nonce,
			ChitSignature:     sig,
		})
		if got := livenessSessionCount(qm); got != 0 {
			t.Fatalf("seq=%d expected session to settle immediately on slow reply, got %d", seq, got)
		}
	}

	if engine.submitted.Load() != 0 {
		t.Fatalf("late liveness replies must never call SubmitChit, got %d", engine.submitted.Load())
	}
	if transport.sentTo != "" {
		t.Fatalf("late liveness replies must never call RequestBlock, sent to %s", transport.sentTo)
	}
	ring := qm.pollStats["slow"]
	if ring == nil || ring.count != 20 || ring.miss != 0 || ring.offlineActive {
		t.Fatalf("unexpected pollStats for slow healthy peer: %+v", ring)
	}
	sampled, offline, online := reporter.GetLivenessReportsAt(11)
	if len(offline) != 0 {
		t.Fatalf("slow healthy peer must never be reported offline: sampled=%v offline=%v online=%v", sampled, offline, online)
	}
	if !reflect.DeepEqual(sampled, []uint32{1, 2, 3}) || !reflect.DeepEqual(online, []uint32{3}) {
		t.Fatalf("unexpected liveness reports: sampled=%v online=%v", sampled, online)
	}
}

                                                                                                                     
func TestQueryLivenessGraceBlackholePeerDetectedWithinWindow(t *testing.T) {
	reporter := liveness.NewLocalReporter(responseIndexResolver{"fast1": 1, "fast2": 2, "blackhole": 3})
	qm := &QueryManager{
		nodeID:           "us1",
		engine:           &raceSafeGraceEngine{},
		config:           &ConsensusConfig{QueryTimeout: 160 * time.Millisecond},
		livenessReporter: reporter,
	}
	defer qm.closeAllLivenessSessions()

	peers := []types.NodeID{"fast1", "fast2", "blackhole"}
	base := time.Now().Add(-100 * time.Millisecond)
	for seq := uint32(1); seq <= pollStatsMinSamples; seq++ {
		startTime := base.Add(time.Duration(seq-1) * 25 * time.Millisecond)
		key, _ := installGracePoll(qm, seq, 10, seq, startTime, peers, []types.NodeID{"fast1", "fast2"})
		qm.cleanupPollsByQueryKeys([]string{key}, "success")
	}
	if got := livenessSessionCount(qm); got != pollStatsMinSamples {
		t.Fatalf("expected %d grace sessions, got %d", pollStatsMinSamples, got)
	}
	qm.pollStatsMu.Lock()
	premature := qm.pollStats["blackhole"]
	qm.pollStatsMu.Unlock()
	if premature != nil {
		t.Fatalf("blackhole must not be marked missed before grace expires: %+v", premature)
	}

	waitLivenessSessionsEmpty(t, qm, time.Second)

	qm.pollStatsMu.Lock()
	ring := qm.pollStats["blackhole"]
	qm.pollStatsMu.Unlock()
	if ring == nil || ring.miss != pollStatsMinSamples || !ring.offlineActive {
		t.Fatalf("blackhole not detected after grace expiry: %+v", ring)
	}
	sampled, offline, online := reporter.GetLivenessReportsAt(11)
	if !reflect.DeepEqual(sampled, []uint32{1, 2, 3}) || !reflect.DeepEqual(offline, []uint32{3}) || len(online) != 0 {
		t.Fatalf("unexpected blackhole report: sampled=%v offline=%v online=%v", sampled, offline, online)
	}
}

                                                                                                                                                                   
func TestQueryLivenessGraceLateSendFailureClassification(t *testing.T) {
	t.Run("local_failure_is_unknown_and_closes_immediately", func(t *testing.T) {
		reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"fast": 1, "peer": 2})}
		reporter.ReportLivenessAt(interfaces.LivenessObservationSource{Height: 10, SeqID: 0}, nil, nil, []string{"peer"})
		qm := &QueryManager{
			nodeID:           "us1",
			engine:           &raceSafeGraceEngine{},
			config:           &ConsensusConfig{QueryTimeout: 1500 * time.Millisecond},
			livenessReporter: reporter,
		}
		defer qm.closeAllLivenessSessions()

		key, _ := installGracePoll(qm, 1, 10, 1, time.Now(), []types.NodeID{"fast", "peer"}, []types.NodeID{"fast"})
		qm.cleanupPollsByQueryKeys([]string{key}, "success")
		qm.handleQuerySendFailure(1, "peer", errors.New("send queue control queue full"))

		if got := livenessSessionCount(qm); got != 0 {
			t.Fatalf("expected immediate settlement on local send failure, got %d sessions", got)
		}
		if qm.pollStats["peer"] != nil {
			t.Fatalf("local send failure must not mutate pollStats: %+v", qm.pollStats["peer"])
		}
		sampled, offline, online := reporter.GetLivenessReportsAt(11)
		if !reflect.DeepEqual(sampled, []uint32{1}) || len(offline) != 0 || len(online) != 0 {
			t.Fatalf("local send failure must invalidate prior online without offline: %v/%v/%v", sampled, offline, online)
		}
	})

	t.Run("remote_failure_is_miss_and_closes_immediately", func(t *testing.T) {
		reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"fast": 1, "dead": 2})}
		qm := &QueryManager{
			nodeID:           "us1",
			engine:           &raceSafeGraceEngine{},
			config:           &ConsensusConfig{QueryTimeout: 1500 * time.Millisecond},
			livenessReporter: reporter,
		}
		defer qm.closeAllLivenessSessions()

		for seq := uint32(1); seq <= pollStatsMinSamples; seq++ {
			key, _ := installGracePoll(qm, seq, 10, seq, time.Now(), []types.NodeID{"fast", "dead"}, []types.NodeID{"fast"})
			qm.cleanupPollsByQueryKeys([]string{key}, "success")
			err := sender.ErrPeerHealthSkipped
			if seq%2 == 0 {
				err = errors.New("connect: connection refused")
			}
			qm.handleQuerySendFailure(seq, "dead", err)
			if got := livenessSessionCount(qm); got != 0 {
				t.Fatalf("seq=%d expected immediate settlement on remote failure, got %d", seq, got)
			}
		}
		if ring := qm.pollStats["dead"]; ring == nil || ring.miss != pollStatsMinSamples || !ring.offlineActive {
			t.Fatalf("remote send failure did not trigger offline: %+v", ring)
		}
		_, offline, _ := reporter.GetLivenessReportsAt(11)
		if !reflect.DeepEqual(offline, []uint32{2}) {
			t.Fatalf("expected dead peer offline report, got %v", offline)
		}
	})

	t.Run("verified_reply_wins_over_late_send_failure", func(t *testing.T) {
		ClearNodePublicKeys()
		SetNodePublicKeyResolver(nil)
		t.Cleanup(func() { ClearNodePublicKeys(); SetNodePublicKeyResolver(nil) })

		slowKey := newTestKeyManager(t)
		SetNodePublicKeyResolver(func(peer string) ([]byte, bool) { return slowKey.PublicKeyBytes(), peer == "slow" })

		reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"fast": 1, "slow": 2, "other": 3})}
		qm := &QueryManager{
			nodeID:           "us1",
			engine:           &raceSafeGraceEngine{},
			config:           &ConsensusConfig{QueryTimeout: 1500 * time.Millisecond},
			livenessReporter: reporter,
		}
		defer qm.closeAllLivenessSessions()

		key, nonce := installGracePoll(qm, 1, 10, 1, time.Now(), []types.NodeID{"fast", "slow", "other"}, []types.NodeID{"fast"})
		qm.cleanupPollsByQueryKeys([]string{key}, "success")
		sig := signGraceChit(t, slowKey, 1, "us1", "slow", "b1", 10, 1, 0, nonce)
		qm.HandleChit(types.Message{From: "slow", RequestID: 1, PreferredID: "b1", PreferredIDHeight: 10, QueryNonce: nonce, ChitSignature: sig})
		                                                                                  
		qm.handleQuerySendFailure(1, "slow", errors.New("send queue control queue full"))
		qm.handleQuerySendFailure(1, "slow", sender.ErrPeerHealthSkipped)
		                                                                         
		qm.handleQuerySendFailure(1, "other", errors.New("send queue control queue full"))

		if ring := qm.pollStats["slow"]; ring == nil || ring.count != 1 || ring.miss != 0 {
			t.Fatalf("verified reply lost to subsequent send failure: %+v", ring)
		}
		sampled, offline, online := reporter.GetLivenessReportsAt(11)
		if !reflect.DeepEqual(sampled, []uint32{1, 2}) || len(offline) != 0 || !reflect.DeepEqual(online, []uint32{2}) {
			t.Fatalf("unexpected reports after reply+send failure: %v/%v/%v", sampled, offline, online)
		}
	})
}

                                                                                                        
func TestQueryLivenessGraceSecurityBoundsAndLifecycle(t *testing.T) {
	ClearNodePublicKeys()
	SetNodePublicKeyResolver(nil)
	t.Cleanup(func() { ClearNodePublicKeys(); SetNodePublicKeyResolver(nil) })

	slowKey := newTestKeyManager(t)
	otherKey := newTestKeyManager(t)
	SetNodePublicKeyResolver(func(peer string) ([]byte, bool) {
		switch peer {
		case "slow", "inactive":
			return slowKey.PublicKeyBytes(), true
		case "unsampled":
			return otherKey.PublicKeyBytes(), true
		default:
			return nil, false
		}
	})

	t.Run("reject_invalid_late_chits", func(t *testing.T) {
		reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"fast": 1, "slow": 2, "inactive": 3, "unsampled": 4})}
		qm := &QueryManager{
			nodeID:           "us1",
			engine:           &raceSafeGraceEngine{},
			config:           &ConsensusConfig{QueryTimeout: 1500 * time.Millisecond},
			livenessReporter: reporter,
			livenessTracker:  &graceTestTracker{active: map[string]bool{"us1": true, "fast": true, "slow": true}},
		}
		defer qm.closeAllLivenessSessions()

		key, nonce := installGracePoll(qm, 7, 10, 1, time.Now(), []types.NodeID{"fast", "slow", "inactive"}, []types.NodeID{"fast"})
		qm.cleanupPollsByQueryKeys([]string{key}, "success")

		validSig := signGraceChit(t, slowKey, 7, "us1", "slow", "b1", 10, 1, 0, nonce)
		badSig := append([]byte(nil), validSig...)
		badSig[0] ^= 0xff

		invalidMsgs := []types.Message{
			{From: "slow", RequestID: 7, PreferredID: "b1", PreferredIDHeight: 10, QueryNonce: nonce},                                                                                                    
			{From: "slow", RequestID: 7, PreferredID: "b1", PreferredIDHeight: 10, QueryNonce: nonce, ChitSignature: badSig},                                                                          
			{From: "slow", RequestID: 7, PreferredID: "b1", PreferredIDHeight: 10, QueryNonce: queryManagerTestNonce(99), ChitSignature: validSig},                                                        
			{From: "slow", RequestID: 7, PreferredID: "b1", PreferredIDHeight: 11, QueryNonce: nonce, ChitSignature: validSig},                                                                             
			{From: "unsampled", RequestID: 7, PreferredID: "b1", PreferredIDHeight: 10, QueryNonce: nonce, ChitSignature: signGraceChit(t, otherKey, 7, "us1", "unsampled", "b1", 10, 1, 0, nonce)},             
			{From: "inactive", RequestID: 7, PreferredID: "b1", PreferredIDHeight: 10, QueryNonce: nonce, ChitSignature: signGraceChit(t, slowKey, 7, "us1", "inactive", "b1", 10, 1, 0, nonce)},                 
		}
		for _, msg := range invalidMsgs {
			qm.HandleChit(msg)
		}
		if len(reporter.sources) != 0 {
			t.Fatalf("invalid late chits emitted liveness reports: %+v", reporter.sources)
		}
		                                                   
		qm.HandleChit(types.Message{From: "slow", RequestID: 7, PreferredID: "b1", PreferredIDHeight: 10, QueryNonce: nonce, ChitSignature: validSig})
		qm.HandleChit(types.Message{From: "slow", RequestID: 7, PreferredID: "b1", PreferredIDHeight: 10, QueryNonce: nonce, ChitSignature: validSig})
		if len(reporter.sources) != 1 {
			t.Fatalf("expected exactly 1 online report (duplicate suppressed), got %d", len(reporter.sources))
		}

		                                                       
		sess := &livenessPollSession{
			requestID:     8,
			height:        10,
			seqID:         2,
			vrfSeed:       []byte("seed"),
			queryNonce:    nonce,
			sampled:       []types.NodeID{"fast", "slow"},
			sampledSet:    map[types.NodeID]struct{}{"fast": {}, "slow": {}},
			deadline:      time.Now().Add(-time.Millisecond),
			ready:         true,
			realResponded: map[types.NodeID]struct{}{"fast": {}},
			localFailed:   map[types.NodeID]struct{}{},
			remoteFailed:  map[types.NodeID]struct{}{},
		}
		qm.storeLivenessSession(sess)
		expSig := signGraceChit(t, slowKey, 8, "us1", "slow", "b1", 10, 2, 0, nonce)
		qm.HandleChit(types.Message{From: "slow", RequestID: 8, PreferredID: "b1", PreferredIDHeight: 10, QueryNonce: nonce, ChitSignature: expSig})
		if len(reporter.sources) != 1 {
			t.Fatalf("expired grace session accepted late reply")
		}
	})

	t.Run("capacity_bound_evicts_oldest_silently", func(t *testing.T) {
		qm := &QueryManager{
			nodeID: "us1",
			engine: &raceSafeGraceEngine{},
			config: &ConsensusConfig{QueryTimeout: 1500 * time.Millisecond},
		}
		defer qm.closeAllLivenessSessions()

		base := time.Now()
		for i := uint32(1); i <= maxLivenessPollSessions+6; i++ {
			key, _ := installGracePoll(qm, i, 10, i, base.Add(time.Duration(i)*time.Millisecond), []types.NodeID{"fast", "slow"}, []types.NodeID{"fast"})
			qm.cleanupPollsByQueryKeys([]string{key}, "success")
		}
		if got := livenessSessionCount(qm); got != maxLivenessPollSessions {
			t.Fatalf("expected session map capped at %d, got %d", maxLivenessPollSessions, got)
		}
		for i := uint32(1); i <= 6; i++ {
			if qm.getLivenessSession(i) != nil {
				t.Fatalf("oldest session %d should have been evicted", i)
			}
		}
		if len(qm.pollStats) != 0 {
			t.Fatalf("evicted sessions must not falsely mark pending peers missed: %+v", qm.pollStats)
		}
	})

	t.Run("finalizing_discard_preserves_migrated_session_and_sync_compat", func(t *testing.T) {
		reporter := &sourceOnlyReporter{LocalReporter: liveness.NewLocalReporter(responseIndexResolver{"fast": 1, "slow": 2})}
		qm := &QueryManager{
			nodeID:           "us1",
			engine:           &raceSafeGraceEngine{},
			config:           &ConsensusConfig{QueryTimeout: 1500 * time.Millisecond},
			livenessReporter: reporter,
		}
		defer qm.closeAllLivenessSessions()

		key, nonce := installGracePoll(qm, 11, 10, 1, time.Now(), []types.NodeID{"fast", "slow"}, []types.NodeID{"fast"})
		qm.cleanupPollsByQueryKeys([]string{key}, "success")
		qm.discardPollsByQueryKeys([]string{key})
		if qm.getLivenessSession(11) == nil {
			t.Fatal("discardPollsByQueryKeys must not remove already-migrated liveness session")
		}
		sig := signGraceChit(t, slowKey, 11, "us1", "slow", "b1", 10, 1, 0, nonce)
		qm.HandleChit(types.Message{From: "slow", RequestID: 11, PreferredID: "b1", PreferredIDHeight: 10, QueryNonce: nonce, ChitSignature: sig})
		if qm.pollStats["slow"] == nil || qm.pollStats["slow"].miss != 0 {
			t.Fatalf("migrated session failed to record reply after finalizing discard: %+v", qm.pollStats["slow"])
		}

		                                                                                 
		keyZero, _ := installGracePoll(qm, 12, 10, 2, time.Time{}, []types.NodeID{"fast", "slow"}, []types.NodeID{"fast"})
		qm.cleanupPollsByQueryKeys([]string{keyZero}, "success")
		keyTimeout, _ := installGracePoll(qm, 13, 10, 3, time.Now(), []types.NodeID{"fast", "slow"}, []types.NodeID{"fast"})
		qm.cleanupPollsByQueryKeys([]string{keyTimeout}, "timeout")
		if got := livenessSessionCount(qm); got != 0 {
			t.Fatalf("zero-startTime or timeout cleanup must not create grace sessions, got %d", got)
		}
		if qm.pollStats["slow"].count != 3 || qm.pollStats["slow"].miss != 2 {
			t.Fatalf("expected synchronous settlement for zero-startTime and timeout polls: %+v", qm.pollStats["slow"])
		}
	})

	t.Run("scheduler_shutdown_closes_all_sessions", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		qm := &QueryManager{
			nodeID:          "us1",
			engine:          &raceSafeGraceEngine{},
			config:          &ConsensusConfig{PollInterval: 50 * time.Millisecond, QueryTimeout: 1500 * time.Millisecond},
			issueWake:       make(chan struct{}, 1),
			livenessTracker: &graceTestTracker{active: map[string]bool{}},
		}
		done := make(chan struct{})
		go func() {
			qm.runQueryScheduler(ctx)
			close(done)
		}()
		key, _ := installGracePoll(qm, 21, 10, 1, time.Now(), []types.NodeID{"fast", "slow"}, []types.NodeID{"fast"})
		qm.cleanupPollsByQueryKeys([]string{key}, "success")
		if livenessSessionCount(qm) != 1 {
			t.Fatal("expected 1 active liveness session before shutdown")
		}
		cancel()
		<-done
		if livenessSessionCount(qm) != 0 {
			t.Fatalf("expected 0 liveness sessions after scheduler exit, got %d", livenessSessionCount(qm))
		}
	})
}

                                                                                                             
func TestQueryLivenessGraceConcurrentRace(t *testing.T) {
	ClearNodePublicKeys()
	SetNodePublicKeyResolver(nil)
	t.Cleanup(func() { ClearNodePublicKeys(); SetNodePublicKeyResolver(nil) })

	slowKey := newTestKeyManager(t)
	SetNodePublicKeyResolver(func(peer string) ([]byte, bool) { return slowKey.PublicKeyBytes(), peer == "slow" })

	reporter := liveness.NewLocalReporter(responseIndexResolver{"fast": 1, "slow": 2, "p3": 3})
	qm := &QueryManager{
		nodeID:           "us1",
		engine:           &raceSafeGraceEngine{},
		store:            &queryManagerSigStore{blocks: map[string]*types.Block{"b1": {ID: "b1"}}},
		config:           &ConsensusConfig{QueryTimeout: 12 * time.Millisecond},
		livenessReporter: reporter,
		livenessTracker:  &graceTestTracker{active: map[string]bool{"us1": true, "fast": true, "slow": true, "p3": true}},
	}
	defer qm.closeAllLivenessSessions()

	var wg sync.WaitGroup
	for i := uint32(1); i <= 60; i++ {
		reqID := i
		key, nonce := installGracePoll(qm, reqID, 10, reqID, time.Now(), []types.NodeID{"fast", "slow", "p3"}, []types.NodeID{"fast"})
		sig := signGraceChit(t, slowKey, reqID, "us1", "slow", "b1", 10, reqID, 0, nonce)
		msg := types.Message{From: "slow", RequestID: reqID, PreferredID: "b1", PreferredIDHeight: 10, QueryNonce: nonce, ChitSignature: sig}

		wg.Add(4)
		go func() {
			defer wg.Done()
			qm.cleanupPollsByQueryKeys([]string{key}, "success")
		}()
		go func() {
			defer wg.Done()
			qm.HandleChit(msg)
		}()
		go func() {
			defer wg.Done()
			if reqID%2 == 0 {
				qm.handleQuerySendFailure(reqID, "p3", sender.ErrPeerHealthSkipped)
			} else {
				qm.handleQuerySendFailure(reqID, "p3", errors.New("send queue control queue full"))
			}
		}()
		go func() {
			defer wg.Done()
			if reqID%5 == 0 {
				qm.discardPollsByQueryKeys([]string{key})
			}
		}()
	}
	wg.Wait()
	waitLivenessSessionsEmpty(t, qm, time.Second)
}

                                                                                                           
func TestQueryLivenessGraceActiveFastPathZeroTouch(t *testing.T) {
	ClearNodePublicKeys()
	SetNodePublicKeyResolver(nil)
	t.Cleanup(func() { ClearNodePublicKeys(); SetNodePublicKeyResolver(nil) })

	peerKey := newTestKeyManager(t)
	SetNodePublicKeyResolver(func(peer string) ([]byte, bool) { return peerKey.PublicKeyBytes(), peer == "fast" })

	qm := &QueryManager{
		nodeID:          "us1",
		engine:          &raceSafeGraceEngine{},
		store:           &queryManagerSigStore{blocks: map[string]*types.Block{"b1": {ID: "b1"}}},
		config:          &ConsensusConfig{QueryTimeout: 1500 * time.Millisecond},
		livenessTracker: &graceTestTracker{active: map[string]bool{"us1": true, "fast": true}},
	}
	for i := uint32(1); i <= 50; i++ {
		_, nonce := installGracePoll(qm, i, 10, i, time.Now(), []types.NodeID{"fast"}, nil)
		sig := signGraceChit(t, peerKey, i, "us1", "fast", "b1", 10, i, 0, nonce)
		qm.HandleChit(types.Message{From: "fast", RequestID: i, PreferredID: "b1", PreferredIDHeight: 10, QueryNonce: nonce, ChitSignature: sig})
	}
	if qm.livenessSessions != nil {
		t.Fatal("active-poll HandleChit fast path must not allocate or touch livenessSessions")
	}
}
