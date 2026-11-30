package consensus

import (
	"dex/formal/itftrace"
	"dex/interfaces"
	"dex/liveness"
	"dex/protocol"
	"dex/types"
	"encoding/json"
	"os"
	"testing"
)

type formalWeightedVoteRecord struct {
	Kind      int64
	Target    int64
	AccHeight int64
}

type formalWeightedFrontierModelState struct {
	Phase                int64
	EffectiveK           int64
	EffectiveAlpha       int64
	Banned               map[int64]struct{}
	SampleWeights        map[int64]int64
	Sampled              map[int64]struct{}
	Dispatched           map[int64]struct{}
	DispatchedWeight     int64
	Responded            map[int64]struct{}
	RespondedWeightTotal int64
	Votes                map[int64]formalWeightedVoteRecord
	SupportAWeight       int64
	SupportBWeight       int64
	ConflictWeight       int64
	SelectedTarget       int64
	TrustedHeight        int64
	LoweredTarget        int64
	DuplicateAttempts    int64
}

func decodeFormalWeightedFrontierState(s itftrace.State) (formalWeightedFrontierModelState, error) {
	var out formalWeightedFrontierModelState
	var err error
	if out.Phase, err = s.Int("phase"); err != nil {
		return out, err
	}
	if out.EffectiveK, err = s.Int("effectiveK"); err != nil {
		return out, err
	}
	if out.EffectiveAlpha, err = s.Int("effectiveAlpha"); err != nil {
		return out, err
	}
	if out.Banned, err = s.SetInts("banned"); err != nil {
		return out, err
	}
	if out.SampleWeights, err = s.MapIntInt("sampleWeights"); err != nil {
		return out, err
	}
	if out.Sampled, err = s.SetInts("sampled"); err != nil {
		return out, err
	}
	if out.Dispatched, err = s.SetInts("dispatched"); err != nil {
		return out, err
	}
	if out.DispatchedWeight, err = s.Int("dispatchedWeight"); err != nil {
		return out, err
	}
	if out.Responded, err = s.SetInts("responded"); err != nil {
		return out, err
	}
	if out.RespondedWeightTotal, err = s.Int("respondedWeightTotal"); err != nil {
		return out, err
	}
	if out.SupportAWeight, err = s.Int("supportAWeight"); err != nil {
		return out, err
	}
	if out.SupportBWeight, err = s.Int("supportBWeight"); err != nil {
		return out, err
	}
	if out.ConflictWeight, err = s.Int("conflictWeight"); err != nil {
		return out, err
	}
	if out.SelectedTarget, err = s.Int("selectedTarget"); err != nil {
		return out, err
	}
	if out.TrustedHeight, err = s.Int("trustedHeight"); err != nil {
		return out, err
	}
	if out.LoweredTarget, err = s.Int("loweredTarget"); err != nil {
		return out, err
	}
	if out.DuplicateAttempts, err = s.Int("duplicateAttempts"); err != nil {
		return out, err
	}

	rawVotes, err := s.Raw("votes")
	if err != nil {
		return out, err
	}
	var encoded struct {
		Pairs [][2]json.RawMessage `json:"#map"`
	}
	if err := json.Unmarshal(rawVotes, &encoded); err != nil {
		return out, err
	}
	out.Votes = make(map[int64]formalWeightedVoteRecord, len(encoded.Pairs))
	for _, pair := range encoded.Pairs {
		peerID, err := itftrace.DecodeBigInt(pair[0])
		if err != nil {
			return out, err
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(pair[1], &fields); err != nil {
			return out, err
		}
		k, err := itftrace.DecodeBigInt(fields["kind"])
		if err != nil {
			return out, err
		}
		tgt, err := itftrace.DecodeBigInt(fields["target"])
		if err != nil {
			return out, err
		}
		ah, err := itftrace.DecodeBigInt(fields["accHeight"])
		if err != nil {
			return out, err
		}
		out.Votes[peerID] = formalWeightedVoteRecord{Kind: k, Target: tgt, AccHeight: ah}
	}
	return out, nil
}

func formalWeightedPeerID(id int64) types.NodeID {
	switch id {
	case 0:
		return "h1"
	case 1:
		return "h2"
	case 2:
		return "m1"
	default:
		return "m2"
	}
}

func formalVoteFromModelRecord(peer types.NodeID, rec formalWeightedVoteRecord, query AcceptedFrontierQuery) AcceptedFrontierVote {
	v := AcceptedFrontierVote{
		Peer:             peer,
		TargetHeight:     query.TargetHeight,
		ObservedAnchorID: query.AnchorBlockID,
		AcceptedHeight:   uint64(rec.AccHeight),
	}
	switch rec.Kind {
	case 1:           
		v.Status = AcceptedFrontierStatusOK
		if rec.Target == 1 {
			v.TargetBlockID = "block-a"
		} else {
			v.TargetBlockID = "block-b"
		}
	case 2:              
		v.Status = AcceptedFrontierStatusBelowTarget
	case 3:                 
		v.Status = AcceptedFrontierStatusAnchorMismatch
		v.ObservedAnchorID = "fork-anchor-" + string(peer)
	default:                    
		v.Status = AcceptedFrontierStatusUnavailable
	}
	return v
}

func formalDecisionToModelPhase(d frontierVoteDecisionKind) int64 {
	switch d {
	case frontierVotePending:
		return 2                 
	case frontierVoteQuorum:
		return 3                
	case frontierVoteConflict:
		return 4                      
	case frontierVoteNoQuorum:
		return 5                   
	default:
		return -1
	}
}

func TestFormalConsensusHardeningFrontierITF(t *testing.T) {
	cases := []struct {
		name string
		env  string
	}{
		{name: "weighted-lowering-and-dedup", env: "DEX_FORMAL_ITF_WEIGHTED_FRONTIER_LOWER"},
		{name: "weighted-conflict-precedence", env: "DEX_FORMAL_ITF_WEIGHTED_FRONTIER_CONFLICT"},
		{name: "weighted-eclipse-ban-abort", env: "DEX_FORMAL_ITF_WEIGHTED_FRONTIER_ECLIPSE"},
	}
	if os.Getenv(cases[0].env) == "" {
		t.Skip("weighted frontier ITF env vars are set by formal/formal_consensus_security_hardening.ps1")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := os.Getenv(tc.env)
			if path == "" {
				t.Fatalf("missing required ITF env %s", tc.env)
			}
			replayFormalWeightedFrontierITF(t, path)
		})
	}
}

