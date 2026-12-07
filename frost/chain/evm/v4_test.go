package evm

import (
	"bytes"
	"encoding/hex"
	"math/big"
	"strconv"
	"strings"
	"testing"

	"dex/frost/chain"
	"dex/frost/core/curve"
	frostcore "dex/frost/core/frost"
	"dex/pb"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"google.golang.org/protobuf/proto"
)

                                                                                                                            
const formalV4ABI = `[
  {"type":"function","name":"withdrawBatch","inputs":[
    {"name":"batch","type":"tuple","components":[
      {"name":"domain","type":"bytes32"},
      {"name":"chainId","type":"uint256"},
      {"name":"vault","type":"address"},
      {"name":"epoch","type":"uint256"},
      {"name":"batchSeq","type":"uint256"},
      {"name":"rewardTokens","type":"address[]"},
      {"name":"items","type":"tuple[]","components":[
        {"name":"requestId","type":"bytes32"},
        {"name":"token","type":"address"},
        {"name":"to","type":"address"},
        {"name":"grossAmount","type":"uint256"},
        {"name":"rewardIndex","type":"uint256"}
      ]}
    ]},
    {"name":"signature","type":"tuple","components":[{"name":"e","type":"uint256"},{"name":"s","type":"uint256"}]},
    {"name":"guardianSignature","type":"tuple","components":[{"name":"e","type":"uint256"},{"name":"s","type":"uint256"}]}
  ],"outputs":[]},
  {"type":"function","name":"withdrawBatchWithHandovers","inputs":[
    {"name":"batch","type":"tuple","components":[
      {"name":"domain","type":"bytes32"},
      {"name":"chainId","type":"uint256"},
      {"name":"vault","type":"address"},
      {"name":"epoch","type":"uint256"},
      {"name":"batchSeq","type":"uint256"},
      {"name":"rewardTokens","type":"address[]"},
      {"name":"items","type":"tuple[]","components":[
        {"name":"requestId","type":"bytes32"},
        {"name":"token","type":"address"},
        {"name":"to","type":"address"},
        {"name":"grossAmount","type":"uint256"},
        {"name":"rewardIndex","type":"uint256"}
      ]}
    ]},
    {"name":"signature","type":"tuple","components":[{"name":"e","type":"uint256"},{"name":"s","type":"uint256"}]},
    {"name":"guardianSignature","type":"tuple","components":[{"name":"e","type":"uint256"},{"name":"s","type":"uint256"}]},
    {"name":"certificates","type":"tuple[]","components":[
      {"name":"fromEpoch","type":"uint256"},
      {"name":"toEpoch","type":"uint256"},
      {"name":"newPx","type":"uint256"},
      {"name":"frozenNextBatchSeq","type":"uint256"},
      {"name":"e","type":"uint256"},
      {"name":"s","type":"uint256"},
      {"name":"guardianE","type":"uint256"},
      {"name":"guardianS","type":"uint256"}
    ]}
  ],"outputs":[]},
  {"type":"function","name":"catchUpAuthority","inputs":[
    {"name":"certificates","type":"tuple[]","components":[
      {"name":"fromEpoch","type":"uint256"},
      {"name":"toEpoch","type":"uint256"},
      {"name":"newPx","type":"uint256"},
      {"name":"frozenNextBatchSeq","type":"uint256"},
      {"name":"e","type":"uint256"},
      {"name":"s","type":"uint256"},
      {"name":"guardianE","type":"uint256"},
      {"name":"guardianS","type":"uint256"}
    ]}
  ],"outputs":[]},
  {"type":"function","name":"receiveSweepFromLegacyVault","inputs":[
    {"name":"legacyWithdrawCalldata","type":"bytes"},
    {"name":"rewardTokens","type":"address[]"}
  ],"outputs":[]}
]`

type formalV4Signature struct{ E, S *big.Int }
type formalV4Certificate struct {
	FromEpoch, ToEpoch, NewPx, FrozenNextBatchSeq, E, S, GuardianE, GuardianS *big.Int
}

func v4TestKey(scalar int64) (*big.Int, []byte) {
	priv := big.NewInt(scalar)
	grp := curve.NewSecp256k1Group()
	pt := grp.ScalarBaseMult(priv)
	px := make([]byte, 32)
	pt.X.FillBytes(px)
	return priv, px
}

