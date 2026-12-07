package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"dex/assetid"
	"dex/certchain"
	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/utils"
	"dex/vm"

	"google.golang.org/protobuf/proto"
)

type countingProtocolReader struct {
	data  map[string]string
	reads int
}

func (r *countingProtocolReader) Read(key string) (string, error) {
	r.reads++
	v, ok := r.data[key]
	if !ok {
		return "", errors.New("not found")
	}
	return v, nil
}

func TestValidatePersistedBLS12381CutoverState(t *testing.T) {
	const (
		unscheduledChain uint64 = 51970
		upgradeChain     uint64 = 51971
		otherChain       uint64 = 51972
		nativeChain      uint64 = 51973
		interval         uint64 = 10
	)
	defer protocol.SetBLS12381ScheduleForTest(unscheduledChain, 0, 0)()
	defer protocol.SetBLS12381ScheduleForTest(upgradeChain, 10, 20)()
	defer protocol.SetBLS12381ScheduleForTest(otherChain, 10, 20)()
	defer protocol.SetBLS12381ScheduleForTest(nativeChain, 1, 1)()

	upgradeReceipt := protocol.BLS12381CutoverReceiptValue(upgradeChain)
	otherChainReceipt := protocol.BLS12381CutoverReceiptValue(otherChain)
	wrongHeightReceipt := "chain=" + strconv.FormatUint(upgradeChain, 10) + ";height=30;algo=bls12381_g2;cert_version=4"
	nativeReceipt := protocol.BLS12381CutoverReceiptValue(nativeChain)

	cases := []struct {
		name     string
		chainID  uint64
		height   uint64
		interval uint64
		receipt  string
		wantOK   bool
	}{
		{"unscheduled_empty_ok", unscheduledChain, 50, interval, "", true},
		{"unscheduled_unexpected_receipt_reject", unscheduledChain, 50, interval, upgradeReceipt, false},
		{"unaligned_schedule_interval_reject", upgradeChain, 5, 7, "", false},
		{"before_cutover_empty_ok", upgradeChain, 19, interval, "", true},
		{"before_cutover_early_receipt_reject", upgradeChain, 19, interval, upgradeReceipt, false},
		{"at_cutover_missing_receipt_reject", upgradeChain, 20, interval, "", false},
		{"at_cutover_cross_chain_receipt_reject", upgradeChain, 20, interval, otherChainReceipt, false},
		{"at_cutover_wrong_height_receipt_reject", upgradeChain, 20, interval, wrongHeightReceipt, false},
		{"at_cutover_valid_receipt_ok", upgradeChain, 20, interval, upgradeReceipt, true},
		{"after_cutover_valid_receipt_ok", upgradeChain, 100, interval, upgradeReceipt, true},
		{"native_genesis_h0_empty_ok", nativeChain, 0, interval, "", true},
		{"native_genesis_h0_early_receipt_reject", nativeChain, 0, interval, nativeReceipt, false},
		{"native_genesis_h1_missing_receipt_reject", nativeChain, 1, interval, "", false},
		{"native_genesis_h1_valid_receipt_ok", nativeChain, 1, interval, nativeReceipt, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := map[string]string{}
			if tc.receipt != "" {
				data[keys.KeyBLS12381CutoverReceipt()] = tc.receipt
			}
			r := &countingProtocolReader{data: data}
			err := validatePersistedBLS12381CutoverState(r, tc.chainID, tc.height, tc.interval)
			if (err == nil) != tc.wantOK {
				t.Fatalf("err=%v wantOK=%v", err, tc.wantOK)
			}
			                                                      
			if r.reads > 1 {
				t.Fatalf("unexpected read count=%d want <= 1", r.reads)
			}
			if tc.receipt == "" && len(r.data) != 0 {
				t.Fatal("read-only validator mutated state map")
			}
		})
	}

	                                                                                                                             
	const integratedChain uint64 = 51974
	defaultInterval := certchain.DefaultConfig().CheckpointInterval
	defer protocol.SetBLS12381ScheduleForTest(integratedChain, defaultInterval, defaultInterval*2)()
	if _, err := validatePersistedProtocolUpgradeState(&countingProtocolReader{data: map[string]string{}}, integratedChain, defaultInterval*2); err == nil {
		t.Fatal("validatePersistedProtocolUpgradeState accepted missing BLS12-381 cutover receipt")
	}
	okData := map[string]string{
		keys.KeyBLS12381CutoverReceipt(): protocol.BLS12381CutoverReceiptValue(integratedChain),
	}
	if _, err := validatePersistedProtocolUpgradeState(&countingProtocolReader{data: okData}, integratedChain, defaultInterval*2); err != nil {
		t.Fatalf("validatePersistedProtocolUpgradeState rejected valid BLS12-381 cutover receipt: %v", err)
	}
}

