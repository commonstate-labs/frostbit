package vm_test

import (
	"strings"
	"testing"

	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/vm"
	"dex/witness"

	"google.golang.org/protobuf/proto"
)

func evidenceVoteDryRun(t *testing.T, chain string, vote *pb.WitnessVote) ([]vm.WriteOp, *vm.Receipt, *witness.Service) {
	t.Helper()
	db := NewMockDB()
	request := &pb.RechargeRequest{
		RequestId: "request-evidence", NativeChain: chain, Status: pb.RechargeRequestStatus_RECHARGE_VOTING,
		DeadlineHeight: 200, SelectedWitnesses: []string{"w1", "w2", "w3", "w4", "w5"},
	}
	putWitnessSecurityState(t, db, keys.KeyRechargeRequest(request.RequestId), request)
	svc := witness.NewService(witness.DefaultConfig())
	svc.LoadRequest(proto.Clone(request).(*pb.RechargeRequest))
	handler := &vm.WitnessVoteTxHandler{}
	handler.SetWitnessService(svc)
	vote.RequestId, vote.WitnessAddress = request.RequestId, "w1"
	tx := &pb.AnyTx{Content: &pb.AnyTx_WitnessVoteTx{WitnessVoteTx: &pb.WitnessVoteTx{
		Base: &pb.BaseMessage{TxId: "evidence-vote", FromAddress: "w1", ExecutedHeight: 100}, Vote: vote,
	}}}
	sv := vm.NewStateView(db.Get, db.Scan)
	before, revision := len(db.data), sv.Revision()
	ops, receipt, err := handler.DryRun(tx, sv)
	if err != nil {
		t.Fatalf("evidence admission must not abort the block: %v", err)
	}
	if receipt.Status == "FAILED" && (sv.Revision() != revision || len(db.data) != before) {
		t.Fatalf("rejected vote mutated state: revision=%d keys=%d->%d", sv.Revision(), before, len(db.data))
	}
	return ops, receipt, svc
}

func TestWitnessPassVoteRequiresCanonicalDeepEvidence(t *testing.T) {
	for _, chain := range []string{"btc", "eth", "trx"} {
		k := protocol.RechargeEvidenceDepthK(chain)
		valid := func() *pb.WitnessVote {
			return vm.WithPassEvidenceForTest(&pb.WitnessVote{VoteType: pb.WitnessVoteType_VOTE_PASS}, chain)
		}
		rejected := map[string]func(*pb.WitnessVote){
			"missing all fields":     func(v *pb.WitnessVote) { *v = pb.WitnessVote{VoteType: pb.WitnessVoteType_VOTE_PASS} },
			"missing recharge hash":  func(v *pb.WitnessVote) { v.RechargeBlockHash = "" },
			"missing reference hash": func(v *pb.WitnessVote) { v.ReferenceBlockHash = "" },
			"zero recharge height":   func(v *pb.WitnessVote) { v.RechargeBlockHeight = 0 },
			"depth K-1":              func(v *pb.WitnessVote) { v.ReferenceBlockHeight = v.RechargeBlockHeight + k - 2 },
			"reference below block":  func(v *pb.WitnessVote) { v.ReferenceBlockHeight = v.RechargeBlockHeight - 1 },
			"uppercase hash":         func(v *pb.WitnessVote) { v.RechargeBlockHash = strings.ToUpper(v.RechargeBlockHash) },
			"short reference hash":   func(v *pb.WitnessVote) { v.ReferenceBlockHash = v.ReferenceBlockHash[:len(v.ReferenceBlockHash)-2] },
			"prefix alias": func(v *pb.WitnessVote) {
				if strings.HasPrefix(v.RechargeBlockHash, "0x") {
					v.RechargeBlockHash = strings.TrimPrefix(v.RechargeBlockHash, "0x")
				} else {
					v.RechargeBlockHash = "0x" + v.RechargeBlockHash
				}
			},
		}
		for name, mutate := range rejected {
			t.Run(chain+"/"+name, func(t *testing.T) {
				vote := valid()
				mutate(vote)
				ops, receipt, svc := evidenceVoteDryRun(t, chain, vote)
				if receipt.Status != "FAILED" || len(ops) != 0 {
					t.Fatalf("invalid evidence accepted: ops=%d receipt=%+v", len(ops), receipt)
				}
				if stored, err := svc.GetRequest("request-evidence"); err != nil || len(stored.Votes) != 0 || stored.PassCount != 0 {
					t.Fatalf("rejected vote reached witness service: %+v err=%v", stored, err)
				}
			})
		}
		for _, depth := range []uint64{k, k + 1} {
			vote := valid()
			vote.ReferenceBlockHeight = vote.RechargeBlockHeight + depth - 1
			ops, receipt, _ := evidenceVoteDryRun(t, chain, vote)
			if receipt.Status != "SUCCEED" || len(ops) == 0 {
				t.Fatalf("%s depth=%d rejected: %+v", chain, depth, receipt)
			}
			var stored pb.WitnessVote
			for _, op := range ops {
				if op.Key == keys.KeyWitnessVote("request-evidence", "w1") {
					if err := proto.Unmarshal(op.Value, &stored); err != nil {
						t.Fatal(err)
					}
				}
			}
			if stored.RechargeBlockHash != vote.RechargeBlockHash || stored.ReferenceBlockHeight != vote.ReferenceBlockHeight {
				t.Fatalf("%s stored vote lost evidence: %+v", chain, &stored)
			}
		}
	}
}

