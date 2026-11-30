package handlers

import (
	"bytes"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"dex/config"
	"dex/consensus"
	"dex/frost/runtime/roast"
	"dex/frost/security"
	"dex/keys"
	"dex/pb"
	"dex/types"
	"dex/utils"

	"github.com/btcsuite/btcd/btcec/v2"
	"google.golang.org/protobuf/proto"
)

type custodyGateCountingDB struct {
	*peerGateTestDB
	reads, scans int
	readError    bool
}

func (db *custodyGateCountingDB) Get(key string) ([]byte, error) {
	db.reads++
	if db.readError {
		return nil, errors.New("injected unavailable state")
	}
	return db.peerGateTestDB.Get(key)
}
func (db *custodyGateCountingDB) Scan(prefix string) (map[string][]byte, error) {
	db.scans++
	return db.peerGateTestDB.Scan(prefix)
}

type custodyGateFixture struct {
	t       *testing.T
	private *btcec.PrivateKey
	address string
	db      *custodyGateCountingDB
	pg      *PeerGate
	hm      *HandlerManager
	calls   int
	seq     uint64
}

func newCustodyGateFixture(t *testing.T) *custodyGateFixture {
	t.Helper()
	consensus.ClearNodePublicKeys()
	previous := GetFrostMsgVerifier()
	t.Cleanup(func() { SetFrostMsgVerifier(previous); consensus.ClearNodePublicKeys() })
	private, err := btcec.NewPrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	public := private.PubKey().SerializeCompressed()
	address, err := utils.AddressFromSecp256k1PubKey(public)
	if err != nil {
		t.Fatal(err)
	}
	f := &custodyGateFixture{t: t, private: private, address: address,
		db: &custodyGateCountingDB{peerGateTestDB: &peerGateTestDB{accounts: map[string]*pb.Account{
			address: {Address: address, IsMiner: false, Ip: "192.0.2.7:6000", PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): public}}},
		}, values: map[string][]byte{}}}}
	f.putVault(&pb.FrostVaultState{Chain: "eth", VaultId: 0, KeyEpoch: 1, Status: "ACTIVE", GroupPubkey: []byte("existing-group-key"), CommitteeMembers: []string{address, "b", "c", "d"}, CommitteeThreshold: 3})
	f.hm = newFrostHandlerTestManager(func(types.Message) error { f.calls++; return nil })
	cfg := config.DefaultPeerGateConfig()
	cfg.UnknownRPS, cfg.UnknownBurst = 10000, 10000
	cfg.TrustedRPS, cfg.TrustedBurst = 10000, 10000
	f.pg = NewPeerGate(cfg, f.hm.Logger)
	t.Cleanup(f.pg.Stop)
	f.pg.SetDeps(nil, f.db)
	f.hm.peerGate = f.pg
	SetFrostMsgVerifier(&FrostMsgVerifier{EnableSigVerify: true, EnableReplayGuard: true, ReplayGuard: security.NewSeqReplayGuard(10000), GetPublicKey: func(from string) (*ecdsa.PublicKey, error) {
		if from != address {
			return nil, fmt.Errorf("unexpected sender")
		}
		return private.PubKey().ToECDSA(), nil
	}})
	return f
}

func (f *custodyGateFixture) putVault(vault *pb.FrostVaultState) {
	f.t.Helper()
	raw, err := proto.Marshal(vault)
	if err != nil {
		f.t.Fatal(err)
	}
	f.db.values[keys.KeyFrostVaultState("eth", 0)] = raw
}

func (f *custodyGateFixture) envelope(kind string) *pb.FrostEnvelope {
	f.t.Helper()
	f.seq++
	env, err := roast.PBEnvelopeFromRoast(&roast.Envelope{SessionID: "existing-claim", Kind: kind, From: roast.NodeID(f.address), Chain: "eth", VaultID: 0, Epoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, Payload: []byte("request")})
	if err != nil {
		f.t.Fatal(err)
	}
	env.To, env.Seq = f.hm.address, f.seq
	return env
}

