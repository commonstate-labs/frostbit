package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"dex/minerlifecycle"
	"dex/minerrpc"
	"dex/nodekey"
	"dex/pb"
	"dex/txverify"
	"dex/utils"
	"google.golang.org/protobuf/proto"
)

type lifecycleFixture struct {
	mu            sync.Mutex
	status        minerlifecycle.Status
	submissions   [][]byte
	paths         []string
	statusHTTP    int
	dropFirst     bool
	finalizeAfter int
	failedReceipt bool
	server        *httptest.Server
	configPath    string
}

func lifecycleTestKey(t *testing.T, scalar string) *utils.KeyManager {
	t.Helper()
	km := utils.NewKeyManager()
	if err := km.InitKey(strings.Repeat("0", 64-len(scalar)) + scalar); err != nil {
		t.Fatal(err)
	}
	return km
}

func newLifecycleFixture(t *testing.T, km *utils.KeyManager) *lifecycleFixture {
	t.Helper()
	f := &lifecycleFixture{status: minerlifecycle.Status{
		SchemaVersion: 1, ChainID: "50120", Address: km.GetAddress(), NodeAddress: km.GetAddress(), ObservedHeight: "100", ObservedBlockID: "block-100-test", Consistent: true,
		Account: minerlifecycle.Account{Exists: true, IsMiner: true, MinerIdentityComplete: true, FinalizedNonce: "4", MinerLocked: "3200000000", RewardAddress: km.GetAddress()},
		Exit:    minerlifecycle.Exit{Phase: "mining"}, Custody: minerlifecycle.Custody{Complete: true},
		Pending: minerlifecycle.Pending{Available: true, FinalizedNonce: "4", NextNonce: "6", Count: 2},
	}}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.paths = append(f.paths, r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer "+strings.Repeat("a", 64) {
			http.Error(w, "bad capability", 401)
			return
		}
		switch r.URL.Path {
		case "/miner/status":
			if r.Method != http.MethodGet || r.URL.Query().Get("address") != km.GetAddress() {
				http.Error(w, "bad query", 400)
				return
			}
			if f.statusHTTP != 0 {
				http.Error(w, "unavailable", f.statusHTTP)
				return
			}
			s := f.status
			if txID := r.URL.Query().Get("tx_id"); txID != "" {
				s.Receipt = &minerlifecycle.Receipt{TxID: txID, State: "not_found"}
				if f.finalizeAfter > 0 && len(f.submissions) >= f.finalizeAfter {
					s.ObservedHeight = "101"
					s.ObservedBlockID = "block-101-test"
					s.Account.FinalizedNonce = "7"
					s.Pending.FinalizedNonce = "7"
					s.Receipt.State = "finalized"
					s.Receipt.Status = "SUCCEED"
					s.Receipt.BlockHeight = "101"
					if f.failedReceipt {
						s.Receipt.Status = "FAILED"
						s.Receipt.Error = "active DKG session"
					} else {
						s.Account.IsMiner = false
						s.Exit.Phase = "exit_pending"
						s.Exit.ExitHeight = "101"
						s.Exit.EarliestReleaseHeight = "201"
						s.Exit.RemainingFreezeBlocks = "100"
						s.MiningAndCustodyClear = len(s.Custody.Duties) == 0
					}
				}
			}
			_ = json.NewEncoder(w).Encode(s)
		case "/miner/tx":
			if r.Method != http.MethodPost {
				http.Error(w, "bad method", 405)
				return
			}
			if r.Header.Get("Content-Type") != "application/x-protobuf" {
				http.Error(w, "bad content type", 400)
				return
			}
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "bad protobuf", 400)
				return
			}
			var tx pb.AnyTx
			if proto.Unmarshal(raw, &tx) != nil || txverify.Verify(&tx, 50120) != nil || tx.GetMinerTx() == nil || tx.GetMinerTx().Op != pb.OrderOp_REMOVE {
				http.Error(w, "bad signature or tx", 400)
				return
			}
			f.submissions = append(f.submissions, raw)
			if f.dropFirst && len(f.submissions) == 1 {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					conn.Close()
				}
				return
			}
			body, _ := proto.Marshal(&pb.StatusResponse{Status: "ok"})
			_, _ = w.Write(body)
		default:
			http.Error(w, "unexpected route", 404)
		}
	}))
	t.Cleanup(f.server.Close)
	dir := t.TempDir()
	f.configPath = filepath.Join(dir, "miner-cli.json")
	manifest := minerrpc.Manifest{SchemaVersion: 1, NodeURL: f.server.URL, Address: km.GetAddress(), ChainID: 50120, Endpoint: "203.0.113.10:6000", Token: strings.Repeat("a", 64), StateDir: dir}
	if err := minerrpc.Write(f.configPath, manifest); err != nil {
		t.Fatal(err)
	}
	return f
}

