package vm

import (
	"dex/assetid"
	"dex/db"
	"dex/formal/itftrace"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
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

const formalWalletActionChain = protocol.Local20ChainID

var formalWalletAuthorizedChains = []uint64{protocol.Local20ChainID, protocol.ProductionChainID}

                                                                                       
const formalWalletTransferContract = "0x1111111111111111111111111111111111111111"
const formalWalletTransferAsset = "0x0000000000000000000000011111111111111111111111111111111111111111"

type formalWalletActionInt struct {
	Value string `json:"#bigint"`
}

func (i formalWalletActionInt) uint64(t *testing.T) uint64 {
	t.Helper()
	if i.Value == "-1" {
		return math.MaxUint64
	}
	v, err := strconv.ParseUint(i.Value, 10, 64)
	require.NoError(t, err)
	return v
}

type formalWalletActionObservation struct {
	Edge  formalWalletActionInt
	Input struct {
		Kind, ExpectedChain, SignedChain, DomainName, Fee, Nonce, Height, Until, CaseID, Round, TransferMismatch, Choice, Evidence formalWalletActionInt
		DomainVersion, Signer, CanonicalProof, Projection, MixedProof, EvidenceMismatch                                            bool
	}
	Authorized, InExecutionWindow bool
}

func formalWalletExpectedDomainName(chainID uint64) string {
	switch chainID {
	case protocol.Local20ChainID:
		return "FrostBit Local20"
	case protocol.ProductionChainID:
		return "FrostBit"
	default:
		return "Other deployment"
	}
}

func formalWalletModelDomainName(code uint64) string {
	switch code {
	case 1:
		return "FrostBit Local20"
	case 2:
		return "FrostBit"
	default:
		return "Other deployment"
	}
}

func formalWalletOtherAuthorizedChain(chainID uint64) uint64 {
	if chainID == protocol.Local20ChainID {
		return protocol.ProductionChainID
	}
	return protocol.Local20ChainID
}

func formalWalletActionAddress(t testing.TB, secret byte) string {
	t.Helper()
	key, err := crypto.ToECDSA(append(make([]byte, 31), secret))
	require.NoError(t, err)
	return strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
}

func formalWalletActionIntent(t testing.TB, action string, fields map[string]string, nonce, until uint64) txverify.Local20WalletActionIntent {
	t.Helper()
	return txverify.Local20WalletActionIntent{
		Account: formalWalletActionAddress(t, 0x42), Action: action, Fields: fields,
		Nonce: strconv.FormatUint(nonce, 10), ValidUntilHeight: strconv.FormatUint(until, 10),
	}
}

                                                                            
                                                        
func formalWalletActionDigestVersioned(t testing.TB, intent txverify.Local20WalletActionIntent, chain uint64, name, version, fee string) common.Hash {
	t.Helper()
	hash := func(text string) []byte { return crypto.Keccak256([]byte(text)) }
	word := func(v uint64) []byte { return binary.BigEndian.AppendUint64(make([]byte, 24), v) }
	numeric := func(text string) []byte {
		v, err := strconv.ParseUint(text, 10, 64)
		require.NoError(t, err)
		return word(v)
	}
	fb := func(raw string) []byte {
		padded := strings.Repeat("0", max(0, 9-len(raw))) + raw
		point := len(padded) - 8
		return hash(padded[:point] + "." + padded[point:])
	}
	f := intent.Fields
	var primary, fieldTypes string
	var values [][]byte
	switch intent.Action {
	case "transfer":
		primary, fieldTypes = "TransferAsset", ",string to,string asset,string amount"
		values = [][]byte{hash(f["to"]), hash(f["asset"]), hash(f["amount"])}
	case "issue_token":
		primary, fieldTypes = "IssueTokenV2", ",string totalSupply,string canMint,string canFreeze,string canBurn,string metadataVersion,string name,string symbol,string decimals,string description,string iconURI,string iconSHA256"
		values = [][]byte{hash(f["totalSupply"]), hash(f["canMint"]), hash(f["canFreeze"]), hash(f["canBurn"]), hash(f["metadataVersion"]), hash(f["name"]), hash(f["symbol"]), hash(f["decimals"]), hash(f["description"]), hash(f["iconURI"]), hash(f["iconSHA256"])}
	case "mint_token":
		primary, fieldTypes = "MintToken", ",string tokenAddr,string amount,string to"
		values = [][]byte{hash(f["tokenAddr"]), hash(f["amount"]), hash(f["to"])}
	case "witness_stake":
		primary, fieldTypes = "WitnessStake", ",string op,string amountFB"
		values = [][]byte{hash(f["op"]), fb(f["amount"])}
	case "witness_challenge":
		primary, fieldTypes = "ChallengeDeposit", ",string requestId,string stakeAmountFB,string reason,string evidence"
		values = [][]byte{hash(f["requestId"]), fb(f["stakeAmount"]), hash(f["reason"]), hash(f["evidence"])}
	case "witness_vote":
		primary = "WitnessVote"
		fieldTypes = ",string requestId,string round,string vote,string reason,string rechargeBlockHeight,string rechargeBlockHash,string referenceBlockHeight,string referenceBlockHash"
		values = [][]byte{
			hash(f["requestId"]), hash(f["round"]), hash(f["vote"]), hash(f["reason"]),
			hash(f["rechargeBlockHeight"]), hash(f["rechargeBlockHash"]),
			hash(f["referenceBlockHeight"]), hash(f["referenceBlockHash"]),
		}
	case "arbitration_vote":
		primary, fieldTypes = "ArbitrationVote", ",string challengeId,string requestId,string ballotRound,string vote,string reason"
		values = [][]byte{hash(f["challengeId"]), hash(f["requestId"]), hash(f["ballotRound"]), hash(f["vote"]), hash(f["reason"])}
	case "frost_withdraw":
		primary, fieldTypes = "WithdrawAsset", ",string asset,string toAddress,string amount,string btcProtocolVersion,string btcMaxTotalFee,string btcMaxParts"
		values = [][]byte{hash(f["asset"]), hash(f["toAddress"]), hash(f["amount"]), hash(f["btcProtocolVersion"]), hash(f["btcMaxTotalFee"]), hash(f["btcMaxParts"])}
	case "recharge_request":
		primary = "ReportDeposit"
		fieldTypes = ",string chain,string nativeTxHash,string nativeVout,string nativeScript,string receiverAddress,string amount" +
			",string rechargeFeeFB,string nativeContract,string memo,string vaultId,string depositEventIndex,string depositProtocol"
		values = [][]byte{
			hash(f["chain"]), hash(f["nativeTxHash"]), hash(f["nativeVout"]), hash(f["nativeScript"]),
			hash(f["receiverAddress"]), hash(f["amount"]), fb(f["rechargeFee"]), hash(f["nativeContract"]),
			hash(f["memo"]), hash(f["vaultId"]), hash(f["depositEventIndex"]), hash(f["depositProtocol"]),
		}
	default:
		t.Fatalf("no independent typed action fixture for %q", intent.Action)
	}
	typeString := primary + "(address account,string feeFB,uint64 nonce,uint64 validUntilHeight" + fieldTypes + ")"
	base := [][]byte{
		hash(typeString), common.LeftPadBytes(common.HexToAddress(intent.Account).Bytes(), 32),
		hash(fee), numeric(intent.Nonce), numeric(intent.ValidUntilHeight),
	}
	domain := crypto.Keccak256(hash("EIP712Domain(string name,string version,uint256 chainId)"), hash(name), hash(version), word(chain))
	return crypto.Keccak256Hash([]byte{0x19, 0x01}, domain, crypto.Keccak256(append(base, values...)...))
}

func formalWalletActionDigest(t testing.TB, intent txverify.Local20WalletActionIntent, chain uint64, name, fee string) common.Hash {
	return formalWalletActionDigestVersioned(t, intent, chain, name, "1", fee)
}

func formalWalletActionSign(t testing.TB, digest common.Hash, secret byte, highS bool) []byte {
	t.Helper()
	key, err := crypto.ToECDSA(append(make([]byte, 31), secret))
	require.NoError(t, err)
	proof, err := crypto.Sign(digest[:], key)
	require.NoError(t, err)
	if highS {
		s := new(big.Int).SetBytes(proof[32:64])
		new(big.Int).Sub(crypto.S256().Params().N, s).FillBytes(proof[32:64])
		proof[64] ^= 1
	}
	proof[64] += 27
	return proof
}

func formalWalletActionSignedForChain(t testing.TB, chainID uint64, intent txverify.Local20WalletActionIntent) *pb.AnyTx {
	t.Helper()
	digest := formalWalletActionDigest(t, intent, chainID, formalWalletExpectedDomainName(chainID), "0.00001000")
	productionDigest, err := txverify.WalletActionDigestForChain(chainID, intent)
	require.NoError(t, err)
	require.Equal(t, digest, productionDigest, "typed authorization ABI differs for chain %d", chainID)
	tx, err := txverify.BuildWalletActionForChain(chainID, intent, formalWalletActionSign(t, digest, 0x42, false))
	require.NoError(t, err)
	require.NoError(t, txverify.Verify(tx, chainID))
	return tx
}

func formalWalletActionSigned(t testing.TB, intent txverify.Local20WalletActionIntent) *pb.AnyTx {
	return formalWalletActionSignedForChain(t, formalWalletActionChain, intent)
}

func formalWalletActionFields(kind, caseID, round uint64) (string, map[string]string) {
	request := fmt.Sprintf("local20-case-%d", caseID)
	switch kind {
	case 1:
		return "witness_vote", map[string]string{
			"requestId": request, "round": strconv.FormatUint(round, 10),
			"vote": "FAIL", "reason": "verified receipt",
			"rechargeBlockHeight": "0", "rechargeBlockHash": "",
			"referenceBlockHeight": "0", "referenceBlockHash": "",
		}
	case 2:
		return "arbitration_vote", map[string]string{
			"challengeId": "local20-arbitration", "requestId": request, "ballotRound": strconv.FormatUint(round, 10),
			"vote": "PASS", "reason": "verified receipt",
		}
	case 4:
		return "transfer", map[string]string{
			"to":    "0x1111111111111111111111111111111111111111",
			"asset": formalWalletTransferAsset, "amount": "9007199254740993",
		}
	default:
		return "issue_token", map[string]string{
			"totalSupply": "424242", "canMint": "true", "canFreeze": "false", "canBurn": "true",
			"metadataVersion": "1", "name": "Formal token", "symbol": "FORMAL", "decimals": "8",
			"description": "Formal wallet issuance", "iconURI": "https://example.invalid/formal.png", "iconSHA256": "0x" + strings.Repeat("73", 32),
		}
	}
}

                                                                           
                                                                            
                                                                                      
func formalWalletActionBallotFields(kind, caseID, round uint64, vote string, evidence uint64) (string, map[string]string) {
	action, fields := formalWalletActionFields(kind, caseID, round)
	if kind == 1 || kind == 2 {
		fields["vote"] = vote
	}
	if kind == 1 {
		switch evidence {
		case 0:
			fields["rechargeBlockHeight"], fields["rechargeBlockHash"] = "0", ""
			fields["referenceBlockHeight"], fields["referenceBlockHash"] = "0", ""
		case 1:
			fields["rechargeBlockHeight"], fields["rechargeBlockHash"] = "100", strings.Repeat("ab", 32)
			fields["referenceBlockHeight"], fields["referenceBlockHash"] = "101", strings.Repeat("cd", 32)
		case 2:
			fields["rechargeBlockHeight"], fields["rechargeBlockHash"] = "100", strings.Repeat("ab", 32)
			fields["referenceBlockHeight"], fields["referenceBlockHash"] = "100", strings.Repeat("cd", 32)
		case 3:
			fields["rechargeBlockHeight"], fields["rechargeBlockHash"] = "100", "0x"+strings.Repeat("ab", 32)
			fields["referenceBlockHeight"], fields["referenceBlockHash"] = "101", strings.Repeat("cd", 32)
		}
	}
	return action, fields
}

func formalWalletWitnessVoteRawTxForChain(t *testing.T, chainID uint64, intent txverify.Local20WalletActionIntent, sig []byte) *pb.AnyTx {
	t.Helper()
	f := intent.Fields
	round, err := strconv.ParseUint(f["round"], 10, 32)
	require.NoError(t, err)
	rh, err := strconv.ParseUint(f["rechargeBlockHeight"], 10, 64)
	require.NoError(t, err)
	refh, err := strconv.ParseUint(f["referenceBlockHeight"], 10, 64)
	require.NoError(t, err)
	nonce, err := strconv.ParseUint(intent.Nonce, 10, 64)
	require.NoError(t, err)
	until, err := strconv.ParseUint(intent.ValidUntilHeight, 10, 64)
	require.NoError(t, err)
	voteType := pb.WitnessVoteType(pb.WitnessVoteType_value["VOTE_"+f["vote"]])
	tx := &pb.AnyTx{Content: &pb.AnyTx_WitnessVoteTx{WitnessVoteTx: &pb.WitnessVoteTx{
		Base: &pb.BaseMessage{
			FromAddress: intent.Account, Fee: "1000", ChainId: chainID,
			Nonce: nonce, WalletValidUntilHeight: until, Signature: sig,
		},
		Vote: &pb.WitnessVote{
			RequestId: f["requestId"], WitnessAddress: intent.Account, VoteType: voteType,
			Round: uint32(round), Reason: f["reason"],
			RechargeBlockHeight: rh, RechargeBlockHash: f["rechargeBlockHash"],
			ReferenceBlockHeight: refh, ReferenceBlockHash: f["referenceBlockHash"],
		},
	}}}
	tx.GetBase().TxId = tx.GenerateTxID()
	return tx
}

func formalWalletWitnessVoteRawTx(t *testing.T, intent txverify.Local20WalletActionIntent, sig []byte) *pb.AnyTx {
	return formalWalletWitnessVoteRawTxForChain(t, formalWalletActionChain, intent, sig)
}

var formalWalletActionChoices = []string{"PASS", "FAIL", "ABSTAIN"}

func TestFormalLocal20WalletActionITF(t *testing.T) {
	pattern := os.Getenv("DEX_FORMAL_ITF_LOCAL20_WALLET_ACTIONS")
	if pattern == "" {
		t.Skip("formal/formal_local20_wallet_actions.ps1 supplies the model ITF")
	}
	paths, err := filepath.Glob(pattern)
	require.NoError(t, err)
	require.Len(t, paths, 1)
	trace, err := itftrace.Load(paths[0])
	require.NoError(t, err)
	require.Len(t, trace.States, 50)
	for index, row := range trace.States[1:] {
		var model formalWalletActionObservation
		raw, err := json.Marshal(row.Values)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &model))
		require.EqualValues(t, index+1, model.Edge.uint64(t))
		t.Run(fmt.Sprintf("edge-%d", index+1), func(t *testing.T) {
			in := model.Input
			expectedChain := in.ExpectedChain.uint64(t)
			signedChain := in.SignedChain.uint64(t)
			kind := in.Kind.uint64(t)
			choice := formalWalletActionChoices[in.Choice.uint64(t)]
			evidence := in.Evidence.uint64(t)
			action, fields := formalWalletActionBallotFields(kind, in.CaseID.uint64(t), in.Round.uint64(t), choice, evidence)
			nonce, until := in.Nonce.uint64(t), in.Until.uint64(t)
			intent := formalWalletActionIntent(t, action, fields, nonce, until)
			if kind == 3 {
				ordinary := formalWalletActionSignedForChain(t, expectedChain, formalWalletActionIntent(t, action, fields, nonce, until))
				candidate := &pb.AnyTx{Content: &pb.AnyTx_MinerInfoTx{MinerInfoTx: &pb.MinerInfoTx{
					Base: ordinary.GetBase(), Endpoint: "127.0.0.1:9999",
				}}}
				candidate.GetBase().TxId = candidate.GenerateTxID()
				require.False(t, model.Authorized)
				require.Error(t, txverify.Verify(candidate, expectedChain))
				return
			}
			domain := formalWalletModelDomainName(in.DomainName.uint64(t))
			version := "1"
			if !in.DomainVersion {
				version = "2"
			}
			secret, fee := byte(0x42), "0.00001000"
			if !in.Signer {
				secret = 0x43
			}
			if in.Fee.uint64(t) != 1000 {
				fee = "0.00001001"
			}
			digest := formalWalletActionDigestVersioned(t, intent, signedChain, domain, version, fee)
			signed := formalWalletActionSign(t, digest, secret, !in.CanonicalProof)
			prodDigest, digestErr := txverify.WalletActionDigestForChain(expectedChain, intent)
			tx, err := txverify.BuildWalletActionForChain(expectedChain, intent, signed)
			if !protocol.ExternalWalletActive(expectedChain) {
				require.Error(t, digestErr)
				require.Error(t, err)
				require.False(t, model.Authorized)
				return
			}
			if kind == 1 && digestErr != nil {
				                                                                                       
				require.Error(t, err)
				require.False(t, model.Authorized)
				if nonce == 0 && until > 0 {
					rawTx := formalWalletWitnessVoteRawTxForChain(t, expectedChain, intent, signed)
					require.Error(t, txverify.Verify(rawTx, expectedChain))
				}
				return
			}
			if in.EvidenceMismatch {
				require.NoError(t, digestErr)
				require.NoError(t, err)
				tx.GetWitnessVoteTx().Vote.ReferenceBlockHeight++
				tx.GetBase().TxId = tx.GenerateTxID()
				err = txverify.Verify(tx, expectedChain)
			}
			mismatch := in.TransferMismatch.uint64(t)
			if kind == 4 && err == nil {
				transfer := tx.GetTransaction()
				require.NotNil(t, transfer)
				require.Equal(t, fields["to"], transfer.To)
				require.Equal(t, fields["asset"], transfer.TokenAddress)
				require.Equal(t, fields["amount"], transfer.Amount)
				if mismatch > 0 || in.MixedProof {
					switch mismatch {
					case 1:
						transfer.To = formalWalletActionAddress(t, 0x43)
					case 2:
						transfer.TokenAddress = assetid.FB
					case 3:
						transfer.Amount = "9007199254740992"
					default:
						transfer.EvmRawTx = []byte{1}
					}
					tx.GetBase().TxId = tx.GenerateTxID()
					err = txverify.Verify(tx, expectedChain)
				}
			} else if (!in.Projection || in.MixedProof) && err == nil {
				if !in.Projection {
					tx.GetBase().OnlyProposer = "unsigned-proposer-guard"
				} else {
					tx.GetBase().PublicKeys = &pb.PublicKeys{Keys: map[int32][]byte{1: {1}}}
				}
				tx.GetBase().TxId = tx.GenerateTxID()
				err = txverify.Verify(tx, expectedChain)
			}
			if !model.Authorized {
				require.Error(t, err)
				return
			}
			require.NoError(t, digestErr)
			require.Equal(t, digest, prodDigest)
			require.NoError(t, err)
			require.NoError(t, txverify.Verify(tx, expectedChain))
			                                                                            
			otherChain := formalWalletOtherAuthorizedChain(expectedChain)
			require.Error(t, txverify.Verify(tx, otherChain))
			require.Error(t, txverify.Verify(tx, expectedChain+1))
			require.Error(t, txverify.Verify(tx, 99999))
			retagged := proto.Clone(tx).(*pb.AnyTx)
			retagged.GetBase().ChainId = otherChain
			retagged.GetBase().TxId = retagged.GenerateTxID()
			require.Error(t, txverify.Verify(retagged, otherChain), "signature from chain %d replayed on chain %d", expectedChain, otherChain)
			_, crossBuildErr := txverify.BuildWalletActionForChain(otherChain, intent, signed)
			require.Error(t, crossBuildErr)
			_, unauthDigestErr := txverify.WalletActionDigestForChain(99999, intent)
			require.Error(t, unauthDigestErr)
			require.Equal(t, kind == 0 || kind == 4, pb.TxRequiresAccountNonce(tx))
			require.Equal(t, until, pb.TxLastValidHeight(tx))
			require.Equal(t, model.InExecutionWindow, pb.ValidateTxExecutionGuard(tx, in.Height.uint64(t), "") == nil)
		})
	}
}

