package vm

import (
	"bytes"
	"dex/assetid"
	"dex/db"
	"dex/formal/itftrace"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const formalMetadataOwner = "0x1111111111111111111111111111111111111111"
const formalMetadataNewOwner = "0x2222222222222222222222222222222222222222"

                                                                               
                                                                              
                                                                  
func formalMetadataSeedGenesis(t testing.TB, view StateView, fbSupply string) {
	t.Helper()
	for _, seed := range protocol.Local20TokenMetadataSeeds() {
		token := &pb.Token{Address: seed.Address, Type: pb.TokenType(seed.Type), NativeChain: seed.NativeChain,
			NativeContract: seed.NativeContract, TotalSupply: "0"}
		if seed.Address == assetid.FB {
			token.TotalSupply = fbSupply
		}
		data, err := proto.Marshal(token)
		require.NoError(t, err)
		view.Set(keys.KeyToken(seed.Address), data)
	}
}

func formalMetadataValue(id int) *pb.TokenMetadata {
	decimals := uint32(8)
	if id == 2 {
		decimals = 0
	}
	return &pb.TokenMetadata{Version: 1, Name: fmt.Sprintf("Same name %d", id), Symbol: "SAME",
		Decimals: &decimals, Description: "immutable <text> 元数据", IconUri: "https://example.invalid/token.png",
		IconSha256: bytes.Repeat([]byte{byte(id)}, 32)}
}

func formalMetadataContext(sv StateView, height uint64) {
	sv.(interface{ BindNetworkChainID(uint64) }).BindNetworkChainID(protocol.Local20ChainID)
	sv.(interface{ BindExecutionHeight(uint64) }).BindExecutionHeight(height)
}

func formalMetadataAssetID(id int) string {
	return fmt.Sprintf("0xf%063x", id)
}

func formalMetadataIssue(id int, metadata *pb.TokenMetadata) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_IssueTokenTx{IssueTokenTx: &pb.IssueTokenTx{
		Base: &pb.BaseMessage{TxId: formalMetadataAssetID(id), FromAddress: formalMetadataOwner,
			ChainId: protocol.Local20ChainID}, TotalSupply: "2", CanMint: true, CanBurn: true, Metadata: metadata}}}
}

func formalMetadataView(t *testing.T) StateView {
	t.Helper()
	sv := newMemStateView()
	formalMetadataContext(sv, protocol.Local20TokenMetadataActivationHeight)
	sv.Set(keys.KeyAccount(formalMetadataOwner), mustMarshalProto(t, &pb.Account{Address: formalMetadataOwner}))
	return sv
}

func formalMetadataBytes(t *testing.T, sv StateView) map[string][]byte {
	t.Helper()
	values, err := sv.Scan("")
	require.NoError(t, err)
	result := make(map[string][]byte, len(values))
	for key, value := range values {
		result[key] = bytes.Clone(value)
	}
	return result
}

func formalMetadataApply(t *testing.T, sv StateView, handler TxHandler, tx *pb.AnyTx, accepted bool) {
	t.Helper()
	before := formalMetadataBytes(t, sv)
	ops, receipt, err := handler.DryRun(tx, sv)
	if !accepted {
		require.Error(t, err)
		require.NotNil(t, receipt)
		require.Equal(t, "FAILED", receipt.Status)
		require.Empty(t, ops)
		require.Equal(t, before, formalMetadataBytes(t, sv), "rejected handler wrote business state")
		return
	}
	require.NoError(t, err)
	require.Equal(t, "SUCCEED", receipt.Status)
	applyWriteOpsToStateView(sv, ops)
}

