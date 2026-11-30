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

	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

type govSetList []string

func (g *govSetList) String() string { return strings.Join(*g, ",") }
func (g *govSetList) Set(v string) error {
	*g = append(*g, v)
	return nil
}

type govTxAttempt struct {
	Version   int    `json:"version"`
	Kind      string `json:"kind"`
	Address   string `json:"address"`
	ChainID   uint64 `json:"chain_id"`
	Nonce     uint64 `json:"nonce"`
	Fee       string `json:"fee"`
	TxID      string `json:"tx_id"`
	RawTx     string `json:"raw_tx"`
	CreatedAt string `json:"created_at"`
}

type govParamsView struct {
	ChainID              uint64            `json:"chain_id"`
	Height               uint64            `json:"height"`
	Active               bool              `json:"active"`
	ActivationHeight     uint64            `json:"activation_height"`
	VotingWindowBlocks   uint64            `json:"voting_window_blocks"`
	ExecutionDelayBlocks uint64            `json:"execution_delay_blocks"`
	Version              uint64            `json:"version"`
	LastUpdatedHeight    uint64            `json:"last_updated_height"`
	LastProposalID       uint64            `json:"last_proposal_id"`
	Params               map[string]string `json:"params"`
	Overrides            []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	} `json:"overrides"`
}

func isGovCommand(cmd string) bool {
	switch cmd {
	case "gov-params", "gov-proposals", "gov-proposal", "gov-propose", "gov-vote":
		return true
	default:
		return false
	}
}

func govMain(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return newLifecycleRunner().runGov(ctx, args, os.Stdout, os.Stderr)
}

