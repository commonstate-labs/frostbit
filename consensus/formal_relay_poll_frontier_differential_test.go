package consensus

import (
	"bytes"
	"crypto/sha256"
	"dex/interfaces"
	"dex/logs"
	"dex/pb"
	"dex/sender"
	"dex/types"
	"dex/utils"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dex/formal/itftrace"
)

                                                                                                          
type formalRelayModelState struct {
	PollPhase           int64
	PollRound           int64
	PollReqID           int64
	PollNonce           int64
	PollK               int64
	PollAlphaP          int64
	PollAlphaC          int64
	PollResponded       map[int64]struct{}
	PollVoteCounts      map[int64]int64
	PollVotesA          int64
	PollVotesB          int64
	PollRespondedSlots  int64
	PollOutstanding     int64
	PollDeferred        map[int64]struct{}
	PollRelayAttempts   map[int64]int64
	PollClosed          bool
	PollConfidence      int64
	PollFinalized       bool
	PollFinalCand       int64
	PollLastBranch      int64
	PollLastWinnerVotes int64
	PollFallbackSettled map[int64]struct{}

	RelayForwardedCount int64
	RelayMaxObservedHop int64
	InvalidVoteCounted  int64
	MaliciousSteps      int64
	FalseBlamedTargets  map[int64]struct{}

	FrPhase            int64
	FrK                int64
	FrAlpha            int64
	FrBanned           map[int64]struct{}
	FrDispatched       map[int64]struct{}
	FrDispatchedWeight int64
	FrRelayedPeers     map[int64]struct{}
	FrResponded        map[int64]struct{}
	FrVoteCounts       map[int64]int64
	FrSupA             int64
	FrSupB             int64
	FrConflict         int64
	FrSelectedTarget   int64
}

func decodeFormalRelayState(s itftrace.State) (formalRelayModelState, error) {
	var out formalRelayModelState
	var err error
	intFields := []struct {
		name string
		dst  *int64
	}{
		{"pollPhase", &out.PollPhase}, {"pollRound", &out.PollRound}, {"pollReqID", &out.PollReqID},
		{"pollNonce", &out.PollNonce}, {"pollK", &out.PollK}, {"pollAlphaP", &out.PollAlphaP},
		{"pollAlphaC", &out.PollAlphaC}, {"pollVotesA", &out.PollVotesA}, {"pollVotesB", &out.PollVotesB},
		{"pollRespondedSlots", &out.PollRespondedSlots}, {"pollOutstanding", &out.PollOutstanding},
		{"pollConfidence", &out.PollConfidence}, {"pollFinalCand", &out.PollFinalCand},
		{"pollLastBranch", &out.PollLastBranch}, {"pollLastWinnerVotes", &out.PollLastWinnerVotes},
		{"relayForwardedCount", &out.RelayForwardedCount}, {"relayMaxObservedHop", &out.RelayMaxObservedHop},
		{"invalidVoteCounted", &out.InvalidVoteCounted}, {"maliciousSteps", &out.MaliciousSteps},
		{"frPhase", &out.FrPhase}, {"frK", &out.FrK}, {"frAlpha", &out.FrAlpha},
		{"frDispatchedWeight", &out.FrDispatchedWeight}, {"frSupA", &out.FrSupA}, {"frSupB", &out.FrSupB},
		{"frConflict", &out.FrConflict}, {"frSelectedTarget", &out.FrSelectedTarget},
	}
	for _, f := range intFields {
		if *f.dst, err = s.Int(f.name); err != nil {
			return out, err
		}
	}
	if out.PollClosed, err = s.Bool("pollClosed"); err != nil {
		return out, err
	}
	if out.PollFinalized, err = s.Bool("pollFinalized"); err != nil {
		return out, err
	}
	setFields := []struct {
		name string
		dst  *map[int64]struct{}
	}{
		{"pollResponded", &out.PollResponded}, {"pollDeferred", &out.PollDeferred},
		{"pollFallbackSettled", &out.PollFallbackSettled}, {"falseBlamedTargets", &out.FalseBlamedTargets},
		{"frBanned", &out.FrBanned}, {"frDispatched", &out.FrDispatched},
		{"frRelayedPeers", &out.FrRelayedPeers}, {"frResponded", &out.FrResponded},
	}
	for _, f := range setFields {
		if *f.dst, err = s.SetInts(f.name); err != nil {
			return out, err
		}
	}
	if out.PollVoteCounts, err = s.MapIntInt("pollVoteCounts"); err != nil {
		return out, err
	}
	if out.PollRelayAttempts, err = s.MapIntInt("pollRelayAttempts"); err != nil {
		return out, err
	}
	if out.FrVoteCounts, err = s.MapIntInt("frVoteCounts"); err != nil {
		return out, err
	}
	return out, nil
}

func formalRelayNodeID(id int64) types.NodeID {
	if id == 8 {
		return "n_inactive"
	}
	return types.NodeID(fmt.Sprintf("n%d", id))
}

func formalRelaySetupKeys(t *testing.T) map[types.NodeID]*utils.KeyManager {
	t.Helper()
	oldChain := pb.GetDefaultChainID()
	pb.SetDefaultChainID(51025)
	ClearNodePublicKeys()
	SetNodePublicKeyResolver(nil)
	t.Cleanup(func() {
		pb.SetDefaultChainID(oldChain)
		ClearNodePublicKeys()
		SetNodePublicKeyResolver(nil)
	})
	keys := make(map[types.NodeID]*utils.KeyManager, 9)
	for i := int64(0); i <= 8; i++ {
		id := formalRelayNodeID(i)
		km := utils.NewKeyManager()
		if err := km.InitKeyRandom(); err != nil {
			t.Fatalf("init key %s: %v", id, err)
		}
		keys[id] = km
		RegisterNodePublicKey(id, km.PublicKeyBytes())
	}
	return keys
}

type formalStaticActiveTracker struct {
	interfaces.LivenessTracker
	active map[string]bool
}

func (f *formalStaticActiveTracker) IsActive(addr string) bool { return f.active[addr] }
func (f *formalStaticActiveTracker) GetActiveMiners() []string {
	out := make([]string, 0, len(f.active))
	for k, ok := range f.active {
		if ok {
			out = append(out, k)
		}
	}
	return out
}

func formalActive8Tracker() *formalStaticActiveTracker {
	active := make(map[string]bool, 8)
	for i := int64(0); i < 8; i++ {
		active[string(formalRelayNodeID(i))] = true
	}
	return &formalStaticActiveTracker{active: active}
}

