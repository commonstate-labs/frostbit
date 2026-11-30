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
	"dex/witness"
	"encoding/binary"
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
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const formalWitnessWalletChain = protocol.Local20ChainID

type formalWitnessWalletInt struct {
	Value string `json:"#bigint"`
}

func (i formalWitnessWalletInt) uint64(t *testing.T) uint64 {
	t.Helper()
	n, err := strconv.ParseUint(i.Value, 10, 64)
	require.NoError(t, err)
	return n
}

type formalWitnessWalletObservation struct {
	Edge  formalWitnessWalletInt
	Input struct {
		ExpectedChain, SignedChain, DomainName, Amount, Fee, Height, Until formalWitnessWalletInt
		DomainVersion, Operation, Signer, NonceRoom, Projection            bool
	}
	Authorized, Executable bool
}

                                                                          
                                                  
func formalWitnessWalletSignatureVersioned(t *testing.T, intent txverify.Local20WitnessStakeIntent, chain uint64, name, version, typeName string, secret byte) (string, []byte) {
	t.Helper()
	key, err := crypto.ToECDSA(append(make([]byte, 31), secret))
	require.NoError(t, err)
	from := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
	address := intent.Account
	if address == "" {
		address = from
	}
	hash := func(v string) []byte { return crypto.Keccak256([]byte(v)) }
	uintWord := func(v uint64) []byte { return binary.BigEndian.AppendUint64(make([]byte, 24), v) }
	money := func(raw string) string {
		padded := strings.Repeat("0", max(0, 9-len(raw))) + raw
		whole, fraction := padded[:len(padded)-8], padded[len(padded)-8:]
		return whole + "." + fraction
	}
	nonce, err := strconv.ParseUint(intent.Nonce, 10, 64)
	require.NoError(t, err)
	until, err := strconv.ParseUint(intent.ValidUntilHeight, 10, 64)
	require.NoError(t, err)
	domainHash := crypto.Keccak256(
		hash("EIP712Domain(string name,string version,uint256 chainId)"), hash(name), hash(version), uintWord(chain),
	)
	structHash := crypto.Keccak256(
		hash(typeName+"(address account,string stakeFB,string feeFB,uint64 nonce,uint64 validUntilHeight)"),
		common.LeftPadBytes(common.HexToAddress(address).Bytes(), 32),
		hash(money(intent.Amount)), hash(money(intent.Fee)), uintWord(nonce), uintWord(until),
	)
	signature, err := crypto.Sign(crypto.Keccak256([]byte{0x19, 0x01}, domainHash, structHash), key)
	require.NoError(t, err)
	signature[64] += 27
	return from, signature
}

func formalWitnessWalletIntentForChain(t *testing.T, chainID uint64, amount string, nonce, until uint64) (txverify.Local20WitnessStakeIntent, []byte) {
	t.Helper()
	intent := txverify.Local20WitnessStakeIntent{
		Amount: amount, Fee: "1000", Nonce: strconv.FormatUint(nonce, 10),
		ValidUntilHeight: strconv.FormatUint(until, 10),
	}
	from, signature := formalWitnessWalletSignatureVersioned(t, intent, chainID, formalWalletExpectedDomainName(chainID), "1", "RegisterWitness", 0x42)
	intent.Account = from
	return intent, signature
}

