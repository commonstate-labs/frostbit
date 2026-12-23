package consensus

import (
	"dex/config"
	"dex/pb"
	"dex/types"
	"errors"
)

                                                                         
                                                                             
                                                     
func (s *RealBlockStore) PreviewAnchor() (string, uint64, bool) {
	if s.historyRuntimeRecoveryNeeded.Load() {
		return "", 0, false
	}
	id, height := s.GetLastAccepted()
	if height == 0 || id == "" {
		return "", 0, false
	}
	stateH, hasState, err := s.dbManager.GetFinalizedStateHeight()
	if err != nil || !hasState || stateH != height {
		return "", 0, false
	}
	return id, height, true
}

                                                                        
                                                                        
func (s *RealBlockStore) PlanMarketPreview(cfg *config.Config, height uint64, proposer string, txs []*pb.AnyTx) ([]*pb.AnyTx, error) {
	p := NewRealBlockProposerWithConfig(s.dbManager, s.pool, nil, proposer, cfg).(*RealBlockProposer)
	candidates := p.filterExpiredCandidates(txs, height, func(string) {})
	candidates = filterProposalPoolCandidates(candidates, height, types.NodeID(proposer))
	var readErr error
	read := func(keys []string) (map[string][]byte, error) {
		var values map[string][]byte
		values, readErr = s.dbManager.GetKVs(keys)
		return values, readErr
	}
	body := selectNonceReadyProposalTxs(candidates, p.adaptiveTxLimit(len(txs)), height, read, nil, nil)
	if readErr != nil {
		return nil, readErr
	}
	                                                                    
	                                                                           
	bounded, err := boundProposalBodyByBytes(body, 16<<10, pb.MaxTotalSize)
	if err != nil || len(bounded) != len(body) {
		return nil, errors.New("preview exceeds candidate budget")
	}
	return body, nil
}
