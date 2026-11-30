package vm

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"strings"
	"testing"

	"dex/assetid"
	bridgeasset "dex/frost/asset"
	"dex/keys"
	"dex/pb"
	"dex/protocol"

	"github.com/btcsuite/btcd/btcutil/base58"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

                                                                                
                                                                                   
                                    
func TestFormalUnifiedAssetEncoding(t *testing.T) {
	require.Equal(t, fmt.Sprintf("0x%064x", 1), assetid.FB)
	for i, chain := range []string{"eth", "btc", "bnb", "trx", "base", "arb"} {
		identity, err := bridgeasset.Resolve(chain, "")
		require.NoError(t, err)
		require.Equal(t, fmt.Sprintf("0x%064x", i+2), identity.ID)
	}
	const ethUSDT = "0x000000000000000000000001dac17f958d2ee523a2206206994597c13d831ec7"
	got, err := bridgeasset.Resolve("eth", "0xdAC17F958D2ee523a2206206994597C13D831ec7")
	require.NoError(t, err)
	require.Equal(t, ethUSDT, got.ID)
	got, err = bridgeasset.Resolve("trx", "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t")
	require.NoError(t, err)
	require.Equal(t, "0x00000000000000002b6653dca614f803b6fd780986a42c78ec9c7f77e6ded13c", got.ID, "sourceAddressBinding")
	require.Equal(t, "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t", got.Contract)
	require.False(t, assetid.ValidIssued("0x0000000000000000"+strings.Repeat("f", 48)), "reservedIssuance")
	require.True(t, assetid.ValidIssued("0x0000000000000001"+strings.Repeat("0", 48)))
	for _, id := range []string{"", "FB", "br_" + strings.Repeat("0", 64), "0x" + strings.Repeat("0", 64),
		"0X" + strings.Repeat("1", 64), "0x" + strings.Repeat("A", 64), "0x" + strings.Repeat("1", 63)} {
		require.False(t, assetid.Valid(id), id)
		require.False(t, assetid.ValidIssued(id), id)
	}

	file := os.Getenv("DEX_FORMAL_ASSET_VECTORS")
	if file == "" {
		return
	}
	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	var vectors []struct{ Kind, Source, Payload, ID string }
	require.NoError(t, json.Unmarshal(raw, &vectors))
	require.Len(t, vectors, 77)
	for _, v := range vectors {
		switch v.Kind {
		case "coin":
			got := assetid.FB
			if v.Source != "FB" {
				out, err := bridgeasset.Resolve(v.Source, "")
				require.NoError(t, err)
				got = out.ID
			}
			require.Equal(t, v.ID, got)
		case "contract":
			input := "0x" + v.Payload
			if v.Source == "trx" {
				decoded, err := hex.DecodeString(v.Payload)
				require.NoError(t, err)
				input = base58.CheckEncode(decoded, 0x41)
			}
			got, err := bridgeasset.Resolve(v.Source, input)
			require.NoError(t, err)
			require.Equal(t, v.ID, got.ID, "sourceAddressBinding %s %s", v.Source, input)
		case "issue":
			require.Equal(t, v.ID != "", assetid.ValidIssued("0x"+v.Payload), "reservedIssuance %s", v.Payload)
		default:
			t.Fatalf("unexpected specification identity kind %s", v.Kind)
		}
	}
}

