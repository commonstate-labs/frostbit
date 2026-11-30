package consensus

import (
	"fmt"
	"math/big"
	"testing"

	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/txpool"
	"dex/txverify"
	"dex/utils"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

func TestLightweightValidateBlockUsesLocal20FeeHeight(t *testing.T) {
	previousChainID := pb.GetDefaultChainID()
	pb.SetDefaultChainID(protocol.Local20ChainID)
	t.Cleanup(func() { pb.SetDefaultChainID(previousChainID) })

	sender, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	receiver := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")
	signed, err := types.SignNewTx(sender, types.NewEIP155Signer(big.NewInt(protocol.Local20ChainID)), &types.LegacyTx{
		To: &receiver, Gas: 25_000, GasPrice: big.NewInt(480_000_000), Value: big.NewInt(10_000_000_000),
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := signed.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	proposer := utils.GenerateTestIdentity(7011)
	keyManager := utils.NewKeyManager()
	if err := keyManager.InitKey(proposer.PrivateKeyHex); err != nil {
		t.Fatal(err)
	}
	publicKey := proposalValidationBLSKey(t, keyManager)

	for _, tc := range []struct {
		name   string
		height uint64
		fee    string
		valid  bool
	}{
		{name: "historical block", height: protocol.Local20EVMFeeActivationHeight - 1, fee: "1008", valid: true},
		{name: "current block", height: protocol.Local20EVMFeeActivationHeight, fee: "1200", valid: true},
		{name: "historical fee at activation", height: protocol.Local20EVMFeeActivationHeight, fee: "1008"},
		{name: "current fee before activation", height: protocol.Local20EVMFeeActivationHeight - 1, fee: "1200"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := txverify.ProjectLocal20EVMTransfer(raw, protocol.Local20ChainID)
			if err != nil {
				t.Fatal(err)
			}
			tx.GetBase().Fee = tc.fee
			                                                                    
			tx.GetBase().ExecutedHeight = protocol.Local20EVMFeeActivationHeight + 100
			block := &pb.Block{
				Header: &pb.BlockHeader{Height: tc.height, Miner: keys.KeyNode() + proposer.Address,
					PublicKey: publicKey, TxsHash: txpool.ComputeTxsHash([]*pb.AnyTx{tx})},
				Body: []*pb.AnyTx{tx},
			}
			converted, err := (&ConsensusAdapter{}).DBBlockToConsensus(block)
			if err != nil {
				t.Fatal(err)
			}
			block.BlockHash = converted.Header.ComputeIDForChain(protocol.Local20ChainID)
			block.MinerSignature, err = signBlockProposal(keyManager, block.BlockHash)
			if err != nil {
				t.Fatal(err)
			}
			err = (&RealBlockStore{}).lightweightValidateBlock(block)
			if (err == nil) != tc.valid {
				t.Fatalf("block validity=%v, want %v: %v", err == nil, tc.valid, err)
			}
		})
	}
	t.Run("pending historical fee is removed at activation", func(t *testing.T) {
		proposer, pool := newPrivateProposerHarness(t, 4)
		pb.SetDefaultChainID(protocol.Local20ChainID)
		tx, err := txverify.ProjectLocal20EVMTransferAtHeight(raw, protocol.Local20ChainID, protocol.Local20EVMFeeActivationHeight-1)
		if err != nil {
			t.Fatal(err)
		}
		storePrivateTestTx(t, pool, proposer.dbManager, tx)
		if live := proposer.pruneExpiredProposalCandidates([]*pb.AnyTx{tx}, protocol.Local20EVMFeeActivationHeight-1); len(live) != 1 {
			t.Fatal("historical fee removed before activation")
		}
		if live := proposer.pruneExpiredProposalCandidates([]*pb.AnyTx{tx}, protocol.Local20EVMFeeActivationHeight); len(live) != 0 {
			t.Fatal("historical fee remained in activation proposal")
		}
		if pool.HasTransaction(tx.GetTxId()) {
			t.Fatal("historical fee remained in transaction pool")
		}
	})
}

func BenchmarkPruneLocal20EVMCandidates(b *testing.B) {
	previousChainID := pb.GetDefaultChainID()
	pb.SetDefaultChainID(protocol.Local20ChainID)
	b.Cleanup(func() { pb.SetDefaultChainID(previousChainID) })
	key, err := crypto.GenerateKey()
	if err != nil {
		b.Fatal(err)
	}
	receiver := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")
	candidates := make([]*pb.AnyTx, 6000)
	for i := range candidates {
		signed, err := types.SignNewTx(key, types.NewEIP155Signer(big.NewInt(protocol.Local20ChainID)), &types.LegacyTx{
			Nonce: uint64(i), To: &receiver, Gas: 25_000, GasPrice: big.NewInt(400_000_000), Value: big.NewInt(10_000_000_000),
		})
		if err != nil {
			b.Fatal(err)
		}
		raw, err := signed.MarshalBinary()
		if err != nil {
			b.Fatal(err)
		}
		candidates[i], err = txverify.ProjectLocal20EVMTransfer(raw, protocol.Local20ChainID)
		if err != nil {
			b.Fatal(err)
		}
	}
	proposer := &RealBlockProposer{}
	for _, count := range []int{4999, 5000, 5001, 6000} {
		b.Run(fmt.Sprintf("candidates_%d", count), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if got := proposer.pruneExpiredProposalCandidates(candidates[:count], protocol.Local20EVMFeeActivationHeight); len(got) != count {
					b.Fatal("valid candidate was removed")
				}
			}
		})
	}
}