func TestCertDigestReadyDualAlgorithmSigning(t *testing.T) {
	const (
		chainID  uint64 = 51975
		phaseA   uint64 = 10
		hCut     uint64 = 20
		interval uint64 = 10
	)
	defer protocol.SetBLS12381ScheduleForTest(chainID, phaseA, hCut)()
	prevChain := pb.GetDefaultChainID()
	pb.SetDefaultChainID(chainID)
	t.Cleanup(func() { pb.SetDefaultChainID(prevChain) })

	km := testRuntimeKey(t, testPrivateKeyForIndex(3))
	bnPub, err := km.BLSPublicKeyBytes()
	if err != nil {
		t.Fatal(err)
	}
	bls12381Pub := km.GetBLS12381PublicKeyBytes()
	digest := bytes.Repeat([]byte{0x42}, 32)

	                                                                                            
	var submitted, broadcasted *pb.AnyTx
	handleCertDigestReady(
		chainID, km.GetAddress(), hCut, digest, 2, true,
		func(h uint64, addr string) ([]byte, uint32, bool) {
			if h != hCut || addr != km.GetAddress() {
				return nil, 0, false
			}
			return bnPub, 2, true
		},
		km,
		func(tx *pb.AnyTx) error { submitted = tx; return nil },
		func(tx *pb.AnyTx) { broadcasted = tx },
	)
	if submitted == nil || broadcasted == nil {
		t.Fatalf("bridge checkpoint %d did not submit/broadcast CertSignTx", hCut)
	}
	bridgeSig := submitted.GetCertSignTx().GetBlsSignature()
	bnPoint, err := utils.DeserializePublicKey(bnPub)
	if err != nil {
		t.Fatal(err)
	}
	if err := utils.BLSVerifySignature(bnPoint, string(digest), bridgeSig); err != nil {
		t.Fatalf("bridge checkpoint %d signature failed BN256 verify: %v", hCut, err)
	}

	                                                                           
	nextCP := hCut + interval
	submitted, broadcasted = nil, nil
	handleCertDigestReady(
		chainID, km.GetAddress(), nextCP, digest, 2, true,
		func(h uint64, addr string) ([]byte, uint32, bool) {
			if h != nextCP || addr != km.GetAddress() {
				return nil, 0, false
			}
			return bls12381Pub, 2, true
		},
		km,
		func(tx *pb.AnyTx) error { submitted = tx; return nil },
		func(tx *pb.AnyTx) { broadcasted = tx },
	)
	if submitted == nil || broadcasted == nil {
		t.Fatalf("post-cutover checkpoint %d did not submit/broadcast CertSignTx", nextCP)
	}
	postSig := submitted.GetCertSignTx().GetBlsSignature()
	if len(postSig) != utils.BLS12381SignatureSize {
		t.Fatalf("post-cutover sig len=%d want %d", len(postSig), utils.BLS12381SignatureSize)
	}
	if err := utils.BLS12381Verify(bls12381Pub, digest, postSig, utils.DSTBLS12381CertChain); err != nil {
		t.Fatalf("post-cutover checkpoint %d signature failed BLS12-381 verify: %v", nextCP, err)
	}

	                                                                                                         
	otherKM := testRuntimeKey(t, testPrivateKeyForIndex(4))
	submitted, broadcasted = nil, nil
	handleCertDigestReady(
		chainID, km.GetAddress(), nextCP, digest, 2, true,
		func(h uint64, addr string) ([]byte, uint32, bool) {
			return otherKM.GetBLS12381PublicKeyBytes(), 2, true
		},
		km,
		func(tx *pb.AnyTx) error { submitted = tx; return nil },
		func(tx *pb.AnyTx) { broadcasted = tx },
	)
	if submitted != nil || broadcasted != nil {
		t.Fatal("mismatched BLS12-381 pending signer key should not submit or broadcast")
	}

	                                                                   
	const nativeChain uint64 = 51976
	defer protocol.SetBLS12381ScheduleForTest(nativeChain, 1, 1)()
	sig, err := signAndVerifyCertDigest(nativeChain, 1, digest, bls12381Pub, km)
	if err != nil {
		t.Fatalf("native genesis cert sign failed: %v", err)
	}
	if err := utils.BLS12381Verify(bls12381Pub, digest, sig, utils.DSTBLS12381CertChain); err != nil {
		t.Fatalf("native genesis cert sig verify failed: %v", err)
	}
}

