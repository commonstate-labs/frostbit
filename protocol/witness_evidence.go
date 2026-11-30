package protocol

import "fmt"

const (
	                                                                                             
	Local20FinalizedEvidenceDepthHeight uint64 = 1
	                                                                                                            
	ProductionFinalizedEvidenceDepthHeight uint64 = 6000
)

                                                                                                               
func FinalizedEvidenceDepthActivationHeight(chainID uint64) uint64 {
	switch chainID {
	case Local20ChainID:
		return Local20FinalizedEvidenceDepthHeight
	case ProductionChainID:
		return ProductionFinalizedEvidenceDepthHeight
	default:
		return 0
	}
}

                                                                                                       
func FinalizedEvidenceDepthActive(chainID, height uint64) bool {
	act := FinalizedEvidenceDepthActivationHeight(chainID)
	return act > 0 && height >= act
}

                                                                                                  
func IsFinalizedEvidenceDepthChain(chain string) bool {
	return chain == "eth" || chain == "bnb" || chain == "arb"
}

                                                                                                                 
                                                                                 
func RechargeEvidenceDepthK(chain string) uint64 {
	switch chain {
	case "btc":
		return 2
	case "eth", "bnb", "base", "arb":
		return 64
	case "trx":
		return 20
	default:
		return 0
	}
}

                                                                                                        
                                                                                                                   
func RechargeEvidenceDepthKAt(chainID, height uint64, chain string) uint64 {
	k := RechargeEvidenceDepthK(chain)
	if k > 0 && FinalizedEvidenceDepthActive(chainID, height) && IsFinalizedEvidenceDepthChain(chain) {
		return 1
	}
	return k
}

                                                                                                           
func CanonicalExternalBlockHash(chain, raw string) error {
	if _, err := CanonicalExternalTxHash(chain, raw); err != nil {
		return fmt.Errorf("%s block hash must be canonical lowercase 32-byte hex", chain)
	}
	return nil
}

func canonical32ByteHex(raw string) (prefixed bool, ok bool) {
	if len(raw) == 66 && raw[0] == '0' && raw[1] == 'x' {
		prefixed, raw = true, raw[2:]
	} else if len(raw) != 64 {
		return false, false
	}
	for i := 0; i < 64; i++ {
		c := raw[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false, false
		}
	}
	return prefixed, true
}

                                                                                             
                                                                                                                  
func ValidateRechargeEvidenceShape(rechargeHeight uint64, rechargeHash string, referenceHeight uint64, referenceHash string) error {
	switch {
	case rechargeHeight == 0 || rechargeHash == "" || referenceHash == "":
		return fmt.Errorf("PASS vote requires recharge and reference block evidence")
	case referenceHeight < rechargeHeight:
		return fmt.Errorf("reference block height cannot precede recharge block height")
	}
	p1, ok1 := canonical32ByteHex(rechargeHash)
	p2, ok2 := canonical32ByteHex(referenceHash)
	if !ok1 || !ok2 {
		return fmt.Errorf("block hash must be canonical lowercase 32-byte hex")
	}
	if p1 != p2 {
		return fmt.Errorf("recharge and reference block hashes must share the same 0x prefix format")
	}
	return nil
}

                                                                                                                   
func ValidateRechargeEvidence(chain string, rechargeHeight uint64, rechargeHash string, referenceHeight uint64, referenceHash string) error {
	return ValidateRechargeEvidenceAt(0, 0, chain, rechargeHeight, rechargeHash, referenceHeight, referenceHash)
}

                                                                                                             
func ValidateRechargeEvidenceAt(chainID, height uint64, chain string, rechargeHeight uint64, rechargeHash string, referenceHeight uint64, referenceHash string) error {
	return ValidateRechargeEvidenceWithDepth(chain, RechargeEvidenceDepthKAt(chainID, height, chain), rechargeHeight, rechargeHash, referenceHeight, referenceHash)
}

                                                                                                                          
func ValidateRechargeEvidenceWithDepth(chain string, minDepth uint64, rechargeHeight uint64, rechargeHash string, referenceHeight uint64, referenceHash string) error {
	switch {
	case minDepth == 0:
		return fmt.Errorf("recharge evidence is unsupported for chain %q", chain)
	case rechargeHeight == 0 || rechargeHash == "" || referenceHash == "":
		return fmt.Errorf("PASS vote requires recharge and reference block evidence")
	case referenceHeight < rechargeHeight || referenceHeight-rechargeHeight+1 < minDepth:
		return fmt.Errorf("reference block must bury the recharge block at least %d blocks deep", minDepth)
	}
	if err := CanonicalExternalBlockHash(chain, rechargeHash); err != nil {
		return err
	}
	return CanonicalExternalBlockHash(chain, referenceHash)
}
