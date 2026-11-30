package handlers

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"dex/config"
	"dex/consensus"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/stats"
	"dex/types"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func makeHandlerTestBlock(height uint64, blockID string, txCount int) *pb.Block {
	body := make([]*pb.AnyTx, txCount)
	for i := 0; i < txCount; i++ {
		body[i] = &pb.AnyTx{
			Content: &pb.AnyTx_Transaction{
				Transaction: &pb.Transaction{
					Base: &pb.BaseMessage{
						TxId:        fmt.Sprintf("tx-%d-%d", height, i),
						FromAddress: "0x1111111111111111111111111111111111111111",
						Fee:         "1000",
						Nonce:       uint64(i + 1),
						Signature:   bytes.Repeat([]byte{0x55}, 65),
					},
					To:     "0x2222222222222222222222222222222222222222",
					Amount: "100",
				},
			},
		}
	}
	return &pb.Block{
		BlockHash:         blockID,
		AccumulatedReward: "10",
		Header: &pb.BlockHeader{
			Height:        height,
			PrevBlockHash: fmt.Sprintf("blk-%03d", height-1),
			StateRoot:     bytes.Repeat([]byte{byte(height)}, 32),
			TxsHash:       fmt.Sprintf("txh-%d", height),
			Miner:         fmt.Sprintf("0x%040x", height%20+1),
			Window:        int32(height % 3),
		},
		Body: body,
	}
}

func saveFinalizedHeight(t testing.TB, mgr *db.Manager, h uint64, id string, txCount int) {
	t.Helper()
	require.NoError(t, mgr.SaveBlock(makeHandlerTestBlock(h, id, txCount)))
	rewardRaw, err := proto.Marshal(&pb.BlockReward{Height: h, BlockReward: fmt.Sprintf("%d", 100+h)})
	require.NoError(t, err)
	mgr.EnqueueSet(keys.KeyBlockReward(h), string(rewardRaw))
	mgr.EnqueueSet(keys.KeyVMCommitHeight(h), id)
	mgr.EnqueueSet(fmt.Sprintf("finalization_chits_%d", h), fmt.Sprintf(`{"height":%d,"finalized_at":%d}`, h, 1730000000000+h))
}

                                                                                  
                                                                         
                                                                               
                                                        
func setupColdRecentBlocksHandler(
	t testing.TB,
	tip uint64,
	txPerBlock int,
	postInitCold func(mgr *db.Manager),
) (*HandlerManager, *db.Manager, *consensus.ConsensusNodeManager) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Database.BlockCacheSize = 10
	logger := logs.NewNodeLogger("recent-blocks-handler", 0)
	mgr, err := db.NewManagerWithConfig(t.TempDir(), logger, cfg)
	require.NoError(t, err)
	t.Cleanup(mgr.Close)
	mgr.InitWriteQueue(128, time.Hour)

	hotStart := uint64(1)
	if tip > 20 {
		hotStart = tip - 19
	}

	                                                                             
	                                                                                  
	                                                                          
	for h := uint64(1); h <= tip; h++ {
		id := fmt.Sprintf("blk-%03d", h)
		if postInitCold == nil || h >= hotStart {
			_, err = mgr.SyncFinalizedStateUpdatesForBlock(h, id, nil, false)
			require.NoError(t, err)
		}
		if h >= hotStart {
			saveFinalizedHeight(t, mgr, h, id, txPerBlock)
		}
	}
	require.NoError(t, mgr.ForceFlush())

	cm, err := consensus.InitConsensusManager(types.NodeID("test-node"), mgr, nil, nil, nil, logger, cfg)
	require.NoError(t, err)
	t.Cleanup(cm.Stop)

	                                                                                  
	                                                                                 
	                                          
	if postInitCold != nil {
		postInitCold(mgr)
	} else {
		for h := uint64(1); h < hotStart; h++ {
			saveFinalizedHeight(t, mgr, h, fmt.Sprintf("blk-%03d", h), txPerBlock)
		}
	}
	for h := tip - 9; h <= tip; h++ {
		if h >= 1 {
			require.NoError(t, mgr.SaveBlock(makeHandlerTestBlock(h, fmt.Sprintf("blk-%03d", h), txPerBlock)))
		}
	}
	require.NoError(t, mgr.ForceFlush())

	hm := &HandlerManager{
		Stats:            stats.NewStats(),
		cfg:              cfg,
		dbManager:        mgr,
		consensusManager: cm,
	}
	return hm, mgr, cm
}

func callRecentBlocksJSON(t testing.TB, hm *HandlerManager, count int) recentBlocksJSONResponse {
	t.Helper()
	body, err := json.Marshal(struct {
		Count int `json:"count"`
	}{Count: count})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/getrecentblocks", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	hm.HandleGetRecentBlocks(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var resp recentBlocksJSONResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	return resp
}

