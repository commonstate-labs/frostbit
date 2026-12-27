package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"math/big"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dex/assetid"
	"dex/config"
	"dex/db"
	"dex/frost/runtime/workers"
	"dex/frost/security"
	"dex/logs"
	"dex/oracle/reporter"
	"dex/pb"
	"dex/protocol"
	"dex/sender"
	"dex/txverify"
	"dex/utils"

	"github.com/btcsuite/btcd/btcec/v2"
	"google.golang.org/protobuf/proto"
)

func TestPQMinerRuntimeSecretOptionsValidationAndAutoUpdateGuard(t *testing.T) {
	pqPriv, _, _, pqAddr, err := utils.GenerateMLDSA65Key()
	if err != nil {
		t.Fatalf("GenerateMLDSA65Key: %v", err)
	}
	km := testRuntimeKey(t, testPrivateKeyForIndex(3))

	cases := []struct {
		name string
		set  func(*runtimeOptions)
		want string
	}{
		{
			name: "preloaded_pq_key_rejected",
			set:  func(o *runtimeOptions) { o.PQPrivateKey = pqPriv; o.BootstrapMode = "latejoin" },
			want: "PQ private key must only be loaded",
		},
		{
			name: "pq_key_fd_below_3_rejected",
			set:  func(o *runtimeOptions) { o.PQKeyFD = 0; o.BootstrapMode = "latejoin" },
			want: "--pq-key-fd must be -1 or an inherited descriptor >= 3",
		},
		{
			name: "pq_password_fd_below_3_rejected",
			set:  func(o *runtimeOptions) { o.PQKeystorePath = "pq.json"; o.PQKeystorePasswordFD = 2; o.BootstrapMode = "latejoin" },
			want: "--pq-keystore-password-fd must be -1 or an inherited descriptor >= 3",
		},
		{
			name: "pq_keystore_and_pq_key_fd_mutually_exclusive",
			set:  func(o *runtimeOptions) { o.PQKeystorePath = "pq.json"; o.PQKeyFD = 5; o.BootstrapMode = "latejoin" },
			want: "mutually exclusive",
		},
		{
			name: "pq_password_fd_requires_pq_keystore",
			set:  func(o *runtimeOptions) { o.PQKeystorePasswordFD = 5; o.BootstrapMode = "latejoin" },
			want: "--pq-keystore-password-fd requires --pq-keystore",
		},
		{
			name: "pq_key_fd_duplicate_with_private_key_fd",
			set:  func(o *runtimeOptions) { o.PrivateKeyFD = 4; o.PQKeyFD = 4; o.BootstrapMode = "latejoin" },
			want: "different inherited descriptors",
		},
		{
			name: "pq_password_fd_duplicate_with_frost_wrap_fd",
			set:  func(o *runtimeOptions) { o.PQKeystorePath = "pq.json"; o.PQKeystorePasswordFD = 6; o.FrostWrapKeyFD = 6; o.BootstrapMode = "latejoin" },
			want: "different inherited descriptors",
		},
		{
			name: "pq_miner_rejects_genesis_mode",
			set:  func(o *runtimeOptions) { o.PQKeystorePath = "pq.json"; o.BootstrapMode = "genesis" },
			want: "pq1 miner requires --bootstrap-mode=latejoin",
		},
		{
			name: "pq_miner_rejects_default_empty_bootstrap_mode",
			set:  func(o *runtimeOptions) { o.PQKeystorePath = "pq.json" },
			want: "pq1 miner requires --bootstrap-mode=latejoin",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := emptySecretOptions()
			tc.set(&opts)
			err := validateRuntimeSecretOptions(&opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v want substring %q", err, tc.want)
			}
		})
	}

	                                                                                                             
	gotPQ, err := effectiveNodeAddress(km, pqPriv)
	if err != nil || gotPQ != pqAddr {
		t.Fatalf("effectiveNodeAddress(pq) = (%q, %v), want %q", gotPQ, err, pqAddr)
	}
	if err := validateExpectedAddress(pqAddr, gotPQ); err != nil {
		t.Fatalf("expected pq1 address should pass: %v", err)
	}
	if err := validateExpectedAddress(km.GetAddress(), gotPQ); err == nil {
		t.Fatal("0x expected-address must fail when running in pq1 mode")
	}
	gotEVM, err := effectiveNodeAddress(km, nil)
	if err != nil || gotEVM != km.GetAddress() {
		t.Fatalf("effectiveNodeAddress(evm) = (%q, %v), want %q", gotEVM, err, km.GetAddress())
	}

	                                                              
	if _, err := NewNodeLauncher(NodeConfig{
		KeyManager:   km,
		PQPrivateKey: pqPriv,
		Mode:         GenesisBootstrap,
		DataPath:     filepath.Join(t.TempDir(), "pq-genesis"),
		Port:         "19001",
		AdvertiseAddr: "127.0.0.1:19001",
	}); err == nil || !strings.Contains(err.Error(), "pq1 miner requires --bootstrap-mode=latejoin") {
		t.Fatalf("NewNodeLauncher genesis pq error = %v", err)
	}
	                                                                     
	launcher, err := NewNodeLauncher(NodeConfig{
		KeyManager:    km,
		PQPrivateKey:  pqPriv,
		Mode:          LateJoin,
		DataPath:      filepath.Join(t.TempDir(), "pq-latejoin"),
		Port:          "19002",
		AdvertiseAddr: "127.0.0.1:19002",
	})
	if err != nil {
		t.Fatalf("NewNodeLauncher latejoin pq: %v", err)
	}
	if launcher.Instance().Address != pqAddr || launcher.Instance().TxSigner == nil || launcher.Instance().TxSigner.Address() != pqAddr {
		t.Fatalf("launcher PQ identity mismatch: addr=%s signer=%v", launcher.Instance().Address, launcher.Instance().TxSigner)
	}

	                                                                  
	if nodeUpdateCanRestart(runtimeOptions{PQKeystorePath: "pq.json"}, true) {
		t.Fatal("PQ keystore mode must disable managed auto-restart")
	}
	if !nodeUpdateCanRestart(runtimeOptions{PQKeyFD: 5}, true) {
		t.Fatal("FD-based PQ startup should keep managed auto-restart enabled")
	}
}

