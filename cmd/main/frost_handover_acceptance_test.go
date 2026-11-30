package main

import (
	"bytes"
	"dex/assetid"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"dex/config"
	"dex/db"
	"dex/frost/runtime/adapters"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	statedb "dex/stateDB"
	"dex/vm"

	"google.golang.org/protobuf/proto"
)

func TestFrostHandoverPhysicalTopology(t *testing.T) {
	ids := minerLifecycleIdentities{ChainID: protocol.Local20ChainID}
	for i := 0; i < 20; i++ {
		host := 40 + i
		if i == 19 {
			host = 28
		}
		ids.Nodes = append(ids.Nodes, minerLifecycleIdentity{Slot: i, Address: fmt.Sprintf("0x%040x", i+1), Endpoint: fmt.Sprintf("192.168.1.%d:6000", host)})
	}
	spec := minerLifecycleNodeSpec{Topology: "physical19", Fixture: "funded-handover", Slot: 0, Address: ids.Nodes[0].Address, Endpoint: ids.Nodes[0].Endpoint}
	local := func(host string) bool { return host == "192.168.1.40" }
	if err := validateMinerLifecycleIdentity(&spec, ids, 23600, local); err != nil {
		t.Fatal(err)
	}
	observer := minerLifecycleNodeSpec{Topology: "physical19", Fixture: "stress", Slot: 20, Observer: true, Address: fmt.Sprintf("0x%040x", 100), Endpoint: "192.168.1.41:6001"}
	observerHost := func(host string) bool { return host == "192.168.1.41" }
	if err := validateMinerLifecycleIdentity(&observer, ids, 6000, observerHost); err != nil {
		t.Fatalf("independent Explorer observer: %v", err)
	}
	observer.Address = ids.Nodes[0].Address
	if err := validateMinerLifecycleIdentity(&observer, ids, 6000, observerHost); err == nil {
		t.Fatal("observer accepted a validator identity")
	}
	for _, tc := range []struct {
		name   string
		mutate func(*minerLifecycleNodeSpec, *minerLifecycleIdentities)
	}{
		{"wrong-chain", func(_ *minerLifecycleNodeSpec, ids *minerLifecycleIdentities) { ids.ChainID++ }},
		{"wrong-fixture", func(s *minerLifecycleNodeSpec, _ *minerLifecycleIdentities) { s.Fixture = "funded-inflight" }},
		{"unknown-topology", func(s *minerLifecycleNodeSpec, _ *minerLifecycleIdentities) { s.Topology = "physical20" }},
		{"inactive-slot", func(s *minerLifecycleNodeSpec, _ *minerLifecycleIdentities) { s.Slot = 19 }},
		{"duplicate-address", func(_ *minerLifecycleNodeSpec, ids *minerLifecycleIdentities) {
			ids.Nodes[1].Address = ids.Nodes[0].Address
		}},
		{"duplicate-slot", func(_ *minerLifecycleNodeSpec, ids *minerLifecycleIdentities) { ids.Nodes[1].Slot = 0 }},
		{"duplicate-endpoint", func(_ *minerLifecycleNodeSpec, ids *minerLifecycleIdentities) {
			ids.Nodes[1].Endpoint = ids.Nodes[0].Endpoint
		}},
		{"public-host", func(_ *minerLifecycleNodeSpec, ids *minerLifecycleIdentities) { ids.Nodes[1].Endpoint = "8.8.8.8:6000" }},
		{"unavailable-28", func(_ *minerLifecycleNodeSpec, ids *minerLifecycleIdentities) {
			ids.Nodes[1].Endpoint = "192.168.1.28:6000"
		}},
		{"wrong-port", func(_ *minerLifecycleNodeSpec, ids *minerLifecycleIdentities) {
			ids.Nodes[1].Endpoint = "192.168.1.41:6001"
		}},
		{"wrong-identity", func(s *minerLifecycleNodeSpec, _ *minerLifecycleIdentities) { s.Address = fmt.Sprintf("0x%040x", 99) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, copyIDs := spec, ids
			copyIDs.Nodes = append([]minerLifecycleIdentity(nil), ids.Nodes...)
			tc.mutate(&s, &copyIDs)
			if err := validateMinerLifecycleIdentity(&s, copyIDs, 23600, local); err == nil {
				t.Fatal("invalid topology accepted")
			}
		})
	}
	if err := validateMinerLifecycleIdentity(&spec, ids, 23600, func(string) bool { return false }); err == nil {
		t.Fatal("non-local own endpoint accepted")
	}
	legacy := minerLifecycleIdentities{ChainID: protocol.Local20ChainID, Nodes: []minerLifecycleIdentity{{Slot: 2, Address: spec.Address, Endpoint: "127.0.0.1:23602"}}}
	legacySpec := minerLifecycleNodeSpec{Slot: 2, Address: spec.Address, Endpoint: legacy.Nodes[0].Endpoint}
	if err := validateMinerLifecycleIdentity(&legacySpec, legacy, 23600, func(host string) bool { return host == "127.0.0.1" }); err != nil {
		t.Fatalf("legacy local topology regressed: %v", err)
	}
	legacySpec.Endpoint, legacy.Nodes[0].Endpoint = "127.0.0.1:6000", "127.0.0.1:6000"
	if err := validateMinerLifecycleIdentity(&legacySpec, legacy, 23600, func(string) bool { return true }); err == nil {
		t.Fatal("legacy basePort+slot restriction weakened")
	}
}