func TestWitnessPassVoteRejectsUnsupportedChainAndNonPassNeedsNoEvidence(t *testing.T) {
	vote := vm.WithPassEvidenceForTest(&pb.WitnessVote{VoteType: pb.WitnessVoteType_VOTE_PASS}, "btc")
	if ops, receipt, _ := evidenceVoteDryRun(t, "doge", vote); receipt.Status != "FAILED" || len(ops) != 0 {
		t.Fatalf("unsupported chain accepted PASS evidence: %+v", receipt)
	}
	for _, voteType := range []pb.WitnessVoteType{pb.WitnessVoteType_VOTE_FAIL, pb.WitnessVoteType_VOTE_ABSTAIN} {
		if ops, receipt, _ := evidenceVoteDryRun(t, "btc", &pb.WitnessVote{VoteType: voteType}); receipt.Status != "SUCCEED" || len(ops) == 0 {
			t.Fatalf("%s vote without evidence rejected: %+v", voteType, receipt)
		}
	}
}

type chainBoundStateView struct {
	vm.StateView
	chainID uint64
}

func (v chainBoundStateView) NetworkChainID() uint64 { return v.chainID }

func evidenceVoteDryRunAt(t *testing.T, viewChainID, txChainID, createHeight, execHeight uint64, chain string, vote *pb.WitnessVote) ([]vm.WriteOp, *vm.Receipt) {
	t.Helper()
	db := NewMockDB()
	request := &pb.RechargeRequest{
		RequestId: "request-evidence", NativeChain: chain, Status: pb.RechargeRequestStatus_RECHARGE_VOTING,
		CreateHeight: createHeight, DeadlineHeight: execHeight + 100, SelectedWitnesses: []string{"w1", "w2", "w3", "w4", "w5"},
	}
	putWitnessSecurityState(t, db, keys.KeyRechargeRequest(request.RequestId), request)
	svc := witness.NewService(witness.DefaultConfig())
	svc.LoadRequest(proto.Clone(request).(*pb.RechargeRequest))
	handler := &vm.WitnessVoteTxHandler{}
	handler.SetWitnessService(svc)
	vote.RequestId, vote.WitnessAddress = request.RequestId, "w1"
	tx := &pb.AnyTx{Content: &pb.AnyTx_WitnessVoteTx{WitnessVoteTx: &pb.WitnessVoteTx{
		Base: &pb.BaseMessage{TxId: "evidence-vote", FromAddress: "w1", ChainId: txChainID, ExecutedHeight: execHeight}, Vote: vote,
	}}}
	var sv vm.StateView = vm.NewStateView(db.Get, db.Scan)
	if viewChainID != 0 {
		sv = chainBoundStateView{StateView: sv, chainID: viewChainID}
	}
	ops, receipt, err := handler.DryRun(tx, sv)
	if err != nil {
		t.Fatalf("evidence admission must not abort the block: %v", err)
	}
	return ops, receipt
}

