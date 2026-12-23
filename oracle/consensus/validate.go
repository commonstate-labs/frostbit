package consensus

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"

	"dex/assetid"
	"dex/pb"
	"dex/protocol"
)

var wasmMagicHeader = []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}

                                                                                                                       
func IsValidIdentifier(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

                                                                  
func ValidateOracleModule(m *pb.OracleModule) error {
	if m == nil {
		return fmt.Errorf("nil oracle module")
	}
	if !IsValidIdentifier(m.ModuleId) {
		return fmt.Errorf("invalid module_id: %q", m.ModuleId)
	}
	if m.AbiVersion != 1 {
		return fmt.Errorf("unsupported abi_version %d (want 1)", m.AbiVersion)
	}
	if len(m.WasmBytecode) == 0 || len(m.WasmBytecode) > protocol.OracleMaxWasmBytes {
		return fmt.Errorf("wasm_bytecode size %d out of range (1..%d)", len(m.WasmBytecode), protocol.OracleMaxWasmBytes)
	}
	if len(m.WasmBytecode) < len(wasmMagicHeader) || !bytes.Equal(m.WasmBytecode[:8], wasmMagicHeader) {
		return fmt.Errorf("wasm_bytecode missing standard WebAssembly 1.0 header")
	}
	if len(m.Sha256) != 32 {
		return fmt.Errorf("sha256 must be 32 bytes")
	}
	sum := sha256.Sum256(m.WasmBytecode)
	if !bytes.Equal(sum[:], m.Sha256) {
		return fmt.Errorf("wasm_bytecode sha256 mismatch")
	}
	return nil
}

                                                                                                                        
func IsValidPublicHostname(host string) bool {
	if len(host) < 3 || len(host) > 253 {
		return false
	}
	if strings.ContainsAny(host, "*:[]/\\ \t\r\n@?") || host[0] == '.' || host[len(host)-1] == '.' {
		return false
	}
	if host != strings.ToLower(host) {
		return false
	}
	                                        
	for _, banned := range []string{".localhost", ".local", ".internal", ".arpa", ".lan", ".localdomain", ".intranet", ".corp"} {
		if strings.HasSuffix(host, banned) {
			return false
		}
	}
	if host == "localhost" {
		return false
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, lbl := range labels {
		if len(lbl) == 0 || len(lbl) > 63 || lbl[0] == '-' || lbl[len(lbl)-1] == '-' {
			return false
		}
		for i := 0; i < len(lbl); i++ {
			c := lbl[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	                                                                                                         
	tld := labels[len(labels)-1]
	if len(tld) < 2 {
		return false
	}
	for i := 0; i < len(tld); i++ {
		if tld[i] < 'a' || tld[i] > 'z' {
			return false
		}
	}
	return true
}

                                                                                                                                       
func ExtractHTTPSHost(rawURL string) (string, error) {
	if !strings.HasPrefix(rawURL, "https://") {
		return "", fmt.Errorf("endpoint must use https://")
	}
	for i := 0; i < len(rawURL); i++ {
		if rawURL[i] <= 0x20 || rawURL[i] >= 0x7f {
			return "", fmt.Errorf("endpoint contains invalid characters")
		}
	}
	rest := rawURL[len("https://"):]
	authority := rest
	if idx := strings.IndexAny(rest, "/?#"); idx >= 0 {
		authority = rest[:idx]
	}
	if authority == "" || strings.Contains(authority, "@") {
		return "", fmt.Errorf("endpoint authority missing or contains userinfo")
	}
	host := authority
	if colon := strings.LastIndexByte(authority, ':'); colon >= 0 {
		port := authority[colon+1:]
		if port != "443" {
			return "", fmt.Errorf("endpoint only allows default port 443")
		}
		host = authority[:colon]
	}
	host = strings.ToLower(host)
	if !IsValidPublicHostname(host) {
		return "", fmt.Errorf("endpoint host %q is not a valid public hostname", host)
	}
	return host, nil
}

                                                                     
func ValidateOracleSource(s *pb.OracleSource) error {
	if s == nil {
		return fmt.Errorf("nil oracle source")
	}
	if !IsValidIdentifier(s.SourceId) {
		return fmt.Errorf("invalid source_id: %q", s.SourceId)
	}
	if !IsValidIdentifier(s.CanonicalUpstreamId) {
		return fmt.Errorf("invalid canonical_upstream_id: %q", s.CanonicalUpstreamId)
	}
	if !IsValidIdentifier(s.ModuleId) {
		return fmt.Errorf("invalid module_id: %q", s.ModuleId)
	}
	if len(s.ParseSpec) == 0 || len(s.ParseSpec) > protocol.OracleMaxParseSpecBytes {
		return fmt.Errorf("parse_spec size %d out of range (1..%d)", len(s.ParseSpec), protocol.OracleMaxParseSpecBytes)
	}
	if len(s.AllowedHosts) == 0 || len(s.AllowedHosts) > protocol.OracleMaxAllowedHosts {
		return fmt.Errorf("allowed_hosts count %d out of range (1..%d)", len(s.AllowedHosts), protocol.OracleMaxAllowedHosts)
	}
	allowed := make(map[string]struct{}, len(s.AllowedHosts))
	for _, h := range s.AllowedHosts {
		if !IsValidPublicHostname(h) {
			return fmt.Errorf("invalid allowed host: %q", h)
		}
		allowed[h] = struct{}{}
	}
	if len(s.Endpoints) == 0 || len(s.Endpoints) > protocol.OracleMaxEndpointsPerSource {
		return fmt.Errorf("endpoints count %d out of range (1..%d)", len(s.Endpoints), protocol.OracleMaxEndpointsPerSource)
	}
	for _, ep := range s.Endpoints {
		if ep == nil || !IsValidIdentifier(ep.RegionTag) {
			return fmt.Errorf("invalid endpoint region_tag")
		}
		host, err := ExtractHTTPSHost(ep.UrlTemplate)
		if err != nil {
			return fmt.Errorf("invalid endpoint %q: %w", ep.UrlTemplate, err)
		}
		if _, ok := allowed[host]; !ok {
			return fmt.Errorf("endpoint host %q not in allowed_hosts", host)
		}
	}
	if s.IsAggregator {
		if len(s.UnderlyingUpstreams) == 0 {
			return fmt.Errorf("aggregator source %q must declare underlying_upstreams", s.SourceId)
		}
		for _, u := range s.UnderlyingUpstreams {
			if !IsValidIdentifier(u) {
				return fmt.Errorf("invalid underlying_upstream %q", u)
			}
		}
	}
	return nil
}

                                                                       
                                                                                         
                                                                                                   
func CountIndependentUpstreams(sources []*pb.OracleSource) int {
	direct := make(map[string]struct{})
	aggByCanon := make(map[string]*pb.OracleSource)
	for _, s := range sources {
		if s == nil || s.CanonicalUpstreamId == "" {
			continue
		}
		if !s.IsAggregator {
			direct[s.CanonicalUpstreamId] = struct{}{}
		} else if _, exists := aggByCanon[s.CanonicalUpstreamId]; !exists {
			aggByCanon[s.CanonicalUpstreamId] = s
		}
	}
	covered := make(map[string]struct{}, len(direct))
	for id := range direct {
		covered[id] = struct{}{}
	}
	count := len(direct)

	aggKeys := make([]string, 0, len(aggByCanon))
	for k := range aggByCanon {
		aggKeys = append(aggKeys, k)
	}
	sort.Strings(aggKeys)
	for _, k := range aggKeys {
		if _, exists := covered[k]; exists {
			continue
		}
		agg := aggByCanon[k]
		overlaps := false
		for _, u := range agg.UnderlyingUpstreams {
			if _, exists := covered[u]; exists {
				overlaps = true
				break
			}
		}
		if overlaps {
			continue
		}
		count++
		covered[k] = struct{}{}
		for _, u := range agg.UnderlyingUpstreams {
			covered[u] = struct{}{}
		}
	}
	return count
}

                                                                                                                                               
func ValidateOracleFeed(f *pb.OracleFeed, sourceLookup func(id string) (*pb.OracleSource, bool)) error {
	if f == nil {
		return fmt.Errorf("nil oracle feed")
	}
	if !IsValidIdentifier(f.FeedId) {
		return fmt.Errorf("invalid feed_id: %q", f.FeedId)
	}
	if f.BaseSymbol == "" || f.QuoteSymbol == "" {
		return fmt.Errorf("base_symbol and quote_symbol are required")
	}
	if f.MinSources < protocol.OracleMinSources {
		return fmt.Errorf("min_sources %d must be >= %d", f.MinSources, protocol.OracleMinSources)
	}
	if len(f.SourceIds) < int(f.MinSources) || len(f.SourceIds) > protocol.OracleMaxSourcesPerFeed {
		return fmt.Errorf("source_ids count %d out of range (%d..%d)", len(f.SourceIds), f.MinSources, protocol.OracleMaxSourcesPerFeed)
	}
	if f.MaxSourceSpreadBps == 0 || f.MaxSourceSpreadBps > 5000 {
		return fmt.Errorf("invalid max_source_spread_bps: %d", f.MaxSourceSpreadBps)
	}
	if f.MaxValidatorDevBps == 0 || f.MaxValidatorDevBps > 5000 {
		return fmt.Errorf("invalid max_validator_dev_bps: %d", f.MaxValidatorDevBps)
	}
	if f.MaxJumpBps == 0 || f.MaxJumpBps > uint32(BpsDenom) {
		return fmt.Errorf("invalid max_jump_bps: %d", f.MaxJumpBps)
	}
	if f.JumpConfirmRounds == 0 || f.JumpConfirmRounds > 10 {
		return fmt.Errorf("invalid jump_confirm_rounds: %d", f.JumpConfirmRounds)
	}
	if f.MaxSourceAgeSec == 0 || f.MaxStaleBlocks == 0 {
		return fmt.Errorf("max_source_age_sec and max_stale_blocks must be positive")
	}
	seen := make(map[string]struct{}, len(f.SourceIds))
	var resolved []*pb.OracleSource
	for _, sid := range f.SourceIds {
		if !IsValidIdentifier(sid) {
			return fmt.Errorf("invalid source_id reference %q", sid)
		}
		if _, dup := seen[sid]; dup {
			return fmt.Errorf("duplicate source_id %q in feed %q", sid, f.FeedId)
		}
		seen[sid] = struct{}{}
		if sourceLookup != nil {
			src, ok := sourceLookup(sid)
			if !ok || src == nil || !src.Enabled {
				return fmt.Errorf("source %q missing or disabled", sid)
			}
			if err := ValidateOracleSource(src); err != nil {
				return fmt.Errorf("source %q invalid: %w", sid, err)
			}
			resolved = append(resolved, src)
		}
	}
	if sourceLookup != nil {
		indep := CountIndependentUpstreams(resolved)
		if indep < int(f.MinSources) {
			return fmt.Errorf("feed %q has only %d independent upstreams after dedup/aggregator check, want >= %d", f.FeedId, indep, f.MinSources)
		}
	}
	return nil
}

                                                                                
func ValidateOracleSchedule(s *pb.OracleMarketSchedule) error {
	if s == nil {
		return fmt.Errorf("nil oracle market schedule")
	}
	if len(s.OpenWindows) > protocol.OracleMaxWindowsPerSchedule {
		return fmt.Errorf("open_windows count %d exceeds %d", len(s.OpenWindows), protocol.OracleMaxWindowsPerSchedule)
	}
	if len(s.Holidays) > protocol.OracleMaxHolidaysPerSchedule {
		return fmt.Errorf("holidays count %d exceeds %d", len(s.Holidays), protocol.OracleMaxHolidaysPerSchedule)
	}
	for i, h := range s.Holidays {
		if h == nil || h.StartTs <= 0 || h.StartTs >= h.EndTs {
			return fmt.Errorf("invalid holiday[%d]", i)
		}
	}
	if len(s.OpenWindows) > 0 {
		wins := make([]*pb.OracleTradingWindowUTC, len(s.OpenWindows))
		copy(wins, s.OpenWindows)
		sort.Slice(wins, func(i, j int) bool { return wins[i].StartWeekMinute < wins[j].StartWeekMinute })
		for i, w := range wins {
			if w == nil || w.StartWeekMinute >= w.EndWeekMinute || w.EndWeekMinute > minutesPerWeek {
				return fmt.Errorf("invalid open_window[%d]", i)
			}
			if i > 0 && wins[i-1].EndWeekMinute > w.StartWeekMinute {
				return fmt.Errorf("overlapping open_windows")
			}
		}
	}
	if !s.Is_24X7 {
		if len(s.OpenWindows) == 0 {
			return fmt.Errorf("non-24x7 schedule requires at least one open_window")
		}
		if s.ReopenConfirmRounds == 0 {
			return fmt.Errorf("reopen_confirm_rounds must be >= 1")
		}
		if s.ClosedMaxDevBps == 0 || s.ClosedMaxDevBps > 5000 {
			return fmt.Errorf("invalid closed_max_dev_bps: %d", s.ClosedMaxDevBps)
		}
		if s.ClosedMaxStepBps == 0 || s.ClosedMaxStepBps > s.ClosedMaxDevBps {
			return fmt.Errorf("invalid closed_max_step_bps: %d", s.ClosedMaxStepBps)
		}
		if s.ClosedEmaWindow == 0 {
			return fmt.Errorf("closed_ema_window must be >= 1")
		}
		if uint64(s.ClosedTradeWeightBps) > BpsDenom {
			return fmt.Errorf("invalid closed_trade_weight_bps: %d", s.ClosedTradeWeightBps)
		}
		if s.ClosedMaxSpreadBps == 0 || s.ClosedMaxSpreadBps > 5000 {
			return fmt.Errorf("invalid closed_max_spread_bps: %d", s.ClosedMaxSpreadBps)
		}
		if _, ok := ParsePositiveBigInt(s.ClosedImpactNotional); !ok {
			return fmt.Errorf("invalid closed_impact_notional")
		}
		if _, ok := ParsePositiveBigInt(s.ClosedMinDepth); !ok {
			return fmt.Errorf("invalid closed_min_depth")
		}
		if s.ClosedMinTradeNotional != "" {
			if _, ok := ParseNonNegBigInt(s.ClosedMinTradeNotional); !ok {
				return fmt.Errorf("invalid closed_min_trade_notional")
			}
		}
		if s.ClosedMaxLeverage == 0 {
			return fmt.Errorf("closed_max_leverage must be >= 1")
		}
	}
	return nil
}

                                                                              
func ValidateOracleMarket(m *pb.OracleMarket) error {
	if m == nil {
		return fmt.Errorf("nil oracle market")
	}
	if m.QuoteToken != assetid.ETHDAI {
		return fmt.Errorf("quote_token must be ETH.DAI (%s)", assetid.ETHDAI)
	}
	if !protocol.IsValidOracleBaseCode(m.BaseCode) {
		return fmt.Errorf("invalid base_code %q (FB is forbidden)", m.BaseCode)
	}
	wantPair := protocol.OraclePerpPair(m.BaseCode)
	if m.Pair != wantPair {
		return fmt.Errorf("pair %q does not match canonical %q", m.Pair, wantPair)
	}
	if !IsValidIdentifier(m.FeedId) {
		return fmt.Errorf("feed_id is required")
	}
	if m.MaxLeverage == 0 || m.MaxLeverage > 100 {
		return fmt.Errorf("max_leverage %d out of range (1..100)", m.MaxLeverage)
	}
	if m.MmRateBps == 0 || uint64(m.MmRateBps) >= BpsDenom {
		return fmt.Errorf("invalid mm_rate_bps: %d", m.MmRateBps)
	}
	if m.MaxLeverage*uint64(m.MmRateBps) >= BpsDenom {
		return fmt.Errorf("mm_rate_bps %d must be strictly less than initial margin rate for %dx", m.MmRateBps, m.MaxLeverage)
	}
	if m.OiCap != "" {
		if _, ok := ParseNonNegBigInt(m.OiCap); !ok {
			return fmt.Errorf("invalid oi_cap")
		}
	}
	if _, ok := ParseNonNegBigInt(m.InsuranceFloor); !ok {
		return fmt.Errorf("invalid insurance_floor")
	}
	if uint64(m.InsuranceOiBps) > BpsDenom {
		return fmt.Errorf("invalid insurance_oi_bps: %d", m.InsuranceOiBps)
	}
	if m.ContractMultiplierNum != "" {
		if _, ok := ParsePositiveBigInt(m.ContractMultiplierNum); !ok {
			return fmt.Errorf("invalid contract_multiplier_num")
		}
	}
	if m.ContractMultiplierDen != "" {
		if _, ok := ParsePositiveBigInt(m.ContractMultiplierDen); !ok {
			return fmt.Errorf("invalid contract_multiplier_den")
		}
	}
	return ValidateOracleSchedule(m.Schedule)
}
