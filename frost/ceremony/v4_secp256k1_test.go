package ceremony

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/rand"
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"dex/config"
	"dex/frost/chain/evm"
	"dex/frost/core/curve"
	"dex/pb"
	"dex/utils"

	"github.com/btcsuite/btcd/btcec/v2"
)

func testSignDigest(t *testing.T, privBytes, digest []byte) []byte {
	t.Helper()
	priv, _ := btcec.PrivKeyFromBytes(privBytes)
	defer priv.Zero()
	r, s, err := ecdsa.Sign(rand.Reader, priv.ToECDSA(), digest)
	if err != nil {
		t.Fatal(err)
	}
	order := btcec.S256().Params().N
	if s.Cmp(new(big.Int).Rsh(new(big.Int).Set(order), 1)) > 0 {
		s.Sub(order, s)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return sig
}

func TestCeremonyV4Secp256k1EVMPlanDKGManifestAndSealedShare(t *testing.T) {
	plan, keys := testPlan(t)
	for i := range plan.Vaults {
		if plan.Vaults[i].Chain != "btc" {
			plan.Vaults[i].SignAlgo = pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM
		}
	}
	signTestPlanRegistrations(t, plan, keys)

	if err := ValidatePlan(plan); err != nil {
		t.Fatalf("ValidatePlan V4: %v", err)
	}
	                                               
	badBTC := clonePlan(*plan)
	badBTC.Vaults[0].SignAlgo = pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM
	signTestPlanRegistrations(t, &badBTC, keys)
	if err := ValidatePlan(&badBTC); err == nil {
		t.Fatal("BTC accepted SCHNORR_SECP256K1_EVM")
	}

	                                                                                 
	packages := make([]*Round1Package, 0, len(plan.Participants))
	for _, p := range plan.Participants {
		pkg, err := Round1(plan, p.ID)
		if err != nil {
			t.Fatalf("Round1 %s: %v", p.ID, err)
		}
		if err := ValidateRound1Package(plan, pkg); err != nil {
			t.Fatalf("ValidateRound1Package %s: %v", p.ID, err)
		}
		packages = append(packages, pkg)
	}
	results := make(map[string]*Result, len(plan.Participants))
	attestations := make([]*PublicAttestation, 0, len(plan.Participants))
	for _, p := range plan.Participants {
		res, err := Finalize(plan, p.ID, keys.Encryption[p.ID], packages)
		if err != nil {
			t.Fatalf("Finalize %s: %v", p.ID, err)
		}
		results[p.ID] = res
		att, err := BuildAttestation(plan, res)
		if err != nil {
			t.Fatalf("BuildAttestation %s: %v", p.ID, err)
		}
		digest, err := AttestationDigest(plan, att)
		if err != nil {
			t.Fatal(err)
		}
		att.Signature = testSignDigest(t, keys.Identity[p.ID], digest)
		attestations = append(attestations, att)
	}
	manifest, err := Assemble(plan, attestations, utils.VerifyECDSASignature)
	if err != nil {
		t.Fatalf("Assemble V4 manifest: %v", err)
	}
	if err := ValidateManifest(manifest, utils.VerifyECDSASignature); err != nil {
		t.Fatalf("ValidateManifest V4: %v", err)
	}

	                                                                                                                                  
	wrapKey := bytes.Repeat([]byte{0x5a}, 32)
	for _, vault := range manifest.Vaults {
		if vault.Chain == "btc" {
			continue
		}
		if vault.SignAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM || len(vault.RawGroupPubkey) != 33 {
			t.Fatalf("unexpected V4 vault result: chain=%s algo=%v len=%d", vault.Chain, vault.SignAlgo, len(vault.RawGroupPubkey))
		}
		if err := ValidateGroupPublicKey(vault.Chain, vault.SignAlgo, vault.RawGroupPubkey); err != nil {
			t.Fatalf("ValidateGroupPublicKey %s: %v", vault.Chain, err)
		}
		xOnly, err := evm.CanonicalEVMSecp256k1PublicKey(vault.RawGroupPubkey)
		if err != nil || len(xOnly) != 32 {
			t.Fatalf("CanonicalEVMSecp256k1PublicKey %s: err=%v len=%d", vault.Chain, err, len(xOnly))
		}
		if vault.Chain == "eth" {
			aliceRes := results["alice"]
			var ethRes VaultResult
			for _, vr := range aliceRes.Vaults {
				if vr.Chain == "eth" {
					ethRes = vr
					break
				}
			}
			vShare, err := LocalShareVerificationPoint("eth", vault.SignAlgo, ethRes.LocalShare)
			if err != nil {
				t.Fatal(err)
			}
			for _, groupKey := range [][]byte{vault.RawGroupPubkey, xOnly} {
				meta := ShareMetadata{
					CeremonyDigest:    hex.EncodeToString(manifest.TranscriptDigest),
					NodeID:            "alice",
					Chain:             "eth",
					VaultID:           0,
					Epoch:             1,
					SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
					CommitteeDigest:   hex.EncodeToString(vault.CommitteeDigest),
					GroupPubkey:       groupKey,
					VerificationShare: vShare,
				}
				sealed, err := SealShare(meta, ethRes.LocalShare, wrapKey)
				if err != nil {
					t.Fatalf("SealShare len=%d: %v", len(groupKey), err)
				}
				opened, err := OpenShare(sealed, meta, wrapKey)
				if err != nil || !bytes.Equal(opened, ethRes.LocalShare) {
					t.Fatalf("OpenShare len=%d: err=%v", len(groupKey), err)
				}
			}
			                                                               
			gPub := curve.NewSecp256k1Group().SerializePoint(curve.NewSecp256k1Group().ScalarBaseMult(big.NewInt(1)))
			if err := ValidateGroupPublicKey("eth", pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, gPub); err == nil {
				t.Fatal("ValidateGroupPublicKey accepted generator G for V4")
			}
			badMeta := ShareMetadata{
				CeremonyDigest:    hex.EncodeToString(manifest.TranscriptDigest),
				NodeID:            "alice",
				Chain:             "eth",
				VaultID:           0,
				Epoch:             1,
				SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
				CommitteeDigest:   hex.EncodeToString(vault.CommitteeDigest),
				GroupPubkey:       gPub,
				VerificationShare: vShare,
			}
			if err := ValidateShareMetadata(badMeta); err == nil {
				t.Fatal("ValidateShareMetadata accepted generator G for V4")
			}
		}
	}
}

func TestGenesisDeploymentV4TrustAndStatementValidation(t *testing.T) {
	validators := make([]GenesisTrustValidator, 0, 4)
	privs := make(map[string][]byte, 4)
	for _, scalar := range []byte{11, 17, 23, 29} {
		raw := make([]byte, 32)
		raw[31] = scalar
		priv, _ := btcec.PrivKeyFromBytes(raw)
		pub := priv.PubKey().SerializeCompressed()
		addr, err := utils.AddressFromSecp256k1PubKey(pub)
		if err != nil {
			t.Fatal(err)
		}
		privs[addr] = priv.Serialize()
		priv.Zero()
		validators = append(validators, GenesisTrustValidator{Address: addr, PublicKey: pub, IsMiner: true})
	}

	secp := curve.NewSecp256k1Group()
	bn := curve.NewBN256Group()
	btcGuard := secp.SerializePoint(secp.ScalarBaseMult(big.NewInt(31)))[1:]
	v3Guard, _ := evm.CanonicalBN128PublicKey(bn.SerializePoint(bn.ScalarBaseMult(big.NewInt(31))))
	v4Guard := secp.SerializePoint(secp.ScalarBaseMult(big.NewInt(37)))[1:]

	cfg := config.DefaultFrostConfig()
	cfg.Guardian = config.GuardianConfig{
		BTCPublicKey:              hex.EncodeToString(btcGuard),
		AccountPublicKey:          hex.EncodeToString(v3Guard),
		AccountSecp256k1PublicKey: hex.EncodeToString(v4Guard),
	}
	for _, name := range genesisCeremonyChainOrder {
		cc := cfg.Chains[name]
		if name == "btc" {
			cc.InitialGroupPubkeys = []string{hex.EncodeToString(secp.SerializePoint(secp.ScalarBaseMult(big.NewInt(41))))}
		} else {
			cc.SignAlgo = "SCHNORR_SECP256K1_EVM"
			cc.AuthorityProtocol = config.FrostDualCustodyProtocolV4
			cc.DepositProtocol = 2
			cc.DepositDexChainID = 51025
			cc.InitialGroupPubkeys = []string{hex.EncodeToString(secp.SerializePoint(secp.ScalarBaseMult(big.NewInt(43))))}
			addr, _ := evm.NormalizeAccountAddress(name, "0x00000000000000000000000000000000000000aa", false)
			cc.VaultRefs = []string{addr}
		}
		cfg.Chains[name] = cc
	}

	participants, committeeDigests, err := ExpectedGenesisDeploymentTrust(validators, cfg)
	if err != nil {
		t.Fatalf("ExpectedGenesisDeploymentTrust V4: %v", err)
	}
	configuredDigest, err := ComputeConfiguredFrostConfigDigest(cfg)
	if err != nil {
		t.Fatal(err)
	}
	peerDigest := bytes.Repeat([]byte{0x22}, 32)
	participantIDs := make([]string, len(participants))
	for i, p := range participants {
		participantIDs[i] = p.ID
	}

	vaults := make([]GenesisDeploymentVault, 0, len(genesisCeremonyChainOrder))
	for idx, chainName := range genesisCeremonyChainOrder {
		cc := cfg.Chains[chainName]
		rawPub, _ := hex.DecodeString(cc.InitialGroupPubkeys[0])
		if chainName == "btc" {
			vaults = append(vaults, GenesisDeploymentVault{
				Chain: "btc", VaultID: 0, Epoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340,
				CommitteeDigest: committeeDigests[idx], RawGroupPubkey: rawPub, GuardianPubkey: btcGuard,
				Kind: GenesisDeploymentKindDerived,
			})
			continue
		}
		canon, _ := evm.CanonicalEVMSecp256k1PublicKey(rawPub)
		deployer, _ := evm.NormalizeAccountAddress(chainName, "0x00000000000000000000000000000000000000cc", false)
		contractName := "SchnorrExampleV4"
		policy := GenesisFinalityRPCFinalized
		token := ""
		if chainName == "trx" {
			contractName = "SchnorrExampleTronV4"
			policy = GenesisFinalityTronSolidity
			token = genesisTronUSDTAddress
		}
		vaults = append(vaults, GenesisDeploymentVault{
			Chain: chainName, VaultID: 0, Epoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
			CommitteeDigest: committeeDigests[idx], RawGroupPubkey: rawPub, GuardianPubkey: v4Guard,
			CanonicalAuthority: canon, Kind: GenesisDeploymentKindContract, ExternalChainID: cc.ChainID,
			VaultRef: cc.VaultRefs[0], Contract: contractName, Protocol: evm.WithdrawDomainV4String,
			AuthorityProtocol: config.FrostDualCustodyProtocolV4, DepositProtocol: "DEX_VAULT_DEPOSIT_V1",
			DEXChainID: 51025, Deployer: deployer,
			TransactionHash: bytes.Repeat([]byte{0x11}, 32), DeploymentBlockNumber: 100,
			DeploymentBlockHash: bytes.Repeat([]byte{0x33}, 32), CreationCodeHash: bytes.Repeat([]byte{0x44}, 32),
			RuntimeCodeHash: bytes.Repeat([]byte{0x55}, 32), ArtifactDigest: bytes.Repeat([]byte{0x66}, 32),
			CompilerProvenanceDigest: bytes.Repeat([]byte{0x77}, 32), NonstandardToken: token,
			FinalityPolicy: policy, FinalityBlockNumber: 100, FinalityBlockHash: bytes.Repeat([]byte{0x33}, 32),
			MinimumConfirmations: 10,
		})
	}
	statement := &GenesisDeploymentStatement{
		Version: GenesisDeploymentVersion, CeremonyManifestDigest: bytes.Repeat([]byte{0xaa}, 32),
		PlanDigest: bytes.Repeat([]byte{0xbb}, 32), NetworkChainID: 51025, PeerManifestDigest: peerDigest,
		Epoch: 1, ConfiguredFrostDigest: configuredDigest, Participants: participantIDs, Vaults: vaults,
	}
	stmtDigest, err := GenesisDeploymentStatementDigest(statement)
	if err != nil {
		t.Fatalf("GenesisDeploymentStatementDigest V4: %v", err)
	}
	approvals := make([]*GenesisDeploymentApproval, 0, len(participants))
	for _, p := range participants {
		ap := &GenesisDeploymentApproval{Version: GenesisDeploymentVersion, StatementDigest: stmtDigest, ParticipantID: p.ID}
		apDigest, err := GenesisDeploymentApprovalDigest(ap)
		if err != nil {
			t.Fatal(err)
		}
		ap.Signature = testSignDigest(t, privs[p.ID], apDigest)
		approvals = append(approvals, ap)
	}
	proof, err := AssembleGenesisDeploymentManifest(statement, approvals, participants, utils.VerifyECDSASignature)
	if err != nil {
		t.Fatalf("AssembleGenesisDeploymentManifest V4: %v", err)
	}
	if err := ValidateGenesisDeploymentManifest(proof, cfg, nil, participants, 51025, peerDigest, utils.VerifyECDSASignature); err != nil {
		t.Fatalf("ValidateGenesisDeploymentManifest V4: %v", err)
	}

	                                                              
	for _, tc := range []struct {
		name   string
		mutate func(*GenesisDeploymentStatement)
	}{
		{"wrong_authority_protocol", func(s *GenesisDeploymentStatement) { s.Vaults[0].AuthorityProtocol = 3 }},
		{"wrong_contract_v3", func(s *GenesisDeploymentStatement) { s.Vaults[0].Contract = "SchnorrExampleV3" }},
		{"wrong_withdraw_domain", func(s *GenesisDeploymentStatement) { s.Vaults[0].Protocol = "DEX_VAULT_MIXED_WITHDRAW_BATCH_V1" }},
		{"guardian_equals_operator", func(s *GenesisDeploymentStatement) { s.Vaults[0].GuardianPubkey = bytes.Clone(s.Vaults[0].CanonicalAuthority) }},
		{"wrong_canonical_len", func(s *GenesisDeploymentStatement) { s.Vaults[0].CanonicalAuthority = make([]byte, 64) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cloned := cloneGenesisDeploymentStatement(*statement)
			tc.mutate(&cloned)
			if _, err := GenesisDeploymentStatementDigest(&cloned); err == nil {
				t.Fatalf("%s: mutated V4 statement accepted", tc.name)
			}
		})
	}
	                                                                     
	missingV4Cfg := cfg
	missingV4Cfg.Guardian.AccountSecp256k1PublicKey = ""
	if err := validateDeploymentVaultsAgainstConfig(statement.Vaults, missingV4Cfg, 1); err == nil || !strings.Contains(err.Error(), "guardian") {
		t.Fatalf("expected guardian failure without AccountSecp256k1PublicKey, got %v", err)
	}
}
