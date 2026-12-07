package guardian

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"dex/frost/chain"
	"dex/frost/core/curve"
	frostcrypto "dex/frost/core/frost"
	"dex/pb"
	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
	"golang.org/x/crypto/sha3"
)

                                                                            
                                                               
type KeyFile struct {
	BTCPrivateKey              string `json:"btcPrivateKey"`
	AccountPrivateKey          string `json:"accountPrivateKey"`
	AccountSecp256k1PrivateKey string `json:"accountSecp256k1PrivateKey,omitempty"`
}

func generateAccountSecp256k1PrivateKey(btcPublic []byte) (privHex string, pub32 []byte, err error) {
	for {
		k, e := btcec.NewPrivateKey()
		if e != nil {
			return "", nil, e
		}
		pub := schnorr.SerializePubKey(k.PubKey())
		if _, e := curve.ValidateEVMSecp256k1XOnlyPubKey(pub); e != nil {
			continue
		}
		if len(btcPublic) > 0 && bytes.Equal(pub, btcPublic) {
			continue
		}
		return hex.EncodeToString(k.Serialize()), pub, nil
	}
}

func GenerateKeyFile(path string) (btcPublicKey, accountPublicKey string, err error) {
	btcPublicKey, accountPublicKey, _, err = GenerateKeyFileV4(path)
	return btcPublicKey, accountPublicKey, err
}

                                                                                                                  
func GenerateKeyFileV4(path string) (btcPublicKey, accountPublicKey, accountSecp256k1PublicKey string, err error) {
	btcKey, e := btcec.NewPrivateKey()
	if e != nil {
		return "", "", "", e
	}
	btcPub := schnorr.SerializePubKey(btcKey.PubKey())

	g := curve.NewBN256Group()
	d, e := rand.Int(rand.Reader, new(big.Int).Sub(g.Order(), big.NewInt(1)))
	if e != nil {
		return "", "", "", e
	}
	d.Add(d, big.NewInt(1))

	v4PrivHex, v4Pub, e := generateAccountSecp256k1PrivateKey(btcPub)
	if e != nil {
		return "", "", "", e
	}

	keys := KeyFile{
		BTCPrivateKey:              hex.EncodeToString(btcKey.Serialize()),
		AccountPrivateKey:          hex.EncodeToString(d.FillBytes(make([]byte, 32))),
		AccountSecp256k1PrivateKey: v4PrivHex,
	}
	raw, e := json.MarshalIndent(keys, "", "  ")
	if e != nil {
		return "", "", "", e
	}
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return "", "", "", e
	}
	if _, e = f.Write(raw); e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e == nil {
		e = closeErr
	}
	if e != nil {
		return "", "", "", e
	}
	_, account, e := publicKeys(keys)
	if e != nil {
		return "", "", "", e
	}
	return hex.EncodeToString(btcPub), hex.EncodeToString(account), hex.EncodeToString(v4Pub), nil
}

                                                                                                                   
                                                                                                                                     
func AddAccountSecp256k1Key(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var keys KeyFile
	err = json.Unmarshal(raw, &keys)
	clear(raw)
	if err != nil {
		return "", fmt.Errorf("decode guardian key file: %w", err)
	}
	if strings.TrimSpace(keys.AccountSecp256k1PrivateKey) != "" {
		return "", fmt.Errorf("accountSecp256k1PrivateKey already exists; refusing to overwrite")
	}
	btcPub, _, err := publicKeys(keys)
	if err != nil {
		return "", err
	}
	v4PrivHex, v4Pub, err := generateAccountSecp256k1PrivateKey(btcPub)
	if err != nil {
		return "", err
	}
	keys.AccountSecp256k1PrivateKey = v4PrivHex
	outBytes, err := json.MarshalIndent(keys, "", "  ")
	if err != nil {
		return "", err
	}
	defer clear(outBytes)

	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".guardian-keys-*.tmp")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if _, err := tmp.Write(outBytes); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return "", err
	}
	cleanup = false
	_ = os.Chmod(path, 0600)
	return hex.EncodeToString(v4Pub), nil
}