func TestFormalLocal20WalletActionProjectionGuards(t *testing.T) {
	for _, chainID := range formalWalletAuthorizedChains {
		t.Run(fmt.Sprintf("chain=%d", chainID), func(t *testing.T) {
			otherChain := formalWalletOtherAuthorizedChain(chainID)
			withdraw := formalWalletActionIntent(t, "frost_withdraw", map[string]string{
				"asset": assetid.BTC, "toAddress": "bc1qtest-destination", "amount": "1000000",
				"btcProtocolVersion": "3", "btcMaxTotalFee": "10000", "btcMaxParts": "3",
			}, 0, 100)
			tx := formalWalletActionSignedForChain(t, chainID, withdraw)
			for name, mutate := range map[string]func(*pb.AnyTx){
				"withdraw-destination":  func(x *pb.AnyTx) { x.GetFrostWithdrawRequestTx().To = "different-destination" },
				"withdraw-fee-budget":   func(x *pb.AnyTx) { x.GetFrostWithdrawRequestTx().BtcMaxTotalFee = "10001" },
				"withdraw-parts-budget": func(x *pb.AnyTx) { x.GetFrostWithdrawRequestTx().BtcMaxParts = 4 },
				"unknown-field":         func(x *pb.AnyTx) { x.GetFrostWithdrawRequestTx().ProtoReflect().SetUnknown([]byte{0xa0, 0x06, 0x01}) },
				"chain-id":              func(x *pb.AnyTx) { x.GetBase().ChainId++ },
				"other-auth-chain":      func(x *pb.AnyTx) { x.GetBase().ChainId = otherChain },
				"unauthorized-chain":    func(x *pb.AnyTx) { x.GetBase().ChainId = 99999 },
				"uppercased-address":    func(x *pb.AnyTx) { x.GetBase().FromAddress = "0x" + strings.ToUpper(x.GetBase().FromAddress[2:]) },
				"missing-mode":          func(x *pb.AnyTx) { x.GetBase().WalletValidUntilHeight = 0 },
				"modified-expiry":       func(x *pb.AnyTx) { x.GetBase().WalletValidUntilHeight++ },
			} {
				t.Run(name, func(t *testing.T) {
					candidate := proto.Clone(tx).(*pb.AnyTx)
					mutate(candidate)
					candidate.GetBase().TxId = candidate.GenerateTxID()
					require.Error(t, txverify.Verify(candidate, candidate.GetBase().ChainId))
				})
			}
			action, fields := formalWalletActionFields(2, 1, 2)
			vote := formalWalletActionSignedForChain(t, chainID, formalWalletActionIntent(t, action, fields, 0, 100))
			for name, mutate := range map[string]func(*pb.ArbitrationVoteTx){
				"inner-owner": func(x *pb.ArbitrationVoteTx) { x.Vote.WitnessAddress = "0x1111111111111111111111111111111111111111" },
				"outer-round": func(x *pb.ArbitrationVoteTx) { x.BallotRound++ },
				"inner-round": func(x *pb.ArbitrationVoteTx) { x.Vote.BallotRound++ },
				"vote-choice": func(x *pb.ArbitrationVoteTx) { x.Vote.VoteType = pb.WitnessVoteType_VOTE_FAIL },
				"wrong-case":  func(x *pb.ArbitrationVoteTx) { x.Vote.RequestId = "another-recharge" },
			} {
				t.Run(name, func(t *testing.T) {
					candidate := proto.Clone(vote).(*pb.AnyTx)
					mutate(candidate.GetArbitrationVoteTx())
					candidate.GetBase().TxId = candidate.GenerateTxID()
					require.Error(t, txverify.Verify(candidate, chainID))
				})
			}
			wAction, wFields := formalWalletActionBallotFields(1, 1, 2, "PASS", 1)
			witnessVote := formalWalletActionSignedForChain(t, chainID, formalWalletActionIntent(t, wAction, wFields, 0, 100))
			for name, mutate := range map[string]func(*pb.WitnessVoteTx){
				"witness-recharge-height":  func(x *pb.WitnessVoteTx) { x.Vote.RechargeBlockHeight = 99 },
				"witness-recharge-hash":    func(x *pb.WitnessVoteTx) { x.Vote.RechargeBlockHash = strings.Repeat("aa", 32) },
				"witness-reference-height": func(x *pb.WitnessVoteTx) { x.Vote.ReferenceBlockHeight = 102 },
				"witness-reference-hash":   func(x *pb.WitnessVoteTx) { x.Vote.ReferenceBlockHash = strings.Repeat("cc", 32) },
				"witness-choice-to-fail":   func(x *pb.WitnessVoteTx) { x.Vote.VoteType = pb.WitnessVoteType_VOTE_FAIL },
				"witness-inner-owner":      func(x *pb.WitnessVoteTx) { x.Vote.WitnessAddress = "0x1111111111111111111111111111111111111111" },
			} {
				t.Run(name, func(t *testing.T) {
					candidate := proto.Clone(witnessVote).(*pb.AnyTx)
					mutate(candidate.GetWitnessVoteTx())
					candidate.GetBase().TxId = candidate.GenerateTxID()
					require.Error(t, txverify.Verify(candidate, chainID))
				})
			}
		})
	}
}