func TestValidatePQMinerOnChainKeysFailClosed(t *testing.T) {
	_, _, _, pqAddr, err := utils.GenerateMLDSA65Key()
	if err != nil {
		t.Fatalf("GenerateMLDSA65Key: %v", err)
	}
	km := testRuntimeKey(t, testPrivateKeyForIndex(5))
	otherKM := testRuntimeKey(t, testPrivateKeyForIndex(6))

	cfg := config.DefaultConfig()
	dbMgr, err := db.NewManagerWithConfig(filepath.Join(t.TempDir(), "pq-db"), logs.NewNodeLogger("pq-keycheck", 0), cfg)
	if err != nil {
		t.Fatalf("NewManagerWithConfig: %v", err)
	}
	defer dbMgr.Close()
	dbMgr.InitWriteQueue(100, 50*time.Millisecond)

	                                                                    
	if err := validatePQMinerOnChainKeys(dbMgr, pqAddr, km); err != nil {
		t.Fatalf("unregistered pq1 account should pass: %v", err)
	}

	writeAccount := func(acc *pb.Account) {
		t.Helper()
		if err := dbMgr.SaveAccount(acc); err != nil {
			t.Fatalf("SaveAccount: %v", err)
		}
		if err := dbMgr.ForceFlush(); err != nil {
			t.Fatalf("ForceFlush: %v", err)
		}
	}

	                                            
	writeAccount(&pb.Account{Address: pqAddr, IsMiner: false})
	if err := validatePQMinerOnChainKeys(dbMgr, pqAddr, km); err != nil {
		t.Fatalf("non-miner pq1 account should pass: %v", err)
	}

	                                               
	writeAccount(&pb.Account{
		Address: pqAddr,
		IsMiner: true,
		PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
			int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2):         km.GetBLS12381PublicKeyBytes(),
		}},
	})
	if err := validatePQMinerOnChainKeys(dbMgr, pqAddr, km); err != nil {
		t.Fatalf("matching 3-key pq1 miner should pass: %v", err)
	}

	                                                  
	writeAccount(&pb.Account{
		Address: pqAddr,
		IsMiner: true,
		PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): otherKM.PublicKeyBytes(),
			int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2):         km.GetBLS12381PublicKeyBytes(),
		}},
	})
	if err := validatePQMinerOnChainKeys(dbMgr, pqAddr, km); err == nil || !strings.Contains(err.Error(), "secp256k1") {
		t.Fatalf("mismatched secp256k1 should fail closed, got %v", err)
	}

	                                            
	writeAccount(&pb.Account{
		Address: pqAddr,
		IsMiner: true,
		PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
			int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2):         otherKM.GetBLS12381PublicKeyBytes(),
		}},
	})
	if err := validatePQMinerOnChainKeys(dbMgr, pqAddr, km); err == nil || !strings.Contains(err.Error(), "BLS12-381") {
		t.Fatalf("mismatched BLS12-381 should fail closed, got %v", err)
	}
}

