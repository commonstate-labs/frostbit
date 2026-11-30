package consensus

import (
	"encoding/binary"
	"fmt"
	"os"
	"testing"
	"time"

	"dex/formal/itftrace"
	"dex/logs"
	"dex/types"
)

type formalSmallNetPollModelState struct {
	Profile                 int64
	ExactWeighted           bool
	Weights                 map[int64]int64
	TotalWeight             int64
	SelfWeight              int64
	AlphaP                  int64
	AlphaC                  int64
	CandidateCount          int64
	NetworkActive           int64
	TotalOutstanding        int64
	Preference              int64
	ConfidencePreference    int64
	Confidence              int64
	Strength                map[int64]int64
	Finalized               bool
	FinalCandidate          int64
	RoundCount              int64
	Phase                   int64
	SelfVote                int64
	Responded               map[int64]struct{}
	Replies                 map[int64]int64
	Votes                   map[int64]int64
	RespondedSlots          int64
	RemoteRespondedSlots    int64
	ValidVoteSlots          int64
	ClosedByHard            bool
	ClosedBySoftImpossible  bool
	ClosedByFull            bool
	ClosedByTimeout         bool
	LastBranch              int64
	LastWinner              int64
	LastWinnerVotes         int64
	LastTotalValidVotes     int64
	LastRemoteValidVotes    int64
	LastRemoteWinnerVotes   int64
	LastEffAlphaC           int64
	LastSoftAdvanced        bool
	LastHardAdvanced        bool
	LastTieBreakWinner      int64
	LastHardHadRemoteWinner bool
}

func decodeFormalSmallNetPollState(s itftrace.State) (formalSmallNetPollModelState, error) {
	var out formalSmallNetPollModelState
	var err error
	if out.Profile, err = s.Int("profile"); err != nil {
		return out, err
	}
	if out.ExactWeighted, err = s.Bool("exactWeighted"); err != nil {
		return out, err
	}
	if out.Weights, err = s.MapIntInt("weights"); err != nil {
		return out, err
	}
	if out.TotalWeight, err = s.Int("totalWeight"); err != nil {
		return out, err
	}
	if out.SelfWeight, err = s.Int("selfWeight"); err != nil {
		return out, err
	}
	if out.AlphaP, err = s.Int("alphaP"); err != nil {
		return out, err
	}
	if out.AlphaC, err = s.Int("alphaC"); err != nil {
		return out, err
	}
	if out.CandidateCount, err = s.Int("candidateCount"); err != nil {
		return out, err
	}
	if out.NetworkActive, err = s.Int("networkActive"); err != nil {
		return out, err
	}
	if out.TotalOutstanding, err = s.Int("totalOutstanding"); err != nil {
		return out, err
	}
	if out.Preference, err = s.Int("preference"); err != nil {
		return out, err
	}
	if out.ConfidencePreference, err = s.Int("confidencePreference"); err != nil {
		return out, err
	}
	if out.Confidence, err = s.Int("confidence"); err != nil {
		return out, err
	}
	if out.Strength, err = s.MapIntInt("strength"); err != nil {
		return out, err
	}
	if out.Finalized, err = s.Bool("finalized"); err != nil {
		return out, err
	}
	if out.FinalCandidate, err = s.Int("finalCandidate"); err != nil {
		return out, err
	}
	if out.RoundCount, err = s.Int("roundCount"); err != nil {
		return out, err
	}
	if out.Phase, err = s.Int("phase"); err != nil {
		return out, err
	}
	if out.SelfVote, err = s.Int("selfVote"); err != nil {
		return out, err
	}
	if out.Responded, err = s.SetInts("responded"); err != nil {
		return out, err
	}
	if out.Replies, err = s.MapIntInt("replies"); err != nil {
		return out, err
	}
	if out.Votes, err = s.MapIntInt("votes"); err != nil {
		return out, err
	}
	if out.RespondedSlots, err = s.Int("respondedSlots"); err != nil {
		return out, err
	}
	if out.RemoteRespondedSlots, err = s.Int("remoteRespondedSlots"); err != nil {
		return out, err
	}
	if out.ValidVoteSlots, err = s.Int("validVoteSlots"); err != nil {
		return out, err
	}
	if out.ClosedByHard, err = s.Bool("closedByHard"); err != nil {
		return out, err
	}
	if out.ClosedBySoftImpossible, err = s.Bool("closedBySoftImpossible"); err != nil {
		return out, err
	}
	if out.ClosedByFull, err = s.Bool("closedByFull"); err != nil {
		return out, err
	}
	if out.ClosedByTimeout, err = s.Bool("closedByTimeout"); err != nil {
		return out, err
	}
	if out.LastBranch, err = s.Int("lastBranch"); err != nil {
		return out, err
	}
	if out.LastWinner, err = s.Int("lastWinner"); err != nil {
		return out, err
	}
	if out.LastWinnerVotes, err = s.Int("lastWinnerVotes"); err != nil {
		return out, err
	}
	if out.LastTotalValidVotes, err = s.Int("lastTotalValidVotes"); err != nil {
		return out, err
	}
	if out.LastRemoteValidVotes, err = s.Int("lastRemoteValidVotes"); err != nil {
		return out, err
	}
	if out.LastRemoteWinnerVotes, err = s.Int("lastRemoteWinnerVotes"); err != nil {
		return out, err
	}
	if out.LastEffAlphaC, err = s.Int("lastEffAlphaC"); err != nil {
		return out, err
	}
	if out.LastSoftAdvanced, err = s.Bool("lastSoftAdvanced"); err != nil {
		return out, err
	}
	if out.LastHardAdvanced, err = s.Bool("lastHardAdvanced"); err != nil {
		return out, err
	}
	if out.LastTieBreakWinner, err = s.Int("lastTieBreakWinner"); err != nil {
		return out, err
	}
	if out.LastHardHadRemoteWinner, err = s.Bool("lastHardHadRemoteWinner"); err != nil {
		return out, err
	}
	return out, nil
}

func formalSmallNetPeerID(p int64) types.NodeID {
	return types.NodeID(fmt.Sprintf("v%d", p))
}

func formalSmallNetCandID(c int64) string {
	switch c {
	case 1:
		return "block-1-a"
	case 2:
		return "block-1-b"
	case 3:
		return "block-1-c"
	case 4:
		return "block-1-unknown"
	default:
		return ""
	}
}

func findTieBreakSeedForWinner(t *testing.T, filteredVotes map[string]int, wantWinner string) []byte {
	t.Helper()
	var seed [8]byte
	for i := uint64(0); i < 100000; i++ {
		binary.BigEndian.PutUint64(seed[:], i)
		if SelectWeightedSoftTieBreak(filteredVotes, seed[:]) == wantWinner {
			return append([]byte(nil), seed[:]...)
		}
	}
	t.Fatalf("could not find deterministic tie-break seed selecting %q from %v", wantWinner, filteredVotes)
	return nil
}

                                                                                  
                                                                                       
                                                                                  
                                                                                    