func v4SignForTest(t *testing.T, priv *big.Int, digest []byte) []byte {
	t.Helper()
	sig, err := frostcore.SignSecp256k1EVM(priv, digest)
	if err != nil {
		t.Fatalf("SignSecp256k1EVM: %v", err)
	}
	return sig
}

func v4BaseParams(epoch uint64, guardianPx []byte) chain.WithdrawTemplateParams {
	return chain.WithdrawTemplateParams{
		AuthorityProtocol: AuthorityProtocolV4,
		GuardianPubkey:    bytes.Clone(guardianPx),
		DexChainID:        51025,
		Chain:             chain.ChainETH,
		VaultID:           1,
		KeyEpoch:          epoch,
		BatchSeq:          "1",
		ContractAddr:      "0x2222222222222222222222222222222222222222",
		WithdrawIDs:       []string{"v4-w-1", "v4-w-2"},
		Outputs: []chain.WithdrawOutput{
			{WithdrawID: "v4-w-1", To: "0x0000000000000000000000000000000000003001", Amount: "100000", Token: ""},
			{WithdrawID: "v4-w-2", To: "0x0000000000000000000000000000000000003002", Amount: "250000", Token: "0x4444444444444444444444444444444444444444"},
		},
	}
}

func v4OracleBatch(params chain.WithdrawTemplateParams) formalMultigenerationBatch {
	return formalMultigenerationBatch{
		Domain:       crypto.Keccak256Hash([]byte("DEX_VAULT_MIXED_WITHDRAW_BATCH_V4")),
		ChainId:      big.NewInt(1),
		Vault:        common.HexToAddress(params.ContractAddr),
		Epoch:        new(big.Int).SetUint64(params.KeyEpoch),
		BatchSeq:     big.NewInt(1),
		RewardTokens: []common.Address{common.Address{}, common.HexToAddress("0x4444444444444444444444444444444444444444")},
		Items: []formalMultigenerationItem{
			{RequestId: crypto.Keccak256Hash([]byte("v4-w-1")), Token: common.Address{}, To: common.HexToAddress("0x0000000000000000000000000000000000003001"), GrossAmount: big.NewInt(100000), RewardIndex: big.NewInt(0)},
			{RequestId: crypto.Keccak256Hash([]byte("v4-w-2")), Token: common.HexToAddress("0x4444444444444444444444444444444444444444"), To: common.HexToAddress("0x0000000000000000000000000000000000003002"), GrossAmount: big.NewInt(250000), RewardIndex: big.NewInt(1)},
		},
	}
}

func TestV4ConstantsAndSelectorsMatchSolidityABI(t *testing.T) {
	oracle, err := abi.JSON(strings.NewReader(formalV4ABI))
	if err != nil {
		t.Fatal(err)
	}
	if WithdrawDomainV4 != crypto.Keccak256Hash([]byte("DEX_VAULT_MIXED_WITHDRAW_BATCH_V4")) {
		t.Fatalf("WithdrawDomainV4 mismatch: %x", WithdrawDomainV4)
	}
	if HandoverDomainV4 != crypto.Keccak256Hash([]byte("DEX_VAULT_AUTHORITY_HANDOVER_V4")) {
		t.Fatalf("HandoverDomainV4 mismatch: %x", HandoverDomainV4)
	}
	if !bytes.Equal(WithdrawBatchV4MethodID(), oracle.Methods["withdrawBatch"].ID) {
		t.Fatalf("withdrawBatch V4 selector mismatch: got %x want %x", WithdrawBatchV4MethodID(), oracle.Methods["withdrawBatch"].ID)
	}
	if !bytes.Equal(WithdrawBatchWithHandoversV4MethodID(), oracle.Methods["withdrawBatchWithHandovers"].ID) {
		t.Fatalf("withdrawBatchWithHandovers V4 selector mismatch: got %x want %x", WithdrawBatchWithHandoversV4MethodID(), oracle.Methods["withdrawBatchWithHandovers"].ID)
	}
	if !bytes.Equal(CatchUpAuthorityV4MethodID(), oracle.Methods["catchUpAuthority"].ID) {
		t.Fatalf("catchUpAuthority V4 selector mismatch: got %x want %x", CatchUpAuthorityV4MethodID(), oracle.Methods["catchUpAuthority"].ID)
	}
	if !bytes.Equal(ReceiveSweepFromLegacyVaultMethodID(), oracle.Methods["receiveSweepFromLegacyVault"].ID) {
		t.Fatalf("receiveSweepFromLegacyVault selector mismatch: got %x want %x", ReceiveSweepFromLegacyVaultMethodID(), oracle.Methods["receiveSweepFromLegacyVault"].ID)
	}
}

