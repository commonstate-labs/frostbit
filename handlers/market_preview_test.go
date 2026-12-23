package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"dex/config"
	"dex/queryevents"
)

func TestMarketPreviewAdmission(t *testing.T) {
	const token = "test-market-preview-service-token"
	const body = `[{"pair":"BTC_USDT"}]`
	t.Setenv(config.ExplorerServiceTokenEnv, token)
	hm := &HandlerManager{cfg: config.DefaultConfig()}
	hm.marketPreviewBusy.Store(true)
	mux := http.NewServeMux()
	hm.RegisterRoutes(mux)
	for _, tc := range []struct {
		method, token, body string
		status              int
	}{
		{"POST", "", body, 403},
		{"POST", "wrong", body, 403},
		{"GET", token, "", 405},
		{"POST", token, "[]", 400},
		{"POST", token, `[{"pair":"BTC_USDT"},{"pair":"BTC_USDT"}]`, 400},
		{"POST", token, `[{"pair":"BTC_USDT","owner":"not-supported"}]`, 400},
		{"POST", token, body + body, 400},
		{"POST", token, strings.Repeat(" ", 8192) + body, 400},
		{"POST", token, body, 503},
	} {
		r := httptest.NewRequest(tc.method, "/tx/market-preview", strings.NewReader(tc.body))
		r.Header.Set(config.ExplorerServiceHeader, "explorer")
		r.Header.Set(config.ExplorerServiceTokenHeader, tc.token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.status || (tc.status != 403 && w.Header().Get("Cache-Control") != "no-store") {
			t.Fatalf("status %d want %d, body %s", w.Code, tc.status, w.Body.String())
		}
	}
}

func TestMarketPreviewBusyFallbackAndRace(t *testing.T) {
	const token = "test-market-preview-fallback-token"
	const body = `[{"pair":"BTC_USDT"}]`
	t.Setenv(config.ExplorerServiceTokenEnv, token)
	markets := []queryevents.PreviewMarket{{Pair: "BTC_USDT"}}
	hm := &HandlerManager{cfg: config.DefaultConfig()}
	hm.marketPreviewBusy.Store(true)
	now := time.Now()
	hm.marketPreviewCache = cachedMarketPreview{
		markets: markets, height: 10, parent: "p10", revision: 1,
		data: []byte(`{"base_height":10,"base_hash":"p10","pool_seq":1}`),
		builtAt: now, expires: now.Add(3 * time.Second),
	}
	mux := http.NewServeMux()
	hm.RegisterRoutes(mux)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest("POST", "/tx/market-preview", strings.NewReader(body))
			r.Header.Set(config.ExplorerServiceHeader, "explorer")
			r.Header.Set(config.ExplorerServiceTokenHeader, token)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != 200 || !strings.Contains(w.Body.String(), `"base_height":10`) {
				t.Errorf("busy fallback failed: code=%d body=%s", w.Code, w.Body.String())
			}
		}()
	}
	wg.Wait()
	hm.marketPreviewCacheMu.Lock()
	hm.marketPreviewCache.builtAt = now.Add(-3 * time.Second)
	hm.marketPreviewCacheMu.Unlock()
	r := httptest.NewRequest("POST", "/tx/market-preview", strings.NewReader(body))
	r.Header.Set(config.ExplorerServiceHeader, "explorer")
	r.Header.Set(config.ExplorerServiceTokenHeader, token)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 503 {
		t.Fatalf("stale fallback should return 503, got %d body=%s", w.Code, w.Body.String())
	}
}
