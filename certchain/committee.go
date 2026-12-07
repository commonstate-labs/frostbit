package certchain

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"sort"

	"dex/interfaces"
	"dex/pb"
	"dex/protocol"
	"dex/utils"

	bls12381 "github.com/consensys/gnark-crypto/ecc/bls12-381"
)

const (
	                                                                             
	                                                                              
	                                                                  
	CommitteeVersionWeightedTopStakeV3 uint32 = 3
	                                                                                                            
	CommitteeVersionBLS12381V4 uint32 = 4
	                                                                               
	CommitteeVersionTopStakeV2 = CommitteeVersionWeightedTopStakeV3
	CommitteeVersionTopStakeV1 = CommitteeVersionWeightedTopStakeV3
	MaxCommitteeSize           = 100
)

const (
	validatorSetRootDomainV3 = "dex/cert-validator-set/v3"
	validatorSetRootDomainV4 = "dex/cert-validator-set/v4"
	validatorSetRootDomain   = validatorSetRootDomainV3
)

                                                                         
                                                                
func WeightedQuorumThreshold(totalWeight uint64) uint64 {
	if totalWeight == 0 {
		return 1
	}
	return (totalWeight*2)/3 + 1
}

func committeeTotalWeight(committee map[uint32]*MinerSnapshot) uint64 {
	var total uint64
	for _, m := range committee {
		if m != nil {
			total += m.EffectiveWeight
		}
	}
	return total
}

                                                                               
type MinerSnapshot struct {
	Index           uint32
	Address         string
	PubKey          []byte
	EffectiveWeight uint64
}

func minerSetFromInterfaces(input []interfaces.CertMinerSnapshot) (map[uint32]*MinerSnapshot, error) {
	out := make(map[uint32]*MinerSnapshot, len(input))
	for i := range input {
		m := input[i]
		if _, exists := out[m.Index]; exists {
			return nil, fmt.Errorf("duplicate active miner index %d", m.Index)
		}
		out[m.Index] = &MinerSnapshot{
			Index:           m.Index,
			Address:         m.Address,
			PubKey:          append([]byte(nil), m.PublicKey...),
			EffectiveWeight: m.EffectiveWeight,
		}
	}
	if err := validateMinerSetStructure(out); err != nil {
		return nil, err
	}
	return out, nil
}

func cloneMinerSet(source map[uint32]*MinerSnapshot) (map[uint32]*MinerSnapshot, map[string]uint32) {
	miners := make(map[uint32]*MinerSnapshot, len(source))
	addrIndex := make(map[string]uint32, len(source))
	for idx, m := range source {
		if m == nil {
			continue
		}
		cp := &MinerSnapshot{
			Index:           m.Index,
			Address:         m.Address,
			PubKey:          append([]byte(nil), m.PubKey...),
			EffectiveWeight: m.EffectiveWeight,
		}
		miners[idx] = cp
		addrIndex[m.Address] = idx
	}
	return miners, addrIndex
}

func validateMinerSetStructure(miners map[uint32]*MinerSnapshot) error {
	addresses := make(map[string]uint32, len(miners))
	publicKeys := make(map[string]uint32, len(miners))
	for idx, m := range miners {
		if m == nil {
			return fmt.Errorf("nil active miner at index %d", idx)
		}
		if m.Index != idx {
			return fmt.Errorf("active miner key/index mismatch: key=%d record=%d", idx, m.Index)
		}
		if m.Address == "" {
			return fmt.Errorf("active miner %d has empty address", idx)
		}
		if prior, exists := addresses[m.Address]; exists {
			return fmt.Errorf("duplicate active miner address %q at indexes %d and %d", m.Address, prior, idx)
		}
		addresses[m.Address] = idx
		if m.EffectiveWeight == 0 || m.EffectiveWeight > protocol.MaxConsensusWeight {
			return fmt.Errorf("active miner %d effective weight %d outside [1, %d]", idx, m.EffectiveWeight, protocol.MaxConsensusWeight)
		}
		if len(m.PubKey) == 0 {
			return fmt.Errorf("active miner %d has empty BLS public key", idx)
		}
		keyID := string(m.PubKey)
		if prior, exists := publicKeys[keyID]; exists {
			return fmt.Errorf("duplicate active miner BLS public key at indexes %d and %d", prior, idx)
		}
		publicKeys[keyID] = idx
	}
	return nil
}

