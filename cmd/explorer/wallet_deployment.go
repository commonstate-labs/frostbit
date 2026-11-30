package main

import (
	"bytes"
	"context"
	"dex/config"
	"dex/protocol"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
)

const (
	walletDeploymentConfigLimit = 8 << 10
	walletRPCBodyLimit          = 64 << 10
	walletRPCResponseLimit      = 2 << 20
	walletRPCBatchLimit         = 100
	walletRPCTimeout            = 5 * time.Second
)

                                                                           
                                                                             
                                                                               
type local20WalletDeployment struct {
	SchemaVersion       int    `json:"schema_version"`
	ChainID             uint64 `json:"chain_id"`
	PublicOrigin        string `json:"public_origin"`
	WalletNode          string `json:"wallet_node"`
	NativeEndpoint      string `json:"native_endpoint"`
	ExpectedNodeAddress string `json:"expected_node_address"`
	RPCListen           string `json:"rpc_listen"`

	publicHost string
	nativeHost string
	rpcClient  *http.Client
}

func loadLocal20WalletDeployment(file string, chainID uint64, listen string, nodes []string) (*local20WalletDeployment, error) {
	if file == "" {
		return nil, nil
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, walletDeploymentConfigLimit+1))
	if err != nil || len(raw) > walletDeploymentConfigLimit {
		return nil, errors.New("wallet deployment file exceeds size budget")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var d local20WalletDeployment
	if err = decoder.Decode(&d); err != nil {
		return nil, fmt.Errorf("invalid wallet deployment: %w", err)
	}
	if err = decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("wallet deployment must contain one JSON object")
	}
	if err = d.validate(chainID, listen, nodes); err != nil {
		return nil, err
	}
	return &d, nil
}

