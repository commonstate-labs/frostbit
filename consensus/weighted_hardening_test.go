package consensus

import (
	"crypto/sha256"
	"dex/interfaces"
	"dex/liveness"
	"dex/protocol"
	"dex/types"
	"encoding/binary"
	"fmt"
	"math"
	"testing"
)

func TestBuildWeightedReplacementSampleUnbiasedAndSelfExcluded(t *testing.T) {
	                                                                   
	                                                                       
	members := make([]interfaces.WeightedConsensusVoter, 0, 19)
	for i := 0; i < 7; i++ {
		members = append(members, interfaces.WeightedConsensusVoter{Address: fmt.Sprintf("heavy-%02d", i), Weight: 10})
	}
	for i := 0; i < 12; i++ {
		members = append(members, interfaces.WeightedConsensusVoter{Address: fmt.Sprintf("light-%02d", i), Weight: 1})
	}
	prefix := make([]uint64, len(members))
	var total uint64
	for i, m := range members {
		total += m.Weight
		prefix[i] = total
	}
	snap := &interfaces.ConsensusVoterSnapshot{
		Height:      10,
		ActiveCount: len(members),
		TotalWeight: total,
		Members:     members,
		PrefixSums:  prefix,
	}

	const rounds = 2000
	const slots = 15
	counts := make(map[types.NodeID]int, len(members))
	var seedBuf [8]byte
	for r := uint64(0); r < rounds; r++ {
		binary.BigEndian.PutUint64(seedBuf[:], r)
		seed := sha256.Sum256(seedBuf[:])
		samples := BuildWeightedReplacementSample(snap, "heavy-00", slots, seed[:])
		slotSum := 0
		for _, s := range samples {
			if s.Value == "heavy-00" {
				t.Fatal("excludeSelf was sampled")
			}
			slotSum += s.Weight
			counts[s.Value] += s.Weight
		}
		if slotSum != slots {
			t.Fatalf("round %d slotSum=%d want %d", r, slotSum, slots)
		}
	}

	                                                                                                    
	totalDraws := float64(rounds * slots)
	chiSq := 0.0
	for _, m := range members {
		if m.Address == "heavy-00" {
			continue
		}
		expected := totalDraws * float64(m.Weight) / 72.0
		obs := float64(counts[types.NodeID(m.Address)])
		chiSq += math.Pow(obs-expected, 2) / expected
	}
	if chiSq > 45.0 {
		t.Fatalf("weighted sampling chi-squared=%.2f exceeds threshold 45.0", chiSq)
	}
}

func TestWeightedFrontierSurvives12Of19LowStakeOfflineAndResistsEclipseBan(t *testing.T) {
	cfg := liveness.DefaultConfig()
	tr := liveness.NewTracker(cfg)
	signers := make(map[types.NodeID]*keySignerPair, 19)
	heavyIDs := make([]types.NodeID, 0, 7)
	lightIDs := make([]types.NodeID, 0, 12)
	for i := 0; i < 19; i++ {
		km := newAcceptedFrontierTestSigner(t)
		addr := types.NodeID(km.GetAddress())
		stake := protocol.MinMinerStakeRaw
		if i < 7 {
			stake = 10 * protocol.MinMinerStakeRaw
			heavyIDs = append(heavyIDs, addr)
		} else {
			lightIDs = append(lightIDs, addr)
		}
		signers[addr] = &keySignerPair{km: km, id: addr}
		if _, err := tr.RegisterMinerAtHeight(nil, string(addr), stake, 0); err != nil {
			t.Fatal(err)
		}
	}
	                                                                   
	for h := uint64(1); h <= 5; h++ {
		tr.ProcessBlockWithOnlineReporter(nil, h, string(heavyIDs[0]), nil, nil, nil)
	}

	store := newFrontierCoreTestStore("block-5", 5)
	allPeers := append(append([]types.NodeID(nil), heavyIDs...), lightIDs...)
	transport := &frontierCoreTestTransport{peers: allPeers, failQuery: make(map[types.NodeID]bool)}
	                                                              
	for _, lid := range lightIDs {
		transport.failQuery[lid] = true
	}

	                                                                           
	sm := newFrontierCoreSyncManager(store, transport, 15, 12)
	sm.nodeID = "observer-node"
	provider := NewConsensusParamsProvider(dynamicParamsTestBase())
	provider.SetLivenessTracker(tr)
	sm.consensusParams = provider
	sm.livenessTracker = tr

	                                                                                    
	                                                            
	quorumReached := false
	for attempt := 0; attempt < 20; attempt++ {
		session := &SyncSession{ID: uint64(attempt + 1), Stage: SyncStageFrontier, TargetHeight: 6, PeerAcceptedHeight: 6}
		sm.activeSession = session
		sm.frontierRound = nil
		sm.Syncing = true
		if serr := sm.execFrontierStage(session); serr != nil {
			continue
		}
		round := sm.frontierRound
		if round == nil {
			continue
		}
		                                                                 
		for peer := range round.dispatched {
			sp := signers[peer]
			vote := AcceptedFrontierVote{
				Peer:             peer,
				RequestDigest:    ComputeAcceptedFrontierRequestDigest(round.query),
				Status:           AcceptedFrontierStatusOK,
				AcceptedHeight:   6,
				ObservedAnchorID: "block-5",
				TargetHeight:     6,
				TargetBlockID:    "block-6",
			}
			sig, err := sp.km.Sign(ComputeAcceptedFrontierDigest(round.query, vote))
			if err != nil {
				t.Fatal(err)
			}
			vote.Signature = sig
			sm.HandleAcceptedFrontierVote(vote)
		}
		if session.Stage == SyncStageBlockCatchUp && session.FrontierTargetID == "block-6" {
			quorumReached = true
			break
		}
	}
	if !quorumReached {
		t.Fatal("weighted frontier failed to reach quorum with 7/19 (70/82 weight) healthy miners")
	}

	                                                                                                       
	for _, lid := range lightIDs {
		delete(transport.failQuery, lid)
	}
	for _, hid := range heavyIDs {
		for i := 0; i < peerBanFailThreshold; i++ {
			sm.recordPeerFailure(hid, "eclipse-induced ban")
		}
	}
	for attempt := 0; attempt < 10; attempt++ {
		session := &SyncSession{ID: uint64(100 + attempt), Stage: SyncStageFrontier, TargetHeight: 6, PeerAcceptedHeight: 6}
		sm.activeSession = session
		sm.frontierRound = nil
		serr := sm.execFrontierStage(session)
		if serr == nil {
			                                                                                                      
			                                            
			for _, hid := range heavyIDs {
				if _, ok := sm.frontierRound.dispatched[hid]; ok {
					t.Fatalf("banned heavy peer %s was dispatched", hid)
				}
			}
		}
	}
}