func validateMinerPublicKeyForAlgo(raw []byte, algo pb.SignAlgo) error {
	if len(raw) == 0 {
		return fmt.Errorf("empty BLS public key")
	}
	switch algo {
	case pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2:
		if _, err := utils.DeserializePublicKey(raw); err != nil {
			return fmt.Errorf("invalid BN256 BLS public key: %w", err)
		}
		return nil
	case pb.SignAlgo_SIGN_ALGO_BLS12381_G2:
		if _, err := utils.DecodeCanonicalBLS12381PublicKey(raw); err != nil {
			return fmt.Errorf("invalid BLS12-381 public key: %w", err)
		}
		return nil
	default:
		return fmt.Errorf("unsupported certificate BLS algorithm: %v", algo)
	}
}

func validateMinerPublicKeyWithCache(index uint32, publicKey []byte, algo pb.SignAlgo, bls12381Cache map[string]bls12381.G2Affine) error {
	if algo == pb.SignAlgo_SIGN_ALGO_BLS12381_G2 && bls12381Cache != nil {
		if len(publicKey) == 0 {
			return fmt.Errorf("active miner %d: empty BLS public key", index)
		}
		key := string(publicKey)
		if _, ok := bls12381Cache[key]; ok {
			return nil
		}
		pt, err := utils.DecodeCanonicalBLS12381PublicKey(publicKey)
		if err != nil {
			return fmt.Errorf("active miner %d: invalid BLS12-381 public key: %w", index, err)
		}
		bls12381Cache[key] = pt
		return nil
	}
	if err := validateMinerPublicKeyForAlgo(publicKey, algo); err != nil {
		return fmt.Errorf("active miner %d: %w", index, err)
	}
	return nil
}

func validateMinerPublicKey(index uint32, publicKey []byte) error {
	return validateMinerPublicKeyWithCache(index, publicKey, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2, nil)
}

func validateMinerSetWithCache(miners map[uint32]*MinerSnapshot, algo pb.SignAlgo, bls12381Cache map[string]bls12381.G2Affine) error {
	if err := validateMinerSetStructure(miners); err != nil {
		return err
	}
	for index, miner := range miners {
		if err := validateMinerPublicKeyWithCache(index, miner.PubKey, algo, bls12381Cache); err != nil {
			return err
		}
	}
	return nil
}

                                                                                                     
func ValidateMinerSetForAlgo(miners map[uint32]*MinerSnapshot, algo pb.SignAlgo) error {
	return validateMinerSetWithCache(miners, algo, nil)
}

                                                                             
                                                                             
                                                                           
func validateMinerSet(miners map[uint32]*MinerSnapshot) error {
	return ValidateMinerSetForAlgo(miners, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)
}

func selectTopStakeCommitteeInternal(miners map[uint32]*MinerSnapshot, algo pb.SignAlgo, bls12381Cache map[string]bls12381.G2Affine) (map[uint32]*MinerSnapshot, map[string]uint32, error) {
	if err := validateMinerSetStructure(miners); err != nil {
		return nil, nil, err
	}
	candidates := make([]*MinerSnapshot, 0, len(miners))
	for _, m := range miners {
		candidates = append(candidates, m)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].EffectiveWeight != candidates[j].EffectiveWeight {
			return candidates[i].EffectiveWeight > candidates[j].EffectiveWeight
		}
		return candidates[i].Index < candidates[j].Index
	})
	if len(candidates) > MaxCommitteeSize {
		candidates = candidates[:MaxCommitteeSize]
	}
	committee := make(map[uint32]*MinerSnapshot, len(candidates))
	addrIndex := make(map[string]uint32, len(candidates))
	for _, m := range candidates {
		if err := validateMinerPublicKeyWithCache(m.Index, m.PubKey, algo, bls12381Cache); err != nil {
			return nil, nil, err
		}
		cp := &MinerSnapshot{
			Index:           m.Index,
			Address:         m.Address,
			PubKey:          append([]byte(nil), m.PubKey...),
			EffectiveWeight: m.EffectiveWeight,
		}
		committee[cp.Index] = cp
		addrIndex[cp.Address] = cp.Index
	}
	return committee, addrIndex, nil
}

                                                                                                                                              
func SelectTopStakeCommitteeForAlgo(miners map[uint32]*MinerSnapshot, algo pb.SignAlgo) (map[uint32]*MinerSnapshot, map[string]uint32, error) {
	return selectTopStakeCommitteeInternal(miners, algo, nil)
}

                                                                                
                                                                        
