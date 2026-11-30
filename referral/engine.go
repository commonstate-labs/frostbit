package referral

import "math/big"

                            
type Engine struct {
	referrers ReferrerStore
	balance   BalanceAccessor
	insurance InsuranceFundDepositor
	config    Config
}

                               
func NewEngine(rs ReferrerStore, ba BalanceAccessor, ins InsuranceFundDepositor, cfg Config) *Engine {
	return &Engine{referrers: rs, balance: ba, insurance: ins, config: cfg}
}

var bpsBI = big.NewInt(BPS)

func (e *Engine) deductBalance(owner, token string, amount *big.Int, reason string) error {
	if rba, ok := e.balance.(ReasonedBalanceAccessor); ok {
		return rba.DeductBalanceWithReason(owner, token, amount, reason)
	}
	return e.balance.DeductBalance(owner, token, amount)
}

func (e *Engine) addBalance(owner, token string, amount *big.Int, reason string) error {
	if rba, ok := e.balance.(ReasonedBalanceAccessor); ok {
		return rba.AddBalanceWithReason(owner, token, amount, reason)
	}
	return e.balance.AddBalance(owner, token, amount)
}

                                                                                                                
func (e *Engine) CalcAndDistributeFee(trader, pair, quoteToken string, notional *big.Int) (*FeeResult, error) {
	return e.CalcAndDistributeFeeWithRole(trader, pair, quoteToken, notional, RoleUnspecified)
}

                                                                                                                    
func (e *Engine) CalcAndDistributeFeeWithRole(trader, pair, quoteToken string, notional *big.Int, role Role) (*FeeResult, error) {
	if notional == nil || notional.Sign() <= 0 || trader == "" {
		return nil, nil
	}
	if err := e.config.Validate(); err != nil {
		return nil, err
	}
	rate := e.config.TradingFeeRate
	switch role {
	case RoleTaker:
		if e.config.TakerFeeRate > 0 {
			rate = e.config.TakerFeeRate
		}
	case RoleMaker:
		rate = e.config.MakerFeeRate
	}
	if rate == 0 {
		return nil, nil
	}
	return e.calcAndDistribute(trader, "", pair, quoteToken, notional, role, rate, 0)
}

                                                              
                                                                                                                                     
func (e *Engine) CalcAndDistributeTradeFee(taker, maker, pair, quoteToken string, notional *big.Int) (*FeeResult, error) {
	if notional == nil || notional.Sign() <= 0 || taker == "" {
		return nil, nil
	}
	if err := e.config.Validate(); err != nil {
		return nil, err
	}
	rate := e.config.TakerFeeRate
	if rate == 0 {
		rate = e.config.TradingFeeRate
	}
	if rate == 0 {
		return nil, nil
	}
	return e.calcAndDistribute(taker, maker, pair, quoteToken, notional, RoleTaker, rate, e.config.MakerRebateRate)
}

func (e *Engine) calcAndDistribute(trader, maker, pair, quoteToken string, notional *big.Int, role Role, rate, makerRebateRate uint64) (*FeeResult, error) {
	fullFee := new(big.Int).Mul(notional, new(big.Int).SetUint64(rate))
	fullFee.Div(fullFee, bpsBI)
	if fullFee.Sign() <= 0 {
		return nil, nil
	}

	referrer, hasReferrer, err := e.referrers.GetReferrer(trader)
	if err != nil {
		return nil, err
	}

	var actualFee, referrerRebate *big.Int
	if hasReferrer && referrer != "" {
		actualFee = new(big.Int).Mul(fullFee, new(big.Int).SetUint64(BPS-e.config.RefereeDiscountRate))
		actualFee.Div(actualFee, bpsBI)
		referrerRebate = new(big.Int).Mul(fullFee, new(big.Int).SetUint64(e.config.ReferrerRebateRate))
		referrerRebate.Div(referrerRebate, bpsBI)
	} else {
		referrer = ""
		actualFee = new(big.Int).Set(fullFee)
		referrerRebate = new(big.Int)
	}
	if actualFee.Sign() <= 0 {
		return nil, nil
	}

	makerRebate := new(big.Int)
	if maker != "" && makerRebateRate > 0 {
		makerRebate.Mul(fullFee, new(big.Int).SetUint64(makerRebateRate))
		makerRebate.Div(makerRebate, new(big.Int).SetUint64(rate))
		avail := new(big.Int).Sub(actualFee, referrerRebate)
		if avail.Sign() < 0 {
			avail.SetInt64(0)
		}
		if makerRebate.Cmp(avail) > 0 {
			makerRebate.Set(avail)
		}
	}

	insuranceAmount := new(big.Int).Sub(actualFee, referrerRebate)
	insuranceAmount.Sub(insuranceAmount, makerRebate)
	if insuranceAmount.Sign() < 0 {
		insuranceAmount.SetInt64(0)
	}

	if err := e.deductBalance(trader, quoteToken, actualFee, ReasonTakerFee); err != nil {
		return nil, err
	}
	if makerRebate.Sign() > 0 && maker != "" {
		if err := e.addBalance(maker, quoteToken, makerRebate, ReasonMakerRebate); err != nil {
			return nil, err
		}
	}
	if referrerRebate.Sign() > 0 && referrer != "" {
		if err := e.addBalance(referrer, quoteToken, referrerRebate, ReasonReferrerRebate); err != nil {
			return nil, err
		}
	}
	if insuranceAmount.Sign() > 0 {
		if err := e.insurance.DepositInsuranceFund(pair, insuranceAmount); err != nil {
			return nil, err
		}
	}

	return &FeeResult{
		Trader:          trader,
		Role:            role,
		FullFee:         fullFee,
		ActualFee:       actualFee,
		Referrer:        referrer,
		ReferrerRebate:  referrerRebate,
		Maker:           maker,
		MakerRebate:     makerRebate,
		InsuranceAmount: insuranceAmount,
	}, nil
}

                                                                                
func (e *Engine) MakerFeeRate() uint64 { return e.config.MakerFeeRate }

                                                                                                                                                    
                                                                                                   
