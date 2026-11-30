package indexdb

import (
	"encoding/json"
	"strings"

	"dex/assetid"
	bridgeasset "dex/frost/asset"
	"dex/keys"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

                                                                         
                                                                              
                                                                           
                                                                              
func extractAssetTransactions(block *pb.Block, model *pb.BlockReadModel) (map[string][]AssetTransaction, uint64) {
	groups := make(map[string][]AssetTransaction)
	orders := make(map[string][]string)
	activities := make(map[string][]string)
	for _, m := range model.GetMutations() {
		if m.GetOp() != pb.ReadModelMutationOp_READ_MODEL_MUTATION_PUT {
			continue
		}
		if strings.HasPrefix(m.Key, keys.KeySpotAccountOrderFamilyPrefix()+"owner:") {
			var order pb.OrderState
			if proto.Unmarshal(m.Value, &order) == nil {
				orders[order.OrderId] = []string{order.BaseToken, order.QuoteToken}
			}
		}
		if strings.HasPrefix(m.Key, keys.KeyUserActivityFamilyPrefix()) {
			var a struct {
				TxID  string `json:"tx_id"`
				Token string `json:"token"`
			}
			if json.Unmarshal(m.Value, &a) == nil && a.TxID != "" && a.Token != "" {
				activities[a.TxID] = append(activities[a.TxID], a.Token)
			}
		}
	}
	seen := make(map[string]bool)
	var unresolved uint64
	for index, tx := range block.Body {
		if tx == nil || tx.GetTxId() == "" || seen[tx.GetTxId()] {
			continue
		}
		seen[tx.GetTxId()] = true
		record := extractTxRecord(tx, block.Header.Height, index)
		row := AssetTransaction{TxID: record.TxID, TxType: record.TxType, Status: record.Status, FromAddress: boundedSummary(record.FromAddress), Height: record.Height, TxIndex: index}
		amounts := make(map[string]string)
		add := func(asset, amount string) {
			if ValidHolderAssetID(asset) {
				if _, ok := amounts[asset]; !ok {
					amounts[asset] = summaryAmount(amount)
				}
			}
		}
		referenceOnly := false
		switch c := tx.GetContent().(type) {
		case *pb.AnyTx_Transaction:
			add(c.Transaction.TokenAddress, c.Transaction.Amount)
			row.ToAddress = boundedSummary(c.Transaction.To)
		case *pb.AnyTx_IssueTokenTx:
			add(tx.GetTxId(), c.IssueTokenTx.TotalSupply)
		case *pb.AnyTx_MintTokenTx:
			add(c.MintTokenTx.TokenAddr, c.MintTokenTx.Amount)
			row.ToAddress = boundedSummary(c.MintTokenTx.To)
		case *pb.AnyTx_BurnTokenTx:
			add(c.BurnTokenTx.TokenAddr, c.BurnTokenTx.Amount)
		case *pb.AnyTx_FreezeTx:
			add(c.FreezeTx.TokenAddr, "")
			row.ToAddress = boundedSummary(c.FreezeTx.TargetAddr)
		case *pb.AnyTx_TransferOwnershipTx:
			add(c.TransferOwnershipTx.TokenAddr, "")
			row.ToAddress = boundedSummary(c.TransferOwnershipTx.NewOwner)
		case *pb.AnyTx_OrderTx:
			                                                                      
			add(c.OrderTx.BaseToken, "")
			add(c.OrderTx.QuoteToken, "")
			for _, asset := range orders[c.OrderTx.OpTargetId] {
				add(asset, "")
			}
			referenceOnly = true
		case *pb.AnyTx_MinerTx:
			add(assetid.FB, c.MinerTx.Amount)
		case *pb.AnyTx_WitnessStakeTx:
			add(assetid.FB, c.WitnessStakeTx.Amount)
		case *pb.AnyTx_WitnessClaimRewardTx:
			add(assetid.FB, "")
		case *pb.AnyTx_WitnessClaimStakeTx:
			add(assetid.FB, "")
			row.TxType = "WitnessClaimStake"
		case *pb.AnyTx_WitnessChallengeTx:
			add(assetid.FB, c.WitnessChallengeTx.StakeAmount)
		case *pb.AnyTx_WitnessRequestTx:
			if identity, err := bridgeasset.Resolve(c.WitnessRequestTx.NativeChain, c.WitnessRequestTx.NativeContract); err == nil {
				add(identity.ID, c.WitnessRequestTx.Amount)
			}
			row.ToAddress = boundedSummary(c.WitnessRequestTx.ReceiverAddress)
		case *pb.AnyTx_FrostWithdrawRequestTx:
			add(c.FrostWithdrawRequestTx.Asset, c.FrostWithdrawRequestTx.Amount)
			row.ToAddress = boundedSummary(c.FrostWithdrawRequestTx.To)
		case *pb.AnyTx_FrostWithdrawClaimTx:
			add(c.FrostWithdrawClaimTx.Asset, "")
		case *pb.AnyTx_FrostWithdrawSignedTx:
			add(c.FrostWithdrawSignedTx.Asset, "")
		case *pb.AnyTx_FrostWithdrawCancelTx:
			var original pb.AnyTx
			if proto.Unmarshal(c.FrostWithdrawCancelTx.OriginalRequestTx, &original) == nil && original.GetTxId() == c.FrostWithdrawCancelTx.WithdrawId {
				if request := original.GetFrostWithdrawRequestTx(); request != nil {
					add(request.Asset, "")
				}
			}
			referenceOnly = true
		case *pb.AnyTx_FutureOrderTx, *pb.AnyTx_FutureOrderCancelTx, *pb.AnyTx_FutureAddMarginTx, *pb.AnyTx_FutureRemoveMarginTx, *pb.AnyTx_WitnessVoteTx, *pb.AnyTx_ArbitrationVoteTx:
			referenceOnly = true
		}
		for _, asset := range activities[tx.GetTxId()] {
			add(asset, "")
		}
		if referenceOnly && len(amounts) == 0 {
			unresolved++
		}
		for asset, amount := range amounts {
			copy := row
			copy.Amount = amount
			groups[asset] = append(groups[asset], copy)
		}
	}
	return groups, unresolved
}

                                                                             
                                                                               
func boundedSummary(value string) string {
	if len(value) > 256 {
		return ""
	}
	return value
}

func summaryAmount(value string) string {
	if len(value) > 256 {
		return ""
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return ""
		}
	}
	return value
}