func (runner lifecycleRunner) runGov(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || !isGovCommand(args[0]) {
		fmt.Fprintln(stderr, "use gov-params, gov-proposals, gov-proposal, gov-propose, or gov-vote")
		return 1
	}
	cmd := args[0]
	o := lifecycleOptions{command: cmd, privateFD: -1, passwordFD: -1}
	fs := flag.NewFlagSet("miner-register "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.configPath, "config", "", "local miner configuration (default DEX_MINER_CONFIG or ./miner-cli.json)")
	fs.StringVar(&o.address, "address", "", "optional expected miner hot address; defaults to local config")
	fs.Uint64Var(&o.chainID, "expected-chain-id", 0, "optional expected chain ID; defaults to local config")
	fs.BoolVar(&o.json, "json", false, "output JSON")

	var (
		statusFilter string
		afterID      uint64
		limit        int
		proposalID   uint64
		includeVotes bool
		voteAfter    string
		voteLimit    int
		title        string
		description  string
		sets         govSetList
		voteOpt      string
	)
	switch cmd {
	case "gov-proposals":
		fs.StringVar(&statusFilter, "status", "", "filter status: open|voting|locked|executed|rejected|expired|execution_failed")
		fs.Uint64Var(&afterID, "after", 0, "cursor proposal id")
		fs.IntVar(&limit, "limit", 20, "page size (1..100)")
	case "gov-proposal":
		fs.Uint64Var(&proposalID, "id", 0, "proposal ID")
		fs.BoolVar(&includeVotes, "include-votes", false, "include archived vote records")
		fs.StringVar(&voteAfter, "vote-after", "", "voter cursor address")
		fs.IntVar(&voteLimit, "vote-limit", 50, "vote page size (1..200)")
	case "gov-propose":
		fs.StringVar(&o.keystore, "keystore", "", "encrypted Geth V3 hot-key file")
		fs.IntVar(&o.passwordFD, "password-fd", -1, "optional inherited passphrase descriptor >=3")
		fs.IntVar(&o.privateFD, "private-key-fd", -1, "inherited hot-key descriptor >=3")
		fs.StringVar(&o.fee, "fee", "", "runtime fee in raw FB units (defaults to current min_runtime_fee_raw)")
		fs.StringVar(&o.stateFile, "state-file", "", "signed transaction journal path")
		fs.DurationVar(&o.wait, "wait", 0, "optional receipt confirmation wait duration (0 submits without waiting)")
		fs.StringVar(&title, "title", "", "proposal title (required)")
		fs.StringVar(&description, "description", "", "optional proposal description")
		fs.Var(&sets, "set", "parameter change key=value (repeatable)")
	case "gov-vote":
		fs.StringVar(&o.keystore, "keystore", "", "encrypted Geth V3 hot-key file")
		fs.IntVar(&o.passwordFD, "password-fd", -1, "optional inherited passphrase descriptor >=3")
		fs.IntVar(&o.privateFD, "private-key-fd", -1, "inherited hot-key descriptor >=3")
		fs.StringVar(&o.fee, "fee", "", "runtime fee in raw FB units (defaults to current min_runtime_fee_raw)")
		fs.StringVar(&o.stateFile, "state-file", "", "signed transaction journal path")
		fs.DurationVar(&o.wait, "wait", 0, "optional receipt confirmation wait duration (0 submits without waiting)")
		fs.Uint64Var(&proposalID, "id", 0, "proposal ID (required)")
		fs.StringVar(&voteOpt, "vote", "", "vote option: yes|no (required)")
	}
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "unexpected positional arguments")
		return 1
	}
	explicitStateFile := o.stateFile
	if err := loadLocalOptions(&o); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if explicitStateFile == "" {
		stateDir := filepath.Dir(o.stateFile)
		if cmd == "gov-propose" {
			o.stateFile = filepath.Join(stateDir, "gov-propose.json")
		} else if cmd == "gov-vote" {
			o.stateFile = filepath.Join(stateDir, fmt.Sprintf("gov-vote-%d.json", proposalID))
		}
	}

	var err error
	switch cmd {
	case "gov-params":
		err = runner.runGovGet(ctx, o, "/gov/params", nil, stdout)
	case "gov-proposals":
		q := url.Values{}
		if statusFilter != "" {
			q.Set("status", statusFilter)
		}
		if afterID > 0 {
			q.Set("after", strconv.FormatUint(afterID, 10))
		}
		if limit > 0 {
			q.Set("limit", strconv.Itoa(limit))
		}
		err = runner.runGovGet(ctx, o, "/gov/proposals", q, stdout)
	case "gov-proposal":
		if proposalID == 0 {
			err = fmt.Errorf("--id must be a positive proposal ID")
		} else {
			q := url.Values{"id": {strconv.FormatUint(proposalID, 10)}}
			if includeVotes {
				q.Set("include_votes", "1")
			}
			if voteAfter != "" {
				q.Set("vote_after", voteAfter)
			}
			if voteLimit > 0 {
				q.Set("vote_limit", strconv.Itoa(voteLimit))
			}
			err = runner.runGovGet(ctx, o, "/gov/proposal", q, stdout)
		}
	case "gov-propose":
		err = runner.runGovPropose(ctx, o, title, description, sets, stdout, stderr)
	case "gov-vote":
		err = runner.runGovVote(ctx, o, proposalID, voteOpt, stdout, stderr)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func (runner lifecycleRunner) govHTTPGet(ctx context.Context, o lifecycleOptions, path string, q url.Values) ([]byte, error) {
	endpoint := o.nodeURL + path
	if len(q) > 0 {
		endpoint += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+o.token)
	resp, err := runner.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request %s: %w", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return body, nil
}

func (runner lifecycleRunner) runGovGet(ctx context.Context, o lifecycleOptions, path string, q url.Values, stdout io.Writer) error {
	body, err := runner.govHTTPGet(ctx, o, path, q)
	if err != nil {
		return err
	}
	if o.json {
		_, err = stdout.Write(body)
		return err
	}
	var pretty any
	if err := json.Unmarshal(body, &pretty); err != nil {
		_, err = stdout.Write(body)
		return err
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(pretty)
}

func parseGovSetChanges(sets []string) ([]protocol.GovParamKV, []*pb.GovParamChange, error) {
	if len(sets) == 0 {
		return nil, nil, fmt.Errorf("at least one --set key=value is required")
	}
	kvs := make([]protocol.GovParamKV, 0, len(sets))
	pbChanges := make([]*pb.GovParamChange, 0, len(sets))
	for _, item := range sets {
		k, vStr, ok := strings.Cut(item, "=")
		if !ok || strings.TrimSpace(k) == "" || strings.TrimSpace(vStr) == "" {
			return nil, nil, fmt.Errorf("invalid --set %q: expected key=value", item)
		}
		k, vStr = strings.TrimSpace(k), strings.TrimSpace(vStr)
		val, err := protocol.ParseStrictUint64Decimal(vStr)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid value for %q: %w", k, err)
		}
		kvs = append(kvs, protocol.GovParamKV{Key: k, Value: val})
		pbChanges = append(pbChanges, &pb.GovParamChange{Key: k, Value: vStr})
	}
	return kvs, pbChanges, nil
}

func parseGovVoteOptionFlag(raw string) (pb.GovVoteOption, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "yes":
		return pb.GovVoteOption_GOV_VOTE_YES, nil
	case "no":
		return pb.GovVoteOption_GOV_VOTE_NO, nil
	default:
		return pb.GovVoteOption_GOV_VOTE_UNSPECIFIED, fmt.Errorf("invalid --vote %q: use yes or no", raw)
	}
}