func TestFormalTokenMetadataValidation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*pb.TokenMetadata)
		valid  bool
	}{
		{"valid", func(*pb.TokenMetadata) {}, true},
		{"zero-decimals", func(m *pb.TokenMetadata) { m.Decimals = proto.Uint32(0) }, true},
		{"18-decimals", func(m *pb.TokenMetadata) { m.Decimals = proto.Uint32(18) }, true},
		{"no-icon", func(m *pb.TokenMetadata) { m.IconUri = ""; m.IconSha256 = nil }, false},
		{"empty-description", func(m *pb.TokenMetadata) { m.Description = "" }, false},
		{"blank-description", func(m *pb.TokenMetadata) { m.Description = " \t\n" }, false},
		{"unicode-blank-description", func(m *pb.TokenMetadata) { m.Description = "\u00a0\u3000\ufeff" }, false},
		{"bom-description", func(m *pb.TokenMetadata) { m.Description = "\ufeff" }, false},
		{"description-original-bytes", func(m *pb.TokenMetadata) { m.Description = "\ufeff \t描述\n\u3000" }, true},
		{"name-128-bytes", func(m *pb.TokenMetadata) { m.Name = strings.Repeat("é", 64) }, true},
		{"name-129-bytes", func(m *pb.TokenMetadata) { m.Name = strings.Repeat("é", 64) + "a" }, false},
		{"missing-decimals", func(m *pb.TokenMetadata) { m.Decimals = nil }, false},
		{"19-decimals", func(m *pb.TokenMetadata) { m.Decimals = proto.Uint32(19) }, false},
		{"version-zero", func(m *pb.TokenMetadata) { m.Version = 0 }, false},
		{"version-two", func(m *pb.TokenMetadata) { m.Version = 2 }, false},
		{"empty-name", func(m *pb.TokenMetadata) { m.Name = "" }, false},
		{"invalid-utf8-name", func(m *pb.TokenMetadata) { m.Name = string([]byte{0xff}) }, false},
		{"empty-symbol", func(m *pb.TokenMetadata) { m.Symbol = "" }, false},
		{"symbol-32", func(m *pb.TokenMetadata) { m.Symbol = "A" + strings.Repeat("_", 31) }, true},
		{"symbol-33", func(m *pb.TokenMetadata) { m.Symbol = strings.Repeat("A", 33) }, false},
		{"symbol-prefix", func(m *pb.TokenMetadata) { m.Symbol = "_A" }, false},
		{"symbol-unicode", func(m *pb.TokenMetadata) { m.Symbol = "币" }, false},
		{"description-1024", func(m *pb.TokenMetadata) { m.Description = strings.Repeat("x", 1024) }, true},
		{"description-1025", func(m *pb.TokenMetadata) { m.Description = strings.Repeat("x", 1025) }, false},
		{"description-invalid", func(m *pb.TokenMetadata) { m.Description = string([]byte{0xff}) }, false},
		{"uri-512", func(m *pb.TokenMetadata) { m.IconUri = "https://example.invalid/" + strings.Repeat("x", 488) }, true},
		{"uri-513", func(m *pb.TokenMetadata) { m.IconUri = "https://example.invalid/" + strings.Repeat("x", 489) }, false},
		{"digest-31", func(m *pb.TokenMetadata) { m.IconSha256 = make([]byte, 31) }, false},
		{"digest-33", func(m *pb.TokenMetadata) { m.IconSha256 = make([]byte, 33) }, false},
		{"missing-digest", func(m *pb.TokenMetadata) { m.IconSha256 = nil }, false},
		{"missing-uri", func(m *pb.TokenMetadata) { m.IconUri = "" }, false},
		{"unknown-protobuf", func(m *pb.TokenMetadata) { m.ProtoReflect().SetUnknown([]byte{0x40, 1}) }, false},
	}
	for _, uri := range []string{"http://example.invalid/a", "javascript:alert(1)", "data:image/png;base64,AA==",
		"blob:https://example.invalid/id", "file:///image.png", "https://user@example.invalid/a", "https://example.invalid/#x",
		"https://example.invalid/\na", "https://example.invalid/ a", "https://example.invalid/\\a"} {
		value := uri
		cases = append(cases, struct {
			name   string
			mutate func(*pb.TokenMetadata)
			valid  bool
		}{
			"uri-rejected-" + value, func(m *pb.TokenMetadata) { m.IconUri = value }, false})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			meta := formalMetadataValue(1)
			tc.mutate(meta)
			if tc.valid {
				require.NoError(t, pb.ValidateIssueTokenMetadata(meta))
			} else {
				require.Error(t, pb.ValidateIssueTokenMetadata(meta))
			}
			sv := formalMetadataView(t)
			formalMetadataApply(t, sv, &IssueTokenTxHandler{}, formalMetadataIssue(1, meta), tc.valid)
			if tc.valid {
				raw, exists, err := sv.Get(keys.KeyToken(formalMetadataAssetID(1)))
				require.NoError(t, err)
				require.True(t, exists)
				var token pb.Token
				require.NoError(t, proto.Unmarshal(raw, &token))
				require.True(t, proto.Equal(meta, token.Metadata), "metadata not persisted exactly")
				require.Equal(t, "2", token.TotalSupply)
				require.Equal(t, protocol.Local20TokenMetadataActivationHeight, token.CreateHeight)
				require.Equal(t, "2", GetBalance(sv, formalMetadataOwner, token.Address).Balance)
			}
		})
	}
}

