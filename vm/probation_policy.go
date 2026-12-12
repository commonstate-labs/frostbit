package vm

import (
	"fmt"

	"dex/protocol"
)

type minerProbationPolicySetter interface {
	SetProbationMinBlocks(uint64)
}

type minerActivationChurnPolicySetter interface {
	SetActivationChurnPolicy(epochBlocks uint64, minQuota, divisor int)
}

type minerKickedFreezePolicySetter interface {
	SetKickedFreezeBlocks(uint64)
}

                                                                            
                                                                             
                                                                                   
func (x *Executor) applyChainProbationPolicy(height uint64) error {
	minimum := protocol.MinerProbationMinBlocks(x.networkChainID)
	if setter, ok := x.LivenessTracker.(minerProbationPolicySetter); ok {
		setter.SetProbationMinBlocks(minimum)
	} else if minimum != 0 {
		return fmt.Errorf("liveness tracker cannot apply production probation minimum")
	}

	epochBlocks, minQuota, divisor := protocol.ActivationChurnParamsAt(x.networkChainID, height)
	if setter, ok := x.LivenessTracker.(minerActivationChurnPolicySetter); ok {
		setter.SetActivationChurnPolicy(epochBlocks, minQuota, divisor)
	} else if epochBlocks != 0 {
		return fmt.Errorf("liveness tracker cannot apply activation churn policy for chain %d", x.networkChainID)
	}

	kickedFreeze := protocol.MinerExitFreezeBlocks(x.networkChainID, true)
	if setter, ok := x.LivenessTracker.(minerKickedFreezePolicySetter); ok {
		setter.SetKickedFreezeBlocks(kickedFreeze)
	}
	return nil
}
