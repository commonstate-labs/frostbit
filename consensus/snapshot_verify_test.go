package consensus

import (
	"math"
	"testing"

	statedb "dex/stateDB"
	"dex/types"
)

func TestValidateSnapshotManifestLtHashFailClosed(t *testing.T) {
	leafA := statedb.HashStateKVLeaf("v1_account_a", []byte("alice"))
	leafB := statedb.HashStateKVLeaf("v1_account_b", []byte("bob"))

	var acc statedb.StateRootAccumulator
	acc.Add("v1_account_a", []byte("alice"))
	acc.Add("v1_account_b", []byte("bob"))
	validRoot := acc.RootBytes()

	makeValid := func() *types.StateSnapshotShardsResponse {
		return &types.StateSnapshotShardsResponse{
			SnapshotHeight: 100,
			Shards: []types.StateSnapshotShard{
				{Shard: "0", Count: 1, TotalKeyBytes: int64(len("v1_account_a")), TotalValueBytes: 5, LtHash: leafA.BytesSlice()},
				{Shard: "1", Count: 1, TotalKeyBytes: int64(len("v1_account_b")), TotalValueBytes: 3, LtHash: leafB.BytesSlice()},
			},
		}
	}

	if err := validateSnapshotManifest(makeValid(), 100, validRoot); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}

	                                                                      
	forgedPrefixRoot := append([]byte(nil), validRoot...)
	forgedPrefixRoot[31] ^= 0x01
	if err := validateSnapshotManifest(makeValid(), 100, forgedPrefixRoot); err == nil {
		t.Fatal("must reject certStateRoot matching only first 8 bytes")
	}

	                                               
	for _, badRoot := range [][]byte{nil, validRoot[:8], make([]byte, statedb.StateRootSize), append(append([]byte(nil), validRoot...), 0)} {
		if err := validateSnapshotManifest(makeValid(), 100, badRoot); err == nil {
			t.Fatalf("must reject invalid certStateRoot len=%d", len(badRoot))
		}
	}

	                                                                                                   
	emptyShards := makeValid()
	emptyShards.Shards = nil
	if err := validateSnapshotManifest(emptyShards, 100, validRoot); err == nil {
		t.Fatal("must reject empty shards")
	}

	tooMany := makeValid()
	tooMany.Shards = make([]types.StateSnapshotShard, 257)
	if err := validateSnapshotManifest(tooMany, 100, validRoot); err == nil {
		t.Fatal("must reject >256 shards")
	}

	dup := makeValid()
	dup.Shards[1].Shard = dup.Shards[0].Shard
	if err := validateSnapshotManifest(dup, 100, validRoot); err == nil {
		t.Fatal("must reject duplicate shard")
	}

	for _, badLen := range []int{0, 32, statedb.LtHashBytes - 1, statedb.LtHashBytes + 1} {
		m := makeValid()
		m.Shards[0].LtHash = make([]byte, badLen)
		if err := validateSnapshotManifest(m, 100, validRoot); err == nil {
			t.Fatalf("must reject lt_hash length %d", badLen)
		}
	}

	neg := makeValid()
	neg.Shards[0].Count = -1
	if err := validateSnapshotManifest(neg, 100, validRoot); err == nil {
		t.Fatal("must reject negative shard count")
	}

	ovf := makeValid()
	ovf.Shards[0].Count = math.MaxInt64
	ovf.Shards[1].Count = 1
	if err := validateSnapshotManifest(ovf, 100, validRoot); err == nil {
		t.Fatal("must reject int64 overflow in shard aggregation")
	}
}
