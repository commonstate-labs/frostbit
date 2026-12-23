package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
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

func seedTestSessions(t *testing.T, dbMgr *db.Manager, owner string) (activeAddr, closingAddr, deletedAddr string) {
	t.Helper()
	recs := []*pb.SessionRecord{
		{
			SessionId:      "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			SessionAddress: protocol.SessionAddressFromID("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
			Owner:          owner,
			Status:         pb.SessionStatus_SESSION_STATUS_ACTIVE,
		},
		{
			SessionId:      "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			SessionAddress: protocol.SessionAddressFromID("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"),
			Owner:          owner,
			Status:         pb.SessionStatus_SESSION_STATUS_CLOSING,
		},
		{
			SessionId:      "cccccccccccccccccccccccccccccccc",
			SessionAddress: protocol.SessionAddressFromID("cccccccccccccccccccccccccccccccc"),
			Owner:          owner,
			Status:         pb.SessionStatus_SESSION_STATUS_UNSPECIFIED,
		},
	}
	for _, r := range recs {
		raw, err := proto.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		dbMgr.EnqueueSet(keys.KeyOwnerSession(owner, r.SessionId), "1")
		dbMgr.EnqueueSet(keys.KeySession(r.SessionId), string(raw))
	}
	return recs[0].SessionAddress, recs[1].SessionAddress, recs[2].SessionAddress
}

