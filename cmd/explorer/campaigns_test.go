package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"dex/assetid"

	"github.com/stretchr/testify/require"
)

func makeHexAddr(i int) string {
	return fmt.Sprintf("0x%040x", i+1)
}

func newCampaignsTestServer(store *campaignStore) *http.ServeMux {
	srv := &server{campaignsStore: store}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/campaigns", srv.handleCampaignsList)
	mux.HandleFunc("/api/campaigns/leaderboard", srv.handleCampaignLeaderboard)
	mux.HandleFunc("/api/campaigns/address", srv.handleCampaignAddress)
	return mux
}

func TestCampaignsBuiltinDefaultAndRoutes(t *testing.T) {
	store := newCampaignStore("")
	mux := newCampaignsTestServer(store)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/campaigns", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	var list campaignsListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	require.Equal(t, "builtin_default", list.DataSource)
	require.GreaterOrEqual(t, len(list.Campaigns), 3)
	require.Equal(t, "protocol-maker-rebates", list.Campaigns[0].ID)
	require.Equal(t, "permanent", list.Campaigns[0].Status)

	                 
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/campaigns?type=maker_incentive&status=upcoming", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var filtered campaignsListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &filtered))
	require.Len(t, filtered.Campaigns, 1)
	require.Equal(t, "cold-start-maker-incentive", filtered.Campaigns[0].ID)

	                                                                                    
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/campaigns/leaderboard?campaign_id=cold-start-maker-incentive&address="+makeHexAddr(1), nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var lb campaignLeaderboardResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &lb))
	require.Nil(t, lb.Epoch)
	require.Empty(t, lb.Items)
	require.NotNil(t, lb.Lookup)
	require.False(t, lb.Lookup.Found)

	                                                                                     
	for _, path := range []string{"/api/campaigns", "/api/campaigns/leaderboard", "/api/campaigns/address"} {
		budget := explorerBudgetForRoute(path)
		require.Equal(t, explorerWorkRead, budget.class, "route %s must use readLane", path)
	}
}

