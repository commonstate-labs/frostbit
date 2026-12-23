package handlers

import (
	"crypto/sha256"
	"dex/keys"
	oracleconsensus "dex/oracle/consensus"
	"dex/pb"
	"dex/protocol"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
)

type oracleMarketViewJSON struct {
	Pair                  string `json:"pair"`
	BaseCode              string `json:"base_code"`
	QuoteToken            string `json:"quote_token"`
	FeedID                string `json:"feed_id"`
	Status                string `json:"status"`
	SessionMode           string `json:"session_mode"`
	Protection            string `json:"protection"`
	MaxLeverage           uint64 `json:"max_leverage"`
	MMRateBPS             uint32 `json:"mm_rate_bps"`
	OICap                 string `json:"oi_cap"`
	LongOI                string `json:"long_oi"`
	ShortOI               string `json:"short_oi"`
	InsuranceFloor        string `json:"insurance_floor"`
	InsuranceOIBPS        uint32 `json:"insurance_oi_bps"`
	InsuranceBalance      string `json:"insurance_balance"`
	MarkPrice             string `json:"mark_price"`
	AnchorIndexWad        string `json:"anchor_index_wad,omitempty"`
	InternalRefWad        string `json:"internal_ref_wad,omitempty"`
	ContractMultiplierNum string `json:"contract_multiplier_num"`
	ContractMultiplierDen string `json:"contract_multiplier_den"`
	HaltedByGov           bool   `json:"halted_by_gov"`
	LegacyUnpermissioned  bool   `json:"legacy_unpermissioned,omitempty"`
	Is24x7                bool   `json:"is_24x7"`
}

                                          
func (hm *HandlerManager) HandleOracleMarkets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if hm.dbManager == nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"markets": []oracleMarketViewJSON{}})
		return
	}
	rows, err := hm.dbManager.ScanByPrefix(keys.KeyOracleMarketPrefix(), 256)
	if err != nil {
		http.Error(w, "scan oracle markets failed", http.StatusInternalServerError)
		return
	}
	ks := make([]string, 0, len(rows))
	for k := range rows {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	markets := make([]oracleMarketViewJSON, 0, len(ks))
	parsed := make([]*pb.OracleMarket, 0, len(ks))
	seenKeys := make(map[string]struct{}, len(ks)*4)
	batchKeys := make([]string, 0, len(ks)*4)
	addKey := func(k string) {
		if _, ok := seenKeys[k]; !ok {
			seenKeys[k] = struct{}{}
			batchKeys = append(batchKeys, k)
		}
	}
	for _, k := range ks {
		m := new(pb.OracleMarket)
		if proto.Unmarshal([]byte(rows[k]), m) != nil {
			continue
		}
		parsed = append(parsed, m)
		addKey(keys.KeyOracleMarketRuntime(m.Pair))
		addKey(keys.KeyFutureMarketOI(m.Pair))
		addKey(keys.KeyFutureInsuranceFund(m.Pair))
		addKey(keys.KeyFutureMarkPrice(m.Pair))
	}
	vals, _ := hm.dbManager.GetKVs(batchKeys)
	for _, m := range parsed {
		item := oracleMarketViewJSON{
			Pair:                  m.Pair,
			BaseCode:              m.BaseCode,
			QuoteToken:            m.QuoteToken,
			FeedID:                m.FeedId,
			Status:                m.Status.String(),
			SessionMode:           pb.OracleSessionMode_ORACLE_SESSION_NORMAL.String(),
			Protection:            pb.OracleProtectionReason_ORACLE_PROTECT_NONE.String(),
			MaxLeverage:           m.MaxLeverage,
			MMRateBPS:             m.MmRateBps,
			OICap:                 m.OiCap,
			LongOI:                "0",
			ShortOI:               "0",
			InsuranceFloor:        m.InsuranceFloor,
			InsuranceOIBPS:        m.InsuranceOiBps,
			InsuranceBalance:      "0",
			MarkPrice:             "0",
			ContractMultiplierNum: m.ContractMultiplierNum,
			ContractMultiplierDen: m.ContractMultiplierDen,
			HaltedByGov:           m.HaltedByGov,
			LegacyUnpermissioned:  m.LegacyUnpermissioned,
			Is24x7:                m.Schedule == nil || m.Schedule.Is_24X7,
		}
		if rawRT := vals[keys.KeyOracleMarketRuntime(m.Pair)]; len(rawRT) > 0 {
			var rt pb.OracleMarketRuntimeState
			if proto.Unmarshal(rawRT, &rt) == nil {
				item.SessionMode = rt.SessionMode.String()
				item.Protection = rt.Protection.String()
				item.AnchorIndexWad = rt.AnchorIndexWad
				item.InternalRefWad = rt.InternalRefWad
			}
		}
		if rawOI := vals[keys.KeyFutureMarketOI(m.Pair)]; len(rawOI) > 0 {
			var oi pb.FutureMarketOI
			if proto.Unmarshal(rawOI, &oi) == nil {
				if oi.LongQty != "" {
					item.LongOI = oi.LongQty
				}
				if oi.ShortQty != "" {
					item.ShortOI = oi.ShortQty
				}
			}
		}
		if rawIns := vals[keys.KeyFutureInsuranceFund(m.Pair)]; len(rawIns) > 0 {
			item.InsuranceBalance = new(big.Int).SetBytes(rawIns).String()
		}
		if rawMP := vals[keys.KeyFutureMarkPrice(m.Pair)]; len(rawMP) > 0 {
			item.MarkPrice = new(big.Int).SetBytes(rawMP).String()
		}
		markets = append(markets, item)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"markets": markets})
}

