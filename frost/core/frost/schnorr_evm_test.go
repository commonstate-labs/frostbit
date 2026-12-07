package frost

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"testing"

	"dex/frost/core/curve"
	"dex/pb"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/ethereum/go-ethereum/crypto"
)

                                                                                         
                                                                                          
func evmEcrecoverVerifyOracle(px32, digest32, sig64 []byte) (bool, [20]byte, error) {
	var zero [20]byte
	if len(px32) != 32 || len(digest32) != 32 || len(sig64) != 64 {
		return false, zero, fmt.Errorf("invalid lengths")
	}
	params := btcec.S256().Params()
	n := params.N
	px := new(big.Int).SetBytes(px32)
	e := new(big.Int).SetBytes(sig64[:32])
	s := new(big.Int).SetBytes(sig64[32:])
	if px.Sign() <= 0 || px.Cmp(n) >= 0 || px.Cmp(params.Gx) == 0 {
		return false, zero, nil
	}
	if e.Sign() <= 0 || e.Cmp(n) >= 0 || s.Sign() <= 0 || s.Cmp(n) >= 0 {
		return false, zero, nil
	}

	ep := new(big.Int).Mul(e, px)
	ep.Mod(ep, n)
	sp := new(big.Int).Mul(s, px)
	sp.Mod(sp, n)
	h := new(big.Int).Sub(n, sp)
	if h.Cmp(n) == 0 {
		h.SetInt64(0)
	}

	hBytes := make([]byte, 32)
	h.FillBytes(hBytes)
	sig65 := make([]byte, 65)
	px.FillBytes(sig65[:32])
	ep.FillBytes(sig65[32:64])
	sig65[64] = 1                                                      

	pubUncompressed, err := crypto.Ecrecover(hBytes, sig65)
	if err != nil {
		return false, zero, err
	}
	pub, err := crypto.UnmarshalPubkey(pubUncompressed)
	if err != nil {
		return false, zero, err
	}
	recovered := crypto.PubkeyToAddress(*pub)
	if recovered == zero {
		return false, zero, nil
	}
	packed := make([]byte, 0, 84)
	packed = append(packed, recovered.Bytes()...)
	packed = append(packed, px32...)
	packed = append(packed, digest32...)
	gotE := new(big.Int).SetBytes(crypto.Keccak256(packed))
	gotE.Mod(gotE, n)
	return gotE.Cmp(e) == 0, recovered, nil
}

func TestValidateEVMSecp256k1XOnlyPubKeyRedLines(t *testing.T) {
	params := btcec.S256().Params()
	p := params.P
	n := params.N

	                                                                                                                 
	y2 := new(big.Int).Mul(n, n)
	y2.Mod(y2, p)
	y2.Mul(y2, n)
	y2.Mod(y2, p)
	y2.Add(y2, big.NewInt(7))
	y2.Mod(y2, p)
	exp := new(big.Int).Rsh(new(big.Int).Add(p, big.NewInt(1)), 2)
	yOfN := new(big.Int).Exp(y2, exp, p)
	if !btcec.S256().IsOnCurve(n, yOfN) {
		t.Fatal("expected x = N to lie on secp256k1 curve (Phase 0 finding)")
	}
	nBytes := make([]byte, 32)
	n.FillBytes(nBytes)
	if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(nBytes); !errors.Is(err, curve.ErrInvalidEVMSecp256k1PubKey) {
		t.Fatalf("x = N must be rejected, got err=%v", err)
	}

	                               
	gxBytes := make([]byte, 32)
	params.Gx.FillBytes(gxBytes)
	if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(gxBytes); !errors.Is(err, curve.ErrInvalidEVMSecp256k1PubKey) {
		t.Fatalf("x = Gx must be rejected, got err=%v", err)
	}

	                                                                   
	nPlus1 := make([]byte, 32)
	new(big.Int).Add(n, big.NewInt(1)).FillBytes(nPlus1)
	pMinus1 := make([]byte, 32)
	new(big.Int).Sub(p, big.NewInt(1)).FillBytes(pMinus1)

	                                              
	var offCurve []byte
	for i := int64(2); i < 1000; i++ {
		cand := make([]byte, 32)
		big.NewInt(i).FillBytes(cand)
		if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(cand); err != nil {
			offCurve = cand
			break
		}
	}
	if offCurve == nil {
		t.Fatal("failed to locate off-curve x")
	}

	for name, bad := range map[string][]byte{
		"empty":     nil,
		"short-31":  make([]byte, 31),
		"long-33":   make([]byte, 33),
		"zero":      make([]byte, 32),
		"x=N":       nBytes,
		"x=N+1":     nPlus1,
		"x=p-1":     pMinus1,
		"x=Gx":      gxBytes,
		"off-curve": offCurve,
	} {
		if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(bad); !errors.Is(err, curve.ErrInvalidEVMSecp256k1PubKey) {
			t.Fatalf("%s: expected ErrInvalidEVMSecp256k1PubKey, got %v", name, err)
		}
	}

	                                      
	grp := curve.NewSecp256k1Group()
	validPt := grp.ScalarBaseMult(big.NewInt(7))
	px := make([]byte, 32)
	validPt.X.FillBytes(px)
	recovered, err := curve.ValidateEVMSecp256k1XOnlyPubKey(px)
	if err != nil {
		t.Fatalf("valid pubkey rejected: %v", err)
	}
	if recovered.X.Cmp(validPt.X) != 0 || recovered.Y.Bit(0) != 0 {
		t.Fatalf("recovered point invalid: evenY=%v", recovered.Y.Bit(0) == 0)
	}
}

