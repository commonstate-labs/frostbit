package main

                                                                           
                                                                            
                                                                        
import (
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"dex/config"
	"dex/consensus"
	"dex/interfaces"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/types"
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
	cfg.Oracle.Enabled = false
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

var lifecycleStressFallbackPrices = map[string]string{
	"BTC": "44800", "ETH": "1460", "BNB": "438", "XRP": "0.74", "SOL": "56.7",
	"TRX": "0.278", "HYPE": "63.9", "ZEC": "600", "DOGE": "0.047", "LINK": "7.54",
	"ADA": "0.124", "XLM": "0.111", "BCH": "180", "LTC": "41.4", "NEAR": "2.11",
	"AVAX": "5.65", "UNI": "4.20", "SUI": "0.55", "DOT": "0.542", "AAVE": "91.4",
}

func parseDecimalToWad(raw string) (*big.Int, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "-") {
		return nil, false
	}
	intPart, fracPart, hasDot := strings.Cut(s, ".")
	if !hasDot {
		fracPart = ""
	}
	if intPart == "" && fracPart == "" {
		return nil, false
	}
	if len(fracPart) > 18 {
		fracPart = fracPart[:18]
	} else {
		fracPart += strings.Repeat("0", 18-len(fracPart))
	}
	digits := intPart + fracPart
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return nil, false
		}
	}
	v, ok := new(big.Int).SetString(digits, 10)
	return v, ok && v.Sign() > 0
}

func lifecycleStressBinanceURL() string {
	syms := make([]string, 0, len(protocol.SeedCryptoPerpBaseCodes))
	for _, code := range protocol.SeedCryptoPerpBaseCodes {
		syms = append(syms, `"`+code+`USDT"`)
	}
	return "https://data-api.binance.vision/api/v3/ticker/price?symbols=" + url.QueryEscape("["+strings.Join(syms, ",")+"]")
}

func fetchLifecycleStressPrices(client *http.Client, endpoint string, prev map[string]*big.Int) map[string]*big.Int {
	out := make(map[string]*big.Int, len(protocol.SeedCryptoPerpBaseCodes))
	for k, v := range prev {
		out[k] = v
	}
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err == nil {
		if resp, doErr := client.Do(req); doErr == nil {
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			if readErr == nil && resp.StatusCode == http.StatusOK {
				var rows []struct {
					Symbol string `json:"symbol"`
					Price  string `json:"price"`
				}
				if json.Unmarshal(body, &rows) == nil {
					for _, row := range rows {
						code := strings.TrimSuffix(strings.ToUpper(row.Symbol), "USDT")
						if wad, ok := parseDecimalToWad(row.Price); ok {
							out[code] = wad
						}
					}
				}
			}
		}
	}
	for _, code := range protocol.SeedCryptoPerpBaseCodes {
		if out[code] == nil {
			if wad, ok := parseDecimalToWad(lifecycleStressFallbackPrices[code]); ok {
				out[code] = wad
			}
		}
	}
	return out
}

func buildLifecycleStressOracleReport(from string, round uint64, nowSec int64, prices map[string]*big.Int, feedMeta map[string]*pb.OracleFeed) *pb.AnyTx {
	quotes := make([]*pb.OracleFeedQuote, 0, len(protocol.SeedCryptoPerpBaseCodes))
	for _, code := range protocol.SeedCryptoPerpBaseCodes {
		fid := protocol.OracleCryptoFeedID(code)
		feed := feedMeta[fid]
		price := prices[code]
		if !feed.GetEnabled() || price == nil || price.Sign() <= 0 {
			continue
		}
		minSrc := feed.MinSources
		if minSrc < 3 {
			minSrc = 3
		}
		quotes = append(quotes, &pb.OracleFeedQuote{
			FeedId:          fid,
			FeedVersion:     feed.Version,
			PriceWad:        price.String(),
			SourceCount:     minSrc,
			SourceSpreadBps: 0,
			MinSourceTs:     nowSec,
			MaxSourceTs:     nowSec,
		})
	}
	sort.Slice(quotes, func(i, j int) bool { return quotes[i].FeedId < quotes[j].FeedId })
	if len(quotes) == 0 {
		return nil
	}
	return &pb.AnyTx{
		Content: &pb.AnyTx_OracleReportTx{
			OracleReportTx: &pb.OracleReportTx{
				Base: &pb.BaseMessage{
					FromAddress: from,
					ChainId:     protocol.Local20ChainID,
					Fee:         strconv.FormatInt(protocol.MinRuntimeFeeRaw, 10),
					Nonce:       0,
				},
				Round:  round,
				Quotes: quotes,
			},
		},
	}
}

