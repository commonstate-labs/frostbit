package utils

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/mldsa"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/bits"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"dex/protocol"

	"golang.org/x/crypto/blake2b"
)

const (
	PQKeystoreVersion    = 1
	PQKeystoreAlgorithm  = "ML-DSA-65"
	PQKeystoreKDFName    = "argon2id"
	PQKeystoreCipherName = "aes-256-gcm"

	pqArgonTime     = uint32(3)
	pqArgonMemoryKB = uint32(64 * 1024)          
	pqArgonThreads  = uint8(4)
	pqArgonMaxMemKB = uint32(1024 * 1024)                                
	pqArgonMaxTime  = uint32(20)
	pqArgonMaxThr   = uint8(16)
	pqArgonKeyLen   = uint32(32)
	pqSaltLen       = 16
	pqNonceLen      = 12
	pqAADPrefix     = "FrostBit:PQKeystore:v1:"

	argon2Version    = 0x13
	argon2TypeID     = 2
	argon2SyncPoints = 4
	argon2BlockWords = 128
	argon2BlockBytes = 1024
)

                                                                    
type KeystoreKDFParams struct {
	SaltHex  string `json:"salt"`
	Time     uint32 `json:"time"`
	MemoryKB uint32 `json:"memory_kb"`
	Threads  uint8  `json:"threads"`
	KeyLen   uint32 `json:"key_len"`
}

                                                                                         
type KeystoreCrypto struct {
	Cipher        string            `json:"cipher"`
	NonceHex      string            `json:"nonce"`
	CiphertextHex string            `json:"ciphertext"`
	KDF           string            `json:"kdf"`
	KDFParams     KeystoreKDFParams `json:"kdf_params"`
}

                                                                                                                
type Keystore struct {
	Version      int            `json:"version"`
	Algorithm    string         `json:"algorithm"`
	Address      string         `json:"address"`
	PublicKeyHex string         `json:"public_key"`
	Crypto       KeystoreCrypto `json:"crypto"`
}

                                                                                   
func EncryptKeystore(seed []byte, passphrase string) (*Keystore, error) {
	pass := []byte(passphrase)
	defer clearKeyBytes(pass)
	return EncryptKeystoreBytes(seed, pass)
}

                                                                                                                           
func EncryptKeystoreBytes(seed, passphrase []byte) (*Keystore, error) {
	return encryptKeystoreWithKDF(seed, passphrase, pqArgonTime, pqArgonMemoryKB, pqArgonThreads)
}

