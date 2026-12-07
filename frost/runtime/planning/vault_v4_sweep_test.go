package planning

import (
	"bytes"
	"math/big"
	"testing"

	chainpkg "dex/frost/chain"
	"dex/frost/chain/evm"
	"dex/frost/core/curve"
	"dex/keys"
	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/proto"
)

func testV4GuardianPubkey(scalar int64) []byte {
	grp := curve.NewSecp256k1Group()
	pt := grp.ScalarBaseMult(big.NewInt(scalar))
	out := make([]byte, 32)
	pt.X.FillBytes(out)
	return out
}

func seedDualV3V4PlanningFixture(t *testing.T, v0Status string) (*testStateReader, *JobWindowPlanner, []byte, []byte, string, string) {
	t.Helper()
	v3Guard := accountPlanningGuardianKey()
	v4Guard := testV4GuardianPubkey(17)
	v0Ref := "0x00000000000000000000000000000000000000a0"
	v1Ref := "0x00000000000000000000000000000000000000b1"

	cfg := &pb.FrostVaultConfig{
		Chain:             "eth",
		VaultCount:        2,
		SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
		AuthorityProtocol: protocol.AuthorityProtocolV3,
		GuardianPubkey:    v3Guard,
		EvmChainId:        1,
		DepositDexChainId: 51025,
		VaultRefs:         []string{v0Ref, v1Ref},
		VaultSpecs: []*pb.FrostVaultSpec{
			{
				VaultId:           0,
				SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
				AuthorityProtocol: protocol.AuthorityProtocolV3,
				GuardianPubkey:    v3Guard,
				VaultRef:          v0Ref,
				DepositPolicy:     pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED,
			},
			{
				VaultId:           1,
				SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
				AuthorityProtocol: protocol.AuthorityProtocolV4,
				GuardianPubkey:    v4Guard,
				VaultRef:          v1Ref,
				DepositPolicy:     pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN,
			},
		},
	}
	v0State := &pb.FrostVaultState{
		Chain: "eth", VaultId: 0, KeyEpoch: 3, Status: v0Status,
		SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
	}
	v1State := &pb.FrostVaultState{
		Chain: "eth", VaultId: 1, KeyEpoch: 1, Status: "ACTIVE",
		SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
	}

	cfgBytes, _ := proto.Marshal(cfg)
	v0Bytes, _ := proto.Marshal(v0State)
	v1Bytes, _ := proto.Marshal(v1State)
	r := &testStateReader{
		kvs: map[string][]byte{
			keys.KeyLatestHeight():                  []byte("500"),
			keys.KeyFrostVaultConfig("eth", 0):      cfgBytes,
			keys.KeyFrostVaultState("eth", 0):       v0Bytes,
			keys.KeyFrostVaultState("eth", 1):       v1Bytes,
			keys.KeyToken("ETH"):                    accountTemplateToken(t, "ETH", "eth", ""),
			keys.KeyToken("ETH.USDT"):               accountTemplateToken(t, "ETH.USDT", "eth", "0xdAC17F958D2ee523a2206206994597C13D831ec7"),
		},
	}
	factory := chainpkg.NewDefaultAdapterFactory()
	factory.RegisterAdapter(evm.NewETHAdapter())
	return r, NewJobWindowPlanner(r, factory, 4), v3Guard, v4Guard, v0Ref, v1Ref
}

func seedSweepWithdraw(t *testing.T, r *testStateReader, id, asset string, vaultID uint32, seq, height uint64, to, amount string, isSweep bool, targetVault uint32) {
	t.Helper()
	gross, _ := new(big.Int).SetString(amount, 10)
	fee := new(big.Int).Quo(new(big.Int).Add(new(big.Int).Set(gross), big.NewInt(9999)), big.NewInt(10000))
	net := new(big.Int).Sub(new(big.Int).Set(gross), fee)
	st := &pb.FrostWithdrawState{
		WithdrawId:         id,
		Seq:                seq,
		LiveSeq:            seq,
		Chain:              "eth",
		Asset:              asset,
		To:                 to,
		Amount:             amount,
		GrossAmount:        gross.String(),
		FeeAmount:          fee.String(),
		NetAmount:          net.String(),
		FeeVersion:         1,
		RequestHeight:      height,
		Status:             "QUEUED",
		VaultId:            vaultID,
		IsVaultSweep:       isSweep,
		SweepTargetVaultId: targetVault,
	}
	raw, err := proto.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	r.kvs[keys.KeyFrostWithdraw(id)] = raw
	r.kvs[keys.KeyFrostWithdrawLiveIndex("eth", vaultID, seq)] = []byte(id)
}

