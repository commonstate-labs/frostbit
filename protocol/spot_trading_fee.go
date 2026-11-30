package protocol

import "math/big"

const (
	SpotMakerFeeBPS       = 0
	SpotTakerFeeBPS       = 5
	SpotMakerRebateBPS    = 4
	SpotProposerFeeBPS    = 1
	SpotFeeBPSDenominator = 10_000
)

var (
	spotTakerFeeRate   = big.NewInt(SpotTakerFeeBPS)
	spotMakerRebateNum = big.NewInt(SpotMakerRebateBPS)
	spotFeeDivisor     = big.NewInt(SpotFeeBPSDenominator)
)

                                                                            
                                                                  
func SpotTradingFee(dst, gross *big.Int, maker bool) *big.Int {
	if maker {
		return dst.SetInt64(0)
	}
	dst.Mul(gross, spotTakerFeeRate)
	return dst.Quo(dst, spotFeeDivisor)
}

                                                                           
                                                                    
                                                                      
                                                     
func SplitSpotTakerFee(takerFee, makerRebate, proposerFee, gross *big.Int) {
	SpotTradingFee(takerFee, gross, false)
	if takerFee.Sign() <= 0 {
		makerRebate.SetInt64(0)
		proposerFee.SetInt64(0)
		return
	}
	makerRebate.Mul(takerFee, spotMakerRebateNum)
	makerRebate.Quo(makerRebate, spotTakerFeeRate)
	proposerFee.Sub(takerFee, makerRebate)
}

                                                                                                                   
                                                                                 
func SplitSpotFillFees(takerBPS, makerBPS, rebateBPS, proposerBPS uint64, takerReceive, makerReceive *big.Int) (takerFee, makerFee, makerRebate, takerProposerFee, makerProposerFee *big.Int) {
	takerFee, makerFee, makerRebate, takerProposerFee, makerProposerFee = new(big.Int), new(big.Int), new(big.Int), new(big.Int), new(big.Int)
	if takerReceive != nil && takerReceive.Sign() > 0 && takerBPS > 0 {
		takerFee.Mul(takerReceive, new(big.Int).SetUint64(takerBPS))
		takerFee.Quo(takerFee, spotFeeDivisor)
		if takerFee.Sign() > 0 {
			if rebateBPS > 0 {
				makerRebate.Mul(takerFee, new(big.Int).SetUint64(rebateBPS))
				makerRebate.Quo(makerRebate, new(big.Int).SetUint64(takerBPS))
				if makerRebate.Cmp(takerFee) > 0 {
					makerRebate.Set(takerFee)
				}
			}
			takerProposerFee.Sub(takerFee, makerRebate)
		}
	}
	if makerReceive != nil && makerReceive.Sign() > 0 && makerBPS > 0 {
		makerFee.Mul(makerReceive, new(big.Int).SetUint64(makerBPS))
		makerFee.Quo(makerFee, spotFeeDivisor)
		makerProposerFee.Set(makerFee)
	}
	_ = proposerBPS                                                                                                               
	return
}