func formalMakeSignedChit(
	responder, requester types.NodeID,
	signer *utils.KeyManager,
	reqID uint32, height uint64, preferred, accepted string, acceptedH uint64,
	vrfSeed []byte, seqID uint32, nonce []byte,
) types.Message {
	ctx := ChitDigestContext{
		ChainID: pb.GetDefaultChainID(), RequestID: reqID,
		Requester: string(requester), Responder: string(responder),
		PreferredBlock: preferred, QueryHeight: height,
		AcceptedBlock: accepted, AcceptedHeight: acceptedH,
		VRFSeed: vrfSeed, SeqID: seqID, QueryNonce: nonce,
	}
	return types.Message{
		Type: types.MsgChits, From: responder, RequestID: reqID,
		PreferredID: preferred, PreferredIDHeight: height,
		AcceptedID: accepted, AcceptedHeight: acceptedH,
		ChitSignature: computeChitSignature(signer, ctx),
		QueryNonce:    append([]byte(nil), nonce...),
	}
}

                                                                                           
                                                                                                   
                                                                                                 
                                                                       
func TestFormalRelayPollAndFrontierSnowman51025ITF(t *testing.T) {
	path := os.Getenv("DEX_FORMAL_ITF_RELAY_SNOWMAN_51025")
	if path == "" {
		t.Skip("set DEX_FORMAL_ITF_RELAY_SNOWMAN_51025 via formal/formal_relay_poll_frontier.ps1")
	}
	trace, err := itftrace.Load(path)
	if err != nil {
		t.Fatalf("load ITF %s: %v", path, err)
	}
	keys := formalRelaySetupKeys(t)
	tracker := formalActive8Tracker()

	                                                                                                  
	baseCfg := dynamicParamsTestBase()
	baseCfg.Beta = 2
	baseCfg.QueryTimeout = 10 * time.Second
	params := ResolveSmallNetworkExactParams(baseCfg, 8)
	if params.K != 8 || params.AlphaPreference != 5 || params.AlphaConfidence != 6 || !params.ExactWeighted {
		t.Fatalf("51025 N=8 exact params mismatch: %+v", params)
	}

	                                                                                                       
	                                                                               
	noRelayEng, noRelayStore := newProductionSnowballTestEngine(t, baseCfg,
		&types.Block{ID: "block-1-a", Header: types.BlockHeader{Height: 1, ParentID: "genesis"}},
	)
	remoteWeights := map[types.NodeID]int{"n1": 1, "n2": 1, "n3": 1, "n4": 1, "n5": 1, "n6": 1, "n7": 1}
	noRelayTr := &relayMockTransport{peers: []types.NodeID{"n1", "n2", "n3", "n4", "n5", "n6", "n7"}, healthy: map[types.NodeID]bool{}}
	noRelayQM := NewQueryManager("n0", noRelayTr, noRelayStore, noRelayEng, &baseCfg, NewEventBus(), logs.NewNodeLogger("nr", 0))
	noRelayQM.SetLivenessTracker(tracker)
	for round := uint32(1); round <= 3; round++ {
		seqID := round - 1
		nonce := bytes.Repeat([]byte{byte(round)}, SnowmanQueryNonceSize)
		vrf := []byte("vrf-51025")
		qk := noRelayEng.RegisterQueryWithSelf("n0", round, "block-1-a", 1, seqID, vrf, remoteWeights, params, 1, nonce)
		poll := &Poll{
			requestID: round, blockID: "block-1-a", queryKey: qk, startTime: time.Now(),
			height: 1, vrfSeed: vrf, seqID: seqID, queryNonce: nonce,
			sampledPeers: []types.NodeID{"n1", "n2", "n3", "n4", "n5", "n6", "n7"},
			sampledSet:   map[types.NodeID]struct{}{"n1": {}, "n2": {}, "n3": {}, "n4": {}, "n5": {}, "n6": {}, "n7": {}},
			sampleWeights: remoteWeights,
		}
		noRelayQM.activePolls.Store(round, poll)
		for _, p := range []types.NodeID{"n2", "n3", "n4", "n5"} {
			noRelayQM.HandleChit(formalMakeSignedChit(p, "n0", keys[p], round, 1, "block-1-a", "genesis", 0, vrf, seqID, nonce))
		}
		                                                                                            
		for _, p := range []types.NodeID{"n1", "n6", "n7"} {
			noRelayQM.handleQuerySendFailure(round, p, sender.ErrPeerHealthSkipped)
		}
		st := noRelayEng.GetHeightState(1)
		if st.Confidence != 0 || st.Finalized {
			t.Fatalf("no-relay round %d must stay stuck in Soft-Only (5<6), got conf=%d fin=%v", round, st.Confidence, st.Finalized)
		}
		noRelayQM.activePolls.Delete(round)
	}

	                                                                                             
	eng, store := newProductionSnowballTestEngine(t, baseCfg,
		&types.Block{ID: "block-1-a", Header: types.BlockHeader{Height: 1, ParentID: "genesis"}},
	)
	var activeQM *QueryManager
	var relayChitReady chan struct{}
	var relayDeliveryCount atomic.Int32
	tr := &relayMockTransport{
		peers:   []types.NodeID{"n1", "n2", "n3", "n4", "n5", "n6", "n7"},
		healthy: map[types.NodeID]bool{"n2": true, "n3": true},
		onPullRelay: func(relay, target types.NodeID, msg types.Message) error {
			if msg.Type != types.MsgPullQuery {
				t.Errorf("relay must only forward MsgPullQuery, got %v", msg.Type)
			}
			if relay == "n0" || relay == target || target == "n0" {
				t.Errorf("relay endpoints not pairwise distinct: self=n0 relay=%s target=%s", relay, target)
			}
			chit := formalMakeSignedChit(target, "n0", keys[target], msg.RequestID, msg.Height, "block-1-a", "genesis", 0, msg.VRFSeed, msg.SeqID, msg.QueryNonce)
			activeQM.HandleChit(chit)
			                                                                                                            
			activeQM.HandleChit(chit)
			relayDeliveryCount.Add(1)
			close(relayChitReady)
			return nil
		},
	}
	qm := NewQueryManager("n0", tr, store, eng, &baseCfg, NewEventBus(), logs.NewNodeLogger("relay-51025", 0))
	qm.SetLivenessTracker(tracker)
	activeQM = qm

	var curPoll *Poll
	var curNonce []byte
	var curVRF []byte
	var prev formalRelayModelState
	for idx, raw := range trace.States {
		st, err := decodeFormalRelayState(raw)
		if err != nil {
			t.Fatalf("step %d decode: %v", idx, err)
		}
		if idx == 0 {
			prev = st
			continue
		}
		                                                                    
		if st.PollPhase == 1 && prev.PollPhase != 1 {
			reqID := uint32(st.PollReqID)
			seqID := uint32(st.PollRound)
			curNonce = bytes.Repeat([]byte{byte(st.PollNonce)}, SnowmanQueryNonceSize)
			curVRF = []byte(fmt.Sprintf("vrf-r%d", reqID))
			qk := eng.RegisterQueryWithSelf("n0", reqID, "block-1-a", 1, seqID, curVRF, remoteWeights, params, 1, curNonce)
			if qk == "" {
				t.Fatalf("step %d RegisterQueryWithSelf failed", idx)
			}
			curPoll = &Poll{
				requestID: reqID, blockID: "block-1-a", queryKey: qk, startTime: time.Now(),
				height: 1, vrfSeed: curVRF, seqID: seqID, queryNonce: curNonce,
				sampledPeers: []types.NodeID{"n1", "n2", "n3", "n4", "n5", "n6", "n7"},
				sampledSet:   map[types.NodeID]struct{}{"n1": {}, "n2": {}, "n3": {}, "n4": {}, "n5": {}, "n6": {}, "n7": {}},
				sampleWeights: remoteWeights,
			}
			qm.activePolls.Store(reqID, curPoll)
			                                                       
			activeCnt, outCnt := eng.GetQueryPipelineCounts(1)
			if int64(outCnt) != st.PollOutstanding || activeCnt != 1 {
				t.Fatalf("step %d pipeline=(%d,%d) want outstanding=%d", idx, activeCnt, outCnt, st.PollOutstanding)
			}
		} else if st.PollPhase == 1 && len(st.PollDeferred) > len(prev.PollDeferred) {
			                                                                    
			relayChitReady = make(chan struct{})
			qm.handleQuerySendFailure(curPoll.requestID, "n1", sender.ErrPeerHealthSkipped)
		} else if st.PollPhase == 1 && len(st.PollResponded) > len(prev.PollResponded) {
			for p := range st.PollResponded {
				if _, existed := prev.PollResponded[p]; existed || p == 0 {
					continue
				}
				peerID := formalRelayNodeID(p)
				if _, wasDeferred := prev.PollDeferred[p]; wasDeferred {
					                                                                              
					select {
					case <-relayChitReady:
					case <-time.After(2 * time.Second):
						t.Fatalf("step %d timed out waiting for relayed Chit from %s", idx, peerID)
					}
				} else {
					chit := formalMakeSignedChit(peerID, "n0", keys[peerID], curPoll.requestID, 1, "block-1-a", "genesis", 0, curVRF, curPoll.seqID, curNonce)
					qm.HandleChit(chit)
					                                                                              
					qm.HandleChit(chit)
				}
			}
		} else if st.PollPhase == 2 && prev.PollPhase == 1 {
			                                                                                             
			qm.activePolls.Delete(curPoll.requestID)
			hs := eng.GetHeightState(1)
			if int64(hs.Confidence) != st.PollConfidence || hs.Finalized != st.PollFinalized {
				t.Fatalf("step %d SnowmanEngine conf=%d fin=%v != ITF conf=%d fin=%v",
					idx, hs.Confidence, hs.Finalized, st.PollConfidence, st.PollFinalized)
			}
			_, outCnt := eng.GetQueryPipelineCounts(1)
			if int64(outCnt) != st.PollOutstanding {
				t.Fatalf("step %d outstanding=%d != ITF %d", idx, outCnt, st.PollOutstanding)
			}
		}
		                                                                              
		if st.PollPhase == 1 && !st.PollClosed && curPoll != nil {
			var count int64 = 1           
			for p := int64(1); p <= 7; p++ {
				if _, ok := curPoll.respondedPeers.Load(formalRelayNodeID(p)); ok {
					count++
				}
			}
			                                                                                       
			if len(st.PollDeferred) == 0 && count != st.PollRespondedSlots {
				t.Fatalf("step %d responded count=%d != ITF respondedSlots=%d", idx, count, st.PollRespondedSlots)
			}
		}
		prev = st
	}

	                                                                                                                         
	dedupEng := &relayMockEngine{pref: "block-1-a"}
	dedupQM := NewQueryManager("n0", tr, store, dedupEng, &baseCfg, NewEventBus(), logs.NewNodeLogger("dedup", 0))
	dedupQM.SetLivenessTracker(tracker)
	dupNonce := bytes.Repeat([]byte{0x44}, SnowmanQueryNonceSize)
	dupPoll := &Poll{
		requestID: 777, blockID: "block-1-a", queryKey: "q-dup", startTime: time.Now(),
		height: 1, vrfSeed: []byte("vrf-dup"), seqID: 7, queryNonce: dupNonce,
		sampledPeers: []types.NodeID{"n1", "n2"}, sampledSet: map[types.NodeID]struct{}{"n1": {}, "n2": {}},
		sampleWeights: map[types.NodeID]int{"n1": 1, "n2": 1},
	}
	dedupQM.activePolls.Store(dupPoll.requestID, dupPoll)
	dupChit := formalMakeSignedChit("n1", "n0", keys["n1"], 777, 1, "block-1-a", "genesis", 0, []byte("vrf-dup"), 7, dupNonce)
	dedupQM.HandleChit(dupChit)                 
	dedupQM.HandleChit(dupChit)                          
	dedupQM.HandleChit(dupChit)                         
	if dedupEng.count("n1") != 1 || dedupEng.count("n2") != 0 {
		t.Fatalf("InvRelaySingleVotePerSampledPeer violated: n1=%d n2=%d want 1/0", dedupEng.count("n1"), dedupEng.count("n2"))
	}

	if !prev.PollFinalized || !eng.GetHeightState(1).Finalized || relayDeliveryCount.Load() != 2 {
		t.Fatalf("expected 51025 relay trace to finalize via 2 relayed rounds, fin=%v relayCount=%d",
			eng.GetHeightState(1).Finalized, relayDeliveryCount.Load())
	}

	                                                                                                              
	                                                                                                      
	                                                            
	finStore := NewMemoryBlockStore()
	_, _ = finStore.Add(&types.Block{ID: "block-1-a", Header: types.BlockHeader{Height: 1, ParentID: "genesis"}})
	if err := finStore.SetFinalized(1, "block-1-a"); err != nil {
		t.Fatalf("SetFinalized: %v", err)
	}
	mutEng := &relayMockEngine{pref: "block-1-b"}
	mh := NewMessageHandler("n2", false, tr, finStore, mutEng, NewEventBus(), &baseCfg, logs.NewNodeLogger("mh-fin", 0))
	mh.SetLivenessTracker(tracker)
	mh.signer = keys["n2"]
	chitMsg, handled := mh.TryHandlePullQueryInline(types.Message{
		Type: types.MsgPullQuery, From: "n0", RequestID: 99, BlockID: "block-1-b",
		Height: 1, VRFSeed: []byte("vrf-fin"), SeqID: 1,
		QueryNonce: bytes.Repeat([]byte{0x99}, SnowmanQueryNonceSize),
	})
	if !handled || chitMsg == nil || chitMsg.PreferredID != "block-1-a" {
		t.Fatalf("InvInlineReplayIdempotence violated: finalized height 1 returned handled=%v chit=%+v want=block-1-a", handled, chitMsg)
	}
}

                                                                                            
                                                                                                 
                                                                                           
                                                                                                          
