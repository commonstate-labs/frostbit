package consensus

import (
	"crypto/sha256"
	"dex/interfaces"
	"dex/liveness"
	"dex/logs"
	"dex/protocol"
	"dex/types"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"
)

func crossAtlanticLatency(nodes, early int, partitioned bool) func(from, to int, r *rand.Rand) (time.Duration, bool) {
	return func(from, to int, r *rand.Rand) (time.Duration, bool) {
		sameA := from < early && to < early
		sameB := from >= early && to >= early
		if sameA {
			return 500*time.Microsecond + time.Duration(r.Int63n(int64(time.Millisecond))), true
		}
		if sameB {
			return 10*time.Millisecond + time.Duration(r.Int63n(int64(4*time.Millisecond))), true
		}
		if partitioned {
			return 0, false
		}
		                                                       
		return 70*time.Millisecond + time.Duration(r.Int63n(int64(16*time.Millisecond))), true
	}
}

func makeWeightedSnapshotForTest(height uint64, weights map[string]uint64) *interfaces.ConsensusVoterSnapshot {
	members := make([]interfaces.WeightedConsensusVoter, 0, len(weights))
	for addr, w := range weights {
		members = append(members, interfaces.WeightedConsensusVoter{Address: addr, Weight: w})
	}
	for i := 0; i < len(members); i++ {
		for j := i + 1; j < len(members); j++ {
			if members[j].Address < members[i].Address {
				members[i], members[j] = members[j], members[i]
			}
		}
	}
	prefix := make([]uint64, len(members))
	var total uint64
	for i, m := range members {
		total += m.Weight
		prefix[i] = total
	}
	return &interfaces.ConsensusVoterSnapshot{
		Height:      height,
		ActiveCount: len(members),
		TotalWeight: total,
		Members:     members,
		PrefixSums:  prefix,
	}
}

func TestSmallNetExactParamsAndPipelineLimits(t *testing.T) {
	base := dynamicParamsTestBase()
	for w := 2; w <= SmallNetworkExactMaxVoters*int(protocol.MaxConsensusWeight); w++ {
		p := ResolveSmallNetworkExactParams(base, w)
		if !p.ExactWeighted || p.K != w || p.Beta != base.Beta {
			t.Fatalf("W=%d unexpected params: %+v", w, p)
		}
		if p.AlphaPreference != w/2+1 || p.AlphaConfidence != (2*w)/3+1 {
			t.Fatalf("W=%d thresholds=%d/%d want %d/%d", w, p.AlphaPreference, p.AlphaConfidence, w/2+1, (2*w)/3+1)
		}
		if p.AlphaPreference <= w/2 || p.AlphaConfidence > w || 3*p.AlphaConfidence <= 2*w {
			t.Fatalf("W=%d BFT bounds violated: %+v", w, p)
		}
		                                                  
		if 2*p.AlphaConfidence-w <= (w-1)/3 {
			t.Fatalf("W=%d quorum intersection violated: AC=%d", w, p.AlphaConfidence)
		}
	}
	for wr := 1; wr <= 190; wr++ {
		fk, fa := ResolveSmallNetworkFrontierParams(wr)
		if fk != wr || fa <= fk/2 || fa > fk || 3*fa < 2*fk || 3*(fa-1) >= 2*fk {
			t.Fatalf("W_r=%d invalid frontier params (%d, %d)", wr, fk, fa)
		}
	}
	if p, o := resolvePerHeightPollLimits(ConsensusPollParams{ExactWeighted: true}, 1); p != 1 || o != 1 {
		t.Fatalf("exact weighted single candidate = (%d,%d), want (1,1)", p, o)
	}
	if p, o := resolvePerHeightPollLimits(ConsensusPollParams{ExactWeighted: false}, 1); p != maxPerHeightPollPipeline || o != maxPerHeightPollOutstanding {
		t.Fatalf("large net single candidate = (%d,%d), want (%d,%d)", p, o, maxPerHeightPollPipeline, maxPerHeightPollOutstanding)
	}
	if p, o := resolvePerHeightPollLimits(ConsensusPollParams{ExactWeighted: false}, 2); p != 1 || o != 1 {
		t.Fatalf("large net contention = (%d,%d), want (1,1)", p, o)
	}
}

