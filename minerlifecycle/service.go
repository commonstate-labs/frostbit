package minerlifecycle

import (
	"dex/assetid"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"sync"

	"dex/interfaces"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
	"dex/protocol"
	"dex/utils"
	"google.golang.org/protobuf/proto"
)

const ScanPageSize = 256

type Store interface {
	GetKVs([]string) (map[string][]byte, error)
	ScanKVWithLimitOrderedAfter(string, string, int, bool) ([]interfaces.KVPair, error)
	GetFinalizedStateHeight() (uint64, bool, error)
	FinalizedStateBlockID(uint64) (string, bool, error)
	GetStateFingerprint() []byte
}

                                                                              
                                                                                
type Stamp struct {
	Height        uint64
	BlockID, Root string
}

func ReadStamp(store Store) (Stamp, error) {
	h, exists, err := store.GetFinalizedStateHeight()
	if err != nil || !exists || h == 0 {
		return Stamp{}, fmt.Errorf("finalized state height unavailable: %v", err)
	}
	id, exists, err := store.FinalizedStateBlockID(h)
	if err != nil || !exists || id == "" {
		return Stamp{}, fmt.Errorf("finalized state identity unavailable: %v", err)
	}
	root := store.GetStateFingerprint()
	if len(root) != 32 {
		return Stamp{}, fmt.Errorf("state fingerprint unavailable")
	}
	return Stamp{h, id, hex.EncodeToString(root)}, nil
}

type Options struct {
	ChainID            uint64
	NodeAddress        string
	FreezeBlocks       uint64
	KickedFreezeBlocks uint64
	                                                                          
	                                                                            
	Accepted func() (string, uint64)
	Pending  func(string) (Pending, error)
}

                                                                                  
                                                                           
type Service struct {
	mu     sync.Mutex
	stamp  Stamp
	cached *sharedProjection
}

type sharedProjection struct {
	duties       map[string][]Duty
	exitingCount int
}

func ValidAddress(address string) bool {
	if len(address) != 42 || !strings.HasPrefix(address, "0x") || strings.ToLower(address) != address {
		return false
	}
	_, err := hex.DecodeString(address[2:])
	return err == nil
}

func ValidTxID(id string) bool {
	if id == "" {
		return true
	}
	if len(id) != 66 || !strings.HasPrefix(id, "0x") {
		return false
	}
	_, err := hex.DecodeString(id[2:])
	return err == nil
}

func number(n uint64) string { return strconv.FormatUint(n, 10) }

func emptyStatus(address string, opts Options) Status {
	return Status{SchemaVersion: 1, ChainID: number(opts.ChainID), Address: address, NodeAddress: opts.NodeAddress,
		Account: Account{FinalizedNonce: "0", MinerLocked: "0"}, Exit: Exit{Phase: "unknown", Blockers: []Reason{}},
		Custody: Custody{Duties: []Duty{}}, Warnings: []string{"Only mining and custody duties are checked; witness, Guardian and other services require separate checks."}}
}

func (s *Service) Read(store Store, address, txID string, opts Options) Status {
	result := emptyStatus(address, opts)
	if !ValidAddress(address) || !ValidTxID(txID) {
		result.Error = "invalid address or tx_id"
		return result
	}
	if opts.FreezeBlocks == 0 {
		opts.FreezeBlocks = liveness.DefaultFreezeBlocks
	}
	if opts.KickedFreezeBlocks == 0 {
		opts.KickedFreezeBlocks = protocol.MinerExitFreezeBlocks(opts.ChainID, true)
	}
	if opts.KickedFreezeBlocks < opts.FreezeBlocks {
		opts.KickedFreezeBlocks = opts.FreezeBlocks
	}
	for attempt := 0; attempt < 2; attempt++ {
		result = emptyStatus(address, opts)
		before, err := ReadStamp(store)
		if err != nil {
			result.Error = err.Error()
			return result
		}
		result.ObservedHeight, result.ObservedBlockID = number(before.Height), before.BlockID
		if opts.Accepted != nil {
			id, h := opts.Accepted()
			if h != before.Height || id != before.BlockID {
				result.Error = "finalized runtime and StateDB identities differ"
				continue
			}
		}
		projection, err := s.projection(store, before)
		if err != nil {
			result.Error = err.Error()
			return result
		}
		result.Custody.Duties = append(result.Custody.Duties, projection.duties[address]...)
		if err = readAccount(store, &result, before.Height, opts.FreezeBlocks, opts.KickedFreezeBlocks); err != nil {
			result.Error = err.Error()
			return result
		}
		if txID != "" {
			result.Receipt = readReceipt(store, txID, before.Height)
		}
		if opts.Pending != nil {
			pending, e := opts.Pending(address)
			if e == nil && pending.FinalizedNonce == result.Account.FinalizedNonce {
				result.Pending = pending
			} else {
				result.Warnings = append(result.Warnings, "Pending nonce unavailable or not aligned with finalized account.")
			}
		}
		after, err := ReadStamp(store)
		if err != nil || before != after {
			result.Error = "state changed during status query; retry"
			continue
		}
		if opts.Accepted != nil {
			id, h := opts.Accepted()
			if h != before.Height || id != before.BlockID {
				result.Error = "finalized runtime changed during status query; retry"
				continue
			}
		}
		result.Consistent, result.Custody.Complete = true, true
		if result.Network != nil {
			count := projection.exitingCount
			result.Network.ExitingCount = &count
		}
		result.MiningAndCustodyClear = result.Account.Exists && !result.Account.IsMiner && len(result.Custody.Duties) == 0 && result.Exit.Phase != "unknown"
		return result
	}
	result.Consistent, result.Custody.Complete, result.Pending.Available, result.MiningAndCustodyClear = false, false, false, false
	result.Exit.Phase = "unknown"
	return result
}

