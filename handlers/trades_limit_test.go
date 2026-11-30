package handlers

import (
	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/stats"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

func TestHandleTradesAndFutureTradesTieredLimitAndOrdering(t *testing.T) {
	const serviceToken = "trades-tiered-limit-test-secret-token-0123456789"
	t.Setenv(config.ExplorerServiceTokenEnv, serviceToken)

	mgr, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("trades-test", 0))
	if err != nil {
		t.Fatal(err)
	}
	mgr.InitWriteQueue(10_000, time.Hour)
	t.Cleanup(func() { mgr.Close() })

	const pair = "FB_ETH.USDT"
	const total = 620
	for i := 1; i <= total; i++ {
		tr := &pb.TradeRecord{
			TradeId:   fmt.Sprintf("tr-%04d", i),
			Pair:      pair,
			Price:     "100000000",
			Amount:    "50000000",
			Height:    uint64(i),
			Timestamp: strconv.Itoa(i),
			TakerSide: pb.OrderSide_BUY,
		}
		raw, err := proto.Marshal(tr)
		if err != nil {
			t.Fatal(err)
		}
		mgr.EnqueueSet(keys.KeyTradeRecord(pair, int64(i), tr.TradeId), string(raw))
		mgr.EnqueueSet(keys.KeyFutureTradeRecord(pair, int64(i), tr.TradeId), string(raw))
	}
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	hm := &HandlerManager{dbManager: mgr, Stats: stats.NewStats()}

	                                                                             
	for _, tc := range []struct {
		name    string
		path    string
		handler http.HandlerFunc
	}{
		{name: "spot", path: "/trades?pair=" + pair + "&limit=5000", handler: hm.HandleTrades},
		{name: "future", path: "/future/trades?pair=" + pair + "&limit=5000", handler: hm.HandleFutureTrades},
	} {
		t.Run("public_cap_"+tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.RemoteAddr = "203.0.113.10:44321"
			rec := httptest.NewRecorder()
			tc.handler(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			var got []struct {
				ID     string `json:"id"`
				Height uint64 `json:"height"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if len(got) != publicTradesMaxLimit {
				t.Fatalf("len=%d, want %d", len(got), publicTradesMaxLimit)
			}
			if got[0].Height != total || got[len(got)-1].Height != total-publicTradesMaxLimit+1 {
				t.Fatalf("ordering mismatch: first=%+v last=%+v", got[0], got[len(got)-1])
			}
		})

		t.Run("explorer_cap_"+tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.RemoteAddr = "203.0.113.10:44321"
			req.Header.Set(config.ExplorerServiceHeader, "explorer")
			req.Header.Set(config.ExplorerServiceTokenHeader, serviceToken)
			rec := httptest.NewRecorder()
			tc.handler(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			var got []struct {
				Height uint64 `json:"height"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if len(got) != total {
				t.Fatalf("explorer len=%d, want %d", len(got), total)
			}
			if got[0].Height != total || got[len(got)-1].Height != 1 {
				t.Fatalf("explorer ordering mismatch: first=%+v last=%+v", got[0], got[len(got)-1])
			}
		})
	}

	                        
	badReq := httptest.NewRequest(http.MethodGet, "/trades?pair=bad|pair&limit=10", nil)
	badRec := httptest.NewRecorder()
	hm.HandleTrades(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid spot pair status=%d, want 400", badRec.Code)
	}
	badFReq := httptest.NewRequest(http.MethodGet, "/future/trades?pair=bad|pair&limit=10", nil)
	badFRec := httptest.NewRecorder()
	hm.HandleFutureTrades(badFRec, badFReq)
	if badFRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid future pair status=%d, want 400", badFRec.Code)
	}
}

func TestHandleTradesAndFutureTradesBatchObservedAt(t *testing.T) {
	mgr, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("trades-observed-test", 0))
	if err != nil {
		t.Fatal(err)
	}
	mgr.InitWriteQueue(10_000, time.Hour)
	t.Cleanup(func() { mgr.Close() })

	const pair = "FB_ETH.USDT"
	heights := []uint64{10, 11, 12}
	for i := 0; i < 90; i++ {
		h := heights[i%len(heights)]
		tr := &pb.TradeRecord{
			TradeId: fmt.Sprintf("tr-%03d", i), Pair: pair, Price: "100000000", Amount: "10000000",
			Height: h, Timestamp: fmt.Sprintf("1970-01-01T00:00:%02d.%06dZ", h, i), TakerSide: pb.OrderSide_BUY,
		}
		raw, err := proto.Marshal(tr)
		if err != nil {
			t.Fatal(err)
		}
		tsKey := int64(h)*1_000_000 + int64(i)
		mgr.EnqueueSet(keys.KeyTradeRecord(pair, tsKey, tr.TradeId), string(raw))
		mgr.EnqueueSet(keys.KeyFutureTradeRecord(pair, tsKey, tr.TradeId), string(raw))
	}
	mgr.EnqueueSet("finalization_chits_10", `{"height":10,"finalized_at":1732350010000}`)
	mgr.EnqueueSet("finalization_chits_12", `{"height":12,"rounds":[{"timestamp":1732350012500}]}`)
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	hm := &HandlerManager{dbManager: mgr, Stats: stats.NewStats()}
	for _, tc := range []struct {
		name    string
		path    string
		handler http.HandlerFunc
	}{
		{name: "spot", path: "/trades?pair=" + pair + "&limit=100", handler: hm.HandleTrades},
		{name: "future", path: "/future/trades?pair=" + pair + "&limit=100", handler: hm.HandleFutureTrades},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			tc.handler(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			var got []struct {
				ID         string `json:"id"`
				Time       string `json:"time"`
				ObservedAt int64  `json:"observed_at"`
				Height     uint64 `json:"height"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if len(got) != 90 {
				t.Fatalf("len=%d, want 90", len(got))
			}
			wantTs := map[uint64]int64{10: 1732350010000, 11: 0, 12: 1732350012500}
			for _, row := range got {
				if row.ObservedAt != wantTs[row.Height] {
					t.Fatalf("height=%d observed_at=%d, want %d", row.Height, row.ObservedAt, wantTs[row.Height])
				}
				if row.Time == "" {
					t.Fatalf("original deterministic time cleared for %+v", row)
				}
			}
		})
	}
}
