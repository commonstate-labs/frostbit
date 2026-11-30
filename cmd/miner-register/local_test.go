package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"dex/minerlifecycle"
	"dex/minerrpc"
)

func TestLocalConfigDefaultsAndExplicitIdentityBinding(t *testing.T) {
	km := lifecycleTestKey(t, "71")
	f := newLifecycleFixture(t, km)
	m, err := minerrpc.Load(f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	m.Keystore = filepath.Join(m.StateDir, "encrypted-key.json")                                          
	if err := minerrpc.Write(f.configPath, m); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEX_MINER_CONFIG", f.configPath)
	o, err := parseLifecycleOptions([]string{"status"}, io.Discard)
	if err != nil || o.address != km.GetAddress() || o.chainID != 50120 || o.stateFile != filepath.Join(m.StateDir, "exit.json") {
		t.Fatalf("defaults failed: %v", err)
	}
	loads := 0
	r := testLifecycleRunner(km, &loads)
	result, code, _ := runLifecycleJSON(t, r, []string{"status", "--json"})
	if code != 0 || result.Status == nil || loads != 0 {
		t.Fatalf("keyless status failed: code=%d loads=%d err=%s", code, loads, result.Error)
	}
	for _, args := range [][]string{
		{"status", "--address", lifecycleTestKey(t, "72").GetAddress()},
		{"status", "--expected-chain-id", "50121"},
		{"status", "--node", "example.com"},
		{"status", "--explorer-url", f.server.URL},
	} {
		if _, err := parseLifecycleOptions(args, io.Discard); err == nil {
			t.Fatalf("accepted wrong override %v", args)
		}
	}
	t.Setenv("DEX_MINER_CONFIG", filepath.Join(t.TempDir(), "missing.json"))
	if _, err := parseLifecycleOptions([]string{"status", "--config", f.configPath}, io.Discard); err != nil {
		t.Fatalf("explicit configuration must take priority: %v", err)
	}
}

func TestLocalConfigCurrentDirectoryAndSigningDefaults(t *testing.T) {
	km := lifecycleTestKey(t, "73")
	f := newLifecycleFixture(t, km)
	t.Setenv("DEX_MINER_CONFIG", "")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(filepath.Dir(f.configPath)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })
	o, err := parseLifecycleOptions([]string{"exit"}, io.Discard)
	if err != nil || o.address != km.GetAddress() || o.chainID != 50120 {
		t.Fatalf("cwd defaults: %v", err)
	}
	register := lifecycleOptions{command: "register", privateFD: -1, passwordFD: -1}
	if err := loadLocalOptions(&register); err != nil {
		t.Fatal(err)
	}
	if filepath.Base(register.stateFile) != "registration.json" || register.endpoint != "203.0.113.10:6000" {
		t.Fatal("registration defaults missing")
	}
}

func TestRegistrationAndEndpointNonceUseSameConsistentSnapshot(t *testing.T) {
	valid := minerlifecycle.Status{ChainID: "50120", Consistent: true, Account: minerlifecycle.Account{FinalizedNonce: "4"}, Pending: minerlifecycle.Pending{Available: true, FinalizedNonce: "4", NextNonce: "6", Count: 2}}
	nonce, chain, err := statusNonce(&valid)
	if err != nil || nonce != 6 || chain != 50120 {
		t.Fatalf("nonce=%d chain=%d err=%v", nonce, chain, err)
	}
	for _, mutate := range []func(*minerlifecycle.Status){
		func(s *minerlifecycle.Status) { s.Consistent = false },
		func(s *minerlifecycle.Status) { s.Pending.Available = false },
		func(s *minerlifecycle.Status) { s.Pending.Full = true },
		func(s *minerlifecycle.Status) { s.Pending.FinalizedNonce = "3" },
		func(s *minerlifecycle.Status) { s.Pending.NextNonce = "3" },
		func(s *minerlifecycle.Status) { s.Pending.NextNonce = "06" },
	} {
		s := valid
		mutate(&s)
		if _, _, err := statusNonce(&s); err == nil {
			t.Fatal("unsafe nonce snapshot accepted")
		}
	}
}

func TestLocalStatusBindsNodeIdentityBeforeSigning(t *testing.T) {
	km := lifecycleTestKey(t, "74")
	f := newLifecycleFixture(t, km)
	f.status.NodeAddress = lifecycleTestKey(t, "75").GetAddress()
	loads := 0
	result, code, _ := runLifecycleJSON(t, testLifecycleRunner(km, &loads), lifecycleArgs("exit", f, km, ""))
	if code != 1 || loads != 0 || !strings.Contains(result.Error, "mismatch") || len(f.submissions) != 0 {
		t.Fatalf("wrong local identity: code=%d loads=%d err=%s", code, loads, result.Error)
	}
}

func TestLocalClientNeverFollowsRedirectOrUsesProxy(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	t.Setenv("HTTP_PROXY", target.URL)
	t.Setenv("HTTPS_PROXY", target.URL)
	client := localHTTPClient()
	if client.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("environment proxy is enabled")
	}
	if err := submit(context.Background(), client, source.URL, strings.Repeat("a", 64), []byte{1}); err == nil {
		t.Fatal("redirect accepted")
	}
	if redirected.Load() != 0 {
		t.Fatal("credentials could be forwarded to redirected endpoint")
	}
}

func TestFetchMinerStatusReadsDirectNodeSnapshot(t *testing.T) {
	km := lifecycleTestKey(t, "76")
	f := newLifecycleFixture(t, km)
	o, err := parseLifecycleOptions([]string{"status", "--config", f.configPath}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	s, err := fetchMinerStatus(context.Background(), localHTTPClient(), o)
	if err != nil || s == nil || !s.MinerIdentityComplete || s.Address != km.GetAddress() {
		t.Fatalf("registration snapshot: %v", err)
	}
	nonce, _, err := statusNonce(s.snapshot)
	if err != nil || nonce != 6 || len(f.paths) != 1 || f.paths[0] != "/miner/status" {
		t.Fatalf("registration split its state/nonce query: nonce=%d err=%v paths=%v", nonce, err, f.paths)
	}
}

func TestExplicitReceiptDoesNotReadDefaultExitHistory(t *testing.T) {
	km := lifecycleTestKey(t, "77")
	f := newLifecycleFixture(t, km)
	m, err := minerrpc.Load(f.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.StateDir, "exit.json"), []byte("unrelated old exit journal"), 0600); err != nil {
		t.Fatal(err)
	}
	loads := 0
	txID := "0x" + strings.Repeat("a", 64)
	result, code, _ := runLifecycleJSON(t, testLifecycleRunner(km, &loads), []string{"status", "--config", f.configPath, "--tx-id", txID, "--json"})
	if code != 0 || loads != 0 || result.TxID != txID || result.Status.Receipt.TxID != txID || result.LocalConfirmation != nil {
		t.Fatalf("receipt query failed: code=%d error=%s", code, result.Error)
	}
}