func TestSignAndVerifySecp256k1EVM_ParityAndHighLowEP(t *testing.T) {
	grp := curve.NewSecp256k1Group()
	n := grp.Order()
	halfN := new(big.Int).Rsh(new(big.Int).Set(n), 1)

	                                                                             
	var evenPriv, oddPriv *big.Int
	for d := int64(2); d < 1000 && (evenPriv == nil || oddPriv == nil); d++ {
		pt := grp.ScalarBaseMult(big.NewInt(d))
		if pt.Y.Bit(0) == 0 && evenPriv == nil {
			evenPriv = big.NewInt(d)
		} else if pt.Y.Bit(0) == 1 && oddPriv == nil {
			oddPriv = big.NewInt(d)
		}
	}
	if evenPriv == nil || oddPriv == nil {
		t.Fatal("failed to find both even-Y and odd-Y keys")
	}

	seenEvenR, seenOddR := false, false
	seenHighEP, seenLowEP := false, false

	for _, tc := range []struct {
		name string
		priv *big.Int
	}{
		{"even-Py", evenPriv},
		{"odd-Py", oddPriv},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pt := grp.ScalarBaseMult(tc.priv)
			px32 := make([]byte, 32)
			pt.X.FillBytes(px32)
			px := new(big.Int).SetBytes(px32)

			for i := 0; i < 64; i++ {
				digest := crypto.Keccak256([]byte(fmt.Sprintf("evm-v4-%s-%d", tc.name, i)))
				sig, err := SignSecp256k1EVM(tc.priv, digest)
				if err != nil {
					t.Fatalf("SignSecp256k1EVM failed: %v", err)
				}
				valid, err := VerifySecp256k1EVM(px32, digest, sig)
				if err != nil || !valid {
					t.Fatalf("VerifySecp256k1EVM failed at i=%d: valid=%v err=%v", i, valid, err)
				}
				apiValid, apiErr := Verify(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, px32, digest, sig)
				if apiErr != nil || !apiValid {
					t.Fatalf("Verify API failed at i=%d: valid=%v err=%v", i, apiValid, apiErr)
				}

				                                         
				oracleValid, oracleAddr, oracleErr := evmEcrecoverVerifyOracle(px32, digest, sig)
				if oracleErr != nil || !oracleValid {
					t.Fatalf("ecrecover oracle rejected valid sig at i=%d: valid=%v err=%v", i, oracleValid, oracleErr)
				}

				                                                          
				e := new(big.Int).SetBytes(sig[:32])
				s := new(big.Int).SetBytes(sig[32:])
				P, _ := curve.ValidateEVMSecp256k1XOnlyPubKey(px32)
				R := grp.Add(grp.ScalarBaseMult(s), grp.ScalarMult(P, new(big.Int).Sub(n, e)))
				if gotAddr := EthAddressFromPoint(R); gotAddr != oracleAddr {
					t.Fatalf("EthAddressFromPoint mismatch: got %x want %x", gotAddr, oracleAddr)
				}
				if R.Y.Bit(0) == 0 {
					seenEvenR = true
				} else {
					seenOddR = true
				}
				ep := new(big.Int).Mod(new(big.Int).Mul(e, px), n)
				if ep.Cmp(halfN) > 0 {
					seenHighEP = true
				} else {
					seenLowEP = true
				}
			}
		})
	}

	if !seenEvenR || !seenOddR {
		t.Fatalf("must cover both even and odd R.y: even=%v odd=%v", seenEvenR, seenOddR)
	}
	if !seenHighEP || !seenLowEP {
		t.Fatalf("must cover both ep > N/2 and ep <= N/2: high=%v low=%v", seenHighEP, seenLowEP)
	}
}

