package workers

import (
	"context"
	"fmt"
	"sort"
	"strconv"

	"dex/frost/chain"
	"dex/frost/runtime/planning"
	"dex/frost/runtime/types"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"google.golang.org/protobuf/proto"
)

type withdrawCoordination struct {
	enabled                bool
	claimed                bool
	claimKnown             bool
	height, anchor, round  uint64
	coordinator, sessionID string
}

type withdrawAttempt struct {
	anchor, round uint64
	cancel        context.CancelFunc
}

                                                                           
                                                                            
func (w *WithdrawWorker) resolveWithdrawCoordinations(jobs []*planning.Job) (map[string]withdrawCoordination, error) {
	result := make(map[string]withdrawCoordination, len(jobs))
	if len(jobs) == 0 {
		return result, nil
	}
	networkChainID := types.NetworkChainID(w.stateReader)
	if networkChainID == 0 {
		return nil, fmt.Errorf("withdraw network identity unavailable")
	}
	stateKeys := []string{}
	seen := map[string]bool{}
	add := func(key string) {
		if !seen[key] {
			seen[key] = true
			stateKeys = append(stateKeys, key)
		}
	}
	if protocol.WithdrawFailoverEnabledChain(networkChainID) {
		add(keys.KeyLatestHeight())
		for _, job := range jobs {
			add(keys.KeyFrostVaultConfig(chain.NormalizeChain(job.Chain), 0))
			add(keys.KeyFrostWithdrawJob(job.JobID))
		}
	}
	sort.Strings(stateKeys)
	states := map[string][]byte{}
	var err error
	if len(stateKeys) > 0 {
		states, err = workerGetMany(w.stateReader, stateKeys)
		if err != nil {
			return nil, err
		}
	}
	requestKeys := make([]string, 0)
	requestSeen := make(map[string]bool)
	for _, job := range jobs {
		coord := withdrawCoordination{sessionID: job.JobID}
		var cfg pb.FrostVaultConfig
		if raw := states[keys.KeyFrostVaultConfig(chain.NormalizeChain(job.Chain), 0)]; len(raw) > 0 {
			if err := proto.Unmarshal(raw, &cfg); err != nil {
				return nil, err
			}
		}
		if protocol.WithdrawFailoverEnabledChain(networkChainID) {
			coord.height, err = strconv.ParseUint(string(states[keys.KeyLatestHeight()]), 10, 64)
			if err != nil {
				return nil, fmt.Errorf("withdraw finalized height unavailable")
			}
			coord.enabled = protocol.WithdrawFailoverActive(networkChainID, coord.height)
		}
		if coord.enabled {
			coord.claimKnown = true
			if chain.NormalizeChain(cfg.Chain) != chain.NormalizeChain(job.Chain) {
				return nil, fmt.Errorf("withdraw config scope mismatch")
			}
			if raw := states[keys.KeyFrostWithdrawJob(job.JobID)]; len(raw) > 0 {
				var claim pb.FrostWithdrawJobState
				if proto.Unmarshal(raw, &claim) != nil || !withdrawJobStateMatchesJob(&claim, job) || claim.Status != "CLAIMED" {
					return nil, fmt.Errorf("withdraw finalized claim mismatch")
				}
				coord.claimed, coord.anchor = true, claim.ClaimHeight
			} else {
				for _, id := range job.WithdrawIDs {
					key := keys.KeyFrostWithdraw(id)
					if !requestSeen[key] {
						requestSeen[key] = true
						requestKeys = append(requestKeys, key)
					}
				}
			}
		}
		result[job.JobID] = coord
	}
	sort.Strings(requestKeys)
	requests := map[string][]byte{}
	if len(requestKeys) > 0 {
		requests, err = workerGetMany(w.stateReader, requestKeys)
		if err != nil {
			return nil, err
		}
	}
	committees := make(map[string][]SignerInfo)
	for _, job := range jobs {
		coord := result[job.JobID]
		scope := fmt.Sprintf("%s/%d/%d", chain.NormalizeChain(job.Chain), job.VaultID, job.KeyEpoch)
		committee, found := committees[scope]
		if !found {
			committee, err = w.vaultProvider.VaultCommittee(job.Chain, job.VaultID, job.KeyEpoch)
			if err != nil {
				return nil, err
			}
			committees[scope] = committee
		}
		if coord.enabled && !coord.claimed {
			if len(job.WithdrawIDs) == 0 {
				return nil, fmt.Errorf("withdraw request anchor missing")
			}
			for i, id := range job.WithdrawIDs {
				var request pb.FrostWithdrawState
				if raw := requests[keys.KeyFrostWithdraw(id)]; len(raw) == 0 || proto.Unmarshal(raw, &request) != nil || request.WithdrawId != id || chain.NormalizeChain(request.Chain) != chain.NormalizeChain(job.Chain) {
					return nil, fmt.Errorf("withdraw request anchor mismatch")
				}
				if i == 0 || request.RequestHeight < coord.anchor {
					coord.anchor = request.RequestHeight
				}
			}
		}
		if coord.enabled {
			coord.round, err = chain.WithdrawCoordinatorRound(coord.height, coord.anchor)
			if err != nil {
				return nil, err
			}
			coord.sessionID, err = chain.WithdrawSigningSessionID(job.JobID, coord.round)
			if err != nil {
				return nil, err
			}
		}
		members := make([]string, len(committee))
		for i, member := range committee {
			members[i] = string(member.ID)
		}
		coord.coordinator, err = chain.WithdrawCoordinatorAtRound(job.JobID, job.KeyEpoch, members, coord.round)
		if err != nil {
			return nil, err
		}
		result[job.JobID] = coord
	}
	return result, nil
}

func (w *WithdrawWorker) cancelExpiredWithdrawAttempts(height uint64) {
	w.withdrawAttempts.Range(func(_, value any) bool {
		attempt := value.(*withdrawAttempt)
		round, err := chain.WithdrawCoordinatorRound(height, attempt.anchor)
		if err != nil || round != attempt.round {
			attempt.cancel()
		}
		return true
	})
}
