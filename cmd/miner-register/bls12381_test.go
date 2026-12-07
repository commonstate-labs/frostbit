package main

import (
	"bytes"
	"encoding/base64"
	"path/filepath"
	"strings"
	"testing"

	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/utils"
	"dex/vm"

	"google.golang.org/protobuf/proto"
)

func TestBuildMinerRegistrationTxByBLS12381Phase(t *testing.T) {
	const (
		chainID uint64 = 51983
		phaseA  uint64 = 10
		hCut    uint64 = 20
	)
	defer protocol.SetBLS12381ScheduleForTest(chainID, phaseA, hCut)()

	km := utils.NewKeyManager()
	if err := km.InitKey("0000000000000000000000000000000000000000000000000000000000000009"); err != nil {
		t.Fatal(err)
	}
	addr := km.GetAddress()
	endpoint := "203.0.113.21:6000"

	                                                                      
	preTx, _, err := buildMinerRegistrationTx(km, addr, 1, chainID, phaseA-1, "3200000000", addr, endpoint, "1000")
	if err != nil {
		t.Fatalf("Pre-Phase A build: %v", err)
	}
	if err := txverify.Verify(preTx, chainID); err != nil {
		t.Fatalf("Pre-Phase A txverify: %v", err)
	}
	preMiner := preTx.GetMinerTx()
	if len(preMiner.BlsPublicKey) == 0 || len(preMiner.BlsProof) == 0 {
		t.Fatal("Pre-Phase A missing BN256 key/proof")
	}
	if len(preMiner.Bls12381PublicKey) != 0 || len(preMiner.Bls12381Proof) != 0 {
		t.Fatal("Pre-Phase A unexpectedly attached BLS12-381 fields")
	}

	                                   
	phaseATx, _, err := buildMinerRegistrationTx(km, addr, 2, chainID, phaseA, "3200000000", addr, endpoint, "1000")
	if err != nil {
		t.Fatalf("Phase A build: %v", err)
	}
	if err := txverify.Verify(phaseATx, chainID); err != nil {
		t.Fatalf("Phase A txverify: %v", err)
	}
	paMiner := phaseATx.GetMinerTx()
	if len(paMiner.BlsPublicKey) == 0 || len(paMiner.BlsProof) == 0 {
		t.Fatal("Phase A missing BN256 key/proof")
	}
	if !bytes.Equal(paMiner.Bls12381PublicKey, km.GetBLS12381PublicKeyBytes()) {
		t.Fatal("Phase A BLS12-381 public key mismatch")
	}
	if err := utils.VerifyBLS12381PoP(chainID, addr, km.PublicKeyBytes(), paMiner.Bls12381PublicKey, paMiner.Bls12381Proof); err != nil {
		t.Fatalf("Phase A BLS12-381 PoP invalid: %v", err)
	}

	                                                            
	phaseBTx, _, err := buildMinerRegistrationTx(km, addr, 3, chainID, hCut+1, "3200000000", addr, endpoint, "1000")
	if err != nil {
		t.Fatalf("Phase B build: %v", err)
	}
	if err := txverify.Verify(phaseBTx, chainID); err != nil {
		t.Fatalf("Phase B txverify: %v", err)
	}
	pbMiner := phaseBTx.GetMinerTx()
	if len(pbMiner.BlsPublicKey) != 0 || len(pbMiner.BlsProof) != 0 {
		t.Fatal("Phase B should omit legacy BN256 fields")
	}
	if !bytes.Equal(pbMiner.Bls12381PublicKey, km.GetBLS12381PublicKeyBytes()) {
		t.Fatal("Phase B BLS12-381 public key mismatch")
	}
	if err := utils.VerifyBLS12381PoP(chainID, addr, km.PublicKeyBytes(), pbMiner.Bls12381PublicKey, pbMiner.Bls12381Proof); err != nil {
		t.Fatalf("Phase B BLS12-381 PoP invalid: %v", err)
	}
}

