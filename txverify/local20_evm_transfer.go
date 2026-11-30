package txverify

import (
	"bytes"
	"dex/assetid"
	"dex/pb"
	"dex/protocol"
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/core/types"
	"google.golang.org/protobuf/proto"
)

const (
	Local20EVMChainID      = protocol.Local20ChainID
	Local20EVMGasUsed      = 25_000
	Local20EVMMaxGas       = 30_000_000
	Local20EVMBaseGasPrice = 400_000_000
	Local20EVMWeiPerFBUnit = 10_000_000_000
)

                                                                               
                                                                               
                                                                  
func ProjectLocal20EVMTransfer(raw []byte, expectedChainID uint64) (*pb.AnyTx, error) {
	return projectLocal20EVMTransfer(raw, expectedChainID, false)
}

                                                                            
                                                                        
func ProjectLocal20EVMTransferAtHeight(raw []byte, expectedChainID, blockHeight uint64) (*pb.AnyTx, error) {
	return projectLocal20EVMTransfer(raw, expectedChainID, protocol.UseHistoricalLocal20EVMFee(expectedChainID, blockHeight))
}

func projectLocal20EVMTransfer(raw []byte, expectedChainID uint64, historicalFees bool) (*pb.AnyTx, error) {
	if !protocol.ExternalWalletActive(expectedChainID) {
		return nil, fmt.Errorf("EVM transfers are not active for chain %d", expectedChainID)
	}
	if len(raw) == 0 || len(raw) > pb.MaxLocal20EVMRawTxSize {
		return nil, fmt.Errorf("invalid EVM transfer size")
	}
	var signed types.Transaction
	if err := signed.UnmarshalBinary(raw); err != nil {
		return nil, fmt.Errorf("invalid signed EVM transaction: %w", err)
	}
	if signed.Type() != types.LegacyTxType && signed.Type() != types.DynamicFeeTxType {
		return nil, fmt.Errorf("Local20 supports EIP-155 and EIP-1559 native transfers")
	}
	chainID := signed.ChainId()
	if !signed.Protected() || !chainID.IsUint64() || chainID.Uint64() != expectedChainID {
		return nil, fmt.Errorf("EVM signature must bind Local20 chain %d", expectedChainID)
	}
	encoded, err := signed.MarshalBinary()
	if err != nil || !bytes.Equal(encoded, raw) {
		return nil, fmt.Errorf("noncanonical signed EVM transaction")
	}
	to := signed.To()
	if to == nil || len(signed.Data()) != 0 || len(signed.AccessList()) != 0 {
		return nil, fmt.Errorf("Local20 supports only FB transfers to an address with empty data and access list")
	}
	if err := validateLocal20EVMGasLimit(signed.Gas(), historicalFees); err != nil {
		return nil, err
	}
	if signed.Nonce() == ^uint64(0) {
		return nil, fmt.Errorf("EVM transfer nonce cannot advance")
	}

	amountWei := signed.Value()
	if amountWei.Sign() <= 0 || amountWei.BitLen() > 256 {
		return nil, fmt.Errorf("EVM transfer amount must be a positive uint256")
	}
	var amount, remainder big.Int
	amount.QuoRem(amountWei, big.NewInt(Local20EVMWeiPerFBUnit), &remainder)
	if remainder.Sign() != 0 {
		return nil, fmt.Errorf("FB supports at most eight decimal places")
	}
	fee, err := local20EVMFee(&signed, historicalFees)
	if err != nil {
		return nil, err
	}
	from, err := types.Sender(types.NewLondonSigner(chainID), &signed)
	if err != nil {
		return nil, fmt.Errorf("invalid EVM signature: %w", err)
	}
	return &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{
			TxId:        signed.Hash().Hex(),
			FromAddress: strings.ToLower(from.Hex()),
			Fee:         fee.String(),
			Nonce:       signed.Nonce(),
			ChainId:     expectedChainID,
		},
		To:           strings.ToLower(to.Hex()),
		TokenAddress: assetid.FB,
		Amount:       amount.String(),
		EvmRawTx:     bytes.Clone(raw),
	}}}, nil
}