func TestBuildExactWeightedRemoteSampleAndTieBreak(t *testing.T) {
	snap := makeWeightedSnapshotForTest(10, map[string]uint64{
		"n0": 10, "n1": 4, "n2": 3, "n3": 3,
	})
	remote, selfW := BuildExactWeightedRemoteSample(snap, "n0")
	if selfW != 10 || len(remote) != 3 {
		t.Fatalf("selfW=%d remote=%+v, want selfW=10 len=3", selfW, remote)
	}
	sumRemote := 0
	for _, s := range remote {
		if s.Value == "n0" {
			t.Fatal("excludeSelf included in remote sample")
		}
		sumRemote += s.Weight
	}
	if sumRemote != 10 {
		t.Fatalf("sumRemote=%d, want 10", sumRemote)
	}
	                                                              
	obsRemote, obsSelfW := BuildExactWeightedRemoteSample(snap, "observer")
	if obsSelfW != 0 || len(obsRemote) != 4 {
		t.Fatalf("observer selfW=%d len=%d, want 0/4", obsSelfW, len(obsRemote))
	}

	                                                                     
	votes := map[string]int{"A": 20, "B": 10, "C": 10}
	counts := map[string]int{}
	const draws = 4000
	var buf [8]byte
	for i := uint64(0); i < draws; i++ {
		binary.BigEndian.PutUint64(buf[:], i)
		seed := sha256.Sum256(buf[:])
		got := SelectWeightedSoftTieBreak(votes, seed[:])
		if got != SelectWeightedSoftTieBreak(map[string]int{"C": 10, "A": 20, "B": 10}, seed[:]) {
			t.Fatal("tie-break depended on map construction order")
		}
		counts[got]++
	}
	chiSq := math.Pow(float64(counts["A"])-2000, 2)/2000 +
		math.Pow(float64(counts["B"])-1000, 2)/1000 +
		math.Pow(float64(counts["C"])-1000, 2)/1000
	if chiSq > 20.0 {
		t.Fatalf("weighted tie-break distribution skewed: counts=%v chiSq=%.2f", counts, chiSq)
	}
}

func TestPollAccumulatorWithSelfGuards(t *testing.T) {
	cands := map[string]struct{}{"A": {}, "B": {}, "C": {}}

	t.Run("crash-1 three-way split stays open for Branch 3 tie-break", func(t *testing.T) {
		acc, err := NewPollAccumulatorWithSelf(40, 21, 27, true,
			map[string]int{"p1": 10, "p2": 10, "p3": 10}, "A", 10, cands)
		if err != nil {
			t.Fatalf("NewPollAccumulatorWithSelf: %v", err)
		}
		if res := acc.Record("p1", ""); !res.Accepted || res.Completed {
			t.Fatalf("p1 abstain should keep poll open: %+v", res)
		}
		                                                                                                            
		if res := acc.Record("p2", "B"); !res.Accepted || res.Completed {
			t.Fatalf("p2 vote B prematurely closed 1-crash split poll: %+v", res)
		}
		if res := acc.Record("p3", "C"); !res.Accepted || !res.Completed {
			t.Fatalf("p3 final vote should complete poll: %+v", res)
		}
		out := acc.Outcome()
		if out.Votes["A"] != 10 || out.Votes["B"] != 10 || out.Votes["C"] != 10 {
			t.Fatalf("unexpected final split votes: %+v", out.Votes)
		}
	})

	t.Run("2v2 partition closes early once validVoteSlots+remaining < alphaP", func(t *testing.T) {
		acc, err := NewPollAccumulatorWithSelf(40, 21, 27, true,
			map[string]int{"p1": 10, "p2": 10, "p3": 10}, "A", 10, cands)
		if err != nil {
			t.Fatal(err)
		}
		if res := acc.Record("p2", ""); res.Completed {
			t.Fatalf("one abstain must not close: %+v", res)
		}
		                                                           
		if res := acc.Record("p3", ""); !res.Completed {
			t.Fatalf("two abstains (2v2 partition) should close early: %+v", res)
		}
	})

	t.Run("whale selfWeight >= alphaC never closes on init or opposing remote vote", func(t *testing.T) {
		acc, err := NewPollAccumulatorWithSelf(13, 7, 9, true,
			map[string]int{"p1": 1, "p2": 1, "p3": 1}, "A", 10, cands)
		if err != nil {
			t.Fatal(err)
		}
		if acc.Outcome().Closed {
			t.Fatal("whale accumulator closed at init")
		}
		                                                                   
		if res := acc.Record("p1", "B"); !res.Accepted || res.Completed {
			t.Fatalf("opposing remote vote triggered early close: %+v", res)
		}
		                                                                                  
		if res := acc.Record("p2", "A"); !res.Accepted || !res.Completed {
			t.Fatalf("endorsing remote vote did not complete hardWinner: %+v", res)
		}
	})
}