func testLifecycleRunner(km *utils.KeyManager, loads *int) lifecycleRunner {
	r := newLifecycleRunner()
	r.pollInterval = time.Millisecond
	r.loadKey = func(lifecycleOptions) (*utils.KeyManager, error) { *loads++; return km, nil }
	return r
}

func lifecycleArgs(command string, f *lifecycleFixture, km *utils.KeyManager, path string) []string {
	a := []string{command, "--config", f.configPath, "--address", km.GetAddress(), "--expected-chain-id", "50120", "--json"}
	if path != "" {
		a = append(a, "--state-file", path)
	}
	return a
}

func runLifecycleJSON(t *testing.T, r lifecycleRunner, args []string) (lifecycleResult, int, string) {
	t.Helper()
	var out, errout bytes.Buffer
	code := r.run(context.Background(), args, &out, &errout)
	var result lifecycleResult
	d := json.NewDecoder(&out)
	if err := d.Decode(&result); err != nil {
		t.Fatalf("invalid JSON: %v output=%s stderr=%s", err, out.String(), errout.String())
	}
	if err := d.Decode(new(any)); err != io.EOF {
		t.Fatalf("stdout must contain exactly one JSON object: %v", err)
	}
	return result, code, errout.String()
}

func TestLifecycleExitWaitsForFinalizedReceiptAndKeepsCustodyRunning(t *testing.T) {
	km := lifecycleTestKey(t, "31")
	f := newLifecycleFixture(t, km)
	f.finalizeAfter = 1
	f.status.Custody.Duties = []minerlifecycle.Duty{{Kind: "current_committee", Chain: "ETH", VaultID: "0", EpochID: "1", ProtectsStake: true}}
	loads := 0
	r := testLifecycleRunner(km, &loads)
	path := filepath.Join(t.TempDir(), "exit.json")
	result, code, _ := runLifecycleJSON(t, r, lifecycleArgs("exit", f, km, path))
	if code != 0 || result.Outcome != "exit_confirmed" || result.Status.Account.IsMiner || result.Status.MiningAndCustodyClear || loads != 1 {
		t.Fatalf("result=%+v code=%d loads=%d", result, code, loads)
	}
	a, raw, err := readExitAttempt(path, km.GetAddress(), 50120)
	if err != nil {
		t.Fatal(err)
	}
	if a.Nonce != 6 {
		t.Fatalf("nonce=%d; must use pending next nonce, not finalized nonce 4", a.Nonce)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.submissions) != 1 || !bytes.Equal(f.submissions[0], raw) {
		t.Fatal("signed journal differs from submitted bytes")
	}
	for _, path := range f.paths {
		if path != "/miner/status" && path != "/miner/tx" {
			t.Fatalf("unexpected mutating/control request: %s", path)
		}
	}
}

