package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"dex/assetid"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/rent"
	"google.golang.org/protobuf/proto"
)

const fundPagePath = "/account/balances/page"

func recycleFundTestServer(t *testing.T, handler http.HandlerFunc) *server {
	t.Helper()
	node := httptest.NewTLSServer(handler)
	t.Cleanup(node.Close)
	addr := strings.TrimPrefix(node.URL, "https://")
	return &server{client: node.Client(), timeout: time.Second, defaultNodes: []string{addr}, allowedNodes: map[string]struct{}{addr: {}}}
}

func checkFundPageRequest(t *testing.T, r *http.Request) string {
	t.Helper()
	q := r.URL.Query()
	if r.Method != http.MethodGet || r.URL.Path != fundPagePath || q.Get("address") != rent.RecycleFundAccount || q.Get("limit") != "128" {
		t.Errorf("unexpected request %s %s", r.Method, r.URL)
	}
	return q.Get("cursor")
}

func checkFundAccount(t *testing.T, resp addressResponse, complete bool, total string) *accountInfo {
	t.Helper()
	a := resp.Account
	if resp.Error != "" || a == nil {
		t.Fatalf("fund lookup failed: %+v", resp)
	}
	if !a.Exists || a.Address != rent.RecycleFundAccount || a.AccountKind != "protocol" || a.BalancesComplete == nil ||
		*a.BalancesComplete != complete || a.TotalFBAsset != total || a.FBBalanceBuckets != total || a.FBIndexedClaims != "0" || a.RentStatus != nil {
		t.Fatalf("unexpected projection %+v", a)
	}
	return a
}

func TestRecycleFundPageBoundaries(t *testing.T) {
	for _, size := range []int{0, 127, 128, 129, 257} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			var ids []string
			for i := 0; i < size; i++ {
				id := fmt.Sprintf("br_%064x", i)
				if i == 0 {
					id = rent.FeeToken
				}
				ids = append(ids, id)
			}
			offset, calls := 0, 0
			srv := recycleFundTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				cursor := checkFundPageRequest(t, r)
				if calls == 0 && cursor != "" || calls > 0 && (offset == size || cursor != ids[offset-1]) {
					t.Errorf("unexpected call %d offset %d cursor %q", calls, offset, cursor)
					http.Error(w, "bad cursor", http.StatusBadRequest)
					return
				}
				calls++
				end := min(offset+128, size)
				rows := make(map[string]*pb.TokenBalance)
				for _, id := range ids[offset:end] {
					if id == rent.FeeToken {
						rows[id] = &pb.TokenBalance{Balance: "9007199254740993", OrderFrozenBalance: "1", MinerLockedBalance: "2", LiquidLockedBalance: "3", WitnessLockedBalance: "4", LeverageLockedBalance: "5"}
					} else {
						rows[id] = &pb.TokenBalance{OrderFrozenBalance: "3"}
					}
				}
				offset = end
				next := ""
				if end < size {
					next = ids[end-1]
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"balances": rows, "next_cursor": next})
			})
			total := "0"
			if size > 0 {
				total = "9007199254741008"
			}
			a := checkFundAccount(t, requestAddressForTest(t, srv, "", rent.RecycleFundAccount), true, total)
			if len(a.Balances) != size || calls != max(1, (size+127)/128) {
				t.Fatalf("%d balances and %d requests for %d assets", len(a.Balances), calls, size)
			}
			if size > 1 {
				expectedFB := &tokenBalance{Balance: "9007199254740993", OrderFrozenBalance: "1", MinerLockedBalance: "2", LiquidLockedBalance: "3", WitnessLockedBalance: "4", LeverageLockedBalance: "5"}
				if !reflect.DeepEqual(a.Balances[rent.FeeToken], expectedFB) || !reflect.DeepEqual(a.Balances[ids[size-1]], &tokenBalance{Balance: "0", OrderFrozenBalance: "3"}) {
					t.Fatal("FB or token buckets lost during pagination")
				}
			}
		})
	}
}

func TestRecycleFundIncompleteOrInvalidPagePropagates(t *testing.T) {
	tests := []struct {
		name    string
		initial string
		status  int
		body    string
	}{
		{"first page error", "", 503, "unavailable"},
		{"in-band error", "", 200, `{"error":"state unavailable"}`},
		{"parse error", "", 200, `{`},
		{"no balances map", "", 200, `{}`},
		{"wrong cursor", "", 200, `{"balances":{"A":{}},"next_cursor":"Z"}`},
		{"empty page with cursor", "", 200, `{"balances":{},"next_cursor":"A"}`},
		{"negative bucket", "", 200, `{"balances":{"0x0000000000000000000000000000000000000000000000000000000000000001":{"miner_locked_balance":"-1"}}}`},
		{"nil balance", "", 200, `{"balances":{"0x0000000000000000000000000000000000000000000000000000000000000001":null}}`},
		{"invalid asset", "", 200, `{"balances":{"A B":{}}}`},
		{"repeated row", `{"balances":{"A":{}},"next_cursor":"A"}`, 200, `{"balances":{"A":{}}}`},
		{"second page 404", `{"balances":{"0x0000000000000000000000000000000000000000000000000000000000000001":{"balance":"12"}},"next_cursor":"0x0000000000000000000000000000000000000000000000000000000000000001"}`, 404, "404 page not found"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			s := recycleFundTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				checkFundPageRequest(t, r)
				calls++
				if calls == 1 && tc.initial != "" {
					_, _ = io.WriteString(w, tc.initial)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			resp := requestAddressForTest(t, s, "", rent.RecycleFundAccount)
			if resp.Account != nil || resp.Error == "" || calls != 1 && tc.initial == "" || calls != 2 && tc.initial != "" {
				t.Fatalf("calls=%d resp=%+v", calls, resp)
			}
		})
	}
}

