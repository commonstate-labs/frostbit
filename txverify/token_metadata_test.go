package txverify

import (
	"dex/pb"
	"dex/protocol"
	"encoding/hex"
	"github.com/ethereum/go-ethereum/crypto"
	"google.golang.org/protobuf/proto"
	"strings"
	"testing"
)

func metadataWalletFixture(t *testing.T, legacy bool) *pb.AnyTx {
	t.Helper()
	key, err := crypto.ToECDSA(append(make([]byte, 31), 0x52))
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]string{"totalSupply": "123", "canMint": "true", "canFreeze": "false", "canBurn": "true"}
	action := walletActions["issue_token"]
	if legacy {
		action = legacyIssueWalletAction
	} else {
		for k, v := range map[string]string{"metadataVersion": "1", "name": "Same name", "symbol": "SAME", "decimals": "0", "description": "immutable text", "iconURI": "https://example.com/a", "iconSHA256": "0x" + strings.Repeat("ab", 32)} {
			fields[k] = v
		}
	}
	intent := Local20WalletActionIntent{Account: strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex()), Action: "issue_token", Fields: fields, Nonce: "0", ValidUntilHeight: "100"}
	_, digest, err := projectWalletActionWithSpec(Local20EVMChainID, intent, action, !legacy)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := crypto.Sign(digest[:], key)
	if err != nil {
		t.Fatal(err)
	}
	sig[64] += 27
	tx, err := buildWalletActionWithSpec(Local20EVMChainID, intent, sig, action, !legacy)
	if err != nil {
		t.Fatal(err)
	}
	return tx
}

func TestTokenMetadataLegacySignatureHeightBoundary(t *testing.T) {
	h := protocol.Local20TokenMetadataActivationHeight
	old, current := metadataWalletFixture(t, true), metadataWalletFixture(t, false)
	for _, tc := range []struct {
		name   string
		tx     *pb.AnyTx
		height uint64
		valid  bool
	}{
		{"old before", old, h - 1, true}, {"old at", old, h, false}, {"old after", old, h + 1, false},
		{"new before", current, h - 1, false}, {"new at", current, h, true}, {"new after", current, h + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, fakeHeight := range []uint64{0, h - 1, h, h + 1} {
				candidate := proto.Clone(tc.tx).(*pb.AnyTx)
				candidate.GetBase().ExecutedHeight = fakeHeight
				if err := VerifyAtHeight(candidate, protocol.Local20ChainID, tc.height); (err == nil) != tc.valid {
					t.Fatalf("valid=%t fakeheight=%d err=%v", tc.valid, fakeHeight, err)
				}
			}
		})
	}
	if err := Verify(old, protocol.Local20ChainID); err == nil {
		t.Fatal("legacy typed issue admitted")
	}
	if err := Verify(current, protocol.Local20ChainID); err != nil {
		t.Fatal(err)
	}
}

func TestTokenMetadataEverySignedFieldIsBound(t *testing.T) {
	authorized := metadataWalletFixture(t, false)
	for _, tc := range []struct {
		name   string
		change func(*pb.TokenMetadata)
	}{
		{"version", func(m *pb.TokenMetadata) { m.Version = 2 }},
		{"name", func(m *pb.TokenMetadata) { m.Name += "2" }},
		{"symbol", func(m *pb.TokenMetadata) { m.Symbol += "2" }},
		{"decimals", func(m *pb.TokenMetadata) { m.Decimals = proto.Uint32(8) }},
		{"decimals presence", func(m *pb.TokenMetadata) { m.Decimals = nil }},
		{"description", func(m *pb.TokenMetadata) { m.Description += "2" }},
		{"URI", func(m *pb.TokenMetadata) { m.IconUri += "2" }},
		{"digest", func(m *pb.TokenMetadata) { m.IconSha256[0] ^= 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := proto.Clone(authorized).(*pb.AnyTx)
			tc.change(candidate.GetIssueTokenTx().Metadata)
			candidate.GetBase().TxId = candidate.GenerateTxID()
			if err := Verify(candidate, protocol.Local20ChainID); err == nil {
				t.Fatal("metadata mutation retained authority")
			}
		})
	}
	clone := proto.Clone(authorized).(*pb.AnyTx)
	clone.GetIssueTokenTx().Metadata = nil
	clone.GetBase().TxId = clone.GenerateTxID()
	if err := VerifyAtHeight(clone, protocol.Local20ChainID, protocol.Local20TokenMetadataActivationHeight-1); err == nil {
		t.Fatal("V2 signature downgraded to V1")
	}
}

func TestTokenMetadataNativeSignatureHistoryAndOtherChain(t *testing.T) {
	key, err := crypto.ToECDSA(append(make([]byte, 31), 0x53))
	if err != nil {
		t.Fatal(err)
	}
	secret := hex.EncodeToString(crypto.FromECDSA(key))
	makeTx := func(chain uint64, metadata bool) *pb.AnyTx {
		tx := &pb.AnyTx{Content: &pb.AnyTx_IssueTokenTx{IssueTokenTx: &pb.IssueTokenTx{Base: &pb.BaseMessage{ChainId: chain, FromAddress: strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())}, TotalSupply: "100"}}}
		if metadata {
			tx.GetIssueTokenTx().Metadata = &pb.TokenMetadata{Version: 1, Name: "Raw", Symbol: "RAW", Decimals: proto.Uint32(8), Description: "Raw signed issue", IconUri: "https://example.com/token.png", IconSha256: make([]byte, 32)}
		}
		if _, err := SignWithPrivateKey(tx, secret); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	old, newTx := makeTx(protocol.Local20ChainID, false), makeTx(protocol.Local20ChainID, true)
	if Verify(old, protocol.Local20ChainID) == nil || VerifyAtHeight(old, protocol.Local20ChainID, protocol.Local20TokenMetadataActivationHeight-1) != nil {
		t.Fatal("native historical verification boundary")
	}
	if err := Verify(newTx, protocol.Local20ChainID); err != nil {
		t.Fatal(err)
	}
	newTx.GetIssueTokenTx().Metadata.Name = "Tampered"
	if err := Verify(newTx, protocol.Local20ChainID); err == nil {
		t.Fatal("cached native signature ignores metadata mutation")
	}
	                                                           
	if err := Verify(makeTx(protocol.ProductionChainID, true), protocol.ProductionChainID); err != nil {
		t.Fatalf("production chain 51025 metadata rejected: %v", err)
	}
	if err := Verify(makeTx(protocol.ProductionChainID, false), protocol.ProductionChainID); err == nil {
		t.Fatal("production chain 51025 admitted metadata-less issue")
	}
	                                                         
	const otherChain uint64 = 99999
	if err := Verify(makeTx(otherChain, false), otherChain); err != nil {
		t.Fatal(err)
	}
	if err := Verify(makeTx(otherChain, true), otherChain); err == nil {
		t.Fatal("activated metadata on another chain")
	}
}