func TestSnowmanEngineExactWeightedSettlementAndPipeline(t *testing.T) {
	newEngine := func(blocks ...*types.Block) *SnowmanEngine {
		store := NewMemoryBlockStore()
		for _, b := range blocks {
			if _, err := store.Add(b); err != nil {
				t.Fatalf("add block %s: %v", b.ID, err)
			}
		}
		cfg := dynamicParamsTestBase()
		return NewSnowmanEngine("self", store, &cfg, NewEventBus(), logs.NewNodeLogger("small-net-engine", 0)).(*SnowmanEngine)
	}
	blkA := &types.Block{ID: "block-1-a-w0-aaaa", Header: types.BlockHeader{Height: 1, ParentID: "genesis", Proposer: "a"}}
	blkB := &types.Block{ID: "block-1-b-w0-bbbb", Header: types.BlockHeader{Height: 1, ParentID: "genesis", Proposer: "b"}}

	t.Run("Guard 0 disconnected whale silent fail & Branch 2 opposing downgrade", func(t *testing.T) {
		e := newEngine(blkA, blkB)
		whale := ResolveSmallNetworkExactParams(dynamicParamsTestBase(), 13)          
		                                                                                          
		q0 := e.RegisterQueryWithSelf("self", 1, blkA.ID, 1, 0, nil, map[types.NodeID]int{"p1": 1, "p2": 1, "p3": 1}, whale, 10, []byte("seed0"))
		if q0 == "" {
			t.Fatal("register q0 failed")
		}
		                                                                     
		if dup := e.RegisterQueryWithSelf("self", 2, blkA.ID, 1, 1, nil, map[types.NodeID]int{"p1": 1, "p2": 1, "p3": 1}, whale, 10, []byte("seed1")); dup != "" {
			t.Fatalf("exact weighted mode allowed concurrent poll: %s", dup)
		}
		e.SubmitChit("p1", q0, "", nil)
		e.SubmitChit("p2", q0, "", nil)
		e.SubmitChit("p3", q0, "", nil)
		st := e.GetHeightState(1)
		if st.Confidence != 0 || e.getSnowball(1).state.Strength[blkA.ID] != 0 {
			t.Fatalf("disconnected whale advanced state: conf=%d str=%v", st.Confidence, e.getSnowball(1).state.Strength)
		}

		                                                                                                                      
		q1 := e.RegisterQueryWithSelf("self", 3, blkA.ID, 1, 1, nil, map[types.NodeID]int{"p1": 1, "p2": 1, "p3": 1}, whale, 10, []byte("seed1"))
		e.SubmitChit("p1", q1, blkB.ID, nil)
		e.SubmitChit("p2", q1, "", nil)
		e.SubmitChit("p3", q1, "", nil)
		st = e.GetHeightState(1)
		if st.Confidence != 0 || st.Finalized || e.getSnowball(1).state.Strength[blkA.ID] != 1 {
			t.Fatalf("opposing remote vote should downgrade to Soft-Only: conf=%d fin=%v str=%v",
				st.Confidence, st.Finalized, e.getSnowball(1).state.Strength)
		}

		                                                                                             
		q2 := e.RegisterQueryWithSelf("self", 4, blkA.ID, 1, 2, nil, map[types.NodeID]int{"p1": 1, "p2": 1, "p3": 1}, whale, 10, []byte("seed2"))
		e.SubmitChit("p1", q2, blkA.ID, nil)
		st = e.GetHeightState(1)
		if st.Confidence != 1 {
			t.Fatalf("endorsed whale failed to advance Hard confidence: conf=%d", st.Confidence)
		}
	})

	t.Run("Degenerate W=2 tie-break is strictly Soft-Only and never finalizes", func(t *testing.T) {
		e := newEngine(blkA, blkB)
		p := ResolveSmallNetworkExactParams(dynamicParamsTestBase(), 2)                   
		p.Beta = 1
		q := e.RegisterQueryWithSelf("self", 1, blkA.ID, 1, 0, nil, map[types.NodeID]int{"p1": 1}, p, 1, []byte("tie-w2"))
		e.SubmitChit("p1", q, blkB.ID, nil)
		st := e.GetHeightState(1)
		if st.Confidence != 0 || st.Finalized {
			t.Fatalf("W=2 tie-break must be Soft-Only, got conf=%d finalized=%v", st.Confidence, st.Finalized)
		}
		str := e.getSnowball(1).state.Strength
		if str[blkA.ID]+str[blkB.ID] != 1 {
			t.Fatalf("W=2 tie-break did not record exactly one soft increment: %v", str)
		}
	})

	t.Run("Large-net pipeline allows 4 on single candidate and drops to 1 on contention", func(t *testing.T) {
		e := newEngine(blkA)
		large := pollParamsFromConfig(dynamicParamsTestBase())
		w := map[types.NodeID]int{"p1": 15}
		for seq := uint32(0); seq < maxPerHeightPollPipeline; seq++ {
			if key := e.RegisterQueryWithParams("self", seq+1, blkA.ID, 1, seq, nil, w, large); key == "" {
				t.Fatalf("large-net single-candidate rejected seq %d", seq)
			}
		}
		if key := e.RegisterQueryWithParams("self", 99, blkA.ID, 1, maxPerHeightPollPipeline, nil, w, large); key != "" {
			t.Fatalf("large-net exceeded pipeline %d", maxPerHeightPollPipeline)
		}
		                                                       
		eCont := newEngine(blkA, blkB)
		if key := eCont.RegisterQueryWithParams("self", 1, blkA.ID, 1, 0, nil, w, large); key == "" {
			t.Fatal("first contended large-net poll rejected")
		}
		if key := eCont.RegisterQueryWithParams("self", 2, blkA.ID, 1, 1, nil, w, large); key != "" {
			t.Fatalf("second concurrent contended large-net poll allowed: %s", key)
		}
	})
}