func TestFormalLocal20WalletActionProofModesStayExclusive(t *testing.T) {
	for _, chainID := range formalWalletAuthorizedChains {
		t.Run(fmt.Sprintf("chain=%d", chainID), func(t *testing.T) {
			t.Run("specialized-witness", func(t *testing.T) {
				initial, proof := formalWitnessWalletIntentForChain(t, chainID, "3200000000", 0, 60)
				specialized, err := txverify.BuildWitnessStakeForChain(chainID, initial, proof)
				require.NoError(t, err)
				require.NoError(t, txverify.Verify(specialized, chainID))
				generic := formalWalletActionSignedForChain(t, chainID, formalWalletActionIntent(t, "witness_stake",
					map[string]string{"op": "ADD", "amount": initial.Amount}, 0, 60))
				require.NotEqual(t, specialized.GetTxId(), generic.GetTxId())
				generic.GetWitnessStakeTx().WalletSignature = specialized.GetWitnessStakeTx().WalletSignature
				generic.GetWitnessStakeTx().ValidUntilHeight = specialized.GetWitnessStakeTx().ValidUntilHeight
				generic.GetBase().TxId = generic.GenerateTxID()
				require.Error(t, txverify.Verify(generic, chainID))
			})
			t.Run("raw-evm", func(t *testing.T) {
				raw, _, _ := signFormalEVMEnvelope(t, formalEVMGoodEnvelopeForChain(chainID))
				tx, err := txverify.ProjectLocal20EVMTransfer(raw, chainID)
				require.NoError(t, err)
				require.NoError(t, txverify.Verify(tx, chainID))
				tx.GetBase().WalletValidUntilHeight = 60
				require.Error(t, txverify.Verify(tx, chainID))
			})
		})
	}
}