type formalMetadataInt struct {
	Value string `json:"#bigint"`
}

func (v formalMetadataInt) number(t *testing.T) int {
	t.Helper()
	n, err := strconv.Atoi(v.Value)
	require.NoError(t, err)
	return n
}

type formalMetadataModelToken struct {
	Exists                           bool
	Metadata, Supply, Balance, Owner formalMetadataInt
}
type formalMetadataModel struct {
	Accepted bool
	Input    struct{ Op, Asset, Metadata, Shape formalMetadataInt }
	Tokens   struct {
		Entries [][]json.RawMessage `json:"#map"`
	}
}

func TestFormalTokenMetadataITF(t *testing.T) {
	pattern := os.Getenv("DEX_FORMAL_ITF_TOKEN_METADATA")
	if pattern == "" {
		t.Skip("formal/token_metadata.ps1 supplies the model ITF")
	}
	paths, err := filepath.Glob(pattern)
	require.NoError(t, err)
	require.Len(t, paths, 1)
	trace, err := itftrace.Load(paths[0])
	require.NoError(t, err)
	require.Len(t, trace.States, 9)
	sv := formalMetadataView(t)
	for edge, row := range trace.States[1:] {
		var model formalMetadataModel
		raw, err := json.Marshal(row.Values)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &model))
		op, asset := model.Input.Op.number(t), model.Input.Asset.number(t)
		assetID := formalMetadataAssetID(asset)
		base := &pb.BaseMessage{TxId: fmt.Sprintf("formal-edge-%d", edge), FromAddress: formalMetadataOwner, ChainId: protocol.Local20ChainID}
		switch op {
		case 0:
			formalMetadataApply(t, sv, &IssueTokenTxHandler{}, formalMetadataIssue(asset, formalMetadataValue(model.Input.Metadata.number(t))), model.Accepted)
		case 1:
			formalMetadataApply(t, sv, &MintTokenTxHandler{}, &pb.AnyTx{Content: &pb.AnyTx_MintTokenTx{MintTokenTx: &pb.MintTokenTx{Base: base, TokenAddr: assetID, Amount: "1"}}}, model.Accepted)
		case 2:
			formalMetadataApply(t, sv, &BurnTokenTxHandler{}, &pb.AnyTx{Content: &pb.AnyTx_BurnTokenTx{BurnTokenTx: &pb.BurnTokenTx{Base: base, TokenAddr: assetID, Amount: "1"}}}, model.Accepted)
		case 3:
			formalMetadataApply(t, sv, &TransferOwnershipTxHandler{}, &pb.AnyTx{Content: &pb.AnyTx_TransferOwnershipTx{TransferOwnershipTx: &pb.TransferOwnershipTx{Base: base, TokenAddr: assetID, NewOwner: formalMetadataNewOwner}}}, model.Accepted)
		case 4:
			                                                                     
			                                                                     
			values := formalMetadataBytes(t, sv)
			sv = newMemStateView()
			formalMetadataContext(sv, protocol.Local20TokenMetadataActivationHeight)
			for key, value := range values {
				sv.Set(key, value)
			}
		default:
			t.Fatalf("unmapped model op %d", op)
		}
		for _, entry := range model.Tokens.Entries {
			require.Len(t, entry, 2)
			var key formalMetadataInt
			var expected formalMetadataModelToken
			require.NoError(t, json.Unmarshal(entry[0], &key))
			require.NoError(t, json.Unmarshal(entry[1], &expected))
			id := formalMetadataAssetID(key.number(t))
			raw, exists, err := sv.Get(keys.KeyToken(id))
			require.NoError(t, err)
			require.Equal(t, expected.Exists, exists, "edge %d", edge)
			if !exists {
				continue
			}
			var token pb.Token
			require.NoError(t, proto.Unmarshal(raw, &token))
			require.Equal(t, id, token.Address)
			require.True(t, proto.Equal(formalMetadataValue(expected.Metadata.number(t)), token.Metadata), "immutable metadata edge %d", edge)
			require.Equal(t, expected.Supply.Value, token.TotalSupply)
			require.Equal(t, expected.Balance.Value, GetBalance(sv, formalMetadataOwner, id).Balance)
			owner := formalMetadataOwner
			if expected.Owner.number(t) == 2 {
				owner = formalMetadataNewOwner
			}
			require.Equal(t, owner, token.Owner)
		}
	}
}

