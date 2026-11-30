package workers

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"dex/frost/chain"
	"dex/frost/runtime/planning"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/utils"
	"google.golang.org/protobuf/proto"
)

func failoverHeight(h uint64) uint64 { return h * chain.WithdrawCoordinatorRoundBlocks / 10 }

func failoverWorkerFixture(t *testing.T, height uint64) (*testStateReader, *planning.Job, *pb.FrostWithdrawJobState, []string) {
	t.Helper()
	r := newTestStateReader()
	r.networkChainID = protocol.Local20ChainID
	j := seedRecoveredAccountClaim(t, r, "80", "80")
	var cfg pb.FrostVaultConfig
	if err := proto.Unmarshal(r.data[keys.KeyFrostVaultConfig("eth", 0)], &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.DepositDexChainId = protocol.Local20ChainID
	r.data[keys.KeyFrostVaultConfig("eth", 0)] = mustMarshalRecoveryProto(t, &cfg)
	r.data[keys.KeyLatestHeight()] = []byte(strconv.FormatUint(height, 10))
	var claimed pb.FrostWithdrawJobState
	if err := proto.Unmarshal(r.data[keys.KeyFrostWithdrawJob(j.JobID)], &claimed); err != nil {
		t.Fatal(err)
	}
	claimed.ClaimHeight = failoverHeight(100)
	r.data[keys.KeyFrostWithdrawJob(j.JobID)] = mustMarshalRecoveryProto(t, &claimed)
	return r, j, &claimed, []string{"member1", "member2", "member3", "member4"}
}

func newFailoverWorker(t *testing.T, r StateReader, address string, members []string, submitter TxSubmitter, signing SigningService) *WithdrawWorker {
	t.Helper()
	return NewWithdrawWorker(r, newWorkerRecoveryAdapterFactory(), submitter, &testLogReporter{}, signing,
		&committeeVaultProvider{members: makeCommittee(members...)}, 1, address,
		testLocalIdentity(t, utils.GenerateTestIdentity(42).PrivateKeyHex), logs.NewNodeLogger("withdraw-failover-test", 0))
}

func TestWithdrawFailoverClaimedPrimaryOfflineBackupResumes(t *testing.T) {
	r, job, _, members := failoverWorkerFixture(t, failoverHeight(110))
	primary, _ := chain.WithdrawCoordinatorAtRound(job.JobID, job.KeyEpoch, members, 0)
	backup, _ := chain.WithdrawCoordinatorAtRound(job.JobID, job.KeyEpoch, members, 1)
	submitter := newRecoveryTxSubmitter()
	signing := &recoverySigningService{}
	for _, member := range members {
		if member != primary {
			newFailoverWorker(t, r, member, members, submitter, signing).processJobAsync(context.Background(), job)
		}
	}
	claims, signed := submitter.counts()
	starts, params := signing.snapshot()
	if claims != 0 || signed != 1 || starts != 1 {
		t.Fatalf("claims=%d signed=%d starts=%d", claims, signed, starts)
	}
	canonical, round, err := chain.ParseWithdrawSigningSessionID(params.JobID)
	if err != nil || canonical != job.JobID || round != 1 || backup == primary {
		t.Fatalf("bad recovery attempt %s: %v", params.JobID, err)
	}
	select {
	case tx := <-submitter.signedCh:
		if tx.JobId != job.JobID || tx.Base.FromAddress != backup {
			t.Fatalf("completion did not keep canonical job/backup identity: %s %s", tx.JobId, tx.Base.FromAddress)
		}
	default:
		t.Fatal("missing signed canonical job")
	}
}

type failoverFinalizeClaim struct {
	*recoveryTxSubmitter
	reader         *testStateReader
	claim          *pb.FrostWithdrawJobState
	finalizeHeight uint64
}

func (s *failoverFinalizeClaim) SubmitWithdrawClaimTx(ctx context.Context, claim *pb.FrostWithdrawClaimTx) error {
	if err := s.recoveryTxSubmitter.SubmitWithdrawClaimTx(ctx, claim); err != nil {
		return err
	}
	state := proto.Clone(s.claim).(*pb.FrostWithdrawJobState)
	state.ClaimHeight = s.finalizeHeight
	s.reader.data[keys.KeyFrostWithdrawJob(state.JobId)], _ = proto.Marshal(state)
	var request pb.FrostWithdrawState
	_ = proto.Unmarshal(s.reader.data[keys.KeyFrostWithdraw(state.WithdrawIds[0])], &request)
	request.Status = "SIGNING"
	s.reader.data[keys.KeyFrostWithdraw(request.WithdrawId)], _ = proto.Marshal(&request)
	return nil
}

func TestWithdrawFailoverClaimFinalizationRebasesCoordinator(t *testing.T) {
	r, job, claimed, members := failoverWorkerFixture(t, failoverHeight(110))
	delete(r.data, keys.KeyFrostWithdrawJob(job.JobID))
	var request pb.FrostWithdrawState
	_ = proto.Unmarshal(r.data[keys.KeyFrostWithdraw(job.WithdrawIDs[0])], &request)
	request.Status, request.RequestHeight = "QUEUED", failoverHeight(100)
	r.data[keys.KeyFrostWithdraw(request.WithdrawId)] = mustMarshalRecoveryProto(t, &request)
	backup, _ := chain.WithdrawCoordinatorAtRound(job.JobID, job.KeyEpoch, members, 1)
	submitter := &failoverFinalizeClaim{recoveryTxSubmitter: newRecoveryTxSubmitter(), reader: r, claim: claimed, finalizeHeight: failoverHeight(110)}
	signing := &recoverySigningService{}
	w := newFailoverWorker(t, r, backup, members, submitter, signing)
	w.processJobAsync(context.Background(), job)
	claims, signed := submitter.counts()
	starts, _ := signing.snapshot()
	if claims != 1 || signed != 0 || starts != 0 {
		t.Fatalf("old queued leader signed across new Claim anchor: %d/%d/%d", claims, signed, starts)
	}
	                                                                           
	r.data[keys.KeyLatestHeight()] = []byte(strconv.FormatUint(failoverHeight(120), 10))
	newFailoverWorker(t, r, backup, members, submitter, signing).processJobAsync(context.Background(), job)
	claims, signed = submitter.counts()
	starts, _ = signing.snapshot()
	if claims != 1 || signed != 1 || starts != 1 {
		t.Fatalf("backup did not resume finalized Claim after restart: %d/%d/%d", claims, signed, starts)
	}
}

type failoverCancellationSigning struct {
	recoverySigningService
	started chan struct{}
}

func (s *failoverCancellationSigning) StartSigningSession(ctx context.Context, p *SigningSessionParams) (string, error) {
	id, err := s.recoverySigningService.StartSigningSession(ctx, p)
	close(s.started)
	return id, err
}
func (s *failoverCancellationSigning) WaitForCompletion(ctx context.Context, id string, timeout time.Duration) (*SignedPackage, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestWithdrawFailoverExpiredAttemptReleasesPipeline(t *testing.T) {
	r, job, _, members := failoverWorkerFixture(t, failoverHeight(110))
	backup, _ := chain.WithdrawCoordinatorAtRound(job.JobID, job.KeyEpoch, members, 1)
	signing := &failoverCancellationSigning{started: make(chan struct{})}
	submitter := newRecoveryTxSubmitter()
	w := newFailoverWorker(t, r, backup, members, submitter, signing)
	done := make(chan struct{})
	go func() { defer close(done); w.processJobAsync(context.Background(), job) }()
	select {
	case <-signing.started:
	case <-time.After(time.Second):
		t.Fatal("attempt did not start")
	}
	w.cancelExpiredWithdrawAttempts(failoverHeight(119))
	select {
	case <-done:
		t.Fatal("current round cancelled early")
	default:
	}
	w.cancelExpiredWithdrawAttempts(failoverHeight(120))
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("expired round retained pipeline")
	}
	if _, exists := w.withdrawAttempts.Load(job.JobID); exists {
		t.Fatal("cancelled attempt leaked")
	}
	if _, signed := submitter.counts(); signed != 0 {
		t.Fatal("cancelled attempt submitted a signature")
	}
}

type failoverBatchReader struct {
	*testStateReader
	batches, keys, scans, points int
}

func (r *failoverBatchReader) Get(k string) ([]byte, bool, error) {
	r.points++
	return r.testStateReader.Get(k)
}
func (r *failoverBatchReader) GetMany(ks []string) (map[string][]byte, error) {
	r.batches++
	out := make(map[string][]byte, len(ks))
	seen := map[string]bool{}
	for _, k := range ks {
		if seen[k] {
			return nil, fmt.Errorf("duplicate prefetch key")
		}
		seen[k] = true
		r.keys++
		out[k] = r.data[k]
	}
	return out, nil
}
func (r *failoverBatchReader) Scan(prefix string, fn func(string, []byte) bool) error {
	r.scans++
	return r.testStateReader.Scan(prefix, fn)
}

func TestWithdrawFailoverCoordinationReadCostIsLinear(t *testing.T) {
	for _, n := range []int{19, 20, 21, 63, 64, 65, 1000} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			r := &failoverBatchReader{testStateReader: newTestStateReader()}
			r.networkChainID = protocol.Local20ChainID
			r.data[keys.KeyLatestHeight()] = []byte(strconv.FormatUint(failoverHeight(110), 10))
			r.data[keys.KeyFrostVaultConfig("eth", 0)] = mustMarshalRecoveryProto(t, &pb.FrostVaultConfig{Chain: "eth", DepositDexChainId: protocol.Local20ChainID})
			jobs := make([]*planning.Job, n)
			for i := range jobs {
				id := fmt.Sprintf("%064x", i+1)
				requestID := fmt.Sprintf("request-%d", i)
				jobs[i] = &planning.Job{JobID: id, Chain: "eth", KeyEpoch: 1, WithdrawIDs: []string{requestID}}
				r.data[keys.KeyFrostWithdraw(requestID)] = mustMarshalRecoveryProto(t, &pb.FrostWithdrawState{WithdrawId: requestID, Chain: "eth", RequestHeight: failoverHeight(100)})
			}
			w := newFailoverWorker(t, r, "member1", []string{"member1", "member2", "member3", "member4"}, newRecoveryTxSubmitter(), &recoverySigningService{})
			if result, err := w.resolveWithdrawCoordinations(jobs); err != nil || len(result) != n {
				t.Fatalf("resolve %d: %v", n, err)
			}
			if r.batches != 2 || r.keys != 2*n+2 || r.points != 0 || r.scans != 0 {
				t.Fatalf("IO=%d batches %d keys %d points %d scans", r.batches, r.keys, r.points, r.scans)
			}
		})
	}
}
