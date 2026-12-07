package withdrawresult

import (
	"bytes"
	"context"
	"encoding/hex"
	"math/big"
	"net/http"
	"strings"
	"testing"

	"dex/frost/artifact"
	"dex/frost/chain"
	"dex/frost/chain/evm"
	"dex/frost/core/curve"
	frostcore "dex/frost/core/frost"
	"dex/keys"
	"dex/pb"
	"dex/protocol"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
)

func v4TestKeyPair(t *testing.T, seed int64) (*big.Int, []byte) {
	t.Helper()
	d := big.NewInt(seed)
	for {
		b := make([]byte, 32)
		d.FillBytes(b)
		priv, _ := btcec.PrivKeyFromBytes(b)
		pub := schnorr.SerializePubKey(priv.PubKey())
		if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(pub); err == nil {
			return new(big.Int).Set(d), pub
		}
		d.Add(d, big.NewInt(1))
	}
}

func v4TestSign(t *testing.T, d *big.Int, digest []byte) []byte {
	t.Helper()
	sig, err := frostcore.SignSecp256k1EVM(d, digest)
	if err != nil {
		t.Fatalf("SignSecp256k1EVM: %v", err)
	}
	return sig
}

func TestV4AccountWithdrawAndHandoverResult(t *testing.T) {
	v3Guard := guardianResultKey(t)
	guardPriv, v4Guard := v4TestKeyPair(t, 41)
	op1Priv, op1Pub := v4TestKeyPair(t, 101)
	op2Priv, op2Pub := v4TestKeyPair(t, 202)
	op3Priv, op3Pub := v4TestKeyPair(t, 303)

	const (
		v3Contract = "0x1111111111111111111111111111111111111111"
		v4Contract = "0x4444444444444444444444444444444444444444"
		receiver   = "0x2222222222222222222222222222222222222222"
		erc20Addr  = "0x3333333333333333333333333333333333333333"
	)

	cfg := &pb.FrostVaultConfig{
		Chain:             "ETH",
		VaultCount:        2,
		EvmChainId:        1,
		AuthorityProtocol: protocol.AuthorityProtocolV3,
		DepositDexChainId: 51025,
		GuardianPubkey:    v3Guard,
		VaultRefs:         []string{v3Contract, v4Contract},
		VaultSpecs: []*pb.FrostVaultSpec{
			{
				VaultId:           0,
				SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
				AuthorityProtocol: protocol.AuthorityProtocolV3,
				GuardianPubkey:    v3Guard,
				VaultRef:          v3Contract,
				DepositPolicy:     pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED,
			},
			{
				VaultId:           1,
				SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
				AuthorityProtocol: protocol.AuthorityProtocolV4,
				GuardianPubkey:    v4Guard,
				VaultRef:          v4Contract,
				DepositPolicy:     pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN,
			},
		},
	}

	adapter := evm.NewEVMAdapterWithAlgo("ETH", 1, pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM)

	t.Run("V4-normal-withdrawBatch", func(t *testing.T) {
		rows := records{}
		wd := &pb.FrostWithdrawState{
			WithdrawId: "wd-v4-1", TxId: "req-v4-1", Chain: "ETH", Asset: "eth-usdt",
			Amount: "100000", GrossAmount: "100000", FeeAmount: "10", NetAmount: "99990", FeeVersion: 1,
			To: receiver, Status: "SIGNED", JobId: "job-v4-1", SignedTxId: "signed-v4-1", VaultId: 1, LiveSeq: 1, KeyEpoch: 1,
		}
		rows.put(keys.KeyFrostPermanentWithdraw(wd.WithdrawId), wd)
		rows.put(keys.KeyFrostVaultConfig("ETH", 0), cfg)
		rows.put(keys.KeyToken(wd.Asset), &pb.Token{Address: wd.Asset, NativeChain: "ETH", NativeContract: erc20Addr})
		rows[keys.KeyFrostWithdrawTxRef(wd.TxId)] = []byte(wd.WithdrawId)

		tpl, err := adapter.BuildWithdrawTemplate(chain.WithdrawTemplateParams{
			AuthorityProtocol: protocol.AuthorityProtocolV4, DexChainID: 51025, GuardianPubkey: v4Guard,
			Chain: "ETH", Asset: wd.Asset, VaultID: 1, KeyEpoch: 1, BatchSeq: "1", ContractAddr: v4Contract,
			WithdrawIDs: []string{wd.WithdrawId},
			Outputs:     []chain.WithdrawOutput{{WithdrawID: wd.WithdrawId, To: wd.To, Amount: wd.Amount, BroadcastFee: wd.FeeAmount, Token: erc20Addr}},
		})
		if err != nil {
			t.Fatalf("BuildWithdrawTemplate V4: %v", err)
		}
		opSig := v4TestSign(t, op1Priv, tpl.SigHashes[0])
		guardSig := v4TestSign(t, guardPriv, tpl.SigHashes[0])
		pkg, err := adapter.PackageSigned(tpl.TemplateData, [][]byte{opSig}, [][]byte{guardSig})
		if err != nil {
			t.Fatalf("PackageSigned V4: %v", err)
		}
		rows.put(keys.KeyFrostPermanentWithdrawJob(wd.JobId), &pb.FrostWithdrawJobState{
			JobId: wd.JobId, Status: "SIGNED", Chain: "ETH", VaultId: 1, KeyEpoch: 1,
			WithdrawIds: []string{wd.WithdrawId}, TemplateHash: tpl.TemplateHash, TemplateData: tpl.TemplateData, BatchSeq: "1",
		})
		rows.put(keys.KeyFrostPermanentSignedPackage(wd.JobId, 0), &pb.FrostSignedPackage{
			JobId: wd.JobId, SignedPackageBytes: append(bytes.Clone(opSig), guardSig...), GuardianSigs: [][]byte{guardSig},
		})
		rec := rows.artifact(t, artifact.Metadata{Kind: artifact.KindWithdraw, Chain: "ETH", VaultID: 1, Epoch: 1, SourceID: wd.JobId}, pkg.RawTx)
		rows[keys.KeyFrostPermanentWithdrawArtifact(wd.WithdrawId)] = []byte(rec.Metadata.ArtifactID)

		res, err := Resolve(context.Background(), rows.get, "", wd.TxId)
		if err != nil {
			t.Fatalf("Resolve V4: %v", err)
		}
		if res.AuthorityProtocol != protocol.AuthorityProtocolV4 || res.VaultID != 1 || res.IncludesHandover {
			t.Fatalf("unexpected V4 result metadata: %+v", res)
		}
		if res.Calldata != "0x"+hex.EncodeToString(pkg.RawTx) {
			t.Fatalf("calldata mismatch")
		}
		if res.OperatorSigE != new(big.Int).SetBytes(opSig[:32]).String() ||
			res.OperatorSigS != new(big.Int).SetBytes(opSig[32:64]).String() ||
			res.GuardianSigE != new(big.Int).SetBytes(guardSig[:32]).String() ||
			res.GuardianSigS != new(big.Int).SetBytes(guardSig[32:64]).String() {
			t.Fatalf("V4 (e,s) signature fields mismatch: %+v", res)
		}

		                                                                                                                    
		delete(rows, keys.KeyFrostPermanentWithdrawArtifact(wd.WithdrawId))
		if _, err := Resolve(context.Background(), rows.get, wd.WithdrawId, ""); err != nil {
			t.Fatalf("V4 legacyArtifactID fallback failed: %v", err)
		}

		                                               
		tampered := append([]byte(nil), pkg.RawTx...)
		tampered[len(tampered)-1] ^= 0x01
		badRec := rows.artifact(t, artifact.Metadata{Kind: artifact.KindWithdraw, Chain: "ETH", VaultID: 1, Epoch: 1, SourceID: wd.JobId}, tampered)
		rows[keys.KeyFrostPermanentWithdrawArtifact(wd.WithdrawId)] = []byte(badRec.Metadata.ArtifactID)
		_, err = Resolve(context.Background(), rows.get, wd.WithdrawId, "")
		errorStatus(t, err, http.StatusConflict)
	})

	t.Run("V4-withdrawBatchWithHandovers-and-ResolveHandoverPage", func(t *testing.T) {
		rows := records{}
		rows.put(keys.KeyFrostVaultConfig("ETH", 0), cfg)
		rows.put(keys.KeyFrostVaultState("eth", 1), &pb.FrostVaultState{Chain: "eth", VaultId: 1, KeyEpoch: 3, Status: "ACTIVE", GroupPubkey: op3Pub})
		rows.put(keys.KeyToken("eth-native"), &pb.Token{Address: "eth-native", NativeChain: "ETH", NativeContract: ""})

		                                                                  
		buildHandover := func(fromEpoch, toEpoch uint64, oldPriv *big.Int, oldPub, newPub []byte, cutoff string) evm.SignedHandover {
			migRes, _, err := evm.BuildMigrationTemplateV4(evm.MigrationV2Params{
				Chain: "ETH", ChainID: 1, DexChainID: 51025, ContractAddr: v4Contract,
				VaultID: 1, OldEpoch: fromEpoch, NewEpoch: toEpoch,
				NewGroupPubkey: newPub, GuardianPubkey: v4Guard, FrozenNextBatchSeq: cutoff,
			})
			if err != nil {
				t.Fatalf("BuildMigrationTemplateV4(%d->%d): %v", fromEpoch, toEpoch, err)
			}
			opH := v4TestSign(t, oldPriv, migRes.SigHashes[0])
			gH := v4TestSign(t, guardPriv, migRes.SigHashes[0])
			marker := &pb.FrostVaultMigrationState{
				MigrationId: chain.MigrationID("ETH", 1, toEpoch), Chain: "ETH", VaultId: 1,
				OldEpoch: fromEpoch, NewEpoch: toEpoch, OldGroupPubkey: oldPub, NewGroupPubkey: newPub,
				TemplateHash: migRes.TemplateHash, IntentHash: migRes.SigHashes[0],
				AuthorityProtocol: protocol.AuthorityProtocolV4, FrozenNextBatchSeq: cutoff, Status: "SIGNED",
			}
			rows.put(keys.KeyFrostVaultMigration("eth", 1, toEpoch), marker)
			rows[keys.KeyFrostVaultHandoverProof("eth", 1, toEpoch)] = append(bytes.Clone(opH), gH...)
			return evm.SignedHandover{
				FromEpoch: fromEpoch, ToEpoch: toEpoch, NewGroupPubkey: newPub,
				FrozenNextBatchSeq: cutoff, Signature: opH, GuardianSignature: gH,
			}
		}
		cert12 := buildHandover(1, 2, op1Priv, op1Pub, op2Pub, "1")
		cert23 := buildHandover(2, 3, op2Priv, op2Pub, op3Pub, "1")

		                                                             
		wd := &pb.FrostWithdrawState{
			WithdrawId: "wd-v4-ho", TxId: "req-v4-ho", Chain: "ETH", Asset: "eth-native",
			Amount: "200000", GrossAmount: "200000", FeeAmount: "20", NetAmount: "199980", FeeVersion: 1,
			To: receiver, Status: "SIGNED", JobId: "job-v4-ho", VaultId: 1, LiveSeq: 1, KeyEpoch: 3,
		}
		rows.put(keys.KeyFrostPermanentWithdraw(wd.WithdrawId), wd)
		tpl, err := adapter.BuildWithdrawTemplate(chain.WithdrawTemplateParams{
			AuthorityProtocol: protocol.AuthorityProtocolV4, DexChainID: 51025, GuardianPubkey: v4Guard,
			Chain: "ETH", Asset: wd.Asset, VaultID: 1, KeyEpoch: 3, BatchSeq: "1", ContractAddr: v4Contract,
			WithdrawIDs: []string{wd.WithdrawId},
			Outputs:     []chain.WithdrawOutput{{WithdrawID: wd.WithdrawId, To: wd.To, Amount: wd.Amount, BroadcastFee: wd.FeeAmount}},
		})
		if err != nil {
			t.Fatal(err)
		}
		opW := v4TestSign(t, op3Priv, tpl.SigHashes[0])
		guardW := v4TestSign(t, guardPriv, tpl.SigHashes[0])
		pkg, err := adapter.PackageSignedWithHandovers(tpl.TemplateData, opW, guardW, []evm.SignedHandover{cert12, cert23})
		if err != nil {
			t.Fatalf("PackageSignedWithHandovers V4: %v", err)
		}
		rows.put(keys.KeyFrostPermanentWithdrawJob(wd.JobId), &pb.FrostWithdrawJobState{
			JobId: wd.JobId, Status: "SIGNED", Chain: "ETH", VaultId: 1, KeyEpoch: 3,
			WithdrawIds: []string{wd.WithdrawId}, TemplateHash: tpl.TemplateHash, TemplateData: tpl.TemplateData, BatchSeq: "1", IncludesHandover: true,
		})
		rec := rows.artifact(t, artifact.Metadata{Kind: artifact.KindWithdraw, Chain: "ETH", VaultID: 1, Epoch: 3, SourceID: wd.JobId}, pkg.RawTx)
		rows[keys.KeyFrostPermanentWithdrawArtifact(wd.WithdrawId)] = []byte(rec.Metadata.ArtifactID)

		res, err := Resolve(context.Background(), rows.get, wd.WithdrawId, "")
		if err != nil {
			t.Fatalf("Resolve V4 handover withdraw: %v", err)
		}
		if res.AuthorityProtocol != protocol.AuthorityProtocolV4 || !res.IncludesHandover || res.OperatorSigE == "" || res.GuardianSigS == "" {
			t.Fatalf("unexpected V4 handover withdraw result: %+v", res)
		}

		                                                                                     
		page, err := ResolveHandoverPage(context.Background(), rows.get, "ETH", 1, 1, 3)
		if err != nil {
			t.Fatalf("ResolveHandoverPage V4: %v", err)
		}
		if page.AuthorityProtocol != protocol.AuthorityProtocolV4 || len(page.Certificates) != 2 || page.HasMore || page.NextEpoch != "3" {
			t.Fatalf("unexpected V4 handover page: %+v", page)
		}
		for i, c := range page.Certificates {
			if c.E == "" || c.S == "" || c.GuardianE == "" || c.GuardianS == "" || c.NewPY != "" || c.RX != "" || c.RY != "" || c.GuardianRX != "" || c.GuardianRY != "" {
				t.Fatalf("cert[%d] should have V4 8-word fields only: %+v", i, c)
			}
		}
		if !strings.HasPrefix(page.Calldata, "0x") {
			t.Fatalf("expected V4 catchUpAuthority calldata, got %q", page.Calldata)
		}
		rawCatchUp, err := hex.DecodeString(strings.TrimPrefix(page.Calldata, "0x"))
		if err != nil {
			t.Fatal(err)
		}
		decodedCerts, err := evm.DecodeCatchUpAuthorityV4Call(rawCatchUp)
		if err != nil || len(decodedCerts) != 2 || decodedCerts[0].ToEpoch != 2 || decodedCerts[1].ToEpoch != 3 {
			t.Fatalf("DecodeCatchUpAuthorityV4Call mismatch: certs=%+v err=%v", decodedCerts, err)
		}
	})
}

