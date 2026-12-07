package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dex/frost/withdrawresult"
)

func TestWithdrawResultGatewayPreservesIdentityAndArchiveErrors(t *testing.T) {
	status := http.StatusOK
	response := `{"version":1,"status":"SIGNED","withdraw_id":"w","request_tx_id":"request","chain":"ETH","calldata":"0x1234"}`
	calls := 0
	s := newFrostWithdrawV2TestServer([]string{"node.example:443"}, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "node.example:443" || r.URL.Path != "/frost/withdraw/result" || r.URL.Query().Get("request_tx_id") != "request" {
			t.Fatalf("wrong outbound query: %s", r.URL)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(response)), Header: http.Header{}, Request: r}, nil
	})
	query := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.handleFrostWithdrawResult(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	for _, path := range []string{"/api/frost/withdraw/result?node=http://evil.example&request_tx_id=request", "/api/frost/withdraw/result?withdraw_id=../private", "/api/frost/withdraw/result"} {
		if w := query(path); w.Code != 400 {
			t.Fatalf("invalid input=%d %s", w.Code, w.Body)
		}
	}
	if calls != 0 {
		t.Fatal("invalid query reached node")
	}
	path := "/api/frost/withdraw/result?node=node-0&request_tx_id=request"
	w := query(path)
	var result withdrawresult.Result
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.WithdrawID != "w" || result.Calldata != "0x1234" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("result=%d %s", w.Code, w.Body)
	}
	response = `{"version":1,"status":"CANCELLED","withdraw_id":"w","request_tx_id":"request","requester":"0x1111111111111111111111111111111111111111","original_request_tx":"0x0a04deadbeef","chain":"ETH"}`
	w = query(path)
	var cancelled withdrawresult.Result
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &cancelled) != nil || cancelled.Status != "CANCELLED" || cancelled.Requester != "0x1111111111111111111111111111111111111111" || cancelled.OriginalRequestTx != "0x0a04deadbeef" {
		t.Fatalf("cancelled result=%d %s", w.Code, w.Body)
	}
	response = `{"version":1,"status":"SIGNED","withdraw_id":"w","request_tx_id":"request","chain":"ETH","calldata":"0x1234"}`
	response = strings.ReplaceAll(response, `"request_tx_id":"request"`, `"request_tx_id":"other"`)
	if w := query(path); w.Code != 502 {
		t.Fatalf("wrong identity=%d %s", w.Code, w.Body)
	}
	for _, upstream := range []int{404, 409, 410, 413} {
		status, response = upstream, `{"error":"signed transaction bytes pruned; use an archive node"}`
		if w := query(path); w.Code != upstream || !strings.Contains(w.Body.String(), "archive node") {
			t.Fatalf("upstream status=%d body=%s", w.Code, w.Body)
		}
	}
}

func TestExplorerAccountCalldataIncludesTRON(t *testing.T) {
	for _, name := range []string{"ETH", "BNB", "BASE", "ARB", "TRX", "tron"} {
		if !isExplorerAccountChain(name) {
			t.Fatalf("account calldata missing for %s", name)
		}
	}
	if isExplorerAccountChain("BTC") {
		t.Fatal("BTC mistaken for account chain")
	}
}

func TestWithdrawResultGatewayPreservesV4AndSweepFields(t *testing.T) {
	v4Body := `{
		"version":1,"status":"SIGNED","withdraw_id":"wd-v4","request_tx_id":"tx-v4","chain":"ETH","asset":"ETH.USDT",
		"amount":"100000","gross_amount":"100000","broadcast_fee":"10","net_amount":"99990","receiver":"0x2222222222222222222222222222222222222222",
		"vault_id":1,"authority_protocol":4,"dex_chain_id":"51025","calldata":"0xabcd",
		"operator_sig_e":"11","operator_sig_s":"22","guardian_sig_e":"33","guardian_sig_s":"44"
	}`
	sweepBody := `{
		"version":1,"status":"SIGNED","withdraw_id":"wd-sweep","request_tx_id":"tx-sweep","chain":"ETH","asset":"ETH.USDT",
		"amount":"100000","gross_amount":"100000","broadcast_fee":"10","net_amount":"99990","receiver":"0x4444444444444444444444444444444444444444",
		"vault_id":0,"authority_protocol":3,"dex_chain_id":"51025","calldata":"0xdeadbeef",
		"is_vault_sweep":true,"sweep_target_vault_id":1,"sweep_target_vault_address":"0x4444444444444444444444444444444444444444",
		"receive_sweep_calldata":"0xcafebabe"
	}`
	currentBody := v4Body
	s := newFrostWithdrawV2TestServer([]string{"node.example:443"}, func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(currentBody)), Header: http.Header{}, Request: r}, nil
	})
	w := httptest.NewRecorder()
	s.handleFrostWithdrawResult(w, httptest.NewRequest(http.MethodGet, "/api/frost/withdraw/result?node=node-0&withdraw_id=wd-v4", nil))
	var v4 withdrawresult.Result
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &v4) != nil {
		t.Fatalf("v4 status=%d body=%s", w.Code, w.Body)
	}
	if v4.AuthorityProtocol != 4 || v4.OperatorSigE != "11" || v4.OperatorSigS != "22" || v4.GuardianSigE != "33" || v4.GuardianSigS != "44" {
		t.Fatalf("lost V4 fields: %+v", v4)
	}

	currentBody = sweepBody
	w = httptest.NewRecorder()
	s.handleFrostWithdrawResult(w, httptest.NewRequest(http.MethodGet, "/api/frost/withdraw/result?node=node-0&withdraw_id=wd-sweep", nil))
	var sweep withdrawresult.Result
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &sweep) != nil {
		t.Fatalf("sweep status=%d body=%s", w.Code, w.Body)
	}
	if !sweep.IsVaultSweep || sweep.SweepTargetVaultID != 1 || sweep.SweepTargetVaultAddress != "0x4444444444444444444444444444444444444444" || sweep.ReceiveSweepCalldata != "0xcafebabe" {
		t.Fatalf("lost sweep fields: %+v", sweep)
	}
}

func TestWithdrawHistorySummaryDoesNotCompeteWithFullPackageDownloads(t *testing.T) {
	guard := newResourceGuard(32)
	for len(guard.gates[explorerWorkHeavy]) < cap(guard.gates[explorerWorkHeavy]) {
		guard.gates[explorerWorkHeavy] <- struct{}{}
	}
	handler := guard.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	for _, testcase := range []struct {
		query  string
		status int
	}{{"", 503}, {"?summary_only=1", 200}, {"?summary_only=true", 503}} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/frost/withdraw/result"+testcase.query, nil))
		if w.Code != testcase.status {
			t.Fatalf("query=%s status=%d expected=%d", testcase.query, w.Code, testcase.status)
		}
	}
}
