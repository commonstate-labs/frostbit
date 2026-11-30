package main

                                                                           
                                                                            
                                                                        
import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"dex/config"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/vm"

	"google.golang.org/protobuf/proto"
)

var lifecycleStressChains = []string{"arb", "base", "bnb", "btc", "eth", "trx"}

const lifecycleStressTRXRef = "0x0000000000000000000000000000000000007100"

func configureMinerLifecycleStress(spec *minerLifecycleNodeSpec, cfg *config.Config, genesis *config.GenesisConfig, peers []PeerInfo) error {
	if spec.Topology != "physical19" || (!spec.Observer && (spec.Slot < 0 || spec.Slot >= 19)) || genesis == nil || genesis.EffectiveChainID() != protocol.Local20ChainID || len(peers) != 19 {
		return fmt.Errorf("stress fixture requires physical19 Local20 and 19 genesis peers")
	}
	if !cfg.Frost.Enabled || len(cfg.Frost.Chains) != len(lifecycleStressChains) || cfg.Frost.Vault.DefaultK != 4 || cfg.Frost.Vault.MinK != 4 || cfg.Frost.Vault.Count != 1 {
		return fmt.Errorf("stress fixture requires the six-chain physical20-frost-stress profile")
	}
	wantGuardian := testDualCustodyFrostConfig().Guardian
	if cfg.Frost.Guardian.BTCPublicKey != wantGuardian.BTCPublicKey || cfg.Frost.Guardian.AccountPublicKey != wantGuardian.AccountPublicKey {
		return fmt.Errorf("stress fixture requires its public test Guardian identity")
	}
	endpoint, err := lifecycleGuardianEndpoint(spec, peers)
	if err != nil {
		return err
	}
	for _, name := range lifecycleStressChains {
		chain, ok := cfg.Frost.Chains[name]
		if !ok || chain.VaultsPerChain != 1 || len(chain.InitialGroupPubkeys) != 0 || len(chain.VaultRefs) != 0 || chain.DepositProtocol != 0 || chain.DepositDexChainID != 0 {
			return fmt.Errorf("stress %s requires one unbound online-DKG Vault", name)
		}
		if name == "btc" {
			chain.BTCNetwork = "testnet3"
		} else {
			if name == "trx" && len(chain.OnlineDKGVaultRefs) == 0 {
				chain.OnlineDKGVaultRefs = []string{lifecycleStressTRXRef}
			}
			if len(chain.OnlineDKGVaultRefs) != 1 {
				return fmt.Errorf("stress %s requires one synthetic online-DKG reference", name)
			}
			if err := config.ValidateDepositConfig(name, protocol.DepositProtocolVault, protocol.Local20ChainID, chain.OnlineDKGVaultRefs); err != nil {
				return err
			}
		}
		cfg.Frost.Chains[name] = chain
	}
	cfg.Frost.Guardian.Endpoint = endpoint.String()
	if err := config.ValidateVaultCommitteePolicy(cfg.Frost); err != nil {
		return err
	}
	return config.ValidateOnlineDKGVaultRefs(cfg.Frost)
}

                                                                             
                                                                             
                                                                        
func configureLifecycleStressDeposits(sv vm.StateView) error {
	type update struct {
		key string
		raw []byte
	}
	writes := make([]update, 0, 5)
	for _, name := range lifecycleStressChains {
		if name == "btc" {
			continue
		}
		key := keys.KeyFrostVaultConfig(name, 0)
		raw, exists, err := sv.Get(key)
		if err != nil || !exists {
			return fmt.Errorf("stress missing initial %s vault config: %v", name, err)
		}
		var cfg pb.FrostVaultConfig
		if proto.Unmarshal(raw, &cfg) != nil || cfg.Chain != name || cfg.VaultCount != 1 || cfg.DepositProtocol != 0 || cfg.DepositDexChainId != 0 {
			return fmt.Errorf("stress %s is not an unbound H0 vault config", name)
		}
		raw, exists, err = sv.Get(keys.KeyFrostVaultState(name, 0))
		var state pb.FrostVaultState
		if err != nil || !exists || proto.Unmarshal(raw, &state) != nil || state.Chain != name || len(state.GroupPubkey) != 0 || state.Status == vm.VaultStatusActive {
			return fmt.Errorf("stress %s must still have an unactivated empty key", name)
		}
		cfg.DepositProtocol, cfg.DepositDexChainId = protocol.DepositProtocolVault, protocol.Local20ChainID
		if err := config.ValidateDepositConfig(name, cfg.DepositProtocol, cfg.DepositDexChainId, cfg.VaultRefs); err != nil {
			return err
		}
		raw, err = proto.Marshal(&cfg)
		if err != nil {
			return err
		}
		writes = append(writes, update{key, raw})
	}
	for _, write := range writes {
		sv.Set(write.key, write.raw)
	}
	return nil
}

