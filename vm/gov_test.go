package vm

import (
	"crypto/sha256"
	"dex/assetid"
	"dex/future"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
	"dex/txverify"
	"dex/utils"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"testing"

	"google.golang.org/protobuf/proto"
)

func govTestAddr(i int) string {
	return fmt.Sprintf("0x%040x", i+1)
}

func seedGovActiveMiner(t *testing.T, sv StateView, idx uint32, addr string, state liveness.MinerState, matured uint64) {
	t.Helper()
	accRaw, err := proto.Marshal(&pb.Account{Address: addr, Index: uint64(idx), IsMiner: true})
	if err != nil {
		t.Fatal(err)
	}
	sv.Set(keys.KeyAccount(addr), accRaw)
	rec := &liveness.MinerInfo{
		Index:        idx,
		Address:      addr,
		State:        state,
		Stake:        matured,
		MaturedStake: matured,
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	sv.Set(keys.KeyLivenessMiner(idx), raw)
}

func newGovTestView(chainID, height uint64) *overlayStateView {
	sv := newMemStateView().(*overlayStateView)
	sv.BindNetworkChainID(chainID)
	sv.BindExecutionHeight(height)
	return sv
}

func makeGovProposalTx(txID, from string, chainID, height uint64, title string, changes []*pb.GovParamChange) *pb.AnyTx {
	return &pb.AnyTx{
		Content: &pb.AnyTx_GovProposalTx{
			GovProposalTx: &pb.GovProposalTx{
				Base: &pb.BaseMessage{
					TxId:           txID,
					FromAddress:    from,
					ChainId:        chainID,
					ExecutedHeight: height,
					Fee:            "1000",
				},
				Title:   title,
				Changes: changes,
			},
		},
	}
}

func makeGovVoteTx(txID, from string, chainID, height, proposalID uint64, opt pb.GovVoteOption) *pb.AnyTx {
	return &pb.AnyTx{
		Content: &pb.AnyTx_GovVoteTx{
			GovVoteTx: &pb.GovVoteTx{
				Base: &pb.BaseMessage{
					TxId:           txID,
					FromAddress:    from,
					ChainId:        chainID,
					ExecutedHeight: height,
					Fee:            "1000",
				},
				ProposalId: proposalID,
				Option:     opt,
			},
		},
	}
}

func loadTestGovProposal(t *testing.T, sv StateView, id uint64, archived bool) *pb.GovProposal {
	t.Helper()
	k := keys.KeyGovProposal(id)
	if archived {
		k = keys.KeyArchiveGovProposal(id)
	}
	raw, ok, err := sv.Get(k)
	if err != nil || !ok {
		t.Fatalf("missing proposal %d (archived=%v): ok=%v err=%v", id, archived, ok, err)
	}
	var p pb.GovProposal
	if err := proto.Unmarshal(raw, &p); err != nil {
		t.Fatalf("unmarshal proposal %d: %v", id, err)
	}
	return &p
}

func TestGovPreActivationAndChainIsolation(t *testing.T) {
	propH := &GovProposalTxHandler{}
	voteH := &GovVoteTxHandler{}
	m1 := govTestAddr(1)

	for _, tc := range []struct {
		name    string
		chainID uint64
		height  uint64
	}{
		{"prod_before_activation", protocol.ProductionChainID, protocol.ProductionGovActivationHeight - 1},
		{"unknown_chain", 99999, 100000},
		{"zero_chain", 0, 100000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sv := newGovTestView(tc.chainID, tc.height)
			seedGovActiveMiner(t, sv, 1, m1, liveness.StateActive, 100_000)
			before := sv.Diff()
			if err := processGovBlockStartHook(sv, tc.height); err != nil {
				t.Fatalf("hook error: %v", err)
			}
			_, rc, err := propH.DryRun(makeGovProposalTx("p1", m1, tc.chainID, tc.height, "test", []*pb.GovParamChange{
				{Key: protocol.GovParamSpotNoFillOrderTTLBlocks, Value: "2000"},
			}), sv)
			if err == nil || rc == nil || rc.Status != "FAILED" {
				t.Fatalf("expected pre-activation proposal rejection, got rc=%+v err=%v", rc, err)
			}
			_, rc, err = voteH.DryRun(makeGovVoteTx("v1", m1, tc.chainID, tc.height, 1, pb.GovVoteOption_GOV_VOTE_YES), sv)
			if err == nil || rc == nil || rc.Status != "FAILED" {
				t.Fatalf("expected pre-activation vote rejection, got rc=%+v err=%v", rc, err)
			}
			if len(sv.Diff()) != len(before) {
				t.Fatalf("pre-activation should not mutate state: before=%d after=%d", len(before), len(sv.Diff()))
			}
		})
	}
}

