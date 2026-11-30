package txverify

import (
	"bytes"
	"dex/pb"
	"dex/protocol"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"google.golang.org/protobuf/proto"
)

const (
	local20WitnessVersion = "1"
	local20WitnessType    = "RegisterWitness"
)

var (
	walletDomainTypeHash = crypto.Keccak256([]byte("EIP712Domain(string name,string version,uint256 chainId)"))
	walletDomainVerHash  = crypto.Keccak256([]byte(local20WitnessVersion))
	walletDomainHashes   = map[uint64]common.Hash{
		protocol.Local20ChainID:    computeWalletDomainHash(protocol.Local20ChainID),
		protocol.ProductionChainID: computeWalletDomainHash(protocol.ProductionChainID),
	}
	local20WitnessTypeHash = crypto.Keccak256Hash([]byte("RegisterWitness(address account,string stakeFB,string feeFB,uint64 nonce,uint64 validUntilHeight)"))
)

func computeWalletDomainHash(chainID uint64) common.Hash {
	name, ok := protocol.ExternalWalletNetworkName(chainID)
	if !ok {
		panic(fmt.Sprintf("unsupported external wallet chain %d", chainID))
	}
	return crypto.Keccak256Hash(
		walletDomainTypeHash,
		crypto.Keccak256([]byte(name)),
		walletDomainVerHash,
		common.BigToHash(new(big.Int).SetUint64(chainID)).Bytes(),
	)
}

func walletDomainHash(chainID uint64) (common.Hash, error) {
	if h, ok := walletDomainHashes[chainID]; ok {
		return h, nil
	}
	return common.Hash{}, fmt.Errorf("wallet EIP-712 domain is not active for chain %d", chainID)
}

                                                                                        
type Local20WitnessStakeIntent struct {
	Account          string `json:"account"`
	Amount           string `json:"amount"`
	Fee              string `json:"fee"`
	Nonce            string `json:"nonce"`
	ValidUntilHeight string `json:"valid_until_height"`
}

type witnessTypedField struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type witnessTypedDomain struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	ChainID uint64 `json:"chainId"`
}

type witnessTypedMessage struct {
	Account          string `json:"account"`
	StakeFB          string `json:"stakeFB"`
	FeeFB            string `json:"feeFB"`
	Nonce            string `json:"nonce"`
	ValidUntilHeight string `json:"validUntilHeight"`
}

type local20WitnessStakeTypedData struct {
	Types       map[string][]witnessTypedField `json:"types"`
	Domain      witnessTypedDomain             `json:"domain"`
	PrimaryType string                         `json:"primaryType"`
	Message     witnessTypedMessage            `json:"message"`
}

func local20WitnessStakeValues(intent Local20WitnessStakeIntent) (witnessTypedMessage, uint64, uint64, error) {
	if len(intent.Account) != 42 || !strings.HasPrefix(intent.Account, "0x") || intent.Account != strings.ToLower(intent.Account) || !common.IsHexAddress(intent.Account) {
		return witnessTypedMessage{}, 0, 0, fmt.Errorf("invalid witness account")
	}
	if !validWalletAmount(intent.Amount) {
		return witnessTypedMessage{}, 0, 0, fmt.Errorf("invalid witness stake amount")
	}
	if intent.Fee != strconv.FormatInt(protocol.MinRuntimeFeeRaw, 10) {
		return witnessTypedMessage{}, 0, 0, fmt.Errorf("invalid witness registration fee")
	}
	nonce, err := strconv.ParseUint(intent.Nonce, 10, 64)
	if err != nil || nonce == math.MaxUint64 || strconv.FormatUint(nonce, 10) != intent.Nonce {
		return witnessTypedMessage{}, 0, 0, fmt.Errorf("invalid witness registration nonce")
	}
	until, err := strconv.ParseUint(intent.ValidUntilHeight, 10, 64)
	if err != nil || until == 0 || strconv.FormatUint(until, 10) != intent.ValidUntilHeight {
		return witnessTypedMessage{}, 0, 0, fmt.Errorf("invalid witness registration expiry")
	}
	return witnessTypedMessage{
		Account: intent.Account, StakeFB: witnessFBUnits(intent.Amount), FeeFB: witnessFBUnits(intent.Fee),
		Nonce: intent.Nonce, ValidUntilHeight: intent.ValidUntilHeight,
	}, nonce, until, nil
}

