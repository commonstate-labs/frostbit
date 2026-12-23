package txverify

import (
	"dex/assetid"
	"dex/pb"
	"dex/protocol"
	"fmt"
	"strings"
)

                                                                                  
                                                                                          
func validateAssetReferences(tx *pb.AnyTx, v11Active bool) error {
	switch content := tx.GetContent().(type) {
	case *pb.AnyTx_Transaction:
		return requireAssetID(content.Transaction.GetTokenAddress(), "transfer asset")
	case *pb.AnyTx_MintTokenTx:
		return requireAssetID(content.MintTokenTx.GetTokenAddr(), "mint asset")
	case *pb.AnyTx_BurnTokenTx:
		return requireAssetID(content.BurnTokenTx.GetTokenAddr(), "burn asset")
	case *pb.AnyTx_FreezeTx:
		return requireAssetID(content.FreezeTx.GetTokenAddr(), "freeze asset")
	case *pb.AnyTx_TransferOwnershipTx:
		return requireAssetID(content.TransferOwnershipTx.GetTokenAddr(), "ownership asset")
	case *pb.AnyTx_FrostWithdrawRequestTx:
		return requireAssetID(content.FrostWithdrawRequestTx.GetAsset(), "withdrawal asset")
	case *pb.AnyTx_FrostWithdrawClaimTx:
		if id := content.FrostWithdrawClaimTx.GetAsset(); id != "" {
			return requireAssetID(id, "withdrawal claim asset")
		}
	case *pb.AnyTx_FrostWithdrawSignedTx:
		if id := content.FrostWithdrawSignedTx.GetAsset(); id != "" {
			return requireAssetID(id, "withdrawal signed asset")
		}
	case *pb.AnyTx_OrderTx:
		order := content.OrderTx
		if order.GetOp() == pb.OrderOp_REMOVE {
			return nil
		}
		if err := requireAssetID(order.GetBaseToken(), "market base asset"); err != nil {
			return err
		}
		return requireAssetID(order.GetQuoteToken(), "market quote asset")
	case *pb.AnyTx_FutureOrderTx:
		pair := content.FutureOrderTx.GetPair()
		const width = len(assetid.FB)
		isLegacyDualID := len(pair) == 2*width+1 && pair[width] == '_' && assetid.Valid(pair[:width]) && assetid.Valid(pair[width+1:])
		if !isLegacyDualID {
			if !v11Active {
				return fmt.Errorf("perpetual market requires two canonical asset IDs")
			}
			base, quote, ok := strings.Cut(pair, "_")
			if !ok || strings.Contains(quote, "_") || !protocol.IsValidOracleBaseCode(base) || quote != assetid.ETHDAI {
				return fmt.Errorf("perpetual market requires canonical asset IDs or v1.1 <BASE>_<ETH.DAI> pair")
			}
		}
	case *pb.AnyTx_SessionCreateTx:
		for _, f := range content.SessionCreateTx.GetInitialFunds() {
			if err := requireAssetID(f.GetToken(), "session initial fund asset"); err != nil {
				return err
			}
		}
	case *pb.AnyTx_SessionFundTx:
		for _, f := range content.SessionFundTx.GetFunds() {
			if err := requireAssetID(f.GetToken(), "session fund asset"); err != nil {
				return err
			}
		}
	case *pb.AnyTx_SessionWithdrawTx:
		for _, f := range content.SessionWithdrawTx.GetFunds() {
			if err := requireAssetID(f.GetToken(), "session withdraw asset"); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateIssuanceID(id string) error {
	if !assetid.ValidIssued(id) {
		return fmt.Errorf("invalid or reserved issuance transaction ID")
	}
	return nil
}

func requireAssetID(id, field string) error {
	if !assetid.Valid(id) {
		return fmt.Errorf("invalid %s ID: expected a nonzero 32-byte lowercase hex ID with 0x prefix", field)
	}
	return nil
}
