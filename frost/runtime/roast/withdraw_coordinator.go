package roast

import (
	"strings"

	"dex/frost/chain"
)

                                                                              
                                                                       
func withdrawAttemptCoordinator(sessionID string, epoch uint64, committee []SignerInfo) (NodeID, bool, error) {
	if !strings.HasPrefix(sessionID, chain.WithdrawSigningSessionPrefix) {
		return "", false, nil
	}
	jobID, round, err := chain.ParseWithdrawSigningSessionID(sessionID)
	if err != nil {
		return "", true, err
	}
	members := make([]string, len(committee))
	for i, member := range committee {
		members[i] = string(member.ID)
	}
	coordinator, err := chain.WithdrawCoordinatorAtRound(jobID, epoch, members, round)
	return NodeID(coordinator), true, err
}
