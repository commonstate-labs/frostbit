package handlers

import (
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dex/db"
	"dex/future"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/proto"
)

func TestInsuredDeleveragedPositionStatusString(t *testing.T) {
	const want = "INSURED_DELEVERAGED"
	if got := statusStr(int32(future.StatusInsuredDeleveraged)); got != want {
		t.Fatalf("status string=%q, want %q", got, want)
	}
}

func TestHandleFuturePositionsRejectsExplorerOwnedHistory(t *testing.T) {
	hm := &HandlerManager{}
	for _, path := range []string{
		"/future/positions?owner=alice&status=closed",
		"/future/positions?owner=alice&status=LIQUIDATED",
		"/future/positions?owner=alice&status=all",
		"/future/positions?owner=alice",
	} {
		recorder := httptest.NewRecorder()
		hm.HandleFuturePositions(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusBadRequest || recorder.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("path=%s status=%d content-type=%q body=%s", path, recorder.Code, recorder.Header().Get("Content-Type"), recorder.Body.String())
		}
	}
}

func TestHandleFuturePositionsStillServesOpenConsensusState(t *testing.T) {
	dbManager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("test", 0))
	if err != nil {
		t.Fatal(err)
	}
	defer dbManager.Close()
	dbManager.InitWriteQueue(32, time.Hour)

	state := &pb.FuturePositionState{
		PositionId: "open-1", Owner: "alice", Pair: "BTC_USDT", Side: int32(future.Long),
		EntryPrice: "100", Quantity: "2", Margin: "10", Status: int32(future.StatusOpen), OpenHeight: 7,
	}
	raw, err := proto.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	dbManager.EnqueueSet(keys.KeyFutureOwnerPosition("alice", state.PositionId), string(raw))
	if err := dbManager.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	hm := &HandlerManager{dbManager: dbManager}
	recorder := httptest.NewRecorder()
	hm.HandleFuturePositions(recorder, httptest.NewRequest(http.MethodGet, "/future/positions?owner=alice&status=OPEN&limit=10", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response futurePositionsResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if len(response.Positions) != 1 || response.Positions[0].PositionID != state.PositionId || response.Positions[0].Status != "OPEN" {
		t.Fatalf("positions=%+v", response.Positions)
	}
}

func TestHandleFutureMarketAndPositionsV11OracleOverridesAndFifoSeq(t *testing.T) {
	prevChainID := pb.GetDefaultChainID()
	pb.SetDefaultChainID(protocol.Local20ChainID)
	defer pb.SetDefaultChainID(prevChainID)

	dbManager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("test", 0))
	if err != nil {
		t.Fatal(err)
	}
	defer dbManager.Close()
	dbManager.InitWriteQueue(32, time.Hour)

	const pair = "TSLA_0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f"
	mktRaw, err := proto.Marshal(&pb.OracleMarket{
		Pair:        pair,
		MaxLeverage: 10,
		MmRateBps:   500,
	})
	if err != nil {
		t.Fatal(err)
	}
	dbManager.EnqueueSet(keys.KeyOracleMarket(pair), string(mktRaw))
	dbManager.EnqueueSet(keys.KeyLatestHeight(), "10")
	for _, st := range []*pb.FuturePositionState{
		{PositionId: "pos-a", Owner: "alice", Pair: pair, Side: int32(future.Long), EntryPrice: "40000000000", Quantity: "100000000", Margin: "4000000000", Status: int32(future.StatusOpen), OpenHeight: 10, FifoSeq: 1},
		{PositionId: "pos-b", Owner: "alice", Pair: pair, Side: int32(future.Long), EntryPrice: "40000000000", Quantity: "100000000", Margin: "4000000000", Status: int32(future.StatusOpen), OpenHeight: 10, FifoSeq: 2},
	} {
		raw, err := proto.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		dbManager.EnqueueSet(keys.KeyFutureOwnerPosition("alice", st.PositionId), string(raw))
	}
	if err := dbManager.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	hm := &HandlerManager{dbManager: dbManager}
	cfg := hm.deriveFutureMarketConfig(pair)
	if cfg.MaxLeverage != 10 || cfg.MaintenanceMarginRateBps != 500 {
		t.Fatalf("deriveFutureMarketConfig got lev=%d mm=%d, want 10/500", cfg.MaxLeverage, cfg.MaintenanceMarginRateBps)
	}

	rec := httptest.NewRecorder()
	hm.HandleFutureMarket(rec, httptest.NewRequest(http.MethodGet, "/future/market?pair="+pair, nil))
	var mktInfo futureMarketInfo
	if err := json.NewDecoder(rec.Body).Decode(&mktInfo); err != nil {
		t.Fatal(err)
	}
	if mktInfo.MaxLeverage != 10 || mktInfo.MaintenanceMarginRateBps != 500 {
		t.Fatalf("/future/market got lev=%d mm=%d, want 10/500", mktInfo.MaxLeverage, mktInfo.MaintenanceMarginRateBps)
	}

	recPos := httptest.NewRecorder()
	hm.HandleFuturePositions(recPos, httptest.NewRequest(http.MethodGet, "/future/positions?owner=alice&status=OPEN", nil))
	var posResp futurePositionsResponse
	if err := json.NewDecoder(recPos.Body).Decode(&posResp); err != nil {
		t.Fatal(err)
	}
	if len(posResp.Positions) != 2 || posResp.Positions[0].FifoSeq != 2 || posResp.Positions[1].FifoSeq != 1 {
		t.Fatalf("unexpected positions order/fifo_seq: %+v", posResp.Positions)
	}
}