type oracleSourceEndpointJSON struct {
	RegionTag   string `json:"region_tag"`
	URLTemplate string `json:"url_template"`
}

type oracleSourceViewJSON struct {
	SourceID            string                     `json:"source_id"`
	Version             uint64                     `json:"version"`
	CanonicalUpstreamID string                     `json:"canonical_upstream_id"`
	IsAggregator        bool                       `json:"is_aggregator"`
	UnderlyingUpstreams []string                   `json:"underlying_upstreams"`
	ModuleID            string                     `json:"module_id"`
	AllowedHosts        []string                   `json:"allowed_hosts"`
	Endpoints           []oracleSourceEndpointJSON `json:"endpoints"`
	ParseSpec           string                     `json:"parse_spec"`
	AllowRelay          bool                       `json:"allow_relay"`
	Enabled             bool                       `json:"enabled"`
	UpdatedHeight       uint64                     `json:"updated_height"`
}

type oracleModuleSummaryJSON struct {
	ModuleID      string `json:"module_id"`
	Version       uint64 `json:"version"`
	ABIVersion    uint32 `json:"abi_version"`
	SHA256        string `json:"sha256"`
	SizeBytes     int    `json:"size_bytes"`
	Enabled       bool   `json:"enabled"`
	UpdatedHeight uint64 `json:"updated_height"`
}

type oracleModuleDetailJSON struct {
	oracleModuleSummaryJSON
	WasmBase64 string `json:"wasm_base64"`
}

func oracleModuleSummary(m *pb.OracleModule) oracleModuleSummaryJSON {
	sum := m.Sha256
	if len(sum) == 0 && len(m.WasmBytecode) > 0 {
		h := sha256.Sum256(m.WasmBytecode)
		sum = h[:]
	}
	return oracleModuleSummaryJSON{
		ModuleID:      m.ModuleId,
		Version:       m.Version,
		ABIVersion:    m.AbiVersion,
		SHA256:        hex.EncodeToString(sum),
		SizeBytes:     len(m.WasmBytecode),
		Enabled:       m.Enabled,
		UpdatedHeight: m.UpdatedHeight,
	}
}

