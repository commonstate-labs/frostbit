package utils

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math/big"
	"testing"

	"dex/pb"
	"dex/types"

	"github.com/btcsuite/btcd/btcec/v2"
	bls12381 "github.com/consensys/gnark-crypto/ecc/bls12-381"
	"github.com/consensys/gnark-crypto/ecc/bls12-381/fp"
	"github.com/consensys/gnark-crypto/ecc/bls12-381/fr"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/hkdf"
)

func testSecpKeyFromSeed(t testing.TB, seedByte byte) (*ecdsa.PrivateKey, []byte, string) {
	t.Helper()
	var raw [32]byte
	raw[31] = seedByte
	priv, pub := btcec.PrivKeyFromBytes(raw[:])
	ecKey := priv.ToECDSA()
	secp33 := pub.SerializeCompressed()
	addr, err := AddressFromSecp256k1PubKey(secp33)
	require.NoError(t, err)
	return ecKey, secp33, addr
}

                                                                                        
func TestBLS12381RFC9380HashToG1Vectors(t *testing.T) {
	dst := []byte("QUUX-V01-CS02-with-BLS12381G1_XMD:SHA-256_SSWU_RO_")
	vectors := []struct {
		msg string
		px  string
		py  string
	}{
		{
			msg: "",
			px:  "052926add2207b76ca4fa57a8734416c8dc95e24501772c814278700eed6d1e4e8cf62d9c09db0fac349612b759e79a1",
			py:  "08ba738453bfed09cb546dbb0783dbb3a5f1f566ed67bb6be0e8c67e2e81a4cc68ee29813bb7994998f3eae0c9c6a265",
		},
		{
			msg: "abc",
			px:  "03567bc5ef9c690c2ab2ecdf6a96ef1c139cc0b2f284dca0a9a7943388a49a3aee664ba5379a7655d3c68900be2f6903",
			py:  "0b9c15f3fe6e5cf4211f346271d7b01c8f3b28be689c8429c85b67af215533311f0b8dfaaa154fa6b88176c229f2885d",
		},
	}
	for _, tc := range vectors {
		pt, err := bls12381.HashToG1([]byte(tc.msg), dst)
		require.NoError(t, err)
		require.False(t, pt.IsInfinity())
		require.True(t, pt.IsInSubGroup())
		gotX := pt.X.Bytes()
		gotY := pt.Y.Bytes()
		require.Equal(t, tc.px, hex.EncodeToString(gotX[:]), "RFC 9380 P.x mismatch for msg=%q", tc.msg)
		require.Equal(t, tc.py, hex.EncodeToString(gotY[:]), "RFC 9380 P.y mismatch for msg=%q", tc.msg)
	}

	                                              
	priv, _, _ := testSecpKeyFromSeed(t, 1)
	defer clearKeyInt(priv.D)
	pk, err := GetBLS12381PublicKey(priv)
	require.NoError(t, err)
	sig, err := BLS12381Sign(priv, []byte("m"), DSTBLS12381BlockProposer)
	require.NoError(t, err)
	for _, badDST := range [][]byte{nil, {}, make([]byte, 256)} {
		_, err = BLS12381Sign(priv, []byte("m"), badDST)
		require.Error(t, err)
		require.Error(t, BLS12381Verify(pk, []byte("m"), sig, badDST))
		require.Error(t, BLS12381AggregateVerify([][]byte{pk}, []byte("m"), sig, badDST))
	}
}

                                                                                                           
func TestBLS12381RejectsSubgroupCofactorPoints(t *testing.T) {
	                                                        
	var g1Cofactor bls12381.G1Affine
	var bG1 fp.Element
	bG1.SetUint64(4)
	foundG1 := false
	for xVal := uint64(1); xVal < 1000; xVal++ {
		var x, rhs, y fp.Element
		x.SetUint64(xVal)
		rhs.Square(&x).Mul(&rhs, &x).Add(&rhs, &bG1)
		if y.Sqrt(&rhs) == nil {
			continue
		}
		cand := bls12381.G1Affine{X: x, Y: y}
		if cand.IsOnCurve() && !cand.IsInfinity() && !cand.IsInSubGroup() {
			g1Cofactor = cand
			foundG1 = true
			break
		}
	}
	require.True(t, foundG1, "failed to construct G1 cofactor point")
	g1BadBytes := g1Cofactor.Bytes()

	_, err := DecodeCanonicalBLS12381Signature(g1BadBytes[:])
	require.Error(t, err, "G1 cofactor point must be rejected by decoder")

	                                                               
	var g2Cofactor bls12381.G2Affine
	var bG2 bls12381.E2
	bG2.A0.SetUint64(4)
	bG2.A1.SetUint64(4)
	foundG2 := false
	for xVal := uint64(1); xVal < 1000; xVal++ {
		var x, rhs, y bls12381.E2
		x.A0.SetUint64(xVal)
		x.A1.SetUint64(1)
		rhs.Square(&x).Mul(&rhs, &x).Add(&rhs, &bG2)
		if rhs.Legendre() == -1 {
			continue
		}
		y.Sqrt(&rhs)
		cand := bls12381.G2Affine{X: x, Y: y}
		if cand.IsOnCurve() && !cand.IsInfinity() && !cand.IsInSubGroup() {
			g2Cofactor = cand
			foundG2 = true
			break
		}
	}
	require.True(t, foundG2, "failed to construct G2 cofactor point")
	g2BadBytes := g2Cofactor.Bytes()

	_, err = DecodeCanonicalBLS12381PublicKey(g2BadBytes[:])
	require.Error(t, err, "G2 cofactor point must be rejected by decoder")

	priv, _, _ := testSecpKeyFromSeed(t, 2)
	defer clearKeyInt(priv.D)
	validPK, err := GetBLS12381PublicKey(priv)
	require.NoError(t, err)
	validSig, err := BLS12381Sign(priv, []byte("subgroup-test"), DSTBLS12381CertChain)
	require.NoError(t, err)

	require.Error(t, BLS12381Verify(validPK, []byte("subgroup-test"), g1BadBytes[:], DSTBLS12381CertChain))
	require.Error(t, BLS12381Verify(g2BadBytes[:], []byte("subgroup-test"), validSig, DSTBLS12381CertChain))
	require.Error(t, BLS12381AggregateVerify([][]byte{validPK, g2BadBytes[:]}, []byte("subgroup-test"), validSig, DSTBLS12381CertChain))
	require.Error(t, BLS12381AggregateVerifyPoints([]bls12381.G2Affine{g2Cofactor}, []byte("subgroup-test"), validSig, DSTBLS12381CertChain))
	_, err = AggregateBLS12381Signatures([][]byte{validSig, g1BadBytes[:]})
	require.Error(t, err)
}

                                                                                
func TestBLS12381RejectsInfinityAndRogueKeyCancellation(t *testing.T) {
	infG2 := make([]byte, BLS12381PublicKeySize)
	infG2[0] = 0xc0
	infG1 := make([]byte, BLS12381SignatureSize)
	infG1[0] = 0xc0

	_, err := DecodeCanonicalBLS12381PublicKey(infG2)
	require.Error(t, err)
	_, err = DecodeCanonicalBLS12381Signature(infG1)
	require.Error(t, err)
	require.Error(t, BLS12381Verify(infG2, []byte("msg"), infG1, DSTBLS12381CertChain))

	                                                                                     
	priv, _, _ := testSecpKeyFromSeed(t, 3)
	defer clearKeyInt(priv.D)
	pk1Bytes, err := GetBLS12381PublicKey(priv)
	require.NoError(t, err)
	pk1, err := DecodeCanonicalBLS12381PublicKey(pk1Bytes)
	require.NoError(t, err)
	var negPK1 bls12381.G2Affine
	negPK1.Neg(&pk1)
	negPK1Arr := negPK1.Bytes()

	sig1Bytes, err := BLS12381Sign(priv, []byte("cancel-msg"), DSTBLS12381CertChain)
	require.NoError(t, err)
	require.Error(t, BLS12381AggregateVerify([][]byte{pk1Bytes, negPK1Arr[:]}, []byte("cancel-msg"), sig1Bytes, DSTBLS12381CertChain))
	require.Error(t, BLS12381AggregateVerify([][]byte{pk1Bytes, negPK1Arr[:]}, []byte("cancel-msg"), infG1, DSTBLS12381CertChain))
	require.Error(t, BLS12381AggregateVerifyPoints([]bls12381.G2Affine{pk1, negPK1}, []byte("cancel-msg"), sig1Bytes, DSTBLS12381CertChain))
	require.Error(t, BLS12381AggregateVerifyPoints([]bls12381.G2Affine{pk1, negPK1}, []byte("cancel-msg"), infG1, DSTBLS12381CertChain))

	                                          
	sig1, err := DecodeCanonicalBLS12381Signature(sig1Bytes)
	require.NoError(t, err)
	var negSig1 bls12381.G1Affine
	negSig1.Neg(&sig1)
	negSig1Arr := negSig1.Bytes()
	_, err = AggregateBLS12381Signatures([][]byte{sig1Bytes, negSig1Arr[:]})
	require.Error(t, err)

	                  
	require.Error(t, BLS12381AggregateVerify(nil, []byte("m"), sig1Bytes, DSTBLS12381CertChain))
	require.Error(t, BLS12381AggregateVerifyPoints(nil, []byte("m"), sig1Bytes, DSTBLS12381CertChain))
	_, err = AggregateBLS12381Signatures(nil)
	require.Error(t, err)
}

                                                                                 
func TestBLS12381RejectsNonCanonicalEncodings(t *testing.T) {
	priv, _, _ := testSecpKeyFromSeed(t, 4)
	defer clearKeyInt(priv.D)
	pkBytes, err := GetBLS12381PublicKey(priv)
	require.NoError(t, err)
	pkPt, err := DecodeCanonicalBLS12381PublicKey(pkBytes)
	require.NoError(t, err)
	sigBytes, err := BLS12381Sign(priv, []byte("enc-msg"), DSTBLS12381BlockProposer)
	require.NoError(t, err)
	sigPt, err := DecodeCanonicalBLS12381Signature(sigBytes)
	require.NoError(t, err)

	pkRaw := pkPt.RawBytes()                    
	sigRaw := sigPt.RawBytes()                 

	badPKs := [][]byte{
		nil,
		pkBytes[:BLS12381PublicKeySize-1],                   
		append(bytes.Clone(pkBytes), 0x00),                        
		pkRaw[:],                                                    
		func() []byte { b := bytes.Clone(pkBytes); b[0] &^= 0x80; return b }(),                   
		func() []byte { b := bytes.Clone(pkBytes); b[0] |= 0x40; return b }(),                          
		func() []byte { b := bytes.Clone(pkBytes); b[0] |= 0xe0; return b }(),                      
		func() []byte { b := bytes.Repeat([]byte{0xff}, BLS12381PublicKeySize); b[0] = 0x9f; return b }(),                     
	}
	for i, bad := range badPKs {
		_, err := DecodeCanonicalBLS12381PublicKey(bad)
		require.Errorf(t, err, "bad PK case %d (len=%d) should be rejected", i, len(bad))
	}

	badSigs := [][]byte{
		nil,
		sigBytes[:BLS12381SignatureSize-1],                   
		append(bytes.Clone(sigBytes), 0x00),                        
		sigRaw[:],                                                   
		func() []byte { b := bytes.Clone(sigBytes); b[0] &^= 0x80; return b }(),                   
		func() []byte { b := bytes.Clone(sigBytes); b[0] |= 0x40; return b }(),                          
		func() []byte { b := bytes.Clone(sigBytes); b[0] |= 0xe0; return b }(),                      
		func() []byte { b := bytes.Repeat([]byte{0xff}, BLS12381SignatureSize); b[0] = 0x9f; return b }(),                     
	}
	for i, bad := range badSigs {
		_, err := DecodeCanonicalBLS12381Signature(bad)
		require.Errorf(t, err, "bad sig case %d (len=%d) should be rejected", i, len(bad))
	}
}

                                                                                
func TestBLS12381CrossDSTAndCrossChainReplayMatrix(t *testing.T) {
	priv, secp33, hot := testSecpKeyFromSeed(t, 5)
	defer clearKeyInt(priv.D)
	pk, err := GetBLS12381PublicKey(priv)
	require.NoError(t, err)

	dsts := [][]byte{
		DSTBLS12381PoP,
		DSTBLS12381VRF,
		DSTBLS12381BlockProposer,
		DSTBLS12381CertChain,
	}
	msg := []byte("domain-separation-test-message")
	for i, signDST := range dsts {
		sig, err := BLS12381Sign(priv, msg, signDST)
		require.NoError(t, err)
		for j, verifyDST := range dsts {
			err := BLS12381Verify(pk, msg, sig, verifyDST)
			if i == j {
				require.NoError(t, err, "same DST [%d] verification failed", i)
			} else {
				require.Error(t, err, "cross-DST replay [%d -> %d] must fail", i, j)
			}
		}
	}

	                                        
	pop, err := SignBLS12381PoP(priv, 51025, hot, secp33)
	require.NoError(t, err)
	require.NoError(t, VerifyBLS12381PoP(51025, hot, secp33, pk, pop))
	require.Error(t, VerifyBLS12381PoP(50120, hot, secp33, pk, pop), "cross-chain PoP replay must fail")
	require.Error(t, VerifyBLS12381PoP(51025, "0x0000000000000000000000000000000000000001", secp33, pk, pop))
	otherSecp := bytes.Clone(secp33)
	otherSecp[len(otherSecp)-1] ^= 1
	require.Error(t, VerifyBLS12381PoP(51025, hot, otherSecp, pk, pop))

	                                                          
	out, proof, err := GenerateVRFBLS12381ForChain(priv, 51025, 100, 2, "parent-99", types.NodeID(hot))
	require.NoError(t, err)
	require.Len(t, proof, VRFBLS12381ProofSize)
	require.Len(t, out, VRFOutputSize)

	wantOut := sha256.Sum256(append([]byte("dex/vrf-output/v2\x00"), proof...))
	require.Equal(t, wantOut[:], out)

	require.NoError(t, VerifyVRFBLS12381ForChain(pk, 51025, 100, 2, "parent-99", types.NodeID(hot), proof, out))
	require.Error(t, VerifyVRFBLS12381ForChain(pk, 50120, 100, 2, "parent-99", types.NodeID(hot), proof, out), "cross-chain VRF replay must fail")
	require.Error(t, VerifyVRFBLS12381ForChain(pk, 51025, 101, 2, "parent-99", types.NodeID(hot), proof, out))
	require.Error(t, VerifyVRFBLS12381ForChain(pk, 51025, 100, 3, "parent-99", types.NodeID(hot), proof, out))
	require.Error(t, VerifyVRFBLS12381ForChain(pk, 51025, 100, 2, "parent-98", types.NodeID(hot), proof, out))
	require.Error(t, VerifyVRFBLS12381ForChain(pk, 51025, 100, 2, "parent-99", types.NodeID("other"), proof, out))

	                             
	mutProof := append(bytes.Clone(proof), 0x01)
	mutOut := sha256.Sum256(append([]byte("dex/vrf-output/v2\x00"), mutProof...))
	require.Error(t, VerifyVRFBLS12381ForChain(pk, 51025, 100, 2, "parent-99", types.NodeID(hot), mutProof, mutOut[:]))

	                                                
	prevChainID := pb.GetDefaultChainID()
	t.Cleanup(func() { pb.SetDefaultChainID(prevChainID) })
	pb.SetDefaultChainID(51025)
	provider := NewVRFProvider()
	pOut, pProof, err := provider.GenerateVRFBLS12381(priv, 100, 2, "parent-99", types.NodeID(hot))
	require.NoError(t, err)
	require.Equal(t, proof, pProof)
	require.Equal(t, out, pOut)
	require.NoError(t, provider.VerifyVRFBLS12381(pk, 100, 2, "parent-99", types.NodeID(hot), pProof, pOut))
	pb.SetDefaultChainID(50120)
	require.Error(t, provider.VerifyVRFBLS12381(pk, 100, 2, "parent-99", types.NodeID(hot), pProof, pOut))
}

                                                                                                                 
func TestBLS12381HKDFDeterminismRangeAndZeroize(t *testing.T) {
	r := fr.Modulus()
	for _, seedByte := range []byte{1, 17, 255} {
		priv, secp33, hot := testSecpKeyFromSeed(t, seedByte)
		defer clearKeyInt(priv.D)

		                                                                    
		var ikm [32]byte
		priv.D.FillBytes(ikm[:])
		salt := sha256.Sum256([]byte("DEX-BLS12381-KEYGEN-V1-SALT-"))
		info := append([]byte("dex/bls12381-sk/v1"), 0x00, 0x00, 0x30)
		var okm [48]byte
		_, err := io.ReadFull(hkdf.New(sha256.New, ikm[:], salt[:], info), okm[:])
		require.NoError(t, err)
		wantSK := new(big.Int).SetBytes(okm[:])
		wantSK.Mod(wantSK, r)

		sk1, err := DeriveBLS12381PrivateKey(priv)
		require.NoError(t, err)
		defer clearKeyInt(sk1)
		sk2, err := DeriveBLS12381PrivateKey(priv)
		require.NoError(t, err)
		defer clearKeyInt(sk2)

		require.Zero(t, sk1.Cmp(sk2), "HKDF derivation must be deterministic")
		require.Zero(t, sk1.Cmp(wantSK), "HKDF derivation must match RFC 5869 reference")
		require.Positive(t, sk1.Sign(), "sk must be >= 1")
		require.Negative(t, sk1.Cmp(r), "sk must be < r")

		                                      
		km := NewKeyManager()
		require.NoError(t, km.InitKeyBytes(ikm[:]))
		wantPK, err := GetBLS12381PublicKey(priv)
		require.NoError(t, err)
		gotPK := km.GetBLS12381PublicKeyBytes()
		require.Equal(t, wantPK, gotPK)

		                     
		gotPK[0] ^= 0xff
		require.Equal(t, wantPK, km.GetBLS12381PublicKeyBytes())

		sig, err := km.SignBLS12381([]byte("km-msg"), DSTBLS12381BlockProposer)
		require.NoError(t, err)
		require.NoError(t, BLS12381Verify(wantPK, []byte("km-msg"), sig, DSTBLS12381BlockProposer))

		pop, err := km.SignBLS12381PoP(51025, hot)
		require.NoError(t, err)
		require.NoError(t, VerifyBLS12381PoP(51025, hot, secp33, wantPK, pop))

		vrfOut, vrfProof, err := km.GenerateVRFBLS12381(9, 1, "parent-8", types.NodeID(hot))
		require.NoError(t, err)
		require.NoError(t, NewVRFProvider().VerifyVRFBLS12381(wantPK, 9, 1, "parent-8", types.NodeID(hot), vrfProof, vrfOut))

		                                                          
		privD := km.privateKey.D
		privWords := privD.Bits()
		privWords = privWords[:cap(privWords)]
		cachedBLS12381 := km.bls12381PubKey

		km.Zeroize()
		require.False(t, km.HasPrivateKey())
		require.Empty(t, km.GetBLS12381PublicKeyBytes())
		require.Empty(t, km.PublicKeyBytes())
		require.Empty(t, km.GetAddress())
		require.Zero(t, privD.Sign())
		for _, w := range privWords {
			require.Zero(t, w, "privateKey.D backing words must be wiped")
		}
		for _, b := range cachedBLS12381 {
			require.Zero(t, b, "cached bls12381PubKey backing bytes must be wiped")
		}
		_, err = km.SignBLS12381([]byte("after-zeroize"), DSTBLS12381BlockProposer)
		require.Error(t, err)
		_, err = km.SignBLS12381PoP(51025, hot)
		require.Error(t, err)
		_, _, err = km.GenerateVRFBLS12381(9, 1, "parent-8", types.NodeID(hot))
		require.Error(t, err)
	}

	                                             
	for _, km := range []*KeyManager{nil, NewKeyManager()} {
		km.Zeroize()
		require.Empty(t, km.GetBLS12381PublicKeyBytes())
		_, err := km.SignBLS12381([]byte("m"), DSTBLS12381BlockProposer)
		require.Error(t, err)
		_, err = km.SignBLS12381PoP(51025, "0x1111111111111111111111111111111111111111")
		require.Error(t, err)
		_, _, err = km.GenerateVRFBLS12381(1, 0, "p", "n")
		require.Error(t, err)
	}
}

                                                               
func TestBLS12381AggregateSignAndVerifySizes(t *testing.T) {
	msg := []byte("certchain-checkpoint-digest-v4")
	for _, size := range []int{1, 4, 20, 67, 100} {
		t.Run(fmt.Sprintf("signers-%d", size), func(t *testing.T) {
			pks := make([][]byte, size)
			pts := make([]bls12381.G2Affine, size)
			sigs := make([][]byte, size)
			for i := 0; i < size; i++ {
				priv, _, _ := testSecpKeyFromSeed(t, byte(i+1))
				defer clearKeyInt(priv.D)
				pk, err := GetBLS12381PublicKey(priv)
				require.NoError(t, err)
				pt, err := DecodeCanonicalBLS12381PublicKey(pk)
				require.NoError(t, err)
				sig, err := BLS12381Sign(priv, msg, DSTBLS12381CertChain)
				require.NoError(t, err)
				pks[i] = pk
				pts[i] = pt
				sigs[i] = sig
			}
			aggSig, err := AggregateBLS12381Signatures(sigs)
			require.NoError(t, err)
			require.Len(t, aggSig, BLS12381SignatureSize)

			require.NoError(t, BLS12381AggregateVerify(pks, msg, aggSig, DSTBLS12381CertChain))
			require.NoError(t, BLS12381AggregateVerifyPoints(pts, msg, aggSig, DSTBLS12381CertChain))
			require.Error(t, BLS12381AggregateVerify(pks, []byte("wrong-msg"), aggSig, DSTBLS12381CertChain))
			if size > 1 {
				require.Error(t, BLS12381AggregateVerify(pks[:size-1], msg, aggSig, DSTBLS12381CertChain))
				require.Error(t, BLS12381AggregateVerifyPoints(pts[:size-1], msg, aggSig, DSTBLS12381CertChain))
			}
		})
	}
}

                                               
                                                                           
                                               