func validateLocal20EVMGasLimit(gas uint64, historicalFees bool) error {
	minimumGas := uint64(Local20EVMGasUsed)
	if historicalFees {
		minimumGas = 21_000
	}
	if gas < minimumGas || gas > Local20EVMMaxGas {
		return fmt.Errorf("EVM transfer gas limit must be within %d..%d", minimumGas, Local20EVMMaxGas)
	}
	return nil
}

                                                                           
                                                                        
                                                                                  
func ValidateAdmittedLocal20EVMFeeAtHeight(tx *pb.Transaction, blockHeight uint64) error {
	if tx == nil || tx.Base == nil {
		return fmt.Errorf("missing admitted EVM transfer")
	}
	if !protocol.ExternalWalletActive(tx.Base.ChainId) {
		return fmt.Errorf("EVM transfers are not active for chain %d", tx.Base.ChainId)
	}
	var signed types.Transaction
	if err := signed.UnmarshalBinary(tx.EvmRawTx); err != nil {
		return fmt.Errorf("invalid admitted EVM transfer: %w", err)
	}
	historicalFees := protocol.UseHistoricalLocal20EVMFee(tx.Base.ChainId, blockHeight)
	if err := validateLocal20EVMGasLimit(signed.Gas(), historicalFees); err != nil {
		return err
	}
	fee, err := local20EVMFee(&signed, historicalFees)
	if err != nil {
		return err
	}
	if tx.Base.Fee != fee.String() {
		return fmt.Errorf("admitted EVM transfer fee does not match proposal height")
	}
	return nil
}

func local20EVMFee(signed *types.Transaction, historicalFees bool) (*big.Int, error) {
	gasUsed, baseGasPrice := int64(Local20EVMGasUsed), int64(Local20EVMBaseGasPrice)
	if historicalFees {
		gasUsed, baseGasPrice = 21_000, 480_000_000
	}
	                                                                     
	price := signed.GasFeeCap()
	minimum := big.NewInt(baseGasPrice)
	if price.Cmp(minimum) < 0 || price.BitLen() > 256 {
		return nil, fmt.Errorf("EVM gas price cap must be a uint256 of at least %d wei/gas", baseGasPrice)
	}
	if signed.Type() == types.DynamicFeeTxType {
		tip := signed.GasTipCap()
		if tip.Sign() < 0 || tip.Cmp(price) > 0 {
			return nil, fmt.Errorf("EVM priority fee exceeds the signed gas price cap")
		}
		if withTip := new(big.Int).Add(minimum, tip); withTip.Cmp(price) < 0 {
			price = withTip
		}
	}
	if historicalFees {
		                                                                   
		step := big.NewInt(10_000_000)
		price.Sub(price, new(big.Int).Mod(price, step))
	}
	                                                                        
	fee := price.Mul(price, big.NewInt(gasUsed))
	fee.Quo(fee, big.NewInt(Local20EVMWeiPerFBUnit))
	if fee.Cmp(big.NewInt(protocol.MinRuntimeFeeRaw)) < 0 || fee.BitLen() > 256 {
		return nil, fmt.Errorf("EVM transfer fee outside native FB fee range")
	}
	return fee, nil
}

func verifyLocal20EVMTransfer(tx *pb.AnyTx, raw []byte, expectedChainID uint64, historicalFees bool) error {
	projected, err := projectLocal20EVMTransfer(raw, expectedChainID, historicalFees)
	if err != nil {
		return err
	}
	base, projectedBase := tx.GetBase(), projected.GetBase()
	                                                                          
	                                                                           
	projectedBase.Status = base.Status
	projectedBase.ExecutedHeight = base.ExecutedHeight
	projectedBase.StatusText = base.StatusText
	if !proto.Equal(tx, projected) {
		return fmt.Errorf("EVM transfer envelope does not match the signed transaction")
	}
	return nil
}
