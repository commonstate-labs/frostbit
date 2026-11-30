package vm

import (
	"dex/assetid"
	"dex/db"
	"dex/formal/itftrace"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const formalEVMChain = protocol.Local20ChainID

var formalEVMAuthorizedChains = []uint64{protocol.Local20ChainID, protocol.ProductionChainID}
var formalEVMReceiver = common.HexToAddress("0x1000000000000000000000000000000000000001")

type formalEVMInt struct {
	Value string `json:"#bigint"`
}

func (i formalEVMInt) number(t *testing.T) int64 {
	t.Helper()
	n, err := strconv.ParseInt(i.Value, 10, 64)
	require.NoError(t, err)
	return n
}

type formalEVMEnvelope struct {
	ExpectedChain, TxChain, Kind, Amount, Gas, Cap, Tip formalEVMInt
	Height, ExecutedHeight                              formalEVMInt
	Protected, Canonical, Signer, Plain, NonceRoom      bool
	ExactProjection                                     bool
}

type formalEVMObservation struct {
	Edge, Fee formalEVMInt
	Input     formalEVMEnvelope
	Admitted  bool
}

func formalEVMOtherAuthorizedChain(chainID uint64) uint64 {
	if chainID == protocol.Local20ChainID {
		return protocol.ProductionChainID
	}
	return protocol.Local20ChainID
}

func signFormalEVMEnvelope(t *testing.T, input formalEVMEnvelope) ([]byte, *types.Transaction, string) {
	t.Helper()
	                                                                                           
	key, err := crypto.ToECDSA(append(make([]byte, 31), 0x31))
	require.NoError(t, err)
	sender := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
	nonce := uint64(0)
	if !input.NonceRoom {
		nonce = math.MaxUint64
	}
	chain := big.NewInt(input.TxChain.number(t))
	gas := uint64(input.Gas.number(t))
	value := big.NewInt(input.Amount.number(t))
	cap := big.NewInt(input.Cap.number(t))
	tip := big.NewInt(input.Tip.number(t))
	var data []byte
	if !input.Plain {
		data = []byte{1}
	}
	var inner types.TxData
	switch input.Kind.number(t) {
	case 0:
		inner = &types.LegacyTx{Nonce: nonce, To: &formalEVMReceiver, Value: value, Gas: gas, GasPrice: cap, Data: data}
	case 1:
		inner = &types.AccessListTx{ChainID: chain, Nonce: nonce, To: &formalEVMReceiver, Value: value, Gas: gas, GasPrice: cap, Data: data}
	case 2:
		inner = &types.DynamicFeeTx{ChainID: chain, Nonce: nonce, To: &formalEVMReceiver, Value: value, Gas: gas, GasFeeCap: cap, GasTipCap: tip, Data: data}
	default:
		t.Fatal("unsupported model transaction kind")
	}
	var signer types.Signer = types.LatestSignerForChainID(chain)
	if !input.Protected {
		signer = types.HomesteadSigner{}
	}
	signed, err := types.SignNewTx(key, signer, inner)
	require.NoError(t, err)
	if !input.Signer {
		signed, err = signed.WithSignature(signer, make([]byte, 65))
		require.NoError(t, err)
	}
	raw, err := signed.MarshalBinary()
	require.NoError(t, err)
	if !input.Canonical {
		raw = append(raw, 0)
	}
	return raw, signed, sender
}

func TestFormalLocal20EVMTransferITF(t *testing.T) {
	path := os.Getenv("DEX_FORMAL_ITF_LOCAL20_EVM_TRANSFER")
	if path == "" {
		t.Skip("formal/formal_local20_evm_transfer.ps1 supplies the model ITF")
	}
	files, err := filepath.Glob(path)
	require.NoError(t, err)
	require.Len(t, files, 1)
	trace, err := itftrace.Load(files[0])
	require.NoError(t, err)
	require.Len(t, trace.States, 35)
	for i, row := range trace.States[1:] {
		var want formalEVMObservation
		raw, err := json.Marshal(row.Values)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &want))
		require.EqualValues(t, i+1, want.Edge.number(t))
		t.Run(fmt.Sprintf("edge-%d", i+1), func(t *testing.T) {
			expectedChain := uint64(want.Input.ExpectedChain.number(t))
			height := formalEVMHeight(t, want.Input.Height)
			envelope, signed, sender := signFormalEVMEnvelope(t, want.Input)
			projected, err := txverify.ProjectLocal20EVMTransferAtHeight(envelope, expectedChain, height)
			if !want.Admitted && want.Input.ExactProjection {
				require.Error(t, err)
				require.Nil(t, projected)
				return
			}
			require.NoError(t, err)
			projected.GetBase().ExecutedHeight = formalEVMHeight(t, want.Input.ExecutedHeight)
			if !want.Input.ExactProjection {
				projected.GetTransaction().To = "0x2000000000000000000000000000000000000002"
				require.Error(t, txverify.Verify(projected, expectedChain), "same hash may not authorize changed receiver")
				return
			}
			require.NoError(t, txverify.VerifyAtHeight(projected, expectedChain, height))
			require.NoError(t, txverify.ValidateAdmittedLocal20EVMFeeAtHeight(projected.GetTransaction(), height))
			                                                                                       
			otherChain := formalEVMOtherAuthorizedChain(expectedChain)
			for _, wrongChain := range []uint64{otherChain, 99999} {
				_, wrongErr := txverify.ProjectLocal20EVMTransferAtHeight(envelope, wrongChain, height)
				require.Error(t, wrongErr, "raw EVM tx for %d projected on chain %d", expectedChain, wrongChain)
				require.Error(t, txverify.VerifyAtHeight(projected, wrongChain, height))
			}
			transfer := projected.GetTransaction()
			require.Equal(t, signed.Hash().Hex(), transfer.Base.TxId)
			require.Equal(t, sender, transfer.Base.FromAddress)
			require.Equal(t, strings.ToLower(formalEVMReceiver.Hex()), transfer.To)
			require.Equal(t, assetid.FB, transfer.TokenAddress)
			require.Equal(t, strconv.FormatInt(want.Input.Amount.number(t)/10000000000, 10), transfer.Amount)
			require.Equal(t, strconv.FormatInt(want.Fee.number(t), 10), transfer.Base.Fee)
			require.Equal(t, signed.Nonce(), transfer.Base.Nonce)
			require.EqualValues(t, expectedChain, transfer.Base.ChainId)
		})
	}
}

