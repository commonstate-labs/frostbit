package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"dex/config"
	"dex/pb"
)

func TestWitnessRequestPointLookupProxyPreservesSelectedIDAndArray(t *testing.T) {
	for _, found := range []bool{false, true} {
		t.Run(fmt.Sprint(found), func(t *testing.T) {
			const id = "old+deposit/request"
			calls := 0
			srv := newFrostWithdrawV2TestServer([]string{"node.example:443"}, func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.Path != "/witness/requests" || req.URL.Query().Get("request_id") != id || len(req.URL.Query()) != 1 {
					t.Fatalf("unexpected upstream query: %s", req.URL)
				}
				result := &pb.RechargeRequestList{}
				if found {
					result.Requests = []*pb.RechargeRequest{{RequestId: id, Status: pb.RechargeRequestStatus_RECHARGE_FINALIZED, Amount: "100"}}
				}
				return frostWithdrawV2ProtoResponse(req, http.StatusOK, result)
			})
			recorder := httptest.NewRecorder()
			srv.handleWitnessRequests(recorder, httptest.NewRequest(http.MethodGet, "/api/witness/requests?node=node.example:443&request_id="+url.QueryEscape(id), nil))
			if recorder.Code != http.StatusOK || calls != 1 {
				t.Fatalf("status=%d calls=%d body=%s", recorder.Code, calls, recorder.Body)
			}
			var items []WitnessRequestItem
			if err := json.Unmarshal(recorder.Body.Bytes(), &items); err != nil || items == nil {
				t.Fatalf("expected JSON array: body=%s err=%v", recorder.Body, err)
			}
			if found {
				if len(items) != 1 || items[0].RequestID != id || items[0].Status != "RECHARGE_FINALIZED" || items[0].Amount != "100" {
					t.Fatalf("unexpected exact result: %+v", items)
				}
			} else if len(items) != 0 {
				t.Fatalf("missing request returned %+v", items)
			}
		})
	}
}

func TestWitnessRequestPointLookupProxyRejectsInvalidIDBeforeNetwork(t *testing.T) {
	srv := newFrostWithdrawV2TestServer([]string{"node.example:443"}, func(req *http.Request) (*http.Response, error) {
		t.Fatalf("invalid lookup reached upstream: %s", req.URL)
		return nil, fmt.Errorf("unexpected request")
	})
	for _, id := range []string{"", " ", strings.Repeat("a", 257)} {
		recorder := httptest.NewRecorder()
		srv.handleWitnessRequests(recorder, httptest.NewRequest(http.MethodGet, "/api/witness/requests?request_id="+url.QueryEscape(id), nil))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body)
		}
	}
}

func TestWitnessMyRequestsProxyIncludesHistoryAndShelveMetadata(t *testing.T) {
	const witnessAddr = "witness+history"
	srv := newFrostWithdrawV2TestServer([]string{"node.example:443"}, func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/witness/my_requests" || req.URL.Query().Get("witness") != witnessAddr || req.URL.Query().Get("include_history") != "1" {
			t.Fatalf("unexpected upstream query: %s", req.URL)
		}
		return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.RechargeRequestList{
			Requests: []*pb.RechargeRequest{{
				RequestId:       "req-shelved",
				Status:          pb.RechargeRequestStatus_RECHARGE_SHELVED,
				SelectionHeight: 80,
				DeadlineHeight:  100,
				ShelveHeight:    100,
				Round:           1,
			}},
		})
	})
	recorder := httptest.NewRecorder()
	srv.handleWitnessMyRequests(recorder, httptest.NewRequest(http.MethodGet, "/api/witness/my_requests?node=node.example:443&witness="+url.QueryEscape(witnessAddr), nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body)
	}
	var items []WitnessRequestItem
	if err := json.Unmarshal(recorder.Body.Bytes(), &items); err != nil {
		t.Fatalf("decode items: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("items=%v", items)
	}
	got := items[0]
	if got.SelectionHeight != 80 || got.LastVotingDeadlineHeight != 100 || got.ShelveHeight != 100 || got.ShelveReason != "NO_ELIGIBLE_REPLACEMENT_WITNESSES" {
		t.Fatalf("shelve metadata=%+v", got)
	}
}