func formalWalletActionExecutorForChain(t *testing.T, chainID uint64, fixture StateView) (*db.Manager, func(uint64, *pb.AnyTx) (*Receipt, error)) {
	t.Helper()
	manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("formal-wallet-actions", 0))
	require.NoError(t, err)
	t.Cleanup(manager.Close)
	manager.InitWriteQueue(256, 20*time.Millisecond)
	_, err = manager.SyncStateUpdates(0, writeOpsAsInterfaces(fixture.Diff()))
	require.NoError(t, err)
	registry := NewHandlerRegistry()
	require.NoError(t, RegisterDefaultHandlers(registry))
	executor := NewExecutor(manager, registry, nil)
	executor.SetNetworkChainID(chainID)
	executor.SetWitnessService(witness.NewService(witness.DefaultConfig()))
	parent := "formal-actions-genesis"
	return manager, func(height uint64, tx *pb.AnyTx) (*Receipt, error) {
		blockID := fmt.Sprintf("formal-actions-%d-%d", chainID, height)
		block := &pb.Block{
			BlockHash: blockID,
			Header: &pb.BlockHeader{
				PrevBlockHash: parent, Height: height, Timestamp: int64(height),
				StateRoot: manager.GetStateFingerprint(),
			},
			Body: []*pb.AnyTx{proto.Clone(tx).(*pb.AnyTx)},
		}
		if err := executor.CommitFinalizedBlock(block); err != nil {
			return nil, err
		}
		parent = blockID
		return executor.TakeCommittedReceipts(blockID)[tx.GetTxId()], nil
	}
}

