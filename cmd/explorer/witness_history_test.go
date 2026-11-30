package main

import (
	"dex/pb"
	"dex/witness"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestWitnessHistoryProxyPreservesFiltersAndNodeFailure(t *testing.T) {
	const node = "node.example:443"
	q := url.Values{"node": {node}, "owner": {"owner"}, "role": {"witness"}, "stage": {"court"}, "chain": {"eth"}, "mine": {"todo"}, "limit": {"20"}, "cursor": {"opaque_cursor"}, "search": {"request-1"}}
	srv := newFrostWithdrawV2TestServer([]string{node}, func(r *http.Request) (*http.Response, error) {
		want, _ := url.ParseQuery(q.Encode())
		want.Del("node")
		require.Equal(t, want, r.URL.Query())
		require.Equal(t, "/witness/history", r.URL.Path)
		return &http.Response{StatusCode: 503, Header: http.Header{"Content-Type": {"text/plain"}}, Body: io.NopCloser(strings.NewReader("history rebuilding")), Request: r}, nil
	})
	recorder := httptest.NewRecorder()
	srv.handleFutureProxy("/witness/history")(recorder, httptest.NewRequest(http.MethodGet, "/api/witness/history?"+q.Encode(), nil))
	require.Equal(t, 503, recorder.Code)
	require.Contains(t, recorder.Body.String(), "history rebuilding")
}

func TestWitnessHistoryDetailKeepsRetainedBallotPrecision(t *testing.T) {
	const node = "node.example:443"
	src := witness.HistorySource{
		Request: &pb.RechargeRequest{
			RequestId: "request-1", SelectedWitnesses: []string{"w"}, Status: pb.RechargeRequestStatus_RECHARGE_FINALIZED,
			Votes: []*pb.WitnessVote{{
				RequestId: "request-1", WitnessAddress: "w", VoteType: pb.WitnessVoteType_VOTE_PASS,
				RechargeBlockHeight: 18446744073709551614, RechargeBlockHash: strings.Repeat("ab", 32),
				ReferenceBlockHeight: 18446744073709551615, ReferenceBlockHash: strings.Repeat("cd", 32),
			}},
		},
		Challenge: &pb.ChallengeRecord{
			BallotRound: 9007199254740993, ArbitrationStage: pb.ArbitrationStage_ARBITRATION_FINAL_COURT,
			OriginalVotes: []*pb.WitnessVote{{
				RequestId: "request-1", WitnessAddress: "w", VoteType: pb.WitnessVoteType_VOTE_PASS,
				RechargeBlockHeight: 100, RechargeBlockHash: strings.Repeat("11", 32),
				ReferenceBlockHeight: 101, ReferenceBlockHash: strings.Repeat("22", 32),
			}},
			ArbitrationVotes: []*pb.WitnessVote{{RequestId: "request-1", WitnessAddress: "arb", VoteType: pb.WitnessVoteType_VOTE_PASS, BallotRound: 9007199254740993}},
		},
	}
	raw, _ := json.Marshal(src)
	srv := newFrostWithdrawV2TestServer([]string{node}, func(r *http.Request) (*http.Response, error) {
		require.Equal(t, "/witness/history/detail", r.URL.Path)
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(raw))), Request: r}, nil
	})
	rec := httptest.NewRecorder()
	srv.handleWitnessHistoryDetail(rec, httptest.NewRequest(http.MethodGet, "/api/witness/history/detail?node="+url.QueryEscape(node)+"&owner=w&request_id=request-1", nil))
	require.Equal(t, 200, rec.Code)
	var got WitnessRequestItem
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Equal(t, "9007199254740993", got.BallotRound)
	require.Equal(t, "RECHARGE_FINALIZED", got.Status)
	require.Len(t, got.Votes, 1)
	require.Equal(t, "18446744073709551614", got.Votes[0].RechargeBlockHeight)
	require.Equal(t, "18446744073709551615", got.Votes[0].ReferenceBlockHeight)
	require.Equal(t, strings.Repeat("ab", 32), got.Votes[0].RechargeBlockHash)
	require.Equal(t, strings.Repeat("cd", 32), got.Votes[0].ReferenceBlockHash)
	require.Len(t, got.OriginalVotes, 1)
	require.Equal(t, "100", got.OriginalVotes[0].RechargeBlockHeight)
	require.Equal(t, "101", got.OriginalVotes[0].ReferenceBlockHeight)
	require.Len(t, got.ArbitrationVotes, 1)
	require.Empty(t, got.ArbitrationVotes[0].RechargeBlockHeight)
	require.Empty(t, got.ArbitrationVotes[0].ReferenceBlockHeight)
}
