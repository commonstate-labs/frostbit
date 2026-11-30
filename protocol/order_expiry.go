package protocol

import "math"

const (
	                                                                                           
	DefaultNoFillOrderTTLBlocks uint64 = 1000

	                                                                                            
	                                                                                
	ProductionNoFillOrderTTLBlocks uint64 = 518400

	                                                                                                             
	ProductionNoFillOrderTTLActivationHeight uint64 = 8000
)

                                                                                                           
func NoFillOrderTTLActivationHeight(chainID uint64) uint64 {
	if chainID == ProductionChainID {
		return ProductionNoFillOrderTTLActivationHeight
	}
	return 0
}

                                                                                                
func NoFillOrderTTLUpgradeActive(chainID, height uint64) bool {
	h := NoFillOrderTTLActivationHeight(chainID)
	return h > 0 && height >= h
}

                                                                                                                         
                                                                                                       
func NoFillOrderTTLBlocksAt(chainID, anchorHeight uint64) uint64 {
	if NoFillOrderTTLUpgradeActive(chainID, anchorHeight) {
		return ProductionNoFillOrderTTLBlocks
	}
	return DefaultNoFillOrderTTLBlocks
}

                                                                                                                                  
func NoFillOrderDueHeightAt(chainID, anchorHeight uint64) (uint64, bool) {
	if anchorHeight == 0 {
		return 0, false
	}
	ttl := NoFillOrderTTLBlocksAt(chainID, anchorHeight)
	if ttl == 0 || anchorHeight > math.MaxUint64-ttl {
		return 0, false
	}
	return anchorHeight + ttl, true
}
