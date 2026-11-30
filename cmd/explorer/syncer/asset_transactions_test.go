package syncer

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"dex/pb"
)

func TestRecentAssetBackfillBoundedResumableAndSourceSafe(t *testing.T) {
	s, idb := newTestSyncer(t)
	s.assetTransactionsEnabled = true
	blocks := map[uint64]*pb.Block{}
	for h := uint64(1); h <= 25; h++ {
		b := &pb.Block{Header: &pb.BlockHeader{Height: h, PrevBlockHash: fmt.Sprintf("block-%d", h-1)}, BlockHash: fmt.Sprintf("block-%d", h)}
		b.Body = []*pb.AnyTx{{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{Base: &pb.BaseMessage{TxId: fmt.Sprintf("0x%064x", h), Status: pb.Status_SUCCEED}, TokenAddress: "FB", Amount: "1"}}}}
		blocks[h] = b
		if err := idb.IndexBlock(b); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	load := func(ctx context.Context, h uint64) (*finalizedBlock, error) {
		calls++
		model, err := emptyReadModelForBlock(blocks[h])
		return &finalizedBlock{Block: blocks[h], ReadModel: model}, err
	}
	if err := s.prepareAssetTransactions(context.Background(), s.sourceVersion, s.node, false, 25, load); err != nil {
		t.Fatal(err)
	}
	meta, _ := idb.GetAssetTransactionMetadata()
	if calls != 20 || meta.IndexedHeight != 20 {
		t.Fatalf("bounded progress calls=%d meta=%+v", calls, meta)
	}
	if err := s.prepareAssetTransactions(context.Background(), s.sourceVersion, s.node, false, 25, load); err != nil {
		t.Fatal(err)
	}
	meta, _ = idb.GetAssetTransactionMetadata()
	if calls != 25 || meta.IndexedHeight != 25 {
		t.Fatalf("resume %+v calls=%d", meta, calls)
	}
	if err := s.prepareAssetTransactions(context.Background(), s.sourceVersion, s.node, false, 25, load); err != nil || calls != 25 {
		t.Fatalf("caught-up reloaded blocks %d %v", calls, err)
	}
	page, err := idb.GetAssetTransactionsPage(context.Background(), "FB", "", 50)
	if err != nil || len(page.Items) != 25 {
		t.Fatalf("backfill %v %+v", err, page)
	}
	                                                                         
	if err := idb.ResetAssetTransactions(s.node, 1); err != nil {
		t.Fatal(err)
	}
	version := s.sourceVersion
	loadChanged := func(ctx context.Context, h uint64) (*finalizedBlock, error) { s.SetNode("other"); return load(ctx, h) }
	if err := s.prepareAssetTransactions(context.Background(), version, meta.SourceNode, false, 25, loadChanged); !errors.Is(err, errSyncSourceChanged) {
		t.Fatalf("stale source %v", err)
	}
	meta, _ = idb.GetAssetTransactionMetadata()
	if meta.IndexedHeight != 0 {
		t.Fatalf("stale source changed cursor %+v", meta)
	}
}

func TestRecentAssetBackfillPrunedBaselineAndTransportFailure(t *testing.T) {
	s, idb := newTestSyncer(t)
	s.assetTransactionsEnabled = true
	for h := uint64(1); h <= 10; h++ {
		if err := idb.IndexBlock(&pb.Block{Header: &pb.BlockHeader{Height: h, PrevBlockHash: fmt.Sprintf("block-%d", h-1)}, BlockHash: fmt.Sprintf("block-%d", h)}); err != nil {
			t.Fatal(err)
		}
	}
	load := func(ctx context.Context, h uint64) (*finalizedBlock, error) {
		if h < 8 {
			return nil, errBlockNotFound
		}
		b := &pb.Block{Header: &pb.BlockHeader{Height: h, PrevBlockHash: fmt.Sprintf("block-%d", h-1)}, BlockHash: fmt.Sprintf("block-%d", h)}
		m, err := emptyReadModelForBlock(b)
		return &finalizedBlock{Block: b, ReadModel: m}, err
	}
	if err := s.prepareAssetTransactions(context.Background(), s.sourceVersion, s.node, false, 10, load); err != nil {
		t.Fatal(err)
	}
	meta, _ := idb.GetAssetTransactionMetadata()
	if meta.FirstHeight != 8 || meta.IndexedHeight != 10 {
		t.Fatalf("pruned range %+v", meta)
	}
	if err := idb.ResetAssetTransactions(s.node, 1); err != nil {
		t.Fatal(err)
	}
	broken := func(context.Context, uint64) (*finalizedBlock, error) { return nil, errors.New("timeout") }
	if err := s.prepareAssetTransactions(context.Background(), s.sourceVersion, s.node, false, 10, broken); err == nil {
		t.Fatal("expected transport failure")
	}
	meta, _ = idb.GetAssetTransactionMetadata()
	if meta.FirstHeight != 1 || meta.IndexedHeight != 0 {
		t.Fatal("transport failure skipped history")
	}
}
