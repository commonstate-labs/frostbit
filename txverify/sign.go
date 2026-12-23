package txverify

import (
	"crypto/mldsa"
	"crypto/sha256"
	"dex/interfaces"
	"dex/pb"
	"dex/protocol"
	"dex/utils"
	"fmt"
	"strings"
)

                                                                                                   
func SignWithPrivateKey(tx *pb.AnyTx, privateKey string) (string, error) {
	privateKey = strings.TrimSpace(privateKey)
	if privateKey == "" {
		return "", fmt.Errorf("empty private key")
	}
	km := utils.NewKeyManager()
	if err := km.InitKey(privateKey); err != nil {
		return "", err
	}
	return SignWithKeyManager(tx, km)
}

                                                                                                   
func SignWithKeyManager(tx *pb.AnyTx, km *utils.KeyManager) (string, error) {
	if !km.HasPrivateKey() {
		return "", fmt.Errorf("missing private key")
	}
	return SignWithSigner(tx, km)
}

                                                                                                      
func SignWithSigner(tx *pb.AnyTx, signer interfaces.NodeSigner) (string, error) {
	if tx == nil {
		return "", fmt.Errorf("nil transaction")
	}
	if len(tx.GetTransaction().GetEvmRawTx()) != 0 {
		return "", fmt.Errorf("EVM transfer must be signed by its wallet")
	}
	if stake := tx.GetWitnessStakeTx(); len(stake.GetWalletSignature()) != 0 || stake.GetValidUntilHeight() != 0 {
		return "", fmt.Errorf("wallet witness registration must be signed by its wallet")
	}
	base := tx.GetBase()
	if base == nil {
		return "", fmt.Errorf("missing base message")
	}
	if base.WalletValidUntilHeight != 0 {
		return "", fmt.Errorf("typed wallet action must be signed by its wallet")
	}
	if err := validateAssetReferences(tx, true); err != nil {
		return "", err
	}
	if signer == nil {
		return "", fmt.Errorf("missing private key")
	}
	pubBytes := signer.PublicKeyBytes()
	if len(pubBytes) == 0 {
		return "", fmt.Errorf("missing secp256k1 public key")
	}
	if base.PublicKeys == nil {
		base.PublicKeys = &pb.PublicKeys{Keys: make(map[int32][]byte)}
	}
	if base.PublicKeys.Keys == nil {
		base.PublicKeys.Keys = make(map[int32][]byte)
	}
	base.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)] = append([]byte(nil), pubBytes...)

	txID := tx.GenerateTxID()
	if tx.GetIssueTokenTx() != nil {
		if err := validateIssuanceID(txID); err != nil {
			return "", err
		}
	}
	base.TxId = txID
	digest := sha256.Sum256([]byte(txID))
	sig, err := signer.Sign(digest[:])
	if err != nil {
		return "", err
	}
	base.Signature = sig
	return txID, nil
}

                                                                                                             
func SignWithMLDSA65(tx *pb.AnyTx, priv *mldsa.PrivateKey) (string, error) {
	if tx == nil || priv == nil {
		return "", fmt.Errorf("nil transaction or ML-DSA-65 private key")
	}
	base := tx.GetBase()
	if base == nil {
		return "", fmt.Errorf("missing base message")
	}
	if err := validateAssetReferences(tx, true); err != nil {
		return "", err
	}
	pub := priv.PublicKey().Bytes()
	if base.FromAddress == "" {
		addr, ok := protocol.DerivePQAddress(protocol.PQAddressVersionMLDSA65, pub)
		if !ok {
			return "", fmt.Errorf("derive pq address failed")
		}
		base.FromAddress = addr
	}
	base.PublicKeys = &pb.PublicKeys{Keys: map[int32][]byte{
		int32(pb.SignAlgo_SIGN_ALGO_ML_DSA_65): append([]byte(nil), pub...),
	}}
	txID := tx.GenerateTxID()
	if tx.GetIssueTokenTx() != nil {
		if err := validateIssuanceID(txID); err != nil {
			return "", err
		}
	}
	base.TxId = txID
	digest := utils.MLDSA65TxDigest(txID)
	sig, err := utils.SignMLDSA65(priv, digest[:])
	if err != nil {
		return "", err
	}
	base.Signature = sig
	return txID, nil
}

                                                                                                                     
func SignSessionWithPrivateKey(tx *pb.AnyTx, privateKey string) (string, error) {
	if tx == nil || tx.GetBase() == nil || !protocol.IsSessionAddress(tx.GetBase().FromAddress) {
		return "", fmt.Errorf("session transaction requires session:<id> from_address")
	}
	km := utils.NewKeyManager()
	if err := km.InitKey(strings.TrimSpace(privateKey)); err != nil {
		return "", err
	}
	tx.GetBase().PublicKeys = &pb.PublicKeys{Keys: map[int32][]byte{
		int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
	}}
	return SignWithKeyManager(tx, km)
}

                                                                                                             
type AccountTxSigner interface {
	Address() string
	SignAnyTx(tx *pb.AnyTx) (string, error)
}

type secp256k1TxSigner struct{ km *utils.KeyManager }

                                                                                     
func NewSecp256k1TxSigner(km *utils.KeyManager) AccountTxSigner {
	return &secp256k1TxSigner{km: km}
}

func (s *secp256k1TxSigner) Address() string {
	if s == nil || s.km == nil {
		return ""
	}
	return s.km.GetAddress()
}

func (s *secp256k1TxSigner) SignAnyTx(tx *pb.AnyTx) (string, error) {
	if s == nil || s.km == nil {
		return "", fmt.Errorf("missing secp256k1 key manager")
	}
	return SignWithKeyManager(tx, s.km)
}

type mldsa65TxSigner struct {
	addr string
	priv *mldsa.PrivateKey
}

                                                                                                                    
func NewMLDSA65TxSigner(priv *mldsa.PrivateKey) (AccountTxSigner, error) {
	if priv == nil {
		return nil, fmt.Errorf("nil ML-DSA-65 private key")
	}
	addr, ok := protocol.DerivePQAddress(protocol.PQAddressVersionMLDSA65, priv.PublicKey().Bytes())
	if !ok {
		return nil, fmt.Errorf("derive pq address failed")
	}
	return &mldsa65TxSigner{addr: addr, priv: priv}, nil
}

func (s *mldsa65TxSigner) Address() string {
	if s == nil {
		return ""
	}
	return s.addr
}

func (s *mldsa65TxSigner) SignAnyTx(tx *pb.AnyTx) (string, error) {
	if s == nil || s.priv == nil {
		return "", fmt.Errorf("missing ML-DSA-65 private key")
	}
	return SignWithMLDSA65(tx, s.priv)
}
