package handlers

import (
	"fmt"
	"sort"
	"strings"

	frostchain "dex/frost/chain"
	"dex/interfaces"
	"dex/keys"
	"dex/pb"

	"google.golang.org/protobuf/proto"
)

const frostMonitorLivePageSize = 256

type frostMonitorLiveStore interface {
	ScanKVWithLimitOrderedAfter(string, string, int, bool) ([]interfaces.KVPair, error)
	GetKVs([]string) (map[string][]byte, error)
}

                                                                                 
                                                                               
                                                                                
                                                                               
func (hm *HandlerManager) accountFrostMonitorQueues(legacy []frostWithdrawQueueRef, chainFilter, asset string) ([]frostWithdrawQueueRef, []frostWithdrawQueueRef, error) {
	var names, configKeys []string
	for _, name := range frostchain.SupportedChains {
		if name == frostchain.ChainBTC || (chainFilter != "" && name != chainFilter) {
			continue
		}
		names = append(names, name)
		configKeys = append(configKeys, keys.KeyFrostVaultConfig(name, 0))
	}
	configs, err := hm.dbManager.GetKVs(configKeys)
	if err != nil {
		return nil, nil, err
	}
	accountChains := make(map[string]bool)
	var active, completed []frostWithdrawQueueRef
	for i, name := range names {
		raw := configs[configKeys[i]]
		if len(raw) == 0 {
			continue
		}
		var cfg pb.FrostVaultConfig
		if proto.Unmarshal(raw, &cfg) != nil || frostchain.NormalizeChain(cfg.Chain) != name || cfg.VaultCount > 256 {
			return nil, nil, fmt.Errorf("invalid account Vault directory for %s", name)
		}
		if cfg.VaultCount == 0 {
			continue
		}
		accountChains[name] = true
		for vault := uint32(0); vault < cfg.VaultCount; vault++ {
			active = append(active, frostWithdrawQueueRef{chain: name, asset: asset, vaultID: vault, accountLive: true})
		}
		ref := frostWithdrawQueueRef{chain: name, asset: asset, completedQuery: true}
		for _, old := range legacy {
			if old.chain == name && old.asset != "" {
				ref.legacyAssets = append(ref.legacyAssets, old.asset)
			}
		}
		completed = append(completed, ref)
	}
	for _, ref := range legacy {
		if accountChains[ref.chain] {
			continue
		}
		active = append(active, ref)
		completed = append(completed, ref)
	}
	less := func(a, b frostWithdrawQueueRef) bool {
		if a.chain != b.chain {
			return a.chain < b.chain
		}
		if a.asset != b.asset {
			return a.asset < b.asset
		}
		return a.vaultID < b.vaultID
	}
	sort.Slice(active, func(i, j int) bool { return less(active[i], active[j]) })
	sort.Slice(completed, func(i, j int) bool { return less(completed[i], completed[j]) })
	return active, completed, nil
}

                                                                          
                                                                                 
                                                                                
                                                                           
func scanAccountFrostMonitorQueue(store frostMonitorLiveStore, ref frostWithdrawQueueRef, limit, budget int) ([]*pb.FrostWithdrawState, int, error) {
	if limit <= 0 || budget <= 0 {
		return nil, 0, nil
	}
	prefix := keys.KeyFrostWithdrawLiveIndexPrefix(ref.chain, ref.vaultID)
	states := make([]*pb.FrostWithdrawState, 0, limit)
	seen := make(map[string]bool)
	cursor, scanned := "", 0
	for scanned < budget && len(states) < limit {
		pageSize := min(frostMonitorLivePageSize, budget-scanned)
		rows, err := store.ScanKVWithLimitOrderedAfter(prefix, cursor, pageSize, false)
		if err != nil {
			return nil, scanned, err
		}
		if len(rows) == 0 {
			break
		}
		readKeys := make([]string, 0, len(rows))
		pageSeen := make(map[string]bool, len(rows))
		for _, row := range rows {
			id := strings.TrimSpace(string(row.Value))
			if id == "" || seen[id] || pageSeen[id] {
				continue
			}
			pageSeen[id] = true
			readKeys = append(readKeys, keys.KeyFrostWithdraw(id))
		}
		values, err := store.GetKVs(readKeys)
		if err != nil {
			return nil, scanned, err
		}
		scanned += len(rows)
		cursor = rows[len(rows)-1].Key
		for _, row := range rows {
			id := strings.TrimSpace(string(row.Value))
			if id == "" || seen[id] {
				continue
			}
			var state pb.FrostWithdrawState
			raw := values[keys.KeyFrostWithdraw(id)]
			if len(raw) == 0 || proto.Unmarshal(raw, &state) != nil || state.WithdrawId != id ||
				frostchain.NormalizeChain(state.Chain) != ref.chain || state.VaultId != ref.vaultID || state.LiveSeq == 0 ||
				row.Key != keys.KeyFrostWithdrawLiveIndex(ref.chain, ref.vaultID, state.LiveSeq) ||
				(state.Status != "QUEUED" && state.Status != "SIGNING") {
				continue
			}
			seen[id] = true
			if ref.asset != "" && !strings.EqualFold(state.Asset, ref.asset) {
				continue
			}
			states = append(states, &state)
			if len(states) >= limit {
				break
			}
		}
		if len(rows) < pageSize {
			break
		}
	}
	return states, scanned, nil
}
