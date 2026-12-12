package protocol

import (
	"sync"
	"testing"

	"dex/pb"
)

func TestBLS12381DefaultUnconfiguredChains(t *testing.T) {
	for _, chainID := range []uint64{Local20ChainID, 99999} {
		if got := BLS12381PhaseAStartHeight(chainID); got != 0 {
			t.Fatalf("chain %d phaseA=%d, want 0", chainID, got)
		}
		if got := BLS12381ActivationHeight(chainID); got != 0 {
			t.Fatalf("chain %d cutover=%d, want 0", chainID, got)
		}
		if BLS12381PhaseAActive(chainID, 1) || BLS12381BlockCryptoActive(chainID, 1) {
			t.Fatalf("chain %d should be inactive by default", chainID)
		}
		if got := CertExpectedCommitteeVersion(chainID, 1000); got != 3 {
			t.Fatalf("chain %d cert version=%d, want 3", chainID, got)
		}
		if got := CertSignerSignAlgo(chainID, 1000); got != pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2 {
			t.Fatalf("chain %d signer algo=%v, want BN256", chainID, got)
		}
		if got := CertNextSetSignAlgo(chainID, 1000); got != pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2 {
			t.Fatalf("chain %d next set algo=%v, want BN256", chainID, got)
		}
		if got := CertGenesisSignAlgo(chainID); got != pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2 {
			t.Fatalf("chain %d genesis algo=%v, want BN256", chainID, got)
		}
		if err := ValidateBLS12381Schedule(chainID, 1000); err != nil {
			t.Fatalf("unconfigured chain %d should validate: %v", chainID, err)
		}
	}
}

func TestProduction51025BLS12381Schedule(t *testing.T) {
	const cid = ProductionChainID
	const phaseA, cutover = ProductionBLS12381PhaseAStartHeight, ProductionBLS12381ActivationHeight
	if phaseA != 103680 || cutover != 120000 {
		t.Fatalf("unexpected 51025 constants: phaseA=%d cutover=%d", phaseA, cutover)
	}
	if phaseA != ProductionActivationChurnV2ActivationHeight {
		t.Fatalf("51025 phaseA=%d does not align with epoch6=%d", phaseA, ProductionActivationChurnV2ActivationHeight)
	}
	if BLS12381PhaseAStartHeight(cid) != phaseA || BLS12381ActivationHeight(cid) != cutover {
		t.Fatalf("51025 schedule=(%d,%d), want (%d,%d)", BLS12381PhaseAStartHeight(cid), BLS12381ActivationHeight(cid), phaseA, cutover)
	}
	if err := ValidateBLS12381Schedule(cid, 100); err != nil {
		t.Fatalf("51025 schedule failed validation: %v", err)
	}
	if CertGenesisSignAlgo(cid) != pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2 {
		t.Fatal("51025 genesis algo must stay BN256")
	}
	const bn, bls = pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2, pb.SignAlgo_SIGN_ALGO_BLS12381_G2
	checks := []struct {
		h             uint64
		phaseA, block bool
		ver           uint32
		signer, next  pb.SignAlgo
	}{
		{0, false, false, 3, bn, bn},
		{1, false, false, 3, bn, bn},
		{phaseA - 1, false, false, 3, bn, bn},
		{phaseA, true, false, 3, bn, bn},
		{cutover - 1, true, false, 3, bn, bn},
		{cutover, true, false, 4, bn, bls},
		{cutover + 1, true, true, 4, bls, bls},
		{cutover + 100, true, true, 4, bls, bls},
	}
	for _, c := range checks {
		if BLS12381PhaseAActive(cid, c.h) != c.phaseA || BLS12381BlockCryptoActive(cid, c.h) != c.block ||
			CertExpectedCommitteeVersion(cid, c.h) != c.ver || CertSignerSignAlgo(cid, c.h) != c.signer || CertNextSetSignAlgo(cid, c.h) != c.next {
			t.Fatalf("height %d mismatch: phaseA=%v block=%v ver=%d signer=%v next=%v",
				c.h, BLS12381PhaseAActive(cid, c.h), BLS12381BlockCryptoActive(cid, c.h),
				CertExpectedCommitteeVersion(cid, c.h), CertSignerSignAlgo(cid, c.h), CertNextSetSignAlgo(cid, c.h))
		}
	}
	if got := BLS12381CutoverReceiptValue(cid); got != "chain=51025;height=120000;algo=bls12381_g2;cert_version=4" {
		t.Fatalf("unexpected 51025 receipt: %q", got)
	}
}

func TestBLS12381GenesisNativeSchedule(t *testing.T) {
	const chainID = uint64(61001)
	defer SetBLS12381ScheduleForTest(chainID, 1, 1)()

	if err := ValidateBLS12381Schedule(chainID, 1); err != nil {
		t.Fatalf("genesis native schedule with I=1 rejected: %v", err)
	}
	if err := ValidateBLS12381Schedule(chainID, 1000); err != nil {
		t.Fatalf("genesis native schedule with I=1000 rejected: %v", err)
	}
	if CertGenesisSignAlgo(chainID) != pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
		t.Fatal("genesis native chain must use BLS12-381 genesis algo")
	}
	                                            
	if BLS12381PhaseAActive(chainID, 0) || BLS12381BlockCryptoActive(chainID, 0) {
		t.Fatal("height 0 must not activate block crypto or phaseA")
	}
	if CertExpectedCommitteeVersion(chainID, 0) != 3 {
		t.Fatal("height 0 committee version must remain 3")
	}
	                                                                                                                      
	if !BLS12381PhaseAActive(chainID, 1) || !BLS12381BlockCryptoActive(chainID, 1) {
		t.Fatal("height 1 must activate phaseA and block crypto when H_cut==1")
	}
	if got := CertExpectedCommitteeVersion(chainID, 1); got != 4 {
		t.Fatalf("height 1 committee version=%d, want 4", got)
	}
	if got := CertSignerSignAlgo(chainID, 1); got != pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
		t.Fatalf("H_cut==1 height=1 signer algo=%v, want BLS12381_G2", got)
	}
	if got := CertNextSetSignAlgo(chainID, 1); got != pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
		t.Fatalf("H_cut==1 height=1 next set algo=%v, want BLS12381_G2", got)
	}
	if got := BLS12381CutoverReceiptValue(chainID); got != "chain=61001;height=1;algo=bls12381_g2;cert_version=4" {
		t.Fatalf("unexpected receipt value: %q", got)
	}
}