func TestFormalSmallNetConsensusPollITF(t *testing.T) {
	cases := []struct {
		name string
		env  string
	}{
		{name: "equal4-tiebreak-then-crash1-hard", env: "DEX_FORMAL_ITF_SMALL_NET_POLL_EQUAL4"},
		{name: "degenerate-w2-soft-tiebreak-then-hard", env: "DEX_FORMAL_ITF_SMALL_NET_POLL_W2"},
		{name: "dominant-whale-disconnect-and-opposing-vote", env: "DEX_FORMAL_ITF_SMALL_NET_POLL_DOMINANT"},
	}
	if os.Getenv(cases[0].env) == "" {
		t.Skip("small-net poll ITF env vars are set by formal/formal_small_net_consensus.ps1")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := os.Getenv(tc.env)
			if path == "" {
				t.Fatalf("missing required ITF env %s", tc.env)
			}
			replayFormalSmallNetPollITF(t, path)
		})
	}
}

func replayFormalSmallNetPollITF(t *testing.T, path string) {
	t.Helper()
	trace, err := itftrace.Load(path)
	if err != nil {
		t.Fatalf("load ITF %s: %v", path, err)
	}
	if len(trace.States) < 3 {
		t.Fatalf("trace %s has too few states: %d", path, len(trace.States))
	}

	decoded := make([]formalSmallNetPollModelState, len(trace.States))
	for i, st := range trace.States {
		decoded[i], err = decodeFormalSmallNetPollState(st)
		if err != nil {
			t.Fatalf("decode state[%d]: %v", i, err)
		}
	}

	s0 := decoded[0]
	baseCfg := ConsensusConfig{
		K:                    15,
		AlphaPreference:      8,
		AlphaConfidence:      12,
		Beta:                 2,                                                         
		QueryTimeout:         time.Hour,
		MaxConcurrentQueries: 8,
	}
	params := ResolveSmallNetworkExactParams(baseCfg, int(s0.TotalWeight))
	if !params.ExactWeighted || params.K != int(s0.TotalWeight) ||
		params.AlphaPreference != int(s0.AlphaP) || params.AlphaConfidence != int(s0.AlphaC) {
		t.Fatalf("ResolveSmallNetworkExactParams(%d) = %+v, want K=%d AP=%d AC=%d ExactWeighted=true",
			s0.TotalWeight, params, s0.TotalWeight, s0.AlphaP, s0.AlphaC)
	}

	                                                    
	remoteWeights := make(map[types.NodeID]int)
	for p, w := range s0.Weights {
		if p != 0 && w > 0 {
			remoteWeights[formalSmallNetPeerID(p)] = int(w)
		}
	}
	knownList := []string{"block-1-a", "block-1-b", "block-1-c"}
	startCandidates := map[string]struct{}{
		"block-1-a": {},
		"block-1-b": {},
		"block-1-c": {},
	}

	                                                                                
	prefState := NewPreferenceState()
	for _, cid := range knownList {
		prefState = AddSnowballCandidate(prefState, cid)
	}
	blocks := []*types.Block{
		{ID: "block-1-a", Header: types.BlockHeader{Height: 1, ParentID: "genesis"}},
		{ID: "block-1-b", Header: types.BlockHeader{Height: 1, ParentID: "genesis"}},
		{ID: "block-1-c", Header: types.BlockHeader{Height: 1, ParentID: "genesis"}},
	}
	engine, _ := newProductionSnowballTestEngine(t, baseCfg, blocks...)
	if got := engine.GetPreference(1); got != "block-1-a" {
		t.Fatalf("initial engine preference = %q, want block-1-a", got)
	}

	var (
		acc      *PollAccumulator[types.NodeID]
		queryKey string
		seqID    uint32
		reqID    uint32 = 100
		seed     []byte
		selfPref string
	)

	                                                                                                             
	                                              
	pickRoundSeed := func(startIdx int) []byte {
		for j := startIdx + 1; j < len(decoded); j++ {
			if decoded[j].Phase == 2 {                 
				if decoded[j].LastBranch == 3 {
					filtered := make(map[string]int)
					for c := int64(1); c <= 3; c++ {
						if v := int(decoded[j].Votes[c]); v > 0 {
							filtered[formalSmallNetCandID(c)] = v
						}
					}
					return findTieBreakSeedForWinner(t, filtered, formalSmallNetCandID(decoded[j].LastTieBreakWinner))
				}
				break
			}
		}
		return []byte("formal-small-net-default-seed")
	}

	prev := s0
	for i := 1; i < len(decoded); i++ {
		cur := decoded[i]

		switch {
		case (prev.Phase == 0 || prev.Phase == 2) && cur.Phase == 1:
			                            
			selfPref = formalSmallNetCandID(cur.SelfVote)
			if selfPref != prefState.Preference || selfPref != engine.GetPreference(1) {
				t.Fatalf("step %d: selfPref mismatch model=%q pure=%q engine=%q",
					i, selfPref, prefState.Preference, engine.GetPreference(1))
			}
			seed = pickRoundSeed(i)
			acc, err = NewPollAccumulatorWithSelf(
				params.K, params.AlphaPreference, params.AlphaConfidence,
				true, remoteWeights, selfPref, int(cur.SelfWeight), startCandidates,
			)
			if err != nil {
				t.Fatalf("step %d: NewPollAccumulatorWithSelf: %v", i, err)
			}
			if acc.Outcome().Closed {
				t.Fatalf("step %d: accumulator closed immediately on self pre-record", i)
			}
			if acc.respondedSlots != int(cur.RespondedSlots) || acc.remoteRespondedSlots != int(cur.RemoteRespondedSlots) ||
				acc.validVoteSlots != int(cur.ValidVoteSlots) {
				t.Fatalf("step %d: init slots mismatch acc=(%d,%d,%d) model=(%d,%d,%d)",
					i, acc.respondedSlots, acc.remoteRespondedSlots, acc.validVoteSlots,
					cur.RespondedSlots, cur.RemoteRespondedSlots, cur.ValidVoteSlots)
			}
			reqID++
			queryKey = engine.RegisterQueryWithSelf(
				formalSmallNetPeerID(0), reqID, selfPref, 1, seqID, []byte("vrf"),
				remoteWeights, params, int(cur.SelfWeight), seed,
			)
			if queryKey == "" {
				t.Fatalf("step %d: RegisterQueryWithSelf rejected valid serial poll", i)
			}
			                                                                                        
			if dupKey := engine.RegisterQueryWithSelf(
				formalSmallNetPeerID(0), reqID+1000, selfPref, 1, seqID+1, []byte("vrf"),
				remoteWeights, params, int(cur.SelfWeight), seed,
			); dupKey != "" {
				t.Fatalf("step %d: RegisterQueryWithSelf allowed 2nd concurrent small-net poll (%s)", i, dupKey)
			}
			netAct, totOut := engine.GetQueryPipelineCounts(1)
			if int64(netAct) != cur.NetworkActive || int64(totOut) != cur.TotalOutstanding {
				t.Fatalf("step %d: pipeline counts=(%d,%d) want=(%d,%d)",
					i, netAct, totOut, cur.NetworkActive, cur.TotalOutstanding)
			}
			seqID++

		case prev.Phase == 1 && cur.Phase == 1 && len(cur.Responded) == len(prev.Responded)+1:
			                           
			var added int64 = -1
			for p := range cur.Responded {
				if _, existed := prev.Responded[p]; !existed {
					added = p
					break
				}
			}
			if added <= 0 {
				t.Fatalf("step %d: failed to find added remote responder", i)
			}
			peerID := formalSmallNetPeerID(added)
			choice := formalSmallNetCandID(cur.Replies[added])
			recRes := acc.Record(peerID, choice)
			if !recRes.Accepted {
				t.Fatalf("step %d: PollAccumulator rejected valid remote chit from %s", i, peerID)
			}
			wantClosed := cur.ClosedByHard || cur.ClosedBySoftImpossible || cur.ClosedByFull
			if recRes.Completed != wantClosed {
				t.Fatalf("step %d: PollAccumulator Completed=%v want=%v (hard=%v softImp=%v full=%v)",
					i, recRes.Completed, wantClosed, cur.ClosedByHard, cur.ClosedBySoftImpossible, cur.ClosedByFull)
			}
			if acc.respondedSlots != int(cur.RespondedSlots) || acc.remoteRespondedSlots != int(cur.RemoteRespondedSlots) ||
				acc.validVoteSlots != int(cur.ValidVoteSlots) {
				t.Fatalf("step %d: slots mismatch acc=(%d,%d,%d) model=(%d,%d,%d)",
					i, acc.respondedSlots, acc.remoteRespondedSlots, acc.validVoteSlots,
					cur.RespondedSlots, cur.RemoteRespondedSlots, cur.ValidVoteSlots)
			}
			engine.SubmitChit(peerID, queryKey, choice, nil)
			if !wantClosed {
				netAct, totOut := engine.GetQueryPipelineCounts(1)
				if int64(netAct) != cur.NetworkActive || int64(totOut) != cur.TotalOutstanding {
					t.Fatalf("step %d: mid-poll pipeline counts=(%d,%d) want=(%d,%d)",
						i, netAct, totOut, cur.NetworkActive, cur.TotalOutstanding)
				}
			}

		case prev.Phase == 1 && cur.Phase == 1 && !prev.ClosedByTimeout && cur.ClosedByTimeout:
			                      
			outcome := acc.Close()
			if !outcome.Closed {
				t.Fatalf("step %d: acc.Close() did not close accumulator", i)
			}
			if !engine.expireQuery(queryKey, nil) {
				t.Fatalf("step %d: engine.expireQuery(%s) returned false", i, queryKey)
			}

		case prev.Phase == 1 && cur.Phase == 2:
			                     
			outcome := acc.Outcome()
			if !outcome.Closed {
				t.Fatalf("step %d: settling an unclosed accumulator", i)
			}
			filtered := make(map[string]int)
			for id, w := range outcome.Votes {
				if _, ok := startCandidates[id]; ok {
					filtered[id] = w
				}
			}
			callVotes, effAlphaC := resolveExactWeightedSettlement(filtered, selfPref, int(cur.SelfWeight), params, seed)
			if effAlphaC != int(cur.LastEffAlphaC) {
				t.Fatalf("step %d: effAlphaC=%d want=%d (branch=%d)", i, effAlphaC, cur.LastEffAlphaC, cur.LastBranch)
			}
			if cur.LastBranch == 4 && len(callVotes) != 0 {
				t.Fatalf("step %d: silent fail branch returned non-empty callVotes=%v", i, callVotes)
			}
			if cur.LastBranch == 3 {
				wantTB := formalSmallNetCandID(cur.LastTieBreakWinner)
				if len(callVotes) != 1 || callVotes[wantTB] != params.AlphaPreference {
					t.Fatalf("step %d: tie-break callVotes=%v want={%s:%d}", i, callVotes, wantTB, params.AlphaPreference)
				}
			}
			nextPref, tr := AdvancePreferenceState(prefState, PreferencePollInput{
				Mode:            PreferenceModeSnowball,
				Candidates:      knownList,
				Votes:           callVotes,
				AlphaPreference: params.AlphaPreference,
				AlphaConfidence: effAlphaC,
			})
			if tr.SoftPoll != cur.LastSoftAdvanced || tr.StrongPoll != cur.LastHardAdvanced {
				t.Fatalf("step %d: Soft/Strong=(%v,%v) want=(%v,%v)",
					i, tr.SoftPoll, tr.StrongPoll, cur.LastSoftAdvanced, cur.LastHardAdvanced)
			}
			if CanFinalizePreferenceState(nextPref, params.Beta) {
				nextPref = FinalizePreferenceState(nextPref)
			}
			prefState = nextPref

			                                                                             
			assertSmallNetDecisionMatches(t, i, "pure", prefState, cur)
			sb := engine.getSnowball(1)
			sb.mu.RLock()
			engState := sb.state.Clone()
			sb.mu.RUnlock()
			assertSmallNetDecisionMatches(t, i, "engine", engState, cur)

			netAct, totOut := engine.GetQueryPipelineCounts(1)
			if int64(netAct) != cur.NetworkActive || int64(totOut) != cur.TotalOutstanding {
				t.Fatalf("step %d: post-settle pipeline=(%d,%d) want=(%d,%d)",
					i, netAct, totOut, cur.NetworkActive, cur.TotalOutstanding)
			}

		case prev.Phase == cur.Phase && prev.RoundCount == cur.RoundCount:
			                  
		default:
			t.Fatalf("step %d: unexpected ITF transition phase %d->%d round %d->%d",
				i, prev.Phase, cur.Phase, prev.RoundCount, cur.RoundCount)
		}
		prev = cur
	}
}