func TestWitnessRequestEventLookupProxyValidatesAndForwards(t *testing.T) {
	evmHash := "0x" + strings.Repeat("ab", 32)
	btcHash := strings.Repeat("cd", 32)
	trxHash := strings.Repeat("ef", 32)
	cases := []struct {
		name      string
		query     string
		wantChain string
		wantHash  string
		wantKey   string
		wantVal   string
		protoReq  *pb.RechargeRequest
	}{
		{
			name: "eth-index-zero", query: "chain=ETH&native_tx_hash=" + evmHash + "&deposit_event_index=0",
			wantChain: "eth", wantHash: evmHash, wantKey: "deposit_event_index", wantVal: "0",
			protoReq: &pb.RechargeRequest{RequestId: "req-eth-0", NativeChain: "eth", NativeTxHash: evmHash, DepositProtocol: 2, DepositEventIndex: 0, Status: pb.RechargeRequestStatus_RECHARGE_VOTING},
		},
		{
			name: "bsc-alias-normalized", query: "chain=BSC&native_tx_hash=" + evmHash + "&deposit_event_index=7",
			wantChain: "bnb", wantHash: evmHash, wantKey: "deposit_event_index", wantVal: "7",
			protoReq: &pb.RechargeRequest{RequestId: "req-bnb-7", NativeChain: "bnb", NativeTxHash: evmHash, DepositProtocol: 2, DepositEventIndex: 7, Status: pb.RechargeRequestStatus_RECHARGE_FINALIZED},
		},
		{
			name: "trx-event", query: "chain=TRX&native_tx_hash=" + trxHash + "&deposit_event_index=3",
			wantChain: "trx", wantHash: trxHash, wantKey: "deposit_event_index", wantVal: "3",
			protoReq: &pb.RechargeRequest{RequestId: "req-trx-3", NativeChain: "trx", NativeTxHash: trxHash, DepositProtocol: 2, DepositEventIndex: 3, Status: pb.RechargeRequestStatus_RECHARGE_CHALLENGE_PERIOD},
		},
		{
			name: "btc-vout-zero", query: "chain=BTC&native_tx_hash=" + btcHash + "&native_vout=0",
			wantChain: "btc", wantHash: btcHash, wantKey: "native_vout", wantVal: "0",
			protoReq: &pb.RechargeRequest{RequestId: "req-btc-0", NativeChain: "btc", NativeTxHash: btcHash, NativeVout: 0, Status: pb.RechargeRequestStatus_RECHARGE_FINALIZED},
		},
	}
	for _, tc := range cases {
		for _, found := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/found=%v", tc.name, found), func(t *testing.T) {
				calls := 0
				srv := newFrostWithdrawV2TestServer([]string{"node.example:443"}, func(req *http.Request) (*http.Response, error) {
					calls++
					q := req.URL.Query()
					if req.URL.Path != "/witness/requests" || len(q) != 3 ||
						q.Get("chain") != tc.wantChain || q.Get("native_tx_hash") != tc.wantHash || q.Get(tc.wantKey) != tc.wantVal {
						t.Fatalf("unexpected upstream query: %s", req.URL)
					}
					list := &pb.RechargeRequestList{}
					if found {
						list.Requests = []*pb.RechargeRequest{tc.protoReq}
					}
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, list)
				})
				rec := httptest.NewRecorder()
				srv.handleWitnessRequests(rec, httptest.NewRequest(http.MethodGet, "/api/witness/requests?node=node.example:443&"+tc.query, nil))
				if rec.Code != http.StatusOK || calls != 1 {
					t.Fatalf("status=%d calls=%d body=%s", rec.Code, calls, rec.Body)
				}
				var items []WitnessRequestItem
				if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil || items == nil {
					t.Fatalf("expected non-nil JSON array: body=%s err=%v", rec.Body, err)
				}
				if !found {
					if len(items) != 0 {
						t.Fatalf("expected empty list, got %+v", items)
					}
					return
				}
				if len(items) != 1 || items[0].RequestID != tc.protoReq.RequestId {
					t.Fatalf("unexpected items: %+v", items)
				}
				if tc.wantChain == "btc" {
					if items[0].NativeVout == nil || *items[0].NativeVout != tc.protoReq.NativeVout || !strings.Contains(rec.Body.String(), `"native_vout":0`) {
						t.Fatalf("missing native_vout=0 in %s", rec.Body)
					}
				} else if items[0].DepositEventIndex == nil || *items[0].DepositEventIndex != tc.protoReq.DepositEventIndex {
					t.Fatalf("missing deposit_event_index in %s", rec.Body)
				}
			})
		}
	}
}