func TestBLS12381AutoRegistrarPhaseACooldownIdempotencyAndVMExecution(t *testing.T) {
	const (
		chainID uint64 = 51977
		phaseA  uint64 = 10
		hCut    uint64 = 20
	)
	defer protocol.SetBLS12381ScheduleForTest(chainID, phaseA, hCut)()

	km := testRuntimeKey(t, testPrivateKeyForIndex(9))
	addr := km.GetAddress()
	bnPub, err := km.BLSPublicKeyBytes()
	if err != nil {
		t.Fatal(err)
	}
	pk96 := km.GetBLS12381PublicKeyBytes()

	account := &pb.Account{
		Address:       addr,
		RewardAddress: addr,
		IsMiner:       true,
		Ip:            "203.0.113.15:6000",
		Nonce:         7,
		PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
			int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2):        bnPub,
		}},
	}
	accountReads := 0
	var submitted []*pb.AnyTx
	var broadcasted []*pb.AnyTx
	reg := newBLS12381AutoRegistrar(
		chainID, addr, km,
		func(gotAddr string) (*pb.Account, error) {
			accountReads++
			if gotAddr != addr {
				return nil, errors.New("unexpected addr")
			}
			return proto.Clone(account).(*pb.Account), nil
		},
		func(string) bool { return false },
		func(tx *pb.AnyTx) error { submitted = append(submitted, tx); return nil },
		func(tx *pb.AnyTx) { broadcasted = append(broadcasted, tx) },
	)

	                                          
	if sent, err := reg.TrySubmit(phaseA - 1); err != nil || sent || accountReads != 0 {
		t.Fatalf("pre-Phase A should be 0-IO no-op: sent=%v err=%v reads=%d", sent, err, accountReads)
	}

	                                                           
	if sent, err := reg.TrySubmit(phaseA); err != nil || !sent || len(submitted) != 1 || len(broadcasted) != 1 {
		t.Fatalf("Phase A first trigger failed: sent=%v err=%v submitted=%d broadcasted=%d", sent, err, len(submitted), len(broadcasted))
	}
	tx := submitted[0]
	if err := txverify.Verify(tx, chainID); err != nil {
		t.Fatalf("auto-registered MinerInfoTx failed txverify: %v", err)
	}
	mtx := tx.GetMinerInfoTx()
	if mtx == nil || mtx.Base.Nonce != 7 || mtx.Base.Fee != strconv.FormatInt(protocol.MinRuntimeFeeRaw, 10) ||
		mtx.Endpoint != "203.0.113.15:6000" || !bytes.Equal(mtx.Bls12381PublicKey, pk96) {
		t.Fatalf("unexpected auto-registered MinerInfoTx: %+v", mtx)
	}
	if err := utils.VerifyBLS12381PoP(chainID, addr, km.PublicKeyBytes(), mtx.Bls12381PublicKey, mtx.Bls12381Proof); err != nil {
		t.Fatalf("auto-registered MinerInfoTx PoP invalid: %v", err)
	}
	                                                               
	mtx.Base.ExecutedHeight = phaseA
	rawAccount, _ := proto.Marshal(account)
	state := map[string][]byte{keys.KeyAccount(addr): rawAccount}
	sv := vm.NewStateView(func(k string) ([]byte, error) { return state[k], nil }, nil)
	ws, rc, err := (&vm.MinerInfoTxHandler{}).DryRun(tx, sv)
	if err != nil || rc == nil || rc.Status != "SUCCEED" || len(ws) != 2 {
		t.Fatalf("VM MinerInfoTxHandler DryRun failed: ws=%d rc=%+v err=%v", len(ws), rc, err)
	}

	                                                                                        
	for h := phaseA + 1; h < phaseA+bls12381AutoRegisterCooldownBlocks; h++ {
		if sent, err := reg.TrySubmit(h); err != nil || sent {
			t.Fatalf("height %d inside cooldown unexpectedly submitted: sent=%v err=%v", h, sent, err)
		}
	}
	if sent, err := reg.TrySubmit(phaseA + bls12381AutoRegisterCooldownBlocks); err != nil || !sent || len(submitted) != 2 {
		t.Fatalf("after cooldown expected retry: sent=%v err=%v count=%d", sent, err, len(submitted))
	}

	                                                                       
	account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)] = pk96
	if sent, err := reg.TrySubmit(phaseA + bls12381AutoRegisterCooldownBlocks + 1); err != nil || sent || !reg.Done() {
		t.Fatalf("bound account did not mark done: sent=%v done=%v err=%v", sent, reg.Done(), err)
	}
	readsAfterDone := accountReads
	for h := phaseA + 10; h < phaseA+20; h++ {
		if sent, err := reg.TrySubmit(h); err != nil || sent {
			t.Fatalf("post-done height %d unexpected submit: sent=%v err=%v", h, sent, err)
		}
	}
	if accountReads != readsAfterDone {
		t.Fatalf("steady-state after done must perform 0 DB reads: before=%d after=%d", readsAfterDone, accountReads)
	}

	                                                   
	nonMiner := proto.Clone(account).(*pb.Account)
	nonMiner.IsMiner = false
	delete(nonMiner.PublicKeys.Keys, int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2))
	nonMinerSubmitted := 0
	regNonMiner := newBLS12381AutoRegistrar(
		chainID, addr, km,
		func(string) (*pb.Account, error) { return nonMiner, nil },
		func(string) bool { return false },
		func(*pb.AnyTx) error { nonMinerSubmitted++; return nil },
		nil,
	)
	if sent, err := regNonMiner.TrySubmit(phaseA); err != nil || sent || nonMinerSubmitted != 0 {
		t.Fatalf("non-miner unexpectedly submitted: sent=%v count=%d err=%v", sent, nonMinerSubmitted, err)
	}

	                                                                                                    
	loopbackAcct := proto.Clone(account).(*pb.Account)
	loopbackAcct.Ip = "127.0.0.1:6000"
	loopbackTx, err := buildBLS12381MinerInfoTx(chainID, loopbackAcct, km)
	if err != nil {
		t.Fatal(err)
	}
	if loopbackTx.GetMinerInfoTx().Endpoint != "" {
		t.Fatalf("loopback endpoint should be empty to preserve account.Ip, got %q", loopbackTx.GetMinerInfoTx().Endpoint)
	}
}

