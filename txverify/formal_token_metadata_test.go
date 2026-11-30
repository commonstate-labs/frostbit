package txverify_test

import (
	"bytes"
	"crypto/sha256"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

                                                                           
                                                                              
func formalMetadataIntent(t *testing.T) txverify.Local20WalletActionIntent {
	t.Helper()
	key, err := crypto.ToECDSA(append(make([]byte, 31), 0x72))
	require.NoError(t, err)
	return txverify.Local20WalletActionIntent{
		Account: strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex()), Action: "issue_token",
		Nonce: "7", ValidUntilHeight: strconv.FormatUint(protocol.Local20TokenMetadataActivationHeight+40, 10),
		Fields: map[string]string{
			"totalSupply": "2000000000000000000", "canMint": "true", "canFreeze": "false", "canBurn": "true",
			"metadataVersion": "1", "name": "Independent 元数据", "symbol": "SAME", "decimals": "0",
			"description": "<b>literal issuer text</b>", "iconURI": "https://example.invalid/a.png", "iconSHA256": "0x" + strings.Repeat("a3", 32),
		},
	}
}

func formalMetadataDigest(t *testing.T, intent txverify.Local20WalletActionIntent, legacy bool, chain uint64, domainName string) common.Hash {
	t.Helper()
	hash := func(value string) []byte { return crypto.Keccak256([]byte(value)) }
	word := func(value uint64) []byte { return binary.BigEndian.AppendUint64(make([]byte, 24), value) }
	integer := func(value string) []byte {
		n, err := strconv.ParseUint(value, 10, 64)
		require.NoError(t, err)
		return word(n)
	}
	primary := "IssueTokenV2"
	fields := []string{"totalSupply", "canMint", "canFreeze", "canBurn"}
	if legacy {
		primary = "IssueToken"
	} else {
		fields = append(fields, "metadataVersion", "name", "symbol", "decimals", "description", "iconURI", "iconSHA256")
	}
	typeName := primary + "(address account,string feeFB,uint64 nonce,uint64 validUntilHeight"
	for _, field := range fields {
		typeName += ",string " + field
	}
	typeName += ")"
	encoded := bytes.Join([][]byte{hash(typeName), common.LeftPadBytes(common.HexToAddress(intent.Account).Bytes(), 32), hash("0.00001000"), integer(intent.Nonce), integer(intent.ValidUntilHeight)}, nil)
	for _, field := range fields {
		encoded = append(encoded, hash(intent.Fields[field])...)
	}
	domain := crypto.Keccak256(hash("EIP712Domain(string name,string version,uint256 chainId)"), hash(domainName), hash("1"), word(chain))
	return crypto.Keccak256Hash([]byte{0x19, 0x01}, domain, crypto.Keccak256(encoded))
}

func formalMetadataSign(t *testing.T, digest common.Hash) []byte {
	t.Helper()
	key, err := crypto.ToECDSA(append(make([]byte, 31), 0x72))
	require.NoError(t, err)
	signature, err := crypto.Sign(digest[:], key)
	require.NoError(t, err)
	signature[64] += 27
	return signature
}

func formalMetadataSignedV2(t *testing.T) *pb.AnyTx {
	t.Helper()
	intent := formalMetadataIntent(t)
	digest := formalMetadataDigest(t, intent, false, protocol.Local20ChainID, "FrostBit Local20")
	got, err := txverify.Local20WalletActionDigest(intent)
	require.NoError(t, err)
	require.Equal(t, digest, got, "independent EIP-712 ABI differs")
	tx, err := txverify.BuildLocal20WalletAction(intent, formalMetadataSign(t, digest))
	require.NoError(t, err)
	require.NoError(t, txverify.Verify(tx, protocol.Local20ChainID))
	return tx
}

