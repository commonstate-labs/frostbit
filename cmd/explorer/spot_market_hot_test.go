package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"dex/assetid"
	"dex/cmd/explorer/indexdb"
	"dex/config"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

func TestSpotWhitelistUsesDeploymentGenesisAndBindsOverridesToNetwork(t *testing.T) {
	genesis := config.DefaultGenesisConfig()
	genesis.ChainID = 99
	list, err := loadSpotAssetWhitelist(genesis, "")
	if err != nil || len(list) != len(genesis.Tokens) || list[0].AssetID != assetid.FB {
		t.Fatalf("genesis list=%v error=%v", list, err)
	}
	byID := map[string]spotListedAsset{}
	for _, asset := range list {
		byID[asset.AssetID] = asset
	}
	if usdt, trx := byID[assetid.ETHUSDT], byID[assetid.TRXUSDT]; usdt.Label != "ETH.USDT" || trx.Label != "TRX.USDT" || usdt.Source == trx.Source || *usdt.Decimals != 6 {
		t.Fatal("two sources of USDT merged")
	}
	path := filepath.Join(t.TempDir(), "spot.json")
	for _, tc := range []struct {
		file string
		want int
	}{
		{`{"chain_id":99,"include_genesis":false,"assets":[]}`, 0},
		{`{"chain_id":99,"assets":[{"asset_id":"` + assetid.FB + `","label":"FB","source":"Frostbit","decimals":8}]}`, len(list)},
		{`{"chain_id":98,"assets":[]}`, -1},
		{`{"chain_id":99,"assets":[{"asset_id":"USDT","label":"USDT","source":"Tether"}]}`, -1},
		{`{"chain_id":99,"assets":[{"asset_id":"` + assetid.FB + `","label":"FB","source":"Frostbit","verification_url":"http://example.org"}]}`, -1},
		{`{"chain_id":99,"assets":[]} {}`, -1},
	} {
		if err := os.WriteFile(path, []byte(tc.file), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := loadSpotAssetWhitelist(genesis, path)
		if tc.want < 0 && err == nil || tc.want >= 0 && (err != nil || len(got) != tc.want) {
			t.Fatalf("%s -> %v %v", tc.file, got, err)
		}
	}
	genesis.Tokens = genesis.Tokens[:1]
	got, _ := loadSpotAssetWhitelist(genesis, "")
	if len(got) != 1 {
		t.Fatal("trusted an asset absent from the configured genesis")
	}
}

func TestSpotHotAPIColdStartRetainsWhitelistAndValidatesGroup(t *testing.T) {
	s := &server{defaultNodes: []string{"127.0.0.1:16020"}, spotAssets: genesisSpotAssets(config.DefaultGenesisConfig())}
	for _, test := range []struct {
		method, query string
		status        int
	}{
		{"GET", "", 200}, {"GET", "?group=" + assetid.TRXUSDT, 200}, {"GET", "?group=USDT", 400}, {"GET", "?limit=101", 400}, {"POST", "", 405},
	} {
		w := httptest.NewRecorder()
		s.handleSpotMarketHot(w, httptest.NewRequest(test.method, "/api/spot/markets/hot"+test.query, nil))
		if w.Code != test.status {
			t.Fatalf("%s %s: %d", test.method, test.query, w.Code)
		}
		if w.Code == http.StatusOK {
			var page spotHotPage
			if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			if page.Coverage != "unavailable" || len(page.Assets) == 0 || page.WindowMinutes != 1440 || page.BandPercent != 5 || page.Pairs == nil || page.SampleMinutes != 0 || page.AsOf != 0 {
				t.Fatalf("unexpected cold start %s", w.Body.String())
			}
		}
	}
}

func TestHotMarketRoutesReturnTheirOwnCoverage(t *testing.T) {
	idb, err := indexdb.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idb.Close() })
	block := &pb.Block{Header: &pb.BlockHeader{Height: 1}, BlockHash: "block-1"}
	model := &pb.BlockReadModel{SchemaVersion: pb.BlockReadModelSchemaVersion, Height: 1, BlockId: block.BlockHash}
	if err := pb.SealBlockReadModel(model); err != nil {
		t.Fatal(err)
	}
	if err := idb.IndexBlockWithReadModel(block, model); err != nil {
		t.Fatal(err)
	}
	minute := time.Now().Truncate(time.Minute)
	                                                                       
	                                                                
	for _, offset := range []time.Duration{-2 * time.Minute, -time.Minute, 0} {
		if err := idb.SpotDepth().Sample(context.Background(), minute.Add(offset), 1); err != nil {
			t.Fatal(err)
		}
	}
	for _, offset := range []time.Duration{-time.Minute, 0} {
		if err := idb.FutureDepth().Sample(context.Background(), minute.Add(offset), 1); err != nil {
			t.Fatal(err)
		}
	}

	s := &server{indexDB: idb, defaultNodes: []string{"127.0.0.1:16020"}, spotAssets: genesisSpotAssets(config.DefaultGenesisConfig())}
	mux := http.NewServeMux()
	registerExplorerPublicRoutes(mux, s, &wsHub{})
	for _, tc := range []struct {
		kind    string
		samples int
	}{{"spot", 2}, {"future", 1}} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/"+tc.kind+"/markets/hot?group="+assetid.BTC, nil))
		var page spotHotPage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || page.SampleMinutes != tc.samples || page.Group != assetid.BTC || page.Coverage != "partial" || page.BandPercent != 5 || page.WindowMinutes != 1440 || len(page.Assets) != len(s.spotAssets) {
			t.Errorf("%s hot page: %d %s", tc.kind, w.Code, w.Body.String())
		}
	}
}

