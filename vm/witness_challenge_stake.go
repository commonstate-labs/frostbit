package vm

import (
	"dex/pb"
	"dex/witness"
	"fmt"
	"math/big"
	"strconv"
)

func quoteChallengeStakeFromState(sv StateView, svc *witness.Service, req *pb.RechargeRequest) (*witness.ChallengeStakeQuote, error) {
	if req == nil {
		return nil, fmt.Errorf("nil recharge request")
	}
	height := executionHeightFromView(sv)
	if height == 0 {
		height = req.CreateHeight
	}
	gp := EffectiveGovParamsAt(sv, height)
	stakes := make([]string, 0, len(req.CaseCollateral))
	seen := make(map[string]bool)
	for _, bond := range req.CaseCollateral {
		if bond == nil || seen[bond.Address] || bond.RoleMask&WitnessCaseRoleOriginal == 0 {
			continue
		}
		seen[bond.Address] = true
		stakes = append(stakes, bond.OriginalAmount)
	}
	                                                                            
	                                                                           
	if len(req.CaseCollateral) == 0 {
		fallbackBond := strconv.FormatUint(gp.WitnessCaseBondRaw, 10)
		for _, address := range req.SelectedWitnesses {
			if address != "" && !seen[address] {
				seen[address] = true
				stakes = append(stakes, fallbackBond)
			}
		}
	}
	cfg := witness.DefaultConfig()
	if svc != nil {
		cfg = svc.ConfigSnapshot()
	}
	return witness.CalculateChallengeStakeRequirementWithMin(cfg, stakes, new(big.Int).SetUint64(gp.MinChallengeContribution))
}
