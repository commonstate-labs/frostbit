package txverify

import (
	"crypto/sha256"
	"encoding/hex"
	"math/big"
	"strconv"
	"strings"
	"testing"

	"dex/assetid"
	"dex/pb"
	"dex/protocol"
	"dex/utils"

	"github.com/ethereum/go-ethereum/crypto"
)

func TestV11PQAndSessionDispatchAndAntiDowngrade(t *testing.T) {
	privPQ, _, pubPQ, pqAddr, err := utils.GenerateMLDSA65Key()
	if err != nil {
		t.Fatalf("GenerateMLDSA65Key: %v", err)
	}
	km := utils.NewKeyManager()
	if err := km.InitKeyRandom(); err != nil {
		t.Fatalf("InitKeyRandom: %v", err)
	}
	evmAddr := km.GetAddress()

	                                  
	txPQ := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base:         &pb.BaseMessage{FromAddress: pqAddr, Fee: "1000", Nonce: 1, ChainId: protocol.ProductionChainID},
		To:           evmAddr,
		TokenAddress: assetid.FB,
		Amount:       "100",
	}}}
	if _, err := SignWithMLDSA65(txPQ, privPQ); err != nil {
		t.Fatalf("SignWithMLDSA65: %v", err)
	}
	if err := VerifyAtHeight(txPQ, protocol.ProductionChainID, protocol.ProductionV11ActivationHeight-1); err == nil {
		t.Fatal("pq1 tx must fail before v1.1 activation height")
	}
	if err := VerifyAtHeight(txPQ, protocol.ProductionChainID, protocol.ProductionV11ActivationHeight); err != nil {
		t.Fatalf("pq1 tx must pass at v1.1 activation height: %v", err)
	}

	                                                            
	badPQWithSecp := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base:         &pb.BaseMessage{FromAddress: pqAddr, Fee: "1000", Nonce: 2, ChainId: protocol.ProductionChainID},
		To:           evmAddr,
		TokenAddress: assetid.FB,
		Amount:       "100",
	}}}
	if _, err := SignWithKeyManager(badPQWithSecp, km); err != nil {
		t.Fatalf("SignWithKeyManager: %v", err)
	}
	if err := VerifyAtHeight(badPQWithSecp, protocol.ProductionChainID, protocol.ProductionV11ActivationHeight); err == nil {
		t.Fatal("pq1 tx signed with secp256k1 must be rejected")
	}

	                                                           
	badEVMWithPQ := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base:         &pb.BaseMessage{FromAddress: evmAddr, Fee: "1000", Nonce: 1, ChainId: protocol.ProductionChainID},
		To:           pqAddr,
		TokenAddress: assetid.FB,
		Amount:       "100",
	}}}
	if _, err := SignWithMLDSA65(badEVMWithPQ, privPQ); err != nil {
		t.Fatalf("SignWithMLDSA65: %v", err)
	}
	if err := VerifyAtHeight(badEVMWithPQ, protocol.ProductionChainID, protocol.ProductionV11ActivationHeight); err == nil {
		t.Fatal("0x tx signed with ML-DSA-65 must be rejected")
	}

	                                                             
	sid := protocol.DeriveSessionID(protocol.ProductionChainID, evmAddr, 1, byte(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX), km.PublicKeyBytes())
	saddr := protocol.SessionAddressFromID(sid)
	poisonTx := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base:         &pb.BaseMessage{FromAddress: evmAddr, Fee: "1000", Nonce: 1, ChainId: protocol.ProductionChainID},
		To:           saddr,
		TokenAddress: assetid.FB,
		Amount:       "100",
	}}}
	if _, err := SignWithKeyManager(poisonTx, km); err != nil {
		t.Fatalf("SignWithKeyManager: %v", err)
	}
	if err := VerifyAtHeight(poisonTx, protocol.ProductionChainID, protocol.ProductionV11ActivationHeight); err == nil {
		t.Fatal("transfer to session address must be rejected")
	}

	                                                                            
	sessOrder := &pb.AnyTx{Content: &pb.AnyTx_FutureOrderTx{FutureOrderTx: &pb.FutureOrderTx{
		Base:     &pb.BaseMessage{FromAddress: saddr, Fee: "1000", Nonce: 1, ChainId: protocol.ProductionChainID},
		Pair:     protocol.OraclePerpPair("BTC"),
		Side:     1,
		Quantity: "100000000",
		Price:    "50000000000000000000000",
		Leverage: 5,
	}}}
	if _, err := SignWithMLDSA65(sessOrder, privPQ); err != nil {
		t.Fatalf("SignWithMLDSA65 session order: %v", err)
	}
	if err := VerifyAtHeight(sessOrder, protocol.ProductionChainID, protocol.ProductionV11ActivationHeight-1); err == nil {
		t.Fatal("session order must fail before v1.1 activation")
	}
	if err := VerifyAtHeight(sessOrder, protocol.ProductionChainID, protocol.ProductionV11ActivationHeight); err != nil {
		t.Fatalf("session ML-DSA-65 order must pass after v1.1 activation: %v", err)
	}
	                           
	sessTransfer := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base:         &pb.BaseMessage{FromAddress: saddr, Fee: "1000", Nonce: 2, ChainId: protocol.ProductionChainID},
		To:           evmAddr,
		TokenAddress: assetid.FB,
		Amount:       "100",
	}}}
	if _, err := SignWithMLDSA65(sessTransfer, privPQ); err != nil {
		t.Fatalf("SignWithMLDSA65: %v", err)
	}
	if err := VerifyAtHeight(sessTransfer, protocol.ProductionChainID, protocol.ProductionV11ActivationHeight); err == nil {
		t.Fatal("session transfer must be rejected")
	}
	                                    
	sessOrder.GetBase().PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)] = km.PublicKeyBytes()
	sessOrder.GetBase().TxId = sessOrder.GenerateTxID()
	d := sha256.Sum256([]byte(sessOrder.GetBase().TxId))
	sig, _ := km.Sign(d[:])
	sessOrder.GetBase().Signature = sig
	if err := VerifyAtHeight(sessOrder, protocol.ProductionChainID, protocol.ProductionV11ActivationHeight); err == nil {
		t.Fatal("session tx with two public keys must be rejected")
	}
	_ = pubPQ
}

