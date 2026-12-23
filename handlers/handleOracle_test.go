package handlers

import (
	"bytes"
	"crypto/sha256"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

type oracleFeedHistoryResp struct {
	FeedID string                       `json:"feed_id"`
	Points []oracleFeedHistoryPointJSON `json:"points"`
	Error  string                       `json:"error"`
}

func newOracleHistoryTestHandler(t *testing.T) (*HandlerManager, *db.Manager) {
	t.Helper()
	dbMgr, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("oracle-history-test", 0))
	if err != nil {
		t.Fatalf("new db manager: %v", err)
	}
	dbMgr.InitWriteQueue(4096, time.Hour)
	t.Cleanup(func() { dbMgr.Close() })
	return &HandlerManager{dbManager: dbMgr}, dbMgr
}

func enqueueOracleProto(t *testing.T, dbMgr *db.Manager, key string, msg proto.Message) {
	t.Helper()
	raw, err := proto.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal %s: %v", key, err)
	}
	dbMgr.EnqueueSet(key, string(raw))
}

func TestHandleOracleFeedHistoryValidationAndMissing(t *testing.T) {
	hm, _ := newOracleHistoryTestHandler(t)

	                                      
	rec := httptest.NewRecorder()
	hm.HandleOracleFeedHistory(rec, httptest.NewRequest(http.MethodPost, "/oracle/feed-history?feed_id=BTC_USD", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rec.Code)
	}

	                                                             
	invalidIDs := []string{"", "   ", "a|b", "../x", strings.Repeat("a", 65)}
	for _, id := range invalidIDs {
		req := httptest.NewRequest(http.MethodGet, "/oracle/feed-history", nil)
		q := req.URL.Query()
		if id != "" {
			q.Set("feed_id", id)
		}
		req.URL.RawQuery = q.Encode()
		rec = httptest.NewRecorder()
		hm.HandleOracleFeedHistory(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("feed_id=%q expected 400, got %d body=%s", id, rec.Code, rec.Body.String())
		}
		var resp oracleFeedHistoryResp
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Error != "invalid feed_id" {
			t.Fatalf("feed_id=%q unexpected error body=%s err=%v", id, rec.Body.String(), err)
		}
	}

	                                                                            
	rec = httptest.NewRecorder()
	hm.HandleOracleFeedHistory(rec, httptest.NewRequest(http.MethodGet, "/oracle/feed-history?feed_id=NO_SUCH_FEED", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("missing feed expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"points":[]`) {
		t.Fatalf("expected empty JSON array, got %s", rec.Body.String())
	}

	                                                
	rec = httptest.NewRecorder()
	(&HandlerManager{}).HandleOracleFeedHistory(rec, httptest.NewRequest(http.MethodGet, "/oracle/feed-history?feed_id=BTC_USD", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"points":[]`) {
		t.Fatalf("nil db expected 200 empty array, got code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHandleOracleFeedHistoryClampGapsAndOrdering(t *testing.T) {
	hm, dbMgr := newOracleHistoryTestHandler(t)

	                                                                                                            
	const feedID = "BTC_USD"
	const latestRound uint64 = 520
	for r := uint64(1); r <= latestRound; r++ {
		switch r {
		case 515:
			continue                
		case 516:
			enqueueOracleProto(t, dbMgr, keys.KeyOracleRoundHistory(r, feedID), &pb.OracleFeedState{
				FeedId: feedID, UpdatedRound: r, UpdatedHeight: r * 10, PriceWad: "100", Valid: false,
			})
			continue
		case 517:
			enqueueOracleProto(t, dbMgr, keys.KeyOracleRoundHistory(r, feedID), &pb.OracleFeedState{
				FeedId: feedID, UpdatedRound: r, UpdatedHeight: r * 10, PriceWad: "", Valid: true,
			})
			continue
		case 518:
			dbMgr.EnqueueSet(keys.KeyOracleRoundHistory(r, feedID), "not-valid-protobuf")
			continue
		}
		enqueueOracleProto(t, dbMgr, keys.KeyOracleRoundHistory(r, feedID), &pb.OracleFeedState{
			FeedId:        feedID,
			UpdatedRound:  r,
			UpdatedHeight: r * 10,
			PriceWad:      fmt.Sprintf("%d00000000", r),
			Valid:         true,
			LastIssue:     pb.OracleProtectionReason_ORACLE_PROTECT_NONE,
		})
	}
	enqueueOracleProto(t, dbMgr, keys.KeyOracleFeedState(feedID), &pb.OracleFeedState{
		FeedId:        feedID,
		UpdatedRound:  latestRound,
		UpdatedHeight: latestRound * 10,
		PriceWad:      fmt.Sprintf("%d00000000", latestRound),
		Valid:         true,
		LastIssue:     pb.OracleProtectionReason_ORACLE_PROTECT_NONE,
	})
	if err := dbMgr.ForceFlush(); err != nil {
		t.Fatalf("force flush: %v", err)
	}

	                                                                                                                           
	rec := httptest.NewRecorder()
	hm.HandleOracleFeedHistory(rec, httptest.NewRequest(http.MethodGet, "/oracle/feed-history?feed_id=BTC_USD&limit=9999", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp oracleFeedHistoryResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.FeedID != feedID || len(resp.Points) != 496 {
		t.Fatalf("expected feed=%s 496 points, got feed=%s len=%d", feedID, resp.FeedID, len(resp.Points))
	}
	if resp.Points[0].Round != 21 || resp.Points[len(resp.Points)-1].Round != 520 {
		t.Fatalf("unexpected round bounds: first=%d last=%d", resp.Points[0].Round, resp.Points[len(resp.Points)-1].Round)
	}
	for i := 1; i < len(resp.Points); i++ {
		if resp.Points[i].Round <= resp.Points[i-1].Round {
			t.Fatalf("points not strictly ascending at %d: %d <= %d", i, resp.Points[i].Round, resp.Points[i-1].Round)
		}
		if resp.Points[i].Round >= 515 && resp.Points[i].Round <= 518 {
			t.Fatalf("invalid/gap round %d should be skipped", resp.Points[i].Round)
		}
	}

	                                                                                      
	for _, rawLimit := range []string{"", "0", "-5", "abc"} {
		url := "/oracle/feed-history?feed_id=BTC_USD"
		if rawLimit != "" {
			url += "&limit=" + rawLimit
		}
		rec = httptest.NewRecorder()
		hm.HandleOracleFeedHistory(rec, httptest.NewRequest(http.MethodGet, url, nil))
		var defResp oracleFeedHistoryResp
		if err := json.Unmarshal(rec.Body.Bytes(), &defResp); err != nil || len(defResp.Points) != 196 || defResp.Points[0].Round != 321 {
			t.Fatalf("limit=%q expected 196 points starting at 321, got len=%d err=%v", rawLimit, len(defResp.Points), err)
		}
	}
}

func TestHandleOracleFeedHistoryColdQueueLatestFallback(t *testing.T) {
	hm, dbMgr := newOracleHistoryTestHandler(t)
	const feedID = "ETH_USD"

	                                    
	for r := uint64(1); r <= 3; r++ {
		st := &pb.OracleFeedState{
			FeedId:        feedID,
			UpdatedRound:  r,
			UpdatedHeight: r * 10,
			PriceWad:      fmt.Sprintf("%d000", r),
			Valid:         true,
			LastIssue:     pb.OracleProtectionReason_ORACLE_PROTECT_NONE,
		}
		enqueueOracleProto(t, dbMgr, keys.KeyOracleRoundHistory(r, feedID), st)
		if r == 3 {
			enqueueOracleProto(t, dbMgr, keys.KeyOracleFeedState(feedID), st)
		}
	}
	if err := dbMgr.ForceFlush(); err != nil {
		t.Fatalf("force flush: %v", err)
	}

	                                                                                                     
	round4 := &pb.OracleFeedState{
		FeedId:        feedID,
		UpdatedRound:  4,
		UpdatedHeight: 40,
		PriceWad:      "4500",
		Valid:         true,
		LastIssue:     pb.OracleProtectionReason_ORACLE_PROTECT_FEED_DISAGREEMENT,
	}
	enqueueOracleProto(t, dbMgr, keys.KeyOracleFeedState(feedID), round4)
	enqueueOracleProto(t, dbMgr, keys.KeyOracleRoundHistory(4, feedID), round4)
	if err := dbMgr.ForceFlushHot(); err != nil {
		t.Fatalf("force flush hot: %v", err)
	}
	if raw, _ := dbMgr.GetKV(keys.KeyOracleRoundHistory(4, feedID)); len(raw) != 0 {
		t.Fatalf("expected round 4 history to remain unflushed in cold queue, got %d bytes", len(raw))
	}

	                                                           
	rec := httptest.NewRecorder()
	hm.HandleOracleFeedHistory(rec, httptest.NewRequest(http.MethodGet, "/oracle/feed-history?feed_id=ETH_USD&limit=10", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp oracleFeedHistoryResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Points) != 4 {
		t.Fatalf("expected 4 points with latest fallback, got %+v", resp.Points)
	}
	last := resp.Points[3]
	if last.Round != 4 || last.Height != 40 || last.PriceWad != "4500" || !last.Valid || last.LastIssue != pb.OracleProtectionReason_ORACLE_PROTECT_FEED_DISAGREEMENT.String() {
		t.Fatalf("unexpected fallback latest point: %+v", last)
	}

	                                                              
	if err := dbMgr.ForceFlush(); err != nil {
		t.Fatalf("force flush after cold: %v", err)
	}
	rec = httptest.NewRecorder()
	hm.HandleOracleFeedHistory(rec, httptest.NewRequest(http.MethodGet, "/oracle/feed-history?feed_id=ETH_USD&limit=10", nil))
	var respAfter oracleFeedHistoryResp
	if err := json.Unmarshal(rec.Body.Bytes(), &respAfter); err != nil {
		t.Fatalf("unmarshal after flush: %v", err)
	}
	if len(respAfter.Points) != 4 || respAfter.Points[3].Round != 4 {
		t.Fatalf("expected deduplicated 4 points after cold flush, got %+v", respAfter.Points)
	}
}

func TestHandleOracleFeedsSourcesAndModules(t *testing.T) {
	hm, dbMgr := newOracleHistoryTestHandler(t)

	wasmA := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00, 0x01, 0x02}
	sumA := sha256.Sum256(wasmA)
	wasmB := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00, 0xaa, 0xbb, 0xcc}
	sumB := sha256.Sum256(wasmB)

	                                                                  
	enqueueOracleProto(t, dbMgr, keys.KeyOracleModule("mod_a"), &pb.OracleModule{
		ModuleId:      "mod_a",
		Version:       2,
		AbiVersion:    1,
		WasmBytecode:  wasmA,
		Sha256:        sumA[:],
		Enabled:       true,
		UpdatedHeight: 12,
	})
	enqueueOracleProto(t, dbMgr, keys.KeyOracleModule("mod_b"), &pb.OracleModule{
		ModuleId:      "mod_b",
		Version:       1,
		AbiVersion:    1,
		WasmBytecode:  wasmB,
		Enabled:       true,
		UpdatedHeight: 15,
	})

	enqueueOracleProto(t, dbMgr, keys.KeyOracleSource("src_z"), &pb.OracleSource{
		SourceId:            "src_z",
		Version:             3,
		CanonicalUpstreamId: "okx",
		IsAggregator:        false,
		ModuleId:            "mod_a",
		AllowedHosts:        []string{"www.okx.com"},
		Endpoints: []*pb.OracleSourceEndpoint{
			{RegionTag: "global", UrlTemplate: "https://www.okx.com/api/v5/market/ticker?instId=BTC-USDT"},
		},
		ParseSpec:     []byte("price=data.0.last;ts=data.0.ts;ts_scale=ms"),
		AllowRelay:    true,
		Enabled:       true,
		UpdatedHeight: 20,
	})
	enqueueOracleProto(t, dbMgr, keys.KeyOracleSource("src_a"), &pb.OracleSource{
		SourceId:            "src_a",
		Version:             1,
		CanonicalUpstreamId: "agg_demo",
		IsAggregator:        true,
		UnderlyingUpstreams: []string{"binance", "coinbase"},
		ModuleId:            "mod_b",
		AllowedHosts:        []string{"api.example.com"},
		Endpoints: []*pb.OracleSourceEndpoint{
			{RegionTag: "us", UrlTemplate: "https://api.example.com/quote?s=BTC"},
		},
		ParseSpec:     []byte("price=price"),
		AllowRelay:    false,
		Enabled:       true,
		UpdatedHeight: 21,
	})

	                                                                                
	enqueueOracleProto(t, dbMgr, keys.KeyOracleFeed("CRYPTO_BTC_USDT"), &pb.OracleFeed{
		FeedId:        "CRYPTO_BTC_USDT",
		Version:       1,
		AssetClass:    pb.OracleAssetClass_ORACLE_ASSET_CRYPTO,
		BaseSymbol:    "BTC",
		QuoteSymbol:   "USDT",
		SourceIds:     []string{"src_z", "src_a"},
		MinSources:    3,
		Enabled:       true,
		UpdatedHeight: 30,
	})
	enqueueOracleProto(t, dbMgr, keys.KeyOracleFeedState("CRYPTO_BTC_USDT"), &pb.OracleFeedState{
		FeedId:              "CRYPTO_BTC_USDT",
		PriceWad:            "95000000000000000000000",
		UpdatedHeight:       35,
		UpdatedRound:        7,
		ParticipatingWeight: 21,
		TotalActiveWeight:   30,
		Valid:               true,
		LastIssue:           pb.OracleProtectionReason_ORACLE_PROTECT_NONE,
	})
	                                                                          
	enqueueOracleProto(t, dbMgr, keys.KeyOracleFeed("EMPTY_FEED"), &pb.OracleFeed{
		FeedId:        "EMPTY_FEED",
		Version:       1,
		AssetClass:    pb.OracleAssetClass_ORACLE_ASSET_CRYPTO,
		BaseSymbol:    "SOL",
		QuoteSymbol:   "USDT",
		MinSources:    3,
		Enabled:       true,
		UpdatedHeight: 31,
	})
	enqueueOracleProto(t, dbMgr, keys.KeyOracleMeta(), &pb.OracleGlobalConfig{
		RoundIntervalBlocks: 6,
		ConfigVersion:       2,
	})
	if err := dbMgr.ForceFlush(); err != nil {
		t.Fatalf("force flush: %v", err)
	}

	rec := httptest.NewRecorder()
	hm.HandleOracleFeeds(rec, httptest.NewRequest(http.MethodGet, "/oracle/feeds", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	rawBody := rec.Body.String()
	if strings.Contains(rawBody, "wasm_base64") || strings.Contains(rawBody, "wasm_bytecode") {
		t.Fatalf("/oracle/feeds must not inline wasm bytecode/base64: %s", rawBody)
	}

	var resp struct {
		Feeds []struct {
			FeedID      string                 `json:"feed_id"`
			PriceWad    string                 `json:"price_wad"`
			Valid       bool                   `json:"valid"`
			SourceCount int                    `json:"source_count"`
			Sources     []oracleSourceViewJSON `json:"sources"`
		} `json:"feeds"`
		Modules map[string]oracleModuleSummaryJSON `json:"modules"`
		Config  *pb.OracleGlobalConfig             `json:"config"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Feeds) != 2 || resp.Config == nil || resp.Config.RoundIntervalBlocks != 6 {
		t.Fatalf("unexpected feeds/config: %+v", resp)
	}
	btc := resp.Feeds[0]
	if btc.FeedID != "CRYPTO_BTC_USDT" || btc.PriceWad != "95000000000000000000000" || !btc.Valid || btc.SourceCount != 2 {
		t.Fatalf("unexpected btc feed: %+v", btc)
	}
	if len(btc.Sources) != 2 || btc.Sources[0].SourceID != "src_z" || btc.Sources[1].SourceID != "src_a" {
		t.Fatalf("sources must preserve source_ids order [src_z, src_a], got %+v", btc.Sources)
	}
	if btc.Sources[0].ParseSpec != "price=data.0.last;ts=data.0.ts;ts_scale=ms" ||
		btc.Sources[0].ModuleID != "mod_a" ||
		len(btc.Sources[0].Endpoints) != 1 ||
		btc.Sources[0].Endpoints[0].URLTemplate != "https://www.okx.com/api/v5/market/ticker?instId=BTC-USDT" {
		t.Fatalf("unexpected src_z view: %+v", btc.Sources[0])
	}
	if !btc.Sources[1].IsAggregator || len(btc.Sources[1].UnderlyingUpstreams) != 2 || btc.Sources[1].ModuleID != "mod_b" {
		t.Fatalf("unexpected src_a view: %+v", btc.Sources[1])
	}
	                                                           
	if !strings.Contains(rawBody, `"sources":[]`) {
		t.Fatalf("expected empty sources array [], got %s", rawBody)
	}
	                                    
	if len(resp.Modules) != 2 {
		t.Fatalf("expected 2 deduplicated modules, got %+v", resp.Modules)
	}
	if ma := resp.Modules["mod_a"]; ma.ModuleID != "mod_a" || ma.Version != 2 || ma.SizeBytes != len(wasmA) || ma.SHA256 != hex.EncodeToString(sumA[:]) {
		t.Fatalf("unexpected mod_a summary: %+v", ma)
	}
	if mb := resp.Modules["mod_b"]; mb.ModuleID != "mod_b" || mb.SizeBytes != len(wasmB) || mb.SHA256 != hex.EncodeToString(sumB[:]) {
		t.Fatalf("unexpected mod_b fallback sha256 summary: %+v", mb)
	}

	                                                   
	recNil := httptest.NewRecorder()
	(&HandlerManager{}).HandleOracleFeeds(recNil, httptest.NewRequest(http.MethodGet, "/oracle/feeds", nil))
	if recNil.Code != http.StatusOK || !strings.Contains(recNil.Body.String(), `"modules":{}`) {
		t.Fatalf("nil db expected empty modules map, got code=%d body=%s", recNil.Code, recNil.Body.String())
	}
}

func TestHandleOracleModule(t *testing.T) {
	hm, dbMgr := newOracleHistoryTestHandler(t)

	                    
	rec := httptest.NewRecorder()
	hm.HandleOracleModule(rec, httptest.NewRequest(http.MethodPost, "/oracle/module?module_id=mod_json_quote_v1", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rec.Code)
	}

	                                                                                              
	for _, bad := range []string{"", "   ", "bad|id", "../mod", strings.Repeat("m", 65)} {
		req := httptest.NewRequest(http.MethodGet, "/oracle/module", nil)
		if bad != "" {
			q := req.URL.Query()
			q.Set("module_id", bad)
			req.URL.RawQuery = q.Encode()
		}
		rec = httptest.NewRecorder()
		hm.HandleOracleModule(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("module_id=%q expected 400, got %d body=%s", bad, rec.Code, rec.Body.String())
		}
		var errResp struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil || errResp.Error != "invalid module_id" {
			t.Fatalf("module_id=%q unexpected error body=%s", bad, rec.Body.String())
		}
	}

	                                                                   
	for _, target := range []*HandlerManager{hm, {}} {
		rec = httptest.NewRecorder()
		target.HandleOracleModule(rec, httptest.NewRequest(http.MethodGet, "/oracle/module?module_id=missing_mod", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d body=%s", rec.Code, rec.Body.String())
		}
		var errResp struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil || errResp.Error != "module not found" {
			t.Fatalf("unexpected 404 body=%s", rec.Body.String())
		}
	}

	                                                                                              
	wasmBytes := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00, 0x07, 0x08, 0x09, 0xff}
	wantSum := sha256.Sum256(wasmBytes)
	enqueueOracleProto(t, dbMgr, keys.KeyOracleModule("mod_json_quote_v1"), &pb.OracleModule{
		ModuleId:      "mod_json_quote_v1",
		Version:       4,
		AbiVersion:    1,
		WasmBytecode:  wasmBytes,
		Enabled:       true,
		UpdatedHeight: 99,
	})
	if err := dbMgr.ForceFlush(); err != nil {
		t.Fatalf("force flush: %v", err)
	}

	rec = httptest.NewRecorder()
	hm.HandleOracleModule(rec, httptest.NewRequest(http.MethodGet, "/oracle/module?module_id=mod_json_quote_v1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var okResp struct {
		Module oracleModuleDetailJSON `json:"module"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &okResp); err != nil {
		t.Fatalf("unmarshal 200: %v", err)
	}
	m := okResp.Module
	if m.ModuleID != "mod_json_quote_v1" || m.Version != 4 || m.ABIVersion != 1 || !m.Enabled || m.UpdatedHeight != 99 {
		t.Fatalf("unexpected module metadata: %+v", m)
	}
	if m.SizeBytes != len(wasmBytes) || m.SHA256 != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("unexpected size/sha256: size=%d sha256=%s want=%s", m.SizeBytes, m.SHA256, hex.EncodeToString(wantSum[:]))
	}
	decoded, err := base64.StdEncoding.DecodeString(m.WasmBase64)
	if err != nil || !bytes.Equal(decoded, wasmBytes) {
		t.Fatalf("decoded wasm mismatch: err=%v got=%x want=%x", err, decoded, wasmBytes)
	}
}

func TestHandleOracleMarketsBatchedRead(t *testing.T) {
	hm, dbMgr := newOracleHistoryTestHandler(t)
	for i, base := range []string{"BTC", "ETH"} {
		pair := base + "_0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f"
		enqueueOracleProto(t, dbMgr, keys.KeyOracleMarket(pair), &pb.OracleMarket{Pair: pair, BaseCode: base, Status: pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE})
		enqueueOracleProto(t, dbMgr, keys.KeyOracleMarketRuntime(pair), &pb.OracleMarketRuntimeState{SessionMode: pb.OracleSessionMode_ORACLE_SESSION_NORMAL, Protection: pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE})
		enqueueOracleProto(t, dbMgr, keys.KeyFutureMarketOI(pair), &pb.FutureMarketOI{LongQty: fmt.Sprintf("%d0", i+1), ShortQty: fmt.Sprintf("%d5", i+1)})
		dbMgr.EnqueueSet(keys.KeyFutureInsuranceFund(pair), string(big.NewInt(int64(100*(i+1))).Bytes()))
		dbMgr.EnqueueSet(keys.KeyFutureMarkPrice(pair), string(big.NewInt(int64(500*(i+1))).Bytes()))
	}
	if err := dbMgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	hm.HandleOracleMarkets(rec, httptest.NewRequest(http.MethodGet, "/oracle/markets", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Markets []oracleMarketViewJSON `json:"markets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || len(resp.Markets) != 2 {
		t.Fatalf("unexpected response: err=%v body=%s", err, rec.Body.String())
	}
	if resp.Markets[0].LongOI != "10" || resp.Markets[0].ShortOI != "15" || resp.Markets[0].InsuranceBalance != "100" || resp.Markets[0].MarkPrice != "500" || resp.Markets[0].Protection != pb.OracleProtectionReason_ORACLE_PROTECT_FEED_STALE.String() {
		t.Fatalf("market[0]=%+v", resp.Markets[0])
	}
	if resp.Markets[1].LongOI != "20" || resp.Markets[1].InsuranceBalance != "200" || resp.Markets[1].MarkPrice != "1000" {
		t.Fatalf("market[1]=%+v", resp.Markets[1])
	}
}
