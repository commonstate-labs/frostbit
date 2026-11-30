package consensus

import (
	"dex/interfaces"
	"sync"
)

                                                                           
                                                                      
                                                                                 
const SmallNetworkExactMaxVoters = 19

                                                                       
                                                                              
                                    
type ConsensusPollParams struct {
	K               int
	AlphaPreference int
	AlphaConfidence int
	Beta            int
	ExactWeighted   bool
}

func pollParamsFromConfig(cfg ConsensusConfig) ConsensusPollParams {
	return ConsensusPollParams{
		K:               cfg.K,
		AlphaPreference: cfg.AlphaPreference,
		AlphaConfidence: cfg.AlphaConfidence,
		Beta:            cfg.Beta,
	}
}

                                                                                
                                                                               
                                                                   
func ResolveSmallNetworkExactParams(base ConsensusConfig, totalWeight int) ConsensusPollParams {
	if totalWeight < 2 {
		return pollParamsFromConfig(base)
	}
	return ConsensusPollParams{
		K:               totalWeight,
		AlphaPreference: totalWeight/2 + 1,
		AlphaConfidence: (2*totalWeight)/3 + 1,
		Beta:            base.Beta,
		ExactWeighted:   true,
	}
}

                                                                           
                                                                                
func ResolveSmallNetworkFrontierParams(remoteWeight int) (int, int) {
	if remoteWeight < 1 {
		return 0, 0
	}
	return remoteWeight, (2*remoteWeight + 2) / 3
}

                                                                            
                                                                             
func resolvePerHeightPollLimits(params ConsensusPollParams, candidateCount int) (pipeline, outstanding int) {
	if params.ExactWeighted || candidateCount > 1 {
		return 1, 1
	}
	return maxPerHeightPollPipeline, maxPerHeightPollOutstanding
}

                                                                              
                                                                           
                                                                              
                                  
  
                                                                             
                                                                              
                                                                               
                                               
func ResolveDynamicConsensusParams(base ConsensusConfig, voterCount int) ConsensusConfig {
	if voterCount < 2 || base.K < 1 {
		return base
	}

	k := base.K
	if peerCount := voterCount - 1; k > peerCount {
		k = peerCount
	}
	if growthCap := (3*voterCount + 2) / 4; k > growthCap {
		k = growthCap
	}
	if k < 1 {
		return base
	}

	                                                                   
	                                                                  
	if k == base.K {
		return base
	}

	base.K = k
	base.AlphaPreference = k/2 + 1
	base.AlphaConfidence = (4*k + 2) / 5
	if base.AlphaConfidence < base.AlphaPreference {
		base.AlphaConfidence = base.AlphaPreference
	}
	if base.AlphaConfidence > k {
		base.AlphaConfidence = k
	}
	return base
}

                                                              
                                                                               
                                                                      
type consensusVoterSnapshotSource interface {
	GetConsensusVoterSnapshot() (height uint64, count int)
}

type consensusWeightedVoterSnapshotSource interface {
	GetConsensusVoterSnapshotWithWeights() *interfaces.ConsensusVoterSnapshot
}

                                                                          
                                                                            
                                                                              
                                          
type ConsensusParamsProvider struct {
	mu      sync.RWMutex
	base    ConsensusConfig
	tracker interfaces.LivenessTracker
}

func NewConsensusParamsProvider(base ConsensusConfig) *ConsensusParamsProvider {
	return &ConsensusParamsProvider{base: base}
}

func (p *ConsensusParamsProvider) SetLivenessTracker(tracker interfaces.LivenessTracker) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.tracker = tracker
	p.mu.Unlock()
}

                                                                            
                                                                             
                                                                           
                                                     
func (p *ConsensusParamsProvider) ParamsForAnchor(anchorHeight uint64) (params ConsensusPollParams, voterCount int, ok bool) {
	if p == nil {
		return ConsensusPollParams{}, 0, false
	}
	p.mu.RLock()
	base := p.base
	tracker := p.tracker
	p.mu.RUnlock()

	if weighted, hasWeighted := tracker.(consensusWeightedVoterSnapshotSource); hasWeighted && weighted != nil {
		s := weighted.GetConsensusVoterSnapshotWithWeights()
		if s == nil || s.Height != anchorHeight {
			return ConsensusPollParams{}, 0, false
		}
		if s.ActiveCount >= 2 && s.ActiveCount <= SmallNetworkExactMaxVoters && s.TotalWeight >= 2 {
			return ResolveSmallNetworkExactParams(base, int(s.TotalWeight)), s.ActiveCount, true
		}
		return pollParamsFromConfig(ResolveDynamicConsensusParams(base, s.ActiveCount)), s.ActiveCount, true
	}
	source, dynamic := tracker.(consensusVoterSnapshotSource)
	if !dynamic || source == nil {
		return pollParamsFromConfig(base), 0, true
	}
	height, count := source.GetConsensusVoterSnapshot()
	if height != anchorHeight {
		return ConsensusPollParams{}, count, false
	}
	if count >= 2 && count <= SmallNetworkExactMaxVoters {
		return ResolveSmallNetworkExactParams(base, count), count, true
	}
	resolved := ResolveDynamicConsensusParams(base, count)
	return pollParamsFromConfig(resolved), count, true
}

                                                                        
                                                                               
                                                          
func (p *ConsensusParamsProvider) SnapshotForAnchor(anchorHeight uint64) (params ConsensusPollParams, snap *interfaces.ConsensusVoterSnapshot, ok bool) {
	if p == nil {
		return ConsensusPollParams{}, nil, false
	}
	p.mu.RLock()
	base := p.base
	tracker := p.tracker
	p.mu.RUnlock()

	if weighted, hasWeighted := tracker.(consensusWeightedVoterSnapshotSource); hasWeighted && weighted != nil {
		s := weighted.GetConsensusVoterSnapshotWithWeights()
		if s == nil || s.Height != anchorHeight {
			return ConsensusPollParams{}, nil, false
		}
		if s.ActiveCount >= 2 && s.ActiveCount <= SmallNetworkExactMaxVoters && s.TotalWeight >= 2 {
			return ResolveSmallNetworkExactParams(base, int(s.TotalWeight)), s, true
		}
		return pollParamsFromConfig(ResolveDynamicConsensusParams(base, s.ActiveCount)), s, true
	}
	params, _, ok = p.ParamsForAnchor(anchorHeight)
	return params, nil, ok
}