func formalEVMGoodEnvelopeForChain(chainID uint64) formalEVMEnvelope {
	c := formalEVMInt{strconv.FormatUint(chainID, 10)}
	return formalEVMEnvelope{
		ExpectedChain: c, TxChain: c, Kind: formalEVMInt{"2"}, Amount: formalEVMInt{"120000000000"},
		Gas: formalEVMInt{"25000"}, Cap: formalEVMInt{"410000000"}, Tip: formalEVMInt{"14000000"},
		Height: formalEVMInt{"1"}, ExecutedHeight: formalEVMInt{"0"},
		Protected: true, Canonical: true, Signer: true, Plain: true, NonceRoom: true, ExactProjection: true,
	}
}

func formalEVMGoodEnvelope() formalEVMEnvelope {
	return formalEVMGoodEnvelopeForChain(formalEVMChain)
}

func formalEVMHeight(t *testing.T, value formalEVMInt) uint64 {
	t.Helper()
	height := value.number(t)
	require.GreaterOrEqual(t, height, int64(0))
	require.EqualValues(t, 1, protocol.Local20EVMFeeActivationHeight)
	return uint64(height)
}

func formalEVMNativeEnvelope(t *testing.T, input formalEVMEnvelope, raw []byte, signed *types.Transaction, sender string, fee int64) *pb.AnyTx {
	t.Helper()
	return &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{
			TxId: signed.Hash().Hex(), FromAddress: sender,
			Fee: strconv.FormatInt(fee, 10), Nonce: signed.Nonce(), ChainId: uint64(input.ExpectedChain.number(t)),
		},
		To: strings.ToLower(formalEVMReceiver.Hex()), TokenAddress: assetid.FB,
		Amount: strconv.FormatInt(input.Amount.number(t)/10000000000, 10), EvmRawTx: raw,
	}}}
}

