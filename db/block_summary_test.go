package db

import (
	"bytes"
	"dex/config"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"fmt"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func makeTestBlockWithTxs(height uint64, blockID string, txCount int) *pb.Block {
	body := make([]*pb.AnyTx, txCount)
	for i := 0; i < txCount; i++ {
		body[i] = &pb.AnyTx{
			Content: &pb.AnyTx_Transaction{
				Transaction: &pb.Transaction{
					Base: &pb.BaseMessage{
						TxId:        fmt.Sprintf("tx-%d-%d", height, i),
						FromAddress: "0x1111111111111111111111111111111111111111",
						Fee:         "1000",
						Nonce:       uint64(i + 1),
						Signature:   bytes.Repeat([]byte{0xab}, 65),
					},
					To:     "0x2222222222222222222222222222222222222222",
					Amount: "1000000",
				},
			},
		}
	}
	return &pb.Block{
		BlockHash:         blockID,
		AccumulatedReward: fmt.Sprintf("%d", 50+height),
		BitMap:            bytes.Repeat([]byte{0xff}, 16),
		MinerSignature:    bytes.Repeat([]byte{0xcd}, 64),
		ShortTxs:          bytes.Repeat([]byte{0xef}, 32),
		Header: &pb.BlockHeader{
			Height:        height,
			PrevBlockHash: fmt.Sprintf("blk-%d", height-1),
			StateRoot:     bytes.Repeat([]byte{byte(height)}, 32),
			TxsHash:       fmt.Sprintf("txshash-%d", height),
			Miner:         fmt.Sprintf("miner-%d", height%20),
			Window:        int32(height % 4),
		},
		Body: body,
	}
}

func TestDecodeBlockHeaderSummaryEquivalence(t *testing.T) {
	for _, tc := range []struct {
		name  string
		block *pb.Block
	}{
		{"empty_body", makeTestBlockWithTxs(1, "blk-1", 0)},
		{"dense_body", makeTestBlockWithTxs(42, "blk-42", 250)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := proto.Marshal(tc.block)
			if err != nil {
				t.Fatal(err)
			}
			got, err := decodeBlockHeaderSummary(raw)
			if err != nil {
				t.Fatalf("decode failed: %v", err)
			}
			                                                            
			for i := range raw {
				raw[i] ^= 0xff
			}
			if got.Height != tc.block.Header.Height ||
				got.BlockHash != tc.block.BlockHash ||
				got.TxsHash != tc.block.Header.TxsHash ||
				got.Miner != tc.block.Header.Miner ||
				got.TxCount != int32(len(tc.block.Body)) ||
				got.AccumulatedReward != tc.block.AccumulatedReward ||
				got.Window != tc.block.Header.Window ||
				!bytes.Equal(got.StateRoot, tc.block.Header.StateRoot) {
				t.Fatalf("summary mismatch: got=%+v want block=%+v", got, tc.block.Header)
			}
		})
	}

	                                                                                          
	part1, err := proto.Marshal(&pb.BlockHeader{Height: 99, Miner: "miner-merged", Window: 2})
	if err != nil {
		t.Fatal(err)
	}
	part2, err := proto.Marshal(&pb.BlockHeader{TxsHash: "txh-99", StateRoot: []byte{1, 2, 3, 4}})
	if err != nil {
		t.Fatal(err)
	}
	var merged []byte
	merged = protowire.AppendTag(merged, 1, protowire.BytesType)
	merged = protowire.AppendString(merged, "blk-merged")
	merged = protowire.AppendTag(merged, 2, protowire.BytesType)
	merged = protowire.AppendBytes(merged, part1)
	merged = protowire.AppendTag(merged, 3, protowire.BytesType)
	merged = protowire.AppendBytes(merged, []byte{0x0a, 0x00})
	merged = protowire.AppendTag(merged, 2, protowire.BytesType)
	merged = protowire.AppendBytes(merged, part2)
	merged = protowire.AppendTag(merged, 3, protowire.BytesType)
	merged = protowire.AppendBytes(merged, []byte{0x0a, 0x00})
	merged = protowire.AppendTag(merged, 4, protowire.BytesType)
	merged = protowire.AppendString(merged, "77")

	got, err := decodeBlockHeaderSummary(merged)
	if err != nil {
		t.Fatalf("merged header decode failed: %v", err)
	}
	if got.Height != 99 || got.Miner != "miner-merged" || got.TxsHash != "txh-99" || got.Window != 2 ||
		got.TxCount != 2 || got.AccumulatedReward != "77" || !bytes.Equal(got.StateRoot, []byte{1, 2, 3, 4}) {
		t.Fatalf("merged decode mismatch: %+v", got)
	}

	                                                                  
	if _, err := decodeBlockHeaderSummary([]byte{0xff, 0xff}); err == nil {
		t.Fatal("expected error for truncated wire bytes")
	}
	noHeader, _ := proto.Marshal(&pb.Block{BlockHash: "no-header"})
	if _, err := decodeBlockHeaderSummary(noHeader); err == nil {
		t.Fatal("expected error for block without header")
	}
}

