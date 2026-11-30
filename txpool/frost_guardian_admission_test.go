package txpool

import (
	"testing"
	"time"

	"dex/frost/chain"
	"dex/frost/chain/btc"
	"dex/keys"
	"dex/pb"
	"dex/utils"
	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
	"google.golang.org/protobuf/proto"
)

func TestGuardianSignatureTxPoolAdmissionAndAntiSpam(t *testing.T) {
	pool := newAdmissionPool(t, nil, "")

	op, _ := btcec.PrivKeyFromBytes([]byte{23})
	guard, _ := btcec.PrivKeyFromBytes([]byte{31})
	attacker, _ := btcec.PrivKeyFromBytes([]byte{99})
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
		WithdrawIDs: []string{"txpool-guard-w1"},
		Inputs:      []btc.TxInput{{TxID: txID, Vout: 0, Amount: 125000, Sequence: btc.DefaultSequence, SpendScript: leaf, ControlBlock: control}},
		Outputs:     []btc.TxOutput{{Address: "tb1pdpd76eytdcdwnm62uuxve403srq0dtcls0uj488wjjy4z4lfm25sdwatf0", Amount: 124000}},
	}
	tplData, err := template.ToJSON()
	if err != nil {
		t.Fatal(err)
	}
	sighashes, err := template.ComputeTaprootSighash([][]byte{script}, btc.SighashDefault)
	if err != nil {
		t.Fatal(err)
	}
	jobID := chain.ComputeWithdrawJobID("btc", "BTC", 0, 1, template.TemplateHash(), 1)
	putProto := func(k string, m proto.Message) {
		raw, e := proto.Marshal(m)
		if e != nil {
			t.Fatal(e)
		}
		pool.dbManager.EnqueueSet(k, string(raw))
	}
	putProto(keys.KeyFrostVaultConfig("btc", 0), &pb.FrostVaultConfig{Chain: "btc", AuthorityProtocol: 3, DepositDexChainId: 1, VaultCount: 1, SignAlgo: chain.SignAlgoBTC, GuardianPubkey: guardKey})
	putProto(keys.KeyFrostVaultState("btc", 0), &pb.FrostVaultState{Chain: "btc", VaultId: 0, KeyEpoch: 1, Status: "ACTIVE", SignAlgo: chain.SignAlgoBTC, GroupPubkey: opKey, CommitteeMembers: []string{"a", "b", "c", "d"}})
	putProto(keys.KeyFrostWithdrawJob(jobID), &pb.FrostWithdrawJobState{JobId: jobID, Chain: "btc", Asset: "BTC", VaultId: 0, KeyEpoch: 1, WithdrawIds: template.WithdrawIDs, FirstSeq: 1, LastSeq: 1, Status: "CLAIMED", ClaimHeight: 10, TemplateData: tplData, TemplateHash: template.TemplateHash()})
	putProto(keys.KeyFrostBtcUtxo(0, txID, 0), &pb.FrostUtxo{Txid: txID, Vout: 0, VaultId: 0, Amount: "125000", ScriptPubkey: script})
	pool.dbManager.EnqueueSet(keys.KeyFrostBtcLockedUtxo(0, txID, 0), jobID)
	if err := pool.dbManager.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	makeTx := func(key *btcec.PrivateKey) *pb.AnyTx {
		sig, e := schnorr.Sign(key, sighashes[0])
		if e != nil {
			t.Fatal(e)
		}
		g := &pb.FrostGuardianSignatureTx{
			Base:         &pb.BaseMessage{ChainId: 1, Fee: "0"},
			Chain:        "btc",
			VaultId:      0,
			KeyEpoch:     1,
			JobId:        jobID,
			TemplateHash: template.TemplateHash(),
			Signatures:   [][]byte{sig.Serialize()},
		}
		anyTx := &pb.AnyTx{Content: &pb.AnyTx_FrostGuardianSignatureTx{FrostGuardianSignatureTx: g}}
		g.Base.TxId = anyTx.GenerateTxID()
		return anyTx
	}

	                                                                        
	if err := pool.StoreAnyTx(makeTx(attacker)); err == nil {
		t.Fatal("forged guardian signature was admitted to txpool")
	}
	if pool.PendingLen() != 0 {
		t.Fatalf("forged tx polluted pending pool: len=%d", pool.PendingLen())
	}

	                                                              
	validTx := makeTx(guard)
	if err := pool.StoreAnyTx(validTx); err != nil {
		t.Fatalf("authentic guardian signature rejected: %v", err)
	}
	if !pool.HasTransaction(validTx.GetTxId()) || pendingAnyTxPriority(validTx) != 0 {
		t.Fatalf("authentic guardian tx missing or wrong priority")
	}

	                                                                                        
	dupTx := makeTx(guard)
	if dupTx.GetTxId() != validTx.GetTxId() {
		if err := pool.StoreAnyTx(dupTx); err == nil {
			t.Fatal("duplicate pending guardian signature for same intent was admitted")
		}
	}

	                                                                                       
	stateKey := keys.KeyFrostGuardianSignature("btc", 0, 1, jobID, template.TemplateHash())
	putProto(stateKey, &pb.FrostGuardianSignatureState{Chain: "btc", VaultId: 0, KeyEpoch: 1, JobId: jobID, TemplateHash: template.TemplateHash()})
	if err := pool.dbManager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	pool.maintainPending(time.Now())
	if pool.HasTransaction(validTx.GetTxId()) {
		t.Fatal("committed guardian tx was not evicted by maintenance")
	}
	if err := pool.StoreAnyTx(makeTx(guard)); err == nil {
		t.Fatal("already-committed guardian intent was re-admitted")
	}
}
