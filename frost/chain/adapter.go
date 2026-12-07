package chain

import (
	"errors"
	"strings"

	"dex/pb"
)

                                                            

const (
	ChainBTC  = "btc"            
	ChainETH  = "eth"             
	ChainBNB  = "bnb"                    
	ChainTRX  = "trx"         
	ChainBASE = "base"        
	ChainARB  = "arb"                 

	                                                                     
	                                          
	MaxWithdrawalsPerBatch = 64

	                                                                           
	                                                                     
	MaxBTCWithdrawalsPerBatch = 256

	                                                                          
	                                                                      
	AccountWithdrawBatchTimeoutBlocks uint64 = 100
	BTCWithdrawBatchTimeoutBlocks            = AccountWithdrawBatchTimeoutBlocks
)

                                     
var SupportedChains = []string{ChainBTC, ChainETH, ChainBNB, ChainTRX, ChainBASE, ChainARB}

                                      
var ErrUnsupportedChain = errors.New("unsupported chain")

                                                      
                                                         
func NormalizeChain(chain string) string {
	normalized := strings.ToLower(strings.TrimSpace(chain))
	switch normalized {
	case "bsc":
		return ChainBNB
	case "arbitrum", "arbitrum-one", "arbitrum_one":
		return ChainARB
	default:
		return normalized
	}
}

                                              
func IsValidChain(chain string) bool {
	normalized := NormalizeChain(chain)
	for _, c := range SupportedChains {
		if c == normalized {
			return true
		}
	}
	return false
}

                                                
                                       
const (
	SignAlgoBTC   = pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340       
	SignAlgoETH   = pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128                     
	SignAlgoTRX   = pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128                                                           
	SignAlgoEVMV4 = pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM                                   
)

                                                                          
func ParseSignAlgo(raw string) pb.SignAlgo {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "SCHNORR_SECP256K1_BIP340", "SIGN_ALGO_SCHNORR_SECP256K1_BIP340":
		return pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340
	case "SCHNORR_ALT_BN128", "SIGN_ALGO_SCHNORR_ALT_BN128":
		return pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128
	case "SCHNORR_SECP256K1_EVM", "SIGN_ALGO_SCHNORR_SECP256K1_EVM":
		return pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM
	case "ECDSA_SECP256K1", "SIGN_ALGO_ECDSA_SECP256K1":
		return pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1
	case "ECDSA_SECP256K1_DEX", "SIGN_ALGO_ECDSA_SECP256K1_DEX":
		return pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX
	case "BLS_BN256_G2", "SIGN_ALGO_BLS_BN256_G2":
		return pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2
	default:
		return pb.SignAlgo_SIGN_ALGO_UNSPECIFIED
	}
}

                                                                
func SignAlgoName(algo pb.SignAlgo) string {
	switch algo {
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340:
		return "SCHNORR_SECP256K1_BIP340"
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128:
		return "SCHNORR_ALT_BN128"
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM:
		return "SCHNORR_SECP256K1_EVM"
	case pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1:
		return "ECDSA_SECP256K1"
	case pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX:
		return "ECDSA_SECP256K1_DEX"
	case pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2:
		return "BLS_BN256_G2"
	default:
		return ""
	}
}

                              
type WithdrawOutput struct {
	WithdrawID string                   
	To         string                
	Amount     string                                       
	Token      string                                                          
	                                                                    
	                                                                           
	BroadcastFee string
}

                                   
type UTXO struct {
	TxID          string                      
	Vout          uint32                
	Amount        uint64                       
	ScriptPubKey  []byte                
	ConfirmHeight uint64                                        
}

                                            
                                                                                                         
type WithdrawTemplateParams struct {
	GuardianPubkey  []byte                                                             
	BTCInputPubkeys [][]byte                                                                               
	Chain           string                       
	Asset           string                          
	VaultID         uint32                      
	KeyEpoch        uint64                          
	WithdrawIDs     []string                                                               
	Outputs         []WithdrawOutput                                                      
	             
	Inputs        []UTXO                                                               
	ChangeAddress string                
	Fee           uint64                                                                       
	ChangeAmount  uint64                                                                        
	                  
	ContractAddr      string                
	MethodID          []byte                
	Payload           []byte                       
	Nonce             uint64                                                                
	AuthorityProtocol uint32
	DexChainID        uint64
	BatchSeq          string                                                       
}

                                    
type TemplateResult struct {
	TemplateHash []byte                                        
	TemplateData []byte                                        
	             
	SigHashes [][]byte                                
}

                          
type SignedPackage struct {
	GuardianSignatures [][]byte
	TemplateHash       []byte                  
	TemplateData       []byte                  
	Signatures         [][]byte                                                    
	RawTx              []byte                                          
}

                                  
                                                                    
type ChainAdapter interface {
	                        
	Chain() string

	                                                                           
	SignAlgo() pb.SignAlgo

	                                                 
	                                                                        
	BuildWithdrawTemplate(params WithdrawTemplateParams) (*TemplateResult, error)

	                                                                    
	                                                
	TemplateHash(templateData []byte) ([]byte, error)

	                                            
	                                                      
	PackageSigned(templateData []byte, signatures [][]byte, guardianSignatures [][]byte) (*SignedPackage, error)

	                                                                        
}

                                         
type ChainAdapterFactory interface {
	                                      
	Adapter(chain string) (ChainAdapter, error)

	                                     
	RegisterAdapter(adapter ChainAdapter)
}

                                                    
type DefaultAdapterFactory struct {
	adapters map[string]ChainAdapter
}

                                                       
func NewDefaultAdapterFactory() *DefaultAdapterFactory {
	return &DefaultAdapterFactory{
		adapters: make(map[string]ChainAdapter),
	}
}

                                      
func (f *DefaultAdapterFactory) Adapter(chain string) (ChainAdapter, error) {
	                  
	normalized := NormalizeChain(chain)
	adapter, ok := f.adapters[normalized]
	if !ok {
		return nil, ErrUnsupportedChain
	}
	return adapter, nil
}

                                     
func (f *DefaultAdapterFactory) RegisterAdapter(adapter ChainAdapter) {
	f.adapters[adapter.Chain()] = adapter
}
