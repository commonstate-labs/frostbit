package minerrpc

import (
	"crypto/subtle"
	"net"
	"net/http"
	"strings"
)

                                                                           
                                                                           
func Guard(host, token string, next http.Handler) http.Handler {
	slots := make(chan struct{}, 4)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		remote, _, err := net.SplitHostPort(r.RemoteAddr)
		ip := net.ParseIP(remote)
		if err != nil || ip == nil || !ip.IsLoopback() || r.Host != host {
			http.Error(w, "local miner RPC only", http.StatusForbidden)
			return
		}
		for key := range r.Header {
			if strings.EqualFold(key, "Origin") || strings.HasPrefix(strings.ToLower(key), "sec-fetch-") {
				http.Error(w, "browser access is disabled", http.StatusForbidden)
				return
			}
		}
		got := r.Header.Values("Authorization")
		want := "Bearer " + token
		if len(got) != 1 || token == "" || subtle.ConstantTimeCompare([]byte(got[0]), []byte(want)) != 1 {
			http.Error(w, "local miner RPC authentication required", http.StatusForbidden)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "local miner RPC busy", http.StatusTooManyRequests)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		next.ServeHTTP(w, r)
	})
}