func TestFormalTokenMetadataRequiredITF(t *testing.T) {
	pattern := os.Getenv("DEX_FORMAL_ITF_TOKEN_METADATA_REQUIRED")
	if pattern == "" {
		t.Skip("formal/token_metadata.ps1 supplies the required-field model ITF")
	}
	paths, err := filepath.Glob(pattern)
	require.NoError(t, err)
	require.Len(t, paths, 1)
	trace, err := itftrace.Load(paths[0])
	require.NoError(t, err)
	require.Len(t, trace.States, 6)
	sv := formalMetadataView(t)
	formalMetadataContext(sv, 1)
	for edge, row := range trace.States[1:] {
		var model formalMetadataModel
		raw, err := json.Marshal(row.Values)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &model))
		require.Equal(t, 0, model.Input.Op.number(t))
		meta := formalMetadataValue(model.Input.Metadata.number(t))
		switch shape := model.Input.Shape.number(t); shape {
		case 0:
		case 15:
			meta.Description = ""
		case 16:
			meta.Description = "\t\n \u00a0\u3000\ufeff"
		case 17:
			meta.IconUri, meta.IconSha256 = "", nil
		case 18:
			meta.IconUri = ""
		default:
			t.Fatalf("unmapped required-field shape %d", shape)
		}
		formalMetadataApply(t, sv, &IssueTokenTxHandler{}, formalMetadataIssue(1, meta), model.Accepted)
		for _, entry := range model.Tokens.Entries {
			var key formalMetadataInt
			var expected formalMetadataModelToken
			require.NoError(t, json.Unmarshal(entry[0], &key))
			require.NoError(t, json.Unmarshal(entry[1], &expected))
			id := formalMetadataAssetID(key.number(t))
			stored, exists, err := sv.Get(keys.KeyToken(id))
			require.NoError(t, err)
			require.Equal(t, expected.Exists, exists, "required-field edge %d", edge)
			if exists {
				var token pb.Token
				require.NoError(t, proto.Unmarshal(stored, &token))
				require.Equal(t, expected.Supply.Value, token.TotalSupply)
				require.Equal(t, expected.Balance.Value, GetBalance(sv, formalMetadataOwner, id).Balance)
				require.True(t, proto.Equal(formalMetadataValue(expected.Metadata.number(t)), token.Metadata))
			}
		}
	}
}

