package consensus

import (
	"fmt"

	"dex/pb"
	"dex/protocol"
	"dex/utils"
)

const (
	blockProposerSignatureDomain   = "dex/block-proposer/v1"
	blockProposerSignatureDomainV2 = "dex/block-proposer/v2"
)

func blockProposerSignatureMessage(chainID uint64, blockID string) string {
	return fmt.Sprintf("%s\x00%d\x00%s", blockProposerSignatureDomain, chainID, blockID)
}

func blockProposerSignatureMessageV2(chainID uint64, blockID string) string {
	return fmt.Sprintf("%s\x00%d\x00%s", blockProposerSignatureDomainV2, chainID, blockID)
}

func signBlockProposal(signer *utils.KeyManager, blockID string) ([]byte, error) {
	return signBlockProposalAtHeight(signer, 0, blockID)
}

func signBlockProposalAtHeight(signer *utils.KeyManager, height uint64, blockID string) ([]byte, error) {
	if blockID == "" {
		return nil, fmt.Errorf("empty block ID")
	}
	chainID := pb.GetDefaultChainID()
	if protocol.BLS12381BlockCryptoActive(chainID, height) {
		signature, err := signer.SignBLS12381([]byte(blockProposerSignatureMessageV2(chainID, blockID)), utils.DSTBLS12381BlockProposer)
		if err != nil {
			return nil, fmt.Errorf("sign block proposal (BLS12-381): %w", err)
		}
		return signature, nil
	}
	signature, err := signer.SignBLS([]byte(blockProposerSignatureMessage(chainID, blockID)))
	if err != nil {
		return nil, fmt.Errorf("sign block proposal: %w", err)
	}
	return signature, nil                                               
}

                                                                            
                                                                        
                                                                               
                                                                             
                                                                              
                                                                                 
                                                             
                                      
func validateBlockProposerSignature(block *pb.Block) error {
	if block == nil || block.Header == nil {
		return fmt.Errorf("block is missing header")
	}
	if block.Header.Height == 0 {
		return nil
	}
	if block.BlockHash == "" {
		return fmt.Errorf("block is missing block ID")
	}
	if len(block.MinerSignature) == 0 {
		return fmt.Errorf("block is missing proposer signature")
	}
	                                                                             
	                                                                       
	                                                                    
	if err := ValidateBlockCommitment(block); err != nil {
		return fmt.Errorf("validate block commitment before proposer signature: %w", err)
	}

	consensusBlock, err := (&ConsensusAdapter{}).DBBlockToConsensus(block)
	if err != nil {
		return fmt.Errorf("decode block proposer: %w", err)
	}
	if err := validateHeaderMinerBinding(consensusBlock.Header); err != nil {
		return fmt.Errorf("validate block proposer identity: %w", err)
	}
	if len(consensusBlock.Header.PublicKey) == 0 {
		return fmt.Errorf("block is missing proposer public key")
	}
	chainID := pb.GetDefaultChainID()
	                                                                                                       
	if protocol.BLS12381BlockCryptoActive(chainID, block.Header.Height) {
		if err := utils.BLS12381Verify(
			consensusBlock.Header.PublicKey,
			[]byte(blockProposerSignatureMessageV2(chainID, block.BlockHash)),
			block.MinerSignature,
			utils.DSTBLS12381BlockProposer,
		); err != nil {
			return fmt.Errorf("invalid block proposer signature: %w", err)
		}
		return nil
	}
	publicKey, err := utils.DeserializePublicKey(consensusBlock.Header.PublicKey)
	if err != nil {
		return fmt.Errorf("decode block header key: %w", err)
	}
	if err := utils.BLSVerifySignature(
		publicKey,
		blockProposerSignatureMessage(chainID, block.BlockHash),
		block.MinerSignature,
	); err != nil {
		return fmt.Errorf("invalid block proposer signature: %w", err)
	}
	return nil
}