func minerIdentityStatus(account *pb.Account) (identityComplete bool, bls12381Ready bool) {
	if account == nil || account.PublicKeys == nil {
		return false, false
	}
	hasSecp := len(account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)]) > 0
	hasBN256 := len(account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)]) > 0
	bls12381Ready = len(account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)]) == utils.BLS12381PublicKeySize
	identityComplete = hasSecp && (hasBN256 || bls12381Ready) && strings.TrimSpace(account.Ip) != ""
	return identityComplete, bls12381Ready
}

func readAccount(store Store, out *Status, height, voluntaryFreeze, kickedFreeze uint64) error {
	address := out.Address
	accountKey, balanceKey, exitKey := keys.KeyAccount(address), keys.KeyBalance(address, assetid.FB), keys.KeyMinerExitRecord(address)
	values, err := store.GetKVs([]string{accountKey, balanceKey, exitKey, keys.KeyLivenessGlobal()})
	if err != nil {
		return fmt.Errorf("read miner account: %w", err)
	}
	if raw, exists := values[keys.KeyLivenessGlobal()]; exists {
		var network liveness.GlobalInfo
		if json.Unmarshal(raw, &network) == nil && network.ActiveCount >= 0 && network.ProbationCnt >= 0 && network.LastProcessedHeight == height {
			out.Network = &Network{ActiveCount: network.ActiveCount, ProbationCount: network.ProbationCnt, ProcessedHeight: number(network.LastProcessedHeight)}
		}
	}
	var account pb.Account
	if raw, exists := values[accountKey]; exists {
		if len(raw) == 0 || proto.Unmarshal(raw, &account) != nil || account.Address != address {
			return fmt.Errorf("invalid miner account state")
		}
		identityComplete, bls12381Ready := minerIdentityStatus(&account)
		out.Account = Account{MinerIdentityComplete: identityComplete, BLS12381Ready: bls12381Ready, Exists: true, IsMiner: account.IsMiner, Endpoint: account.Ip, RewardAddress: account.RewardAddress, FinalizedNonce: number(account.Nonce), MinerLocked: "0"}
		if out.Account.RewardAddress == "" {
			out.Account.RewardAddress = address
		}
		if !ValidAddress(out.Account.RewardAddress) {
			return fmt.Errorf("invalid miner reward address")
		}
	}
	var record pb.TokenBalanceRecord
	if raw, exists := values[balanceKey]; exists {
		if len(raw) == 0 || proto.Unmarshal(raw, &record) != nil || record.Address != address || record.Token != assetid.FB || record.Balance == nil {
			return fmt.Errorf("invalid miner balance state")
		}
		balance := record.Balance
		if balance.MinerLockedBalance != "" {
			amount, ok := new(big.Int).SetString(balance.MinerLockedBalance, 10)
			if !ok || amount.Sign() < 0 || amount.String() != balance.MinerLockedBalance {
				return fmt.Errorf("invalid miner locked amount")
			}
			out.Account.MinerLocked = amount.String()
		}
	}
	if account.IsMiner && out.Account.MinerLocked == "0" {
		return fmt.Errorf("mining account has no locked stake")
	}
	if out.Account.Exists && account.Index <= math.MaxUint32 {
		key := keys.KeyLivenessMiner(uint32(account.Index))
		live, e := store.GetKVs([]string{key})
		if e != nil {
			return fmt.Errorf("read miner liveness: %w", e)
		}
		if raw, exists := live[key]; exists {
			var info liveness.MinerInfo
			if json.Unmarshal(raw, &info) != nil {
				return fmt.Errorf("invalid liveness state")
			}
			if info.Address == address {
				state := map[liveness.MinerState]string{liveness.StateProbation: "probation", liveness.StateActive: "active", liveness.StateFrozen: "frozen"}[info.State]
				if state == "" || info.Index != uint32(account.Index) {
					return fmt.Errorf("invalid liveness identity")
				}
				out.Liveness = &Liveness{State: state, JoinHeight: number(info.JoinHeight), ExitHeight: number(info.ExitHeight), Kicked: info.Kicked}
			}
		}
	}
	if account.IsMiner && out.Liveness == nil {
		return fmt.Errorf("registered miner liveness unavailable")
	}
	if raw, exists := values[exitKey]; exists {
		var exit pb.MinerExitRecord
		if len(raw) == 0 || proto.Unmarshal(raw, &exit) != nil || exit.MinerAddress != address || exit.ExitHeight == 0 || exit.ExitHeight > height || account.IsMiner || !out.Account.Exists {
			return fmt.Errorf("invalid miner exit state")
		}
		freeze := voluntaryFreeze
		if exit.Kicked || (out.Liveness != nil && out.Liveness.Kicked) {
			freeze = kickedFreeze
		}
		if exit.ExitHeight > math.MaxUint64-freeze {
			return fmt.Errorf("miner exit release height overflow")
		}
		earliest := exit.ExitHeight + freeze
		remaining := uint64(0)
		if height < earliest {
			remaining = earliest - height
		}
		out.Exit.Phase, out.Exit.ExitHeight = "exit_pending", number(exit.ExitHeight)
		out.Exit.EarliestReleaseHeight, out.Exit.RemainingFreezeBlocks = number(earliest), number(remaining)
		if remaining > 0 {
			out.Exit.Blockers = append(out.Exit.Blockers, Reason{Code: "freeze", Message: "Minimum exit freeze period has not elapsed."})
		}
	} else if account.IsMiner {
		out.Exit.Phase = "mining"
	} else if !out.Account.Exists {
		out.Exit.Phase = "not_registered"
	} else if out.Account.MinerLocked != "0" {
		out.Exit.Phase = "unknown"
		return fmt.Errorf("locked miner stake without an exit record")
	} else {
		out.Exit.Phase = "not_mining"
	}
	for _, duty := range out.Custody.Duties {
		if duty.ProtectsStake {
			out.Exit.Blockers = append(out.Exit.Blockers, Reason{Code: "custody", Message: "Current custody or unfinished handover protects this stake.", Chain: duty.Chain, VaultID: duty.VaultID, EpochID: duty.EpochID})
		}
	}
	return nil
}