func TestCanonicalEVMSecp256k1PublicKeyFormsAndRedLines(t *testing.T) {
	grp := curve.NewSecp256k1Group()
	params := btcec.S256().Params()
	pt := grp.ScalarBaseMult(big.NewInt(17))
	xOnly := make([]byte, 32)
	pt.X.FillBytes(xOnly)

	compEven := append([]byte{0x02}, xOnly...)
	compOdd := append([]byte{0x03}, xOnly...)
	uncomp := make([]byte, 64)
	pt.X.FillBytes(uncomp[:32])
	pt.Y.FillBytes(uncomp[32:])
	uncompNeg := make([]byte, 64)
	pt.X.FillBytes(uncompNeg[:32])
	new(big.Int).Sub(params.P, pt.Y).FillBytes(uncompNeg[32:])

	for name, input := range map[string][]byte{
		"32B-xonly":      xOnly,
		"33B-comp-even":  compEven,
		"33B-comp-odd":   compOdd,
		"64B-uncomp":     uncomp,
		"64B-uncomp-neg": uncompNeg,
	} {
		got, err := CanonicalEVMSecp256k1PublicKey(input)
		if err != nil || !bytes.Equal(got, xOnly) {
			t.Fatalf("%s: got=(%x,%v) want %x", name, got, err, xOnly)
		}
	}

	                                                                                           
	nBytes := make([]byte, 32)
	params.N.FillBytes(nBytes)
	gxBytes := make([]byte, 32)
	params.Gx.FillBytes(gxBytes)
	gyBytes := make([]byte, 32)
	params.Gy.FillBytes(gyBytes)

	for name, bad := range map[string][]byte{
		"empty":         nil,
		"31B":           xOnly[:31],
		"34B":           append(bytes.Clone(compEven), 0),
		"65B-04-prefix": append([]byte{0x04}, uncomp...),
		"x=0":           make([]byte, 32),
		"x=N":           nBytes,
		"x=Gx-32B":      gxBytes,
		"x=Gx-33B-even": append([]byte{0x02}, gxBytes...),
		"x=Gx-33B-odd":  append([]byte{0x03}, gxBytes...),
		"x=Gx-64B":      append(bytes.Clone(gxBytes), gyBytes...),
		"bad-prefix":    append([]byte{0x04}, xOnly...),
		"64B-off-curve": append(bytes.Clone(xOnly), make([]byte, 32)...),
	} {
		if _, err := CanonicalEVMSecp256k1PublicKey(bad); err != ErrInvalidPublicKey {
			t.Fatalf("%s: expected ErrInvalidPublicKey, got %v", name, err)
		}
	}
}

