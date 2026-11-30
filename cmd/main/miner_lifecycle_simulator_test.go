package main

                                                                              
                                                                               
import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dex/config"
	"dex/protocol"
)

const minerLifecycleSimulatorConfigLimit = 16 << 10

                                                                               
                                                                               
type minerLifecycleSimulatorConfig struct {
	Transfers         bool  `json:"transfers"`
	WitnessReg        bool  `json:"witness_reg"`
	Recharge          bool  `json:"recharge"`
	WitnessVote       bool  `json:"witness_vote"`
	Withdraw          bool  `json:"withdraw"`
	Orders            bool  `json:"orders"`
	FutureOrders      bool  `json:"future_orders"`
	MassOrders        bool  `json:"mass_orders"`
	Arbitration       bool  `json:"arbitration"`
	TargetTxsPerBlock int64 `json:"target_txs_per_block"`
	RateBlockSeconds  int64 `json:"rate_block_seconds"`
	WithdrawInterval  int64 `json:"withdraw_interval_seconds"`
}

func loadMinerLifecycleSimulatorConfig(spec *minerLifecycleNodeSpec, chainID uint64) (*minerLifecycleSimulatorConfig, error) {
	path := filepath.Join(spec.Root, fmt.Sprintf("node-%02d", spec.Slot), "simulator-config.json")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("simulator opt-in: %w", err)
	}
	if spec.Topology != "physical19" || chainID != protocol.Local20ChainID || spec.Slot < 0 || spec.Slot >= 19 {
		return nil, fmt.Errorf("simulator opt-in requires physical19 Local20 slot 0..18")
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > minerLifecycleSimulatorConfigLimit {
		return nil, fmt.Errorf("simulator opt-in requires a regular nonempty configuration of at most %d bytes", minerLifecycleSimulatorConfigLimit)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("simulator opt-in: %w", err)
	}
	defer file.Close()
	decoder := json.NewDecoder(io.LimitReader(file, minerLifecycleSimulatorConfigLimit+1))
	decoder.DisallowUnknownFields()
	var result *minerLifecycleSimulatorConfig
	if err := decoder.Decode(&result); err != nil {
		return nil, fmt.Errorf("simulator opt-in JSON: %w", err)
	}
	if result == nil {
		return nil, fmt.Errorf("simulator opt-in requires a JSON object")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("simulator opt-in requires exactly one JSON object")
	}
	if result.TargetTxsPerBlock < 1 || result.TargetTxsPerBlock > simMaxTargetTxsPerBlock {
		return nil, fmt.Errorf("simulator target_txs_per_block must be in 1..%d", simMaxTargetTxsPerBlock)
	}
	if result.RateBlockSeconds < simMinRateBlockSeconds || result.RateBlockSeconds > simMaxRateBlockSeconds {
		return nil, fmt.Errorf("simulator rate_block_seconds must be in %d..%d", simMinRateBlockSeconds, simMaxRateBlockSeconds)
	}
	if result.WithdrawInterval < simMinWithdrawIntervalSeconds || result.WithdrawInterval > simMaxWithdrawIntervalSeconds {
		return nil, fmt.Errorf("simulator withdraw_interval_seconds must be in %d..%d", simMinWithdrawIntervalSeconds, simMaxWithdrawIntervalSeconds)
	}
	return result, nil
}

func newMinerLifecycleSimulator(spec *minerLifecycleNodeSpec, node *NodeInstance, cfg *config.Config, genesis *config.GenesisConfig, input *minerLifecycleSimulatorConfig) *TxSimulator {
	if input == nil {
		return nil
	}
	sim := NewTxSimulator([]*NodeInstance{node}, cfg.Frost, cfg.Witness, genesis)
	sim.setTargetPartition(spec.Slot, 19)
	sim.applyConfig(simulatorConfigDTO{
		Transfers: input.Transfers, WitnessReg: input.WitnessReg, Recharge: input.Recharge,
		WitnessVote: input.WitnessVote, Withdraw: input.Withdraw, Orders: input.Orders,
		FutureOrders: input.FutureOrders, MassOrders: input.MassOrders, Arbitration: input.Arbitration,
		TargetTxsPerBlock: input.TargetTxsPerBlock, RateBlockSeconds: input.RateBlockSeconds,
		WithdrawInterval: input.WithdrawInterval,
	})
	return sim
}