func assertSmallNetDecisionMatches(t *testing.T, step int, label string, got PreferenceState, want formalSmallNetPollModelState) {
	t.Helper()
	if got.Preference != formalSmallNetCandID(want.Preference) {
		t.Fatalf("step %d [%s]: Preference=%q want=%q", step, label, got.Preference, formalSmallNetCandID(want.Preference))
	}
	if got.ConfidencePreference != formalSmallNetCandID(want.ConfidencePreference) {
		t.Fatalf("step %d [%s]: ConfidencePreference=%q want=%q",
			step, label, got.ConfidencePreference, formalSmallNetCandID(want.ConfidencePreference))
	}
	if got.Confidence != int(want.Confidence) {
		t.Fatalf("step %d [%s]: Confidence=%d want=%d", step, label, got.Confidence, want.Confidence)
	}
	if got.Finalized != want.Finalized {
		t.Fatalf("step %d [%s]: Finalized=%v want=%v", step, label, got.Finalized, want.Finalized)
	}
	for c := int64(1); c <= 3; c++ {
		cid := formalSmallNetCandID(c)
		if got.Strength[cid] != int(want.Strength[c]) {
			t.Fatalf("step %d [%s]: Strength[%s]=%d want=%d", step, label, cid, got.Strength[cid], want.Strength[c])
		}
	}
}

                                                                                               
                                                                                              
                                                                                                        
func TestFormalSmallNetConsensusFrontierITF(t *testing.T) {
	cases := []struct {
		name      string
		env       string
		banPeers  []types.NodeID
		failPeers []types.NodeID
	}{
		{
			name:      "small-net-equal4-crash1-viable",
			env:       "DEX_FORMAL_ITF_SMALL_NET_FRONTIER_EQUAL4",
			failPeers: []types.NodeID{"m1"},
		},
		{
			name:     "small-net-equal4-ban2-anti-eclipse-abort",
			env:      "DEX_FORMAL_ITF_SMALL_NET_FRONTIER_BAN",
			banPeers: []types.NodeID{"h1", "h2"},
		},
	}
	if os.Getenv(cases[0].env) == "" {
		t.Skip("small-net frontier ITF env vars are set by formal/formal_small_net_consensus.ps1")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := os.Getenv(tc.env)
			if path == "" {
				t.Fatalf("missing required ITF env %s", tc.env)
			}
			replayFormalSmallNetFrontierITF(t, path, tc.banPeers, tc.failPeers)
		})
	}
}

