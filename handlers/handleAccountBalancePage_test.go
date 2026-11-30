package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/rent"
	"github.com/stretchr/testify/require"
)

func TestAccountBalancePageBoundaries(t *testing.T) {
	manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("account-balance-page", 0))
	require.NoError(t, err)
	defer manager.Close()
	manager.InitWriteQueue(2048, time.Hour)
	hm := &HandlerManager{dbManager: manager}
	wallet := "0x" + strings.Repeat("1", 40)
	enqueueProto(t, manager, keys.KeyBalance(wallet, "foreign"), &pb.TokenBalanceRecord{
		Address: wallet, Token: "foreign", Balance: &pb.TokenBalance{Balance: "17"},
	})
	const owner = rent.RecycleFundAccount
	count := 0
	for _, n := range []int{0, 127, 128, 129, 385} {
		for ; count < n; count++ {
			id := fmt.Sprintf("0x%064x", count+1)
			record := &pb.TokenBalanceRecord{Address: owner, Token: id, Balance: &pb.TokenBalance{Balance: "1", OrderFrozenBalance: "3"}}
			if count == 0 {
				record.Address, record.Token = "", ""                                        
			}
			enqueueProto(t, manager, keys.KeyBalance(owner, id), record)
		}
		require.NoError(t, manager.ForceFlush())
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			cursor := ""
			total := 0
			for {
				req := httptest.NewRequest(http.MethodGet, "/account/balances/page?address="+owner+"&cursor="+url.QueryEscape(cursor), nil)
				w := httptest.NewRecorder()
				hm.HandleAccountBalancePage(w, req)
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				var page struct {
					Balances map[string]map[string]string `json:"balances"`
					Next     string                       `json:"next_cursor"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
				require.NotNil(t, page.Balances)
				pageSize := min(128, n-total)
				require.Len(t, page.Balances, pageSize)
				for i := 1; i <= pageSize; i++ {
					id := fmt.Sprintf("0x%064x", total+i)
					require.Equal(t, map[string]string{"balance": "1", "order_frozen_balance": "3"}, page.Balances[id])
				}
				total += pageSize
				if total == n {
					require.Empty(t, page.Next)
					break
				}
				require.Equal(t, fmt.Sprintf("0x%064x", total), page.Next)
				cursor = page.Next
			}
		})
	}
	page, cursor, err := manager.AccountBalancePage(wallet, "", 1)
	require.NoError(t, err)
	require.Empty(t, cursor)
	require.Len(t, page, 1)
	require.Equal(t, "17", page["foreign"].Balance)
}

func TestAccountBalancePageRejectsInvalidData(t *testing.T) {
	manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("balance-page-invalid", 0))
	require.NoError(t, err)
	defer manager.Close()
	manager.InitWriteQueue(128, time.Hour)
	hm := &HandlerManager{dbManager: manager}
	const owner = rent.RecycleFundAccount
	for _, test := range []struct {
		name   string
		record *pb.TokenBalanceRecord
	}{
		{"corrupt protobuf", nil},
		{"missing balance", &pb.TokenBalanceRecord{Address: owner, Token: "bad"}},
		{"wrong owner", &pb.TokenBalanceRecord{Address: "another", Balance: &pb.TokenBalance{Balance: "1"}}},
		{"wrong asset", &pb.TokenBalanceRecord{Token: "elsewhere", Balance: &pb.TokenBalance{Balance: "1"}}},
		{"malformed bucket", &pb.TokenBalanceRecord{Balance: &pb.TokenBalance{LeverageLockedBalance: "-1"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			k := keys.KeyBalance(owner, "bad")
			if test.record == nil {
				manager.EnqueueSet(k, "\xff")
			} else {
				enqueueProto(t, manager, k, test.record)
			}
			require.NoError(t, manager.ForceFlush())
			w := httptest.NewRecorder()
			hm.HandleAccountBalancePage(w, httptest.NewRequest(http.MethodGet, "/account/balances/page?address="+owner, nil))
			require.Equal(t, http.StatusInternalServerError, w.Code)
		})
	}
	for _, q := range []string{"", "address=alice", "address=" + owner + "&address=" + owner, "address=" + owner + "&limit=0", "address=" + owner + "&limit=257", "address=" + owner + "&limit=bad", "address=" + owner + "&cursor=%00", "address=" + owner + "&cursor=" + strings.Repeat("x", 257)} {
		w := httptest.NewRecorder()
		hm.HandleAccountBalancePage(w, httptest.NewRequest(http.MethodGet, "/account/balances/page?"+q, nil))
		require.Equal(t, http.StatusBadRequest, w.Code, q)
	}
	w := httptest.NewRecorder()
	hm.HandleAccountBalancePage(w, httptest.NewRequest(http.MethodPost, "/account/balances/page?address="+owner, nil))
	require.Equal(t, http.StatusMethodNotAllowed, w.Code)
	w = httptest.NewRecorder()
	(&HandlerManager{}).HandleAccountBalancePage(w, httptest.NewRequest(http.MethodGet, "/account/balances/page?address="+owner, nil))
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
}