func TestFormalUnifiedAssetIssuance(t *testing.T) {
	view := formalMetadataView(t)
	tx := formalMetadataIssue(1, formalMetadataValue(1))
	originalID := tx.GenerateTxID()
	for _, claimed := range []string{assetid.FB, assetid.ETH, strings.Repeat("0", 64),
		"0x0000000000000000" + strings.Repeat("f", 48), "br_" + strings.Repeat("1", 64)} {
		tx.GetBase().TxId = claimed
		formalMetadataApply(t, view, &IssueTokenTxHandler{}, tx, false)
	}
	tx.GetBase().TxId = originalID
	formalMetadataApply(t, view, &IssueTokenTxHandler{}, tx, true)
	require.Equal(t, "2", GetBalance(view, formalMetadataOwner, originalID).Balance)
	formalMetadataApply(t, view, &IssueTokenTxHandler{}, tx, false)
}

                                                                                
func formalUnifiedAssetLedgerRow(t *testing.T, view StateView, tokens []*pb.Token) []string {
	t.Helper()
	row := make([]string, 0, 4)
	for _, token := range tokens {
		row = append(row, GetBalance(view, formalMetadataOwner, token.Address).Balance)
	}
	for _, token := range tokens {
		var stored pb.Token
		raw, exists, err := view.Get(keys.KeyToken(token.Address))
		require.NoError(t, err)
		require.True(t, exists)
		require.NoError(t, proto.Unmarshal(raw, &stored))
		row = append(row, stored.TotalSupply)
	}
	return row
}

