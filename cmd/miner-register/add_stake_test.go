package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"dex/minerlifecycle"
	"dex/minerrpc"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

type addStakeFixture struct {
	mu             sync.Mutex
	km             *utils.KeyManager
	status         minerlifecycle.Status
	submissions    [][]byte
	receipts       map[string]minerlifecycle.Receipt
	dropNextSubmit bool
	autoFinalize   bool
	nextStatus     string
	nextError      string
	server         *httptest.Server
	configPath     string
	stateFile      string
	keyLoads       int
}

func newAddStakeFixture(t *testing.T, scalar string) *addStakeFixture {
	t.Helper()
	km := lifecycleTestKey(t, scalar)
	f := &addStakeFixture{
		km: km,
		status: minerlifecycle.Status{
			SchemaVersion:   1,
			ChainID:         "50120",
			Address:         km.GetAddress(),
			NodeAddress:     km.GetAddress(),
			ObservedHeight:  "100",
			ObservedBlockID: "block-100-abc",
			Consistent:      true,
			Account: minerlifecycle.Account{
				Exists:                true,
				IsMiner:               true,
				MinerIdentityComplete: true,
				BLS12381Ready:         true,
				Endpoint:              "203.0.113.10:19000",
				RewardAddress:         km.GetAddress(),
				FinalizedNonce:        "4",
				MinerLocked:           "3200000000",
			},
			Liveness: &minerlifecycle.Liveness{State: "active", JoinHeight: "10"},
			Exit:     minerlifecycle.Exit{Phase: "mining"},
			Custody:  minerlifecycle.Custody{Complete: true},
			Pending:  minerlifecycle.Pending{Available: true, FinalizedNonce: "4", NextNonce: "4", Count: 0},
		},
		receipts:     make(map[string]minerlifecycle.Receipt),
		autoFinalize: true,
		nextStatus:   "SUCCEED",
	}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+strings.Repeat("b", 64) {
			http.Error(w, "unauthorized", 401)
			return
		}
		switch r.URL.Path {
		case "/miner/status":
			s := f.status
			if txID := r.URL.Query().Get("tx_id"); txID != "" {
				if rec, ok := f.receipts[txID]; ok {
					cp := rec
					s.Receipt = &cp
				} else {
					s.Receipt = &minerlifecycle.Receipt{TxID: txID, State: "not_found"}
				}
			}
			_ = json.NewEncoder(w).Encode(s)
		case "/miner/tx":
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "read error", 400)
				return
			}
			f.submissions = append(f.submissions, raw)
			if f.dropNextSubmit {
				f.dropNextSubmit = false
				http.Error(w, "temporary failure", 500)
				return
			}
			if f.autoFinalize {
				var tx pb.AnyTx
				if err := proto.Unmarshal(raw, &tx); err != nil {
					http.Error(w, "bad tx", 400)
					return
				}
				h := parseUint64Unchecked(f.status.ObservedHeight) + 1
				hStr := strconv.FormatUint(h, 10)
				f.status.ObservedHeight = hStr
				f.status.ObservedBlockID = "block-" + hStr + "-xyz"
				nextNonce := strconv.FormatUint(tx.GetBase().GetNonce()+1, 10)
				f.status.Account.FinalizedNonce = nextNonce
				f.status.Pending.FinalizedNonce = nextNonce
				f.status.Pending.NextNonce = nextNonce
				if f.nextStatus == "SUCCEED" {
					locked := parseUint64Unchecked(f.status.Account.MinerLocked)
					add := parseUint64Unchecked(tx.GetMinerTx().GetAmount())
					f.status.Account.MinerLocked = strconv.FormatUint(locked+add, 10)
				}
				f.receipts[tx.GetTxId()] = minerlifecycle.Receipt{
					TxID:        tx.GetTxId(),
					State:       "finalized",
					Status:      f.nextStatus,
					BlockHeight: hStr,
					Error:       f.nextError,
				}
			}
			out, _ := proto.Marshal(&pb.StatusResponse{Status: "ok"})
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(out)
		default:
			http.Error(w, "not found", 404)
		}
	}))
	t.Cleanup(f.server.Close)

	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	f.stateFile = filepath.Join(stateDir, "add-stake.json")
	f.configPath = filepath.Join(dir, minerrpc.ManifestName)
	manifest := minerrpc.Manifest{
		SchemaVersion: 1,
		Address:       km.GetAddress(),
		ChainID:       50120,
		NodeURL:       f.server.URL,
		Token:         strings.Repeat("b", 64),
		Endpoint:      "203.0.113.10:19000",
		StateDir:      stateDir,
	}
	if err := minerrpc.Write(f.configPath, manifest); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *addStakeFixture) runner() lifecycleRunner {
	return lifecycleRunner{
		client:       f.server.Client(),
		pollInterval: 5 * time.Millisecond,
		loadKey: func(lifecycleOptions) (*utils.KeyManager, error) {
			f.mu.Lock()
			f.keyLoads++
			f.mu.Unlock()
			return f.km, nil
		},
	}
}

