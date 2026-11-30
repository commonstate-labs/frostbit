package consensus

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"testing"

	statedb "dex/stateDB"
	"dex/types"

	"golang.org/x/crypto/sha3"
)

func refConsensusLtHashLeaf(k string, v []byte) [statedb.LtHashElements]uint16 {
	h := sha3.NewShake256()
	var lenBuf [8]byte
	_, _ = h.Write([]byte("dex-state-leaf-lthash16-v2"))
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(k)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write([]byte(k))
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(v)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write(v)
	var raw [statedb.LtHashBytes]byte
	_, _ = h.Read(raw[:])
	var out [statedb.LtHashElements]uint16
	for i := range out {
		out[i] = binary.LittleEndian.Uint16(raw[i*2:])
	}
	return out
}

func refConsensusEncodeLtHash(lanes [statedb.LtHashElements]uint16) []byte {
	out := make([]byte, statedb.LtHashBytes)
	for i, v := range lanes {
		binary.LittleEndian.PutUint16(out[i*2:], v)
	}
	return out
}

func refConsensusStateRoot(kc, kb, vb int64, lanes [statedb.LtHashElements]uint16) []byte {
	h := sha256.New()
	var lenBuf [8]byte
	_, _ = h.Write([]byte("dex-state-root-lthash16-v2"))
	binary.BigEndian.PutUint64(lenBuf[:], uint64(kc))
	_, _ = h.Write(lenBuf[:])
	binary.BigEndian.PutUint64(lenBuf[:], uint64(kb))
	_, _ = h.Write(lenBuf[:])
	binary.BigEndian.PutUint64(lenBuf[:], uint64(vb))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write(refConsensusEncodeLtHash(lanes))
	return h.Sum(nil)
}

                                                                                        
                                                                                       
                                                                
func TestFormalLtHashConsensusSnapshotManifest(t *testing.T) {
	kA, vA := "v1_account_cons_a", []byte("alice-state")
	kB, vB := "v1_account_cons_b", []byte{}                       
	leafA := refConsensusLtHashLeaf(kA, vA)
	leafB := refConsensusLtHashLeaf(kB, vB)
	var sumLanes [statedb.LtHashElements]uint16
	for i := range sumLanes {
		sumLanes[i] = leafA[i] + leafB[i]
	}
	wantRoot := refConsensusStateRoot(2, int64(len(kA)+len(kB)), int64(len(vA)+len(vB)), sumLanes)

	                                                                                                
	makeValid := func(nShards int) *types.StateSnapshotShardsResponse {
		shards := make([]types.StateSnapshotShard, nShards)
		zeroBytes := make([]byte, statedb.LtHashBytes)
		for i := range shards {
			name := fmt.Sprintf("%x", i)
			if nShards == 256 {
				name = fmt.Sprintf("%02x", i)
			}
			shards[i] = types.StateSnapshotShard{Shard: name, LtHash: append([]byte(nil), zeroBytes...)}
		}
		shards[0] = types.StateSnapshotShard{
			Shard: shards[0].Shard, Count: 1, TotalKeyBytes: int64(len(kA)), TotalValueBytes: int64(len(vA)),
			LtHash: refConsensusEncodeLtHash(leafA),
		}
		shards[nShards-1] = types.StateSnapshotShard{
			Shard: shards[nShards-1].Shard, Count: 1, TotalKeyBytes: int64(len(kB)), TotalValueBytes: int64(len(vB)),
			LtHash: refConsensusEncodeLtHash(leafB),
		}
		return &types.StateSnapshotShardsResponse{SnapshotHeight: 42, Shards: shards}
	}

	if err := validateSnapshotManifest(makeValid(16), 42, wantRoot); err != nil {
		t.Fatalf("valid 16-shard manifest rejected: %v", err)
	}
	if err := validateSnapshotManifest(makeValid(256), 42, wantRoot); err != nil {
		t.Fatalf("valid 256-shard manifest rejected: %v", err)
	}

	                                 
	if err := validateSnapshotManifest(nil, 42, wantRoot); err == nil {
		t.Fatal("nil manifest accepted")
	}
	errResp := makeValid(16)
	errResp.Error = "peer error"
	if err := validateSnapshotManifest(errResp, 42, wantRoot); err == nil {
		t.Fatal("error-bearing manifest accepted")
	}
	if err := validateSnapshotManifest(makeValid(16), 43, wantRoot); err == nil {
		t.Fatal("height mismatch accepted")
	}

	                                          
	emptyResp := makeValid(16)
	emptyResp.Shards = nil
	if err := validateSnapshotManifest(emptyResp, 42, wantRoot); err == nil {
		t.Fatal("empty shards accepted")
	}
	over256 := makeValid(256)
	over256.Shards = append(over256.Shards, types.StateSnapshotShard{Shard: "extra", LtHash: make([]byte, statedb.LtHashBytes)})
	if err := validateSnapshotManifest(over256, 42, wantRoot); err == nil {
		t.Fatal(">256 shards accepted")
	}

	                                     
	emptyName := makeValid(16)
	emptyName.Shards[1].Shard = ""
	if err := validateSnapshotManifest(emptyName, 42, wantRoot); err == nil {
		t.Fatal("empty shard name accepted")
	}
	dup := makeValid(16)
	dup.Shards[2].Shard = dup.Shards[1].Shard
	if err := validateSnapshotManifest(dup, 42, wantRoot); err == nil {
		t.Fatal("duplicate shard accepted")
	}

	                                         
	for _, badLen := range []int{0, 32, statedb.LtHashBytes - 1, statedb.LtHashBytes + 1} {
		m := makeValid(16)
		m.Shards[0].LtHash = make([]byte, badLen)
		if err := validateSnapshotManifest(m, 42, wantRoot); err == nil {
			t.Fatalf("bad lt_hash length %d accepted", badLen)
		}
	}

	                                                                  
	for _, field := range []string{"count", "key_bytes", "val_bytes"} {
		neg := makeValid(16)
		ovf := makeValid(16)
		switch field {
		case "count":
			neg.Shards[1].Count = -1
			ovf.Shards[1].Count = math.MaxInt64/2 + 100
			ovf.Shards[2].Count = math.MaxInt64/2 + 100
		case "key_bytes":
			neg.Shards[1].TotalKeyBytes = -1
			ovf.Shards[1].TotalKeyBytes = math.MaxInt64/2 + 100
			ovf.Shards[2].TotalKeyBytes = math.MaxInt64/2 + 100
		case "val_bytes":
			neg.Shards[1].TotalValueBytes = -1
			ovf.Shards[1].TotalValueBytes = math.MaxInt64/2 + 100
			ovf.Shards[2].TotalValueBytes = math.MaxInt64/2 + 100
		}
		if err := validateSnapshotManifest(neg, 42, wantRoot); err == nil {
			t.Fatalf("negative %s accepted", field)
		}
		                                                                                  
		var wKC, wKB, wVB int64
		for _, sh := range ovf.Shards {
			wKC += sh.Count
			wKB += sh.TotalKeyBytes
			wVB += sh.TotalValueBytes
		}
		wrappedRoot := refConsensusStateRoot(wKC, wKB, wVB, sumLanes)
		if err := validateSnapshotManifest(ovf, 42, wrappedRoot); err == nil {
			t.Fatalf("int64 overflow in %s accepted", field)
		}
	}

	                                 
	tampered := makeValid(16)
	tampered.Shards[0].LtHash[1000] ^= 0x01
	if err := validateSnapshotManifest(tampered, 42, wantRoot); err == nil {
		t.Fatal("1-bit tampered shard LtHash accepted")
	}

	                                                                                                              
	forgedSameDiag64 := append([]byte(nil), wantRoot...)
	forgedSameDiag64[31] ^= 0x01
	for _, badCertRoot := range [][]byte{
		forgedSameDiag64,
		wantRoot[:8],
		make([]byte, statedb.StateRootSize),
		append(append([]byte(nil), wantRoot...), 0x00),
		nil,
	} {
		if err := validateSnapshotManifest(makeValid(16), 42, badCertRoot); err == nil {
			t.Fatalf("invalid certStateRoot (len=%d) accepted", len(badCertRoot))
		}
	}
}