func formalWalletActionGet(t *testing.T, manager *db.Manager, key string, target proto.Message) {
	t.Helper()
	raw, err := manager.Get(key)
	require.NoError(t, err)
	require.NotEmpty(t, raw, "missing committed key %q", key)
	require.NoError(t, proto.Unmarshal(raw, target))
}

func TestFormalLocal20WalletActionTransferAmount(t *testing.T) {
	maximum := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	for _, chainID := range formalWalletAuthorizedChains {
		t.Run(fmt.Sprintf("chain=%d", chainID), func(t *testing.T) {
			for _, amount := range []string{"1", maximum.String()} {
				fields := map[string]string{"asset": assetid.FB, "to": formalWalletActionAddress(t, 0x43), "amount": amount}
				tx := formalWalletActionSignedForChain(t, chainID, formalWalletActionIntent(t, "transfer", fields, 0, 60))
				require.Equal(t, amount, tx.GetTransaction().Amount)
			}
			for _, amount := range []string{"", "0", "-1", "+1", "01", "1.0", "1e8", new(big.Int).Add(maximum, big.NewInt(1)).String()} {
				fields := map[string]string{"asset": assetid.FB, "to": formalWalletActionAddress(t, 0x43), "amount": amount}
				intent := formalWalletActionIntent(t, "transfer", fields, 0, 60)
				proof := formalWalletActionSign(t, formalWalletActionDigest(t, intent, chainID, formalWalletExpectedDomainName(chainID), "0.00001000"), 0x42, false)
				_, err := txverify.BuildWalletActionForChain(chainID, intent, proof)
				require.Error(t, err, "invalid raw amount %q", amount)
			}
		})
	}
}

func TestFormalLocal20WalletActionCommittedTransfer(t *testing.T) {
	for _, chainID := range formalWalletAuthorizedChains {
		t.Run(fmt.Sprintf("chain=%d", chainID), func(t *testing.T) {
			action, fields := formalWalletActionFields(4, 0, 0)
			intent := formalWalletActionIntent(t, action, fields, 0, 60)
			owner, recipient, asset := intent.Account, fields["to"], fields["asset"]
			bridged := formalWalletActionSignedForChain(t, chainID, intent)
			fixture := newMemStateView()
			formalMetadataSeedGenesis(t, fixture, "2000000000")
			fixture.Set(keys.KeyAccount(owner), mustMarshalProto(t, &pb.Account{Address: owner}))
			fixture.Set(keys.KeyToken(asset), mustMarshalProto(t, &pb.Token{
				Address: asset, Type: pb.TokenType_TOKEN_BRIDGED, TotalSupply: "9007199254740994",
				NativeChain: "eth", NativeContract: formalWalletTransferContract,
			}))
			SetBalance(fixture, owner, assetid.FB, &pb.TokenBalance{Balance: "2000000000"})
			SetBalance(fixture, owner, asset, &pb.TokenBalance{Balance: "9007199254740994"})
			manager, commit := formalWalletActionExecutorForChain(t, chainID, fixture)
			first, err := commit(1, bridged)
			require.NoError(t, err)
			require.NotNil(t, first)
			require.Equal(t, "SUCCEED", first.Status, first.Error)
			require.Equal(t, "1000", first.Fee)
			replay, err := commit(2, bridged)
			require.NoError(t, err)
			require.NotNil(t, replay)
			require.Equal(t, "FAILED", replay.Status)
			require.Equal(t, "0", replay.Fee)

			fb := map[string]string{"to": recipient, "asset": assetid.FB, "amount": "1234"}
			second, err := commit(3, formalWalletActionSignedForChain(t, chainID, formalWalletActionIntent(t, action, fb, 1, 60)))
			require.NoError(t, err)
			require.NotNil(t, second)
			require.Equal(t, "SUCCEED", second.Status, second.Error)
			expired := formalWalletActionSignedForChain(t, chainID, formalWalletActionIntent(t, action, fb, 2, 3))
			before := manager.GetStateFingerprint()
			_, err = commit(4, expired)
			require.ErrorContains(t, err, "execution guard")
			require.Equal(t, before, manager.GetStateFingerprint())

			checkBalance := func(address, id, want string) {
				t.Helper()
				balance := &pb.TokenBalanceRecord{}
				formalWalletActionGet(t, manager, keys.KeyBalance(address, id), balance)
				require.Equal(t, want, balance.GetBalance().GetBalance(), "%s %s", address, id)
			}
			checkBalance(owner, asset, "1")
			checkBalance(recipient, asset, fields["amount"])
			                                                                     
			                                                                            
			checkBalance(owner, assetid.FB, "1998996766")
			checkBalance(recipient, assetid.FB, "1001034")
			if protocol.V11Active(chainID, 3) {
				                                                                                                                                    
				if raw, getErr := manager.Get(keys.KeyBalance(rent.RecycleFundAccount, assetid.FB)); getErr == nil && len(raw) > 0 {
					bal := &pb.TokenBalanceRecord{}
					require.NoError(t, proto.Unmarshal(raw, bal))
					require.Equal(t, "0", bal.GetBalance().GetBalance())
				}
				fbToken := &pb.Token{}
				formalWalletActionGet(t, manager, keys.KeyToken(assetid.FB), fbToken)
				require.Equal(t, "1999999800", fbToken.TotalSupply)
			} else {
				checkBalance(rent.RecycleFundAccount, assetid.FB, "200")
			}
			checkBalance(RuntimeFeePoolAccount, assetid.FB, "2000")
			account := &pb.Account{}
			formalWalletActionGet(t, manager, keys.KeyAccount(owner), account)
			require.EqualValues(t, 2, account.Nonce)
			token := &pb.Token{}
			formalWalletActionGet(t, manager, keys.KeyToken(asset), token)
			require.Equal(t, "9007199254740994", token.TotalSupply)
		})
	}
}