func encryptKeystoreWithKDF(seed, passphrase []byte, timeCost, memoryKB uint32, threads uint8) (*Keystore, error) {
	if err := HardenSecretMemory(); err != nil {
		return nil, fmt.Errorf("harden secret memory: %w", err)
	}
	if len(seed) != mldsa.PrivateKeySize {
		return nil, fmt.Errorf("ML-DSA-65 seed must be %d bytes", mldsa.PrivateKeySize)
	}
	if len(passphrase) == 0 {
		return nil, fmt.Errorf("passphrase must not be empty")
	}
	if timeCost == 0 || timeCost > pqArgonMaxTime || memoryKB < 8 || memoryKB > pqArgonMaxMemKB || threads == 0 || threads > pqArgonMaxThr {
		return nil, fmt.Errorf("invalid argon2id parameters")
	}

	_, pub, addr, err := MLDSA65KeyFromSeed(seed)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, pqSaltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("generate salt: %w", err)
	}
	nonce := make([]byte, pqNonceLen)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}

	key := Argon2IDKey(passphrase, salt, timeCost, memoryKB, threads, pqArgonKeyLen)
	defer clearKeyBytes(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ciphertext := gcm.Seal(nil, nonce, seed, []byte(pqAADPrefix+addr))
	return &Keystore{
		Version:      PQKeystoreVersion,
		Algorithm:    PQKeystoreAlgorithm,
		Address:      addr,
		PublicKeyHex: hex.EncodeToString(pub),
		Crypto: KeystoreCrypto{
			Cipher:        PQKeystoreCipherName,
			NonceHex:      hex.EncodeToString(nonce),
			CiphertextHex: hex.EncodeToString(ciphertext),
			KDF:           PQKeystoreKDFName,
			KDFParams: KeystoreKDFParams{
				SaltHex:  hex.EncodeToString(salt),
				Time:     timeCost,
				MemoryKB: memoryKB,
				Threads:  threads,
				KeyLen:   pqArgonKeyLen,
			},
		},
	}, nil
}

                                                                                                   
func DecryptKeystore(ks *Keystore, passphrase string) (*mldsa.PrivateKey, []byte, string, error) {
	pass := []byte(passphrase)
	defer clearKeyBytes(pass)
	return DecryptKeystoreBytes(ks, pass)
}

                                                                                                               
func DecryptKeystoreBytes(ks *Keystore, passphrase []byte) (*mldsa.PrivateKey, []byte, string, error) {
	if err := HardenSecretMemory(); err != nil {
		return nil, nil, "", fmt.Errorf("harden secret memory: %w", err)
	}
	if ks == nil {
		return nil, nil, "", fmt.Errorf("nil keystore")
	}
	if ks.Version != PQKeystoreVersion {
		return nil, nil, "", fmt.Errorf("unsupported keystore version %d", ks.Version)
	}
	if ks.Algorithm != PQKeystoreAlgorithm {
		return nil, nil, "", fmt.Errorf("unsupported keystore algorithm %q", ks.Algorithm)
	}
	if !protocol.IsCanonicalPQAddress(ks.Address) {
		return nil, nil, "", fmt.Errorf("invalid pq address in keystore metadata")
	}
	if ks.Crypto.KDF != PQKeystoreKDFName || ks.Crypto.Cipher != PQKeystoreCipherName {
		return nil, nil, "", fmt.Errorf("unsupported keystore crypto suite (%s/%s)", ks.Crypto.KDF, ks.Crypto.Cipher)
	}
	p := ks.Crypto.KDFParams
	if p.Time == 0 || p.Time > pqArgonMaxTime || p.MemoryKB < 8 || p.MemoryKB > pqArgonMaxMemKB || p.Threads == 0 || p.Threads > pqArgonMaxThr || p.KeyLen != pqArgonKeyLen {
		return nil, nil, "", fmt.Errorf("invalid argon2id parameters in keystore")
	}
	if len(passphrase) == 0 {
		return nil, nil, "", fmt.Errorf("passphrase must not be empty")
	}

	salt, err := hex.DecodeString(p.SaltHex)
	if err != nil || len(salt) != pqSaltLen {
		return nil, nil, "", fmt.Errorf("invalid keystore salt")
	}
	nonce, err := hex.DecodeString(ks.Crypto.NonceHex)
	if err != nil || len(nonce) != pqNonceLen {
		return nil, nil, "", fmt.Errorf("invalid keystore nonce")
	}
	ciphertext, err := hex.DecodeString(ks.Crypto.CiphertextHex)
	if err != nil || len(ciphertext) == 0 {
		return nil, nil, "", fmt.Errorf("invalid keystore ciphertext")
	}

	key := Argon2IDKey(passphrase, salt, p.Time, p.MemoryKB, p.Threads, p.KeyLen)
	defer clearKeyBytes(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, "", err
	}
	seed, err := gcm.Open(nil, nonce, ciphertext, []byte(pqAADPrefix+ks.Address))
	if err != nil {
		return nil, nil, "", fmt.Errorf("decrypt keystore failed (wrong passphrase or corrupted file)")
	}
	defer clearKeyBytes(seed)

	priv, pub, addr, err := MLDSA65KeyFromSeed(seed)
	if err != nil {
		return nil, nil, "", err
	}
	if addr != ks.Address || hex.EncodeToString(pub) != strings.ToLower(ks.PublicKeyHex) {
		return nil, nil, "", fmt.Errorf("keystore metadata does not match decrypted seed")
	}
	return priv, pub, addr, nil
}

                                                                        
func WriteKeystoreFile(path string, ks *Keystore) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("empty keystore path")
	}
	data, err := json.MarshalIndent(ks, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return err
	}
	_ = os.Chmod(tmpPath, 0o600)
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(path, 0o600)
	return nil
}

                                                                                  
func ReadKeystoreFile(path string) (*Keystore, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ks Keystore
	if err := json.Unmarshal(data, &ks); err != nil {
		return nil, fmt.Errorf("parse keystore json: %w", err)
	}
	return &ks, nil
}

                                                                                            
func LoadPrivateKeyFromKeystore(path, passphrase string) (*mldsa.PrivateKey, []byte, string, error) {
	pass := []byte(passphrase)
	defer clearKeyBytes(pass)
	return LoadPrivateKeyFromKeystoreBytes(path, pass)
}

                                                                                                                         
func LoadPrivateKeyFromKeystoreBytes(path string, passphrase []byte) (*mldsa.PrivateKey, []byte, string, error) {
	if err := HardenSecretMemory(); err != nil {
		return nil, nil, "", fmt.Errorf("harden secret memory: %w", err)
	}
	ks, err := ReadKeystoreFile(path)
	if err != nil {
		return nil, nil, "", err
	}
	return DecryptKeystoreBytes(ks, passphrase)
}

                                                                                                                     