func replayFormalSmallNetFrontierITF(t *testing.T, path string, banPeers, failPeers []types.NodeID) {
	t.Helper()
	trace, err := itftrace.Load(path)
	if err != nil {
		t.Fatalf("load ITF %s: %v", path, err)
	}
	const anchorHeight uint64 = 10
	members := []struct {
		addr   string
		weight uint64
	}{
		{addr: "self", weight: 10},
		{addr: "h1", weight: 10},
		{addr: "h2", weight: 10},
		{addr: "m1", weight: 10},
	}
	tracker := buildWeightedTestLivenessTracker(t, anchorHeight, members)
	provider := NewConsensusParamsProvider(dynamicParamsTestBase())
	provider.SetLivenessTracker(tracker)

	store := newFrontierCoreTestStore("anchor-10", anchorHeight)
	failMap := make(map[types.NodeID]bool, len(failPeers))
	for _, p := range failPeers {
		failMap[p] = true
	}
	transport := &frontierCoreTestTransport{
		peers:     []types.NodeID{"h1", "h2", "m1"},
		failQuery: failMap,
	}
	sm := newFrontierCoreSyncManager(store, transport, 15, 12)
	sm.nodeID = "self"
	sm.livenessTracker = tracker
	sm.consensusParams = provider
	for _, bp := range banPeers {
		for n := 0; n < 10 && !sm.isPeerBanned(bp); n++ {
			sm.recordPeerFailure(bp, "small-net-itf-ban")
		}
	}

	prev, err := decodeFormalWeightedFrontierState(trace.States[0])
	if err != nil {
		t.Fatalf("decode state[0]: %v", err)
	}
	query := AcceptedFrontierQuery{
		Requester:     "self",
		Nonce:         []byte("formal-small-net-frontier-nonce1"),
		AnchorHeight:  anchorHeight,
		AnchorBlockID: "anchor-10",
		TargetHeight:  14,
	}
	var (
		sampleWeights map[types.NodeID]int
		dispatched    map[types.NodeID]struct{}
		responses     map[types.NodeID]AcceptedFrontierVote
		roundStarted  bool
	)

	for i := 1; i < len(trace.States); i++ {
		cur, err := decodeFormalWeightedFrontierState(trace.States[i])
		if err != nil {
			t.Fatalf("decode state[%d]: %v", i, err)
		}
		if prev.Phase == 0 && cur.Phase != 0 {
			session := &SyncSession{ID: 1, Stage: SyncStageFrontier, TargetHeight: 14, PeerAcceptedHeight: 14}
			sm.Mu.Lock()
			sm.activeSession = session
			sm.frontierRound = nil
			sm.Mu.Unlock()

			syncErr := sm.execFrontierStage(session)
			if cur.Phase == 1 {                 
				if syncErr == nil {
					t.Fatalf("step %d: live execFrontierStage proceeded when model expected PHASE_ABORTED", i)
				}
				roundStarted = false
			} else {
				if syncErr != nil {
					t.Fatalf("step %d: live execFrontierStage aborted unexpectedly: %v", i, syncErr)
				}
				sm.Mu.RLock()
				round := sm.frontierRound
				sm.Mu.RUnlock()
				if round == nil {
					t.Fatalf("step %d: live execFrontierStage left nil frontierRound", i)
				}
				if round.k != int(cur.EffectiveK) || round.alpha != int(cur.EffectiveAlpha) {
					t.Fatalf("step %d: live frontier (K=%d,Alpha=%d) want=(%d,%d)",
						i, round.k, round.alpha, cur.EffectiveK, cur.EffectiveAlpha)
				}
				if len(round.dispatched) != len(cur.Dispatched) {
					t.Fatalf("step %d: live dispatched count=%d want=%d", i, len(round.dispatched), len(cur.Dispatched))
				}
				sampleWeights = round.sampleWeights
				dispatched = round.dispatched
				responses = make(map[types.NodeID]AcceptedFrontierVote)
				roundStarted = true
			}
		} else if len(cur.Responded) == len(prev.Responded)+1 {
			var added int64 = -1
			for p := range cur.Responded {
				if _, existed := prev.Responded[p]; !existed {
					added = p
					break
				}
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
				t.Fatalf("step %d: production rejected valid small-net frontier vote from %s", i, pid)
			}
			responses = res.responses
			if gotPhase := formalDecisionToModelPhase(res.decision); gotPhase != cur.Phase {
				t.Fatalf("step %d: decision phase=%d want=%d", i, gotPhase, cur.Phase)
			}
			if res.conflictTotal != int(cur.ConflictWeight) {
				t.Fatalf("step %d: conflictTotal=%d want=%d", i, res.conflictTotal, cur.ConflictWeight)
			}
		}
		prev = cur
	}
}

                                                                         
                                                                                                     
                                                                              
                                                                                      
