package workers

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"dex/db"
	"dex/frost/chain"
	"dex/frost/runtime/planning"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

type pendingRecoveryReader struct {
	*testStateReader
	scans, batches, readKeys int
	scanError                bool
}

func (r *pendingRecoveryReader) Scan(prefix string, fn func(string, []byte) bool) error {
	r.scans++
	if r.scanError {
		_ = r.testStateReader.Scan(prefix, fn)
		return errors.New("injected scan failure")
	}
	return r.testStateReader.Scan(prefix, fn)
}
func (r *pendingRecoveryReader) GetMany(ks []string) (map[string][]byte, error) {
	r.batches++
	r.readKeys += len(ks)
	out := make(map[string][]byte, len(ks))
	for _, k := range ks {
		out[k] = r.data[k]
	}
	return out, nil
}

func TestWithdrawPendingRecoveryOldLeaderRestartEvictionAndStableFollowers(t *testing.T) {
	base, job, _, members := failoverWorkerFixture(t, failoverHeight(110))
	primary, _ := chain.WithdrawCoordinatorAtRound(job.JobID, job.KeyEpoch, members, 0)
	r := &pendingRecoveryReader{testStateReader: base}
	submitter := newRecoveryTxSubmitter()
	signing := &recoverySigningService{}
	w := newFailoverWorker(t, r, primary, members, submitter, signing)
	pending := seedPendingWithdrawSignedTx(t, base, job.JobID, "old-complete")
	if _, e := w.ProcessWindow(context.Background(), job.Chain, job.Asset); e != nil {
		t.Fatal(e)
	}
	if w.cachedWithdrawSignedTx(job.JobID) == nil || r.scans != 1 {
		t.Fatalf("restart recovery scans=%d", r.scans)
	}
	for i := 0; i < 10; i++ {
		if _, e := w.ProcessWindow(context.Background(), job.Chain, job.Asset); e != nil {
			t.Fatal(e)
		}
	}
	if r.scans != 1 {
		t.Fatalf("stable follower rescanned pool %d times", r.scans)
	}
	delete(base.data, keys.KeyPendingAnyTx(pending.Base.TxId))
	if _, e := w.ProcessWindow(context.Background(), job.Chain, job.Asset); e != nil {
		t.Fatal(e)
	}
	select {
	case tx := <-submitter.signedCh:
		if tx.Base.TxId != pending.Base.TxId {
			t.Fatal("eviction rebuilt package")
		}
	case <-time.After(time.Second):
		t.Fatal("old non-leader did not relay complete package")
	}
	starts, _ := signing.snapshot()
	if starts != 0 || r.scans != 1 {
		t.Fatalf("re-signed/rescanned: starts=%d scans=%d", starts, r.scans)
	}
}

func TestWithdrawPendingRecoveryFailedSnapshotLateArrivalAndCandidates(t *testing.T) {
	base, job, _, _ := failoverWorkerFixture(t, failoverHeight(110))
	r := &pendingRecoveryReader{testStateReader: base, scanError: true}
	w := &WithdrawWorker{stateReader: r}
	contexts := map[string]withdrawCoordination{job.JobID: {enabled: true, claimed: true, claimKnown: true}}
	if _, e := w.recoverStartupPendingWithdraws([]*planning.Job{job}, contexts); e == nil || w.pendingIndexReady {
		t.Fatal("failed snapshot cached success")
	}
	r.scanError = false
	if fresh, e := w.recoverStartupPendingWithdraws([]*planning.Job{job}, contexts); e != nil || !fresh {
		t.Fatalf("retry: fresh=%v err=%v", fresh, e)
	}
	bad := seedPendingWithdrawSignedTx(t, base, job.JobID, "a-wrong-scope")
	bad.Chain = "btc"
	base.data[keys.KeyPendingAnyTx(bad.Base.TxId)] = mustMarshalRecoveryProto(t, &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawSignedTx{FrostWithdrawSignedTx: bad}})
	base.data[keys.KeyPendingAnyTx("b-corrupt")] = []byte{0xff}
	good := seedPendingWithdrawSignedTx(t, base, job.JobID, "z-valid")
	if e := w.preparePendingWithdrawSignedTxs([]*planning.Job{job}, contexts); e != nil {
		t.Fatal(e)
	}
	if tx := w.cachedWithdrawSignedTx(job.JobID); tx == nil || tx.Base.TxId != good.Base.TxId {
		t.Fatal("late/correct candidate hidden by earlier invalid entry")
	}
	if r.scans != 3 {
		t.Fatalf("scan count %d", r.scans)
	}
}