func replayFormalWeightedFrontierITF(t *testing.T, path string) {
	t.Helper()
	trace, err := itftrace.Load(path)
	if err != nil {
		t.Fatalf("load ITF %s: %v", path, err)
	}
	if len(trace.States) < 2 {
		t.Fatalf("trace %s has too few states: %d", path, len(trace.States))
	}

	query := AcceptedFrontierQuery{
		Requester:     "self",
		Nonce:         []byte("formal-weighted-frontier-nonce-01"),
		AnchorHeight:  10,
		AnchorBlockID: "anchor-10",
		TargetHeight:  14,
	}

	var (
		sampleWeights map[types.NodeID]int
		dispatched    map[types.NodeID]struct{}
		responses     map[types.NodeID]AcceptedFrontierVote
		decision      frontierVoteDecisionKind
		targetID      string
		conflictTotal int
		roundStarted  bool
	)

	prev, err := decodeFormalWeightedFrontierState(trace.States[0])
	if err != nil {
		t.Fatalf("decode state[0]: %v", err)
	}
	if prev.Phase != 0 {
		t.Fatalf("expected initial PHASE_IDLE(0), got %d", prev.Phase)
	}

	for i := 1; i < len(trace.States); i++ {
		cur, err := decodeFormalWeightedFrontierState(trace.States[i])
		if err != nil {
			t.Fatalf("decode state[%d]: %v", i, err)
		}

		                                                        
		if prev.Phase == 0 && cur.Phase != 0 {
			sampleWeights = make(map[types.NodeID]int, len(cur.Sampled))
			sampledSum := 0
			for p := range cur.Sampled {
				w := int(cur.SampleWeights[p])
				sampleWeights[formalWeightedPeerID(p)] = w
				sampledSum += w
			}
			if sampledSum != int(cur.EffectiveK) {
				t.Fatalf("step %d: sampled weight sum=%d != K=%d", i, sampledSum, cur.EffectiveK)
			}
			dispatched = make(map[types.NodeID]struct{}, len(cur.Dispatched))
			dispWeight := 0
			for p := range cur.Dispatched {
				pid := formalWeightedPeerID(p)
				dispatched[pid] = struct{}{}
				dispWeight += sampleWeights[pid]
			}
			if dispWeight != int(cur.DispatchedWeight) {
				t.Fatalf("step %d: dispatchedWeight=%d want=%d", i, dispWeight, cur.DispatchedWeight)
			}
			responses = make(map[types.NodeID]AcceptedFrontierVote)
			decision = frontierVotePending
			targetID = ""
			conflictTotal = 0

			if cur.Phase == 1 {                 
				if dispWeight >= int(cur.EffectiveAlpha) {
					t.Fatalf("step %d: aborted despite dispatchedWeight=%d >= alpha=%d", i, dispWeight, cur.EffectiveAlpha)
				}
				                                                                                            
				verifyExecFrontierAbortsWhenHonestBanned(t, int(cur.EffectiveK), int(cur.EffectiveAlpha))
				roundStarted = false
			} else {
				if dispWeight < int(cur.EffectiveAlpha) {
					t.Fatalf("step %d: started polling with dispatchedWeight=%d < alpha=%d", i, dispWeight, cur.EffectiveAlpha)
				}
				roundStarted = true
			}
			prev = cur
			continue
		}

		                                                                                            
		if cur.DuplicateAttempts > prev.DuplicateAttempts {
			if len(cur.Responded) != len(prev.Responded) {
				t.Fatalf("step %d: duplicate attempt mutated responded set", i)
			}
			                                                                                         
			var dupPeerID int64 = -1
			for p := range prev.Responded {
				dupPeerID = p
				break
			}
			pid := formalWeightedPeerID(dupPeerID)
			vote := formalVoteFromModelRecord(pid, prev.Votes[dupPeerID], query)
			res := applyVerifiedFrontierVote(frontierVoteTransitionInput{
				query:         query,
				alpha:         int(cur.EffectiveAlpha),
				roundStarted:  roundStarted,
				dispatched:    dispatched,
				sampleWeights: sampleWeights,
				responses:     responses,
				vote:          vote,
			})
			if res.accepted {
				t.Fatalf("step %d: production accepted duplicate vote from %s", i, pid)
			}
			if len(res.responses) != len(responses) {
				t.Fatalf("step %d: duplicate vote changed response count %d -> %d", i, len(responses), len(res.responses))
			}
			prev = cur
			continue
		}

		                                  
		if len(cur.Responded) == len(prev.Responded)+1 {
			var added int64 = -1
			for p := range cur.Responded {
				if _, existed := prev.Responded[p]; !existed {
					added = p
					break
				}
			}
			if added < 0 {
				t.Fatalf("step %d: could not locate added responder", i)
			}
			pid := formalWeightedPeerID(added)
			vote := formalVoteFromModelRecord(pid, cur.Votes[added], query)
			res := applyVerifiedFrontierVote(frontierVoteTransitionInput{
				query:         query,
				alpha:         int(cur.EffectiveAlpha),
				roundStarted:  roundStarted,
				dispatched:    dispatched,
				sampleWeights: sampleWeights,
				responses:     responses,
				vote:          vote,
			})
			if !res.accepted {
				t.Fatalf("step %d: production rejected valid weighted vote from %s", i, pid)
			}
			responses = res.responses
			decision = res.decision
			targetID = res.targetID
			conflictTotal = res.conflictTotal

			                                                            
			if gotPhase := formalDecisionToModelPhase(decision); gotPhase != cur.Phase {
				t.Fatalf("step %d: decision phase=%d want=%d (conflict=%d)", i, gotPhase, cur.Phase, conflictTotal)
			}
			if conflictTotal != int(cur.ConflictWeight) {
				t.Fatalf("step %d: conflictTotal=%d want=%d", i, conflictTotal, cur.ConflictWeight)
			}
			gotRespWeight := 0
			for p := range responses {
				gotRespWeight += frontierPeerWeight(sampleWeights, p)
			}
			if gotRespWeight != int(cur.RespondedWeightTotal) {
				t.Fatalf("step %d: respondedWeightTotal=%d want=%d", i, gotRespWeight, cur.RespondedWeightTotal)
			}
			wantTarget := ""
			if cur.SelectedTarget == 1 {
				wantTarget = "block-a"
			} else if cur.SelectedTarget == 2 {
				wantTarget = "block-b"
			}
			if targetID != wantTarget {
				t.Fatalf("step %d: targetID=%q want=%q", i, targetID, wantTarget)
			}

			if decision == frontierVoteQuorum || decision == frontierVoteNoQuorum {
				round := &frontierRound{
					query:         query,
					k:             int(cur.EffectiveK),
					alpha:         int(cur.EffectiveAlpha),
					sampleWeights: sampleWeights,
					responses:     responses,
				}
				gotTrusted, ok := frontierTrustedAcceptedHeight(round, int(cur.EffectiveAlpha))
				if cur.TrustedHeight == 0 {
					if ok || gotTrusted != 0 {
						t.Fatalf("step %d: trustedHeight=(%d,%v) want=(0,false)", i, gotTrusted, ok)
					}
				} else if !ok || int64(gotTrusted) != cur.TrustedHeight {
					t.Fatalf("step %d: trustedHeight=(%d,%v) want=(%d,true)", i, gotTrusted, ok, cur.TrustedHeight)
				}
				if decision == frontierVoteNoQuorum {
					gotLower, lowerOK := frontierLowerTarget(round, int(cur.EffectiveAlpha))
					if cur.LoweredTarget == 0 {
						if lowerOK || gotLower != 0 {
							t.Fatalf("step %d: loweredTarget=(%d,%v) want=(0,false)", i, gotLower, lowerOK)
						}
					} else if !lowerOK || int64(gotLower) != cur.LoweredTarget {
						t.Fatalf("step %d: loweredTarget=(%d,%v) want=(%d,true)", i, gotLower, lowerOK, cur.LoweredTarget)
					}
				}
			}
		}

		prev = cur
	}
}