func TestBuildWalletActionForChainAtHeightGatesV11(t *testing.T) {
	priv, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	acct := strings.ToLower(crypto.PubkeyToAddress(priv.PublicKey).Hex())
	_, _, _, pqAddr, err := utils.GenerateMLDSA65Key()
	if err != nil {
		t.Fatal(err)
	}
	sign := func(intent Local20WalletActionIntent) []byte {
		digest, dErr := WalletActionDigestForChain(protocol.ProductionChainID, intent)
		if dErr != nil {
			t.Fatalf("digest failed for %s: %v", intent.Action, dErr)
		}
		sig, sErr := crypto.Sign(digest[:], priv)
		if sErr != nil {
			t.Fatal(sErr)
		}
		sig[64] += 27
		return sig
	}
	                                                                                       
	const actH = protocol.ProductionV11ActivationHeight
	expiry := strconv.FormatUint(actH+1000, 10)
	sessIntent := Local20WalletActionIntent{
		Account:          acct,
		Action:           "session_create",
		Nonce:            "1",
		ValidUntilHeight: expiry,
		Fields: map[string]string{
			"sessionAlgo":     "SIGN_ALGO_ECDSA_SECP256K1_DEX",
			"sessionPubKey":   "0x" + hex.EncodeToString(crypto.CompressPubkey(&priv.PublicKey)),
			"allowedPairs":    protocol.OraclePerpPair("BTC"),
			"maxLeverage":     "5",
			"expiresAtHeight": expiry,
			"initialFunds":    "",
		},
	}
	sessSig := sign(sessIntent)
	if _, err := BuildWalletActionForChainAtHeight(protocol.ProductionChainID, actH-1, sessIntent, sessSig); err == nil {
		t.Fatal("must reject session_create wallet action before activation")
	}
	if _, err := BuildWalletActionForChainAtHeight(protocol.ProductionChainID, actH, sessIntent, sessSig); err != nil {
		t.Fatalf("must accept session_create wallet action at activation: %v", err)
	}

	pqIntent := Local20WalletActionIntent{
		Account:          acct,
		Action:           "transfer",
		Nonce:            "2",
		ValidUntilHeight: expiry,
		Fields: map[string]string{
			"to":     pqAddr,
			"asset":  assetid.FB,
			"amount": big.NewInt(1000).String(),
		},
	}
	pqSig := sign(pqIntent)
	if _, err := BuildWalletActionForChainAtHeight(protocol.ProductionChainID, actH-1, pqIntent, pqSig); err == nil {
		t.Fatal("must reject transfer to pq1 wallet action before activation")
	}
	if _, err := BuildWalletActionForChainAtHeight(protocol.ProductionChainID, actH, pqIntent, pqSig); err != nil {
		t.Fatalf("must accept transfer to pq1 wallet action at activation: %v", err)
	}
}