func TestFormalLocal20WalletActionCommittedAccount(t *testing.T) {
	for _, chainID := range formalWalletAuthorizedChains {
		t.Run(fmt.Sprintf("chain=%d", chainID), func(t *testing.T) {
			height := protocol.TokenMetadataActivationHeight(chainID)
			action, fields := formalWalletActionFields(0, 0, 0)
			intent := formalWalletActionIntent(t, action, fields, 0, height+59)
			issue := formalWalletActionSignedForChain(t, chainID, intent)
			owner := intent.Account
			fixture := newMemStateView()
			fixture.Set(keys.KeyAccount(owner), mustMarshalProto(t, &pb.Account{Address: owner}))
			                                                                             
			formalMetadataSeedGenesis(t, fixture, "1000010000")
			SetBalance(fixture, owner, assetid.FB, &pb.TokenBalance{Balance: "1000010000"})
			manager, commit := formalWalletActionExecutorForChain(t, chainID, fixture)

			accepted, err := commit(height, issue)
			require.NoError(t, err)
			require.NotNil(t, accepted)
			require.Equal(t, "SUCCEED", accepted.Status, accepted.Error)
			require.Equal(t, "1000", accepted.Fee)
			replay, err := commit(height+1, issue)
			require.NoError(t, err)
			require.NotNil(t, replay)
			require.Equal(t, "FAILED", replay.Status)
			require.Equal(t, "0", replay.Fee)
			require.Contains(t, replay.Error, "invalid nonce")
			failingMint := formalWalletActionSignedForChain(t, chainID, formalWalletActionIntent(t, "mint_token", map[string]string{
				"tokenAddr": "0x" + strings.Repeat("b", 64), "amount": "1", "to": owner,
			}, 1, height+60))
			failed, err := commit(height+2, failingMint)
			require.NoError(t, err)
			require.NotNil(t, failed)
			require.Equal(t, "FAILED", failed.Status)
			require.Contains(t, failed.Error, "token not found")
			require.Equal(t, "1000", failed.Fee)
			expired := formalWalletActionSignedForChain(t, chainID, formalWalletActionIntent(t, action, fields, 2, height+2))
			rootBefore := manager.GetStateFingerprint()
			_, err = commit(height+3, expired)
			require.ErrorContains(t, err, "execution guard")
			require.Equal(t, rootBefore, manager.GetStateFingerprint())

			account := &pb.Account{}
			formalWalletActionGet(t, manager, keys.KeyAccount(owner), account)
			require.EqualValues(t, 2, account.Nonce)
			token := &pb.Token{}
			formalWalletActionGet(t, manager, keys.KeyToken(issue.GetTxId()), token)
			require.Equal(t, owner, token.Owner)
			require.Equal(t, "424242", token.TotalSupply)
			require.EqualValues(t, height, token.CreateHeight)
			issued := &pb.TokenBalanceRecord{}
			formalWalletActionGet(t, manager, keys.KeyBalance(owner, issue.GetTxId()), issued)
			require.Equal(t, token.TotalSupply, issued.GetBalance().GetBalance())
			available, fees := &pb.TokenBalanceRecord{}, &pb.TokenBalanceRecord{}
			formalWalletActionGet(t, manager, keys.KeyBalance(owner, assetid.FB), available)
			formalWalletActionGet(t, manager, keys.KeyBalance(RuntimeFeePoolAccount, assetid.FB), fees)
			require.Equal(t, "1000008000", available.GetBalance().GetBalance())
			require.Equal(t, "2000", fees.GetBalance().GetBalance())
			require.NoError(t, manager.ForceFlush())
			persisted, err := manager.GetTxReceipt(issue.GetTxId())
			require.NoError(t, err)
			require.Equal(t, "SUCCEED", persisted.Status)
			require.EqualValues(t, height, persisted.BlockHeight)
		})
	}
}

