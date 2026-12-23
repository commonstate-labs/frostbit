package handlers

import (
	"dex/assetid"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"encoding/json"
	"net/http"
	"strconv"

	"google.golang.org/protobuf/proto"
)

                                            
func (hm *HandlerManager) HandleBuybackSummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	cfg := &pb.BuybackConfig{}
	st := &pb.BuybackState{
		TotalDaiSpent:        "0",
		TotalFbBurnedBuyback: "0",
		TotalFbBurnedRent:    "0",
		TotalDaiFromFuture:   "0",
		TotalDaiFromRent:     "0",
	}
	poolDAI := "0"
	fbSupply := "0"
	if hm.dbManager != nil {
		if raw, err := hm.dbManager.Get(keys.KeyBuybackConfig()); err == nil && len(raw) > 0 {
			_ = proto.Unmarshal(raw, cfg)
		}
		if raw, err := hm.dbManager.Get(keys.KeyBuybackState()); err == nil && len(raw) > 0 {
			_ = proto.Unmarshal(raw, st)
		}
		if raw, err := hm.dbManager.Get(keys.KeyBalance(protocol.BuybackPoolAccount, assetid.ETHDAI)); err == nil && len(raw) > 0 {
			var br pb.TokenBalanceRecord
			if proto.Unmarshal(raw, &br) == nil && br.Balance != nil && br.Balance.Balance != "" {
				poolDAI = br.Balance.Balance
			}
		}
		if raw, err := hm.dbManager.Get(keys.KeyToken(assetid.FB)); err == nil && len(raw) > 0 {
			var tok pb.Token
			if proto.Unmarshal(raw, &tok) == nil && tok.TotalSupply != "" {
				fbSupply = tok.TotalSupply
			}
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"pool_account":            protocol.BuybackPoolAccount,
		"pool_eth_dai_balance":    poolDAI,
		"fb_total_supply":         fbSupply,
		"spot_ref_ema_wad":        st.SpotRefEmaWad,
		"last_anchor_height":      st.LastAnchorHeight,
		"anchor_sample_count":     st.AnchorSampleCount,
		"last_exec_height":        st.LastExecHeight,
		"total_dai_spent":         st.TotalDaiSpent,
		"total_fb_burned_buyback": st.TotalFbBurnedBuyback,
		"total_fb_burned_rent":    st.TotalFbBurnedRent,
		"total_dai_from_future":   st.TotalDaiFromFuture,
		"total_dai_from_rent":     st.TotalDaiFromRent,
		"config":                  cfg,
	})
}

                                                     
func (hm *HandlerManager) HandleBuybackHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 && v <= 200 {
			limit = v
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if hm.dbManager == nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"records": []any{}})
		return
	}
	pairs, err := hm.dbManager.ScanKVWithLimitOrdered(keys.KeyBuybackRecordPrefix(), limit, true)
	if err != nil {
		http.Error(w, "scan buyback history failed", http.StatusInternalServerError)
		return
	}
	records := make([]*pb.BuybackRecord, 0, len(pairs))
	for _, kv := range pairs {
		var rec pb.BuybackRecord
		if proto.Unmarshal(kv.Value, &rec) == nil {
			records = append(records, &rec)
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"records": records})
}