func TestSmallNetFrontierValidatorAndObserver(t *testing.T) {
	cfg := liveness.DefaultConfig()
	tr := liveness.NewTracker(cfg)
	signers := make([]*keySignerPair, 4)
	peers := make([]types.NodeID, 4)
	for i := 0; i < 4; i++ {
		km := newAcceptedFrontierTestSigner(t)
		addr := types.NodeID(km.GetAddress())
		signers[i] = &keySignerPair{km: km, id: addr}
		peers[i] = addr
		if _, err := tr.RegisterMinerAtHeight(nil, string(addr), 10*protocol.MinMinerStakeRaw, 0); err != nil {
			t.Fatal(err)
		}
	}
	for h := uint64(1); h <= 5; h++ {
		tr.ProcessBlockWithOnlineReporter(nil, h, string(peers[0]), nil, nil, nil)
	}
	provider := NewConsensusParamsProvider(dynamicParamsTestBase())
	provider.SetLivenessTracker(tr)

	signVote := func(sp *keySignerPair, q AcceptedFrontierQuery, status, anchorID, targetID string) AcceptedFrontierVote {
		v := AcceptedFrontierVote{
			Peer: sp.id, RequestDigest: ComputeAcceptedFrontierRequestDigest(q),
			Status: status, AcceptedHeight: 6, ObservedAnchorID: anchorID, TargetHeight: 6, TargetBlockID: targetID,
		}
		sig, err := sp.km.Sign(ComputeAcceptedFrontierDigest(q, v))
		if err != nil {
			t.Fatal(err)
		}
		v.Signature = sig
		return v
	}

	t.Run("validator N=4 uses K=30 Alpha=20: 1 offline syncs, 1 malicious cannot fault", func(t *testing.T) {
		store := newFrontierCoreTestStore("block-5", 5)
		transport := &frontierCoreTestTransport{peers: peers[1:], failQuery: map[types.NodeID]bool{peers[3]: true}}
		sm := newFrontierCoreSyncManager(store, transport, 15, 12)
		sm.nodeID = peers[0]
		sm.consensusParams = provider
		sm.livenessTracker = tr
		session := &SyncSession{ID: 1, Stage: SyncStageFrontier, TargetHeight: 6, PeerAcceptedHeight: 6}
		sm.activeSession = session
		sm.Syncing = true
		if serr := sm.execFrontierStage(session); serr != nil {
			t.Fatalf("1-offline validator frontier failed: %v", serr)
		}
		if sm.frontierRound.k != 30 || sm.frontierRound.alpha != 20 {
			t.Fatalf("got K=%d Alpha=%d, want 30/20", sm.frontierRound.k, sm.frontierRound.alpha)
		}
		q := sm.frontierRound.query
		                                                                              
		faulted := false
		sm.SetSafetyFaultHandler(func(error) { faulted = true })
		sm.HandleAcceptedFrontierVote(signVote(signers[1], q, AcceptedFrontierStatusAnchorMismatch, "wrong-5", ""))
		if faulted {
			t.Fatal("single malicious peer triggered safety fault in N=4 exact frontier")
		}
		                                                                             
		session2 := &SyncSession{ID: 2, Stage: SyncStageFrontier, TargetHeight: 6, PeerAcceptedHeight: 6}
		sm.Mu.Lock()
		sm.activeSession = session2
		sm.frontierRound = nil
		sm.Mu.Unlock()
		if serr := sm.execFrontierStage(session2); serr != nil {
			t.Fatalf("second round failed: %v", serr)
		}
		sm.Mu.RLock()
		q2 := sm.frontierRound.query
		sm.Mu.RUnlock()
		sm.HandleAcceptedFrontierVote(signVote(signers[1], q2, AcceptedFrontierStatusOK, "block-5", "block-6"))
		sm.HandleAcceptedFrontierVote(signVote(signers[2], q2, AcceptedFrontierStatusOK, "block-5", "block-6"))
		sm.Mu.RLock()
		stage2, target2 := session2.Stage, session2.FrontierTargetID
		sm.Mu.RUnlock()
		if stage2 != SyncStageBlockCatchUp || target2 != "block-6" {
			t.Fatalf("2 honest remote peers failed to reach N=4 frontier quorum: stage=%v target=%s", stage2, target2)
		}
		                                                                                     
		sm3 := newFrontierCoreSyncManager(store, &frontierCoreTestTransport{peers: peers[1:]}, 15, 12)
		sm3.nodeID = peers[0]
		sm3.consensusParams = provider
		sm3.livenessTracker = tr
		for _, p := range peers[1:3] {
			for i := 0; i < peerBanFailThreshold; i++ {
				sm3.recordPeerFailure(p, "ban")
			}
		}
		session3 := &SyncSession{ID: 3, Stage: SyncStageFrontier, TargetHeight: 6, PeerAcceptedHeight: 6}
		sm3.Mu.Lock()
		sm3.activeSession = session3
		sm3.Syncing = true
		sm3.Mu.Unlock()
		if serr := sm3.execFrontierStage(session3); serr == nil {
			t.Fatal("2 banned honest peers did not abort N=4 frontier round")
		}
	})

	t.Run("observer N=4 uses K=40 Alpha=27", func(t *testing.T) {
		store := newFrontierCoreTestStore("block-5", 5)
		transport := &frontierCoreTestTransport{peers: peers, failQuery: map[types.NodeID]bool{peers[3]: true}}
		sm := newFrontierCoreSyncManager(store, transport, 15, 12)
		sm.nodeID = "observer-node"
		sm.consensusParams = provider
		sm.livenessTracker = tr
		session := &SyncSession{ID: 10, Stage: SyncStageFrontier, TargetHeight: 6, PeerAcceptedHeight: 6}
		sm.activeSession = session
		sm.Syncing = true
		if serr := sm.execFrontierStage(session); serr != nil {
			t.Fatalf("observer 1-offline frontier failed: %v", serr)
		}
		if sm.frontierRound.k != 40 || sm.frontierRound.alpha != 27 {
			t.Fatalf("observer got K=%d Alpha=%d, want 40/27", sm.frontierRound.k, sm.frontierRound.alpha)
		}
	})
}

