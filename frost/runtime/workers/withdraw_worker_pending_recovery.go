package workers

import (
	"bytes"
	"sort"
	"strings"

	"dex/frost/chain"
	"dex/frost/runtime/planning"
	"dex/keys"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

func pendingWithdrawCandidate(key string, raw []byte) *pb.FrostWithdrawSignedTx {
	var tx pb.AnyTx
	if proto.Unmarshal(raw, &tx) != nil {
		return nil
	}
	signed := tx.GetFrostWithdrawSignedTx()
	if signed == nil || signed.JobId == "" || signed.GetBase().GetTxId() == "" || key != keys.KeyPendingAnyTx(signed.GetBase().GetTxId()) {
		return nil
	}
	return signed
}

func pendingWithdrawMatchesJob(tx *pb.FrostWithdrawSignedTx, job *planning.Job) bool {
	if tx == nil || job == nil || tx.JobId != job.JobID || chain.NormalizeChain(tx.Chain) != chain.NormalizeChain(job.Chain) || !strings.EqualFold(tx.Asset, job.Asset) || tx.VaultId != job.VaultID || tx.KeyEpoch != job.KeyEpoch || tx.BatchSeq != job.BatchSeq || tx.IncludesHandover != job.IncludesHandover || !bytes.Equal(tx.TemplateHash, job.TemplateHash) || !bytes.Equal(tx.TemplateData, job.TemplateData) || len(tx.WithdrawIds) != len(job.WithdrawIDs) {
		return false
	}
	for i, id := range job.WithdrawIDs {
		if tx.WithdrawIds[i] != id {
			return false
		}
	}
	return true
}

                                                                              
                                                                                
                                                                            
func (w *WithdrawWorker) recoverStartupPendingWithdraws(jobs []*planning.Job, coordinations map[string]withdrawCoordination) (bool, error) {
	fresh, _, err := w.recoverStartupPendingWorkset(jobs, coordinations)
	return fresh, err
}

                                                                            
                                                                          
                                                                             
func (w *WithdrawWorker) recoverStartupPendingWorkset(jobs []*planning.Job, coordinations map[string]withdrawCoordination) (bool, map[string]bool, error) {
	w.pendingIndexMu.Lock()
	defer w.pendingIndexMu.Unlock()
	fresh := false
	candidates := make(map[string][]*pb.FrostWithdrawSignedTx)
	if !w.pendingIndexReady {
		index := make(map[string][]string)
		wanted := make(map[string]*planning.Job)
		for _, job := range jobs {
			if coordinations[job.JobID].claimed && w.cachedWithdrawSignedTx(job.JobID) == nil {
				wanted[job.JobID] = job
			}
		}
		if err := w.stateReader.Scan(keys.KeyPendingAnyTx(""), func(key string, raw []byte) bool {
			if tx := pendingWithdrawCandidate(key, raw); tx != nil {
				index[tx.JobId] = append(index[tx.JobId], tx.Base.TxId)
				                                                                 
				                                                                
				                                                              
				if pendingWithdrawMatchesJob(tx, wanted[tx.JobId]) {
					candidates[tx.JobId] = append(candidates[tx.JobId], tx)
				}
			}
			return true
		}); err != nil {
			return false, nil, err
		}
		for id := range index {
			sort.Strings(index[id])
		}
		w.pendingIndex, w.pendingIndexReady, fresh = index, true, true
	}
	if fresh {
		if err := w.recoverValidPendingWithdrawCandidates(jobs, candidates); err != nil {
			return false, nil, err
		}
		for _, job := range jobs {
			if coordinations[job.JobID].claimed {
				delete(w.pendingIndex, job.JobID)
			}
		}
		return true, nil, nil
	}
	stateKeys := make([]string, 0)
	seenKeys := make(map[string]bool)
	for _, job := range jobs {
		if coordinations[job.JobID].claimed && w.cachedWithdrawSignedTx(job.JobID) == nil {
			for _, id := range w.pendingIndex[job.JobID] {
				key := keys.KeyPendingAnyTx(id)
				if !seenKeys[key] {
					stateKeys = append(stateKeys, key)
					seenKeys[key] = true
				}
			}
		}
	}
	if len(stateKeys) == 0 {
		return false, nil, nil
	}
	sort.Strings(stateKeys)
	values, err := workerGetMany(w.stateReader, stateKeys)
	if err != nil {
		return false, nil, err
	}
	for _, job := range jobs {
		if !coordinations[job.JobID].claimed {
			continue
		}
		for _, id := range w.pendingIndex[job.JobID] {
			if tx := pendingWithdrawCandidate(keys.KeyPendingAnyTx(id), values[keys.KeyPendingAnyTx(id)]); tx != nil {
				candidates[job.JobID] = append(candidates[job.JobID], tx)
			}
		}
	}
	if err := w.recoverValidPendingWithdrawCandidates(jobs, candidates); err != nil {
		return false, nil, err
	}
	stale := make(map[string]bool)
	for _, job := range jobs {
		if coordinations[job.JobID].claimed {
			if len(w.pendingIndex[job.JobID]) > 0 && w.cachedWithdrawSignedTx(job.JobID) == nil {
				stale[job.JobID] = true
			} else {
				delete(w.pendingIndex, job.JobID)
			}
		}
	}

	return false, stale, nil
}

func (w *WithdrawWorker) consumeStartupPendingReferences(jobIDs map[string]bool) {
	w.pendingIndexMu.Lock()
	defer w.pendingIndexMu.Unlock()
	for id := range jobIDs {
		delete(w.pendingIndex, id)
	}
}

                                                                            
                                                                             
func (w *WithdrawWorker) preparePendingWithdrawSignedTxs(jobs []*planning.Job, contexts ...map[string]withdrawCoordination) error {
	if w == nil || w.stateReader == nil || len(jobs) == 0 {
		return nil
	}
	wanted := make(map[string]*planning.Job)
	needsState := make(map[string]bool)
	stateKeys := make([]string, 0, len(jobs))
	for _, job := range jobs {
		if job == nil || w.cachedWithdrawSignedTx(job.JobID) != nil {
			continue
		}
		if _, active := w.activeJobs.Load(job.JobID); active {
			continue
		}
		if len(contexts) > 0 && contexts[0][job.JobID].claimKnown {
			if contexts[0][job.JobID].claimed {
				wanted[job.JobID] = job
			}
			continue
		}
		wanted[job.JobID] = job
		if !needsState[job.JobID] {
			stateKeys = append(stateKeys, keys.KeyFrostWithdrawJob(job.JobID))
			needsState[job.JobID] = true
		}
	}
	if len(stateKeys) > 0 {
		sort.Strings(stateKeys)
		states, err := workerGetMany(w.stateReader, stateKeys)
		if err != nil {
			return err
		}
		for id := range needsState {
			var state pb.FrostWithdrawJobState
			if proto.Unmarshal(states[keys.KeyFrostWithdrawJob(id)], &state) != nil || state.Status != "CLAIMED" || !withdrawJobStateMatchesJob(&state, wanted[id]) {
				delete(wanted, id)
			}
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	candidates := make(map[string][]*pb.FrostWithdrawSignedTx)
	if err := w.stateReader.Scan(keys.KeyPendingAnyTx(""), func(key string, raw []byte) bool {
		if tx := pendingWithdrawCandidate(key, raw); tx != nil && pendingWithdrawMatchesJob(tx, wanted[tx.JobId]) {
			candidates[tx.JobId] = append(candidates[tx.JobId], proto.Clone(tx).(*pb.FrostWithdrawSignedTx))
		}
		return true
	}); err != nil {
		return err
	}
	return w.recoverValidPendingWithdrawCandidates(jobs, candidates)
}