func TestFrostHandoverGuardianAndConfiguration(t *testing.T) {
	spec := minerLifecycleNodeSpec{Topology: "physical19", Fixture: "funded-handover", SlotZeroEndpoint: "192.168.1.9:6000", GuardianEndpoint: "http://192.168.1.9:23750"}
	peers := []PeerInfo{{Index: 12, AdvertiseAddr: spec.SlotZeroEndpoint}}
	if _, err := lifecycleGuardianEndpoint(&spec, peers); err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"", "http://192.168.1.10:23750", "http://127.0.0.1:23750", "http://192.168.1.9:6000", "http://192.168.1.9:23750/sign", "http://user@192.168.1.9:23750", "https://192.168.1.9:23750", "http://192.168.1.9:80", "http://192.168.1.9:23750?x=y"} {
		s := spec
		s.GuardianEndpoint = endpoint
		if _, err := lifecycleGuardianEndpoint(&s, peers); err == nil {
			t.Fatalf("invalid Guardian endpoint accepted: %q", endpoint)
		}
	}
	genesis := config.DefaultGenesisConfig()
	genesis.ChainID = protocol.Local20ChainID
	cfg := config.DefaultConfig()
	if err := configureMinerLifecycleFunds(t, &spec, cfg, genesis, peers); err != nil {
		t.Fatal(err)
	}
	defaults := config.DefaultFrostConfig()
	if !cfg.Frost.Enabled || cfg.Frost.Vault != defaults.Vault || cfg.Frost.Transition != defaults.Transition || len(cfg.Frost.Chains) != 2 {
		t.Fatal("handover fixture altered production timing or committee policy")
	}
	genesis.ChainID++
	if err := configureMinerLifecycleFunds(t, &spec, cfg, genesis, peers); err == nil {
		t.Fatal("non-Local20 fixture accepted")
	}
	genesis.ChainID = protocol.Local20ChainID
	spec = minerLifecycleNodeSpec{Fixture: "funded-inflight"}
	if err := configureMinerLifecycleFunds(t, &spec, cfg, genesis, nil); err != nil || cfg.Frost.Guardian.Endpoint != "http://127.0.0.1:23650" {
		t.Fatalf("legacy fixture configuration regressed: %v", err)
	}
	spec.Fixture = "unknown"
	if err := configureMinerLifecycleFunds(t, &spec, cfg, genesis, nil); err == nil {
		t.Fatal("unknown fixture accepted")
	}
}

func TestFrostHandoverPendingTaskRejectsSyntheticCompletion(t *testing.T) {
	old := &pb.FrostVaultState{Chain: "btc", KeyEpoch: 1, GroupPubkey: []byte{2, 3}, CommitteeThreshold: 3}
	var next []string
	for i := 0; i < 4; i++ {
		old.CommitteeMembers = append(old.CommitteeMembers, fmt.Sprintf("0x%040x", i+1))
		next = append(next, fmt.Sprintf("0x%040x", i+5))
	}
	cfg := buildVaultConfigs(testDualCustodyFrostConfig(), 19)["btc"]
	for _, tc := range []struct {
		name   string
		mutate func(*pb.FrostVaultState, []string, *pb.FrostVaultConfig)
	}{
		{"missing-old-key", func(old *pb.FrostVaultState, _ []string, _ *pb.FrostVaultConfig) { old.GroupPubkey = nil }},
		{"wrong-old-epoch", func(old *pb.FrostVaultState, _ []string, _ *pb.FrostVaultConfig) { old.KeyEpoch = 2 }},
		{"wrong-threshold", func(old *pb.FrostVaultState, _ []string, _ *pb.FrostVaultConfig) { old.CommitteeThreshold = 2 }},
		{"overlap", func(old *pb.FrostVaultState, next []string, _ *pb.FrostVaultConfig) {
			next[0] = old.CommitteeMembers[0]
		}},
		{"duplicate-new", func(_ *pb.FrostVaultState, next []string, _ *pb.FrostVaultConfig) { next[0] = next[1] }},
		{"zero-window", func(_ *pb.FrostVaultState, _ []string, cfg *pb.FrostVaultConfig) { cfg.DkgSharingWindowBlocks = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, c, n := proto.Clone(old).(*pb.FrostVaultState), proto.Clone(cfg).(*pb.FrostVaultConfig), append([]string(nil), next...)
			tc.mutate(o, n, c)
			if _, err := lifecyclePendingHandover(o, n, c); err == nil {
				t.Fatal("invalid initial task accepted")
			}
		})
	}
}

