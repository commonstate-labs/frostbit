package buyback

import "math/big"

                                                                                      
                                                                                        
                                                                                          
func ComputeInsuranceTarget(floor, oiLong, oiShort, markPrice *big.Int, oiBps uint32) *big.Int {
	floorVal := nonNegBig(floor)
	oiMax := maxBig(nonNegBig(oiLong), nonNegBig(oiShort))
	if oiMax.Sign() == 0 || markPrice == nil || markPrice.Sign() <= 0 || oiBps == 0 {
		return floorVal
	}
	notional := new(big.Int).Mul(oiMax, markPrice)
	notional.Quo(notional, PriceScale)
	oiTarget := new(big.Int).Mul(notional, big.NewInt(int64(oiBps)))
	oiTarget.Quo(oiTarget, bpsBig)
	return maxBig(floorVal, oiTarget)
}

                                                                                                                                 
                               
                                                                                          
                                                                
                                                                                                                       
                                                                                                                  
func SplitNetTakerFee(net, insBal, shortfall, target *big.Int, hasValidMark bool) (toInsurance, toBuyback *big.Int) {
	if net == nil || net.Sign() <= 0 {
		return new(big.Int), new(big.Int)
	}
	if (shortfall != nil && shortfall.Sign() > 0) || !hasValidMark {
		return new(big.Int).Set(net), new(big.Int)
	}
	ins := nonNegBig(insBal)
	tgt := nonNegBig(target)
	if ins.Cmp(tgt) >= 0 {
		return new(big.Int), new(big.Int).Set(net)
	}
	gap := new(big.Int).Sub(tgt, ins)
	halfIns := new(big.Int).Add(net, bigOne)
	halfIns.Rsh(halfIns, 1)
	toIns := minBig(halfIns, gap)
	toBuy := new(big.Int).Sub(net, toIns)
	return toIns, toBuy
}
