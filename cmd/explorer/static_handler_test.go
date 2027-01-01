package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExplorerStaticIndexRevalidation(t *testing.T) {
	dir := t.TempDir()
	handler := explorerStaticHandler(dir)
	indexPath := filepath.Join(dir, "index.html")
	stamp := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	writeIndex := func(body string) {
		t.Helper()
		if err := os.WriteFile(indexPath, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(indexPath, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	request := func(method, target, etag, modified string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, nil)
		if etag != "" {
			r.Header.Set("If-None-Match", etag)
		}
		if modified != "" {
			r.Header.Set("If-Modified-Since", modified)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec
	}
	check := func(t *testing.T, rec *httptest.ResponseRecorder, status int, etag, body string) {
		t.Helper()
		if rec.Code != status || rec.Body.String() != body || rec.Header().Get("ETag") != etag ||
			rec.Header().Get("Cache-Control") != "no-cache" || rec.Header().Get("Last-Modified") != "" {
			t.Fatalf("got %d, headers %v, body %q; want %d, ETag %s, body %q", rec.Code, rec.Header(), rec.Body, status, etag, body)
		}
	}

	const oldIndex = `<script src="/assets/v1.js"></script>`
	const newIndex = `<script src="/assets/v2.js"></script>`
	oldTag := fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(oldIndex)))
	newTag := fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(newIndex)))
	lastModified := stamp.Format(http.TimeFormat)
	writeIndex(oldIndex)
	for _, path := range []string{"/", "/?refresh=1", "/index.html", "/index.html?refresh=1"} {
		t.Run(path, func(t *testing.T) {
			check(t, request("GET", path, "", ""), 200, oldTag, oldIndex)
			head := request("HEAD", path, "", "")
			check(t, head, 200, oldTag, "")
			if head.Header().Get("Content-Length") != fmt.Sprint(len(oldIndex)) {
				t.Fatalf("HEAD Content-Length = %q", head.Header().Get("Content-Length"))
			}
			check(t, request("GET", path, oldTag, ""), 304, oldTag, "")
			check(t, request("HEAD", path, oldTag, lastModified), 304, oldTag, "")
		})
	}
	                                                                      
	                                                                            
	writeIndex(newIndex)
	check(t, request("GET", "/", "", lastModified), 200, newTag, newIndex)
	check(t, request("GET", "/index.html", oldTag, lastModified), 200, newTag, newIndex)
	check(t, request("GET", "/", newTag, lastModified), 304, newTag, "")
}

func TestExplorerStaticHandlerScope(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bundle.js"), []byte("const value = 1"), 0644); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/fixture", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusAccepted) })
	mux.Handle("/", explorerStaticHandler(dir))
	for _, tc := range []struct {
		method, path string
		status       int
		cache        string
	}{
		{"GET", "/bundle.js", 200, ""},
		{"GET", "/missing.js", 404, ""},
		{"GET", "/another/index.html", 301, ""},                                                  
		{"GET", "/api/fixture", 202, ""},
		{"GET", "/", 404, "no-cache"},
		{"GET", "/index.html", 404, "no-cache"},
		{"POST", "/index.html", 405, "no-cache"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
			if rec.Code != tc.status || rec.Header().Get("Cache-Control") != tc.cache || rec.Header().Get("ETag") != "" {
				t.Fatalf("unexpected response %d, headers %v", rec.Code, rec.Header())
			}
			if tc.status == 405 && rec.Header().Get("Allow") != "GET, HEAD" {
				t.Fatalf("Allow = %q", rec.Header().Get("Allow"))
			}
		})
	}
}

func TestExplorerStaticSEORoutes(t *testing.T) {
	dir := t.TempDir()
	pngStub := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'}
	files := map[string][]byte{
		"robots.txt":   []byte("User-agent: *\nAllow: /\n"),
		"sitemap.xml":  []byte("<?xml version=\"1.0\" encoding=\"UTF-8\"?><urlset/>"),
		"og-image.png": pngStub,
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	h := explorerStaticHandler(dir)
	for _, tc := range []struct{ path, wantCT string }{
		{"/robots.txt", "text/plain"},
		{"/sitemap.xml", "xml"},
		{"/og-image.png", "image/png"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), tc.wantCT) || strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Fatalf("%s: status=%d headers=%v", tc.path, rec.Code, rec.Header())
		}
	}
}

