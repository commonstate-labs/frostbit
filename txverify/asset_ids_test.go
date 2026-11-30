package txverify

import (
	"dex/assetid"
	"dex/pb"
	"dex/utils"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCanonicalAssetReferencesAtSigningAndAdmission(t *testing.T) {
	identity := utils.GenerateTestIdentity(17)
	base := &pb.BaseMessage{FromAddress: identity.Address, ChainId: testChainID}
	cases := []struct {
		name string
		tx   *pb.AnyTx
	}{
		{"transfer", &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{Base: base, To: identity.Address, TokenAddress: "FB"}}}},
		{"mint", &pb.AnyTx{Content: &pb.AnyTx_MintTokenTx{MintTokenTx: &pb.MintTokenTx{Base: base, TokenAddr: "br_" + strings.Repeat("a", 64)}}}},
		{"burn", &pb.AnyTx{Content: &pb.AnyTx_BurnTokenTx{BurnTokenTx: &pb.BurnTokenTx{Base: base, TokenAddr: "0x" + strings.Repeat("0", 64)}}}},
		{"freeze", &pb.AnyTx{Content: &pb.AnyTx_FreezeTx{FreezeTx: &pb.FreezeTx{Base: base, TokenAddr: identity.Address, TargetAddr: identity.Address}}}},
		{"ownership", &pb.AnyTx{Content: &pb.AnyTx_TransferOwnershipTx{TransferOwnershipTx: &pb.TransferOwnershipTx{Base: base, TokenAddr: strings.ToUpper(assetid.ETHUSDT), NewOwner: identity.Address}}}},
		{"withdraw", &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{Base: base, Asset: " " + assetid.BTC}}}},
		{"withdraw-claim", &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawClaimTx{FrostWithdrawClaimTx: &pb.FrostWithdrawClaimTx{Base: base, Asset: "BTC"}}}},
		{"withdraw-signed", &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawSignedTx{FrostWithdrawSignedTx: &pb.FrostWithdrawSignedTx{Base: base, Asset: "0x" + strings.ToUpper(assetid.ETHUSDT[2:])}}}},
		{"spot-base", &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{Base: base, Op: pb.OrderOp_ADD, BaseToken: "BTC", QuoteToken: assetid.ETHUSDT}}}},
		{"spot-quote", &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{Base: base, Op: pb.OrderOp_ADD, BaseToken: assetid.BTC, QuoteToken: "USDT"}}}},
		{"perpetual", &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{Base: base, Pair: assetid.BTC + "_" + assetid.ETHUSDT + "_"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base.TxId = tc.tx.GenerateTxID()
			_, err := SignWithPrivateKey(tc.tx, identity.PrivateKeyHex)
			require.ErrorContains(t, err, "asset")
			require.ErrorContains(t, VerifyAtHeight(tc.tx, testChainID, 1), "asset")
		})
	}
	for _, tx := range []*pb.AnyTx{
		{Content: &pb.AnyTx_FrostWithdrawClaimTx{FrostWithdrawClaimTx: &pb.FrostWithdrawClaimTx{Base: base, Chain: "eth"}}},
		{Content: &pb.AnyTx_FrostWithdrawClaimTx{FrostWithdrawClaimTx: &pb.FrostWithdrawClaimTx{Base: base, Chain: "btc", Asset: assetid.BTC}}},
		{Content: &pb.AnyTx_FrostWithdrawSignedTx{FrostWithdrawSignedTx: &pb.FrostWithdrawSignedTx{Base: base, Chain: "eth"}}},
		{Content: &pb.AnyTx_FrostWithdrawSignedTx{FrostWithdrawSignedTx: &pb.FrostWithdrawSignedTx{Base: base, Chain: "btc", Asset: assetid.BTC}}},
		{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{Base: base, Op: pb.OrderOp_REMOVE, OpTargetId: "order-id"}}},
		{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{Base: base, Op: pb.OrderOp_ADD, BaseToken: assetid.BTC, QuoteToken: assetid.ETHUSDT}}},
		{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{Base: base, Pair: assetid.BTC + "_" + assetid.ETHUSDT}}},
	} {
		_, err := SignWithPrivateKey(tx, identity.PrivateKeyHex)
		require.NoError(t, err)
		require.NoError(t, Verify(tx, testChainID))
	}
}

func TestIssuedAssetRequiresActualTransactionHash(t *testing.T) {
	identity := utils.GenerateTestIdentity(17)
	tx := &pb.AnyTx{Content: &pb.AnyTx_IssueTokenTx{IssueTokenTx: &pb.IssueTokenTx{
		Base: &pb.BaseMessage{FromAddress: identity.Address, ChainId: testChainID}, TotalSupply: "1",
	}}}
	id, err := SignWithPrivateKey(tx, identity.PrivateKeyHex)
	require.NoError(t, err)
	require.Equal(t, tx.GenerateTxID(), id)
	require.True(t, assetid.ValidIssued(id))
	require.NoError(t, Verify(tx, testChainID))
	tx.GetBase().TxId = "0x" + strings.Repeat("a", 64)
	require.ErrorContains(t, Verify(tx, testChainID), "tx_id mismatch")
	tx.GetBase().TxId = assetid.ETHUSDT
	require.ErrorContains(t, Verify(tx, testChainID), "reserved issuance")
}

func TestWalletSignsOnlyCanonicalTransferAsset(t *testing.T) {
	identity := utils.GenerateTestIdentity(17)
	fields := map[string]string{"to": identity.Address, "asset": assetid.ETHUSDT, "amount": "1"}
	intent := Local20WalletActionIntent{Account: identity.Address, Action: "transfer", Nonce: "0", ValidUntilHeight: "10", Fields: fields}
	_, err := Local20WalletActionDigest(intent)
	require.NoError(t, err)
	fields["asset"] = "0xdac17f958d2ee523a2206206994597c13d831ec7"
	_, err = Local20WalletActionDigest(intent)
	require.ErrorContains(t, err, "invalid transfer asset ID")
}