func SelectTopStakeCommittee(miners map[uint32]*MinerSnapshot) (map[uint32]*MinerSnapshot, map[string]uint32, error) {
	return SelectTopStakeCommitteeForAlgo(miners, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)
}

func minerSnapshotEqual(a, b *MinerSnapshot) bool {
	return a != nil && b != nil &&
		a.Index == b.Index &&
		a.Address == b.Address &&
		a.EffectiveWeight == b.EffectiveWeight &&
		bytes.Equal(a.PubKey, b.PubKey)
}

                                                                               
                                                                            
                                
func DiffMinerSets(old, next map[uint32]*MinerSnapshot) []MinerDiffEntry {
	indexes := make([]uint32, 0, len(old)+len(next))
	seen := make(map[uint32]struct{}, len(old)+len(next))
	for idx := range old {
		seen[idx] = struct{}{}
		indexes = append(indexes, idx)
	}
	for idx := range next {
		if _, exists := seen[idx]; !exists {
			indexes = append(indexes, idx)
		}
	}
	sort.Slice(indexes, func(i, j int) bool { return indexes[i] < indexes[j] })
	diffs := make([]MinerDiffEntry, 0, len(indexes))
	for _, idx := range indexes {
		before, hadBefore := old[idx]
		after, hasAfter := next[idx]
		switch {
		case hadBefore && !hasAfter:
			diffs = append(diffs, MinerDiffEntry{Index: idx, Joined: false})
		case hasAfter && (!hadBefore || !minerSnapshotEqual(before, after)):
			diffs = append(diffs, MinerDiffEntry{
				Index:           after.Index,
				Joined:          true,
				Address:         after.Address,
				PubKey:          append([]byte(nil), after.PubKey...),
				EffectiveWeight: after.EffectiveWeight,
			})
		}
	}
	return diffs
}

func minerDiffsFromPB(input []*pb.CertMinerDiffEntry) ([]MinerDiffEntry, error) {
	out := make([]MinerDiffEntry, len(input))
	seen := make(map[uint32]struct{}, len(input))
	for i, d := range input {
		if d == nil {
			return nil, fmt.Errorf("nil miner diff %d", i)
		}
		if _, exists := seen[d.Index]; exists {
			return nil, fmt.Errorf("duplicate miner diff index %d", d.Index)
		}
		seen[d.Index] = struct{}{}
		out[i] = MinerDiffEntry{
			Index:           d.Index,
			Joined:          d.Joined,
			Address:         d.Address,
			PubKey:          append([]byte(nil), d.PubKey...),
			EffectiveWeight: d.EffectiveWeight,
		}
	}
	return out, nil
}

func minerDiffsToPB(input []MinerDiffEntry) []*pb.CertMinerDiffEntry {
	out := make([]*pb.CertMinerDiffEntry, len(input))
	for i, d := range input {
		out[i] = &pb.CertMinerDiffEntry{
			Index:           d.Index,
			Joined:          d.Joined,
			Address:         d.Address,
			PubKey:          append([]byte(nil), d.PubKey...),
			EffectiveWeight: d.EffectiveWeight,
		}
	}
	return out
}

func validateMinerDiffPublicKeysWithCache(diffs []MinerDiffEntry, algo pb.SignAlgo, bls12381Cache map[string]bls12381.G2Affine) error {
	for _, diff := range diffs {
		if !diff.Joined {
			continue
		}
		if err := validateMinerPublicKeyWithCache(diff.Index, diff.PubKey, algo, bls12381Cache); err != nil {
			return err
		}
	}
	return nil
}

func validateMinerDiffPublicKeysForAlgo(diffs []MinerDiffEntry, algo pb.SignAlgo) error {
	return validateMinerDiffPublicKeysWithCache(diffs, algo, nil)
}

