                   
package statedb

import (
	"crypto/sha256"
	"crypto/sha3"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"math"
	"sync"
)

const (
	StateRootSize  = sha256.Size
	LtHashElements = 1024
	LtHashBytes    = LtHashElements * 2
)

var (
	stateLeafDomain = []byte("dex-state-leaf-lthash16-v2")
	stateRootDomain = []byte("dex-state-root-lthash16-v2")

	ltHashScratchPool = sync.Pool{
		New: func() any {
			sc := newLtHashScratch()
			return &sc
		},
	}
)

                                                                                  
type LtHash [LtHashElements]uint16

func (h *LtHash) Add(other *LtHash) {
	if other == nil {
		return
	}
	for i := range h {
		h[i] += other[i]
	}
}

func (h *LtHash) Sub(other *LtHash) {
	if other == nil {
		return
	}
	for i := range h {
		h[i] -= other[i]
	}
}

func (h *LtHash) IsZero() bool {
	for _, v := range h {
		if v != 0 {
			return false
		}
	}
	return true
}

func (h *LtHash) Bytes() [LtHashBytes]byte {
	var out [LtHashBytes]byte
	for i, v := range h {
		binary.LittleEndian.PutUint16(out[i*2:], v)
	}
	return out
}

func (h *LtHash) BytesSlice() []byte {
	b := h.Bytes()
	return b[:]
}

                                                                               
func (h *LtHash) DiagHash64() uint64 {
	if h == nil {
		return 0
	}
	var b [8]byte
	for i := 0; i < 4; i++ {
		binary.LittleEndian.PutUint16(b[i*2:], h[i])
	}
	return binary.BigEndian.Uint64(b[:])
}

                                                                            
func UnmarshalLtHash(raw []byte) (LtHash, error) {
	if len(raw) != LtHashBytes {
		return LtHash{}, fmt.Errorf("lt_hash length mismatch: got=%d want=%d", len(raw), LtHashBytes)
	}
	var out LtHash
	for i := range out {
		out[i] = binary.LittleEndian.Uint16(raw[i*2:])
	}
	return out, nil
}

type ltHashScratch struct {
	xof  *sha3.SHAKE
	sh   hash.Hash
	sh32 [sha256.Size]byte
	raw  [LtHashBytes]byte
	buf  []byte
}

func newLtHashScratch() ltHashScratch {
	return ltHashScratch{xof: sha3.NewSHAKE256(), sh: sha256.New(), buf: make([]byte, 0, 512)}
}

func (sc *ltHashScratch) shardIndexOf(addr string, width int) int {
	sc.sh.Reset()
	if cap(sc.buf) < len(addr) {
		sc.buf = make([]byte, len(addr))
	} else {
		sc.buf = sc.buf[:len(addr)]
	}
	copy(sc.buf, addr)
	_, _ = sc.sh.Write(sc.buf)
	sum := sc.sh.Sum(sc.sh32[:0])
	if width == 2 {
		return int(sum[0])
	}
	return int(sum[0] >> 4)
}

func (sc *ltHashScratch) hashLeafRaw(key string, value []byte) *[LtHashBytes]byte {
	need := len(stateLeafDomain) + 8 + len(key) + 8 + len(value)
	if cap(sc.buf) < need {
		sc.buf = make([]byte, need)
	} else {
		sc.buf = sc.buf[:need]
	}
	n := copy(sc.buf, stateLeafDomain)
	binary.BigEndian.PutUint64(sc.buf[n:], uint64(len(key)))
	n += 8
	n += copy(sc.buf[n:], key)
	binary.BigEndian.PutUint64(sc.buf[n:], uint64(len(value)))
	n += 8
	copy(sc.buf[n:], value)

	sc.xof.Reset()
	_, _ = sc.xof.Write(sc.buf)
	_, _ = sc.xof.Read(sc.raw[:])
	return &sc.raw
}

func (sc *ltHashScratch) hashLeafRawBytes(key, value []byte) *[LtHashBytes]byte {
	need := len(stateLeafDomain) + 8 + len(key) + 8 + len(value)
	if cap(sc.buf) < need {
		sc.buf = make([]byte, need)
	} else {
		sc.buf = sc.buf[:need]
	}
	n := copy(sc.buf, stateLeafDomain)
	binary.BigEndian.PutUint64(sc.buf[n:], uint64(len(key)))
	n += 8
	n += copy(sc.buf[n:], key)
	binary.BigEndian.PutUint64(sc.buf[n:], uint64(len(value)))
	n += 8
	copy(sc.buf[n:], value)

	sc.xof.Reset()
	_, _ = sc.xof.Write(sc.buf)
	_, _ = sc.xof.Read(sc.raw[:])
	return &sc.raw
}

