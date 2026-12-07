package handlers

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"

	"dex/frost/chain"
	"dex/frost/chain/evm"
	"dex/frost/core/curve"
	"dex/frost/guardian"
	"dex/keys"
	"dex/pb"
	"dex/protocol"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
	"google.golang.org/protobuf/proto"
)

func testV3BN128Pub(seed int64) []byte {
	g := curve.NewBN256Group()
	p := g.ScalarBaseMult(big.NewInt(seed))
	if p.Y.Cmp(new(big.Int).Rsh(g.Modulus(), 1)) > 0 {
		p.Y.Sub(g.Modulus(), p.Y)
	}
	return g.SerializePoint(p)
}

func testV4SecpPub(seed int64) []byte {
	d := big.NewInt(seed)
	for {
		b := make([]byte, 32)
		d.FillBytes(b)
		priv, _ := btcec.PrivKeyFromBytes(b)
		pub := schnorr.SerializePubKey(priv.PubKey())
		if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(pub); err == nil {
			return pub
		}
		d.Add(d, big.NewInt(1))
	}
}

func TestHandleFrostGuardianIntentV3AndV4Dispatch(t *testing.T) {
	hm, dbm := newFrostQueryTestHandler(t)
	defer dbm.Close()
	if err := hm.BindFrostGuardianNetwork(51025); err != nil {
		t.Fatal(err)
	}

	v3Guard := testV3BN128Pub(17)
	v3OldOp := testV3BN128Pub(19)
	v3NewOp := testV3BN128Pub(23)
	v4Guard := testV4SecpPub(31)
	v4OldOp := testV4SecpPub(37)
	v4NewOp := testV4SecpPub(43)

	const (
		v3Contract = "0x1111111111111111111111111111111111111111"
		v4Contract = "0x4444444444444444444444444444444444444444"
	)

	cfg := &pb.FrostVaultConfig{
		Chain:             "eth",
		VaultCount:        2,
		EvmChainId:        1,
		AuthorityProtocol: protocol.AuthorityProtocolV3,
		DepositDexChainId: 51025,
		SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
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
	enqueueProto(t, dbm, keys.KeyFrostVaultConfig("eth", 0), cfg)

	migV3, _, err := evm.BuildMigrationTemplateV2(evm.MigrationV2Params{
		Chain: "eth", ChainID: 1, DexChainID: 51025, ContractAddr: v3Contract,
		VaultID: 0, OldEpoch: 1, NewEpoch: 2, NewGroupPubkey: v3NewOp, GuardianPubkey: v3Guard, FrozenNextBatchSeq: "1",
	})
	if err != nil {
		t.Fatal(err)
	}
	migV4, _, err := evm.BuildMigrationTemplateV4(evm.MigrationV2Params{
		Chain: "eth", ChainID: 1, DexChainID: 51025, ContractAddr: v4Contract,
		VaultID: 1, OldEpoch: 1, NewEpoch: 2, NewGroupPubkey: v4NewOp, GuardianPubkey: v4Guard, FrozenNextBatchSeq: "1",
	})
	if err != nil {
		t.Fatal(err)
	}

	committee := []string{"m1", "m2", "m3", "m4"}
	seedMigration := func(vaultID uint32, algo pb.SignAlgo, authProto uint32, oldOp, newOp []byte, mig *chain.TemplateResult) {
		migID := chain.MigrationID("eth", vaultID, 2)
		enqueueProto(t, dbm, keys.KeyFrostVaultState("eth", vaultID), &pb.FrostVaultState{
			Chain: "eth", VaultId: vaultID, KeyEpoch: 1, Status: "ACTIVE",
			SignAlgo: algo, GroupPubkey: oldOp, CommitteeMembers: committee,
		})
		enqueueProto(t, dbm, keys.KeyFrostVaultTransition("eth", vaultID, 2), &pb.VaultTransitionState{
			Chain: "eth", VaultId: vaultID, EpochId: 2, SignAlgo: algo,
			DkgStatus: "KEY_READY", Lifecycle: "DRAINING", MigrationStatus: "INTENT_FINALIZED",
			MigrationJobId: migID, MigrationTemplateHash: mig.TemplateHash, MigrationIntentHash: mig.SigHashes[0],
			OldGroupPubkey: oldOp, NewGroupPubkey: newOp,
			OldCommitteeMembers: committee, NewCommitteeMembers: committee,
		})
		enqueueProto(t, dbm, keys.KeyFrostVaultMigration("eth", vaultID, 2), &pb.FrostVaultMigrationState{
			MigrationId: migID, Chain: "eth", VaultId: vaultID, OldEpoch: 1, NewEpoch: 2,
			OldGroupPubkey: oldOp, NewGroupPubkey: newOp, TemplateHash: mig.TemplateHash, TemplateData: mig.TemplateData,
			IntentHash: mig.SigHashes[0], AuthorityProtocol: authProto, FrozenNextBatchSeq: "1", Status: "INTENT_FINALIZED",
		})
	}
	seedMigration(0, pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, protocol.AuthorityProtocolV3, v3OldOp, v3NewOp, migV3)
	seedMigration(1, pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, protocol.AuthorityProtocolV4, v4OldOp, v4NewOp, migV4)
	if err := dbm.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	checkIntent := func(vaultID uint32, jobID string, tplHash []byte, wantAlgo pb.SignAlgo, wantPub []byte) {
		t.Helper()
		body, _ := json.Marshal(guardian.Request{
			Chain: "eth", VaultID: vaultID, Epoch: 1, JobID: jobID, TemplateHash: tplHash,
		})
		rec := httptest.NewRecorder()
		hm.HandleFrostGuardianIntent(rec, httptest.NewRequest(http.MethodPost, "/frost/guardian/intent", bytes.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("vault=%d status=%d body=%s", vaultID, rec.Code, rec.Body.String())
		}
		var intent guardian.Intent
		if err := json.NewDecoder(rec.Body).Decode(&intent); err != nil {
			t.Fatal(err)
		}
		if pb.SignAlgo(intent.SignAlgo) != wantAlgo {
			t.Fatalf("vault=%d algo=%v want=%v", vaultID, pb.SignAlgo(intent.SignAlgo), wantAlgo)
		}
		if !bytes.Equal(intent.PublicKey, wantPub) {
			t.Fatalf("vault=%d guardian pubkey mismatch: got=%x want=%x", vaultID, intent.PublicKey, wantPub)
		}
		if len(intent.Messages) != 1 || len(intent.Messages[0]) != 32 {
			t.Fatalf("vault=%d unexpected messages=%d", vaultID, len(intent.Messages))
		}
	}

	checkIntent(0, chain.MigrationID("eth", 0, 2), migV3.TemplateHash, pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, v3Guard)
	checkIntent(1, chain.MigrationID("eth", 1, 2), migV4.TemplateHash, pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, v4Guard)
}

func TestHandleFrostVaultFundsExposesSweptInBalance(t *testing.T) {
	hm, dbm := newFrostQueryTestHandler(t)
	defer dbm.Close()

	dbm.EnqueueSet(keys.KeyFrostVaultAvailableBalance("eth", "usdt", 0), "1000")
	dbm.EnqueueSet(keys.KeyFrostVaultFundsLedger("eth", "usdt", 0), "1000")
	dbm.EnqueueSet(keys.KeyFrostVaultAvailableBalance("eth", "usdt", 1), "9500")
	dbm.EnqueueSet(keys.KeyFrostVaultFundsLedger("eth", "usdt", 1), "9500")
	dbm.EnqueueSet(keys.KeyFrostVaultSweepIn("eth", "usdt", 1), "1234560000")
	if err := dbm.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	hm.HandleFrostVaultFunds(rec, httptest.NewRequest(http.MethodGet, "/frost/vault/funds?chain=eth", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp FrostVaultFundsResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Funds) != 2 {
		t.Fatalf("funds len=%d want 2 (%+v)", len(resp.Funds), resp.Funds)
	}
	byVault := map[uint32]FrostVaultFundItem{}
	for _, item := range resp.Funds {
		byVault[item.VaultID] = item
	}
	if byVault[0].SweptInBalance != "" || byVault[0].AvailableBalance != "1000" {
		t.Fatalf("unexpected vault 0 fund item: %+v", byVault[0])
	}
	if byVault[1].SweptInBalance != "1234560000" || byVault[1].AvailableBalance != "9500" {
		t.Fatalf("unexpected vault 1 fund item: %+v", byVault[1])
	}
}

func TestHandleGetVaultConfigAndVaultListV4Specs(t *testing.T) {
	hm, dbm := newFrostQueryTestHandler(t)
	defer dbm.Close()

	v3Guard := testV3BN128Pub(11)
	v4Guard := testV4SecpPub(29)
	const (
		v3Contract = "0x1111111111111111111111111111111111111111"
		v4Contract = "0x4444444444444444444444444444444444444444"
	)

	cfg := &pb.FrostVaultConfig{
		Chain:             "eth",
		VaultCount:        2,
		CommitteeSize:     4,
		ThresholdRatio:    0.67,
		EvmChainId:        1,
		AuthorityProtocol: protocol.AuthorityProtocolV3,
		DepositDexChainId: 51025,
		SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
		GuardianPubkey:    v3Guard,
		VaultRefs:         []string{v3Contract, v4Contract},
		VaultSpecs: []*pb.FrostVaultSpec{
			{
				VaultId:             0,
				SignAlgo:            pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
				AuthorityProtocol:   protocol.AuthorityProtocolV3,
				GuardianPubkey:      v3Guard,
				VaultRef:            v3Contract,
				DepositPolicy:       pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED,
				DepositCutoffHeight: 500,
				SweepActivateHeight: 600,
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
	enqueueProto(t, dbm, keys.KeyFrostVaultConfig("eth", 0), cfg)
	enqueueProto(t, dbm, keys.KeyFrostVaultState("eth", 0), &pb.FrostVaultState{
		Chain: "eth", VaultId: 0, KeyEpoch: 3, Status: "DRAINING_OUT",
		SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, GroupPubkey: testV3BN128Pub(13),
	})
	enqueueProto(t, dbm, keys.KeyFrostVaultState("eth", 1), &pb.FrostVaultState{
		Chain: "eth", VaultId: 1, KeyEpoch: 1, Status: "ACTIVE",
		SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, GroupPubkey: testV4SecpPub(53),
	})
	if err := dbm.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	                                                                       
	pbCfgRec := httptest.NewRecorder()
	hm.HandleGetVaultConfig(pbCfgRec, httptest.NewRequest(http.MethodGet, "/frost/vault/config?chain=eth", nil))
	if pbCfgRec.Code != http.StatusOK || pbCfgRec.Header().Get("Content-Type") != "application/x-protobuf" {
		t.Fatalf("config protobuf status=%d ct=%s", pbCfgRec.Code, pbCfgRec.Header().Get("Content-Type"))
	}
	var gotCfg pb.FrostVaultConfig
	if err := proto.Unmarshal(pbCfgRec.Body.Bytes(), &gotCfg); err != nil {
		t.Fatal(err)
	}
	if len(gotCfg.VaultSpecs) != 2 || gotCfg.VaultSpecs[1].AuthorityProtocol != protocol.AuthorityProtocolV4 {
		t.Fatalf("unexpected protobuf vault specs: %+v", gotCfg.VaultSpecs)
	}

	                                                           
	jsonCfgRec := httptest.NewRecorder()
	hm.HandleGetVaultConfig(jsonCfgRec, httptest.NewRequest(http.MethodGet, "/frost/vault/config?chain=eth&format=json", nil))
	if jsonCfgRec.Code != http.StatusOK {
		t.Fatalf("config json status=%d body=%s", jsonCfgRec.Code, jsonCfgRec.Body.String())
	}
	var cfgJSON frostVaultConfigJSON
	if err := json.NewDecoder(jsonCfgRec.Body).Decode(&cfgJSON); err != nil {
		t.Fatal(err)
	}
	if len(cfgJSON.VaultSpecs) != 2 ||
		cfgJSON.VaultSpecs[0].AuthorityProtocol != 3 ||
		cfgJSON.VaultSpecs[0].DepositPolicy != "VAULT_DEPOSIT_CLOSED" ||
		cfgJSON.VaultSpecs[0].VaultRef != v3Contract ||
		cfgJSON.VaultSpecs[1].AuthorityProtocol != 4 ||
		cfgJSON.VaultSpecs[1].SignAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM.String() ||
		cfgJSON.VaultSpecs[1].GuardianPubkey != hex.EncodeToString(v4Guard) ||
		cfgJSON.VaultSpecs[1].VaultRef != v4Contract {
		t.Fatalf("unexpected config json: %+v", cfgJSON)
	}

	                                                 
	pbListRec := httptest.NewRecorder()
	hm.HandleFrostVaultList(pbListRec, httptest.NewRequest(http.MethodGet, "/frost/vault/list", nil))
	if pbListRec.Code != http.StatusOK || pbListRec.Header().Get("Content-Type") != "application/x-protobuf" {
		t.Fatalf("list protobuf status=%d ct=%s", pbListRec.Code, pbListRec.Header().Get("Content-Type"))
	}
	var pbList pb.FrostVaultStateList
	if err := proto.Unmarshal(pbListRec.Body.Bytes(), &pbList); err != nil || len(pbList.States) != 2 {
		t.Fatalf("list protobuf decode err=%v len=%d", err, len(pbList.States))
	}

	                                                                                                                                  
	req := httptest.NewRequest(http.MethodGet, "/frost/vault/list", nil)
	req.Header.Set("Accept", "application/json")
	jsonListRec := httptest.NewRecorder()
	hm.HandleFrostVaultList(jsonListRec, req)
	if jsonListRec.Code != http.StatusOK {
		t.Fatalf("list json status=%d body=%s", jsonListRec.Code, jsonListRec.Body.String())
	}
	var listJSON frostVaultListJSONResponse
	if err := json.NewDecoder(jsonListRec.Body).Decode(&listJSON); err != nil {
		t.Fatal(err)
	}
	if len(listJSON.Vaults) != 2 || len(listJSON.VaultSpecs["eth"]) != 2 {
		t.Fatalf("unexpected vault list json: %+v", listJSON)
	}
	byID := map[uint32]frostVaultListItemJSON{}
	for _, v := range listJSON.Vaults {
		byID[v.VaultID] = v
	}
	if byID[0].AuthorityProtocol != 3 || byID[0].SignAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128.String() || byID[0].DepositPolicy != "VAULT_DEPOSIT_CLOSED" || byID[0].VaultRef != v3Contract {
		t.Fatalf("unexpected vault 0 item: %+v", byID[0])
	}
	if byID[1].AuthorityProtocol != 4 || byID[1].SignAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM.String() || byID[1].DepositPolicy != "VAULT_DEPOSIT_OPEN" || byID[1].VaultRef != v4Contract {
		t.Fatalf("unexpected vault 1 item: %+v", byID[1])
	}
}