func TestCrossAtlanticHeight7449ReproducesForkUnderLegacyParams(t *testing.T) {
	                                                                             
	                                                                               
	                     
	                                                                                        
	                                                                              
	                                                                            
	                                                                                
	crossRegionWithDeliveryGap := func(from, to int, r *rand.Rand) (time.Duration, bool) {
		if from < 2 && to < 2 {
			return 500*time.Microsecond + time.Duration(r.Int63n(int64(time.Millisecond))), true
		}
		if from >= 2 && to >= 2 {
			return 10*time.Millisecond + time.Duration(r.Int63n(int64(4*time.Millisecond))), true
		}
		return 70*time.Millisecond + time.Duration(r.Int63n(int64(16*time.Millisecond))), true
	}

	forks := 0
	for seed := int64(1); seed <= 500; seed++ {
		cfg := DefaultStabilityConfig()
		cfg.Policy = StabilityPolicySnowball
		cfg.Scenario = StabilityScenarioCrossRegionSplit
		cfg.Seed = seed
		cfg.Nodes = 4
		cfg.EarlyNodes = 2
		cfg.K = 3
		cfg.AlphaPreference = 2
		cfg.AlphaConfidence = 2
		cfg.Beta = 15
		cfg.Pipeline = maxPerHeightPollPipeline
		cfg.PollCapacity = maxPerHeightPollOutstanding
		cfg.PollInterval = 10 * time.Millisecond
		cfg.CandidateBDelay = 32 * time.Millisecond
		cfg.ParentReadySpread = 0
		cfg.GossipFanout = 3
		cfg.GossipRelayMin = 0
		cfg.GossipRelayMax = 0
		cfg.MaxVirtualTime = 15 * time.Second
		cfg.TraceLimit = 0
		cfg.PairLatency = crossRegionWithDeliveryGap
		sim := newStabilitySimulation(cfg)
		sim.clock.events = virtualEventHeap{}
		sim.clock.nextOrder = 0
		for id := 0; id < 4; id++ {
			first, second := StabilityBlockA, StabilityBlockB
			if id >= 2 {
				first, second = StabilityBlockB, StabilityBlockA
			}
			sim.deliverCandidate(id, first)
			sim.deliverCandidate(id, second)
			sim.nodes[id].decision.Strength[first] = 15
			nodeID := id
			sim.clock.schedule(0, func() { sim.pollTick(nodeID) })
		}
		sim.run()
		res := sim.result()
		if !res.SafetyOK {
			forks++
		}
	}
	t.Logf("legacy H7449 cross-Atlantic 2v2 (500 seeds): forks=%d/500", forks)
	if forks == 0 {
		t.Fatal("legacy cross-Atlantic 2v2 profile failed to reproduce any dual-finalization fork")
	}

	                                                                              
	                                                                    
	for seed := int64(1); seed <= 200; seed++ {
		cfg := DefaultStabilityConfig()
		cfg.Policy = StabilityPolicySnowball
		cfg.Scenario = StabilityScenarioCrossRegionSplit
		cfg.Seed = seed
		cfg.Nodes = 4
		cfg.EarlyNodes = 2
		cfg.K = 40
		cfg.AlphaPreference = 21
		cfg.AlphaConfidence = 27
		cfg.Beta = 15
		cfg.PollInterval = 25 * time.Millisecond
		cfg.ParentReadySpread = 0
		cfg.MaxVirtualTime = 15 * time.Second
		cfg.TraceLimit = 0
		cfg.ExactWeighted = true
		cfg.ContentionSerialPipeline = true
		cfg.PairLatency = crossRegionWithDeliveryGap
		sim := newStabilitySimulation(cfg)
		sim.clock.events = virtualEventHeap{}
		sim.clock.nextOrder = 0
		for id := 0; id < 4; id++ {
			first, second := StabilityBlockA, StabilityBlockB
			if id >= 2 {
				first, second = StabilityBlockB, StabilityBlockA
			}
			sim.deliverCandidate(id, first)
			sim.deliverCandidate(id, second)
			sim.nodes[id].decision.Strength[first] = 15
			nodeID := id
			sim.clock.schedule(0, func() { sim.pollTick(nodeID) })
		}
		sim.run()
		if res := sim.result(); !res.SafetyOK {
			t.Fatalf("new exact-weighted design forked on pre-seeded seed %d: %s", seed, res.Violation)
		}
	}
}

