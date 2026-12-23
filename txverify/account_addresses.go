package txverify

import (
	"dex/pb"
	"dex/protocol"
	"fmt"
)

                                                                      
                                                                     
                                                                            
                                                                  
func validateAccountDestination(tx *pb.AnyTx, v11Active bool) error {
	var address, field string
	switch content := tx.GetContent().(type) {
	case *pb.AnyTx_Transaction:
		address, field = content.Transaction.GetTo(), "transaction.to"
	case *pb.AnyTx_MintTokenTx:
		address, field = content.MintTokenTx.GetTo(), "mint_token.to"
		if address == "" {
			return nil
		}
	case *pb.AnyTx_FreezeTx:
		address, field = content.FreezeTx.GetTargetAddr(), "freeze.target_addr"
	case *pb.AnyTx_TransferOwnershipTx:
		address, field = content.TransferOwnershipTx.GetNewOwner(), "transfer_ownership.new_owner"
		if address == "0x0" {
			return nil
		}
	case *pb.AnyTx_WitnessRequestTx:
		address, field = content.WitnessRequestTx.GetReceiverAddress(), "witness_request.receiver_address"
	case *pb.AnyTx_SetReferrerTx:
		address, field = content.SetReferrerTx.GetReferrerAddress(), "set_referrer.referrer_address"
	case *pb.AnyTx_MinerTx:
		address, field = content.MinerTx.GetRewardAddress(), "miner.reward_address"
		if address == "" {
			return nil
		}
	default:
		return nil
	}
	if !protocol.IsCanonicalUserAddress(address, v11Active) {
		if v11Active {
			return fmt.Errorf("%s requires a canonical 0x or pq1 user address", field)
		}
		return fmt.Errorf("%s requires a canonical 0x account address", field)
	}
	return nil
}
