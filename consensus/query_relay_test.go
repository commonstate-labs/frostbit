package consensus

import (
	"bytes"
	"dex/interfaces"
	"dex/logs"
	"dex/pb"
	"dex/sender"
	"dex/types"
	"dex/utils"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type relayMockEngine struct {
	interfaces.ConsensusEngine
	mu          sync.Mutex
	submissions map[types.NodeID][]string
	pref        string
}

func (e *relayMockEngine) GetPreference(uint64) string                                         { return e.pref }
func (e *relayMockEngine) SetPreference(uint64, string)                                        {}
func (e *relayMockEngine) GetActiveQueryCount() int                                            { return 0 }
func (e *relayMockEngine) ProcessQuery(uint64, string, []types.NodeID) (string, bool)          { return "", false }
func (e *relayMockEngine) RecordVote(uint64, string, types.NodeID) bool                        { return false }
func (e *relayMockEngine) CheckConfidence(uint64, string) int                                  { return 0 }
func (e *relayMockEngine) RegisterQuery(types.NodeID, uint32, string, uint64, uint32, []byte, map[types.NodeID]int) string {
	return "q-1"
}
func (e *relayMockEngine) SubmitChit(from types.NodeID, _ string, preferredID string, _ []byte) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.submissions == nil {
		e.submissions = make(map[types.NodeID][]string)
	}
	e.submissions[from] = append(e.submissions[from], preferredID)
}

func (e *relayMockEngine) count(peer types.NodeID) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.submissions[peer])
}

func (e *relayMockEngine) last(peer types.NodeID) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.submissions[peer]
	if len(s) == 0 {
		return ""
	}
	return s[len(s)-1]
}

type relayMockTransport struct {
	peers         []types.NodeID
	healthy       map[types.NodeID]bool
	mu            sync.Mutex
	pullCalls     []string
	frontierCalls []string
	onPullRelay   func(relay, target types.NodeID, msg types.Message) error
	onFrontRelay  func(relay, target types.NodeID, query AcceptedFrontierQuery, cb func(AcceptedFrontierVote)) error
	onFrontDirect func(peer types.NodeID, query AcceptedFrontierQuery, cb func(AcceptedFrontierVote)) error
}

func (t *relayMockTransport) Send(types.NodeID, types.Message) error        { return nil }
func (t *relayMockTransport) Broadcast(types.Message, []types.NodeID)       {}
func (t *relayMockTransport) Receive() <-chan types.Message                 { return nil }
func (t *relayMockTransport) SamplePeers(_ types.NodeID, n int) []types.NodeID {
	if len(t.peers) < n {
		return append([]types.NodeID(nil), t.peers...)
	}
	return append([]types.NodeID(nil), t.peers[:n]...)
}
func (t *relayMockTransport) GetAllPeers(types.NodeID) []types.NodeID {
	return append([]types.NodeID(nil), t.peers...)
}
func (t *relayMockTransport) IsRelayCandidateHealthy(peer types.NodeID) bool {
	if t.healthy == nil {
		return true
	}
	return t.healthy[peer]
}
func (t *relayMockTransport) SendRelayedPullQuery(relay, target types.NodeID, msg types.Message) error {
	t.mu.Lock()
	t.pullCalls = append(t.pullCalls, fmt.Sprintf("%s->%s", relay, target))
	fn := t.onPullRelay
	t.mu.Unlock()
	if fn != nil {
		return fn(relay, target, msg)
	}
	return errors.New("relay failed")
}
func (t *relayMockTransport) SendAcceptedFrontierQuery(peer types.NodeID, query AcceptedFrontierQuery, cb func(AcceptedFrontierVote)) error {
	if t.onFrontDirect != nil {
		return t.onFrontDirect(peer, query, cb)
	}
	return nil
}
func (t *relayMockTransport) SendRelayedAcceptedFrontier(relay, target types.NodeID, query AcceptedFrontierQuery, cb func(AcceptedFrontierVote)) error {
	t.mu.Lock()
	t.frontierCalls = append(t.frontierCalls, fmt.Sprintf("%s->%s", relay, target))
	fn := t.onFrontRelay
	t.mu.Unlock()
	if fn != nil {
		return fn(relay, target, query, cb)
	}
	return errors.New("frontier relay failed")
}