func TestWithdrawPendingRecoveryIdleNonCoordinatorDoesNotRescan(t *testing.T) {
	base, job, _, members := failoverWorkerFixture(t, failoverHeight(110))
	r := &pendingRecoveryReader{testStateReader: base}
	w := newFailoverWorker(t, r, "not-a-coordinator", members, newRecoveryTxSubmitter(), &recoverySigningService{})
	for i := 0; i < 20; i++ {
		jobs, err := w.ProcessWindow(context.Background(), job.Chain, job.Asset)
		if err != nil || len(jobs) != 0 {
			t.Fatalf("non-coordinator started work: %v %v", jobs, err)
		}
	}
	if r.scans != 1 {
		t.Fatalf("idle node rescanned %d times", r.scans)
	}
}

func TestWithdrawPendingRecoveryStaleIndexDoesNotHideLateReplacement(t *testing.T) {
	base, job, _, _ := failoverWorkerFixture(t, failoverHeight(110))
	r := &pendingRecoveryReader{testStateReader: base}
	w := &WithdrawWorker{stateReader: r}
	old := seedPendingWithdrawSignedTx(t, base, job.JobID, "old-pending")
	                                                                           
	if _, err := w.recoverStartupPendingWithdraws(nil, nil); err != nil {
		t.Fatal(err)
	}
	delete(base.data, keys.KeyPendingAnyTx(old.Base.TxId))
	late := seedPendingWithdrawSignedTx(t, base, job.JobID, "late-replacement")
	contexts := map[string]withdrawCoordination{job.JobID: {enabled: true, claimed: true, claimKnown: true}}
	fresh, staleIDs, err := w.recoverStartupPendingWorkset([]*planning.Job{job}, contexts)
	if err != nil || fresh || !staleIDs[job.JobID] {
		t.Fatalf("stale index suppressed recovery: fresh=%v err=%v", fresh, err)
	}
	if err := w.preparePendingWithdrawSignedTxs([]*planning.Job{job}, contexts); err != nil {
		t.Fatal(err)
	}
	w.consumeStartupPendingReferences(staleIDs)
	if got := w.cachedWithdrawSignedTx(job.JobID); got == nil || got.Base.TxId != late.Base.TxId {
		t.Fatal("replacement missing")
	}
	if r.scans != 2 || len(w.pendingIndex) != 0 {
		t.Fatalf("recovery scans=%d index=%d", r.scans, len(w.pendingIndex))
	}
}

func TestWithdrawPendingRecoveryProcessWindowNonCoordinatorStaleIndexReplacement(t *testing.T) {
	for _, stale := range []string{"evicted", "malformed", "fallback_scan_error"} {
		t.Run(stale, func(t *testing.T) {
			base, job, _, members := failoverWorkerFixture(t, failoverHeight(110))
			oldLeader, _ := chain.WithdrawCoordinatorAtRound(job.JobID, job.KeyEpoch, members, 0)
			currentLeader, _ := chain.WithdrawCoordinatorAtRound(job.JobID, job.KeyEpoch, members, 1)
			if oldLeader == currentLeader {
				t.Fatal("fixture requires a non-current coordinator")
			}
			r := &pendingRecoveryReader{testStateReader: base}
			submitter := newRecoveryTxSubmitter()
			signing := &recoverySigningService{}
			w := newFailoverWorker(t, r, oldLeader, members, submitter, signing)
			old := seedPendingWithdrawSignedTx(t, base, job.JobID, "indexed-old-package")
			                                                                     
			                                                                 
			if _, err := w.recoverStartupPendingWithdraws(nil, nil); err != nil {
				t.Fatal(err)
			}
			if stale != "malformed" {
				delete(base.data, keys.KeyPendingAnyTx(old.Base.TxId))
			} else {
				base.data[keys.KeyPendingAnyTx(old.Base.TxId)] = []byte("corrupt pending payload")
			}
			replacement := seedPendingWithdrawSignedTx(t, base, job.JobID, "replacement-package")
			wantScans := 2
			if stale == "fallback_scan_error" {
				r.scanError = true
				if _, err := w.ProcessWindow(context.Background(), job.Chain, job.Asset); err == nil {
					t.Fatal("expected fallback scan failure")
				}
				if len(w.pendingIndex[job.JobID]) != 1 || w.cachedWithdrawSignedTx(job.JobID) != nil {
					t.Fatal("failed fallback scan lost the stale reference or promoted a partially scanned candidate")
				}
				r.scanError = false
				wantScans++
			}
			if _, err := w.ProcessWindow(context.Background(), job.Chain, job.Asset); err != nil {
				t.Fatal(err)
			}
			if cached := w.cachedWithdrawSignedTx(job.JobID); cached == nil || cached.Base.TxId != replacement.Base.TxId {
				t.Fatal("ProcessWindow discarded non-coordinator before recovering replacement for stale indexed package")
			}
			if r.scans != wantScans {
				t.Fatalf("stale index recovery scans=%d, want %d", r.scans, wantScans)
			}
			delete(base.data, keys.KeyPendingAnyTx(replacement.Base.TxId))
			if _, err := w.ProcessWindow(context.Background(), job.Chain, job.Asset); err != nil {
				t.Fatal(err)
			}
			select {
			case tx := <-submitter.signedCh:
				if tx.Base.TxId != replacement.Base.TxId {
					t.Fatal("non-coordinator rebuilt replacement instead of relaying exact package")
				}
			case <-time.After(time.Second):
				t.Fatal("non-coordinator did not relay recovered replacement")
			}
			claims, _ := submitter.counts()
			starts, _ := signing.snapshot()
			if claims != 0 || starts != 0 || r.scans != wantScans {
				t.Fatalf("replacement relay repeated work: claims=%d starts=%d scans=%d", claims, starts, r.scans)
			}
		})
	}
}

