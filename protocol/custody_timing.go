package protocol

                                                                            
                                                                     
const (
	OfflineGraceBlocks            uint64 = 17280
	VaultCommitteeTermBlocks      uint64 = 120960
	VoluntaryExitFreezeBlocks     uint64 = 100
	KickedExitFreezeBlocks        uint64 = 120960
	Local20KickedExitFreezeBlocks uint64 = 300
)

                                                                                
                                                                               
                                                            
func MinerExitFreezeBlocks(chainID uint64, kicked bool) uint64 {
	if !kicked {
		return VoluntaryExitFreezeBlocks
	}
	if chainID == Local20ChainID {
		return Local20KickedExitFreezeBlocks
	}
	return KickedExitFreezeBlocks
}
