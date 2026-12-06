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
