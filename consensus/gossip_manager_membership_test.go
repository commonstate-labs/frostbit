package consensus

import (
	"dex/config"
	"dex/interfaces"
	"dex/liveness"
	"dex/logs"
	"dex/types"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

type gossipMembershipCounter struct {
	interfaces.LivenessTracker
	calls atomic.Int64
}

func (c *gossipMembershipCounter) IsActive(address string) bool {
	c.calls.Add(1)
	return c.LivenessTracker.IsActive(address)
}

func gossipMembershipFixture(t *testing.T, address, state string) *gossipMembershipCounter {
	t.Helper()
	tracker := liveness.NewTracker(liveness.DefaultConfig())
	view := &liveness.DirectWriter{}
	if state != "unregistered" {
		joinHeight := uint64(1)
		if state == "active" {
			joinHeight = 0
		}
		if _, err := tracker.RegisterMinerAtHeight(view, address, liveness.DefaultConfig().MinStake, joinHeight); err != nil {
			t.Fatal(err)
		}
		if state == "frozen" {
			if err := tracker.RemoveMiner(view, address, 2); err != nil {
				t.Fatal(err)
			}
		}
	}
	return &gossipMembershipCounter{LivenessTracker: tracker}
}

                                                                              
                                                                               
                                                                              
type membershipServiceTransport struct {
	gossipRelayTestTransport
	serviceSent  int
	serviceCalls int
	serviceLimit int
	minerCalls   int
	minerLimit   int
	peerCount    int
}

func (t *membershipServiceTransport) BroadcastServiceGossip(_ types.Message, limit int) int {
	t.serviceCalls++
	t.serviceLimit = limit
	return t.serviceSent
}

func (t *membershipServiceTransport) SampleGossipPeers(_ types.NodeID, limit int) []types.NodeID {
	t.minerCalls++
	t.minerLimit = limit
	peers := make([]types.NodeID, 0, limit)
	for i := 0; i < limit && i < t.peerCount; i++ {
		peers = append(peers, types.NodeID(fmt.Sprintf("peer-%d", i)))
	}
	return peers
}

func membershipGossipManager(transport interfaces.Transport, tracker interfaces.LivenessTracker, fanout int) *GossipManager {
	gm := NewGossipManager("self", transport, nil, &GossipConfig{Fanout: fanout},
		&gossipRelayTestEventBus{}, logs.NewNodeLogger("gossip-membership", 0))
	gm.SetQueryManager(&QueryManager{livenessTracker: tracker})
	return gm
}

func membershipGossipBlock(id string) *types.Block {
	return &types.Block{ID: id, Header: types.BlockHeader{Height: 1, ParentID: "genesis", Proposer: "proposer"}}
}

func TestGossipLegacyRelayRequiresActiveMembershipAfterServicePropagation(t *testing.T) {
	for _, state := range []string{"unregistered", "probation", "frozen", "active", "no_tracker", "no_query_manager"} {
		t.Run(state, func(t *testing.T) {
			var tracker *gossipMembershipCounter
			if state != "no_tracker" && state != "no_query_manager" {
				tracker = gossipMembershipFixture(t, "self", state)
			}
			transport := &membershipServiceTransport{serviceSent: 1, peerCount: 20}
			gm := membershipGossipManager(transport, nil, 4)
			if tracker != nil {
				gm.queryManager.livenessTracker = tracker
			}
			if state == "no_query_manager" {
				gm.queryManager = nil
			}
			block := membershipGossipBlock("membership-" + state)
			gm.gossipBlock(block)
			gm.gossipBlock(block)
			if transport.serviceCalls != 1 || transport.serviceLimit != 2 {
				t.Fatalf("service propagation changed: calls=%d limit=%d", transport.serviceCalls, transport.serviceLimit)
			}
			if state == "active" {
				if transport.minerCalls != 1 || transport.minerLimit != 3 || transport.broadcastCount() != 1 {
					t.Fatalf("active relay changed: sample=%d limit=%d broadcasts=%d", transport.minerCalls, transport.minerLimit, transport.broadcastCount())
				}
			} else if transport.minerCalls != 0 || transport.broadcastCount() != 0 {
				t.Fatal("non-active node sampled or sent legacy miner gossip")
			}
			if tracker != nil && tracker.calls.Load() != 1 {
				t.Fatalf("membership reads=%d, want one before fanout and none on duplicate", tracker.calls.Load())
			}
		})
	}
}

func TestGossipActiveLegacyFanoutKeepsMinerFallback(t *testing.T) {
	for _, tc := range []struct{ fanout, serviceSent, wantService, wantMiner int }{
		{0, 0, 0, 0}, {1, 0, 1, 1}, {1, 1, 1, 1}, {4, 0, 2, 4}, {4, 2, 2, 2},
	} {
		t.Run(fmt.Sprintf("fanout%d-service%d", tc.fanout, tc.serviceSent), func(t *testing.T) {
			tracker := gossipMembershipFixture(t, "self", "active")
			transport := &membershipServiceTransport{serviceSent: tc.serviceSent, peerCount: 20}
			gm := membershipGossipManager(transport, tracker, tc.fanout)
			gm.gossipBlock(membershipGossipBlock("fanout"))
			if transport.serviceCalls != 1 || transport.serviceLimit != tc.wantService || transport.minerLimit != tc.wantMiner {
				t.Fatalf("service calls/limit=%d/%d miner limit=%d", transport.serviceCalls, transport.serviceLimit, transport.minerLimit)
			}
			if tc.wantMiner == 0 && (transport.minerCalls != 0 || transport.broadcastCount() != 0) {
				t.Fatal("zero fanout created legacy traffic")
			}
		})
	}
}

func TestGossipLegacyMembershipChangesApplyToNewBlocks(t *testing.T) {
	tracker := gossipMembershipFixture(t, "self", "active")
	transport := &membershipServiceTransport{peerCount: 20}
	gm := membershipGossipManager(transport, tracker, 4)
	gm.gossipBlock(membershipGossipBlock("active-before-exit"))
	view := &liveness.DirectWriter{}
	if err := tracker.RemoveMiner(view, "self", 2); err != nil {
		t.Fatal(err)
	}
	gm.gossipBlock(membershipGossipBlock("frozen-after-exit"))
	if transport.minerCalls != 1 || transport.broadcastCount() != 1 {
		t.Fatal("frozen node retained legacy relay privilege")
	}
	                                                                              
	                                                                         
	gm.queryManager.SetLivenessTracker(gossipMembershipFixture(t, "self", "active"))
	gm.gossipBlock(membershipGossipBlock("active-after-rejoin"))
	if transport.serviceCalls != 3 || transport.minerCalls != 2 || transport.broadcastCount() != 2 {
		t.Fatal("service or legacy routing failed to follow current membership")
	}
}

func TestGossipNonActiveRealTransportNeverReachesMinerDatabase(t *testing.T) {
	for _, state := range []string{"unregistered", "probation", "frozen"} {
		t.Run(state, func(t *testing.T) {
			                                                                       
			                                                                        
			rt := &RealTransport{}
			gm := membershipGossipManager(rt, gossipMembershipFixture(t, "self", state), 4)
			gm.gossipBlock(membershipGossipBlock(state))
		})
	}
}

func TestGossipLegacyGateWorkIsIndependentOfPeerCount(t *testing.T) {
	const blocks = 128
	for _, peers := range []int{19, 20, 21, 1000} {
		for _, state := range []string{"unregistered", "probation", "frozen", "active"} {
			t.Run(fmt.Sprintf("peers%d-%s", peers, state), func(t *testing.T) {
				tracker := gossipMembershipFixture(t, "self", state)
				transport := &membershipServiceTransport{peerCount: peers, serviceSent: 2}
				gm := membershipGossipManager(transport, tracker, 4)
				for i := 0; i < blocks; i++ {
					b := membershipGossipBlock(fmt.Sprintf("block-%d", i))
					gm.gossipBlock(b)
					gm.gossipBlock(b)
				}
				if tracker.calls.Load() != blocks || transport.serviceCalls != blocks {
					t.Fatalf("repeated membership/service work: reads=%d service=%d", tracker.calls.Load(), transport.serviceCalls)
				}
				wantLegacy := 0
				if state == "active" {
					wantLegacy = blocks
				}
				if transport.minerCalls != wantLegacy || transport.broadcastCount() != wantLegacy {
					t.Fatalf("legacy sample/send=%d/%d want=%d", transport.minerCalls, transport.broadcastCount(), wantLegacy)
				}
			})
		}
	}
}

func TestHandleGossipNonActiveStillAdmitsBlock(t *testing.T) {
	transport := &gossipRelayTestTransport{}
	store := &gossipRelayTestStore{blocks: make(map[string]*types.Block)}
	events := &gossipRelayTestEventBus{}
	gm := NewGossipManager("self", transport, store, &GossipConfig{Fanout: 4}, events, logs.NewNodeLogger(t.Name(), 0))
	gm.SetQueryManager(&QueryManager{livenessTracker: gossipMembershipFixture(t, "self", "probation")})
	gm.SetProposalManager(mustNewProposalManagerWithProposer(t, "self", transport, store,
		&NodeConfig{ProposalInterval: time.Hour}, events, nil, config.WindowConfig{}, logs.NewNodeLogger(t.Name(), 0)))
	block := membershipGossipBlock("probation-received-block")
	gm.HandleGossip(types.Message{Type: types.MsgGossip, From: "proposer", Block: block})
	store.mu.Lock()
	_, admitted := store.blocks[block.ID]
	store.mu.Unlock()
	if !admitted {
		t.Fatal("non-active node stopped admitting received blocks")
	}
	deadline := time.Now().Add(time.Second)
	for {
		gm.mu.RLock()
		done := gm.relayedBlocks[block.ID]
		gm.mu.RUnlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("asynchronous relay did not execute")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if transport.broadcastCount() != 0 {
		t.Fatal("received block triggered unauthorized legacy relay")
	}
}