func (f *custodyGateFixture) encode(env *pb.FrostEnvelope, tamper bool) []byte {
	f.t.Helper()
	if err := security.SignFrostEnvelope(f.private.ToECDSA(), env); err != nil {
		f.t.Fatal(err)
	}
	if tamper {
		env.Sig[0] ^= 1
	}
	raw, err := proto.Marshal(env)
	if err != nil {
		f.t.Fatal(err)
	}
	return raw
}

func (f *custodyGateFixture) serve(path string, entries ...[]byte) (int, []uint32) {
	f.t.Helper()
	body := entries[0]
	next := f.hm.HandleFrostMsg
	if path == "/frostmsgbatch" {
		var err error
		body, err = proto.Marshal(&pb.FrostEnvelopeBatch{Envelopes: entries})
		if err != nil {
			f.t.Fatal(err)
		}
		next = f.hm.HandleFrostBatch
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.RemoteAddr = "192.0.2.7:12345"
	response := httptest.NewRecorder()
	f.pg.Middleware(path, next)(response, req)
	if path == "/frostmsgbatch" && response.Code == http.StatusOK {
		var reply pb.FrostEnvelopeBatchReply
		if err := proto.Unmarshal(response.Body.Bytes(), &reply); err != nil {
			f.t.Fatal(err)
		}
		return response.Code, reply.Statuses
	}
	return response.Code, nil
}

func mutateCustodyPayload(t *testing.T, env *pb.FrostEnvelope, mutate func(*roast.Envelope)) {
	t.Helper()
	msg, err := roast.EnvelopeFromPB(env)
	if err != nil {
		t.Fatal(err)
	}
	mutate(msg)
	env.Payload, err = json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
}

func TestPeerGateCustodyRejectsInvalidAuthority(t *testing.T) {
	tests := []struct {
		name   string
		modify func(*custodyGateFixture, *pb.FrostEnvelope)
		tamper bool
	}{
		{"invalid_signature", nil, true},
		{"missing_state", func(f *custodyGateFixture, _ *pb.FrostEnvelope) {
			delete(f.db.values, keys.KeyFrostVaultState("eth", 0))
		}, false},
		{"corrupt_state", func(f *custodyGateFixture, _ *pb.FrostEnvelope) {
			f.db.values[keys.KeyFrostVaultState("eth", 0)] = []byte{0xff}
		}, false},
		{"read_error", func(f *custodyGateFixture, _ *pb.FrostEnvelope) { f.db.readError = true }, false},
		{"ordinary_exited_nonmember", func(f *custodyGateFixture, _ *pb.FrostEnvelope) {
			f.putVault(&pb.FrostVaultState{Chain: "eth", KeyEpoch: 1, Status: "ACTIVE", GroupPubkey: []byte("key"), CommitteeMembers: []string{"other"}})
		}, false},
		{"wrong_state_chain", func(f *custodyGateFixture, _ *pb.FrostEnvelope) {
			f.putVault(&pb.FrostVaultState{Chain: "btc", KeyEpoch: 1, Status: "ACTIVE", GroupPubkey: []byte("key"), CommitteeMembers: []string{f.address}})
		}, false},
		{"wrong_state_vault", func(f *custodyGateFixture, _ *pb.FrostEnvelope) {
			f.putVault(&pb.FrostVaultState{Chain: "eth", VaultId: 9, KeyEpoch: 1, Status: "ACTIVE", GroupPubkey: []byte("key"), CommitteeMembers: []string{f.address}})
		}, false},
		{"retired", func(f *custodyGateFixture, _ *pb.FrostEnvelope) {
			f.putVault(&pb.FrostVaultState{Chain: "eth", KeyEpoch: 1, Status: "RETIRED", GroupPubkey: []byte("key"), CommitteeMembers: []string{f.address}})
		}, false},
		{"unknown_status", func(f *custodyGateFixture, _ *pb.FrostEnvelope) {
			f.putVault(&pb.FrostVaultState{Chain: "eth", KeyEpoch: 1, Status: "", GroupPubkey: []byte("key"), CommitteeMembers: []string{f.address}})
		}, false},
		{"empty_group_key", func(f *custodyGateFixture, _ *pb.FrostEnvelope) {
			f.putVault(&pb.FrostVaultState{Chain: "eth", KeyEpoch: 1, Status: "ACTIVE", CommitteeMembers: []string{f.address}})
		}, false},
		{"wrong_chain", func(f *custodyGateFixture, e *pb.FrostEnvelope) {
			mutateCustodyPayload(t, e, func(m *roast.Envelope) { m.Chain = "btc" })
		}, false},
		{"wrong_vault", func(f *custodyGateFixture, e *pb.FrostEnvelope) {
			mutateCustodyPayload(t, e, func(m *roast.Envelope) { m.VaultID = 1 })
		}, false},
		{"stale_epoch", func(f *custodyGateFixture, e *pb.FrostEnvelope) {
			mutateCustodyPayload(t, e, func(m *roast.Envelope) { m.Epoch = 0 })
		}, false},
		{"future_epoch", func(f *custodyGateFixture, e *pb.FrostEnvelope) {
			mutateCustodyPayload(t, e, func(m *roast.Envelope) { m.Epoch = 2 })
		}, false},
		{"inner_sender_mismatch", func(f *custodyGateFixture, e *pb.FrostEnvelope) {
			mutateCustodyPayload(t, e, func(m *roast.Envelope) { m.From = "other" })
		}, false},
		{"inner_session_mismatch", func(f *custodyGateFixture, e *pb.FrostEnvelope) {
			mutateCustodyPayload(t, e, func(m *roast.Envelope) { m.SessionID = "other" })
		}, false},
		{"inner_kind_mismatch", func(f *custodyGateFixture, e *pb.FrostEnvelope) {
			mutateCustodyPayload(t, e, func(m *roast.Envelope) { m.Kind = "NonceCommit" })
		}, false},
		{"malformed_payload", func(_ *custodyGateFixture, e *pb.FrostEnvelope) { e.Payload = []byte("bad-json") }, false},
		{"dkg_is_not_serving_roast", func(_ *custodyGateFixture, e *pb.FrostEnvelope) {
			e.Kind = pb.FrostEnvelopeKind_FROST_ENVELOPE_KIND_DKG_ROUND1
		}, false},
	}
	for _, path := range []string{"/frostmsg", "/frostmsgbatch"} {
		for _, test := range tests {
			t.Run(path+"/"+test.name, func(t *testing.T) {
				f := newCustodyGateFixture(t)
				env := f.envelope("NonceRequest")
				if test.modify != nil {
					test.modify(f, env)
				}
				if status, _ := f.serve(path, f.encode(env, test.tamper)); status != http.StatusForbidden || f.calls != 0 {
					t.Fatalf("rejected envelope: status=%d application calls=%d", status, f.calls)
				}
				if test.tamper && (f.db.reads != 0 || f.db.scans != 0) {
					t.Fatalf("invalid signature performed custody IO: reads=%d scans=%d", f.db.reads, f.db.scans)
				}
			})
		}
	}
}

func TestPeerGateCustodyRevokesTrustedFormerMember(t *testing.T) {
	for _, path := range []string{"/frostmsg", "/frostmsgbatch"} {
		t.Run(path, func(t *testing.T) {
			f := newCustodyGateFixture(t)
			if status, _ := f.serve(path, f.encode(f.envelope("NonceCommit"), false)); status != http.StatusOK || f.calls != 1 || !f.pg.isTrusted("192.0.2.7") {
				t.Fatal("serving response did not establish trusted source")
			}
			f.putVault(&pb.FrostVaultState{Chain: "eth", KeyEpoch: 2, Status: "ACTIVE", GroupPubkey: []byte("new-key"), CommitteeMembers: []string{"new-member"}})
			if status, _ := f.serve(path, f.encode(f.envelope("NonceCommit"), false)); status != http.StatusForbidden || f.calls != 1 {
				t.Fatalf("trusted former member retained custody admission: status=%d calls=%d", status, f.calls)
			}
		})
	}
}

func TestPeerGateCustodyMixedBatchChecksEveryEntry(t *testing.T) {
	f := newCustodyGateFixture(t)
	badEpoch := f.envelope("NonceRequest")
	mutateCustodyPayload(t, badEpoch, func(m *roast.Envelope) { m.Epoch++ })
	entries := [][]byte{
		f.encode(f.envelope("NonceRequest"), true),
		f.encode(f.envelope("NonceRequest"), false),
		f.encode(badEpoch, false),
		f.encode(f.envelope("SigShare"), false),
	}
	status, statuses := f.serve("/frostmsgbatch", entries...)
	if status != http.StatusOK || !reflect.DeepEqual(statuses, []uint32{403, 200, 403, 200}) || f.calls != 2 {
		t.Fatalf("mixed batch status=%d entries=%v calls=%d", status, statuses, f.calls)
	}
}

func TestPeerGateCustodyServingLookupCost(t *testing.T) {
	for _, workload := range []int{20, 255, 256, 257, 10000} {
		t.Run(fmt.Sprint(workload), func(t *testing.T) {
			f := newCustodyGateFixture(t)
			                                                                     
			                                                                    
			for i := 1; i <= 10000; i++ {
				f.db.values[keys.KeyFrostVaultState("eth", uint32(i))] = []byte("unrelated")
				f.db.values[keys.KeyFrostVaultTransitionActive("eth", uint32(i), 2)] = []byte("unrelated-transition")
			}
			env := f.envelope("NonceRequest")
			raw := f.encode(env, false)
			started := time.Now()
			for i := 0; i < workload; i++ {
				if !f.pg.verifyAndPromote("192.0.2.7", "/frostmsg", raw) {
					t.Fatal("serving member rejected")
				}
			}
			if f.db.reads != workload || f.db.scans != 0 || len(f.db.values) != 20001 {
				t.Fatalf("workload=%d reads=%d scans=%d keys=%d", workload, f.db.reads, f.db.scans, len(f.db.values))
			}
			t.Logf("messages=%d unrelatedRows=20000 currentVaultReads=%d scans=0 writes=0 elapsed=%s", workload, f.db.reads, time.Since(started))
		})
	}
}

func TestPeerGateCustodyBatchCostAndLimit(t *testing.T) {
	for _, n := range []int{security.FrostTransportBatchItems - 1, security.FrostTransportBatchItems, security.FrostTransportBatchItems + 1} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			f := newCustodyGateFixture(t)
			entries := make([][]byte, n)
			for i := range entries {
				entries[i] = f.encode(f.envelope("NonceCommit"), false)
			}
			status, statuses := f.serve("/frostmsgbatch", entries...)
			if n > security.FrostTransportBatchItems {
				if status != http.StatusForbidden || f.calls != 0 || f.db.reads != 0 || f.db.scans != 0 {
					t.Fatalf("oversized batch reached authorization: status=%d calls=%d reads=%d scans=%d", status, f.calls, f.db.reads, f.db.scans)
				}
				return
			}
			if status != http.StatusOK || len(statuses) != n || f.calls != n || f.db.reads != n+1 || f.db.scans != 0 {
				t.Fatalf("batch n=%d status=%d calls=%d reads=%d scans=%d", n, status, f.calls, f.db.reads, f.db.scans)
			}
			for _, status := range statuses {
				if status != http.StatusOK {
					t.Fatalf("entry failed: %v", statuses)
				}
			}
		})
	}
}