func buildWeightedTestLivenessTracker(t *testing.T, anchorHeight uint64, members []struct {
	addr   string
	weight uint64
}) *liveness.Tracker {
	t.Helper()
	cfg := liveness.DefaultConfig()
	tracker := liveness.NewTracker(cfg)
	for _, m := range members {
		stake := m.weight * protocol.MinMinerStakeRaw
		if _, err := tracker.RegisterMinerAtHeight(nil, m.addr, stake, 0); err != nil {
			t.Fatalf("register miner %s: %v", m.addr, err)
		}
	}
	if anchorHeight > 0 {
		tracker.ProcessBlock(nil, anchorHeight, nil, nil)
	}
	return tracker
}

func verifyExecFrontierAbortsWhenHonestBanned(t *testing.T, k, alpha int) {
	t.Helper()
	members := []struct {
		addr   string
		weight uint64
	}{
		{addr: "self", weight: 1},
		{addr: "h1", weight: 10},
		{addr: "h2", weight: 10},
		{addr: "h3", weight: 10},
		{addr: "m1", weight: 1},
		{addr: "m2", weight: 1},
	}
	const anchorHeight uint64 = 10
	tracker := buildWeightedTestLivenessTracker(t, anchorHeight, members)
	store := newFrontierCoreTestStore("anchor-10", anchorHeight)
	transport := &frontierCoreTestTransport{
		peers: []types.NodeID{"h1", "h2", "h3", "m1", "m2"},
	}
	sm := newFrontierCoreSyncManager(store, transport, k, alpha)
	sm.nodeID = "self"
	sm.livenessTracker = tracker

	                                                                     
	for _, honest := range []types.NodeID{"h1", "h2", "h3"} {
		for n := 0; n < 10 && !sm.isPeerBanned(honest); n++ {
			sm.recordPeerFailure(honest, "eclipse-induced-ban")
		}
		if !sm.isPeerBanned(honest) {
			t.Fatalf("failed to ban %s", honest)
		}
	}

	                                                                                    
	                                                                                    
	                                                                                         
	                                           
	aborted := 0
	for roundIdx := 0; roundIdx < 30; roundIdx++ {
		transport.mu.Lock()
		transport.queryPeers = nil
		transport.mu.Unlock()

		session := &SyncSession{
			ID:                 uint64(roundIdx + 1),
			Stage:              SyncStageFrontier,
			TargetHeight:       14,
			PeerAcceptedHeight: 14,
		}
		sm.Mu.Lock()
		sm.activeSession = session
		sm.frontierRound = nil
		sm.Mu.Unlock()

		syncErr := sm.execFrontierStage(session)
		transport.mu.Lock()
		sentPeers := append([]types.NodeID(nil), transport.queryPeers...)
		transport.mu.Unlock()
		for _, sent := range sentPeers {
			if sm.isPeerBanned(sent) {
				t.Fatalf("round %d: dispatched query to banned peer %s", roundIdx, sent)
			}
		}
		if syncErr != nil {
			aborted++
			sm.Mu.RLock()
			activeRound := sm.frontierRound
			sm.Mu.RUnlock()
			if activeRound != nil {
				t.Fatalf("round %d: failed execFrontierStage leaked non-nil frontierRound", roundIdx)
			}
		}
	}
	                                                                                                    
	                                                                                
	if aborted < 25 {
		t.Fatalf("anti-eclipse ban resistance violated: only %d/30 rounds aborted (banned honest peers may have been dropped from sampling denominator)", aborted)
	}
}

                                                                                 
                                                                                
                                                                    
func TestFormalConsensusHardeningFrontierAntiEclipseBanResampling(t *testing.T) {
	                                                        
	verifyExecFrontierAbortsWhenHonestBanned(t, 15, 12)

	                                                                                    
	                                                                               
	                                                                                     
	                                                                     
	store := newFrontierCoreTestStore("anchor-10", 10)
	transport := &frontierCoreTestTransport{
		peers: []types.NodeID{"h1", "h2", "m1", "m2", "m3", "m4"},
	}
	sm := newFrontierCoreSyncManager(store, transport, 4, 3)
	sm.nodeID = "self"
	for _, honest := range []types.NodeID{"h1", "h2"} {
		for n := 0; n < 10 && !sm.isPeerBanned(honest); n++ {
			sm.recordPeerFailure(honest, "ban")
		}
	}
	session := &SyncSession{ID: 100, Stage: SyncStageFrontier, TargetHeight: 14, PeerAcceptedHeight: 14}
	sm.Mu.Lock()
	sm.activeSession = session
	sm.Mu.Unlock()
	if err := sm.execFrontierStage(session); err == nil {
		t.Fatal("fallback execFrontierStage proceeded despite canonical K=4 sample having dispatchedWeight=2 < Alpha=3 (banned peers may have been pre-filtered)")
	}
}

                                                                           
                                                                                                
                                                                                
func TestFormalConsensusHardeningFrontierWeightedConflictAndLowering(t *testing.T) {
	query := AcceptedFrontierQuery{
		Requester:     "self",
		Nonce:         []byte("nonce-conflict-lowering-00000001"),
		AnchorHeight:  10,
		AnchorBlockID: "anchor-10",
		TargetHeight:  14,
	}

	                                                                                      
	                                                           
	weights := map[types.NodeID]int{"h1": 4, "h2": 1}
	dispatched := map[types.NodeID]struct{}{"h1": {}, "h2": {}}
	r1 := applyVerifiedFrontierVote(frontierVoteTransitionInput{
		query:         query,
		alpha:         4,
		roundStarted:  true,
		dispatched:    dispatched,
		sampleWeights: weights,
		responses:     nil,
		vote: AcceptedFrontierVote{
			Peer: "h2", Status: AcceptedFrontierStatusOK,
			AcceptedHeight: 14, ObservedAnchorID: "anchor-10", TargetHeight: 14, TargetBlockID: "block-a",
		},
	})
	if !r1.accepted || r1.decision != frontierVotePending {
		t.Fatalf("step1 unexpected result: %+v", r1)
	}
	r2 := applyVerifiedFrontierVote(frontierVoteTransitionInput{
		query:         query,
		alpha:         4,
		roundStarted:  true,
		dispatched:    dispatched,
		sampleWeights: weights,
		responses:     r1.responses,
		vote: AcceptedFrontierVote{
			Peer: "h1", Status: AcceptedFrontierStatusAnchorMismatch,
			ObservedAnchorID: "fork-anchor", TargetHeight: 14,
		},
	})
	if !r2.accepted || r2.decision != frontierVoteConflict || r2.conflictTotal != 4 {
		t.Fatalf("weighted single-peer conflict failed: decision=%v conflictTotal=%d want=Conflict/4", r2.decision, r2.conflictTotal)
	}

	                                                                                              
	seeded := map[types.NodeID]AcceptedFrontierVote{
		"h2": {
			Peer: "h2", Status: AcceptedFrontierStatusOK,
			AcceptedHeight: 14, ObservedAnchorID: "anchor-10", TargetHeight: 14, TargetBlockID: "block-a",
		},
	}
	rTie := applyVerifiedFrontierVote(frontierVoteTransitionInput{
		query:         query,
		alpha:         4,
		roundStarted:  true,
		dispatched:    map[types.NodeID]struct{}{"h1": {}, "h2": {}},
		sampleWeights: map[types.NodeID]int{"h1": 4, "h2": 4},
		responses:     seeded,
		vote: AcceptedFrontierVote{
			Peer: "h1", Status: AcceptedFrontierStatusAnchorMismatch,
			ObservedAnchorID: "fork-anchor", TargetHeight: 14,
		},
	})
	if rTie.decision != frontierVoteConflict {
		t.Fatalf("conflict precedence violated when both conflict>=alpha and support>=alpha: got decision=%v", rTie.decision)
	}

	                                                                                     
	dupWeights := map[types.NodeID]int{"h1": 2, "h2": 1, "m1": 2}
	dupDispatched := map[types.NodeID]struct{}{"h1": {}, "h2": {}, "m1": {}}
	m1Vote := AcceptedFrontierVote{
		Peer: "m1", Status: AcceptedFrontierStatusOK,
		AcceptedHeight: 14, ObservedAnchorID: "anchor-10", TargetHeight: 14, TargetBlockID: "block-a",
	}
	d1 := applyVerifiedFrontierVote(frontierVoteTransitionInput{
		query: query, alpha: 4, roundStarted: true, dispatched: dupDispatched, sampleWeights: dupWeights, vote: m1Vote,
	})
	if !d1.accepted || d1.decision != frontierVotePending {
		t.Fatalf("first M1 vote unexpected: %+v", d1)
	}
	d2 := applyVerifiedFrontierVote(frontierVoteTransitionInput{
		query: query, alpha: 4, roundStarted: true, dispatched: dupDispatched, sampleWeights: dupWeights, responses: d1.responses, vote: m1Vote,
	})
	if d2.accepted || d2.decision != frontierVotePending {
		t.Fatalf("duplicate M1 vote must be rejected without reaching quorum: %+v", d2)
	}

	                                       
	                                                                    
	                                                                                        
	round := &frontierRound{
		query:         query,
		k:             5,
		alpha:         4,
		sampleWeights: map[types.NodeID]int{"h1": 3, "h2": 1, "m1": 1},
		responses: map[types.NodeID]AcceptedFrontierVote{
			"m1": {Peer: "m1", Status: AcceptedFrontierStatusOK, AcceptedHeight: 14, ObservedAnchorID: "anchor-10", TargetHeight: 14, TargetBlockID: "block-a"},
			"h1": {Peer: "h1", Status: AcceptedFrontierStatusBelowTarget, AcceptedHeight: 13, ObservedAnchorID: "anchor-10", TargetHeight: 14},
			"h2": {Peer: "h2", Status: AcceptedFrontierStatusBelowTarget, AcceptedHeight: 11, ObservedAnchorID: "anchor-10", TargetHeight: 14},
		},
	}
	hStar, ok := frontierTrustedAcceptedHeight(round, 4)
	if !ok || hStar != 13 {
		t.Fatalf("frontierTrustedAcceptedHeight=(%d,%v) want=(13,true)", hStar, ok)
	}
	lower, lowerOK := frontierLowerTarget(round, 4)
	if !lowerOK || lower != 13 {
		t.Fatalf("frontierLowerTarget=(%d,%v) want=(13,true)", lower, lowerOK)
	}
}

                                                                      
                                                                                  
                               
func TestFormalConsensusHardeningFrontierWeightedSamplingBounds(t *testing.T) {
	snap := &interfaces.ConsensusVoterSnapshot{
		Height:      10,
		ActiveCount: 4,
		Members: []interfaces.WeightedConsensusVoter{
			{Address: "h1", Weight: 10},
			{Address: "h2", Weight: 8},
			{Address: "m1", Weight: 1},
			{Address: "self", Weight: 1},
		},
		PrefixSums:  []uint64{10, 18, 19, 20},
		TotalWeight: 20,
	}
	for i := 0; i < 50; i++ {
		seed := []byte{byte(i), 0xaa, 0x55, 0x01}
		samples := BuildWeightedReplacementSample(snap, "self", 15, seed)
		sum := 0
		for _, s := range samples {
			if s.Value == "self" {
				t.Fatalf("iter %d: sampled self", i)
			}
			if s.Weight <= 0 {
				t.Fatalf("iter %d: non-positive slot weight %d", i, s.Weight)
			}
			sum += s.Weight
		}
		if sum != 15 {
			t.Fatalf("iter %d: slot weight sum=%d want=15", i, sum)
		}
		if len(samples) > 3 {
			t.Fatalf("iter %d: distinct sampled=%d > remote population 3", i, len(samples))
		}
	}
}
