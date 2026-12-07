package vm

import (
	"fmt"
	"sort"

	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/utils"
)

type minerPromotionValidatorSetter interface {
	SetPromotionValidator(fn func(addr string) bool)
}

type minerWindowSizeProvider interface {
	GetWindowSize() int
}

func hasCanonicalBLS12381Key(account *pb.Account) bool {
	if account == nil || account.PublicKeys == nil || account.PublicKeys.Keys == nil {
		return false
	}
	pk := account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)]
	if len(pk) == 0 {
		return false
	}
	_, err := utils.DecodeCanonicalBLS12381PublicKey(pk)
	return err == nil
}

func accountHasCanonicalBLS12381Key(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	var account pb.Account
	if err := unmarshalProtoCompat(raw, &account); err != nil {
		return false
	}
	return hasCanonicalBLS12381Key(&account)
}

                                                                                                                     
                                                                                                                                  
func (x *Executor) installBLS12381PromotionValidator(sv StateView, height uint64) (func(), error) {
	if x == nil || x.LivenessTracker == nil || sv == nil {
		return nil, nil
	}
	hCut := protocol.BLS12381ActivationHeight(x.networkChainID)
	if hCut == 0 || height < hCut {
		return nil, nil
	}
	setter, ok := x.LivenessTracker.(minerPromotionValidatorSetter)
	if !ok {
		return nil, fmt.Errorf("liveness tracker cannot enforce BLS12-381 promotion gate")
	}

	minAge := protocol.MinerProbationMinBlocks(x.networkChainID)
	if wp, ok := x.LivenessTracker.(minerWindowSizeProvider); ok {
		if w := wp.GetWindowSize(); w > 0 && uint64(w) > minAge {
			minAge = uint64(w)
		}
	}

	candidates := make([]string, 0)
	accountKeys := make([]string, 0)
	for _, addr := range x.LivenessTracker.GetActiveMiners() {
		if addr == "" || x.LivenessTracker.IsActive(addr) {
			continue
		}
		snap := x.LivenessTracker.GetMinerSnapshot(addr)
		if snap == nil || snap.State != int(liveness.StateProbation) {
			continue
		}
		if height < snap.JoinHeight || height-snap.JoinHeight < minAge {
			continue
		}
		candidates = append(candidates, addr)
		accountKeys = append(accountKeys, keys.KeyAccount(addr))
	}

	eligible := make(map[string]bool, len(candidates))
	if len(accountKeys) > 0 {
		values, err := getStateMany(sv, uniqueSortedStateKeys(accountKeys))
		if err != nil {
			return nil, fmt.Errorf("batch read probation accounts for BLS12-381 gate: %w", err)
		}
		for _, addr := range candidates {
			if accountHasCanonicalBLS12381Key(values[keys.KeyAccount(addr)]) {
				eligible[addr] = true
			}
		}
	}

	setter.SetPromotionValidator(func(addr string) bool { return eligible[addr] })
	return func() { setter.SetPromotionValidator(nil) }, nil
}

                                                                                                  
                                     
                                                                                                                               
                                                                                                               
                                                                                                                                  
func (x *Executor) applyBLS12381Cutover(sv StateView, height uint64) (bool, error) {
	if x == nil || x.LivenessTracker == nil || sv == nil {
		return false, nil
	}
	chainID := x.networkChainID
	hCut := protocol.BLS12381ActivationHeight(chainID)
	if hCut == 0 || height != hCut {
		return false, nil
	}

	receiptKey := keys.KeyBLS12381CutoverReceipt()
	wantReceipt := protocol.BLS12381CutoverReceiptValue(chainID)
	if raw, exists, err := sv.Get(receiptKey); err != nil {
		return false, fmt.Errorf("read BLS12-381 cutover receipt: %w", err)
	} else if exists {
		if string(raw) != wantReceipt {
			return false, fmt.Errorf("conflicting BLS12-381 cutover receipt at height %d: got %q want %q", height, string(raw), wantReceipt)
		}
		return false, nil
	}

	type activeEntry struct {
		index   uint32
		address string
	}
	rawActive := x.LivenessTracker.GetActiveMiners()
	active := make([]activeEntry, 0, len(rawActive))
	accountKeys := make([]string, 0, len(rawActive))
	for _, addr := range rawActive {
		if addr == "" || !x.LivenessTracker.IsActive(addr) {
			continue
		}
		snap := x.LivenessTracker.GetMinerSnapshot(addr)
		if snap == nil || snap.State != int(liveness.StateActive) {
			return false, fmt.Errorf("active miner %q has inconsistent liveness snapshot at BLS12-381 cutover", addr)
		}
		active = append(active, activeEntry{index: snap.Index, address: addr})
		accountKeys = append(accountKeys, keys.KeyAccount(addr))
	}
	if len(active) == 0 {
		return false, fmt.Errorf("no active miners available at BLS12-381 cutover height %d", height)
	}
	sort.Slice(active, func(i, j int) bool { return active[i].index < active[j].index })

	values, err := getStateMany(sv, uniqueSortedStateKeys(accountKeys))
	if err != nil {
		return false, fmt.Errorf("batch read active miner accounts at BLS12-381 cutover: %w", err)
	}

	type unmigratedEntry struct {
		index   uint32
		address string
		account *pb.Account
	}
	migratedCount := 0
	unmigrated := make([]unmigratedEntry, 0)
	for _, entry := range active {
		raw, ok := values[keys.KeyAccount(entry.address)]
		if !ok || len(raw) == 0 {
			return false, fmt.Errorf("active miner account %q missing at BLS12-381 cutover", entry.address)
		}
		var acct pb.Account
		if err := unmarshalProtoCompat(raw, &acct); err != nil {
			return false, fmt.Errorf("decode active miner account %q at BLS12-381 cutover: %w", entry.address, err)
		}
		if hasCanonicalBLS12381Key(&acct) {
			migratedCount++
			continue
		}
		unmigrated = append(unmigrated, unmigratedEntry{index: entry.index, address: entry.address, account: &acct})
	}
	if migratedCount == 0 {
		return false, fmt.Errorf("BLS12-381 cutover at height %d aborted: 0/%d active miners migrated", height, len(active))
	}
	if hCut == 1 {
		if len(unmigrated) > 0 {
			return false, fmt.Errorf("native BLS12-381 genesis at height 1 requires all active miners to hold canonical BLS12-381 keys: %d/%d missing", len(unmigrated), len(active))
		}
		sv.Set(receiptKey, []byte(wantReceipt))
		logs.Info("[VM][BLS12381Cutover] height=1 chain=%d verified %d native BLS12-381 active miners", chainID, migratedCount)
		return false, nil
	}

	for _, u := range unmigrated {
		if err := x.LivenessTracker.RemoveMiner(sv, u.address, height); err != nil {
			return false, fmt.Errorf("cutover remove unmigrated miner %s: %w", u.address, err)
		}
		if u.account.IsMiner {
			u.account.IsMiner = false
			encoded, err := MarshalProto(u.account)
			if err != nil {
				return false, fmt.Errorf("marshal exited unmigrated miner account %s: %w", u.address, err)
			}
			sv.Set(keys.KeyAccount(u.address), encoded)
		}
		if err := ensureMinerExitRecord(sv, u.address, height, false); err != nil {
			return false, fmt.Errorf("persist exit record for unmigrated miner %s: %w", u.address, err)
		}
		logs.Info("[VM][BLS12381Cutover] height=%d exited unmigrated miner idx=%d addr=%s (zero-slash, frozen)", height, u.index, u.address)
	}

	sv.Set(receiptKey, []byte(wantReceipt))
	logs.Info("[VM][BLS12381Cutover] height=%d chain=%d completed: migrated=%d exited=%d", height, chainID, migratedCount, len(unmigrated))
	return len(unmigrated) > 0, nil
}