func TestCampaignsDirectoryModeSettlementAndHotReload(t *testing.T) {
	dir := t.TempDir()
	epochsDir := filepath.Join(dir, "epochs")
	require.NoError(t, os.Mkdir(epochsDir, 0o700))

	manifest := campaignsFilePayload{
		Version:   1,
		UpdatedAt: "2026-11-24T12:00:00Z",
		Campaigns: []campaignFileRow{
			{
				ID:             "maker-s1",
				Type:           "maker_incentive",
				Status:         "active",
				TitleZh:        "做市第一季",
				TitleEn:        "Maker Season 1",
				SummaryZh:      "核心交易对周结算",
				SummaryEn:      "Core pairs weekly pool",
				RewardToken:    assetid.FB,
				RewardDecimals: 8,
			},
		},
	}
	rawManifest, err := json.Marshal(manifest)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "campaigns.json"), rawManifest, 0o600))

	alice := makeHexAddr(10)
	bob := makeHexAddr(20)
	ep1 := epochFilePayload{
		CampaignID:        "maker-s1",
		EpochID:           "2026-W47",
		Status:            "settled",
		StartTime:         "2026-11-16T00:00:00Z",
		EndTime:           "2026-11-23T00:00:00Z",
		Mode:              "LINEAR_SPLIT",
		TotalPoolRaw:      "100000000000",
		DistributedRaw:    "99999999990",
		UnallocatedRaw:    "0",
		DustRemainderRaw:  "10",
		TotalGasRebateRaw: "500000",
		BookPoolRatio:     "0.8",
		VolumePoolRatio:   "0.2",
		SnapshotCount:     10080,
		Markets: []campaignMarketConfig{
			{Pair: "BTC_ETH.USDT", MarketType: "SPOT", MaxSpread: "0.005", DecayExponent: 2, MinOrderNotional: "50"},
		},
		Users: []epochUserInput{
			{Owner: strings.ToUpper(bob), BookScore: "250", MakerVolume: "10000", BookPayoutRaw: "20000000000", VolumePayoutRaw: "5000000000", TotalPayoutRaw: "25000000000", GasRebateRaw: "100000"},
			{Owner: alice, BookScore: "750", MakerVolume: "30000", BookPayoutRaw: "60000000000", VolumePayoutRaw: "14999999990", TotalPayoutRaw: "74999999990", GasRebateRaw: "400000"},
		},
	}
	rawEp1, err := json.Marshal(ep1)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(epochsDir, "2026-W47.json"), rawEp1, 0o600))

	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	store := newCampaignStore(dir)
	store.nowFn = func() time.Time { return now }
	store.lastCheckUnixNano.Store(now.UnixNano())
	mux := newCampaignsTestServer(store)

	                                                                                                
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/campaigns/leaderboard?campaign_id=maker-s1&limit=1&address="+strings.ToUpper(bob), nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var lb campaignLeaderboardResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &lb))
	require.Equal(t, "file", lb.DataSource)
	require.Equal(t, "2026-W47", lb.Epoch.EpochID)
	require.Equal(t, 2, lb.Total)
	require.True(t, lb.HasMore)
	require.Len(t, lb.Items, 1)
	require.Equal(t, alice, lb.Items[0].Owner)
	require.Equal(t, 1, lb.Items[0].Rank)
	require.Equal(t, 7500, lb.Items[0].ScoreShareBPS)
	require.NotNil(t, lb.Lookup)
	require.True(t, lb.Lookup.Found)
	require.Equal(t, 2, lb.Lookup.Row.Rank)
	require.Equal(t, 2500, lb.Lookup.Row.ScoreShareBPS)

	                                        
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/campaigns/address?address="+alice, nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var addrResp campaignAddressResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &addrResp))
	require.Len(t, addrResp.Entries, 1)
	require.Len(t, addrResp.SettledTotals, 1)
	require.Equal(t, "74999999990", addrResp.SettledTotals[0].TotalPayoutRaw)
	require.Equal(t, "400000", addrResp.SettledTotals[0].GasRebateRaw)

	                                                                      
	ep2 := epochFilePayload{
		CampaignID:   "maker-s1",
		EpochID:      "2026-W48",
		Status:       "live",
		StartTime:    "2026-11-23T00:00:00Z",
		EndTime:      "2026-11-30T00:00:00Z",
		TotalPoolRaw: "120000000000",
		Users:        []epochUserInput{{Owner: bob, BookScore: "500", TotalPayoutRaw: "120000000000"}},
	}
	rawEp2, err := json.Marshal(ep2)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(epochsDir, "2026-W48.json"), rawEp2, 0o600))

	now = now.Add(campaignsReloadInterval + time.Second)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/campaigns/leaderboard?campaign_id=maker-s1", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var lb2 campaignLeaderboardResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &lb2))
	require.Equal(t, "file", lb2.DataSource)
	require.Equal(t, "2026-W48", lb2.Epoch.EpochID)                                            
	require.Len(t, lb2.Epochs, 2)

	                                                                                           
	require.NoError(t, os.WriteFile(filepath.Join(epochsDir, "2026-W48.json"), []byte("{bad-json"), 0o600))
	now = now.Add(campaignsReloadInterval + time.Second)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/campaigns/leaderboard?campaign_id=maker-s1", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var lbStale campaignLeaderboardResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &lbStale))
	require.Equal(t, "degraded_stale", lbStale.DataSource)
	require.Equal(t, "2026-W48", lbStale.Epoch.EpochID)

	                                           
	require.NoError(t, os.WriteFile(filepath.Join(epochsDir, "2026-W48.json"), rawEp2, 0o600))
	now = now.Add(campaignsReloadInterval + time.Second)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/campaigns/leaderboard?campaign_id=maker-s1", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var lbRecovered campaignLeaderboardResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &lbRecovered))
	require.Equal(t, "file", lbRecovered.DataSource)
}