func TestFormalTokenMetadataFreshFirstBlock(t *testing.T) {
	require.EqualValues(t, 1, protocol.Local20TokenMetadataActivationHeight,
		"reset Local20 must not restore an early issuance bypass")
	require.EqualValues(t, 1, protocol.ProductionTokenMetadataActivationHeight,
		"production 51025 must enforce token metadata from H=1")
	for _, chainID := range []uint64{protocol.Local20ChainID, protocol.ProductionChainID} {
		for _, height := range []uint64{1, 2} {
			sv := formalMetadataView(t)
			sv.(interface{ BindNetworkChainID(uint64) }).BindNetworkChainID(chainID)
			sv.(interface{ BindExecutionHeight(uint64) }).BindExecutionHeight(height)
			legacy := formalMetadataIssue(1, nil)
			legacy.GetBase().ChainId = chainID
			legacy.GetBase().ExecutedHeight = 0
			formalMetadataApply(t, sv, &IssueTokenTxHandler{}, legacy, false)
		}
	}
}

func TestFormalTokenMetadataPersistenceReplay(t *testing.T) {
	sv := formalMetadataView(t)
	for id := 1; id <= 2; id++ {
		formalMetadataApply(t, sv, &IssueTokenTxHandler{}, formalMetadataIssue(id, formalMetadataValue(id)), true)
	}
	expected := formalMetadataBytes(t, sv)
	path := t.TempDir()
	manager, err := db.NewManager(path, logs.NewNodeLogger("formal-token-metadata", 0))
	require.NoError(t, err)
	_, err = manager.SyncFinalizedStateUpdates(1, writeOpsAsInterfaces(sv.Diff()), true)
	require.NoError(t, err)
	root := bytes.Clone(manager.GetStateFingerprint())
	require.Len(t, root, 32)
	require.NoError(t, manager.CloseWithError())
	manager, err = db.NewManager(path, logs.NewNodeLogger("formal-token-reopen", 0))
	require.NoError(t, err)
	t.Cleanup(manager.Close)
	require.Equal(t, root, manager.GetStateFingerprint())
	restored := NewStateView(manager.Get, manager.Scan)
	formalMetadataContext(restored, protocol.Local20TokenMetadataActivationHeight)
	for key, value := range expected {
		got, found, err := restored.Get(key)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, value, got)
	}
	formalMetadataApply(t, restored, &IssueTokenTxHandler{}, formalMetadataIssue(1, formalMetadataValue(1)), false)
	require.Empty(t, restored.Diff(), "replay changed durable business state")
	                                                                          
	copyDB, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("formal-token-copy", 0))
	require.NoError(t, err)
	t.Cleanup(copyDB.Close)
	_, err = copyDB.SyncFinalizedStateUpdates(1, writeOpsAsInterfaces(sv.Diff()), true)
	require.NoError(t, err)
	require.Equal(t, root, copyDB.GetStateFingerprint())
	changed := proto.Clone(formalMetadataValue(1)).(*pb.TokenMetadata)
	changed.Description += "different committed text"
	var token pb.Token
	require.NoError(t, proto.Unmarshal(expected[keys.KeyToken(formalMetadataAssetID(1))], &token))
	token.Metadata = changed
	_, err = copyDB.SyncFinalizedStateUpdates(2, writeOpsAsInterfaces([]WriteOp{{Key: keys.KeyToken(token.Address), Value: mustMarshalProto(t, &token)}}), true)
	require.NoError(t, err)
	require.NotEqual(t, root, copyDB.GetStateFingerprint(), "state root did not bind metadata bytes")
}