func TestCrossAtlanticHeight7449FixedZeroForks1000Seeds(t *testing.T) {
	const seeds = 1000
	var maxElapsed, sumElapsed time.Duration
	over5s, over15s, over60s, forks := 0, 0, 0, 0
	for seed := int64(1); seed <= seeds; seed++ {
		cfg := DefaultStabilityConfig()
		cfg.Policy = StabilityPolicySnowball
		cfg.Scenario = StabilityScenarioCrossRegionSplit
		cfg.Seed = seed
		cfg.Nodes = 4
		cfg.EarlyNodes = 2
		cfg.K = 40
		cfg.AlphaPreference = 21
		cfg.AlphaConfidence = 27
		cfg.Beta = 15
		cfg.Pipeline = maxPerHeightPollPipeline
		cfg.PollCapacity = maxPerHeightPollOutstanding
		cfg.PollInterval = 25 * time.Millisecond
		cfg.CandidateBDelay = 32 * time.Millisecond
		cfg.ParentReadySpread = 0
		cfg.GossipFanout = 3
		cfg.GossipRelayMin = 0
		cfg.GossipRelayMax = 0
		cfg.MaxVirtualTime = 60 * time.Second
		cfg.TraceLimit = 0
		cfg.ExactWeighted = true
		cfg.ContentionSerialPipeline = true
		cfg.PairLatency = crossAtlanticLatency(4, 2, false)
		res, err := RunStabilitySimulation(cfg)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if !res.SafetyOK {
			forks++
			t.Fatalf("seed %d forked: %s (finalized=%v)", seed, res.Violation, res.FinalizedCounts)
		}
		if !res.LivenessOK {
			over60s++
			continue
		}
		if res.AllFinalized > 5*time.Second {
			over5s++
		}
		if res.AllFinalized > 15*time.Second {
			over15s++
		}
		sumElapsed += res.AllFinalized
		if res.AllFinalized > maxElapsed {
			maxElapsed = res.AllFinalized
		}
	}
	t.Logf("new 1000 seeds (60s cap): forks=%d over5s=%d over15s=%d over60s=%d avg=%v max=%v",
		forks, over5s, over15s, over60s, sumElapsed/time.Duration(seeds-over60s), maxElapsed)
	if over60s > 0 {
		t.Fatalf("%d/1000 seeds failed to converge within 60s", over60s)
	}
}

