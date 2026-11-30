package main

import (
	"testing"

	"dex/keys"
	"dex/pb"
	"dex/vm"
	"dex/witness"

	"google.golang.org/protobuf/proto"
)

                                                                                                                               
func TestSimulatedWitnessVotesPassVMEvidenceAdmission(t *testing.T) {
	for _, chain := range []string{"btc", "eth", "bnb", "base", "arb", "trx"} {
		request := &pb.RechargeRequest{RequestId: "sim-" + chain, NativeChain: chain, Status: pb.RechargeRequestStatus_RECHARGE_VOTING, DeadlineHeight: 200, SelectedWitnesses: []string{"w1", "w2", "w3", "w4"}}
		raw, err := proto.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		state := map[string][]byte{keys.KeyRechargeRequest(request.RequestId): raw}
		for _, voteType := range []pb.WitnessVoteType{pb.WitnessVoteType_VOTE_PASS, pb.WitnessVoteType_VOTE_FAIL} {
			svc := witness.NewService(witness.DefaultConfig())
			svc.LoadRequest(proto.Clone(request).(*pb.RechargeRequest))
			handler := &vm.WitnessVoteTxHandler{}
			handler.SetWitnessService(svc)
			tx := generateWitnessVoteTx("w1", request.RequestId, chain, 0, voteType, 0)
			tx.GetWitnessVoteTx().Base.TxId, tx.GetWitnessVoteTx().Base.ExecutedHeight = "sim-vote", 100
			sv := vm.NewStateView(func(key string) ([]byte, error) { return state[key], nil }, func(string) (map[string][]byte, error) { return nil, nil })
			if _, receipt, err := handler.DryRun(tx, sv); err != nil || receipt.Status != "SUCCEED" {
				t.Fatalf("%s %s simulated vote rejected: receipt=%+v err=%v", chain, voteType, receipt, err)
			}
			if vote := tx.GetWitnessVoteTx().Vote; voteType != pb.WitnessVoteType_VOTE_PASS && (vote.RechargeBlockHash != "" || vote.ReferenceBlockHeight != 0) {
				t.Fatalf("%s non-PASS vote carries evidence: %+v", chain, vote)
			}
		}
	}
}