func TestNativeBLS12381GenesisBootstrapAndLegacyByteIdentity(t *testing.T) {
	t.Run("native_genesis_H_cut_1_writes_BLS12381_and_cert_set_0", func(t *testing.T) {
		const chainID uint64 = 51981
		defer protocol.SetBLS12381ScheduleForTest(chainID, 1, 1)()
		prevChain := pb.GetDefaultChainID()
		pb.SetDefaultChainID(chainID)
		t.Cleanup(func() { pb.SetDefaultChainID(prevChain) })

		validators := make([]config.GenesisValidatorConfig, 3)
		endpoints := make([]config.BootstrapEndpointConfig, 3)
		rawPeers := make([]PeerInfo, 3)
		for i := range rawPeers {
			p := testPeerWithIdentity(t, 20+i, true)
			ep := "198.51.100." + strconv.Itoa(10+i) + ":6000"
			validators[i] = config.GenesisValidatorConfig{
				Address:           p.Address,
				RewardAddress:     p.Address,
				SecpPublicKey:     hex.EncodeToString(p.SecpPublicKey),
				BLS12381PublicKey: hex.EncodeToString(p.BLS12381PublicKey),                                  
				IsMiner:           true,
			}
			endpoints[i] = config.BootstrapEndpointConfig{Address: p.Address, Endpoint: ep}
			rawPeers[i] = p
		}
		manifestPath := filepath.Join(t.TempDir(), "peers.json")
		payload, err := json.Marshal(config.PeerManifest{
			SchemaVersion:      config.PeerManifestSchemaVersion,
			Kind:               config.PeerManifestKind,
			Notice:             "NATIVE BLS12-381 GENESIS — NO SECRETS",
			ChainID:            chainID,
			GenesisValidators:  validators,
			BootstrapEndpoints: endpoints,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(manifestPath, payload, 0o600); err != nil {
			t.Fatal(err)
		}

		_, peers, err := loadPeerManifestInfo(manifestPath)
		if err != nil {
			t.Fatalf("loadPeerManifestInfo(native BLS12-381): %v", err)
		}

		genesisCfg := config.DefaultGenesisConfig()
		genesisCfg.ChainID = chainID
		genesisCfg.Alloc = map[string]config.GenesisAlloc{
			"default": {Balances: map[string]config.GenesisBalance{
				assetid.FB: {Balance: "1000000000", MinerLockedBalance: vm.MinMinerStake.String()},
			}},
		}
		frostCfg := config.DefaultFrostConfig()
		frostCfg.Enabled = false
		frostCfg.Chains = map[string]config.ChainFrostConfig{}

		dbm, err := db.NewManager(filepath.Join(t.TempDir(), "db"), logs.NewNodeLogger("native-bls12381", 0))
		if err != nil {
			t.Fatal(err)
		}
		dbm.InitWriteQueue(128, time.Hour)
		t.Cleanup(dbm.Close)

		node := &NodeInstance{
			ID:             0,
			Address:        peers[0].Address,
			Port:           "6000",
			AdvertiseAddr:  peers[0].AdvertiseAddr,
			DBManager:      dbm,
			NetworkChainID: chainID,
		}
		if err := registerPeersLocally(node, peers, genesisCfg, frostCfg); err != nil {
			t.Fatalf("registerPeersLocally(native BLS12-381): %v", err)
		}

		                                                                                         
		for _, p := range peers {
			acct, err := dbm.GetAccount(p.Address)
			if err != nil || acct == nil {
				t.Fatalf("missing genesis account %s: %v", p.Address, err)
			}
			gotPK := acct.GetPublicKeys().GetKeys()[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)]
			if !bytes.Equal(gotPK, p.BLS12381PublicKey) {
				t.Fatalf("account %s Keys[8] mismatch", p.Address)
			}
			if bn := acct.GetPublicKeys().GetKeys()[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)]; len(bn) != 0 {
				t.Fatalf("native BLS12-381 genesis account %s unexpectedly stored BN256 key", p.Address)
			}
			owner, err := dbm.Get(keys.KeyMinerBLS12381PublicKeyOwner(p.BLS12381PublicKey))
			if err != nil || string(owner) != p.Address {
				t.Fatalf("BLS12-381 owner key=%q want %s err=%v", string(owner), p.Address, err)
			}
		}

		                                                                                                               
		lt := liveness.NewTracker(liveness.DefaultConfig())
		lt.SetStore(dbm)
		if err := bootstrapMinersToTracker(lt, dbm); err != nil {
			t.Fatalf("bootstrapMinersToTracker: %v", err)
		}
		if err := dbm.ForceFlush(); err != nil {
			t.Fatal(err)
		}
		certTr := certchain.NewTracker(certchain.DefaultConfig())
		certTr.SetStore(dbm)
		if err := bootstrapCertMinerSet(certTr, lt, dbm, GenesisBootstrap, true, peers, genesisCfg); err != nil {
			t.Fatalf("bootstrapCertMinerSet(GenesisBootstrap): %v", err)
		}
		if err := dbm.ForceFlush(); err != nil {
			t.Fatal(err)
		}
		genesisSet := certTr.GetGenesisMinerSet()
		if len(genesisSet) != len(peers) {
			t.Fatalf("genesis cert set len=%d want %d", len(genesisSet), len(peers))
		}
		for _, p := range peers {
			m := genesisSet[uint32(p.Index)]
			if m == nil || !bytes.Equal(m.PubKey, p.BLS12381PublicKey) {
				t.Fatalf("KeyCertMinerSet(0) slot %d pubkey mismatch", p.Index)
			}
		}
		if rawSet, err := dbm.Get(keys.KeyCertMinerSet(0)); err != nil || len(rawSet) == 0 {
			t.Fatalf("KeyCertMinerSet(0) not persisted: err=%v", err)
		}
		                                                                                                                 
		restartedTr := certchain.NewTracker(certchain.DefaultConfig())
		restartedTr.SetStore(dbm)
		restoredSet := restartedTr.GetGenesisMinerSet()
		if len(restoredSet) != len(peers) {
			t.Fatalf("restarted genesis cert set len=%d want %d", len(restoredSet), len(peers))
		}
		for _, p := range peers {
			m := restoredSet[uint32(p.Index)]
			if m == nil || !bytes.Equal(m.PubKey, p.BLS12381PublicKey) {
				t.Fatalf("restarted KeyCertMinerSet(0) slot %d pubkey mismatch", p.Index)
			}
		}

		                                                                                                      
		lateSnaps, err := buildTrustedGenesisCertMinerSet(peers, genesisCfg)
		if err != nil {
			t.Fatalf("buildTrustedGenesisCertMinerSet(native BLS12-381): %v", err)
		}
		if len(lateSnaps) != len(peers) {
			t.Fatalf("latejoin snaps len=%d want %d", len(lateSnaps), len(peers))
		}
		for i, snap := range lateSnaps {
			if !bytes.Equal(snap.PubKey, peers[i].BLS12381PublicKey) {
				t.Fatalf("latejoin snap[%d] pubkey mismatch", i)
			}
		}
	})

	t.Run("legacy_51025_genesis_remains_byte_identical_even_with_optional_bls12381", func(t *testing.T) {
		const chainID uint64 = protocol.ProductionChainID
		prevChain := pb.GetDefaultChainID()
		pb.SetDefaultChainID(chainID)
		t.Cleanup(func() { pb.SetDefaultChainID(prevChain) })

		peersWithOptional := make([]PeerInfo, 3)
		peersWithout := make([]PeerInfo, 3)
		for i := range peersWithOptional {
			p := testPeerWithIdentity(t, 40+i, true)
			p.Port = strconv.Itoa(6000 + i)
			p.AdvertiseAddr = "198.51.100." + strconv.Itoa(40+i) + ":" + p.Port
			peersWithOptional[i] = p
			without := p
			without.BLS12381PublicKey = nil
			peersWithout[i] = without
		}

		genesisCfg := config.DefaultGenesisConfig()
		genesisCfg.ChainID = chainID
		genesisCfg.Alloc = map[string]config.GenesisAlloc{
			"default": {Balances: map[string]config.GenesisBalance{
				assetid.FB: {Balance: "1000000000", MinerLockedBalance: vm.MinMinerStake.String()},
			}},
		}
		frostCfg := config.DefaultFrostConfig()
		frostCfg.Enabled = false
		frostCfg.Chains = map[string]config.ChainFrostConfig{}

		seed := func(name string, peers []PeerInfo) (*db.Manager, []byte) {
			dbm, err := db.NewManager(filepath.Join(t.TempDir(), name), logs.NewNodeLogger(name, 0))
			if err != nil {
				t.Fatal(err)
			}
			dbm.InitWriteQueue(128, time.Hour)
			t.Cleanup(dbm.Close)
			node := &NodeInstance{
				ID: 0, Address: peers[0].Address, Port: peers[0].Port,
				AdvertiseAddr: peers[0].AdvertiseAddr, DBManager: dbm, NetworkChainID: chainID,
			}
			if err := registerPeersLocally(node, peers, genesisCfg, frostCfg); err != nil {
				t.Fatalf("seed %s: %v", name, err)
			}
			return dbm, dbm.GetStateFingerprint()
		}

		dbWith, fpWith := seed("with-opt", peersWithOptional)
		_, fpWithout := seed("without-opt", peersWithout)
		if !bytes.Equal(fpWith, fpWithout) {
			t.Fatalf("legacy 51025 H0 state fingerprint drifted when optional bls12381_public_key was present: %x != %x", fpWith, fpWithout)
		}
		for _, p := range peersWithOptional {
			acct, err := dbWith.GetAccount(p.Address)
			if err != nil || acct == nil {
				t.Fatalf("missing account %s: %v", p.Address, err)
			}
			if len(acct.GetPublicKeys().GetKeys()[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)]) != 0 {
				t.Fatalf("legacy 51025 H0 account %s unexpectedly wrote Keys[8]", p.Address)
			}
			if raw, err := dbWith.Get(keys.KeyMinerBLS12381PublicKeyOwner(p.BLS12381PublicKey)); err == nil && len(raw) > 0 {
				t.Fatalf("legacy 51025 H0 unexpectedly wrote BLS12-381 owner key for %s", p.Address)
			}
		}
		snaps, err := buildTrustedGenesisCertMinerSet(peersWithOptional, genesisCfg)
		if err != nil {
			t.Fatal(err)
		}
		for i, snap := range snaps {
			if !bytes.Equal(snap.PubKey, peersWithOptional[i].BLSPublicKey) {
				t.Fatalf("legacy 51025 cert anchor[%d] must stay BN256", i)
			}
		}
	})
}