func witnessFBUnits(raw string) string {
	const decimals = 8
	if len(raw) <= decimals {
		raw = strings.Repeat("0", decimals+1-len(raw)) + raw
	}
	point := len(raw) - decimals
	return raw[:point] + "." + raw[point:]
}

                                                                              
func Local20WitnessStakeTypedData(intent Local20WitnessStakeIntent) (local20WitnessStakeTypedData, error) {
	return WitnessStakeTypedDataForChain(Local20EVMChainID, intent)
}

                                                                                                 
func WitnessStakeTypedDataForChain(chainID uint64, intent Local20WitnessStakeIntent) (local20WitnessStakeTypedData, error) {
	domainName, ok := protocol.ExternalWalletNetworkName(chainID)
	if !ok {
		return local20WitnessStakeTypedData{}, fmt.Errorf("wallet witness registration is not active for chain %d", chainID)
	}
	message, _, _, err := local20WitnessStakeValues(intent)
	if err != nil {
		return local20WitnessStakeTypedData{}, err
	}
	return local20WitnessStakeTypedData{
		Types: map[string][]witnessTypedField{
			"EIP712Domain":     {{"name", "string"}, {"version", "string"}, {"chainId", "uint256"}},
			local20WitnessType: {{"account", "address"}, {"stakeFB", "string"}, {"feeFB", "string"}, {"nonce", "uint64"}, {"validUntilHeight", "uint64"}},
		},
		Domain:      witnessTypedDomain{domainName, local20WitnessVersion, chainID},
		PrimaryType: local20WitnessType,
		Message:     message,
	}, nil
}

func witnessStakeDigestForChain(chainID uint64, message witnessTypedMessage, nonce, until uint64) (common.Hash, error) {
	domainHash, err := walletDomainHash(chainID)
	if err != nil {
		return common.Hash{}, err
	}
	account := common.BytesToHash(common.HexToAddress(message.Account).Bytes())
	structHash := crypto.Keccak256Hash(
		local20WitnessTypeHash[:], account[:],
		crypto.Keccak256([]byte(message.StakeFB)), crypto.Keccak256([]byte(message.FeeFB)),
		common.BigToHash(new(big.Int).SetUint64(nonce)).Bytes(), common.BigToHash(new(big.Int).SetUint64(until)).Bytes(),
	)
	return crypto.Keccak256Hash([]byte{0x19, 0x01}, domainHash[:], structHash[:]), nil
}

                                                                                                   
func BuildLocal20WitnessStake(intent Local20WitnessStakeIntent, signature []byte) (*pb.AnyTx, error) {
	return BuildWitnessStakeForChain(Local20EVMChainID, intent, signature)
}

                                                                                            
                                                                                        
func BuildWitnessStakeForChain(chainID uint64, intent Local20WitnessStakeIntent, signature []byte) (*pb.AnyTx, error) {
	if !protocol.ExternalWalletActive(chainID) {
		return nil, fmt.Errorf("wallet witness registration is not active for chain %d", chainID)
	}
	message, nonce, until, err := local20WitnessStakeValues(intent)
	if err != nil {
		return nil, err
	}
	if len(signature) != 65 || (signature[64] != 27 && signature[64] != 28) {
		return nil, fmt.Errorf("invalid witness wallet signature encoding")
	}
	sig := bytes.Clone(signature)
	sig[64] -= 27
	if !crypto.ValidateSignatureValues(sig[64], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:64]), true) {
		return nil, fmt.Errorf("noncanonical witness wallet signature")
	}
	digest, err := witnessStakeDigestForChain(chainID, message, nonce, until)
	if err != nil {
		return nil, err
	}
	publicKey, err := crypto.SigToPub(digest[:], sig)
	if err != nil || crypto.PubkeyToAddress(*publicKey) != common.HexToAddress(intent.Account) {
		return nil, fmt.Errorf("witness wallet signature does not authorize this account and stake")
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_WitnessStakeTx{WitnessStakeTx: &pb.WitnessStakeTx{
		Base: &pb.BaseMessage{FromAddress: intent.Account, Nonce: nonce, Fee: intent.Fee, ChainId: chainID},
		Op:   pb.OrderOp_ADD, Amount: intent.Amount, WalletSignature: bytes.Clone(signature), ValidUntilHeight: until,
	}}}
	tx.GetBase().TxId = tx.GenerateTxID()
	return tx, nil
}

func verifyLocal20WitnessStake(tx *pb.AnyTx, stake *pb.WitnessStakeTx, expectedChainID uint64) error {
	if !protocol.ExternalWalletActive(expectedChainID) {
		return fmt.Errorf("wallet witness registration is not active for chain %d", expectedChainID)
	}
	base := stake.GetBase()
	projected, err := BuildWitnessStakeForChain(expectedChainID, Local20WitnessStakeIntent{
		Account: base.FromAddress, Amount: stake.Amount, Fee: base.Fee,
		Nonce: strconv.FormatUint(base.Nonce, 10), ValidUntilHeight: strconv.FormatUint(stake.ValidUntilHeight, 10),
	}, stake.WalletSignature)
	if err != nil {
		return err
	}
	projected.GetBase().Status = base.Status
	projected.GetBase().ExecutedHeight = base.ExecutedHeight
	projected.GetBase().StatusText = base.StatusText
	if !proto.Equal(tx, projected) {
		return fmt.Errorf("witness transaction does not match the signed registration")
	}
	return nil
}