func (d *local20WalletDeployment) validate(chainID uint64, listen string, nodes []string) error {
	if d.SchemaVersion != 1 || !protocol.ExternalWalletActive(d.ChainID) || d.ChainID != chainID {
		return errors.New("wallet deployment requires schema 1 and an enabled wallet chain")
	}
	u, err := url.Parse(d.PublicOrigin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !walletBareOriginURL(u) || u.String() != d.PublicOrigin {
		return errors.New("wallet public_origin must be a canonical HTTP(S) origin")
	}
	listenHost, listenPort, err := net.SplitHostPort(listen)
	if err != nil {
		return errors.New("wallet deployment requires a host:port Explorer listener")
	}
	if _, err := canonicalWalletPort(listenPort); err != nil {
		return err
	}
	if d.WalletNode != normalizeExplorerNode(d.WalletNode) || !containsExplorerNode(nodes, d.WalletNode) {
		return errors.New("wallet_node must be one exact configured node")
	}
	nodeHost, nodePort, err := net.SplitHostPort(d.WalletNode)
	if err != nil {
		return errors.New("wallet_node must be host:port")
	}
	if _, err := canonicalWalletPort(nodePort); err != nil {
		return err
	}
	if ip, ipErr := netip.ParseAddr(u.Hostname()); ipErr == nil {
		if u.Port() == "" || ip.Is4In6() || ip.Zone() != "" || ip.String() != u.Hostname() || (!ip.IsPrivate() && !ip.IsLoopback()) {
			return errors.New("wallet IP public_origin must use a canonical private or loopback IP with explicit port")
		}
		if _, err := canonicalWalletPort(u.Port()); err != nil {
			return err
		}
		if listenPort != u.Port() || (listenHost != "" && listenHost != "0.0.0.0" && listenHost != "::" && listenHost != u.Hostname()) {
			return errors.New("wallet public_origin does not match the Explorer listener")
		}
		if nodeHost != u.Hostname() {
			return errors.New("wallet_node must be hosted on the Explorer machine")
		}
	} else {
		if u.Scheme != "https" || !walletPublicFQDN(u.Hostname()) {
			return errors.New("public domain wallet public_origin requires HTTPS and a lowercase FQDN")
		}
		if u.Port() != "" {
			if _, err := canonicalWalletPort(u.Port()); err != nil {
				return err
			}
		} else if strings.Contains(u.Host, ":") {
			return errors.New("wallet public_origin must omit default port 443")
		}
		if !walletExactLoopbackHost(listenHost) {
			return errors.New("public domain wallet deployment requires a loopback Explorer listener behind a TLS reverse proxy")
		}
	}
	native, err := url.Parse(d.NativeEndpoint)
	if err != nil || native.Scheme != "https" || !walletBareURL(native) || !walletExactLoopbackHost(native.Hostname()) {
		return errors.New("native_endpoint must be an HTTPS loopback IP and explicit port")
	}
	if native.Port() != nodePort {
		return errors.New("native_endpoint must use the configured wallet node port")
	}
	rpcHost, rpcPort, err := net.SplitHostPort(d.RPCListen)
	if err != nil || !walletExactLoopbackHost(rpcHost) {
		return errors.New("rpc_listen must be a loopback IP and explicit port")
	}
	if _, err := canonicalWalletPort(rpcPort); err != nil {
		return err
	}
	if rpcPort == listenPort || rpcPort == nodePort || (u.Port() != "" && rpcPort == u.Port()) {
		return errors.New("wallet RPC, Explorer and native node need distinct ports")
	}
	if len(d.ExpectedNodeAddress) != 42 || !strings.HasPrefix(d.ExpectedNodeAddress, "0x") || strings.ToLower(d.ExpectedNodeAddress) != d.ExpectedNodeAddress {
		return errors.New("expected_node_address must be a lowercase 0x address")
	}
	if _, err = hex.DecodeString(d.ExpectedNodeAddress[2:]); err != nil {
		return errors.New("invalid expected_node_address")
	}
	d.publicHost, d.nativeHost = u.Host, native.Host
	d.rpcClient = &http.Client{
		Timeout:       walletRPCTimeout,
		Transport:     &http.Transport{Proxy: nil, MaxIdleConns: 4, MaxIdleConnsPerHost: 4, MaxConnsPerHost: 4, IdleConnTimeout: 30 * time.Second, ResponseHeaderTimeout: walletRPCTimeout},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return nil
}

func canonicalWalletPort(raw string) (int, error) {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1024 || n > 65535 || strconv.Itoa(n) != raw {
		return 0, errors.New("wallet endpoint requires a canonical non-privileged port")
	}
	return n, nil
}

func walletExactLoopbackHost(host string) bool {
	return host == "127.0.0.1" || host == "::1"
}

func walletBareOriginURL(u *url.URL) bool {
	return u != nil && u.Host != "" && u.User == nil && u.Path == "" && u.RawPath == "" && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.Opaque == ""
}

func walletBareURL(u *url.URL) bool {
	return walletBareOriginURL(u) && u.Port() != ""
}

func walletPublicFQDN(host string) bool {
	if len(host) < 3 || len(host) > 253 || strings.ToLower(host) != host || !strings.Contains(host, ".") {
		return false
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	tld := labels[len(labels)-1]
	for i := 0; i < len(tld); i++ {
		if tld[i] >= 'a' && tld[i] <= 'z' {
			return true
		}
	}
	return false
}

func (d *local20WalletDeployment) close() {
	if d != nil && d.rpcClient != nil {
		d.rpcClient.CloseIdleConnections()
	}
}

func (s *server) verifyWalletDeployment(ctx context.Context) error {
	if s.walletDeployment == nil {
		return nil
	}
	if err := config.ValidateExplorerServiceToken(s.serviceToken); err != nil {
		return fmt.Errorf("wallet deployment requires a service token: %w", err)
	}
	result, err := s.fetchHeight(ctx, s.walletDeployment.WalletNode)
	if err != nil {
		return fmt.Errorf("wallet local node unavailable: %w", err)
	}
	if result.GetAddress() != s.walletDeployment.ExpectedNodeAddress {
		return errors.New("wallet local node identity mismatch")
	}
	return nil
}

func (d *local20WalletDeployment) acceptsRequest(r *http.Request) bool {
	if d == nil || r.Host != d.publicHost {
		return false
	}
	                                                                           
	                                                                      
	return r.Header.Get("Origin") == "" || r.Header.Get("Origin") == d.PublicOrigin
}

                                                                             
                                                                             
                                                                              
func (d *local20WalletDeployment) acceptsRPCRequest(r *http.Request) bool {
	if d == nil || r.Host != d.publicHost {
		return false
	}
	if d.acceptsRequest(r) {
		return true
	}
	switch r.Header.Get("Origin") {
	case "chrome-extension://nkbihfbeogaeaoehlefnkodbefgpgknn",            
		"chrome-extension://mcohilncbfahbmgdjkbpemcciiolgcge":       
		return true
	default:
		return false
	}
}

func isWalletRPCNamespace(requestPath string) bool {
	return requestPath == "/rpc" || strings.HasPrefix(requestPath, "/rpc/")
}

func (s *server) handleWalletNetwork(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	d := s.walletDeployment
	if d == nil {
		writeJSON(w, map[string]bool{"enabled": false})
		return
	}
	if !d.acceptsRequest(r) {
		http.Error(w, "wallet origin not allowed", http.StatusForbidden)
		return
	}
	netName, _ := protocol.ExternalWalletNetworkName(d.ChainID)
	writeJSON(w, map[string]any{"enabled": true, "chain_id": d.ChainID, "network_name": netName, "public_origin": d.PublicOrigin, "rpc_url": d.PublicOrigin + "/rpc", "wallet_node": d.WalletNode, "expected_node_address": d.ExpectedNodeAddress})
}

func (s *server) configuredWalletNode(raw string) (string, bool) {
	if s.walletDeployment == nil {
		return raw, true
	}
	if !isAutoNodeToken(raw) && raw != s.walletDeployment.WalletNode {
		return "", false
	}
	return s.walletDeployment.WalletNode, true
}

func (s *server) resolveLocal20WalletNode(host, raw string) (string, bool) {
	node, ok := s.configuredWalletNode(raw)
	return node, ok && s.isLocal20WalletNode(host, node)
}

func (s *server) pinConfiguredWalletRequest(w http.ResponseWriter, r *http.Request, node *string) bool {
	if s.walletDeployment == nil {
		return true
	}
	if !s.checkLocal20WalletRequest(w, r) {
		return false
	}
	resolved, ok := s.configuredWalletNode(*node)
	if !ok {
		walletWitnessError(w, http.StatusBadRequest, "the configured wallet node is required")
		return false
	}
	*node = resolved
	return true
}

                                                                          
                                                                             
                                                                             
func (s *server) handleWalletRPC(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	d := s.walletDeployment
	if d == nil {
		http.NotFound(w, r)
		return
	}
	if !d.acceptsRPCRequest(r) {
		http.Error(w, "wallet origin not allowed", http.StatusForbidden)
		return
	}
	upstreamPath, ok := walletRPCPath(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodOptions {
		writeExplorerCORSPreflight(w, r, true)
		return
	}
	var body []byte
	if r.Body != nil {
		var err error
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, walletRPCBodyLimit))
		if err != nil {
			http.Error(w, "wallet RPC request too large", http.StatusRequestEntityTooLarge)
			return
		}
	}
	if r.Method == http.MethodPost {
		var call any
		if err := json.Unmarshal(body, &call); err != nil {
			http.Error(w, "invalid wallet RPC JSON", http.StatusBadRequest)
			return
		}
		switch value := call.(type) {
		case []any:
			if len(value) == 0 || len(value) > walletRPCBatchLimit {
				http.Error(w, "wallet RPC batch limit is 100", http.StatusBadRequest)
				return
			}
		case map[string]any:
		default:
			http.Error(w, "invalid wallet RPC JSON", http.StatusBadRequest)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), walletRPCTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, r.Method, "http://"+d.RPCListen+upstreamPath, bytes.NewReader(body))
	if err != nil {
		http.Error(w, "wallet RPC unavailable", http.StatusBadGateway)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, image/svg+xml")
	response, err := d.rpcClient.Do(req)
	if err != nil {
		http.Error(w, "wallet RPC unavailable", http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, walletRPCResponseLimit+1))
	if err != nil || len(data) > walletRPCResponseLimit {
		http.Error(w, "wallet RPC response exceeds budget", http.StatusBadGateway)
		return
	}
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		http.Error(w, "wallet RPC redirect rejected", http.StatusBadGateway)
		return
	}
	if contentType := response.Header.Get("Content-Type"); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(response.StatusCode)
	_, _ = w.Write(data)
}

func walletRPCPath(r *http.Request) (string, bool) {
	if r.URL.RawPath != "" || r.URL.RawQuery != "" || r.URL.ForceQuery {
		return "", false
	}
	switch r.URL.Path {
	case "/rpc", "/rpc/":
		return "/", r.Method == http.MethodPost || r.Method == http.MethodGet || r.Method == http.MethodOptions
	case "/rpc/api/local-assets":
		return "/api/local-assets", r.Method == http.MethodGet || r.Method == http.MethodOptions
	default:
		prefix := "/rpc/assets/token-icons/"
		if r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path, prefix) {
			return "", false
		}
		name := strings.TrimPrefix(r.URL.Path, prefix)
		if len(name) > 32 || !strings.HasSuffix(name, ".svg") || name != path.Base(name) {
			return "", false
		}
		for _, c := range strings.TrimSuffix(name, ".svg") {
			if c < 'a' || c > 'z' {
				return "", false
			}
		}
		return strings.TrimPrefix(r.URL.Path, "/rpc"), name != ".svg"
	}
}