func TestFormalUnifiedAssetCrossChainLedger(t *testing.T) {
	view := newMemoryStateView(nil)
	const destination = "0xde709f2102306220921060314715629080e2fb77"
	const contract = "0x1111111111111111111111111111111111111111"
	                                                                          
	                                                                           
	vault := "0x" + strings.Repeat("ab", 20)
	var tokens []*pb.Token
	for _, vector := range []struct {
		chain, amount, id string
		domain            uint64
	}{
		{"eth", "11", "0x000000000000000000000001" + contract[2:], 1},
		{"base", "23", "0x000000000000000000002105" + contract[2:], 8453},
	} {
		req := &pb.RechargeRequest{
			RequestId: vector.chain + "-same-contract", NativeChain: vector.chain, NativeContract: contract,
			NativeTxHash: accountRechargeTestHash(vector.chain), Amount: vector.amount, ReceiverAddress: formalMetadataOwner, TokenAddress: vector.id,
			RequesterAddress: formalMetadataOwner, Status: pb.RechargeRequestStatus_RECHARGE_CHALLENGE_PERIOD,
			FinalizeHeight: 50000, DepositProtocol: protocol.DepositProtocolVault,
		}
		cfg := &pb.FrostVaultConfig{Chain: vector.chain, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
			EvmChainId: vector.domain, DepositDexChainId: 1, DepositProtocol: protocol.DepositProtocolVault, VaultCount: 1, VaultRefs: []string{vault}}
		view.Set(keys.KeyFrostVaultConfig(vector.chain, 0), mustMarshalProto(t, cfg))
		view.Set(keys.KeyFrostVaultState(vector.chain, 0), mustMarshalProto(t, &pb.FrostVaultState{
			Chain: vector.chain, VaultId: 0, KeyEpoch: 1, Status: VaultStatusActive,
		}))
		view.Set(keys.KeyRechargeRequest(req.RequestId), mustMarshalProto(t, req))
		view.Set(keys.KeyRechargeEventPending(req.NativeChain, req.NativeTxHash, req.DepositEventIndex), []byte(req.RequestId))
		require.NoError(t, applyRechargeFinalized(view, req, req.FinalizeHeight, 1))
		require.NoError(t, applyRechargeFinalized(view, req, req.FinalizeHeight+1, 2))
		raw, exists, err := view.Get(keys.KeyToken(vector.id))
		require.NoError(t, err)
		require.True(t, exists, "sourceBoundRegistration %s", vector.chain)
		var token pb.Token
		require.NoError(t, proto.Unmarshal(raw, &token))
		require.Equal(t, vector.id, token.Address)
		require.Equal(t, vector.amount, token.TotalSupply)
		require.Equal(t, vector.amount, GetBalance(view, formalMetadataOwner, vector.id).Balance)
		available, ok, err := view.Get(keys.KeyFrostVaultAvailableBalance(vector.chain, vector.id, 0))
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, vector.amount, string(available))
		tokens = append(tokens, &token)
	}
	require.Equal(t, "11", GetBalance(view, formalMetadataOwner, tokens[0].Address).Balance)
	observations := [][]string{formalUnifiedAssetLedgerRow(t, view, tokens)}
	before := formalMetadataBytes(t, view)
	for _, token := range tokens {
		for _, claimed := range tokens {
			_, err := validateFrostWithdrawAdmission(view, claimed.NativeChain, claimed.Address, destination, token, big.NewInt(1))
			if token == claimed {
				require.NoError(t, err)
			} else {
				require.Error(t, err, "withdrawal accepted another source chain's token")
				bad := &pb.RechargeRequest{NativeChain: token.NativeChain, NativeContract: contract, TokenAddress: claimed.Address}
				require.Error(t, resolveOrRegisterBridgedToken(view, bad), "claimedAssetBinding")
			}
		}
		                                                                        
		                                                                   
		for _, spelling := range []string{vault, "0X" + strings.ToUpper(vault[2:])} {
			_, err := validateFrostWithdrawAdmission(view, token.NativeChain, token.Address, spelling, token, big.NewInt(1))
			require.ErrorContains(t, err, "Vault contract", "vaultDestinationRejected %s %s", token.NativeChain, spelling)
		}
	}
	require.Equal(t, before, formalMetadataBytes(t, view), "foreign identity attempt mutated registry or ledger")

	request := &pb.FrostWithdrawRequestTx{Base: &pb.BaseMessage{TxId: "formal-unified-asset-withdraw", FromAddress: formalMetadataOwner, ExecutedHeight: 50001},
		Chain: "base", Asset: tokens[0].Address, Amount: "3", To: destination}
	tx := &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: request}}
	formalMetadataApply(t, view, &FrostWithdrawRequestTxHandler{}, tx, false)
	observations = append(observations, formalUnifiedAssetLedgerRow(t, view, tokens))
	request.Chain = "eth"
	                                                                       
	                                                                 
	request.To = "0X" + strings.ToUpper(vault[2:])
	formalMetadataApply(t, view, &FrostWithdrawRequestTxHandler{}, tx, false)
	require.Equal(t, observations[1], formalUnifiedAssetLedgerRow(t, view, tokens), "vaultDestinationRejected changed the ledger")
	request.To = destination
	formalMetadataApply(t, view, &FrostWithdrawRequestTxHandler{}, tx, true)
	formalMetadataApply(t, view, &FrostWithdrawRequestTxHandler{}, tx, true)
	observations = append(observations, formalUnifiedAssetLedgerRow(t, view, tokens))
	require.Equal(t, [][]string{{"11", "23", "11", "23"}, {"11", "23", "11", "23"}, {"8", "23", "8", "23"}}, observations)
	if file := os.Getenv("DEX_FORMAL_ASSET_LEDGER"); file != "" {
		raw, err := json.Marshal(observations)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(file, raw, 0600))
	}
}

                                                                            
                                                                              
                                                       
func TestFormalUnifiedAssetVaultDestinationSpellings(t *testing.T) {
	payload := bytes.Repeat([]byte{0xab}, 20)
	raw := hex.EncodeToString(payload)
	cfg := &pb.FrostVaultConfig{Chain: "trx", SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, EvmChainId: 728126428,
		VaultCount: 2, VaultRefs: []string{"0x" + strings.Repeat("cd", 20), base58.CheckEncode(payload, 0x41)}}
	token := &pb.Token{Address: "formal-trx", NativeChain: "trx", Type: pb.TokenType_TOKEN_BRIDGED}
	for _, destination := range []string{base58.CheckEncode(payload, 0x41), "41" + raw, "0x41" + raw, raw, "0x" + raw, "0X" + strings.ToUpper(raw)} {
		_, err := validateEVMWithdrawAdmission(cfg, "trx", token.Address, token, destination)
		require.ErrorContains(t, err, "Vault contract", "vaultDestinationRejected %s", destination)
	}
	got, err := validateEVMWithdrawAdmission(cfg, "trx", token.Address, token, base58.CheckEncode(bytes.Repeat([]byte{0x12}, 20), 0x41))
	require.NoError(t, err)
	require.Equal(t, "0x"+strings.Repeat("12", 20), strings.ToLower(got))
}