func oracleSourceView(s *pb.OracleSource) oracleSourceViewJSON {
	eps := make([]oracleSourceEndpointJSON, 0, len(s.Endpoints))
	for _, ep := range s.Endpoints {
		if ep != nil {
			eps = append(eps, oracleSourceEndpointJSON{RegionTag: ep.RegionTag, URLTemplate: ep.UrlTemplate})
		}
	}
	under := s.UnderlyingUpstreams
	if under == nil {
		under = []string{}
	}
	hosts := s.AllowedHosts
	if hosts == nil {
		hosts = []string{}
	}
	return oracleSourceViewJSON{
		SourceID:            s.SourceId,
		Version:             s.Version,
		CanonicalUpstreamID: s.CanonicalUpstreamId,
		IsAggregator:        s.IsAggregator,
		UnderlyingUpstreams: under,
		ModuleID:            s.ModuleId,
		AllowedHosts:        hosts,
		Endpoints:           eps,
		ParseSpec:           string(s.ParseSpec),
		AllowRelay:          s.AllowRelay,
		Enabled:             s.Enabled,
		UpdatedHeight:       s.UpdatedHeight,
	}
}

                                                                                                
func (hm *HandlerManager) HandleOracleFeeds(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if hm.dbManager == nil {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"feeds":                 []any{},
			"modules":               map[string]oracleModuleSummaryJSON{},
			"v11_activation_height": protocol.V11ActivationHeight(pb.GetDefaultChainID()),
		})
		return
	}
	rows, err := hm.dbManager.ScanByPrefix(keys.KeyOracleFeedPrefix(), 256)
	if err != nil {
		http.Error(w, "scan oracle feeds failed", http.StatusInternalServerError)
		return
	}
	ks := make([]string, 0, len(rows))
	for k := range rows {
		ks = append(ks, k)
	}
	sort.Strings(ks)

	decodedFeeds := make([]*pb.OracleFeed, 0, len(ks))
	seen1 := make(map[string]struct{}, len(ks)*4+1)
	batch1 := make([]string, 0, len(ks)*4+1)
	addBatch1 := func(k string) {
		if _, dup := seen1[k]; !dup {
			seen1[k] = struct{}{}
			batch1 = append(batch1, k)
		}
	}
	metaKey := keys.KeyOracleMeta()
	addBatch1(metaKey)
	for _, k := range ks {
		f := &pb.OracleFeed{}
		if proto.Unmarshal([]byte(rows[k]), f) != nil {
			continue
		}
		decodedFeeds = append(decodedFeeds, f)
		addBatch1(keys.KeyOracleFeedState(f.FeedId))
		for _, sid := range f.SourceIds {
			if sid != "" {
				addBatch1(keys.KeyOracleSource(sid))
			}
		}
	}

	kv1, err := hm.dbManager.GetKVs(batch1)
	if err != nil {
		http.Error(w, "load oracle feeds state failed", http.StatusInternalServerError)
		return
	}

	srcByID := make(map[string]*pb.OracleSource)
	seenMod := make(map[string]struct{})
	modKeys := make([]string, 0, 4)
	for _, f := range decodedFeeds {
		for _, sid := range f.SourceIds {
			if sid == "" {
				continue
			}
			if _, ok := srcByID[sid]; ok {
				continue
			}
			raw := kv1[keys.KeyOracleSource(sid)]
			if len(raw) == 0 {
				continue
			}
			s := &pb.OracleSource{}
			if proto.Unmarshal(raw, s) != nil {
				continue
			}
			srcByID[sid] = s
			if s.ModuleId != "" {
				if _, dup := seenMod[s.ModuleId]; !dup {
					seenMod[s.ModuleId] = struct{}{}
					modKeys = append(modKeys, keys.KeyOracleModule(s.ModuleId))
				}
			}
		}
	}

	modules := make(map[string]oracleModuleSummaryJSON, len(modKeys))
	if len(modKeys) > 0 {
		kv2, err := hm.dbManager.GetKVs(modKeys)
		if err != nil {
			http.Error(w, "load oracle modules failed", http.StatusInternalServerError)
			return
		}
		for _, mk := range modKeys {
			raw := kv2[mk]
			if len(raw) == 0 {
				continue
			}
			var m pb.OracleModule
			if proto.Unmarshal(raw, &m) == nil && m.ModuleId != "" {
				modules[m.ModuleId] = oracleModuleSummary(&m)
			}
		}
	}

	feeds := make([]map[string]any, 0, len(decodedFeeds))
	for _, f := range decodedFeeds {
		sources := make([]oracleSourceViewJSON, 0, len(f.SourceIds))
		for _, sid := range f.SourceIds {
			if s, ok := srcByID[sid]; ok {
				sources = append(sources, oracleSourceView(s))
			}
		}
		entry := map[string]any{
			"feed_id":        f.FeedId,
			"version":        f.Version,
			"asset_class":    f.AssetClass.String(),
			"base_symbol":    f.BaseSymbol,
			"quote_symbol":   f.QuoteSymbol,
			"source_count":   len(f.SourceIds),
			"min_sources":    f.MinSources,
			"enabled":        f.Enabled,
			"updated_height": f.UpdatedHeight,
			"sources":        sources,
		}
		if rawSt := kv1[keys.KeyOracleFeedState(f.FeedId)]; len(rawSt) > 0 {
			var st pb.OracleFeedState
			if proto.Unmarshal(rawSt, &st) == nil {
				entry["price_wad"] = st.PriceWad
				entry["valid"] = st.Valid
				entry["state_updated_height"] = st.UpdatedHeight
				entry["updated_round"] = st.UpdatedRound
				entry["participating_weight"] = st.ParticipatingWeight
				entry["total_active_weight"] = st.TotalActiveWeight
				entry["last_issue"] = st.LastIssue.String()
			}
		}
		feeds = append(feeds, entry)
	}

	var cfg *pb.OracleGlobalConfig
	if raw := kv1[metaKey]; len(raw) > 0 {
		c := &pb.OracleGlobalConfig{}
		if proto.Unmarshal(raw, c) == nil {
			cfg = c
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"feeds":                 feeds,
		"modules":               modules,
		"config":                cfg,
		"v11_activation_height": protocol.V11ActivationHeight(pb.GetDefaultChainID()),
	})
}

                                                       
func (hm *HandlerManager) HandleOracleModule(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	moduleID := strings.TrimSpace(r.URL.Query().Get("module_id"))
	if !oracleconsensus.IsValidIdentifier(moduleID) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid module_id"})
		return
	}
	if hm.dbManager == nil {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "module not found"})
		return
	}
	raw, err := hm.dbManager.Get(keys.KeyOracleModule(moduleID))
	var m pb.OracleModule
	if err != nil || len(raw) == 0 || proto.Unmarshal(raw, &m) != nil {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "module not found"})
		return
	}
	detail := oracleModuleDetailJSON{
		oracleModuleSummaryJSON: oracleModuleSummary(&m),
		WasmBase64:              base64.StdEncoding.EncodeToString(m.WasmBytecode),
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"module": detail})
}