type argon2Block [argon2BlockWords]uint64

                                                                                                                              
func Argon2IDKey(password, salt []byte, timeCost, memory uint32, threads uint8, keyLen uint32) []byte {
	if timeCost == 0 {
		panic("argon2id: number of rounds cannot be zero")
	}
	if threads == 0 {
		panic("argon2id: number of threads cannot be zero")
	}
	lanes := uint32(threads)
	if memory < 8*lanes {
		memory = 8 * lanes
	}
	segLen := memory / (lanes * argon2SyncPoints)
	laneLen := segLen * argon2SyncPoints
	totalBlocks := lanes * laneLen

	h0 := argon2InitHash(password, salt, timeCost, memory, lanes, keyLen)
	defer clearKeyBytes(h0[:])

	mem := make([]argon2Block, totalBlocks)
	defer func() {
		clear(mem)
		runtime.KeepAlive(mem)
	}()

	var seedBuf [72]byte
	copy(seedBuf[:64], h0[:])
	defer clearKeyBytes(seedBuf[:])
	var rawBlock [argon2BlockBytes]byte
	defer clearKeyBytes(rawBlock[:])
	for lane := uint32(0); lane < lanes; lane++ {
		binary.LittleEndian.PutUint32(seedBuf[68:], lane)
		binary.LittleEndian.PutUint32(seedBuf[64:], 0)
		argon2HashLong(rawBlock[:], seedBuf[:])
		decodeArgon2Block(&mem[lane*laneLen], rawBlock[:])

		binary.LittleEndian.PutUint32(seedBuf[64:], 1)
		argon2HashLong(rawBlock[:], seedBuf[:])
		decodeArgon2Block(&mem[lane*laneLen+1], rawBlock[:])
	}

	var wg sync.WaitGroup
	for pass := uint32(0); pass < timeCost; pass++ {
		for slice := uint32(0); slice < argon2SyncPoints; slice++ {
			wg.Add(int(lanes))
			for lane := uint32(0); lane < lanes; lane++ {
				go func(p, s, l uint32) {
					defer wg.Done()
					argon2FillSegment(mem, p, s, l, lanes, laneLen, segLen, timeCost, totalBlocks)
				}(pass, slice, lane)
			}
			wg.Wait()
		}
	}

	var finalBlock argon2Block
	for lane := uint32(0); lane < lanes; lane++ {
		last := &mem[lane*laneLen+laneLen-1]
		for i := range finalBlock {
			finalBlock[i] ^= last[i]
		}
	}
	encodeArgon2Block(rawBlock[:], &finalBlock)
	clear(finalBlock[:])

	out := make([]byte, keyLen)
	argon2HashLong(out, rawBlock[:])
	return out
}

