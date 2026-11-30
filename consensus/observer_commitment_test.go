package consensus

import (
	"testing"

	"dex/db"
	"dex/keys"
	"dex/pb"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestObserverCommitmentMatchesConsensusAdmission(t *testing.T) {
	chainID := pb.GetDefaultChainID()
	for _, miner := range []string{"0x123", keys.KeyNode() + "0x123"} {
		t.Run(miner, func(t *testing.T) {
			block := commitmentTestBlock(t, commitmentTestTx("tx-A"), commitmentTestTx("tx-B"))
			block.Header.Miner = miner
			block.Header.OnlineReports = []uint32{3}
			header, err := (&ConsensusAdapter{}).DBBlockToConsensus(block)
			require.NoError(t, err)
			block.BlockHash = header.Header.ComputeIDForChain(chainID)
			model := &pb.BlockReadModel{SchemaVersion: pb.BlockReadModelSchemaVersion,
				Height: block.Header.Height, BlockId: block.BlockHash, ParentId: block.Header.PrevBlockHash}
			require.NoError(t, pb.SealBlockReadModel(model))
			bundle := &pb.GetBlockResponse{Block: block, ReadModel: model}
			require.NoError(t, ValidateBlockCommitment(block))
			require.NoError(t, db.ValidateObserverBlock(chainID, bundle))

			for _, tc := range []struct {
				name   string
				mutate func(*pb.Block)
			}{
				{"height", func(b *pb.Block) { b.Header.Height++ }},
				{"parent", func(b *pb.Block) { b.Header.PrevBlockHash += "x" }},
				{"timestamp", func(b *pb.Block) { b.Header.Timestamp++ }},
				{"state_root", func(b *pb.Block) { b.Header.StateRoot[31] ^= 1 }},
				{"txs_hash", func(b *pb.Block) { b.Header.TxsHash = "" }},
				{"miner", func(b *pb.Block) { b.Header.Miner = "changed" }},
				{"window", func(b *pb.Block) { b.Header.Window++ }},
				{"vrf_proof", func(b *pb.Block) { b.Header.VrfProof[0] ^= 1 }},
				{"vrf_output", func(b *pb.Block) { b.Header.VrfOutput[0] ^= 1 }},
				{"public_key", func(b *pb.Block) { b.Header.PublicKey[0] ^= 1 }},
				{"offline", func(b *pb.Block) { b.Header.OfflineReports = nil }},
				{"sampled", func(b *pb.Block) { b.Header.SampledReports = nil }},
				{"online", func(b *pb.Block) { b.Header.OnlineReports = nil }},
				{"ordered_body", func(b *pb.Block) { b.Body[0], b.Body[1] = b.Body[1], b.Body[0] }},
				{"missing_tx", func(b *pb.Block) { b.Body = b.Body[:1] }},
				{"empty_id", func(b *pb.Block) { b.Body[1].GetBase().TxId = "" }},
			} {
				t.Run(tc.name, func(t *testing.T) {
					changed := proto.Clone(bundle).(*pb.GetBlockResponse)
					tc.mutate(changed.Block)
					require.Error(t, ValidateBlockCommitment(changed.Block))
					require.Error(t, db.ValidateObserverBlock(chainID, changed))
				})
			}
			t.Run("other_chain", func(t *testing.T) {
				other := proto.Clone(bundle).(*pb.GetBlockResponse)
				other.Block.BlockHash = header.Header.ComputeIDForChain(chainID + 1)
				other.ReadModel.BlockId = other.Block.BlockHash
				require.NoError(t, pb.SealBlockReadModel(other.ReadModel))
				require.Error(t, ValidateBlockCommitment(other.Block))
				require.Error(t, db.ValidateObserverBlock(chainID, other))
				require.NoError(t, db.ValidateObserverBlock(chainID+1, other))
			})
			t.Run("model_identity", func(t *testing.T) {
				other := proto.Clone(bundle).(*pb.GetBlockResponse)
				other.ReadModel.ParentId = "another-parent"
				require.NoError(t, pb.SealBlockReadModel(other.ReadModel))
				require.NoError(t, ValidateBlockCommitment(other.Block))
				require.Error(t, db.ValidateObserverBlock(chainID, other))
			})
		})
	}
}