func TestGovLifecycleSupermajorityVetoExpiryAndSnapshotIsolation(t *testing.T) {
	sv := newGovTestView(protocol.Local20ChainID, 10)
	m1, m2, m3, m4 := govTestAddr(1), govTestAddr(2), govTestAddr(3), govTestAddr(4)
	probation := govTestAddr(5)
	zeroStake := govTestAddr(6)
	outsider := govTestAddr(7)

	                                                                             
	                                                                                             
	                                                                              
	seedGovActiveMiner(t, sv, 1, m1, liveness.StateActive, 600)
	seedGovActiveMiner(t, sv, 2, m2, liveness.StateActive, 200)
	seedGovActiveMiner(t, sv, 3, m3, liveness.StateActive, 100)
	seedGovActiveMiner(t, sv, 4, m4, liveness.StateActive, 100)
	seedGovActiveMiner(t, sv, 5, probation, liveness.StateProbation, 5000)
	seedGovActiveMiner(t, sv, 6, zeroStake, liveness.StateActive, 0)

	propH := &GovProposalTxHandler{}
	voteH := &GovVoteTxHandler{}

	                               
	for _, bad := range []string{probation, zeroStake, outsider} {
		_, rc, err := propH.DryRun(makeGovProposalTx("bad-"+bad, bad, protocol.Local20ChainID, 10, "bad", []*pb.GovParamChange{
			{Key: protocol.GovParamSpotNoFillOrderTTLBlocks, Value: "2500"},
		}), sv)
		if err == nil || rc.Status != "FAILED" {
			t.Fatalf("expected rejection for proposer %s", bad)
		}
	}

	                                  
	_, rc, err := propH.DryRun(makeGovProposalTx("bad-key", m1, protocol.Local20ChainID, 10, "bad", []*pb.GovParamChange{
		{Key: "total_supply_cap", Value: "1"},
	}), sv)
	if err == nil || rc.Status != "FAILED" {
		t.Fatalf("expected non-whitelist rejection")
	}

	                                                          
	_, rc, err = propH.DryRun(makeGovProposalTx("p1", m1, protocol.Local20ChainID, 10, "ttl+fee", []*pb.GovParamChange{
		{Key: protocol.GovParamSpotNoFillOrderTTLBlocks, Value: "2500"},
		{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "5000"},
	}), sv)
	if err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("proposal 1 failed: rc=%+v err=%v", rc, err)
	}
	p1 := loadTestGovProposal(t, sv, 1, false)
	if p1.TotalMaturedStake != "1000" || p1.VotingEndHeight != 10+protocol.Local20GovVotingWindowBlocks {
		t.Fatalf("unexpected p1: %+v", p1)
	}

	                                                                                               
	                                                                                 
	seedGovActiveMiner(t, sv, 1, m1, liveness.StateActive, 1)
	seedGovActiveMiner(t, sv, 7, outsider, liveness.StateActive, 99999)

	                                                
	_, rc, err = voteH.DryRun(makeGovVoteTx("v-out", outsider, protocol.Local20ChainID, 11, 1, pb.GovVoteOption_GOV_VOTE_YES), sv)
	if err == nil || rc.Status != "FAILED" {
		t.Fatalf("outsider should not vote on P1")
	}

	                                          
	_, rc, err = voteH.DryRun(makeGovVoteTx("v1", m1, protocol.Local20ChainID, 11, 1, pb.GovVoteOption_GOV_VOTE_YES), sv)
	if err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("m1 vote failed: %v", err)
	}
	p1 = loadTestGovProposal(t, sv, 1, false)
	if p1.Status != pb.GovProposalStatus_GOV_PROPOSAL_VOTING || p1.YesStake != "600" {
		t.Fatalf("p1 should remain voting with yes=600: %+v", p1)
	}

	                               
	_, rc, err = voteH.DryRun(makeGovVoteTx("v1-dup", m1, protocol.Local20ChainID, 11, 1, pb.GovVoteOption_GOV_VOTE_NO), sv)
	if err == nil || rc.Status != "FAILED" {
		t.Fatalf("double vote should fail")
	}

	                                                                                                     
	_, rc, err = voteH.DryRun(makeGovVoteTx("v2", m2, protocol.Local20ChainID, 12, 1, pb.GovVoteOption_GOV_VOTE_YES), sv)
	if err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("m2 vote failed: %v", err)
	}
	p1 = loadTestGovProposal(t, sv, 1, false)
	if p1.Status != pb.GovProposalStatus_GOV_PROPOSAL_LOCKED || p1.ExecuteHeight != 12+protocol.Local20GovExecutionDelayBlocks {
		t.Fatalf("p1 should be locked at exec=17: %+v", p1)
	}
	                                                     
	if _, exists, _ := sv.Get(keys.KeyGovSnapshot(1)); exists {
		t.Fatalf("snapshot should be deleted on lock")
	}
	if _, exists, _ := sv.Get(keys.KeyGovVoteBitmap(1)); exists {
		t.Fatalf("bitmap should be deleted on lock")
	}

	                                                      
	sv.BindExecutionHeight(16)
	if err := processGovBlockStartHook(sv, 16); err != nil {
		t.Fatal(err)
	}
	if got := EffectiveGovParamsAt(sv, 16).SpotNoFillOrderTTLBlocks; got != 1000 {
		t.Fatalf("params mutated before execH: got=%d", got)
	}

	                                                                 
	sv.BindExecutionHeight(17)
	if err := processGovBlockStartHook(sv, 17); err != nil {
		t.Fatal(err)
	}
	eff := EffectiveGovParamsAt(sv, 17)
	if eff.SpotNoFillOrderTTLBlocks != 2500 || eff.MinRuntimeFeeRaw != 5000 {
		t.Fatalf("p1 params not applied at H=17: %+v", eff)
	}
	if _, exists, _ := sv.Get(keys.KeyGovProposal(1)); exists {
		t.Fatalf("hot proposal 1 should be deleted after execution")
	}
	arch1 := loadTestGovProposal(t, sv, 1, true)
	if arch1.Status != pb.GovProposalStatus_GOV_PROPOSAL_EXECUTED {
		t.Fatalf("archived p1 status=%v want EXECUTED", arch1.Status)
	}

	                                                                    
	seedGovActiveMiner(t, sv, 1, m1, liveness.StateActive, 600)
	sv.Del(keys.KeyLivenessMiner(7))

	                                                                               
	_, rc, err = propH.DryRun(makeGovProposalTx("p2", m1, protocol.Local20ChainID, 20, "veto-me", []*pb.GovParamChange{
		{Key: protocol.GovParamSpotNoFillOrderTTLBlocks, Value: "3000"},
	}), sv)
	if err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("p2 failed: %v", err)
	}
	for i, voter := range []string{m2, m3} {
		_, rc, err = voteH.DryRun(makeGovVoteTx(fmt.Sprintf("p2-v%d", i), voter, protocol.Local20ChainID, 21, 2, pb.GovVoteOption_GOV_VOTE_NO), sv)
		if err != nil || rc.Status != "SUCCEED" {
			t.Fatalf("p2 vote %d failed: %v", i, err)
		}
	}
	if p2 := loadTestGovProposal(t, sv, 2, false); p2.Status != pb.GovProposalStatus_GOV_PROPOSAL_VOTING {
		t.Fatalf("p2 should still be voting at no=300/1000")
	}
	_, rc, err = voteH.DryRun(makeGovVoteTx("p2-v3", m4, protocol.Local20ChainID, 22, 2, pb.GovVoteOption_GOV_VOTE_NO), sv)
	if err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("p2 veto vote failed: %v", err)
	}
	if _, exists, _ := sv.Get(keys.KeyGovProposal(2)); exists {
		t.Fatalf("vetoed p2 should be removed from hot state")
	}
	if arch2 := loadTestGovProposal(t, sv, 2, true); arch2.Status != pb.GovProposalStatus_GOV_PROPOSAL_REJECTED {
		t.Fatalf("archived p2 status=%v want REJECTED", arch2.Status)
	}

	                                         
	_, rc, err = propH.DryRun(makeGovProposalTx("p3", m1, protocol.Local20ChainID, 30, "expire-me", []*pb.GovParamChange{
		{Key: protocol.GovParamSpotNoFillOrderTTLBlocks, Value: "4000"},
	}), sv)
	if err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("p3 failed: %v", err)
	}
	endH := uint64(30) + protocol.Local20GovVotingWindowBlocks
	if err := processGovBlockStartHook(sv, endH); err != nil {
		t.Fatal(err)
	}
	if _, exists, _ := sv.Get(keys.KeyGovProposal(3)); !exists {
		t.Fatalf("p3 should still be open at voting_end=%d", endH)
	}
	if err := processGovBlockStartHook(sv, endH+1); err != nil {
		t.Fatal(err)
	}
	if _, exists, _ := sv.Get(keys.KeyGovProposal(3)); exists {
		t.Fatalf("p3 should be deleted at voting_end+1")
	}
	if arch3 := loadTestGovProposal(t, sv, 3, true); arch3.Status != pb.GovProposalStatus_GOV_PROPOSAL_EXPIRED {
		t.Fatalf("archived p3 status=%v want EXPIRED", arch3.Status)
	}
}