func TestVerifySecp256k1EVM_RejectsBoundaryAndDegenerateInputs(t *testing.T) {
	grp := curve.NewSecp256k1Group()
	n := grp.Order()
	priv := big.NewInt(7)
	P := grp.ScalarBaseMult(priv)
	px32 := make([]byte, 32)
	P.X.FillBytes(px32)
	digest := crypto.Keccak256([]byte("boundary-check"))

	                                                                                          
	for name, badPriv := range map[string]*big.Int{
		"nil":   nil,
		"zero":  big.NewInt(0),
		"one":   big.NewInt(1),
		"N-1":   new(big.Int).Sub(n, big.NewInt(1)),
		"N":     new(big.Int).Set(n),
		"N+1":   new(big.Int).Add(n, big.NewInt(1)),
	} {
		if _, err := SignSecp256k1EVM(badPriv, digest); err == nil {
			t.Fatalf("SignSecp256k1EVM accepted invalid priv %s", name)
		}
	}
	if _, err := SignSecp256k1EVM(priv, []byte("short")); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("expected ErrInvalidMessage for short digest, got %v", err)
	}

	validSig, err := SignSecp256k1EVM(priv, digest)
	if err != nil {
		t.Fatalf("SignSecp256k1EVM: %v", err)
	}

	               
	if _, err := VerifySecp256k1EVM(px32[:31], digest, validSig); !errors.Is(err, ErrInvalidPublicKey) {
		t.Fatalf("short pubkey err=%v", err)
	}
	if _, err := VerifySecp256k1EVM(px32, digest[:31], validSig); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("short digest err=%v", err)
	}
	if _, err := VerifySecp256k1EVM(px32, digest, validSig[:63]); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("short sig err=%v", err)
	}

	                             
	zeroWord := make([]byte, 32)
	nWord := make([]byte, 32)
	n.FillBytes(nWord)
	for _, tc := range []struct {
		name string
		e, s []byte
	}{
		{"e=0", zeroWord, validSig[32:]},
		{"e=N", nWord, validSig[32:]},
		{"s=0", validSig[:32], zeroWord},
		{"s=N", validSig[:32], nWord},
	} {
		badSig := append(append([]byte(nil), tc.e...), tc.s...)
		if valid, err := VerifySecp256k1EVM(px32, digest, badSig); valid || !errors.Is(err, ErrInvalidSignature) {
			t.Fatalf("%s: valid=%v err=%v want false, ErrInvalidSignature", tc.name, valid, err)
		}
	}

	                                                                                                                       
	dNorm := new(big.Int).Set(priv)
	if P.Y.Bit(0) == 1 {
		dNorm.Sub(n, dNorm)
	}
	eVal := big.NewInt(1234567)
	sInf := new(big.Int).Mod(new(big.Int).Mul(eVal, dNorm), n)
	infSig := make([]byte, 64)
	eVal.FillBytes(infSig[:32])
	sInf.FillBytes(infSig[32:])
	if valid, err := VerifySecp256k1EVM(px32, digest, infSig); valid || !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("R==O must be rejected: valid=%v err=%v", valid, err)
	}

	                                          
	wrongDigest := crypto.Keccak256([]byte("other-digest"))
	if valid, err := VerifySecp256k1EVM(px32, wrongDigest, validSig); err != nil || valid {
		t.Fatalf("wrong digest: valid=%v err=%v", valid, err)
	}
	tampered := bytes.Clone(validSig)
	tampered[63] ^= 1
	if valid, err := VerifySecp256k1EVM(px32, digest, tampered); err != nil || valid {
		t.Fatalf("tampered sig: valid=%v err=%v", valid, err)
	}
}

                                                                                       
                                                                    
