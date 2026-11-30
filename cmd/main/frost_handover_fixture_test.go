package main

                                                                          
                                                                               
import (
	"bytes"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"dex/config"
	"dex/frost/runtime/adapters"
	"dex/keys"
	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/proto"
)

func minerLifecycleFixtureBoundary(fixture string) string {
	if fixture == "stress" {
		return "synthetic-six-chain-stress; standard funded genesis and online DKG; no external broadcast"
	}
	if fixture == "funded-handover" {
		return "preseeded-unexecuted-task; excludes natural term expiry and member selection"
	}
	return "synthetic-genesis-state"
}

func lifecycleCanonicalAddress(address string) bool {
	if len(address) != 42 || !strings.HasPrefix(address, "0x") || strings.ToLower(address) != address {
		return false
	}
	_, err := hex.DecodeString(address[2:])
	return err == nil
}

func validateMinerLifecycleIdentity(spec *minerLifecycleNodeSpec, ids minerLifecycleIdentities, basePort int, localIP func(string) bool) error {
	if ids.ChainID != protocol.Local20ChainID {
		return fmt.Errorf("Local20 chain ID required")
	}
	if spec.Topology != "" && spec.Topology != "physical19" {
		return fmt.Errorf("unknown isolated topology %q", spec.Topology)
	}
	if spec.Topology == "physical19" && ((spec.Fixture != "funded-handover" && spec.Fixture != "stress") || (spec.Slot < 0 || spec.Slot >= 19) && !spec.Observer || (len(ids.Nodes) != 19 && len(ids.Nodes) != 20)) {
		return fmt.Errorf("physical19 requires funded-handover or stress and 19 active identities")
	}
	seenSlots, seenAddresses, seenEndpoints := map[int]bool{}, map[string]bool{}, map[string]bool{}
	found := false
	for i, id := range ids.Nodes {
		if seenSlots[id.Slot] || seenAddresses[id.Address] || seenEndpoints[id.Endpoint] || !lifecycleCanonicalAddress(id.Address) {
			return fmt.Errorf("invalid or duplicate lifecycle identity")
		}
		seenSlots[id.Slot], seenAddresses[id.Address], seenEndpoints[id.Endpoint] = true, true, true
		host, port, err := net.SplitHostPort(id.Endpoint)
		if spec.Topology == "physical19" {
			ip := net.ParseIP(host)
			if err != nil || id.Slot != i || ip == nil || ip.To4() == nil || !ip.IsPrivate() || port != "6000" {
				return fmt.Errorf("physical19 requires ordered identities with private IPv4:6000 endpoints")
			}
			if (i < 19 && host == "192.168.1.28") || (i == 19 && host != "192.168.1.28") {
				return fmt.Errorf("192.168.1.28 is reserved for the unstarted final identity")
			}
		}
		if id.Slot != spec.Slot {
			continue
		}
		found = true
		portNum, _ := strconv.Atoi(port)
		expectedPort := basePort + spec.Slot
		if spec.Topology == "physical19" {
			expectedPort = 6000
		}
		if err != nil || !localIP(host) || portNum != expectedPort || id.Address != spec.Address || id.Endpoint != spec.Endpoint {
			return fmt.Errorf("isolated canonical identity and own local-interface endpoint required")
		}
	}
	if spec.Observer {
		host, port, err := net.SplitHostPort(spec.Endpoint)
		if spec.Topology != "physical19" || spec.Fixture != "stress" || spec.Slot != 20 || found ||
			!lifecycleCanonicalAddress(spec.Address) || seenAddresses[spec.Address] || err != nil || !localIP(host) ||
			basePort != 6000 || port != "6001" || ids.Nodes[1].Endpoint != net.JoinHostPort(host, "6000") {
			return fmt.Errorf("observer requires a separate non-validator identity and the local Explorer host on port 6001")
		}
		return nil
	}
	if !found {
		return fmt.Errorf("local identity is absent")
	}
	return nil
}

func validatePhysicalLifecyclePeers(ids minerLifecycleIdentities, peers []PeerInfo) error {
	if len(peers) != 19 || len(ids.Nodes) < 19 {
		return fmt.Errorf("physical19 requires exactly 19 genesis peers")
	}
	expected := make(map[string]string, 19)
	for _, id := range ids.Nodes[:19] {
		expected[id.Address] = id.Endpoint
	}
	for _, peer := range peers {
		endpoint, ok := expected[peer.Address]
		if !ok || endpoint != peer.AdvertiseAddr || !peer.IsMiner {
			return fmt.Errorf("physical genesis peer differs from identity manifest")
		}
		delete(expected, peer.Address)
	}
	if len(expected) != 0 {
		return fmt.Errorf("physical genesis identity missing")
	}
	return nil
}