func TestSmallNetFaultAndScaleMatrix(t *testing.T) {
	baseSmall := func(n, early int, seed int64, partitioned bool) StabilityConfig {
		p := ResolveSmallNetworkExactParams(dynamicParamsTestBase(), n*10)
		cfg := DefaultStabilityConfig()
		cfg.Policy = StabilityPolicySnowball
		cfg.Scenario = StabilityScenarioCrossRegionSplit
		cfg.Seed = seed
		cfg.Nodes = n
		cfg.EarlyNodes = early
		cfg.K = p.K
		cfg.AlphaPreference = p.AlphaPreference
		cfg.AlphaConfidence = p.AlphaConfidence
		cfg.Beta = p.Beta
		cfg.PollInterval = 25 * time.Millisecond
		cfg.CandidateBDelay = 32 * time.Millisecond
		cfg.ParentReadySpread = 0
		cfg.GossipFanout = n - 1
		cfg.GossipRelayMin = 0
		cfg.GossipRelayMax = 0
		cfg.MaxVirtualTime = 15 * time.Second
		cfg.TraceLimit = 0
		cfg.ExactWeighted = true
		cfg.ContentionSerialPipeline = true
		cfg.PairLatency = crossAtlanticLatency(n, n/2, partitioned)
		return cfg
	}

	t.Run("N=4 1-crash single proposal stays under 5s window", func(t *testing.T) {
		var total time.Duration
		const runs = 30
		for s := int64(1); s <= runs; s++ {
			cfg := baseSmall(4, 4, s, false)
			cfg.CrashedNodes = 1
			res, err := RunStabilitySimulation(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if !res.SafetyOK || !res.LivenessOK {
				t.Fatalf("seed %d: safety=%v live=%v polls=%d strong=%d weak=%d finalized=%v pref=%v init=%v",
					s, res.SafetyOK, res.LivenessOK, res.PollsStarted, res.StrongPolls, res.WeakPolls, res.FinalizedCounts, res.PreferenceCount, res.InitialPreferenceCount)
			}
			total += res.AllFinalized
		}
		avg := total / runs
		if avg > 4*time.Second {
			t.Fatalf("N=4 1-crash single-proposal avg=%v exceeded 4s budget", avg)
		}
		t.Logf("N=4 1-crash single-proposal avg finalization = %v", avg)
	})

	t.Run("N=4 1-crash 2v1 split converges safely (immediate fail & silent blackhole)", func(t *testing.T) {
		for s := int64(1); s <= 100; s++ {
			cfg := baseSmall(4, 2, s, false)
			cfg.CrashedNodes = 1
			cfg.CrashImmediateAbstain = true
			cfg.MaxVirtualTime = 30 * time.Second
			res, err := RunStabilitySimulation(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if !res.SafetyOK || !res.LivenessOK {
				t.Fatalf("immediate-fail seed %d: safety=%v live=%v finalized=%v pref=%v",
					s, res.SafetyOK, res.LivenessOK, res.FinalizedCounts, res.PreferenceCount)
			}
		}
		                                                                                        
		for s := int64(1); s <= 20; s++ {
			cfg := baseSmall(4, 2, s, false)
			cfg.CrashedNodes = 1
			cfg.MaxVirtualTime = 90 * time.Second
			res, err := RunStabilitySimulation(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if !res.SafetyOK || !res.LivenessOK {
				t.Fatalf("blackhole seed %d: safety=%v live=%v finalized=%v pref=%v",
					s, res.SafetyOK, res.LivenessOK, res.FinalizedCounts, res.PreferenceCount)
			}
		}
	})

	t.Run("N=4 2v2 cross-Atlantic partition fails closed (0 finalizations)", func(t *testing.T) {
		for s := int64(1); s <= 50; s++ {
			cfg := baseSmall(4, 2, s, true)
			cfg.MaxVirtualTime = 8 * time.Second
			res, err := RunStabilitySimulation(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if !res.SafetyOK || res.HonestFinalized != 0 {
				t.Fatalf("seed %d partitioned network finalized %d nodes: %v", s, res.HonestFinalized, res.FinalizedCounts)
			}
		}
	})

	t.Run("N=4 1 Byzantine equivocator 200 seeds zero forks", func(t *testing.T) {
		for s := int64(1); s <= 200; s++ {
			cfg := baseSmall(4, 2, s, false)
			cfg.Byzantine = 1
			cfg.MaxVirtualTime = 20 * time.Second
			res, err := RunStabilitySimulation(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if !res.SafetyOK {
				t.Fatalf("seed %d forked under 1 Byzantine equivocator: %s", s, res.Violation)
			}
		}
	})

	t.Run("N in {5,6,8,10,15,19} cross-Atlantic 50/50 split", func(t *testing.T) {
		for _, n := range []int{5, 6, 8, 10, 15, 19} {
			for s := int64(1); s <= 20; s++ {
				cfg := baseSmall(n, n/2, s, false)
				cfg.MaxVirtualTime = 20 * time.Second
				res, err := RunStabilitySimulation(cfg)
				if err != nil {
					t.Fatalf("N=%d seed=%d: %v", n, s, err)
				}
				if !res.SafetyOK || !res.LivenessOK {
					t.Fatalf("N=%d seed=%d failed: safety=%v live=%v finalized=%v", n, s, res.SafetyOK, res.LivenessOK, res.FinalizedCounts)
				}
			}
		}
	})

	t.Run("N=20 local20 keeps pipeline=4 on single proposal and serializes on contention", func(t *testing.T) {
		single := DefaultStabilityConfig()
		single.Policy = StabilityPolicySnowball
		single.Scenario = StabilityScenarioCrossRegionSplit
		single.Nodes = 20
		single.EarlyNodes = 20
		single.ParentReadySpread = 0
		single.ContentionSerialPipeline = true
		single.TraceLimit = 0
		resSingle, err := RunStabilitySimulation(single)
		if err != nil {
			t.Fatal(err)
		}
		if !resSingle.SafetyOK || !resSingle.LivenessOK {
			t.Fatalf("N=20 single proposal failed: %+v", resSingle)
		}
		if resSingle.MaxNetworkActivePolls != maxPerHeightPollPipeline {
			t.Fatalf("N=20 single proposal pipeline=%d, want %d (throughput regression)", resSingle.MaxNetworkActivePolls, maxPerHeightPollPipeline)
		}

		                                                                                       
		contended := DefaultStabilityConfig()
		contended.Policy = StabilityPolicySnowball
		contended.Scenario = StabilityScenarioFragmented
		contended.CandidateBDelay = 0
		contended.ContentionSerialPipeline = true
		contended.MaxVirtualTime = 15 * time.Second
		contended.TraceLimit = 0
		resCont, err := RunStabilitySimulation(contended)
		if err != nil {
			t.Fatal(err)
		}
		if !resCont.SafetyOK || !resCont.LivenessOK || resCont.MaxNetworkActivePolls != 1 {
			t.Fatalf("N=20 contended serialization failed: safety=%v live=%v maxActive=%d",
				resCont.SafetyOK, resCont.LivenessOK, resCont.MaxNetworkActivePolls)
		}

		for _, sc := range []StabilityScenario{StabilityScenarioFragmented, StabilityScenarioVRFNetwork, StabilityScenarioVRFPhaseSkew} {
			cfg := DefaultStabilityConfig()
			cfg.Policy = StabilityPolicySnowball
			cfg.Scenario = sc
			cfg.ContentionSerialPipeline = true
			cfg.MaxVirtualTime = 15 * time.Second
			cfg.TraceLimit = 0
			res, err := RunStabilitySimulation(cfg)
			if err != nil {
				t.Fatalf("scenario %s: %v", sc, err)
			}
			if !res.SafetyOK || !res.LivenessOK {
				t.Fatalf("scenario %s failed: safety=%v live=%v finalized=%v", sc, res.SafetyOK, res.LivenessOK, res.FinalizedCounts)
			}
		}
	})
}

func TestSmallNetExactSamplingAndSettlementPerformance(t *testing.T) {
	weights := make(map[string]uint64, 19)
	for i := 0; i < 19; i++ {
		weights[fmt.Sprintf("miner-%02d", i)] = uint64(1 + (i % 10))
	}
	snap := makeWeightedSnapshotForTest(100, weights)
	seed := sha256.Sum256([]byte("perf-seed"))

	exactAllocs := testing.AllocsPerRun(500, func() {
		remote, selfW := BuildExactWeightedRemoteSample(snap, "miner-00")
		if len(remote) != 18 || selfW != 1 {
			t.Fatalf("unexpected sample len=%d selfW=%d", len(remote), selfW)
		}
	})
	if exactAllocs > 2 {
		t.Fatalf("BuildExactWeightedRemoteSample allocs=%.1f, want <= 2", exactAllocs)
	}

	votes := map[string]int{"block-1-a": 20, "block-1-b": 20}
	tieAllocs := testing.AllocsPerRun(500, func() {
		if got := SelectWeightedSoftTieBreak(votes, seed[:]); got == "" {
			t.Fatal("empty tie-break")
		}
	})
	if tieAllocs > 6 {
		t.Fatalf("SelectWeightedSoftTieBreak allocs=%.1f, want <= 6", tieAllocs)
	}

	params := ResolveSmallNetworkExactParams(dynamicParamsTestBase(), 40)
	                                                                                                 
	hardVotes := map[string]int{"block-1-a": 30, "block-1-b": 10}
	hardAllocs := testing.AllocsPerRun(500, func() {
		callVotes, effAC := resolveExactWeightedSettlement(hardVotes, "block-1-a", 10, params, seed[:])
		if effAC != 27 || callVotes["block-1-a"] != 30 {
			t.Fatalf("unexpected hard settlement: effAC=%d votes=%v", effAC, callVotes)
		}
	})
	if hardAllocs > 0 {
		t.Fatalf("resolveExactWeightedSettlement hard fast-path allocs=%.1f, want 0", hardAllocs)
	}
	t.Logf("perf allocs/op: exactSample=%.1f tieBreak=%.1f hardSettle=%.1f", exactAllocs, tieAllocs, hardAllocs)
}

func TestQueryManagerExactWeightedWiringAndContentionGate(t *testing.T) {
	cfg := liveness.DefaultConfig()
	tr := liveness.NewTracker(cfg)
	nodes := []types.NodeID{"n0", "n1", "n2", "n3"}
	for _, n := range nodes {
		if _, err := tr.RegisterMinerAtHeight(nil, string(n), 10*protocol.MinMinerStakeRaw, 0); err != nil {
			t.Fatal(err)
		}
	}
	store := NewMemoryBlockStore()
	blk := &types.Block{
		ID:     "block-1-n0-w0-qm-exact",
		Header: types.BlockHeader{Height: 1, ParentID: "genesis", Proposer: "n0", Window: 0},
	}
	if _, err := store.Add(blk); err != nil {
		t.Fatal(err)
	}
	bus := NewEventBus()
	base := dynamicParamsTestBase()
	engine := NewSnowmanEngine("n0", store, &base, bus, logs.NewNodeLogger("qm-exact-engine", 0)).(*SnowmanEngine)
	provider := NewConsensusParamsProvider(base)
	provider.SetLivenessTracker(tr)

	qm := NewQueryManager("n0", &querySeqTransport{}, store, engine, &base, bus, logs.NewNodeLogger("qm-exact", 0))
	qm.consensusParams = provider
	qm.SetLivenessTracker(tr)

	                                                                                                                 
	qm.issueQueryIfReady()
	active, out := engine.GetQueryPipelineCounts(1)
	if active != 1 || out != 1 {
		t.Fatalf("after 1st issue: active=%d out=%d, want 1/1", active, out)
	}
	                                                                           
	qm.issueQueryIfReady()
	active, out = engine.GetQueryPipelineCounts(1)
	if active != 1 || out != 1 {
		t.Fatalf("small-net serial pipeline violated: active=%d out=%d, want 1/1", active, out)
	}
	engine.mu.RLock()
	if len(engine.activeQueries) != 1 {
		engine.mu.RUnlock()
		t.Fatalf("expected 1 active query, got %d", len(engine.activeQueries))
	}
	var ctx *QueryContext
	for _, q := range engine.activeQueries {
		ctx = q
	}
	engine.mu.RUnlock()
	if !ctx.params.ExactWeighted || ctx.params.K != 40 || ctx.params.AlphaPreference != 21 || ctx.params.AlphaConfidence != 27 || ctx.selfWeight != 10 {
		t.Fatalf("unexpected exact query context: params=%+v selfWeight=%d", ctx.params, ctx.selfWeight)
	}
	if len(ctx.poll.sampleWeights) != 3 {
		t.Fatalf("expected 3 remote peers in sampleWeights, got %v", ctx.poll.sampleWeights)
	}
	if _, hasSelf := ctx.poll.sampleWeights["n0"]; hasSelf {
		t.Fatal("self leaked into remote sampleWeights")
	}
}
