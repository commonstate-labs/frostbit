package referral

import "math/big"

                                   
type ReferrerStore interface {
	GetReferrer(user string) (referrer string, exists bool, err error)
	SetReferrer(user, referrer string) error
}

const (
	ReasonTakerFee       = "future_taker_fee"
	ReasonMakerFee       = "future_maker_fee"
	ReasonMakerRebate    = "future_maker_rebate"
	ReasonReferrerRebate = "future_referrer_rebate"
)

                               
type BalanceAccessor interface {
	DeductBalance(owner, token string, amount *big.Int) error
	AddBalance(owner, token string, amount *big.Int) error
}

                                                                                                   
type ReasonedBalanceAccessor interface {
	DeductBalanceWithReason(owner, token string, amount *big.Int, reason string) error
	AddBalanceWithReason(owner, token string, amount *big.Int, reason string) error
}

                                            
type InsuranceFundDepositor interface {
	DepositInsuranceFund(pair string, amount *big.Int) error
}
