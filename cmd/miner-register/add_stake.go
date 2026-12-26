package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"dex/minerlifecycle"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

type addStakeOptions struct {
	lifecycleOptions
	amount             string
	resubmitUnresolved bool
}

type addStakeAttempt struct {
	Version      int                   `json:"version"`
	Kind         string                `json:"kind"`
	Address      string                `json:"address"`
	ChainID      uint64                `json:"chain_id"`
	Nonce        uint64                `json:"nonce"`
	Amount       string                `json:"amount"`
	Fee          string                `json:"fee"`
	TxID         string                `json:"tx_id"`
	RawTx        string                `json:"raw_tx"`
	CreatedAt    string                `json:"created_at"`
	Confirmation *addStakeConfirmation `json:"confirmation,omitempty"`
}

                                                                                             
type addStakeConfirmation struct {
	Status          string `json:"status"`
	ReceiptHeight   string `json:"receipt_height"`
	ObservedHeight  string `json:"observed_height"`
	ObservedBlockID string `json:"observed_block_id"`
}

type addStakeResult struct {
	Command           string                 `json:"command"`
	Outcome           string                 `json:"outcome"`
	Amount            string                 `json:"amount,omitempty"`
	TxID              string                 `json:"tx_id,omitempty"`
	Status            *minerlifecycle.Status `json:"status,omitempty"`
	LocalConfirmation *addStakeConfirmation  `json:"local_confirmation,omitempty"`
	Error             string                 `json:"error,omitempty"`
}

func addStakeMain(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return newLifecycleRunner().runAddStake(ctx, args, os.Stdout, os.Stderr)
}

func parseAddStakeOptions(args []string, stderr io.Writer) (addStakeOptions, error) {
	o := addStakeOptions{lifecycleOptions: lifecycleOptions{command: "add-stake", privateFD: -1, passwordFD: -1}}
	if len(args) == 0 || args[0] != "add-stake" {
		return o, fmt.Errorf("use add-stake")
	}
	fs := flag.NewFlagSet("miner-register add-stake", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.configPath, "config", "", "local miner configuration (default DEX_MINER_CONFIG or ./miner-cli.json)")
	fs.StringVar(&o.address, "address", "", "optional expected miner hot address; defaults to local config")
	fs.Uint64Var(&o.chainID, "expected-chain-id", 0, "optional expected chain ID; defaults to local config")
	fs.StringVar(&o.stateFile, "state-file", "", "add-stake journal; defaults to <state_dir>/add-stake.json")
	fs.StringVar(&o.keystore, "keystore", "", "encrypted Geth V3 hot-key file; password prompted without echo")
	fs.IntVar(&o.passwordFD, "password-fd", -1, "optional inherited passphrase descriptor >=3 for --keystore")
	fs.IntVar(&o.privateFD, "private-key-fd", -1, "inherited hot-key descriptor >=3; mutually exclusive with --keystore")
	fs.StringVar(&o.amount, "amount", "", "raw FB amount to add (positive integer, 1 FB = 100000000 raw)")
	fs.StringVar(&o.fee, "fee", strconv.FormatInt(protocol.MinRuntimeFeeRaw, 10), "runtime fee in raw FB units")
	fs.BoolVar(&o.resubmitUnresolved, "resubmit-unresolved", false, "resubmit the exact unresolved signed transaction recorded in --state-file")
	fs.BoolVar(&o.json, "json", false, "write one JSON result to stdout; progress goes to stderr")
	fs.DurationVar(&o.wait, "wait", 2*time.Minute, "confirmation duration; 0 submits without waiting")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: miner-register add-stake --amount <raw> [--config miner-cli.json] [options]")
		fs.PrintDefaults()
		fmt.Fprintln(stderr, "Tops up locked stake for an already registered 0x miner using raw FB units (8 decimals).")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return o, err
	}
	if fs.NArg() != 0 {
		return o, fmt.Errorf("unexpected positional arguments")
	}
	if err := loadLocalOptions(&o.lifecycleOptions); err != nil {
		return o, err
	}
	if !canonicalLifecycleAddress(o.address) {
		return o, fmt.Errorf("--address must be a canonical lowercase 0x hot address")
	}
	if _, err := parsePositiveUint64Strict("amount", o.amount); err != nil {
		return o, err
	}
	if err := validateCanonicalFee(o.fee); err != nil {
		return o, err
	}
	if err := validateSigningOptions(o.lifecycleOptions); err != nil {
		return o, err
	}
	if o.wait < 0 {
		return o, fmt.Errorf("--wait must not be negative")
	}
	if strings.TrimSpace(o.stateFile) == "" {
		return o, fmt.Errorf("--state-file is required")
	}
	return o, nil
}