func TestFormalLocal20WalletActionCommittedBallots(t *testing.T) {
	for _, chainID := range formalWalletAuthorizedChains {
		for kind, name := range map[uint64]string{1: "witness", 2: "arbitration"} {
			t.Run(fmt.Sprintf("%s/chain=%d", name, chainID), func(t *testing.T) {
				                                                                                               
				                                                                  
				action, fields := formalWalletActionFields(kind, 1, 2)
				if kind == 1 {
					action, fields = formalWalletActionBallotFields(1, 1, 2, "PASS", 1)
				}
				intent := formalWalletActionIntent(t, action, fields, 0, 60)
				owner := intent.Account
				selected := []string{owner, "other-1", "other-2", "other-3"}
				request := &pb.RechargeRequest{
					RequestId: fields["requestId"], Status: pb.RechargeRequestStatus_RECHARGE_VOTING,
					Round: 2, DeadlineHeight: 30, SelectedWitnesses: selected, NativeChain: "btc",
					ArbitrationProtocolVersion: protocol.ArbitrationProtocolVersion,
				}
				fixture := newMemStateView()
				fixture.Set(keys.KeyAccount(owner), mustMarshalProto(t, &pb.Account{Address: owner, Nonce: 9}))
				formalMetadataSeedGenesis(t, fixture, "20000")
				SetBalance(fixture, owner, assetid.FB, &pb.TokenBalance{Balance: "20000"})
				_, failFields := formalWalletActionBallotFields(kind, 2, 2, "FAIL", 0)
				_, abstainFields := formalWalletActionBallotFields(kind, 3, 2, "ABSTAIN", 0)
				if kind == 1 {
					for _, rid := range []string{failFields["requestId"], abstainFields["requestId"]} {
						extra := proto.Clone(request).(*pb.RechargeRequest)
						extra.RequestId = rid
						fixture.Set(keys.KeyRechargeRequest(rid), mustMarshalProto(t, extra))
					}
				} else {
					request.Status = pb.RechargeRequestStatus_RECHARGE_CHALLENGED
					challenge := &pb.ChallengeRecord{
						ChallengeId: fields["challengeId"], RequestId: request.RequestId,
						Status: pb.ChallengeStatus_CHALLENGE_ACTIVE, DeadlineHeight: 30, Arbitrators: selected,
						ArbitrationRound: 1, BallotRound: 2, OrdinaryThresholdBps: 7500,
						OrdinaryCommitteeSizes: []uint32{4, 8, 16},
					}
					fixture.Set(keys.KeyChallengeRecord(challenge.ChallengeId), mustMarshalProto(t, challenge))
				}
				fixture.Set(keys.KeyRechargeRequest(request.RequestId), mustMarshalProto(t, request))
				manager, commit := formalWalletActionExecutorForChain(t, chainID, fixture)
				height := uint64(0)
				next := func() uint64 { height++; return height }
				rejectedFees := 0

				if kind == 1 {
					                                                          
					                                                                         
					for _, bad := range []struct {
						label    string
						choice   string
						evidence uint64
						mutate   func(map[string]string)
					}{
						{"pass-empty", "PASS", 0, nil},
						{"pass-mixed-prefix", "PASS", 3, nil},
						{"pass-inverted-height", "PASS", 1, func(f map[string]string) { f["referenceBlockHeight"] = "99" }},
						{"fail-with-evidence", "FAIL", 1, nil},
						{"abstain-with-evidence", "ABSTAIN", 2, nil},
					} {
						_, badFields := formalWalletActionBallotFields(1, 1, 2, bad.choice, bad.evidence)
						if bad.mutate != nil {
							bad.mutate(badFields)
						}
						badIntent := formalWalletActionIntent(t, action, badFields, 0, 58)
						badSig := formalWalletActionSign(t, formalWalletActionDigest(t, badIntent, chainID, formalWalletExpectedDomainName(chainID), "0.00001000"), 0x42, false)
						_, err := txverify.WalletActionDigestForChain(chainID, badIntent)
						require.Error(t, err, bad.label)
						_, err = txverify.BuildWalletActionForChain(chainID, badIntent, badSig)
						require.Error(t, err, bad.label)
						require.Error(t, txverify.Verify(formalWalletWitnessVoteRawTxForChain(t, chainID, badIntent, badSig), chainID), bad.label)
					}

					                                                                        
					                                                                                  
					_, crossPrefixFields := formalWalletActionBallotFields(1, 1, 2, "PASS", 1)
					crossPrefixFields["rechargeBlockHash"] = "0x" + crossPrefixFields["rechargeBlockHash"]
					crossPrefixFields["referenceBlockHash"] = "0x" + crossPrefixFields["referenceBlockHash"]
					_, shallowFields := formalWalletActionBallotFields(1, 1, 2, "PASS", 2)
					for _, shapeOnly := range []struct {
						label  string
						fields map[string]string
						until  uint64
					}{
						{"shallow-depth", shallowFields, 57},
						{"cross-chain-prefix", crossPrefixFields, 56},
					} {
						tx := formalWalletActionSignedForChain(t, chainID, formalWalletActionIntent(t, action, shapeOnly.fields, 0, shapeOnly.until))
						requestBefore, err := manager.Get(keys.KeyRechargeRequest(request.RequestId))
						require.NoError(t, err)
						refused, err := commit(next(), tx)
						require.NoError(t, err)
						require.NotNil(t, refused)
						require.Equal(t, "FAILED", refused.Status, shapeOnly.label)
						require.Equal(t, "1000", refused.Fee, "a rejected SHAPE_ONLY PASS is not refunded: %s", shapeOnly.label)
						rejectedFees++
						requestAfter, err := manager.Get(keys.KeyRechargeRequest(request.RequestId))
						require.NoError(t, err)
						require.Equal(t, requestBefore, requestAfter, "rejected SHAPE_ONLY PASS touched request: %s", shapeOnly.label)
						values, err := manager.GetKVs([]string{keys.KeyWitnessVote(request.RequestId, owner)})
						require.NoError(t, err)
						require.Empty(t, values, "rejected SHAPE_ONLY PASS stored position: %s", shapeOnly.label)
					}
				}

				_, staleFields := formalWalletActionBallotFields(kind, 1, 1, fields["vote"], 1)
				stale := formalWalletActionSignedForChain(t, chainID, formalWalletActionIntent(t, action, staleFields, 0, 59))
				staleReceipt, err := commit(next(), stale)
				require.NoError(t, err)
				require.NotNil(t, staleReceipt)
				require.Equal(t, "FAILED", staleReceipt.Status)
				require.Contains(t, staleReceipt.Error, "round")
				rejectedFees++
				original := formalWalletActionSignedForChain(t, chainID, intent)
				accepted, err := commit(next(), original)
				require.NoError(t, err)
				require.NotNil(t, accepted)
				require.Equal(t, "SUCCEED", accepted.Status, accepted.Error)
				require.Equal(t, "0", accepted.Fee)
				freshProof := formalWalletActionSignedForChain(t, chainID, formalWalletActionIntent(t, action, fields, 0, 59))
				require.NotEqual(t, original.GetTxId(), freshProof.GetTxId())
				replay, err := commit(next(), freshProof)
				require.NoError(t, err)
				require.NotNil(t, replay)
				require.Equal(t, "FAILED", replay.Status)
				require.Contains(t, replay.Error, "duplicate")
				rejectedFees++
				if kind == 1 {
					failTx := formalWalletActionSignedForChain(t, chainID, formalWalletActionIntent(t, action, failFields, 0, 60))
					failedVote, err := commit(next(), failTx)
					require.NoError(t, err)
					require.NotNil(t, failedVote)
					require.Equal(t, "SUCCEED", failedVote.Status, failedVote.Error)
					require.Equal(t, "0", failedVote.Fee)

					abstain := formalWalletActionSignedForChain(t, chainID, formalWalletActionIntent(t, action, abstainFields, 0, 60))
					abstained, err := commit(next(), abstain)
					require.NoError(t, err)
					require.NotNil(t, abstained)
					require.Equal(t, "SUCCEED", abstained.Status, abstained.Error)
					require.Equal(t, "0", abstained.Fee)
				}
				expired := formalWalletActionSignedForChain(t, chainID, formalWalletActionIntent(t, action, fields, 0, height))
				rootBefore := manager.GetStateFingerprint()
				_, err = commit(height+1, expired)
				require.ErrorContains(t, err, "execution guard")
				require.Equal(t, rootBefore, manager.GetStateFingerprint())

				account := &pb.Account{}
				formalWalletActionGet(t, manager, keys.KeyAccount(owner), account)
				require.EqualValues(t, 9, account.Nonce)
				fees := &pb.TokenBalanceRecord{}
				formalWalletActionGet(t, manager, keys.KeyBalance(RuntimeFeePoolAccount, assetid.FB), fees)
				require.Equal(t, strconv.Itoa(1000*rejectedFees), fees.GetBalance().GetBalance())
				if kind == 1 {
					after := &pb.RechargeRequest{}
					formalWalletActionGet(t, manager, keys.KeyRechargeRequest(request.RequestId), after)
					require.Len(t, after.Votes, 1)
					require.Equal(t, pb.WitnessVoteType_VOTE_PASS, after.Votes[0].VoteType)
					require.EqualValues(t, 2, after.Votes[0].Round)
					require.EqualValues(t, 1, after.PassCount)
					require.Zero(t, after.FailCount)
					require.EqualValues(t, 100, after.Votes[0].RechargeBlockHeight)
					require.Equal(t, fields["rechargeBlockHash"], after.Votes[0].RechargeBlockHash)
					require.EqualValues(t, 101, after.Votes[0].ReferenceBlockHeight)
					require.Equal(t, fields["referenceBlockHash"], after.Votes[0].ReferenceBlockHash)
					require.Len(t, after.OriginalPositions, 1)
					require.EqualValues(t, 100, after.OriginalPositions[0].RechargeBlockHeight)
					require.Equal(t, fields["rechargeBlockHash"], after.OriginalPositions[0].RechargeBlockHash)
					require.EqualValues(t, 101, after.OriginalPositions[0].ReferenceBlockHeight)
					require.Equal(t, fields["referenceBlockHash"], after.OriginalPositions[0].ReferenceBlockHash)
					stored := &pb.WitnessVote{}
					formalWalletActionGet(t, manager, keys.KeyWitnessVote(request.RequestId, owner), stored)
					require.Equal(t, pb.WitnessVoteType_VOTE_PASS, stored.VoteType)
					require.EqualValues(t, 100, stored.RechargeBlockHeight)
					require.Equal(t, fields["rechargeBlockHash"], stored.RechargeBlockHash)
					require.EqualValues(t, 101, stored.ReferenceBlockHeight)
					require.Equal(t, fields["referenceBlockHash"], stored.ReferenceBlockHash)

					failReq := &pb.RechargeRequest{}
					formalWalletActionGet(t, manager, keys.KeyRechargeRequest(failFields["requestId"]), failReq)
					require.Len(t, failReq.Votes, 1)
					require.Equal(t, pb.WitnessVoteType_VOTE_FAIL, failReq.Votes[0].VoteType)
					require.EqualValues(t, 1, failReq.FailCount)
					failStored := &pb.WitnessVote{}
					formalWalletActionGet(t, manager, keys.KeyWitnessVote(failFields["requestId"], owner), failStored)
					require.Zero(t, failStored.RechargeBlockHeight)
					require.Empty(t, failStored.RechargeBlockHash)
					require.Zero(t, failStored.ReferenceBlockHeight)
					require.Empty(t, failStored.ReferenceBlockHash)

					abstainRequest := &pb.RechargeRequest{}
					formalWalletActionGet(t, manager, keys.KeyRechargeRequest(abstainFields["requestId"]), abstainRequest)
					require.Len(t, abstainRequest.Votes, 1)
					require.Equal(t, pb.WitnessVoteType_VOTE_ABSTAIN, abstainRequest.Votes[0].VoteType)
					require.EqualValues(t, 1, abstainRequest.AbstainCount)
					abstainStored := &pb.WitnessVote{}
					formalWalletActionGet(t, manager, keys.KeyWitnessVote(abstainFields["requestId"], owner), abstainStored)
					require.Zero(t, abstainStored.RechargeBlockHeight)
					require.Empty(t, abstainStored.RechargeBlockHash)
					require.Zero(t, abstainStored.ReferenceBlockHeight)
					require.Empty(t, abstainStored.ReferenceBlockHash)
				} else {
					after := &pb.ChallengeRecord{}
					formalWalletActionGet(t, manager, keys.KeyChallengeRecord(fields["challengeId"]), after)
					require.Len(t, after.ArbitrationVotes, 1)
					require.EqualValues(t, 2, after.ArbitrationVotes[0].BallotRound)
					require.EqualValues(t, 1, after.PassCount)
				}
			})
		}
	}
}

