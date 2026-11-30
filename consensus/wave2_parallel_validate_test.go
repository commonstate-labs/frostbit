package consensus

import (
	"dex/assetid"
	"dex/keys"
	"dex/pb"
	"dex/txpool"
	"dex/txverify"
	"dex/utils"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
)

func buildSignedWave2Block(t *testing.T, height uint64, txs []*pb.AnyTx) *pb.Block {
	t.Helper()
	proposerID := utils.GenerateTestIdentity(8100)
	km := utils.NewKeyManager()
	if err := km.InitKey(proposerID.PrivateKeyHex); err != nil {
		t.Fatal(err)
	}
	pub := proposalValidationBLSKey(t, km)
	block := &pb.Block{
		Header: &pb.BlockHeader{
			Height:    height,
			Miner:     keys.KeyNode() + proposerID.Address,
			PublicKey: pub,
			TxsHash:   txpool.ComputeTxsHash(txs),
		},
		Body: txs,
	}
	converted, err := (&ConsensusAdapter{}).DBBlockToConsensus(block)
	if err != nil {
		t.Fatal(err)
	}
	block.BlockHash = converted.Header.ComputeIDForChain(pb.GetDefaultChainID())
	block.MinerSignature, err = signBlockProposal(km, block.BlockHash)
	if err != nil {
		t.Fatal(err)
	}
	return block
}

func signedWave2Transfer(t *testing.T, seed int, nonce uint64) *pb.AnyTx {
	t.Helper()
	sender := utils.GenerateTestIdentity(seed)
	receiver := utils.GenerateTestIdentity(seed + 100000)
	tx := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{
			FromAddress: sender.Address,
			Fee:         "1000",
			Nonce:       nonce,
			ChainId:     pb.GetDefaultChainID(),
		},
		To:           receiver.Address,
		Amount:       "1",
		TokenAddress: assetid.FB,
	}}}
	if _, err := txverify.SignWithPrivateKey(tx, sender.PrivateKeyHex); err != nil {
		t.Fatalf("sign tx seed=%d: %v", seed, err)
	}
	return tx
}

func serialLightweightValidateBlockForTest(block *pb.Block) error {
	if block == nil || block.Header == nil {
		return fmt.Errorf("nil block or header")
	}
	chainID := pb.GetDefaultChainID()
	minerAddr := keys.MinerAddress(block.Header.Miner)
	seen := make(map[string]struct{}, len(block.Body))
	for i, tx := range block.Body {
		if tx == nil {
			continue
		}
		if tx.GetTransaction() == nil {
			return fmt.Errorf("tx %d has invalid structure: unsupported", i)
		}
		if err := pb.ValidateTxExecutionGuard(tx, block.Header.Height, minerAddr); err != nil {
			return fmt.Errorf("tx %d execution guard rejected: %v", i, err)
		}
		if base := tx.GetBase(); base != nil && base.TxId != "" {
			if _, ok := seen[base.TxId]; ok {
				return fmt.Errorf("duplicate tx_id in block: %s", base.TxId)
			}
			seen[base.TxId] = struct{}{}
		}
		if chainID != 0 {
			if err := txverify.VerifyAtHeight(tx, chainID, block.Header.Height); err != nil {
				return fmt.Errorf("tx %d rejected: %v", i, err)
			}
		}
	}
	return validateBlockProposerSignature(block)
}