func TestFormalTokenMetadataSignedFields(t *testing.T) {
	tx := formalMetadataSignedV2(t)
	mutants := []struct {
		name   string
		change func(*pb.AnyTx)
	}{
		{"version", func(v *pb.AnyTx) { v.GetIssueTokenTx().Metadata.Version = 2 }},
		{"name", func(v *pb.AnyTx) { v.GetIssueTokenTx().Metadata.Name = "different valid name" }},
		{"symbol", func(v *pb.AnyTx) { v.GetIssueTokenTx().Metadata.Symbol = "OTHER" }},
		{"decimals", func(v *pb.AnyTx) { v.GetIssueTokenTx().Metadata.Decimals = proto.Uint32(18) }},
		{"decimals-presence", func(v *pb.AnyTx) { v.GetIssueTokenTx().Metadata.Decimals = nil }},
		{"description", func(v *pb.AnyTx) { v.GetIssueTokenTx().Metadata.Description += "changed" }},
		{"icon-uri", func(v *pb.AnyTx) { v.GetIssueTokenTx().Metadata.IconUri = "https://example.invalid/b.png" }},
		{"icon-sha256", func(v *pb.AnyTx) { v.GetIssueTokenTx().Metadata.IconSha256[0] ^= 1 }},
		{"unknown-field", func(v *pb.AnyTx) { v.GetIssueTokenTx().Metadata.ProtoReflect().SetUnknown([]byte{0x40, 1}) }},
		{"metadata-absent", func(v *pb.AnyTx) { v.GetIssueTokenTx().Metadata = nil }},
		{"issuer", func(v *pb.AnyTx) { v.GetBase().FromAddress = "0x1111111111111111111111111111111111111111" }},
		{"nonce", func(v *pb.AnyTx) { v.GetBase().Nonce++ }},
		{"supply", func(v *pb.AnyTx) { v.GetIssueTokenTx().TotalSupply = "3" }},
		{"chain", func(v *pb.AnyTx) { v.GetBase().ChainId++ }},
		{"txid", func(v *pb.AnyTx) { v.GetBase().TxId = "another-asset-id" }},
		{"unsigned-projection", func(v *pb.AnyTx) { v.GetBase().OnlyProposer = "unsigned" }},
	}
	for _, mutant := range mutants {
		t.Run(mutant.name, func(t *testing.T) {
			candidate := proto.Clone(tx).(*pb.AnyTx)
			mutant.change(candidate)
			if mutant.name != "txid" {
				candidate.GetBase().TxId = candidate.GenerateTxID()
			}
			require.Error(t, txverify.Verify(candidate, protocol.Local20ChainID), "changed signed field accepted")
		})
	}
	for _, domain := range []struct {
		name  string
		chain uint64
	}{{"Other Local20", protocol.Local20ChainID}, {"FrostBit Local20", protocol.Local20ChainID + 1}} {
		intent := formalMetadataIntent(t)
		_, err := txverify.BuildLocal20WalletAction(intent, formalMetadataSign(t, formalMetadataDigest(t, intent, false, domain.chain, domain.name)))
		require.Error(t, err, "signature from a different domain accepted")
	}
}

func formalMetadataSignedV1(t *testing.T) *pb.AnyTx {
	t.Helper()
	intent := formalMetadataIntent(t)
	digest := formalMetadataDigest(t, intent, true, protocol.Local20ChainID, "FrostBit Local20")
	nonce, err := strconv.ParseUint(intent.Nonce, 10, 64)
	require.NoError(t, err)
	until, err := strconv.ParseUint(intent.ValidUntilHeight, 10, 64)
	require.NoError(t, err)
	legacy := &pb.AnyTx{Content: &pb.AnyTx_IssueTokenTx{IssueTokenTx: &pb.IssueTokenTx{
		Base: &pb.BaseMessage{FromAddress: intent.Account, Fee: "1000", ChainId: protocol.Local20ChainID,
			Nonce: nonce, WalletValidUntilHeight: until, Signature: formalMetadataSign(t, digest)},
		TotalSupply: intent.Fields["totalSupply"], CanMint: true, CanBurn: true}}}
	legacy.GetBase().TxId = legacy.GenerateTxID()
	return legacy
}

func TestFormalTokenMetadataLegacyAdmission(t *testing.T) {
	legacy := formalMetadataSignedV1(t)
	require.NoError(t, txverify.VerifyAtHeight(legacy, protocol.Local20ChainID, protocol.Local20TokenMetadataActivationHeight-1))
	require.Error(t, txverify.Verify(legacy, protocol.Local20ChainID), "old signature admitted as a new transaction")
}

