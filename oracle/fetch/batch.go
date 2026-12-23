package fetch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"dex/pb"
)

const (
	                                                                                                        
	MaxBatchResponseBodyBytes int64 = 4 << 20
	                                                                   
	DefaultBatchCacheTTL = 3 * time.Second
	                                                                
	DefaultMaxCooldown = 30 * time.Minute
)

var cooldownLadder = []time.Duration{
	30 * time.Second,
	2 * time.Minute,
	10 * time.Minute,
	30 * time.Minute,
}

type cooldownEntry struct {
	until   time.Time
	strikes int
}

type hostCooldown struct {
	mu      sync.Mutex
	entries map[string]cooldownEntry
	now     func() time.Time
}

func newHostCooldown(now func() time.Time) *hostCooldown {
	if now == nil {
		now = time.Now
	}
	return &hostCooldown{entries: make(map[string]cooldownEntry), now: now}
}

func (hc *hostCooldown) check(host string) (time.Duration, bool) {
	if hc == nil || host == "" {
		return 0, false
	}
	hc.mu.Lock()
	defer hc.mu.Unlock()
	e, ok := hc.entries[strings.ToLower(host)]
	if !ok {
		return 0, false
	}
	rem := e.until.Sub(hc.now())
	if rem <= 0 {
		return 0, false
	}
	return rem, true
}

func (hc *hostCooldown) recordSuccess(host string) {
	if hc == nil || host == "" {
		return
	}
	hc.mu.Lock()
	delete(hc.entries, strings.ToLower(host))
	hc.mu.Unlock()
}

func (hc *hostCooldown) recordRateLimit(host, retryAfter string) time.Duration {
	if hc == nil || host == "" {
		return 0
	}
	key := strings.ToLower(host)
	now := hc.now()
	hc.mu.Lock()
	defer hc.mu.Unlock()
	e := hc.entries[key]
	dur := cooldownLadder[min(e.strikes, len(cooldownLadder)-1)]
	if ra := parseRetryAfter(retryAfter, now); ra > 0 {
		dur = min(ra, DefaultMaxCooldown)
	}
	e.strikes++
	e.until = now.Add(dur)
	hc.entries[key] = e
	return dur
}

func parseRetryAfter(raw string, now time.Time) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(raw); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}

                                                                                                                     
func IsFallbackSource(src *pb.OracleSource) bool {
	return src != nil && strings.EqualFold(src.CanonicalUpstreamId, "yahoo")
}

                                                                                   
type batchTarget struct {
	family string
	item   string                                                   
	host   string
	url    string
}