func TestFormalRelayPollAndFrontierMaliciousITF(t *testing.T) {
	path := os.Getenv("DEX_FORMAL_ITF_RELAY_MALICIOUS")
	if path == "" {
		t.Skip("set DEX_FORMAL_ITF_RELAY_MALICIOUS via formal/formal_relay_poll_frontier.ps1")
	}
	trace, err := itftrace.Load(path)
	if err != nil {
		t.Fatalf("load ITF %s: %v", path, err)
	}
	keys := formalRelaySetupKeys(t)
	tracker := formalActive8Tracker()

	                                                                        
	validPayload := []byte("signed-inner-query-bytes")
	signEnv := func(senderID, targetID types.NodeID, kind pb.QueryRelayKind, hop uint32, chainID uint64, tamperSig bool) *pb.QueryRelayEnvelope {
		env := &pb.QueryRelayEnvelope{
			Version: QueryRelayVersion, ChainId: chainID, Kind: kind,
			Sender: string(senderID), Target: string(targetID), Hop: hop, Payload: validPayload,
		}
		if err := SignQueryRelayEnvelope(env, keys[senderID]); err != nil {
			t.Fatalf("sign env: %v", err)
		}
		if tamperSig {
			env.Signature[0] ^= 0xff
		}
		return env
	}
	                                  
	if err := VerifyQueryRelayEnvelope(signEnv("n0", "n1", pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY, 0, 51025, false)); err != nil {
		t.Fatalf("valid hop=0 pull relay rejected: %v", err)
	}
	if err := VerifyQueryRelayEnvelope(signEnv("n2", "n1", pb.QueryRelayKind_QUERY_RELAY_KIND_ACCEPTED_FRONTIER, 1, 51025, false)); err != nil {
		t.Fatalf("valid hop=1 frontier relay rejected: %v", err)
	}
	                                         
	if err := VerifyQueryRelayEnvelope(signEnv("n2", "n1", pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY, 2, 51025, false)); err == nil {
		t.Fatal("InvRelayStrictOneHop violated: hop=2 envelope accepted")
	}
	                                                 
	if err := VerifyQueryRelayEnvelope(signEnv("n0", "n1", pb.QueryRelayKind_QUERY_RELAY_KIND_UNSPECIFIED, 0, 51025, false)); err == nil {
		t.Fatal("kind allowlist violated: UNSPECIFIED kind accepted")
	}
	if err := VerifyQueryRelayEnvelope(signEnv("n0", "n1", pb.QueryRelayKind(99), 0, 51025, false)); err == nil {
		t.Fatal("kind allowlist violated: unknown/PushQuery kind accepted")
	}
	                                                                                          
	if err := VerifyQueryRelayEnvelope(signEnv("n0", "n0", pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY, 0, 51025, false)); err == nil {
		t.Fatal("self-loop sender==target accepted")
	}
	if err := VerifyQueryRelayEnvelope(signEnv("n0", "n1", pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY, 0, 50120, false)); err == nil {
		t.Fatal("wrong chainID relay envelope accepted")
	}
	if err := VerifyQueryRelayEnvelope(signEnv("n0", "n1", pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY, 0, 51025, true)); err == nil {
		t.Fatal("tampered outer signature relay envelope accepted")
	}

	                                                                                                      
	                                           
	eng := &relayMockEngine{pref: "block-1-a"}
	store := NewMemoryBlockStore()
	cfg := DefaultConfig().Consensus
	qm := NewQueryManager("n0", &relayMockTransport{}, store, eng, &cfg, NewEventBus(), logs.NewNodeLogger("mal-qm", 0))
	qm.SetLivenessTracker(tracker)
	activeNonce := bytes.Repeat([]byte{0x01}, SnowmanQueryNonceSize)
	wrongNonce := bytes.Repeat([]byte{0x99}, SnowmanQueryNonceSize)
	poll := &Poll{
		requestID: 1, blockID: "block-1-a", queryKey: "q-mal", startTime: time.Now(),
		height: 1, vrfSeed: []byte("vrf-mal"), seqID: 1, queryNonce: activeNonce,
		sampledPeers: []types.NodeID{"n1", "n2"}, sampledSet: map[types.NodeID]struct{}{"n1": {}, "n2": {}},
		sampleWeights: map[types.NodeID]int{"n1": 1, "n2": 1},
	}
	qm.activePolls.Store(uint32(1), poll)

	                                                                                                       
	                                                                                                       
	signFrontierVote := func(peer types.NodeID, query AcceptedFrontierQuery, signer *utils.KeyManager, tamperSig bool) AcceptedFrontierVote {
		v := AcceptedFrontierVote{
			Peer: peer, RequestDigest: ComputeAcceptedFrontierRequestDigest(query),
			Status: AcceptedFrontierStatusOK, AcceptedHeight: 1,
			ObservedAnchorID: query.AnchorBlockID, TargetHeight: query.TargetHeight, TargetBlockID: "block-1-a",
		}
		sig, err := signer.Sign(ComputeAcceptedFrontierDigest(query, v))
		if err != nil {
			t.Fatalf("sign frontier vote: %v", err)
		}
		if tamperSig {
			sig[0] ^= 0xff
		}
		v.Signature = sig
		return v
	}

	var relayAttempt int32
	malTr := &relayMockTransport{
		peers:   []types.NodeID{"n1", "n2", "n3", "n4", "n5"},
		healthy: map[types.NodeID]bool{"n2": true, "n3": true, "n4": true, "n5": true},
		onFrontRelay: func(relay, target types.NodeID, query AcceptedFrontierQuery, cb func(AcceptedFrontierVote)) error {
			n := atomic.AddInt32(&relayAttempt, 1)
			if n == 1 {
				                                                                         
				cb(signFrontierVote(target, query, keys[target], true))
				return nil
			}
			                                                                                                                
			forged := signFrontierVote("n2", query, keys["n2"], false)
			cb(forged)
			return nil
		},
	}
	defCfg := DefaultConfig()
	sm := NewSyncManager("n0", malTr, store, &defCfg.Sync, &defCfg.Consensus, NewEventBus(), logs.NewNodeLogger("mal-sm", 0))
	sm.frontierK = 5
	sm.frontierAlpha = 4
	fQuery := AcceptedFrontierQuery{
		Requester: "n0", Nonce: bytes.Repeat([]byte{0x07}, AcceptedFrontierNonceSize),
		AnchorHeight: 0, AnchorBlockID: "genesis", TargetHeight: 1,
	}
	fRound := &frontierRound{
		sessionID: 1, query: fQuery, startedAt: time.Now(), k: 5, alpha: 4,
		sampled: map[types.NodeID]struct{}{"n1": {}, "n2": {}, "n3": {}, "n4": {}, "n5": {}},
		sampleWeights: map[types.NodeID]int{"n1": 1, "n2": 1, "n3": 1, "n4": 1, "n5": 1},
		dispatched: map[types.NodeID]struct{}{"n1": {}, "n2": {}, "n3": {}, "n4": {}, "n5": {}},
		responses: make(map[types.NodeID]AcceptedFrontierVote), supporters: make(map[types.NodeID]struct{}),
		relayTargets: map[types.NodeID]struct{}{"n1": {}}, relaySucceeded: make(map[types.NodeID]struct{}),
	}
	sm.Mu.Lock()
	sm.frontierRound = fRound
	sm.Mu.Unlock()

	                                                                                       
	for idx, raw := range trace.States {
		st, err := decodeFormalRelayState(raw)
		if err != nil {
			t.Fatalf("step %d decode: %v", idx, err)
		}
		if st.InvalidVoteCounted != 0 || len(st.FalseBlamedTargets) != 0 || st.RelayMaxObservedHop > 1 {
			t.Fatalf("step %d ITF invariant anomaly: invalid=%d blamed=%v maxHop=%d",
				idx, st.InvalidVoteCounted, st.FalseBlamedTargets, st.RelayMaxObservedHop)
		}
		switch st.MaliciousSteps {
		case 1:
			                                            
			if err := VerifyQueryRelayEnvelope(signEnv("n2", "n1", pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY, 2, 51025, false)); err == nil {
				t.Fatalf("step %d hop=2 accepted", idx)
			}
		case 2:
			                                                                                            
			qm.HandleChit(formalMakeSignedChit("n1", "n0", keys["n1"], 1, 1, "block-1-b", "genesis", 0, []byte("vrf-mal"), 1, wrongNonce))
			qm.HandleChit(formalMakeSignedChit("n1", "n7", keys["n1"], 1, 1, "block-1-b", "genesis", 0, []byte("vrf-mal"), 1, activeNonce))
			qm.HandleChit(formalMakeSignedChit("n_inactive", "n0", keys["n_inactive"], 1, 1, "block-1-b", "genesis", 0, []byte("vrf-mal"), 1, activeNonce))
			tampered := formalMakeSignedChit("n1", "n0", keys["n1"], 1, 1, "block-1-b", "genesis", 0, []byte("vrf-mal"), 1, activeNonce)
			tampered.ChitSignature[0] ^= 0xff
			qm.HandleChit(tampered)
			if eng.count("n1") != 0 || eng.count("n_inactive") != 0 {
				t.Fatalf("step %d invalid malicious Chit was counted: n1=%d inactive=%d", idx, eng.count("n1"), eng.count("n_inactive"))
			}
		case 3:
			                                                                                 
			sm.runFrontierRelay(fRound, "n1", []types.NodeID{"n2", "n3"}, malTr)
			time.Sleep(40 * time.Millisecond)
			sm.Mu.RLock()
			respLen := len(fRound.responses)
			_, trackedCnt := 0, 0
			if sm.peerRep != nil {
				_, trackedCnt = sm.peerRep.Snapshot()
			}
			n1Banned := sm.isPeerBanned("n1")
			sm.Mu.RUnlock()
			if respLen != 0 {
				t.Fatalf("step %d forged/tampered frontier response was counted: responses=%d", idx, respLen)
			}
			if n1Banned || trackedCnt != 0 {
				t.Fatalf("step %d Anti-Framing violated: malicious relay penalized honest target n1 (banned=%v tracked=%d)", idx, n1Banned, trackedCnt)
			}
		}
	}
}

                                                                                         
                                                                                       
                                                             
                                                                                                        
                                                                                                   
                                                                                                         
                                          
func TestFormalRelayPollAndFrontierFrontierBanITF(t *testing.T) {
	path := os.Getenv("DEX_FORMAL_ITF_RELAY_FRONTIER_BAN")
	if path == "" {
		t.Skip("set DEX_FORMAL_ITF_RELAY_FRONTIER_BAN via formal/formal_relay_poll_frontier.ps1")
	}
	trace, err := itftrace.Load(path)
	if err != nil {
		t.Fatalf("load ITF %s: %v", path, err)
	}
	keys := formalRelaySetupKeys(t)

	k7, a5 := ResolveSmallNetworkFrontierParams(7)
	if k7 != 7 || a5 != 5 {
		t.Fatalf("ResolveSmallNetworkFrontierParams(7) = (%d,%d), want (7,5)", k7, a5)
	}

	signVote := func(peer types.NodeID, query AcceptedFrontierQuery, status, targetID string) AcceptedFrontierVote {
		obsAnchor := query.AnchorBlockID
		accH := uint64(1)
		if status == AcceptedFrontierStatusAnchorMismatch {
			obsAnchor = "fork-anchor"
			accH = 0
			targetID = ""
		}
		v := AcceptedFrontierVote{
			Peer: peer, RequestDigest: ComputeAcceptedFrontierRequestDigest(query),
			Status: status, AcceptedHeight: accH,
			ObservedAnchorID: obsAnchor, TargetHeight: query.TargetHeight, TargetBlockID: targetID,
		}
		sig, err := keys[peer].Sign(ComputeAcceptedFrontierDigest(query, v))
		if err != nil {
			t.Fatalf("sign vote %s: %v", peer, err)
		}
		v.Signature = sig
		return v
	}

	                                                                                                                   
	store := NewMemoryBlockStore()
	var capturedQuery AcceptedFrontierQuery
	var relaySeenMu sync.Mutex
	relayedTargets := make(map[types.NodeID]int)
	tr := &relayMockTransport{
		peers:   []types.NodeID{"n1", "n2", "n3", "n4", "n5", "n6", "n7"},
		healthy: map[types.NodeID]bool{"n2": true, "n3": true, "n4": true, "n5": true},
		onFrontDirect: func(peer types.NodeID, query AcceptedFrontierQuery, _ func(AcceptedFrontierVote)) error {
			capturedQuery = query
			if peer == "n1" || peer == "n6" || peer == "n7" {
				return errors.New("direct unreachable")
			}
			return nil
		},
		onFrontRelay: func(relay, target types.NodeID, query AcceptedFrontierQuery, cb func(AcceptedFrontierVote)) error {
			relaySeenMu.Lock()
			relayedTargets[target]++
			relaySeenMu.Unlock()
			if target == "n1" {
				cb(signVote("n1", query, AcceptedFrontierStatusOK, "block-1-a"))
				return nil
			}
			return errors.New("offline")
		},
	}
	defCfg := DefaultConfig()
	sm := NewSyncManager("n0", tr, store, &defCfg.Sync, &defCfg.Consensus, NewEventBus(), logs.NewNodeLogger("fr-itf", 0))
	sm.frontierK = 7
	sm.frontierAlpha = 5
	session := &SyncSession{ID: 11, Stage: SyncStageFrontier, TargetHeight: 1, PeerAcceptedHeight: 1}
	sm.Mu.Lock()
	sm.activeSession = session
	sm.Syncing = true
	sm.Mu.Unlock()

	var prev formalRelayModelState
	for idx, raw := range trace.States {
		st, err := decodeFormalRelayState(raw)
		if err != nil {
			t.Fatalf("step %d decode: %v", idx, err)
		}
		if idx == 0 {
			prev = st
			continue
		}
		if st.FrPhase == 2 && prev.FrPhase == 0 {
			                                                                               
			if serr := sm.execFrontierStage(session); serr != nil {
				t.Fatalf("step %d execFrontierStage failed: %v", idx, serr)
			}
			                                                                                                           
			deadline := time.Now().Add(1 * time.Second)
			for time.Now().Before(deadline) {
				relaySeenMu.Lock()
				n1Relayed := relayedTargets["n1"] > 0
				relaySeenMu.Unlock()
				if n1Relayed {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			relaySeenMu.Lock()
			if relayedTargets["n1"] == 0 {
				relaySeenMu.Unlock()
				t.Fatalf("step %d expected missing-edge n1 to be relayed", idx)
			}
			relaySeenMu.Unlock()
		} else if len(st.FrResponded) > len(prev.FrResponded) {
			for p := range st.FrResponded {
				if _, existed := prev.FrResponded[p]; existed {
					continue
				}
				peerID := formalRelayNodeID(p)
				if peerID == "n1" {
					                                                                         
					sm.HandleAcceptedFrontierVote(signVote("n1", capturedQuery, AcceptedFrontierStatusOK, "block-1-a"))
				} else {
					v := signVote(peerID, capturedQuery, AcceptedFrontierStatusOK, "block-1-a")
					sm.HandleAcceptedFrontierVote(v)
					sm.HandleAcceptedFrontierVote(v)                   
				}
			}
		}
		if st.FrPhase == 3 {
			                                                                
			deadline := time.Now().Add(1 * time.Second)
			for time.Now().Before(deadline) {
				sm.Mu.RLock()
				stage := session.Stage
				tid := session.FrontierTargetID
				sm.Mu.RUnlock()
				if stage == SyncStageBlockCatchUp && tid == "block-1-a" {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			sm.Mu.RLock()
			if session.Stage != SyncStageBlockCatchUp || session.FrontierTargetID != "block-1-a" {
				t.Fatalf("step %d expected Quorum (SyncStageBlockCatchUp/block-1-a), got stage=%v target=%q",
					idx, session.Stage, session.FrontierTargetID)
			}
			sm.Mu.RUnlock()
		}
		prev = st
	}

	                                                                                     
	                                                                                                      
	var bannedRelayed atomic.Bool
	banTr := &relayMockTransport{
		peers:   []types.NodeID{"n1", "n2", "n3", "n4", "n5", "n6", "n7"},
		healthy: map[types.NodeID]bool{"n2": true, "n3": true, "n4": true, "n5": true, "n6": true},
		onFrontDirect: func(peer types.NodeID, query AcceptedFrontierQuery, _ func(AcceptedFrontierVote)) error {
			capturedQuery = query
			if peer == "n1" {
				t.Errorf("banned peer n1 must never be direct-dispatched")
				return errors.New("banned")
			}
			if peer == "n6" || peer == "n7" {
				return errors.New("offline")
			}
			return nil
		},
		onFrontRelay: func(relay, target types.NodeID, query AcceptedFrontierQuery, cb func(AcceptedFrontierVote)) error {
			if target == "n1" {
				bannedRelayed.Store(true)
			}
			return errors.New("offline")
		},
	}
	smBan := NewSyncManager("n0", banTr, store, &defCfg.Sync, &defCfg.Consensus, NewEventBus(), logs.NewNodeLogger("fr-ban", 0))
	smBan.frontierK = 7
	smBan.frontierAlpha = 5
	for i := 0; i < peerBanFailThreshold; i++ {
		smBan.recordPeerFailure("n1", "ban-n1")
	}
	if !smBan.isPeerBanned("n1") {
		t.Fatal("expected n1 to be banned")
	}
	banSess := &SyncSession{ID: 12, Stage: SyncStageFrontier, TargetHeight: 1, PeerAcceptedHeight: 1}
	smBan.Mu.Lock()
	smBan.activeSession = banSess
	smBan.Syncing = true
	smBan.Mu.Unlock()
	                                                                                              
	                                                                                               
	                                                                                                          
	for i := 0; i < peerBanFailThreshold; i++ {
		smBan.recordPeerFailure("n6", "ban-n6")
		smBan.recordPeerFailure("n7", "ban-n7")
	}
	if serr := smBan.execFrontierStage(banSess); serr == nil {
		t.Fatal("InvRelayBanAbstentionPreserved violated: round with 3 banned peers (4<5) must abort without shrinking K=7")
	}
	time.Sleep(30 * time.Millisecond)
	if bannedRelayed.Load() {
		t.Fatal("InvRelayBanAbstentionPreserved violated: banned peer n1 was relayed!")
	}

	                                                                                                                    
	smBan2 := NewSyncManager("n0", &relayMockTransport{
		peers:   []types.NodeID{"n1", "n2", "n3", "n4", "n5", "n6", "n7"},
		healthy: map[types.NodeID]bool{"n2": true, "n3": true, "n4": true, "n5": true, "n6": true},
		onFrontDirect: func(peer types.NodeID, query AcceptedFrontierQuery, _ func(AcceptedFrontierVote)) error {
			capturedQuery = query
			if peer == "n7" {
				return errors.New("offline")
			}
			return nil
		},
		onFrontRelay: func(relay, target types.NodeID, _ AcceptedFrontierQuery, _ func(AcceptedFrontierVote)) error {
			if target == "n1" {
				t.Errorf("banned n1 relayed during active round")
			}
			return errors.New("offline")
		},
	}, store, &defCfg.Sync, &defCfg.Consensus, NewEventBus(), logs.NewNodeLogger("fr-ban2", 0))
	smBan2.frontierK = 7
	smBan2.frontierAlpha = 5
	for i := 0; i < peerBanFailThreshold; i++ {
		smBan2.recordPeerFailure("n1", "ban-n1")
	}
	banSess2 := &SyncSession{ID: 13, Stage: SyncStageFrontier, TargetHeight: 1, PeerAcceptedHeight: 1}
	smBan2.Mu.Lock()
	smBan2.activeSession = banSess2
	smBan2.Syncing = true
	smBan2.Mu.Unlock()
	if serr := smBan2.execFrontierStage(banSess2); serr != nil {
		t.Fatalf("execFrontierStage banSess2 failed: %v", serr)
	}
	                                                                                 
	smBan2.HandleAcceptedFrontierVote(signVote("n1", capturedQuery, AcceptedFrontierStatusOK, "block-1-a"))
	smBan2.Mu.Lock()
	if _, counted := smBan2.frontierRound.responses["n1"]; counted {
		smBan2.Mu.Unlock()
		t.Fatal("InvRelayBanAbstentionPreserved violated: banned peer n1 vote was counted")
	}
	smBan2.frontierRound.stopRelayTimerLocked()
	smBan2.Mu.Unlock()

	                                                                                           
	cQuery := AcceptedFrontierQuery{
		Requester: "n0", Nonce: bytes.Repeat([]byte{0x55}, AcceptedFrontierNonceSize),
		AnchorHeight: 0, AnchorBlockID: "genesis", TargetHeight: 1,
	}
	dispatched := map[types.NodeID]struct{}{"n1": {}, "n2": {}, "n3": {}, "n4": {}, "n5": {}}
	weights := map[types.NodeID]int{"n1": 1, "n2": 1, "n3": 1, "n4": 1, "n5": 1}
	resps := map[types.NodeID]AcceptedFrontierVote{}
	for _, p := range []types.NodeID{"n1", "n2", "n3", "n4"} {
		trOut := applyVerifiedFrontierVote(frontierVoteTransitionInput{
			query: cQuery, alpha: 5, roundStarted: true, dispatched: dispatched,
			sampleWeights: weights, responses: resps,
			vote: signVote(p, cQuery, AcceptedFrontierStatusAnchorMismatch, ""),
		})
		if !trOut.accepted || trOut.decision != frontierVotePending {
			t.Fatalf("conflict vote %s unexpected transition: %+v", p, trOut)
		}
		resps = trOut.responses
	}
	trFinal := applyVerifiedFrontierVote(frontierVoteTransitionInput{
		query: cQuery, alpha: 5, roundStarted: true, dispatched: dispatched,
		sampleWeights: weights, responses: resps,
		vote: signVote("n5", cQuery, AcceptedFrontierStatusAnchorMismatch, ""),
	})
	if trFinal.decision != frontierVoteConflict || trFinal.conflictTotal != 5 {
		t.Fatalf("InvRelayThresholdAndConflictPrecedence violated: decision=%v conflict=%d", trFinal.decision, trFinal.conflictTotal)
	}
}

                                                                                                 
                                                       
                                                                                                 
                                                                                  
                                                                                              
                                                                                                           
func TestFormalRelayPollAndFrontierDeferredAbstentionITF(t *testing.T) {
	path := os.Getenv("DEX_FORMAL_ITF_RELAY_DEFERRED_ABST")
	if path == "" {
		t.Skip("set DEX_FORMAL_ITF_RELAY_DEFERRED_ABST via formal/formal_relay_poll_frontier.ps1")
	}
	trace, err := itftrace.Load(path)
	if err != nil {
		t.Fatalf("load ITF %s: %v", path, err)
	}
	keys := formalRelaySetupKeys(t)
	tracker := formalActive8Tracker()

	baseCfg := dynamicParamsTestBase()
	baseCfg.Beta = 2
	baseCfg.QueryTimeout = 10 * time.Second
	params := ResolveSmallNetworkExactParams(baseCfg, 8)
	remoteWeights := map[types.NodeID]int{"n1": 1, "n2": 1, "n3": 1, "n4": 1, "n5": 1, "n6": 1, "n7": 1}

	                                                                                
	eng, store := newProductionSnowballTestEngine(t, baseCfg,
		&types.Block{ID: "block-1-a", Header: types.BlockHeader{Height: 1, ParentID: "genesis"}},
	)
	relayGates := []chan struct{}{make(chan struct{}), make(chan struct{})}
	relayDone := []chan struct{}{make(chan struct{}), make(chan struct{})}
	var attemptIdx atomic.Int32
	tr := &relayMockTransport{
		peers:   []types.NodeID{"n1", "n2", "n3", "n4", "n5", "n6", "n7"},
		healthy: map[types.NodeID]bool{"n2": true, "n3": true},
		onPullRelay: func(relay, target types.NodeID, msg types.Message) error {
			i := int(attemptIdx.Add(1) - 1)
			if i < len(relayGates) {
				<-relayGates[i]
				defer close(relayDone[i])
			}
			return errors.New("relay target unreachable")
		},
	}
	qm := NewQueryManager("n0", tr, store, eng, &baseCfg, NewEventBus(), logs.NewNodeLogger("def-abst", 0))
	qm.SetLivenessTracker(tracker)

	var curPoll *Poll
	var curNonce []byte
	var prev formalRelayModelState
	for idx, raw := range trace.States {
		st, err := decodeFormalRelayState(raw)
		if err != nil {
			t.Fatalf("step %d decode: %v", idx, err)
		}
		if idx == 0 {
			prev = st
			continue
		}
		if st.PollPhase == 1 && prev.PollPhase == 0 {
			curNonce = bytes.Repeat([]byte{0x11}, SnowmanQueryNonceSize)
			qk := eng.RegisterQueryWithSelf("n0", 1, "block-1-a", 1, 0, []byte("vrf-def"), remoteWeights, params, 1, curNonce)
			curPoll = &Poll{
				requestID: 1, blockID: "block-1-a", queryKey: qk, startTime: time.Now(),
				height: 1, vrfSeed: []byte("vrf-def"), seqID: 0, queryNonce: curNonce,
				sampledPeers: []types.NodeID{"n1", "n2", "n3", "n4", "n5", "n6", "n7"},
				sampledSet:   map[types.NodeID]struct{}{"n1": {}, "n2": {}, "n3": {}, "n4": {}, "n5": {}, "n6": {}, "n7": {}},
				sampleWeights: remoteWeights,
			}
			qm.activePolls.Store(uint32(1), curPoll)
		} else if len(st.PollDeferred) > len(prev.PollDeferred) {
			qm.handleQuerySendFailure(1, "n1", sender.ErrPeerHealthSkipped)
			if _, settled := curPoll.respondedPeers.Load(types.NodeID("n1")); settled {
				t.Fatalf("step %d n1 should be deferred during relay attempts, not immediately settled", idx)
			}
		} else if st.PollRelayAttempts[1] > prev.PollRelayAttempts[1] {
			stepAttempt := int(st.PollRelayAttempts[1] - 1)
			close(relayGates[stepAttempt])
			select {
			case <-relayDone[stepAttempt]:
			case <-time.After(2 * time.Second):
				t.Fatalf("step %d relay attempt %d did not complete", idx, stepAttempt)
			}
			if _, settledInITF := st.PollFallbackSettled[1]; settledInITF {
				                                                                                          
				deadline := time.Now().Add(1 * time.Second)
				for time.Now().Before(deadline) {
					if _, settled := curPoll.respondedPeers.Load(types.NodeID("n1")); settled {
						break
					}
					time.Sleep(5 * time.Millisecond)
				}
				if _, settled := curPoll.respondedPeers.Load(types.NodeID("n1")); !settled {
					t.Fatalf("step %d PropDeferredAbstentionNoHang violated: n1 hung without synthetic abstention after 2 failed relays", idx)
				}
			}
		} else if st.PollPhase == 1 && len(st.PollResponded) > len(prev.PollResponded) {
			for p := range st.PollResponded {
				if _, existed := prev.PollResponded[p]; existed || p == 0 {
					continue
				}
				peerID := formalRelayNodeID(p)
				                                                                                                
				qm.HandleChit(formalMakeSignedChit(peerID, "n0", keys[peerID], 1, 1, "", "genesis", 0, []byte("vrf-def"), 0, curNonce))
			}
		} else if st.PollPhase == 2 && prev.PollPhase == 1 {
			qm.activePolls.Delete(uint32(1))
			_, outCnt := eng.GetQueryPipelineCounts(1)
			if outCnt != 0 || int64(outCnt) != st.PollOutstanding {
				t.Fatalf("step %d PropDeferredAbstentionNoHang violated: outstandingQueries=%d want=0", idx, outCnt)
			}
		}
		prev = st
	}

	                                                                                                        
	zeroEng := &relayMockEngine{pref: "block-1-a"}
	zeroTr := &relayMockTransport{peers: []types.NodeID{"n1", "n2", "n3"}, healthy: map[types.NodeID]bool{}}
	zeroQM := NewQueryManager("n0", zeroTr, store, zeroEng, &baseCfg, NewEventBus(), logs.NewNodeLogger("zero-rel", 0))
	zeroQM.SetLivenessTracker(tracker)
	zPoll := &Poll{
		requestID: 55, blockID: "block-1-a", queryKey: "q-zero", startTime: time.Now(),
		height: 1, vrfSeed: []byte("vrf-z"), seqID: 1, queryNonce: bytes.Repeat([]byte{0x22}, SnowmanQueryNonceSize),
		sampledPeers: []types.NodeID{"n1"}, sampledSet: map[types.NodeID]struct{}{"n1": {}},
		sampleWeights: map[types.NodeID]int{"n1": 1},
	}
	zeroQM.activePolls.Store(uint32(55), zPoll)
	zeroQM.handleQuerySendFailure(55, "n1", sender.ErrPeerHealthSkipped)
	if zeroEng.count("n1") != 1 || zeroEng.last("n1") != "" {
		t.Fatalf("PropDeferredAbstentionNoHang violated: 0-relay fallback count=%d last=%q want 1/empty", zeroEng.count("n1"), zeroEng.last("n1"))
	}

	                                                                                                                         
	raceEng := &relayMockEngine{pref: "block-1-a"}
	raceGate := make(chan struct{})
	raceDone := make(chan struct{})
	raceTr := &relayMockTransport{
		peers:   []types.NodeID{"n1", "n2"},
		healthy: map[types.NodeID]bool{"n2": true},
		onPullRelay: func(relay, target types.NodeID, msg types.Message) error {
			<-raceGate
			defer close(raceDone)
			return errors.New("relay failed after async arrival")
		},
	}
	raceQM := NewQueryManager("n0", raceTr, store, raceEng, &baseCfg, NewEventBus(), logs.NewNodeLogger("race-rel", 0))
	raceQM.SetLivenessTracker(tracker)
	raceNonce := bytes.Repeat([]byte{0x33}, SnowmanQueryNonceSize)
	racePoll := &Poll{
		requestID: 66, blockID: "block-1-a", queryKey: "q-race", startTime: time.Now(),
		height: 1, vrfSeed: []byte("vrf-r"), seqID: 1, queryNonce: raceNonce,
		sampledPeers: []types.NodeID{"n1", "n2"}, sampledSet: map[types.NodeID]struct{}{"n1": {}, "n2": {}},
		sampleWeights: map[types.NodeID]int{"n1": 1, "n2": 1},
	}
	raceQM.activePolls.Store(uint32(66), racePoll)
	raceQM.handleQuerySendFailure(66, "n1", sender.ErrPeerHealthSkipped)
	                                                  
	raceQM.HandleChit(formalMakeSignedChit("n1", "n0", keys["n1"], 66, 1, "block-1-a", "genesis", 0, []byte("vrf-r"), 1, raceNonce))
	close(raceGate)
	<-raceDone
	time.Sleep(30 * time.Millisecond)
	if raceEng.count("n1") != 1 || raceEng.last("n1") != "block-1-a" {
		t.Fatalf("async-vs-relay race violated single vote: count=%d last=%q want 1/block-1-a", raceEng.count("n1"), raceEng.last("n1"))
	}
	_ = sha256.Size
}
