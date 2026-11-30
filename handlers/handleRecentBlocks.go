package handlers

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/types"

	"google.golang.org/protobuf/proto"
)

                                                                                
                                                                                      
const HeaderBlockObservedAt = "X-DEX-Block-Observed-At"

type recentBlockJSON struct {
	Height            uint64 `json:"height"`
	BlockHash         string `json:"block_hash"`
	TxsHash           string `json:"txs_hash,omitempty"`
	Miner             string `json:"miner,omitempty"`
	TxCount           int32  `json:"tx_count"`
	AccumulatedReward string `json:"accumulated_reward,omitempty"`
	BlockReward       string `json:"block_reward,omitempty"`
	Timestamp         int64  `json:"timestamp,omitempty"`
	Window            int32  `json:"window,omitempty"`
	StateRoot         string `json:"state_root,omitempty"`
}

type recentBlocksJSONResponse struct {
	Blocks []recentBlockJSON `json:"blocks"`
	Error  string            `json:"error,omitempty"`
}

func decodeObservedAt(raw []byte) int64 {
	if len(raw) == 0 {
		return 0
	}
	var chits types.FinalizationChits
	if err := json.Unmarshal(raw, &chits); err != nil {
		return 0
	}
	return chits.ObservedAt()
}

func (hm *HandlerManager) finalizedObservedAt(height uint64) int64 {
	if hm == nil || height == 0 {
		return 0
	}
	if hm.consensusManager != nil {
		if chits := hm.consensusManager.GetFinalizationChits(height); chits != nil {
			if ts := chits.ObservedAt(); ts > 0 {
				return ts
			}
		}
	}
	if hm.dbManager != nil {
		if raw, err := hm.dbManager.GetKV(fmt.Sprintf("finalization_chits_%d", height)); err == nil {
			return decodeObservedAt(raw)
		}
	}
	return 0
}

func (hm *HandlerManager) finalizedObservedAtBatch(heights []uint64) map[uint64]int64 {
	if hm == nil || len(heights) == 0 {
		return nil
	}
	seen := make(map[uint64]struct{}, len(heights))
	unique := make([]uint64, 0, len(heights))
	for _, h := range heights {
		if h == 0 {
			continue
		}
		if _, ok := seen[h]; !ok {
			seen[h] = struct{}{}
			unique = append(unique, h)
		}
	}
	if len(unique) == 0 {
		return nil
	}
	sort.Slice(unique, func(i, j int) bool { return unique[i] < unique[j] })
	out := make(map[uint64]int64, len(unique))
	if hm.dbManager != nil {
		keyList := make([]string, len(unique))
		for i, h := range unique {
			keyList[i] = fmt.Sprintf("finalization_chits_%d", h)
		}
		if kvs, err := hm.dbManager.GetKVs(keyList); err == nil {
			for i, h := range unique {
				if ts := decodeObservedAt(kvs[keyList[i]]); ts > 0 {
					out[h] = ts
				}
			}
		}
	}
	if hm.consensusManager != nil {
		_, tip := hm.consensusManager.GetLastAccepted()
		for _, h := range unique {
			if out[h] > 0 || (hm.dbManager != nil && tip > 64 && h+64 < tip) {
				continue
			}
			if chits := hm.consensusManager.GetFinalizationChits(h); chits != nil {
				if ts := chits.ObservedAt(); ts > 0 {
					out[h] = ts
				}
			}
		}
	}
	return out
}

