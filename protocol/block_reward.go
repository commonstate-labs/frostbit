package protocol

import "math/big"

const (
	                                                                                                             
	ProductionGenesisFBSupplyRaw uint64 = 15_000_000_000_000_000
	                                                                                                  
	ProductionBlockRewardInitialRaw uint64 = 100_000_000
	                                                                                                     
	ProductionBlockRewardHalvingStep uint64 = 25_000_000
	                                                                                                   
	ProductionMiningSupplyCapRaw uint64 = 5_000_000_000_000_000
	                                                                                                     
	ProductionTotalSupplyCapRaw uint64 = 20_000_000_000_000_000
	                                                                                        
	                                                                                                   
	ProductionLifetimeMiningSupplyRaw uint64 = 4_999_999_700_000_000

	                                                                                            
	                                                                           
	ProductionBlockRewardSplit1090ActivationHeight uint64 = 245000
	                                                                                                   
	Local20BlockRewardSplit1090ActivationHeight uint64 = 1
)

                                                                                                              
func BlockRewardSplitActivationHeight(chainID uint64) uint64 {
	switch chainID {
	case ProductionChainID:
		return ProductionBlockRewardSplit1090ActivationHeight
	case Local20ChainID:
		return Local20BlockRewardSplit1090ActivationHeight
	default:
		return 0
	}
}

                                                                                              
func BlockRewardSplit1090Active(chainID, height uint64) bool {
	h := BlockRewardSplitActivationHeight(chainID)
	return h > 0 && height >= h
}

                                                                                                             
func OtherMinersRewardShareAt(chainID, height uint64) (num, den uint64) {
	if BlockRewardSplit1090Active(chainID, height) {
		return 9, 10
	}
	return 1, 2
}

                                                                                                      
                                                                                                          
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