func TestGovConcurrentConflictingLockedProposalsRevalidate(t *testing.T) {
	sv := newGovTestView(protocol.Local20ChainID, 10)
	m1, m2 := govTestAddr(1), govTestAddr(2)
	seedGovActiveMiner(t, sv, 1, m1, liveness.StateActive, 1000)
	seedGovActiveMiner(t, sv, 2, m2, liveness.StateActive, 100)

	propH := &GovProposalTxHandler{}
	voteH := &GovVoteTxHandler{}

	_, rc, err := propH.DryRun(makeGovProposalTx("p1", m1, protocol.Local20ChainID, 10, "p1", []*pb.GovParamChange{
		{Key: protocol.GovParamSpotMakerFeeBPS, Value: "2"},
		{Key: protocol.GovParamSpotMakerRebateBPS, Value: "0"},
		{Key: protocol.GovParamSpotProposerFeeBPS, Value: "5"},
	}), sv)
	if err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("p1 submit: %v %+v", err, rc)
	}
	_, rc, err = propH.DryRun(makeGovProposalTx("p2", m2, protocol.Local20ChainID, 10, "p2", []*pb.GovParamChange{
		{Key: protocol.GovParamSpotMakerRebateBPS, Value: "3"},
		{Key: protocol.GovParamSpotProposerFeeBPS, Value: "2"},
	}), sv)
	if err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("p2 submit: %v %+v", err, rc)
	}
	                                               
	for _, id := range []uint64{1, 2} {
		_, rc, err = voteH.DryRun(makeGovVoteTx(fmt.Sprintf("v-%d", id), m1, protocol.Local20ChainID, 11, id, pb.GovVoteOption_GOV_VOTE_YES), sv)
		if err != nil || rc.Status != "SUCCEED" {
			t.Fatalf("vote %d: %v %+v", id, err, rc)
		}
	}
	sv.BindExecutionHeight(16)
	if err := processGovBlockStartHook(sv, 16); err != nil {
		t.Fatal(err)
	}
	arch1 := loadTestGovProposal(t, sv, 1, true)
	arch2 := loadTestGovProposal(t, sv, 2, true)
	if arch1.Status != pb.GovProposalStatus_GOV_PROPOSAL_EXECUTED {
		t.Fatalf("p1 status=%v want EXECUTED", arch1.Status)
	}
	if arch2.Status != pb.GovProposalStatus_GOV_PROPOSAL_EXECUTION_FAILED {
		t.Fatalf("p2 status=%v want EXECUTION_FAILED", arch2.Status)
	}
	eff := EffectiveGovParamsAt(sv, 16)
	if eff.SpotMakerFeeBPS != 2 || eff.SpotMakerRebateBPS != 0 || eff.SpotProposerFeeBPS != 5 {
		t.Fatalf("p1 params corrupted: %+v", eff)
	}
}

