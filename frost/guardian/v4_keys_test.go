package guardian

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"testing"

	"dex/frost/core/curve"
	frostcrypto "dex/frost/core/frost"
	"dex/pb"

	"github.com/btcsuite/btcd/btcec/v2"
	ethcrypto "github.com/ethereum/go-ethereum/crypto"
)

type staticIntentResolver struct {
	fn func(Request) (*Intent, error)
}

func (r staticIntentResolver) Resolve(_ context.Context, req Request) (*Intent, error) {
	return r.fn(req)
}

func verifyV4GuardianSigEcrecover(t *testing.T, px32, digest32, sig64 []byte) {
	t.Helper()
	if len(px32) != 32 || len(digest32) != 32 || len(sig64) != 64 {
		t.Fatalf("invalid input sizes: px=%d digest=%d sig=%d", len(px32), len(digest32), len(sig64))
	}
	n := btcec.S256().Params().N
	px := new(big.Int).SetBytes(px32)
	e := new(big.Int).SetBytes(sig64[:32])
	s := new(big.Int).SetBytes(sig64[32:64])
	ep := new(big.Int).Mod(new(big.Int).Mul(e, px), n)
	sp := new(big.Int).Mod(new(big.Int).Mul(s, px), n)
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
	uncompressed, err := ethcrypto.Ecrecover(hBytes, sig65)
	if err != nil {
		t.Fatalf("ecrecover failed: %v", err)
	}
	pub, err := ethcrypto.UnmarshalPubkey(uncompressed)
	if err != nil {
		t.Fatalf("unmarshal recovered pubkey: %v", err)
	}
	rAddr := ethcrypto.PubkeyToAddress(*pub)
	packed := append(append(append(make([]byte, 0, 84), rAddr.Bytes()...), px32...), digest32...)
	gotE := new(big.Int).Mod(new(big.Int).SetBytes(ethcrypto.Keccak256(packed)), n)
	if gotE.Cmp(e) != 0 {
		t.Fatalf("ecrecover challenge mismatch: got=%s want=%s", gotE, e)
	}
}

