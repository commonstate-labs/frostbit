package protocol

                                                                              
                                                                               
const (
	Local20WithdrawFailoverHeight    uint64 = 1
	ProductionWithdrawFailoverHeight uint64 = 1
)

func WithdrawFailoverActivationHeight(chainID uint64) uint64 {
	switch chainID {
	case Local20ChainID:
		return Local20WithdrawFailoverHeight
	case ProductionChainID:
		return ProductionWithdrawFailoverHeight
	default:
		return 0
	}
}

func WithdrawFailoverEnabledChain(chainID uint64) bool {
	return WithdrawFailoverActivationHeight(chainID) > 0
}

func WithdrawFailoverActive(chainID, height uint64) bool {
	h := WithdrawFailoverActivationHeight(chainID)
	return h > 0 && height >= h
}