func startMinerLifecycleStressOracleFeeder(spec *minerLifecycleNodeSpec, node *NodeInstance) error {
	if spec == nil || spec.Fixture != "stress" || spec.Observer || node == nil || node.DBManager == nil || node.TxPool == nil || node.ConsensusManager == nil || node.KeyManager == nil {
		return nil
	}
	store, ok := node.ConsensusManager.Node.GetBlockStore().(*consensus.RealBlockStore)
	if !ok {
		return fmt.Errorf("stress oracle feeder requires RealBlockStore")
	}
	tracker, ok := store.GetExecutor().LivenessTracker.(*liveness.Tracker)
	if !ok {
		return fmt.Errorf("stress oracle feeder requires liveness.Tracker")
	}
	client := &http.Client{Timeout: 4 * time.Second}
	endpoint := lifecycleStressBinanceURL()
	stopCh := make(chan struct{})
	wakeCh := make(chan struct{}, 1)
	var (
		mu       sync.RWMutex
		prices   = fetchLifecycleStressPrices(client, endpoint, nil)
		wg       sync.WaitGroup
		lastSent uint64
		hasSent  bool
		cacheVer uint64
		feedMeta map[string]*pb.OracleFeed
	)
	loadFeeds := func(cfgVer uint64) map[string]*pb.OracleFeed {
		if feedMeta != nil && cacheVer == cfgVer {
			return feedMeta
		}
		ks := make([]string, 0, len(protocol.SeedCryptoPerpBaseCodes))
		for _, code := range protocol.SeedCryptoPerpBaseCodes {
			ks = append(ks, keys.KeyOracleFeed(protocol.OracleCryptoFeedID(code)))
		}
		kv, err := node.DBManager.GetKVs(ks)
		if err != nil {
			return nil
		}
		next := make(map[string]*pb.OracleFeed, len(ks))
		for _, raw := range kv {
			if len(raw) == 0 {
				continue
			}
			f := new(pb.OracleFeed)
			if proto.Unmarshal(raw, f) == nil && f.Enabled {
				next[f.FeedId] = f
			}
		}
		if len(next) == 0 {
			return nil
		}
		cacheVer, feedMeta = cfgVer, next
		return feedMeta
	}
	trySubmit := func() {
		_, h := node.ConsensusManager.GetLastAccepted()
		nextH := h + 1
		if !protocol.V11Active(protocol.Local20ChainID, nextH) || !tracker.IsActive(node.Address) {
			return
		}
		raw, err := node.DBManager.Get(keys.KeyOracleMeta())
		if err != nil || len(raw) == 0 {
			return
		}
		var gcfg pb.OracleGlobalConfig
		if proto.Unmarshal(raw, &gcfg) != nil || gcfg.RoundIntervalBlocks == 0 {
			return
		}
		round := protocol.OracleRoundForHeight(nextH, gcfg.RoundIntervalBlocks)
		if hasSent && round <= lastSent {
			return
		}
		if _, exists, err := node.DBManager.GetState(keys.KeyOracleRoundReport(round, node.Address)); err == nil && exists {
			lastSent, hasSent = round, true
			return
		}
		feeds := loadFeeds(gcfg.ConfigVersion)
		if len(feeds) == 0 {
			return
		}
		mu.RLock()
		snap := prices
		mu.RUnlock()
		tx := buildLifecycleStressOracleReport(node.Address, round, time.Now().Unix(), snap, feeds)
		if tx == nil {
			return
		}
		if _, err := txverify.SignWithKeyManager(tx, node.KeyManager); err != nil {
			logs.Warn("[StressOracle] sign failed round=%d: %v", round, err)
			return
		}
		if err := node.TxPool.SubmitTx(tx, "127.0.0.1", nil); err != nil {
			return
		}
		if node.SenderManager != nil {
			node.SenderManager.BroadcastTx(tx)
		}
		lastSent, hasSent = round, true
	}

	wg.Add(2)
	go func() {
		defer wg.Done()
		t := time.NewTicker(12 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-t.C:
				mu.RLock()
				cur := prices
				mu.RUnlock()
				next := fetchLifecycleStressPrices(client, endpoint, cur)
				mu.Lock()
				prices = next
				mu.Unlock()
			}
		}
	}()
	go func() {
		defer wg.Done()
		t := time.NewTicker(250 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-wakeCh:
				trySubmit()
			case <-t.C:
				trySubmit()
			}
		}
	}()
	if bus := node.ConsensusManager.GetEventBus(); bus != nil {
		bus.Subscribe(types.EventBlockFinalized, func(interfaces.Event) {
			select {
			case wakeCh <- struct{}{}:
			default:
			}
		})
	}
	prevStop := node.OracleReporterStop
	var stopOnce sync.Once
	node.OracleReporterStop = func() {
		stopOnce.Do(func() {
			close(stopCh)
			wg.Wait()
			if prevStop != nil {
				prevStop()
			}
		})
	}
	logs.Info("[StressOracle] Started physical19 stress oracle feeder node=%s", node.Address)
	return nil
}