func TestReadBlockSummariesByIDsHotAndCold(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Database.BlockCacheSize = 10
	mgr, err := NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("summary-test", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.InitWriteQueue(64, time.Hour)

	const total = 120
	ids := make([]string, 0, total+2)
	for h := uint64(1); h <= total; h++ {
		id := fmt.Sprintf("blk-%03d", h)
		if err := mgr.SaveBlock(makeTestBlockWithTxs(h, id, 20)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	                                                                             
	mgr.EnqueueSet(keys.KeyBlockData("blk-corrupt"), "\xff\xff\xff")
	mismatchedRaw, _ := ProtoMarshal(makeTestBlockWithTxs(200, "wrong-hash", 1))
	mgr.EnqueueSet(keys.KeyBlockData("blk-mismatch"), string(mismatchedRaw))
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	ids = append(ids, "blk-corrupt", "blk-mismatch", "blk-missing", "blk-001")                     
	summaries, err := mgr.ReadBlockSummariesByIDs(ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(summaries) != total {
		t.Fatalf("got %d summaries, want %d", len(summaries), total)
	}
	for h := uint64(1); h <= total; h++ {
		id := fmt.Sprintf("blk-%03d", h)
		s, ok := summaries[id]
		if !ok {
			t.Fatalf("missing summary for %s", id)
		}
		if s.Height != h || s.TxCount != 20 || s.BlockHash != id || s.AccumulatedReward != fmt.Sprintf("%d", 50+h) {
			t.Fatalf("summary mismatch for %s: %+v", id, s)
		}
	}
}

func BenchmarkReadBlockSummariesVsFullUnmarshal(b *testing.B) {
	cfg := config.DefaultConfig()
	cfg.Database.BlockCacheSize = 10
	mgr, err := NewManagerWithConfig(b.TempDir(), logs.NewNodeLogger("bench-summary", 0), cfg)
	if err != nil {
		b.Fatal(err)
	}
	defer mgr.Close()
	mgr.InitWriteQueue(64, time.Hour)

	const count = 100
	ids := make([]string, 0, count)
	for h := uint64(1); h <= count; h++ {
		id := fmt.Sprintf("bench-blk-%03d", h)
		if err := mgr.SaveBlock(makeTestBlockWithTxs(h, id, 200)); err != nil {
			b.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := mgr.ForceFlush(); err != nil {
		b.Fatal(err)
	}
	                                                            
	mgr.cachedBlocksMu.Lock()
	mgr.cachedBlocks = nil
	mgr.cachedBlocksMu.Unlock()

	b.Run("streaming_summary_batch", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			got, err := mgr.ReadBlockSummariesByIDs(ids)
			if err != nil || len(got) != count {
				b.Fatalf("len=%d err=%v", len(got), err)
			}
		}
	})

	b.Run("legacy_full_unmarshal_loop", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			hits := 0
			for _, id := range ids {
				blk, err := mgr.GetBlockByID(id)
				if err == nil && blk != nil && blk.Header != nil {
					hits++
				}
			}
			if hits != count {
				b.Fatalf("hits=%d want %d", hits, count)
			}
		}
	})
}