func BenchmarkBLS12381Sign(b *testing.B) {
	priv, _, _ := testSecpKeyFromSeed(b, 1)
	defer clearKeyInt(priv.D)
	msg := []byte("benchmark-block-header-digest")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := BLS12381Sign(priv, msg, DSTBLS12381BlockProposer); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBLS12381Verify(b *testing.B) {
	priv, _, _ := testSecpKeyFromSeed(b, 1)
	defer clearKeyInt(priv.D)
	pk, err := GetBLS12381PublicKey(priv)
	if err != nil {
		b.Fatal(err)
	}
	msg := []byte("benchmark-block-header-digest")
	sig, err := BLS12381Sign(priv, msg, DSTBLS12381BlockProposer)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := BLS12381Verify(pk, msg, sig, DSTBLS12381BlockProposer); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBLS12381AggregateVerify(b *testing.B) {
	msg := []byte("benchmark-certchain-digest")
	for _, size := range []int{4, 20, 67, 100} {
		pks := make([][]byte, size)
		pts := make([]bls12381.G2Affine, size)
		sigs := make([][]byte, size)
		for i := 0; i < size; i++ {
			priv, _, _ := testSecpKeyFromSeed(b, byte(i+1))
			pk, err := GetBLS12381PublicKey(priv)
			if err != nil {
				b.Fatal(err)
			}
			pt, err := DecodeCanonicalBLS12381PublicKey(pk)
			if err != nil {
				b.Fatal(err)
			}
			sig, err := BLS12381Sign(priv, msg, DSTBLS12381CertChain)
			if err != nil {
				b.Fatal(err)
			}
			clearKeyInt(priv.D)
			pks[i] = pk
			pts[i] = pt
			sigs[i] = sig
		}
		aggSig, err := AggregateBLS12381Signatures(sigs)
		if err != nil {
			b.Fatal(err)
		}

		b.Run(fmt.Sprintf("bytes/S=%d", size), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if err := BLS12381AggregateVerify(pks, msg, aggSig, DSTBLS12381CertChain); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("points/S=%d", size), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if err := BLS12381AggregateVerifyPoints(pts, msg, aggSig, DSTBLS12381CertChain); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkBLS12381VRF(b *testing.B) {
	priv, _, hot := testSecpKeyFromSeed(b, 1)
	defer clearKeyInt(priv.D)
	pk, err := GetBLS12381PublicKey(priv)
	if err != nil {
		b.Fatal(err)
	}
	out, proof, err := GenerateVRFBLS12381ForChain(priv, 51025, 1000, 0, "parent-999", types.NodeID(hot))
	if err != nil {
		b.Fatal(err)
	}

	b.Run("generate", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, _, err := GenerateVRFBLS12381ForChain(priv, 51025, 1000, 0, "parent-999", types.NodeID(hot)); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("verify", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if err := VerifyVRFBLS12381ForChain(pk, 51025, 1000, 0, "parent-999", types.NodeID(hot), proof, out); err != nil {
				b.Fatal(err)
			}
		}
	})
}