func TestMixedAccountPlannerSimultaneousV3AndV4(t *testing.T) {
	r, planner, v3Guard, v4Guard, v0Ref, v1Ref := seedDualV3V4PlanningFixture(t, "ACTIVE")

	                                                                                                               
	seedSweepWithdraw(t, r, "w-v3-1", "ETH", 0, 1, 350, "0x1111111111111111111111111111111111111111", "10000", false, 0)
	r.kvs[keys.KeyFrostWithdrawLiveHead("eth", 0)] = []byte("1")
	r.kvs[keys.KeyFrostWithdrawLiveTail("eth", 0)] = []byte("1")
	r.kvs[keys.KeyFrostWithdrawLivePending("eth", 0)] = []byte("1")

	seedSweepWithdraw(t, r, "w-v4-1", "ETH.USDT", 1, 1, 350, "0x2222222222222222222222222222222222222222", "20000", false, 0)
	r.kvs[keys.KeyFrostWithdrawLiveHead("eth", 1)] = []byte("1")
	r.kvs[keys.KeyFrostWithdrawLiveTail("eth", 1)] = []byte("1")
	r.kvs[keys.KeyFrostWithdrawLivePending("eth", 1)] = []byte("1")

	jobs, _, err := planner.PlanJobWindow("eth", "")
	if err != nil {
		t.Fatalf("PlanJobWindow failed: %v", err)
	}
	if len(jobs) != 2 {
		t.Fatalf("expected 2 jobs (v0 V3 + v1 V4), got %d", len(jobs))
	}

	t0, err := evm.FromJSON(jobs[0].TemplateData)
	if err != nil {
		t.Fatal(err)
	}
	if jobs[0].VaultID != 0 || t0.AuthorityProtocol != 3 || !bytes.Equal(t0.GuardianPubkey, v3Guard) || !bytes.Equal(t0.MethodID, computeMethodID(defaultEVMWithdrawMethodSignature)) {
		t.Fatalf("unexpected v0 V3 template: vault=%d proto=%d method=%x", jobs[0].VaultID, t0.AuthorityProtocol, t0.MethodID)
	}
	expectedV0Addr, _ := evm.NormalizeAccountAddress("eth", v0Ref, false)
	if t0.ContractAddr != expectedV0Addr {
		t.Fatalf("v0 contract=%s want=%s", t0.ContractAddr, expectedV0Addr)
	}

	t1, err := evm.FromJSON(jobs[1].TemplateData)
	if err != nil {
		t.Fatal(err)
	}
	if jobs[1].VaultID != 1 || t1.AuthorityProtocol != 4 || !bytes.Equal(t1.GuardianPubkey, v4Guard) || !bytes.Equal(t1.MethodID, evm.WithdrawBatchV4MethodID()) {
		t.Fatalf("unexpected v1 V4 template: vault=%d proto=%d method=%x", jobs[1].VaultID, t1.AuthorityProtocol, t1.MethodID)
	}
	expectedV1Addr, _ := evm.NormalizeAccountAddress("eth", v1Ref, false)
	if t1.ContractAddr != expectedV1Addr {
		t.Fatalf("v1 contract=%s want=%s", t1.ContractAddr, expectedV1Addr)
	}
}

func TestMixedAccountPlannerVaultSweepBypasses100BlockWaitAndNeverMixes(t *testing.T) {
	r, planner, _, _, _, v1Ref := seedDualV3V4PlanningFixture(t, "DRAINING_OUT")
	canonicalV1, _ := evm.NormalizeAccountAddress("eth", v1Ref, false)

	                                                                                                             
	                                                            
	seedSweepWithdraw(t, r, "sweep-1", "ETH", 0, 1, 500, canonicalV1, "50000", true, 1)
	seedSweepWithdraw(t, r, "sweep-2", "ETH.USDT", 0, 2, 500, canonicalV1, "80000", true, 1)
	seedSweepWithdraw(t, r, "normal-3", "ETH", 0, 3, 500, "0x3333333333333333333333333333333333333333", "10000", false, 0)
	r.kvs[keys.KeyFrostWithdrawLiveHead("eth", 0)] = []byte("1")
	r.kvs[keys.KeyFrostWithdrawLiveTail("eth", 0)] = []byte("3")
	r.kvs[keys.KeyFrostWithdrawLivePending("eth", 0)] = []byte("3")

	jobs, _, err := planner.PlanJobWindow("eth", "")
	if err != nil {
		t.Fatalf("PlanJobWindow sweep failed: %v", err)
	}
	if len(jobs) != 1 {
		t.Fatalf("expected 1 sweep job immediately, got %d", len(jobs))
	}
	if len(jobs[0].WithdrawIDs) != 2 || jobs[0].WithdrawIDs[0] != "sweep-1" || jobs[0].WithdrawIDs[1] != "sweep-2" {
		t.Fatalf("expected only sweep items without normal mix, got %v", jobs[0].WithdrawIDs)
	}

	                                                                      
	if _, _, err := BuildAccountTemplateParams(r, "eth", "", 0, 3, []string{"sweep-1", "normal-3"}, nil); err == nil {
		t.Fatal("BuildAccountTemplateParams must reject mixed sweep + normal batch")
	}

	                                                                                                        
	seedSweepWithdraw(t, r, "sweep-bad-to", "ETH", 0, 4, 500, "0x9999999999999999999999999999999999999999", "50000", true, 1)
	if _, _, err := BuildAccountTemplateParams(r, "eth", "", 0, 3, []string{"sweep-bad-to"}, nil); err == nil {
		t.Fatal("BuildAccountTemplateParams must reject sweep with recipient != spec1.VaultRef")
	}

	                                                                   
	r2, planner2, _, _, _, _ := seedDualV3V4PlanningFixture(t, "DRAINING_OUT")
	seedSweepWithdraw(t, r2, "normal-only", "ETH", 0, 1, 100, "0x3333333333333333333333333333333333333333", "10000", false, 0)
	r2.kvs[keys.KeyFrostWithdrawLiveHead("eth", 0)] = []byte("1")
	r2.kvs[keys.KeyFrostWithdrawLiveTail("eth", 0)] = []byte("1")
	r2.kvs[keys.KeyFrostWithdrawLivePending("eth", 0)] = []byte("1")
	jobs2, _, err := planner2.PlanJobWindow("eth", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(jobs2) != 0 {
		t.Fatalf("DRAINING_OUT must not plan normal withdrawals, got %d jobs", len(jobs2))
	}
}