func TestGovDoSLimits(t *testing.T) {
	sv := newGovTestView(protocol.Local20ChainID, 10)
	proposers := make([]string, 5)
	for i := range proposers {
		proposers[i] = govTestAddr(i + 1)
		seedGovActiveMiner(t, sv, uint32(i+1), proposers[i], liveness.StateActive, 1000)
	}
	propH := &GovProposalTxHandler{}

	                        
	for i := 0; i < 2; i++ {
		_, rc, err := propH.DryRun(makeGovProposalTx(fmt.Sprintf("a-%d", i), proposers[0], protocol.Local20ChainID, 10, "p", []*pb.GovParamChange{
			{Key: protocol.GovParamMinRuntimeFeeRaw, Value: strconv.Itoa(2000 + i)},
		}), sv)
		if err != nil || rc.Status != "SUCCEED" {
			t.Fatalf("submit %d failed: %v", i, err)
		}
	}
	_, rc, err := propH.DryRun(makeGovProposalTx("a-overflow", proposers[0], protocol.Local20ChainID, 10, "p", []*pb.GovParamChange{
		{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "3000"},
	}), sv)
	if err == nil || rc.Status != "FAILED" {
		t.Fatalf("expected per-proposer cap rejection")
	}

	                                                                 
	for pIdx := 1; pIdx <= 3; pIdx++ {
		for j := 0; j < 2; j++ {
			_, rc, err := propH.DryRun(makeGovProposalTx(fmt.Sprintf("p%d-%d", pIdx, j), proposers[pIdx], protocol.Local20ChainID, 10, "p", []*pb.GovParamChange{
				{Key: protocol.GovParamMinRuntimeFeeRaw, Value: strconv.Itoa(4000 + pIdx*10 + j)},
			}), sv)
			if err != nil || rc.Status != "SUCCEED" {
				t.Fatalf("fill %d-%d failed: %v", pIdx, j, err)
			}
		}
	}
	                                              
	_, rc, err = propH.DryRun(makeGovProposalTx("global-overflow", proposers[4], protocol.Local20ChainID, 10, "p", []*pb.GovParamChange{
		{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "9999"},
	}), sv)
	if err == nil || rc.Status != "FAILED" {
		t.Fatalf("expected global open proposal cap rejection")
	}
}