func (e *Engine) CalcAndDistributeMakerFeeCapped(maker, pair, quoteToken string, notional, availableCap *big.Int) (*FeeResult, error) {
	if notional == nil || notional.Sign() <= 0 || maker == "" || e.config.MakerFeeRate == 0 || availableCap == nil || availableCap.Sign() <= 0 {
		return nil, nil
	}
	if err := e.config.Validate(); err != nil {
		return nil, err
	}
	fullFee := new(big.Int).Mul(notional, new(big.Int).SetUint64(e.config.MakerFeeRate))
	fullFee.Div(fullFee, bpsBI)
	if fullFee.Sign() <= 0 {
		return nil, nil
	}
	referrer, hasReferrer, err := e.referrers.GetReferrer(maker)
	if err != nil {
		return nil, err
	}
	var actualFee, referrerRebate *big.Int
	if hasReferrer && referrer != "" {
		actualFee = new(big.Int).Mul(fullFee, new(big.Int).SetUint64(BPS-e.config.RefereeDiscountRate))
		actualFee.Div(actualFee, bpsBI)
		referrerRebate = new(big.Int).Mul(fullFee, new(big.Int).SetUint64(e.config.ReferrerRebateRate))
		referrerRebate.Div(referrerRebate, bpsBI)
	} else {
		referrer = ""
		actualFee = new(big.Int).Set(fullFee)
		referrerRebate = new(big.Int)
	}
	if actualFee.Sign() <= 0 {
		return nil, nil
	}
	if actualFee.Cmp(availableCap) > 0 {
		actualFee.Set(availableCap)
		if referrerRebate.Sign() > 0 && referrer != "" {
			referrerRebate.Mul(actualFee, new(big.Int).SetUint64(e.config.ReferrerRebateRate))
			referrerRebate.Div(referrerRebate, bpsBI)
		}
	}
	if referrerRebate.Cmp(actualFee) > 0 {
		referrerRebate.Set(actualFee)
	}
	insuranceAmount := new(big.Int).Sub(actualFee, referrerRebate)
	if err := e.deductBalance(maker, quoteToken, actualFee, ReasonMakerFee); err != nil {
		return nil, err
	}
	if referrerRebate.Sign() > 0 && referrer != "" {
		if err := e.addBalance(referrer, quoteToken, referrerRebate, ReasonReferrerRebate); err != nil {
			return nil, err
		}
	}
	if insuranceAmount.Sign() > 0 {
		if err := e.insurance.DepositInsuranceFund(pair, insuranceAmount); err != nil {
			return nil, err
		}
	}
	return &FeeResult{
		Trader:          maker,
		Role:            RoleMaker,
		FullFee:         fullFee,
		ActualFee:       actualFee,
		Referrer:        referrer,
		ReferrerRebate:  referrerRebate,
		Maker:           maker,
		MakerRebate:     new(big.Int),
		InsuranceAmount: insuranceAmount,
	}, nil
}

                                                                                                       
const maxReferralChainDepth = 10

                                                                                                 
                                                                                                        
func (e *Engine) wouldFormCycle(user, referrer string) (bool, error) {
	cur := referrer
	for i := 0; i <= maxReferralChainDepth; i++ {
		if cur == "" {
			return false, nil
		}
		if cur == user {
			return true, nil
		}
		if i == maxReferralChainDepth {
			return true, nil
		}
		next, exists, err := e.referrers.GetReferrer(cur)
		if err != nil {
			return false, err
		}
		if !exists {
			return false, nil
		}
		cur = next
	}
	return false, nil
}

                                  
func (e *Engine) BindReferrer(user, referrer string) error {
	if user == referrer {
		return ErrSelfReferral
	}
	if _, exists, err := e.referrers.GetReferrer(user); err != nil {
		return err
	} else if exists {
		return ErrAlreadyBound
	}
	if cyclic, err := e.wouldFormCycle(user, referrer); err != nil {
		return err
	} else if cyclic {
		return ErrCyclicReferral
	}
	return e.referrers.SetReferrer(user, referrer)
}
