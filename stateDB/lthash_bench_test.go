package statedb

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"runtime"
	"testing"

	"golang.org/x/crypto/blake2b"
)

func BenchmarkHashStateKVLeaf(b *testing.B) {
	key := "v1_balance_0x1234567890abcdef1234567890abcdef12345678_FB"
	val := make([]byte, 128)
	for i := range val {
		val[i] = byte(i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink LtHash
	for i := 0; i < b.N; i++ {
		sink = HashStateKVLeaf(key, val)
	}
	_ = sink
}

func BenchmarkLeafHash_Comparison(b *testing.B) {
	key := "v1_balance_0x1234567890abcdef1234567890abcdef12345678_FB"
	val := make([]byte, 160)
	for i := range val {
		val[i] = byte(i * 3)
	}

	b.Run("Legacy_XOR_SHA256", func(b *testing.B) {
		b.ReportAllocs()
		var acc [32]byte
		var lenBuf [8]byte
		h := sha256.New()
		var out [32]byte
		for i := 0; i < b.N; i++ {
			h.Reset()
			h.Write([]byte("dex-state-leaf-v1"))
			binary.BigEndian.PutUint64(lenBuf[:], uint64(len(key)))
			h.Write(lenBuf[:])
			h.Write([]byte(key))
			binary.BigEndian.PutUint64(lenBuf[:], uint64(len(val)))
			h.Write(lenBuf[:])
			h.Write(val)
			h.Sum(out[:0])
			for j := range acc {
				acc[j] ^= out[j]
			}
		}
		_ = acc
	})

	b.Run("LtHash16_SHAKE256", func(b *testing.B) {
		b.ReportAllocs()
		sc := newLtHashScratch()
		var acc LtHash
		for i := 0; i < b.N; i++ {
			addLtHashFromLE(&acc, sc.hashLeafRaw(key, val))
		}
		_ = acc
	})

	b.Run("LtHash16_BLAKE2xb", func(b *testing.B) {
		b.ReportAllocs()
		var raw [LtHashBytes]byte
		var acc LtHash
		buf := make([]byte, len(stateLeafDomain)+8+len(key)+8+len(val))
		n := copy(buf, stateLeafDomain)
		binary.BigEndian.PutUint64(buf[n:], uint64(len(key)))
		n += 8
		n += copy(buf[n:], key)
		binary.BigEndian.PutUint64(buf[n:], uint64(len(val)))
		n += 8
		copy(buf[n:], val)
		for i := 0; i < b.N; i++ {
			xof, _ := blake2b.NewXOF(LtHashBytes, nil)
			_, _ = xof.Write(buf)
			_, _ = xof.Read(raw[:])
			addLtHashFromLE(&acc, &raw)
		}
		_ = acc
	})
}

func BenchmarkPrepareStateApplyItems_60k(b *testing.B) {
	const count = 60000
	kvs := make([]KVUpdate, count)
	oldVal := make([]byte, 96)
	newVal := make([]byte, 112)
	for i := range oldVal {
		oldVal[i] = byte(i)
	}
	for i := range newVal {
		newVal[i] = byte(i + 1)
	}
	for i := 0; i < count; i++ {
		kvs[i] = KVUpdate{
			Key:                   fmt.Sprintf("v1_balance_0x%040x_FB", i),
			Value:                 newVal,
			HasOldValue:           true,
			OldExists:             i%2 == 0,
			OldValue:              oldVal,
			OldValueAuthoritative: true,
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, deltas, _ := prepareStateApplyItems(kvs, 1)
		if len(deltas) != 16 {
			b.Fatalf("unexpected shard count %d", len(deltas))
		}
	}
}

func BenchmarkApplyAccountUpdate_60k(b *testing.B) {
	const count = 60000
	db, err := New(Config{
		Backend:         BackendPebble,
		DataDir:         b.TempDir(),
		ShardHexWidth:   1,
		CheckpointEvery: 100000,
	})
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()

	baseVal := make([]byte, 96)
	nextVal := make([]byte, 96)
	for i := range baseVal {
		baseVal[i] = byte(i)
		nextVal[i] = byte(i + 7)
	}
	seed := make([]KVUpdate, count)
	for i := 0; i < count; i++ {
		seed[i] = KVUpdate{
			Key:                   fmt.Sprintf("v1_balance_0x%040x_FB", i),
			Value:                 baseVal,
			HasOldValue:           true,
			OldExists:             false,
			OldValueAuthoritative: true,
		}
	}
	if err := db.ApplyAccountUpdate(1, seed...); err != nil {
		b.Fatal(err)
	}

	updates := make([]KVUpdate, count)
	b.ReportAllocs()
	b.ResetTimer()
	for iter := 0; iter < b.N; iter++ {
		prev, cur := baseVal, nextVal
		if iter%2 == 1 {
			prev, cur = nextVal, baseVal
		}
		for i := 0; i < count; i++ {
			updates[i] = KVUpdate{
				Key:                   seed[i].Key,
				Value:                 cur,
				HasOldValue:           true,
				OldExists:             true,
				OldValue:              prev,
				OldValueAuthoritative: true,
			}
		}
		if err := db.ApplyAccountUpdate(uint64(iter+2), updates...); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRebuildLiveFingerprints_100k(b *testing.B) {
	const count = 100000
	db, err := New(Config{
		Backend:         BackendPebble,
		DataDir:         b.TempDir(),
		ShardHexWidth:   1,
		CheckpointEvery: 100000,
	})
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()

	val := make([]byte, 128)
	for i := range val {
		val[i] = byte(i)
	}
	const batch = 20000
	for off := 0; off < count; off += batch {
		kvs := make([]KVUpdate, batch)
		for i := 0; i < batch; i++ {
			kvs[i] = KVUpdate{
				Key:                   fmt.Sprintf("v1_account_0x%040x", off+i),
				Value:                 val,
				HasOldValue:           true,
				OldExists:             false,
				OldValueAuthoritative: true,
			}
		}
		if err := db.ApplyAccountUpdate(uint64(off/batch+1), kvs...); err != nil {
			b.Fatal(err)
		}
	}

	b.Run("Serial_1Worker", func(b *testing.B) {
		old := runtime.GOMAXPROCS(1)
		defer runtime.GOMAXPROCS(old)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := db.rebuildLiveFingerprints(); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Parallel_8Workers", func(b *testing.B) {
		old := runtime.GOMAXPROCS(8)
		defer runtime.GOMAXPROCS(old)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := db.rebuildLiveFingerprints(); err != nil {
				b.Fatal(err)
			}
		}
	})
}