func TestFormalTokenMetadataLegacyHeight(t *testing.T) {
	legacy := formalMetadataSignedV1(t)
	modern := formalMetadataSignedV2(t)
	for _, at := range []uint64{protocol.Local20TokenMetadataActivationHeight - 1, protocol.Local20TokenMetadataActivationHeight, protocol.Local20TokenMetadataActivationHeight + 1} {
		for _, candidate := range []*pb.AnyTx{legacy, modern} {
			candidate.GetBase().ExecutedHeight = 1
			if at < protocol.Local20TokenMetadataActivationHeight {
				candidate.GetBase().ExecutedHeight = protocol.Local20TokenMetadataActivationHeight + 99
			}
			err := txverify.VerifyAtHeight(candidate, protocol.Local20ChainID, at)
			if (candidate == legacy) == (at < protocol.Local20TokenMetadataActivationHeight) {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		}
	}
	require.Error(t, txverify.Verify(legacy, protocol.Local20ChainID), "old signature admitted as a new transaction")
	                                                                                
	for _, metadata := range []*pb.TokenMetadata{{}, {Version: 1, Name: "name", Symbol: "A"}, modern.GetIssueTokenTx().Metadata} {
		candidate := proto.Clone(legacy).(*pb.AnyTx)
		candidate.GetIssueTokenTx().Metadata = metadata
		candidate.GetBase().TxId = candidate.GenerateTxID()
		require.Error(t, txverify.VerifyAtHeight(candidate, protocol.Local20ChainID, protocol.Local20TokenMetadataActivationHeight-1))
	}
}

func TestFormalTokenMetadataNativeSignature(t *testing.T) {
	tx := formalMetadataSignedV2(t)
	key, err := crypto.ToECDSA(append(make([]byte, 31), 0x72))
	require.NoError(t, err)
	base := tx.GetBase()
	base.WalletValidUntilHeight = 0
	base.PublicKeys = &pb.PublicKeys{Keys: map[int32][]byte{int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): crypto.CompressPubkey(&key.PublicKey)}}
	base.Signature = nil
	base.TxId = tx.GenerateTxID()
	hash := sha256.Sum256([]byte(base.TxId))
	base.Signature, err = crypto.Sign(hash[:], key)
	require.NoError(t, err)
	base.Signature = base.Signature[:64]
	require.NoError(t, txverify.Verify(tx, protocol.Local20ChainID))
	for field := 0; field < 7; field++ {
		candidate := proto.Clone(tx).(*pb.AnyTx)
		m := candidate.GetIssueTokenTx().Metadata
		switch field {
		case 0:
			m.Version++
		case 1:
			m.Name += "x"
		case 2:
			m.Symbol += "x"
		case 3:
			m.Decimals = proto.Uint32(1)
		case 4:
			m.Description += "x"
		case 5:
			m.IconUri += "x"
		case 6:
			m.IconSha256[0] ^= 1
		}
		                                                                                
		require.Error(t, txverify.Verify(candidate, protocol.Local20ChainID))
		candidate.GetBase().TxId = candidate.GenerateTxID()
		require.Error(t, txverify.Verify(candidate, protocol.Local20ChainID))
	}
}

                                                                              
                                                                              
                                                                               
func formalMetadataUncheckedTransaction(t *testing.T, intent txverify.Local20WalletActionIntent, native bool) *pb.AnyTx {
	t.Helper()
	nonce, err := strconv.ParseUint(intent.Nonce, 10, 64)
	require.NoError(t, err)
	until, err := strconv.ParseUint(intent.ValidUntilHeight, 10, 64)
	require.NoError(t, err)
	iconHash, err := hex.DecodeString(strings.TrimPrefix(intent.Fields["iconSHA256"], "0x"))
	require.NoError(t, err)
	tx := &pb.AnyTx{Content: &pb.AnyTx_IssueTokenTx{IssueTokenTx: &pb.IssueTokenTx{
		Base: &pb.BaseMessage{FromAddress: intent.Account, Fee: "1000", ChainId: protocol.Local20ChainID,
			Nonce: nonce, WalletValidUntilHeight: until}, TotalSupply: intent.Fields["totalSupply"], CanMint: true, CanBurn: true,
		Metadata: &pb.TokenMetadata{Version: 1, Name: intent.Fields["name"], Symbol: intent.Fields["symbol"],
			Decimals: proto.Uint32(0), Description: intent.Fields["description"], IconUri: intent.Fields["iconURI"], IconSha256: iconHash},
	}}}
	if native {
		key, err := crypto.ToECDSA(append(make([]byte, 31), 0x72))
		require.NoError(t, err)
		tx.GetBase().WalletValidUntilHeight = 0
		tx.GetBase().PublicKeys = &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): crypto.CompressPubkey(&key.PublicKey)}}
		tx.GetBase().TxId = tx.GenerateTxID()
		digest := sha256.Sum256([]byte(tx.GetBase().TxId))
		signature, err := crypto.Sign(digest[:], key)
		require.NoError(t, err)
		tx.GetBase().Signature = signature[:64]
	} else {
		tx.GetBase().TxId = tx.GenerateTxID()
		tx.GetBase().Signature = formalMetadataSign(t, formalMetadataDigest(t, intent, false, protocol.Local20ChainID, "FrostBit Local20"))
	}
	return tx
}