func seedMinerLifecycleStress(t *testing.T, spec *minerLifecycleNodeSpec, node *NodeInstance) error {
	if spec.Resume {
		return nil
	}
	_, height := node.ConsensusManager.GetLastAccepted()
	if height != 0 {
		return fmt.Errorf("stress deposit fixture may only run before block 1")
	}
	sv := lifecycleStateView(node)
	if err := configureLifecycleStressDeposits(sv); err != nil {
		return err
	}
	if err := commitLifecycleFixture(node, sv); err != nil {
		return err
	}
	writeLifecycleJSON(t, filepath.Join(filepath.Dir(spec.DataDir), "funded-fixture.json"), map[string]any{
		"kind": "synthetic-six-chain-stress", "chain_id": protocol.Local20ChainID,
		"creation_boundary": minerLifecycleFixtureBoundary("stress"), "chains": lifecycleStressChains,
		"asset_source":             "network-init genesis allocations; no additional fixture supply or balances",
		"account_deposit_protocol": protocol.DepositProtocolVault, "account_deposit_chain_id": protocol.Local20ChainID,
	})
	return nil
}

func lifecycleStressTestConfig() *config.Config {
	cfg := config.DefaultConfig()
	cfg.Frost.Guardian = testDualCustodyFrostConfig().Guardian
	cfg.Frost.Vault.Count = 1
	for _, name := range lifecycleStressChains {
		chain := cfg.Frost.Chains[name]
		if name != "btc" && name != "trx" {
			chain.OnlineDKGVaultRefs = []string{"0x0000000000000000000000000000000000001234"}
		}
		cfg.Frost.Chains[name] = chain
	}
	return cfg
}

func TestMinerLifecycleStressPreservesGenesisAssets(t *testing.T) {
	genesis := config.DefaultGenesisConfig()
	genesis.ChainID = protocol.Local20ChainID
	before, _ := json.Marshal(genesis)
	cfg := lifecycleStressTestConfig()
	spec := &minerLifecycleNodeSpec{Fixture: "stress", Topology: "physical19", SlotZeroEndpoint: "192.168.1.9:6000", GuardianEndpoint: "http://192.168.1.9:23750"}
	peers := make([]PeerInfo, 19)
	peers[0].AdvertiseAddr = spec.SlotZeroEndpoint
	if err := configureMinerLifecycleStress(spec, cfg, genesis, peers); err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(genesis)
	if string(before) != string(after) || len(cfg.Frost.Chains) != 6 || cfg.Frost.Chains["btc"].BTCNetwork != "testnet3" || cfg.Frost.Chains["trx"].OnlineDKGVaultRefs[0] != lifecycleStressTRXRef {
		t.Fatal("stress configuration changed genesis assets or lost a chain")
	}
	if err := validateFrostStartupMinerSet(nil, cfg.Frost); err == nil {
		t.Fatal("stress must retain normal bootstrap miner checks")
	}
	for _, name := range lifecycleStressChains {
		if cfg.Frost.Chains[name].DepositProtocol != 0 || len(cfg.Frost.Chains[name].VaultRefs) != 0 {
			t.Fatal("runtime profile must not masquerade as a completed ceremony")
		}
	}
	if err := seedMinerLifecycleStress(t, &minerLifecycleNodeSpec{Resume: true}, nil); err != nil {
		t.Fatal("resume must not access or mutate genesis state")
	}
}