func TestBuildAndValidateBLS12381RegisterInfoTx(t *testing.T) {
	const (
		chainID uint64 = 51984
		phaseA  uint64 = 10
		hCut    uint64 = 20
	)
	defer protocol.SetBLS12381ScheduleForTest(chainID, phaseA, hCut)()

	km := utils.NewKeyManager()
	if err := km.InitKey("000000000000000000000000000000000000000000000000000000000000000a"); err != nil {
		t.Fatal(err)
	}
	addr := km.GetAddress()
	endpoint := "203.0.113.88:6000"

	anyTx, txID, err := buildMinerBLS12381InfoTx(km, addr, 5, chainID, endpoint, "1000")
	if err != nil {
		t.Fatalf("buildMinerBLS12381InfoTx: %v", err)
	}
	if err := txverify.Verify(anyTx, chainID); err != nil {
		t.Fatalf("txverify: %v", err)
	}
	mtx := anyTx.GetMinerInfoTx()
	if mtx.Endpoint != endpoint || !bytes.Equal(mtx.Bls12381PublicKey, km.GetBLS12381PublicKeyBytes()) {
		t.Fatalf("unexpected MinerInfoTx: %+v", mtx)
	}
	if err := utils.VerifyBLS12381PoP(chainID, addr, km.PublicKeyBytes(), mtx.Bls12381PublicKey, mtx.Bls12381Proof); err != nil {
		t.Fatalf("PoP verify: %v", err)
	}

	                                                                           
	bnPub, err := km.BLSPublicKeyBytes()
	if err != nil {
		t.Fatal(err)
	}
	acctRaw, err := proto.Marshal(&pb.Account{
		Address: addr, RewardAddress: addr, IsMiner: true, Ip: endpoint, Nonce: 5,
		PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
			int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2):        bnPub,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	mtx.Base.ExecutedHeight = phaseA
	state := map[string][]byte{keys.KeyAccount(addr): acctRaw}
	sv := vm.NewStateView(func(k string) ([]byte, error) { return state[k], nil }, nil)
	ws, rc, err := (&vm.MinerInfoTxHandler{}).DryRun(anyTx, sv)
	if err != nil || rc == nil || rc.Status != "SUCCEED" || len(ws) != 2 {
		t.Fatalf("VM MinerInfoTxHandler DryRun failed: ws=%d rc=%+v err=%v", len(ws), rc, err)
	}

	                                             
	mtx.Base.ExecutedHeight = 0
	raw, err := proto.Marshal(anyTx)
	if err != nil {
		t.Fatal(err)
	}
	attempt := registrationAttempt{
		Version: 1, Kind: "bls12381_register", Address: addr, Endpoint: endpoint,
		Fee: "1000", ChainID: chainID, Nonce: 5, TxID: txID,
		RawTx: base64.StdEncoding.EncodeToString(raw), CreatedAt: "2026-12-07T00:00:00Z",
	}
	path := filepath.Join(t.TempDir(), "bls12381-register.json")
	if err := writeRegistrationAttempt(path, attempt); err != nil {
		t.Fatal(err)
	}
	if _, err := guardBLS12381RegisterAttempt(path, addr, endpoint, "1000", false); err == nil || !strings.Contains(err.Error(), "unresolved tx_id="+txID) {
		t.Fatalf("unresolved attempt did not block new submit: %v", err)
	}
	prev, err := guardBLS12381RegisterAttempt(path, addr, endpoint, "1000", true)
	if err != nil || prev == nil {
		t.Fatalf("resubmit guard failed: %v", err)
	}
	gotRaw, err := validateRecordedBLS12381Register(*prev)
	if err != nil || !bytes.Equal(gotRaw, raw) {
		t.Fatalf("validateRecordedBLS12381Register failed: %v", err)
	}
	prev.Endpoint = "203.0.113.99:6000"
	if _, err := validateRecordedBLS12381Register(*prev); err == nil {
		t.Fatal("mutated endpoint intent was accepted")
	}
}
