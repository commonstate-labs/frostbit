package utils

import (
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"

	"dex/protocol"
)

const (
	pqTxSigDomain       = "FrostBit:TxSig:MLDSA65:v1\x00"
	minerSecpPoPDomain  = "FrostBit:MinerSecpPoP:v1\x00"
)

                                                                         
func MLDSA65TxDigest(txID string) [32]byte {
	h := sha256.New()
	h.Write([]byte(pqTxSigDomain))
	h.Write([]byte(txID))
	var out [32]byte
	h.Sum(out[:0])
	return out
}

                                                                                                                                   
func GenerateMLDSA65Key() (*mldsa.PrivateKey, []byte, []byte, string, error) {
	priv, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return nil, nil, nil, "", err
	}
	seed := priv.Bytes()
	pub := priv.PublicKey().Bytes()
	addr, ok := protocol.DerivePQAddress(protocol.PQAddressVersionMLDSA65, pub)
	if !ok {
		return nil, nil, nil, "", fmt.Errorf("derive pq address failed")
	}
	return priv, seed, pub, addr, nil
}

                                                                                                
func MLDSA65KeyFromSeed(seed []byte) (*mldsa.PrivateKey, []byte, string, error) {
	if len(seed) != mldsa.PrivateKeySize {
		return nil, nil, "", fmt.Errorf("ML-DSA-65 seed must be %d bytes", mldsa.PrivateKeySize)
	}
	priv, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), seed)
	if err != nil {
		return nil, nil, "", err
	}
	pub := priv.PublicKey().Bytes()
	addr, ok := protocol.DerivePQAddress(protocol.PQAddressVersionMLDSA65, pub)
	if !ok {
		return nil, nil, "", fmt.Errorf("derive pq address failed")
	}
	return priv, pub, addr, nil
}

                                                                                    
func SignMLDSA65(priv *mldsa.PrivateKey, msg []byte) ([]byte, error) {
	if priv == nil {
		return nil, fmt.Errorf("nil ML-DSA-65 private key")
	}
	return priv.Sign(rand.Reader, msg, nil)
}

                                                                                                                         
func VerifyMLDSA65Signature(pubBytes, msg, sig []byte) error {
	if len(pubBytes) != protocol.MLDSA65PublicKeySize {
		return fmt.Errorf("invalid ML-DSA-65 public key length: got %d, want %d", len(pubBytes), protocol.MLDSA65PublicKeySize)
	}
	if len(sig) != protocol.MLDSA65SignatureSize {
		return fmt.Errorf("invalid ML-DSA-65 signature length: got %d, want %d", len(sig), protocol.MLDSA65SignatureSize)
	}
	pk, err := mldsa.NewPublicKey(mldsa.MLDSA65(), pubBytes)
	if err != nil {
		return fmt.Errorf("parse ML-DSA-65 public key: %w", err)
	}
	if err := mldsa.Verify(pk, msg, sig, nil); err != nil {
		return fmt.Errorf("invalid ML-DSA-65 signature: %w", err)
	}
	return nil
}

                                                                                                  
func VerifyPQAccountSignature(pubBytes []byte, txID string, sig []byte, address string) error {
	if !protocol.IsCanonicalPQAddress(address) {
		return fmt.Errorf("invalid pq address")
	}
	if len(pubBytes) != protocol.MLDSA65PublicKeySize {
		return fmt.Errorf("invalid ML-DSA-65 public key length")
	}
	derived, ok := protocol.DerivePQAddress(protocol.PQAddressVersionMLDSA65, pubBytes)
	if !ok || derived != address {
		return fmt.Errorf("ML-DSA-65 public key does not match from_address")
	}
	digest := MLDSA65TxDigest(txID)
	return VerifyMLDSA65Signature(pubBytes, digest[:], sig)
}

                                                                                                           
func MinerSecp256k1PoPDigest(chainID uint64, hotAddress string, secpPub33 []byte) [32]byte {
	var u64 [8]byte
	binary.BigEndian.PutUint64(u64[:], chainID)
	h := sha256.New()
	h.Write([]byte(minerSecpPoPDomain))
	h.Write(u64[:])
	h.Write([]byte(hotAddress))
	h.Write([]byte{0})
	h.Write(secpPub33)
	var out [32]byte
	h.Sum(out[:0])
	return out
}

                                                                                           
func SignMinerSecp256k1PoP(km *KeyManager, chainID uint64, hotAddress string) ([]byte, error) {
	if km == nil || !km.HasPrivateKey() {
		return nil, fmt.Errorf("missing secp256k1 key manager")
	}
	pub := km.PublicKeyBytes()
	digest := MinerSecp256k1PoPDigest(chainID, hotAddress, pub)
	return km.Sign(digest[:])
}

                                                                                                   
func VerifyMinerSecp256k1PoP(chainID uint64, hotAddress string, secpPub33, proof []byte) error {
	if len(secpPub33) != protocol.Secp256k1CompressedSize {
		return fmt.Errorf("secp256k1_public_key must be 33 bytes")
	}
	if len(proof) != 64 {
		return fmt.Errorf("secp256k1_proof must be 64 bytes")
	}
	digest := MinerSecp256k1PoPDigest(chainID, hotAddress, secpPub33)
	if !VerifyECDSASignature(secpPub33, digest[:], proof) {
		return fmt.Errorf("invalid secp256k1 proof-of-possession")
	}
	return nil
}