func TestMinerLifecycleStressOnlyChangesFiveDepositConfigs(t *testing.T) {
	cfg := lifecycleStressTestConfig()
	trx := cfg.Frost.Chains["trx"]
	trx.OnlineDKGVaultRefs = []string{lifecycleStressTRXRef}
	cfg.Frost.Chains["trx"] = trx
	data := map[string]string{"balance_sentinel": "unchanged", "token_sentinel": "unchanged"}
	configs := buildVaultConfigs(cfg.Frost, 19)
	for name, vc := range configs {
		raw, _ := proto.Marshal(vc)
		data[keys.KeyFrostVaultConfig(name, 0)] = string(raw)
		raw, _ = proto.Marshal(&pb.FrostVaultState{Chain: name, KeyEpoch: 1, Status: "PENDING", CommitteeMembers: []string{"retained"}})
		data[keys.KeyFrostVaultState(name, 0)] = string(raw)
	}
	reads, scans := 0, 0
	sv := vm.NewStateView(func(key string) ([]byte, error) { reads++; return []byte(data[key]), nil }, func(string) (map[string][]byte, error) { scans++; return nil, nil })
	if err := configureLifecycleStressDeposits(sv); err != nil {
		t.Fatal(err)
	}
	if reads != 10 || scans != 0 || len(sv.Diff()) != 5 {
		t.Fatalf("H0 work reads=%d scans=%d writes=%d", reads, scans, len(sv.Diff()))
	}
	for _, op := range sv.Diff() {
		var got pb.FrostVaultConfig
		if op.IsDel() || proto.Unmarshal(op.GetValue(), &got) != nil || got.DepositProtocol != 2 || got.DepositDexChainId != protocol.Local20ChainID {
			t.Fatal("unexpected H0 write")
		}
		got.DepositProtocol, got.DepositDexChainId = 0, 0
		if !proto.Equal(&got, configs[got.Chain]) || op.GetKey() != keys.KeyFrostVaultConfig(got.Chain, 0) || got.Chain == "btc" {
			t.Fatal("H0 fixture modified fields outside the deposit binding")
		}
	}
	if err := configureLifecycleStressDeposits(sv); err == nil {
		t.Fatal("replaying an already-bound H0 fixture must fail")
	}
}

                                                                           
                                                                    
func TestMinerLifecycleStressGeneratedPreflight(t *testing.T) {
	root := os.Getenv("DEX_STRESS_PREFLIGHT_ROOT")
	if root == "" {
		t.Skip("optional generated stress network preflight")
	}
	network := filepath.Join(root, "network")
	cfg, err := config.LoadFromDir(network)
	if err != nil {
		t.Fatal(err)
	}
	genesis, err := config.LoadGenesisConfig(filepath.Join(network, "genesis.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, peers, err := loadPeerManifestInfo(filepath.Join(network, "peers.json"))
	if err != nil || len(peers) != 19 {
		t.Fatalf("generated peers: %d %v", len(peers), err)
	}
	spec := &minerLifecycleNodeSpec{Fixture: "stress", Topology: "physical19", SlotZeroEndpoint: "192.168.1.9:6000", GuardianEndpoint: "http://192.168.1.9:23750"}
	if err := configureMinerLifecycleStress(spec, cfg, genesis, peers); err != nil {
		t.Fatal(err)
	}
	if err := validateFrostStartupMinerSet(peers, cfg.Frost); err != nil {
		t.Fatal(err)
	}
	if len(genesis.Tokens) != 16 || len(genesis.Alloc) < 19 {
		t.Fatal("complete stress token allocations missing")
	}
	for _, peer := range peers {
		alloc, ok := genesis.Alloc[peer.Address]
		if !ok {
			t.Fatal("validator allocation absent")
		}
		for _, token := range genesis.Tokens {
			if !simPositiveBalance(alloc.Balances[token.Address].Balance) {
				t.Fatalf("validator %s lacks %s", peer.Address, token.Address)
			}
		}
	}
	for _, vc := range buildVaultConfigs(cfg.Frost, 19) {
		if err := config.ValidateOnChainVaultCommitteePolicy(vc); err != nil {
			t.Fatal(err)
		}
	}
}
