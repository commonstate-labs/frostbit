package main

import (
	"dex/witness"
	"encoding/json"
	"net/http"
	"net/url"
)

func (s *server) handleWitnessHistoryDetail(w http.ResponseWriter, r *http.Request) {
	node := s.pickNode(r.URL.Query().Get("node"))
	if node == "" {
		http.Error(w, "invalid node", 400)
		return
	}
	q := r.URL.Query()
	q.Del("node")
	endpoint := url.URL{Scheme: "https", Host: node, Path: "/witness/history/detail", RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint.String(), nil)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	resp, err := s.nodeDo(req)
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	if resp.StatusCode != 200 {
		writeBoundedNodeResponse(w, resp)
		return
	}
	defer resp.Body.Close()
	raw, err := readResponseBody(resp)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	var src witness.HistorySource
	if json.Unmarshal(raw, &src) != nil || src.Request == nil {
		http.Error(w, "invalid history detail", 502)
		return
	}
	v := src.Request
	mix := s.witnessBeaconMixBlocks()
	item := WitnessRequestItem{RequestID: v.RequestId, NativeChain: v.NativeChain, NativeTxHash: v.NativeTxHash, NativeContract: v.NativeContract, TokenAddress: witnessRequestAsset(v), Amount: v.Amount, ReceiverAddress: v.ReceiverAddress, RequesterAddress: v.RequesterAddress, Status: v.Status.String(), CreateHeight: v.CreateHeight, SelectionHeight: v.SelectionHeight, SelectionReadyHeight: witnessSelectionReadyHeight(v.SelectionHeight, mix), FinalizeHeight: v.FinalizeHeight, DeadlineHeight: v.DeadlineHeight, VoteAcceptUntilHeight: v.VoteAcceptUntilHeight, Round: v.Round, SelectedWitnesses: v.SelectedWitnesses, Votes: convertVotes(v.Votes), OriginalPositions: convertVotes(v.OriginalPositions), ChallengeID: v.ChallengeId, PassCount: v.PassCount, FailCount: v.FailCount}
	if src.Challenge != nil {
		applyWitnessChallengeFields(&item, src.Challenge, mix)
		item.Arbitrators = src.Challenge.Arbitrators
		item.ArbitrationVotes = convertVotes(src.Challenge.ArbitrationVotes)
	}
	writeJSON(w, item)
}
