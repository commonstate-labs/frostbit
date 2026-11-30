package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"dex/frost/chain"
	"dex/frost/chain/btc"
	"dex/frost/guardian"
	"dex/keys"
	"dex/pb"
	"dex/utils"
	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
	"google.golang.org/protobuf/proto"
)

func TestFrostGuardianPendingAndCanonicalIntentEndpoints(t *testing.T) {
	hm, dbm := newFrostQueryTestHandler(t)
	defer dbm.Close()

	                               
	rec := httptest.NewRecorder()
	hm.HandleFrostGuardianPending(rec, httptest.NewRequest(http.MethodGet, "/frost/guardian/pending", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unbound pending status=%d, want 503", rec.Code)
	}
	if err := hm.BindFrostGuardianNetwork(51025); err != nil {
		t.Fatal(err)
	}

	                                         
	op, _ := btcec.PrivKeyFromBytes([]byte{23})
	guard, _ := btcec.PrivKeyFromBytes([]byte{31})
	opKey, guardKey := schnorr.SerializePubKey(op.PubKey()), schnorr.SerializePubKey(guard.PubKey())
	script, leaf, control, err := utils.BuildDualCustodyTaproot(opKey, guardKey)
	if err != nil {
		t.Fatal(err)
	}
	const txID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	template := &btc.BTCTemplate{
		Version:     2,
		VaultID:     0,
		KeyEpoch:    1,
		WithdrawIDs: []string{"w-pending-1"},
		Inputs:      []btc.TxInput{{TxID: txID, Vout: 0, Amount: 125000, Sequence: btc.DefaultSequence, SpendScript: leaf, ControlBlock: control}},
		Outputs:     []btc.TxOutput{{Address: "tb1pdpd76eytdcdwnm62uuxve403srq0dtcls0uj488wjjy4z4lfm25sdwatf0", Amount: 124000}},
	}
	tplData, err := template.ToJSON()
	if err != nil {
		t.Fatal(err)
	}
	jobID := chain.ComputeWithdrawJobID("btc", "BTC", 0, 1, template.TemplateHash(), 1)
	putProto := func(k string, m proto.Message) {
		raw, e := proto.Marshal(m)
		if e != nil {
			t.Fatal(e)
		}
		dbm.EnqueueSet(k, string(raw))
	}
	putProto(keys.KeyFrostVaultConfig("btc", 0), &pb.FrostVaultConfig{Chain: "btc", AuthorityProtocol: 3, DepositDexChainId: 51025, VaultCount: 1, SignAlgo: chain.SignAlgoBTC, GuardianPubkey: guardKey})
	putProto(keys.KeyFrostVaultState("btc", 0), &pb.FrostVaultState{Chain: "btc", VaultId: 0, KeyEpoch: 1, Status: "ACTIVE", SignAlgo: chain.SignAlgoBTC, GroupPubkey: opKey, CommitteeMembers: []string{"a", "b", "c", "d"}})
	putProto(keys.KeyFrostWithdrawJob(jobID), &pb.FrostWithdrawJobState{JobId: jobID, Chain: "btc", Asset: "BTC", VaultId: 0, KeyEpoch: 1, WithdrawIds: template.WithdrawIDs, FirstSeq: 1, LastSeq: 1, Status: "CLAIMED", ClaimHeight: 10, TemplateData: tplData, TemplateHash: template.TemplateHash()})
	putProto(keys.KeyFrostBtcUtxo(0, txID, 0), &pb.FrostUtxo{Txid: txID, Vout: 0, VaultId: 0, Amount: "125000", ScriptPubkey: script})
	dbm.EnqueueSet(keys.KeyFrostBtcLockedUtxo(0, txID, 0), jobID)
	if err := dbm.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	                                                             
	rec = httptest.NewRecorder()
	hm.HandleFrostGuardianPending(rec, httptest.NewRequest(http.MethodGet, "/frost/guardian/pending", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("pending status=%d body=%s", rec.Code, rec.Body.String())
	}
	var pending guardian.PendingResponse
	if err := json.NewDecoder(rec.Body).Decode(&pending); err != nil {
		t.Fatal(err)
	}
	if pending.NetworkChainID != 51025 || len(pending.Requests) != 1 || pending.Requests[0].JobID != jobID {
		t.Fatalf("unexpected pending response: %+v", pending)
	}

	                                                                                             
	reqBody, _ := json.Marshal(pending.Requests[0])
	rec = httptest.NewRecorder()
	hm.HandleFrostGuardianIntent(rec, httptest.NewRequest(http.MethodPost, "/frost/guardian/intent", bytes.NewReader(reqBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("canonical intent status=%d body=%s", rec.Code, rec.Body.String())
	}
	var intent guardian.Intent
	if err := json.NewDecoder(rec.Body).Decode(&intent); err != nil {
		t.Fatal(err)
	}
	if len(intent.Messages) != 1 || !bytes.Equal(intent.PublicKey, guardKey) || intent.Request.JobID != jobID {
		t.Fatalf("unexpected canonical intent: %+v", intent)
	}
}