func callRecentBlocksProto(t testing.TB, hm *HandlerManager, count int32) *pb.GetRecentBlocksResponse {
	t.Helper()
	body, err := proto.Marshal(&pb.GetRecentBlocksRequest{Count: count})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/getrecentblocks", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/x-protobuf")
	rec := httptest.NewRecorder()
	hm.HandleGetRecentBlocks(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "gzip", rec.Header().Get("Content-Encoding"))
	gz, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	require.NoError(t, err)
	defer gz.Close()
	raw, err := io.ReadAll(gz)
	require.NoError(t, err)
	var resp pb.GetRecentBlocksResponse
	require.NoError(t, proto.Unmarshal(raw, &resp))
	return &resp
}

func TestHandleGetRecentBlocksJSONProtoCountsAndCacheBounds(t *testing.T) {
	const tip = uint64(120)
	hm, _, cm := setupColdRecentBlocksHandler(t, tip, 5, nil)

	                                                                                        
	gotTip, beforeIDs, beforeObs := cm.PeekRecentFinalizedMeta(100)
	require.Equal(t, tip, gotTip)
	require.Len(t, beforeIDs, 20)
	require.LessOrEqual(t, len(beforeObs), 20)

	for _, tc := range []struct {
		reqCount int
		wantLen  int
	}{
		{0, 10},
		{1, 1},
		{2, 2},
		{10, 10},
		{50, 50},
		{100, 100},
		{101, 100},
	} {
		jsonResp := callRecentBlocksJSON(t, hm, tc.reqCount)
		require.Len(t, jsonResp.Blocks, tc.wantLen)
		require.Equal(t, tip, jsonResp.Blocks[0].Height)
		require.Equal(t, "blk-120", jsonResp.Blocks[0].BlockHash)
		require.Equal(t, int32(5), jsonResp.Blocks[0].TxCount)
		require.Equal(t, "220", jsonResp.Blocks[0].BlockReward)
		require.Equal(t, int64(1730000000120), jsonResp.Blocks[0].Timestamp)
		last := jsonResp.Blocks[tc.wantLen-1]
		wantLastH := tip - uint64(tc.wantLen) + 1
		require.Equal(t, wantLastH, last.Height)
		require.Equal(t, fmt.Sprintf("blk-%03d", wantLastH), last.BlockHash)
		require.Equal(t, fmt.Sprintf("%d", 100+wantLastH), last.BlockReward)
		require.Equal(t, int64(1730000000000+wantLastH), last.Timestamp)

		pbResp := callRecentBlocksProto(t, hm, int32(tc.reqCount))
		require.Len(t, pbResp.Blocks, tc.wantLen)
		require.Equal(t, tip, pbResp.Blocks[0].Height)
		require.Equal(t, last.BlockHash, pbResp.Blocks[tc.wantLen-1].BlockHash)
		require.Equal(t, last.BlockReward, pbResp.Blocks[tc.wantLen-1].AccumulatedReward)
	}

	                                                                                                      
	_, afterIDs, afterObs := cm.PeekRecentFinalizedMeta(100)
	require.Equal(t, len(beforeIDs), len(afterIDs), "cold recent blocks query polluted consensus finalizedBlocks cache")
	require.Equal(t, len(beforeObs), len(afterObs), "cold recent blocks query polluted consensus finalizationChits cache")

	                                                                     
	nilHM := &HandlerManager{Stats: stats.NewStats()}
	emptyJSON := callRecentBlocksJSON(t, nilHM, 10)
	require.Empty(t, emptyJSON.Blocks)
	emptyPB := callRecentBlocksProto(t, nilHM, 10)
	require.Empty(t, emptyPB.Blocks)
}

