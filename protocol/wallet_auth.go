package protocol

                                                                                
                                                                                 
                                            
func ExternalWalletActive(chainID uint64) bool {
	return chainID == Local20ChainID || chainID == ProductionChainID
}

                                                                          
                                                                              
                                                    
func ExternalWalletNetworkName(chainID uint64) (string, bool) {
	switch chainID {
	case Local20ChainID:
		return "FrostBit Local20", true
	case ProductionChainID:
		return "FrostBit", true
	default:
		return "", false
	}
}

                                                                              
                                                                         
func UseHistoricalLocal20EVMFee(chainID, blockHeight uint64) bool {
	return chainID == Local20ChainID && blockHeight < Local20EVMFeeActivationHeight
}