func TestWave2LightweightValidateParallelBoundariesAndDeterminism(t *testing.T) {
	prevChainID := pb.GetDefaultChainID()
	pb.SetDefaultChainID(50120)
	t.Cleanup(func() { pb.SetDefaultChainID(prevChainID) })

	store := &RealBlockStore{}
	const height = uint64(50)

	                                                                                                 
	baseTxs := make([]*pb.AnyTx, 256)
	for i := range baseTxs {
		baseTxs[i] = signedWave2Transfer(t, 9000+i, uint64(i+1))
	}
	for _, n := range []int{63, 64, 65, 256} {
		blk := buildSignedWave2Block(t, height, baseTxs[:n])
		if err := store.lightweightValidateBlock(blk); err != nil {
			t.Fatalf("valid block n=%d rejected: %v", n, err)
		}
		                                                      
		if err := store.lightweightValidateBlock(blk); err != nil {
			t.Fatalf("cached valid block n=%d rejected: %v", n, err)
		}
	}

	                                                                     
	{
		txs := make([]*pb.AnyTx, 128)
		for i := range txs {
			txs[i] = proto.Clone(baseTxs[i]).(*pb.AnyTx)
		}
		txs[12].GetBase().Signature = []byte("corrupted-signature")
		txs[12].GetBase().TxId = txs[12].GetBase().TxId + "-bad12"
		txs[100] = proto.Clone(txs[5]).(*pb.AnyTx)                           
		blk := buildSignedWave2Block(t, height, txs)
		wantErr := serialLightweightValidateBlockForTest(blk)
		gotErr := store.lightweightValidateBlock(blk)
		if gotErr == nil || wantErr == nil || gotErr.Error() != wantErr.Error() {
			t.Fatalf("low-sig vs high-dup mismatch:\ngot:  %v\nwant: %v", gotErr, wantErr)
		}
		if !strings.HasPrefix(gotErr.Error(), "tx 12 rejected:") {
			t.Fatalf("expected tx 12 rejected, got %v", gotErr)
		}
	}

	                                                                     
	{
		txs := make([]*pb.AnyTx, 128)
		for i := range txs {
			txs[i] = proto.Clone(baseTxs[i]).(*pb.AnyTx)
		}
		txs[20] = proto.Clone(txs[3]).(*pb.AnyTx)                   
		txs[95].GetBase().Signature = []byte("corrupted-signature")
		txs[95].GetBase().TxId = txs[95].GetBase().TxId + "-bad95"
		blk := buildSignedWave2Block(t, height, txs)
		wantErr := serialLightweightValidateBlockForTest(blk)
		gotErr := store.lightweightValidateBlock(blk)
		if gotErr == nil || wantErr == nil || gotErr.Error() != wantErr.Error() {
			t.Fatalf("low-dup vs high-sig mismatch:\ngot:  %v\nwant: %v", gotErr, wantErr)
		}
		if !strings.HasPrefix(gotErr.Error(), "duplicate tx_id in block:") {
			t.Fatalf("expected duplicate error, got %v", gotErr)
		}
	}

	                                                                                          
	{
		txs := make([]*pb.AnyTx, 192)
		for i := range txs {
			txs[i] = proto.Clone(baseTxs[i]).(*pb.AnyTx)
		}
		for _, badIdx := range []int{17, 73, 141, 188} {
			txs[badIdx].GetBase().Signature = []byte("corrupted")
			txs[badIdx].GetBase().TxId = fmt.Sprintf("%s-corrupt-%d", txs[badIdx].GetBase().TxId, badIdx)
		}
		txs[5] = nil                                                
		blk := buildSignedWave2Block(t, height, txs)
		wantErr := serialLightweightValidateBlockForTest(blk)
		for iter := 0; iter < 20; iter++ {
			gotErr := store.lightweightValidateBlock(blk)
			if gotErr == nil || wantErr == nil || gotErr.Error() != wantErr.Error() {
				t.Fatalf("iter %d smallest-index error mismatch:\ngot:  %v\nwant: %v", iter, gotErr, wantErr)
			}
			if !strings.HasPrefix(gotErr.Error(), "tx 17 rejected:") {
				t.Fatalf("iter %d expected tx 17 rejected, got %v", iter, gotErr)
			}
		}
	}

	                                                                      
	{
		txs := make([]*pb.AnyTx, 96)
		for i := range txs {
			txs[i] = proto.Clone(baseTxs[i]).(*pb.AnyTx)
		}
		txs[10].GetBase().TargetHeight = height + 99
		txs[80].GetBase().Signature = []byte("corrupted")
		txs[80].GetBase().TxId = txs[80].GetBase().TxId + "-bad80"
		blk := buildSignedWave2Block(t, height, txs)
		wantErr := serialLightweightValidateBlockForTest(blk)
		gotErr := store.lightweightValidateBlock(blk)
		if gotErr == nil || wantErr == nil || gotErr.Error() != wantErr.Error() {
			t.Fatalf("guard vs high-sig mismatch:\ngot:  %v\nwant: %v", gotErr, wantErr)
		}
		if !strings.HasPrefix(gotErr.Error(), "tx 10 execution guard rejected:") {
			t.Fatalf("expected tx 10 guard error, got %v", gotErr)
		}
	}
}