func (f *addStakeFixture) exec(extra ...string) (int, addStakeResult, string) {
	args := append([]string{"add-stake", "--config", f.configPath, "--json"}, extra...)
	var stdout, stderr bytes.Buffer
	code := f.runner().runAddStake(context.Background(), args, &stdout, &stderr)
	var res addStakeResult
	_ = json.Unmarshal(stdout.Bytes(), &res)
	return code, res, stderr.String()
}

func TestParseAddStakeOptionsRejectsInvalidAmountsAndFees(t *testing.T) {
	f := newAddStakeFixture(t, "1")
	badArgs := [][]string{
		{"add-stake", "--config", f.configPath},
		{"add-stake", "--config", f.configPath, "--amount", "0"},
		{"add-stake", "--config", f.configPath, "--amount", "01"},
		{"add-stake", "--config", f.configPath, "--amount", "1.5"},
		{"add-stake", "--config", f.configPath, "--amount", "-100"},
		{"add-stake", "--config", f.configPath, "--amount", "18446744073709551616"},
		{"add-stake", "--config", f.configPath, "--amount", "100", "--fee", "-1"},
		{"add-stake", "--config", f.configPath, "--amount", "100", "--fee", "01"},
		{"add-stake", "--config", f.configPath, "--amount", "100", "--wait", "-1s"},
		{"add-stake", "--config", f.configPath, "--amount", "100", "extra"},
	}
	for _, args := range badArgs {
		var stderr bytes.Buffer
		if _, err := parseAddStakeOptions(args, &stderr); err == nil {
			t.Fatalf("expected error for args %v", args)
		}
	}
}

