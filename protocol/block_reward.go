package protocol

import "math/big"

const (
	                                                                                                             
	ProductionGenesisFBSupplyRaw uint64 = 15_000_000_000_000_000
	                                                                                                  
	ProductionBlockRewardInitialRaw uint64 = 100_000_000
	                                                                                                     
	ProductionBlockRewardHalvingStep uint64 = 25_000_000
	                                                                                                   
	ProductionMiningSupplyCapRaw uint64 = 5_000_000_000_000_000
	                                                                                                     
	ProductionTotalSupplyCapRaw uint64 = 20_000_000_000_000_000
	                                                                                        
	                                                                                                   
	ProductionLifetimeMiningSupplyRaw uint64 = 4_999_999_700_000_000
)

                                                                                                      
                                                                                                          
func ProductionBlockRewardRaw(height uint64) uint64 {
	if height == 0 {
		return 0
	}
	epoch := (height - 1) / ProductionBlockRewardHalvingStep
	if epoch >= 64 {
		return 0
	}
	return ProductionBlockRewardInitialRaw >> epoch
}

                                                                                      
func ProductionBlockReward(height uint64) *big.Int {
	return new(big.Int).SetUint64(ProductionBlockRewardRaw(height))
}

                                                                                                          
func ProductionCumulativeBlockRewardRaw(throughHeight uint64) uint64 {
	if throughHeight == 0 {
		return 0
	}
	remaining := throughHeight
	var total uint64
	for epoch := uint64(0); epoch < 64 && remaining > 0; epoch++ {
		reward := ProductionBlockRewardInitialRaw >> epoch
		if reward == 0 {
			break
		}
		blocks := remaining
		if blocks > ProductionBlockRewardHalvingStep {
			blocks = ProductionBlockRewardHalvingStep
		}
		total += blocks * reward
		remaining -= blocks
	}
	return total
}