func argon2InitHash(password, salt []byte, timeCost, memory, lanes, keyLen uint32) [64]byte {
	h, _ := blake2b.New512(nil)
	var u32 [4]byte
	writeU32 := func(v uint32) {
		binary.LittleEndian.PutUint32(u32[:], v)
		_, _ = h.Write(u32[:])
	}
	writeU32(lanes)
	writeU32(keyLen)
	writeU32(memory)
	writeU32(timeCost)
	writeU32(argon2Version)
	writeU32(argon2TypeID)
	writeU32(uint32(len(password)))
	_, _ = h.Write(password)
	writeU32(uint32(len(salt)))
	_, _ = h.Write(salt)
	writeU32(0)
	writeU32(0)
	var out [64]byte
	h.Sum(out[:0])
	return out
}

func argon2HashLong(out, in []byte) {
	var u32 [4]byte
	binary.LittleEndian.PutUint32(u32[:], uint32(len(out)))
	if len(out) <= 64 {
		h, _ := blake2b.New(len(out), nil)
		_, _ = h.Write(u32[:])
		_, _ = h.Write(in)
		h.Sum(out[:0])
		return
	}
	h, _ := blake2b.New512(nil)
	_, _ = h.Write(u32[:])
	_, _ = h.Write(in)
	var v [64]byte
	h.Sum(v[:0])
	copy(out[:32], v[:32])
	out = out[32:]
	for len(out) > 64 {
		v = blake2b.Sum512(v[:])
		copy(out[:32], v[:32])
		out = out[32:]
	}
	h, _ = blake2b.New(len(out), nil)
	_, _ = h.Write(v[:])
	h.Sum(out[:0])
}

func decodeArgon2Block(dst *argon2Block, src []byte) {
	for i := range dst {
		dst[i] = binary.LittleEndian.Uint64(src[i*8:])
	}
}

func encodeArgon2Block(dst []byte, src *argon2Block) {
	for i, w := range src {
		binary.LittleEndian.PutUint64(dst[i*8:], w)
	}
}

func argon2FillSegment(mem []argon2Block, pass, slice, lane, lanes, laneLen, segLen, timeCost, totalBlocks uint32) {
	dataIndependent := pass == 0 && slice < 2
	var zeroBlock, inputBlock, addrBlock argon2Block
	if dataIndependent {
		inputBlock[0] = uint64(pass)
		inputBlock[1] = uint64(lane)
		inputBlock[2] = uint64(slice)
		inputBlock[3] = uint64(totalBlocks)
		inputBlock[4] = uint64(timeCost)
		inputBlock[5] = argon2TypeID
	}

	startIdx := uint32(0)
	if pass == 0 && slice == 0 {
		startIdx = 2
		if dataIndependent {
			inputBlock[6]++
			argon2NextAddresses(&zeroBlock, &inputBlock, &addrBlock)
		}
	}

	curOffset := lane*laneLen + slice*segLen + startIdx
	prevOffset := curOffset - 1
	if slice*segLen+startIdx == 0 {
		prevOffset = lane*laneLen + laneLen - 1
	}

	for idx := startIdx; idx < segLen; idx++ {
		var randVal uint64
		if dataIndependent {
			pos := idx % argon2BlockWords
			if pos == 0 {
				inputBlock[6]++
				argon2NextAddresses(&zeroBlock, &inputBlock, &addrBlock)
			}
			randVal = addrBlock[pos]
		} else {
			randVal = mem[prevOffset][0]
		}

		j1 := uint32(randVal)
		refLane := uint32(randVal>>32) % lanes
		if pass == 0 && slice == 0 {
			refLane = lane
		}
		refIdx := argon2IndexAlpha(pass, slice, idx, segLen, laneLen, refLane == lane, j1)
		argon2Compress(&mem[curOffset], &mem[prevOffset], &mem[refLane*laneLen+refIdx], pass > 0)

		prevOffset = curOffset
		curOffset++
	}
}

