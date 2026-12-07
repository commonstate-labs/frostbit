package runtime

import (
	"bytes"
	"math/big"
	"testing"

	"dex/frost/chain"
	"dex/frost/chain/evm"
	"dex/frost/core/curve"
	"dex/frost/guardian"
	"dex/frost/runtime/planning"
	"dex/frost/runtime/roast"
	"dex/frost/runtime/types"
	"dex/keys"
	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/proto"
)

func testSecpCompressedPub(scalar int64) []byte {
	grp := curve.NewSecp256k1Group()
	return grp.SerializePoint(grp.ScalarBaseMult(big.NewInt(scalar)))
}

func testSecpXOnlyPub(scalar int64) []byte {
	grp := curve.NewSecp256k1Group()
	out := make([]byte, 32)
	grp.ScalarBaseMult(big.NewInt(scalar)).X.FillBytes(out)
	return out
}

func testDualV3V4Config(v3Guard, v4Guard []byte, v0Ref, v1Ref string) *pb.FrostVaultConfig {
	return &pb.FrostVaultConfig{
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
}

func TestSigningRequestValidatorV4WithdrawAndGuardianIntent(t *testing.T) {
	v3Guard := runtimeAccountGuardianKey()
	v4Guard := testSecpXOnlyPub(23)
	v0Ref := "0x00000000000000000000000000000000000000a0"
	v1Ref := "0x00000000000000000000000000000000000000b1"
	v1GroupPub := testSecpCompressedPub(3)                                         

	reader := &signingValidatorCountingReader{data: make(map[string][]byte)}
	put := func(key string, msg proto.Message) {
		raw, err := proto.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		reader.data[key] = raw
	}
	put(keys.KeyFrostVaultConfig("eth", 0), testDualV3V4Config(v3Guard, v4Guard, v0Ref, v1Ref))
	put(keys.KeyFrostVaultState("eth", 1), &pb.FrostVaultState{
		Chain: "eth", VaultId: 1, KeyEpoch: 1, Status: "ACTIVE",
		SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, GroupPubkey: v1GroupPub,
		CommitteeMembers: []string{"m1", "m2", "m3", "m4"},
	})
	put(keys.KeyToken("ETH"), &pb.Token{Address: "ETH", Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: "eth"})
	put(keys.KeyFrostWithdraw("w-v4-1"), &pb.FrostWithdrawState{
		WithdrawId: "w-v4-1", Seq: 1, LiveSeq: 1, Chain: "eth", Asset: "ETH",
		To: "0x1111111111111111111111111111111111111111", Amount: "10000", GrossAmount: "10000",
		FeeAmount: "1", NetAmount: "9999", FeeVersion: 1, Status: "SIGNING", VaultId: 1, KeyEpoch: 1,
	})

	params, firstSeq, err := planning.BuildAccountTemplateParams(reader, "eth", "", 1, 1, []string{"w-v4-1"}, nil)
	if err != nil {
		t.Fatalf("BuildAccountTemplateParams V4: %v", err)
	}
	canonical, err := evm.NewEVMAdapterWithAlgo("eth", 1, pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM).BuildWithdrawTemplate(params)
	if err != nil {
		t.Fatalf("BuildWithdrawTemplate V4: %v", err)
	}
	jobID := chain.ComputeWithdrawJobID("eth", "", 1, firstSeq, canonical.TemplateHash, 1)
	var w pb.FrostWithdrawState
	_ = proto.Unmarshal(reader.data[keys.KeyFrostWithdraw("w-v4-1")], &w)
	w.JobId = jobID
	put(keys.KeyFrostWithdraw("w-v4-1"), &w)
	put(keys.KeyFrostWithdrawJob(jobID), &pb.FrostWithdrawJobState{
		JobId: jobID, Chain: "eth", VaultId: 1, KeyEpoch: 1, WithdrawIds: []string{"w-v4-1"},
		FirstSeq: firstSeq, LastSeq: firstSeq, BatchSeq: "1",
		TemplateHash: canonical.TemplateHash, TemplateData: canonical.TemplateData, Status: "CLAIMED", ClaimHeight: 10,
	})
	reader.data[keys.KeyLatestHeight()] = []byte("10")
	reader.data[keys.KeyFrostWithdrawActiveVaultJob("eth", 1)] = []byte(jobID)
	reader.data[keys.KeyFrostVaultReservedBalance("eth", "ETH", 1)] = []byte("10000")

	coord, _ := chain.WithdrawCoordinatorAtRound(jobID, 1, []string{"m1", "m2", "m3", "m4"}, 0)
	sessionID, _ := chain.WithdrawSigningSessionID(jobID, 0)
	env := &roast.Envelope{
		SessionID: sessionID, From: types.NodeID(coord), Chain: "eth", VaultID: 1, Epoch: 1,
		SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
	}
	if err := newSigningRequestValidator(reader)(env, canonical.SigHashes); err != nil {
		t.Fatalf("validator rejected valid V4 withdraw intent: %v", err)
	}

	                                                                                      
	intent, err := ResolveCanonicalGuardianIntent(reader, guardian.Request{
		Chain: "eth", VaultID: 1, Epoch: 1, JobID: jobID, TemplateHash: canonical.TemplateHash,
	})
	if err != nil {
		t.Fatalf("ResolveCanonicalGuardianIntent V4 failed: %v", err)
	}
	if pb.SignAlgo(intent.SignAlgo) != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM || !bytes.Equal(intent.PublicKey, v4Guard) {
		t.Fatalf("unexpected V4 guardian intent: algo=%v pub=%x want=%x", intent.SignAlgo, intent.PublicKey, v4Guard)
	}

	                                                       
	badEnv := *env
	badEnv.SignAlgo = pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128
	if err := newSigningRequestValidator(reader)(&badEnv, canonical.SigHashes); err == nil {
		t.Fatal("expected validator to reject wrong sign_algo for V4 vault")
	}
}

func TestSigningRequestValidatorVaultSweepRules(t *testing.T) {
	v3Guard := runtimeAccountGuardianKey()
	v4Guard := testSecpXOnlyPub(23)
	v0Ref := "0x00000000000000000000000000000000000000a0"
	v1Ref := "0x00000000000000000000000000000000000000b1"
	canonicalV1, _ := evm.NormalizeAccountAddress("eth", v1Ref, false)

	buildFixture := func(v0Status string, items []*pb.FrostWithdrawState) (*signingValidatorCountingReader, *roast.Envelope, [][]byte) {
		t.Helper()
		reader := &signingValidatorCountingReader{data: make(map[string][]byte)}
		put := func(key string, msg proto.Message) {
			raw, _ := proto.Marshal(msg)
			reader.data[key] = raw
		}
		put(keys.KeyFrostVaultConfig("eth", 0), testDualV3V4Config(v3Guard, v4Guard, v0Ref, v1Ref))
		put(keys.KeyFrostVaultState("eth", 0), &pb.FrostVaultState{
			Chain: "eth", VaultId: 0, KeyEpoch: 2, Status: v0Status,
			SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, GroupPubkey: bytes.Repeat([]byte{0x44}, 64),
			CommitteeMembers: []string{"m1", "m2", "m3", "m4"},
		})
		put(keys.KeyToken("ETH"), &pb.Token{Address: "ETH", Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: "eth"})

		wids := make([]string, len(items))
		outputs := make([]chain.WithdrawOutput, len(items))
		for i, st := range items {
			wids[i] = st.WithdrawId
			outputs[i] = chain.WithdrawOutput{WithdrawID: st.WithdrawId, To: st.To, Amount: st.GrossAmount}
			put(keys.KeyFrostWithdraw(st.WithdrawId), st)
		}
		canonical, err := evm.NewETHAdapter().BuildWithdrawTemplate(chain.WithdrawTemplateParams{
			AuthorityProtocol: 3, DexChainID: 51025, GuardianPubkey: v3Guard,
			Chain: "eth", VaultID: 0, KeyEpoch: 2, ContractAddr: v0Ref,
			WithdrawIDs: wids, Outputs: outputs, Nonce: items[0].LiveSeq, BatchSeq: "1",
		})
		if err != nil {
			t.Fatal(err)
		}
		jobID := chain.ComputeWithdrawJobID("eth", "", 0, items[0].LiveSeq, canonical.TemplateHash, 2)
		for _, st := range items {
			st.JobId = jobID
			put(keys.KeyFrostWithdraw(st.WithdrawId), st)
		}
		put(keys.KeyFrostWithdrawJob(jobID), &pb.FrostWithdrawJobState{
			JobId: jobID, Chain: "eth", VaultId: 0, KeyEpoch: 2, WithdrawIds: wids,
			FirstSeq: items[0].LiveSeq, LastSeq: items[len(items)-1].LiveSeq, BatchSeq: "1",
			TemplateHash: canonical.TemplateHash, TemplateData: canonical.TemplateData, Status: "CLAIMED", ClaimHeight: 10,
		})
		reader.data[keys.KeyLatestHeight()] = []byte("10")
		reader.data[keys.KeyFrostWithdrawActiveVaultJob("eth", 0)] = []byte(jobID)
		reader.data[keys.KeyFrostVaultReservedBalance("eth", "ETH", 0)] = []byte("100000")
		coord, _ := chain.WithdrawCoordinatorAtRound(jobID, 2, []string{"m1", "m2", "m3", "m4"}, 0)
		sessionID, _ := chain.WithdrawSigningSessionID(jobID, 0)
		env := &roast.Envelope{
			SessionID: sessionID, From: types.NodeID(coord), Chain: "eth", VaultID: 0, Epoch: 2,
			SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
		}
		return reader, env, canonical.SigHashes
	}

	mkItem := func(id string, seq uint64, to string, isSweep bool, target uint32) *pb.FrostWithdrawState {
		return &pb.FrostWithdrawState{
			WithdrawId: id, Seq: seq, LiveSeq: seq, Chain: "eth", Asset: "ETH",
			To: to, Amount: "10000", GrossAmount: "10000", FeeAmount: "1", NetAmount: "9999",
			FeeVersion: 1, Status: "SIGNING", VaultId: 0, KeyEpoch: 2,
			IsVaultSweep: isSweep, SweepTargetVaultId: target,
		}
	}

	                                                                                                 
	rOK, envOK, msgsOK := buildFixture("DRAINING_OUT", []*pb.FrostWithdrawState{
		mkItem("sw-1", 1, canonicalV1, true, 1),
	})
	if err := newSigningRequestValidator(rOK)(envOK, msgsOK); err != nil {
		t.Fatalf("valid sweep batch rejected: %v", err)
	}

	                                                                           
	rActive, envActive, msgsActive := buildFixture("ACTIVE", []*pb.FrostWithdrawState{
		mkItem("sw-active", 1, canonicalV1, true, 1),
	})
	if err := newSigningRequestValidator(rActive)(envActive, msgsActive); err == nil {
		t.Fatal("expected sweep under ACTIVE vault to be rejected")
	}

	                                               
	rMix, envMix, msgsMix := buildFixture("DRAINING_OUT", []*pb.FrostWithdrawState{
		mkItem("sw-mix-1", 1, canonicalV1, true, 1),
		mkItem("nm-mix-2", 2, "0x1111111111111111111111111111111111111111", false, 0),
	})
	if err := newSigningRequestValidator(rMix)(envMix, msgsMix); err == nil {
		t.Fatal("expected mixed sweep + normal batch to be rejected")
	}

	                                                                      
	rBadTarget, envBadTarget, msgsBadTarget := buildFixture("DRAINING_OUT", []*pb.FrostWithdrawState{
		mkItem("sw-bad-target", 1, canonicalV1, true, 2),
	})
	if err := newSigningRequestValidator(rBadTarget)(envBadTarget, msgsBadTarget); err == nil {
		t.Fatal("expected sweep with wrong target vault id to be rejected")
	}
	rBadTo, envBadTo, msgsBadTo := buildFixture("DRAINING_OUT", []*pb.FrostWithdrawState{
		mkItem("sw-bad-to", 1, "0x2222222222222222222222222222222222222222", true, 1),
	})
	if err := newSigningRequestValidator(rBadTo)(envBadTo, msgsBadTo); err == nil {
		t.Fatal("expected sweep with wrong recipient to be rejected")
	}
}

func TestMigrationSigningValidatorV4Handover(t *testing.T) {
	v3Guard := runtimeAccountGuardianKey()
	v4Guard := testSecpXOnlyPub(23)
	v0Ref := "0x00000000000000000000000000000000000000a0"
	v1Ref := "0x00000000000000000000000000000000000000b1"
	oldPub := testSecpCompressedPub(3)
	newPub := testSecpCompressedPub(7)
	cfg := testDualV3V4Config(v3Guard, v4Guard, v0Ref, v1Ref)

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
		FrozenNextBatchSeq: "10",
	}
	canonical, _, err := evm.CanonicalMigrationTemplate(cfg, mig)
	if err != nil {
		t.Fatalf("CanonicalMigrationTemplate V4: %v", err)
	}
	mig.TemplateHash = canonical.TemplateHash
	mig.TemplateData = canonical.TemplateData
	mig.IntentHash = canonical.SigHashes[0]

	tr := &pb.VaultTransitionState{
		Chain: "eth", VaultId: 1, EpochId: 2,
		SignAlgo:              pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
		OldCommitteeMembers:   []string{"m1", "m2", "m3", "m4"},
		NewCommitteeMembers:   []string{"m2", "m3", "m4", "m5"},
		DkgStatus:             "KEY_READY",
		Lifecycle:             "DRAINING",
		MigrationStatus:       "INTENT_FINALIZED",
		MigrationJobId:        mig.MigrationId,
		MigrationTemplateHash: mig.TemplateHash,
		MigrationIntentHash:   mig.IntentHash,
		OldGroupPubkey:        oldPub,
		NewGroupPubkey:        newPub,
	}
	vault := &pb.FrostVaultState{
		Chain: "eth", VaultId: 1, KeyEpoch: 1, Status: "ACTIVE",
		SignAlgo:         pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
		GroupPubkey:      oldPub,
		CommitteeMembers: []string{"m1", "m2", "m3", "m4"},
	}

	reader := &signingValidatorCountingReader{data: make(map[string][]byte)}
	put := func(key string, msg proto.Message) {
		raw, _ := proto.Marshal(msg)
		reader.data[key] = raw
	}
	put(keys.KeyFrostVaultConfig("eth", 0), cfg)
	put(keys.KeyFrostVaultState("eth", 1), vault)
	put(keys.KeyFrostVaultTransition("eth", 1, 2), tr)
	put(keys.KeyFrostVaultMigration("eth", 1, 2), mig)

	sessionID := mig.MigrationId + "_r0"
	coord, _ := chain.WithdrawCoordinator(sessionID, 1, tr.OldCommitteeMembers)
	env := &roast.Envelope{
		SessionID: sessionID, From: types.NodeID(coord), Chain: "eth", VaultID: 1, Epoch: 1,
		SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
	}
	if err := newSigningRequestValidator(reader)(env, canonical.SigHashes); err != nil {
		t.Fatalf("V4 migration signing validator rejected valid intent: %v", err)
	}
	                                                                                    
	gIntent, err := ResolveCanonicalGuardianIntent(reader, guardian.Request{
		Chain: "eth", VaultID: 1, Epoch: 1, JobID: mig.MigrationId, TemplateHash: mig.TemplateHash,
	})
	if err != nil {
		t.Fatalf("ResolveCanonicalGuardianIntent V4 migration failed: %v", err)
	}
	if pb.SignAlgo(gIntent.SignAlgo) != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM || !bytes.Equal(gIntent.PublicKey, v4Guard) {
		t.Fatalf("unexpected V4 migration guardian intent: algo=%v pub=%x", gIntent.SignAlgo, gIntent.PublicKey)
	}
}
