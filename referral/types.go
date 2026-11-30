package referral

import (
	"fmt"
	"math/big"
)

                                      
const BPS = 10000

                                                 
type Config struct {
	TradingFeeRate      uint64                                                                   
	TakerFeeRate        uint64                                                 
	MakerFeeRate        uint64                                                             
	MakerRebateRate     uint64                                                               
	ReferrerRebateRate  uint64                                                    
	RefereeDiscountRate uint64                                                       
}

                                                                  
func (c Config) Validate() error {
	if c.RefereeDiscountRate > BPS || c.ReferrerRebateRate > BPS || c.RefereeDiscountRate+c.ReferrerRebateRate > BPS {
		return fmt.Errorf("invalid referral rates: discount=%d rebate=%d exceeds BPS=%d", c.RefereeDiscountRate, c.ReferrerRebateRate, BPS)
	}
	takerRate := c.TakerFeeRate
	if takerRate == 0 {
		takerRate = c.TradingFeeRate
	}
	if takerRate > 0 && c.MakerRebateRate > 0 {
		lhs := new(big.Int).Mul(new(big.Int).SetUint64(c.MakerRebateRate), big.NewInt(BPS))
		rhs := new(big.Int).Mul(new(big.Int).SetUint64(takerRate), new(big.Int).SetUint64(BPS-c.RefereeDiscountRate-c.ReferrerRebateRate))
		if lhs.Cmp(rhs) > 0 {
			return fmt.Errorf("invalid maker rebate rate %d for taker=%d discount=%d referrer=%d", c.MakerRebateRate, takerRate, c.RefereeDiscountRate, c.ReferrerRebateRate)
		}
	}
	return nil
}

                                                                                                                                                    
var DefaultConfig = Config{
	TradingFeeRate:      5,                        
	TakerFeeRate:        5,                  
	MakerFeeRate:        0,                      
	MakerRebateRate:     3,                         
	ReferrerRebateRate:  2000,       
	RefereeDiscountRate: 1000,       
}

                                                                       
type Role int

const (
	RoleUnspecified Role = iota                                           
	RoleTaker                               
	RoleMaker                               
)

                                                 
type FeeResult struct {
	Trader          string                                    
	Role            Role                             
	FullFee         *big.Int                               
	ActualFee       *big.Int                                                                     
	ReferrerRebate  *big.Int                   
	InsuranceAmount *big.Int                      
	Referrer        string                                                
	Maker           string                                                   
	MakerRebate     *big.Int                   
}