func TestHandleFuturePositionsIncludeSessionsNoStarvationAndBatchedMeta(t *testing.T) {
	prevChainID := pb.GetDefaultChainID()
	pb.SetDefaultChainID(protocol.Local20ChainID)
	defer pb.SetDefaultChainID(prevChainID)

	dbManager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("test", 0))
	if err != nil {
		t.Fatal(err)
	}
	defer dbManager.Close()
	dbManager.InitWriteQueue(2048, time.Hour)

	owner := "0x00000000000000000000000000000000000000a1"
	sid := strings.Repeat("b", 32)
	sessAddr := protocol.SessionAddressFromID(sid)
	sessRec, _ := proto.Marshal(&pb.SessionRecord{SessionId: sid, SessionAddress: sessAddr, Owner: owner, Status: pb.SessionStatus_SESSION_STATUS_ACTIVE})
	dbManager.EnqueueSet(keys.KeySession(sid), string(sessRec))
	dbManager.EnqueueSet(keys.KeyOwnerSession(owner, sid), "1")
	pair := "BTC_0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f"
	mark := big.NewInt(100_000_000)
	dbManager.EnqueueSet(keys.KeyLatestHeight(), "1000")
	dbManager.EnqueueSet(keys.KeyFutureMarkPrice(pair), string(mark.Bytes()))

	                                                                                                                                     
	for i := 0; i < 600; i++ {
		raw, _ := proto.Marshal(&pb.FuturePositionState{
			PositionId: fmt.Sprintf("0x0000%04d", i), Owner: owner, Pair: pair, Side: int32(future.Long),
			EntryPrice: "100000000", Quantity: "100000000", Margin: "10000000", Status: int32(future.StatusOpen), OpenHeight: uint64(i + 1),
		})
		dbManager.EnqueueSet(keys.KeyFutureOwnerPosition(owner, fmt.Sprintf("0x0000%04d", i)), string(raw))
	}
	newRaw, _ := proto.Marshal(&pb.FuturePositionState{
		PositionId: "pos-sess-new", Owner: sessAddr, Pair: pair, Side: int32(future.Long),
		EntryPrice: "100000000", Quantity: "100000000", Margin: "10000000", Status: int32(future.StatusOpen), OpenHeight: 999,
	})
	dbManager.EnqueueSet(keys.KeyFutureOwnerPosition(sessAddr, "pos-sess-new"), string(newRaw))
	if err := dbManager.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	hm := &HandlerManager{dbManager: dbManager}
	rec := httptest.NewRecorder()
	hm.HandleFuturePositions(rec, httptest.NewRequest(http.MethodGet, "/future/positions?owner="+owner+"&status=OPEN&include_sessions=1&limit=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp futurePositionsResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Positions) != 1 || resp.Positions[0].PositionID != "pos-sess-new" || resp.Positions[0].MarkPrice != "100000000" {
		t.Fatalf("expected newest session position with mark price, got %+v", resp.Positions)
	}
}