func TestFormalLocal20EVMTransferTrustedHeight(t *testing.T) {
	t.Run("local20-historical-boundary", func(t *testing.T) {
		input := formalEVMGoodEnvelopeForChain(protocol.Local20ChainID)
		input.Cap = formalEVMInt{"490000000"}
		raw, signed, sender := signFormalEVMEnvelope(t, input)
		legacy := formalEVMNativeEnvelope(t, input, raw, signed, sender, 1029)
		current := formalEVMNativeEnvelope(t, input, raw, signed, sender, 1035)
		activation := protocol.Local20EVMFeeActivationHeight
		for _, claimed := range []uint64{0, activation - 1, activation, activation + 1} {
			legacy.GetBase().ExecutedHeight = claimed
			current.GetBase().ExecutedHeight = claimed
			require.NoError(t, txverify.VerifyAtHeight(legacy, protocol.Local20ChainID, activation-1))
			require.Error(t, txverify.VerifyAtHeight(current, protocol.Local20ChainID, activation-1))
			for _, height := range []uint64{activation, activation + 1} {
				require.Error(t, txverify.VerifyAtHeight(legacy, protocol.Local20ChainID, height))
				require.NoError(t, txverify.VerifyAtHeight(current, protocol.Local20ChainID, height))
			}
			require.Error(t, txverify.Verify(legacy, protocol.Local20ChainID))
			require.NoError(t, txverify.Verify(current, protocol.Local20ChainID))
		}
	})
	t.Run("production-51025-never-historical", func(t *testing.T) {
		input := formalEVMGoodEnvelopeForChain(protocol.ProductionChainID)
		input.Cap = formalEVMInt{"490000000"}
		raw, signed, sender := signFormalEVMEnvelope(t, input)
		legacy := formalEVMNativeEnvelope(t, input, raw, signed, sender, 1029)
		current := formalEVMNativeEnvelope(t, input, raw, signed, sender, 1035)
		for _, height := range []uint64{0, 1, 2} {
			require.False(t, protocol.UseHistoricalLocal20EVMFee(protocol.ProductionChainID, height))
			for _, claimed := range []uint64{0, 1, 664} {
				legacy.GetBase().ExecutedHeight = claimed
				current.GetBase().ExecutedHeight = claimed
				require.Error(t, txverify.VerifyAtHeight(legacy, protocol.ProductionChainID, height))
				require.Error(t, txverify.ValidateAdmittedLocal20EVMFeeAtHeight(legacy.GetTransaction(), height))
				require.NoError(t, txverify.VerifyAtHeight(current, protocol.ProductionChainID, height))
				require.NoError(t, txverify.ValidateAdmittedLocal20EVMFeeAtHeight(current.GetTransaction(), height))
			}
			projected, err := txverify.ProjectLocal20EVMTransferAtHeight(raw, protocol.ProductionChainID, height)
			require.NoError(t, err)
			require.Equal(t, "1035", projected.GetBase().Fee)
		}
		                                                                             
		lowGas := formalEVMGoodEnvelopeForChain(protocol.ProductionChainID)
		lowGas.Kind, lowGas.Gas, lowGas.Cap, lowGas.Tip = formalEVMInt{"0"}, formalEVMInt{"21000"}, formalEVMInt{"480000000"}, formalEVMInt{"0"}
		lowGasRaw, lowGasSigned, lowGasSender := signFormalEVMEnvelope(t, lowGas)
		_, err := txverify.ProjectLocal20EVMTransferAtHeight(lowGasRaw, protocol.ProductionChainID, 0)
		require.Error(t, err)
		lowGasEnv := formalEVMNativeEnvelope(t, lowGas, lowGasRaw, lowGasSigned, lowGasSender, 1008)
		require.Error(t, txverify.VerifyAtHeight(lowGasEnv, protocol.ProductionChainID, 0))
		require.Error(t, txverify.ValidateAdmittedLocal20EVMFeeAtHeight(lowGasEnv.GetTransaction(), 0))
	})
}