func TestGovDownstreamPiecewiseRentAndFeesAndInFlightBonds(t *testing.T) {
	                                                                                         
	sv := newGovTestView(protocol.Local20ChainID, 10)
	m1 := govTestAddr(1)
	user := govTestAddr(100)
	seedGovActiveMiner(t, sv, 1, m1, liveness.StateActive, 1000)

	                                                                   
	SetBalance(sv, user, assetid.FB, &pb.TokenBalance{Balance: "2000000"})
	if _, err := settleRentOwner(sv, user, 10); err != nil {
		t.Fatalf("initial rent settle at H=10: %v", err)
	}

	                                                                                                            
	propH, voteH := &GovProposalTxHandler{}, &GovVoteTxHandler{}
	_, rc, err := propH.DryRun(makeGovProposalTx("r1", m1, protocol.Local20ChainID, 15, "rent-300", []*pb.GovParamChange{
		{Key: protocol.GovParamRentPerBlockRaw, Value: "300"},
	}), sv)
	if err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("r1 submit: %v", err)
	}
	if _, rc, err := voteH.DryRun(makeGovVoteTx("rv1", m1, protocol.Local20ChainID, 15, 1, pb.GovVoteOption_GOV_VOTE_YES), sv); err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("rv1 vote: %v", err)
	}
	sv.BindExecutionHeight(20)
	if err := processGovBlockStartHook(sv, 20); err != nil {
		t.Fatal(err)
	}

	                                                                                                            
	if _, rc, err := propH.DryRun(makeGovProposalTx("r2", m1, protocol.Local20ChainID, 25, "rent-500", []*pb.GovParamChange{
		{Key: protocol.GovParamRentPerBlockRaw, Value: "500"},
	}), sv); err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("r2 submit: %v", err)
	}
	if _, rc, err := voteH.DryRun(makeGovVoteTx("rv2", m1, protocol.Local20ChainID, 25, 2, pb.GovVoteOption_GOV_VOTE_YES), sv); err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("rv2 vote: %v", err)
	}
	sv.BindExecutionHeight(30)
	if err := processGovBlockStartHook(sv, 30); err != nil {
		t.Fatal(err)
	}

	                            
	                            
	                            
	                            
	                      
	settled, err := settleRentOwner(sv, user, 35)
	if err != nil {
		t.Fatalf("rent settle H=35: %v", err)
	}
	if settled.PaidFB != "6500" {
		t.Fatalf("piecewise rent paid=%s, want 6500", settled.PaidFB)
	}
	if got := GetBalance(sv, user, assetid.FB).Balance; got != "1993500" {
		t.Fatalf("user FB after piecewise rent=%s, want 1993500", got)
	}
	if got := GetBalance(sv, rent.RecycleFundAccount, assetid.FB).Balance; got != "6500" {
		t.Fatalf("recycle fund=%s, want 6500", got)
	}

	                                                  
	                                                                 
	if _, rc, err := propH.DryRun(makeGovProposalTx("t1", m1, protocol.Local20ChainID, 35, "ttl-200", []*pb.GovParamChange{
		{Key: protocol.GovParamSpotNoFillOrderTTLBlocks, Value: "200"},
		{Key: protocol.GovParamFutureNoFillOrderTTLBlocks, Value: "200"},
	}), sv); err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("t1 submit: %v", err)
	}
	if _, rc, err := voteH.DryRun(makeGovVoteTx("tv1", m1, protocol.Local20ChainID, 35, 3, pb.GovVoteOption_GOV_VOTE_YES), sv); err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("tv1 vote: %v", err)
	}
	                                                         
	oldSpot := &pb.OrderState{
		OrderId: "spot-old", Owner: user, BaseToken: assetid.FB, QuoteToken: "USDT",
		Side: pb.OrderSide_SELL, Price: "100000000", Amount: "1000", FilledBase: "0",
		Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: 38,
	}
	if err := writeSpotOrderSnapshot(sv, oldSpot); err != nil {
		t.Fatal(err)
	}
	if oldSpot.ExpiryHeight != 1038 {
		t.Fatalf("oldSpot.ExpiryHeight=%d want 1038", oldSpot.ExpiryHeight)
	}
	                          
	sv.BindExecutionHeight(40)
	if err := processGovBlockStartHook(sv, 40); err != nil {
		t.Fatal(err)
	}
	                                                                        
	cancelledSpot := proto.Clone(oldSpot).(*pb.OrderState)
	cancelledSpot.Status = pb.OrderStateStatus_ORDER_CANCELLED
	if err := writeSpotOrderSnapshot(sv, cancelledSpot, oldSpot); err != nil {
		t.Fatal(err)
	}
	if _, exists, _ := sv.Get(keys.KeyOrderExpiry(1038, "spot-old")); exists {
		t.Fatalf("orphan spot expiry key left at 1038 after TTL shrink")
	}
	                                                         
	newSpot := &pb.OrderState{
		OrderId: "spot-new", Owner: user, BaseToken: assetid.FB, QuoteToken: "USDT",
		Side: pb.OrderSide_SELL, Price: "100000000", Amount: "1000", FilledBase: "0",
		Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: 41,
	}
	if err := writeSpotOrderSnapshot(sv, newSpot); err != nil {
		t.Fatal(err)
	}
	if newSpot.ExpiryHeight != 241 {
		t.Fatalf("newSpot.ExpiryHeight=%d want 241", newSpot.ExpiryHeight)
	}

	                                                                                                             
	if _, rc, err := propH.DryRun(makeGovProposalTx("f1", m1, protocol.Local20ChainID, 41, "fees", []*pb.GovParamChange{
		{Key: protocol.GovParamSpotMakerFeeBPS, Value: "10"},
		{Key: protocol.GovParamSpotMakerRebateBPS, Value: "0"},
		{Key: protocol.GovParamSpotProposerFeeBPS, Value: "5"},
		{Key: protocol.GovParamFutureMakerFeeBPS, Value: "10"},
		{Key: protocol.GovParamFutureMakerRebateBPS, Value: "0"},
		{Key: protocol.GovParamFutureDefaultMaintenanceMarginRateBP, Value: "45"},
		{Key: protocol.GovParamFutureFundingIntervalBlocks, Value: "25"},
		{Key: protocol.GovParamBTCWithdrawFeeRateSatPerVB, Value: "42"},
		{Key: protocol.GovParamRequesterBondRaw, Value: "2000000000"},
		{Key: protocol.GovParamWitnessCaseBondRaw, Value: "2000000000"},
	}), sv); err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("f1 submit: %v %+v", err, rc)
	}
	                                                                                  
	btcCfgBytes, _ := proto.Marshal(&pb.FrostVaultConfig{Chain: "btc", BtcFeeSatsPerVbyte: 25})
	sv.Set(keys.KeyFrostVaultConfig("btc", 0), btcCfgBytes)
	pair := utils.GeneratePairKey(assetid.FB, "USDT")
	encodedMarket, _ := protocol.EncodeMarketIdentity(assetid.FB, "USDT")
	sv.Set(keys.KeyFutureMarketConfig(pair), encodedMarket)
	hBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(hBytes, 40)
	sv.Set(keys.KeyFutureFundingHeight(pair), hBytes)
	sv.Set(keys.KeyFutureLiqIndexBackfillDone(pair), []byte{1})

	                                                                                                                  
	inFlightReq := &pb.RechargeRequest{
		RequestId:                  "inflight-1",
		RequesterAddress:           user,
		Status:                     pb.RechargeRequestStatus_RECHARGE_PENDING_SELECTION,
		EconomicsPolicy:            protocol.RechargeEconomicsLaunchV1,
		CreateHeight:               42,
		ArbitrationProtocolVersion: protocol.ArbitrationProtocolVersion,
	}
	reqRaw, _ := proto.Marshal(inFlightReq)
	sv.Set(keys.KeyRechargeRequest("inflight-1"), reqRaw)
	SetBalance(sv, user, assetid.FB, &pb.TokenBalance{Balance: "5000000000"})
	if err := collectRequesterBond(sv, inFlightReq); err != nil {
		t.Fatalf("collect old 10 FB bond: %v", err)
	}
	if inFlightReq.RequesterBondAmount != strconv.FormatInt(protocol.RequesterBondRaw, 10) {
		t.Fatalf("unexpected old bond=%s", inFlightReq.RequesterBondAmount)
	}

	if _, rc, err := voteH.DryRun(makeGovVoteTx("fv1", m1, protocol.Local20ChainID, 42, 4, pb.GovVoteOption_GOV_VOTE_YES), sv); err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("fv1 vote: %v", err)
	}
	                              
	sv.BindExecutionHeight(47)
	if err := processGovBlockStartHook(sv, 47); err != nil {
		t.Fatal(err)
	}

	                                     
	rawBTC, ok, _ := sv.Get(keys.KeyFrostVaultConfig("btc", 0))
	if !ok {
		t.Fatal("missing btc vault config")
	}
	var btcCfg pb.FrostVaultConfig
	_ = proto.Unmarshal(rawBTC, &btcCfg)
	if btcCfg.BtcFeeSatsPerVbyte != 42 {
		t.Fatalf("btc fee rate=%d want 42", btcCfg.BtcFeeSatsPerVbyte)
	}

	                                                                                         
	if _, exists, _ := sv.Get(keys.KeyFutureLiqIndexBackfillDone(pair)); exists {
		t.Fatalf("expected liq backfill marker invalidated on mm_rate change")
	}
	if _, exists, _ := sv.Get(keys.KeyFutureFundingDue(65, pair)); !exists {
		t.Fatalf("expected funding due rescheduled to H=65")
	}
	cfg, err := loadFutureMarketConfigAt(sv, pair, 47)
	if err != nil || cfg.MaintenanceMarginRateBps != 45 {
		t.Fatalf("future market config mm_rate=%d err=%v", cfg.MaintenanceMarginRateBps, err)
	}

	                                                                                                   
	if err := settleRequesterBond(sv, inFlightReq, true); err != nil {
		t.Fatalf("in-flight requester bond settlement failed after gov bond hike: %v", err)
	}
	if inFlightReq.RequesterBondStatus != pb.RequesterBondStatus_REQUESTER_BOND_RETURNED {
		t.Fatalf("bond status=%v want RETURNED", inFlightReq.RequesterBondStatus)
	}

	                                                                                                                          
	refEng := newReferralEngine(sv, 47, "tx-maker-cap")
	maker := govTestAddr(200)
	SetBalance(sv, maker, "USDT", &pb.TokenBalance{Balance: "0"})
	res0, err := refEng.CalcAndDistributeMakerFeeCapped(maker, pair, "USDT", big.NewInt(1_000_000), big.NewInt(0))
	if err != nil || res0 != nil {
		t.Fatalf("avail=0 should return nil,nil got res=%+v err=%v", res0, err)
	}
	SetBalance(sv, maker, "USDT", &pb.TokenBalance{Balance: "50"})                                                    
	resCap, err := refEng.CalcAndDistributeMakerFeeCapped(maker, pair, "USDT", big.NewInt(1_000_000), big.NewInt(50))
	if err != nil || resCap == nil {
		t.Fatalf("capped maker fee failed: res=%+v err=%v", resCap, err)
	}
	if resCap.ActualFee.String() != "50" || resCap.InsuranceAmount.String() != "50" {
		t.Fatalf("unexpected capped maker fee: %+v", resCap)
	}
	if got := GetBalance(sv, maker, "USDT").Balance; got != "0" {
		t.Fatalf("maker balance after capped fee=%s want 0", got)
	}
	insBal, _ := (&svInsuranceFund{sv: sv}).GetBalance(pair)
	if insBal.String() != "50" {
		t.Fatalf("insurance fund=%s want 50", insBal.String())
	}

	                                                                  
	tf, mf, mr, tpf, mpf := protocol.SplitSpotFillFees(5, 10, 0, 5, big.NewInt(100_000), big.NewInt(200_000))
	if tf.Int64() != 50 || mf.Int64() != 200 || mr.Int64() != 0 || tpf.Int64() != 50 || mpf.Int64() != 200 {
		t.Fatalf("unexpected spot fill split: tf=%s mf=%s mr=%s tpf=%s mpf=%s", tf, mf, mr, tpf, mpf)
	}
	if new(big.Int).Add(mr, tpf).Cmp(tf) != 0 || mpf.Cmp(mf) != 0 {
		t.Fatalf("spot fee conservation violated")
	}

	_ = future.DefaultFundingInterval                    
}