func addLtHashFromLE(dst *LtHash, raw *[LtHashBytes]byte) {
	for i := 0; i < LtHashElements; i++ {
		dst[i] += binary.LittleEndian.Uint16(raw[i*2:])
	}
}

func subLtHashFromLE(dst *LtHash, raw *[LtHashBytes]byte) {
	for i := 0; i < LtHashElements; i++ {
		dst[i] -= binary.LittleEndian.Uint16(raw[i*2:])
	}
}

func decodeLtHashFromLE(raw *[LtHashBytes]byte) LtHash {
	var out LtHash
	for i := 0; i < LtHashElements; i++ {
		out[i] = binary.LittleEndian.Uint16(raw[i*2:])
	}
	return out
}

func addInt64Checked(a, b int64) (int64, error) {
	if b < 0 {
		return 0, fmt.Errorf("negative accumulator delta: %d", b)
	}
	if a > math.MaxInt64-b {
		return 0, fmt.Errorf("accumulator int64 overflow: %d + %d", a, b)
	}
	return a + b, nil
}

                       
func u64ToBytes(u uint64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, u)
	return b
}

func bytesToU64(b []byte) uint64 {
	if len(b) < 8 {
		return 0
	}
	return binary.BigEndian.Uint64(b)
}

func encodeToken(s string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

func decodeToken(tok string) string {
	if tok == "" {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil {
		return ""
	}
	return string(b)
}

                                                                                          
type StateRootAccumulator struct {
	KeyCount        int64
	TotalKeyBytes   int64
	TotalValueBytes int64
	Digest          LtHash
}

                                                     
func (a *StateRootAccumulator) Add(key string, value []byte) {
	sc := ltHashScratchPool.Get().(*ltHashScratch)
	addLtHashFromLE(&a.Digest, sc.hashLeafRaw(key, value))
	ltHashScratchPool.Put(sc)
	a.KeyCount++
	a.TotalKeyBytes += int64(len(key))
	a.TotalValueBytes += int64(len(value))
}

                                                                                  
func (a *StateRootAccumulator) AddShard(keyCount, totalKeyBytes, totalValueBytes int64, digest *LtHash) error {
	if digest == nil {
		return fmt.Errorf("nil shard lt_hash")
	}
	kc, err := addInt64Checked(a.KeyCount, keyCount)
	if err != nil {
		return fmt.Errorf("key_count: %w", err)
	}
	kb, err := addInt64Checked(a.TotalKeyBytes, totalKeyBytes)
	if err != nil {
		return fmt.Errorf("total_key_bytes: %w", err)
	}
	vb, err := addInt64Checked(a.TotalValueBytes, totalValueBytes)
	if err != nil {
		return fmt.Errorf("total_value_bytes: %w", err)
	}
	a.KeyCount = kc
	a.TotalKeyBytes = kb
	a.TotalValueBytes = vb
	a.Digest.Add(digest)
	return nil
}

                                                                         
func (a *StateRootAccumulator) AddShardBytes(keyCount, totalKeyBytes, totalValueBytes int64, rawLtHash []byte) error {
	digest, err := UnmarshalLtHash(rawLtHash)
	if err != nil {
		return err
	}
	return a.AddShard(keyCount, totalKeyBytes, totalValueBytes, &digest)
}

                                                                                  
func (a *StateRootAccumulator) RootBytes() []byte {
	return StateRootFromParts(a.KeyCount, a.TotalKeyBytes, a.TotalValueBytes, &a.Digest)
}

                                                                                           
func HashStateKVLeaf(key string, value []byte) LtHash {
	sc := ltHashScratchPool.Get().(*ltHashScratch)
	out := decodeLtHashFromLE(sc.hashLeafRaw(key, value))
	ltHashScratchPool.Put(sc)
	return out
}

                                                                                         
func StateRootFromParts(keyCount, totalKeyBytes, totalValueBytes int64, digest *LtHash) []byte {
	h := sha256.New()
	_, _ = h.Write(stateRootDomain)
	writeU64Hash(h, uint64(keyCount))
	writeU64Hash(h, uint64(totalKeyBytes))
	writeU64Hash(h, uint64(totalValueBytes))
	var raw [LtHashBytes]byte
	if digest != nil {
		raw = digest.Bytes()
	}
	_, _ = h.Write(raw[:])
	return h.Sum(nil)
}

                                                                                         
func DigestKV64(key string, value []byte) uint64 {
	leaf := HashStateKVLeaf(key, value)
	return leaf.DiagHash64()
}

                                                                                               
func xxHashKV(key string, value []byte) uint64 {
	return DigestKV64(key, value)
}

func writeU64Hash(h hash.Hash, v uint64) {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], v)
	_, _ = h.Write(buf[:])
}

func isAllZeroBytes(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

                                            
var (
	ErrNotFound = errors.New("not found")
)
