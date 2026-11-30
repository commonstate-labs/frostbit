package minerrpc

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestGuardRejectsRemoteBrowserAndWrongCredential(t *testing.T) {
	host, token := "127.0.0.1:12345", strings.Repeat("a", 64)
	calls := 0
	h := Guard(host, token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(204) }))
	for _, tc := range []struct {
		name   string
		change func(*http.Request)
	}{
		{"wrong token", func(r *http.Request) { r.Header.Set("Authorization", "Bearer wrong") }},
		{"duplicate token", func(r *http.Request) { r.Header.Add("Authorization", "Bearer "+token) }},
		{"remote", func(r *http.Request) { r.RemoteAddr = "192.0.2.1:1" }},
		{"forged forwarded", func(r *http.Request) { r.RemoteAddr = "192.0.2.1:1"; r.Header.Set("X-Forwarded-For", "127.0.0.1") }},
		{"host", func(r *http.Request) { r.Host = "attacker.test" }},
		{"origin", func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:12345") }},
		{"fetch", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-origin") }},
		{"explorer token", func(r *http.Request) {
			r.Header.Del("Authorization")
			r.Header.Set("X-Explorer-Service", "explorer")
			r.Header.Set("X-Explorer-Service-Token", token)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "http://"+host+"/miner/status", nil)
			r.RemoteAddr = "127.0.0.1:1"
			r.Header.Set("Authorization", "Bearer "+token)
			tc.change(r)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 403 {
				t.Fatalf("status=%d", w.Code)
			}
		})
	}
	if calls != 0 {
		t.Fatal("untrusted request reached handler")
	}
	r := httptest.NewRequest("GET", "http://"+host+"/miner/status", nil)
	r.RemoteAddr = "127.0.0.1:1"
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 204 || calls != 1 {
		t.Fatalf("status=%d calls=%d", w.Code, calls)
	}
}

func TestGuardBoundsConcurrentRequests(t *testing.T) {
	entered, release := make(chan struct{}, 4), make(chan struct{})
	h := Guard("127.0.0.1:12345", "secret", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { entered <- struct{}{}; <-release }))
	call := func() int {
		r := httptest.NewRequest("GET", "http://127.0.0.1:12345/miner/status", nil)
		r.RemoteAddr = "127.0.0.1:1"
		r.Header.Set("Authorization", "Bearer secret")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); call() }()
	}
	for i := 0; i < 4; i++ {
		<-entered
	}
	code := call()
	close(release)
	wg.Wait()
	if code != 429 {
		t.Fatalf("overflow status=%d", code)
	}
}