func lifecycleSimulatorConfigFile(t *testing.T, spec *minerLifecycleNodeSpec, body string) string {
	t.Helper()
	path := filepath.Join(spec.Root, fmt.Sprintf("node-%02d", spec.Slot), "simulator-config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMinerLifecycleSimulatorOptIn(t *testing.T) {
	const valid = `{"target_txs_per_block":5000,"rate_block_seconds":1,"withdraw_interval_seconds":15}`
	for _, tc := range []struct {
		name, topology, body string
		chainID              uint64
		slot                 int
		valid                bool
	}{
		{name: "staged off", topology: "physical19", body: valid, chainID: protocol.Local20ChainID, valid: true},
		{name: "last partition", topology: "physical19", body: valid, chainID: protocol.Local20ChainID, slot: 18, valid: true},
		{name: "other topology", topology: "local22", body: valid, chainID: protocol.Local20ChainID},
		{name: "other chain", topology: "physical19", body: valid, chainID: protocol.ProductionChainID},
		{name: "excluded slot", topology: "physical19", body: valid, chainID: protocol.Local20ChainID, slot: 19},
		{name: "negative slot", topology: "physical19", body: valid, chainID: protocol.Local20ChainID, slot: -1},
		{name: "unknown field", topology: "physical19", body: strings.Replace(valid, "{", `{"enable":true,`, 1), chainID: protocol.Local20ChainID},
		{name: "read only field", topology: "physical19", body: strings.Replace(valid, "{", `{"target_partitions":1,`, 1), chainID: protocol.Local20ChainID},
		{name: "trailing JSON", topology: "physical19", body: valid + `{}`, chainID: protocol.Local20ChainID},
		{name: "null", topology: "physical19", body: `null`, chainID: protocol.Local20ChainID},
		{name: "empty", topology: "physical19", body: ``, chainID: protocol.Local20ChainID},
		{name: "missing rates", topology: "physical19", body: `{}`, chainID: protocol.Local20ChainID},
		{name: "oversize", topology: "physical19", body: valid + strings.Repeat(" ", minerLifecycleSimulatorConfigLimit), chainID: protocol.Local20ChainID},
		{name: "target too high", topology: "physical19", body: strings.Replace(valid, "5000", "5001", 1), chainID: protocol.Local20ChainID},
		{name: "target zero", topology: "physical19", body: strings.Replace(valid, "5000", "0", 1), chainID: protocol.Local20ChainID},
		{name: "rate too high", topology: "physical19", body: strings.Replace(valid, `"rate_block_seconds":1`, `"rate_block_seconds":61`, 1), chainID: protocol.Local20ChainID},
		{name: "rate zero", topology: "physical19", body: strings.Replace(valid, `"rate_block_seconds":1`, `"rate_block_seconds":0`, 1), chainID: protocol.Local20ChainID},
		{name: "withdraw too high", topology: "physical19", body: strings.Replace(valid, `"withdraw_interval_seconds":15`, `"withdraw_interval_seconds":3601`, 1), chainID: protocol.Local20ChainID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := &minerLifecycleNodeSpec{Root: t.TempDir(), Topology: tc.topology, Slot: tc.slot}
			lifecycleSimulatorConfigFile(t, spec, tc.body)
			got, err := loadMinerLifecycleSimulatorConfig(spec, tc.chainID)
			if tc.valid {
				if err != nil || got == nil || got.Orders || got.Transfers {
					t.Fatalf("staging config = %+v, err=%v", got, err)
				}
			} else if err == nil || got != nil {
				t.Fatalf("invalid opt-in accepted: %+v, err=%v", got, err)
			}
		})
	}
}

func TestMinerLifecycleSimulatorAbsentPreservesStartup(t *testing.T) {
	spec := &minerLifecycleNodeSpec{Root: t.TempDir(), Topology: "other", Slot: 19}
	input, err := loadMinerLifecycleSimulatorConfig(spec, protocol.Local20ChainID)
	if err != nil || input != nil {
		t.Fatalf("absent opt-in = %+v, err=%v", input, err)
	}
	if sim := newMinerLifecycleSimulator(nil, nil, nil, nil, input); sim != nil {
		t.Fatal("absent opt-in constructed a simulator")
	}
}

func TestMinerLifecycleSimulatorRejectsNonRegularConfig(t *testing.T) {
	spec := &minerLifecycleNodeSpec{Root: t.TempDir(), Topology: "physical19"}
	path := filepath.Join(spec.Root, "node-00", "simulator-config.json")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if result, err := loadMinerLifecycleSimulatorConfig(spec, protocol.Local20ChainID); err == nil || result != nil {
		t.Fatalf("directory accepted: %+v, err=%v", result, err)
	}
}

func TestMinerLifecycleSimulatorPreparationDoesNotSubmit(t *testing.T) {
	input := &minerLifecycleSimulatorConfig{
		Transfers: true, WitnessReg: true, Recharge: true, WitnessVote: true, Withdraw: true,
		Orders: true, FutureOrders: true, MassOrders: true, Arbitration: true,
		TargetTxsPerBlock: 5000, RateBlockSeconds: 1, WithdrawInterval: 15,
	}
	cfg := config.DefaultConfig()
	var total int64
	for slot := 0; slot < 19; slot++ {
		                                                                          
		                                                                          
		node := &NodeInstance{ID: slot}
		sim := newMinerLifecycleSimulator(&minerLifecycleNodeSpec{Slot: slot}, node, cfg, nil, input)
		got := sim.getConfig()
		if got.TargetPartitions != 19 || got.TargetPartitionID != int64(slot) || got.RateBlockSeconds != 1 || got.TargetTxsPerBlock != 5000 {
			t.Fatalf("slot %d wrong partition/rate: %+v", slot, got)
		}
		if !got.Transfers || !got.WitnessReg || !got.Recharge || !got.WitnessVote || !got.Withdraw || !got.Orders || !got.FutureOrders || !got.MassOrders || !got.Arbitration || got.WithdrawInterval != 15 {
			t.Fatalf("slot %d lost configured scenario: %+v", slot, got)
		}
		if len(sim.nodes) != 1 || sim.nodes[0] != node || len(sim.nonces) != 0 || len(sim.accountSubmissions) != 0 || len(sim.capitalPending) != 0 {
			t.Fatalf("slot %d preparation changed account submissions", slot)
		}
		total += got.LocalTxsPerBlock
	}
	if total != 5000 {
		t.Fatalf("19 partition sum=%d, want 5000", total)
	}
}
