package main

                                                                                
                                                                                 
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"dex/config"
	"dex/consensus"
	"dex/frost/ceremony"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/utils"
)

type minerLifecycleNodeSpec struct {
	Root, NetworkDir, Address, Endpoint, DataDir, Fixture string
	Topology, GuardianEndpoint, SlotZeroEndpoint          string
	Slot                                                  int
	Resume, Observer                                      bool
}

type minerLifecycleIdentities struct {
	ChainID uint64                   `json:"chain_id"`
	Nodes   []minerLifecycleIdentity `json:"nodes"`
}

type minerLifecycleIdentity struct {
	Slot     int    `json:"slot"`
	Address  string `json:"address"`
	Endpoint string `json:"endpoint"`
}

                                                                              
                                                                                 
var minerLifecycleConfigure func(*testing.T, *minerLifecycleNodeSpec, *config.Config, *config.GenesisConfig, []PeerInfo) error
var minerLifecycleGenesisFixture func(*testing.T, *minerLifecycleNodeSpec, *NodeInstance, *config.Config, *config.GenesisConfig, []PeerInfo) error
var minerLifecycleRuntimeFixture func(*testing.T, *minerLifecycleNodeSpec, *NodeInstance, *config.Config) error

func TestMinerLifecycleAcceptanceNode(t *testing.T) {
	root := os.Getenv("DEX_MINER_LIFECYCLE_ROOT")
	if root == "" {
		t.Skip("opt-in isolated Local20 subprocess")
	}
	root, err := filepath.Abs(root)
	if err != nil || !strings.HasPrefix(filepath.Base(root), "miner-lifecycle-local20-") {
		t.Fatal("dedicated miner-lifecycle-local20-* directory required")
	}
	slot, err := strconv.Atoi(os.Getenv("DEX_MINER_LIFECYCLE_SLOT"))
	if err != nil || slot < 0 || slot > 99 {
		t.Fatal("invalid isolated node slot")
	}
	spec := &minerLifecycleNodeSpec{Root: root, NetworkDir: filepath.Join(root, "network"), Slot: slot,
		DataDir: filepath.Join(root, fmt.Sprintf("node-%02d", slot), "data"), Fixture: os.Getenv("DEX_MINER_LIFECYCLE_FIXTURE"), Resume: os.Getenv("DEX_MINER_LIFECYCLE_RESUME") == "true",
		Topology: os.Getenv("DEX_MINER_LIFECYCLE_TOPOLOGY"), GuardianEndpoint: os.Getenv("DEX_MINER_LIFECYCLE_GUARDIAN_ENDPOINT")}
	spec.Observer = os.Getenv("DEX_MINER_LIFECYCLE_OBSERVER") == "true"
	if spec.Fixture == "" {
		spec.Fixture = "none"
	}
	var identities minerLifecycleIdentities
	readLifecycleJSON(t, filepath.Join(spec.NetworkDir, "identities.json"), &identities)
	if identities.ChainID != protocol.Local20ChainID {
		t.Fatalf("Local20 chain ID required: %d", identities.ChainID)
	}
	for _, id := range identities.Nodes {
		if id.Slot == slot {
			spec.Address, spec.Endpoint = id.Address, id.Endpoint
		}
	}
	if spec.Observer {
		if len(identities.Nodes) < 19 || identities.Nodes[1].Slot != 1 {
			t.Fatal("observer requires the physical19 public identity manifest")
		}
		entries, err := os.ReadDir(filepath.Join(spec.NetworkDir, "secrets"))
		if err != nil || len(entries) != 1 || !entries[0].Type().IsRegular() || !strings.HasSuffix(entries[0].Name(), ".key") {
			t.Fatal("observer requires its own identity key")
		}
		spec.Address = strings.TrimSuffix(entries[0].Name(), ".key")
		host, _, err := net.SplitHostPort(identities.Nodes[1].Endpoint)
		if err != nil {
			t.Fatal(err)
		}
		spec.Endpoint = net.JoinHostPort(host, "6001")
	}
	host, port, err := net.SplitHostPort(spec.Endpoint)
	basePort := 23600
	if configured := os.Getenv("DEX_MINER_LIFECYCLE_BASE_PORT"); configured != "" {
		var baseErr error
		basePort, baseErr = strconv.Atoi(configured)
		if baseErr != nil || basePort < 1024 || basePort > 65435 {
			t.Fatal("invalid isolated base port")
		}
	}
	if err := validateMinerLifecycleIdentity(spec, identities, basePort, lifecycleLocalIP); err != nil {
		t.Fatal(err)
	}
	listenAddr, err := minerLifecycleListenAddress(spec.Endpoint, spec.Topology, os.Getenv("DEX_MINER_LIFECYCLE_LOCAL_WALLET"))
	if err != nil {
		t.Fatal(err)
	}
	if spec.Topology == "physical19" {
		spec.SlotZeroEndpoint = identities.Nodes[0].Endpoint
	}
	if err := os.MkdirAll(filepath.Dir(spec.DataDir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := logs.EnableFileOutput(filepath.Join(filepath.Dir(spec.DataDir), "node.log")); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFromDir(spec.NetworkDir)
	if err != nil {
		t.Fatal(err)
	}
	genesis, err := config.LoadGenesisConfig(filepath.Join(spec.NetworkDir, "genesis.json"))
	if err != nil {
		t.Fatal(err)
	}
	manifest, peers, err := loadPeerManifestInfo(filepath.Join(spec.NetworkDir, "peers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := validatePeerManifestChainID(manifest, genesis.EffectiveChainID()); err != nil {
		t.Fatal(err)
	}
	if genesis.EffectiveChainID() != protocol.Local20ChainID {
		t.Fatal("unexpected genesis chain")
	}
	simulatorConfig, err := loadMinerLifecycleSimulatorConfig(spec, genesis.EffectiveChainID())
	if err != nil {
		t.Fatal(err)
	}
	if spec.Topology == "physical19" {
		if err := validatePhysicalLifecyclePeers(identities, peers); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(filepath.Join(spec.NetworkDir, "secrets"))
		if err != nil || len(entries) != 1 || entries[0].IsDir() || entries[0].Name() != spec.Address+".key" {
			t.Fatal("physical fixture requires only this miner's identity secret")
		}
	}
	pb.SetDefaultChainID(protocol.Local20ChainID)
	controlToken, err := os.ReadFile(filepath.Join(root, "control-token"))
	if err != nil || config.ValidateExplorerServiceToken(strings.TrimSpace(string(controlToken))) != nil {
		t.Fatal("dedicated control-token file required")
	}
	t.Setenv(config.ExplorerServiceTokenEnv, strings.TrimSpace(string(controlToken)))
	wipeBytes(controlToken)
	if minerLifecycleConfigure != nil {
		if err := minerLifecycleConfigure(t, spec, cfg, genesis, peers); err != nil {
			t.Fatal(err)
		}
	}
	cfg.ExplorerObserver = spec.Observer || (spec.Topology == "" && slot == 0)
	keyBytes, err := os.ReadFile(filepath.Join(spec.NetworkDir, "secrets", spec.Address+".key"))
	if err != nil {
		t.Fatal(err)
	}
	key := utils.NewKeyManager()
	if err := key.InitKey(strings.TrimSpace(string(keyBytes))); err != nil {
		t.Fatal("invalid isolated secret")
	}
	wrap := sha256.Sum256(append([]byte("miner-lifecycle-test-wrap/"), keyBytes...))
	wipeBytes(keyBytes)
	if key.GetAddress() != spec.Address {
		t.Fatal("fixture identity mismatch")
	}
	digest, err := ceremony.ComputePeerManifestDigest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	mode := LateJoin
	nodeID := slot
	if peer, ok := findPeerByAddress(peers, spec.Address); ok {
		mode = GenesisBootstrap
		nodeID = peer.Index
	}
	bootstrap := make([]BootstrapEndpoint, len(manifest.BootstrapEndpoints))
	for i, p := range manifest.BootstrapEndpoints {
		bootstrap[i] = BootstrapEndpoint{Address: p.Address, Endpoint: p.Endpoint}
	}
	launcher, err := NewNodeLauncher(NodeConfig{ID: nodeID, KeyManager: key, Port: port, DataPath: spec.DataDir,
		ListenAddr: listenAddr, AdvertiseAddr: spec.Endpoint, BootstrapEndpoints: bootstrap, GenesisPeers: peers,
		Mode: mode, Config: cfg, GenesisConfig: genesis, FrostConfig: cfg.Frost, FrostWrapKey: wrap[:],
		NetworkChainID: protocol.Local20ChainID, FrostPeerManifestDigest: digest, ResumeFromExisting: spec.Resume,
		EnableOperatorControlAPI: simulatorConfig != nil})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer stopCancel()
		_ = launcher.Stop(stopCtx)
	}()
	node := launcher.Instance()
	if err := initializeNode(node, cfg, genesis.EffectiveChainID()); err != nil {
		t.Fatal(err)
	}
	if err := installBootstrapRouting(node, bootstrap); err != nil {
		t.Fatal(err)
	}
	_, height := node.ConsensusManager.GetLastAccepted()
	if spec.Resume && height == 0 {
		t.Fatal("resume requires a nonzero durable test-chain height; refusing to reseed")
	}
	if !spec.Resume && height > 0 {
		t.Fatal("nonempty test chain requires explicit resume; refusing to reseed")
	}
	fresh := !spec.Resume || height == 0
	if fresh {
		bootstrapFrost := cfg.Frost
		if spec.Fixture == "funded-inflight" || spec.Fixture == "funded-handover" {
			                                                               
			                                                         
			bootstrapFrost.Enabled = false
			bootstrapFrost.Chains = nil
		}
		if err := seedTrustedGenesisState(node, peers, genesis, bootstrapFrost, mode == GenesisBootstrap); err != nil {
			t.Fatal(err)
		}
	}
	if err := postBootstrapInitCertChain(node, cfg, mode, fresh, peers, genesis); err != nil {
		t.Fatal(err)
	}
	store := node.ConsensusManager.Node.GetBlockStore().(*consensus.RealBlockStore)
	if fresh && spec.Fixture != "none" {
		if minerLifecycleGenesisFixture == nil {
			t.Fatal("requested funded fixture is not linked into this test binary")
		}
		if err := minerLifecycleGenesisFixture(t, spec, node, cfg, genesis, peers); err != nil {
			t.Fatal(err)
		}
	}
	if err := node.DBManager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	tracker := store.GetExecutor().LivenessTracker.(*liveness.Tracker)
	tracker.ReloadFromDB()
	if _, err := node.DBManager.ReconcileMinerIndexFromLiveness(tracker); err != nil {
		t.Fatal(err)
	}
	if err := store.RecoverDurableRuntimeTail(); err != nil {
		t.Fatal(err)
	}
	if spec.Fixture != "none" {
		if minerLifecycleRuntimeFixture == nil {
			t.Fatal("requested fixture runtime is not linked into this test binary")
		}
		if err := minerLifecycleRuntimeFixture(t, spec, node, cfg); err != nil {
			t.Fatal(err)
		}
	}
	_, height = node.ConsensusManager.GetLastAccepted()
	writeLifecycleJSON(t, filepath.Join(filepath.Dir(spec.DataDir), "runtime-frost-public.json"), cfg.Frost)
	writeLifecycleJSON(t, filepath.Join(filepath.Dir(spec.DataDir), "prepared.json"), map[string]any{
		"slot": slot, "address": spec.Address, "endpoint": spec.Endpoint, "fixture": spec.Fixture, "height": height,
		"topology": spec.Topology, "guardian_endpoint": cfg.Frost.Guardian.Endpoint, "frost_enabled": cfg.Frost.Enabled,
		"fixture_boundary": minerLifecycleFixtureBoundary(spec.Fixture),
		"state_root":       hex.EncodeToString(node.DBManager.GetStateFingerprint()), "genesis_validators": len(peers), "pid": os.Getpid()})
	for {
		if _, err := os.Stat(filepath.Join(root, fmt.Sprintf("stop-%02d", slot))); err == nil {
			return
		}
		if _, err := os.Stat(filepath.Join(root, "start-network")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
	if fresh {
		expected, err := os.ReadFile(filepath.Join(root, "start-network"))
		if err != nil || strings.TrimSpace(string(expected)) != hex.EncodeToString(node.DBManager.GetStateFingerprint()) {
			t.Fatal("fresh node does not match sealed pre-network state root")
		}
	}
	                                                                           
	                                                                             
	if node.startCertSigning != nil {
		node.startCertSigning()
		node.startCertSigning = nil
	}
	lateJoinGate, err := configureFrostLateJoinSyncGate(node, mode, cfg.Frost)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Frost.Enabled {
		manager, shares, err := prepareFrostRuntime(node, cfg, preflightFrostSharesBeforeNetworking(mode))
		if err != nil {
			t.Fatal(err)
		}
		frostCtx, frostCancel := context.WithCancel(ctx)
		launcher.frostStartCancel = frostCancel
		launcher.frostStartDone = startFrostRuntimeAsyncAfterCatchup(frostCtx, node, manager, cfg, shares, lateJoinGate, mode == LateJoin)
	}
	                                                                         
	                                                                            
	simulator := newMinerLifecycleSimulator(spec, node, cfg, genesis, simulatorConfig)
	if simulator != nil {
		globalSimulator = simulator
	}
	ready, serverErr := make(chan int, 1), make(chan error, 2)
	go func() {
		if err := startHTTPServerWithSignal(node, ready, serverErr); err != nil {
			serverErr <- err
		}
	}()
	select {
	case <-ready:
		launcher.listenersBound = true
		close(launcher.httpReady)
	case err := <-serverErr:
		t.Fatal(err)
	case <-time.After(30 * time.Second):
		t.Fatal("isolated listener startup timeout")
	}
	if _, err := os.Stat(filepath.Join(root, "wallet-loopback.enabled")); err == nil {
		                                                                     
		                                                                         
		if basePort != 24600 || host != "192.168.1.4" || slot > 21 || !lifecycleLocalIP(host) {
			t.Fatal("wallet mirror requires the explicit local 22-node earnings topology")
		}
		listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", port))
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		original := node.Server
		tlsConfig := original.TLSConfig.Clone()
		tlsConfig.NextProtos = []string{"http/1.1"}
		mirror := &http.Server{Handler: minerLifecycleWalletHandler(original.Handler), TLSConfig: tlsConfig,
			ReadHeaderTimeout: original.ReadHeaderTimeout, ReadTimeout: original.ReadTimeout,
			WriteTimeout: original.WriteTimeout, IdleTimeout: original.IdleTimeout, MaxHeaderBytes: original.MaxHeaderBytes}
		defer mirror.Close()
		go func() {
			bounded := &guardedListener{Listener: listener, guard: newConnectionGuard(8, 8, nil)}
			if err := mirror.ServeTLS(bounded, "", ""); err != nil && err != http.ErrServerClosed {
				serverErr <- err
			}
		}()
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	cfg.Discovery.BootstrapPeers = bootstrapEndpointStrings(bootstrap)
	node.SenderManager.StartMinerIPDiscovery()
	node.SenderManager.StartServicePeerDiscovery()
	node.ConsensusManager.Start()
	node.ConsensusManager.ResetProposalTimer()
	go node.ConsensusManager.StartQuery()
	if simulator != nil {
		simulator.Start()
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case err := <-serverErr:
			t.Fatal(err)
		case <-ticker.C:
			id, h := node.ConsensusManager.GetLastAccepted()
			writeLifecycleJSON(t, filepath.Join(filepath.Dir(spec.DataDir), "status.json"), map[string]any{"slot": slot, "height": h, "block_id": id, "state_root": hex.EncodeToString(node.DBManager.GetStateFingerprint()), "local_state": tracker.GetMinerState(spec.Address), "active": tracker.GetActiveCount(), "pid": os.Getpid()})
			if _, err := os.Stat(filepath.Join(root, fmt.Sprintf("stop-%02d", slot))); err == nil {
				return
			}
		}
	}
}

func minerLifecycleWalletHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/local20/evm/nonce" && r.URL.Path != "/local20/evm/submit" {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func TestMinerLifecycleWalletMirrorRoutes(t *testing.T) {
	handler := minerLifecycleWalletHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		                                                                              
		if r.RemoteAddr != "127.0.0.1:1234" || r.Header.Get("X-Explorer-Service-Token") != "test-token" {
			t.Fatal("mirror changed the original request identity")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, path := range []string{"/local20/evm/nonce", "/local20/evm/submit", "/tx", "/miner/status", "/local20/evm/nonce/", "/getblock"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("X-Explorer-Service-Token", "test-token")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, r)
		want := http.StatusNotFound
		if path == "/local20/evm/nonce" || path == "/local20/evm/submit" {
			want = http.StatusNoContent
		}
		if response.Code != want {
			t.Fatalf("%s status=%d want=%d", path, response.Code, want)
		}
	}
}

func lifecycleLocalIP(host string) bool {
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() == nil || (!ip.IsPrivate() && !ip.IsLoopback()) {
		return false
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		local, _, err := net.ParseCIDR(addr.String())
		if err == nil && local.Equal(ip) {
			return true
		}
	}
	return false
}

func readLifecycleJSON(t *testing.T, path string, value any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, value); err != nil {
		t.Fatal(err)
	}
}
func writeLifecycleJSON(t *testing.T, path string, value any) {
	t.Helper()
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(temp, path); err != nil {
		t.Fatal(err)
	}
}