func TestGenerateKeyFileV4AndAddAccountSecp256k1Key(t *testing.T) {
	dir := t.TempDir()
	path3 := filepath.Join(dir, "keys3.json")
	btcHex, accHex, v4Hex, err := GenerateKeyFileV4(path3)
	if err != nil {
		t.Fatalf("GenerateKeyFileV4: %v", err)
	}
	btcPub, _ := hex.DecodeString(btcHex)
	accPub, _ := hex.DecodeString(accHex)
	v4Pub, _ := hex.DecodeString(v4Hex)
	if len(btcPub) != 32 || len(accPub) != 64 || len(v4Pub) != 32 {
		t.Fatalf("unexpected pubkey lengths: btc=%d acc=%d v4=%d", len(btcPub), len(accPub), len(v4Pub))
	}
	if bytes.Equal(v4Pub, btcPub) {
		t.Fatal("v4 pubkey must be distinct from btc pubkey")
	}
	if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(v4Pub); err != nil {
		t.Fatalf("v4 pubkey invalid: %v", err)
	}
	raw, err := os.ReadFile(path3)
	if err != nil {
		t.Fatal(err)
	}
	var kf KeyFile
	if err := json.Unmarshal(raw, &kf); err != nil {
		t.Fatal(err)
	}
	if kf.BTCPrivateKey == "" || kf.AccountPrivateKey == "" || kf.AccountSecp256k1PrivateKey == "" {
		t.Fatal("expected 3 private keys in KeyFile")
	}
	if kf.BTCPrivateKey == kf.AccountSecp256k1PrivateKey {
		t.Fatal("v4 private key must be distinct from btc private key")
	}
	derivedV4, err := AccountSecp256k1PublicKey(kf)
	if err != nil || !bytes.Equal(derivedV4, v4Pub) {
		t.Fatalf("AccountSecp256k1PublicKey mismatch: got=%x want=%x err=%v", derivedV4, v4Pub, err)
	}

	                                                                                          
	path2 := filepath.Join(dir, "keys2.json")
	legacy := KeyFile{BTCPrivateKey: kf.BTCPrivateKey, AccountPrivateKey: kf.AccountPrivateKey}
	legacyRaw, _ := json.MarshalIndent(legacy, "", "  ")
	if err := os.WriteFile(path2, legacyRaw, 0600); err != nil {
		t.Fatal(err)
	}
	if pub, err := AccountSecp256k1PublicKey(legacy); err != nil || pub != nil {
		t.Fatalf("legacy 2-key file should have nil v4 pubkey: pub=%x err=%v", pub, err)
	}
	addedHex, err := AddAccountSecp256k1Key(path2)
	if err != nil {
		t.Fatalf("AddAccountSecp256k1Key: %v", err)
	}
	addedPub, err := hex.DecodeString(addedHex)
	if err != nil || len(addedPub) != 32 {
		t.Fatalf("invalid added pubkey hex: %q err=%v", addedHex, err)
	}
	if bytes.Equal(addedPub, btcPub) {
		t.Fatal("added v4 pubkey must not equal btc pubkey")
	}
	if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(addedPub); err != nil {
		t.Fatalf("added v4 pubkey invalid: %v", err)
	}
	updatedRaw, err := os.ReadFile(path2)
	if err != nil {
		t.Fatal(err)
	}
	var updated KeyFile
	if err := json.Unmarshal(updatedRaw, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.BTCPrivateKey != legacy.BTCPrivateKey || updated.AccountPrivateKey != legacy.AccountPrivateKey {
		t.Fatal("AddAccountSecp256k1Key must not modify existing btc/account private keys")
	}
	if updated.AccountSecp256k1PrivateKey == "" {
		t.Fatal("missing added accountSecp256k1PrivateKey")
	}
	                                    
	if _, err := AddAccountSecp256k1Key(path2); err == nil {
		t.Fatal("second AddAccountSecp256k1Key should fail and refuse overwrite")
	}
	afterRetry, _ := os.ReadFile(path2)
	if !bytes.Equal(afterRetry, updatedRaw) {
		t.Fatal("key file changed after rejected overwrite")
	}
}

func TestSignerV4DispatchAndFailClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys3.json")
	btcHex, accHex, v4Hex, err := GenerateKeyFileV4(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	var keys3 KeyFile
	_ = json.Unmarshal(raw, &keys3)
	btcPub, _ := hex.DecodeString(btcHex)
	accPub, _ := hex.DecodeString(accHex)
	v4Pub, _ := hex.DecodeString(v4Hex)

	msg := sha256.Sum256([]byte("guardian-v4-test-message"))
	tplHash := sha256.Sum256([]byte("guardian-v4-template"))

	                                                                                                    
	keys2 := KeyFile{BTCPrivateKey: keys3.BTCPrivateKey, AccountPrivateKey: keys3.AccountPrivateKey}
	var nextAlgo pb.SignAlgo
	var nextPub []byte
	resolver := staticIntentResolver{fn: func(req Request) (*Intent, error) {
		return &Intent{
			Request:   req,
			SignAlgo:  int32(nextAlgo),
			PublicKey: append([]byte(nil), nextPub...),
			Messages:  [][]byte{msg[:]},
		}, nil
	}}
	signer2, err := NewSigner(keys2, btcPub, accPub, resolver)
	if err != nil {
		t.Fatalf("NewSigner(2-key): %v", err)
	}
	nextAlgo, nextPub = pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, v4Pub
	if _, err := signer2.Sign(context.Background(), Request{Chain: "eth", VaultID: 1, Epoch: 1, JobID: "job-v4", TemplateHash: tplHash[:]}); err == nil {
		t.Fatal("2-key signer must fail-closed on V4 intent")
	}
	                                                                                  
	if _, err := NewSignerWithV4(keys2, btcPub, accPub, v4Pub, resolver); err == nil {
		t.Fatal("NewSignerWithV4 must reject missing v4 private key when pinned pubkey provided")
	}
	                                                                         
	wrongV4 := append([]byte(nil), v4Pub...)
	wrongV4[31] ^= 0xff
	if _, err := NewSignerWithV4(keys3, btcPub, accPub, wrongV4, resolver); err == nil {
		t.Fatal("NewSignerWithV4 must reject mismatched v4 pubkey")
	}

	                                                                         
	signer3, err := NewSignerWithV4(keys3, btcPub, accPub, v4Pub, resolver)
	if err != nil {
		t.Fatalf("NewSignerWithV4: %v", err)
	}
	cases := []struct {
		name    string
		chain   string
		vaultID uint32
		algo    pb.SignAlgo
		pub     []byte
		sigLen  int
	}{
		{"BTC-BIP340", "btc", 0, pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340, btcPub, 64},
		{"ETH-BN128-V3", "eth", 0, pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, accPub, 96},
		{"ETH-SECP256K1-EVM-V4", "eth", 1, pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, v4Pub, 64},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nextAlgo, nextPub = tc.algo, tc.pub
			sigs, err := signer3.Sign(context.Background(), Request{
				Chain: tc.chain, VaultID: tc.vaultID, Epoch: 1, JobID: "job-" + tc.name, TemplateHash: tplHash[:],
			})
			if err != nil {
				t.Fatalf("Sign failed: %v", err)
			}
			if len(sigs) != 1 || len(sigs[0]) != tc.sigLen {
				t.Fatalf("unexpected signature count/len: %d/%d", len(sigs), len(sigs[0]))
			}
			ok, err := frostcrypto.Verify(tc.algo, tc.pub, msg[:], sigs[0])
			if err != nil || !ok {
				t.Fatalf("frost.Verify failed: ok=%v err=%v", ok, err)
			}
			if tc.algo == pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM {
				verifyV4GuardianSigEcrecover(t, tc.pub, msg[:], sigs[0])
			}
		})
	}

	                                                         
	badCases := []struct {
		name  string
		chain string
		algo  pb.SignAlgo
		pub   []byte
	}{
		{"BIP340-on-ETH", "eth", pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340, btcPub},
		{"BN128-on-BTC", "btc", pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128, accPub},
		{"EVMV4-on-BTC", "btc", pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, v4Pub},
		{"EVMV4-wrong-pubkey", "eth", pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, btcPub},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			nextAlgo, nextPub = tc.algo, tc.pub
			if _, err := signer3.Sign(context.Background(), Request{
				Chain: tc.chain, VaultID: 1, Epoch: 1, JobID: "bad-" + tc.name, TemplateHash: tplHash[:],
			}); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}
