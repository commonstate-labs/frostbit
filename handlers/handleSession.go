package handlers

import (
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"google.golang.org/protobuf/proto"
)

type sessionBalanceJSON struct {
	Token   string `json:"token"`
	Balance string `json:"balance"`
	Frozen  string `json:"order_frozen"`
}

type sessionRecordJSON struct {
	SessionID        string               `json:"session_id"`
	SessionAddress   string               `json:"session_address"`
	Owner            string               `json:"owner"`
	SessionAlgo      string               `json:"session_algo"`
	SessionPublicKey string               `json:"session_public_key"`
	AllowedPairs     []string             `json:"allowed_pairs"`
	MaxLeverage      uint64               `json:"max_leverage"`
	CreateHeight     uint64               `json:"create_height"`
	ExpiresAtHeight  uint64               `json:"expires_at_height"`
	Status           string               `json:"status"`
	ClosedHeight     uint64               `json:"closed_height,omitempty"`
	Nonce            uint64               `json:"nonce"`
	Balances         []sessionBalanceJSON `json:"balances,omitempty"`
	OpenPositions    int                  `json:"open_positions"`
}

func sessionAlgoLabel(a pb.SignAlgo) string {
	switch a {
	case pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX:
		return "secp256k1"
	case pb.SignAlgo_SIGN_ALGO_ML_DSA_65:
		return "ml_dsa_65"
	default:
		return a.String()
	}
}

func sessionStatusLabel(s pb.SessionStatus) string {
	switch s {
	case pb.SessionStatus_SESSION_STATUS_ACTIVE:
		return "active"
	case pb.SessionStatus_SESSION_STATUS_CLOSING:
		return "closing"
	default:
		return "unknown"
	}
}

func (hm *HandlerManager) hydrateSessionJSON(rec *pb.SessionRecord, includeDetail bool, preloaded map[string][]byte) sessionRecordJSON {
	out := sessionRecordJSON{
		SessionID:        rec.SessionId,
		SessionAddress:   rec.SessionAddress,
		Owner:            rec.Owner,
		SessionAlgo:      sessionAlgoLabel(rec.SessionAlgo),
		SessionPublicKey: "0x" + hex.EncodeToString(rec.SessionPublicKey),
		AllowedPairs:     rec.AllowedPairs,
		MaxLeverage:      rec.MaxLeverage,
		CreateHeight:     rec.CreateHeight,
		ExpiresAtHeight:  rec.ExpiresAtHeight,
		Status:           sessionStatusLabel(rec.Status),
		ClosedHeight:     rec.ClosedHeight,
	}
	if hm.dbManager == nil {
		return out
	}
	getKey := func(k string) ([]byte, bool) {
		if preloaded != nil {
			v, ok := preloaded[k]
			return v, ok && len(v) > 0
		}
		v, err := hm.dbManager.Get(k)
		return v, err == nil && len(v) > 0
	}
	if rawAcc, ok := getKey(keys.KeyAccount(rec.SessionAddress)); ok {
		var acc pb.Account
		if proto.Unmarshal(rawAcc, &acc) == nil {
			out.Nonce = acc.Nonce
		}
	}
	if !includeDetail {
		return out
	}
	balPfx := keys.KeyBalancePrefix(rec.SessionAddress)
	if rows, err := hm.dbManager.ScanByPrefix(balPfx, 64); err == nil {
		tokens := make([]string, 0, len(rows))
		for k := range rows {
			tokens = append(tokens, k)
		}
		sort.Strings(tokens)
		for _, k := range tokens {
			var br pb.TokenBalanceRecord
			if proto.Unmarshal([]byte(rows[k]), &br) == nil && br.Balance != nil {
				out.Balances = append(out.Balances, sessionBalanceJSON{
					Token:   strings.TrimPrefix(k, balPfx),
					Balance: br.Balance.Balance,
					Frozen:  br.Balance.OrderFrozenBalance,
				})
			}
		}
	}
	out.OpenPositions = hm.countSessionOpenPositions(rec, preloaded)
	return out
}

func appendSessionHydrateKeys(dst []string, rec *pb.SessionRecord) []string {
	dst = append(dst, keys.KeyAccount(rec.SessionAddress))
	if rec.MaxLeverage == 0 {
		return dst
	}
	for _, pair := range rec.AllowedPairs {
		if pair == "" {
			continue
		}
		dst = append(dst, keys.KeyFuturePosMeta(rec.SessionAddress, pair, 1), keys.KeyFuturePosMeta(rec.SessionAddress, pair, 2))
	}
	return dst
}

                                                                                                                                             
                                                                                                                           
