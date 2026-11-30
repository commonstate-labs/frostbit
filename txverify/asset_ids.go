package txverify

import (
	"dex/assetid"
	"dex/pb"
	"fmt"
)

                                                                                  
                                                                                          
func validateAssetReferences(tx *pb.AnyTx) error {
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
		if len(pair) != 2*width+1 || pair[width] != '_' || !assetid.Valid(pair[:width]) || !assetid.Valid(pair[width+1:]) {
			return fmt.Errorf("perpetual market requires two canonical asset IDs")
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