func TestFormalLocal20WitnessWalletITF(t *testing.T) {
	pattern := os.Getenv("DEX_FORMAL_ITF_LOCAL20_WITNESS_WALLET")
	if pattern == "" {
		t.Skip("formal/formal_local20_witness_wallet.ps1 supplies the model ITF")
	}
	paths, err := filepath.Glob(pattern)
	require.NoError(t, err)
	require.Len(t, paths, 1)
	trace, err := itftrace.Load(paths[0])
	require.NoError(t, err)
	require.Len(t, trace.States, 23)
	for i, row := range trace.States[1:] {
		var model formalWitnessWalletObservation
		raw, err := json.Marshal(row.Values)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &model))
		require.EqualValues(t, i+1, model.Edge.uint64(t))
		t.Run(fmt.Sprintf("edge-%d", i+1), func(t *testing.T) {
			in := model.Input
			expectedChain := in.ExpectedChain.uint64(t)
			signedChain := in.SignedChain.uint64(t)
			nonce := uint64(0)
			if !in.NonceRoom {
				nonce = math.MaxUint64
			}
			intent, _ := formalWitnessWalletIntentForChain(t, expectedChain, in.Amount.Value, nonce, in.Until.uint64(t))
			intent.Fee = in.Fee.Value
			name := formalWalletModelDomainName(in.DomainName.uint64(t))
			version := "1"
			if !in.DomainVersion {
				version = "2"
			}
			typeName, secret := "RegisterWitness", byte(0x42)
			if !in.Operation {
				typeName = "RemoveWitness"
			}
			if !in.Signer {
				secret = 0x43
			}
			_, signature := formalWitnessWalletSignatureVersioned(t, intent, signedChain, name, version, typeName, secret)
			tx, err := txverify.BuildWitnessStakeForChain(expectedChain, intent, signature)
			if !model.Authorized && in.Projection {
				require.Error(t, err)
				require.Nil(t, tx)
				if !protocol.ExternalWalletActive(expectedChain) {
					_, tdErr := txverify.WitnessStakeTypedDataForChain(expectedChain, intent)
					require.Error(t, tdErr)
				}
				return
			}
			require.NoError(t, err)
			if !in.Projection {
				tx.GetWitnessStakeTx().Amount = "3200000001"
				tx.GetBase().TxId = tx.GenerateTxID()
				require.Error(t, txverify.Verify(tx, expectedChain))
				return
			}
			td, err := txverify.WitnessStakeTypedDataForChain(expectedChain, intent)
			require.NoError(t, err)
			require.Equal(t, formalWalletExpectedDomainName(expectedChain), td.Domain.Name)
			require.Equal(t, "1", td.Domain.Version)
			require.Equal(t, expectedChain, td.Domain.ChainID)
			require.NoError(t, txverify.Verify(tx, expectedChain))
			                                                       
			otherChain := formalWalletOtherAuthorizedChain(expectedChain)
			require.Error(t, txverify.Verify(tx, otherChain))
			require.Error(t, txverify.Verify(tx, expectedChain+1))
			require.Error(t, txverify.Verify(tx, 99999))
			retagged := proto.Clone(tx).(*pb.AnyTx)
			retagged.GetBase().ChainId = otherChain
			retagged.GetBase().TxId = retagged.GenerateTxID()
			require.Error(t, txverify.Verify(retagged, otherChain))
			_, crossErr := txverify.BuildWitnessStakeForChain(otherChain, intent, signature)
			require.Error(t, crossErr)
			require.Equal(t, intent.Account, tx.GetBase().FromAddress)
			require.Equal(t, intent.Amount, tx.GetWitnessStakeTx().Amount)
			require.Equal(t, intent.Fee, tx.GetBase().Fee)
			require.Equal(t, pb.OrderOp_ADD, tx.GetWitnessStakeTx().Op)
			require.Equal(t, in.Until.uint64(t), tx.GetWitnessStakeTx().ValidUntilHeight)
			require.Equal(t, model.Executable, pb.ValidateTxExecutionGuard(tx, in.Height.uint64(t), "") == nil)
		})
	}
}