func validateMinerDiffPublicKeys(diffs []MinerDiffEntry) error {
	return validateMinerDiffPublicKeysForAlgo(diffs, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)
}

                                                                                                                 
func applyMinerDiffsWithCache(miners map[uint32]*MinerSnapshot, diffs []MinerDiffEntry, nextAlgo pb.SignAlgo, bls12381Cache map[string]bls12381.G2Affine) error {
	next, _ := cloneMinerSet(miners)
	seen := make(map[uint32]struct{}, len(diffs))
	for _, d := range diffs {
		if _, exists := seen[d.Index]; exists {
			return fmt.Errorf("duplicate miner diff index %d", d.Index)
		}
		seen[d.Index] = struct{}{}
		if d.Joined {
			next[d.Index] = &MinerSnapshot{
				Index:           d.Index,
				Address:         d.Address,
				PubKey:          append([]byte(nil), d.PubKey...),
				EffectiveWeight: d.EffectiveWeight,
			}
			continue
		}
		if _, exists := next[d.Index]; !exists {
			return fmt.Errorf("remove unknown active miner index %d", d.Index)
		}
		delete(next, d.Index)
	}
	if err := validateMinerSetStructure(next); err != nil {
		return err
	}
	if err := validateMinerDiffPublicKeysWithCache(diffs, nextAlgo, bls12381Cache); err != nil {
		return err
	}
	for idx := range miners {
		delete(miners, idx)
	}
	for idx, m := range next {
		miners[idx] = m
	}
	return nil
}

func applyMinerDiffsForAlgo(miners map[uint32]*MinerSnapshot, diffs []MinerDiffEntry, nextAlgo pb.SignAlgo) error {
	return applyMinerDiffsWithCache(miners, diffs, nextAlgo, nil)
}

                                                                            
func applyMinerDiffs(miners map[uint32]*MinerSnapshot, diffs []MinerDiffEntry) error {
	return applyMinerDiffsForAlgo(miners, diffs, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)
}

func applyCertificateDiffsForAlgo(miners map[uint32]*MinerSnapshot, diffs []*pb.CertMinerDiffEntry, nextAlgo pb.SignAlgo) error {
	parsed, err := minerDiffsFromPB(diffs)
	if err != nil {
		return err
	}
	return applyMinerDiffsForAlgo(miners, parsed, nextAlgo)
}

func applyCertificateDiffs(miners map[uint32]*MinerSnapshot, diffs []*pb.CertMinerDiffEntry) error {
	return applyCertificateDiffsForAlgo(miners, diffs, pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)
}

                                                                                                                        
func ValidatorSetRootForVersion(chainID uint64, version uint32, miners map[uint32]*MinerSnapshot) ([]byte, error) {
	var domain string
	switch version {
	case CommitteeVersionWeightedTopStakeV3:
		domain = validatorSetRootDomainV3
	case CommitteeVersionBLS12381V4:
		domain = validatorSetRootDomainV4
	default:
		return nil, fmt.Errorf("unsupported committee version %d for validator set root", version)
	}
	if err := validateMinerSetStructure(miners); err != nil {
		return nil, err
	}
	indexes := make([]uint32, 0, len(miners))
	for idx := range miners {
		indexes = append(indexes, idx)
	}
	sort.Slice(indexes, func(i, j int) bool { return indexes[i] < indexes[j] })
	h := sha256.New()
	h.Write([]byte(domain))
	var u8 [8]byte
	var u4 [4]byte
	binary.BigEndian.PutUint64(u8[:], chainID)
	h.Write(u8[:])
	binary.BigEndian.PutUint32(u4[:], uint32(len(indexes)))
	h.Write(u4[:])
	for _, idx := range indexes {
		m := miners[idx]
		binary.BigEndian.PutUint32(u4[:], m.Index)
		h.Write(u4[:])
		writeLenBytes(h, []byte(m.Address))
		writeLenBytes(h, m.PubKey)
		binary.BigEndian.PutUint64(u8[:], m.EffectiveWeight)
		h.Write(u8[:])
	}
	return h.Sum(nil), nil
}

                                                                                
                                                                        
func ValidatorSetRoot(chainID uint64, miners map[uint32]*MinerSnapshot) ([]byte, error) {
	return ValidatorSetRootForVersion(chainID, CommitteeVersionWeightedTopStakeV3, miners)
}

                                                                                                            
func ValidatorSetRootForVersionFromInterfaces(chainID uint64, version uint32, miners []interfaces.CertMinerSnapshot) ([]byte, error) {
	set, err := minerSetFromInterfaces(miners)
	if err != nil {
		return nil, err
	}
	return ValidatorSetRootForVersion(chainID, version, set)
}

                                                                             
                                                    
func ValidatorSetRootFromInterfaces(chainID uint64, miners []interfaces.CertMinerSnapshot) ([]byte, error) {
	return ValidatorSetRootForVersionFromInterfaces(chainID, CommitteeVersionWeightedTopStakeV3, miners)
}
