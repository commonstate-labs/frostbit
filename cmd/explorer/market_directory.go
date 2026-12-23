package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"dex/assetid"
	"dex/pb"
)

func isOracleBaseCode(s string) bool {
	if len(s) == 0 || len(s) > 16 || assetid.Valid(s) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

func oracleBaseToken(code string) tradingPairToken {
	dec := uint32(8)
	return tradingPairToken{
		Address: code,
		Type:    "oracle",
		Metadata: &pb.TokenMetadata{
			Version:  1,
			Name:     code,
			Symbol:   code,
			Decimals: &dec,
		},
	}
}

const (
	spotDirectoryNodePage     = 512
	spotSearchPageMax         = 100
	spotDirectoryMaxBytes     = int64(192 << 20)
	spotDirectoryTTL          = 2 * time.Minute
	spotDirectoryBuildTimeout = 8 * time.Second
	spotDirectoryWait         = 750 * time.Millisecond
	spotDirectoryMaxPages     = 4096
	spotNodeCursorMaxBytes    = 12 << 10
)

var errMarketDirectoryBudget = errors.New("use paginated market directory")

                                                                              
                                                                          
type marketPostings [2][]uint32                                            

type spotMarketDirectory struct {
	pairs     []tradingPairInfo
	terms     map[string]*marketPostings
	assets    map[string]*marketSearchAsset
	bytes     int64
	matchOnly *string                                                                   
}

type marketSearchAsset struct {
	token   tradingPairToken
	listed  bool
	terms   []string
	symbols []string
}

func isTronSearchAddress(s string) bool {
	if len(s) != 34 || s[0] != 'T' {
		return false
	}
	const base58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	return strings.Trim(s, base58) == ""
}

func marketContractKey(chain, address string) string {
	if !strings.EqualFold(chain, "trx") && !isTronSearchAddress(address) {
		address = strings.ToLower(address)
	}
	return "contract:" + strings.ToLower(chain) + ":" + address
}

func textSearch(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

func searchQueryKey(query string) string {
	query = strings.TrimSpace(query)
	if query == "" {
		return ""
	}
	address := query
	if len(address) >= 3 && strings.EqualFold(address[:3], "id:") {
		address = strings.TrimSpace(address[3:])
	}
	if id := strings.ToLower(address); assetid.Valid(id) {
		return "id:" + id
	}

	chain, contract, qualified := strings.Cut(query, ":")
	if !qualified {
		chain, contract = "", query
	}
	if isTronSearchAddress(contract) || len(contract) == 42 && strings.HasPrefix(strings.ToLower(contract), "0x") {
		return marketContractKey(chain, contract)
	}
	                                                                        
	for _, sep := range []string{"/", "_"} {
		left, right, ok := strings.Cut(query, sep)
		if !ok {
			continue
		}
		left, right = textSearch(left), textSearch(right)
		if assetid.Valid(left) && assetid.Valid(right) {
			return pairTerm("ids:", left, right)
		}
		if sep == "/" {
			return pairTerm("pair:", left, right)
		}
	}
	return "text:" + textSearch(query)
}

                                                                            
func pairTerm(namespace, left, right string) string {
	if right < left {
		left, right = right, left
	}
	return namespace + left + "/" + right
}

func newMarketSearchAsset(token tradingPairToken, listed spotListedAsset) *marketSearchAsset {
	a := &marketSearchAsset{token: token, listed: listed.AssetID != ""}
	terms := map[string]bool{"id:" + token.Address: true}
	addText := func(raw string) {
		s := textSearch(raw)
		if s == "" {
			return
		}
		                                                                  
		                                                                    
		for offset := range s {
			if offset > 0 {
				terms["text:"+s[:offset]] = true
			}
		}
		terms["text:"+s] = true
	}
	symbols := make(map[string]bool)
	addSymbol := func(raw string) {
		if symbol := textSearch(raw); symbol != "" {
			symbols[symbol] = true
			addText(symbol)
		}
	}
	if listed.AssetID != "" {
		addSymbol(listed.Label)
		if _, symbol, ok := strings.Cut(listed.Label, "."); ok {
			addSymbol(symbol)
		}
		addText(listed.Source)
	}
	addText(token.NativeChain)
	if token.NativeContract != "" {
		terms[marketContractKey(token.NativeChain, token.NativeContract)] = true
		terms[marketContractKey("", token.NativeContract)] = true
	}
	if m := token.Metadata; m != nil {
		addSymbol(m.Symbol)
		if token.NativeChain != "" && m.Symbol != "" {
			addSymbol(token.NativeChain + "." + m.Symbol)
		}
		addText(m.Name)
		for _, word := range strings.FieldsFunc(m.Name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			addText(word)
		}
	}
	for term := range terms {
		a.terms = append(a.terms, term)
	}
	for symbol := range symbols {
		a.symbols = append(a.symbols, symbol)
	}
	return a
}

func (d *spotMarketDirectory) add(pair tradingPairInfo, tokens *tradingTokenDirectory, listed map[string]spotListedAsset) error {
	if (!assetid.Valid(pair.BaseToken) && !isOracleBaseCode(pair.BaseToken)) || !assetid.Valid(pair.QuoteToken) || pair.BaseToken == pair.QuoteToken ||
		pair.Pair != pair.BaseToken+"_"+pair.QuoteToken {
		return fmt.Errorf("invalid registered market identity %q", pair.Pair)
	}
	if n := len(d.pairs); n != 0 && d.pairs[n-1].Pair >= pair.Pair {
		return fmt.Errorf("spot market directory is not strictly ordered")
	}
	asset := func(id string) *marketSearchAsset {
		if a, ok := d.assets[id]; ok {
			return a
		}
		t := tokens.tokenForMarket(id)
		l := listed[id]
		if isOracleBaseCode(id) {
			if t.Type == "unknown" {
				t = oracleBaseToken(id)
			}
			if l.AssetID == "" {
				dec := uint32(8)
				l = spotListedAsset{AssetID: id, Label: id, Source: "Oracle", Decimals: &dec}
			}
		}
		a := newMarketSearchAsset(t, l)
		d.assets[id] = a
		d.bytes += int64(400 + len(id) + len(t.NativeChain) + len(t.NativeContract))
		if m := t.Metadata; m != nil {
			d.bytes += int64(256 + len(m.Name) + len(m.Symbol) + len(m.Description) + len(m.IconUri) + len(m.IconSha256))
		}
		for _, values := range [][]string{a.terms, a.symbols} {
			for _, v := range values {
				d.bytes += int64(32 + len(v))
			}
		}
		return a
	}
	base, quote := asset(pair.BaseToken), asset(pair.QuoteToken)
	row := uint32(len(d.pairs))
	                                                                          
	pair.BaseToken, pair.QuoteToken = base.token.Address, quote.token.Address
	d.pairs = append(d.pairs, pair)
	d.bytes += int64(192 + len(pair.Pair))
	                                                                         
	                                                        
	appendTerm := func(term string, tier int) {
		if d.matchOnly != nil && *d.matchOnly != term {
			return
		}
		p, ok := d.terms[term]
		if !ok {
			p = &marketPostings{}
			d.terms[term] = p
			d.bytes += int64(128 + len(term))
		}
		for _, indices := range p {
			if n := len(indices); n > 0 && indices[n-1] == row {
				return
			}
		}
		p[tier] = append(p[tier], row)
		d.bytes += 8                                        
	}
	tier := 1
	if base.listed && quote.listed {
		tier = 0
	}
	appendTerm("", tier)
	appendTerm(pairTerm("ids:", base.token.Address, quote.token.Address), tier)
	for _, b := range base.symbols {
		for _, q := range quote.symbols {
			appendTerm(pairTerm("pair:", b, q), tier)
		}
	}
	for _, a := range []*marketSearchAsset{base, quote} {
		if a.listed {
			for _, term := range a.terms {
				appendTerm(term, 0)
			}
		}
	}
	for _, a := range []*marketSearchAsset{base, quote} {
		if !a.listed {
			for _, term := range a.terms {
				appendTerm(term, 1)
			}
		}
	}
	if d.bytes > spotDirectoryMaxBytes {
		return errMarketDirectoryBudget
	}
	return nil
}

type spotSearchResult struct {
	Pairs      []tradingPairInfo  `json:"pairs"`
	Tokens     []tradingPairToken `json:"tokens"`
	NextCursor string             `json:"next_cursor,omitempty"`
}

type marketDirectorySource struct {
	node     string
	iconNode string
	kind     string                                       
}

func (source marketDirectorySource) publicIconNode() string {
	if source.iconNode != "" {
		return source.iconNode
	}
	return source.node
}

func (source marketDirectorySource) cacheKey() string {
	                                                                   
	if source.kind == "spot" {
		return source.node
	}
	return source.kind + "\x00" + source.node
}

func (source marketDirectorySource) pagePrefix(queryKey string) string {
	hash := sha256.Sum256([]byte(source.cacheKey() + "\x00" + queryKey))
	return base64.RawURLEncoding.EncodeToString(hash[:12]) + ":"
}

                                                                                               
func (d *spotMarketDirectory) page(source marketDirectorySource, key, cursor string, limit int) (spotSearchResult, error) {
	result := spotSearchResult{Pairs: []tradingPairInfo{}, Tokens: []tradingPairToken{}}
	prefix := source.pagePrefix(key)
	pos, stream, err := decodeMarketSearchCursor(prefix, cursor)
	if err != nil || stream {
		return result, errors.New("invalid indexed market search cursor")
	}
	startTier, after := pos.tier, pos.after
	p := d.terms[key]
	if p == nil {
		return result, nil
	}
	seen := make(map[string]bool)
	lastTier := startTier
	for tier := startTier; tier < len(p); tier++ {
		rows := p[tier]
		offset := 0
		if tier == startTier && after != "" {
			offset = sort.Search(len(rows), func(i int) bool { return d.pairs[rows[i]].Pair > after })
		}
		for _, row := range rows[offset:] {
			if len(result.Pairs) == limit {
				result.NextCursor = fmt.Sprintf("%s%d:%s", prefix, lastTier, result.Pairs[limit-1].Pair)
				return result, nil
			}
			pair := d.pairs[row]
			lastTier = tier
			result.Pairs = append(result.Pairs, pair)
			for _, id := range []string{pair.BaseToken, pair.QuoteToken} {
				if !seen[id] {
					result.Tokens = append(result.Tokens, tokenWithIconURL(source.publicIconNode(), d.assets[id].token))
					seen[id] = true
				}
			}
		}
	}
	return result, nil
}

func (s *server) getMarketDirectory(ctx context.Context, source marketDirectorySource) (*spotMarketDirectory, error) {
	cacheKey := source.cacheKey()
	if until, ok := s.spotMarketScanUntil.Load(cacheKey); ok && time.Now().Before(until.(time.Time)) {
		return nil, errMarketDirectoryBudget
	}
	s.spotMarketDirectoryCacheOnce.Do(func() {
		s.spotMarketDirectoryCache = newBoundedTTLCache[*spotMarketDirectory](max(2, 2*len(s.defaultNodes)), spotDirectoryMaxBytes, 1)
	})
	return s.spotMarketDirectoryCache.GetOrLoad(ctx, cacheKey, spotDirectoryTTL, func(ctx context.Context) (*spotMarketDirectory, int64, error) {
		job, cancel := context.WithTimeout(context.WithoutCancel(ctx), spotDirectoryBuildTimeout)
		defer cancel()
		d, err := s.buildMarketDirectory(job, source, spotDirectoryMaxBytes, spotDirectoryMaxPages)
		if errors.Is(err, errMarketDirectoryBudget) || errors.Is(job.Err(), context.DeadlineExceeded) {
			                                                                        
			                                                                   
			s.spotMarketScanUntil.Store(cacheKey, time.Now().Add(6*time.Hour))
			return nil, 0, errMarketDirectoryBudget
		}
		if err != nil {
			return nil, 0, err
		}
		return d, maxInt64(1, d.bytes), nil
	})
}

func (s *server) directoryWhitelist() map[string]spotListedAsset {
	listed := make(map[string]spotListedAsset)
	for _, a := range s.spotAssetWhitelist() {
		listed[a.AssetID] = a
	}
	return listed
}

func (s *server) buildMarketDirectory(ctx context.Context, source marketDirectorySource, maxBytes int64, maxPages int) (*spotMarketDirectory, error) {
	d := &spotMarketDirectory{terms: make(map[string]*marketPostings), assets: make(map[string]*marketSearchAsset)}
	listed := s.directoryWhitelist()
	cursor := ""
	if source.kind != "future" {
		for range maxPages {
			page, err := s.fetchMarketPage(ctx, source, cursor)
			if err != nil {
				return nil, err
			}
			tokens, err := s.marketPageTokens(ctx, source.node, page)
			if err != nil {
				return nil, err
			}
			for _, pair := range page.Markets {
				if err := d.add(pair, tokens, listed); err != nil {
					return nil, err
				}
			}
			if d.bytes > maxBytes {
				return nil, errMarketDirectoryBudget
			}
			if page.NextCursor == "" {
				return d, nil
			}
			cursor = page.NextCursor
		}
		return nil, errMarketDirectoryBudget
	}
	var allMarkets []tradingPairInfo
	mergedTokens := newTradingTokenDirectory()
	var sharedTokenDir *tradingTokenDirectory
	var rawBytes int64
	for range maxPages {
		page, err := s.fetchMarketPage(ctx, source, cursor)
		if err != nil {
			return nil, err
		}
		tokens, err := s.marketPageTokens(ctx, source.node, page)
		if err != nil {
			return nil, err
		}
		if page.Tokens == nil {
			sharedTokenDir = tokens
		} else {
			for addr, tok := range tokens.byAddress {
				if _, exists := mergedTokens.byAddress[addr]; !exists {
					if err := mergedTokens.add(tok); err != nil {
						return nil, err
					}
				}
			}
		}
		allMarkets = append(allMarkets, page.Markets...)
		rawBytes += int64(len(page.Markets)) * 192
		if rawBytes > maxBytes {
			return nil, errMarketDirectoryBudget
		}
		if page.NextCursor == "" {
			if sharedTokenDir != nil {
				for addr, tok := range sharedTokenDir.byAddress {
					if _, exists := mergedTokens.byAddress[addr]; !exists {
						_ = mergedTokens.add(tok)
					}
				}
			}
			allMarkets, mergedTokens = s.mergeOracleDirectoryMarkets(ctx, source.node, allMarkets, mergedTokens)
			sort.Slice(allMarkets, func(i, j int) bool { return allMarkets[i].Pair < allMarkets[j].Pair })
			for i, pair := range allMarkets {
				if i > 0 && allMarkets[i-1].Pair == pair.Pair {
					continue
				}
				if err := d.add(pair, mergedTokens, listed); err != nil {
					return nil, err
				}
				if d.bytes > maxBytes {
					return nil, errMarketDirectoryBudget
				}
			}
			return d, nil
		}
		cursor = page.NextCursor
	}
	return nil, errMarketDirectoryBudget
}

func (s *server) mergeOracleDirectoryMarkets(ctx context.Context, node string, markets []tradingPairInfo, tokens *tradingTokenDirectory) ([]tradingPairInfo, *tradingTokenDirectory) {
	om := s.fetchOracleMarketsForDirectory(ctx, node)
	if len(om) == 0 {
		return markets, tokens
	}
	seen := make(map[string]bool, len(markets))
	for _, row := range markets {
		seen[row.Pair] = true
	}
	quoteIDs := make(map[string]bool)
	for _, m := range om {
		if m.Pair == "" || seen[m.Pair] || strings.Contains(strings.ToUpper(m.Status), "DELISTED") {
			continue
		}
		if (!isOracleBaseCode(m.BaseCode) && !assetid.Valid(m.BaseCode)) || !assetid.Valid(m.QuoteToken) || m.Pair != m.BaseCode+"_"+m.QuoteToken {
			continue
		}
		markets = append(markets, tradingPairInfo{Pair: m.Pair, BaseToken: m.BaseCode, QuoteToken: m.QuoteToken})
		seen[m.Pair] = true
		quoteIDs[m.QuoteToken] = true
		if tokens != nil && isOracleBaseCode(m.BaseCode) {
			if _, exists := tokens.byAddress[m.BaseCode]; !exists {
				_ = tokens.add(oracleBaseToken(m.BaseCode))
			}
		}
	}
	if tokens != nil && len(quoteIDs) > 0 {
		var missing []string
		for qid := range quoteIDs {
			if _, exists := tokens.byAddress[qid]; !exists {
				missing = append(missing, qid)
			}
		}
		if len(missing) > 0 {
			if dir, derr := s.spotDepthTokens(ctx, node, missing); derr == nil && dir != nil {
				for _, qid := range missing {
					if tok, ok := dir.byAddress[qid]; ok {
						if _, exists := tokens.byAddress[qid]; !exists {
							_ = tokens.add(tok)
						}
					}
				}
			}
		}
	}
	return markets, tokens
}

func (s *server) marketPageTokens(ctx context.Context, node string, page spotDirectoryResponse) (*tradingTokenDirectory, error) {
	if page.Tokens == nil {                                                
		return s.getTradingTokenDirectory(ctx, node)
	}
	ids := make(map[string]bool, 2*len(page.Markets))
	for _, p := range page.Markets {
		ids[p.BaseToken] = true
		ids[p.QuoteToken] = true
	}
	tokens := newTradingTokenDirectory()
	for _, t := range page.Tokens {
		if !ids[t.Address] {
			return nil, fmt.Errorf("unexpected page asset %q", t.Address)
		}
		if err := tokens.add(t); err != nil {
			return nil, err
		}
	}
	return tokens, nil
}

type spotDirectoryResponse struct {
	Tokens     []tradingPairToken `json:"tokens"`
	Markets    []tradingPairInfo  `json:"markets"`
	PairKeys   []string           `json:"pairs"`
	NextCursor string             `json:"next_cursor"`
	Error      string             `json:"error,omitempty"`
}

func (s *server) fetchMarketPage(ctx context.Context, source marketDirectorySource, cursor string) (spotDirectoryResponse, error) {
	page := spotDirectoryResponse{}
	params := url.Values{"limit": {strconv.Itoa(spotDirectoryNodePage)}, "include_tokens": {"1"}}
	if cursor != "" {
		params.Set("cursor", cursor)
	}
	endpoint := url.URL{Scheme: "https", Host: source.node, Path: "/" + source.kind + "/markets", RawQuery: params.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return page, err
	}
	resp, err := s.nodeDo(req)
	if err != nil {
		return page, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return page, &tradingTokenDirectoryUpstreamError{status: resp.StatusCode, msg: fmt.Sprintf("%s market directory returned HTTP %d", source.kind, resp.StatusCode)}
	}
	body, err := readResponseBody(resp)
	if err != nil {
		return page, err
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return page, err
	}
	if page.Error != "" || page.Markets == nil && page.PairKeys == nil {
		return page, fmt.Errorf("invalid market directory response: %q", page.Error)
	}
	if len(page.NextCursor) > spotNodeCursorMaxBytes || page.NextCursor != "" && page.NextCursor == cursor {
		return page, fmt.Errorf("invalid market page continuation")
	}
	                                                                          
	                                                                           
	if page.PairKeys != nil {
		if cursor != "" || page.NextCursor != "" || max(len(page.PairKeys), len(page.Markets)) > 4096 {
			return page, fmt.Errorf("invalid legacy market directory")
		}
		seen := make(map[string]bool, len(page.Markets))
		for _, row := range page.Markets {
			seen[row.Pair] = true
		}
		for _, pair := range page.PairKeys {
			if seen[pair] {
				continue
			}
			base, quote, _ := strings.Cut(pair, "_")
			page.Markets = append(page.Markets, tradingPairInfo{Pair: pair, BaseToken: base, QuoteToken: quote})
			seen[pair] = true
		}
		if len(page.Markets) > 4096 {
			return page, errors.New("legacy market directory exceeds its declared limit")
		}
		sort.Slice(page.Markets, func(i, j int) bool { return page.Markets[i].Pair < page.Markets[j].Pair })
	} else if len(page.Markets) > spotDirectoryNodePage {
		return page, fmt.Errorf("market page exceeds requested limit")
	}
	return page, nil
}

type oracleDirectoryMarket struct {
	Pair       string `json:"pair"`
	BaseCode   string `json:"base_code"`
	QuoteToken string `json:"quote_token"`
	Status     string `json:"status"`
}

func (s *server) fetchOracleMarketsForDirectory(ctx context.Context, node string) []oracleDirectoryMarket {
	endpoint := url.URL{Scheme: "https", Host: node, Path: "/oracle/markets"}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil
	}
	resp, err := s.nodeDo(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	body, err := readResponseBody(resp)
	if err != nil {
		return nil
	}
	var payload struct {
		Markets []oracleDirectoryMarket `json:"markets"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return nil
	}
	return payload.Markets
}

func (s *server) handleSpotMarketSearch(w http.ResponseWriter, r *http.Request) {
	s.handleMarketSearch(w, r, "spot")
}

func (s *server) handleFutureMarketSearch(w http.ResponseWriter, r *http.Request) {
	s.handleMarketSearch(w, r, "future")
}

func (s *server) handleMarketSearch(w http.ResponseWriter, r *http.Request, kind string) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "GET required", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	rawNode := q.Get("node")
	node := s.pickNode(rawNode)
	if node == "" {
		writeJSONStatus(w, 400, map[string]string{"error": "node is required"})
		return
	}
	query, cursor := q.Get("q"), q.Get("cursor")
	if len(query) > 256 || len(cursor) > 18<<10 {
		writeJSONStatus(w, 400, map[string]string{"error": "market query or cursor is too long"})
		return
	}
	limit := 30
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > spotSearchPageMax {
			writeJSONStatus(w, 400, map[string]string{"error": "invalid market search limit"})
			return
		}
		limit = n
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()
	source := marketDirectorySource{node: node, iconNode: tokenIconNodeParam(rawNode, node), kind: kind}
	key := searchQueryKey(query)
	prefix := source.pagePrefix(key)
	position, stream, err := decodeMarketSearchCursor(prefix, cursor)
	if err != nil {
		writeJSONStatus(w, 400, map[string]string{"error": err.Error()})
		return
	}
	var page spotSearchResult
	if !stream {
		wait, cancelWait := context.WithTimeout(ctx, min(spotDirectoryWait, s.timeout/3))
		var d *spotMarketDirectory
		d, err = s.getMarketDirectory(wait, source)
		cancelWait()
		switch {
		case err == nil:
			page, err = d.page(source, key, cursor, limit)
		case errors.Is(err, errMarketDirectoryBudget), errors.Is(err, errExplorerCacheBusy), errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil:
			stream = true
		}
	}
	if stream {
		page, err = s.scanMarketResults(ctx, source, key, position, limit)
	}
	if err != nil {
		writeJSONStatus(w, tradingTokenDirectoryStatus(err), map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, page)
}
