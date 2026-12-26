package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"dex/minerlifecycle"
	"dex/minerrpc"
)

                                                                             
                                                             
func loadLocalOptions(o *lifecycleOptions) error {
	path := o.configPath
	if path == "" {
		path = os.Getenv("DEX_MINER_CONFIG")
	}
	if path == "" {
		path = minerrpc.ManifestName
	}
	m, err := minerrpc.Load(path)
	if err != nil {
		return fmt.Errorf("load local miner config %s: %w (run in the node data directory or use --config)", path, err)
	}
	if o.address != "" && o.address != m.Address {
		return fmt.Errorf("--address does not match local miner config")
	}
	if o.chainID != 0 && o.chainID != m.ChainID {
		return fmt.Errorf("--expected-chain-id does not match local miner config")
	}
	o.address, o.chainID, o.nodeURL, o.token = m.Address, m.ChainID, m.NodeURL, m.Token
	o.endpoint = m.Endpoint
	if o.keystore == "" && o.privateFD == -1 {
		o.keystore = m.Keystore
	}
	if o.stateFile == "" {
		name := "exit.json"
		switch o.command {
		case "register":
			name = "registration.json"
		case "update-endpoint":
			name = "endpoint-update.json"
		case "add-stake":
			name = "add-stake.json"
		}
		o.stateFile = filepath.Join(m.StateDir, name)
	}
	return nil
}

func localHTTPClient() *http.Client {
	return &http.Client{
		Timeout:   15 * time.Second,
		Transport: &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return fmt.Errorf("local miner RPC redirects are not accepted")
		},
	}
}

func statusNonce(s *minerlifecycle.Status) (uint64, uint64, error) {
	if s == nil || !s.Consistent || !s.Pending.Available || s.Pending.Full || s.Pending.FinalizedNonce != s.Account.FinalizedNonce {
		return 0, 0, fmt.Errorf("pending nonce is unavailable, full, or inconsistent; no transaction was signed")
	}
	nonce, err := parseLifecycleUint("next nonce", s.Pending.NextNonce)
	if err != nil {
		return 0, 0, err
	}
	finalized, err := parseLifecycleUint("finalized nonce", s.Account.FinalizedNonce)
	if err != nil || nonce < finalized {
		return 0, 0, fmt.Errorf("invalid pending nonce range")
	}
	chain, err := parseLifecycleUint("chain ID", s.ChainID)
	if err != nil || chain == 0 {
		return 0, 0, fmt.Errorf("invalid local node chain ID")
	}
	return nonce, chain, nil
}

func validateSigningOptions(o lifecycleOptions) error {
	if o.privateFD != -1 && o.privateFD < 3 {
		return fmt.Errorf("--private-key-fd must be >=3")
	}
	if o.passwordFD != -1 && (o.passwordFD < 3 || o.keystore == "") {
		return fmt.Errorf("--password-fd requires --keystore and a descriptor >=3")
	}
	if o.keystore != "" && o.privateFD != -1 {
		return fmt.Errorf("--keystore and --private-key-fd are mutually exclusive")
	}
	return nil
}

func fetchMinerStatus(ctx context.Context, client *http.Client, o lifecycleOptions) (*minerAccountStatus, error) {
	s, err := (lifecycleRunner{client: client}).fetchStatus(ctx, o, "")
	if err != nil {
		return nil, err
	}
	if !s.Consistent {
		return nil, fmt.Errorf("local node status is not consistent")
	}
	return &minerAccountStatus{Address: s.Address, Exists: s.Account.Exists, IsMiner: s.Account.IsMiner,
		MinerIdentityComplete: s.Account.MinerIdentityComplete, IP: s.Account.Endpoint,
		RewardAddress: s.Account.RewardAddress, snapshot: s}, nil
}