func TestAddStakeSuccessAndSequentialTopUpsWithPrunedHistory(t *testing.T) {
	f := newAddStakeFixture(t, "2")
	code, res, _ := f.exec("--amount", "1000000000")
	if code != 0 || res.Outcome != "add_stake_confirmed" || res.LocalConfirmation == nil || res.LocalConfirmation.Status != "SUCCEED" {
		t.Fatalf("first add-stake failed: code=%d res=%+v", code, res)
	}
	if len(f.submissions) != 1 {
		t.Fatalf("submissions=%d want 1", len(f.submissions))
	}
	var tx pb.AnyTx
	if err := proto.Unmarshal(f.submissions[0], &tx); err != nil {
		t.Fatal(err)
	}
	m := tx.GetMinerTx()
	if m == nil || m.Op != pb.OrderOp_ADD || m.Amount != "1000000000" ||
		m.MinerAddress != "" || m.RewardAddress != "" || m.Endpoint != "" ||
		len(m.BlsPublicKey) != 0 || len(m.BlsProof) != 0 ||
		len(m.Bls12381PublicKey) != 0 || len(m.Bls12381Proof) != 0 ||
		len(m.Secp256K1PublicKey) != 0 || len(m.Secp256K1Proof) != 0 {
		t.Fatalf("MinerTx payload must only carry Op=ADD and Amount: %+v", m)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(f.stateFile); err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("journal permissions=%v err=%v", info.Mode().Perm(), err)
		}
	}

	                                              
	code, res, _ = f.exec("--amount", "1000000000", "--resubmit-unresolved")
	if code != 1 || !strings.Contains(res.Error, "already confirmed") {
		t.Fatalf("resubmit of confirmed tx should fail: code=%d res=%+v", code, res)
	}

	                                                                                                                             
	f.mu.Lock()
	firstTxID := tx.GetTxId()
	delete(f.receipts, firstTxID)
	f.mu.Unlock()

	code, res, _ = f.exec("--amount", "2000000000")
	if code != 0 || res.Outcome != "add_stake_confirmed" || res.TxID == firstTxID {
		t.Fatalf("second add-stake failed: code=%d res=%+v", code, res)
	}
	if f.status.Account.MinerLocked != "6200000000" {
		t.Fatalf("locked=%s want 6200000000", f.status.Account.MinerLocked)
	}
	prevBackup, _, err := readAddStakeAttempt(f.stateFile+".prev", f.km.GetAddress(), 50120)
	if err != nil || prevBackup == nil || prevBackup.TxID != firstTxID || prevBackup.Confirmation == nil || prevBackup.Confirmation.Status != "SUCCEED" {
		t.Fatalf("backup journal mismatch: prev=%+v err=%v", prevBackup, err)
	}
}

func TestAddStakeUnresolvedBlocksNewNonceResubmitsAndReconciles(t *testing.T) {
	f := newAddStakeFixture(t, "3")
	f.autoFinalize = false
	code, res, _ := f.exec("--amount", "500000000", "--wait=0")
	if code != 2 || res.Outcome != "pending" || res.TxID == "" {
		t.Fatalf("expected pending exit 2: code=%d res=%+v", code, res)
	}
	firstTxID := res.TxID
	loadsAfterCreate := f.keyLoads

	                                                                            
	code, res, _ = f.exec("--amount", "900000000", "--wait=0")
	if code != 1 || !strings.Contains(res.Error, "unresolved tx_id="+firstTxID) || len(f.submissions) != 1 || f.keyLoads != loadsAfterCreate {
		t.Fatalf("unresolved tx did not block new attempt: code=%d res=%+v subs=%d loads=%d", code, res, len(f.submissions), f.keyLoads)
	}

	                                                 
	code, res, _ = f.exec("--amount", "900000000", "--resubmit-unresolved", "--wait=0")
	if code != 1 || !strings.Contains(res.Error, "different immutable add-stake intent") {
		t.Fatalf("mismatched resubmit should fail: code=%d res=%+v", code, res)
	}

	                                                                      
	f.autoFinalize = true
	code, res, _ = f.exec("--amount", "500000000", "--resubmit-unresolved")
	if code != 0 || res.Outcome != "add_stake_confirmed" || res.TxID != firstTxID || f.keyLoads != loadsAfterCreate {
		t.Fatalf("exact resubmit failed: code=%d res=%+v loads=%d", code, res, f.keyLoads)
	}
	if !bytes.Equal(f.submissions[0], f.submissions[1]) {
		t.Fatal("resubmitted raw transaction changed")
	}
}