func TestV3VaultSweepResultIncludesReceiveSweepCalldata(t *testing.T) {
	v3Guard := guardianResultKey(t)
	_, v4Guard := v4TestKeyPair(t, 77)
	const (
		v3Contract = "0x1111111111111111111111111111111111111111"
		v4Contract = "0x4444444444444444444444444444444444444444"
		erc20Addr  = "0x3333333333333333333333333333333333333333"
	)
	cfg := &pb.FrostVaultConfig{
		Chain:             "ETH",
		VaultCount:        2,
		EvmChainId:        1,
		AuthorityProtocol: protocol.AuthorityProtocolV3,
		DepositDexChainId: 51025,
		GuardianPubkey:    v3Guard,
		VaultRefs:         []string{v3Contract, v4Contract},
		VaultSpecs: []*pb.FrostVaultSpec{
			{
				VaultId:           0,
				SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
				AuthorityProtocol: protocol.AuthorityProtocolV3,
				GuardianPubkey:    v3Guard,
				VaultRef:          v3Contract,
				DepositPolicy:     pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED,
			},
			{
				VaultId:           1,
				SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
				AuthorityProtocol: protocol.AuthorityProtocolV4,
				GuardianPubkey:    v4Guard,
				VaultRef:          v4Contract,
				DepositPolicy:     pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN,
			},
		},
	}
	wd := &pb.FrostWithdrawState{
		WithdrawId: "sweep-wd-1", TxId: "sweep-req-1", Chain: "ETH", Asset: "eth-usdt",
		Amount: "500000", GrossAmount: "500000", FeeAmount: "50", NetAmount: "499950", FeeVersion: 1,
		To: v4Contract, Status: "SIGNED", JobId: "job-sweep-1", VaultId: 0, LiveSeq: 1, KeyEpoch: 7,
		IsVaultSweep: true, SweepTargetVaultId: 1,
	}
	rows := records{}
	rows.put(keys.KeyFrostPermanentWithdraw(wd.WithdrawId), wd)
	rows.put(keys.KeyFrostVaultConfig("ETH", 0), cfg)
	rows.put(keys.KeyToken(wd.Asset), &pb.Token{Address: wd.Asset, NativeChain: "ETH", NativeContract: erc20Addr})

	adapter := evm.NewEVMAdapter("ETH", 1)
	tpl, err := adapter.BuildWithdrawTemplate(chain.WithdrawTemplateParams{
		AuthorityProtocol: protocol.AuthorityProtocolV3, DexChainID: 51025, GuardianPubkey: v3Guard,
		Chain: "ETH", Asset: wd.Asset, VaultID: 0, KeyEpoch: 7, BatchSeq: "1", ContractAddr: v3Contract,
		WithdrawIDs: []string{wd.WithdrawId},
		Outputs:     []chain.WithdrawOutput{{WithdrawID: wd.WithdrawId, To: v4Contract, Amount: wd.Amount, BroadcastFee: wd.FeeAmount, Token: erc20Addr}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, evm.SchnorrSigWithYSize)
	big.NewInt(1).FillBytes(sig[:32])
	big.NewInt(2).FillBytes(sig[32:64])
	big.NewInt(1).FillBytes(sig[64:])
	pkg, err := adapter.PackageSigned(tpl.TemplateData, [][]byte{sig}, [][]byte{sig})
	if err != nil {
		t.Fatal(err)
	}
	rows.put(keys.KeyFrostPermanentWithdrawJob(wd.JobId), &pb.FrostWithdrawJobState{
		JobId: wd.JobId, Status: "SIGNED", Chain: "ETH", VaultId: 0, KeyEpoch: 7,
		WithdrawIds: []string{wd.WithdrawId}, TemplateHash: tpl.TemplateHash, TemplateData: tpl.TemplateData, BatchSeq: "1",
	})
	rec := rows.artifact(t, artifact.Metadata{Kind: artifact.KindWithdraw, Chain: "ETH", VaultID: 0, Epoch: 7, SourceID: wd.JobId}, pkg.RawTx)
	rows[keys.KeyFrostPermanentWithdrawArtifact(wd.WithdrawId)] = []byte(rec.Metadata.ArtifactID)

	res, err := Resolve(context.Background(), rows.get, wd.WithdrawId, "")
	if err != nil {
		t.Fatalf("Resolve V3 sweep: %v", err)
	}
	if res.AuthorityProtocol != protocol.AuthorityProtocolV3 || !res.IsVaultSweep || res.SweepTargetVaultID != 1 {
		t.Fatalf("unexpected sweep metadata: %+v", res)
	}
	if !strings.EqualFold(res.SweepTargetVaultAddress, v4Contract) {
		t.Fatalf("sweep target vault address=%q want %q", res.SweepTargetVaultAddress, v4Contract)
	}
	if !strings.HasPrefix(res.ReceiveSweepCalldata, "0x") {
		t.Fatalf("missing receive_sweep_calldata")
	}
	sweepRaw, err := hex.DecodeString(strings.TrimPrefix(res.ReceiveSweepCalldata, "0x"))
	if err != nil {
		t.Fatal(err)
	}
	legacyData, rewardTokens, err := evm.DecodeReceiveSweepFromLegacyVaultCall(sweepRaw)
	if err != nil {
		t.Fatalf("DecodeReceiveSweepFromLegacyVaultCall: %v", err)
	}
	if !bytes.Equal(legacyData, pkg.RawTx) {
		t.Fatal("decoded legacyData does not match original V3 withdrawBatch calldata")
	}
	if len(rewardTokens) != 1 || !strings.EqualFold(rewardTokens[0], erc20Addr) {
		t.Fatalf("decoded rewardTokens=%v want [%s]", rewardTokens, erc20Addr)
	}
}
