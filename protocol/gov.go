package protocol

import "math/big"

const (
	                                                                                                                                               
	ProductionGovActivationHeight uint64 = 20000
	                                                                                        
	Local20GovActivationHeight uint64 = 1

	                                                                                                                                                                                                
	ProductionGovVotingWindowBlocks          uint64 = VaultCommitteeTermBlocks            
	ProductionGovExecutionDelayBlocks        uint64 = VoluntaryExitFreezeBlocks       
	ProductionGovHighRiskExecDelayBlocks     uint64 = OfflineGraceBlocks                 

	                                                                           
	Local20GovVotingWindowBlocks      uint64 = 50
	Local20GovExecutionDelayBlocks    uint64 = 5
	Local20GovHighRiskExecDelayBlocks uint64 = 20

	                                   
	GovMaxOpenProposals          uint32 = 8
	GovMaxVotingPerProposer      uint32 = 2
	GovMaxChangesPerProposal     int    = 32
	GovMaxOracleActionsPerProp   int    = 8
	GovMaxTitleBytes             int    = 128
	GovMaxDescriptionBytes       int    = 1024
	GovMaxStatusReasonBytes      int    = 256
	GovSnapshotBinaryVersion     byte   = 1
	GovSnapshotBinaryVersionV2   byte   = 2
	GovSnapshotEntryBytes        int    = 28                                            
	GovSnapshotHeaderBytes       int    = 5                                            
	GovMinerScanPageSize         int    = 256
	GovMaxProposalsQueryLimit    int    = 100
	GovMaxVotesQueryLimit        int    = 200
)

var (
	govBigTwo   = big.NewInt(2)
	govBigThree = big.NewInt(3)
)

                                                                                                       
func GovActivationHeight(chainID uint64) uint64 {
	switch chainID {
	case ProductionChainID:
		return ProductionGovActivationHeight
	case Local20ChainID:
		return Local20GovActivationHeight
	default:
		return 0
	}
}

                                                                                                       
func GovActive(chainID, height uint64) bool {
	h := GovActivationHeight(chainID)
	return h > 0 && height >= h
}

                                                                                                               
func GovTimingParams(chainID uint64) (uint64, uint64) {
	switch chainID {
	case ProductionChainID:
		return ProductionGovVotingWindowBlocks, ProductionGovExecutionDelayBlocks
	case Local20ChainID:
		return Local20GovVotingWindowBlocks, Local20GovExecutionDelayBlocks
	default:
		return 0, 0
	}
}

                                                                                                                  
func GovExecutionDelayForRisk(chainID uint64, highRisk bool) uint64 {
	if !highRisk {
		_, normal := GovTimingParams(chainID)
		return normal
	}
	switch chainID {
	case ProductionChainID:
		return ProductionGovHighRiskExecDelayBlocks
	case Local20ChainID:
		return Local20GovHighRiskExecDelayBlocks
	default:
		return ProductionGovHighRiskExecDelayBlocks
	}
}

                                                                                                              
func GovVoteSupermajorityReached(yesStake, totalMaturedStake *big.Int) bool {
	if yesStake == nil || totalMaturedStake == nil || totalMaturedStake.Sign() <= 0 || yesStake.Sign() <= 0 {
		return false
	}
	lhs := new(big.Int).Mul(govBigThree, yesStake)
	rhs := new(big.Int).Mul(govBigTwo, totalMaturedStake)
	return lhs.Cmp(rhs) > 0
}

                                                                                                                                
func GovVoteVetoReached(noStake, totalMaturedStake *big.Int) bool {
	if noStake == nil || totalMaturedStake == nil || totalMaturedStake.Sign() <= 0 || noStake.Sign() <= 0 {
		return false
	}
	lhs := new(big.Int).Mul(govBigThree, noStake)
	return lhs.Cmp(totalMaturedStake) >= 0
}