func TestFormalLocal20EVMTransferFreshFirstBlock(t *testing.T) {
	require.EqualValues(t, 1, protocol.Local20EVMFeeActivationHeight,
		"fresh Local20 must not restore the removed extra fee")
	for _, chainID := range formalEVMAuthorizedChains {
		t.Run(fmt.Sprintf("chain=%d", chainID), func(t *testing.T) {
			input := formalEVMGoodEnvelopeForChain(chainID)
			input.Cap, input.Tip = formalEVMInt{"800000000"}, formalEVMInt{"0"}
			raw, _, _ := signFormalEVMEnvelope(t, input)
			current, err := txverify.ProjectLocal20EVMTransferAtHeight(raw, chainID, 1)
			require.NoError(t, err)
			require.Equal(t, "1000", current.GetBase().Fee)
			for _, claimed := range []uint64{0, 1, 664, 99999} {
				current.GetBase().ExecutedHeight = claimed
				require.NoError(t, txverify.VerifyAtHeight(current, chainID, 1))
				incorrect := proto.Clone(current).(*pb.AnyTx)
				incorrect.GetBase().Fee = "1008"
				require.Error(t, txverify.VerifyAtHeight(incorrect, chainID, 1),
					"transaction-supplied height must not restore extra fees")
			}
		})
	}
}

func TestFormalLocal20EVMTransferProjectionGuards(t *testing.T) {
	for _, chainID := range formalEVMAuthorizedChains {
		t.Run(fmt.Sprintf("chain=%d", chainID), func(t *testing.T) {
			raw, _, _ := signFormalEVMEnvelope(t, formalEVMGoodEnvelopeForChain(chainID))
			authorized, err := txverify.ProjectLocal20EVMTransfer(raw, chainID)
			require.NoError(t, err)
			require.NoError(t, txverify.Verify(authorized, chainID))
			otherChain := formalEVMOtherAuthorizedChain(chainID)
			mutations := map[string]func(*pb.Transaction){
				"sender":             func(x *pb.Transaction) { x.Base.FromAddress = x.To },
				"receiver":           func(x *pb.Transaction) { x.To = x.Base.FromAddress },
				"token":              func(x *pb.Transaction) { x.TokenAddress = "BTC" },
				"amount":             func(x *pb.Transaction) { x.Amount = "120" },
				"noncanonicalAmount": func(x *pb.Transaction) { x.Amount = "012" },
				"fee":                func(x *pb.Transaction) { x.Base.Fee = "1026" },
				"nonce":              func(x *pb.Transaction) { x.Base.Nonce++ },
				"chain":              func(x *pb.Transaction) { x.Base.ChainId++ },
				"otherAuthChain":     func(x *pb.Transaction) { x.Base.ChainId = otherChain },
				"unauthorizedChain":  func(x *pb.Transaction) { x.Base.ChainId = 99999 },
				"txHash":             func(x *pb.Transaction) { x.Base.TxId = "0x" + strings.Repeat("00", 32) },
				"heightGuard":        func(x *pb.Transaction) { x.Base.TargetHeight = 3 },
				"proposerGuard":      func(x *pb.Transaction) { x.Base.OnlyProposer = x.To },
				"extraSignature":     func(x *pb.Transaction) { x.Base.Signature = make([]byte, 64) },
				"extraPubkeys":       func(x *pb.Transaction) { x.Base.PublicKeys = &pb.PublicKeys{} },
				"unknownField":       func(x *pb.Transaction) { x.ProtoReflect().SetUnknown([]byte{0x78, 1}) },
				"stripRaw":           func(x *pb.Transaction) { x.EvmRawTx = nil },
			}
			for name, mutate := range mutations {
				t.Run(name, func(t *testing.T) {
					altered := proto.Clone(authorized).(*pb.AnyTx)
					mutate(altered.GetTransaction())
					require.Error(t, txverify.Verify(altered, altered.GetBase().ChainId), "mutation of authorized projection")
				})
			}
		})
	}
}

