package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"dex/minerlifecycle"
	"dex/nodekey"
	"dex/pb"
	"dex/txverify"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

                                                                              
                                                                              
type lifecycleOptions struct {
	command, configPath, nodeURL, token, endpoint, address, stateFile, keystore, fee, txID string
	chainID                                                                                uint64
	privateFD, passwordFD                                                                  int
	json, watch                                                                            bool
	wait                                                                                   time.Duration
}

type exitAttempt struct {
	Version      int               `json:"version"`
	Kind         string            `json:"kind"`
	Address      string            `json:"address"`
	ChainID      uint64            `json:"chain_id"`
	Nonce        uint64            `json:"nonce"`
	Fee          string            `json:"fee"`
	TxID         string            `json:"tx_id"`
	RawTx        string            `json:"raw_tx"`
	CreatedAt    string            `json:"created_at"`
	Confirmation *exitConfirmation `json:"confirmation,omitempty"`
}

                                                                           
                                                                                  
type exitConfirmation struct {
	ReceiptHeight   string `json:"receipt_height"`
	ObservedHeight  string `json:"observed_height"`
	ObservedBlockID string `json:"observed_block_id"`
}

type lifecycleResult struct {
	Command           string                 `json:"command"`
	Outcome           string                 `json:"outcome"`
	TxID              string                 `json:"tx_id,omitempty"`
	Status            *minerlifecycle.Status `json:"status,omitempty"`
	Error             string                 `json:"error,omitempty"`
	LocalConfirmation *exitConfirmation      `json:"local_confirmation,omitempty"`
}

type lifecycleRunner struct {
	client       *http.Client
	loadKey      func(lifecycleOptions) (*utils.KeyManager, error)
	pollInterval time.Duration
}

func lifecycleMain(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return newLifecycleRunner().run(ctx, args, os.Stdout, os.Stderr)
}

func newLifecycleRunner() lifecycleRunner {
	return lifecycleRunner{
		client:       localHTTPClient(),
		loadKey:      loadLifecycleKey,
		pollInterval: 3 * time.Second,
	}
}

func parseLifecycleOptions(args []string, stderr io.Writer) (lifecycleOptions, error) {
	o := lifecycleOptions{privateFD: -1, passwordFD: -1}
	if len(args) == 0 || (args[0] != "status" && args[0] != "exit") {
		return o, fmt.Errorf("use status or exit")
	}
	o.command = args[0]
	fs := flag.NewFlagSet("miner-register "+o.command, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.configPath, "config", "", "local miner configuration (default DEX_MINER_CONFIG or ./miner-cli.json)")
	fs.StringVar(&o.address, "address", "", "optional expected miner hot address; defaults to local config")
	fs.Uint64Var(&o.chainID, "expected-chain-id", 0, "optional expected chain ID; defaults to local config")
	fs.StringVar(&o.stateFile, "state-file", "", "exit journal; defaults to the local miner state directory")
	fs.BoolVar(&o.json, "json", false, "write one JSON result to stdout; progress goes to stderr")
	fs.DurationVar(&o.wait, "wait", 2*time.Minute, "exit confirmation/watch duration; exit 0 submits without waiting, watch 0 runs until interrupted")
	if o.command == "status" {
		fs.StringVar(&o.txID, "tx-id", "", "query a specific finalized transaction receipt instead of the default exit journal")
		fs.BoolVar(&o.watch, "watch", false, "refresh every 3 seconds until --wait or Ctrl-C")
	} else {
		fs.StringVar(&o.keystore, "keystore", "", "encrypted Geth V3 hot-key file; password prompted without echo")
		fs.IntVar(&o.passwordFD, "password-fd", -1, "optional inherited passphrase descriptor >=3 for --keystore")
		fs.IntVar(&o.privateFD, "private-key-fd", -1, "inherited hot-key descriptor >=3; mutually exclusive with --keystore")
		fs.StringVar(&o.fee, "fee", "1000", "runtime fee in raw FB units")
	}
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: miner-register "+o.command+" [--config miner-cli.json] [options]")
		fs.PrintDefaults()
		fmt.Fprintln(stderr, "An exit never stops the node. Repeat exit with the same --state-file to reconcile/retry the exact transaction; use status with that file to inspect progress without a key.")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return o, err
	}
	if fs.NArg() != 0 {
		return o, fmt.Errorf("unexpected positional arguments")
	}
	if err := loadLocalOptions(&o); err != nil {
		return o, err
	}
	if !canonicalLifecycleAddress(o.address) {
		return o, fmt.Errorf("--address must be a canonical lowercase 0x hot address")
	}
	if !minerlifecycle.ValidTxID(o.txID) {
		return o, fmt.Errorf("invalid --tx-id")
	}
	if o.wait < 0 {
		return o, fmt.Errorf("--wait must not be negative")
	}
	if o.command == "exit" {
		if err := validateSigningOptions(o); err != nil {
			return o, err
		}
		fee, ok := new(big.Int).SetString(o.fee, 10)
		if !ok || fee.Sign() < 0 || fee.String() != o.fee || len(o.fee) > 78 {
			return o, fmt.Errorf("--fee must be a canonical nonnegative integer")
		}
	}
	return o, nil
}