func TestCampaignsValidationAndNegativeControls(t *testing.T) {
	t.Run("unknown_field_rejected", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "c.json")
		require.NoError(t, os.WriteFile(f, []byte(`{"version":1,"extra":true,"campaigns":[]}`), 0o600))
		_, _, err := loadCampaignsFromPath(f)
		require.Error(t, err)
	})

	t.Run("conservation_mismatch_rejected", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "c.json")
		p := campaignsFilePayload{
			Version: 1,
			Campaigns: []campaignFileRow{{
				ID: "c1", Type: "maker_incentive", Status: "ended", TitleEn: "T",
				Epochs: []epochFilePayload{{
					EpochID: "E1", Status: "settled",
					TotalPoolRaw: "100", DistributedRaw: "50", UnallocatedRaw: "10", DustRemainderRaw: "1",
					Users: []epochUserInput{{Owner: makeHexAddr(1), TotalPayoutRaw: "50"}},
				}},
			}},
		}
		b, _ := json.Marshal(p)
		require.NoError(t, os.WriteFile(f, b, 0o600))
		_, _, err := loadCampaignsFromPath(f)
		require.ErrorContains(t, err, "conservation mismatch")
	})

	t.Run("user_sum_mismatch_rejected", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "c.json")
		p := campaignsFilePayload{
			Version: 1,
			Campaigns: []campaignFileRow{{
				ID: "c1", Type: "maker_incentive", Status: "ended", TitleEn: "T",
				Epochs: []epochFilePayload{{
					EpochID: "E1", Status: "settled",
					TotalPoolRaw: "100", DistributedRaw: "100", UnallocatedRaw: "0", DustRemainderRaw: "0",
					Users: []epochUserInput{{Owner: makeHexAddr(1), TotalPayoutRaw: "99"}},
				}},
			}},
		}
		b, _ := json.Marshal(p)
		require.NoError(t, os.WriteFile(f, b, 0o600))
		_, _, err := loadCampaignsFromPath(f)
		require.ErrorContains(t, err, "user payout sum")
	})

	t.Run("invalid_owner_and_duplicate_rejected", func(t *testing.T) {
		for _, owners := range [][]string{{"not-an-address"}, {makeHexAddr(1), strings.ToUpper(makeHexAddr(1))}} {
			f := filepath.Join(t.TempDir(), "c.json")
			users := make([]epochUserInput, len(owners))
			for i, o := range owners {
				users[i] = epochUserInput{Owner: o}
			}
			p := campaignsFilePayload{
				Version: 1,
				Campaigns: []campaignFileRow{{
					ID: "c1", Type: "maker_incentive", Status: "active", TitleEn: "T",
					Epochs: []epochFilePayload{{EpochID: "E1", Status: "live", TotalPoolRaw: "100", Users: users}},
				}},
			}
			b, _ := json.Marshal(p)
			require.NoError(t, os.WriteFile(f, b, 0o600))
			_, _, err := loadCampaignsFromPath(f)
			require.Error(t, err)
		}
	})

	t.Run("oversize_file_rejected", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "big.json")
		data := make([]byte, maxCampaignFileBytes+16)
		for i := range data {
			data[i] = ' '
		}
		require.NoError(t, os.WriteFile(f, data, 0o600))
		_, _, err := loadCampaignsFromPath(f)
		require.ErrorContains(t, err, "exceeds")
	})

	t.Run("symlink_rejected", func(t *testing.T) {
		dir := t.TempDir()
		realFile := filepath.Join(dir, "real.json")
		linkFile := filepath.Join(dir, "link.json")
		require.NoError(t, os.WriteFile(realFile, []byte(`{}`), 0o600))
		if err := os.Symlink(realFile, linkFile); err != nil {
			t.Skipf("symlink creation unavailable on this OS/privilege: %v", err)
		}
		_, _, err := loadCampaignsFromPath(linkFile)
		require.ErrorContains(t, err, "symlink")
	})

	t.Run("http_negative_params_and_methods", func(t *testing.T) {
		mux := newCampaignsTestServer(newCampaignStore(""))
		cases := []struct {
			method, url string
			wantStatus  int
		}{
			{http.MethodPost, "/api/campaigns", http.StatusMethodNotAllowed},
			{http.MethodPost, "/api/campaigns/leaderboard?campaign_id=protocol-maker-rebates", http.StatusMethodNotAllowed},
			{http.MethodDelete, "/api/campaigns/address?address=" + makeHexAddr(1), http.StatusMethodNotAllowed},
			{http.MethodGet, "/api/campaigns?type=unknown", http.StatusBadRequest},
			{http.MethodGet, "/api/campaigns?status=unknown", http.StatusBadRequest},
			{http.MethodGet, "/api/campaigns/leaderboard", http.StatusBadRequest},
			{http.MethodGet, "/api/campaigns/leaderboard?campaign_id=missing-id", http.StatusNotFound},
			{http.MethodGet, "/api/campaigns/leaderboard?campaign_id=protocol-maker-rebates&limit=0", http.StatusBadRequest},
			{http.MethodGet, "/api/campaigns/leaderboard?campaign_id=protocol-maker-rebates&cursor=!!!bad", http.StatusBadRequest},
			{http.MethodGet, "/api/campaigns/leaderboard?campaign_id=protocol-maker-rebates&address=bad", http.StatusBadRequest},
			{http.MethodGet, "/api/campaigns/address", http.StatusBadRequest},
			{http.MethodGet, "/api/campaigns/address?address=0x123", http.StatusBadRequest},
			{http.MethodGet, "/api/campaigns/address?address=" + makeHexAddr(1) + "&campaign_id=missing", http.StatusNotFound},
		}
		for _, tc := range cases {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.url, nil))
			require.Equal(t, tc.wantStatus, rec.Code, "%s %s", tc.method, tc.url)
		}
	})
}