func TestAddStakeReconcilesSucceededPreviousWithoutSubmittingNewTx(t *testing.T) {
	f := newAddStakeFixture(t, "4")
	f.autoFinalize = false
	code, res, _ := f.exec("--amount", "100000000", "--wait=0")
	if code != 2 {
		t.Fatalf("code=%d res=%+v", code, res)
	}
	prevTxID := res.TxID

	                                                    
	f.mu.Lock()
	f.status.ObservedHeight = "101"
	f.status.ObservedBlockID = "block-101-done"
	f.status.Account.FinalizedNonce = "5"
	f.status.Pending.FinalizedNonce = "5"
	f.status.Pending.NextNonce = "5"
	f.status.Account.MinerLocked = "3300000000"
	f.receipts[prevTxID] = minerlifecycle.Receipt{TxID: prevTxID, State: "finalized", Status: "SUCCEED", BlockHeight: "101"}
	f.mu.Unlock()

	                                                                                 
	code, res, _ = f.exec("--amount", "200000000")
	if code != 1 || res.Outcome != "add_stake_confirmed" || len(f.submissions) != 1 || !strings.Contains(res.Error, "was not submitted") {
		t.Fatalf("expected reconcile-only stop: code=%d res=%+v subs=%d", code, res, len(f.submissions))
	}
	                                       
	f.autoFinalize = true
	code, res, _ = f.exec("--amount", "200000000")
	if code != 0 || res.Outcome != "add_stake_confirmed" || len(f.submissions) != 2 {
		t.Fatalf("subsequent add-stake failed: code=%d res=%+v subs=%d", code, res, len(f.submissions))
	}
}

func TestAddStakeFailedReceiptDoesNotLockJournalAndConsumedNonceFailsClosed(t *testing.T) {
	f := newAddStakeFixture(t, "5")
	f.nextStatus = "FAILED"
	f.nextError = "insufficient balance for mining"
	code, res, _ := f.exec("--amount", "500000000")
	if code != 1 || res.Outcome != "add_stake_failed" || res.LocalConfirmation == nil || res.LocalConfirmation.Status != "FAILED" {
		t.Fatalf("failed receipt handling mismatch: code=%d res=%+v", code, res)
	}
	                                                
	f.nextStatus = "SUCCEED"
	f.nextError = ""
	code, res, _ = f.exec("--amount", "500000000")
	if code != 0 || res.Outcome != "add_stake_confirmed" || len(f.submissions) != 2 {
		t.Fatalf("retry after FAILED receipt failed: code=%d res=%+v", code, res)
	}

	                                                                           
	f.autoFinalize = false
	code, res, _ = f.exec("--amount", "100000000", "--wait=0")
	if code != 2 {
		t.Fatalf("expected pending: code=%d res=%+v", code, res)
	}
	f.mu.Lock()
	f.status.Account.FinalizedNonce = "9"
	f.status.Pending.FinalizedNonce = "9"
	f.status.Pending.NextNonce = "9"
	f.mu.Unlock()
	code, res, _ = f.exec("--amount", "100000000", "--resubmit-unresolved")
	if code != 1 || !strings.Contains(res.Error, "nonce") || !strings.Contains(res.Error, "consumed") || len(f.submissions) != 3 {
		t.Fatalf("consumed nonce without receipt must fail closed: code=%d res=%+v subs=%d", code, res, len(f.submissions))
	}
}

func TestAddStakeDropSubmitStillReconciles(t *testing.T) {
	f := newAddStakeFixture(t, "6")
	f.dropNextSubmit = true
	f.autoFinalize = false
	code, res, _ := f.exec("--amount", "100000000", "--wait=0")
	if code != 2 || res.Outcome != "pending" || res.TxID == "" {
		t.Fatalf("dropped submit must preserve pending journal: code=%d res=%+v", code, res)
	}
	if _, _, err := readAddStakeAttempt(f.stateFile, f.km.GetAddress(), 50120); err != nil {
		t.Fatalf("journal should remain valid: %v", err)
	}
}