func TestRecycleFundLegacyBalances(t *testing.T) {
	tests := []struct {
		name, summary, balancesErr, summaryErr string
		rows                                   map[string]*pb.TokenBalance
		fails                                  bool
	}{
		{name: "actual buckets", rows: map[string]*pb.TokenBalance{assetid.FB: {Balance: "7", OrderFrozenBalance: "2"}, "br_test": {Balance: "16"}}, summary: "9"},
		{name: "omitted FB remains unknown", rows: map[string]*pb.TokenBalance{"br_test": {Balance: "16"}}, summary: "12566848520"},
		{name: "empty list with FB holdings", summary: "12566848520"},
		{name: "empty list with no FB", summary: "0"},
		{name: "no second FB lookup on moving chain", rows: map[string]*pb.TokenBalance{assetid.FB: {Balance: "1"}}, summary: "1", summaryErr: "a later view is unavailable"},
		{name: "balance listing failed", balancesErr: "storage failed", fails: true},
		{name: "summary failed", summaryErr: "storage failed", fails: true},
		{name: "invalid summary", summary: "-8", fails: true},
		{name: "invalid legacy row", rows: map[string]*pb.TokenBalance{assetid.FB: {WitnessLockedBalance: "bad"}}, summary: "0", fails: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			paths := []string{}
			s := recycleFundTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				switch r.URL.Path {
				case fundPagePath:
					checkFundPageRequest(t, r)
					http.NotFound(w, r)
				case "/getaccountbalances":
					var q pb.GetAccountBalancesRequest
					body, err := io.ReadAll(r.Body)
					if err != nil || r.Method != http.MethodPost || proto.Unmarshal(body, &q) != nil || q.Address != rent.RecycleFundAccount {
						t.Errorf("wrong legacy lookup %v", &q)
					}
					data, _ := proto.Marshal(&pb.GetAccountBalancesResponse{Balances: tc.rows, Error: tc.balancesErr})
					_, _ = w.Write(data)
				case "/account/asset":
					if q := r.URL.Query(); q.Get("address") != rent.RecycleFundAccount || q.Get("token") != rent.FeeToken {
						t.Errorf("wrong asset lookup %s", r.URL)
					}
					writeAccountAssetForTest(t, w, rent.RecycleFundAccount, tc.summary, tc.summaryErr)
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
					http.NotFound(w, r)
				}
			})
			resp := requestAddressForTest(t, s, "", rent.RecycleFundAccount)
			if tc.fails {
				if resp.Error == "" || resp.Account != nil {
					t.Fatalf("expected an error: %+v", resp)
				}
				return
			}
			a := checkFundAccount(t, resp, false, tc.summary)
			expectedPaths := []string{fundPagePath, "/getaccountbalances"}
			if tc.rows[rent.FeeToken] == nil {
				expectedPaths = append(expectedPaths, "/account/asset")
			}
			if !reflect.DeepEqual(paths, expectedPaths) || len(a.Balances) != len(tc.rows) {
				t.Fatalf("paths=%v balances=%v", paths, a.Balances)
			}
			for id, balance := range tc.rows {
				if !reflect.DeepEqual(a.Balances[id], accountTokenBalance(balance)) {
					t.Fatalf("legacy asset %q = %+v", id, a.Balances[id])
				}
			}
		})
	}
}

func TestRecycleFundLocalAndNodeSelection(t *testing.T) {
	manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("fund-test", 0))
	if err != nil {
		t.Fatal(err)
	}
	manager.InitWriteQueue(32, time.Hour)
	t.Cleanup(manager.Close)
	s := &server{nodeDB: manager, allowedNodes: map[string]struct{}{"127.0.0.1:6000": {}}}
	checkFundAccount(t, requestAddressForTest(t, s, "", rent.RecycleFundAccount), true, "0")
	data, err := proto.Marshal(&pb.TokenBalanceRecord{Address: rent.RecycleFundAccount, Token: rent.FeeToken, Balance: &pb.TokenBalance{Balance: "42"}})
	if err != nil {
		t.Fatal(err)
	}
	manager.EnqueueSet(keys.KeyBalance(rent.RecycleFundAccount, rent.FeeToken), string(data))
	if err := manager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	a := checkFundAccount(t, requestAddressForTest(t, s, "", rent.RecycleFundAccount), true, "42")
	if len(a.Balances) != 1 || a.Balances[assetid.FB].Balance != "42" {
		t.Fatalf("wrong local balances: %v", a.Balances)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/address", strings.NewReader(`{"address":"__rent_recycle_fund__","require_remote":true}`))
	rec := httptest.NewRecorder()
	s.handleAddress(rec, req)
	var resp addressResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Account != nil || resp.Error != "an authoritative node is required" {
		t.Fatalf("require_remote: %s", rec.Body.String())
	}
	resp = requestAddressForTest(t, s, "127.0.0.1:9999", rent.RecycleFundAccount)
	if resp.Account != nil || resp.Error != "node is not allowed" {
		t.Fatalf("disallowed node: %+v", resp)
	}
}