func argon2NextAddresses(zeroBlock, inputBlock, addrBlock *argon2Block) {
	var tmp argon2Block
	argon2Compress(&tmp, zeroBlock, inputBlock, false)
	argon2Compress(addrBlock, zeroBlock, &tmp, false)
}

func argon2IndexAlpha(pass, slice, idx, segLen, laneLen uint32, sameLane bool, j1 uint32) uint32 {
	var area uint32
	if pass == 0 {
		if slice == 0 {
			area = idx - 1
		} else if sameLane {
			area = slice*segLen + idx - 1
		} else {
			area = slice * segLen
			if idx == 0 {
				area--
			}
		}
	} else if sameLane {
		area = laneLen - segLen + idx - 1
	} else {
		area = laneLen - segLen
		if idx == 0 {
			area--
		}
	}
	rel := (uint64(j1) * uint64(j1)) >> 32
	rel = uint64(area) - 1 - ((uint64(area) * rel) >> 32)
	startPos := uint32(0)
	if pass != 0 && slice != argon2SyncPoints-1 {
		startPos = (slice + 1) * segLen
	}
	return (startPos + uint32(rel)) % laneLen
}

func argon2Compress(dst, x, y *argon2Block, withXor bool) {
	var r, z argon2Block
	for i := range r {
		r[i] = x[i] ^ y[i]
		z[i] = r[i]
	}
	for i := 0; i < 8; i++ {
		b := i * 16
		argon2Permute(
			&z[b+0], &z[b+1], &z[b+2], &z[b+3], &z[b+4], &z[b+5], &z[b+6], &z[b+7],
			&z[b+8], &z[b+9], &z[b+10], &z[b+11], &z[b+12], &z[b+13], &z[b+14], &z[b+15],
		)
	}
	for i := 0; i < 8; i++ {
		b := i * 2
		argon2Permute(
			&z[b+0], &z[b+1], &z[b+16], &z[b+17], &z[b+32], &z[b+33], &z[b+48], &z[b+49],
			&z[b+64], &z[b+65], &z[b+80], &z[b+81], &z[b+96], &z[b+97], &z[b+112], &z[b+113],
		)
	}
	if withXor {
		for i := range dst {
			dst[i] ^= r[i] ^ z[i]
		}
	} else {
		for i := range dst {
			dst[i] = r[i] ^ z[i]
		}
	}
}

func argon2Blamka(a, b, c, d *uint64) {
	*a += *b + 2*uint64(uint32(*a))*uint64(uint32(*b))
	*d = bits.RotateLeft64(*d^*a, -32)
	*c += *d + 2*uint64(uint32(*c))*uint64(uint32(*d))
	*b = bits.RotateLeft64(*b^*c, -24)
	*a += *b + 2*uint64(uint32(*a))*uint64(uint32(*b))
	*d = bits.RotateLeft64(*d^*a, -16)
	*c += *d + 2*uint64(uint32(*c))*uint64(uint32(*d))
	*b = bits.RotateLeft64(*b^*c, -63)
}

func argon2Permute(v0, v1, v2, v3, v4, v5, v6, v7, v8, v9, v10, v11, v12, v13, v14, v15 *uint64) {
	argon2Blamka(v0, v4, v8, v12)
	argon2Blamka(v1, v5, v9, v13)
	argon2Blamka(v2, v6, v10, v14)
	argon2Blamka(v3, v7, v11, v15)
	argon2Blamka(v0, v5, v10, v15)
	argon2Blamka(v1, v6, v11, v12)
	argon2Blamka(v2, v7, v8, v13)
	argon2Blamka(v3, v4, v9, v14)
}