type pqFrostCaptureSubmitter struct {
	claimTx *pb.FrostWithdrawClaimTx
}

func (s *pqFrostCaptureSubmitter) Submit(any) (string, error)                                     { return "", nil }
func (s *pqFrostCaptureSubmitter) SubmitDkgCommitTx(context.Context, *pb.FrostVaultDkgCommitTx) error { return nil }
func (s *pqFrostCaptureSubmitter) SubmitDkgShareTx(context.Context, *pb.FrostVaultDkgShareTx) error   { return nil }
func (s *pqFrostCaptureSubmitter) SubmitDkgComplaintTx(context.Context, *pb.FrostVaultDkgComplaintTx) error {
	return nil
}
func (s *pqFrostCaptureSubmitter) SubmitDkgRevealTx(context.Context, *pb.FrostVaultDkgRevealTx) error { return nil }
func (s *pqFrostCaptureSubmitter) SubmitDkgValidationSignedTx(context.Context, *pb.FrostVaultDkgValidationSignedTx) error {
	return nil
}
func (s *pqFrostCaptureSubmitter) SubmitTransitionSignedTx(context.Context, *pb.FrostVaultTransitionSignedTx) error {
	return nil
}
func (s *pqFrostCaptureSubmitter) SubmitWithdrawClaimTx(_ context.Context, tx *pb.FrostWithdrawClaimTx) error {
	s.claimTx = tx
	return nil
}
func (s *pqFrostCaptureSubmitter) SubmitWithdrawSignedTx(context.Context, *pb.FrostWithdrawSignedTx) error {
	return nil
}