func (runner lifecycleRunner) fetchGovParams(ctx context.Context, o lifecycleOptions) (*govParamsView, error) {
	body, err := runner.govHTTPGet(ctx, o, "/gov/params", nil)
	if err != nil {
		return nil, err
	}
	var pv govParamsView
	if err := json.Unmarshal(body, &pv); err != nil {
		return nil, fmt.Errorf("decode /gov/params: %w", err)
	}
	return &pv, nil
}

func resolveGovFee(flagFee string, pv *govParamsView) (string, error) {
	feeStr := strings.TrimSpace(flagFee)
	if feeStr == "" {
		if pv != nil && pv.Params["min_runtime_fee_raw"] != "" {
			feeStr = pv.Params["min_runtime_fee_raw"]
		} else {
			feeStr = strconv.FormatUint(protocol.DefaultMinRuntimeFeeRaw, 10)
		}
	}
	fee, ok := new(big.Int).SetString(feeStr, 10)
	if !ok || fee.Sign() <= 0 || fee.String() != feeStr || len(feeStr) > 78 {
		return "", fmt.Errorf("--fee must be a canonical positive integer")
	}
	return feeStr, nil
}

func (runner lifecycleRunner) runGovPropose(ctx context.Context, o lifecycleOptions, title, description string, sets []string, stdout, stderr io.Writer) error {
	if err := validateSigningOptions(o); err != nil {
		return err
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return fmt.Errorf("--title is required")
	}
	kvs, pbChanges, err := parseGovSetChanges(sets)
	if err != nil {
		return err
	}
	pv, err := runner.fetchGovParams(ctx, o)
	if err != nil {
		return err
	}
	if !pv.Active {
		return fmt.Errorf("governance is not active yet on chain %d (height=%d < activation=%d)", pv.ChainID, pv.Height, pv.ActivationHeight)
	}
	currentOverrides := make([]protocol.GovParamKV, 0, len(pv.Overrides))
	for _, ov := range pv.Overrides {
		v, err := protocol.ParseStrictUint64Decimal(ov.Value)
		if err != nil {
			return fmt.Errorf("invalid chain override %q: %w", ov.Key, err)
		}
		currentOverrides = append(currentOverrides, protocol.GovParamKV{Key: ov.Key, Value: v})
	}
	if _, _, err := protocol.MergeAndValidateGovParams(pv.ChainID, pv.Height+1, currentOverrides, kvs); err != nil {
		return fmt.Errorf("local parameter validation failed (nothing signed): %w", err)
	}
	feeStr, err := resolveGovFee(o.fee, pv)
	if err != nil {
		return err
	}
	return runner.signAndSubmitGovTx(ctx, o, "gov_proposal", feeStr, func(km *utils.KeyManager, chainID, nonce uint64) *pb.AnyTx {
		return &pb.AnyTx{Content: &pb.AnyTx_GovProposalTx{GovProposalTx: &pb.GovProposalTx{
			Base:        registrationBase(km.GetAddress(), nonce, chainID, km.PublicKeyBytes(), feeStr),
			Title:       title,
			Description: description,
			Changes:     pbChanges,
		}}}
	}, stdout, stderr)
}

func (runner lifecycleRunner) runGovVote(ctx context.Context, o lifecycleOptions, proposalID uint64, voteOpt string, stdout, stderr io.Writer) error {
	if err := validateSigningOptions(o); err != nil {
		return err
	}
	if proposalID == 0 {
		return fmt.Errorf("--id must be a positive proposal ID")
	}
	opt, err := parseGovVoteOptionFlag(voteOpt)
	if err != nil {
		return err
	}
	propBody, err := runner.govHTTPGet(ctx, o, "/gov/proposal", url.Values{"id": {strconv.FormatUint(proposalID, 10)}})
	if err != nil {
		return err
	}
	var propResp struct {
		Proposal struct {
			ProposalID uint64 `json:"proposal_id"`
			Status     string `json:"status"`
		} `json:"proposal"`
	}
	if err := json.Unmarshal(propBody, &propResp); err != nil {
		return fmt.Errorf("decode /gov/proposal: %w", err)
	}
	if propResp.Proposal.Status != "voting" {
		return fmt.Errorf("proposal %d is in status %q (must be voting); nothing signed", proposalID, propResp.Proposal.Status)
	}
	pv, err := runner.fetchGovParams(ctx, o)
	if err != nil {
		return err
	}
	feeStr, err := resolveGovFee(o.fee, pv)
	if err != nil {
		return err
	}
	return runner.signAndSubmitGovTx(ctx, o, "gov_vote", feeStr, func(km *utils.KeyManager, chainID, nonce uint64) *pb.AnyTx {
		return &pb.AnyTx{Content: &pb.AnyTx_GovVoteTx{GovVoteTx: &pb.GovVoteTx{
			Base:       registrationBase(km.GetAddress(), nonce, chainID, km.PublicKeyBytes(), feeStr),
			ProposalId: proposalID,
			Option:     opt,
		}}}
	}, stdout, stderr)
}

