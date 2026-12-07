package frost

import (
	"crypto/sha256"
	"fmt"
	"math/big"

	"dex/frost/core/curve"

	"github.com/btcsuite/btcd/btcec/v2"
	"golang.org/x/crypto/sha3"
)

                                                                                           
                                                       
var rfc6979ExtraDataEVMV4 = sha256.Sum256([]byte("FROSTBIT-SCHNORR-SECP256K1-EVM-V4"))

                                                                                         
                                                  
func EthAddressFromPoint(pt curve.Point) [20]byte {
	var addr [20]byte
	if pt.X == nil || pt.Y == nil || (pt.X.Sign() == 0 && pt.Y.Sign() == 0) {
		return addr
	}
	var buf [64]byte
	pt.X.FillBytes(buf[:32])
	pt.Y.FillBytes(buf[32:])
	h := sha3.NewLegacyKeccak256()
	h.Write(buf[:])
	sum := h.Sum(nil)
	copy(addr[:], sum[12:32])
	return addr
}

                                                                          
                                                       
func ComputeEVMChallenge(rAddr [20]byte, px32, digest32 []byte) *big.Int {
	h := sha3.NewLegacyKeccak256()
	h.Write(rAddr[:])
	h.Write(px32)
	h.Write(digest32)
	e := new(big.Int).SetBytes(h.Sum(nil))
	return e.Mod(e, curve.NewSecp256k1Group().Order())
}

                                                                                                           
                                                                                                                                                          
func SignSecp256k1EVM(privScalar *big.Int, digest32 []byte) ([]byte, error) {
	if len(digest32) != 32 {
		return nil, fmt.Errorf("%w: digest length=%d", ErrInvalidMessage, len(digest32))
	}
	grp := curve.NewSecp256k1Group()
	n := grp.Order()
	if privScalar == nil || privScalar.Sign() <= 0 || privScalar.Cmp(n) >= 0 {
		return nil, fmt.Errorf("%w: private scalar out of (0, N)", ErrInvalidPublicKey)
	}

	d := new(big.Int).Set(privScalar)
	P := grp.ScalarBaseMult(d)
	if P.Y.Bit(0) == 1 {
		d.Sub(n, d)
		P = grp.ScalarBaseMult(d)
	}
	px32 := make([]byte, 32)
	P.X.FillBytes(px32)
	if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(px32); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPublicKey, err)
	}

	priv32 := make([]byte, 32)
	d.FillBytes(priv32)
	var kArr [32]byte
	for iter := uint32(0); ; iter++ {
		kScalar := btcec.NonceRFC6979(priv32, digest32, rfc6979ExtraDataEVMV4[:], nil, iter)
		if kScalar.IsZero() {
			continue
		}
		kScalar.PutBytes(&kArr)
		k := new(big.Int).SetBytes(kArr[:])
		R := grp.ScalarBaseMult(k)
		if R.X == nil || R.Y == nil || (R.X.Sign() == 0 && R.Y.Sign() == 0) {
			continue
		}
		rAddr := EthAddressFromPoint(R)
		if rAddr == ([20]byte{}) {
			continue
		}
		e := ComputeEVMChallenge(rAddr, px32, digest32)
		if e.Sign() == 0 {
			continue
		}
		s := new(big.Int).Mul(e, d)
		s.Add(s, k)
		s.Mod(s, n)
		if s.Sign() == 0 {
			continue
		}
		sig := make([]byte, 64)
		e.FillBytes(sig[:32])
		s.FillBytes(sig[32:])
		return sig, nil
	}
}

                                                                                           
                                                                                                                   
func VerifySecp256k1EVM(pubkey32, digest32, sig64 []byte) (bool, error) {
	if len(pubkey32) != 32 {
		return false, fmt.Errorf("%w: pubkey length=%d", ErrInvalidPublicKey, len(pubkey32))
	}
	if len(digest32) != 32 {
		return false, fmt.Errorf("%w: msg length=%d", ErrInvalidMessage, len(digest32))
	}
	if len(sig64) != 64 {
		return false, fmt.Errorf("%w: sig length=%d", ErrInvalidSignature, len(sig64))
	}

	P, err := curve.ValidateEVMSecp256k1XOnlyPubKey(pubkey32)
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrInvalidPublicKey, err)
	}

	grp := curve.NewSecp256k1Group()
	n := grp.Order()
	e := new(big.Int).SetBytes(sig64[:32])
	s := new(big.Int).SetBytes(sig64[32:])
	if e.Sign() <= 0 || e.Cmp(n) >= 0 {
		return false, fmt.Errorf("%w: challenge e out of (0, N)", ErrInvalidSignature)
	}
	if s.Sign() <= 0 || s.Cmp(n) >= 0 {
		return false, fmt.Errorf("%w: scalar s out of (0, N)", ErrInvalidSignature)
	}

	                                  
	sG := grp.ScalarBaseMult(s)
	negE := new(big.Int).Sub(n, e)
	negEP := grp.ScalarMult(P, negE)
	R := grp.Add(sG, negEP)
	if R.X == nil || R.Y == nil || (R.X.Sign() == 0 && R.Y.Sign() == 0) {
		return false, fmt.Errorf("%w: recovered commitment R is infinity", ErrInvalidSignature)
	}
	rAddr := EthAddressFromPoint(R)
	if rAddr == ([20]byte{}) {
		return false, nil
	}
	expectedE := ComputeEVMChallenge(rAddr, pubkey32, digest32)
	return expectedE.Cmp(e) == 0, nil
}