func lifecycleGuardianEndpoint(spec *minerLifecycleNodeSpec, peers []PeerInfo) (*url.URL, error) {
	endpoint := spec.GuardianEndpoint
	if endpoint == "" {
		if spec.Topology == "physical19" {
			return nil, fmt.Errorf("physical19 requires explicit Guardian endpoint")
		}
		endpoint = "http://127.0.0.1:23650"
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("invalid test Guardian endpoint")
	}
	ip := net.ParseIP(u.Hostname())
	port, portErr := strconv.Atoi(u.Port())
	if u.Scheme != "http" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || ip == nil || ip.To4() == nil || (!ip.IsPrivate() && !ip.IsLoopback()) || portErr != nil || port < 1024 || port > 65535 {
		return nil, fmt.Errorf("Guardian requires explicit http private/loopback IPv4:port without credentials or path")
	}
	if spec.Topology == "physical19" {
		host, _, hostErr := net.SplitHostPort(spec.SlotZeroEndpoint)
		found := hostErr == nil && u.Hostname() == host
		peerFound := false
		for _, peer := range peers {
			peerFound = peerFound || peer.AdvertiseAddr == spec.SlotZeroEndpoint
		}
		if !found || !peerFound || ip.IsLoopback() || u.Port() == "6000" {
			return nil, fmt.Errorf("physical Guardian must use genesis slot zero host and a separate port")
		}
	}
	return u, nil
}

                                                                              
                                                                         
func lifecyclePendingHandover(old *pb.FrostVaultState, next []string, cfg *pb.FrostVaultConfig) (*pb.VaultTransitionState, error) {
	if old == nil || cfg == nil || old.KeyEpoch != 1 || len(old.GroupPubkey) == 0 || len(old.CommitteeMembers) != 4 || old.CommitteeThreshold != 3 || len(next) != 4 {
		return nil, fmt.Errorf("handover fixture requires old/new four-member epoch1 committees")
	}
	if err := config.ValidateOnChainVaultCommitteePolicy(cfg); err != nil {
		return nil, err
	}
	seen := make(map[string]bool, 8)
	for _, member := range append(append([]string(nil), old.CommitteeMembers...), next...) {
		if !lifecycleCanonicalAddress(member) || seen[member] {
			return nil, fmt.Errorf("handover committees must be canonical, unique and disjoint")
		}
		seen[member] = true
	}
	threshold, err := config.ComputeVaultCommitteeThreshold(len(next))
	if err != nil {
		return nil, err
	}
	return &pb.VaultTransitionState{
		Chain: old.Chain, VaultId: old.VaultId, EpochId: 2, SignAlgo: old.SignAlgo, TriggerHeight: 1,
		OldCommitteeMembers: append([]string(nil), old.CommitteeMembers...), NewCommitteeMembers: append([]string(nil), next...),
		DkgStatus: "NOT_STARTED", DkgSessionId: fmt.Sprintf("%s_%d_2_1", old.Chain, old.VaultId), DkgThresholdT: uint32(threshold), DkgN: uint32(len(next)),
		DkgCommitDeadline:  cfg.DkgCommitWindowBlocks,
		DkgSharingDeadline: cfg.DkgCommitWindowBlocks + cfg.DkgSharingWindowBlocks,
		DkgDisputeDeadline: cfg.DkgCommitWindowBlocks + cfg.DkgSharingWindowBlocks + cfg.DkgDisputeWindowBlocks,
		OldGroupPubkey:     append([]byte(nil), old.GroupPubkey...), ValidationStatus: "NOT_STARTED", Lifecycle: "DRAINING", DkgAttempt: 1,
	}, nil
}

func seedLifecycleHandover(node *NodeInstance, next []string, configs map[string]*pb.FrostVaultConfig) (map[string]*pb.VaultTransitionState, error) {
	sv := lifecycleStateView(node)
	marker, _, err := sv.Get(keys.KeyFrostConfiguredGenesisMarker())
	if err != nil || bytes.HasPrefix(marker, []byte(config.RetainedFrostGenesisMarkerPrefix)) {
		return nil, fmt.Errorf("retained fixed-key marker must be absent: %v", err)
	}
	transitions := make(map[string]*pb.VaultTransitionState, 2)
	store, err := adapters.NewDBLocalShareStoreWithExternalWrapKey(node.DBManager, node.FrostWrapKey)
	if err != nil {
		return nil, err
	}
	for _, chain := range []string{"btc", "eth"} {
		if share, err := store.LoadLocalShare(chain, 0, 2); err != nil || len(share) != 0 {
			return nil, fmt.Errorf("epoch2 local shares must not exist before runtime DKG: %v", err)
		}
		raw, found, err := sv.Get(keys.KeyFrostVaultState(chain, 0))
		var old pb.FrostVaultState
		if err != nil || !found || proto.Unmarshal(raw, &old) != nil {
			return nil, fmt.Errorf("missing epoch1 %s vault", chain)
		}
		transition, err := lifecyclePendingHandover(&old, next, configs[chain])
		if err != nil {
			return nil, err
		}
		key := keys.KeyFrostVaultTransition(chain, 0, 2)
		if existing, found, err := sv.Get(key); err != nil || found || len(existing) != 0 {
			return nil, fmt.Errorf("epoch2 transition must be absent before fixture")
		}
		raw, err = proto.Marshal(transition)
		if err != nil {
			return nil, err
		}
		sv.Set(key, raw)
		sv.Set(keys.KeyFrostVaultTransitionActive(chain, 0, 2), []byte(key))
		transitions[chain] = transition
	}
	if err := commitLifecycleFixture(node, sv); err != nil {
		return nil, err
	}
	return transitions, nil
}