func TestWeightedFrontierConflictPrecedenceAndTrustedHeight(t *testing.T) {
	query := AcceptedFrontierQuery{AnchorHeight: 10, AnchorBlockID: "anc-10", TargetHeight: 14}
	dispatched := map[types.NodeID]struct{}{"h1": {}, "h2": {}, "m1": {}}
	weights := map[types.NodeID]int{"h1": 4, "h2": 3, "m1": 1}

	                                                                                     
	                                          
	responses := map[types.NodeID]AcceptedFrontierVote{
		"h2": {Peer: "h2", Status: AcceptedFrontierStatusOK, AcceptedHeight: 15, ObservedAnchorID: "anc-10", TargetHeight: 14, TargetBlockID: "blk-14"},
		"m1": {Peer: "m1", Status: AcceptedFrontierStatusOK, AcceptedHeight: 14, ObservedAnchorID: "anc-10", TargetHeight: 14, TargetBlockID: "blk-14"},
	}
	res := applyVerifiedFrontierVote(frontierVoteTransitionInput{
		query:         query,
		alpha:         4,
		roundStarted:  true,
		dispatched:    dispatched,
		sampleWeights: weights,
		responses:     responses,
		vote:          AcceptedFrontierVote{Peer: "h1", Status: AcceptedFrontierStatusAnchorMismatch, ObservedAnchorID: "fork-10", TargetHeight: 14},
	})
	if res.decision != frontierVoteConflict || res.conflictTotal != 4 {
		t.Fatalf("expected weighted conflict decision with total=4, got decision=%d total=%d", res.decision, res.conflictTotal)
	}

	                                                                                                                                       
	round := &frontierRound{
		query:         query,
		sampleWeights: weights,
		responses: map[types.NodeID]AcceptedFrontierVote{
			"h1": {Peer: "h1", Status: AcceptedFrontierStatusBelowTarget, AcceptedHeight: 12, ObservedAnchorID: "anc-10"},
			"h2": {Peer: "h2", Status: AcceptedFrontierStatusOK, AcceptedHeight: 15, ObservedAnchorID: "anc-10"},
			"m1": {Peer: "m1", Status: AcceptedFrontierStatusBelowTarget, AcceptedHeight: 11, ObservedAnchorID: "anc-10"},
		},
	}
	h, ok := frontierTrustedAcceptedHeight(round, 4)
	if !ok || h != 12 {
		t.Fatalf("frontierTrustedAcceptedHeight = (%d,%v), want (12,true)", h, ok)
	}
}

type keySignerPair struct {
	km interface {
		Sign([]byte) ([]byte, error)
		GetAddress() string
	}
	id types.NodeID
}
