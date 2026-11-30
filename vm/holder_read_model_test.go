package vm

import (
	"bytes"
	"dex/assetid"
	"fmt"
	"testing"
	"time"

	"dex/keys"
	"dex/pb"
	statedb "dex/stateDB"

	"google.golang.org/protobuf/proto"
)

func TestHolderReadModelCurrentValuesDeletesAndEmptyCoverage(t *testing.T) {
	balance, err := proto.Marshal(&pb.TokenBalanceRecord{Address: "owner", Token: assetid.FB, Balance: &pb.TokenBalance{Balance: "1", MinerLockedBalance: "2", LiquidLockedBalance: "3", WitnessLockedBalance: "4", LeverageLockedBalance: "5", OrderFrozenBalance: "6"}})
	if err != nil {
		t.Fatal(err)
	}
	diff := []WriteOp{
		{Key: keys.KeyBalance("owner", assetid.FB), Value: balance},
		{Key: keys.KeyBalance("old", assetid.FB), Del: true},
		{Key: keys.KeyAssetClaimTotal("owner", assetid.FB), Value: []byte("7")},
		{Key: keys.KeyAssetClaimTotal("old", assetid.FB), Del: true},
	}
	block := &pb.Block{BlockHash: "block-10", Header: &pb.BlockHeader{Height: 10}}
	for _, ops := range [][]WriteOp{nil, diff} {
		model, err := buildBlockReadModel(block, ops)
		if err != nil {
			t.Fatal(err)
		}
		if err := pb.VerifyBlockReadModel(model, 10, "block-10"); err != nil {
			t.Fatal(err)
		}
		mutations := readModelMutationMap(model)
		marker := mutations[keys.KeyHolderProjectionVersion()]
		if marker == nil || string(marker.Value) != "1" || marker.Retention != pb.ReadModelRetention_READ_MODEL_RETENTION_CURRENT {
			t.Fatalf("coverage marker missing: %+v", marker)
		}
		if len(model.Mutations) != len(ops)+1 {
			t.Fatalf("unexpected duplicate/omitted holdings: %d", len(model.Mutations))
		}
		for _, op := range ops {
			got := mutations[op.Key]
			if got == nil || got.Retention != pb.ReadModelRetention_READ_MODEL_RETENTION_CURRENT || !bytes.Equal(got.Value, op.Value) || (got.Op == pb.ReadModelMutationOp_READ_MODEL_MUTATION_DELETE) != op.Del {
				t.Fatalf("incorrect current mutation %s: %+v", op.Key, got)
			}
		}
		                                                                       
		if got := finalizedNodeDiff(ops); len(got) != len(ops) {
			t.Fatalf("state writes lost: %d/%d", len(got), len(ops))
		}
	}
	if keys.IsStatefulKey(keys.KeyHolderProjectionVersion()) {
		t.Fatal("coverage marker must not enter StateDB")
	}
}

func TestHolderReadModelRealOverlayPerformance(t *testing.T) {
	for _, count := range []int{999, 1000, 1001, 5000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			database, err := statedb.New(statedb.Config{DataDir: t.TempDir(), ShardHexWidth: 1, CheckpointEvery: 1000000})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { database.Close() })
			balanceRecord := func(owner string) []byte {
				encoded, err := proto.Marshal(&pb.TokenBalanceRecord{Address: owner, Token: assetid.FB, Balance: &pb.TokenBalance{Balance: "100", OrderFrozenBalance: "20", MinerLockedBalance: "30", LiquidLockedBalance: "40", WitnessLockedBalance: "50", LeverageLockedBalance: "60"}})
				if err != nil {
					t.Fatal(err)
				}
				return encoded
			}
			seed := make([]statedb.KVUpdate, 0, count)
			for i := 0; i < count; i++ {
				owner := fmt.Sprintf("0x%040x", i+1)
				seed = append(seed, statedb.KVUpdate{Key: keys.KeyBalance(owner, assetid.FB), Value: balanceRecord(owner)})
			}
			if err := database.ApplyAccountUpdate(1, seed...); err != nil {
				t.Fatal(err)
			}
			reads, scans := 0, 0
			view := NewStateView(func(key string) ([]byte, error) { reads++; v, _, err := database.Get(key); return v, err }, func(prefix string) (map[string][]byte, error) {
				scans++
				return nil, fmt.Errorf("unexpected scan %q", prefix)
			})
			                                                                       
			                                                                      
			for i := 0; i < count; i++ {
				owner := fmt.Sprintf("0x%040x", i+1)
				balance := balanceRecord(owner)
				view.Set(keys.KeyBalance(owner, assetid.FB), balance)
				view.Set(keys.KeyBalance(owner, assetid.FB), balance)
				if i%2 == 0 {
					view.Del(keys.KeyBalance(owner, assetid.FB))
				}
				recipient := fmt.Sprintf("0x%040x", i+count+1)
				view.Set(keys.KeyBalance(recipient, assetid.FB), balanceRecord(recipient))
				view.Set(keys.KeyAssetClaimTotal(owner, assetid.FB), []byte("75"))
				releaseStateViewHistory(view)
			}
			diff := view.Diff()
			readsBefore, scansBefore := reads, scans
			beforeRoot := database.GetLiveFingerprintBytes()
			start := time.Now()
			model, err := buildBlockReadModel(&pb.Block{BlockHash: "block-2", Header: &pb.BlockHeader{Height: 2}}, diff)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatal(err)
			}
			if len(model.Mutations) != 3*count+1 || reads != readsBefore || scans != scansBefore {
				t.Fatalf("amplified projection: N=%d rows=%d extra reads=%d scans=%d", count, len(model.Mutations), reads-readsBefore, scans-scansBefore)
			}
			if !bytes.Equal(beforeRoot, database.GetLiveFingerprintBytes()) || len(view.Diff()) != len(diff) {
				t.Fatal("read-only projection changed authoritative state")
			}
			                                                                             
			                                                                              
			if size := proto.Size(model); size > 620*count+1024 {
				t.Fatalf("unbounded sidecar bytes: %d", size)
			}
			if err := pb.VerifyBlockReadModel(model, 2, "block-2"); err != nil {
				t.Fatal(err)
			}
			t.Logf("N=%d finalDiff=%d mutations=%d tombstones=%d extra reads=0 scans=0 writes=0 bytes=%d projection=%s", count, len(diff), len(model.Mutations), (count+1)/2, proto.Size(model), elapsed)
		})
	}
}