func TestFormalTokenMetadataRequiredFields(t *testing.T) {
	cases := []struct {
		name   string
		change func(map[string]string)
		valid  bool
	}{
		{"complete", func(map[string]string) {}, true},
		{"empty-description", func(f map[string]string) { f["description"] = "" }, false},
		{"ascii-blank-description", func(f map[string]string) { f["description"] = " \n\t" }, false},
		{"unicode-blank-description", func(f map[string]string) { f["description"] = "\u00a0\u3000" }, false},
		{"bom-description", func(f map[string]string) { f["description"] = "\ufeff" }, false},
		{"mixed-blank-description", func(f map[string]string) { f["description"] = "\t \u3000\ufeff\u00a0\n" }, false},
		{"no-icon", func(f map[string]string) { f["iconURI"], f["iconSHA256"] = "", "" }, false},
		{"missing-uri", func(f map[string]string) { f["iconURI"] = "" }, false},
		{"missing-hash", func(f map[string]string) { f["iconSHA256"] = "" }, false},
		{"preserve-text", func(f map[string]string) { f["description"] = "\ufeff \t原文 <b>text</b>\n\u3000" }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			intent := formalMetadataIntent(t)
			tc.change(intent.Fields)
			sig := formalMetadataSign(t, formalMetadataDigest(t, intent, false, protocol.Local20ChainID, "FrostBit Local20"))
			_, buildErr := txverify.BuildLocal20WalletAction(intent, sig)
			_, digestErr := txverify.Local20WalletActionDigest(intent)
			if tc.valid {
				require.NoError(t, buildErr)
				require.NoError(t, digestErr)
			} else {
				require.Error(t, buildErr, "builder accepted absent mandatory fields")
				require.Error(t, digestErr, "prepare digest accepted absent mandatory fields")
			}
			for _, native := range []bool{false, true} {
				kind := "typed"
				if native {
					kind = "raw"
				}
				t.Run(kind, func(t *testing.T) {
					tx := formalMetadataUncheckedTransaction(t, intent, native)
					checks := []error{txverify.Verify(tx, protocol.Local20ChainID)}
					for _, height := range []uint64{1, 2} {
						tx.GetBase().ExecutedHeight = 0
						checks = append(checks, txverify.VerifyAtHeight(tx, protocol.Local20ChainID, height))
					}
					for _, err := range checks {
						if tc.valid {
							require.NoError(t, err)
						} else {
							require.Error(t, err)
						}
					}
				})
			}
		})
	}
}

func TestFormalTokenMetadataFreshFirstBlock(t *testing.T) {
	require.EqualValues(t, 1, protocol.Local20TokenMetadataActivationHeight)
	legacy := formalMetadataSignedV1(t)
	legacy.GetBase().ExecutedHeight = 0
	require.Error(t, txverify.VerifyAtHeight(legacy, protocol.Local20ChainID, 1))
	require.NoError(t, txverify.VerifyAtHeight(formalMetadataSignedV2(t), protocol.Local20ChainID, 1))
}