func TestFormalSmallNetConsensusTwoTierParamsAndBounds(t *testing.T) {
	base := dynamicParamsTestBase()
	const anchorHeight uint64 = 10

	                                                                        
	for n := 2; n <= SmallNetworkExactMaxVoters; n++ {
		for _, uneven := range []bool{false, true} {
			members := make([]struct {
				addr   string
				weight uint64
			}, n)
			totalW := 0
			for i := 0; i < n; i++ {
				w := uint64(10)
				if uneven {
					if i == 0 {
						w = 10
					} else {
						w = uint64(1 + (i % 5))
					}
				}
				members[i] = struct {
					addr   string
					weight uint64
				}{addr: fmt.Sprintf("v-%02d", i), weight: w}
				totalW += int(w)
			}
			tracker := buildWeightedTestLivenessTracker(t, anchorHeight, members)
			provider := NewConsensusParamsProvider(base)
			provider.SetLivenessTracker(tracker)

			p1, cnt, ok := provider.ParamsForAnchor(anchorHeight)
			if !ok || cnt != n {
				t.Fatalf("N=%d uneven=%v: ParamsForAnchor=(%d,%v) want=(%d,true)", n, uneven, cnt, ok, n)
			}
			p2, snap, ok2 := provider.SnapshotForAnchor(anchorHeight)
			if !ok2 || snap == nil || p1 != p2 {
				t.Fatalf("N=%d uneven=%v: SnapshotForAnchor mismatch p1=%+v p2=%+v ok=%v", n, uneven, p1, p2, ok2)
			}
			wantAP := totalW/2 + 1
			wantAC := (2*totalW)/3 + 1
			if !p2.ExactWeighted || p2.K != totalW || p2.AlphaPreference != wantAP || p2.AlphaConfidence != wantAC || p2.Beta != 15 {
				t.Fatalf("N=%d uneven=%v: got %+v, want ExactWeighted=true K=%d AP=%d AC=%d Beta=15",
					n, uneven, p2, totalW, wantAP, wantAC)
			}
			                                                               
			if 2*p2.AlphaConfidence-totalW <= (totalW-1)/3 {
				t.Fatalf("N=%d W=%d AC=%d violates strict >2/3 quorum intersection", n, totalW, p2.AlphaConfidence)
			}
			                                                                           
			remote, selfW := BuildExactWeightedRemoteSample(snap, "v-00")
			if len(remote) != n-1 || selfW != int(members[0].weight) {
				t.Fatalf("N=%d: remote len=%d selfW=%d want=(%d,%d)", n, len(remote), selfW, n-1, members[0].weight)
			}
			remSum := 0
			for _, s := range remote {
				if s.Value == "v-00" {
					t.Fatalf("N=%d: BuildExactWeightedRemoteSample included self", n)
				}
				remSum += s.Weight
			}
			if remSum != totalW-selfW {
				t.Fatalf("N=%d: remSum=%d want=%d", n, remSum, totalW-selfW)
			}
			                                                      
			fkVal, faVal := ResolveSmallNetworkFrontierParams(remSum)
			if fkVal != remSum || faVal != (2*remSum+2)/3 || faVal <= fkVal/2 || faVal > fkVal {
				t.Fatalf("N=%d: Frontier validator (%d,%d) invalid for W_r=%d", n, fkVal, faVal, remSum)
			}
			if n == 4 && !uneven {
				if fkVal != 30 || faVal != 20 {
					t.Fatalf("Equal-4 Frontier validator=(%d,%d) want=(30,20)", fkVal, faVal)
				}
			}
		}
	}

	                                                                                                      
	for _, n := range []int{20, 21, 50, 100} {
		members := make([]struct {
			addr   string
			weight uint64
		}, n)
		for i := 0; i < n; i++ {
			members[i] = struct {
				addr   string
				weight uint64
			}{addr: fmt.Sprintf("large-%03d", i), weight: 10}
		}
		tracker := buildWeightedTestLivenessTracker(t, anchorHeight, members)
		provider := NewConsensusParamsProvider(base)
		provider.SetLivenessTracker(tracker)

		p1, cnt, ok := provider.ParamsForAnchor(anchorHeight)
		p2, snap, ok2 := provider.SnapshotForAnchor(anchorHeight)
		if !ok || !ok2 || snap == nil || cnt != n || p1 != p2 {
			t.Fatalf("N=%d: provider mismatch ok=(%v,%v) cnt=%d p1=%+v p2=%+v", n, ok, ok2, cnt, p1, p2)
		}
		if p2.ExactWeighted || p2.K != 15 || p2.AlphaPreference != 8 || p2.AlphaConfidence != 12 || p2.Beta != 15 {
			t.Fatalf("N=%d drifted from large-net 15/8/12/15 ExactWeighted=false: got %+v", n, p2)
		}
		                                                                 
		unw := &mutableConsensusSnapshotTracker{height: anchorHeight, count: n}
		pUnwProv := NewConsensusParamsProvider(base)
		pUnwProv.SetLivenessTracker(unw)
		pUnw, cntU, okU := pUnwProv.ParamsForAnchor(anchorHeight)
		if !okU || cntU != n || pUnw.ExactWeighted || pUnw.K != 15 || pUnw.AlphaPreference != 8 || pUnw.AlphaConfidence != 12 {
			t.Fatalf("N=%d unweighted drifted from 15/8/12/15: got %+v", n, pUnw)
		}
	}
}

                                                                                                  
                                                                                                      
