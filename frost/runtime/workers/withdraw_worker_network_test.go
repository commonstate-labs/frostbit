package workers

import (
	"testing"

	"dex/frost/chain"
	"dex/frost/runtime/planning"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
)

type networkWorkerReader struct {
	*testStateReader
	chainID uint64
}

func (r networkWorkerReader) NetworkChainID() uint64 { return r.chainID }

                                                                             
                                                                                    
func TestWithdrawFailoverBTCZeroDepositDomainUsesNetwork(t *testing.T) {
	r, job, claim, members := failoverWorkerFixture(t, failoverHeight(110))
	job.Chain, claim.Chain = "btc", "btc"
	r.data[keys.KeyFrostVaultConfig("btc", 0)] = mustMarshalRecoveryProto(t, &pb.FrostVaultConfig{Chain: "btc", VaultCount: 1})
	r.data[keys.KeyFrostWithdrawJob(job.JobID)] = mustMarshalRecoveryProto(t, claim)
	w := newFailoverWorker(t, networkWorkerReader{r, protocol.Local20ChainID}, members[0], members, newRecoveryTxSubmitter(), &recoverySigningService{})
	got, err := w.resolveWithdrawCoordinations([]*planning.Job{job})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := chain.WithdrawCoordinatorAtRound(job.JobID, job.KeyEpoch, members, 1)
	if coord := got[job.JobID]; !coord.enabled || coord.round != 1 || coord.coordinator != want {
		t.Fatalf("BTC zero deposit domain incorrectly disables network failover: %+v; want round 1 leader %s", coord, want)
	}
}

func TestWithdrawFailoverNetworkCannotBeForgedByDepositConfig(t *testing.T) {
	for _, networkID := range []uint64{0, 50120, 51025, 9001} {
		for _, depositID := range []uint64{0, 50120, 51025} {
			r, job, _, members := failoverWorkerFixture(t, failoverHeight(110))
			r.data[keys.KeyFrostVaultConfig("eth", 0)] = mustMarshalRecoveryProto(t, &pb.FrostVaultConfig{Chain: "eth", DepositDexChainId: depositID})
			w := newFailoverWorker(t, networkWorkerReader{r, networkID}, members[0], members, newRecoveryTxSubmitter(), &recoverySigningService{})
			got, err := w.resolveWithdrawCoordinations([]*planning.Job{job})
			if networkID == 0 {
				if err == nil {
					t.Fatal("missing network identity admitted a withdrawal")
				}
				continue
			}
			if err != nil || got[job.JobID].enabled != protocol.WithdrawFailoverEnabledChain(networkID) {
				t.Fatalf("network=%d deposit=%d result=%+v err=%v", networkID, depositID, got[job.JobID], err)
			}
		}
	}
}