func (runner lifecycleRunner) signAndSubmitGovTx(
	ctx context.Context,
	o lifecycleOptions,
	kind, feeStr string,
	buildTx func(km *utils.KeyManager, chainID, nonce uint64) *pb.AnyTx,
	stdout, stderr io.Writer,
) error {
	lock, err := lockRegistrationAttempt(o.stateFile)
	if err != nil {
		return fmt.Errorf("lock gov journal: %w", err)
	}
	defer lock.Unlock()

	status, err := runner.fetchStatus(ctx, o, "")
	if err != nil {
		return err
	}
	nonce, chainID, err := statusNonce(status)
	if err != nil {
		return err
	}
	if o.chainID != 0 && chainID != o.chainID {
		return fmt.Errorf("node chain ID %d does not match expected %d", chainID, o.chainID)
	}
	km, err := runner.loadKey(o)
	if err != nil {
		return err
	}
	if km.GetAddress() != o.address {
		return fmt.Errorf("signing key does not match --address")
	}
	tx := buildTx(km, chainID, nonce)
	txID, err := txverify.SignWithKeyManager(tx, km)
	if err != nil {
		return err
	}
	raw, err := proto.Marshal(tx)
	if err != nil {
		return err
	}
	attempt := govTxAttempt{
		Version:   1,
		Kind:      kind,
		Address:   km.GetAddress(),
		ChainID:   chainID,
		Nonce:     nonce,
		Fee:       feeStr,
		TxID:      txID,
		RawTx:     base64.StdEncoding.EncodeToString(raw),
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := writeGovAttempt(o.stateFile, attempt); err != nil {
		return fmt.Errorf("persist signed %s journal: %w", kind, err)
	}
	if err := submit(ctx, runner.client, o.nodeURL, o.token, raw); err != nil {
		return fmt.Errorf("submit %s tx_id=%s failed (journal preserved at %s): %w", kind, txID, o.stateFile, err)
	}

	outcome := "submitted"
	var receiptStatus, receiptError, receiptHeight string
	if o.wait > 0 {
		waitCtx, cancel := context.WithTimeout(ctx, o.wait)
		defer cancel()
		for {
			s, fetchErr := runner.fetchStatus(waitCtx, o, txID)
			if fetchErr == nil && s != nil && s.Receipt != nil && s.Receipt.State == "finalized" {
				receiptStatus, receiptError, receiptHeight = s.Receipt.Status, s.Receipt.Error, s.Receipt.BlockHeight
				if s.Receipt.Status == "SUCCEED" {
					outcome = "confirmed"
					break
				}
				return fmt.Errorf("%s tx_id=%s finalized with status %s: %s", kind, txID, s.Receipt.Status, s.Receipt.Error)
			}
			if waitLifecyclePoll(waitCtx, runner.pollInterval) != nil {
				outcome = "pending"
				fmt.Fprintf(stderr, "tx_id=%s still pending after %s\n", txID, o.wait)
				break
			}
		}
	}

	res := map[string]any{
		"command":        o.command,
		"outcome":        outcome,
		"tx_id":          txID,
		"nonce":          nonce,
		"fee":            feeStr,
		"journal":        o.stateFile,
		"receipt_status": receiptStatus,
		"receipt_error":  receiptError,
		"receipt_height": receiptHeight,
	}
	if o.json {
		return json.NewEncoder(stdout).Encode(res)
	}
	fmt.Fprintf(stdout, "%s %s: tx_id=%s nonce=%d fee=%s\n", o.command, outcome, txID, nonce, feeStr)
	return nil
}

func writeGovAttempt(path string, a govTxAttempt) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