type pendingEvictAfterScanReader struct {
	*pendingRecoveryReader
	pendingKey string
}

func (r *pendingEvictAfterScanReader) Scan(prefix string, fn func(string, []byte) bool) error {
	err := r.pendingRecoveryReader.Scan(prefix, fn)
	if err == nil && prefix == keys.KeyPendingAnyTx("") && r.pendingKey != "" {
		delete(r.data, r.pendingKey)
		r.pendingKey = ""
	}
	return err
}

func TestWithdrawPendingRecoveryFreshSnapshotEvictionStillRelaysExactPackage(t *testing.T) {
	base, job, _, members := failoverWorkerFixture(t, failoverHeight(110))
	oldLeader, _ := chain.WithdrawCoordinatorAtRound(job.JobID, job.KeyEpoch, members, 0)
	pending := seedPendingWithdrawSignedTx(t, base, job.JobID, "evicted-after-scan")
	r := &pendingEvictAfterScanReader{pendingRecoveryReader: &pendingRecoveryReader{testStateReader: base}, pendingKey: keys.KeyPendingAnyTx(pending.Base.TxId)}
	submitter := newRecoveryTxSubmitter()
	signing := &recoverySigningService{}
	w := newFailoverWorker(t, r, oldLeader, members, submitter, signing)
	if _, err := w.ProcessWindow(context.Background(), job.Chain, job.Asset); err != nil {
		t.Fatal(err)
	}
	select {
	case tx := <-submitter.signedCh:
		if tx.Base.TxId != pending.Base.TxId {
			t.Fatal("snapshot eviction rebuilt the complete package")
		}
	case <-time.After(time.Second):
		t.Fatal("fresh scan saw valid package but eviction before hydration prevented relay")
	}
	claims, _ := submitter.counts()
	starts, _ := signing.snapshot()
	if claims != 0 || starts != 0 || r.scans != 1 {
		t.Fatalf("snapshot recovery repeated work: claims=%d starts=%d scans=%d", claims, starts, r.scans)
	}
}

                                                                          
                                                                             
                                                                        
type realPendingRecoveryReader struct {
	store                             *db.Manager
	scans, visited, batches, readKeys int
}

func (r *realPendingRecoveryReader) NetworkChainID() uint64 { return 50120 }
func (r *realPendingRecoveryReader) Get(k string) ([]byte, bool, error) {
	v, e := r.store.Get(k)
	return v, len(v) > 0, e
}
func (r *realPendingRecoveryReader) GetMany(ks []string) (map[string][]byte, error) {
	r.batches++
	r.readKeys += len(ks)
	return r.store.GetKVs(ks)
}
func (r *realPendingRecoveryReader) Scan(prefix string, fn func(string, []byte) bool) error {
	r.scans++
	values, e := r.store.Scan(prefix)
	if e != nil {
		return e
	}
	for k, v := range values {
		r.visited++
		if !fn(k, v) {
			break
		}
	}
	return nil
}