func TestQueryManagerRelayDirectFailureAndZeroRelayFallback(t *testing.T) {
	store := NewMemoryBlockStore()
	eng := &relayMockEngine{pref: "block-1"}
	ev := NewEventBus()
	logger := logs.NewNodeLogger("qm-relay-test", 0)
	cfg := &DefaultConfig().Consensus
	cfg.QueryTimeout = 2 * time.Second

	                                                                               
	tr0 := &relayMockTransport{
		peers:   []types.NodeID{"p1", "p2", "p3"},
		healthy: map[types.NodeID]bool{"p1": false, "p2": false, "p3": false},
	}
	qm0 := NewQueryManager("self", tr0, store, eng, cfg, ev, logger)
	poll0 := &Poll{
		requestID:     100,
		blockID:       "block-1",
		queryKey:      "q-0",
		startTime:     time.Now(),
		height:        1,
		vrfSeed:       []byte("seed"),
		seqID:         1,
		queryNonce:    bytes.Repeat([]byte{1}, SnowmanQueryNonceSize),
		sampledPeers:  []types.NodeID{"p1", "p2", "p3"},
		sampledSet:    map[types.NodeID]struct{}{"p1": {}, "p2": {}, "p3": {}},
		sampleWeights: map[types.NodeID]int{"p1": 1, "p2": 1, "p3": 1},
	}
	qm0.activePolls.Store(poll0.requestID, poll0)
	qm0.handleQuerySendFailure(poll0.requestID, "p1", sender.ErrPeerHealthSkipped)
	if eng.count("p1") != 1 || eng.last("p1") != "" {
		t.Fatalf("0-relay fallback must immediately abstain once, got count=%d last=%q", eng.count("p1"), eng.last("p1"))
	}

	                                                                                   
	eng2 := &relayMockEngine{pref: "block-1"}
	var attempts atomic.Int32
	tr := &relayMockTransport{
		peers:   []types.NodeID{"p1", "p2", "p3", "r1", "r2"},
		healthy: map[types.NodeID]bool{"r1": true, "r2": true},
		onPullRelay: func(relay, target types.NodeID, msg types.Message) error {
			if msg.Type != types.MsgPullQuery {
				t.Errorf("relay must only send MsgPullQuery, got %v", msg.Type)
			}
			if target == "p1" {
				if attempts.Add(1) == 1 {
					return errors.New("first relay failed")
				}
				return nil                                                    
			}
			return errors.New("exhausted")
		},
	}
	qm := NewQueryManager("self", tr, store, eng2, cfg, ev, logger)
	poll := &Poll{
		requestID:     200,
		blockID:       "block-1",
		queryKey:      "q-2",
		startTime:     time.Now(),
		height:        1,
		vrfSeed:       []byte("seed"),
		seqID:         2,
		queryNonce:    bytes.Repeat([]byte{2}, SnowmanQueryNonceSize),
		sampledPeers:  []types.NodeID{"p1", "p2", "p3"},
		sampledSet:    map[types.NodeID]struct{}{"p1": {}, "p2": {}, "p3": {}},
		sampleWeights: map[types.NodeID]int{"p1": 1, "p2": 1, "p3": 1},
	}
	qm.activePolls.Store(poll.requestID, poll)
	qm.handleQuerySendFailure(poll.requestID, "p1", sender.ErrPeerHealthSkipped)
	qm.handleQuerySendFailure(poll.requestID, "p2", sender.ErrPeerHealthSkipped)
	                                                                                   
	qm.handleQuerySendFailure(poll.requestID, "p3", sender.ErrPeerHealthSkipped)

	time.Sleep(80 * time.Millisecond)
	if eng2.count("p1") != 0 {
		t.Fatalf("p1 succeeded via 2nd relay and must not receive synthetic abstention, got %d", eng2.count("p1"))
	}
	if eng2.count("p2") != 1 || eng2.last("p2") != "" {
		t.Fatalf("p2 exhausted 2 relays and must receive exactly 1 abstention, got %d", eng2.count("p2"))
	}
	if eng2.count("p3") != 1 || eng2.last("p3") != "" {
		t.Fatalf("p3 exceeded per-poll target cap and must immediately abstain once, got %d", eng2.count("p3"))
	}
	tr.mu.Lock()
	callCount := len(tr.pullCalls)
	tr.mu.Unlock()
	if callCount != 4 {                                                   
		t.Fatalf("expected 4 total relay calls (2 targets x 2 relays), got %d: %v", callCount, tr.pullCalls)
	}
	poll.stopRelay()
}

