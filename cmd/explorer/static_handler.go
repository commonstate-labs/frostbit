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

func explorerStaticHandler(webDir string) http.Handler {
	files := http.FileServer(http.Dir(webDir))
	indexPath := filepath.Join(webDir, "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			if (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.HasPrefix(r.URL.Path, "/assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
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