func TestFormalSmallNetConsensusAccumulatorAndSettlementGuards(t *testing.T) {
	base := dynamicParamsTestBase()
	startCands := map[string]struct{}{"block-a": {}, "block-b": {}, "block-c": {}}
	candList := []string{"block-a", "block-b", "block-c"}

	                                                                                         
	                                                                                                         
	                                                                                             
	eq4 := ResolveSmallNetworkExactParams(base, 40)
	rem4 := map[types.NodeID]int{"p1": 10, "p2": 10, "p3": 10}
	acc, err := NewPollAccumulatorWithSelf(eq4.K, eq4.AlphaPreference, eq4.AlphaConfidence, true, rem4, "block-a", 10, startCands)
	if err != nil {
		t.Fatalf("NewPollAccumulatorWithSelf equal4: %v", err)
	}
	if r1 := acc.Record("p1", ""); !r1.Accepted || r1.Completed {
		t.Fatalf("p1 abstention unexpected result: %+v", r1)
	}
	if r2 := acc.Record("p2", "block-b"); !r2.Accepted || r2.Completed {
		t.Fatalf("Finding 1 regression: 1-crash split prematurely closed after p2=B before p3 replied: %+v", r2)
	}
	if r3 := acc.Record("p3", "block-c"); !r3.Accepted || !r3.Completed {
		t.Fatalf("p3=C did not complete full equal4 poll: %+v", r3)
	}
	cv, effAC := resolveExactWeightedSettlement(acc.Outcome().Votes, "block-a", 10, eq4, []byte("seed-crash1-3way"))
	if len(cv) != 1 || effAC <= eq4.AlphaPreference {
		t.Fatalf("1-crash 3-way split failed to enter Branch 3 soft tie-break: callVotes=%v effAC=%d", cv, effAC)
	}
	for id, w := range cv {
		if w != eq4.AlphaPreference || (id != "block-a" && id != "block-b" && id != "block-c") {
			t.Fatalf("unexpected Branch 3 tie-break vote {%s:%d}", id, w)
		}
	}

	                                                                                            
	partVotes := map[string]int{"block-a": 20}
	if cvPart, _ := resolveExactWeightedSettlement(partVotes, "block-a", 10, eq4, []byte("seed-part")); len(cvPart) != 0 {
		t.Fatalf("2v2 partition (totalValid=20 < AP=21) wrongly produced votes=%v", cvPart)
	}
	partSplitVotes := map[string]int{"block-a": 10, "block-b": 10}
	if cvPart2, _ := resolveExactWeightedSettlement(partSplitVotes, "block-a", 10, eq4, []byte("seed-part2")); len(cvPart2) != 0 {
		t.Fatalf("1v1+2offline partition (totalValid=20 < AP=21) wrongly triggered tie-break votes=%v", cvPart2)
	}

	                                                                                                       
	whale := ResolveSmallNetworkExactParams(base, 13)
	whaleRem := map[types.NodeID]int{"p1": 1, "p2": 1, "p3": 1}
	wAcc, err := NewPollAccumulatorWithSelf(whale.K, whale.AlphaPreference, whale.AlphaConfidence, true, whaleRem, "block-a", 10, startCands)
	if err != nil {
		t.Fatalf("NewPollAccumulatorWithSelf whale: %v", err)
	}
	if wAcc.Outcome().Closed {
		t.Fatal("whale accumulator closed at init with zero remote responses")
	}
	                                                      
	if rAbs := wAcc.Record("p1", ""); !rAbs.Accepted || rAbs.Completed {
		t.Fatalf("whale abstention wrongly closed poll early: %+v", rAbs)
	}
	                                                                                                            
	outDisc := wAcc.Close()
	cvDisc, effDisc := resolveExactWeightedSettlement(outDisc.Votes, "block-a", 10, whale, []byte("seed-disc"))
	if len(cvDisc) != 0 {
		t.Fatalf("Finding 2 regression: disconnected whale did not route to Silent Fail: callVotes=%v effAC=%d", cvDisc, effDisc)
	}
	                                                                                                       
	wAcc2, err := NewPollAccumulatorWithSelf(whale.K, whale.AlphaPreference, whale.AlphaConfidence, true, whaleRem, "block-a", 10, startCands)
	if err != nil {
		t.Fatalf("NewPollAccumulatorWithSelf whale2: %v", err)
	}
	if rOpp := wAcc2.Record("p1", "block-b"); !rOpp.Accepted || rOpp.Completed {
		t.Fatalf("whale opposing vote p1=B wrongly closed poll early: %+v", rOpp)
	}
	outOpp := wAcc2.Close()
	cvOpp, effOpp := resolveExactWeightedSettlement(outOpp.Votes, "block-a", 10, whale, []byte("seed-opp"))
	if effOpp <= 10 {
		t.Fatalf("Finding 3 regression: whale opposing vote effAlphaC=%d <= winnerVotes=10 (allows unilateral Hard!)", effOpp)
	}
	ps := AddSnowballCandidate(AddSnowballCandidate(NewPreferenceState(), "block-a"), "block-b")
	psAfter, trOpp := AdvancePreferenceState(ps, PreferencePollInput{
		Mode: PreferenceModeSnowball, Candidates: candList, Votes: cvOpp,
		AlphaPreference: whale.AlphaPreference, AlphaConfidence: effOpp,
	})
	if trOpp.StrongPoll || psAfter.Confidence != 0 {
		t.Fatalf("Finding 3 regression: whale opposing vote advanced Hard/Confidence: tr=%+v state=%+v", trOpp, psAfter)
	}
	                                                                                                        
	whaleCfg := base
	whaleCfg.Beta = 2
	whaleCfg.QueryTimeout = time.Hour
	whaleEngine, _ := newProductionSnowballTestEngine(t, whaleCfg,
		&types.Block{ID: "block-a", Header: types.BlockHeader{Height: 1, ParentID: "genesis"}},
		&types.Block{ID: "block-b", Header: types.BlockHeader{Height: 1, ParentID: "genesis"}},
	)
	for r := uint32(0); r < 10; r++ {
		qk := whaleEngine.RegisterQueryWithSelf("self", 1+r, "block-a", 1, r, nil, whaleRem, whale, 10, []byte{byte(r)})
		if qk == "" {
			t.Fatalf("whale round %d registration failed", r)
		}
		if r%2 == 1 {
			whaleEngine.SubmitChit("p1", qk, "block-b", nil)
		}
		whaleEngine.expireQuery(qk, nil)
		st := whaleEngine.GetHeightState(1)
		if st.Confidence != 0 || st.Finalized {
			t.Fatalf("whale self-finalized/built confidence at round %d without remote A endorsement: %+v", r, st)
		}
	}
	                                                                                             
	wAcc3, _ := NewPollAccumulatorWithSelf(whale.K, whale.AlphaPreference, whale.AlphaConfidence, true, whaleRem, "block-a", 10, startCands)
	if rAgree := wAcc3.Record("p1", "block-a"); !rAgree.Accepted || !rAgree.Completed {
		t.Fatalf("whale agreeing remote vote p1=A did not trigger hardWinner early close: %+v", rAgree)
	}
	cvAgree, effAgree := resolveExactWeightedSettlement(wAcc3.Outcome().Votes, "block-a", 10, whale, []byte("seed-agree"))
	if effAgree != whale.AlphaConfidence || cvAgree["block-a"] != 11 {
		t.Fatalf("whale agreeing remote vote did not take Branch 1 Hard: cv=%v effAC=%d", cvAgree, effAgree)
	}

	                                                                               
	                                                                                                             
	for _, tc := range []struct {
		w     int
		votes map[string]int
	}{
		{w: 2, votes: map[string]int{"block-a": 1, "block-b": 1}},
		{w: 4, votes: map[string]int{"block-a": 2, "block-b": 2}},
	} {
		pDeg := ResolveSmallNetworkExactParams(base, tc.w)
		if pDeg.AlphaPreference != pDeg.AlphaConfidence {
			t.Fatalf("W=%d expected degenerate AP==AC, got AP=%d AC=%d", tc.w, pDeg.AlphaPreference, pDeg.AlphaConfidence)
		}
		degState := AddSnowballCandidate(AddSnowballCandidate(NewPreferenceState(), "block-a"), "block-b")
		seenA, seenB := false, false
		for s := 0; s < 64; s++ {
			seed := []byte{byte(tc.w), byte(s), 0x42}
			cvDeg, effDeg := resolveExactWeightedSettlement(tc.votes, "block-a", 1, pDeg, seed)
			if effDeg != pDeg.AlphaPreference+1 {
				t.Fatalf("W=%d seed=%d: effAlphaC=%d want=%d (AP+1)", tc.w, s, effDeg, pDeg.AlphaPreference+1)
			}
			var trDeg PreferenceTransition
			degState, trDeg = AdvancePreferenceState(degState, PreferencePollInput{
				Mode: PreferenceModeSnowball, Candidates: []string{"block-a", "block-b"},
				Votes: cvDeg, AlphaPreference: pDeg.AlphaPreference, AlphaConfidence: effDeg,
			})
			if !trDeg.SoftPoll || trDeg.StrongPoll || degState.Confidence != 0 || CanFinalizePreferenceState(degState, 2) {
				t.Fatalf("W=%d seed=%d: tie-break triggered Hard/Finalized! tr=%+v state=%+v", tc.w, s, trDeg, degState)
			}
			if trDeg.Winner == "block-a" {
				seenA = true
			} else if trDeg.Winner == "block-b" {
				seenB = true
			}
		}
		if !seenA || !seenB {
			t.Fatalf("W=%d: tie-break failed to sample both tied candidates across 64 seeds (seenA=%v seenB=%v)", tc.w, seenA, seenB)
		}
	}
}

                                                                           
                                                                                              