func TestFormalLocal20WalletActionRechargeReceiverAndReplay(t *testing.T) {
	owner := formalWalletActionAddress(t, 0x42)
	fields := map[string]string{
		"chain": "eth", "nativeTxHash": "0x" + strings.Repeat("ab", 32),
		"nativeVout": "0", "nativeScript": "0x", "receiverAddress": owner,
		"amount": "100", "rechargeFee": "1000000", "nativeContract": "", "memo": "",
		"vaultId": "1", "depositEventIndex": "2", "depositProtocol": strconv.FormatUint(uint64(protocol.DepositProtocolVault), 10),
	}
	tx := formalWalletActionSigned(t, formalWalletActionIntent(t, "recharge_request", fields, 0, 60))
	request := tx.GetWitnessRequestTx()
	altered := proto.Clone(tx).(*pb.AnyTx)
	altered.GetWitnessRequestTx().ReceiverAddress = formalWalletActionAddress(t, 0x43)
	altered.GetBase().TxId = altered.GenerateTxID()
	require.Error(t, txverify.Verify(altered, formalWalletActionChain))
	sv, handler := seedAccountDepositAudit(t, "eth")
	configKey := keys.KeyFrostVaultConfig("eth", 0)
	raw, exists, err := sv.Get(configKey)
	require.NoError(t, err)
	require.True(t, exists)
	cfg := &pb.FrostVaultConfig{}
	require.NoError(t, proto.Unmarshal(raw, cfg))
	otherChain := proto.Clone(request).(*pb.WitnessRequestTx)
	otherChain.Base.ChainId = cfg.DepositDexChainId
	require.NotEqual(t, uint64(formalWalletActionChain), cfg.DepositDexChainId)
	require.NoError(t, validateAccountChainRecharge(cfg, otherChain))
	require.ErrorContains(t, validateAccountChainRecharge(cfg, request), "different DEX chain")
	cfg.DepositDexChainId = formalWalletActionChain
	sv.Set(configKey, mustMarshalProto(t, cfg))
	require.NoError(t, validateAccountChainRecharge(cfg, request))
	upper := proto.Clone(request).(*pb.WitnessRequestTx)
	upper.ReceiverAddress = "0x" + strings.ToUpper(owner[2:])
	require.ErrorContains(t, validateAccountChainRecharge(cfg, upper), "canonical DEX address")

	request.Base.ExecutedHeight = 10
	stored := admitAccountDepositAudit(t, sv, handler, tx)
	require.NotNil(t, stored)
	require.Equal(t, owner, stored.ReceiverAddress)
	require.NoError(t, applyRechargeFinalized(sv, stored, 100, 1))
	require.NoError(t, applyRechargeFinalized(sv, stored, 101, 1))
	require.Equal(t, "100", GetBalance(sv, owner, stored.TokenAddress).Balance)
	event := keys.KeyRechargeEvent("eth", stored.NativeTxHash, stored.DepositEventIndex)
	eventOwner, found, err := sv.Get(event)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, stored.RequestId, string(eventOwner))
}

func BenchmarkFormalLocal20WalletActionVerify(b *testing.B) {
	issue, issueFields := formalWalletActionFields(0, 0, 0)
	witnessAction, witnessPassFields := formalWalletActionBallotFields(1, 1, 2, "PASS", 1)
	arb, arbFields := formalWalletActionFields(2, 1, 2)
	for _, input := range []struct {
		action string
		fields map[string]string
	}{
		{"transfer", map[string]string{"to": formalWalletActionAddress(b, 0x43), "asset": formalWalletTransferAsset, "amount": "9007199254740993"}},
		{issue, issueFields},
		{witnessAction, witnessPassFields},
		{arb, arbFields},
		{"frost_withdraw", map[string]string{
			"asset": assetid.BTC, "toAddress": "bc1qtest-destination", "amount": "1000000",
			"btcProtocolVersion": "3", "btcMaxTotalFee": "10000", "btcMaxParts": "3",
		}},
		{"witness_challenge", map[string]string{
			"requestId": "local20-case-1", "stakeAmount": "3200000000", "reason": "conflicting evidence",
			"evidence": strings.Repeat("a", 4096),
		}},
	} {
		b.Run(input.action, func(b *testing.B) {
			tx := formalWalletActionSigned(b, formalWalletActionIntent(b, input.action, input.fields, 0, 60))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := txverify.Verify(tx, formalWalletActionChain); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