func TestFormalLocal20WitnessWalletProjectionGuards(t *testing.T) {
	for _, chainID := range formalWalletAuthorizedChains {
		t.Run(fmt.Sprintf("chain=%d", chainID), func(t *testing.T) {
			otherChain := formalWalletOtherAuthorizedChain(chainID)
			intent, signature := formalWitnessWalletIntentForChain(t, chainID, "3200000000", 0, 60)
			authorized, err := txverify.BuildWitnessStakeForChain(chainID, intent, signature)
			require.NoError(t, err)
			require.NoError(t, txverify.Verify(authorized, chainID))
			mutations := map[string]func(*pb.WitnessStakeTx){
				"sender":            func(x *pb.WitnessStakeTx) { x.Base.FromAddress = "0x1000000000000000000000000000000000000001" },
				"operation":         func(x *pb.WitnessStakeTx) { x.Op = pb.OrderOp_REMOVE },
				"amount":            func(x *pb.WitnessStakeTx) { x.Amount = "6400000000" },
				"noncanonical":      func(x *pb.WitnessStakeTx) { x.Amount = "03200000000" },
				"fee":               func(x *pb.WitnessStakeTx) { x.Base.Fee = "1001" },
				"nonce":             func(x *pb.WitnessStakeTx) { x.Base.Nonce++ },
				"chain":             func(x *pb.WitnessStakeTx) { x.Base.ChainId++ },
				"otherAuthChain":    func(x *pb.WitnessStakeTx) { x.Base.ChainId = otherChain },
				"unauthorizedChain": func(x *pb.WitnessStakeTx) { x.Base.ChainId = 99999 },
				"heightGuard":       func(x *pb.WitnessStakeTx) { x.Base.TargetHeight = 3 },
				"proposerGuard":     func(x *pb.WitnessStakeTx) { x.Base.OnlyProposer = intent.Account },
				"extraSignature":    func(x *pb.WitnessStakeTx) { x.Base.Signature = make([]byte, 64) },
				"extraPubkeys":      func(x *pb.WitnessStakeTx) { x.Base.PublicKeys = &pb.PublicKeys{} },
				"unknownField":      func(x *pb.WitnessStakeTx) { x.ProtoReflect().SetUnknown([]byte{0x78, 1}) },
				"expiry":            func(x *pb.WitnessStakeTx) { x.ValidUntilHeight++ },
				"noExpiry":          func(x *pb.WitnessStakeTx) { x.ValidUntilHeight = 0 },
				"noProof":           func(x *pb.WitnessStakeTx) { x.WalletSignature = nil },
				"badProof":          func(x *pb.WitnessStakeTx) { clear(x.WalletSignature) },
				"parityInstead":     func(x *pb.WitnessStakeTx) { x.WalletSignature[64] -= 27 },
				"highS": func(x *pb.WitnessStakeTx) {
					sig := x.WalletSignature
					highS := new(big.Int).Sub(crypto.S256().Params().N, new(big.Int).SetBytes(sig[32:64]))
					highS.FillBytes(sig[32:64])
					sig[64] = 55 - sig[64]
				},
			}
			for name, mutate := range mutations {
				t.Run(name, func(t *testing.T) {
					altered := proto.Clone(authorized).(*pb.AnyTx)
					mutate(altered.GetWitnessStakeTx())
					                                                             
					                                                               
					altered.GetBase().TxId = altered.GenerateTxID()
					require.Error(t, txverify.Verify(altered, altered.GetBase().ChainId))
				})
			}
		})
	}
}