func canonicalLifecycleAddress(address string) bool {
	if len(address) != 42 || !strings.HasPrefix(address, "0x") {
		return false
	}
	for _, c := range address[2:] {
		if !(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (runner lifecycleRunner) run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	o, err := parseLifecycleOptions(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	result := lifecycleResult{Command: o.command}
	code := 1
	if err == nil {
		if o.command == "status" {
			result, code, err = runner.status(ctx, o, stderr)
		} else {
			result, code, err = runner.exit(ctx, o, stderr)
		}
	}
	if err != nil {
		result.Error = err.Error()
		if result.Outcome == "" {
			result.Outcome = "error"
		}
	}
	if o.json {
		if encodeErr := json.NewEncoder(stdout).Encode(result); encodeErr != nil {
			fmt.Fprintln(stderr, encodeErr)
			return 1
		}
	} else {
		printLifecycleResult(stdout, result)
	}
	return code
}

func (runner lifecycleRunner) status(ctx context.Context, o lifecycleOptions, stderr io.Writer) (lifecycleResult, int, error) {
	result := lifecycleResult{Command: o.command, Outcome: "status", TxID: o.txID}
	if o.stateFile != "" && o.txID == "" {
		attempt, _, err := readExitAttempt(o.stateFile, o.address, o.chainID)
		if err != nil {
			return result, 1, err
		}
		if attempt != nil {
			result.TxID = attempt.TxID
			result.LocalConfirmation = attempt.Confirmation
			o.chainID = attempt.ChainID
		}
	}
	if o.watch && o.wait > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.wait)
		defer cancel()
	}
	for {
		status, err := runner.fetchStatus(ctx, o, result.TxID)
		if err != nil {
			if ctx.Err() != nil && result.Status != nil {
				return result, 0, nil
			}
			return result, 1, err
		}
		result.Status = status
		if !o.watch {
			return result, 0, nil
		}
		fmt.Fprintf(stderr, "height=%s phase=%s custody_duties=%d locked=%s consistent=%t\n", status.ObservedHeight, status.Exit.Phase, len(status.Custody.Duties), status.Account.MinerLocked, status.Consistent)
		if err := waitLifecyclePoll(ctx, runner.pollInterval); err != nil {
			return result, 0, nil
		}
	}
}

func (runner lifecycleRunner) exit(ctx context.Context, o lifecycleOptions, stderr io.Writer) (lifecycleResult, int, error) {
	result := lifecycleResult{Command: o.command}
	lock, err := lockRegistrationAttempt(o.stateFile)
	if err != nil {
		return result, 1, fmt.Errorf("lock exit journal: %w", err)
	}
	defer lock.Unlock()
	attempt, raw, err := readExitAttempt(o.stateFile, o.address, o.chainID)
	if err != nil {
		return result, 1, err
	}
	if attempt != nil {
		result.TxID = attempt.TxID
		result.LocalConfirmation = attempt.Confirmation
	}
	status, err := runner.fetchStatus(ctx, o, result.TxID)
	if err != nil {
		return result, 1, err
	}
	result.Status = status
	shouldSubmit := true
	if attempt != nil {
		done, err := reconcileExit(status, *attempt)
		if err != nil {
			return result, 1, err
		}
		if done {
			if err := finishExitConfirmation(o.stateFile, attempt, status, &result); err != nil {
				return result, 1, err
			}
			return result, 0, nil
		}
		if !status.Consistent || !status.Custody.Complete || status.Receipt == nil || status.Receipt.State == "unavailable" {
			shouldSubmit = false
			fmt.Fprintf(stderr, "Recorded transaction tx_id=%s is not yet verifiable; waiting without resubmitting.\n", attempt.TxID)
		}
	} else {
		if !status.Consistent || !status.Custody.Complete {
			return result, 1, fmt.Errorf("authoritative miner/custody state is not consistent; no transaction was signed")
		}
		if !status.Account.IsMiner {
			if status.Exit.Phase == "exit_pending" || status.Account.MinerLocked == "0" {
				result.Outcome = "already_not_mining"
				return result, 0, nil
			}
			return result, 1, fmt.Errorf("account is not mining but still has unexplained locked stake; inspect status")
		}
		if !status.Account.Exists {
			return result, 1, fmt.Errorf("miner account does not exist")
		}
		for _, duty := range status.Custody.Duties {
			if duty.BlocksExit {
				return result, 1, fmt.Errorf("exit is blocked by %s: chain=%s vault=%s epoch=%s", duty.Kind, duty.Chain, duty.VaultID, duty.EpochID)
			}
		}
		nonce, _, err := statusNonce(status)
		if err != nil {
			return result, 1, err
		}

		locked, ok := new(big.Int).SetString(status.Account.MinerLocked, 10)
		if !ok || locked.Sign() <= 0 {
			return result, 1, fmt.Errorf("miner has no positive locked stake")
		}
		km, err := runner.loadKey(o)
		if err != nil {
			return result, 1, err
		}
		if km.GetAddress() != o.address {
			return result, 1, fmt.Errorf("signing key does not match --address")
		}
		attempt, raw, err = newExitAttempt(km, o.chainID, nonce, o.fee)
		if err != nil {
			return result, 1, err
		}
		if err := writeExitAttempt(o.stateFile, *attempt); err != nil {
			return result, 1, fmt.Errorf("persist signed exit before submit: %w", err)
		}
		result.TxID = attempt.TxID
	}
	                                                                         
	                                                                           
	if shouldSubmit {
		if err := submit(ctx, runner.client, o.nodeURL, o.token, raw); err != nil {
			fmt.Fprintf(stderr, "Submission result uncertain for tx_id=%s: %v; preserving the signed journal.\n", attempt.TxID, err)
		} else {
			fmt.Fprintf(stderr, "Exit submitted: tx_id=%s. Waiting for finalized receipt; node keeps running.\n", attempt.TxID)
		}
	}
	result.Outcome = "pending"
	if o.wait == 0 {
		return result, 2, nil
	}
	waitCtx, cancel := context.WithTimeout(ctx, o.wait)
	defer cancel()
	for {
		status, err := runner.fetchStatus(waitCtx, o, attempt.TxID)
		if err == nil {
			result.Status = status
			done, reconcileErr := reconcileExit(status, *attempt)
			if reconcileErr != nil {
				result.Outcome = "error"
				return result, 1, reconcileErr
			}
			if done {
				if err := finishExitConfirmation(o.stateFile, attempt, status, &result); err != nil {
					return result, 1, err
				}
				return result, 0, nil
			}
		} else if waitCtx.Err() == nil {
			fmt.Fprintf(stderr, "Waiting for tx_id=%s: %v\n", attempt.TxID, err)
		}
		if waitLifecyclePoll(waitCtx, runner.pollInterval) != nil {
			return result, 2, fmt.Errorf("confirmation is still pending; rerun exit with the same --state-file, or use status --state-file to query without a key")
		}
	}
}

func reconcileExit(s *minerlifecycle.Status, attempt exitAttempt) (bool, error) {
	if s.Receipt == nil || s.Receipt.TxID != attempt.TxID {
		return false, fmt.Errorf("missing or mismatched transaction receipt response")
	}
	if !s.Consistent || !s.Custody.Complete {
		return false, nil
	}
	if attempt.Confirmation != nil && (s.Receipt.State == "unavailable" || s.Receipt.State == "not_found") {
		                                                                          
		if s.Account.IsMiner {
			return false, fmt.Errorf("previously confirmed exit belongs to an older mining lifecycle; use a separate journal")
		}
		height, err := parseLifecycleUint("recorded receipt height", attempt.Confirmation.ReceiptHeight)
		observed, observedErr := parseLifecycleUint("observed height", s.ObservedHeight)
		nonce, nonceErr := parseLifecycleUint("finalized nonce", s.Account.FinalizedNonce)
		if err != nil || observedErr != nil || nonceErr != nil || height > observed || nonce <= attempt.Nonce || !s.Account.Exists {
			return false, fmt.Errorf("current finalized state does not substantiate the recorded past exit; journal retained")
		}
		if s.Exit.Phase == "exit_pending" && s.Exit.ExitHeight == attempt.Confirmation.ReceiptHeight {
			return true, nil
		}
		if s.Exit.Phase == "not_mining" && s.Account.MinerLocked == "0" {
			return true, nil
		}
		return false, fmt.Errorf("current exit state belongs to another lifecycle or is unknown; old confirmation retained")
	}
	if s.Receipt.State == "unavailable" {
		return false, nil
	}
	switch s.Receipt.State {
	case "finalized":
		if s.Receipt.Status != "SUCCEED" {
			return false, fmt.Errorf("exit transaction finalized with status %s: %s; journal retained", s.Receipt.Status, s.Receipt.Error)
		}
		h, err := parseLifecycleUint("receipt height", s.Receipt.BlockHeight)
		observed, observedErr := parseLifecycleUint("observed height", s.ObservedHeight)
		if err != nil || observedErr != nil || h == 0 || h > observed {
			return false, fmt.Errorf("receipt is not at an observed finalized height")
		}
		if attempt.Confirmation != nil && attempt.Confirmation.ReceiptHeight != s.Receipt.BlockHeight {
			return false, fmt.Errorf("receipt height conflicts with the locally recorded confirmation")
		}
		if s.Account.IsMiner {
			return false, fmt.Errorf("old exit receipt exists but this account is mining again; retain the old journal and use a separate journal for the new lifecycle")
		}
		if s.Exit.Phase != "exit_pending" && s.Exit.Phase != "not_mining" {
			return false, fmt.Errorf("successful exit receipt does not match current exit state")
		}
		if s.Exit.Phase == "exit_pending" && s.Exit.ExitHeight != s.Receipt.BlockHeight {
			return false, fmt.Errorf("current exit belongs to a different miner lifecycle than the journal receipt; retain this historical journal and query the current exit separately")
		}
		return true, nil
	case "not_found":
		nonce, err := parseLifecycleUint("finalized nonce", s.Account.FinalizedNonce)
		if err != nil {
			return false, err
		}
		if nonce > attempt.Nonce {
			return false, fmt.Errorf("recorded nonce %d has been consumed but its finalized receipt is unavailable; outcome unknown, journal retained", attempt.Nonce)
		}
		return false, nil
	default:
		return false, fmt.Errorf("unsupported receipt state %q", s.Receipt.State)
	}
}

func (runner lifecycleRunner) fetchStatus(ctx context.Context, o lifecycleOptions, txID string) (*minerlifecycle.Status, error) {
	query := url.Values{"address": {o.address}}
	if txID != "" {
		query.Set("tx_id", txID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.nodeURL+"/miner/status?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+o.token)
	response, err := runner.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("query miner status: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("miner status HTTP %d", response.StatusCode)
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 4<<20))
	var status minerlifecycle.Status
	if err := decoder.Decode(&status); err != nil {
		return nil, fmt.Errorf("decode miner status: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("miner status must contain one JSON value")
	}
	if status.Error != "" {
		return nil, fmt.Errorf("miner status: %s", status.Error)
	}
	if status.SchemaVersion != 1 || status.Address != o.address || status.NodeAddress != o.address {
		return nil, fmt.Errorf("miner status schema/address mismatch")
	}
	chainID, err := parseLifecycleUint("chain ID", status.ChainID)
	if err != nil || chainID == 0 || (o.chainID != 0 && chainID != o.chainID) {
		return nil, fmt.Errorf("miner status chain ID does not match expected network")
	}
	if txID != "" && (status.Receipt == nil || status.Receipt.TxID != txID) {
		return nil, fmt.Errorf("miner status did not return the requested receipt")
	}
	return &status, nil
}

func parseLifecycleUint(name, value string) (uint64, error) {
	n, err := strconv.ParseUint(value, 10, 64)
	if err != nil || strconv.FormatUint(n, 10) != value {
		return 0, fmt.Errorf("invalid %s", name)
	}
	return n, nil
}

func waitLifecyclePoll(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func loadLifecycleKey(o lifecycleOptions) (*utils.KeyManager, error) {
	km := utils.NewKeyManager()
	if o.keystore != "" {
		var password []byte
		var err error
		if o.passwordFD != -1 {
			password, err = nodekey.ReadPassphraseFD(o.passwordFD)
		} else {
			password, err = nodekey.ReadPassphraseTTY("Miner keystore passphrase: ")
		}
		if err != nil {
			return nil, err
		}
		defer nodekey.Wipe(password)
		raw, err := nodekey.ReadEncryptedFile(o.keystore, password)
		if err != nil {
			return nil, fmt.Errorf("unlock miner keystore: %w", err)
		}
		defer nodekey.Wipe(raw)
		if err := km.InitKeyBytes(raw); err != nil {
			return nil, fmt.Errorf("invalid miner key")
		}
	} else {
		if o.privateFD < 3 {
			return nil, fmt.Errorf("signing requires a configured keystore, --keystore, or --private-key-fd >=3")
		}
		secret, err := readSecretFD(o.privateFD)
		if err != nil {
			return nil, err
		}
		if err := km.InitKey(secret); err != nil {
			return nil, fmt.Errorf("invalid miner key")
		}
	}
	return km, nil
}

func newExitAttempt(km *utils.KeyManager, chainID, nonce uint64, fee string) (*exitAttempt, []byte, error) {
	tx := &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: &pb.MinerTx{Base: registrationBase(km.GetAddress(), nonce, chainID, km.PublicKeyBytes(), fee), Op: pb.OrderOp_REMOVE}}}
	txID, err := txverify.SignWithKeyManager(tx, km)
	if err != nil {
		return nil, nil, err
	}
	raw, err := proto.Marshal(tx)
	if err != nil {
		return nil, nil, err
	}
	attempt := &exitAttempt{Version: 1, Kind: "miner_exit", Address: km.GetAddress(), ChainID: chainID, Nonce: nonce, Fee: fee, TxID: txID, RawTx: base64.StdEncoding.EncodeToString(raw), CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	return attempt, raw, nil
}

func readExitAttempt(path, address string, chainID uint64) (*exitAttempt, []byte, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 16384 {
		return nil, nil, fmt.Errorf("exit journal must be a regular, non-symlink file of at most 16 KiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	decoder := json.NewDecoder(io.LimitReader(f, 16385))
	decoder.DisallowUnknownFields()
	var a exitAttempt
	if err := decoder.Decode(&a); err != nil {
		return nil, nil, fmt.Errorf("invalid exit journal: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, nil, fmt.Errorf("exit journal must contain one JSON object")
	}
	if a.Version != 1 || a.Kind != "miner_exit" || a.Address != address || a.ChainID == 0 || (chainID != 0 && a.ChainID != chainID) {
		return nil, nil, fmt.Errorf("exit journal identity, chain, or kind mismatch")
	}
	if err := validateExitConfirmation(a.Confirmation); err != nil {
		return nil, nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(a.RawTx)
	if err != nil || len(raw) == 0 {
		return nil, nil, fmt.Errorf("invalid recorded transaction encoding")
	}
	var tx pb.AnyTx
	if err := proto.Unmarshal(raw, &tx); err != nil {
		return nil, nil, fmt.Errorf("invalid recorded transaction")
	}
	if err := txverify.Verify(&tx, a.ChainID); err != nil {
		return nil, nil, fmt.Errorf("recorded transaction signature is invalid: %w", err)
	}
	m := tx.GetMinerTx()
	if m == nil || m.Base == nil || m.Op != pb.OrderOp_REMOVE || m.Base.TxId != a.TxID || tx.GetTxId() != a.TxID || m.Base.FromAddress != a.Address || m.Base.ChainId != a.ChainID || m.Base.Nonce != a.Nonce || m.Base.Fee != a.Fee || m.Amount != "" || m.MinerAddress != "" || m.RewardAddress != "" || m.Endpoint != "" || len(m.BlsPublicKey) != 0 || len(m.BlsProof) != 0 || m.Base.ExecutedHeight != 0 || m.Base.TargetHeight != 0 || m.Base.OnlyProposer != "" || m.Base.WalletValidUntilHeight != 0 || m.Base.Status != pb.Status_PENDING || m.Base.StatusText != "" {
		return nil, nil, fmt.Errorf("recorded transaction does not match immutable exit intent")
	}
	return &a, raw, nil
}

func finishExitConfirmation(path string, attempt *exitAttempt, status *minerlifecycle.Status, result *lifecycleResult) error {
	if status.Receipt.State != "finalized" {
		result.Outcome = "exit_previously_confirmed"
		result.LocalConfirmation = attempt.Confirmation
		return nil
	}
	if attempt.Confirmation == nil {
		updated := *attempt
		updated.Confirmation = &exitConfirmation{ReceiptHeight: status.Receipt.BlockHeight, ObservedHeight: status.ObservedHeight, ObservedBlockID: status.ObservedBlockID}
		if err := validateExitConfirmation(updated.Confirmation); err != nil {
			return err
		}
		if err := persistExitAttempt(path, updated); err != nil {
			return fmt.Errorf("exit succeeded but saving its local confirmation failed: %w", err)
		}
		*attempt = updated
	}
	result.Outcome, result.LocalConfirmation = "exit_confirmed", attempt.Confirmation
	return nil
}

func validateExitConfirmation(c *exitConfirmation) error {
	if c == nil {
		return nil
	}
	h, err := parseLifecycleUint("local receipt height", c.ReceiptHeight)
	observed, observedErr := parseLifecycleUint("local observed height", c.ObservedHeight)
	if err != nil || observedErr != nil || h == 0 || h > observed || len(c.ObservedBlockID) > 512 || !strings.HasPrefix(c.ObservedBlockID, "block-"+c.ObservedHeight+"-") {
		return fmt.Errorf("invalid local confirmation metadata in exit journal")
	}
	return nil
}

func writeExitAttempt(path string, attempt exitAttempt) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("exit journal already exists; never overwrite an earlier attempt")
	} else if !os.IsNotExist(err) {
		return err
	}
	return persistExitAttempt(path, attempt)
}

                                                                             
                                                                               
func persistExitAttempt(path string, attempt exitAttempt) error {
	dir := filepath.Dir(filepath.Clean(path))
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("exit journal parent must be a real existing directory")
	}
	raw, err := json.MarshalIndent(attempt, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".miner-exit-*")
	if err != nil {
		return err
	}
	temporary := f.Name()
	defer os.Remove(temporary)
	defer f.Close()
	if err = f.Chmod(0600); err != nil {
		return err
	}
	if _, err = f.Write(append(raw, '\n')); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(temporary, path); err != nil {
		return err
	}
	return syncParentDirectory(path)
}

func printLifecycleResult(w io.Writer, result lifecycleResult) {
	fmt.Fprintf(w, "%s: %s\n", result.Command, result.Outcome)
	if result.TxID != "" {
		fmt.Fprintf(w, "Transaction: %s\n", result.TxID)
	}
	if c := result.LocalConfirmation; c != nil {
		fmt.Fprintf(w, "Local record: success previously observed at receipt height %s (observed tip %s). This is not a newly retrieved on-chain receipt.\n", c.ReceiptHeight, c.ObservedHeight)
	}
	if s := result.Status; s != nil {
		fmt.Fprintf(w, "Miner: %s | chain: %s | finalized height: %s | consistent: %t\n", s.Address, s.ChainID, s.ObservedHeight, s.Consistent)
		fmt.Fprintf(w, "Mining: %t | exit: %s | locked principal (raw FB): %s\n", s.Account.IsMiner, s.Exit.Phase, s.Account.MinerLocked)
		if s.Exit.ExitHeight != "" {
			fmt.Fprintf(w, "Exit height: %s | earliest principal release: %s | freeze blocks remaining: %s\n", s.Exit.ExitHeight, s.Exit.EarliestReleaseHeight, s.Exit.RemainingFreezeBlocks)
		}
		if s.Account.RewardAddress != "" {
			fmt.Fprintf(w, "Fixed payout address: %s\n", s.Account.RewardAddress)
		}
		for _, b := range s.Exit.Blockers {
			fmt.Fprintf(w, "Principal release blocker: %s (%s)\n", b.Message, b.Code)
		}
		for _, d := range s.Custody.Duties {
			fmt.Fprintf(w, "Custody duty: %s chain=%s vault=%s epoch=%s review_height=%s\n", d.Kind, d.Chain, d.VaultID, d.EpochID, d.ReviewHeight)
		}
		if !s.Consistent || !s.Custody.Complete || s.Exit.Phase == "unknown" {
			fmt.Fprintln(w, "Mining and custody state is not confirmed; keep the node running until it can be verified.")
		} else if s.Account.IsMiner || len(s.Custody.Duties) != 0 {
			fmt.Fprintln(w, "Mining or custody duties remain; keep the node running.")
		} else if !s.Account.Exists && s.Exit.Phase == "not_registered" {
			fmt.Fprintln(w, "This address is not registered as a miner on this network; no custody duties were found. Other roles were not checked; this command does not stop the process.")
		} else if s.MiningAndCustodyClear {
			fmt.Fprintln(w, "Mining and custody duties are clear. Other roles (such as Guardian or witness) were not checked; this command does not stop the process.")
		} else {
			fmt.Fprintln(w, "Mining and custody clearance is not confirmed; keep the node running until it can be verified.")
		}
		if s.Receipt != nil {
			fmt.Fprintf(w, "Receipt: %s %s %s\n", s.Receipt.State, s.Receipt.Status, s.Receipt.Error)
		}
		for _, warning := range s.Warnings {
			fmt.Fprintf(w, "State note: %s\n", warning)
		}
	}
	if result.Error != "" {
		fmt.Fprintf(w, "Error: %s\n", result.Error)
	}
}