func (hm *HandlerManager) HandleGetRecentBlocks(w http.ResponseWriter, r *http.Request) {
	if hm.Stats != nil {
		hm.Stats.RecordAPICall("HandleGetRecentBlocks")
	}
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Failed to read request body", http.StatusBadRequest)
		return
	}

	var req pb.GetRecentBlocksRequest
	if strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		var jsonReq struct {
			Count int32 `json:"count"`
		}
		if len(strings.TrimSpace(string(bodyBytes))) > 0 {
			if err := json.Unmarshal(bodyBytes, &jsonReq); err != nil {
				http.Error(w, "Invalid GetRecentBlocksRequest json", http.StatusBadRequest)
				return
			}
		}
		req.Count = jsonReq.Count
	} else {
		if err := pb.UnmarshalSanitize(bodyBytes, &req); err != nil {
			http.Error(w, "Invalid GetRecentBlocksRequest proto", http.StatusBadRequest)
			return
		}
	}

	count := int(req.Count)
	if count <= 0 {
		count = 10
	}
	if count > 100 {
		count = 100
	}

	wantJSON := strings.Contains(strings.ToLower(r.Header.Get("Accept")), "application/json")
	writeRecentBlocks := func(jsonBlocks []recentBlockJSON, summaries []*pb.BlockSummary) {
		if wantJSON {
			if jsonBlocks == nil {
				jsonBlocks = []recentBlockJSON{}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(recentBlocksJSONResponse{Blocks: jsonBlocks})
			return
		}
		respBytes, marshalErr := proto.Marshal(&pb.GetRecentBlocksResponse{Blocks: summaries})
		if marshalErr != nil {
			http.Error(w, "Failed to marshal response", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
		gz := gzip.NewWriter(w)
		defer gz.Close()
		_, _ = gz.Write(respBytes)
	}

	if hm.consensusManager == nil || hm.dbManager == nil {
		writeRecentBlocks(nil, nil)
		return
	}

	tip, blockIDs, observedAt := hm.consensusManager.PeekRecentFinalizedMeta(count)
	if tip == 0 {
		writeRecentBlocks(nil, nil)
		return
	}
	if blockIDs == nil {
		blockIDs = make(map[uint64]string, count)
	}

	low := uint64(1)
	if tip >= uint64(count) {
		low = tip - uint64(count) + 1
	}
	span := int(tip - low + 1)

	missingIDHeights := make([]uint64, 0, span)
	metaKeys := make([]string, 0, span*3)
	for h := tip; h >= low; h-- {
		metaKeys = append(metaKeys, keys.KeyBlockReward(h))
		if blockIDs[h] == "" {
			missingIDHeights = append(missingIDHeights, h)
			metaKeys = append(metaKeys, keys.KeyVMCommitHeight(h))
		}
		if wantJSON && observedAt[h] == 0 {
			metaKeys = append(metaKeys, fmt.Sprintf("finalization_chits_%d", h))
		}
		if h == 1 {
			break
		}
	}

	metaKVs, metaErr := hm.dbManager.GetKVs(metaKeys)
	if metaErr != nil {
		logs.Warn("[HandleGetRecentBlocks] Failed to batch-read metadata [%d..%d]: %v", low, tip, metaErr)
	}

	if len(missingIDHeights) > 0 && metaErr == nil {
		minMissing := missingIDHeights[len(missingIDHeights)-1]
		maxMissing := missingIDHeights[0]
		stateIDs, stateErr := hm.dbManager.FinalizedStateBlockIDs(minMissing, maxMissing)
		if stateErr != nil {
			logs.Warn("[HandleGetRecentBlocks] Failed to batch-read finalized state block IDs [%d..%d]: %v", minMissing, maxMissing, stateErr)
		} else {
			var legacyHeights []uint64
			for _, h := range missingIDHeights {
				stateID := stateIDs[h]
				runtimeID := string(metaKVs[keys.KeyVMCommitHeight(h)])
				if stateID != "" && runtimeID != "" && stateID != runtimeID {
					logs.Warn("[HandleGetRecentBlocks] Finalized block identity conflict at height %d: state=%s runtime=%s; skipping",
						h, stateID, runtimeID)
					continue
				}
				id := stateID
				if id == "" {
					id = runtimeID
				}
				if id != "" {
					blockIDs[h] = id
				} else {
					legacyHeights = append(legacyHeights, h)
				}
			}
			if len(legacyHeights) > 0 {
				legacyKeys := make([]string, len(legacyHeights))
				for i, h := range legacyHeights {
					legacyKeys[i] = keys.KeyHeightBlocks(h)
				}
				if legacyKVs, legacyErr := hm.dbManager.GetKVs(legacyKeys); legacyErr != nil {
					logs.Warn("[HandleGetRecentBlocks] Failed to batch-read legacy height blocks: %v", legacyErr)
				} else {
					for i, h := range legacyHeights {
						raw := legacyKVs[legacyKeys[i]]
						if len(raw) == 0 {
							continue
						}
						var ids []string
						if err := json.Unmarshal(raw, &ids); err != nil {
							continue
						}
						if len(ids) == 1 && ids[0] != "" {
							blockIDs[h] = ids[0]
						} else if len(ids) > 1 {
							logs.Warn("[HandleGetRecentBlocks] Multiple candidate blocks at height %d (count=%d) without finalized identity; skipping",
								h, len(ids))
						}
					}
				}
			}
		}
	}

	idsToRead := make([]string, 0, len(blockIDs))
	for h := tip; h >= low; h-- {
		if id := blockIDs[h]; id != "" {
			idsToRead = append(idsToRead, id)
		}
		if h == 1 {
			break
		}
	}
	blockSummaries, readErr := hm.dbManager.ReadBlockSummariesByIDs(idsToRead)
	if readErr != nil {
		logs.Warn("[HandleGetRecentBlocks] Failed to batch-read block summaries: %v", readErr)
	}

	var jsonBlocks []recentBlockJSON
	var summaries []*pb.BlockSummary
	if wantJSON {
		jsonBlocks = make([]recentBlockJSON, 0, span)
	} else {
		summaries = make([]*pb.BlockSummary, 0, span)
	}

	for h := tip; h >= low; h-- {
		id := blockIDs[h]
		if id == "" {
			if h == 1 {
				break
			}
			continue
		}
		summary, ok := blockSummaries[id]
		if !ok || summary.Height != h {
			logs.Warn("[HandleGetRecentBlocks] Finalized block %s at height %d missing or height mismatch in archive", id, h)
			if h == 1 {
				break
			}
			continue
		}
		blockReward := decodeBlockRewardAmount(metaKVs[keys.KeyBlockReward(h)], summary.AccumulatedReward)
		miner := keys.MinerAddress(summary.Miner)
		stateRoot := fmt.Sprintf("%x", summary.StateRoot)
		if wantJSON {
			obs := observedAt[h]
			if obs == 0 {
				obs = decodeObservedAt(metaKVs[fmt.Sprintf("finalization_chits_%d", h)])
			}
			jsonBlocks = append(jsonBlocks, recentBlockJSON{
				Height:            summary.Height,
				BlockHash:         summary.BlockHash,
				TxsHash:           summary.TxsHash,
				Miner:             miner,
				TxCount:           summary.TxCount,
				AccumulatedReward: blockReward,
				BlockReward:       blockReward,
				Timestamp:         obs,
				Window:            summary.Window,
				StateRoot:         stateRoot,
			})
		} else {
			summaries = append(summaries, &pb.BlockSummary{
				Height:            summary.Height,
				BlockHash:         summary.BlockHash,
				TxsHash:           summary.TxsHash,
				Miner:             miner,
				TxCount:           summary.TxCount,
				AccumulatedReward: blockReward,
				Window:            summary.Window,
				StateRoot:         stateRoot,
			})
		}
		if h == 1 {
			break
		}
	}

	writeRecentBlocks(jsonBlocks, summaries)
}