func TestSpotHotExactAssetDoesNotBecomeListed(t *testing.T) {
	issued := "0x" + strings.Repeat("a", 64)
	missing := "0x" + strings.Repeat("b", 64)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ids := r.URL.Query().Get("addresses")
		if r.URL.Path != "/listtokens" || (ids != issued && ids != missing) {
			t.Errorf("expected batch lookup for one exact asset, got %s", r.URL)
		}
		rows := []tradingPairToken{}
		if ids == issued {
			rows = append(rows, tradingPairToken{Address: issued, Type: "native", Metadata: &pb.TokenMetadata{Version: 1, Symbol: "USDT", Name: "USDT", Decimals: proto.Uint32(8)}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"exact": true, "tokens": rows})
	}))
	defer upstream.Close()
	s := &server{client: upstream.Client(), defaultNodes: []string{strings.TrimPrefix(upstream.URL, "https://")}, spotAssets: genesisSpotAssets(config.DefaultGenesisConfig())}
	for _, tc := range []struct {
		query  string
		status int
	}{
		{"asset_id=" + issued, 200}, {"asset_id=" + missing, 404}, {"asset_id=" + issued + "&group=" + assetid.FB, 400},
	} {
		w := httptest.NewRecorder()
		s.handleSpotMarketHot(w, httptest.NewRequest("GET", "/api/spot/markets/hot?"+tc.query, nil))
		if w.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.query, w.Code, w.Body.String())
		}
		if tc.status != 200 {
			continue
		}
		var page spotHotPage
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || page.Unit == nil || page.Unit.AssetID != issued || page.Unit.Label != "USDT" {
			t.Fatalf("unlisted unit %s", w.Body.String())
		}
		for _, asset := range page.Assets {
			if asset.AssetID == issued {
				t.Fatal("free comparison granted a whitelist label")
			}
		}
	}
}

func TestSpotSamplerShutdownCancelsAnInflightObservation(t *testing.T) {
	start := make(chan bool)
	done := make(chan bool)
	stop := startMarketDepthSampler(context.Background(), func(ctx context.Context, _ time.Time) (bool, error) {
		close(start)
		<-ctx.Done()
		close(done)
		return false, ctx.Err()
	})
	select {
	case <-start:
	case <-time.After(time.Second):
		t.Fatal("sampler failed to start")
	}
	stop()
	select {
	case <-done:
	default:
		t.Fatal("sampler did not join the running observation")
	}
}

func BenchmarkSpotHotColdResponse(b *testing.B) {
	s := &server{defaultNodes: []string{"127.0.0.1:16020"}, spotAssets: genesisSpotAssets(config.DefaultGenesisConfig())}
	path := "/api/spot/markets/hot?limit=" + strconv.Itoa(hotTradingPairLimit)
	req := httptest.NewRequest("GET", path, nil)
	b.ReportAllocs()
	for n := 0; n < b.N; n++ {
		s.handleSpotMarketHot(httptest.NewRecorder(), req)
	}
}
