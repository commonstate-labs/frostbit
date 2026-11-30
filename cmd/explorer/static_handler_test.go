package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