func TestFormalSmallNetConsensusPipelineSerializationAndQueryManager(t *testing.T) {
	base := dynamicParamsTestBase()
	smallParams := ResolveSmallNetworkExactParams(base, 40)
	largeParams := pollParamsFromConfig(base)

	                                       
	if p, o := resolvePerHeightPollLimits(smallParams, 1); p != 1 || o != 1 {
		t.Fatalf("small-net single-candidate limits=(%d,%d) want=(1,1)", p, o)
	}
	if p, o := resolvePerHeightPollLimits(smallParams, 2); p != 1 || o != 1 {
		t.Fatalf("small-net multi-candidate limits=(%d,%d) want=(1,1)", p, o)
	}
	if p, o := resolvePerHeightPollLimits(largeParams, 2); p != 1 || o != 1 {
		t.Fatalf("large-net multi-candidate limits=(%d,%d) want=(1,1)", p, o)
	}
	if p, o := resolvePerHeightPollLimits(largeParams, 1); p != maxPerHeightPollPipeline || o != maxPerHeightPollOutstanding {
		t.Fatalf("large-net single-candidate limits=(%d,%d) want=(%d,%d)", p, o, maxPerHeightPollPipeline, maxPerHeightPollOutstanding)
	}

	                                                                                                                 
	                                                              
	remSmall := map[types.NodeID]int{"p1": 10, "p2": 10, "p3": 10}
	engSmall, _ := newProductionSnowballTestEngine(t, base,
		&types.Block{ID: "block-1-a", Header: types.BlockHeader{Height: 1, ParentID: "genesis"}},
	)
	if k1 := engSmall.RegisterQueryWithSelf("self", 1, "block-1-a", 1, 0, nil, remSmall, smallParams, 10, nil); k1 == "" {
		t.Fatal("small-net 1st poll rejected")
	}
	if k2 := engSmall.RegisterQueryWithSelf("self", 2, "block-1-a", 1, 1, nil, remSmall, smallParams, 10, nil); k2 != "" {
		t.Fatalf("small-net allowed 2nd concurrent poll (%s); expected strict pipeline=1", k2)
	}

	remLarge := make(map[types.NodeID]int, 15)
	for i := 0; i < 15; i++ {
		remLarge[types.NodeID(fmt.Sprintf("peer-%02d", i))] = 1
	}
	engLarge1, _ := newProductionSnowballTestEngine(t, base,
		&types.Block{ID: "block-1-a", Header: types.BlockHeader{Height: 1, ParentID: "genesis"}},
	)
	for i := uint32(0); i < 4; i++ {
		if k := engLarge1.RegisterQueryWithParams("self", 10+i, "block-1-a", 1, i, nil, remLarge, largeParams); k == "" {
			t.Fatalf("large-net single-candidate poll #%d rejected (expected pipeline=4)", i)
		}
	}
	if k5 := engLarge1.RegisterQueryWithParams("self", 15, "block-1-a", 1, 4, nil, remLarge, largeParams); k5 != "" {
		t.Fatalf("large-net single-candidate exceeded pipeline=4 (%s)", k5)
	}

	engLarge2, _ := newProductionSnowballTestEngine(t, base,
		&types.Block{ID: "block-1-a", Header: types.BlockHeader{Height: 1, ParentID: "genesis"}},
		&types.Block{ID: "block-1-b", Header: types.BlockHeader{Height: 1, ParentID: "genesis"}},
	)
	if k1 := engLarge2.RegisterQueryWithParams("self", 20, "block-1-a", 1, 0, nil, remLarge, largeParams); k1 == "" {
		t.Fatal("large-net contended 1st poll rejected")
	}
	if k2 := engLarge2.RegisterQueryWithParams("self", 21, "block-1-a", 1, 1, nil, remLarge, largeParams); k2 != "" {
		t.Fatalf("large-net contended height allowed 2nd concurrent poll (%s); expected strict pipeline=1", k2)
	}

	                                                                                
	                                                                                         
	                                                                       
	members4 := []struct {
		addr   string
		weight uint64
	}{
		{addr: "self", weight: 10},
		{addr: "p1", weight: 10},
		{addr: "p2", weight: 10},
		{addr: "p3", weight: 10},
	}
	tracker := buildWeightedTestLivenessTracker(t, 0, members4)
	provider := NewConsensusParamsProvider(base)
	provider.SetLivenessTracker(tracker)

	engQM, storeQM := newProductionSnowballTestEngine(t, base,
		&types.Block{ID: "block-1-a", Header: types.BlockHeader{Height: 1, ParentID: "genesis"}},
	)
	transport := &frontierCoreTestTransport{peers: []types.NodeID{"p1", "p2", "p3"}}
	qm := NewQueryManager("self", transport, storeQM, engQM, &base, NewEventBus(), logs.NewNodeLogger("qm-formal", 0))
	qm.SetLivenessTracker(tracker)
	qm.consensusParams = provider

	issued1, contended1 := qm.issueQueryIfReadyWithStatus()
	if !issued1 || contended1 {
		t.Fatalf("QueryManager first small-net issue=(%v,%v) want=(true,false)", issued1, contended1)
	}
	                                                                                        
	pollCount := 0
	qm.activePolls.Range(func(_, v any) bool {
		pollCount++
		p := v.(*Poll)
		if len(p.sampleWeights) != 3 {
			t.Fatalf("Equal-4 poll sampled %d peers, want all 3 remote peers", len(p.sampleWeights))
		}
		for _, peer := range []types.NodeID{"p1", "p2", "p3"} {
			if p.sampleWeights[peer] != 10 {
				t.Fatalf("Equal-4 peer %s weight=%d want=10 (replacement monopoly!)", peer, p.sampleWeights[peer])
			}
		}
		return true
	})
	if pollCount != 1 {
		t.Fatalf("expected 1 active poll, got %d", pollCount)
	}
	                                                                      
	issued2, _ := qm.issueQueryIfReadyWithStatus()
	if issued2 {
		t.Fatal("QueryManager issued a 2nd concurrent poll in Equal-4 small-net mode")
	}
}

                                                                                                   
                                                                                                 