func formalMetadataMigrationFixture(t *testing.T) StateView {
	t.Helper()
	sv := newMemStateView()
	seeds := protocol.Local20TokenMetadataSeeds()
	require.Len(t, seeds, 16)
	for i, seed := range seeds {
		token := &pb.Token{Address: seed.Address, Type: pb.TokenType(seed.Type), NativeChain: seed.NativeChain,
			NativeContract: seed.NativeContract, Owner: formalMetadataOwner, TotalSupply: strconv.Itoa(i + 123)}
		sv.Set(keys.KeyToken(seed.Address), mustMarshalProto(t, token))
		SetBalance(sv, formalMetadataOwner, seed.Address, &pb.TokenBalance{Balance: token.TotalSupply})
	}
	sv.Set(keys.KeyToken("old-user-UNI"), mustMarshalProto(t, &pb.Token{Address: "old-user-UNI", Owner: formalMetadataOwner, TotalSupply: "300", Type: pb.TokenType_TOKEN_NATIVE}))
	sv.Set(keys.KeyProtocolVersion(), []byte("2"))
	return sv
}

type formalMetadataReadFault struct {
	StateView
	key string
}

func (v formalMetadataReadFault) Get(key string) ([]byte, bool, error) {
	if key == v.key {
		return nil, false, fmt.Errorf("formal injected state read failure")
	}
	return v.StateView.Get(key)
}