func TestSessionQueryFuturePositionsIncludeSessionsAndPagination(t *testing.T) {
	dbMgr, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("test", 0))
	if err != nil {
		t.Fatal(err)
	}
	defer dbMgr.Close()
	dbMgr.InitWriteQueue(64, time.Hour)

	const owner = "0x1111111111111111111111111111111111111111"
	const pairBTC = "BTC_0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f"
	const pairETH = "ETH_0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f"
	activeAddr, closingAddr, deletedAddr := seedTestSessions(t, dbMgr, owner)

	positions := []*pb.FuturePositionState{
		{PositionId: "pos-main-1", Owner: owner, Pair: pairBTC, Side: int32(future.Long), EntryPrice: "100", Quantity: "10", Margin: "100", Status: int32(future.StatusOpen), OpenHeight: 10},
		{PositionId: "pos-main-closed", Owner: owner, Pair: pairBTC, Side: int32(future.Long), EntryPrice: "100", Quantity: "0", Margin: "0", Status: int32(future.StatusClosed), OpenHeight: 9},
		{PositionId: "pos-active-1", Owner: activeAddr, Pair: pairBTC, Side: int32(future.Short), EntryPrice: "200", Quantity: "5", Margin: "50", Status: int32(future.StatusOpen), OpenHeight: 12},
		{PositionId: "pos-closing-1", Owner: closingAddr, Pair: pairETH, Side: int32(future.Long), EntryPrice: "300", Quantity: "4", Margin: "60", Status: int32(future.StatusOpen), OpenHeight: 14},
		{PositionId: "pos-deleted-1", Owner: deletedAddr, Pair: pairBTC, Side: int32(future.Long), EntryPrice: "400", Quantity: "1", Margin: "20", Status: int32(future.StatusOpen), OpenHeight: 15},
	}
	for _, st := range positions {
		raw, err := proto.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		dbMgr.EnqueueSet(keys.KeyFutureOwnerPosition(st.Owner, st.PositionId), string(raw))
	}
	if err := dbMgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	hm := &HandlerManager{dbManager: dbMgr}

	                                                                                                           
	rec := httptest.NewRecorder()
	hm.HandleFuturePositions(rec, httptest.NewRequest(http.MethodGet, "/future/positions?owner="+owner+"&status=OPEN&limit=10", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var baseResp futurePositionsResponse
	if err := json.NewDecoder(rec.Body).Decode(&baseResp); err != nil {
		t.Fatal(err)
	}
	if len(baseResp.Positions) != 1 || baseResp.Positions[0].PositionID != "pos-main-1" || baseResp.Positions[0].SessionStatus != "" {
		t.Fatalf("base positions=%+v", baseResp.Positions)
	}
	if len(baseResp.SessionAddresses) != 0 {
		t.Fatalf("base session_addresses=%v, want empty", baseResp.SessionAddresses)
	}

	                                                                                         
	rec = httptest.NewRecorder()
	hm.HandleFuturePositions(rec, httptest.NewRequest(http.MethodGet, "/future/positions?owner="+owner+"&status=OPEN&include_sessions=1&limit=10", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var aggResp futurePositionsResponse
	if err := json.NewDecoder(rec.Body).Decode(&aggResp); err != nil {
		t.Fatal(err)
	}
	wantSess := []string{activeAddr, closingAddr}
	if !reflect.DeepEqual(aggResp.SessionAddresses, wantSess) {
		t.Fatalf("session_addresses=%v, want %v", aggResp.SessionAddresses, wantSess)
	}
	if len(aggResp.Positions) != 3 {
		t.Fatalf("got %d positions (%+v), want 3", len(aggResp.Positions), aggResp.Positions)
	}
	byID := make(map[string]futurePositionInfo, 3)
	for _, p := range aggResp.Positions {
		byID[p.PositionID] = p
	}
	if byID["pos-main-1"].SessionStatus != "" || byID["pos-active-1"].SessionStatus != "active" || byID["pos-closing-1"].SessionStatus != "closing" {
		t.Fatalf("unexpected session_status map: %+v", byID)
	}

	                                                                            
	rec = httptest.NewRecorder()
	hm.HandleFuturePositions(rec, httptest.NewRequest(http.MethodGet, "/future/positions?owner="+owner+"&status=OPEN&include_sessions=1&offset=1&limit=1", nil))
	var pageResp futurePositionsResponse
	if err := json.NewDecoder(rec.Body).Decode(&pageResp); err != nil {
		t.Fatal(err)
	}
	if len(pageResp.Positions) != 1 || pageResp.Positions[0].PositionID != aggResp.Positions[1].PositionID {
		t.Fatalf("offset=1 limit=1 got %+v, want %s", pageResp.Positions, aggResp.Positions[1].PositionID)
	}

	rec = httptest.NewRecorder()
	hm.HandleFuturePositions(rec, httptest.NewRequest(http.MethodGet, "/future/positions?owner="+owner+"&status=OPEN&include_sessions=1&pair="+pairETH+"&limit=10", nil))
	var pairResp futurePositionsResponse
	if err := json.NewDecoder(rec.Body).Decode(&pairResp); err != nil {
		t.Fatal(err)
	}
	if len(pairResp.Positions) != 1 || pairResp.Positions[0].PositionID != "pos-closing-1" || pairResp.Positions[0].SessionStatus != "closing" {
		t.Fatalf("pair filter got %+v", pairResp.Positions)
	}
}

func TestSessionQuerySpotAndFutureMyOrdersIncludeSessions(t *testing.T) {
	dbMgr, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("test", 0))
	if err != nil {
		t.Fatal(err)
	}
	defer dbMgr.Close()
	dbMgr.InitWriteQueue(64, time.Hour)

	const owner = "0x1111111111111111111111111111111111111111"
	const baseToken = "0x0000000000000000000000000000000000000000000000000000000000000001"
	const quoteToken = "0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f"
	const spotPair = baseToken + "_" + quoteToken
	const futurePair = "BTC_" + quoteToken
	activeAddr, closingAddr, _ := seedTestSessions(t, dbMgr, owner)

	                                                                                               
	spotOrders := []*pb.OrderState{
		{OrderId: "spot-main", Owner: owner, BaseToken: baseToken, QuoteToken: quoteToken, Side: pb.OrderSide_BUY, Price: "100", Amount: "10", Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: 10},
		{OrderId: "spot-act-b", Owner: activeAddr, BaseToken: baseToken, QuoteToken: quoteToken, Side: pb.OrderSide_SELL, Price: "101", Amount: "20", Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: 12},
		{OrderId: "spot-act-a", Owner: activeAddr, BaseToken: baseToken, QuoteToken: quoteToken, Side: pb.OrderSide_BUY, Price: "99", Amount: "15", Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: 12},
		{OrderId: "spot-close", Owner: closingAddr, BaseToken: baseToken, QuoteToken: quoteToken, Side: pb.OrderSide_BUY, Price: "98", Amount: "5", Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: 15},
	}
	for _, st := range spotOrders {
		raw, err := proto.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		pk := keys.KeySpotAccountOrderFromState(st)
		dbMgr.EnqueueSet(pk, string(raw))
		dbMgr.EnqueueSet(keys.KeySpotAccountOrderRecentFromState(st), pk)
	}

	                                                                             
	futureOrders := []*pb.FutureOrderState{
		{OrderId: "fut-main", Owner: owner, OwnerAddress: owner, Pair: futurePair, Side: 1, Price: "100", Amount: "10", Leverage: 5, Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN, CreateHeight: 20},
		{OrderId: "fut-act-b", Owner: activeAddr, OwnerAddress: activeAddr, Pair: futurePair, Side: 2, Price: "102", Amount: "8", Leverage: 10, Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN, CreateHeight: 22},
		{OrderId: "fut-act-a", Owner: activeAddr, OwnerAddress: activeAddr, Pair: futurePair, Side: 1, Price: "99", Amount: "6", Leverage: 10, Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN, CreateHeight: 22},
		{OrderId: "fut-close", Owner: closingAddr, OwnerAddress: closingAddr, Pair: futurePair, Side: 2, Price: "105", Amount: "3", Leverage: 3, Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN, CreateHeight: 25},
	}
	for _, st := range futureOrders {
		raw, err := proto.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		pk := keys.KeyFutureAccountOrderFromState(st)
		dbMgr.EnqueueSet(pk, string(raw))
		dbMgr.EnqueueSet(keys.KeyFutureAccountOrderRecentFromState(st), pk)
	}
	if err := dbMgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	hm := &HandlerManager{dbManager: dbMgr}

	                                                     
	rec := httptest.NewRecorder()
	hm.HandleMyOrders(rec, httptest.NewRequest(http.MethodGet, "/myorders?address="+owner+"&pair="+spotPair+"&status=open&limit=10", nil))
	var spotBase MyOrdersResponse
	if err := json.NewDecoder(rec.Body).Decode(&spotBase); err != nil {
		t.Fatal(err)
	}
	if len(spotBase.Orders) != 1 || spotBase.Orders[0].OrderID != "spot-main" || len(spotBase.SessionAddresses) != 0 {
		t.Fatalf("spot base got %+v", spotBase)
	}

	                                                                                        
	rec = httptest.NewRecorder()
	hm.HandleMyOrders(rec, httptest.NewRequest(http.MethodGet, "/myorders?address="+owner+"&pair="+spotPair+"&status=open&include_sessions=1&limit=3", nil))
	var spotAgg MyOrdersResponse
	if err := json.NewDecoder(rec.Body).Decode(&spotAgg); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(spotAgg.SessionAddresses, []string{activeAddr, closingAddr}) {
		t.Fatalf("spot session_addresses=%v", spotAgg.SessionAddresses)
	}
	gotSpotIDs := make([]string, len(spotAgg.Orders))
	for i, o := range spotAgg.Orders {
		gotSpotIDs[i] = o.OrderID
	}
	if want := []string{"spot-close", "spot-act-a", "spot-act-b"}; !reflect.DeepEqual(gotSpotIDs, want) {
		t.Fatalf("spot aggregated IDs=%v, want %v", gotSpotIDs, want)
	}

	                                                     
	rec = httptest.NewRecorder()
	hm.HandleFutureMyOrders(rec, httptest.NewRequest(http.MethodGet, "/future/myorders?address="+owner+"&pair="+futurePair+"&status=open&limit=10", nil))
	var futBase FutureMyOrdersResponse
	if err := json.NewDecoder(rec.Body).Decode(&futBase); err != nil {
		t.Fatal(err)
	}
	if len(futBase.Orders) != 1 || futBase.Orders[0].OrderID != "fut-main" || len(futBase.SessionAddresses) != 0 {
		t.Fatalf("future base got %+v", futBase)
	}

	                                                                    
	rec = httptest.NewRecorder()
	hm.HandleFutureMyOrders(rec, httptest.NewRequest(http.MethodGet, "/future/myorders?address="+owner+"&pair="+futurePair+"&status=open&include_sessions=1&limit=3", nil))
	var futAgg FutureMyOrdersResponse
	if err := json.NewDecoder(rec.Body).Decode(&futAgg); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(futAgg.SessionAddresses, []string{activeAddr, closingAddr}) {
		t.Fatalf("future session_addresses=%v", futAgg.SessionAddresses)
	}
	gotFutIDs := make([]string, len(futAgg.Orders))
	for i, o := range futAgg.Orders {
		gotFutIDs[i] = o.OrderID
	}
	if want := []string{"fut-close", "fut-act-a", "fut-act-b"}; !reflect.DeepEqual(gotFutIDs, want) {
		t.Fatalf("future aggregated IDs=%v, want %v", gotFutIDs, want)
	}
}
