package main

import (
	"net/http"
	"net/url"
	"strings"
)

const explorerCORSMethods = "GET, POST, OPTIONS"

                                                                              
                                                                             
                                                                            
                                                   
func (s *server) withPublicCORS(guard *ResourceGuard, next http.Handler) http.Handler {
	allowedOrigins := make(map[string]struct{}, len(s.corsOrigins))
	for _, origin := range s.corsOrigins {
		allowedOrigins[origin] = struct{}{}
	}
	allowed := func(r *http.Request, origin string) bool {
		if s.walletDeployment != nil && isWalletRPCNamespace(r.URL.Path) {
			return s.walletDeployment.acceptsRPCRequest(r)
		}
		if s.walletDeployment != nil && origin == s.walletDeployment.PublicOrigin && r.Host == s.walletDeployment.publicHost {
			return true
		}
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
			return false
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return false
		}
		if len(allowedOrigins) > 0 {
			_, ok := allowedOrigins[origin]
			return ok
		}
		return s.isOriginAllowed(r)
	}
	guarded := guard.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rpc := s.walletDeployment != nil && isWalletRPCNamespace(r.URL.Path)
		if r.Method == http.MethodOptions && (r.Header.Get("Origin") != "" || rpc) {
			writeExplorerCORSPreflight(w, r, rpc)
			return
		}
		next.ServeHTTP(w, r)
	}))
	denied := guard.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "CORS origin not allowed", http.StatusForbidden)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		addExplorerCORSVary(w.Header(), "Origin")
		if d := s.walletDeployment; d != nil {
			if (isWalletRPCNamespace(r.URL.Path) && !d.acceptsRPCRequest(r)) || (strings.HasPrefix(r.URL.Path, "/api/wallet/") && !d.acceptsRequest(r)) {
				denied.ServeHTTP(w, r)
				return
			}
		}
		origin := r.Header.Get("Origin")
		if origin != "" {
			if !allowed(r, origin) {
				denied.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}
		guarded.ServeHTTP(w, r)
	})
}

                                                                         
                                                                             
func writeExplorerCORSPreflight(w http.ResponseWriter, r *http.Request, walletRPC bool) {
	addExplorerCORSVary(w.Header(), "Access-Control-Request-Method", "Access-Control-Request-Headers")
	if walletRPC {
		addExplorerCORSVary(w.Header(), "Access-Control-Request-Private-Network")
	}
	method := r.Header.Get("Access-Control-Request-Method")
	if method != "" && method != http.MethodGet && method != http.MethodPost && method != http.MethodOptions {
		http.Error(w, "CORS method not allowed", http.StatusForbidden)
		return
	}
	for _, header := range strings.Split(r.Header.Get("Access-Control-Request-Headers"), ",") {
		header = strings.TrimSpace(header)
		if header != "" && !strings.EqualFold(header, "Content-Type") {
			http.Error(w, "CORS header not allowed", http.StatusForbidden)
			return
		}
	}
	w.Header().Set("Access-Control-Allow-Methods", explorerCORSMethods)
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	if walletRPC && r.Header.Get("Access-Control-Request-Private-Network") == "true" {
		w.Header().Set("Access-Control-Allow-Private-Network", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}

func addExplorerCORSVary(header http.Header, names ...string) {
	for _, name := range names {
		found := false
		for _, value := range header.Values("Vary") {
			for _, existing := range strings.Split(value, ",") {
				if existing = strings.TrimSpace(existing); existing == "*" || strings.EqualFold(existing, name) {
					found = true
					break
				}
			}
		}
		if !found {
			header.Add("Vary", name)
		}
	}
}
