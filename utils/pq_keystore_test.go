package utils

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"dex/protocol"
)

func TestArgon2IDKeyRFC9106Vectors(t *testing.T) {
	password, salt := []byte("password"), []byte("somesalt")
	vectors := []struct {
		timeCost, memory uint32
		threads          uint8
		wantHex          string
	}{
		{1, 64, 1, "655ad15eac652dc59f7170a7332bf49b8469be1fdb9c28bb"},
		{2, 64, 1, "068d62b26455936aa6ebe60060b0a65870dbfa3ddf8d41f7"},
		{2, 64, 2, "350ac37222f436ccb5c0972f1ebd3bf6b958bf2071841362"},
		{2, 64, 3, "4a15b31aec7c2590b87d1f520be7d96f56658172deaa3079"},
		{3, 256, 2, "4668d30ac4187e6878eedeacf0fd83c5a0a30db2cc16ef0b"},
		{4, 4096, 4, "145db9733a9f4ee43edf33c509be96b934d505a4efb33c5a"},
		{3, 1024, 6, "1640b932f4b60e272f5d2207b9a9c626ffa1bd88d2349016"},
		{4, 1024, 8, "8dafa8e004f8ea96bf7c0f93eecf67a6047476143d15577f"},
	}
	for i, tc := range vectors {
		got := Argon2IDKey(password, salt, tc.timeCost, tc.memory, tc.threads, uint32(len(tc.wantHex)/2))
		if hex.EncodeToString(got) != tc.wantHex {
			t.Fatalf("vector[%d]: got=%x want=%s", i, got, tc.wantHex)
		}
	}
}

func TestPQKeystoreRoundtripTamperAndZeroize(t *testing.T) {
	_, seed, origPub, origAddr, err := GenerateMLDSA65Key()
	if err != nil {
		t.Fatalf("GenerateMLDSA65Key: %v", err)
	}
	defer clearKeyBytes(seed)

	pass := []byte("strong-pq-passphrase-2026")
	ks, err := EncryptKeystoreBytes(seed, pass)
	if err != nil {
		t.Fatalf("EncryptKeystoreBytes: %v", err)
	}
	if ks.Version != PQKeystoreVersion || ks.Algorithm != PQKeystoreAlgorithm || ks.Address != origAddr || !protocol.IsCanonicalPQAddress(ks.Address) {
		t.Fatalf("unexpected keystore metadata: %+v", ks)
	}

	path := filepath.Join(t.TempDir(), "pq-miner.json")
	if err := WriteKeystoreFile(path, ks); err != nil {
		t.Fatalf("WriteKeystoreFile: %v", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("mode=%o want 0600", info.Mode().Perm())
		}
	}

	                                                                              
	priv, pub, addr, err := LoadPrivateKeyFromKeystoreBytes(path, pass)
	if err != nil {
		t.Fatalf("LoadPrivateKeyFromKeystoreBytes: %v", err)
	}
	if priv == nil || addr != origAddr || !bytes.Equal(pub, origPub) {
		t.Fatalf("decrypted key mismatch")
	}
	if _, pub2, addr2, err := LoadPrivateKeyFromKeystore(path, string(pass)); err != nil || addr2 != origAddr || !bytes.Equal(pub2, origPub) {
		t.Fatalf("LoadPrivateKeyFromKeystore mismatch: err=%v", err)
	}

	                                    
	if _, _, _, err := LoadPrivateKeyFromKeystore(path, "wrong-passphrase"); err == nil {
		t.Fatal("wrong passphrase must be rejected")
	}
	if _, _, _, err := LoadPrivateKeyFromKeystoreBytes(path, nil); err == nil {
		t.Fatal("empty passphrase must be rejected")
	}

	                                              
	loaded, err := ReadKeystoreFile(path)
	if err != nil {
		t.Fatalf("ReadKeystoreFile: %v", err)
	}
	_, _, _, otherAddr, err := GenerateMLDSA65Key()
	if err != nil {
		t.Fatalf("GenerateMLDSA65Key other: %v", err)
	}
	tamperedAddr := *loaded
	tamperedAddr.Address = otherAddr
	if _, _, _, err := DecryptKeystoreBytes(&tamperedAddr, pass); err == nil {
		t.Fatal("AAD tampered address must be rejected")
	}
	tamperedCT := *loaded
	ct, _ := hex.DecodeString(tamperedCT.Crypto.CiphertextHex)
	ct[0] ^= 0x80
	tamperedCT.Crypto.CiphertextHex = hex.EncodeToString(ct)
	if _, _, _, err := DecryptKeystoreBytes(&tamperedCT, pass); err == nil {
		t.Fatal("tampered ciphertext must be rejected")
	}

	                                                                                 
	for _, tc := range []struct {
		name    string
		time    uint32
		threads uint8
	}{
		{"time_zero", 0, 4},
		{"time_too_high", pqArgonMaxTime + 1, 4},
		{"threads_zero", 3, 0},
		{"threads_too_high", 3, pqArgonMaxThr + 1},
	} {
		bad := *loaded
		bad.Crypto.KDFParams.Time = tc.time
		bad.Crypto.KDFParams.Threads = tc.threads
		if _, _, _, err := DecryptKeystoreBytes(&bad, pass); err == nil {
			t.Fatalf("case %s: invalid argon2id params were accepted", tc.name)
		}
	}

	                        
	buf := append([]byte(nil), seed...)
	clearKeyBytes(buf)
	if !bytes.Equal(buf, make([]byte, len(buf))) {
		t.Fatal("clearKeyBytes did not zero buffer")
	}
}
