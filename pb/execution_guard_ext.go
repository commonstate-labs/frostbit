package pb

import "fmt"

const Local20WitnessStakeWindow uint64 = 60

                                                                               
                                                           
func TxLastValidHeight(tx *AnyTx) uint64 {
	if height := tx.GetBase().GetWalletValidUntilHeight(); height != 0 {
		return height
	}
	if !TxRequiresAccountNonce(tx) {
		return 0
	}
	if height := tx.GetBase().GetTargetHeight(); height != 0 {
		return height
	}
	return tx.GetWitnessStakeTx().GetValidUntilHeight()
}

                                                                             
                                                                           
                                                                            
                             
  
                                                                   
                                                                          
                                                 
func ValidateTxExecutionGuard(tx *AnyTx, blockHeight uint64, blockProposer string) error {
	if until := tx.GetBase().GetWalletValidUntilHeight(); until != 0 {
		if len(tx.GetBase().GetSignature()) != 65 || blockHeight == 0 || blockHeight > until || until-blockHeight >= Local20WitnessStakeWindow {
			return fmt.Errorf("wallet action is outside its authorized block height window")
		}
	}
	if !TxRequiresAccountNonce(tx) {
		return nil
	}
	base := tx.GetBase()
	if base == nil {
		return fmt.Errorf("missing base message")
	}
	if base.TargetHeight != 0 && base.TargetHeight != blockHeight {
		return fmt.Errorf("target_height %d does not match block height %d", base.TargetHeight, blockHeight)
	}
	if base.OnlyProposer != "" && base.OnlyProposer != blockProposer {
		return fmt.Errorf("only_proposer %q does not match block proposer %q", base.OnlyProposer, blockProposer)
	}
	if stake := tx.GetWitnessStakeTx(); stake.GetValidUntilHeight() != 0 || len(stake.GetWalletSignature()) != 0 {
		until := stake.GetValidUntilHeight()
		if len(stake.GetWalletSignature()) != 65 || until == 0 || blockHeight == 0 || blockHeight > until || until-blockHeight >= Local20WitnessStakeWindow {
			return fmt.Errorf("witness registration is outside its authorized block height window")
		}
	}
	return nil
}
