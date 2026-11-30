package consensus

import (
	"crypto/sha256"
	"dex/interfaces"
	"dex/types"
	"encoding/binary"
	"sort"
)

                                                                     
                                                
type WeightedSample[T comparable] struct {
	Value  T
	Weight int
}

                                                                           
                                                                             
                                                       
  
                                                                               
                                                                         
                                                                               
func BuildReplacementSample[T comparable](population []T, slots int, seed []byte) []WeightedSample[T] {
	if len(population) == 0 || slots <= 0 {
		return nil
	}

	result := make([]WeightedSample[T], 0, min(slots, len(population)))
	resultIndex := make(map[T]int, min(slots, len(population)))
	populationSize := uint64(len(population))
	                                                                         
	limit := ^uint64(0) - (^uint64(0) % populationSize)
	var counter uint64
	var counterBytes [8]byte

	for lenSlots := 0; lenSlots < slots; {
		binary.BigEndian.PutUint64(counterBytes[:], counter)
		counter++
		h := sha256.New()
		h.Write(seed)
		h.Write(counterBytes[:])
		digest := h.Sum(nil)
		draw := binary.BigEndian.Uint64(digest[:8])
		if draw >= limit {
			continue
		}

		value := population[draw%populationSize]
		if index, exists := resultIndex[value]; exists {
			result[index].Weight++
		} else {
			resultIndex[value] = len(result)
			result = append(result, WeightedSample[T]{Value: value, Weight: 1})
		}
		lenSlots++
	}
	return result
}

                                                                              
                                                                                  
                                                                  
func BuildWeightedReplacementSample(snap *interfaces.ConsensusVoterSnapshot, excludeSelf types.NodeID, slots int, seed []byte) []WeightedSample[types.NodeID] {
	if snap == nil || len(snap.Members) == 0 || len(snap.Members) != len(snap.PrefixSums) || snap.TotalWeight == 0 || slots <= 0 {
		return nil
	}
	var selfLo, selfW uint64
	if excludeSelf != "" {
		target := string(excludeSelf)
		idx := sort.Search(len(snap.Members), func(i int) bool { return snap.Members[i].Address >= target })
		if idx < len(snap.Members) && snap.Members[idx].Address == target {
			selfW = snap.Members[idx].Weight
			if idx > 0 {
				selfLo = snap.PrefixSums[idx-1]
			}
		}
	}
	if snap.TotalWeight <= selfW {
		return nil
	}
	effectiveTotal := snap.TotalWeight - selfW
	limit := ^uint64(0) - (^uint64(0) % effectiveTotal)
	result := make([]WeightedSample[types.NodeID], 0, min(slots, len(snap.Members)))
	resultIndex := make(map[types.NodeID]int, min(slots, len(snap.Members)))
	var counter uint64
	var counterBytes [8]byte
	for lenSlots := 0; lenSlots < slots; {
		binary.BigEndian.PutUint64(counterBytes[:], counter)
		counter++
		h := sha256.New()
		h.Write(seed)
		h.Write(counterBytes[:])
		digest := h.Sum(nil)
		draw := binary.BigEndian.Uint64(digest[:8])
		if draw >= limit {
			continue
		}
		r := draw % effectiveTotal
		if selfW > 0 && r >= selfLo {
			r += selfW
		}
		memberIdx := sort.Search(len(snap.PrefixSums), func(i int) bool { return snap.PrefixSums[i] > r })
		if memberIdx >= len(snap.Members) {
			continue
		}
		peer := types.NodeID(snap.Members[memberIdx].Address)
		if idx, exists := resultIndex[peer]; exists {
			result[idx].Weight++
		} else {
			resultIndex[peer] = len(result)
			result = append(result, WeightedSample[types.NodeID]{Value: peer, Weight: 1})
		}
		lenSlots++
	}
	return result
}

                                                                            
                                                                             
func BuildExactWeightedRemoteSample(snap *interfaces.ConsensusVoterSnapshot, excludeSelf types.NodeID) ([]WeightedSample[types.NodeID], int) {
	if snap == nil || len(snap.Members) == 0 || snap.TotalWeight == 0 {
		return nil, 0
	}
	remote := make([]WeightedSample[types.NodeID], 0, len(snap.Members))
	selfWeight := 0
	for _, m := range snap.Members {
		if m.Address == "" || m.Weight == 0 {
			continue
		}
		peer := types.NodeID(m.Address)
		if excludeSelf != "" && peer == excludeSelf {
			selfWeight = int(m.Weight)
			continue
		}
		remote = append(remote, WeightedSample[types.NodeID]{Value: peer, Weight: int(m.Weight)})
	}
	return remote, selfWeight
}

                                                                          
                                                                         
                               
func SelectWeightedSoftTieBreak(votes map[string]int, seed []byte) string {
	ids := make([]string, 0, len(votes))
	var total uint64
	for id, w := range votes {
		if id != "" && w > 0 {
			ids = append(ids, id)
			total += uint64(w)
		}
	}
	if total == 0 {
		return ""
	}
	sort.Strings(ids)
	if len(ids) == 1 {
		return ids[0]
	}
	limit := ^uint64(0) - (^uint64(0) % total)
	var counter uint64
	var buf [8]byte
	for {
		binary.BigEndian.PutUint64(buf[:], counter)
		counter++
		h := sha256.New()
		h.Write([]byte("dex/snowman-soft-tiebreak/v1"))
		h.Write(seed)
		h.Write(buf[:])
		draw := binary.BigEndian.Uint64(h.Sum(nil)[:8])
		if draw >= limit {
			continue
		}
		r := draw % total
		var acc uint64
		for _, id := range ids {
			acc += uint64(votes[id])
			if r < acc {
				return id
			}
		}
	}
}
