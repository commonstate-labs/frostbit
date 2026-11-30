package txverify

import (
	"strings"
	"testing"

	"dex/assetid"
	"dex/protocol"
	"github.com/ethereum/go-ethereum/crypto"
)

func TestProduction51025DualDomainIsolation(t *testing.T) {
	key, err := crypto.HexToECDSA(strings.Repeat("01", 32))
	if err != nil {
		t.Fatal(err)
	}
	account := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
	sign := func(d [32]byte) []byte {
		sig, err := crypto.Sign(d[:], key)
		if err != nil {
			t.Fatal(err)
		}
		sig[64] += 27
		return sig
	}
	                                   
	intent := Local20WitnessStakeIntent{Account: account, Amount: "3200000000", Fee: "1000", Nonce: "0", ValidUntilHeight: "80"}
	msg, nonce, until, err := local20WitnessStakeValues(intent)
	if err != nil {
		t.Fatal(err)
	}
	d50120, _ := witnessStakeDigestForChain(protocol.Local20ChainID, msg, nonce, until)
	d51025, _ := witnessStakeDigestForChain(protocol.ProductionChainID, msg, nonce, until)
	if d50120 == d51025 {
		t.Fatal("50120 and 51025 witness digests must differ")
	}
	tx51025, err := BuildWitnessStakeForChain(protocol.ProductionChainID, intent, sign(d51025))
	if err != nil || Verify(tx51025, protocol.ProductionChainID) != nil {
		t.Fatalf("valid 51025 witness stake rejected: %v", err)
	}
	if Verify(tx51025, protocol.Local20ChainID) == nil || Verify(tx51025, 99999) == nil {
		t.Fatal("51025 witness stake accepted on wrong chain")
	}
	if _, err := BuildWitnessStakeForChain(protocol.ProductionChainID, intent, sign(d50120)); err == nil {
		t.Fatal("50120 witness signature accepted on 51025")
	}
	                                   
	wIntent := Local20WalletActionIntent{
		Account: account, Action: "transfer",
		Fields: map[string]string{
			"to": "0x1234567890abcdef1234567890abcdef12345678",
			"asset": assetid.FB, "amount": "100",
		},
		Nonce: "0", ValidUntilHeight: "80",
	}
	wd50120, err := WalletActionDigestForChain(protocol.Local20ChainID, wIntent)
	if err != nil {
		t.Fatal(err)
	}
	wd51025, err := WalletActionDigestForChain(protocol.ProductionChainID, wIntent)
	if err != nil {
		t.Fatal(err)
	}
	if wd50120 == wd51025 {
		t.Fatal("50120 and 51025 wallet action digests must differ")
	}
	wtx51025, err := BuildWalletActionForChain(protocol.ProductionChainID, wIntent, sign(wd51025))
	if err != nil || Verify(wtx51025, protocol.ProductionChainID) != nil {
		t.Fatalf("valid 51025 wallet action rejected: %v", err)
	}
	if Verify(wtx51025, protocol.Local20ChainID) == nil || Verify(wtx51025, 99999) == nil {
		t.Fatal("51025 wallet action accepted on wrong chain")
	}
	if _, err := BuildWalletActionForChain(protocol.ProductionChainID, wIntent, sign(wd50120)); err == nil {
		t.Fatal("50120 wallet action signature accepted on 51025")
	}
}

func BenchmarkVerifyLocal20WitnessStake(b *testing.B) {
	key, err := crypto.HexToECDSA(strings.Repeat("01", 32))
	if err != nil {
		b.Fatal(err)
	}
	intent := Local20WitnessStakeIntent{
		Account: strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex()),
		Amount: "3200000000", Fee: "1000", Nonce: "0", ValidUntilHeight: "80",
	}
	message, nonce, until, err := local20WitnessStakeValues(intent)
	if err != nil {
		b.Fatal(err)
	}
	digest, err := witnessStakeDigestForChain(Local20EVMChainID, message, nonce, until)
	if err != nil {
		b.Fatal(err)
	}
	sig, err := crypto.Sign(digest[:], key)
	if err != nil {
		b.Fatal(err)
	}
	sig[64] += 27
	tx, err := BuildLocal20WitnessStake(intent, sig)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := Verify(tx, Local20EVMChainID); err != nil {
			b.Fatal(err)
		}
	}
}