func TestLifecycleStressOracleFeederHelpers(t *testing.T) {
	wad, ok := parseDecimalToWad("44801.16000000")
	if !ok || wad.String() != "44801160000000000000000" {
		t.Fatalf("parseDecimalToWad mismatch: ok=%v got=%v", ok, wad)
	}
	if _, bad := parseDecimalToWad("-1.5"); bad {
		t.Fatal("negative price accepted")
	}
	                                                                                    
	prev := map[string]*big.Int{"BTC": big.NewInt(123)}
	kept := fetchLifecycleStressPrices(&http.Client{Timeout: 50 * time.Millisecond}, "http://127.0.0.1:1/unreachable", prev)
	if kept["BTC"].Cmp(big.NewInt(123)) != 0 || kept["HYPE"] == nil || kept["HYPE"].Sign() <= 0 {
		t.Fatalf("fallback/cache behavior invalid: BTC=%v HYPE=%v", kept["BTC"], kept["HYPE"])
	}
	feeds := make(map[string]*pb.OracleFeed, len(protocol.SeedCryptoPerpBaseCodes))
	for _, code := range protocol.SeedCryptoPerpBaseCodes {
		fid := protocol.OracleCryptoFeedID(code)
		feeds[fid] = &pb.OracleFeed{FeedId: fid, Version: 1, MinSources: 3, Enabled: true}
	}
	tx := buildLifecycleStressOracleReport("0x1111111111111111111111111111111111111111", 7, 1700000000, kept, feeds)
	if tx == nil || tx.GetOracleReportTx() == nil || len(tx.GetOracleReportTx().Quotes) != len(protocol.SeedCryptoPerpBaseCodes) {
		t.Fatalf("unexpected oracle report tx: %+v", tx)
	}
	qs := tx.GetOracleReportTx().Quotes
	for i := 1; i < len(qs); i++ {
		if qs[i].FeedId <= qs[i-1].FeedId {
			t.Fatalf("quotes not strictly sorted at %d: %q <= %q", i, qs[i].FeedId, qs[i-1].FeedId)
		}
	}
	feeds[qs[0].FeedId] = nil
	filtered := buildLifecycleStressOracleReport(tx.GetBase().FromAddress, 7, 1700000000, kept, feeds)
	if got := filtered.GetOracleReportTx().GetQuotes(); len(got) != len(qs)-1 || (len(got) > 0 && got[0].FeedId != qs[1].FeedId) {
		t.Fatalf("missing feed was not skipped: %+v", got)
	}
	if err := startMinerLifecycleStressOracleFeeder(&minerLifecycleNodeSpec{Fixture: "stress", Observer: true}, nil); err != nil {
		t.Fatalf("observer must be skipped: %v", err)
	}
}
