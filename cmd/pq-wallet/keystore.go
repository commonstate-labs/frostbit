package main

import (
	"crypto/mldsa"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"dex/utils"

	"github.com/btcsuite/btcd/btcec/v2"
)

const (
	KeystoreVersion    = utils.PQKeystoreVersion
	KeystoreAlgorithm  = utils.PQKeystoreAlgorithm
	KeystoreKDFName    = utils.PQKeystoreKDFName
	KeystoreCipherName = utils.PQKeystoreCipherName
)

                                                                                                   
type Keystore = utils.Keystore

func zeroBytes(b []byte) {
	clear(b)
	runtime.KeepAlive(b)
}

func hardenProcessMemory() error {
	return utils.HardenSecretMemory()
}

func EncryptKeystore(seed []byte, passphrase string) (*Keystore, error) {
	return utils.EncryptKeystore(seed, passphrase)
}

func DecryptKeystore(ks *Keystore, passphrase string) (*mldsa.PrivateKey, []byte, string, error) {
	return utils.DecryptKeystore(ks, passphrase)
}

func SaveKeystoreFile(path string, ks *Keystore) error {
	return utils.WriteKeystoreFile(path, ks)
}

func LoadKeystoreFile(path string) (*Keystore, error) {
	return utils.ReadKeystoreFile(path)
}

                                                                                                              
func CreateKeystoreFile(path, passphrase string) (*Keystore, error) {
	if err := hardenProcessMemory(); err != nil {
		return nil, fmt.Errorf("harden secret memory: %w", err)
	}
	_, seed, _, _, err := utils.GenerateMLDSA65Key()
	if err != nil {
		return nil, err
	}
	defer zeroBytes(seed)

	ks, err := utils.EncryptKeystore(seed, passphrase)
	if err != nil {
		return nil, err
	}
	if err := utils.WriteKeystoreFile(path, ks); err != nil {
		return nil, err
	}
	return ks, nil
}

                                                                          
func LoadPrivateKeyFromKeystore(path, passphrase string) (*mldsa.PrivateKey, []byte, string, error) {
	return utils.LoadPrivateKeyFromKeystore(path, passphrase)
}

                                                                                                                           
func loadOrGenerateSecp256k1Key(keyHex, keyFile string) (km *utils.KeyManager, generated bool, savedPath string, err error) {
	km = utils.NewKeyManager()
	keyHex = strings.TrimSpace(keyHex)
	keyFile = strings.TrimSpace(keyFile)

	if keyHex != "" {
		if err = km.InitKey(keyHex); err != nil {
			return nil, false, "", fmt.Errorf("init secp256k1 key from hex: %w", err)
		}
		return km, false, "", nil
	}
	if keyFile != "" {
		if raw, rerr := os.ReadFile(keyFile); rerr == nil {
			defer zeroBytes(raw)
			if err = km.InitKey(strings.TrimSpace(string(raw))); err != nil {
				return nil, false, "", fmt.Errorf("init secp256k1 key from %s: %w", keyFile, err)
			}
			return km, false, keyFile, nil
		} else if !os.IsNotExist(rerr) {
			return nil, false, "", rerr
		}
	}

	priv, err := btcec.NewPrivateKey()
	if err != nil {
		return nil, false, "", err
	}
	defer priv.Zero()
	raw := priv.Serialize()
	defer zeroBytes(raw)

	if err = km.InitKeyBytes(raw); err != nil {
		return nil, false, "", err
	}
	if keyFile != "" {
		if dir := filepath.Dir(keyFile); dir != "" && dir != "." {
			if err = os.MkdirAll(dir, 0o700); err != nil {
				km.Zeroize()
				return nil, false, "", err
			}
		}
		hexBuf := []byte(hex.EncodeToString(raw) + "\n")
		defer zeroBytes(hexBuf)
		if err = os.WriteFile(keyFile, hexBuf, 0o600); err != nil {
			km.Zeroize()
			return nil, false, "", err
		}
		_ = os.Chmod(keyFile, 0o600)
		savedPath = keyFile
	}
	return km, true, savedPath, nil
}