func classifyBatchTarget(src *pb.OracleSource) (batchTarget, bool) {
	if src == nil || len(src.Endpoints) == 0 {
		return batchTarget{}, false
	}
	for _, ep := range src.Endpoints {
		u, err := url.Parse(ep.UrlTemplate)
		if err != nil {
			continue
		}
		host := strings.ToLower(u.Hostname())
		q := u.Query()
		switch {
		case host == "data-api.binance.vision" && u.Path == "/api/v3/ticker/price" && q.Get("symbol") != "":
			return batchTarget{family: "binance", item: q.Get("symbol"), host: host, url: ep.UrlTemplate}, true
		case host == "www.okx.com" && u.Path == "/api/v5/market/ticker" && q.Get("instId") != "":
			return batchTarget{family: "okx", item: q.Get("instId"), host: host, url: ep.UrlTemplate}, true
		case host == "api.kucoin.com" && u.Path == "/api/v1/market/orderbook/level1" && q.Get("symbol") != "":
			return batchTarget{family: "kucoin", item: q.Get("symbol"), host: host, url: ep.UrlTemplate}, true
		case host == "api.gateio.ws" && u.Path == "/api/v4/spot/tickers" && q.Get("currency_pair") != "":
			return batchTarget{family: "gate", item: q.Get("currency_pair"), host: host, url: ep.UrlTemplate}, true
		case host == "api.bitget.com" && u.Path == "/api/v2/spot/market/tickers" && q.Get("symbol") != "":
			return batchTarget{family: "bitget", item: q.Get("symbol"), host: host, url: ep.UrlTemplate}, true
		case host == "api.mexc.com" && u.Path == "/api/v3/ticker/price" && q.Get("symbol") != "":
			return batchTarget{family: "mexc", item: q.Get("symbol"), host: host, url: ep.UrlTemplate}, true
		case host == "api.huobi.pro" && u.Path == "/market/detail/merged" && q.Get("symbol") != "":
			return batchTarget{family: "htx", item: strings.ToLower(q.Get("symbol")), host: host, url: ep.UrlTemplate}, true
		case host == "quote.cnbc.com" && u.Path == "/quote-html-webservice/restQuote/symbolType/symbol" && q.Get("symbols") != "":
			return batchTarget{family: "cnbc", item: strings.ToUpper(q.Get("symbols")), host: host, url: ep.UrlTemplate}, true
		case host == "quotes-gw.webullfintech.com" && u.Path == "/api/bgw/quote/realtime" && q.Get("ids") != "":
			return batchTarget{family: "webull", item: q.Get("ids"), host: host, url: ep.UrlTemplate}, true
		case host == "api.robinhood.com" && u.Path == "/quotes/" && q.Get("symbols") != "":
			return batchTarget{family: "robinhood", item: strings.ToUpper(q.Get("symbols")), host: host, url: ep.UrlTemplate}, true
		case host == "query1.finance.yahoo.com" && strings.HasPrefix(u.Path, "/v8/finance/chart/"):
			if sym := strings.ToUpper(strings.TrimPrefix(u.Path, "/v8/finance/chart/")); sym != "" {
				return batchTarget{family: "yahoo", item: sym, host: host, url: ep.UrlTemplate}, true
			}
		}
	}
	return batchTarget{}, false
}

type batchCacheEntry struct {
	items     map[string][]byte
	fetchedAt time.Time
}

type batchFlight struct {
	done  chan struct{}
	items map[string][]byte
	err   error
}

type batchCoordinator struct {
	mu       sync.Mutex
	ttl      time.Duration
	jitter   time.Duration
	now      func() time.Time
	members  map[string][]string                                        
	cache    map[string]batchCacheEntry                                 
	inflight map[string]*batchFlight
}

func newBatchCoordinator(ttl, jitter time.Duration, now func() time.Time) *batchCoordinator {
	if ttl <= 0 {
		ttl = DefaultBatchCacheTTL
	}
	if now == nil {
		now = time.Now
	}
	return &batchCoordinator{
		ttl:      ttl,
		jitter:   jitter,
		now:      now,
		members:  make(map[string][]string),
		cache:    make(map[string]batchCacheEntry),
		inflight: make(map[string]*batchFlight),
	}
}

                                                                                                             
func (f *Fetcher) SetBatchSources(sources map[string]*pb.OracleSource) {
	if f == nil || f.batch == nil {
		return
	}
	grouped := make(map[string]map[string]struct{})
	for _, src := range sources {
		if src == nil || !src.Enabled {
			continue
		}
		bt, ok := classifyBatchTarget(src)
		if !ok {
			continue
		}
		if grouped[bt.family] == nil {
			grouped[bt.family] = make(map[string]struct{})
		}
		grouped[bt.family][bt.item] = struct{}{}
	}
	members := make(map[string][]string, len(grouped))
	for fam, set := range grouped {
		list := make([]string, 0, len(set))
		for item := range set {
			list = append(list, item)
		}
		sort.Strings(list)
		members[fam] = list
	}
	f.batch.mu.Lock()
	f.batch.members = members
	f.batch.mu.Unlock()
}