func TestWitnessPassVoteActivationHeightSwitch(t *testing.T) {
	act := protocol.ProductionFinalizedEvidenceDepthHeight
	mkVote := func(chain string, depth uint64) *pb.WitnessVote {
		v := vm.WithPassEvidenceForTest(&pb.WitnessVote{VoteType: pb.WitnessVoteType_VOTE_PASS}, chain)
		v.RechargeBlockHeight = 100
		if depth == 0 {
			v.ReferenceBlockHeight = 99
		} else {
			v.ReferenceBlockHeight = 100 + depth - 1
		}
		return v
	}
	                                                                                                                                
	for _, chain := range []string{"eth", "bnb", "arb"} {
		if ops, r := evidenceVoteDryRunAt(t, protocol.ProductionChainID, protocol.ProductionChainID, act-10, act-1, chain, mkVote(chain, 1)); r.Status != "FAILED" || len(ops) != 0 {
			t.Fatalf("%s pre-activation accepted depth=1: %+v", chain, r)
		}
		if ops, r := evidenceVoteDryRunAt(t, protocol.ProductionChainID, protocol.ProductionChainID, act-10, act-1, chain, mkVote(chain, 63)); r.Status != "FAILED" || len(ops) != 0 {
			t.Fatalf("%s pre-activation accepted depth=63: %+v", chain, r)
		}
		if ops, r := evidenceVoteDryRunAt(t, protocol.ProductionChainID, protocol.ProductionChainID, act-10, act-1, chain, mkVote(chain, 64)); r.Status != "SUCCEED" || len(ops) == 0 {
			t.Fatalf("%s pre-activation rejected depth=64: %+v", chain, r)
		}
		                                                                                                 
		if ops, r := evidenceVoteDryRunAt(t, protocol.ProductionChainID, protocol.ProductionChainID, act-10, act, chain, mkVote(chain, 1)); r.Status != "SUCCEED" || len(ops) == 0 {
			t.Fatalf("%s at activation rejected depth=1: %+v", chain, r)
		}
		if ops, r := evidenceVoteDryRunAt(t, protocol.ProductionChainID, protocol.ProductionChainID, act-10, act, chain, mkVote(chain, 0)); r.Status != "FAILED" || len(ops) != 0 {
			t.Fatalf("%s at activation accepted inverted heights: %+v", chain, r)
		}
		                                                                     
		if ops, r := evidenceVoteDryRunAt(t, protocol.ProductionChainID, protocol.Local20ChainID, act-10, act-1, chain, mkVote(chain, 1)); r.Status != "FAILED" || len(ops) != 0 {
			t.Fatalf("%s forged Base.ChainId bypassed view chainID: %+v", chain, r)
		}
	}
	                                                        
	for chain, k := range map[string]uint64{"base": 64, "btc": 2, "trx": 20} {
		if ops, r := evidenceVoteDryRunAt(t, protocol.ProductionChainID, protocol.ProductionChainID, act, act, chain, mkVote(chain, k-1)); r.Status != "FAILED" || len(ops) != 0 {
			t.Fatalf("%s post-activation accepted K-1: %+v", chain, r)
		}
		if ops, r := evidenceVoteDryRunAt(t, protocol.ProductionChainID, protocol.ProductionChainID, act, act, chain, mkVote(chain, k)); r.Status != "SUCCEED" || len(ops) == 0 {
			t.Fatalf("%s post-activation rejected K: %+v", chain, r)
		}
	}
	                                                      
	if ops, r := evidenceVoteDryRunAt(t, protocol.Local20ChainID, protocol.Local20ChainID, 1, 1, "eth", mkVote("eth", 1)); r.Status != "SUCCEED" || len(ops) == 0 {
		t.Fatalf("local20 eth depth=1 rejected: %+v", r)
	}
	if ops, r := evidenceVoteDryRunAt(t, protocol.Local20ChainID, protocol.Local20ChainID, 1, 1, "base", mkVote("base", 63)); r.Status != "FAILED" || len(ops) != 0 {
		t.Fatalf("local20 base depth=63 accepted: %+v", r)
	}
}
