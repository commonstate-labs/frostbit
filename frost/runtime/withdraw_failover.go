package runtime

import (
	"fmt"
	"strconv"
	"strings"

	"dex/frost/chain"
	"dex/frost/runtime/roast"
	"dex/frost/runtime/types"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
)

func canonicalWithdrawSessionJob(sessionID string) (string, error) {
	if strings.HasPrefix(sessionID, chain.WithdrawSigningSessionPrefix) {
		jobID, _, err := chain.ParseWithdrawSigningSessionID(sessionID)
		return jobID, err
	}
	return sessionID, nil
}

                                                                            
                                                                           
func validateWithdrawSigningRound(networkChainID uint64, env *roast.Envelope, job *pb.FrostWithdrawJobState, cfg *pb.FrostVaultConfig, vault *pb.FrostVaultState, heightRaw []byte) error {
	if networkChainID == 0 {
		return fmt.Errorf("withdraw network identity unavailable")
	}
	newFormat := strings.HasPrefix(env.SessionID, chain.WithdrawSigningSessionPrefix)
	var height uint64
	if protocol.WithdrawFailoverEnabledChain(networkChainID) {
		var err error
		height, err = strconv.ParseUint(string(heightRaw), 10, 64)
		if err != nil {
			return fmt.Errorf("%w: withdrawal finalized height unavailable", roast.ErrSigningIntentNotReady)
		}
	}
	active := protocol.WithdrawFailoverActive(networkChainID, height)
	if !active {
		if newFormat {
			return fmt.Errorf("withdraw coordinator failover is not active")
		}
		return nil
	}
	jobID, round, err := chain.ParseWithdrawSigningSessionID(env.SessionID)
	if err != nil || job == nil || jobID != job.JobId || job.Status != "CLAIMED" ||
		chain.NormalizeChain(cfg.Chain) != chain.NormalizeChain(env.Chain) ||
		chain.NormalizeChain(vault.Chain) != chain.NormalizeChain(env.Chain) || vault.VaultId != env.VaultID || vault.KeyEpoch != env.Epoch {
		return fmt.Errorf("withdraw signing round context mismatch")
	}
	current, err := chain.WithdrawCoordinatorRound(height, job.ClaimHeight)
	if err != nil || current != round {
		return fmt.Errorf("withdraw signing round is not current")
	}
	coordinator, err := chain.WithdrawCoordinatorAtRound(jobID, job.KeyEpoch, vault.CommitteeMembers, round)
	if err != nil || string(env.From) != coordinator {
		return fmt.Errorf("withdraw signing sender is not current coordinator")
	}
	return nil
}

                                                                                
                                                                               
type signingPrefetchReader struct {
	ChainStateReader
	values map[string][]byte
}

func (r signingPrefetchReader) NetworkChainID() uint64 {
	return types.NetworkChainID(r.ChainStateReader)
}

func (r signingPrefetchReader) Get(key string) ([]byte, bool, error) {
	if value, ok := r.values[key]; ok {
		return value, len(value) != 0, nil
	}
	return r.ChainStateReader.Get(key)
}

func (r signingPrefetchReader) GetMany(stateKeys []string) (map[string][]byte, error) {
	out := make(map[string][]byte, len(stateKeys))
	missing := make([]string, 0, len(stateKeys))
	seen := make(map[string]bool, len(stateKeys))
	for _, key := range stateKeys {
		if seen[key] {
			continue
		}
		seen[key] = true
		if value, ok := r.values[key]; ok {
			out[key] = value
		} else {
			missing = append(missing, key)
		}
	}
	values, err := readSigningState(r.ChainStateReader, missing)
	if err != nil {
		return nil, err
	}
	for key, value := range values {
		out[key] = value
	}
	return out, nil
}

func withdrawSigningContextKeys(chainName, jobID string, vaultID uint32) []string {
	return []string{keys.KeyFrostWithdrawJob(jobID), keys.KeyFrostVaultConfig(chainName, 0), keys.KeyFrostVaultState(chainName, vaultID), keys.KeyLatestHeight()}
}