func (f *Fetcher) fetchBatchItem(ctx context.Context, bt batchTarget) (*FetchResult, bool, error) {
	if f == nil || f.batch == nil {
		return nil, false, nil
	}
	bc := f.batch
	bc.mu.Lock()
	if ce, ok := bc.cache[bt.family]; ok && bc.now().Sub(ce.fetchedAt) < bc.ttl {
		raw, hit := ce.items[bt.item]
		bc.mu.Unlock()
		if hit {
			return &FetchResult{RawBody: raw, EndpointURL: bt.url}, true, nil
		}
		                                                                                 
		return nil, true, fmt.Errorf("batch %s missing item %q", bt.family, bt.item)
	}
	if fl, ok := bc.inflight[bt.family]; ok {
		bc.mu.Unlock()
		select {
		case <-fl.done:
			if fl.err != nil {
				return nil, true, fl.err
			}
			if raw, hit := fl.items[bt.item]; hit {
				return &FetchResult{RawBody: raw, EndpointURL: bt.url}, true, nil
			}
			return nil, true, fmt.Errorf("batch %s missing item %q", bt.family, bt.item)
		case <-ctx.Done():
			return nil, true, ctx.Err()
		}
	}
	items := append([]string(nil), bc.members[bt.family]...)
	if len(items) == 0 {
		items = []string{bt.item}
	} else {
		found := false
		for _, it := range items {
			if it == bt.item {
				found = true
				break
			}
		}
		if !found {
			items = append(items, bt.item)
			sort.Strings(items)
		}
	}
	fl := &batchFlight{done: make(chan struct{})}
	bc.inflight[bt.family] = fl
	bc.mu.Unlock()

	                                                                                       
	if bc.jitter > 0 {
		delay := time.Duration(rand.Int63n(int64(bc.jitter)))
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			bc.finishFlight(bt.family, fl, nil, ctx.Err())
			return nil, true, ctx.Err()
		}
	}

	parsed, err := f.executeBatchRequest(ctx, bt.family, bt.host, items)
	bc.finishFlight(bt.family, fl, parsed, err)
	if err != nil {
		return nil, true, err
	}
	raw, hit := parsed[bt.item]
	if !hit {
		return nil, true, fmt.Errorf("batch %s missing item %q", bt.family, bt.item)
	}
	return &FetchResult{RawBody: raw, EndpointURL: bt.url}, true, nil
}

func (bc *batchCoordinator) finishFlight(family string, fl *batchFlight, items map[string][]byte, err error) {
	fl.items = items
	fl.err = err
	bc.mu.Lock()
	delete(bc.inflight, family)
	if err == nil && items != nil {
		bc.cache[family] = batchCacheEntry{items: items, fetchedAt: bc.now()}
	}
	bc.mu.Unlock()
	close(fl.done)
}

func (f *Fetcher) executeBatchRequest(ctx context.Context, family, host string, items []string) (map[string][]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, f.batchTimeout())
	defer cancel()
	allowed := map[string]struct{}{host: {}}
	method := http.MethodGet
	var reqURL string
	var body []byte
	var contentType string

	switch family {
	case "binance":
		encoded, _ := json.Marshal(items)
		reqURL = "https://data-api.binance.vision/api/v3/ticker/price?symbols=" + url.QueryEscape(string(encoded))
	case "okx":
		reqURL = "https://www.okx.com/api/v5/market/tickers?instType=SPOT"
	case "kucoin":
		reqURL = "https://api.kucoin.com/api/v1/market/allTickers"
	case "gate":
		reqURL = "https://api.gateio.ws/api/v4/spot/tickers"
	case "bitget":
		reqURL = "https://api.bitget.com/api/v2/spot/market/tickers"
	case "mexc":
		reqURL = "https://api.mexc.com/api/v3/ticker/price"
	case "htx":
		reqURL = "https://api.huobi.pro/market/tickers"
	case "cnbc":
		reqURL = "https://quote.cnbc.com/quote-html-webservice/restQuote/symbolType/symbol?symbols=" +
			url.QueryEscape(strings.Join(items, "|")) + "&noform=1&output=json"
	case "webull":
		reqURL = "https://quotes-gw.webullfintech.com/api/bgw/quote/realtime?ids=" +
			url.QueryEscape(strings.Join(items, ",")) + "&includeSecu=1"
	case "robinhood":
		reqURL = "https://api.robinhood.com/quotes/?symbols=" + url.QueryEscape(strings.Join(items, ","))
	case "yahoo":
		reqURL = "https://query1.finance.yahoo.com/v8/finance/spark?symbols=" + url.QueryEscape(strings.Join(items, ",")) + "&range=5m&interval=1m"
	default:
		return nil, fmt.Errorf("unsupported batch family %q", family)
	}

	raw, err := f.doRequest(reqCtx, method, reqURL, body, contentType, allowed, MaxBatchResponseBodyBytes)
	if err != nil {
		return nil, err
	}
	return splitBatchResponse(family, raw)
}

