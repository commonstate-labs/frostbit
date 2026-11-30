package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"dex/config"
)

func TestRequireExplorerServiceTokenRejectsUnsetSecret(t *testing.T) {
	t.Setenv(config.ExplorerServiceTokenEnv, "")
	called := false
	handler := requireExplorerServiceToken(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodPost, "/pause", nil)
	request.Header.Set(config.ExplorerServiceHeader, "explorer")
	request.Header.Set(config.ExplorerServiceTokenHeader, "guessed")
	recorder := httptest.NewRecorder()
	handler(recorder, request)
	if recorder.Code != http.StatusForbidden || called {
		t.Fatalf("status=%d called=%t, want 403/false", recorder.Code, called)
	}
}

func TestRequireExplorerServiceTokenFailsClosed(t *testing.T) {
	t.Setenv(config.ExplorerServiceTokenEnv, "miner-service-secret")
	called := 0
	handler := requireExplorerServiceToken(func(w http.ResponseWriter, _ *http.Request) {
		called++
		w.WriteHeader(http.StatusNoContent)
	})

	tests := []struct {
		name    string
		service string
		token   string
		status  int
	}{
		{name: "missing headers", status: http.StatusForbidden},
		{name: "service name only", service: "explorer", status: http.StatusForbidden},
		{name: "token only", token: "miner-service-secret", status: http.StatusForbidden},
		{name: "wrong token", service: "explorer", token: "wrong", status: http.StatusForbidden},
		{name: "valid", service: "explorer", token: "miner-service-secret", status: http.StatusNoContent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/pause", nil)
			if test.service != "" {
				request.Header.Set(config.ExplorerServiceHeader, test.service)
			}
			if test.token != "" {
				request.Header.Set(config.ExplorerServiceTokenHeader, test.token)
			}
			recorder := httptest.NewRecorder()
			handler(recorder, request)
			if recorder.Code != test.status {
				t.Fatalf("status=%d, want %d; body=%s", recorder.Code, test.status, recorder.Body.String())
			}
		})
	}
	if called != 1 {
		t.Fatalf("protected handler called %d times, want 1", called)
	}
}

func TestExplorerAdmissionWaitAllowsOnlyAuthenticatedOrLocalExplorer(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/tx", nil)
	req.Header.Set(config.ExplorerServiceHeader, "explorer")

	t.Setenv(config.ExplorerServiceTokenEnv, "")
	req.RemoteAddr = "127.0.0.1:12345"
	if !explorerServiceAuthorized(req, true) || explorerServiceAuthorized(req, false) {
		t.Fatal("loopback development exception did not stay scoped to admission wait")
	}
	req.RemoteAddr = "192.0.2.10:12345"
	if explorerServiceAuthorized(req, true) {
		t.Fatal("remote request bypassed missing service token")
	}

	t.Setenv(config.ExplorerServiceTokenEnv, "service-secret")
	req.Header.Set(config.ExplorerServiceTokenHeader, "service-secret")
	if !explorerServiceAuthorized(req, true) {
		t.Fatal("authenticated Explorer service was rejected")
	}
}

func TestMinerSigningRouteIsAbsentWithAllDebugFlags(t *testing.T) {
	t.Setenv(config.ExplorerServiceTokenEnv, "miner-service-secret")
	for _, debug := range []bool{false, true} {
		for _, operator := range []bool{false, true} {
			cfg := config.DefaultConfig()
			cfg.Server.EnableDebugAPI = debug
			hm := &HandlerManager{cfg: cfg}
			hm.SetOperatorControlAPI(operator)
			mux := http.NewServeMux()
			hm.RegisterRoutes(mux)
			for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodOptions} {
				req := httptest.NewRequest(method, "/debug/toggle_miner?op=join", nil)
				req.Header.Set(config.ExplorerServiceHeader, "explorer")
				req.Header.Set(config.ExplorerServiceTokenHeader, "miner-service-secret")
				rr := httptest.NewRecorder()
				mux.ServeHTTP(rr, req)
				if rr.Code != http.StatusNotFound {
					t.Fatalf("debug=%t operator=%t method=%s status=%d, want 404", debug, operator, method, rr.Code)
				}
			}
		}
	}
}
