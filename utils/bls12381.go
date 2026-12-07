package utils

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
	"math/big"

	bls12381 "github.com/consensys/gnark-crypto/ecc/bls12-381"
	"github.com/consensys/gnark-crypto/ecc/bls12-381/fr"
	"golang.org/x/crypto/hkdf"
)

const (
	                                                                                    
	BLS12381PublicKeySize = bls12381.SizeOfG2AffineCompressed
	                                                                                    
	BLS12381SignatureSize = bls12381.SizeOfG1AffineCompressed

	bls12381KeyGenSalt       = "DEX-BLS12381-KEYGEN-V1-SALT-"
	bls12381KeyGenInfoPrefix = "dex/bls12381-sk/v1"
	minerBLS12381PoPDomain   = "dex/miner-bls12381-pop/v1"
)

                                                                                                      
var (
	DSTBLS12381PoP           = []byte("BLS_POP_BLS12381G1_XMD:SHA-256_SSWU_RO_POP_DEX_V1_")
	DSTBLS12381VRF           = []byte("BLS_VRF_BLS12381G1_XMD:SHA-256_SSWU_RO_DEX_V1_")
	DSTBLS12381BlockProposer = []byte("BLS_SIG_BLS12381G1_XMD:SHA-256_SSWU_RO_BLOCK_DEX_V1_")
	DSTBLS12381CertChain     = []byte("BLS_SIG_BLS12381G1_XMD:SHA-256_SSWU_RO_CERT_DEX_V1_")
)

var negG2Gen bls12381.G2Affine

func init() {
	_, _, _, g2Aff := bls12381.Generators()
	negG2Gen.Neg(&g2Aff)
}

func validateBLS12381DST(dst []byte) error {
	if len(dst) == 0 || len(dst) > 255 {
		return fmt.Errorf("invalid BLS12-381 DST length: got %d, want 1..255", len(dst))
	}
	return nil
}

                                                                                                                                        
                                                                         
func DeriveBLS12381PrivateKey(priv *ecdsa.PrivateKey) (*big.Int, error) {
	if priv == nil || priv.D == nil || priv.D.Sign() <= 0 {
		return nil, errors.New("invalid ECDSA private key")
	}
	if priv.D.BitLen() > 256 {
		return nil, errors.New("invalid ECDSA private key: scalar exceeds 32 bytes")
	}
	var ikm [32]byte
	priv.D.FillBytes(ikm[:])
	defer clearKeyBytes(ikm[:])

	salt := sha256.Sum256([]byte(bls12381KeyGenSalt))
	defer clearKeyBytes(salt[:])

	info := make([]byte, len(bls12381KeyGenInfoPrefix)+3)
	copy(info, bls12381KeyGenInfoPrefix)
	info[len(info)-2] = 0x00
	info[len(info)-1] = 0x30

	r := fr.Modulus()
	var okm [48]byte
	defer clearKeyBytes(okm[:])

	for ctr := 0; ctr < 256; ctr++ {
		info[len(info)-3] = byte(ctr)
		prk := hkdf.Extract(sha256.New, ikm[:], salt[:])
		_, err := io.ReadFull(hkdf.Expand(sha256.New, prk, info), okm[:])
		clearKeyBytes(prk)
		if err != nil {
			return nil, fmt.Errorf("derive BLS12-381 private key: %w", err)
		}
		sk := new(big.Int).SetBytes(okm[:])
		sk.Mod(sk, r)
		if sk.Sign() > 0 {
			return sk, nil
		}
		clearKeyInt(sk)
		salt = sha256.Sum256(salt[:])
	}
	return nil, errors.New("derive BLS12-381 private key: exhausted retries")
}

                                                                          
func GetBLS12381PublicKey(priv *ecdsa.PrivateKey) ([]byte, error) {
	sk, err := DeriveBLS12381PrivateKey(priv)
	if err != nil {
		return nil, err
	}
	defer clearKeyInt(sk)

	var pk bls12381.G2Affine
	pk.ScalarMultiplicationBase(sk)
	if pk.IsInfinity() {
		return nil, errors.New("derived BLS12-381 public key is infinity")
	}
	enc := pk.Bytes()
	out := make([]byte, BLS12381PublicKeySize)
	copy(out, enc[:])
	return out, nil
}

                                                                                                  
                                                                                                                   