func (hm *HandlerManager) countSessionOpenPositions(rec *pb.SessionRecord, preloaded map[string][]byte) int {
	if hm.dbManager == nil || rec == nil || rec.MaxLeverage == 0 {
		return 0
	}
	metaKeys := make([]string, 0, len(rec.AllowedPairs)*2)
	for _, pair := range rec.AllowedPairs {
		if pair != "" {
			metaKeys = append(metaKeys, keys.KeyFuturePosMeta(rec.SessionAddress, pair, 1), keys.KeyFuturePosMeta(rec.SessionAddress, pair, 2))
		}
	}
	kvMap := preloaded
	if kvMap == nil && len(metaKeys) > 0 {
		if m, err := hm.dbManager.GetKVs(metaKeys); err == nil {
			kvMap = m
		}
	}
	var total uint64
	metaSeen := false
	for _, mk := range metaKeys {
		if raw := kvMap[mk]; len(raw) == 16 {
			metaSeen = true
			total += binary.BigEndian.Uint64(raw[8:16])
		}
	}
	if metaSeen {
		return int(total)
	}
	limit := len(rec.AllowedPairs) * int(protocol.MaxOpenFuturePositionsPerMarket)
	if limit < int(protocol.MaxOpenFuturePositionsPerMarket) {
		limit = int(protocol.MaxOpenFuturePositionsPerMarket)
	}
	if limit > 3200 {
		limit = 3200
	}
	if posRows, err := hm.dbManager.ScanByPrefix(keys.KeyFutureOwnerPositionPrefix(rec.SessionAddress), limit); err == nil {
		cnt := 0
		for _, v := range posRows {
			var ps pb.FuturePositionState
			if proto.Unmarshal([]byte(v), &ps) == nil && ps.Status == 1 {
				cnt++
			}
		}
		return cnt
	}
	return 0
}

                                                           
                                                                                                   
func (hm *HandlerManager) HandleSessionList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	owner := strings.TrimSpace(r.URL.Query().Get("owner"))
	if !protocol.IsCanonicalAccountAddress(owner) {
		http.Error(w, "invalid owner address", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if hm.dbManager == nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"owner": owner, "sessions": []sessionRecordJSON{}})
		return
	}
	pfx := keys.KeyOwnerSessionPrefix(owner)
	idxRows, err := hm.dbManager.ScanByPrefix(pfx, protocol.MaxSessionsPerOwner+1)
	if err != nil {
		http.Error(w, "scan sessions failed", http.StatusInternalServerError)
		return
	}
	sKeys := make([]string, 0, len(idxRows))
	for k := range idxRows {
		sid := strings.TrimPrefix(k, pfx)
		if sid != "" {
			sKeys = append(sKeys, keys.KeySession(sid))
		}
	}
	sort.Strings(sKeys)
	rawMap, err := hm.dbManager.GetKVs(sKeys)
	if err != nil {
		http.Error(w, "load sessions failed", http.StatusInternalServerError)
		return
	}
	recs := make([]*pb.SessionRecord, 0, len(sKeys))
	batchKeys := make([]string, 0, len(sKeys)*3)
	for _, sk := range sKeys {
		raw := rawMap[sk]
		if len(raw) == 0 {
			continue
		}
		var rec pb.SessionRecord
		if proto.Unmarshal(raw, &rec) == nil {
			recs = append(recs, &rec)
			batchKeys = appendSessionHydrateKeys(batchKeys, &rec)
		}
	}
	var preloaded map[string][]byte
	if len(batchKeys) > 0 {
		if m, bErr := hm.dbManager.GetKVs(batchKeys); bErr == nil {
			preloaded = m
		}
	}
	list := make([]sessionRecordJSON, 0, len(recs))
	for _, rec := range recs {
		list = append(list, hm.hydrateSessionJSON(rec, true, preloaded))
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"owner": owner, "sessions": list})
}

                                                
func (hm *HandlerManager) HandleSessionGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sid := strings.TrimSpace(r.URL.Query().Get("id"))
	if len(sid) != 32 || !protocol.IsSessionAddress(protocol.SessionAddressFromID(sid)) {
		http.Error(w, "invalid session id", http.StatusBadRequest)
		return
	}
	if hm.dbManager == nil {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	raw, err := hm.dbManager.Get(keys.KeySession(sid))
	if err != nil || len(raw) == 0 {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	var rec pb.SessionRecord
	if err := proto.Unmarshal(raw, &rec); err != nil {
		http.Error(w, "corrupt session record", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(hm.hydrateSessionJSON(&rec, true, nil))
}