func (f *Fetcher) batchTimeout() time.Duration {
	if f.cfg.Timeout > 0 {
		return max(f.cfg.Timeout*2, 5*time.Second)
	}
	return 6 * time.Second
}

                                                                                                                       
func splitBatchResponse(family string, raw []byte) (map[string][]byte, error) {
	out := make(map[string][]byte)
	switch family {
	case "binance", "mexc":
		var rows []json.RawMessage
		if err := json.Unmarshal(raw, &rows); err != nil {
			return nil, fmt.Errorf("decode %s batch: %w", family, err)
		}
		for _, row := range rows {
			var meta struct {
				Symbol string `json:"symbol"`
			}
			if json.Unmarshal(row, &meta) == nil && meta.Symbol != "" {
				out[meta.Symbol] = row
			}
		}
	case "okx":
		var resp struct {
			Data []json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return nil, fmt.Errorf("decode okx batch: %w", err)
		}
		for _, row := range resp.Data {
			var meta struct {
				InstID string `json:"instId"`
			}
			if json.Unmarshal(row, &meta) == nil && meta.InstID != "" {
				out[meta.InstID] = wrapRaw(`{"code":"0","data":[`, row, `]}`)
			}
		}
	case "kucoin":
		var resp struct {
			Data struct {
				Time   int64 `json:"time"`
				Ticker []struct {
					Symbol string `json:"symbol"`
					Last   string `json:"last"`
				} `json:"ticker"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return nil, fmt.Errorf("decode kucoin batch: %w", err)
		}
		for _, tk := range resp.Data.Ticker {
			if tk.Symbol == "" || tk.Last == "" {
				continue
			}
			b, _ := json.Marshal(map[string]any{
				"code": "200000",
				"data": map[string]any{"time": resp.Data.Time, "price": tk.Last},
			})
			out[tk.Symbol] = b
		}
	case "gate":
		var rows []json.RawMessage
		if err := json.Unmarshal(raw, &rows); err != nil {
			return nil, fmt.Errorf("decode gate batch: %w", err)
		}
		for _, row := range rows {
			var meta struct {
				CurrencyPair string `json:"currency_pair"`
			}
			if json.Unmarshal(row, &meta) == nil && meta.CurrencyPair != "" {
				out[meta.CurrencyPair] = wrapRaw(`[`, row, `]`)
			}
		}
	case "bitget":
		var resp struct {
			RequestTime int64             `json:"requestTime"`
			Data        []json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return nil, fmt.Errorf("decode bitget batch: %w", err)
		}
		prefix := `{"code":"00000","requestTime":` + strconv.FormatInt(resp.RequestTime, 10) + `,"data":[`
		for _, row := range resp.Data {
			var meta struct {
				Symbol string `json:"symbol"`
			}
			if json.Unmarshal(row, &meta) == nil && meta.Symbol != "" {
				out[meta.Symbol] = wrapRaw(prefix, row, `]}`)
			}
		}
	case "htx":
		var resp struct {
			Ts   int64 `json:"ts"`
			Data []struct {
				Symbol string          `json:"symbol"`
				Close  json.RawMessage `json:"close"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return nil, fmt.Errorf("decode htx batch: %w", err)
		}
		prefix := `{"ts":` + strconv.FormatInt(resp.Ts, 10) + `,"tick":{"close":`
		for _, row := range resp.Data {
			if row.Symbol == "" || len(row.Close) == 0 {
				continue
			}
			out[strings.ToLower(row.Symbol)] = wrapRaw(prefix, row.Close, `}}`)
		}
	case "cnbc":
		var resp struct {
			FormattedQuoteResult struct {
				FormattedQuote []json.RawMessage `json:"FormattedQuote"`
			} `json:"FormattedQuoteResult"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return nil, fmt.Errorf("decode cnbc batch: %w", err)
		}
		for _, row := range resp.FormattedQuoteResult.FormattedQuote {
			var meta struct {
				Symbol string `json:"symbol"`
			}
			if json.Unmarshal(row, &meta) == nil && meta.Symbol != "" {
				out[strings.ToUpper(meta.Symbol)] = wrapRaw(`{"FormattedQuoteResult":{"FormattedQuote":[`, row, `]}}`)
			}
		}
	case "webull":
		var rows []json.RawMessage
		if err := json.Unmarshal(raw, &rows); err != nil {
			return nil, fmt.Errorf("decode webull batch: %w", err)
		}
		for _, row := range rows {
			var meta struct {
				TickerID json.Number `json:"tickerId"`
			}
			if json.Unmarshal(row, &meta) == nil && meta.TickerID.String() != "" {
				out[meta.TickerID.String()] = wrapRaw(`[`, row, `]`)
			}
		}
	case "robinhood":
		var resp struct {
			Results []json.RawMessage `json:"results"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return nil, fmt.Errorf("decode robinhood batch: %w", err)
		}
		for _, row := range resp.Results {
			if len(row) == 0 || bytes.Equal(bytes.TrimSpace(row), []byte("null")) {
				continue
			}
			var meta struct {
				Symbol string `json:"symbol"`
			}
			if json.Unmarshal(row, &meta) == nil && meta.Symbol != "" {
				out[strings.ToUpper(meta.Symbol)] = wrapRaw(`{"results":[`, row, `]}`)
			}
		}
	case "yahoo":
		var resp map[string]struct {
			Symbol    string            `json:"symbol"`
			Timestamp []int64           `json:"timestamp"`
			Close     []json.RawMessage `json:"close"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return nil, fmt.Errorf("decode yahoo batch: %w", err)
		}
		for sym, item := range resp {
			var lastPrice json.RawMessage
			var lastTs int64
			for i := len(item.Close) - 1; i >= 0; i-- {
				if c := bytes.TrimSpace(item.Close[i]); len(c) > 0 && !bytes.Equal(c, []byte("null")) {
					lastPrice = c
					if i < len(item.Timestamp) {
						lastTs = item.Timestamp[i]
					}
					break
				}
			}
			if len(lastPrice) == 0 {
				continue
			}
			key := strings.ToUpper(sym)
			if item.Symbol != "" {
				key = strings.ToUpper(item.Symbol)
			}
			var buf bytes.Buffer
			buf.WriteString(`{"chart":{"result":[{"meta":{"regularMarketPrice":`)
			buf.Write(lastPrice)
			if lastTs > 0 {
				buf.WriteString(`,"regularMarketTime":`)
				buf.WriteString(strconv.FormatInt(lastTs, 10))
			}
			buf.WriteString(`}}]}}`)
			out[key] = buf.Bytes()
		}
	default:
		return nil, fmt.Errorf("unsupported batch family %q", family)
	}
	return out, nil
}

func wrapRaw(prefix string, mid []byte, suffix string) []byte {
	b := make([]byte, 0, len(prefix)+len(mid)+len(suffix))
	b = append(b, prefix...)
	b = append(b, mid...)
	b = append(b, suffix...)
	return b
}
