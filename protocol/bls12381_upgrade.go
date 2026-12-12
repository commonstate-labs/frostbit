package protocol

import (
	"fmt"
	"sync"

	"dex/pb"
)

                                                                         
                                                                          
                                                                                                      
type bls12381Schedule struct {
	phaseAStartHeight uint64
	activationHeight  uint64
}

const (
	                                                                                                                            
	ProductionBLS12381PhaseAStartHeight uint64 = 103680
	                                                                                                                           
	ProductionBLS12381ActivationHeight uint64 = 120000
)

var (
	bls12381ScheduleMu        sync.RWMutex
	compiledBLS12381Schedules = map[uint64]bls12381Schedule{
		ProductionChainID: {
			phaseAStartHeight: ProductionBLS12381PhaseAStartHeight,
			activationHeight:  ProductionBLS12381ActivationHeight,
		},
	}
)

func lookupBLS12381Schedule(chainID uint64) bls12381Schedule {
	bls12381ScheduleMu.RLock()
	s := compiledBLS12381Schedules[chainID]
	bls12381ScheduleMu.RUnlock()
	return s
}

                                                                                                                             
func SetBLS12381ScheduleForTest(chainID, phaseA, cutover uint64) func() {
	bls12381ScheduleMu.Lock()
	prev, hadPrev := compiledBLS12381Schedules[chainID]
	if phaseA == 0 && cutover == 0 {
		delete(compiledBLS12381Schedules, chainID)
	} else {
		compiledBLS12381Schedules[chainID] = bls12381Schedule{
			phaseAStartHeight: phaseA,
			activationHeight:  cutover,
		}
	}
	bls12381ScheduleMu.Unlock()
	return func() {
		bls12381ScheduleMu.Lock()
		if hadPrev {
			compiledBLS12381Schedules[chainID] = prev
		} else {
			delete(compiledBLS12381Schedules, chainID)
		}
		bls12381ScheduleMu.Unlock()
	}
}

                                                                                           
func BLS12381PhaseAStartHeight(chainID uint64) uint64 {
	return lookupBLS12381Schedule(chainID).phaseAStartHeight
}

                                                                                       
func BLS12381ActivationHeight(chainID uint64) uint64 {
	return lookupBLS12381Schedule(chainID).activationHeight
}

                                                                    
func BLS12381PhaseAActive(chainID, height uint64) bool {
	h := BLS12381PhaseAStartHeight(chainID)
	return h > 0 && height >= h
}

                                                                                                                         
                                                                                                                         
func BLS12381BlockCryptoActive(chainID, height uint64) bool {
	hCut := BLS12381ActivationHeight(chainID)
	return height > 0 && ((hCut == 1) || (hCut > 1 && height > hCut))
}

                                                                                                            
func CertExpectedCommitteeVersion(chainID, height uint64) uint32 {
	if hCut := BLS12381ActivationHeight(chainID); hCut > 0 && height >= hCut {
		return 4
	}
	return 3
}

                                                                            
                                                                                                        
func CertSignerSignAlgo(chainID, height uint64) pb.SignAlgo {
	if BLS12381BlockCryptoActive(chainID, height) {
		return pb.SignAlgo_SIGN_ALGO_BLS12381_G2
	}
	return pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2
}

                                                                                                           
func CertNextSetSignAlgo(chainID, height uint64) pb.SignAlgo {
	if hCut := BLS12381ActivationHeight(chainID); hCut > 0 && height >= hCut {
		return pb.SignAlgo_SIGN_ALGO_BLS12381_G2
	}
	return pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2
}

                                                                                        
func CertGenesisSignAlgo(chainID uint64) pb.SignAlgo {
	if BLS12381ActivationHeight(chainID) == 1 {
		return pb.SignAlgo_SIGN_ALGO_BLS12381_G2
	}
	return pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2
}

                                                                                             
func BLS12381CutoverReceiptValue(chainID uint64) string {
	return fmt.Sprintf("chain=%d;height=%d;algo=bls12381_g2;cert_version=4", chainID, BLS12381ActivationHeight(chainID))
}

                                                                                                                        
func ValidateBLS12381Schedule(chainID, checkpointInterval uint64) error {
	s := lookupBLS12381Schedule(chainID)
	phaseA, cutover := s.phaseAStartHeight, s.activationHeight
	if phaseA == 0 && cutover == 0 {
		return nil
	}
	if phaseA == 0 || cutover == 0 {
		return fmt.Errorf("invalid BLS12-381 schedule for chain %d: phaseA=%d cutover=%d must both be zero or non-zero", chainID, phaseA, cutover)
	}
	if cutover == 1 {
		if phaseA != 1 {
			return fmt.Errorf("invalid BLS12-381 genesis schedule for chain %d: cutover=1 requires phaseA=1, got %d", chainID, phaseA)
		}
		return nil
	}
	if phaseA <= 1 || phaseA >= cutover {
		return fmt.Errorf("invalid BLS12-381 upgrade schedule for chain %d: require 1 < phaseA(%d) < cutover(%d)", chainID, phaseA, cutover)
	}
	if checkpointInterval == 0 || cutover%checkpointInterval != 0 {
		return fmt.Errorf("invalid BLS12-381 upgrade schedule for chain %d: cutover(%d) must be aligned to positive checkpointInterval(%d)", chainID, cutover, checkpointInterval)
	}
	return nil
}