type oracleFeedHistoryPointJSON struct {
	Round     uint64 `json:"round"`
	Height    uint64 `json:"height"`
	PriceWad  string `json:"price_wad"`
	Valid     bool   `json:"valid"`
	LastIssue string `json:"last_issue"`
}

                                                                             
                                                                                                            
func (hm *HandlerManager) HandleOracleFeedHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	feedID := strings.TrimSpace(r.URL.Query().Get("feed_id"))
	if !oracleconsensus.IsValidIdentifier(feedID) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid feed_id"})
		return
	}
	limit := 200
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
			limit = min(n, 500)
		}
	}
	empty := func() {
		_ = json.NewEncoder(w).Encode(map[string]any{"feed_id": feedID, "points": []oracleFeedHistoryPointJSON{}})
	}
	if hm.dbManager == nil {
		empty()
		return
	}
	rawLatest, err := hm.dbManager.Get(keys.KeyOracleFeedState(feedID))
	var latest pb.OracleFeedState
	if err != nil || len(rawLatest) == 0 || proto.Unmarshal(rawLatest, &latest) != nil || (!latest.Valid && latest.UpdatedRound == 0) {
		empty()
		return
	}
	var startRound uint64
	if latest.UpdatedRound >= uint64(limit) {
		startRound = latest.UpdatedRound - uint64(limit) + 1
	}
	count := int(latest.UpdatedRound-startRound) + 1
	keyList := make([]string, count)
	for i := 0; i < count; i++ {
		keyList[i] = keys.KeyOracleRoundHistory(startRound+uint64(i), feedID)
	}
	kvMap, err := hm.dbManager.GetKVs(keyList)
	if err != nil {
		http.Error(w, "load oracle feed history failed", http.StatusInternalServerError)
		return
	}
	points := make([]oracleFeedHistoryPointJSON, 0, count)
	hasLatest := false
	for i, k := range keyList {
		round := startRound + uint64(i)
		raw := kvMap[k]
		if len(raw) == 0 {
			continue
		}
		var st pb.OracleFeedState
		if proto.Unmarshal(raw, &st) != nil || !st.Valid || st.PriceWad == "" || st.UpdatedHeight == 0 {
			continue
		}
		points = append(points, oracleFeedHistoryPointJSON{
			Round:     round,
			Height:    st.UpdatedHeight,
			PriceWad:  st.PriceWad,
			Valid:     st.Valid,
			LastIssue: st.LastIssue.String(),
		})
		if round == latest.UpdatedRound {
			hasLatest = true
		}
	}
	if !hasLatest && latest.Valid && latest.UpdatedHeight > 0 && latest.PriceWad != "" {
		points = append(points, oracleFeedHistoryPointJSON{
			Round:     latest.UpdatedRound,
			Height:    latest.UpdatedHeight,
			PriceWad:  latest.PriceWad,
			Valid:     latest.Valid,
			LastIssue: latest.LastIssue.String(),
		})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"feed_id": feedID, "points": points})
}