func TestPQMinerSignsAllOnChainTxPathsWithMLDSA65(t *testing.T) {
	const (
		chainID = protocol.ProductionChainID
		actH    = protocol.ProductionV11ActivationHeight
	)
	prevChain := pb.GetDefaultChainID()
	pb.SetDefaultChainID(chainID)
	t.Cleanup(func() { pb.SetDefaultChainID(prevChain) })

	pqPriv, _, _, pqAddr, err := utils.GenerateMLDSA65Key()
	if err != nil {
		t.Fatalf("GenerateMLDSA65Key: %v", err)
	}
	pqTxSigner, err := txverify.NewMLDSA65TxSigner(pqPriv)
	if err != nil {
		t.Fatalf("NewMLDSA65TxSigner: %v", err)
	}
	km := testRuntimeKey(t, testPrivateKeyForIndex(11))

	verifyPQTx := func(label string, tx *pb.AnyTx) {
		t.Helper()
		if tx == nil || tx.GetBase() == nil {
			t.Fatalf("%s: nil tx", label)
		}
		if tx.GetBase().GetFromAddress() != pqAddr {
			t.Fatalf("%s: from=%s want %s", label, tx.GetBase().GetFromAddress(), pqAddr)
		}
		if len(tx.GetBase().GetPublicKeys().GetKeys()[int32(pb.SignAlgo_SIGN_ALGO_ML_DSA_65)]) != protocol.MLDSA65PublicKeySize {
			t.Fatalf("%s: missing ML-DSA-65 public key", label)
		}
		if err := txverify.VerifyAtHeight(tx, chainID, actH-1); err == nil {
			t.Fatalf("%s: must be rejected before v1.1 activation", label)
		}
		if err := txverify.VerifyAtHeight(tx, chainID, actH); err != nil {
			t.Fatalf("%s: VerifyAtHeight(H=%d) failed: %v", label, actH, err)
		}
	}

	                                                                                         
	oracleSigner, err := reporter.NewMLDSA65Signer(pqPriv)
	if err != nil {
		t.Fatalf("reporter.NewMLDSA65Signer: %v", err)
	}
	oracleTx := &pb.AnyTx{Content: &pb.AnyTx_OracleReportTx{OracleReportTx: &pb.OracleReportTx{
		Base:   &pb.BaseMessage{FromAddress: oracleSigner.Address(), Fee: "1000", Nonce: 1, ChainId: chainID},
		Round:  10,
		Quotes: []*pb.OracleFeedQuote{{FeedId: "CRYPTO_BTC_USDT", PriceWad: "65000000000000000000000", SourceCount: 3}},
	}}}
	if _, err := oracleSigner.Sign(oracleTx); err != nil {
		t.Fatalf("sign OracleReportTx: %v", err)
	}
	verifyPQTx("OracleReportTx", oracleTx)

	                                                                                      
	bls12381Pub := km.GetBLS12381PublicKeyBytes()
	digest := bytes.Repeat([]byte{0x7a}, 32)
	var certTx *pb.AnyTx
	handleCertDigestReadyWithSigner(
		chainID, pqAddr, actH, digest, 3, true,
		func(h uint64, addr string) ([]byte, uint32, bool) {
			if h == actH && addr == pqAddr {
				return bls12381Pub, 3, true
			}
			return nil, 0, false
		},
		km, pqTxSigner,
		func(tx *pb.AnyTx) error { certTx = tx; return nil },
		nil,
	)
	verifyPQTx("CertSignTx", certTx)
	if err := utils.BLS12381Verify(bls12381Pub, digest, certTx.GetCertSignTx().GetBlsSignature(), utils.DSTBLS12381CertChain); err != nil {
		t.Fatalf("CertSignTx inner BLS12-381 sig invalid: %v", err)
	}

	                                                                                              
	acct := &pb.Account{
		Address: pqAddr,
		IsMiner: true,
		Ip:      "1.1.1.1:19000",
		Nonce:   9,
		PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
		}},
	}
	var regTx *pb.AnyTx
	reg := newBLS12381AutoRegistrarWithSigner(
		chainID, pqAddr, km, pqTxSigner,
		func(addr string) (*pb.Account, error) {
			if addr != pqAddr {
				return nil, errors.New("wrong addr")
			}
			return proto.Clone(acct).(*pb.Account), nil
		},
		func(string) bool { return true },
		func(tx *pb.AnyTx) error { regTx = tx; return nil },
		nil,
	)
	if sent, err := reg.TrySubmit(actH); err != nil || !sent {
		t.Fatalf("bls12381AutoRegistrar TrySubmit: sent=%v err=%v", sent, err)
	}
	verifyPQTx("AutoRegisterMinerInfoTx", regTx)
	if err := utils.VerifyBLS12381PoP(chainID, pqAddr, km.PublicKeyBytes(), regTx.GetMinerInfoTx().GetBls12381PublicKey(), regTx.GetMinerInfoTx().GetBls12381Proof()); err != nil {
		t.Fatalf("AutoRegisterMinerInfoTx BLS12-381 PoP invalid: %v", err)
	}

	                                                                                                       
	now := time.Unix(1_750_000_000, 0)
	var claimGot *pb.MinerEndpointClaim
	var healTx *pb.AnyTx
	watcher := &EndpointSelfHealWatcher{
		chainID:         chainID,
		address:         pqAddr,
		port:            "19000",
		advertiseAddr:   "1.0.0.1:19000",
		autoUpdateChain: true,
		keyMgr:          km,
		txSigner:        pqTxSigner,
		observedByPeer:  make(map[string]string),
		claimSeq:        1,
		nowFn:           func() time.Time { return now },
		getAccount:      func(string) (*pb.Account, error) { return proto.Clone(acct).(*pb.Account), nil },
		getFBBalance:    func(string) (*big.Int, error) { return big.NewInt(protocol.MinRuntimeFeeRaw * 10), nil },
		getTipHeight:    func() uint64 { return actH },
		activePeers:     func() []string { return []string{"p1"} },
		sendClaim: func(_ context.Context, _ string, claim *pb.MinerEndpointClaim) error {
			claimGot = claim
			return nil
		},
		submitAndBcast: func(tx *pb.AnyTx) error {
			healTx = tx
			return nil
		},
	}
	watcher.Tick(context.Background())                         
	now = now.Add(6 * time.Second)
	accepted, submitted := watcher.Tick(context.Background())                                     
	if accepted != 1 || !submitted || claimGot == nil || healTx == nil {
		t.Fatalf("EndpointSelfHealWatcher pq1 failed: accepted=%d submitted=%v claim=%v tx=%v", accepted, submitted, claimGot, healTx)
	}
	if !utils.VerifyECDSASignature(km.PublicKeyBytes(), sender.ComputeMinerEndpointClaimDigest(claimGot), claimGot.Signature) {
		t.Fatal("Phase A MinerEndpointClaim must remain signed by secp256k1 KeyManager")
	}
	verifyPQTx("EndpointHealMinerInfoTx", healTx)

	                                                                                                                       
	frostID := newFrostLocalIdentity(km, pqTxSigner)
	env := &pb.FrostEnvelope{From: pqAddr, To: "peer", Kind: pb.FrostEnvelopeKind_FROST_ENVELOPE_KIND_SIGN_NONCE, Payload: []byte("hello"), Seq: 1}
	if err := frostID.SignFrostEnvelope(env); err != nil {
		t.Fatalf("SignFrostEnvelope: %v", err)
	}
	secpPub, err := btcec.ParsePubKey(km.PublicKeyBytes())
	if err != nil {
		t.Fatalf("ParsePubKey: %v", err)
	}
	if !security.VerifyFrostEnvelope(secpPub.ToECDSA(), env) {
		t.Fatal("VerifyFrostEnvelope with secp256k1 pubkey failed")
	}
	encRand := sha256.Sum256([]byte("ecies-rand"))
	plainShare := bytes.Repeat([]byte{0xab}, 32)
	ct, err := security.ECIESEncrypt(km.PublicKeyBytes(), plainShare, encRand[:])
	if err != nil {
		t.Fatalf("ECIESEncrypt: %v", err)
	}
	pt, err := frostID.DecryptECIES(ct)
	if err != nil || !bytes.Equal(pt, plainShare) {
		t.Fatalf("DecryptECIES mismatch: pt=%x err=%v", pt, err)
	}

	                                                                                                              
	captureSub := &pqFrostCaptureSubmitter{}
	ww := workers.NewWithdrawWorker(nil, nil, captureSub, nil, nil, nil, 1, pqAddr, frostID, logs.NewNodeLogger("pq-frost", 0))
	if ww == nil {
		t.Fatal("NewWithdrawWorker returned nil")
	}
	frostTxs := []struct {
		name string
		tx   *pb.AnyTx
	}{
		{
			name: "FrostWithdrawClaimTx",
			tx: &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawClaimTx{FrostWithdrawClaimTx: &pb.FrostWithdrawClaimTx{
				Base: &pb.BaseMessage{FromAddress: pqAddr, Fee: "1000", Nonce: 1, ChainId: chainID},
				JobId: "job-1", Chain: "eth", Asset: assetid.ETHDAI, VaultId: 0, KeyEpoch: 1,
				WithdrawIds: []string{"w-1"}, TemplateHash: bytes.Repeat([]byte{0x01}, 32),
			}}},
		},
		{
			name: "FrostWithdrawSignedTx",
			tx: &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawSignedTx{FrostWithdrawSignedTx: &pb.FrostWithdrawSignedTx{
				Base: &pb.BaseMessage{FromAddress: pqAddr, Fee: "1000", Nonce: 2, ChainId: chainID},
				JobId: "job-1", Chain: "eth", Asset: assetid.ETHDAI, VaultId: 0, KeyEpoch: 1,
				WithdrawIds: []string{"w-1"}, TemplateHash: bytes.Repeat([]byte{0x01}, 32),
				SignedPackageBytes: []byte{0xde, 0xad},
			}}},
		},
		{
			name: "FrostVaultDkgCommitTx",
			tx: &pb.AnyTx{Content: &pb.AnyTx_FrostVaultDkgCommitTx{FrostVaultDkgCommitTx: &pb.FrostVaultDkgCommitTx{
				Base: &pb.BaseMessage{FromAddress: pqAddr, Fee: "1000", Nonce: 3, ChainId: chainID},
				Chain: "eth", VaultId: 0, EpochId: 2, SessionId: "dkg-1",
				SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
			}}},
		},
		{
			name: "FrostVaultTransitionSignedTx",
			tx: &pb.AnyTx{Content: &pb.AnyTx_FrostVaultTransitionSignedTx{FrostVaultTransitionSignedTx: &pb.FrostVaultTransitionSignedTx{
				Base: &pb.BaseMessage{FromAddress: pqAddr, Fee: "1000", Nonce: 4, ChainId: chainID},
				Chain: "eth", OldVaultId: 0, NewVaultId: 0, EpochId: 2, MigrationId: "mig-1",
				MsgHash: bytes.Repeat([]byte{0x02}, 32), Signature: bytes.Repeat([]byte{0x03}, 64),
			}}},
		},
	}
	for _, ft := range frostTxs {
		if _, err := frostID.SignAnyTx(ft.tx); err != nil {
			t.Fatalf("%s SignAnyTx: %v", ft.name, err)
		}
		verifyPQTx(ft.name, ft.tx)
	}
}

