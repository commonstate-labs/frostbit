package indexdb

import (
	"encoding/json"
	"fmt"

	"dex/keys"
	"dex/pb"
)

                                                                       
                                                                            
                                                                           
                                                                      
func indexTransferActivity(batch *IndexBatch, manifest *heightManifest, tx *pb.AnyTx, height uint64, txIndex int) error {
	t := tx.GetTransaction()
	if t == nil || t.Base == nil || t.Base.Status != pb.Status_SUCCEED ||
		t.Base.TxId == "" || t.Base.FromAddress == "" || t.To == "" || t.TokenAddress == "" {
		return nil
	}
	write := func(owner, kind, counterparty string) error {
		record := struct {
			Kind   string `json:"kind"`
			Height uint64 `json:"height"`
			TxID   string `json:"tx_id"`
			Amount string `json:"amount"`
			Token  string `json:"token"`
			Ref    string `json:"ref"`
			Note   string `json:"note"`
		}{kind, height, t.Base.TxId, t.Amount, t.TokenAddress, t.Base.TxId, counterparty}
		raw, err := json.Marshal(record)
		if err != nil {
			return err
		}
		                                                                      
		                                                                          
		key := keys.KeyUserActivityHeightPrefix(owner, height) + fmt.Sprintf("transfer_%020d_%s", txIndex, kind)
		kindKey := keys.KeyUserActivityKindIndex(owner, kind, height, t.Base.TxId, 0)
		if err := batch.SetBytes(key, raw); err != nil {
			return err
		}
		if err := batch.Set(kindKey, key); err != nil {
			return err
		}
		manifest.add(key)
		manifest.add(kindKey)
		return nil
	}
	if t.Base.FromAddress == t.To {
		return write(t.To, "TRANSFER_SELF", t.To)
	}
	if err := write(t.Base.FromAddress, "TRANSFER_OUT", t.To); err != nil {
		return err
	}
	return write(t.To, "TRANSFER_IN", t.Base.FromAddress)
}