func TestCampaignsScale10kPaginationConcurrencyAndZeroReload(t *testing.T) {
	const userCount = maxUsersPerEpoch          
	users := make([]epochUserInput, userCount)
	totalPool := 0
	for i := 0; i < userCount; i++ {
		payout := (userCount - i) * 10
		totalPool += payout
		users[i] = epochUserInput{
			Owner:          makeHexAddr(i),
			BookScore:      fmt.Sprintf("%d", (userCount-i)*100),
			MakerVolume:    fmt.Sprintf("%d", (userCount-i)*50),
			TotalPayoutRaw: fmt.Sprintf("%d", payout),
		}
	}
	f := filepath.Join(t.TempDir(), "scale10k.json")
	payload := campaignsFilePayload{
		Version:   1,
		UpdatedAt: "2026-11-24T12:00:00Z",
		Campaigns: []campaignFileRow{{
			ID: "scale-10k", Type: "maker_incentive", Status: "active", TitleEn: "Scale 10K",
			Epochs: []epochFilePayload{{
				EpochID: "W48", Status: "settled",
				TotalPoolRaw: fmt.Sprintf("%d", totalPool), DistributedRaw: fmt.Sprintf("%d", totalPool),
				UnallocatedRaw: "0", DustRemainderRaw: "0", Users: users,
			}},
		}},
	}
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f, raw, 0o600))

	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	store := newCampaignStore(f)
	store.nowFn = func() time.Time { return now }
	store.lastCheckUnixNano.Store(now.UnixNano())
	require.Equal(t, uint64(1), store.reloadCount.Load())
	mux := newCampaignsTestServer(store)

	                                                                                        
	for _, tc := range []struct {
		reqLimit, wantLen int
		wantMore          bool
	}{
		{99, 99, true},
		{100, 100, true},
		{101, 100, true},
		{500, 100, true},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/campaigns/leaderboard?campaign_id=scale-10k&limit=%d", tc.reqLimit), nil))
		require.Equal(t, http.StatusOK, rec.Code)
		var lb campaignLeaderboardResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &lb))
		require.Len(t, lb.Items, tc.wantLen)
		require.Equal(t, tc.wantMore, lb.HasMore)
		require.Equal(t, 1, lb.Items[0].Rank)
		require.Equal(t, tc.wantLen, lb.Items[len(lb.Items)-1].Rank)
	}

	                                                                                      
	seen := make(map[string]int, 300)
	cursor := ""
	expectedRank := 1
	for page := 0; page < 3; page++ {
		url := "/api/campaigns/leaderboard?campaign_id=scale-10k&limit=99"
		if cursor != "" {
			url += "&cursor=" + cursor
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		require.Equal(t, http.StatusOK, rec.Code)
		var lb campaignLeaderboardResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &lb))
		require.Len(t, lb.Items, 99)
		for _, item := range lb.Items {
			require.Equal(t, expectedRank, item.Rank)
			_, dup := seen[item.Owner]
			require.False(t, dup)
			seen[item.Owner] = item.Rank
			expectedRank++
		}
		cursor = lb.NextCursor
	}
	require.Len(t, seen, 297)

	                                                                                                 
	targetAddr := makeHexAddr(userCount - 1)
	var wg sync.WaitGroup
	started := time.Now()
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec := httptest.NewRecorder()
			if idx%2 == 0 {
				mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/campaigns/leaderboard?campaign_id=scale-10k&limit=20&address="+targetAddr, nil))
				require.Equal(t, http.StatusOK, rec.Code)
				var lb campaignLeaderboardResponse
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &lb))
				require.True(t, lb.Lookup.Found)
				require.Equal(t, userCount, lb.Lookup.Row.Rank)
			} else {
				mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/campaigns/address?address="+targetAddr, nil))
				require.Equal(t, http.StatusOK, rec.Code)
				var ar campaignAddressResponse
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &ar))
				require.Len(t, ar.Entries, 1)
				require.Equal(t, userCount, ar.Entries[0].Row.Rank)
			}
		}(i)
	}
	wg.Wait()
	elapsed := time.Since(started)
	require.Equal(t, uint64(1), store.reloadCount.Load(), "must perform 0 disk reloads within 5s TTL window")
	t.Logf("scale10k 100 concurrent requests (50 leaderboard+O(1) lookup + 50 address): elapsed=%s reloads=%d", elapsed, store.reloadCount.Load())
}