func TestExplorerStaticDocsSEORoutes(t *testing.T) {
	dir := t.TempDir()
	pages := map[string]string{
		"docs/index.html":                "<!doctype html><h1>Docs</h1>",
		"docs/wallet-setup/index.html":   "<!doctype html><h1>Wallet Setup</h1>",
		"zh/index.html":                  `<!doctype html><meta name="robots" content="noindex, follow">`,
		"zh/docs/index.html":             "<!doctype html><h1>文档中心</h1>",
		"zh/docs/wallet-setup/index.html": "<!doctype html><h1>钱包与连接</h1>",
	}
	for rel, body := range pages {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	h := explorerStaticHandler(dir)
	for _, tc := range []struct {
		path       string
		wantStatus int
		wantBody   string
		wantLoc    string
	}{
		{"/docs/", 200, "<h1>Docs</h1>", ""},
		{"/docs/wallet-setup/", 200, "<h1>Wallet Setup</h1>", ""},
		{"/zh/docs/", 200, "<h1>文档中心</h1>", ""},
		{"/zh/docs/wallet-setup/", 200, "<h1>钱包与连接</h1>", ""},
		{"/zh/", 200, "noindex, follow", ""},
		{"/docs", 301, "", "docs/"},
		{"/docs/wallet-setup", 301, "", "wallet-setup/"},
		{"/docs/not-found/", 404, "", ""},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.wantStatus {
			t.Fatalf("%s: status=%d, want %d (headers=%v)", tc.path, rec.Code, tc.wantStatus, rec.Header())
		}
		if tc.wantBody != "" && !strings.Contains(rec.Body.String(), tc.wantBody) {
			t.Fatalf("%s: body=%q does not contain %q", tc.path, rec.Body.String(), tc.wantBody)
		}
		if tc.wantLoc != "" && rec.Header().Get("Location") != tc.wantLoc {
			t.Fatalf("%s: Location=%q, want %q", tc.path, rec.Header().Get("Location"), tc.wantLoc)
		}
		if strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Fatalf("%s: unexpected immutable Cache-Control: %v", tc.path, rec.Header())
		}
	}
}

func TestExplorerStaticTieredCacheControl(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"index.html":                      "<!doctype html><title>FrostBit</title>",
		"assets/app.abc123.js":            "console.log('ok')",
		"docs/index.html":                 "<!doctype html><h1>Docs</h1>",
		"docs/wallet-setup/index.html":    "<!doctype html><h1>Wallet Setup</h1>",
		"zh/index.html":                   "<!doctype html><h1>ZH</h1>",
		"zh/docs/index.html":              "<!doctype html><h1>文档</h1>",
		"zh/docs/wallet-setup/index.html": "<!doctype html><h1>钱包</h1>",
		"robots.txt":                        "User-agent: *\nAllow: /\n",
		"sitemap.xml":                       `<?xml version="1.0" encoding="UTF-8"?><urlset/>`,
		"llms.txt":                          "# FrostBit\n",
		"llms-full.txt":                     "# FrostBit Full\n",
		"openapi.json":                      `{"openapi":"3.1.0"}`,
		"skills/frostbit-agent-trading/SKILL.md": "---\nname: frostbit-agent-trading\n---\n",
		".well-known/security.txt":          "Contact: https://github.com/commonstate-labs/frostbit/blob/main/SECURITY.md\n",
		".well-known/skills/index.json":     `{"version":1,"skills":[]}`,
		"favicon.svg":                     `<svg xmlns="http://www.w3.org/2000/svg"/>`,
		"og-image.png":                    "\x89PNG\r\n\x1a\n",
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	const (
		docsCC  = "public, max-age=300, s-maxage=3600, stale-while-revalidate=86400"
		mediaCC = "public, max-age=86400, s-maxage=86400, stale-while-revalidate=86400"
		assetCC = "public, max-age=31536000, immutable"
	)

	h := explorerStaticHandler(dir)
	cases := []struct {
		path       string
		wantStatus int
		wantCC     string
	}{
		{"/", http.StatusOK, "no-cache"},
		{"/index.html", http.StatusOK, "no-cache"},
		{"/assets/app.abc123.js", http.StatusOK, assetCC},
		{"/assets/missing.js", http.StatusNotFound, ""},
		{"/docs/", http.StatusOK, docsCC},
		{"/docs/wallet-setup/", http.StatusOK, docsCC},
		{"/zh/", http.StatusOK, docsCC},
		{"/zh/docs/", http.StatusOK, docsCC},
		{"/zh/docs/wallet-setup/", http.StatusOK, docsCC},
		{"/robots.txt", http.StatusOK, docsCC},
		{"/sitemap.xml", http.StatusOK, docsCC},
		{"/llms.txt", http.StatusOK, docsCC},
		{"/llms-full.txt", http.StatusOK, docsCC},
		{"/openapi.json", http.StatusOK, docsCC},
		{"/skills/frostbit-agent-trading/SKILL.md", http.StatusOK, docsCC},
		{"/skills/missing/SKILL.md", http.StatusNotFound, ""},
		{"/.well-known/security.txt", http.StatusOK, docsCC},
		{"/.well-known/skills/index.json", http.StatusOK, docsCC},
		{"/favicon.svg", http.StatusOK, mediaCC},
		{"/og-image.png", http.StatusOK, mediaCC},
		{"/docs", http.StatusMovedPermanently, ""},
		{"/docs/wallet-setup", http.StatusMovedPermanently, ""},
		{"/docs/not-found/", http.StatusNotFound, ""},
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for _, tc := range cases {
			t.Run(method+" "+tc.path, func(t *testing.T) {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest(method, tc.path, nil))
				gotCC := rec.Header().Get("Cache-Control")
				if rec.Code != tc.wantStatus || gotCC != tc.wantCC {
					t.Fatalf("%s %s: status=%d Cache-Control=%q, want status=%d Cache-Control=%q",
						method, tc.path, rec.Code, gotCC, tc.wantStatus, tc.wantCC)
				}
				if tc.wantCC != assetCC && strings.Contains(gotCC, "immutable") {
					t.Fatalf("%s %s must not contain immutable: %q", method, tc.path, gotCC)
				}
				if strings.HasSuffix(tc.path, ".md") && tc.wantStatus == http.StatusOK &&
					!strings.HasPrefix(rec.Header().Get("Content-Type"), "text/markdown") {
					t.Fatalf("%s %s Content-Type = %q, want text/markdown", method, tc.path, rec.Header().Get("Content-Type"))
				}
			})
		}
	}
}

