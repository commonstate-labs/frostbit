package vm

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strings"

	"dex/keys"
	"dex/pb"
	"dex/queryevents"
	"google.golang.org/protobuf/proto"
)

                                                                              
                                                                             
func projectObserverFacts(block *pb.Block, diff []WriteOp, receiptSets [][]*Receipt, put readModelPut) error {
	emit := func(key string, value any) error {
		raw, err := json.Marshal(value)
		if err == nil {
			put(key, raw, pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED)
		}
		return err
	}
	var activeSpotMarkets, activeFutureMarkets map[string]struct{}
	for _, receipts := range receiptSets {
		for i, r := range receipts {
			if r == nil {
				continue
			}
			if i < len(block.Body) && r.Status == "SUCCEED" && block.Body[i].GetTxId() == r.TxID {
				tx := block.Body[i]
				switch {
				case tx.GetOrderTx() != nil:
					activeSpotMarkets = collectCrossOwnerMarkets(activeSpotMarkets, r.Events)
				case tx.GetFutureOrderTx() != nil:
					activeFutureMarkets = collectCrossOwnerMarkets(activeFutureMarkets, r.Events)
				}
			}
			fee := r.observedFeeCharged
			if fee == "" {
				fee = r.Fee
			}
			if err := emit(fmt.Sprintf("%s%020d", queryevents.ReceiptPrefix, i), queryevents.Receipt{TxID: r.TxID, Index: i, Status: r.Status, Error: r.Error, Fee: fee}); err != nil {
				return err
			}
		}
	}
	for pair := range activeSpotMarkets {
		put(queryevents.SpotMarketFillPrefix+pair, []byte{1}, pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED)
	}
	for pair := range activeFutureMarkets {
		put(queryevents.FutureMarketFillPrefix+pair, []byte{1}, pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED)
	}
	                                                                          
	                                                                           
	                                                                      
	withdrawOld := make(map[string][]byte)
	for _, op := range diff {
		if strings.HasPrefix(op.Key, keys.KeyFrostWithdraw("")) {
			withdrawOld[op.Key] = op.OldValue
		}
	}
	for _, op := range diff {
		if op.Del {
			continue
		}
		if strings.HasPrefix(op.Key, keys.KeyFrostWithdraw("")) || strings.HasPrefix(op.Key, keys.KeyArchiveFrostWithdraw("")) || strings.HasPrefix(op.Key, keys.KeyFrostPermanentWithdraw("")) {
			var current, old pb.FrostWithdrawState
			if proto.Unmarshal(op.Value, &current) != nil || current.WithdrawId == "" || (op.Key != keys.KeyFrostWithdraw(current.WithdrawId) && op.Key != keys.KeyArchiveFrostWithdraw(current.WithdrawId) && op.Key != keys.KeyFrostPermanentWithdraw(current.WithdrawId)) {
				continue
			}
			oldValue := op.OldValue
			if previous, ok := withdrawOld[keys.KeyFrostWithdraw(current.WithdrawId)]; ok {
				oldValue = previous
			}
			_ = proto.Unmarshal(oldValue, &old)
			event := queryevents.Event{Owner: current.Requester, Kind: "WITHDRAW_PROGRESS", Height: block.Header.Height, TxID: current.TxId, Token: current.Asset, Ref: current.WithdrawId, Note: current.Status}
			if current.Status != old.Status || current.BtcSignedAmount != old.BtcSignedAmount || current.BtcClaimedAmount != old.BtcClaimedAmount {
				if err := emit(queryevents.StateEventPrefix+"withdraw/"+current.WithdrawId, event); err != nil {
					return err
				}
			}
			refunded, _ := new(big.Int).SetString(current.BtcRefundedAmount, 10)
			was, _ := new(big.Int).SetString(old.BtcRefundedAmount, 10)
			if refunded == nil {
				refunded = new(big.Int)
			}
			if was == nil {
				was = new(big.Int)
			}
			refunded.Sub(refunded, was)
			if current.Status == "CANCELLED" && old.Status != "CANCELLED" && current.BtcProtocolVersion != 3 {
				refunded.SetInt64(0)
				amount := current.GrossAmount
				if amount == "" {
					amount = current.Amount
				}
				if _, ok := refunded.SetString(amount, 10); !ok {
					refunded.SetInt64(0)
				}
			}
			if refunded.Sign() > 0 {
				event.Kind, event.Amount, event.TxID = "WITHDRAW_REFUND", refunded.String(), current.CancelTxId
				if err := emit(queryevents.StateEventPrefix+"refund/"+current.WithdrawId, event); err != nil {
					return err
				}
			}
		}
		if strings.HasPrefix(op.Key, keys.KeyRechargeRequestPrefix()) {
			var current, old pb.RechargeRequest
			if proto.Unmarshal(op.Value, &current) != nil || current.RequestId == "" || op.Key != keys.KeyRechargeRequest(current.RequestId) {
				continue
			}
			_ = proto.Unmarshal(op.OldValue, &old)
			if len(op.OldValue) > 0 && current.Status == old.Status {
				continue
			}
			                                                             
			if current.Status == pb.RechargeRequestStatus_RECHARGE_FINALIZED || current.Status == pb.RechargeRequestStatus_RECHARGE_REJECTED {
				continue
			}
			for _, owner := range []string{current.ReceiverAddress, current.RequesterAddress} {
				e := queryevents.Event{Owner: owner, Kind: "DEPOSIT_PROGRESS", Height: block.Header.Height, TxID: current.RequestId, Ref: current.RequestId, Token: current.TokenAddress, Note: current.Status.String()}
				if err := emit(queryevents.StateEventPrefix+"deposit/"+current.RequestId+"/"+owner, e); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func collectCrossOwnerMarkets(markets map[string]struct{}, events []Event) map[string]struct{} {
	for _, event := range events {
		if event.Kind != EventOrderMatched {
			continue
		}
		pair, maker, taker := event.Payload["pair"], event.Payload["maker"], event.Payload["taker"]
		if pair == "" || maker == "" || taker == "" || maker == taker {
			continue
		}
		if markets == nil {
			markets = make(map[string]struct{})
		}
		markets[pair] = struct{}{}
	}
	return markets
}