func TestSyncManagerFrontierRelayAntiFramingAndBannedExclusion(t *testing.T) {
	oldChain := pb.GetDefaultChainID()
	pb.SetDefaultChainID(51025)
	ClearNodePublicKeys()
	SetNodePublicKeyResolver(nil)
	t.Cleanup(func() {
		pb.SetDefaultChainID(oldChain)
		ClearNodePublicKeys()
		SetNodePublicKeyResolver(nil)
	})

	keys := make(map[types.NodeID]*utils.KeyManager)
	for _, id := range []types.NodeID{"self", "p1", "p2", "p3", "p4", "p5"} {
		km := utils.NewKeyManager()
		if err := km.InitKeyRandom(); err != nil {
			t.Fatal(err)
		}
		keys[id] = km
		RegisterNodePublicKey(id, km.PublicKeyBytes())
	}

	store := NewMemoryBlockStore()
	signVote := func(peer types.NodeID, query AcceptedFrontierQuery, signer *utils.KeyManager, tamper bool) AcceptedFrontierVote {
		vote := AcceptedFrontierVote{
			Peer:             peer,
			RequestDigest:    ComputeAcceptedFrontierRequestDigest(query),
			Status:           AcceptedFrontierStatusOK,
			AcceptedHeight:   1,
			ObservedAnchorID: query.AnchorBlockID,
			TargetHeight:     query.TargetHeight,
			TargetBlockID:    "block-1",
		}
		sig, err := signer.Sign(ComputeAcceptedFrontierDigest(query, vote))
		if err != nil {
			t.Fatal(err)
		}
		if tamper {
			sig[0] ^= 0xff
		}
		vote.Signature = sig
		return vote
	}

	var relayedBadAttempted atomic.Bool
	tr := &relayMockTransport{
		peers:   []types.NodeID{"p1", "p2", "p3", "p4", "p5"},
		healthy: map[types.NodeID]bool{"p1": true, "p2": true, "p3": true, "p4": true, "p5": true},
		onFrontDirect: func(peer types.NodeID, query AcceptedFrontierQuery, cb func(AcceptedFrontierVote)) error {
			if peer == "p4" {
				return errors.New("direct unreachable")
			}
			                               
			if peer == "p1" || peer == "p2" || peer == "p3" {
				cb(signVote(peer, query, keys[peer], false))
			}
			return nil
		},
		onFrontRelay: func(relay, target types.NodeID, query AcceptedFrontierQuery, cb func(AcceptedFrontierVote)) error {
			if target == "p5" {
				t.Errorf("banned peer p5 must never be relayed")
			}
			                                                                             
			if !relayedBadAttempted.Swap(true) {
				cb(signVote(target, query, keys[target], true))
				return nil
			}
			                                                       
			cb(signVote(target, query, keys[target], false))
			return nil
		},
	}

	logger := logs.NewNodeLogger("frontier-relay-test", 0)
	defCfg := DefaultConfig()
	sm := NewSyncManager("self", tr, store, &defCfg.Sync, &defCfg.Consensus, NewEventBus(), logger)
	sm.frontierK = 5
	sm.frontierAlpha = 4
	                                             
	for i := 0; i < peerBanFailThreshold; i++ {
		sm.recordPeerFailure("p5", "ban-p5")
	}
	if !sm.isPeerBanned("p5") {
		t.Fatal("expected p5 to be banned")
	}

	session := &SyncSession{ID: 7, Stage: SyncStageFrontier, TargetHeight: 1, PeerAcceptedHeight: 1}
	sm.Mu.Lock()
	sm.activeSession = session
	sm.Syncing = true
	sm.Mu.Unlock()

	if serr := sm.execFrontierStage(session); serr != nil {
		t.Fatalf("execFrontierStage failed: %v", serr)
	}

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		sm.Mu.RLock()
		stage := session.Stage
		targetID := session.FrontierTargetID
		sm.Mu.RUnlock()
		if stage == SyncStageBlockCatchUp && targetID == "block-1" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	sm.Mu.RLock()
	stage := session.Stage
	targetID := session.FrontierTargetID
	p4Banned := sm.isPeerBanned("p4")
	bannedCnt, trackedCnt := 0, 0
	if sm.peerRep != nil {
		bannedCnt, trackedCnt = sm.peerRep.Snapshot()
	}
	sm.Mu.RUnlock()
	if stage != SyncStageBlockCatchUp || targetID != "block-1" {
		t.Fatalf("expected quorum via 2nd honest relay after 1st malicious relay, stage=%v target=%q", stage, targetID)
	}
	if p4Banned || bannedCnt != 1 || trackedCnt != 1 {
		t.Fatalf("anti-framing violated: malicious relay affected peerRep banned=%d tracked=%d p4Banned=%v (want 1/1/false for p5 only)",
			bannedCnt, trackedCnt, p4Banned)
	}

	                                                                                                  
	sm.Mu.Lock()
	session.frontierTried = nil
	sm.Mu.Unlock()
	seen := make([]types.NodeID, 0, 4)
	for i := 0; i < 4; i++ {
		p, ok := sm.nextFrontierSupporter(session)
		if !ok {
			t.Fatalf("expected supporter #%d", i)
		}
		seen = append(seen, p)
	}
	if seen[3] != "p4" {
		t.Fatalf("relayed supporter p4 must be ordered last after direct supporters, got %v", seen)
	}
	var _ interfaces.Transport = tr
}