func TestFrostHandoverGenesisFixtureState(t *testing.T) {
	originalChain := pb.GetDefaultChainID()
	pb.SetDefaultChainID(protocol.Local20ChainID)
	t.Cleanup(func() { pb.SetDefaultChainID(originalChain) })
	var physicalInitialRoot []byte
	for _, tc := range []struct {
		fixture string
		peers   int
		member  int
	}{{"funded-inflight", 8, 0}, {"funded-handover", 8, 0}, {"funded-handover", 19, 0}, {"funded-handover", 19, 4}} {
		t.Run(fmt.Sprintf("%s-%d-member%d", tc.fixture, tc.peers, tc.member), func(t *testing.T) {
			peers := make([]PeerInfo, tc.peers)
			for i := range peers {
				peers[i] = testPeerWithIdentity(t, i, true)
				peers[i].Port, peers[i].AdvertiseAddr = "6000", fmt.Sprintf("192.168.1.%d:6000", 40+i)
			}
			sort.Slice(peers, func(i, j int) bool { return peers[i].Address < peers[j].Address })
			for i := range peers {
				peers[i].Index = i
			}
			root := t.TempDir()
			spec := &minerLifecycleNodeSpec{Root: root, DataDir: filepath.Join(root, "node-00", "data"), Fixture: tc.fixture}
			if err := os.MkdirAll(filepath.Dir(spec.DataDir), 0700); err != nil {
				t.Fatal(err)
			}
			manager, err := db.NewManager(spec.DataDir, logs.NewNodeLogger("handover-genesis", 0))
			if err != nil {
				t.Fatal(err)
			}
			manager.InitWriteQueue(128, time.Hour)
			t.Cleanup(manager.Close)
			node := &NodeInstance{Address: peers[tc.member].Address, Port: peers[tc.member].Port, AdvertiseAddr: peers[tc.member].AdvertiseAddr, DBManager: manager, FrostWrapKey: bytes.Repeat([]byte{byte(0x31 + tc.member)}, 32)}
			genesis := config.DefaultGenesisConfig()
			genesis.ChainID = protocol.Local20ChainID
			genesis.Alloc = map[string]config.GenesisAlloc{"default": {Balances: map[string]config.GenesisBalance{assetid.FB: {Balance: "1000000000", MinerLockedBalance: vm.MinMinerStake.String()}}}}
			cfg := config.DefaultConfig()
			if err := configureMinerLifecycleFunds(t, spec, cfg, genesis, peers); err != nil {
				t.Fatal(err)
			}
			bootstrap := cfg.Frost
			bootstrap.Enabled, bootstrap.Chains = false, nil
			if err := seedTrustedGenesisState(node, peers, genesis, bootstrap, true); err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			if err := seedMinerLifecycleFunds(t, spec, node, cfg, genesis, peers); err != nil {
				t.Fatal(err)
			}
			t.Logf("fixture=%s N=%d R=64 U=2 elapsed=%s", tc.fixture, tc.peers, time.Since(started))
			if tc.peers == 19 {
				liveRoot := manager.GetStateFingerprint()
				if diskRoot := handoverGenesisDiskRoot(t, manager); !bytes.Equal(liveRoot, diskRoot) {
					t.Fatalf("member %d pre-network state root differs from disk: live=%x disk=%x", tc.member, liveRoot, diskRoot)
				}
				if len(physicalInitialRoot) == 0 {
					physicalInitialRoot = liveRoot
				} else if !bytes.Equal(physicalInitialRoot, liveRoot) {
					t.Fatalf("old/new members constructed different pre-network roots: old=%x new=%x", physicalInitialRoot, liveRoot)
				}
			}
			var metadata struct {
				OldCommittee    []string `json:"old_committee"`
				NewCommittee    []string `json:"new_committee"`
				JobID           string   `json:"job_id"`
				TransitionEpoch uint64   `json:"transition_epoch"`
			}
			var public map[string]any
			readLifecycleJSON(t, filepath.Join(filepath.Dir(spec.DataDir), "funded-fixture.json"), &public)
			readLifecycleJSON(t, filepath.Join(filepath.Dir(spec.DataDir), "funded-fixture.json"), &metadata)
			if public["eth_requests"] != float64(64) || public["btc_utxos"] != float64(2) || metadata.JobID == "" {
				t.Fatal("funded initial obligations missing")
			}
			if tc.fixture == "funded-handover" && (len(metadata.OldCommittee) != 4 || len(metadata.NewCommittee) != 4 || metadata.TransitionEpoch != 2) {
				t.Fatal("public handover metadata missing")
			}
			reader := lifecycleStateView(node)
			for _, chain := range []string{"btc", "eth"} {
				var old pb.FrostVaultState
				raw, found, err := reader.Get(keys.KeyFrostVaultState(chain, 0))
				if err != nil || !found || proto.Unmarshal(raw, &old) != nil || old.KeyEpoch != 1 || old.ActiveSinceHeight != 1 || old.NextCommitteeReviewHeight != 1+protocol.VaultCommitteeTermBlocks {
					t.Fatal("old custody/term metadata changed")
				}
				raw, found, err = reader.Get(keys.KeyFrostVaultTransition(chain, 0, 2))
				if err != nil {
					t.Fatal(err)
				}
				if tc.fixture == "funded-inflight" {
					if found {
						t.Fatal("legacy fixture unexpectedly seeds handover")
					}
					continue
				}
				var transition pb.VaultTransitionState
				if !found || proto.Unmarshal(raw, &transition) != nil {
					t.Fatal("pending epoch2 transition missing")
				}
				next := []string{peers[4].Address, peers[5].Address, peers[6].Address, peers[7].Address}
				expected, err := lifecyclePendingHandover(&old, next, buildVaultConfigs(cfg.Frost, len(peers))[chain])
				if err != nil || !proto.Equal(&transition, expected) {
					t.Fatal("pending transition fields differ from initial contract")
				}
				if transition.DkgStatus != "NOT_STARTED" || transition.Lifecycle != "DRAINING" || len(transition.NewGroupPubkey) != 0 || transition.MigrationJobId != "" || len(transition.ValidationMsgHash) != 0 || transition.DkgCommitDeadline != 20 || transition.DkgSharingDeadline != 40 || transition.DkgDisputeDeadline != 60 {
					t.Fatal("fixture has prematurely executed DKG or changed production windows")
				}
				active, _, _ := reader.Get(keys.KeyFrostVaultTransitionActive(chain, 0, 2))
				if string(active) != keys.KeyFrostVaultTransition(chain, 0, 2) {
					t.Fatal("active index target invalid")
				}
				for _, prefix := range []string{keys.KeyFrostVaultDkgCommitPrefix(chain, 0, 2, transition.DkgSessionId), keys.KeyFrostVaultDkgSharePrefix(chain, 0, 2, transition.DkgSessionId), keys.KeyFrostVaultDkgValidationAckPrefix(chain, 0, 2, transition.DkgSessionId)} {
					rows, err := reader.Scan(prefix)
					if err != nil || len(rows) != 0 {
						t.Fatal("runtime DKG evidence was preseeded")
					}
				}
				if _, found, err := reader.Get(keys.KeyFrostVaultMigration(chain, 0, 2)); err != nil || found {
					t.Fatal("migration proof was preseeded")
				}
				store, err := adapters.NewDBLocalShareStoreWithExternalWrapKey(manager, node.FrostWrapKey)
				if err != nil {
					t.Fatal(err)
				}
				if share, err := store.LoadLocalShare(chain, 0, 2); err != nil || len(share) != 0 {
					t.Fatal("epoch2 local share was preseeded")
				}
				wantOldShare := 0
				if tc.member < 4 {
					wantOldShare = 32
				}
				if share, err := store.LoadLocalShare(chain, 0, 1); err != nil || len(share) != wantOldShare {
					t.Fatal("old committee share incorrectly assigned")
				}
			}
		})
	}
}

func handoverGenesisDiskRoot(t *testing.T, manager *db.Manager) []byte {
	t.Helper()
	shards, err := manager.GetStateSnapshotFingerprints(0)
	if err != nil {
		t.Fatalf("scan genesis StateDB: %v", err)
	}
	var root statedb.StateRootAccumulator
	for i := range shards {
		shard := &shards[i]
		if err := root.AddShard(shard.KeyCount, shard.TotalKeyBytes, shard.TotalValueBytes, &shard.LtHash); err != nil {
			t.Fatalf("aggregate shard %q: %v", shard.Shard, err)
		}
	}
	return root.RootBytes()
}
