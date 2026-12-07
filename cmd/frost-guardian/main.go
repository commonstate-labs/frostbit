                                                                       
package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"time"

	"dex/config"
	"dex/frost/guardian"
	"dex/pb"
	"dex/utils"
	"google.golang.org/protobuf/proto"
)

const (
	maxGuardianKeyBytes = 64 << 10
	guardianSubmitTTL   = 15 * time.Second
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(args []string) error {
	return runWithOutput(args, os.Stdout)
}

func runWithOutput(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: frost-guardian keygen --out <private-key-file> | add-account-secp256k1 --keys <private-key-file> | serve (--keys <file> | --keys-fd <fd>) --frost-config <file> --node-url <own-validating-node>")
	}
	switch args[0] {
	case "keygen":
		fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
		out := fs.String("out", "", "new private key file; never overwritten")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *out == "" {
			return fmt.Errorf("--out is required")
		}
		if err := utils.HardenSecretMemory(); err != nil {
			return fmt.Errorf("harden process memory: %w", err)
		}
		btc, account, accountSecp256k1, err := guardian.GenerateKeyFileV4(*out)
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(map[string]any{"guardian": config.GuardianConfig{
			BTCPublicKey:              btc,
			AccountPublicKey:          account,
			AccountSecp256k1PublicKey: accountSecp256k1,
		}})
	case "add-account-secp256k1":
		fs := flag.NewFlagSet("add-account-secp256k1", flag.ContinueOnError)
		keyPath := fs.String("keys", "", "existing 2-key private guardian key file")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if strings.TrimSpace(*keyPath) == "" {
			return fmt.Errorf("--keys is required")
		}
		if err := utils.HardenSecretMemory(); err != nil {
			return fmt.Errorf("harden process memory: %w", err)
		}
		pubHex, err := guardian.AddAccountSecp256k1Key(*keyPath)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(stdout, pubHex)
		return err
	case "serve":
		fs := flag.NewFlagSet("serve", flag.ContinueOnError)
		keyPath := fs.String("keys", "", "private guardian key file")
		keysFD := fs.Int("keys-fd", -1, "inherited Unix FD (>=3) containing private guardian key JSON")
		cfgPath := fs.String("frost-config", "", "active frost_default.json containing pinned public keys")
		nodeURL := fs.String("node-url", "", "guardian owner's independently validating DEX node")
		nodeCA := fs.String("node-ca-file", "", "trusted validating node PEM certificate/CA file")
		nodeServerName := fs.String("node-server-name", "", "TLS name matching the validating node certificate")
		listen := fs.String("listen", "127.0.0.1:9445", "optional guardian HTTP listen address; empty disables inbound HTTP")
		pollInterval := fs.Duration("poll-interval", 2*time.Second, "active scan interval for submitting on-chain guardian signatures; 0 disables polling")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if (*keyPath == "" && *keysFD < 0) || (*keyPath != "" && *keysFD >= 0) {
			return fmt.Errorf("exactly one of --keys or --keys-fd is required")
		}
		if *keysFD >= 0 && *keysFD < 3 {
			return fmt.Errorf("--keys-fd must be >= 3")
		}
		if *cfgPath == "" || *nodeURL == "" {
			return fmt.Errorf("--frost-config and --node-url are required")
		}
		listenAddr := strings.TrimSpace(*listen)
		if listenAddr == "" && *pollInterval <= 0 {
			return fmt.Errorf("either --listen or --poll-interval must be enabled")
		}
		if err := utils.HardenSecretMemory(); err != nil {
			return fmt.Errorf("harden process memory: %w", err)
		}
		resolver, err := validatingNodeClient(*nodeURL, *nodeCA, *nodeServerName)
		if err != nil {
			return err
		}
		cfg, err := config.LoadFrostConfig(*cfgPath)
		if err != nil {
			return err
		}
		btc, err := cfg.GuardianPublicKey("btc")
		if err != nil {
			return err
		}
		account, err := cfg.GuardianPublicKey("eth")
		if err != nil {
			return err
		}
		accountSecp256k1, err := cfg.ResolveAccountSecp256k1GuardianPublicKey()
		if err != nil {
			return err
		}
		raw, err := readGuardianKeys(*keyPath, *keysFD)
		if err != nil {
			return err
		}
		var keys guardian.KeyFile
		err = json.Unmarshal(raw, &keys)
		clear(raw)
		if err != nil {
			return err
		}
		signer, err := guardian.NewSignerWithV4(keys, btc, account, accountSecp256k1, resolver)
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if listenAddr == "" {
			fmt.Fprintf(os.Stderr, "guardian signer active-scanning %s every %s (no inbound port)\n", *nodeURL, *pollInterval)
			runActivePoller(ctx, resolver, signer, *pollInterval)
			return nil
		}
		if *pollInterval > 0 {
			go runActivePoller(ctx, resolver, signer, *pollInterval)
		}
		server := &http.Server{Addr: listenAddr, Handler: signer, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
		go func() {
			<-ctx.Done()
			shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = server.Shutdown(shutdown)
		}()
		fmt.Fprintln(os.Stderr, "guardian signer listening on", listenAddr)
		err = server.ListenAndServe()
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func validatingNodeClient(endpoint, caFile, serverName string) (*guardian.HTTPClient, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, fmt.Errorf("invalid validating node URL")
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	loopback := host == "localhost" || ip != nil && ip.IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return nil, fmt.Errorf("validating node must use HTTPS, or HTTP on loopback")
	}
	client := guardian.NewHTTPClient(endpoint)
	if caFile != "" {
		if u.Scheme != "https" {
			return nil, fmt.Errorf("node CA requires HTTPS")
		}
		tlsConfig, err := config.NodeTLSConfig(caFile, serverName)
		if err != nil {
			return nil, err
		}
		client.Client.Transport = &http.Transport{TLSClientConfig: tlsConfig}
	} else if serverName != "" {
		return nil, fmt.Errorf("node server name requires a CA file")
	}
	return client, nil
}

func readGuardianKeys(path string, fd int) ([]byte, error) {
	var f *os.File
	if fd >= 3 {
		f = os.NewFile(uintptr(fd), "guardian-keys-fd")
		if f == nil {
			return nil, fmt.Errorf("invalid --keys-fd %d", fd)
		}
	} else {
		var err error
		if f, err = os.Open(path); err != nil {
			return nil, err
		}
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxGuardianKeyBytes+1))
	if err != nil {
		clear(raw)
		return nil, err
	}
	if len(raw) == 0 || len(raw) > maxGuardianKeyBytes {
		clear(raw)
		return nil, fmt.Errorf("guardian key payload is empty or exceeds %d bytes", maxGuardianKeyBytes)
	}
	return raw, nil
}

type guardianNodeClient interface {
	Pending(context.Context) (*guardian.PendingResponse, error)
	SubmitTx(context.Context, []byte) error
}

func buildGuardianSignatureTx(chainID uint64, req guardian.Request, sigs [][]byte) (*pb.AnyTx, error) {
	if chainID == 0 || len(sigs) == 0 {
		return nil, fmt.Errorf("invalid guardian signature tx inputs")
	}
	tx := &pb.FrostGuardianSignatureTx{
		Base: &pb.BaseMessage{
			ChainId: chainID,
			Fee:     "0",
		},
		Chain:        req.Chain,
		VaultId:      req.VaultID,
		KeyEpoch:     req.Epoch,
		JobId:        req.JobID,
		TemplateHash: append([]byte(nil), req.TemplateHash...),
		Signatures:   sigs,
	}
	anyTx := &pb.AnyTx{Content: &pb.AnyTx_FrostGuardianSignatureTx{FrostGuardianSignatureTx: tx}}
	tx.Base.TxId = anyTx.GenerateTxID()
	return anyTx, nil
}

func guardianRequestKey(req guardian.Request) string {
	return fmt.Sprintf("%s|%d|%d|%s|%s", req.Chain, req.VaultID, req.Epoch, req.JobID, hex.EncodeToString(req.TemplateHash))
}

func pollPendingOnce(ctx context.Context, node guardianNodeClient, signer *guardian.Signer, submitted map[string]time.Time, now time.Time) (int, error) {
	pending, err := node.Pending(ctx)
	if err != nil {
		return 0, err
	}
	if pending == nil || pending.NetworkChainID == 0 || len(pending.Requests) == 0 {
		return 0, nil
	}
	if len(submitted) > 2048 {
		for k, ts := range submitted {
			if now.Sub(ts) >= guardianSubmitTTL {
				delete(submitted, k)
			}
		}
	}
	count := 0
	for _, req := range pending.Requests {
		if ctx.Err() != nil {
			return count, ctx.Err()
		}
		key := guardianRequestKey(req)
		if ts, ok := submitted[key]; ok && now.Sub(ts) < guardianSubmitTTL {
			continue
		}
		sigs, err := signer.Sign(ctx, req)
		if err != nil {
			fmt.Fprintf(os.Stderr, "guardian sign failed chain=%s vault=%d epoch=%d job=%s: %v\n", req.Chain, req.VaultID, req.Epoch, req.JobID, err)
			continue
		}
		anyTx, err := buildGuardianSignatureTx(pending.NetworkChainID, req, sigs)
		if err != nil {
			fmt.Fprintf(os.Stderr, "guardian build tx failed job=%s: %v\n", req.JobID, err)
			continue
		}
		raw, err := proto.Marshal(anyTx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "guardian marshal tx failed job=%s: %v\n", req.JobID, err)
			continue
		}
		if err := node.SubmitTx(ctx, raw); err != nil {
			fmt.Fprintf(os.Stderr, "guardian submit tx failed tx=%s job=%s: %v\n", anyTx.GetTxId(), req.JobID, err)
			continue
		}
		submitted[key] = now
		count++
		fmt.Fprintf(os.Stderr, "guardian submitted tx=%s chain=%s vault=%d epoch=%d job=%s sigs=%d\n", anyTx.GetTxId(), req.Chain, req.VaultID, req.Epoch, req.JobID, len(sigs))
	}
	return count, nil
}

func runActivePoller(ctx context.Context, node guardianNodeClient, signer *guardian.Signer, interval time.Duration) {
	submitted := make(map[string]time.Time)
	poll := func() {
		pollCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if _, err := pollPendingOnce(pollCtx, node, signer, submitted, time.Now()); err != nil && ctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "guardian poll error: %v\n", err)
		}
	}
	poll()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			poll()
		}
	}
}
