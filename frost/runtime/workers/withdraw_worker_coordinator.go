                                                       
                                                                                                           

package workers

import (
	"crypto/sha256"
	"fmt"

	"dex/frost/runtime/planning"
	"dex/keys"
	"dex/pb"

	"google.golang.org/protobuf/proto"
)

                                                                                                                 
func (w *WithdrawWorker) shouldSkipJob(job *planning.Job) (bool, string, error) {
	if w.stateReader == nil || job == nil {
		return false, "", nil
	}

	                                                                         
	                                                                 
	                                                                
	cached := w.cachedWithdrawSignedTx(job.JobID)
	if cached != nil {
		if txID := cached.GetBase().GetTxId(); txID != "" {
			if _, exists, err := w.stateReader.Get(keys.KeyPendingAnyTx(txID)); err != nil {
				return false, "", err
			} else if exists {
				return true, "withdraw tx already pending", nil
			}
			if _, exists, err := w.stateReader.Get(keys.KeyVMAppliedTx(txID)); err != nil {
				return false, "", err
			} else if exists {
				w.forgetWithdrawSignedTx(job.JobID)
				return true, "withdraw tx already applied", nil
			}
		}
	}

	claimApplied, err := w.isWithdrawClaimApplied(job)
	if err != nil {
		return false, "", err
	}

	expectedStatus := "QUEUED"
	if claimApplied {
		expectedStatus = "SIGNING"
	}

	stateKeys := make([]string, len(job.WithdrawIDs))
	for i, withdrawID := range job.WithdrawIDs {
		stateKeys[i] = keys.KeyFrostWithdraw(withdrawID)
	}
	states, err := workerGetMany(w.stateReader, stateKeys)
	if err != nil {
		return false, "", err
	}
	for i, withdrawID := range job.WithdrawIDs {
		withdrawData := states[stateKeys[i]]
		if len(withdrawData) == 0 {
			return true, fmt.Sprintf("withdraw %s not found", withdrawID), nil
		}

		var state pb.FrostWithdrawState
		if err := proto.Unmarshal(withdrawData, &state); err != nil {
			return false, "", err
		}
		if state.Status != expectedStatus {
			if job.BTCProtocolVersion == 3 && state.BtcProtocolVersion == 3 && state.Status == "QUEUED" && claimApplied {
				continue                                                                      
			}
			w.forgetWithdrawSignedTx(job.JobID)
			return true, fmt.Sprintf("withdraw %s status=%s", withdrawID, state.Status), nil
		}
	}

	return false, "", nil
}

func (w *WithdrawWorker) cachedWithdrawSignedTx(jobID string) *pb.FrostWithdrawSignedTx {
	if w == nil || jobID == "" {
		return nil
	}
	w.signedTxMu.Lock()
	defer w.signedTxMu.Unlock()
	tx := w.signedTxByJob[jobID]
	if tx == nil {
		return nil
	}
	return proto.Clone(tx).(*pb.FrostWithdrawSignedTx)
}

func (w *WithdrawWorker) rememberWithdrawSignedTx(tx *pb.FrostWithdrawSignedTx) {
	if w == nil || tx == nil || tx.JobId == "" {
		return
	}
	w.signedTxMu.Lock()
	defer w.signedTxMu.Unlock()
	if w.signedTxByJob == nil {
		w.signedTxByJob = make(map[string]*pb.FrostWithdrawSignedTx)
	}
	w.signedTxByJob[tx.JobId] = proto.Clone(tx).(*pb.FrostWithdrawSignedTx)
}

func (w *WithdrawWorker) forgetWithdrawSignedTx(jobID string) {
	if w == nil || jobID == "" {
		return
	}
	w.signedTxMu.Lock()
	delete(w.signedTxByJob, jobID)
	w.signedTxMu.Unlock()
}

                                                                             
                                                                            
                                                                         
                                   
func (w *WithdrawWorker) pruneFinalizedWithdrawSignedTxs() {
	if w == nil || w.stateReader == nil {
		return
	}
	w.signedTxMu.Lock()
	jobIDs := make([]string, 0, len(w.signedTxByJob))
	for jobID := range w.signedTxByJob {
		jobIDs = append(jobIDs, jobID)
	}
	w.signedTxMu.Unlock()

	for _, jobID := range jobIDs {
		data, exists, err := w.stateReader.Get(keys.KeyFrostWithdrawJob(jobID))
		if err != nil {
			w.Logger.Warn("[WithdrawWorker] failed to inspect cached signed job %s: %v", jobID, err)
			continue
		}
		if !exists || len(data) == 0 {
			w.forgetWithdrawSignedTx(jobID)
			continue
		}
		var state pb.FrostWithdrawJobState
		if err := proto.Unmarshal(data, &state); err != nil {
			w.Logger.Warn("[WithdrawWorker] failed to decode cached signed job %s: %v", jobID, err)
			continue
		}
		if state.Status == "SIGNED" || state.Status == "FAILED" || state.SignedTxId != "" {
			w.forgetWithdrawSignedTx(jobID)
		}
	}
}

func (w *WithdrawWorker) isJobCoordinator(job *planning.Job) (bool, string, error) {
	coordinations, err := w.resolveWithdrawCoordinations([]*planning.Job{job})
	if err != nil {
		return false, "", err
	}
	coordinator := coordinations[job.JobID].coordinator
	return w.localAddress == coordinator, coordinator, nil
}

func computeJobCoordinatorIndex(jobID string, keyEpoch uint64, committee []SignerInfo) int {
	if len(committee) == 0 {
		return 0
	}
	seed := computeJobCoordinatorSeed(jobID, keyEpoch)
	permuted := permuteSignerCommittee(committee, seed)
	target := permuted[0].ID
	for i, member := range committee {
		if member.ID == target {
			return i
		}
	}
	return 0
}

func computeJobCoordinatorSeed(jobID string, keyEpoch uint64) []byte {
	                                                          
	data := jobID + "|" + string(rune(keyEpoch)) + "|frost_agg"
	hash := sha256.Sum256([]byte(data))
	return hash[:]
}

func permuteSignerCommittee(committee []SignerInfo, seed []byte) []SignerInfo {
	result := make([]SignerInfo, len(committee))
	copy(result, committee)
	for i := len(result) - 1; i > 0; i-- {
		indexSeed := sha256.Sum256(append(seed, byte(i)))
		j := int(indexSeed[0]) % (i + 1)
		result[i], result[j] = result[j], result[i]
	}
	return result
}
