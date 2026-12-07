package adapters

import (
	"math/big"
	"testing"

	"dex/frost/core/curve"
	"dex/pb"
)

func TestSecp256k1EVMDKGAndROASTExecutors(t *testing.T) {
	factory := NewDefaultCryptoExecutorFactory()

	dkgExec, err := factory.NewDKGExecutor(int32(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM))
	if err != nil {
		t.Fatalf("NewDKGExecutor(EVM) failed: %v", err)
	}
	grp := curve.NewSecp256k1Group()

	                                                                                              
	g2 := grp.SerializePoint(grp.ScalarBaseMult(big.NewInt(2)))
	g3 := grp.SerializePoint(grp.ScalarBaseMult(big.NewInt(3)))
	pub := dkgExec.ComputeGroupPubkey([][]byte{g2, g3})
	if len(pub) != 33 {
		t.Fatalf("expected 33-byte group pubkey, got len=%d", len(pub))
	}
	if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(pub[1:33]); err != nil {
		t.Fatalf("group pubkey failed EVM validation: %v", err)
	}

	                                                                                      
	n := grp.Order()
	g1 := grp.SerializePoint(grp.ScalarBaseMult(big.NewInt(1)))
	if bad := dkgExec.ComputeGroupPubkey([][]byte{g1}); bad != nil {
		t.Fatalf("expected nil when group pubkey equals +G, got %x", bad)
	}
	                                                                      
	gNeg1 := grp.SerializePoint(grp.ScalarBaseMult(new(big.Int).Sub(n, big.NewInt(1))))
	if bad := dkgExec.ComputeGroupPubkey([][]byte{gNeg1}); bad != nil {
		t.Fatalf("expected nil when group pubkey equals -G, got %x", bad)
	}
	                                                                                 
	if bad := dkgExec.ComputeGroupPubkey([][]byte{g1, gNeg1}); bad != nil {
		t.Fatalf("expected nil when group pubkey is infinity, got %x", bad)
	}

	roastExec, err := factory.NewROASTExecutor(int32(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM))
	if err != nil {
		t.Fatalf("NewROASTExecutor(EVM) failed: %v", err)
	}
	if _, ok := roastExec.(*Secp256k1EVMROASTExecutor); !ok {
		t.Fatalf("expected *Secp256k1EVMROASTExecutor, got %T", roastExec)
	}
}