func TestHandleGetRecentBlocksFinalizedIdentitySafety(t *testing.T) {
	const tip = uint64(40)
	hm, _, _ := setupColdRecentBlocksHandler(t, tip, 2, func(mgr *db.Manager) {
		for h := uint64(1); h <= 20; h++ {
			switch h {
			case 15:
				                                                                             
				require.NoError(t, mgr.SaveBlock(makeHandlerTestBlock(15, "cand-15-a", 1)))
				require.NoError(t, mgr.SaveBlock(makeHandlerTestBlock(15, "cand-15-b", 7)))
				mgr.EnqueueSet(keys.KeyHeightBlocks(15), `["cand-15-a","cand-15-b"]`)
				mgr.EnqueueSet(keys.KeyVMCommitHeight(15), "cand-15-b")
				_, err := mgr.SyncFinalizedStateUpdatesForBlock(15, "cand-15-b", nil, false)
				require.NoError(t, err)
			case 14:
				                                                                   
				require.NoError(t, mgr.SaveBlock(makeHandlerTestBlock(14, "cand-14-state", 1)))
				require.NoError(t, mgr.SaveBlock(makeHandlerTestBlock(14, "cand-14-runtime", 2)))
				mgr.EnqueueSet(keys.KeyHeightBlocks(14), `["cand-14-state","cand-14-runtime"]`)
				mgr.EnqueueSet(keys.KeyVMCommitHeight(14), "cand-14-runtime")
				_, err := mgr.SyncFinalizedStateUpdatesForBlock(14, "cand-14-state", nil, false)
				require.NoError(t, err)
			case 13:
				                                                            
				mgr.EnqueueSet(keys.KeyVMCommitHeight(13), "missing-13")
				_, err := mgr.SyncFinalizedStateUpdatesForBlock(13, "missing-13", nil, false)
				require.NoError(t, err)
			case 11:
				                                                                            
				require.NoError(t, mgr.SaveBlock(makeHandlerTestBlock(11, "legacy-11", 3)))
			case 10:
				                                                                                 
				require.NoError(t, mgr.SaveBlock(makeHandlerTestBlock(10, "legacy-10-a", 1)))
				require.NoError(t, mgr.SaveBlock(makeHandlerTestBlock(10, "legacy-10-b", 2)))
				mgr.EnqueueSet(keys.KeyHeightBlocks(10), `["legacy-10-a","legacy-10-b"]`)
			default:
				id := fmt.Sprintf("blk-%03d", h)
				saveFinalizedHeight(t, mgr, h, id, 2)
				_, err := mgr.SyncFinalizedStateUpdatesForBlock(h, id, nil, false)
				require.NoError(t, err)
			}
		}
	})

	resp := callRecentBlocksJSON(t, hm, 40)
	byHeight := make(map[uint64]recentBlockJSON, len(resp.Blocks))
	for _, b := range resp.Blocks {
		byHeight[b.Height] = b
	}
	require.Equal(t, "cand-15-b", byHeight[15].BlockHash)
	require.Equal(t, int32(7), byHeight[15].TxCount)
	_, hasConflict := byHeight[14]
	require.False(t, hasConflict, "conflicting state/runtime finalized IDs must fail-closed")
	_, hasMissing := byHeight[13]
	require.False(t, hasMissing, "missing archive block must be skipped")
	require.Equal(t, "blk-012", byHeight[12].BlockHash)
	require.Equal(t, "legacy-11", byHeight[11].BlockHash)
	require.Equal(t, int32(3), byHeight[11].TxCount)
	_, hasAmbiguousLegacy := byHeight[10]
	require.False(t, hasAmbiguousLegacy, "multi-candidate legacy height without finalized identity must fail-closed")
	require.Equal(t, "blk-009", byHeight[9].BlockHash)
}

func BenchmarkHandleGetRecentBlocks(b *testing.B) {
	hm, mgr, cm := setupColdRecentBlocksHandler(b, 150, 150, nil)
	body, err := json.Marshal(struct {
		Count int `json:"count"`
	}{Count: 100})
	require.NoError(b, err)

	b.Run("optimized_batched_streaming", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			req := httptest.NewRequest(http.MethodPost, "/getrecentblocks", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json")
			rec := httptest.NewRecorder()
			hm.HandleGetRecentBlocks(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("status=%d", rec.Code)
			}
		}
	})

	                                                                                                             
	b.Run("baseline_serial_full_unmarshal", func(b *testing.B) {
		_, tip := cm.GetLastAccepted()
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			out := make([]recentBlockJSON, 0, 100)
			for h := tip; h > tip-100; h-- {
				id, ok := cm.GetFinalizedBlockID(h)
				if !ok {
					continue
				}
				blk, err := mgr.GetBlockByID(id)
				if err != nil || blk == nil {
					continue
				}
				reward := hm.blockRewardAmount(blk.Header.Height, blk.AccumulatedReward)
				obs := hm.finalizedObservedAt(blk.Header.Height)
				out = append(out, recentBlockJSON{
					Height:            blk.Header.Height,
					BlockHash:         blk.BlockHash,
					TxsHash:           blk.Header.TxsHash,
					Miner:             keys.MinerAddress(blk.Header.Miner),
					TxCount:           int32(len(blk.Body)),
					AccumulatedReward: reward,
					BlockReward:       reward,
					Timestamp:         obs,
					Window:            blk.Header.Window,
					StateRoot:         fmt.Sprintf("%x", blk.Header.StateRoot),
				})
			}
			if len(out) != 100 {
				b.Fatalf("len=%d", len(out))
			}
		}
	})
}