func TestLifecycleLostResponseRerunReusesExactJournalWithoutKey(t *testing.T) {
	km := lifecycleTestKey(t, "32")
	f := newLifecycleFixture(t, km)
	f.dropFirst = true
	f.finalizeAfter = 2
	loads := 0
	r := testLifecycleRunner(km, &loads)
	path := filepath.Join(t.TempDir(), "exit.json")
	args := append(lifecycleArgs("exit", f, km, path), "--wait=0")
	first, code, _ := runLifecycleJSON(t, r, args)
	if code != 2 || first.TxID == "" || first.Outcome != "pending" {
		t.Fatalf("first=%+v code=%d", first, code)
	}
	r.loadKey = func(lifecycleOptions) (*utils.KeyManager, error) { t.Fatal("retry read key"); return nil, nil }
	second, code, _ := runLifecycleJSON(t, r, lifecycleArgs("exit", f, km, path))
	if code != 0 || second.TxID != first.TxID || second.Outcome != "exit_confirmed" {
		t.Fatalf("second=%+v code=%d", second, code)
	}
	third, code, _ := runLifecycleJSON(t, r, lifecycleArgs("exit", f, km, path))
	if code != 0 || third.TxID != first.TxID {
		t.Fatalf("third=%+v code=%d", third, code)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.submissions) != 2 || !bytes.Equal(f.submissions[0], f.submissions[1]) {
		t.Fatal("retry replaced signed transaction or confirmed retry submitted again")
	}
}

func TestLifecycleFinalizedFailureKeepsJournalAndDoesNotPause(t *testing.T) {
	km := lifecycleTestKey(t, "33")
	f := newLifecycleFixture(t, km)
	f.finalizeAfter = 1
	f.failedReceipt = true
	loads := 0
	path := filepath.Join(t.TempDir(), "exit.json")
	result, code, _ := runLifecycleJSON(t, testLifecycleRunner(km, &loads), lifecycleArgs("exit", f, km, path))
	if code != 1 || !strings.Contains(result.Error, "active DKG session") {
		t.Fatalf("result=%+v code=%d", result, code)
	}
	if _, _, err := readExitAttempt(path, km.GetAddress(), 50120); err != nil {
		t.Fatalf("lost failure journal: %v", err)
	}
}

func TestLifecycleUncertainNonceIsNotSilentlyReplaced(t *testing.T) {
	km := lifecycleTestKey(t, "34")
	f := newLifecycleFixture(t, km)
	path := filepath.Join(t.TempDir(), "exit.json")
	a, _, err := newExitAttempt(km, 50120, 3, "1000")
	if err != nil {
		t.Fatal(err)
	}
	if err := writeExitAttempt(path, *a); err != nil {
		t.Fatal(err)
	}
	loads := 0
	result, code, _ := runLifecycleJSON(t, testLifecycleRunner(km, &loads), lifecycleArgs("exit", f, km, path))
	if code != 1 || !strings.Contains(result.Error, "consumed") || loads != 0 {
		t.Fatalf("result=%+v code=%d loads=%d", result, code, loads)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.submissions) != 0 {
		t.Fatal("nonce conflict submitted transaction")
	}
}

func TestLifecycleFailClosedBeforeSigning(t *testing.T) {
	for _, name := range []string{"wrong-chain", "wrong-address", "bad-schema", "inconsistent", "incomplete-custody", "blocked-dkg", "pending-unavailable", "pending-full", "pending-nonce-mismatch", "backward-next-nonce", "http-failure"} {
		t.Run(name, func(t *testing.T) {
			km := lifecycleTestKey(t, "35")
			f := newLifecycleFixture(t, km)
			switch name {
			case "wrong-chain":
				f.status.ChainID = "50121"
			case "wrong-address":
				f.status.Address = lifecycleTestKey(t, "36").GetAddress()
			case "bad-schema":
				f.status.SchemaVersion = 2
			case "inconsistent":
				f.status.Consistent = false
			case "incomplete-custody":
				f.status.Custody.Complete = false
			case "blocked-dkg":
				f.status.Custody.Duties = []minerlifecycle.Duty{{Kind: "new_dkg", BlocksExit: true}}
			case "pending-unavailable":
				f.status.Pending.Available = false
			case "pending-full":
				f.status.Pending.Full = true
			case "pending-nonce-mismatch":
				f.status.Pending.FinalizedNonce = "9"
			case "backward-next-nonce":
				f.status.Pending.NextNonce = "3"
			case "http-failure":
				f.statusHTTP = 503
			}
			loads := 0
			path := filepath.Join(t.TempDir(), "exit.json")
			result, code, _ := runLifecycleJSON(t, testLifecycleRunner(km, &loads), lifecycleArgs("exit", f, km, path))
			if code != 1 || result.Error == "" || loads != 0 {
				t.Fatalf("result=%+v code=%d loads=%d", result, code, loads)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("preflight wrote journal: %v", err)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.submissions) != 0 {
				t.Fatal("invalid state submitted transaction")
			}
		})
	}
}

