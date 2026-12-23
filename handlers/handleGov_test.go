package handlers

import (
	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

func TestHandleGovReadAPIsAndLocalMinerValidation(t *testing.T) {
	oldChain := pb.GetDefaultChainID()
	pb.SetDefaultChainID(protocol.Local20ChainID)
	t.Cleanup(func() { pb.SetDefaultChainID(oldChain) })

	cfg := config.DefaultConfig()
	mgr, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("gov-api", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mgr.Close() })
	mgr.InitWriteQueue(64, time.Hour)

	                                                                                                                 
	gpRaw, _ := proto.Marshal(&pb.GovParams{
		Version:           1,
		LastUpdatedHeight: 50,
		LastProposalId:    1,
		Entries: []*pb.GovParamChange{
			{Key: protocol.GovParamSpotNoFillOrderTTLBlocks, Value: "2500"},
			{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "3000"},
		},
		RentRateSchedule: []*pb.GovRentRatePoint{
			{EffectiveHeight: 0, RatePerBlock: "100", CumulativeRent: "0"},
			{EffectiveHeight: 50, RatePerBlock: "200", CumulativeRent: "5000"},
		},
	})
	p1Raw, _ := proto.Marshal(&pb.GovProposal{
		ProposalId: 1, Proposer: "0x0000000000000000000000000000000000000001",
		Title: "executed", Status: pb.GovProposalStatus_GOV_PROPOSAL_EXECUTED,
		CreateHeight: 10, VotingEndHeight: 60, ExecuteHeight: 50, FinalizedHeight: 50,
		TotalMaturedStake: "1000", YesStake: "800", NoStake: "0",
	})
	p2Raw, _ := proto.Marshal(&pb.GovProposal{
		ProposalId: 2, Proposer: "0x0000000000000000000000000000000000000001",
		Title: "voting", Status: pb.GovProposalStatus_GOV_PROPOSAL_VOTING,
		CreateHeight: 55, VotingEndHeight: 105,
		TotalMaturedStake: "1000", YesStake: "600", NoStake: "100", YesVoterCount: 1, NoVoterCount: 1,
	})
	v1Raw, _ := proto.Marshal(&pb.GovVoteRecord{
		ProposalId: 2, Voter: "0x0000000000000000000000000000000000000001",
		Option: pb.GovVoteOption_GOV_VOTE_YES, MaturedStake: "600", VoteHeight: 56, TxId: "0xv1",
	})
	v2Raw, _ := proto.Marshal(&pb.GovVoteRecord{
		ProposalId: 2, Voter: "0x0000000000000000000000000000000000000002",
		Option: pb.GovVoteOption_GOV_VOTE_NO, MaturedStake: "100", VoteHeight: 57, TxId: "0xv2",
	})
	mgr.EnqueueSet(keys.KeyLatestHeight(), "60")
	mgr.EnqueueSet(keys.KeyGovParams(), string(gpRaw))
	mgr.EnqueueSet(keys.KeyArchiveGovProposal(1), string(p1Raw))
	mgr.EnqueueSet(keys.KeyGovProposal(2), string(p2Raw))
	mgr.EnqueueSet(keys.KeyArchiveGovVote(2, "0x0000000000000000000000000000000000000001"), string(v1Raw))
	mgr.EnqueueSet(keys.KeyArchiveGovVote(2, "0x0000000000000000000000000000000000000002"), string(v2Raw))
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SyncStateUpdates(60, nil); err != nil {
		t.Fatal(err)
	}

	hm := &HandlerManager{dbManager: mgr, cfg: cfg, address: "0x0000000000000000000000000000000000000001"}

	                     
	rec := httptest.NewRecorder()
	hm.HandleGovParams(rec, httptest.NewRequest(http.MethodGet, "/gov/params", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/gov/params status=%d body=%s", rec.Code, rec.Body.String())
	}
	var paramsResp govParamsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &paramsResp); err != nil {
		t.Fatal(err)
	}
	if !paramsResp.Active || paramsResp.Params[protocol.GovParamSpotNoFillOrderTTLBlocks] != "2500" ||
		paramsResp.Params[protocol.GovParamMinRuntimeFeeRaw] != "3000" || len(paramsResp.Params) != len(protocol.GovParamKeys()) {
		t.Fatalf("unexpected /gov/params: %+v", paramsResp)
	}
	if len(paramsResp.RentRateSchedule) != 2 {
		t.Fatalf("expected 2 rent schedule points, got %d", len(paramsResp.RentRateSchedule))
	}

	                                            
	rec = httptest.NewRecorder()
	hm.HandleGovProposals(rec, httptest.NewRequest(http.MethodGet, "/gov/proposals?limit=10", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/gov/proposals status=%d", rec.Code)
	}
	var listResp struct {
		Proposals []govProposalJSON `json:"proposals"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Proposals) != 2 || listResp.Proposals[0].ProposalID != 2 || listResp.Proposals[1].ProposalID != 1 {
		t.Fatalf("unexpected proposals order: %+v", listResp.Proposals)
	}

	rec = httptest.NewRecorder()
	hm.HandleGovProposals(rec, httptest.NewRequest(http.MethodGet, "/gov/proposals?status=open", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/gov/proposals?status=open status=%d", rec.Code)
	}
	listResp.Proposals = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Proposals) != 1 || listResp.Proposals[0].ProposalID != 2 {
		t.Fatalf("unexpected open proposals: %+v", listResp.Proposals)
	}

	                                                                      
	rec = httptest.NewRecorder()
	hm.HandleGovProposal(rec, httptest.NewRequest(http.MethodGet, "/gov/proposal?id=2&include_votes=1&vote_limit=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/gov/proposal status=%d body=%s", rec.Code, rec.Body.String())
	}
	var propResp struct {
		Proposal      govProposalJSON `json:"proposal"`
		Votes         []govVoteJSON   `json:"votes"`
		NextVoteAfter string          `json:"next_vote_after"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &propResp); err != nil {
		t.Fatal(err)
	}
	if propResp.Proposal.ProposalID != 2 || len(propResp.Votes) != 1 || propResp.NextVoteAfter != "0x0000000000000000000000000000000000000001" {
		t.Fatalf("unexpected proposal page 1: %+v", propResp)
	}
	                                                    
	rec = httptest.NewRecorder()
	hm.HandleGovProposal(rec, httptest.NewRequest(http.MethodGet, "/gov/proposal?id=2&include_votes=1&vote_after=not-an-address", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid vote_after status=%d, want 400", rec.Code)
	}
	                                                                                                              
	wasm := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
	p3Raw, _ := proto.Marshal(&pb.GovProposal{
		ProposalId: 3, Proposer: "0x0000000000000000000000000000000000000001",
		Title: "wasm", Status: pb.GovProposalStatus_GOV_PROPOSAL_VOTING,
		CreateHeight: 60, VotingEndHeight: 110,
		OracleActions: []*pb.GovOracleAction{{
			Kind:   pb.GovOracleActionKind_GOV_ORACLE_UPSERT_MODULE,
			Module: &pb.OracleModule{ModuleId: "m1", Version: 1, AbiVersion: 1, WasmBytecode: wasm, Enabled: true},
		}},
	})
	mgr.EnqueueSet(keys.KeyGovProposal(3), string(p3Raw))
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	hm.HandleGovProposals(rec, httptest.NewRequest(http.MethodGet, "/gov/proposals?limit=1", nil))
	var wasmList struct {
		Proposals []govProposalJSON `json:"proposals"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &wasmList); err != nil || len(wasmList.Proposals) != 1 {
		t.Fatalf("wasm list decode failed: %v body=%s", err, rec.Body.String())
	}
	wp := wasmList.Proposals[0]
	if wp.ProposalID != 3 || wp.WasmSize != len(wasm) || len(wp.WasmSHA256) != 64 || len(wp.OracleActions[0].Module.WasmBytecode) != 0 {
		t.Fatalf("expected stripped bytecode with digest in list, got %+v", wp)
	}
	rec = httptest.NewRecorder()
	hm.HandleGovProposal(rec, httptest.NewRequest(http.MethodGet, "/gov/proposal?id=3", nil))
	var wasmDetail struct {
		Proposal govProposalJSON `json:"proposal"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &wasmDetail); err != nil || len(wasmDetail.Proposal.OracleActions[0].Module.WasmBytecode) != len(wasm) {
		t.Fatalf("expected bytecode preserved in detail: err=%v prop=%+v", err, wasmDetail.Proposal)
	}

	                                                         
	localH := hm.localMinerRPCHandler(protocol.Local20ChainID, func(*pb.AnyTx) {})
	rec = httptest.NewRecorder()
	localH.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/gov/params", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("local RPC /gov/params status=%d", rec.Code)
	}

	goodProp := &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
		Base: &pb.BaseMessage{FromAddress: hm.address, ChainId: protocol.Local20ChainID},
	}}}
	if err := validateLocalMinerTx(goodProp, hm.address, protocol.Local20ChainID); err != nil {
		t.Fatalf("valid local gov proposal rejected: %v", err)
	}
	wrongAddr := &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
		Base: &pb.BaseMessage{FromAddress: "0x0000000000000000000000000000000000000099", ChainId: protocol.Local20ChainID},
	}}}
	if err := validateLocalMinerTx(wrongAddr, hm.address, protocol.Local20ChainID); err == nil {
		t.Fatalf("foreign sender gov vote must be rejected")
	}
}
