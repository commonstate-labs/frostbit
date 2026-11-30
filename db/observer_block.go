package db

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"dex/keys"
	"dex/pb"
	"dex/types"
)

                                                                            
                                                                    
func ValidateObserverBlock(chainID uint64, bundle *pb.GetBlockResponse) error {
	if bundle == nil || bundle.Error != "" || bundle.Block == nil || bundle.Block.Header == nil {
		return fmt.Errorf("missing history block or error response")
	}
	b := bundle.Block
	h := b.Header
	if h.Height == 0 || b.BlockHash == "" {
		return fmt.Errorf("history requires a non-genesis block")
	}
	acc := sha256.Sum256(nil)
	for i, tx := range b.Body {
		if tx == nil || tx.GetTxId() == "" {
			return fmt.Errorf("history tx %d has no canonical ID", i)
		}
		hash := sha256.New()
		hash.Write(acc[:])
		hash.Write([]byte(tx.GetTxId()))
		copy(acc[:], hash.Sum(nil))
	}
	if h.TxsHash != hex.EncodeToString(acc[:]) {
		return fmt.Errorf("history txs_hash mismatch")
	}
	proposer := strings.TrimPrefix(h.Miner, keys.KeyNode())
	header := types.BlockHeader{
		Height: h.Height, ParentID: h.PrevBlockHash, Timestamp: h.Timestamp,
		StateRoot: string(h.StateRoot), TxHash: h.TxsHash, Proposer: proposer,
		Miner: h.Miner, Window: int(h.Window), VRFProof: h.VrfProof,
		VRFOutput: h.VrfOutput, PublicKey: h.PublicKey, OfflineReports: h.OfflineReports,
		SampledReports: h.SampledReports, OnlineReports: h.OnlineReports,
	}
	if b.BlockHash != header.ComputeIDForChain(chainID) {
		return fmt.Errorf("history block commitment mismatch")
	}
	if err := pb.VerifyBlockReadModel(bundle.ReadModel, h.Height, b.BlockHash); err != nil {
		return err
	}
	if bundle.ReadModel.ParentId != h.PrevBlockHash {
		return fmt.Errorf("history read model parent mismatch")
	}
	return nil
}