func TestAddStakePreflightBoundariesAndWeightCapNote(t *testing.T) {
	f := newAddStakeFixture(t, "7")

	                  
	f.status.Account.IsMiner = false
	if code, _, _ := f.exec("--amount", "100"); code != 1 {
		t.Fatal("non-miner must be rejected")
	}
	f.status.Account.IsMiner = true

	                
	f.status.Liveness.State = "frozen"
	if code, _, _ := f.exec("--amount", "100"); code != 1 {
		t.Fatal("frozen miner must be rejected")
	}

	                      
	f.status.Liveness.State = "active"
	f.status.Exit.Phase = "exit_pending"
	if code, _, _ := f.exec("--amount", "100"); code != 1 {
		t.Fatal("exit_pending miner must be rejected")
	}
	f.status.Exit.Phase = "mining"

	                      
	overflowAmt := strconv.FormatUint(math.MaxUint64-parseUint64Unchecked(f.status.Account.MinerLocked)+1, 10)
	if code, res, _ := f.exec("--amount", overflowAmt); code != 1 || !strings.Contains(res.Error, "uint64") {
		t.Fatalf("uint64 overflow must be rejected: code=%d res=%+v", code, res)
	}

	                                   
	f.status.ChainID = "51025"
	f.status.ObservedHeight = strconv.FormatUint(protocol.BLS12381ActivationHeight(51025)+1, 10)
	f.status.Account.BLS12381Ready = false
	if _, _, _, err := validateAddStakePreflight(&f.status, "100", io.Discard); err == nil || !strings.Contains(err.Error(), "BLS12-381") {
		t.Fatalf("Phase B without BLS12381Ready must fail: %v", err)
	}

	                                                                                     
	f.status.ChainID = "50120"
	f.status.ObservedHeight = "100"
	f.status.ObservedBlockID = "block-100-abc"
	f.status.Account.BLS12381Ready = true
	f.status.Liveness.State = "probation"
	code, res, stderr := f.exec("--amount", "30000000000")                              
	if code != 0 || res.Outcome != "add_stake_confirmed" {
		t.Fatalf("probation miner over 320 FB should succeed with note: code=%d res=%+v", code, res)
	}
	if !strings.Contains(stderr, "capped at 10") {
		t.Fatalf("expected consensus weight cap note in stderr, got: %s", stderr)
	}
}

func TestReadAddStakeAttemptRejectsTampering(t *testing.T) {
	f := newAddStakeFixture(t, "8")
	km := f.km
	dir := t.TempDir()
	path := filepath.Join(dir, "add-stake.json")

	                                                 
	tx := &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: &pb.MinerTx{
		Base:     registrationBase(km.GetAddress(), 1, 50120, km.PublicKeyBytes(), "1000"),
		Op:       pb.OrderOp_ADD,
		Amount:   "100000000",
		Endpoint: "203.0.113.99:19000",
	}}}
	txID, err := txverify.SignWithKeyManager(tx, km)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := proto.Marshal(tx)
	bad := addStakeAttempt{
		Version: 1, Kind: "miner_add_stake", Address: km.GetAddress(), ChainID: 50120,
		Nonce: 1, Amount: "100000000", Fee: "1000", TxID: txID,
		RawTx: base64.StdEncoding.EncodeToString(raw), CreatedAt: "2026-12-26T00:00:00Z",
	}
	if err := persistAtomicJSON0600(path, bad, ".tmp-*"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readAddStakeAttempt(path, km.GetAddress(), 50120); err == nil {
		t.Fatal("journal carrying endpoint must be rejected")
	}

	                                 
	if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"version":1,"kind":"miner_add_stake","address":%q,"chain_id":50120,"nonce":1,"amount":"100","fee":"1000","tx_id":"x","raw_tx":"AA==","created_at":"t","extra":1}`, km.GetAddress())), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readAddStakeAttempt(path, km.GetAddress(), 50120); err == nil {
		t.Fatal("unknown JSON field must be rejected")
	}

	                                          
	clean, _, err := newAddStakeAttempt(km, 50120, 2, "100000000", "1000")
	if err != nil {
		t.Fatal(err)
	}
	clean.Confirmation = &addStakeConfirmation{Status: "PENDING", ReceiptHeight: "10", ObservedHeight: "11", ObservedBlockID: "block-11-x"}
	if err := persistAtomicJSON0600(path, clean, ".tmp-*"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readAddStakeAttempt(path, km.GetAddress(), 50120); err == nil {
		t.Fatal("invalid confirmation status must be rejected")
	}
}
