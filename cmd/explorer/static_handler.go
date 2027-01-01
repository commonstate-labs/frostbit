package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type statusAwareHeaderWriter struct {
	http.ResponseWriter
	cacheControl string
	wroteHeader  bool
}

func (w *statusAwareHeaderWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.wroteHeader = true
		if code == http.StatusOK && w.cacheControl != "" {
			w.Header().Set("Cache-Control", w.cacheControl)
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusAwareHeaderWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

func (w *statusAwareHeaderWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func staticCacheControl(p string) string {
	switch {
	case strings.HasPrefix(p, "/assets/"):
		return "public, max-age=31536000, immutable"
	case p == "/favicon.svg" || p == "/og-image.png":
		return "public, max-age=86400, s-maxage=86400, stale-while-revalidate=86400"
	case p == "/docs" || strings.HasPrefix(p, "/docs/") ||
		p == "/zh/docs" || strings.HasPrefix(p, "/zh/docs/") ||
		p == "/zh/" || p == "/robots.txt" || p == "/sitemap.xml" ||
		p == "/llms.txt" || p == "/llms-full.txt" || p == "/openapi.json" ||
		strings.HasPrefix(p, "/skills/") || strings.HasPrefix(p, "/.well-known/"):
		return "public, max-age=300, s-maxage=3600, stale-while-revalidate=86400"
	default:
		return ""
	}
}

var (
	exactSPATabs = map[string]struct{}{
		"overview": {}, "trading": {}, "spot": {}, "futures": {}, "withdrawals": {}, "recharges": {}, "witness_miner": {},
		"recent_txs": {}, "tokens": {}, "referral": {}, "activity": {}, "assets": {},
	}
	singleSubSPATabs = map[string]struct{}{
		"miner_status": {}, "campaigns": {}, "docs_center": {}, "protocol": {},
	}
	detailSPARoutes = map[string]struct{}{
		"tx": {}, "block": {}, "address": {}, "recharge": {}, "withdraw": {},
		"migration": {}, "withdraw-part": {}, "holders": {}, "asset": {},
	}
)

func isExplorerSPARoute(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") ||
		strings.Contains(p, "//") || strings.Contains(p, `\`) || strings.ContainsRune(p, 0) {
		return false
	}
	first, rest, hasSlash := strings.Cut(p[1:], "/")
	if first == "" || first == "." || first == ".." {
		return false
	}
	if !hasSlash {
		if _, ok := exactSPATabs[first]; ok {
			return true
		}
		if _, ok := singleSubSPATabs[first]; ok {
			return true
		}
		return first == "bridge" || first == "dkg" || first == "search"
	}
	segs := strings.Split(rest, "/")
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	if _, ok := singleSubSPATabs[first]; ok {
		return len(segs) == 1
	}
	if _, ok := detailSPARoutes[first]; ok {
		return len(segs) == 1
	}
	switch first {
	case "bridge":
		return (len(segs) == 1 && segs[0] == "deposit") || (len(segs) == 2 && (segs[0] == "recharge" || segs[0] == "withdraw"))
	case "dkg":
		return len(segs) == 2
	case "search":
		return len(segs) == 2 && segs[0] == "tx"
	default:
		return false
	}
}

func explorerStaticHandler(webDir string) http.Handler {
	files := http.FileServer(http.Dir(webDir))
	indexPath := filepath.Join(webDir, "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" && !isExplorerSPARoute(r.URL.Path) {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				if strings.HasSuffix(strings.ToLower(r.URL.Path), ".md") {
					w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
				}
				if cc := staticCacheControl(r.URL.Path); cc != "" {
					files.ServeHTTP(&statusAwareHeaderWriter{ResponseWriter: w, cacheControl: cc}, r)
					return
				}
			}
			files.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		index, err := os.ReadFile(indexPath)
		if err != nil {
			switch {
			case errors.Is(err, fs.ErrNotExist):
				http.NotFound(w, r)
			case errors.Is(err, fs.ErrPermission):
				http.Error(w, "forbidden", http.StatusForbidden)
			default:
				http.Error(w, "could not read Explorer index", http.StatusInternalServerError)
			}
			return
		}
		                                                                     
		                                                                        
		w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(index)))
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
	})
}