func TestFormalTokenMetadataMigration(t *testing.T) {
	for _, chainID := range []uint64{protocol.Local20ChainID, protocol.ProductionChainID} {
		t.Run(fmt.Sprintf("chain=%d", chainID), func(t *testing.T) {
			height := protocol.TokenMetadataActivationHeight(chainID)
			wantReceipt := protocol.TokenMetadataReceiptValue(chainID)
			otherChain := protocol.ProductionChainID
			if chainID == protocol.ProductionChainID {
				otherChain = protocol.Local20ChainID
			}
			executor := &Executor{networkChainID: chainID}
			t.Run("last-read-error", func(t *testing.T) {
				sv := formalMetadataMigrationFixture(t)
				before := formalMetadataBytes(t, sv)
				seeds := protocol.Local20TokenMetadataSeeds()
				fault := formalMetadataReadFault{StateView: sv, key: keys.KeyToken(seeds[len(seeds)-1].Address)}
				require.ErrorContains(t, executor.applyTokenMetadataMigration(fault, height), "injected state read failure")
				require.Equal(t, before, formalMetadataBytes(t, sv))
			})
			t.Run("fixed-assets-and-idempotence", func(t *testing.T) {
				sv := formalMetadataMigrationFixture(t)
				before := formalMetadataBytes(t, sv)
				require.NoError(t, executor.applyTokenMetadataMigration(sv, height-1))
				require.Equal(t, before, formalMetadataBytes(t, sv))
				require.NoError(t, executor.applyTokenMetadataMigration(sv, height))
				after := formalMetadataBytes(t, sv)
				for key, raw := range before {
					if strings.HasPrefix(key, keys.KeyToken("")) && key != keys.KeyToken("old-user-UNI") {
						var oldToken, newToken pb.Token
						require.NoError(t, proto.Unmarshal(raw, &oldToken))
						require.NoError(t, proto.Unmarshal(after[key], &newToken))
						require.NoError(t, pb.ValidateTokenMetadata(newToken.Metadata))
						newToken.Metadata = nil
						require.True(t, proto.Equal(&oldToken, &newToken), "migration changed identity, owner or supply: %s", key)
					} else {
						require.Equal(t, raw, after[key], key)
					}
				}
				require.Len(t, after, len(before)+1)
				require.Equal(t, wantReceipt, string(after[keys.KeyTokenMetadataUpgradeReceipt()]))
				require.NoError(t, executor.applyTokenMetadataMigration(sv, height+1))
				require.Equal(t, after, formalMetadataBytes(t, sv))
			})
			for _, scenario := range []string{"last-identity-conflict", "last-metadata-conflict", "last-missing", "late-receipt-missing", "early-receipt", "bad-receipt", "cross-chain-receipt"} {
				t.Run(scenario, func(t *testing.T) {
					sv := formalMetadataMigrationFixture(t)
					at := height
					seeds := protocol.Local20TokenMetadataSeeds()
					seed := seeds[len(seeds)-1]
					last := &pb.Token{Address: seed.Address, Type: pb.TokenType(seed.Type), NativeChain: seed.NativeChain,
						NativeContract: seed.NativeContract, Metadata: &pb.TokenMetadata{Version: seed.Version,
							Name: seed.Name, Symbol: seed.Symbol, Decimals: proto.Uint32(seed.Decimals)}}
					switch scenario {
					case "last-identity-conflict":
						last.Metadata = nil
						last.NativeContract += "bad"
						sv.Set(keys.KeyToken(last.Address), mustMarshalProto(t, last))
					case "last-metadata-conflict":
						last.Metadata.Name = "conflict"
						sv.Set(keys.KeyToken(last.Address), mustMarshalProto(t, last))
					case "last-missing":
						sv.Del(keys.KeyToken(last.Address))
					case "late-receipt-missing":
						at++
					case "early-receipt":
						at--
						sv.Set(keys.KeyTokenMetadataUpgradeReceipt(), []byte(wantReceipt))
					case "bad-receipt":
						sv.Set(keys.KeyTokenMetadataUpgradeReceipt(), []byte("wrong-chain-or-list"))
					case "cross-chain-receipt":
						sv.Set(keys.KeyTokenMetadataUpgradeReceipt(), []byte(protocol.TokenMetadataReceiptValue(otherChain)))
					}
					before := formalMetadataBytes(t, sv)
					require.Error(t, executor.applyTokenMetadataMigration(sv, at))
					require.Equal(t, before, formalMetadataBytes(t, sv), "failed migration wrote partial business state")
				})
			}
		})
	}
	t.Run("unauthorized-chain-inactive", func(t *testing.T) {
		sv := formalMetadataMigrationFixture(t)
		before := formalMetadataBytes(t, sv)
		require.NoError(t, (&Executor{networkChainID: 99999}).applyTokenMetadataMigration(sv, 1))
		require.Equal(t, before, formalMetadataBytes(t, sv))
	})
}

func TestFormalTokenMetadataTrustedHeight(t *testing.T) {
	for _, at := range []uint64{protocol.Local20TokenMetadataActivationHeight - 1, protocol.Local20TokenMetadataActivationHeight, protocol.Local20TokenMetadataActivationHeight + 1} {
		for _, present := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/present-%t", at, present), func(t *testing.T) {
				sv := formalMetadataView(t)
				formalMetadataContext(sv, at)
				var meta *pb.TokenMetadata
				if present {
					meta = formalMetadataValue(1)
				}
				tx := formalMetadataIssue(1, meta)
				if at < protocol.Local20TokenMetadataActivationHeight {
					tx.GetBase().ExecutedHeight = protocol.Local20TokenMetadataActivationHeight
				} else {
					tx.GetBase().ExecutedHeight = 1
				}
				formalMetadataApply(t, sv, &IssueTokenTxHandler{}, tx, present == (at >= protocol.Local20TokenMetadataActivationHeight))
				if present && at >= protocol.Local20TokenMetadataActivationHeight {
					raw, _, err := sv.Get(keys.KeyToken(tx.GetTxId()))
					require.NoError(t, err)
					var token pb.Token
					require.NoError(t, proto.Unmarshal(raw, &token))
					require.Equal(t, at, token.CreateHeight, "untrusted ExecutedHeight changed creation identity")
				}
			})
		}
	}
}
