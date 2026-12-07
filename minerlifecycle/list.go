package minerlifecycle

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"dex/assetid"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

const (
	DefaultListLimit  = 25
	MaxListLimit      = 50
	MaxListCursorLen  = 128
	MaxListFilterScan = 1024
)

type ListOptions struct {
	Options
	State  string
	Limit  int
	Cursor string
}

func ValidListState(state string) bool {
	return state == "all" || state == "active" || state == "probation" || state == "exiting"
}

func EncodeListCursor(rawKey string) string {
	if rawKey == "" {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString([]byte(rawKey))
}

func DecodeListCursor(state, cursor string) (string, error) {
	if cursor == "" {
		return "", nil
	}
	if len(cursor) > MaxListCursorLen {
		return "", fmt.Errorf("cursor too long")
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return "", fmt.Errorf("invalid cursor encoding")
	}
	key := string(raw)
	if state == "exiting" {
		prefix := keys.KeyMinerExitPrefix()
		if !strings.HasPrefix(key, prefix) || !ValidAddress(strings.TrimPrefix(key, prefix)) {
			return "", fmt.Errorf("invalid exiting cursor")
		}
		return key, nil
	}
	prefix := keys.KeyLivenessMinerPrefix()
	if !strings.HasPrefix(key, prefix) {
		return "", fmt.Errorf("invalid miner cursor")
	}
	suffix := strings.TrimPrefix(key, prefix)
	if idx, err := strconv.ParseUint(suffix, 10, 32); err != nil || strconv.FormatUint(idx, 10) != suffix {
		return "", fmt.Errorf("invalid miner cursor index")
	}
	return key, nil
}

func emptyListResult(state string, opts Options) ListResult {
	return ListResult{SchemaVersion: 1, ChainID: number(opts.ChainID), NodeAddress: opts.NodeAddress, State: state, Items: []ListItem{}}
}

func livenessStateName(s liveness.MinerState) string {
	switch s {
	case liveness.StateActive:
		return "active"
	case liveness.StateProbation:
		return "probation"
	case liveness.StateFrozen:
		return "exiting"
	default:
		return ""
	}
}

func (s *Service) List(store Store, opts ListOptions) ListResult {
	state := opts.State
	if state == "" {
		state = "all"
	}
	result := emptyListResult(state, opts.Options)
	if !ValidListState(state) {
		result.Error = "invalid state filter"
		return result
	}
	limit := opts.Limit
	if limit == 0 {
		limit = DefaultListLimit
	}
	if limit < 1 || limit > MaxListLimit {
		result.Error = "invalid limit"
		return result
	}
	afterKey, err := DecodeListCursor(state, opts.Cursor)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	for attempt := 0; attempt < 2; attempt++ {
		result = emptyListResult(state, opts.Options)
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
		if state == "exiting" {
			err = readExitingList(store, &result, before.Height, afterKey, limit, projection)
		} else {
			err = readLivenessList(store, &result, before.Height, state, afterKey, limit, projection)
		}
		if err != nil {
			result.Error = err.Error()
			return result
		}
		after, err := ReadStamp(store)
		if err != nil || before != after {
			result.Error = "state changed during list query; retry"
			continue
		}
		if opts.Accepted != nil {
			id, h := opts.Accepted()
			if h != before.Height || id != before.BlockID {
				result.Error = "finalized runtime changed during list query; retry"
				continue
			}
		}
		result.Consistent = true
		if result.Network != nil {
			count := projection.exitingCount
			result.Network.ExitingCount = &count
		}
		return result
	}
	result.Consistent, result.Items, result.NextCursor, result.HasMore, result.ScanTruncated = false, []ListItem{}, "", false, false
	return result
}

func readLivenessList(store Store, out *ListResult, height uint64, state, afterKey string, limit int, projection *sharedProjection) error {
	prefix := keys.KeyLivenessMinerPrefix()
	type scannedMiner struct {
		key  string
		info liveness.MinerInfo
	}
	matched := make([]scannedMiner, 0, limit)
	if state == "all" {
		pairs, err := store.ScanKVWithLimitOrderedAfter(prefix, afterKey, limit+1, false)
		if err != nil {
			return fmt.Errorf("scan liveness miners: %w", err)
		}
		if len(pairs) > limit {
			out.HasMore = true
			pairs = pairs[:limit]
		}
		for _, kv := range pairs {
			var info liveness.MinerInfo
			if json.Unmarshal(kv.Value, &info) != nil || !ValidAddress(info.Address) || livenessStateName(info.State) == "" {
				return fmt.Errorf("invalid liveness miner %s", kv.Key)
			}
			matched = append(matched, scannedMiner{key: kv.Key, info: info})
		}
		if out.HasMore && len(matched) > 0 {
			out.NextCursor = EncodeListCursor(matched[len(matched)-1].key)
		}
	} else {
		want := liveness.StateActive
		if state == "probation" {
			want = liveness.StateProbation
		}
		scanCursor := afterKey
		scanned := 0
		lastMatchKey := ""
		foundExtra := false
		for scanned < MaxListFilterScan {
			remaining := MaxListFilterScan - scanned
			batchLimit := ScanPageSize
			if remaining < batchLimit {
				batchLimit = remaining
			}
			pairs, err := store.ScanKVWithLimitOrderedAfter(prefix, scanCursor, batchLimit, false)
			if err != nil {
				return fmt.Errorf("scan liveness miners: %w", err)
			}
			if len(pairs) == 0 {
				break
			}
			for _, kv := range pairs {
				scanned++
				scanCursor = kv.Key
				var info liveness.MinerInfo
				if json.Unmarshal(kv.Value, &info) != nil || !ValidAddress(info.Address) || livenessStateName(info.State) == "" {
					return fmt.Errorf("invalid liveness miner %s", kv.Key)
				}
				if info.State != want {
					continue
				}
				if len(matched) < limit {
					matched = append(matched, scannedMiner{key: kv.Key, info: info})
					lastMatchKey = kv.Key
				} else {
					foundExtra = true
					break
				}
			}
			if foundExtra || len(pairs) < batchLimit {
				break
			}
		}
		if foundExtra {
			out.HasMore = true
			out.NextCursor = EncodeListCursor(lastMatchKey)
		} else if scanned >= MaxListFilterScan {
			out.HasMore = true
			out.ScanTruncated = true
			out.NextCursor = EncodeListCursor(scanCursor)
		}
	}

	readKeys := make([]string, 0, len(matched)*3+1)
	readKeys = append(readKeys, keys.KeyLivenessGlobal())
	for _, m := range matched {
		readKeys = append(readKeys, keys.KeyAccount(m.info.Address), keys.KeyBalance(m.info.Address, assetid.FB))
		if m.info.State == liveness.StateFrozen {
			readKeys = append(readKeys, keys.KeyMinerExitRecord(m.info.Address))
		}
	}
	values, err := store.GetKVs(readKeys)
	if err != nil {
		return fmt.Errorf("read miner list details: %w", err)
	}
	out.Network = parseNetworkGlobal(values[keys.KeyLivenessGlobal()], height)
	out.Items = make([]ListItem, 0, len(matched))
	for _, m := range matched {
		item, err := buildListItem(m.info.Address, livenessStateName(m.info.State), m.info.JoinHeight, m.info.ExitHeight, m.info.Kicked, values, projection)
		if err != nil {
			return err
		}
		if m.info.State == liveness.StateFrozen {
			if raw, ok := values[keys.KeyMinerExitRecord(m.info.Address)]; ok && len(raw) > 0 {
				var exit pb.MinerExitRecord
				if proto.Unmarshal(raw, &exit) == nil && exit.MinerAddress == m.info.Address && exit.ExitHeight > 0 {
					item.ExitHeight = number(exit.ExitHeight)
				}
			}
		}
		out.Items = append(out.Items, item)
	}
	return nil
}

func readExitingList(store Store, out *ListResult, height uint64, afterKey string, limit int, projection *sharedProjection) error {
	prefix := keys.KeyMinerExitPrefix()
	pairs, err := store.ScanKVWithLimitOrderedAfter(prefix, afterKey, limit+1, false)
	if err != nil {
		return fmt.Errorf("scan exiting miners: %w", err)
	}
	if len(pairs) > limit {
		out.HasMore = true
		pairs = pairs[:limit]
	}
	type scannedExit struct {
		key  string
		exit *pb.MinerExitRecord
	}
	matched := make([]scannedExit, 0, len(pairs))
	readKeys := make([]string, 0, len(pairs)*2+1)
	readKeys = append(readKeys, keys.KeyLivenessGlobal())
	for _, kv := range pairs {
		exit := new(pb.MinerExitRecord)
		if len(kv.Value) == 0 || proto.Unmarshal(kv.Value, exit) != nil || !ValidAddress(exit.MinerAddress) || kv.Key != keys.KeyMinerExitRecord(exit.MinerAddress) || exit.ExitHeight == 0 || exit.ExitHeight > height {
			return fmt.Errorf("invalid miner exit record %s", kv.Key)
		}
		matched = append(matched, scannedExit{key: kv.Key, exit: exit})
		readKeys = append(readKeys, keys.KeyAccount(exit.MinerAddress), keys.KeyBalance(exit.MinerAddress, assetid.FB))
	}
	if out.HasMore && len(matched) > 0 {
		out.NextCursor = EncodeListCursor(matched[len(matched)-1].key)
	}
	values, err := store.GetKVs(readKeys)
	if err != nil {
		return fmt.Errorf("read exiting miner accounts: %w", err)
	}
	out.Network = parseNetworkGlobal(values[keys.KeyLivenessGlobal()], height)

	liveKeys := make([]string, 0, len(matched))
	liveByAddr := make(map[string]string, len(matched))
	for _, m := range matched {
		if raw, ok := values[keys.KeyAccount(m.exit.MinerAddress)]; ok && len(raw) > 0 {
			var acc pb.Account
			if proto.Unmarshal(raw, &acc) == nil && acc.Address == m.exit.MinerAddress && acc.Index <= math.MaxUint32 {
				lk := keys.KeyLivenessMiner(uint32(acc.Index))
				liveKeys = append(liveKeys, lk)
				liveByAddr[m.exit.MinerAddress] = lk
			}
		}
	}
	var liveValues map[string][]byte
	if len(liveKeys) > 0 {
		liveValues, err = store.GetKVs(liveKeys)
		if err != nil {
			return fmt.Errorf("read exiting miner liveness: %w", err)
		}
	}
	out.Items = make([]ListItem, 0, len(matched))
	for _, m := range matched {
		var joinHeight uint64
		var kicked bool
		if lk, ok := liveByAddr[m.exit.MinerAddress]; ok {
			if raw, exists := liveValues[lk]; exists {
				var info liveness.MinerInfo
				if json.Unmarshal(raw, &info) == nil && info.Address == m.exit.MinerAddress {
					joinHeight, kicked = info.JoinHeight, info.Kicked
				}
			}
		}
		item, err := buildListItem(m.exit.MinerAddress, "exiting", joinHeight, m.exit.ExitHeight, kicked, values, projection)
		if err != nil {
			return err
		}
		out.Items = append(out.Items, item)
	}
	return nil
}

func parseNetworkGlobal(raw []byte, height uint64) *Network {
	if len(raw) == 0 {
		return nil
	}
	var network liveness.GlobalInfo
	if json.Unmarshal(raw, &network) == nil && network.ActiveCount >= 0 && network.ProbationCnt >= 0 && network.LastProcessedHeight == height {
		return &Network{ActiveCount: network.ActiveCount, ProbationCount: network.ProbationCnt, ProcessedHeight: number(network.LastProcessedHeight)}
	}
	return nil
}

func buildListItem(address, state string, joinHeight, exitHeight uint64, kicked bool, values map[string][]byte, projection *sharedProjection) (ListItem, error) {
	item := ListItem{
		Address:          address,
		State:            state,
		MinerLocked:      "0",
		JoinHeight:       number(joinHeight),
		ExitHeight:       number(exitHeight),
		Kicked:           kicked,
		CustodyDutyCount: len(projection.duties[address]),
		HasCustodyDuty:   len(projection.duties[address]) > 0,
	}
	if raw, exists := values[keys.KeyAccount(address)]; exists {
		var account pb.Account
		if len(raw) == 0 || proto.Unmarshal(raw, &account) != nil || account.Address != address {
			return ListItem{}, fmt.Errorf("invalid miner account state")
		}
		item.IsMiner = account.IsMiner
		_, item.BLS12381Ready = minerIdentityStatus(&account)
		item.Endpoint = account.Ip
		item.RewardAddress = account.RewardAddress
		if item.RewardAddress == "" {
			item.RewardAddress = address
		}
	}
	if raw, exists := values[keys.KeyBalance(address, assetid.FB)]; exists {
		var record pb.TokenBalanceRecord
		if len(raw) == 0 || proto.Unmarshal(raw, &record) != nil || record.Address != address || record.Token != assetid.FB || record.Balance == nil {
			return ListItem{}, fmt.Errorf("invalid miner balance state")
		}
		if record.Balance.MinerLockedBalance != "" {
			amount, ok := new(big.Int).SetString(record.Balance.MinerLockedBalance, 10)
			if !ok || amount.Sign() < 0 || amount.String() != record.Balance.MinerLockedBalance {
				return ListItem{}, fmt.Errorf("invalid miner locked amount")
			}
			item.MinerLocked = amount.String()
		}
	}
	return item, nil
}