func TestWithdrawPendingRecoveryRealDBCostAndCrossChainIndex(t *testing.T) {
	for _, n := range []int{255, 256, 257} {
		for _, background := range []int{0, 20000} {
			t.Run(fmt.Sprintf("n%d_background%d", n, background), func(t *testing.T) {
				dbm, e := db.NewManager(t.TempDir(), logs.NewNodeLogger("pending-recovery-perf", 0))
				if e != nil {
					t.Fatal(e)
				}
				defer dbm.Close()
				dbm.InitWriteQueue(32768, time.Hour)
				jobs := make([]*planning.Job, n)
				contexts := make(map[string]withdrawCoordination, n)
				seed := newTestStateReader()
				seed.networkChainID = 50120
				for i := 0; i < n; i++ {
					label := fmt.Sprintf("withdraw%d", i)
					var job *planning.Job
					if i%2 == 0 {
						job, _ = pendingBTCFixture(t, seed, label, uint64(i+1))
					} else {
						job, _ = pendingAccountFixture(t, seed, label, uint64(i+1))
					}
					jobs[i] = job
					contexts[job.JobID] = withdrawCoordination{enabled: true, claimed: true, claimKnown: true}
				}
				for key, raw := range seed.data {
					dbm.EnqueueSet(key, string(raw))
				}
				for i := 0; i < background; i++ {
					dbm.EnqueueSet(fmt.Sprintf("unrelated_recovery_background_%08d", i), "background")
				}
				if e := dbm.ForceFlush(); e != nil {
					t.Fatal(e)
				}
				r := &realPendingRecoveryReader{store: dbm}
				w := &WithdrawWorker{stateReader: r}
				for i, name := range []string{"btc", "eth"} {
					window := make([]*planning.Job, 0, n)
					for _, job := range jobs {
						if job.Chain == name {
							window = append(window, job)
						}
					}
					fresh, e := w.recoverStartupPendingWithdraws(window, contexts)
					if e != nil || fresh != (i == 0) {
						t.Fatalf("cross-chain window %d fresh=%v err=%v", i, fresh, e)
					}
					for _, job := range window {
						if w.cachedWithdrawSignedTx(job.JobID) == nil {
							t.Fatal("cross-chain index lost a package")
						}
					}
				}
				if r.scans != 1 || r.visited != n || r.readKeys != n/2+4+2*((n+1)/2) || r.batches != 3 || len(w.pendingIndex) != 0 {
					t.Fatalf("IO scans=%d visited=%d batches=%d keys=%d index=%d", r.scans, r.visited, r.batches, r.readKeys, len(w.pendingIndex))
				}
				for i := 0; i < 10; i++ {
					if _, e := w.recoverStartupPendingWithdraws(jobs, contexts); e != nil {
						t.Fatal(e)
					}
				}
				if r.scans != 1 || r.readKeys != n/2+4+2*((n+1)/2) {
					t.Fatal("stable recovery repeated IO")
				}
				t.Logf("pending=%d background=%d scans=%d visited=%d batches=%d readKeys=%d", n, background, r.scans, r.visited, r.batches, r.readKeys)
			})
		}
	}
}

                                                                                
                                                                                 
func TestWithdrawPendingRecoveryRejectsBadSignaturesBeforeValidCandidate(t *testing.T) {
	for _, name := range []string{"btc", "eth"} {
		t.Run(name, func(t *testing.T) {
			for _, mode := range []string{"operator", "guardian", "network", "scope", "script_or_count"} {
				t.Run(mode, func(t *testing.T) {
					base := newTestStateReader()
					base.networkChainID = 50120
					var job *planning.Job
					var good *pb.FrostWithdrawSignedTx
					if name == "btc" {
						job, good = pendingBTCFixture(t, base, "signature-candidates-"+mode, 1)
					} else {
						job, good = pendingAccountFixture(t, base, "signature-candidates-"+mode, 1)
					}
					bad := proto.Clone(good).(*pb.FrostWithdrawSignedTx)
					network := uint64(50120)
					switch mode {
					case "operator":
						bad.SignedPackageBytes[0] ^= 1
						if name == "btc" {
							bad.InputSigs[0][0] ^= 1
						}
					case "guardian":
						bad.GuardianSigs[0][0] ^= 1
					case "network":
						network = 51025
					case "scope":
						bad.VaultId++
					case "script_or_count":
						if name == "btc" {
							bad.ScriptPubkeys[0][0] ^= 1
						} else {
							bad.GuardianSigs = append(bad.GuardianSigs, append([]byte(nil), bad.GuardianSigs[0]...))
						}
					}
					                                                                            
					                                                                     
					for nonce := 0; nonce < 10000; nonce++ {
						pendingSignOuter(t, bad, network, fmt.Sprintf("bad-%s-%s-%d", name, mode, nonce))
						if bad.Base.TxId < good.Base.TxId {
							break
						}
					}
					if bad.Base.TxId >= good.Base.TxId {
						t.Fatal("failed to order invalid candidate before valid candidate")
					}
					r := &pendingRecoveryReader{testStateReader: base}
					w := &WithdrawWorker{stateReader: r}
					if err := w.recoverValidPendingWithdrawCandidates([]*planning.Job{job}, map[string][]*pb.FrostWithdrawSignedTx{job.JobID: {bad}}); err != nil {
						t.Fatal(err)
					}
					if w.cachedWithdrawSignedTx(job.JobID) != nil {
						t.Fatal("invalid package admitted despite bad inner signature or domain")
					}
					r.batches, r.readKeys = 0, 0
					pendingStorePackage(t, base, bad)
					contexts := map[string]withdrawCoordination{job.JobID: {enabled: true, claimed: true, claimKnown: true}}
					if _, err := w.recoverStartupPendingWithdraws([]*planning.Job{job}, contexts); err != nil {
						t.Fatal(err)
					}
					if got := w.cachedWithdrawSignedTx(job.JobID); got == nil || got.Base.TxId != good.Base.TxId {
						t.Fatal("earlier invalid package hid valid package")
					}
					wantKeys := 2
					if name == "btc" {
						wantKeys = 4
					}
					if r.scans != 1 || r.batches != 1 || r.readKeys != wantKeys {
						t.Fatalf("candidate count amplified context IO: scans=%d batches=%d keys=%d, want 1/1/%d", r.scans, r.batches, r.readKeys, wantKeys)
					}
				})
			}
		})
	}
}