func DecodeCanonicalBLS12381PublicKey(raw []byte) (bls12381.G2Affine, error) {
	var pt bls12381.G2Affine
	if len(raw) != BLS12381PublicKeySize {
		return pt, fmt.Errorf("invalid BLS12-381 public key length: got %d, want %d", len(raw), BLS12381PublicKeySize)
	}
	if raw[0]&0x80 == 0 || raw[0]&0x40 != 0 {
		return pt, fmt.Errorf("invalid BLS12-381 public key compression flags: 0x%02x", raw[0])
	}
	n, err := pt.SetBytes(raw)
	if err != nil {
		return bls12381.G2Affine{}, fmt.Errorf("invalid BLS12-381 public key encoding: %w", err)
	}
	if n != BLS12381PublicKeySize {
		return bls12381.G2Affine{}, fmt.Errorf("invalid BLS12-381 public key consumed length: got %d, want %d", n, BLS12381PublicKeySize)
	}
	enc := pt.Bytes()
	if !bytes.Equal(raw, enc[:]) {
		return bls12381.G2Affine{}, errors.New("non-canonical BLS12-381 public key encoding")
	}
	if pt.IsInfinity() {
		return bls12381.G2Affine{}, errors.New("invalid BLS12-381 public key: identity point")
	}
	if !pt.IsInSubGroup() {
		return bls12381.G2Affine{}, errors.New("invalid BLS12-381 public key: outside prime-order subgroup")
	}
	return pt, nil
}

                                                                                                  
func DecodeCanonicalBLS12381Signature(raw []byte) (bls12381.G1Affine, error) {
	var pt bls12381.G1Affine
	if len(raw) != BLS12381SignatureSize {
		return pt, fmt.Errorf("invalid BLS12-381 signature length: got %d, want %d", len(raw), BLS12381SignatureSize)
	}
	if raw[0]&0x80 == 0 || raw[0]&0x40 != 0 {
		return pt, fmt.Errorf("invalid BLS12-381 signature compression flags: 0x%02x", raw[0])
	}
	n, err := pt.SetBytes(raw)
	if err != nil {
		return bls12381.G1Affine{}, fmt.Errorf("invalid BLS12-381 signature encoding: %w", err)
	}
	if n != BLS12381SignatureSize {
		return bls12381.G1Affine{}, fmt.Errorf("invalid BLS12-381 signature consumed length: got %d, want %d", n, BLS12381SignatureSize)
	}
	enc := pt.Bytes()
	if !bytes.Equal(raw, enc[:]) {
		return bls12381.G1Affine{}, errors.New("non-canonical BLS12-381 signature encoding")
	}
	if pt.IsInfinity() {
		return bls12381.G1Affine{}, errors.New("invalid BLS12-381 signature: identity point")
	}
	if !pt.IsInSubGroup() {
		return bls12381.G1Affine{}, errors.New("invalid BLS12-381 signature: outside prime-order subgroup")
	}
	return pt, nil
}

                                                                                                         
func BLS12381Sign(priv *ecdsa.PrivateKey, msg, dst []byte) ([]byte, error) {
	if err := validateBLS12381DST(dst); err != nil {
		return nil, err
	}
	sk, err := DeriveBLS12381PrivateKey(priv)
	if err != nil {
		return nil, err
	}
	defer clearKeyInt(sk)

	h, err := bls12381.HashToG1(msg, dst)
	if err != nil {
		return nil, fmt.Errorf("BLS12-381 hash to G1 failed: %w", err)
	}
	if h.IsInfinity() {
		return nil, errors.New("BLS12-381 hash to G1 produced identity point")
	}
	var sig bls12381.G1Affine
	sig.ScalarMultiplication(&h, sk)
	if sig.IsInfinity() {
		return nil, errors.New("BLS12-381 signature is identity point")
	}
	enc := sig.Bytes()
	out := make([]byte, BLS12381SignatureSize)
	copy(out, enc[:])
	return out, nil
}

                                                                                      
func BLS12381Verify(pubKeyBytes, msg, sigBytes, dst []byte) error {
	if err := validateBLS12381DST(dst); err != nil {
		return err
	}
	pk, err := DecodeCanonicalBLS12381PublicKey(pubKeyBytes)
	if err != nil {
		return err
	}
	return bls12381VerifyPoint(pk, msg, sigBytes, dst)
}

                                                                                                   
func BLS12381AggregateVerify(pubKeys [][]byte, msg, aggSig, dst []byte) error {
	if len(pubKeys) == 0 {
		return errors.New("cannot verify empty BLS12-381 public key set")
	}
	if err := validateBLS12381DST(dst); err != nil {
		return err
	}
	var acc bls12381.G2Jac
	for i, raw := range pubKeys {
		pk, err := DecodeCanonicalBLS12381PublicKey(raw)
		if err != nil {
			return fmt.Errorf("invalid BLS12-381 public key %d: %w", i, err)
		}
		if i == 0 {
			acc.FromAffine(&pk)
		} else {
			acc.AddMixed(&pk)
		}
	}
	var aggPK bls12381.G2Affine
	aggPK.FromJacobian(&acc)
	if aggPK.IsInfinity() {
		return errors.New("invalid aggregate BLS12-381 public key: identity point")
	}
	return bls12381VerifyPoint(aggPK, msg, aggSig, dst)
}

                                                                                                                                           
func BLS12381AggregateVerifyPoints(pubKeys []bls12381.G2Affine, msg, aggSig, dst []byte) error {
	if len(pubKeys) == 0 {
		return errors.New("cannot verify empty BLS12-381 public key set")
	}
	if err := validateBLS12381DST(dst); err != nil {
		return err
	}
	var acc bls12381.G2Jac
	for i := range pubKeys {
		pk := &pubKeys[i]
		if pk.IsInfinity() || !pk.IsOnCurve() {
			return fmt.Errorf("invalid BLS12-381 public key point %d", i)
		}
		if i == 0 {
			acc.FromAffine(pk)
		} else {
			acc.AddMixed(pk)
		}
	}
	var aggPK bls12381.G2Affine
	aggPK.FromJacobian(&acc)
	if aggPK.IsInfinity() {
		return errors.New("invalid aggregate BLS12-381 public key: identity point")
	}
	if !aggPK.IsInSubGroup() {
		return errors.New("invalid aggregate BLS12-381 public key: outside prime-order subgroup")
	}
	return bls12381VerifyPoint(aggPK, msg, aggSig, dst)
}