func TestGovTxVerifyRejectsBrowserWalletAndAcceptsSecp256k1(t *testing.T) {
	km := utils.NewKeyManager()
	if err := km.InitKeyRandom(); err != nil {
		t.Fatal(err)
	}
	addr := km.GetAddress()
	pubBytes := km.PublicKeyBytes()

	tx := makeGovProposalTx("", addr, protocol.Local20ChainID, 0, "valid-sig", []*pb.GovParamChange{
		{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "2000"},
	})
	base := tx.GetBase()
	base.PublicKeys = &pb.PublicKeys{Keys: map[int32][]byte{
		int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): pubBytes,
	}}
	base.TxId = tx.GenerateTxID()
	digest := sha256.Sum256([]byte(base.TxId))
	sig, err := km.Sign(digest[:])
	if err != nil {
		t.Fatal(err)
	}
	base.Signature = sig

	if err := txverify.Verify(tx, protocol.Local20ChainID); err != nil {
		t.Fatalf("standard secp256k1 GovProposalTx should verify: %v", err)
	}

	                                                                                   
	txWallet := proto.Clone(tx).(*pb.AnyTx)
	txWallet.GetBase().WalletValidUntilHeight = 100
	if err := txverify.Verify(txWallet, protocol.Local20ChainID); err == nil {
		t.Fatalf("GovProposalTx with WalletValidUntilHeight != 0 must be rejected")
	}
}
