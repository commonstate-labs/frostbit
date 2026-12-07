                                 
                                 

package roast

import (
	"crypto/sha256"
	"math/big"
	"testing"

	"dex/frost/core/curve"
	frostcore "dex/frost/core/frost"
	"dex/pb"

	"golang.org/x/crypto/sha3"
)

                                                         
func TestComputeBindingCoefficient(t *testing.T) {
	group := curve.NewSecp256k1Group()

	                      
	nonces := []SignerNonce{
		{
			SignerID:     1,
			HidingPoint:  group.ScalarBaseMult(big.NewInt(100)),
			BindingPoint: group.ScalarBaseMult(big.NewInt(200)),
		},
		{
			SignerID:     2,
			HidingPoint:  group.ScalarBaseMult(big.NewInt(300)),
			BindingPoint: group.ScalarBaseMult(big.NewInt(400)),
		},
	}

	msg := sha256.Sum256([]byte("test message"))

	                     
	rho1 := ComputeBindingCoefficient(1, msg[:], nonces, group)
	rho2 := ComputeBindingCoefficient(2, msg[:], nonces, group)

	                                                
	if rho1.Cmp(rho2) == 0 {
		t.Error("Different signers should have different binding coefficients")
	}

	                                                      
	rho1Again := ComputeBindingCoefficient(1, msg[:], nonces, group)
	if rho1.Cmp(rho1Again) != 0 {
		t.Error("Same input should produce same binding coefficient")
	}

	t.Logf("rho_1 = %x", rho1.Bytes())
	t.Logf("rho_2 = %x", rho2.Bytes())
}

                                                   
func TestComputeGroupCommitment(t *testing.T) {
	group := curve.NewSecp256k1Group()

	                      
	nonces := []SignerNonce{
		{
			SignerID:     1,
			HidingNonce:  big.NewInt(100),
			BindingNonce: big.NewInt(200),
			HidingPoint:  group.ScalarBaseMult(big.NewInt(100)),
			BindingPoint: group.ScalarBaseMult(big.NewInt(200)),
		},
		{
			SignerID:     2,
			HidingNonce:  big.NewInt(300),
			BindingNonce: big.NewInt(400),
			HidingPoint:  group.ScalarBaseMult(big.NewInt(300)),
			BindingPoint: group.ScalarBaseMult(big.NewInt(400)),
		},
	}

	msg := sha256.Sum256([]byte("test message"))

	R, err := ComputeGroupCommitment(nonces, msg[:], group)
	if err != nil {
		t.Fatalf("ComputeGroupCommitment failed: %v", err)
	}

	                           
	if R.X.Cmp(big.NewInt(0)) == 0 && R.Y.Cmp(big.NewInt(0)) == 0 {
		t.Error("Group commitment should not be zero point")
	}

	t.Logf("R.X = %x", R.X.Bytes())
}

                                             
func TestComputeChallenge(t *testing.T) {
	group := curve.NewSecp256k1Group()

	R := group.ScalarBaseMult(big.NewInt(12345))
	Px := group.ScalarBaseMult(big.NewInt(67890)).X
	msg := sha256.Sum256([]byte("test message"))

	e := ComputeChallenge(R, Px, msg[:], group)

	                                    
	if e.Cmp(group.Order()) >= 0 {
		t.Error("Challenge should be less than group order")
	}

	                  
	e2 := ComputeChallenge(R, Px, msg[:], group)
	if e.Cmp(e2) != 0 {
		t.Error("Same input should produce same challenge")
	}

	t.Logf("e = %x", e.Bytes())
}

                                      
func TestSelectSubset(t *testing.T) {
	signerIDs := []int{1, 2, 3, 4, 5}
	threshold := 3
	seed := []byte("test_seed")

	                          
	subset := SelectSubset(signerIDs, threshold, seed, 0)
	if len(subset) != threshold+1 {
		t.Errorf("Expected %d signers, got %d", threshold+1, len(subset))
	}

	                  
	subset2 := SelectSubset(signerIDs, threshold, seed, 0)
	for i := range subset {
		if subset[i] != subset2[i] {
			t.Error("Same seed should produce same subset")
		}
	}

	                                             
	subset3 := SelectSubset(signerIDs, threshold, seed, 1)
	different := false
	for i := range subset {
		if subset[i] != subset3[i] {
			different = true
			break
		}
	}
	if !different {
		t.Error("Different retry count should produce different subset")
	}

	t.Logf("Subset (retry 0): %v", subset)
	t.Logf("Subset (retry 1): %v", subset3)
}

                                             
func TestAggregateSignatures(t *testing.T) {
	group := curve.NewSecp256k1Group()

	                     
	R := group.ScalarBaseMult(big.NewInt(99999))

	                           
	shares := []SignerShare{
		{SignerID: 1, Share: big.NewInt(111)},
		{SignerID: 2, Share: big.NewInt(222)},
		{SignerID: 3, Share: big.NewInt(333)},
	}

	sig, err := AggregateSignatures(R, shares, group)
	if err != nil {
		t.Fatalf("AggregateSignatures failed: %v", err)
	}

	                     
	if len(sig) != 64 {
		t.Errorf("Expected 64 bytes signature, got %d", len(sig))
	}

	                                       
	RxBytes := make([]byte, 32)
	R.X.FillBytes(RxBytes)
	for i := 0; i < 32; i++ {
		if sig[i] != RxBytes[i] {
			t.Error("First 32 bytes should be R.x")
			break
		}
	}

	t.Logf("Signature: %x", sig)
}

                                                       
func TestComputePartialSignature(t *testing.T) {
	group := curve.NewSecp256k1Group()
	order := group.Order()

	               
	hidingNonce := big.NewInt(100)
	bindingNonce := big.NewInt(200)
	share := big.NewInt(12345)
	rho := big.NewInt(5)
	lambda := big.NewInt(3)
	e := big.NewInt(7)

	z := ComputePartialSignature(1, hidingNonce, bindingNonce, share, rho, lambda, e, group)

	                     
	                               
	expected := new(big.Int).Mul(rho, bindingNonce)
	expected.Add(expected, hidingNonce)
	expected.Mod(expected, order)

	term := new(big.Int).Mul(lambda, e)
	term.Mul(term, share)
	term.Mod(term, order)

	expected.Add(expected, term)
	expected.Mod(expected, order)

	if z.Cmp(expected) != 0 {
		t.Errorf("Partial signature mismatch: expected %s, got %s", expected.String(), z.String())
	}

	t.Logf("z = %s", z.String())
}

                                                           
func TestComputeLagrangeCoefficients(t *testing.T) {
	group := curve.NewSecp256k1Group()

	signerIDs := []int{1, 2, 3}
	lambdas := ComputeLagrangeCoefficientsForSet(signerIDs, group.Order())

	                                    
	for _, id := range signerIDs {
		if lambdas[id] == nil {
			t.Errorf("Missing lambda for signer %d", id)
		}
	}

	                                                  
	                                    
	for id, lambda := range lambdas {
		if lambda.Cmp(big.NewInt(0)) == 0 {
			t.Errorf("Lambda for signer %d should not be zero", id)
		}
		t.Logf("lambda_%d = %s", id, lambda.String())
	}
}

                                                                                                                     
func TestThreshold3Of4Secp256k1EVM(t *testing.T) {
	group := curve.NewSecp256k1Group()
	order := group.Order()

	                                                                                                                          
	var evenSecret, oddSecret *big.Int
	for a0 := int64(2); a0 < 1000 && (evenSecret == nil || oddSecret == nil); a0++ {
		P := group.ScalarBaseMult(big.NewInt(a0))
		if P.Y.Bit(0) == 0 && evenSecret == nil {
			evenSecret = big.NewInt(a0)
		} else if P.Y.Bit(0) == 1 && oddSecret == nil {
			oddSecret = big.NewInt(a0)
		}
	}
	if evenSecret == nil || oddSecret == nil {
		t.Fatal("failed to locate even/odd secrets")
	}

	evalPoly := func(a0, a1, a2 *big.Int, id int) *big.Int {
		x := big.NewInt(int64(id))
		x2 := new(big.Int).Mul(x, x)
		res := new(big.Int).Set(a0)
		res.Add(res, new(big.Int).Mul(a1, x))
		res.Add(res, new(big.Int).Mul(a2, x2))
		return res.Mod(res, order)
	}

	seenEvenR, seenOddR := false, false
	for _, tc := range []struct {
		name   string
		secret *big.Int
	}{
		{"even-group-Py", evenSecret},
		{"odd-group-Py", oddSecret},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a1 := big.NewInt(987654321)
			a2 := big.NewInt(123456789)
			groupPub := group.ScalarBaseMult(tc.secret)
			negateShare := groupPub.Y.Bit(0) == 1
			px32 := make([]byte, 32)
			groupPub.X.FillBytes(px32)

			allShares := map[int]*big.Int{
				1: evalPoly(tc.secret, a1, a2, 1),
				2: evalPoly(tc.secret, a1, a2, 2),
				3: evalPoly(tc.secret, a1, a2, 3),
				4: evalPoly(tc.secret, a1, a2, 4),
			}

			                                                                     
			subsets := [][]int{{1, 2, 3}, {1, 2, 4}, {1, 3, 4}, {2, 3, 4}}
			for round, subset := range subsets {
				h := sha3.NewLegacyKeccak256()
				h.Write([]byte(tc.name))
				h.Write([]byte{byte(round + 1)})
				digest := h.Sum(nil)

				nonces := make([]SignerNonce, len(subset))
				for i, id := range subset {
					hk := big.NewInt(int64(1000 + round*37 + id*13))
					bk := big.NewInt(int64(2000 + round*53 + id*17))
					nonces[i] = SignerNonce{
						SignerID:     id,
						HidingNonce:  hk,
						BindingNonce: bk,
						HidingPoint:  group.ScalarBaseMult(hk),
						BindingPoint: group.ScalarBaseMult(bk),
					}
				}
				R, err := ComputeGroupCommitment(nonces, digest, group)
				if err != nil {
					t.Fatalf("ComputeGroupCommitment: %v", err)
				}
				if R.Y.Bit(0) == 0 {
					seenEvenR = true
				} else {
					seenOddR = true
				}
				e := ComputeChallengeEVM(R, groupPub.X, digest, group)
				lambdas := ComputeLagrangeCoefficientsForSet(subset, order)

				partSigs := make([]SignerShare, len(subset))
				for i, n := range nonces {
					rho := ComputeBindingCoefficient(n.SignerID, digest, nonces, group)
					z := ComputePartialSignatureEVM(n.SignerID, n.HidingNonce, n.BindingNonce, allShares[n.SignerID], rho, lambdas[n.SignerID], e, group, negateShare)
					partSigs[i] = SignerShare{SignerID: n.SignerID, Share: z}
				}
				sig, err := AggregateSignaturesEVM(e, partSigs, group)
				if err != nil {
					t.Fatalf("AggregateSignaturesEVM: %v", err)
				}
				valid, err := frostcore.Verify(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, px32, digest, sig)
				if err != nil || !valid {
					t.Fatalf("subset %v verify failed: valid=%v err=%v", subset, valid, err)
				}
			}
		})
	}
	if !seenEvenR || !seenOddR {
		t.Fatalf("expected both even and odd R.y across rounds: even=%v odd=%v", seenEvenR, seenOddR)
	}
}