func (runner lifecycleRunner) runAddStake(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	o, err := parseAddStakeOptions(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	result := addStakeResult{Command: "add-stake", Amount: o.amount}
	code := 1
	if err == nil {
		result, code, err = runner.addStake(ctx, o, stderr)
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
		printAddStakeResult(stdout, result)
	}
	return code
}

func (runner lifecycleRunner) addStake(ctx context.Context, o addStakeOptions, stderr io.Writer) (addStakeResult, int, error) {
	result := addStakeResult{Command: "add-stake", Amount: o.amount}
	lock, err := lockRegistrationAttempt(o.stateFile)
	if err != nil {
		return result, 1, fmt.Errorf("lock add-stake journal: %w", err)
	}
	defer lock.Unlock()

	prev, prevRaw, err := readAddStakeAttempt(o.stateFile, o.address, o.chainID)
	if err != nil {
		return result, 1, err
	}
	if prev == nil && o.resubmitUnresolved {
		return result, 1, fmt.Errorf("no unresolved add-stake attempt exists in %s", o.stateFile)
	}

	var attempt *addStakeAttempt
	var raw []byte
	shouldSubmit := true

	if prev != nil && prev.Confirmation == nil {
		                                                                                                  
		result.TxID, result.Amount = prev.TxID, prev.Amount
		status, err := runner.fetchStatus(ctx, o.lifecycleOptions, prev.TxID)
		if err != nil {
			return result, 1, err
		}
		result.Status = status
		done, finalizeErr := reconcileAddStake(status, *prev)
		if finalizeErr != nil {
			return result, 1, finalizeErr
		}
		if done {
			if err := saveAddStakeConfirmation(o.stateFile, prev, status, &result); err != nil {
				return result, 1, err
			}
			matches := prev.Amount == o.amount && prev.Fee == o.fee && !o.resubmitUnresolved
			if status.Receipt.Status == "SUCCEED" && matches {
				return result, 0, nil
			}
			if status.Receipt.Status == "SUCCEED" {
				return result, 1, fmt.Errorf("previous add-stake tx_id=%s succeeded; new request (amount=%s fee=%s) was not submitted, rerun add-stake", prev.TxID, o.amount, o.fee)
			}
			return result, 1, fmt.Errorf("previous add-stake tx_id=%s finalized with status FAILED: %s; rerun add-stake to submit a new attempt", prev.TxID, status.Receipt.Error)
		}
		if !status.Consistent || status.Receipt == nil || status.Receipt.State == "unavailable" {
			return result, 1, fmt.Errorf("unresolved tx_id=%s is not verifiable; journal retained without resubmitting", prev.TxID)
		}
		if !o.resubmitUnresolved {
			return result, 1, fmt.Errorf("unresolved tx_id=%s is already recorded; inspect it before using --resubmit-unresolved", prev.TxID)
		}
		if prev.Amount != o.amount || prev.Fee != o.fee {
			return result, 1, fmt.Errorf("state file %s belongs to a different immutable add-stake intent (amount=%s fee=%s)", o.stateFile, prev.Amount, prev.Fee)
		}
		attempt, raw = prev, prevRaw
	} else {
		                                                                                                                 
		if o.resubmitUnresolved {
			return result, 1, fmt.Errorf("recorded tx_id=%s is already confirmed (%s); cannot resubmit", prev.TxID, prev.Confirmation.Status)
		}
		queryTxID := ""
		if prev != nil {
			queryTxID = prev.TxID
		}
		status, err := runner.fetchStatus(ctx, o.lifecycleOptions, queryTxID)
		if err != nil {
			return result, 1, err
		}
		result.Status = status
		if prev != nil {
			if err := verifyConfirmedAddStakeHistory(status, *prev); err != nil {
				return result, 1, err
			}
		}
		nonce, chainID, totalAfter, err := validateAddStakePreflight(status, o.amount, stderr)
		if err != nil {
			return result, 1, err
		}
		if o.chainID != 0 && chainID != o.chainID {
			return result, 1, fmt.Errorf("local node chain ID %d does not match expected chain ID %d", chainID, o.chainID)
		}
		km, err := runner.loadKey(o.lifecycleOptions)
		if err != nil {
			return result, 1, fmt.Errorf("load signing key: %w", err)
		}
		if km.GetAddress() != o.address {
			return result, 1, fmt.Errorf("signing key does not match --address")
		}
		attempt, raw, err = newAddStakeAttempt(km, chainID, nonce, o.amount, o.fee)
		if err != nil {
			return result, 1, err
		}
		if prev != nil {
			if err := persistAtomicJSON0600(o.stateFile+".prev", prev, ".miner-add-stake-prev-*"); err != nil {
				return result, 1, fmt.Errorf("backup previous confirmed add-stake journal: %w", err)
			}
		}
		if err := persistAtomicJSON0600(o.stateFile, attempt, ".miner-add-stake-*"); err != nil {
			return result, 1, fmt.Errorf("persist signed add-stake before submit: %w", err)
		}
		result.TxID = attempt.TxID
		fmt.Fprintf(stderr, "Prepared add-stake: +%s (%s) -> expected total %s (%s)\n", o.amount, formatRawFB(parseUint64Unchecked(o.amount)), strconv.FormatUint(totalAfter, 10), formatRawFB(totalAfter))
	}

	if shouldSubmit {
		if err := submit(ctx, runner.client, o.nodeURL, o.token, raw); err != nil {
			fmt.Fprintf(stderr, "Submission result uncertain for tx_id=%s: %v; preserving the signed journal.\n", attempt.TxID, err)
		} else {
			fmt.Fprintf(stderr, "Add-stake submitted: tx_id=%s. Waiting for finalized receipt.\n", attempt.TxID)
		}
	}
	result.Outcome = "pending"
	if o.wait == 0 {
		return result, 2, nil
	}
	waitCtx, cancel := context.WithTimeout(ctx, o.wait)
	defer cancel()
	for {
		status, err := runner.fetchStatus(waitCtx, o.lifecycleOptions, attempt.TxID)
		if err == nil {
			result.Status = status
			done, reconcileErr := reconcileAddStake(status, *attempt)
			if reconcileErr != nil {
				result.Outcome = "error"
				return result, 1, reconcileErr
			}
			if done {
				if err := saveAddStakeConfirmation(o.stateFile, attempt, status, &result); err != nil {
					return result, 1, err
				}
				if status.Receipt.Status == "SUCCEED" {
					return result, 0, nil
				}
				return result, 1, fmt.Errorf("add-stake transaction finalized with status FAILED: %s", status.Receipt.Error)
			}
		} else if waitCtx.Err() == nil {
			fmt.Fprintf(stderr, "Waiting for tx_id=%s: %v\n", attempt.TxID, err)
		}
		if waitLifecyclePoll(waitCtx, runner.pollInterval) != nil {
			return result, 2, fmt.Errorf("confirmation is still pending; rerun add-stake with the same --state-file to reconcile or --resubmit-unresolved to resend")
		}
	}
}

func validateAddStakePreflight(s *minerlifecycle.Status, amountStr string, stderr io.Writer) (uint64, uint64, uint64, error) {
	if s == nil || !s.Consistent {
		return 0, 0, 0, fmt.Errorf("authoritative miner status is not consistent; no transaction was signed")
	}
	if !s.Account.Exists || !s.Account.IsMiner {
		return 0, 0, 0, fmt.Errorf("account is not an active or probation miner; use register first")
	}
	if !s.Account.MinerIdentityComplete || strings.TrimSpace(s.Account.RewardAddress) == "" {
		return 0, 0, 0, fmt.Errorf("miner public identity is incomplete; no transaction was signed")
	}
	if s.Exit.Phase != "mining" {
		return 0, 0, 0, fmt.Errorf("miner exit phase is %q, expected \"mining\"", s.Exit.Phase)
	}
	if s.Liveness == nil || s.Liveness.State == "frozen" {
		return 0, 0, 0, fmt.Errorf("miner liveness state does not allow adding stake")
	}
	observedHeight, err := parseLifecycleUint("observed height", s.ObservedHeight)
	if err != nil {
		return 0, 0, 0, err
	}
	nonce, chainID, err := statusNonce(s)
	if err != nil {
		return 0, 0, 0, err
	}
	if protocol.BLS12381BlockCryptoActive(chainID, observedHeight) && !s.Account.BLS12381Ready {
		return 0, 0, 0, fmt.Errorf("miner BLS12-381 key is not bound yet; run register-bls12381 before adding stake")
	}
	locked, err := parseLifecycleUint("miner locked stake", s.Account.MinerLocked)
	if err != nil || locked == 0 {
		return 0, 0, 0, fmt.Errorf("miner has no positive locked stake")
	}
	amount, err := parsePositiveUint64Strict("amount", amountStr)
	if err != nil {
		return 0, 0, 0, err
	}
	if amount > math.MaxUint64-locked {
		return 0, 0, 0, fmt.Errorf("total stake exceeds uint64 consensus-weight limit")
	}
	totalAfter := locked + amount
	if totalAfter < protocol.MinMinerStakeRaw {
		return 0, 0, 0, fmt.Errorf("total stake %d is below minimum %d", totalAfter, protocol.MinMinerStakeRaw)
	}
	maxWeightedStake := protocol.MaxConsensusWeight * protocol.MinMinerStakeRaw
	if totalAfter > maxWeightedStake && stderr != nil {
		fmt.Fprintf(stderr, "Note: consensus weight is capped at %d for stake >= %d raw (%s).\n", protocol.MaxConsensusWeight, maxWeightedStake, formatRawFB(maxWeightedStake))
	}
	return nonce, chainID, totalAfter, nil
}

func verifyConfirmedAddStakeHistory(s *minerlifecycle.Status, prev addStakeAttempt) error {
	if s == nil || !s.Consistent || s.Receipt == nil || s.Receipt.TxID != prev.TxID {
		return fmt.Errorf("cannot verify previous confirmed tx_id=%s; journal retained", prev.TxID)
	}
	if s.Receipt.State == "unavailable" {
		return fmt.Errorf("previous confirmed tx_id=%s receipt state is unavailable; journal retained", prev.TxID)
	}
	receiptHeight, err := parseLifecycleUint("confirmed receipt height", prev.Confirmation.ReceiptHeight)
	observed, observedErr := parseLifecycleUint("observed height", s.ObservedHeight)
	finalizedNonce, nonceErr := parseLifecycleUint("finalized nonce", s.Account.FinalizedNonce)
	if err != nil || observedErr != nil || nonceErr != nil || receiptHeight > observed || finalizedNonce <= prev.Nonce {
		return fmt.Errorf("current finalized state does not substantiate confirmed tx_id=%s; journal retained", prev.TxID)
	}
	if s.Receipt.State == "finalized" {
		if s.Receipt.Status != prev.Confirmation.Status || s.Receipt.BlockHeight != prev.Confirmation.ReceiptHeight {
			return fmt.Errorf("previous confirmed tx_id=%s conflicts with on-chain receipt (%s at %s)", prev.TxID, s.Receipt.Status, s.Receipt.BlockHeight)
		}
		return nil
	}
	if s.Receipt.State == "not_found" {
		return nil
	}
	return fmt.Errorf("unsupported receipt state %q for confirmed tx_id=%s", s.Receipt.State, prev.TxID)
}

func reconcileAddStake(s *minerlifecycle.Status, attempt addStakeAttempt) (bool, error) {
	if s.Receipt == nil || s.Receipt.TxID != attempt.TxID {
		return false, fmt.Errorf("missing or mismatched transaction receipt response")
	}
	if !s.Consistent || s.Receipt.State == "unavailable" {
		return false, nil
	}
	switch s.Receipt.State {
	case "finalized":
		if s.Receipt.Status != "SUCCEED" && s.Receipt.Status != "FAILED" {
			return false, fmt.Errorf("unexpected finalized receipt status %q for tx_id=%s", s.Receipt.Status, attempt.TxID)
		}
		h, err := parseLifecycleUint("receipt height", s.Receipt.BlockHeight)
		observed, observedErr := parseLifecycleUint("observed height", s.ObservedHeight)
		if err != nil || observedErr != nil || h == 0 || h > observed {
			return false, fmt.Errorf("receipt is not at an observed finalized height")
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

func saveAddStakeConfirmation(path string, attempt *addStakeAttempt, status *minerlifecycle.Status, result *addStakeResult) error {
	conf := &addStakeConfirmation{
		Status:          status.Receipt.Status,
		ReceiptHeight:   status.Receipt.BlockHeight,
		ObservedHeight:  status.ObservedHeight,
		ObservedBlockID: status.ObservedBlockID,
	}
	if err := validateAddStakeConfirmation(conf); err != nil {
		return err
	}
	updated := *attempt
	updated.Confirmation = conf
	if err := persistAtomicJSON0600(path, updated, ".miner-add-stake-*"); err != nil {
		return fmt.Errorf("add-stake finalized (%s) but saving local confirmation failed: %w", conf.Status, err)
	}
	*attempt = updated
	result.LocalConfirmation = conf
	if conf.Status == "SUCCEED" {
		result.Outcome = "add_stake_confirmed"
	} else {
		result.Outcome = "add_stake_failed"
	}
	return nil
}

                                                                                                             
func newAddStakeAttempt(km *utils.KeyManager, chainID, nonce uint64, amount, fee string) (*addStakeAttempt, []byte, error) {
	tx := &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: &pb.MinerTx{
		Base:   registrationBase(km.GetAddress(), nonce, chainID, km.PublicKeyBytes(), fee),
		Op:     pb.OrderOp_ADD,
		Amount: amount,
	}}}
	txID, err := txverify.SignWithKeyManager(tx, km)
	if err != nil {
		return nil, nil, err
	}
	raw, err := proto.Marshal(tx)
	if err != nil {
		return nil, nil, err
	}
	attempt := &addStakeAttempt{
		Version:   1,
		Kind:      "miner_add_stake",
		Address:   km.GetAddress(),
		ChainID:   chainID,
		Nonce:     nonce,
		Amount:    amount,
		Fee:       fee,
		TxID:      txID,
		RawTx:     base64.StdEncoding.EncodeToString(raw),
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	return attempt, raw, nil
}

func readAddStakeAttempt(path, address string, chainID uint64) (*addStakeAttempt, []byte, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 16384 {
		return nil, nil, fmt.Errorf("add-stake journal must be a regular, non-symlink file of at most 16 KiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, 16385))
	dec.DisallowUnknownFields()
	var a addStakeAttempt
	if err := dec.Decode(&a); err != nil {
		return nil, nil, fmt.Errorf("invalid add-stake journal: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, nil, fmt.Errorf("add-stake journal must contain one JSON object")
	}
	if a.Version != 1 || a.Kind != "miner_add_stake" || a.Address != address || a.ChainID == 0 || (chainID != 0 && a.ChainID != chainID) {
		return nil, nil, fmt.Errorf("add-stake journal identity, chain, or kind mismatch")
	}
	if _, err := parsePositiveUint64Strict("recorded amount", a.Amount); err != nil {
		return nil, nil, err
	}
	if err := validateCanonicalFee(a.Fee); err != nil {
		return nil, nil, err
	}
	if err := validateAddStakeConfirmation(a.Confirmation); err != nil {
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
	if m == nil || m.Base == nil || m.Op != pb.OrderOp_ADD ||
		m.Base.TxId != a.TxID || tx.GetTxId() != a.TxID ||
		m.Base.FromAddress != a.Address || m.Base.ChainId != a.ChainID ||
		m.Base.Nonce != a.Nonce || m.Base.Fee != a.Fee || m.Amount != a.Amount ||
		m.MinerAddress != "" || m.RewardAddress != "" || m.Endpoint != "" ||
		len(m.BlsPublicKey) != 0 || len(m.BlsProof) != 0 ||
		len(m.Bls12381PublicKey) != 0 || len(m.Bls12381Proof) != 0 ||
		len(m.Secp256K1PublicKey) != 0 || len(m.Secp256K1Proof) != 0 ||
		m.Base.ExecutedHeight != 0 || m.Base.TargetHeight != 0 || m.Base.OnlyProposer != "" ||
		m.Base.WalletValidUntilHeight != 0 || m.Base.Status != pb.Status_PENDING || m.Base.StatusText != "" {
		return nil, nil, fmt.Errorf("recorded transaction does not match immutable add-stake intent")
	}
	return &a, raw, nil
}

func validateAddStakeConfirmation(c *addStakeConfirmation) error {
	if c == nil {
		return nil
	}
	if c.Status != "SUCCEED" && c.Status != "FAILED" {
		return fmt.Errorf("invalid confirmation status in add-stake journal")
	}
	h, err := parseLifecycleUint("local receipt height", c.ReceiptHeight)
	observed, observedErr := parseLifecycleUint("local observed height", c.ObservedHeight)
	if err != nil || observedErr != nil || h == 0 || h > observed || len(c.ObservedBlockID) > 512 || !strings.HasPrefix(c.ObservedBlockID, "block-"+c.ObservedHeight+"-") {
		return fmt.Errorf("invalid local confirmation metadata in add-stake journal")
	}
	return nil
}

func persistAtomicJSON0600(path string, value any, tempPattern string) error {
	dir := filepath.Dir(filepath.Clean(path))
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("journal parent must be a real existing directory")
	}
	if existing, err := os.Lstat(path); err == nil && existing.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("journal path must not be a symbolic link")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, tempPattern)
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return err
	}
	if _, err := f.Write(append(encoded, '\n')); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return syncParentDirectory(path)
}

func parsePositiveUint64Strict(name, value string) (uint64, error) {
	if value == "" || value[0] < '1' || value[0] > '9' {
		return 0, fmt.Errorf("--%s must be a positive canonical integer (no leading zero)", name)
	}
	n, err := strconv.ParseUint(value, 10, 64)
	if err != nil || strconv.FormatUint(n, 10) != value {
		return 0, fmt.Errorf("invalid %s: must fit in uint64", name)
	}
	return n, nil
}

func validateCanonicalFee(fee string) error {
	f, ok := new(big.Int).SetString(fee, 10)
	if !ok || f.Sign() < 0 || f.String() != fee || len(fee) > 78 {
		return fmt.Errorf("--fee must be a canonical nonnegative integer")
	}
	return nil
}

func parseUint64Unchecked(s string) uint64 {
	n, _ := strconv.ParseUint(s, 10, 64)
	return n
}

func formatRawFB(raw uint64) string {
	const unit = 100_000_000
	whole, frac := raw/unit, raw%unit
	if frac == 0 {
		return fmt.Sprintf("%d FB", whole)
	}
	fracStr := strings.TrimRight(fmt.Sprintf("%08d", frac), "0")
	return fmt.Sprintf("%d.%s FB", whole, fracStr)
}

func printAddStakeResult(w io.Writer, result addStakeResult) {
	fmt.Fprintf(w, "%s: %s\n", result.Command, result.Outcome)
	if result.Amount != "" {
		fmt.Fprintf(w, "Amount (raw FB): %s (%s)\n", result.Amount, formatRawFB(parseUint64Unchecked(result.Amount)))
	}
	if result.TxID != "" {
		fmt.Fprintf(w, "Transaction: %s\n", result.TxID)
	}
	if c := result.LocalConfirmation; c != nil {
		fmt.Fprintf(w, "Confirmation: %s at height %s (observed tip %s)\n", c.Status, c.ReceiptHeight, c.ObservedHeight)
	}
	if s := result.Status; s != nil {
		fmt.Fprintf(w, "Miner: %s | chain: %s | finalized height: %s | locked (raw FB): %s\n", s.Address, s.ChainID, s.ObservedHeight, s.Account.MinerLocked)
		if s.Receipt != nil {
			fmt.Fprintf(w, "Receipt: %s %s %s\n", s.Receipt.State, s.Receipt.Status, s.Receipt.Error)
		}
	}
	if result.Error != "" {
		fmt.Fprintf(w, "Error: %s\n", result.Error)
	}
}