func TestFormalLocal20EVMTransferCommittedFundsAndReplay(t *testing.T) {
	for _, chainID := range formalEVMAuthorizedChains {
		t.Run(fmt.Sprintf("chain=%d", chainID), func(t *testing.T) {
			input := formalEVMGoodEnvelopeForChain(chainID)
			input.Cap, input.Tip = formalEVMInt{"800000000"}, formalEVMInt{"0"}
			raw, signed, sender := signFormalEVMEnvelope(t, input)
			tx, err := txverify.ProjectLocal20EVMTransfer(raw, chainID)
			require.NoError(t, err)
			require.NoError(t, txverify.Verify(tx, chainID))
			receiver := strings.ToLower(formalEVMReceiver.Hex())

			manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("formal-evm", 0))
			require.NoError(t, err)
			t.Cleanup(manager.Close)
			manager.InitWriteQueue(256, 20*time.Millisecond)
			fixture := newMemStateView()
			fixture.Set(keys.KeyAccount(sender), mustMarshalProto(t, &pb.Account{Address: sender}))
			fixture.Set(keys.KeyAccount(receiver), mustMarshalProto(t, &pb.Account{Address: receiver}))
			                                                                          
			                                                                            
			for _, seed := range protocol.Local20TokenMetadataSeeds() {
				token := &pb.Token{Address: seed.Address, Type: pb.TokenType(seed.Type), NativeChain: seed.NativeChain,
					NativeContract: seed.NativeContract, TotalSupply: "0"}
				if seed.Address == assetid.FB {
					token.TotalSupply = "2000005000"
				}
				fixture.Set(keys.KeyToken(seed.Address), mustMarshalProto(t, token))
			}
			SetBalance(fixture, sender, assetid.FB, &pb.TokenBalance{Balance: "1000005000"})
			SetBalance(fixture, receiver, assetid.FB, &pb.TokenBalance{Balance: "1000000000"})
			activation := protocol.Local20EVMFeeActivationHeight
			_, err = manager.SyncStateUpdates(activation-1, writeOpsAsInterfaces(fixture.Diff()))
			require.NoError(t, err)
			registry := NewHandlerRegistry()
			require.NoError(t, RegisterDefaultHandlers(registry))
			executor := NewExecutor(manager, registry, nil)
			executor.SetNetworkChainID(chainID)
			parent := "evm-fixture-genesis"
			for height := activation; height <= activation+1; height++ {
				blockID := fmt.Sprintf("formal-evm-%d-%d", chainID, height)
				block := &pb.Block{
					BlockHash: blockID,
					Header:    &pb.BlockHeader{PrevBlockHash: parent, Height: height, Timestamp: int64(height), StateRoot: manager.GetStateFingerprint()},
					Body:      []*pb.AnyTx{proto.Clone(tx).(*pb.AnyTx)},
				}
				require.NoError(t, executor.CommitFinalizedBlock(block))
				parent = blockID
				receipt := executor.TakeCommittedReceipts(blockID)[signed.Hash().Hex()]
				require.NotNil(t, receipt)
				if height == activation {
					require.Equal(t, "SUCCEED", receipt.Status, receipt.Error)
					require.Equal(t, "1000", receipt.Fee)
				} else {
					require.Equal(t, "FAILED", receipt.Status)
					require.Contains(t, receipt.Error, "invalid nonce")
					require.Equal(t, "0", receipt.Fee)
				}
				for owner, want := range map[string]string{sender: "1000003988", receiver: "1000000012", RuntimeFeePoolAccount: "1000"} {
					value, err := manager.Get(keys.KeyBalance(owner, assetid.FB))
					require.NoError(t, err)
					record := &pb.TokenBalanceRecord{}
					require.NoError(t, proto.Unmarshal(value, record))
					require.Equal(t, want, record.GetBalance().GetBalance(), "height %d owner %s", height, owner)
				}
				value, err := manager.Get(keys.KeyAccount(sender))
				require.NoError(t, err)
				account := &pb.Account{}
				require.NoError(t, proto.Unmarshal(value, account))
				require.EqualValues(t, 1, account.Nonce)
			}
			require.NoError(t, manager.ForceFlush())
			receipt, err := manager.GetTxReceipt(signed.Hash().Hex())
			require.NoError(t, err)
			require.Equal(t, "SUCCEED", receipt.Status, "replay must preserve the first persisted receipt")
			require.EqualValues(t, activation, receipt.BlockHeight)
			require.Equal(t, "1000", receipt.Fee)
			metaReceipt, err := manager.Get(keys.KeyTokenMetadataUpgradeReceipt())
			require.NoError(t, err)
			require.Equal(t, protocol.TokenMetadataReceiptValue(chainID), string(metaReceipt))
		})
	}
}