func accountSecp256k1PublicKey(keys KeyFile, btcPublic []byte) ([]byte, error) {
	rawHex := strings.TrimSpace(keys.AccountSecp256k1PrivateKey)
	if rawHex == "" {
		return nil, nil
	}
	b, err := hex.DecodeString(rawHex)
	if err != nil || len(b) != 32 {
		return nil, fmt.Errorf("invalid accountSecp256k1 guardian private key")
	}
	d := new(big.Int).SetBytes(b)
	if d.Sign() <= 0 || d.Cmp(btcec.S256().Params().N) >= 0 {
		return nil, fmt.Errorf("accountSecp256k1 guardian scalar out of range")
	}
	k, _ := btcec.PrivKeyFromBytes(b)
	pub := schnorr.SerializePubKey(k.PubKey())
	if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(pub); err != nil {
		return nil, fmt.Errorf("invalid accountSecp256k1 guardian public key: %w", err)
	}
	if len(btcPublic) > 0 && bytes.Equal(pub, btcPublic) {
		return nil, fmt.Errorf("accountSecp256k1 guardian key must be distinct from btcPublicKey")
	}
	return pub, nil
}

func publicKeys(keys KeyFile) (btc, account []byte, err error) {
	b, err := hex.DecodeString(keys.BTCPrivateKey)
	if err != nil || len(b) != 32 {
		return nil, nil, fmt.Errorf("invalid BTC guardian private key")
	}
	d := new(big.Int).SetBytes(b)
	if d.Sign() == 0 || d.Cmp(btcec.S256().Params().N) >= 0 {
		return nil, nil, fmt.Errorf("BTC guardian scalar out of range")
	}
	k, _ := btcec.PrivKeyFromBytes(b)
	btc = schnorr.SerializePubKey(k.PubKey())
	b, err = hex.DecodeString(keys.AccountPrivateKey)
	if err != nil || len(b) != 32 {
		return nil, nil, fmt.Errorf("invalid account guardian private key")
	}
	g := curve.NewBN256Group()
	d.SetBytes(b)
	if d.Sign() == 0 || d.Cmp(g.Order()) >= 0 {
		return nil, nil, fmt.Errorf("account guardian scalar out of range")
	}
	p := g.ScalarBaseMult(d)
	if p.Y.Cmp(new(big.Int).Rsh(g.Modulus(), 1)) > 0 {
		p.Y.Sub(g.Modulus(), p.Y)
	}
	return btc, g.SerializePoint(p), nil
}

type Signer struct {
	Resolver                                          Resolver
	keys                                              KeyFile
	btcPublic, accountPublic, accountSecp256k1Public []byte
	gate                                              chan struct{}
}

func NewSigner(keys KeyFile, btcPublic, accountPublic []byte, resolver Resolver) (*Signer, error) {
	return NewSignerWithV4(keys, btcPublic, accountPublic, nil, resolver)
}

                                                                                                                          
                                                                                                               
func NewSignerWithV4(keys KeyFile, btcPublic, accountPublic, accountSecp256k1Public []byte, resolver Resolver) (*Signer, error) {
	b, a, err := publicKeys(keys)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(b, btcPublic) || !bytes.Equal(a, accountPublic) {
		return nil, fmt.Errorf("guardian private keys do not match the pinned public configuration")
	}
	v4Pub, err := accountSecp256k1PublicKey(keys, b)
	if err != nil {
		return nil, err
	}
	var pinnedV4 []byte
	if len(accountSecp256k1Public) > 0 {
		if len(v4Pub) != 32 || !bytes.Equal(v4Pub, accountSecp256k1Public) {
			return nil, fmt.Errorf("guardian accountSecp256k1 private key does not match the pinned public configuration")
		}
		pinnedV4 = append([]byte(nil), v4Pub...)
	}
	if resolver == nil {
		return nil, fmt.Errorf("guardian requires its own validating node")
	}
	return &Signer{
		Resolver:               resolver,
		keys:                   keys,
		btcPublic:              b,
		accountPublic:          a,
		accountSecp256k1Public: pinnedV4,
		gate:                   make(chan struct{}, 1),
	}, nil
}

