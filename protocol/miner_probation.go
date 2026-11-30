package protocol

const (
	ProductionChainID uint64 = 51025
	                                                                        
	                                                                        
	ProductionMinerProbationBlocks uint64 = 17280

	                                                                          
	                                                                          
	ProductionActivationChurnEpochBlocks uint64 = 17280
	Local20ActivationChurnEpochBlocks    uint64 = 20
	DefaultActivationChurnMinQuota       int    = 2
	DefaultActivationChurnDivisor        int    = 16
)

                                                                           
                                                                              
                                                                        
func MinerProbationMinBlocks(chainID uint64) uint64 {
	if chainID == ProductionChainID {
		return ProductionMinerProbationBlocks
	}
	return 0
}

                                                                                
                                                                              
                                                                      
func ActivationChurnParams(chainID uint64) (epochBlocks uint64, minQuota, divisor int) {
	switch chainID {
	case ProductionChainID:
		return ProductionActivationChurnEpochBlocks, DefaultActivationChurnMinQuota, DefaultActivationChurnDivisor
	case Local20ChainID:
		return Local20ActivationChurnEpochBlocks, DefaultActivationChurnMinQuota, DefaultActivationChurnDivisor
	default:
		return 0, 0, 0
	}
}

                                                                               
                                                                  
func ActivationChurnQuota(activeCount, minQuota, divisor int) int {
	quota := 0
	if divisor > 0 && activeCount > 0 {
		quota = activeCount / divisor
	}
	if quota < minQuota {
		return minQuota
	}
	return quota
}