func TestWitnessRequestEventLookupProxyRejectsInvalidInputsBeforeNetwork(t *testing.T) {
	evmHash := "0x" + strings.Repeat("ab", 32)
	btcHash := strings.Repeat("cd", 32)
	trxHash := strings.Repeat("ef", 32)
	srv := newFrostWithdrawV2TestServer([]string{"node.example:443"}, func(req *http.Request) (*http.Response, error) {
		t.Fatalf("invalid event lookup reached upstream: %s", req.URL)
		return nil, fmt.Errorf("unexpected upstream request")
	})
	badQueries := []string{
		"request_id=r1&chain=eth&native_tx_hash=" + evmHash + "&deposit_event_index=0",
		"request_id=r1&deposit_event_index=0",
		"request_id=r1&native_vout=0",
		"deposit_event_index=0",
		"native_vout=0",
		"chain=sol&native_tx_hash=" + btcHash + "&deposit_event_index=0",
		"chain=eth&native_tx_hash=" + strings.Repeat("ab", 32) + "&deposit_event_index=0",
		"chain=eth&native_tx_hash=0x" + strings.Repeat("AB", 32) + "&deposit_event_index=0",
		"chain=eth&native_tx_hash=" + url.QueryEscape(" "+evmHash) + "&deposit_event_index=0",
		"chain=eth&native_tx_hash=0x1234&deposit_event_index=0",
		"chain=btc&native_tx_hash=0x" + btcHash + "&native_vout=0",
		"chain=btc&native_tx_hash=" + strings.Repeat("CD", 32) + "&native_vout=0",
		"chain=trx&native_tx_hash=0x" + trxHash + "&deposit_event_index=0",
		"chain=trx&native_tx_hash=" + strings.Repeat("EF", 32) + "&deposit_event_index=0",
		"chain=btc&native_tx_hash=" + btcHash + "&deposit_event_index=0",
		"chain=btc&native_tx_hash=" + btcHash,
		"chain=eth&native_tx_hash=" + evmHash + "&native_vout=0",
		"chain=eth&native_tx_hash=" + evmHash,
		"chain=eth&native_tx_hash=" + evmHash + "&deposit_event_index=-1",
		"chain=eth&native_tx_hash=" + evmHash + "&deposit_event_index=%2B0",
		"chain=eth&native_tx_hash=" + evmHash + "&deposit_event_index=01",
		"chain=eth&native_tx_hash=" + evmHash + "&deposit_event_index=abc",
		"chain=eth&native_tx_hash=" + evmHash + "&deposit_event_index=4294967296",
		"chain=eth&native_tx_hash=" + evmHash + "&deposit_event_index=",
		"chain=btc&native_tx_hash=" + btcHash + "&native_vout=01",
		"chain=btc&native_tx_hash=" + btcHash + "&native_vout=4294967296",
	}
	for _, q := range badQueries {
		t.Run(q, func(t *testing.T) {
			rec := httptest.NewRecorder()
			srv.handleWitnessRequests(rec, httptest.NewRequest(http.MethodGet, "/api/witness/requests?"+q, nil))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("query=%q status=%d body=%s", q, rec.Code, rec.Body)
			}
		})
	}
}

