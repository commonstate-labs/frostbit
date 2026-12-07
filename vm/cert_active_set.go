package vm

import (
	"dex/assetid"
	"fmt"
	"sort"

	iface "dex/interfaces"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/utils"
)

                                                                           
                                                                  
func BuildCertificateActiveMiners(tracker iface.LivenessTracker, sv StateView) ([]iface.CertMinerSnapshot, error) {
	return BuildCertificateActiveMinersForAlgo(tracker, sv, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)
}

                                                                                                      
                                                                                                           
                                                                                                     
func BuildCertificateActiveMinersForAlgo(tracker iface.LivenessTracker, sv StateView, algo pb.SignAlgo) ([]iface.CertMinerSnapshot, error) {
	if tracker == nil || sv == nil {
		return nil, fmt.Errorf("certificate Active-set source is unavailable")
	}
	if algo != pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2 && algo != pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
		return nil, fmt.Errorf("unsupported certificate BLS algorithm: %v", algo)
	}
	addresses := tracker.GetActiveMiners()
	type candidate struct {
		address  string
		snapshot *iface.LivenessMinerSnapshot
	}
	candidates := make([]candidate, 0, len(addresses))
	seenIndexes := make(map[uint32]string, len(addresses))
	seenAddresses := make(map[string]struct{}, len(addresses))
	readKeys := make([]string, 0, len(addresses)*2)
	for _, address := range addresses {
		if address == "" || !tracker.IsActive(address) {
			continue
		}
		if _, exists := seenAddresses[address]; exists {
			return nil, fmt.Errorf("duplicate Active miner address %q", address)
		}
		snapshot := tracker.GetMinerSnapshot(address)
		if snapshot == nil || snapshot.State != 1 {
			return nil, fmt.Errorf("Active miner %q has inconsistent liveness snapshot", address)
		}
		if prior, exists := seenIndexes[snapshot.Index]; exists {
			return nil, fmt.Errorf("duplicate Active miner index %d for %q and %q", snapshot.Index, prior, address)
		}
		seenAddresses[address] = struct{}{}
		seenIndexes[snapshot.Index] = address
		candidates = append(candidates, candidate{address: address, snapshot: snapshot})
		readKeys = append(readKeys, keys.KeyAccount(address), keys.KeyBalance(address, assetid.FB))
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("no strict Active miners available for certificate chain")
	}

	values, err := getStateMany(sv, uniqueSortedStateKeys(readKeys))
	if err != nil {
		return nil, fmt.Errorf("batch read Active miners state: %w", err)
	}

	keySlot := int32(algo)
	miners := make([]iface.CertMinerSnapshot, 0, len(candidates))
	for _, c := range candidates {
		data, ok := values[keys.KeyAccount(c.address)]
		if !ok || len(data) == 0 {
			return nil, fmt.Errorf("Active miner account %q is missing", c.address)
		}
		var account pb.Account
		if err := unmarshalProtoCompat(data, &account); err != nil {
			return nil, fmt.Errorf("decode Active miner account %q: %w", c.address, err)
		}
		if account.PublicKeys == nil {
			return nil, fmt.Errorf("Active miner %q has no public keys", c.address)
		}
		blsKey := account.PublicKeys.Keys[keySlot]
		if len(blsKey) == 0 {
			return nil, fmt.Errorf("Active miner %q has no %s public key", c.address, algo.String())
		}
		switch algo {
		case pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2:
			if _, err := utils.DeserializePublicKey(blsKey); err != nil {
				return nil, fmt.Errorf("Active miner %q invalid BN256 public key: %w", c.address, err)
			}
		case pb.SignAlgo_SIGN_ALGO_BLS12381_G2:
			if _, err := utils.DecodeCanonicalBLS12381PublicKey(blsKey); err != nil {
				return nil, fmt.Errorf("Active miner %q invalid BLS12-381 public key: %w", c.address, err)
			}
		}
		balRaw, balExists := values[keys.KeyBalance(c.address, assetid.FB)]
		bal, err := decodeMinerExitBalance(balRaw, balExists, c.address)
		if err != nil {
			return nil, fmt.Errorf("Active miner %q: %w", c.address, err)
		}
		locked, err := parsePositiveBalanceStrict("certificate effective stake", bal.MinerLockedBalance)
		if err != nil {
			return nil, fmt.Errorf("Active miner %q: %w", c.address, err)
		}
		if !locked.IsUint64() {
			return nil, fmt.Errorf("Active miner %q effective stake exceeds uint64", c.address)
		}
		effectiveStake := c.snapshot.MaturedStake
		if lockedUint := locked.Uint64(); lockedUint < effectiveStake {
			effectiveStake = lockedUint
		}
		miners = append(miners, iface.CertMinerSnapshot{
			Index:           c.snapshot.Index,
			Address:         c.address,
			PublicKey:       append([]byte(nil), blsKey...),
			EffectiveWeight: protocol.ConsensusWeight(effectiveStake),
		})
	}
	sort.Slice(miners, func(i, j int) bool { return miners[i].Index < miners[j].Index })
	return miners, nil
}
