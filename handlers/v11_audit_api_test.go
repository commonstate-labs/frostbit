package handlers

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestV11BuybackHistoryReverseOver500(t *testing.T) {
	mgr, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("test-bb-hist", 0))
	require.NoError(t, err)
	mgr.InitWriteQueue(256, 256)
	defer mgr.Close()

	                                                                                                                                      
	for h := uint64(1); h <= 600; h++ {
		raw, mErr := proto.Marshal(&pb.BuybackRecord{
			Height:   h,
			Kind:     "buyback_ioc",
			DaiSpent: fmt.Sprintf("%d", h*10),
			FbBurned: fmt.Sprintf("%d", h),
		})
		require.NoError(t, mErr)
		mgr.EnqueueSet(keys.KeyBuybackRecord(h, 0), string(raw))
	}
	require.NoError(t, mgr.ForceFlush())

	hm := &HandlerManager{dbManager: mgr}
	req := httptest.NewRequest(http.MethodGet, "/buyback/history?limit=50", nil)
	rr := httptest.NewRecorder()
	hm.HandleBuybackHistory(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)

	var resp struct {
		Records []*pb.BuybackRecord `json:"records"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
	require.Len(t, resp.Records, 50)
	require.Equal(t, uint64(600), resp.Records[0].Height, "must return newest record #600 instead of capped #500")
	require.Equal(t, uint64(551), resp.Records[49].Height)
	for i := 1; i < len(resp.Records); i++ {
		require.Greater(t, resp.Records[i-1].Height, resp.Records[i].Height)
	}
}

func TestV11SessionOpenPositionsCountExceeds64(t *testing.T) {
	mgr, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("test-sess-pos", 0))
	require.NoError(t, err)
	mgr.InitWriteQueue(256, 256)
	defer mgr.Close()

	owner := "0x" + strings.Repeat("1", 40)
	sid := strings.Repeat("ab", 16)
	saddr := protocol.SessionAddressFromID(sid)
	btcPair := protocol.OraclePerpPair("BTC")
	ethPair := protocol.OraclePerpPair("ETH")

	recRaw, err := proto.Marshal(&pb.SessionRecord{
		SessionId:        sid,
		SessionAddress:   saddr,
		Owner:            owner,
		SessionAlgo:      pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX,
		SessionPublicKey: make([]byte, 33),
		AllowedPairs:     []string{btcPair, ethPair},
		MaxLeverage:      10,
		CreateHeight:     10,
		ExpiresAtHeight:  1000,
		Status:           pb.SessionStatus_SESSION_STATUS_ACTIVE,
	})
	require.NoError(t, err)
	mgr.EnqueueSet(keys.KeySession(sid), string(recRaw))
	mgr.EnqueueSet(keys.KeyOwnerSession(owner, sid), string([]byte{1}))

	                                                                                                                              
	putMeta := func(pair string, side int32, openCnt uint64) {
		buf := make([]byte, 16)
		binary.BigEndian.PutUint64(buf[:8], openCnt)
		binary.BigEndian.PutUint64(buf[8:16], openCnt)
		mgr.EnqueueSet(keys.KeyFuturePosMeta(saddr, pair, side), string(buf))
	}
	putMeta(btcPair, 1, 100)
	putMeta(ethPair, 2, 20)

	                                                                                                                       
	sidLegacy := strings.Repeat("cd", 16)
	saddrLegacy := protocol.SessionAddressFromID(sidLegacy)
	recLegacyRaw, err := proto.Marshal(&pb.SessionRecord{
		SessionId:        sidLegacy,
		SessionAddress:   saddrLegacy,
		Owner:            owner,
		SessionAlgo:      pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX,
		SessionPublicKey: make([]byte, 33),
		AllowedPairs:     []string{btcPair},
		MaxLeverage:      5,
		CreateHeight:     10,
		ExpiresAtHeight:  1000,
		Status:           pb.SessionStatus_SESSION_STATUS_ACTIVE,
	})
	require.NoError(t, err)
	mgr.EnqueueSet(keys.KeySession(sidLegacy), string(recLegacyRaw))
	mgr.EnqueueSet(keys.KeyOwnerSession(owner, sidLegacy), string([]byte{1}))
	for i := 0; i < 75; i++ {
		posRaw, mErr := proto.Marshal(&pb.FuturePositionState{
			PositionId: fmt.Sprintf("p-%03d", i), Owner: saddrLegacy, Pair: btcPair, Side: 1, Status: 1,
		})
		require.NoError(t, mErr)
		mgr.EnqueueSet(keys.KeyFutureOwnerPosition(saddrLegacy, fmt.Sprintf("p-%03d", i)), string(posRaw))
	}
	require.NoError(t, mgr.ForceFlush())

	hm := &HandlerManager{dbManager: mgr}

	                                   
	rrGet := httptest.NewRecorder()
	hm.HandleSessionGet(rrGet, httptest.NewRequest(http.MethodGet, "/session/get?id="+sid, nil))
	require.Equal(t, http.StatusOK, rrGet.Code)
	var got sessionRecordJSON
	require.NoError(t, json.Unmarshal(rrGet.Body.Bytes(), &got))
	require.Equal(t, 120, got.OpenPositions)

	                                                 
	rrList := httptest.NewRecorder()
	hm.HandleSessionList(rrList, httptest.NewRequest(http.MethodGet, "/session/list?owner="+owner, nil))
	require.Equal(t, http.StatusOK, rrList.Code)
	var listResp struct {
		Sessions []sessionRecordJSON `json:"sessions"`
	}
	require.NoError(t, json.Unmarshal(rrList.Body.Bytes(), &listResp))
	counts := map[string]int{}
	for _, s := range listResp.Sessions {
		counts[s.SessionID] = s.OpenPositions
	}
	require.Equal(t, 120, counts[sid])
	require.Equal(t, 75, counts[sidLegacy])
}