func (s *Signer) Sign(ctx context.Context, r Request) ([][]byte, error) {
	intent, err := s.Resolver.Resolve(ctx, r)
	if err != nil {
		return nil, err
	}
	if intent == nil || intent.Request.JobID != r.JobID || intent.Request.Chain != r.Chain || intent.Request.VaultID != r.VaultID || intent.Request.Epoch != r.Epoch || !bytes.Equal(intent.Request.TemplateHash, r.TemplateHash) || len(intent.Messages) == 0 {
		return nil, fmt.Errorf("validating node returned a different intent")
	}
	if !chain.IsValidChain(r.Chain) {
		return nil, fmt.Errorf("unsupported guardian chain")
	}
	algo := pb.SignAlgo(intent.SignAlgo)
	var pub []byte
	switch algo {
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340:
		if r.Chain != chain.ChainBTC {
			return nil, fmt.Errorf("BIP340 guardian signing only valid for BTC")
		}
		pub = s.btcPublic
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128:
		if r.Chain == chain.ChainBTC {
			return nil, fmt.Errorf("BN128 guardian signing invalid for BTC")
		}
		pub = s.accountPublic
	case pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM:
		if r.Chain == chain.ChainBTC {
			return nil, fmt.Errorf("EVM secp256k1 guardian signing invalid for BTC")
		}
		if strings.TrimSpace(s.keys.AccountSecp256k1PrivateKey) == "" || len(s.accountSecp256k1Public) != 32 {
			return nil, fmt.Errorf("accountSecp256k1 guardian key is not configured for V4 intent")
		}
		pub = s.accountSecp256k1Public
	default:
		return nil, fmt.Errorf("unsupported guardian sign algorithm: %v", algo)
	}
	if !bytes.Equal(intent.PublicKey, pub) {
		return nil, fmt.Errorf("finalized guardian authority differs from pinned key")
	}
	signatures := make([][]byte, len(intent.Messages))
	for i, m := range intent.Messages {
		if len(m) != 32 {
			return nil, fmt.Errorf("invalid finalized signing message")
		}
		switch algo {
		case pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340:
			raw, _ := hex.DecodeString(s.keys.BTCPrivateKey)
			key, _ := btcec.PrivKeyFromBytes(raw)
			sig, e := schnorr.Sign(key, m)
			if e != nil {
				return nil, e
			}
			signatures[i] = sig.Serialize()
		case pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128:
			signatures[i], err = s.signAccount(m)
			if err != nil {
				return nil, err
			}
		case pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM:
			signatures[i], err = s.signAccountSecp256k1EVM(m)
			if err != nil {
				return nil, err
			}
		}
		valid, e := frostcrypto.Verify(algo, pub, m, signatures[i])
		if e != nil || !valid {
			return nil, fmt.Errorf("guardian self-verification failed")
		}
	}
	return signatures, nil
}

func (s *Signer) signAccountSecp256k1EVM(m []byte) ([]byte, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(s.keys.AccountSecp256k1PrivateKey))
	if err != nil || len(raw) != 32 {
		return nil, fmt.Errorf("invalid accountSecp256k1 guardian private key")
	}
	d := new(big.Int).SetBytes(raw)
	clear(raw)
	return frostcrypto.SignSecp256k1EVM(d, m)
}

func (s *Signer) signAccount(m []byte) ([]byte, error) {
	g := curve.NewBN256Group()
	raw, _ := hex.DecodeString(s.keys.AccountPrivateKey)
	d := new(big.Int).SetBytes(raw)
	p := g.ScalarBaseMult(d)
	if p.Y.Cmp(new(big.Int).Rsh(g.Modulus(), 1)) > 0 {
		d.Sub(g.Order(), d)
		p = g.ScalarBaseMult(d)
	}
	for {
		k, err := rand.Int(rand.Reader, g.Order())
		if err != nil {
			return nil, err
		}
		if k.Sign() == 0 {
			continue
		}
		r := g.ScalarBaseMult(k)
		h := sha3.NewLegacyKeccak256()
		h.Write(g.SerializePoint(r))
		h.Write(g.SerializePoint(p))
		h.Write(m)
		e := new(big.Int).SetBytes(h.Sum(nil))
		e.Mod(e, g.Order())
		z := new(big.Int).Mul(e, d)
		z.Add(z, k)
		z.Mod(z, g.Order())
		if z.Sign() == 0 {
			continue
		}
		sig := append(g.SerializePoint(r), z.FillBytes(make([]byte, 32))...)
		return sig, nil
	}
}

func (s *Signer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/sign" {
		http.NotFound(w, r)
		return
	}
	request, err := DecodeRequest(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
	default:
		http.Error(w, "guardian busy", http.StatusServiceUnavailable)
		return
	}
	sigs, err := s.Sign(r.Context(), request)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(Response{Signatures: sigs})
}