func TestFormalSmallNetConsensusFrontierExactAndAntiEclipse(t *testing.T) {
	const anchorHeight uint64 = 10
	base := dynamicParamsTestBase()

	                                                   
	                                                                                             
	                                                                                                 
	                                                                          
	                                                                                                            
	members4 := []struct {
		addr   string
		weight uint64
	}{
		{addr: "self", weight: 10},
		{addr: "h1", weight: 10},
		{addr: "h2", weight: 10},
		{addr: "m1", weight: 10},
	}
	tracker4 := buildWeightedTestLivenessTracker(t, anchorHeight, members4)
	prov4 := NewConsensusParamsProvider(base)
	prov4.SetLivenessTracker(tracker4)

	for iter := 0; iter < 10; iter++ {
		store := newFrontierCoreTestStore("anchor-10", anchorHeight)
		transport := &frontierCoreTestTransport{
			peers:     []types.NodeID{"h1", "h2", "m1"},
			failQuery: map[types.NodeID]bool{"m1": true},                          
		}
		sm := newFrontierCoreSyncManager(store, transport, 15, 12)
		sm.nodeID = "self"
		sm.livenessTracker = tracker4
		sm.consensusParams = prov4
		session := &SyncSession{ID: uint64(iter + 1), Stage: SyncStageFrontier, TargetHeight: 14, PeerAcceptedHeight: 14}
		sm.Mu.Lock()
		sm.activeSession = session
		sm.Mu.Unlock()

		if err := sm.execFrontierStage(session); err != nil {
			t.Fatalf("iter %d: Equal-4 Frontier with 1 crashed peer (m1) wrongly aborted: %v", iter, err)
		}
		sm.Mu.RLock()
		round := sm.frontierRound
		sm.Mu.RUnlock()
		if round.k != 30 || round.alpha != 20 {
			t.Fatalf("iter %d: Equal-4 Frontier (K=%d,Alpha=%d) want=(30,20)", iter, round.k, round.alpha)
		}
		for _, peer := range []types.NodeID{"h1", "h2", "m1"} {
			if round.sampleWeights[peer] != 10 {
				t.Fatalf("iter %d: peer %s exact weight=%d want=10 (must not use replacement sampling!)",
					iter, peer, round.sampleWeights[peer])
			}
		}
		                                                                                        
		rConflict1 := applyVerifiedFrontierVote(frontierVoteTransitionInput{
			query: round.query, alpha: round.alpha, roundStarted: true,
			dispatched: round.dispatched, sampleWeights: round.sampleWeights,
			vote: AcceptedFrontierVote{Peer: "h1", Status: AcceptedFrontierStatusAnchorMismatch, ObservedAnchorID: "bad", TargetHeight: 14},
		})
		if rConflict1.decision != frontierVotePending {
			t.Fatalf("single peer (10 < 20) triggered %v instead of pending", rConflict1.decision)
		}
		rOK1 := applyVerifiedFrontierVote(frontierVoteTransitionInput{
			query: round.query, alpha: round.alpha, roundStarted: true,
			dispatched: round.dispatched, sampleWeights: round.sampleWeights,
			vote: AcceptedFrontierVote{Peer: "h1", Status: AcceptedFrontierStatusOK, AcceptedHeight: 14, ObservedAnchorID: "anchor-10", TargetHeight: 14, TargetBlockID: "block-14"},
		})
		if rOK1.decision != frontierVotePending {
			t.Fatalf("single peer OK (10 < 20) triggered %v instead of pending", rOK1.decision)
		}
		rOK2 := applyVerifiedFrontierVote(frontierVoteTransitionInput{
			query: round.query, alpha: round.alpha, roundStarted: true,
			dispatched: round.dispatched, sampleWeights: round.sampleWeights, responses: rOK1.responses,
			vote: AcceptedFrontierVote{Peer: "h2", Status: AcceptedFrontierStatusOK, AcceptedHeight: 14, ObservedAnchorID: "anchor-10", TargetHeight: 14, TargetBlockID: "block-14"},
		})
		if rOK2.decision != frontierVoteQuorum || rOK2.targetID != "block-14" {
			t.Fatalf("2 of 3 remote peers (20 >= 20) failed to reach Quorum: %+v", rOK2)
		}
	}

	                                                                                          
	{
		store := newFrontierCoreTestStore("anchor-10", anchorHeight)
		transport := &frontierCoreTestTransport{peers: []types.NodeID{"h1", "h2", "m1"}}
		sm := newFrontierCoreSyncManager(store, transport, 15, 12)
		sm.nodeID = "self"
		sm.livenessTracker = tracker4
		sm.consensusParams = prov4
		for _, bp := range []types.NodeID{"h1", "h2"} {
			for n := 0; n < 10 && !sm.isPeerBanned(bp); n++ {
				sm.recordPeerFailure(bp, "eclipse-ban")
			}
		}
		session := &SyncSession{ID: 50, Stage: SyncStageFrontier, TargetHeight: 14, PeerAcceptedHeight: 14}
		sm.Mu.Lock()
		sm.activeSession = session
		sm.Mu.Unlock()
		if err := sm.execFrontierStage(session); err == nil {
			t.Fatal("Equal-4 Frontier with 2 banned remote peers failed to abort (banned peers may have been pre-filtered)")
		}
		transport.mu.Lock()
		for _, sent := range transport.queryPeers {
			if sm.isPeerBanned(sent) {
				t.Fatalf("Equal-4 Frontier dispatched to banned peer %s", sent)
			}
		}
		transport.mu.Unlock()
	}

	                                                                                               
	{
		store := newFrontierCoreTestStore("anchor-10", anchorHeight)
		transport := &frontierCoreTestTransport{
			peers:     []types.NodeID{"self", "h1", "h2", "m1"},
			failQuery: map[types.NodeID]bool{"m1": true},                                           
		}
		sm := newFrontierCoreSyncManager(store, transport, 15, 12)
		sm.nodeID = "observer"
		sm.livenessTracker = tracker4
		sm.consensusParams = prov4
		session := &SyncSession{ID: 60, Stage: SyncStageFrontier, TargetHeight: 14, PeerAcceptedHeight: 14}
		sm.Mu.Lock()
		sm.activeSession = session
		sm.Mu.Unlock()
		if err := sm.execFrontierStage(session); err != nil {
			t.Fatalf("Equal-4 observer Frontier with 1 crashed validator aborted: %v", err)
		}
		sm.Mu.RLock()
		round := sm.frontierRound
		sm.Mu.RUnlock()
		if round.k != 40 || round.alpha != 27 {
			t.Fatalf("Equal-4 observer Frontier=(%d,%d) want=(40,27)", round.k, round.alpha)
		}
	}

	                                                                                         
	{
		unwTracker := &mutableConsensusSnapshotTracker{height: anchorHeight, count: 4}
		provUnw := NewConsensusParamsProvider(base)
		provUnw.SetLivenessTracker(unwTracker)
		store := newFrontierCoreTestStore("anchor-10", anchorHeight)
		transport := &frontierCoreTestTransport{
			peers:     []types.NodeID{"h1", "h2", "m1"},
			failQuery: map[types.NodeID]bool{"m1": true},
		}
		sm := newFrontierCoreSyncManager(store, transport, 15, 12)
		sm.nodeID = "self"
		sm.consensusParams = provUnw
		session := &SyncSession{ID: 70, Stage: SyncStageFrontier, TargetHeight: 14, PeerAcceptedHeight: 14}
		sm.Mu.Lock()
		sm.activeSession = session
		sm.Mu.Unlock()
		if err := sm.execFrontierStage(session); err != nil {
			t.Fatalf("unweighted small-net N=4 Frontier with 1 crash aborted: %v", err)
		}
		sm.Mu.RLock()
		round := sm.frontierRound
		sm.Mu.RUnlock()
		if round.k != 3 || round.alpha != 2 {
			t.Fatalf("unweighted small-net N=4 Frontier=(%d,%d) want=(3,2)", round.k, round.alpha)
		}
	}

	                                                                   
	{
		members20 := make([]struct {
			addr   string
			weight uint64
		}, 20)
		peers19 := make([]types.NodeID, 0, 19)
		for i := 0; i < 20; i++ {
			addr := fmt.Sprintf("n20-%02d", i)
			if i == 0 {
				addr = "self"
			} else {
				peers19 = append(peers19, types.NodeID(addr))
			}
			members20[i] = struct {
				addr   string
				weight uint64
			}{addr: addr, weight: 10}
		}
		tracker20 := buildWeightedTestLivenessTracker(t, anchorHeight, members20)
		prov20 := NewConsensusParamsProvider(base)
		prov20.SetLivenessTracker(tracker20)
		store := newFrontierCoreTestStore("anchor-10", anchorHeight)
		transport := &frontierCoreTestTransport{peers: peers19}
		sm := newFrontierCoreSyncManager(store, transport, 15, 12)
		sm.nodeID = "self"
		sm.livenessTracker = tracker20
		sm.consensusParams = prov20
		session := &SyncSession{ID: 80, Stage: SyncStageFrontier, TargetHeight: 14, PeerAcceptedHeight: 14}
		sm.Mu.Lock()
		sm.activeSession = session
		sm.Mu.Unlock()
		if err := sm.execFrontierStage(session); err != nil {
			t.Fatalf("large-net N=20 Frontier failed: %v", err)
		}
		sm.Mu.RLock()
		round := sm.frontierRound
		sm.Mu.RUnlock()
		if round.k != 15 || round.alpha != 12 {
			t.Fatalf("large-net N=20 Frontier=(%d,%d) want=(15,12)", round.k, round.alpha)
		}
	}
}
