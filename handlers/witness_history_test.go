package handlers

import (
	"dex/db"
	"dex/pb"
	"dex/witness"
	"encoding/json"
	"fmt"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestWitnessHistoryHTTPPagingAndValidation(t *testing.T) {
	hm, m := newFrostQueryTestHandler(t)
	defer m.Close()
	owner := "0x1111111111111111111111111111111111111111"
	for i := 0; i < 121; i++ {
		s := witness.HistorySource{Request: &pb.RechargeRequest{RequestId: fmt.Sprintf("request-%03d", i), CreateHeight: uint64(i + 1), NativeChain: "ETH", SelectedWitnesses: []string{owner}, Status: pb.RechargeRequestStatus_RECHARGE_FINALIZED}}
		raw, _ := json.Marshal(s)
		m.EnqueueSet(witness.HistorySourceKey(s.Request.RequestId), string(raw))
	}
	require.NoError(t, m.ForceFlush())
	cursor := ""
	seen := map[string]bool{}
	for {
		q := url.Values{"owner": {owner}, "limit": {"20"}, "role": {"witness"}, "stage": {"finalized"}, "chain": {"eth"}, "mine": {"closed"}, "cursor": {cursor}}
		r := httptest.NewRecorder()
		hm.HandleWitnessHistory(r, httptest.NewRequest(http.MethodGet, "/witness/history?"+q.Encode(), nil))
		require.Equal(t, 200, r.Code, r.Body.String())
		var p db.WitnessHistoryPage
		require.NoError(t, json.Unmarshal(r.Body.Bytes(), &p))
		for _, v := range p.Items {
			require.False(t, seen[v.RequestID])
			seen[v.RequestID] = true
		}
		if !p.HasMore {
			break
		}
		cursor = p.NextCursor
	}
	require.Len(t, seen, 121)
	for _, suffix := range []string{"&role=admin", "&stage=unknown", "&limit=101", "&limit=0", "&owner=" + owner, "&unknown=1", "&cursor=bad", "&chain=../", "&search=x/y"} {
		r := httptest.NewRecorder()
		hm.HandleWitnessHistory(r, httptest.NewRequest(http.MethodGet, "/witness/history?owner="+owner+suffix, nil))
		require.Equal(t, 400, r.Code, suffix)
	}
	r := httptest.NewRecorder()
	hm.HandleWitnessHistoryDetail(r, httptest.NewRequest(http.MethodGet, "/witness/history/detail?owner="+owner+"&request_id=request-000", nil))
	require.Equal(t, 200, r.Code, r.Body.String())
	r = httptest.NewRecorder()
	hm.HandleWitnessHistoryDetail(r, httptest.NewRequest(http.MethodGet, "/witness/history/detail?owner=0x2222222222222222222222222222222222222222&request_id=request-000", nil))
	require.Equal(t, 404, r.Code)
}
