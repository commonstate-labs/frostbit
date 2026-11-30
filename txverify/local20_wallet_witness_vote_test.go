package txverify

import (
	"dex/pb"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/crypto"
	"google.golang.org/protobuf/proto"
)

func TestWalletWitnessVoteRequiresValidEvidenceForPassAndForbidsForNonPass(t *testing.T) {
	key, err := crypto.ToECDSA(append(make([]byte, 31), 0x53))
	if err != nil {
		t.Fatal(err)
	}
	account := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
	bare1, bare2 := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	pref1, pref2 := "0x"+bare1, "0x"+bare2

	makeIntent := func(vote, rh, rha, refh, reha string) Local20WalletActionIntent {
		return Local20WalletActionIntent{
			Account: account, Action: "witness_vote", Nonce: "0", ValidUntilHeight: "100",
			Fields: map[string]string{
				"requestId": "request-1", "round": "0", "vote": vote, "reason": "",
				"rechargeBlockHeight": rh, "rechargeBlockHash": rha,
				"referenceBlockHeight": refh, "referenceBlockHash": reha,
			},
		}
	}
	signDigest := func(t *testing.T, digest [32]byte) []byte {
		t.Helper()
		sig, err := crypto.Sign(digest[:], key)
		if err != nil {
			t.Fatal(err)
		}
		sig[64] += 27
		return sig
	}

	                                                                                              
	for _, tc := range []struct {
		name, rh, rha, refh, reha string
	}{
		{"bare_btc_trx", "100", bare1, "101", bare2},
		{"prefixed_evm", "100", pref1, "163", pref2},
	} {
		t.Run("pass_"+tc.name, func(t *testing.T) {
			in := makeIntent("PASS", tc.rh, tc.rha, tc.refh, tc.reha)
			digest, err := Local20WalletActionDigest(in)
			if err != nil {
				t.Fatalf("digest failed: %v", err)
			}
			tx, err := BuildLocal20WalletAction(in, signDigest(t, digest))
			if err != nil {
				t.Fatalf("build failed: %v", err)
			}
			if err := Verify(tx, Local20EVMChainID); err != nil {
				t.Fatalf("verify failed: %v", err)
			}
			v := tx.GetWitnessVoteTx().GetVote()
			if v.RechargeBlockHash != tc.rha || v.ReferenceBlockHash != tc.reha {
				t.Fatalf("projected evidence mismatch: %+v", v)
			}
			                                                                    
			for _, mutate := range []struct {
				label string
				fn    func(*pb.WitnessVote)
			}{
				{"recharge_height", func(w *pb.WitnessVote) { w.RechargeBlockHeight++ }},
				{"recharge_hash", func(w *pb.WitnessVote) { w.RechargeBlockHash = tc.reha }},
				{"reference_height", func(w *pb.WitnessVote) { w.ReferenceBlockHeight++ }},
				{"reference_hash", func(w *pb.WitnessVote) { w.ReferenceBlockHash = tc.rha }},
			} {
				cloned := proto.Clone(tx).(*pb.AnyTx)
				mutate.fn(cloned.GetWitnessVoteTx().Vote)
				cloned.GetBase().TxId = cloned.GenerateTxID()
				if err := Verify(cloned, Local20EVMChainID); err == nil {
					t.Errorf("tampered %s passed verification", mutate.label)
				}
			}
		})
	}

	                                                                 
	for _, tc := range []struct {
		name, rh, rha, refh, reha string
	}{
		{"empty", "0", "", "0", ""},
		{"zero_recharge_height", "0", bare1, "101", bare2},
		{"inverted_height", "100", bare1, "99", bare2},
		{"missing_ref_hash", "100", bare1, "101", ""},
		{"mixed_prefix", "100", bare1, "101", pref2},
		{"uppercase_hash", "100", strings.ToUpper(bare1), "101", bare2},
		{"short_hash", "100", bare1[:62], "101", bare2},
	} {
		t.Run("reject_pass_"+tc.name, func(t *testing.T) {
			in := makeIntent("PASS", tc.rh, tc.rha, tc.refh, tc.reha)
			if _, err := Local20WalletActionDigest(in); err == nil {
				t.Fatalf("PASS digest accepted %s", tc.name)
			}
			if _, err := BuildLocal20WalletAction(in, make([]byte, 65)); err == nil {
				t.Fatalf("PASS build accepted %s", tc.name)
			}
		})
	}

	                                                                                                 
	for _, vote := range []string{"FAIL", "ABSTAIN"} {
		in := makeIntent(vote, "0", "", "0", "")
		digest, err := Local20WalletActionDigest(in)
		if err != nil {
			t.Fatalf("%s digest failed: %v", vote, err)
		}
		tx, err := BuildLocal20WalletAction(in, signDigest(t, digest))
		if err != nil || Verify(tx, Local20EVMChainID) != nil {
			t.Fatalf("%s wallet vote rejected: err=%v", vote, err)
		}
		for _, bad := range []struct {
			name, rh, rha, refh, reha string
		}{
			{"recharge_height", "100", "", "0", ""},
			{"recharge_hash", "0", bare1, "0", ""},
			{"reference_height", "0", "", "101", ""},
			{"reference_hash", "0", "", "0", bare2},
			{"full_evidence", "100", bare1, "101", bare2},
		} {
			badIn := makeIntent(vote, bad.rh, bad.rha, bad.refh, bad.reha)
			if _, err := Local20WalletActionDigest(badIn); err == nil {
				t.Errorf("%s accepted non-empty %s", vote, bad.name)
			}
			if _, err := BuildLocal20WalletAction(badIn, make([]byte, 65)); err == nil {
				t.Errorf("%s build accepted non-empty %s", vote, bad.name)
			}
		}
	}
}
