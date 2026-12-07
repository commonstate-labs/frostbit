package workers

import (
	"context"
	"math/big"
	"testing"
	"time"

	"dex/frost/chain"
	"dex/frost/chain/evm"
	"dex/frost/core/curve"
	frostcore "dex/frost/core/frost"
	"dex/frost/runtime/planning"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/proto"
)

func testWorkerSecpXOnly(scalar int64) []byte {
	grp := curve.NewSecp256k1Group()
	out := make([]byte, 32)
	grp.ScalarBaseMult(big.NewInt(scalar)).X.FillBytes(out)
	return out
}

func testWorkerSecpCompressed(scalar int64) []byte {
	grp := curve.NewSecp256k1Group()
	return grp.SerializePoint(grp.ScalarBaseMult(big.NewInt(scalar)))
}

func TestWithdrawWorkerGetSignAlgoResolvesV3AndV4Specs(t *testing.T) {
	v3Guard := workerAccountGuardianKey()
	v4Guard := testWorkerSecpXOnly(29)
	cfg := &pb.FrostVaultConfig{
		Chain: "eth", VaultCount: 2, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
		AuthorityProtocol: protocol.AuthorityProtocolV3, GuardianPubkey: v3Guard,
		VaultRefs: []string{"0x00000000000000000000000000000000000000a0", "0x00000000000000000000000000000000000000b1"},
		VaultSpecs: []*pb.FrostVaultSpec{
			{VaultId: 0, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, AuthorityProtocol: 3, GuardianPubkey: v3Guard, VaultRef: "0x00000000000000000000000000000000000000a0"},
			{VaultId: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, AuthorityProtocol: 4, GuardianPubkey: v4Guard, VaultRef: "0x00000000000000000000000000000000000000b1"},
		},
	}
	r := newTestStateReader()
	r.data[keys.KeyFrostVaultConfig("eth", 0)] = mustMarshalRecoveryProto(t, cfg)
	w := &WithdrawWorker{stateReader: r}

	algo0, err := w.getSignAlgo("eth", 0)
	if err != nil || algo0 != pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128 {
		t.Fatalf("vault 0 algo=%v err=%v want BN128", algo0, err)
	}
	algo1, err := w.getSignAlgo("eth", 1)
	if err != nil || algo1 != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM {
		t.Fatalf("vault 1 algo=%v err=%v want SECP256K1_EVM", algo1, err)
	}
}