func TestFormalLocal20WitnessWalletCommittedFundsAndReplay(t *testing.T) {
	for _, chainID := range formalWalletAuthorizedChains {
		for _, test := range []struct {
			name, initial, finalAvailable, locked string
			success                               bool
		}{
			{"success", "6400003000", "3200001000", "3200000000", true},
			{"insufficientAfterFee", "3200000000", "3199999000", "0", false},
		} {
			t.Run(fmt.Sprintf("%s/chain=%d", test.name, chainID), func(t *testing.T) {
				intent, signature := formalWitnessWalletIntentForChain(t, chainID, "3200000000", 0, 60)
				tx, err := txverify.BuildWitnessStakeForChain(chainID, intent, signature)
				require.NoError(t, err)
				require.NoError(t, txverify.Verify(tx, chainID))
				manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("formal-witness-wallet", 0))
				require.NoError(t, err)
				t.Cleanup(manager.Close)
				manager.InitWriteQueue(256, 20*time.Millisecond)
				fixture := newMemStateView()
				fixture.Set(keys.KeyAccount(intent.Account), mustMarshalProto(t, &pb.Account{Address: intent.Account}))
				formalMetadataSeedGenesis(t, fixture, test.initial)
				SetBalance(fixture, intent.Account, assetid.FB, &pb.TokenBalance{Balance: test.initial, WitnessLockedBalance: "0"})
				_, err = manager.SyncStateUpdates(0, writeOpsAsInterfaces(fixture.Diff()))
				require.NoError(t, err)
				registry := NewHandlerRegistry()
				require.NoError(t, RegisterDefaultHandlers(registry))
				executor := NewExecutor(manager, registry, nil)
				executor.SetNetworkChainID(chainID)
				executor.SetWitnessService(witness.NewService(witness.DefaultConfig()))
				parent := "witness-wallet-genesis"
				commit := func(height uint64, tx *pb.AnyTx) (*Receipt, error) {
					blockID := fmt.Sprintf("formal-witness-wallet-%d-%d", chainID, height)
					block := &pb.Block{
						BlockHash: blockID,
						Header:    &pb.BlockHeader{PrevBlockHash: parent, Height: height, Timestamp: int64(height), StateRoot: manager.GetStateFingerprint()},
						Body:      []*pb.AnyTx{proto.Clone(tx).(*pb.AnyTx)},
					}
					if err := executor.CommitFinalizedBlock(block); err != nil {
						return nil, err
					}
					parent = blockID
					return executor.TakeCommittedReceipts(blockID)[tx.GetTxId()], nil
				}
				rc, err := commit(1, tx)
				require.NoError(t, err)
				require.NotNil(t, rc)
				require.Equal(t, "1000", rc.Fee)
				wantNonce, wantFee, wantStatus := uint64(1), "1000", "FAILED"
				if test.success {
					wantStatus = "SUCCEED"
					replay, err := commit(2, tx)
					require.NoError(t, err)
					require.NotNil(t, replay)
					require.Equal(t, "0", replay.Fee)
					require.Contains(t, replay.Error, "invalid nonce")
					again, proof := formalWitnessWalletIntentForChain(t, chainID, "3200000000", 1, 60)
					second, err := txverify.BuildWitnessStakeForChain(chainID, again, proof)
					require.NoError(t, err)
					require.NoError(t, txverify.Verify(second, chainID))
					duplicate, err := commit(3, second)
					require.NoError(t, err)
					require.NotNil(t, duplicate)
					require.Equal(t, "FAILED", duplicate.Status)
					require.Equal(t, "1000", duplicate.Fee)
					expired, expiredProof := formalWitnessWalletIntentForChain(t, chainID, "3200000000", 2, 3)
					expiredTx, err := txverify.BuildWitnessStakeForChain(chainID, expired, expiredProof)
					require.NoError(t, err)
					require.NoError(t, txverify.Verify(expiredTx, chainID))
					_, err = commit(4, expiredTx)
					require.Error(t, err, "a proposer cannot include an expired signed transaction")
					wantNonce, wantFee = 2, "2000"
				}
				require.Equal(t, wantStatus, rc.Status, rc.Error)
				balanceRaw, err := manager.Get(keys.KeyBalance(intent.Account, assetid.FB))
				require.NoError(t, err)
				balance := &pb.TokenBalanceRecord{}
				require.NoError(t, proto.Unmarshal(balanceRaw, balance))
				require.Equal(t, test.finalAvailable, balance.GetBalance().GetBalance())
				require.Equal(t, test.locked, balance.GetBalance().GetWitnessLockedBalance())
				feeRaw, err := manager.Get(keys.KeyBalance(RuntimeFeePoolAccount, assetid.FB))
				require.NoError(t, err)
				fees := &pb.TokenBalanceRecord{}
				require.NoError(t, proto.Unmarshal(feeRaw, fees))
				require.Equal(t, wantFee, fees.GetBalance().GetBalance())
				accountRaw, err := manager.Get(keys.KeyAccount(intent.Account))
				require.NoError(t, err)
				account := &pb.Account{}
				require.NoError(t, proto.Unmarshal(accountRaw, account))
				require.Equal(t, wantNonce, account.Nonce)
				infoRaw, err := manager.Get(keys.KeyWitnessInfo(intent.Account))
				if test.success {
					require.NoError(t, err)
					info := &pb.WitnessInfo{}
					require.NoError(t, proto.Unmarshal(infoRaw, info))
					require.Equal(t, test.locked, info.StakeAmount)
					require.Equal(t, pb.WitnessStatus_WITNESS_ACTIVE, info.Status)
				} else {
					require.Empty(t, infoRaw, "failed lock must not create witness state")
				}
				require.NoError(t, manager.ForceFlush())
				persisted, err := manager.GetTxReceipt(tx.GetTxId())
				require.NoError(t, err)
				require.Equal(t, wantStatus, persisted.Status)
				require.EqualValues(t, 1, persisted.BlockHeight)
				require.Equal(t, "1000", persisted.Fee)
			})
		}
	}
}