func TestV4WithdrawBatchABIDifferentialAndRoundTrip(t *testing.T) {
	oracle, err := abi.JSON(strings.NewReader(formalV4ABI))
	if err != nil {
		t.Fatal(err)
	}
	opPriv, opPx := v4TestKey(11)
	guardPriv, guardPx := v4TestKey(29)

	adapter := NewEVMAdapterWithAlgo(chain.ChainETH, 1, chain.SignAlgoEVMV4)
	if adapter.SignAlgo() != chain.SignAlgoEVMV4 {
		t.Fatalf("SignAlgo=%v want SignAlgoEVMV4", adapter.SignAlgo())
	}
	params := v4BaseParams(1, guardPx)
	res, err := adapter.BuildWithdrawTemplate(params)
	if err != nil {
		t.Fatalf("BuildWithdrawTemplate V4: %v", err)
	}

	opSig := v4SignForTest(t, opPriv, res.SigHashes[0])
	guardSig := v4SignForTest(t, guardPriv, res.SigHashes[0])
	if ok, err := adapter.VerifySignature(opPx, res.SigHashes[0], opSig); err != nil || !ok {
		t.Fatalf("VerifySignature V4 operator failed: ok=%v err=%v", ok, err)
	}
	if ok, err := VerifySignatureForAlgo(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, guardPx, res.SigHashes[0], guardSig); err != nil || !ok {
		t.Fatalf("VerifySignatureForAlgo V4 guardian failed: ok=%v err=%v", ok, err)
	}

	pkg, err := adapter.PackageSigned(res.TemplateData, [][]byte{opSig}, [][]byte{guardSig})
	if err != nil {
		t.Fatalf("PackageSigned V4: %v", err)
	}

	wantCalldata, err := oracle.Pack(
		"withdrawBatch",
		v4OracleBatch(params),
		formalV4Signature{new(big.Int).SetBytes(opSig[:32]), new(big.Int).SetBytes(opSig[32:])},
		formalV4Signature{new(big.Int).SetBytes(guardSig[:32]), new(big.Int).SetBytes(guardSig[32:])},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pkg.RawTx, wantCalldata) {
		t.Fatalf("V4 withdrawBatch calldata diverges from independent ABI\n got %x\nwant %x", pkg.RawTx, wantCalldata)
	}

	decOp, decGuard, decMsg, err := DecodeWithdrawBatchV4Call(pkg.RawTx)
	if err != nil {
		t.Fatalf("DecodeWithdrawBatchV4Call: %v", err)
	}
	if !bytes.Equal(decOp, opSig) || !bytes.Equal(decGuard, guardSig) || !bytes.Equal(crypto.Keccak256(decMsg), res.SigHashes[0]) {
		t.Fatal("DecodeWithdrawBatchV4Call roundtrip mismatch")
	}

	                                                                                 
	if _, err := adapter.PackageSigned(res.TemplateData, [][]byte{formalValidSignatureBytes()}, [][]byte{guardSig}); err != ErrInvalidSignature {
		t.Fatalf("V4 accepted 96B V3 sig: %v", err)
	}
	if _, err := adapter.PackageSigned(res.TemplateData, [][]byte{opSig}, nil); err != ErrInvalidSignature {
		t.Fatalf("V4 accepted missing guardian sig: %v", err)
	}
	t.Logf("V4_WITHDRAW_BATCH_VECTOR opPx=0x%x guardPx=0x%x digest=0x%x calldata=0x%x", opPx, guardPx, res.SigHashes[0], pkg.RawTx)
}