func bls12381VerifyPoint(aggPK bls12381.G2Affine, msg, sigBytes, dst []byte) error {
	if aggPK.IsInfinity() {
		return errors.New("invalid BLS12-381 public key: identity point")
	}
	sig, err := DecodeCanonicalBLS12381Signature(sigBytes)
	if err != nil {
		return err
	}
	h, err := bls12381.HashToG1(msg, dst)
	if err != nil {
		return fmt.Errorf("BLS12-381 hash to G1 failed: %w", err)
	}
	if h.IsInfinity() {
		return errors.New("BLS12-381 hash to G1 produced identity point")
	}
	ok, err := bls12381.PairingCheck(
		[]bls12381.G1Affine{sig, h},
		[]bls12381.G2Affine{negG2Gen, aggPK},
	)
	if err != nil {
		return fmt.Errorf("BLS12-381 pairing check failed: %w", err)
	}
	if !ok {
		return errors.New("BLS12-381 signature verification failed")
	}
	return nil
}

                                                                                                                  
func AggregateBLS12381Signatures(sigs [][]byte) ([]byte, error) {
	if len(sigs) == 0 {
		return nil, errors.New("cannot aggregate empty BLS12-381 signature set")
	}
	var acc bls12381.G1Jac
	for i, raw := range sigs {
		sig, err := DecodeCanonicalBLS12381Signature(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid BLS12-381 signature %d: %w", i, err)
		}
		if i == 0 {
			acc.FromAffine(&sig)
		} else {
			acc.AddMixed(&sig)
		}
	}
	var agg bls12381.G1Affine
	agg.FromJacobian(&acc)
	if agg.IsInfinity() {
		return nil, errors.New("invalid aggregate BLS12-381 signature: identity point")
	}
	enc := agg.Bytes()
	out := make([]byte, BLS12381SignatureSize)
	copy(out, enc[:])
	return out, nil
}

func writeLenPrefixedHash(h hash.Hash, b []byte) {
	var sz [4]byte
	binary.BigEndian.PutUint32(sz[:], uint32(len(b)))
	_, _ = h.Write(sz[:])
	_, _ = h.Write(b)
}

                                                                                                    
                                                                                                      
func MinerBLS12381PoPDigest(chainID uint64, hotAddress string, secpPK33, bls12381PK96 []byte) []byte {
	h := sha256.New()
	_, _ = h.Write([]byte(minerBLS12381PoPDomain))
	var cid [8]byte
	binary.BigEndian.PutUint64(cid[:], chainID)
	_, _ = h.Write(cid[:])
	writeLenPrefixedHash(h, []byte(hotAddress))
	writeLenPrefixedHash(h, secpPK33)
	writeLenPrefixedHash(h, bls12381PK96)
	return h.Sum(nil)
}

                                                                                             
func SignBLS12381PoP(priv *ecdsa.PrivateKey, chainID uint64, hotAddress string, secpPK33 []byte) ([]byte, error) {
	if hotAddress == "" {
		return nil, errors.New("hot address is empty")
	}
	if len(secpPK33) != 33 {
		return nil, fmt.Errorf("invalid secp256k1 compressed public key length: got %d, want 33", len(secpPK33))
	}
	pk96, err := GetBLS12381PublicKey(priv)
	if err != nil {
		return nil, err
	}
	digest := MinerBLS12381PoPDigest(chainID, hotAddress, secpPK33, pk96)
	return BLS12381Sign(priv, digest, DSTBLS12381PoP)
}

                                                                                               
func VerifyBLS12381PoP(chainID uint64, hotAddress string, secpPK33, bls12381PK96, proof []byte) error {
	if hotAddress == "" {
		return errors.New("hot address is empty")
	}
	if len(secpPK33) != 33 {
		return fmt.Errorf("invalid secp256k1 compressed public key length: got %d, want 33", len(secpPK33))
	}
	digest := MinerBLS12381PoPDigest(chainID, hotAddress, secpPK33, bls12381PK96)
	return BLS12381Verify(bls12381PK96, digest, proof, DSTBLS12381PoP)
}
