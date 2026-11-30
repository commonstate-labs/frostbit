package txverify

import (
	"bytes"
	"testing"

	"dex/pb"
)

func makeValidGuardianSigTx(chain string, sigSize int) *pb.AnyTx {
	tx := &pb.FrostGuardianSignatureTx{
		Base: &pb.BaseMessage{
			ChainId: 51025,
			Fee:     "0",
		},
		Chain:        chain,
		VaultId:      0,
		KeyEpoch:     1,
		JobId:        "job-canonical-1",
		TemplateHash: bytes.Repeat([]byte{0xab}, 32),
		Signatures:   [][]byte{bytes.Repeat([]byte{0x11}, sigSize)},
	}
	anyTx := &pb.AnyTx{Content: &pb.AnyTx_FrostGuardianSignatureTx{FrostGuardianSignatureTx: tx}}
	tx.Base.TxId = anyTx.GenerateTxID()
	return anyTx
}

func TestVerifyFrostGuardianSignatureTxValid(t *testing.T) {
	if err := Verify(makeValidGuardianSigTx("btc", 64), 51025); err != nil {
		t.Fatalf("valid BTC guardian tx rejected: %v", err)
	}
	if err := Verify(makeValidGuardianSigTx("eth", 96), 51025); err != nil {
		t.Fatalf("valid ETH guardian tx rejected: %v", err)
	}
}

func TestVerifyFrostGuardianSignatureTxRejectsMutations(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*pb.AnyTx)
	}{
		{"wrong-chain-id", func(tx *pb.AnyTx) { tx.GetBase().ChainId = 1 }},
		{"non-empty-from", func(tx *pb.AnyTx) { tx.GetBase().FromAddress = "0x1111111111111111111111111111111111111111" }},
		{"non-zero-fee", func(tx *pb.AnyTx) { tx.GetBase().Fee = "1" }},
		{"empty-fee", func(tx *pb.AnyTx) { tx.GetBase().Fee = "" }},
		{"non-zero-nonce", func(tx *pb.AnyTx) { tx.GetBase().Nonce = 1 }},
		{"base-sig-present", func(tx *pb.AnyTx) { tx.GetBase().Signature = []byte{1} }},
		{"target-height", func(tx *pb.AnyTx) { tx.GetBase().TargetHeight = 10 }},
		{"wrong-txid", func(tx *pb.AnyTx) { tx.GetBase().TxId = "0xdeadbeef" }},
		{"bad-chain", func(tx *pb.AnyTx) { tx.GetFrostGuardianSignatureTx().Chain = "BTC" }},
		{"zero-epoch", func(tx *pb.AnyTx) { tx.GetFrostGuardianSignatureTx().KeyEpoch = 0 }},
		{"empty-job", func(tx *pb.AnyTx) { tx.GetFrostGuardianSignatureTx().JobId = "" }},
		{"bad-template-hash", func(tx *pb.AnyTx) { tx.GetFrostGuardianSignatureTx().TemplateHash = []byte{1, 2, 3} }},
		{"empty-sigs", func(tx *pb.AnyTx) { tx.GetFrostGuardianSignatureTx().Signatures = nil }},
		{"wrong-btc-sig-len", func(tx *pb.AnyTx) { tx.GetFrostGuardianSignatureTx().Signatures = [][]byte{bytes.Repeat([]byte{1}, 96)} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tx := makeValidGuardianSigTx("btc", 64)
			tc.mutate(tx)
			if tc.name != "wrong-txid" {
				tx.GetBase().TxId = tx.GenerateTxID()
			}
			if err := Verify(tx, 51025); err == nil {
				t.Fatalf("mutation %s was unexpectedly accepted", tc.name)
			}
		})
	}
}