func TestV4HandoverDigestAndMultigenerationABIDifferential(t *testing.T) {
	oracle, err := abi.JSON(strings.NewReader(formalV4ABI))
	if err != nil {
		t.Fatal(err)
	}
	guardPriv, guardPx := v4TestKey(37)
	vaultAddr := "0x2222222222222222222222222222222222222222"

	                                                                                                                   
	op1Priv, op1Px := v4TestKey(41)
	_, op2Px := v4TestKey(43)
	bnGuard := formalMultigenerationPub(31)
	dualCfg := &pb.FrostVaultConfig{
		Chain:             chain.ChainETH,
		VaultCount:        2,
		EvmChainId:        1,
		DepositDexChainId: 51025,
		VaultSpecs: []*pb.FrostVaultSpec{
			{VaultId: 0, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, AuthorityProtocol: AuthorityProtocolV3, GuardianPubkey: bnGuard, VaultRef: "0x1111111111111111111111111111111111111111"},
			{VaultId: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, AuthorityProtocol: AuthorityProtocolV4, GuardianPubkey: guardPx, VaultRef: vaultAddr},
		},
	}
	mState := &pb.FrostVaultMigrationState{
		Chain:              chain.ChainETH,
		VaultId:            1,
		OldEpoch:           1,
		NewEpoch:           2,
		OldGroupPubkey:     op1Px,
		NewGroupPubkey:     op2Px,
		FrozenNextBatchSeq: "19",
		AuthorityProtocol:  AuthorityProtocolV4,
	}
	builtMig, _, err := CanonicalMigrationTemplate(dualCfg, mState)
	if err != nil {
		t.Fatalf("CanonicalMigrationTemplate V4: %v", err)
	}

	types := []string{"bytes32", "uint256", "uint256", "address", "uint256", "uint256", "uint256", "uint256"}
	args := make(abi.Arguments, 0, len(types))
	for _, name := range types {
		typ, err := abi.NewType(name, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		args = append(args, abi.Argument{Type: typ})
	}
	packed8Words, err := args.Pack(
		crypto.Keccak256Hash([]byte("DEX_VAULT_AUTHORITY_HANDOVER_V4")),
		big.NewInt(51025),
		big.NewInt(1),
		common.HexToAddress(vaultAddr),
		big.NewInt(1),
		big.NewInt(2),
		new(big.Int).SetBytes(op2Px),
		big.NewInt(19),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(builtMig.SigHashes) != 1 || !bytes.Equal(builtMig.SigHashes[0], crypto.Keccak256(packed8Words)) {
		t.Fatalf("V4 8-word handover digest mismatch\n got %x\nwant %x", builtMig.SigHashes, crypto.Keccak256(packed8Words))
	}

	                                                                 
	mStateV3 := &pb.FrostVaultMigrationState{
		Chain:              chain.ChainETH,
		VaultId:            0,
		OldEpoch:           1,
		NewEpoch:           2,
		OldGroupPubkey:     formalMultigenerationPub(17),
		NewGroupPubkey:     formalMultigenerationPub(23),
		FrozenNextBatchSeq: "1",
		AuthorityProtocol:  AuthorityProtocolV3,
	}
	if _, _, err := CanonicalMigrationTemplate(dualCfg, mStateV3); err != nil {
		t.Fatalf("CanonicalMigrationTemplate V3 coexistence failed: %v", err)
	}

	                              
	badMig := proto.Clone(mState).(*pb.FrostVaultMigrationState)
	badMig.OldGroupPubkey = guardPx
	if _, _, err := CanonicalMigrationTemplate(dualCfg, badMig); err == nil {
		t.Fatal("V4 accepted old operator == guardian")
	}
	badMig = proto.Clone(mState).(*pb.FrostVaultMigrationState)
	badMig.NewGroupPubkey = guardPx
	if _, _, err := CanonicalMigrationTemplate(dualCfg, badMig); err == nil {
		t.Fatal("V4 accepted new operator == guardian")
	}

	                                                                                           
	adapter := NewEVMAdapterWithAlgo(chain.ChainETH, 1, chain.SignAlgoEVMV4)
	for _, count := range []int{1, 2, 7, 8, 9} {
		t.Run("count_"+strconv.Itoa(count), func(t *testing.T) {
			params := v4BaseParams(uint64(count+1), guardPx)
			batchTpl, err := adapter.BuildWithdrawTemplate(params)
			if err != nil {
				t.Fatal(err)
			}

			certs := make([]SignedHandover, count)
			oracleCerts := make([]formalV4Certificate, count)
			curPriv := op1Priv
			for i := 0; i < count; i++ {
				nextPriv, nextPx := v4TestKey(int64(101 + i*2))
				mig, _, err := BuildMigrationTemplateV4(MigrationV2Params{
					AuthorityProtocol:  AuthorityProtocolV4,
					Chain:              chain.ChainETH,
					ChainID:            1,
					DexChainID:         51025,
					ContractAddr:       vaultAddr,
					VaultID:            1,
					OldEpoch:           uint64(i + 1),
					NewEpoch:           uint64(i + 2),
					NewGroupPubkey:     nextPx,
					GuardianPubkey:     guardPx,
					FrozenNextBatchSeq: "1",
				})
				if err != nil {
					t.Fatal(err)
				}
				cOpSig := v4SignForTest(t, curPriv, mig.SigHashes[0])
				cGuardSig := v4SignForTest(t, guardPriv, mig.SigHashes[0])
				certs[i] = SignedHandover{
					FromEpoch:          uint64(i + 1),
					ToEpoch:            uint64(i + 2),
					NewGroupPubkey:     nextPx,
					FrozenNextBatchSeq: "1",
					Signature:          cOpSig,
					GuardianSignature:  cGuardSig,
				}
				oracleCerts[i] = formalV4Certificate{
					FromEpoch:          big.NewInt(int64(i + 1)),
					ToEpoch:            big.NewInt(int64(i + 2)),
					NewPx:              new(big.Int).SetBytes(nextPx),
					FrozenNextBatchSeq: big.NewInt(1),
					E:                  new(big.Int).SetBytes(cOpSig[:32]),
					S:                  new(big.Int).SetBytes(cOpSig[32:]),
					GuardianE:          new(big.Int).SetBytes(cGuardSig[:32]),
					GuardianS:          new(big.Int).SetBytes(cGuardSig[32:]),
				}
				curPriv = nextPriv
			}
			batchOpSig := v4SignForTest(t, curPriv, batchTpl.SigHashes[0])
			batchGuardSig := v4SignForTest(t, guardPriv, batchTpl.SigHashes[0])

			pkg, err := adapter.PackageSignedWithHandovers(batchTpl.TemplateData, batchOpSig, batchGuardSig, certs)
			if count > MaxHandoversPerCall {
				if err == nil {
					t.Fatal("accepted more than MaxHandoversPerCall certificates")
				}
				if _, err := EncodeCatchUpAuthorityV4Call(certs); err == nil {
					t.Fatal("catchUpAuthority accepted > 8 certificates")
				}
				return
			}
			if err != nil {
				t.Fatalf("PackageSignedWithHandovers V4: %v", err)
			}

			wantRaw, err := oracle.Pack(
				"withdrawBatchWithHandovers",
				v4OracleBatch(params),
				formalV4Signature{new(big.Int).SetBytes(batchOpSig[:32]), new(big.Int).SetBytes(batchOpSig[32:])},
				formalV4Signature{new(big.Int).SetBytes(batchGuardSig[:32]), new(big.Int).SetBytes(batchGuardSig[32:])},
				oracleCerts,
			)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(pkg.RawTx, wantRaw) {
				t.Fatalf("V4 withdrawBatchWithHandovers calldata mismatch\n got %x\nwant %x", pkg.RawTx, wantRaw)
			}

			                                                                 
			decCerts, decOp, decGuard, err := DecodeSignedHandovers(pkg.RawTx)
			if err != nil {
				t.Fatalf("DecodeSignedHandovers V4: %v", err)
			}
			if len(decCerts) != count || !bytes.Equal(decOp, batchOpSig) || !bytes.Equal(decGuard, batchGuardSig) {
				t.Fatal("DecodeSignedHandovers V4 signature mismatch")
			}
			for i := range certs {
				if decCerts[i].FromEpoch != certs[i].FromEpoch || decCerts[i].ToEpoch != certs[i].ToEpoch ||
					!bytes.Equal(decCerts[i].NewGroupPubkey, certs[i].NewGroupPubkey) ||
					decCerts[i].FrozenNextBatchSeq != certs[i].FrozenNextBatchSeq ||
					!bytes.Equal(decCerts[i].Signature, certs[i].Signature) ||
					!bytes.Equal(decCerts[i].GuardianSignature, certs[i].GuardianSignature) {
					t.Fatalf("decoded cert[%d] mismatch", i)
				}
			}

			                                                                     
			if count == 1 {
				mig1, _, _ := BuildMigrationTemplateV4(MigrationV2Params{
					AuthorityProtocol: AuthorityProtocolV4, Chain: chain.ChainETH, ChainID: 1, DexChainID: 51025,
					ContractAddr: vaultAddr, VaultID: 1, OldEpoch: 1, NewEpoch: 2,
					NewGroupPubkey: certs[0].NewGroupPubkey, GuardianPubkey: guardPx, FrozenNextBatchSeq: "1",
				})
				singlePkg, err := adapter.PackageSignedWithHandover(batchTpl.TemplateData, batchOpSig, batchGuardSig, mig1.TemplateData, certs[0].Signature, certs[0].GuardianSignature)
				if err != nil || !bytes.Equal(singlePkg.RawTx, pkg.RawTx) {
					t.Fatalf("PackageSignedWithHandover V4 mismatch: err=%v", err)
				}
			}

			                                       
			catchUpRaw, err := EncodeCatchUpAuthorityV4Call(certs)
			if err != nil {
				t.Fatalf("EncodeCatchUpAuthorityV4Call: %v", err)
			}
			wantCatchUp, err := oracle.Pack("catchUpAuthority", oracleCerts)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(catchUpRaw, wantCatchUp) {
				t.Fatalf("V4 catchUpAuthority calldata mismatch\n got %x\nwant %x", catchUpRaw, wantCatchUp)
			}
			decCatchUp, err := DecodeCatchUpAuthorityV4Call(catchUpRaw)
			if err != nil || len(decCatchUp) != count {
				t.Fatalf("DecodeCatchUpAuthorityV4Call: len=%d err=%v", len(decCatchUp), err)
			}
		})
	}

	if _, err := EncodeCatchUpAuthorityV4Call(nil); err == nil {
		t.Fatal("catchUpAuthority accepted empty certificates")
	}
}

func TestV4ReceiveSweepFromLegacyVaultABIDifferential(t *testing.T) {
	oracle, err := abi.JSON(strings.NewReader(formalV4ABI))
	if err != nil {
		t.Fatal(err)
	}

	                                                                                  
	v3Adapter := NewETHAdapter()
	v3Batch, err := v3Adapter.BuildWithdrawTemplate(formalBatchParams(2, 2))
	if err != nil {
		t.Fatal(err)
	}
	v3PlainPkg, err := v3Adapter.PackageSigned(v3Batch.TemplateData, [][]byte{formalValidSignatureBytes()}, [][]byte{formalValidSignatureBytes()})
	if err != nil {
		t.Fatal(err)
	}
	v3HandoverPkg, err := v3Adapter.PackageSignedWithHandovers(v3Batch.TemplateData, formalValidSignatureBytes(), formalValidSignatureBytes(), []SignedHandover{
		{FromEpoch: 1, ToEpoch: 2, NewGroupPubkey: formalMultigenerationPub(23), FrozenNextBatchSeq: "1", Signature: formalValidSignatureBytes(), GuardianSignature: formalValidSignatureBytes()},
	})
	if err != nil {
		t.Fatal(err)
	}

	tokens := []string{
		"0x0000000000000000000000000000000000000000",
		"0x3333333333333333333333333333333333333333",
	}
	oracleTokens := []common.Address{
		common.Address{},
		common.HexToAddress("0x3333333333333333333333333333333333333333"),
	}

	for name, legacyCalldata := range map[string][]byte{
		"legacy_withdrawBatch":              v3PlainPkg.RawTx,
		"legacy_withdrawBatchWithHandovers": v3HandoverPkg.RawTx,
	} {
		t.Run(name, func(t *testing.T) {
			encoded, err := EncodeReceiveSweepFromLegacyVaultCall(legacyCalldata, tokens)
			if err != nil {
				t.Fatalf("EncodeReceiveSweepFromLegacyVaultCall: %v", err)
			}
			want, err := oracle.Pack("receiveSweepFromLegacyVault", legacyCalldata, oracleTokens)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(encoded, want) {
				t.Fatalf("receiveSweepFromLegacyVault calldata mismatch\n got %x\nwant %x", encoded, want)
			}
			decCalldata, decTokens, err := DecodeReceiveSweepFromLegacyVaultCall(encoded)
			if err != nil {
				t.Fatalf("DecodeReceiveSweepFromLegacyVaultCall: %v", err)
			}
			if !bytes.Equal(decCalldata, legacyCalldata) || len(decTokens) != 2 ||
				decTokens[0] != tokens[0] || decTokens[1] != tokens[1] {
				t.Fatalf("roundtrip mismatch: tokens=%v", decTokens)
			}
		})
	}

	                                                                                             
	if _, err := EncodeReceiveSweepFromLegacyVaultCall(WithdrawBatchV4MethodID(), tokens); err == nil {
		t.Fatal("accepted V4 selector as legacy sweep calldata")
	}
	if _, err := EncodeReceiveSweepFromLegacyVaultCall([]byte{0xde, 0xad, 0xbe, 0xef}, tokens); err == nil {
		t.Fatal("accepted unknown selector")
	}
	if _, err := EncodeReceiveSweepFromLegacyVaultCall(v3PlainPkg.RawTx, nil); err == nil {
		t.Fatal("accepted empty reward tokens")
	}
	if _, err := EncodeReceiveSweepFromLegacyVaultCall(v3PlainPkg.RawTx, []string{tokens[1], tokens[0]}); err == nil {
		t.Fatal("accepted unsorted reward tokens")
	}
	if _, err := EncodeReceiveSweepFromLegacyVaultCall(v3PlainPkg.RawTx, []string{tokens[1], tokens[1]}); err == nil {
		t.Fatal("accepted duplicate reward tokens")
	}
	                                 
	if hex.EncodeToString(ReceiveSweepFromLegacyVaultMethodID()) != hex.EncodeToString(oracle.Methods["receiveSweepFromLegacyVault"].ID) {
		t.Fatal("selector hex mismatch")
	}
}