func readReceipt(store Store, txID string, height uint64) *Receipt {
	r := &Receipt{TxID: txID, State: "unavailable"}
	statusKey, heightKey, errorKey := keys.KeyVMAppliedTx(txID), keys.KeyVMTxHeight(txID), keys.KeyVMTxError(txID)
	values, err := store.GetKVs([]string{statusKey, heightKey, errorKey})
	if err != nil {
		r.Error = "receipt storage unavailable"
		return r
	}
	status, exists := values[statusKey]
	if !exists {
		r.State = "not_found"
		return r
	}
	h, err := strconv.ParseUint(string(values[heightKey]), 10, 64)
	if err != nil || h == 0 || h > height || (string(status) != "SUCCEED" && string(status) != "FAILED") {
		r.Error = "receipt is not at a valid finalized height"
		return r
	}
	r.State, r.Status, r.BlockHeight, r.Error = "finalized", string(status), number(h), string(values[errorKey])
	return r
}

func (s *Service) projection(store Store, stamp Stamp) (*sharedProjection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cached != nil && s.stamp == stamp {
		return s.cached, nil
	}
	result := make(map[string][]Duty)
	appendMembers := func(members []string, duty Duty) error {
		seen := map[string]bool{}
		for _, member := range members {
			if !ValidAddress(member) {
				return fmt.Errorf("invalid custody member")
			}
			if !seen[member] {
				result[member] = append(result[member], duty)
				seen[member] = true
			}
		}
		return nil
	}
	err := scanAll(store, keys.KeyFrostVaultStatePrefix(), func(key string, raw []byte) error {
		var vault pb.FrostVaultState
		if len(raw) == 0 || proto.Unmarshal(raw, &vault) != nil || vault.Chain == "" || key != keys.KeyFrostVaultState(vault.Chain, vault.VaultId) || (len(vault.GroupPubkey) > 0 && len(vault.CommitteeMembers) == 0) {
			return fmt.Errorf("invalid serving vault %s", key)
		}
		return appendMembers(vault.CommitteeMembers, Duty{Kind: "current_committee", Chain: vault.Chain, VaultID: number(uint64(vault.VaultId)), EpochID: number(vault.KeyEpoch), Status: vault.Status, ReviewHeight: number(vault.NextCommitteeReviewHeight), ProtectsStake: true})
	})
	if err != nil {
		return nil, err
	}
	active := map[string][]string{}
	err = scanAll(store, keys.KeyFrostVaultTransitionActivePrefix(), func(key string, raw []byte) error {
		target := string(raw)
		if target == "" || strings.TrimSpace(target) != target {
			return fmt.Errorf("invalid active transition target")
		}
		active[target] = append(active[target], key)
		return nil
	})
	if err != nil {
		return nil, err
	}
	targets := make([]string, 0, len(active))
	for target := range active {
		targets = append(targets, target)
	}
	sort.Strings(targets)
	if len(targets) > 0 {
		values, err := store.GetKVs(targets)
		if err != nil {
			return nil, fmt.Errorf("read active transitions: %w", err)
		}
		for _, key := range targets {
			var transition pb.VaultTransitionState
			raw := values[key]
			if len(raw) == 0 || proto.Unmarshal(raw, &transition) != nil || transition.Chain == "" || key != keys.KeyFrostVaultTransition(transition.Chain, transition.VaultId, transition.EpochId) {
				return nil, fmt.Errorf("invalid or missing active transition %s", key)
			}
			for _, index := range active[key] {
				if index != keys.KeyFrostVaultTransitionActive(transition.Chain, transition.VaultId, transition.EpochId) {
					return nil, fmt.Errorf("active transition index identity mismatch")
				}
			}
			duty := Duty{Chain: transition.Chain, VaultID: number(uint64(transition.VaultId)), EpochID: number(transition.EpochId), Status: transition.Lifecycle}
			if transition.Lifecycle != "ACTIVE" {
				duty.Kind, duty.BlocksExit, duty.ProtectsStake = "old_handover", true, true
				if err := appendMembers(transition.OldCommitteeMembers, duty); err != nil {
					return nil, err
				}
			}
			switch transition.DkgStatus {
			case "NOT_STARTED", "COMMITTING", "SHARING", "RESOLVING", "KEY_READY":
				duty.Kind, duty.BlocksExit, duty.ProtectsStake, duty.Status = "new_dkg", true, transition.Lifecycle != "ACTIVE" && transition.DkgStatus == "KEY_READY", transition.DkgStatus
				if err := appendMembers(transition.NewCommitteeMembers, duty); err != nil {
					return nil, err
				}
			}
		}
	}
	                                                                        
	                                                                           
	                                                                        
	exitingCount := 0
	err = scanAll(store, keys.KeyMinerExitPrefix(), func(key string, raw []byte) error {
		var exit pb.MinerExitRecord
		if len(raw) == 0 || proto.Unmarshal(raw, &exit) != nil || !ValidAddress(exit.MinerAddress) || key != keys.KeyMinerExitRecord(exit.MinerAddress) || exit.ExitHeight == 0 || exit.ExitHeight > stamp.Height {
			return fmt.Errorf("invalid pending miner exit %s", key)
		}
		if exitingCount == math.MaxInt {
			return fmt.Errorf("pending miner exit count overflow")
		}
		exitingCount++
		return nil
	})
	if err != nil {
		return nil, err
	}
	after, err := ReadStamp(store)
	if err != nil || after != stamp {
		return nil, fmt.Errorf("state changed during lifecycle projection; retry")
	}
	s.stamp, s.cached = stamp, &sharedProjection{duties: result, exitingCount: exitingCount}
	return s.cached, nil
}

func scanAll(store Store, prefix string, visit func(string, []byte) error) error {
	cursor := ""
	for {
		rows, err := store.ScanKVWithLimitOrderedAfter(prefix, cursor, ScanPageSize, false)
		if err != nil {
			return fmt.Errorf("scan lifecycle state: %w", err)
		}
		for _, row := range rows {
			if !strings.HasPrefix(row.Key, prefix) || row.Key <= cursor {
				return fmt.Errorf("lifecycle scan did not advance")
			}
			if err := visit(row.Key, row.Value); err != nil {
				return err
			}
			cursor = row.Key
		}
		if len(rows) < ScanPageSize {
			return nil
		}
	}
}
