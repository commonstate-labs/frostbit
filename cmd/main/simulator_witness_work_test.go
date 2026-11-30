package main

import (
	"strconv"
	"testing"

	"dex/pb"
)

func TestSimulatorVotesFollowIndependentActiveRounds(t *testing.T) {
	req := &pb.RechargeRequest{
		RequestId: "req", Status: pb.RechargeRequestStatus_RECHARGE_VOTING, Round: 2,
		SelectedWitnesses: []string{"alice", "bob"},
		Votes:             []*pb.WitnessVote{{WitnessAddress: "alice", Round: 1}, {WitnessAddress: "bob", Round: 2}},
	}
	requests := []*pb.RechargeRequest{req}
	alice := activeSimulatorVotes(requests, "alice", map[string]uint32{"finished": 2, "req": 1})
	bob := activeSimulatorVotes(requests, "bob", nil)
	if len(alice) != 0 || len(bob) != 1 || bob["req"] != 2 {
		t.Fatalf("wrong live votes alice=%v bob=%v", alice, bob)
	}
	alice["req"] = req.Round
	if got := activeSimulatorVotes(requests, "alice", alice); len(got) != 1 || got["req"] != 2 {
		t.Fatalf("lost current admission: %v", got)
	}
	req.SelectedWitnesses = []string{"bob"}
	if got := activeSimulatorVotes(requests, "alice", alice); len(got) != 0 {
		t.Fatalf("retained replaced witness: %v", got)
	}
	req.Status = pb.RechargeRequestStatus_RECHARGE_FINALIZED
	if got := activeSimulatorVotes(requests, "bob", bob); len(got) != 0 {
		t.Fatalf("retained finalized request: %v", got)
	}
}

func TestSimulatorChallengesRetryAndExpire(t *testing.T) {
	var schedule simulatorChallenges
	for round := 0; round < 100; round++ {
		requests := make([]*pb.RechargeRequest, 3)
		for i := range requests {
			requests[i] = &pb.RechargeRequest{RequestId: strconv.Itoa(3*round + i), Status: pb.RechargeRequestStatus_RECHARGE_CHALLENGE_PERIOD}
		}
		schedule.retain(requests)
		if len(schedule.pending) != 0 {
			t.Fatal("retained historical work")
		}
		for i, req := range requests {
			if got := schedule.due(req.RequestId); got != (i == 2) {
				t.Fatalf("unexpected selection for index %d", i)
			}
		}
		                                                                         
		                                                                      
		schedule.retain(requests)
		id := requests[2].RequestId
		if !schedule.due(id) || schedule.due(requests[0].RequestId) {
			t.Fatal("lost selected challenge or re-counted skipped request")
		}
		schedule.pending[id] = false
		if schedule.due(id) {
			t.Fatal("duplicated admitted challenge")
		}
	}
}
