package chain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

const WithdrawCoordinatorRoundBlocks uint64 = 100
const WithdrawSigningSessionPrefix = "withdraw_"

func WithdrawCoordinatorRound(height, anchor uint64) (uint64, error) {
	if height < anchor {
		return 0, fmt.Errorf("withdraw coordinator anchor is ahead of finalized height")
	}
	return (height - anchor) / WithdrawCoordinatorRoundBlocks, nil
}

                                                                              
                                                                               
func WithdrawCoordinatorAtRound(jobID string, epoch uint64, committee []string, round uint64) (string, error) {
	if len(committee) == 0 || jobID == "" {
		return "", fmt.Errorf("missing withdrawal coordinator context")
	}
	seen := make(map[string]bool, len(committee))
	for _, member := range committee {
		if strings.TrimSpace(member) == "" || seen[member] {
			return "", fmt.Errorf("invalid withdrawal committee")
		}
		seen[member] = true
	}
	seed := sha256.Sum256([]byte(jobID + "|" + string(rune(epoch)) + "|frost_agg"))
	ordered := append([]string(nil), committee...)
	for i := len(ordered) - 1; i > 0; i-- {
		step := sha256.Sum256(append(seed[:], byte(i)))
		j := int(step[0]) % (i + 1)
		ordered[i], ordered[j] = ordered[j], ordered[i]
	}
	return ordered[round%uint64(len(ordered))], nil
}

func WithdrawSigningSessionID(jobID string, round uint64) (string, error) {
	decoded, err := hex.DecodeString(jobID)
	if err != nil || len(decoded) != 32 || hex.EncodeToString(decoded) != jobID {
		return "", fmt.Errorf("invalid canonical withdrawal job ID")
	}
	return WithdrawSigningSessionPrefix + jobID + "_r" + strconv.FormatUint(round, 10), nil
}

func ParseWithdrawSigningSessionID(sessionID string) (string, uint64, error) {
	const prefixLength = len(WithdrawSigningSessionPrefix)
	if !strings.HasPrefix(sessionID, WithdrawSigningSessionPrefix) || len(sessionID) <= prefixLength+66 || sessionID[prefixLength+64:prefixLength+66] != "_r" {
		return "", 0, fmt.Errorf("invalid withdrawal signing session")
	}
	jobID, suffix := sessionID[prefixLength:prefixLength+64], sessionID[prefixLength+66:]
	round, err := strconv.ParseUint(suffix, 10, 64)
	if err != nil || strconv.FormatUint(round, 10) != suffix {
		return "", 0, fmt.Errorf("invalid withdrawal signing round")
	}
	canonical, err := WithdrawSigningSessionID(jobID, round)
	if err != nil || canonical != sessionID {
		return "", 0, fmt.Errorf("non-canonical withdrawal signing session")
	}
	return jobID, round, nil
}
