package handlers

import (
	"strings"

	frostchain "dex/frost/chain"
	"dex/keys"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

                                                                                
                                                                                 
                                                                             
                                                                               
                                                                   
func scanAccountFrostMonitorCompleted(store frostMonitorLiveStore, ref frostWithdrawQueueRef, limit, budget int) ([]*pb.FrostWithdrawState, int, bool, error) {
	if limit <= 0 || budget <= 0 {
		return nil, 0, false, nil
	}
	prefix := keys.KeyFrostWithdrawQueryChainPrefix(ref.chain)
	states := make([]*pb.FrostWithdrawState, 0, limit)
	seen := make(map[string]bool)
	cursor, scanned := "", 0
	for scanned < budget && len(states) < limit {
		pageSize := min(frostMonitorLivePageSize, budget-scanned)
		rows, err := store.ScanKVWithLimitOrderedAfter(prefix, cursor, pageSize, false)
		if err != nil {
			return nil, scanned, false, err
		}
		if len(rows) == 0 {
			return states, scanned, scanned == 0, nil
		}
		readKeys := make([]string, 0, len(rows)*3)
		pageSeen := make(map[string]bool)
		for _, row := range rows {
			id := strings.TrimSpace(string(row.Value))
			if id == "" || seen[id] || pageSeen[id] || strings.HasSuffix(row.Key, "|kind:active") {
				continue
			}
			pageSeen[id] = true
			readKeys = append(readKeys, keys.KeyFrostPermanentWithdraw(id), keys.KeyFrostWithdraw(id), keys.KeyArchiveFrostWithdraw(id))
		}
		values, err := store.GetKVs(readKeys)
		if err != nil {
			return nil, scanned, false, err
		}
		scanned += len(rows)
		cursor = rows[len(rows)-1].Key
		for _, row := range rows {
			id := strings.TrimSpace(string(row.Value))
			if id == "" || seen[id] || strings.HasSuffix(row.Key, "|kind:active") {
				continue
			}
			raw, present := values[keys.KeyFrostPermanentWithdraw(id)]
			if !present {
				raw = values[keys.KeyArchiveFrostWithdraw(id)]
				if len(raw) == 0 {
					raw = values[keys.KeyFrostWithdraw(id)]
				}
			}
			var state pb.FrostWithdrawState
			if len(raw) == 0 || proto.Unmarshal(raw, &state) != nil || state.WithdrawId != id || frostchain.NormalizeChain(state.Chain) != ref.chain ||
				!isFrostWithdrawTerminal(state.Status) || !frostWithdrawQueryRowMatches(row.Key, &state) {
				continue
			}
			seen[id] = true
			if ref.asset != "" && !strings.EqualFold(state.Asset, ref.asset) {
				continue
			}
			states = append(states, &state)
			if len(states) == limit {
				break
			}
		}
		if len(rows) < pageSize {
			break
		}
	}
	return states, scanned, false, nil
}
