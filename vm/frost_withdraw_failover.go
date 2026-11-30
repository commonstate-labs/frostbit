package vm

import (
	"dex/pb"
	"dex/protocol"
	"fmt"
)

                                                                          
                                                                          
func withdrawClaimFailoverActive(sv StateView, claim *pb.FrostWithdrawClaimTx) bool {
	chainID := claim.Base.ChainId
	if network, ok := sv.(interface{ NetworkChainID() uint64 }); ok && network.NetworkChainID() != 0 {
		chainID = network.NetworkChainID()
	}
	return protocol.WithdrawFailoverActive(chainID, claim.Base.ExecutedHeight)
}

func validateWithdrawClaimMember(vault *pb.FrostVaultState, epoch uint64, submitter string) error {
	if vault == nil || vault.KeyEpoch != epoch || submitter == "" {
		return fmt.Errorf("withdraw claim committee context mismatch")
	}
	for _, member := range vault.CommitteeMembers {
		if member == submitter {
			return nil
		}
	}
	return fmt.Errorf("withdraw claim submitter is not a vault committee member")
}

func validateFirstBTCWithdrawCoordinator(sv StateView, claim *pb.FrostWithdrawClaimTx, validated *validatedBTCWithdraw) error {
	if withdrawClaimFailoverActive(sv, claim) && validated != nil {
		return validateWithdrawClaimMember(validated.vault, claim.KeyEpoch, claim.Base.FromAddress)
	}
	return validateBTCWithdrawCoordinator(validated, claim.JobId, claim.KeyEpoch, claim.Base.FromAddress)
}

func validateFirstAccountWithdrawCoordinator(sv StateView, claim *pb.FrostWithdrawClaimTx, vault *pb.FrostVaultState) error {
	if withdrawClaimFailoverActive(sv, claim) {
		return validateWithdrawClaimMember(vault, claim.KeyEpoch, claim.Base.FromAddress)
	}
	return validateAccountWithdrawCoordinator(vault, claim.JobId, claim.KeyEpoch, claim.Base.FromAddress)
}
