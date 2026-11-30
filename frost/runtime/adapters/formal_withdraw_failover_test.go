package adapters

import (
	"fmt"
	"testing"

	"dex/frost/chain"
	"dex/frost/chain/btc"
	"dex/frost/guardian"
	"dex/frost/runtime"
	"dex/frost/runtime/types"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/utils"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
	"google.golang.org/protobuf/proto"
)

type formalNetworkDB struct {
	values                map[string][]byte
	reads, scans, batches int
}

func (d *formalNetworkDB) Get(k string) ([]byte, error) { d.reads++; return d.values[k], nil }
func (d *formalNetworkDB) Scan(string) (map[string][]byte, error) {
	d.scans++
	return nil, fmt.Errorf("unexpected scan")
}
func (d *formalNetworkDB) GetKVs(ks []string) (map[string][]byte, error) {
	d.batches++
	out := map[string][]byte{}
	for _, k := range ks {
		if v, ok := d.values[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func formalBTCNetworkDB(t *testing.T, deposit uint64) (*formalNetworkDB, guardian.Request, string) {
	t.Helper()
	db := &formalNetworkDB{values: map[string][]byte{}}
	put := func(k string, v proto.Message) {
		b, e := proto.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		db.values[k] = b
	}
	op, _ := btcec.PrivKeyFromBytes([]byte{23})
	guard, _ := btcec.PrivKeyFromBytes([]byte{31})
	opKey, guardKey := schnorr.SerializePubKey(op.PubKey()), schnorr.SerializePubKey(guard.PubKey())
	script, leaf, control, e := utils.BuildDualCustodyTaproot(opKey, guardKey)
	if e != nil {
		t.Fatal(e)
	}
	const txID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	template := &btc.BTCTemplate{Version: 2, VaultID: 0, KeyEpoch: 3, WithdrawIDs: []string{"formal-network-withdraw"},
		Inputs:  []btc.TxInput{{TxID: txID, Vout: 0, Amount: 125000, Sequence: btc.DefaultSequence, SpendScript: leaf, ControlBlock: control}},
		Outputs: []btc.TxOutput{{Address: "tb1pdpd76eytdcdwnm62uuxve403srq0dtcls0uj488wjjy4z4lfm25sdwatf0", Amount: 124000}}}
	data, e := template.ToJSON()
	if e != nil {
		t.Fatal(e)
	}
	id := chain.ComputeWithdrawJobID("btc", "BTC", 0, 1, template.TemplateHash(), 3)
	put(keys.KeyFrostVaultConfig("btc", 0), &pb.FrostVaultConfig{Chain: "btc", AuthorityProtocol: 3, DepositDexChainId: deposit, VaultCount: 1, SignAlgo: chain.SignAlgoBTC, GuardianPubkey: guardKey})
	put(keys.KeyFrostVaultState("btc", 0), &pb.FrostVaultState{Chain: "btc", VaultId: 0, KeyEpoch: 3, Status: "ACTIVE", SignAlgo: chain.SignAlgoBTC, GroupPubkey: opKey, CommitteeMembers: []string{"a", "b", "c", "d"}})
	put(keys.KeyFrostWithdrawJob(id), &pb.FrostWithdrawJobState{JobId: id, Chain: "btc", Asset: "BTC", VaultId: 0, KeyEpoch: 3, WithdrawIds: template.WithdrawIDs, FirstSeq: 1, LastSeq: 1, Status: "CLAIMED", ClaimHeight: 100, TemplateData: data, TemplateHash: template.TemplateHash()})
	put(keys.KeyFrostBtcUtxo(0, txID, 0), &pb.FrostUtxo{Txid: txID, Vout: 0, VaultId: 0, Amount: "125000", ScriptPubkey: script})
	db.values[keys.KeyFrostBtcLockedUtxo(0, txID, 0)] = []byte(id)
	db.values[keys.KeyLatestHeight()] = []byte(fmt.Sprint(100 + chain.WithdrawCoordinatorRoundBlocks + 10))
	sessionID, e := chain.WithdrawSigningSessionID(id, 1)
	if e != nil {
		t.Fatal(e)
	}
	return db, guardian.Request{Chain: "btc", VaultID: 0, Epoch: 3, JobID: sessionID, TemplateHash: template.TemplateHash()}, id
}

func TestFormalWithdrawFailoverRealAdapterGuardianNetworkBinding(t *testing.T) {
	for _, network := range []uint64{0, 50120, 51025, 99999} {
		for _, deposit := range []uint64{0, 50120, 51025, 99999} {
			t.Run(fmt.Sprintf("network=%d/deposit=%d", network, deposit), func(t *testing.T) {
				db, request, canonical := formalBTCNetworkDB(t, deposit)
				reader := NewNetworkStateDBReader(db, network)
				for i := 0; i < 20; i++ {
					if types.NetworkChainID(reader) != network {
						t.Fatal("adapter invented/lost chain ID")
					}
				}
				if db.reads != 0 || db.batches != 0 || db.scans != 0 {
					t.Fatal("immutable identity performed DB IO")
				}
				wantFailover := network == protocol.Local20ChainID || network == protocol.ProductionChainID
				if _, err := runtime.ResolveGuardianIntent(reader, request); (err == nil) != wantFailover {
					t.Fatalf("actual adapter new session network=%d deposit=%d want=%t err=%v", network, deposit, wantFailover, err)
				}
				request.JobID = canonical
				wantLegacy := network == 99999
				if _, err := runtime.ResolveGuardianIntent(reader, request); (err == nil) != wantLegacy {
					t.Fatalf("actual adapter legacy session network=%d deposit=%d want=%t err=%v", network, deposit, wantLegacy, err)
				}
				request.JobID, _ = chain.WithdrawSigningSessionID(canonical, 1)
				if _, err := runtime.ResolveGuardianIntent(NewStateDBReader(db), request); err == nil {
					t.Fatal("legacy unbound adapter inferred failover chain from deposit domain")
				}
				request.JobID = canonical
				if _, err := runtime.ResolveGuardianIntent(NewStateDBReader(db), request); err == nil {
					t.Fatal("legacy unbound adapter admitted legacy session without bound network")
				}
				if types.NetworkChainID(reader) != network || db.scans != 0 {
					t.Fatal("query mutated identity or scanned state")
				}
			})
		}
	}
}