func TestLifecycleWrongSigningKeyDoesNotWriteOrSubmit(t *testing.T) {
	km := lifecycleTestKey(t, "37")
	f := newLifecycleFixture(t, km)
	loads := 0
	path := filepath.Join(t.TempDir(), "exit.json")
	result, code, _ := runLifecycleJSON(t, testLifecycleRunner(lifecycleTestKey(t, "38"), &loads), lifecycleArgs("exit", f, km, path))
	if code != 1 || !strings.Contains(result.Error, "does not match --address") {
		t.Fatalf("result=%+v code=%d", result, code)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("wrong key wrote journal")
	}
}

func TestLifecycleTamperedJournalAndConcurrentWriterAreRejected(t *testing.T) {
	km := lifecycleTestKey(t, "39")
	f := newLifecycleFixture(t, km)
	path := filepath.Join(t.TempDir(), "exit.json")
	a, _, err := newExitAttempt(km, 50120, 6, "1000")
	if err != nil {
		t.Fatal(err)
	}
	a.Nonce = 7
	if err := writeExitAttempt(path, *a); err != nil {
		t.Fatal(err)
	}
	loads := 0
	result, code, _ := runLifecycleJSON(t, testLifecycleRunner(km, &loads), lifecycleArgs("exit", f, km, path))
	if code != 1 || !strings.Contains(result.Error, "immutable exit intent") || loads != 0 {
		t.Fatalf("tamper result=%+v code=%d", result, code)
	}
	lock, err := lockRegistrationAttempt(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Unlock()
	result, code, _ = runLifecycleJSON(t, testLifecycleRunner(km, &loads), lifecycleArgs("exit", f, km, path))
	if code != 1 || !strings.Contains(result.Error, "another registration process") {
		t.Fatalf("lock result=%+v code=%d", result, code)
	}
}

func TestLifecycleStatusNeedsNoKeyAndHandlesMissingJournal(t *testing.T) {
	km := lifecycleTestKey(t, "3a")
	f := newLifecycleFixture(t, km)
	r := newLifecycleRunner()
	r.loadKey = func(lifecycleOptions) (*utils.KeyManager, error) { t.Fatal("status read key"); return nil, nil }
	result, code, _ := runLifecycleJSON(t, r, lifecycleArgs("status", f, km, filepath.Join(t.TempDir(), "no-exit-yet.json")))
	if code != 0 || result.Status == nil || result.TxID != "" {
		t.Fatalf("result=%+v code=%d", result, code)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	r.pollInterval = time.Millisecond
	var out, errout bytes.Buffer
	code = r.run(ctx, append(lifecycleArgs("status", f, km, ""), "--watch", "--wait=0"), &out, &errout)
	if code != 0 {
		t.Fatalf("watch code=%d stdout=%s stderr=%s", code, out.String(), errout.String())
	}
	decoder := json.NewDecoder(&out)
	if err := decoder.Decode(&result); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		t.Fatal("watch wrote multiple JSON results")
	}
}

func TestLifecycleTimeoutPreservesPendingTx(t *testing.T) {
	km := lifecycleTestKey(t, "3b")
	f := newLifecycleFixture(t, km)
	loads := 0
	path := filepath.Join(t.TempDir(), "exit.json")
	result, code, _ := runLifecycleJSON(t, testLifecycleRunner(km, &loads), append(lifecycleArgs("exit", f, km, path), "--wait=10ms"))
	if code != 2 || result.Outcome != "pending" || result.TxID == "" || !strings.Contains(result.Error, "same --state-file") {
		t.Fatalf("result=%+v code=%d", result, code)
	}
	if _, _, err := readExitAttempt(path, km.GetAddress(), 50120); err != nil {
		t.Fatal(err)
	}
}

func TestLifecycleOldSuccessCannotHideRejoinOrReceiptMismatch(t *testing.T) {
	a := exitAttempt{TxID: "tx", Nonce: 4}
	s := minerlifecycle.Status{Consistent: true, Custody: minerlifecycle.Custody{Complete: true}, Account: minerlifecycle.Account{IsMiner: true, FinalizedNonce: "6"}, ObservedHeight: "20", Exit: minerlifecycle.Exit{Phase: "mining"}, Receipt: &minerlifecycle.Receipt{TxID: "tx", State: "finalized", Status: "SUCCEED", BlockHeight: "10"}}
	if done, err := reconcileExit(&s, a); err == nil || done || !strings.Contains(err.Error(), "mining again") {
		t.Fatalf("rejoin done=%v err=%v", done, err)
	}
	s.Account.IsMiner = false
	s.Exit.Phase = "exit_pending"
	s.Receipt.BlockHeight = "21"
	if done, err := reconcileExit(&s, a); err == nil || done {
		t.Fatalf("future receipt done=%v err=%v", done, err)
	}
	s.Receipt.BlockHeight = "10"
	s.Exit.ExitHeight = "19"
	if done, err := reconcileExit(&s, a); err == nil || done || !strings.Contains(err.Error(), "different miner lifecycle") {
		t.Fatalf("later exit lifecycle done=%v err=%v", done, err)
	}
	s.Receipt.TxID = "other"
	if done, err := reconcileExit(&s, a); err == nil || done {
		t.Fatalf("wrong receipt done=%v err=%v", done, err)
	}
}

func TestLifecycleKeySourceUsesKeystoreAndRejectsWrongPassword(t *testing.T) {
	key := make([]byte, 32)
	key[31] = 61
	password := []byte("test-only long miner password")
	path := filepath.Join(t.TempDir(), "keystore.json")
	if err := nodekey.EncryptFile(path, key, password); err != nil {
		t.Fatal(err)
	}
	for _, good := range []bool{false, true} {
		passFile, err := os.CreateTemp(t.TempDir(), "pass")
		if err != nil {
			t.Fatal(err)
		}
		value := "wrong password"
		if good {
			value = string(password)
		}
		if _, err := io.WriteString(passFile, value+"\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := passFile.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		                                                                          
		                                                                     
		fd, err := duplicateLifecycleTestFD(passFile)
		_ = passFile.Close()
		if err != nil {
			t.Fatal(err)
		}
		opts := lifecycleOptions{keystore: path, passwordFD: fd, privateFD: -1}
		km, err := loadLifecycleKey(opts)
		if good {
			if err != nil || km.GetAddress() != lifecycleTestKey(t, "3d").GetAddress() {
				t.Fatalf("good password: km=%v err=%v", km, err)
			}
		} else if err == nil || km != nil {
			t.Fatal("wrong password unlocked key")
		}
	}
}

func TestLifecycleArgumentsDoNotAcceptSecretsOrUnsafeURL(t *testing.T) {
	km := lifecycleTestKey(t, "3e")
	address := km.GetAddress()
	f := newLifecycleFixture(t, km)
	for _, extra := range [][]string{{"--private-key", "secret"}, {"--password", "secret"}, {"--private-key-fd", "0"}, {"--keystore", "key", "--private-key-fd", "3"}, {"--explorer-url", "http://example.com"}, {"--explorer-url", "https://user:password@example.test/"}} {
		args := append([]string{"exit", "--config", f.configPath, "--address", address, "--expected-chain-id", "50120", "--state-file", "exit.json"}, extra...)
		if _, err := parseLifecycleOptions(args, io.Discard); err == nil {
			t.Fatalf("accepted unsafe arguments %v", extra)
		}
	}
	if _, err := parseLifecycleOptions([]string{"status", "--address", address, "--private-key-fd", "3"}, io.Discard); err == nil {
		t.Fatal("status accepted private-key source")
	}
}

func TestLifecycleJournalStrictSignatureAndNoOverwrite(t *testing.T) {
	km := lifecycleTestKey(t, "3f")
	a, raw, err := newExitAttempt(km, 50120, 4, "1000")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "exit.json")
	if err := writeExitAttempt(path, *a); err != nil {
		t.Fatal(err)
	}
	if err := writeExitAttempt(path, *a); err == nil {
		t.Fatal("overwrote journal")
	}
	var tx pb.AnyTx
	if err := proto.Unmarshal(raw, &tx); err != nil {
		t.Fatal(err)
	}
	tx.GetBase().Signature[0] ^= 0xff
	corrupt, _ := proto.Marshal(&tx)
	a.RawTx = base64.StdEncoding.EncodeToString(corrupt)
	data, _ := json.Marshal(a)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readExitAttempt(path, km.GetAddress(), 50120); err == nil {
		t.Fatal("accepted corrupted signature")
	}
	if _, _, err := readExitAttempt(path, km.GetAddress(), 50121); err == nil {
		t.Fatal("accepted cross-chain journal")
	}
}

func TestLifecycleTextDoesNotPromiseRefundOrSafeShutdown(t *testing.T) {
	var out bytes.Buffer
	printLifecycleResult(&out, lifecycleResult{Command: "status", Outcome: "status", Status: &minerlifecycle.Status{Consistent: true, Custody: minerlifecycle.Custody{Complete: true}, MiningAndCustodyClear: true}})
	for _, word := range []string{"Other roles", "does not stop"} {
		if !strings.Contains(out.String(), word) {
			t.Fatal(fmt.Sprintf("missing qualification %s: %s", word, out.String()))
		}
	}
}

func TestLifecycleTextDistinguishesUnregisteredUnknownAndActualDuties(t *testing.T) {
	tests := []struct {
		name   string
		change func(*minerlifecycle.Status)
		want   string
	}{
		{name: "unregistered Mac snapshot", want: "not registered as a miner on this network; no custody duties were found"},
		{name: "active miner", change: func(s *minerlifecycle.Status) {
			s.Account.Exists, s.Account.IsMiner, s.Exit.Phase = true, true, "mining"
		}, want: "duties remain"},
		{name: "exited with custody", change: func(s *minerlifecycle.Status) {
			s.Account.Exists, s.Exit.Phase = true, "exit_pending"
			s.Custody.Duties = []minerlifecycle.Duty{{Kind: "committee"}}
		}, want: "duties remain"},
		{name: "clear", change: func(s *minerlifecycle.Status) {
			s.Account.Exists, s.Exit.Phase, s.MiningAndCustodyClear = true, "not_mining", true
		}, want: "duties are clear"},
		{name: "incomplete custody", change: func(s *minerlifecycle.Status) {
			s.Custody.Complete = false
		}, want: "state is not confirmed"},
		{name: "inconsistent snapshot", change: func(s *minerlifecycle.Status) {
			s.Consistent = false
		}, want: "state is not confirmed"},
		{name: "unknown phase", change: func(s *minerlifecycle.Status) {
			s.Exit.Phase = "unknown"
		}, want: "state is not confirmed"},
		{name: "unconfirmed clearance", change: func(s *minerlifecycle.Status) {
			s.Account.Exists, s.Exit.Phase = true, "not_mining"
		}, want: "clearance is not confirmed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := minerlifecycle.Status{Consistent: true, Exit: minerlifecycle.Exit{Phase: "not_registered"}, Custody: minerlifecycle.Custody{Complete: true}}
			if tt.change != nil {
				tt.change(&s)
			}
			var out bytes.Buffer
			printLifecycleResult(&out, lifecycleResult{Command: "status", Outcome: "status", Status: &s})
			if !strings.Contains(out.String(), tt.want) {
				t.Fatalf("missing %q in %s", tt.want, out.String())
			}
			if tt.want != "duties remain" && strings.Contains(out.String(), "duties remain") {
				t.Fatalf("inferred duties without evidence: %s", out.String())
			}
			if tt.name == "unregistered Mac snapshot" && (!strings.Contains(out.String(), "Other roles were not checked") || !strings.Contains(out.String(), "does not stop")) {
				t.Fatalf("missing unregistered qualifications: %s", out.String())
			}
		})
	}
}