func TestWithdrawPendingRecoveryContextUnavailableRetainsCandidates(t *testing.T) {
	for _, name := range []string{"btc", "eth"} {
		t.Run(name, func(t *testing.T) {
			base := newTestStateReader()
			base.networkChainID = 50120
			var job *planning.Job
			var good *pb.FrostWithdrawSignedTx
			if name == "btc" {
				job, good = pendingBTCFixture(t, base, "context-retry", 1)
			} else {
				job, good = pendingAccountFixture(t, base, "context-retry", 1)
			}
			r := &pendingRecoveryReader{testStateReader: base}
			w := &WithdrawWorker{stateReader: r}
			if _, err := w.recoverStartupPendingWithdraws(nil, nil); err != nil {
				t.Fatal(err)
			}
			key := keys.KeyFrostVaultConfig(name, 0)
			saved := base.data[key]
			delete(base.data, key)
			contexts := map[string]withdrawCoordination{job.JobID: {enabled: true, claimed: true, claimKnown: true}}
			if _, err := w.recoverStartupPendingWithdraws([]*planning.Job{job}, contexts); err == nil {
				t.Fatal("missing trusted context accepted")
			}
			if w.cachedWithdrawSignedTx(job.JobID) != nil || len(w.pendingIndex[job.JobID]) != 1 {
				t.Fatal("temporary context failure discarded retryable candidate")
			}
			base.data[key] = saved
			if _, err := w.recoverStartupPendingWithdraws([]*planning.Job{job}, contexts); err != nil {
				t.Fatal(err)
			}
			if got := w.cachedWithdrawSignedTx(job.JobID); got == nil || got.Base.TxId != good.Base.TxId {
				t.Fatal("restored context did not recover original candidate")
			}
			if r.scans != 1 || len(w.pendingIndex) != 0 {
				t.Fatalf("retry rescanned or retained consumed index: scans=%d index=%d", r.scans, len(w.pendingIndex))
			}
		})
	}
}

func TestWithdrawPendingRecoveryPartialFailedScanDoesNotPublishIndex(t *testing.T) {
	base := newTestStateReader()
	base.networkChainID = 50120
	job, good := pendingAccountFixture(t, base, "partial-scan", 1)
	r := &pendingRecoveryReader{testStateReader: base, scanError: true}
	w := &WithdrawWorker{stateReader: r}
	contexts := map[string]withdrawCoordination{job.JobID: {enabled: true, claimed: true, claimKnown: true}}
	if _, err := w.recoverStartupPendingWithdraws([]*planning.Job{job}, contexts); err == nil {
		t.Fatal("expected injected scan error after callback consumed candidate")
	}
	if w.pendingIndexReady || len(w.pendingIndex) != 0 || w.cachedWithdrawSignedTx(job.JobID) != nil {
		t.Fatal("failed scan published partial candidate index or package")
	}
	r.scanError = false
	if fresh, err := w.recoverStartupPendingWithdraws([]*planning.Job{job}, contexts); err != nil || !fresh {
		t.Fatalf("retry fresh=%v err=%v", fresh, err)
	}
	if got := w.cachedWithdrawSignedTx(job.JobID); got == nil || got.Base.TxId != good.Base.TxId {
		t.Fatal("retry lost previously scanned package")
	}
	if r.scans != 2 {
		t.Fatalf("scan retries=%d, want 2", r.scans)
	}
}