func TestExplorerStaticSPARouteAllowlist(t *testing.T) {
	dir := t.TempDir()
	const indexBody = `<!doctype html><title>FrostBit</title>`
	files := map[string]string{
		"index.html":                   indexBody,
		"assets/app.abc123.js":         "console.log('ok')",
		"docs/index.html":              "<!doctype html><h1>Docs</h1>",
		"zh/docs/index.html":           "<!doctype html><h1>文档</h1>",
		"robots.txt":                   "User-agent: *\nAllow: /\n",
		"docs/wallet-setup/index.html": "<!doctype html><h1>Wallet</h1>",
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	wantTag := fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(indexBody)))
	mux := http.NewServeMux()
	mux.HandleFunc("/api/fixture", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusAccepted) })
	mux.Handle("/", explorerStaticHandler(dir))

	spaPaths := []string{
		"/overview", "/miner_status", "/miner_status/0xabc?tx_id=0xdef",
		"/search", "/search/tx/0xabc",
		"/trading", "/spot", "/futures", "/campaigns", "/campaigns/genesis",
		"/withdrawals", "/recharges", "/dkg", "/dkg/btc/1",
		"/witness_miner", "/bridge", "/bridge/deposit", "/bridge/recharge/ETH.USDT", "/bridge/withdraw/BTC",
		"/recent_txs", "/tokens", "/referral", "/activity",
		"/docs_center", "/docs_center/wallet-setup",
		"/assets", "/protocol", "/protocol/oracle", "/protocol/governance",
		"/tx/0x" + strings.Repeat("a", 64), "/tx/bad",
		"/block/42", "/address/0xabc", "/recharge/req-1", "/withdraw/w-1",
		"/migration/m-1", "/withdraw-part/job-1", "/holders/ETH.DAI", "/asset/ETH.DAI",
	}
	for _, p := range spaPaths {
		t.Run("GET "+p, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
			if rec.Code != http.StatusOK || rec.Body.String() != indexBody ||
				rec.Header().Get("Cache-Control") != "no-cache" || rec.Header().Get("ETag") != wantTag {
				t.Fatalf("%s: got %d headers=%v body=%q", p, rec.Code, rec.Header(), rec.Body.String())
			}
		})
	}

	                                        
	postRec := httptest.NewRecorder()
	mux.ServeHTTP(postRec, httptest.NewRequest(http.MethodPost, "/assets", nil))
	if postRec.Code != http.StatusMethodNotAllowed || postRec.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST /assets: got %d headers=%v", postRec.Code, postRec.Header())
	}

	                                                                
	for _, tc := range []struct {
		path string
		code int
	}{
		{"/assets/", http.StatusOK},
		{"/assets/missing.js", http.StatusNotFound},
		{"/api/unknown", http.StatusNotFound},
		{"/docs", http.StatusMovedPermanently},
		{"/docs/not-found/", http.StatusNotFound},
		{"/zh/docs/", http.StatusOK},
		{"/tx", http.StatusNotFound},
		{"/tx/a/b", http.StatusNotFound},
		{"/trading/extra", http.StatusNotFound},
		{"/trading/", http.StatusNotFound},
		{"/bridge/invalid/ETH.USDT", http.StatusNotFound},
		{"/bridge/deposit/extra", http.StatusNotFound},
		{"/bridge/recharge", http.StatusNotFound},
		{"/dkg/btc", http.StatusNotFound},
		{"/dkg/btc/1/extra", http.StatusNotFound},
		{"/search/other/1", http.StatusNotFound},
		{"/docs_center/a/b", http.StatusNotFound},
		{"/tx/..", http.StatusTemporaryRedirect},
		{"//trading", http.StatusTemporaryRedirect},
	} {
		t.Run("NEG "+tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if rec.Code != tc.code || rec.Body.String() == indexBody {
				t.Fatalf("%s: got %d body=%q; want code=%d and non-index body", tc.path, rec.Code, rec.Body.String(), tc.code)
			}
		})
	}
}
