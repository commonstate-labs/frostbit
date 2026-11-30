package protocol

                                                                    
                                                                                
const MaxConsensusWeight uint64 = 10

                                                                             
func ConsensusWeight(maturedStake uint64) uint64 {
	w := maturedStake / MinMinerStakeRaw
	if w < 1 {
		return 1
	}
	if w > MaxConsensusWeight {
		return MaxConsensusWeight
	}
	return w
}