func TestWithdrawWorkerPendingRecoveryVerifiesV4DualSignatures(t *testing.T) {
	r := newTestStateReader()
	r.networkChainID = 51025
	v3Guard := workerAccountGuardianKey()
	v4GuardPriv := big.NewInt(29)
	v4GuardPub := testWorkerSecpXOnly(29)
	v4OpPriv := big.NewInt(11)
	v4OpPub33 := testWorkerSecpCompressed(11)
	v1Ref := "0x00000000000000000000000000000000000000b1"

	cfg := &pb.FrostVaultConfig{
		Chain: "eth", VaultCount: 2, EvmChainId: 1, DepositDexChainId: 51025,
		SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, AuthorityProtocol: 3, GuardianPubkey: v3Guard,
		VaultRefs: []string{"0x00000000000000000000000000000000000000a0", v1Ref},
		VaultSpecs: []*pb.FrostVaultSpec{
			{VaultId: 0, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, AuthorityProtocol: 3, GuardianPubkey: v3Guard, VaultRef: "0x00000000000000000000000000000000000000a0"},
			{VaultId: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, AuthorityProtocol: 4, GuardianPubkey: v4GuardPub, VaultRef: v1Ref},
		},
	}
	res, err := evm.NewEVMAdapterWithAlgo("eth", 1, pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM).BuildWithdrawTemplate(chain.WithdrawTemplateParams{
		AuthorityProtocol: 4, DexChainID: 51025, GuardianPubkey: v4GuardPub, Chain: "eth",
		VaultID: 1, KeyEpoch: 1, BatchSeq: "1", WithdrawIDs: []string{"wd-v4"}, Nonce: 1,
		ContractAddr: v1Ref, Outputs: []chain.WithdrawOutput{{WithdrawID: "wd-v4", To: "0x00000000000000000000000000000000000000bb", Amount: "10000"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	jobID := chain.ComputeWithdrawJobID("eth", "", 1, 1, res.TemplateHash, 1)
	job := &planning.Job{
		JobID: jobID, Chain: "eth", VaultID: 1, KeyEpoch: 1, FirstSeq: 1, BatchSeq: "1",
		WithdrawIDs: []string{"wd-v4"}, TemplateHash: res.TemplateHash, TemplateData: res.TemplateData,
	}
	opSig, err := frostcore.SignSecp256k1EVM(v4OpPriv, res.SigHashes[0])
	if err != nil {
		t.Fatal(err)
	}
	guardSig, err := frostcore.SignSecp256k1EVM(v4GuardPriv, res.SigHashes[0])
	if err != nil {
		t.Fatal(err)
	}
	tx := &pb.FrostWithdrawSignedTx{
		JobId: jobID, Chain: "eth", VaultId: 1, KeyEpoch: 1, BatchSeq: "1",
		WithdrawIds: []string{"wd-v4"}, TemplateHash: res.TemplateHash, TemplateData: res.TemplateData,
		SignedPackageBytes: opSig, GuardianSigs: [][]byte{guardSig},
	}
	pendingSignOuter(t, tx, 51025, "v4-pending")

	r.data[keys.KeyFrostVaultConfig("eth", 0)] = mustMarshalRecoveryProto(t, cfg)
	r.data[keys.KeyFrostVaultState("eth", 1)] = mustMarshalRecoveryProto(t, &pb.FrostVaultState{
		Chain: "eth", VaultId: 1, KeyEpoch: 1, Status: "ACTIVE",
		SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, GroupPubkey: v4OpPub33,
	})

	w := &WithdrawWorker{stateReader: r, signedTxByJob: make(map[string]*pb.FrostWithdrawSignedTx)}
	if err := w.recoverValidPendingWithdrawCandidates([]*planning.Job{job}, map[string][]*pb.FrostWithdrawSignedTx{jobID: {tx}}); err != nil {
		t.Fatalf("recoverValidPendingWithdrawCandidates V4 failed: %v", err)
	}
	if w.cachedWithdrawSignedTx(jobID) == nil {
		t.Fatal("expected valid V4 pending signed tx to be recovered into cache")
	}

	                                                
	badTx := proto.Clone(tx).(*pb.FrostWithdrawSignedTx)
	badTx.SignedPackageBytes = append([]byte(nil), opSig...)
	badTx.SignedPackageBytes[63] ^= 0xff
	pendingSignOuter(t, badTx, 51025, "v4-pending-bad")
	wBad := &WithdrawWorker{stateReader: r, signedTxByJob: make(map[string]*pb.FrostWithdrawSignedTx)}
	if err := wBad.recoverValidPendingWithdrawCandidates([]*planning.Job{job}, map[string][]*pb.FrostWithdrawSignedTx{jobID: {badTx}}); err != nil {
		t.Fatalf("unexpected error for invalid candidate: %v", err)
	}
	if wBad.cachedWithdrawSignedTx(jobID) != nil {
		t.Fatal("tampered V4 signature must not be promoted to cache")
	}
}

func TestTransitionWorkerSkipsDrainingOutAndRetiredVaultsAndSignsV4Handover(t *testing.T) {
	                                                                                   
	for _, status := range []string{"DRAINING_OUT", "RETIRED"} {
		t.Run("skip-"+status, func(t *testing.T) {
			r := newTestStateReader()
			tr := &pb.VaultTransitionState{
				Chain: "eth", VaultId: 0, EpochId: 2, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
				DkgStatus: "COMMITTING", DkgSessionId: "eth_0_2_1",
				NewCommitteeMembers: []string{"m1", "m2", "m3", "m4"},
				DkgN:                4, DkgThresholdT: 3,
			}
			tKey := keys.KeyFrostVaultTransition("eth", 0, 2)
			r.data[tKey] = mustMarshalRecoveryProto(t, tr)
			r.data[keys.KeyFrostVaultTransitionActive("eth", 0, 2)] = []byte(tKey)
			r.data[keys.KeyFrostVaultState("eth", 0)] = mustMarshalRecoveryProto(t, &pb.FrostVaultState{
				Chain: "eth", VaultId: 0, KeyEpoch: 1, Status: status,
				SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
			})
			w := NewTransitionWorker(r, nil, nil, nil, nil, nil, nil, nil, nil, nil, "m1", logs.NewNodeLogger("test-tr", 0))
			if err := w.StartPendingSessions(context.Background()); err != nil {
				t.Fatalf("StartPendingSessions(%s): %v", status, err)
			}
			if w.GetSession("eth_0_2_1") != nil {
				t.Fatalf("transition worker must skip %s vault", status)
			}
		})
	}

	                                                                                          
	t.Run("v4-handover-128B", func(t *testing.T) {
		r := newTestStateReader()
		v3Guard := workerAccountGuardianKey()
		v4GuardPriv := big.NewInt(29)
		v4GuardPub := testWorkerSecpXOnly(29)
		oldOpPriv := big.NewInt(3)
		oldPub := testWorkerSecpCompressed(3)
		newPub := testWorkerSecpCompressed(7)
		v1Ref := "0x00000000000000000000000000000000000000b1"
		cfg := &pb.FrostVaultConfig{
			Chain: "eth", VaultCount: 2, EvmChainId: 1, DepositDexChainId: 51025,
			SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, AuthorityProtocol: 3, GuardianPubkey: v3Guard,
			VaultRefs: []string{"0x00000000000000000000000000000000000000a0", v1Ref},
			VaultSpecs: []*pb.FrostVaultSpec{
				{VaultId: 0, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, AuthorityProtocol: 3, GuardianPubkey: v3Guard, VaultRef: "0x00000000000000000000000000000000000000a0"},
				{VaultId: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, AuthorityProtocol: 4, GuardianPubkey: v4GuardPub, VaultRef: v1Ref},
			},
		}
		mig := &pb.FrostVaultMigrationState{
			MigrationId:        chain.MigrationID("eth", 1, 2),
			Chain:              "eth",
			VaultId:            1,
			OldEpoch:           1,
			NewEpoch:           2,
			OldGroupPubkey:     oldPub,
			NewGroupPubkey:     newPub,
			Status:             "INTENT_FINALIZED",
			AuthorityProtocol:  protocol.AuthorityProtocolV4,
			FrozenNextBatchSeq: "5",
		}
		canonical, _, err := evm.CanonicalMigrationTemplate(cfg, mig)
		if err != nil {
			t.Fatal(err)
		}
		mig.TemplateHash = canonical.TemplateHash
		mig.TemplateData = canonical.TemplateData
		mig.IntentHash = canonical.SigHashes[0]

		opSig, _ := frostcore.SignSecp256k1EVM(oldOpPriv, mig.IntentHash)
		guardSig, _ := frostcore.SignSecp256k1EVM(v4GuardPriv, mig.IntentHash)

		tr := &pb.VaultTransitionState{
			Chain: "eth", VaultId: 1, EpochId: 2, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
			DkgStatus: "KEY_READY", Lifecycle: "DRAINING", MigrationStatus: "INTENT_FINALIZED",
			MigrationJobId: mig.MigrationId, MigrationTemplateHash: mig.TemplateHash, MigrationIntentHash: mig.IntentHash,
			OldGroupPubkey: oldPub, NewGroupPubkey: newPub,
			OldCommitteeMembers: []string{"m1", "m2", "m3", "m4"},
			NewCommitteeMembers: []string{"m2", "m3", "m4", "m5"},
		}
		r.data[keys.KeyFrostVaultConfig("eth", 0)] = mustMarshalRecoveryProto(t, cfg)
		r.data[keys.KeyFrostVaultState("eth", 1)] = mustMarshalRecoveryProto(t, &pb.FrostVaultState{
			Chain: "eth", VaultId: 1, KeyEpoch: 1, Status: "ACTIVE",
			SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, GroupPubkey: oldPub,
			CommitteeMembers: tr.OldCommitteeMembers, CommitteeThreshold: 3,
		})
		r.data[keys.KeyFrostVaultTransition("eth", 1, 2)] = mustMarshalRecoveryProto(t, tr)
		r.data[keys.KeyFrostVaultMigration("eth", 1, 2)] = mustMarshalRecoveryProto(t, mig)
		r.data[keys.KeyLatestHeight()] = []byte("20")

		submitter := &v4TestTransitionSubmitter{}
		signingSvc := &v4MigrationMockSigningService{
			pkg: &SignedPackage{
				Signatures:         [][]byte{opSig},
				GuardianSignatures: [][]byte{guardSig},
			},
		}
		committee := []SignerInfo{{ID: "m1", Index: 1}, {ID: "m2", Index: 2}, {ID: "m3", Index: 3}, {ID: "m4", Index: 4}}
		vp := &v4MigrationMockVaultProvider{committee: committee, threshold: 3}
		coordAddr, _ := chain.WithdrawCoordinator(mig.MigrationId+"_r0", 1, tr.OldCommitteeMembers)
		w := NewTransitionWorker(r, submitter, nil, nil, vp, nil, nil, signingSvc, nil, testLocalIdentity(t, "0101010101010101010101010101010101010101010101010101010101010101"), coordAddr, logs.NewNodeLogger("test-tr-v4", 0))
		if err := w.PlanMigrationJobs(context.Background(), "eth", 1, 2); err != nil {
			t.Fatalf("PlanMigrationJobs V4 failed: %v", err)
		}
		if len(submitter.txs) != 1 {
			t.Fatalf("expected 1 submitted transition signed tx, got %d", len(submitter.txs))
		}
		gotTx := submitter.txs[0]
		if len(gotTx.Signature) != 64 || len(gotTx.GuardianSigs) != 1 || len(gotTx.GuardianSigs[0]) != 64 {
			t.Fatalf("expected 64B op + 64B guardian = 128B V4 handover proof, got op=%d guard=%v", len(gotTx.Signature), len(gotTx.GuardianSigs))
		}
	})
}

type v4TestTransitionSubmitter struct {
	testTxSubmitter
	txs []*pb.FrostVaultTransitionSignedTx
}

func (s *v4TestTransitionSubmitter) SubmitTransitionSignedTx(_ context.Context, tx *pb.FrostVaultTransitionSignedTx) error {
	s.txs = append(s.txs, tx)
	return nil
}

type v4MigrationMockVaultProvider struct {
	committee []SignerInfo
	threshold int
}

func (p *v4MigrationMockVaultProvider) VaultCommittee(string, uint32, uint64) ([]SignerInfo, error) {
	return p.committee, nil
}
func (p *v4MigrationMockVaultProvider) VaultCurrentEpoch(string, uint32) uint64 { return 1 }
func (p *v4MigrationMockVaultProvider) VaultGroupPubkey(string, uint32, uint64) ([]byte, error) {
	return nil, nil
}
func (p *v4MigrationMockVaultProvider) CalculateThreshold(string, uint32) (int, error) {
	return p.threshold, nil
}

type v4MigrationMockSigningService struct {
	pkg *SignedPackage
}

func (m *v4MigrationMockSigningService) StartSigningSession(_ context.Context, p *SigningSessionParams) (string, error) {
	return p.JobID, nil
}
func (m *v4MigrationMockSigningService) GetSessionStatus(id string) (*SessionStatus, error) {
	return &SessionStatus{SessionID: id, State: "COMPLETE"}, nil
}
func (m *v4MigrationMockSigningService) CancelSession(string) error { return nil }
func (m *v4MigrationMockSigningService) WaitForCompletion(context.Context, string, time.Duration) (*SignedPackage, error) {
	return m.pkg, nil
}