func TestHandleCertDigestReadySkipsBroadcastOnSubmitError(t *testing.T) {
	km := testRuntimeKey(t, testPrivateKeyForIndex(11))
	addr := km.GetAddress()
	pub := km.GetBLS12381PublicKeyBytes()
	digest := bytes.Repeat([]byte{0x55}, 32)
	getMiner := func(h uint64, a string) ([]byte, uint32, bool) {
		if h == protocol.ProductionV11ActivationHeight && a == addr {
			return pub, 1, true
		}
		return nil, 0, false
	}

	bcast := 0
	handleCertDigestReady(protocol.ProductionChainID, addr, protocol.ProductionV11ActivationHeight, digest, 1, true, getMiner, km,
		func(*pb.AnyTx) error { return errors.New("already certified") },
		func(*pb.AnyTx) { bcast++ },
	)
	if bcast != 0 {
		t.Fatalf("expected no broadcast on submit failure, got %d", bcast)
	}

	handleCertDigestReady(protocol.ProductionChainID, addr, protocol.ProductionV11ActivationHeight, digest, 1, true, getMiner, km,
		func(*pb.AnyTx) error { return nil },
		func(*pb.AnyTx) { bcast++ },
	)
	if bcast != 1 {
		t.Fatalf("expected 1 broadcast on submit success, got %d", bcast)
	}
}
