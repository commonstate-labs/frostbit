package roast

import (
	"bytes"
	"math/big"
	"testing"

	"dex/frost/core/curve"
	"dex/pb"
)

func TestSecp256k1EVMHelpersParityAndNoOpNonce(t *testing.T) {
	algo := pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM
	if got := getPointSize(algo); got != 33 {
		t.Fatalf("getPointSize(EVM) = %d, want 33", got)
	}

	grp := curve.NewSecp256k1Group()
	n := grp.Order()

	var evenPub33, oddPub33 []byte
	for d := int64(2); d < 100 && (evenPub33 == nil || oddPub33 == nil); d++ {
		pt := grp.ScalarBaseMult(big.NewInt(d))
		ser := grp.SerializePoint(pt)
		if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(ser[1:33]); err != nil {
			continue
		}
		if ser[0] == 0x02 && evenPub33 == nil {
			evenPub33 = ser
		} else if ser[0] == 0x03 && oddPub33 == nil {
			oddPub33 = ser
		}
	}
	if evenPub33 == nil || oddPub33 == nil {
		t.Fatal("failed to locate even/odd secp256k1 pubkeys")
	}

	                                                        
	pt, err := decodeSerializedPoint(algo, oddPub33)
	if err != nil || pt.Y.Bit(0) != 1 {
		t.Fatalf("decodeSerializedPoint(oddPub33): pt=%+v err=%v", pt, err)
	}

	                                                                         
	pxEven, pxEvenBig, err := deriveSigningPubkeyForTask(algo, evenPub33, nil)
	if err != nil || len(pxEven) != 32 || !bytes.Equal(pxEven, evenPub33[1:33]) || pxEvenBig.Cmp(new(big.Int).SetBytes(pxEven)) != 0 {
		t.Fatalf("deriveSigningPubkeyForTask(even): len=%d err=%v", len(pxEven), err)
	}
	pxOdd, _, err := deriveSigningPubkeyForTask(algo, oddPub33, nil)
	if err != nil || len(pxOdd) != 32 || !bytes.Equal(pxOdd, oddPub33[1:33]) {
		t.Fatalf("deriveSigningPubkeyForTask(odd): len=%d err=%v", len(pxOdd), err)
	}
	if _, _, err := deriveSigningPubkeyForTask(algo, evenPub33, make([]byte, 32)); err == nil {
		t.Fatal("expected error when non-empty tweak supplied for EVM secp256k1")
	}

	                                                                                             
	rawShare := big.NewInt(12345)
	rawShareBytes := make([]byte, 32)
	rawShare.FillBytes(rawShareBytes)

	sEven, negatedEven, tweakedEven, err := deriveTaskSecretShare(algo, evenPub33, rawShareBytes, nil)
	if err != nil || negatedEven || tweakedEven || sEven.Cmp(rawShare) != 0 {
		t.Fatalf("even share: val=%v neg=%v tweak=%v err=%v", sEven, negatedEven, tweakedEven, err)
	}
	sOdd, negatedOdd, tweakedOdd, err := deriveTaskSecretShare(algo, oddPub33, rawShareBytes, nil)
	wantNeg := new(big.Int).Sub(n, rawShare)
	if err != nil || !negatedOdd || tweakedOdd || sOdd.Cmp(wantNeg) != 0 {
		t.Fatalf("odd share: val=%v want=%v neg=%v tweak=%v err=%v", sOdd, wantNeg, negatedOdd, tweakedOdd, err)
	}
	if _, _, _, err := deriveTaskSecretShare(algo, oddPub33, rawShareBytes, make([]byte, 32)); err == nil {
		t.Fatal("expected error when tweak supplied to deriveTaskSecretShare for EVM secp256k1")
	}

	                                                                                                        
	hNonce := big.NewInt(777)
	bNonce := big.NewInt(888)
	oddCommit := CurvePoint{X: pt.X, Y: pt.Y}
	adjH, adjB := adjustNoncePairForBIP340(algo, oddCommit, hNonce, bNonce)
	if adjH.Cmp(hNonce) != 0 || adjB.Cmp(bNonce) != 0 {
		t.Fatalf("adjustNoncePairForBIP340 flipped EVM nonce on odd R.y! got (%v,%v) want (%v,%v)", adjH, adjB, hNonce, bNonce)
	}
	                                                
	bipH, bipB := adjustNoncePairForBIP340(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340, oddCommit, hNonce, bNonce)
	if bipH.Cmp(hNonce) == 0 || bipB.Cmp(bNonce) == 0 {
		t.Fatal("BIP340 should flip nonce on odd R.y")
	}
}