func TestBLS12381InPlaceCutoverSchedule(t *testing.T) {
	const chainID = uint64(61002)
	const phaseA = uint64(500)
	const cutover = uint64(1000)
	defer SetBLS12381ScheduleForTest(chainID, phaseA, cutover)()

	if err := ValidateBLS12381Schedule(chainID, 500); err != nil {
		t.Fatalf("valid aligned cutover rejected: %v", err)
	}
	if CertGenesisSignAlgo(chainID) != pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2 {
		t.Fatal("in-place upgrade must keep BN256 genesis algo")
	}

	              
	if BLS12381PhaseAActive(chainID, phaseA-1) {
		t.Fatal("phaseA must not activate before phaseAStartHeight")
	}
	                 
	if !BLS12381PhaseAActive(chainID, phaseA) || BLS12381BlockCryptoActive(chainID, phaseA) {
		t.Fatal("phaseA height must enable Phase A but keep BN256 block crypto")
	}
	if CertExpectedCommitteeVersion(chainID, cutover-1) != 3 {
		t.Fatal("pre-cutover cert version must be 3")
	}
	if CertNextSetSignAlgo(chainID, cutover-1) != pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2 {
		t.Fatal("pre-cutover next set must be BN256")
	}

	                                                                                                                                        
	if BLS12381BlockCryptoActive(chainID, cutover) {
		t.Fatal("cutover bridge height H_cut itself must still use BN256 block crypto")
	}
	if got := CertExpectedCommitteeVersion(chainID, cutover); got != 4 {
		t.Fatalf("bridge height committee version=%d, want 4", got)
	}
	if got := CertSignerSignAlgo(chainID, cutover); got != pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2 {
		t.Fatalf("bridge height signer algo=%v, want BN256", got)
	}
	if got := CertNextSetSignAlgo(chainID, cutover); got != pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
		t.Fatalf("bridge height next set algo=%v, want BLS12381_G2", got)
	}

	                                                  
	if !BLS12381BlockCryptoActive(chainID, cutover+1) {
		t.Fatal("H_cut+1 must activate BLS12-381 block crypto")
	}
	if got := CertSignerSignAlgo(chainID, cutover+1); got != pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
		t.Fatalf("post-cutover signer algo=%v, want BLS12381_G2", got)
	}
	if got := CertNextSetSignAlgo(chainID, cutover+1); got != pb.SignAlgo_SIGN_ALGO_BLS12381_G2 {
		t.Fatalf("post-cutover next set algo=%v, want BLS12381_G2", got)
	}
	if got := BLS12381CutoverReceiptValue(chainID); got != "chain=61002;height=1000;algo=bls12381_g2;cert_version=4" {
		t.Fatalf("unexpected receipt value: %q", got)
	}
}

func TestValidateBLS12381ScheduleRejectsInvalidBoundaries(t *testing.T) {
	cases := []struct {
		name     string
		phaseA   uint64
		cutover  uint64
		interval uint64
		wantErr  bool
	}{
		{"disabled", 0, 0, 1000, false},
		{"only_phaseA", 10, 0, 1000, true},
		{"only_cutover", 0, 1000, 1000, true},
		{"genesis_native_ok", 1, 1, 1000, false},
		{"genesis_cutover_bad_phaseA", 2, 1, 1000, true},
		{"phaseA_is_1_for_later_cutover", 1, 1000, 1000, true},
		{"phaseA_equals_cutover", 1000, 1000, 1000, true},
		{"phaseA_after_cutover", 1001, 1000, 1000, true},
		{"zero_checkpoint_interval", 500, 1000, 0, true},
		{"unaligned_checkpoint_interval", 500, 1000, 300, true},
		{"valid_aligned", 2, 1000, 1000, false},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chainID := uint64(62000 + i)
			defer SetBLS12381ScheduleForTest(chainID, tc.phaseA, tc.cutover)()
			err := ValidateBLS12381Schedule(chainID, tc.interval)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for phaseA=%d cutover=%d interval=%d", tc.phaseA, tc.cutover, tc.interval)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestSetBLS12381ScheduleForTestConcurrentSafe(t *testing.T) {
	const chainID = uint64(63001)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id uint64) {
			defer wg.Done()
			restore := SetBLS12381ScheduleForTest(chainID+id, 10, 100)
			_ = BLS12381BlockCryptoActive(chainID+id, 101)
			_ = ValidateBLS12381Schedule(chainID+id, 100)
			restore()
		}(uint64(i))
	}
	wg.Wait()
	if BLS12381ActivationHeight(chainID) != 0 {
		t.Fatal("schedule was not restored after test cleanup")
	}
}