func TestSecp256k1EVMDeterministicSolidityVectors(t *testing.T) {
	grp := curve.NewSecp256k1Group()
	n := grp.Order()
	halfN := new(big.Int).Rsh(new(big.Int).Set(n), 1)

	                                          
	                    
	                                            
	                     
	                      
	                               
	type vec struct {
		label   string
		privHex string
		msgText string
	}
	seeds := []vec{
		{"evenPy_seed1", "0000000000000000000000000000000000000000000000000000000000000002", "frostbit-v4-vector-0"},
		{"oddPy_seed1", "0000000000000000000000000000000000000000000000000000000000000003", "frostbit-v4-vector-1"},
		{"oddPy_seed2", "0000000000000000000000000000000000000000000000000000000000000005", "frostbit-v4-vector-2"},
		{"evenPy_seed2", "0000000000000000000000000000000000000000000000000000000000000007", "frostbit-v4-vector-3"},
		{"seed5", "000000000000000000000000000000000000000000000000000000000000000b", "frostbit-v4-vector-4"},
		{"seed6", "0000000000000000000000000000000000000000000000000000000000000011", "frostbit-v4-vector-5"},
	}

	var hasHighEP, hasLowEP, hasEvenR, hasOddR, hasEvenP, hasOddP bool
	for _, s := range seeds {
		privBytes, _ := hex.DecodeString(s.privHex)
		priv := new(big.Int).SetBytes(privBytes)
		rawP := grp.ScalarBaseMult(priv)
		if rawP.Y.Bit(0) == 0 {
			hasEvenP = true
		} else {
			hasOddP = true
		}
		px32 := make([]byte, 32)
		rawP.X.FillBytes(px32)
		digest := crypto.Keccak256([]byte(s.msgText))

		sig1, err := SignSecp256k1EVM(priv, digest)
		if err != nil {
			t.Fatalf("%s sign failed: %v", s.label, err)
		}
		sig2, err := SignSecp256k1EVM(priv, digest)
		if err != nil || !bytes.Equal(sig1, sig2) {
			t.Fatalf("%s sign must be deterministic", s.label)
		}
		valid, err := VerifySecp256k1EVM(px32, digest, sig1)
		if err != nil || !valid {
			t.Fatalf("%s verify failed: valid=%v err=%v", s.label, valid, err)
		}
		oracleOK, rAddr, err := evmEcrecoverVerifyOracle(px32, digest, sig1)
		if err != nil || !oracleOK {
			t.Fatalf("%s ecrecover oracle failed: ok=%v err=%v", s.label, oracleOK, err)
		}
		e := new(big.Int).SetBytes(sig1[:32])
		sVal := new(big.Int).SetBytes(sig1[32:])
		P, _ := curve.ValidateEVMSecp256k1XOnlyPubKey(px32)
		R := grp.Add(grp.ScalarBaseMult(sVal), grp.ScalarMult(P, new(big.Int).Sub(n, e)))
		if R.Y.Bit(0) == 0 {
			hasEvenR = true
		} else {
			hasOddR = true
		}
		ep := new(big.Int).Mod(new(big.Int).Mul(e, new(big.Int).SetBytes(px32)), n)
		highEP := ep.Cmp(halfN) > 0
		if highEP {
			hasHighEP = true
		} else {
			hasLowEP = true
		}
		t.Logf("SOLIDITY_VECTOR %s px=0x%x digest=0x%x e=0x%x s=0x%x rAddr=0x%x rawPyOdd=%v ryOdd=%v epHigh=%v",
			s.label, px32, digest, sig1[:32], sig1[32:], rAddr, rawP.Y.Bit(0) == 1, R.Y.Bit(0) == 1, highEP)
	}
	if !hasHighEP || !hasLowEP || !hasEvenR || !hasOddR || !hasEvenP || !hasOddP {
		t.Fatalf("vector coverage incomplete: highEP=%v lowEP=%v evenR=%v oddR=%v evenP=%v oddP=%v",
			hasHighEP, hasLowEP, hasEvenR, hasOddR, hasEvenP, hasOddP)
	}
}