func TestWitnessRequestLookupResourceGuardWorkClass(t *testing.T) {
	evmHash := "0x" + strings.Repeat("ab", 32)
	listReq := httptest.NewRequest(http.MethodGet, "/api/witness/requests?node=node1", nil)
	if got := explorerBudgetForRequest(listReq).class; got != explorerWorkHeavy {
		t.Fatalf("list work class = %q, want %q", got, explorerWorkHeavy)
	}
	idReq := httptest.NewRequest(http.MethodGet, "/api/witness/requests?node=node1&request_id=r1", nil)
	if got := explorerBudgetForRequest(idReq).class; got != explorerWorkRead {
		t.Fatalf("request_id lookup work class = %q, want %q", got, explorerWorkRead)
	}
	eventReq := httptest.NewRequest(http.MethodGet, "/api/witness/requests?node=node1&chain=eth&native_tx_hash="+evmHash+"&deposit_event_index=0", nil)
	if got := explorerBudgetForRequest(eventReq).class; got != explorerWorkRead {
		t.Fatalf("event lookup work class = %q, want %q", got, explorerWorkRead)
	}
}

func TestWitnessSelectionReadyHeightCalculationAndProxyFields(t *testing.T) {
	if got := witnessSelectionReadyHeight(0, 3); got != 0 {
		t.Fatalf("zero selectionHeight gave %d", got)
	}
	if got := witnessSelectionReadyHeight(5150, 0); got != 5150 {
		t.Fatalf("mix=0 clamp gave %d, want 5150", got)
	}
	if got := witnessSelectionReadyHeight(5150, 3); got != 5152 {
		t.Fatalf("mix=3 gave %d, want 5152", got)
	}
	if got := witnessSelectionReadyHeight(^uint64(0)-1, 5); got != ^uint64(0) {
		t.Fatalf("overflow saturation gave %d", got)
	}

	cases := []struct {
		name      string
		cfg       *config.Config
		selHeight uint64
		wantReady uint64
		wantCh    uint64
	}{
		{"nil-cfg-defaults-mix-3", nil, 5150, 5152, 5202},
		{"custom-mix-5", &config.Config{Witness: config.WitnessConfig{BeaconMixBlocks: 5}}, 5150, 5154, 5204},
		{"zero-mix-clamped-1", &config.Config{Witness: config.WitnessConfig{BeaconMixBlocks: 0}}, 5150, 5150, 5200},
		{"zero-selection-omitted", nil, 0, 0, 5202},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			paths := []string{}
			srv := newFrostWithdrawV2TestServer([]string{"node.example:443"}, func(req *http.Request) (*http.Response, error) {
				paths = append(paths, req.URL.Path)
				switch req.URL.Path {
				case "/witness/requests":
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.RechargeRequestList{
						Requests: []*pb.RechargeRequest{{
							RequestId:       "req-sel",
							Status:          pb.RechargeRequestStatus_RECHARGE_PENDING_SELECTION,
							CreateHeight:    5144,
							SelectionHeight: tc.selHeight,
							ChallengeId:     "ch-1",
						}},
					})
				case "/witness/challenges":
					return frostWithdrawV2ProtoResponse(req, http.StatusOK, &pb.ChallengeRecordList{
						Records: []*pb.ChallengeRecord{{
							ChallengeId:     "ch-1",
							RequestId:       "req-sel",
							Status:          pb.ChallengeStatus_CHALLENGE_PENDING_SELECTION,
							SelectionHeight: 5200,
						}},
					})
				default:
					t.Fatalf("unexpected upstream call: %s", req.URL)
					return nil, fmt.Errorf("unexpected path")
				}
			})
			srv.cfg = tc.cfg
			rec := httptest.NewRecorder()
			srv.handleWitnessRequests(rec, httptest.NewRequest(http.MethodGet, "/api/witness/requests?node=node.example:443&request_id=req-sel", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
			}
			if len(paths) != 2 {
				t.Fatalf("expected exactly 2 upstream calls (no /witness/config), got %v", paths)
			}
			var items []WitnessRequestItem
			if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil || len(items) != 1 {
				t.Fatalf("decode=%v items=%+v", err, items)
			}
			if items[0].SelectionReadyHeight != tc.wantReady || items[0].ChallengeSelectionReadyHeight != tc.wantCh {
				t.Fatalf("got ready=%d chReady=%d, want %d/%d", items[0].SelectionReadyHeight, items[0].ChallengeSelectionReadyHeight, tc.wantReady, tc.wantCh)
			}
			if tc.selHeight == 0 && strings.Contains(rec.Body.String(), `"selection_ready_height"`) {
				t.Fatalf("selection_ready_height should be omitted when zero: %s", rec.Body)
			}
		})
	}
}
