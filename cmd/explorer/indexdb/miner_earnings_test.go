package indexdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"dex/assetid"
	"dex/pb"
	"dex/queryevents"
)

const earningsMinerA = "0x1111111111111111111111111111111111111111"
const earningsMinerB = "0x2222222222222222222222222222222222222222"
const earningsPayout = "0x3333333333333333333333333333333333333333"

func earningsTestBlock(t *testing.T, height uint64, proposer string, rewards ...queryevents.MinerReward) (*pb.Block, *pb.BlockReadModel) {
	t.Helper()
	block := readModelTestBlock(height, fmt.Sprintf("block-%d", height), fmt.Sprintf("block-%d", height-1))
	block.Header.Miner = "v1_node_" + proposer
	projection := queryevents.MinerEarningsProjection{Version: 1, Height: height, BlockID: block.BlockHash, Proposer: proposer, Rewards: append([]queryevents.MinerReward{}, rewards...)}
	return block, earningsTestModel(t, block, projection)
}
func earningsTestModel(t *testing.T, block *pb.Block, projection queryevents.MinerEarningsProjection) *pb.BlockReadModel {
	t.Helper()
	raw, err := json.Marshal(projection)
	if err != nil {
		t.Fatal(err)
	}
	return sealedReadModel(t, block, readModelPut(0, minerEarningsProjectionKey, raw, pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED))
}
func earningsReward(miner, kind, asset, amount string) queryevents.MinerReward {
	return queryevents.MinerReward{Miner: miner, RewardAddress: earningsPayout, Kind: kind, AssetID: asset, Amount: amount}
}
func earningsPage(t *testing.T, idb *IndexDB, miner, view, height, cursor string, limit int) *MinerEarningsPage {
	t.Helper()
	page, err := idb.GetMinerEarningsPage(context.Background(), miner, view, height, cursor, limit)
	if err != nil {
		t.Fatal(err)
	}
	return page
}
func TestMinerEarningsSharedRecipientAtomicReplayRestartAndSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index")
	idb, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = idb.Close() }()
	idb.BindHolderSource("source-A")
	block, model := earningsTestBlock(t, 1, earningsMinerA, earningsReward(earningsMinerA, "BLOCK_PROPOSER", assetid.FB, "5000"), earningsReward(earningsMinerB, "BLOCK_ACTIVE", assetid.FB, "2500"), earningsReward(earningsMinerA, "SPOT_FEE", assetid.FB, "7"), earningsReward(earningsMinerA, "SPOT_FEE", "ETH.USDT", "11"))
	if err = idb.IndexBlockWithReadModel(block, model); err != nil {
		t.Fatal(err)
	}
	a := earningsPage(t, idb, earningsMinerA, "summary", "", "", 20)
	b := earningsPage(t, idb, earningsMinerB, "summary", "", "", 20)
	payee := earningsPage(t, idb, earningsPayout, "summary", "", "", 20)
	if a.FB.Total != "5007" || a.FB.BlockProposer != "5000" || a.FB.SpotFee != "7" || a.ProducedBlocks != "1" || b.FB.Total != "2500" || b.FB.BlockActive != "2500" || b.ProducedBlocks != "0" || payee.FB.Total != "0" {
		t.Fatalf("wrong identity totals a=%+v b=%+v payout=%+v", a, b, payee)
	}
	if raw, _ := idb.Get(minerEarningsProjectionKey); raw != "" {
		t.Fatal("raw projection was duplicated")
	}
	rows := earningsPage(t, idb, earningsMinerA, "rewards", "1", "", 2)
	if len(rows.Items) != 2 || !rows.HasMore || !rows.DetailAvailable {
		t.Fatalf("height page %+v", rows)
	}
	last := earningsPage(t, idb, earningsMinerA, "rewards", "1", rows.NextCursor, 2)
	if len(last.Items) != 1 || last.HasMore {
		t.Fatalf("height tail %+v", last)
	}
	blocks := earningsPage(t, idb, earningsMinerA, "blocks", "", "", 20)
	var produced MinerProducedBlock
	_ = json.Unmarshal(blocks.Items[0], &produced)
	if produced.FBReward != "5000" || produced.SpotFeeAssetCount != "2" || produced.RewardAddress != earningsPayout {
		t.Fatalf("block detail %+v", produced)
	}
	block2, model2 := earningsTestBlock(t, 2, earningsMinerB)
	if err = idb.IndexBlockWithReadModel(block2, model2); err != nil {
		t.Fatal(err)
	}
	if err = idb.IndexBlockWithReadModel(block, model); err != nil {
		t.Fatal(err)
	}
	if got := earningsPage(t, idb, earningsMinerB, "summary", "", "", 20); got.ProducedBlocks != "1" || got.FB.Total != "2500" {
		t.Fatalf("zero-reward finalized proposal not counted: %+v", got)
	}
	conflict := earningsTestModel(t, block, queryevents.MinerEarningsProjection{Version: 1, Height: 1, BlockID: block.BlockHash, Proposer: earningsMinerA, Rewards: []queryevents.MinerReward{earningsReward(earningsMinerA, "BLOCK_PROPOSER", assetid.FB, "9999")}})
	if err = idb.IndexBlockWithReadModel(block, conflict); err == nil {
		t.Fatal("conflicting replay accepted")
	}
	if err = idb.PruneToKeep(2, 1); err != nil {
		t.Fatal(err)
	}
	if err = idb.Close(); err != nil {
		t.Fatal(err)
	}
	idb, err = New(path)
	if err != nil {
		t.Fatal(err)
	}
	idb.BindHolderSource("source-A")
	a2 := earningsPage(t, idb, earningsMinerA, "summary", "", "", 20)
	if a2.Generation != a.Generation || a2.FB.Total != "5007" || a2.FirstHeight != "1" {
		t.Fatalf("restart/prune changed lifetime totals %+v", a2)
	}
	if len(earningsPage(t, idb, earningsMinerA, "blocks", "", "", 20).Items) != 1 {
		t.Fatal("block history prune removed bounded independent detail")
	}
	idb.BindHolderSource("source-B")
	if _, err = idb.GetMinerEarningsPage(context.Background(), earningsMinerA, "summary", "", "", 20); !errors.Is(err, ErrMinerEarningsUnavailable) {
		t.Fatalf("old source still visible: %v", err)
	}
	block3, model3 := earningsTestBlock(t, 3, earningsMinerA)
	if err = idb.IndexBlockWithReadModel(block3, model3); err != nil {
		t.Fatal(err)
	}
	a3 := earningsPage(t, idb, earningsMinerA, "summary", "", "", 20)
	if a3.Generation == a.Generation || a3.FB.Total != "0" || a3.FirstHeight != "3" || !a3.Partial || a3.ProducedBlocks != "1" {
		t.Fatalf("source reset leaked old totals: %+v", a3)
	}
	if _, err = idb.GetMinerEarningsPage(context.Background(), earningsMinerA, "rewards", "1", rows.NextCursor, 2); !errors.Is(err, ErrInvalidMinerEarningsCursor) {
		t.Fatalf("old generation cursor accepted: %v", err)
	}
	if err = idb.Reset(); err != nil {
		t.Fatal(err)
	}
	if _, err = idb.GetMinerEarningsPage(context.Background(), earningsMinerA, "summary", "", "", 20); !errors.Is(err, ErrMinerEarningsUnavailable) {
		t.Fatal("reset retained earnings")
	}
}

func TestMinerEarningsMissingMarkerIsNotZero(t *testing.T) {
	idb := newReadModelTestDB(t)
	idb.BindHolderSource("node")
	block1, _ := earningsTestBlock(t, 1, earningsMinerA)
	if err := idb.IndexBlockWithReadModel(block1, sealedReadModel(t, block1)); err != nil {
		t.Fatal(err)
	}
	if _, err := idb.GetMinerEarningsPage(context.Background(), earningsMinerA, "summary", "", "", 20); !errors.Is(err, ErrMinerEarningsUnavailable) {
		t.Fatal("legacy history treated as zero earnings")
	}
	block2, model2 := earningsTestBlock(t, 2, earningsMinerA)
	if err := idb.IndexBlockWithReadModel(block2, model2); err != nil {
		t.Fatal(err)
	}
	block3, _ := earningsTestBlock(t, 3, earningsMinerA)
	if err := idb.IndexBlockWithReadModel(block3, sealedReadModel(t, block3)); err != nil {
		t.Fatal(err)
	}
	page := earningsPage(t, idb, earningsMinerA, "summary", "", "", 20)
	if !page.Partial || page.FirstHeight != "2" || page.MissingBlocks != "1" || page.ProducedBlocks != "1" {
		t.Fatalf("wrong partial coverage %+v", page)
	}
	if earningsPage(t, idb, earningsMinerA, "rewards", "3", "", 20).DetailAvailable {
		t.Fatal("missing projection marked complete")
	}
}

func TestMinerEarningsMalformedProjectionRollsBackEntireIndexBatch(t *testing.T) {
	tests := map[string]func(*queryevents.MinerEarningsProjection){
		"height": func(p *queryevents.MinerEarningsProjection) { p.Height++ }, "block": func(p *queryevents.MinerEarningsProjection) { p.BlockID = "wrong" }, "proposer": func(p *queryevents.MinerEarningsProjection) { p.Proposer = earningsMinerB }, "version": func(p *queryevents.MinerEarningsProjection) { p.Version++ }, "missing_rows": func(p *queryevents.MinerEarningsProjection) { p.Rewards = nil },
		"duplicate": func(p *queryevents.MinerEarningsProjection) { p.Rewards = append(p.Rewards, p.Rewards[0]) }, "negative": func(p *queryevents.MinerEarningsProjection) { p.Rewards[0].Amount = "-1" }, "zero": func(p *queryevents.MinerEarningsProjection) { p.Rewards[0].Amount = "0" }, "leading_zero": func(p *queryevents.MinerEarningsProjection) { p.Rewards[0].Amount = "01" }, "wrong_hot": func(p *queryevents.MinerEarningsProjection) { p.Rewards[0].Miner = earningsMinerB }, "wrong_asset": func(p *queryevents.MinerEarningsProjection) { p.Rewards[0].AssetID = "ETH.USDT" }, "unknown_kind": func(p *queryevents.MinerEarningsProjection) { p.Rewards[0].Kind = "TRANSFER" }, "recipient": func(p *queryevents.MinerEarningsProjection) { p.Rewards[0].RewardAddress = "malformed" },
	}
	for name, alter := range tests {
		t.Run(name, func(t *testing.T) {
			idb := newReadModelTestDB(t)
			idb.BindHolderSource("node")
			block, _ := earningsTestBlock(t, 1, earningsMinerA)
			block.Body = []*pb.AnyTx{testTransferTx("must-not-leak", earningsMinerA)}
			p := queryevents.MinerEarningsProjection{Version: 1, Height: 1, BlockID: block.BlockHash, Proposer: earningsMinerA, Rewards: []queryevents.MinerReward{earningsReward(earningsMinerA, "BLOCK_PROPOSER", assetid.FB, "5")}}
			alter(&p)
			if err := idb.IndexBlockWithReadModel(block, earningsTestModel(t, block, p)); err == nil {
				t.Fatal("malformed projection accepted")
			}
			if h, _ := idb.GetSyncHeight(); h != 0 {
				t.Fatal("partial sync height committed")
			}
			if tx, _ := idb.GetTxRecord("must-not-leak"); tx != nil {
				t.Fatal("partial transaction committed")
			}
			if raw, _ := idb.Get(minerEarningsMetadataKey); raw != "" {
				t.Fatal("partial earnings committed")
			}
		})
	}
}

func TestMinerEarningsRetentionBoundariesAndBatchIO(t *testing.T) {
	for _, n := range []int{22, 255, 256, 257, 999, 1000, 1001, 1025, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			idb := newReadModelTestDB(t)
			idb.BindHolderSource("node")
			makeRows := func(offset, count int) []queryevents.MinerReward {
				rows := make([]queryevents.MinerReward, count)
				for i := range rows {
					rows[i] = earningsReward(earningsMinerA, "SPOT_FEE", fmt.Sprintf("TOKEN-%06d", offset+i), "1")
				}
				return rows
			}
			apply := func(h uint64, rows []queryevents.MinerReward) MinerEarningsWork {
				block, model := earningsTestBlock(t, h, earningsMinerA, rows...)
				batch := idb.NewBatch()
				defer batch.Close()
				work, err := idb.applyMinerEarnings(batch, block, model)
				if err != nil {
					t.Fatal(err)
				}
				if err = batch.Commit(); err != nil {
					t.Fatal(err)
				}
				return work
			}
			started := time.Now()
			first := apply(1, makeRows(0, n))
			firstTime := time.Since(started)
			if first.Reads != 1 || first.ReadBatches != 0 || first.Scanned != 0 || first.Rewards != n || first.Writes > n+2*min(n, 1000)+4 {
				t.Fatalf("initial IO %+v", first)
			}
			page := earningsPage(t, idb, earningsMinerA, "rewards", "", "", 100)
			total := len(page.Items)
			oldCursor := page.NextCursor
			for page.HasMore {
				page = earningsPage(t, idb, earningsMinerA, "rewards", "", page.NextCursor, 100)
				total += len(page.Items)
			}
			if total != min(n, 1000) {
				t.Fatalf("retained %d want %d", total, min(n, 1000))
			}
			if n > 1000 && earningsPage(t, idb, earningsMinerA, "rewards", "1", "", 100).DetailAvailable {
				t.Fatal("truncated large block marked complete")
			}
			started = time.Now()
			second := apply(2, makeRows(n, 2))
			secondTime := time.Since(started)
			wantEvicted := max(0, min(n, 1000)+2-1000)
			if second.Evictions != wantEvicted || second.ReadBatches > 2 || second.Reads != 4+wantEvicted || second.Scanned != 0 {
				t.Fatalf("incremental IO %+v evictions=%d", second, wantEvicted)
			}
			if len(earningsPage(t, idb, earningsMinerA, "rewards", "2", "", 100).Items) != 2 {
				t.Fatal("height lookup omitted new rewards")
			}
			if oldCursor != "" {
				if _, err := idb.GetMinerEarningsPage(context.Background(), earningsMinerB, "rewards", "", oldCursor, 100); !errors.Is(err, ErrInvalidMinerEarningsCursor) {
					t.Fatal("cursor accepted for other miner")
				}
			}
			                                                                          
			idb.BindHolderSource("replacement")
			third := apply(3, makeRows(0, 1))
			if third.Reads != 1 {
				t.Fatalf("reset unexpectedly reread old totals %+v", third)
			}
			got := earningsPage(t, idb, earningsMinerA, "summary", "", "", 100)
			if got.ProducedBlocks != "1" || len(got.Items) != 1 {
				t.Fatalf("reset/tombstone leak %+v", got)
			}
			t.Logf("rewards=%d first reads=%d batches=%d writes=%d duration=%s; next2 reads=%d batches=%d evictions=%d scans=%d duration=%s; retained<=1000", n, first.Reads, first.ReadBatches, first.Writes, firstTime, second.Reads, second.ReadBatches, second.Evictions, second.Scanned, secondTime)
		})
	}
}

func TestMinerEarningsProducedBlockRetentionAndCancellation(t *testing.T) {
	idb := newReadModelTestDB(t)
	idb.BindHolderSource("node")
	for h := uint64(1); h <= 1001; h++ {
		block, model := earningsTestBlock(t, h, earningsMinerA)
		batch := idb.NewBatch()
		_, err := idb.applyMinerEarnings(batch, block, model)
		if err == nil {
			err = batch.Commit()
		}
		_ = batch.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	page := earningsPage(t, idb, earningsMinerA, "blocks", "", "", 100)
	if page.ProducedBlocks != "1001" || !page.DetailPruned || page.RetainedFromHeight != "2" {
		t.Fatalf("block lifetime/retention %+v", page)
	}
	count := len(page.Items)
	for page.HasMore {
		page = earningsPage(t, idb, earningsMinerA, "blocks", "", page.NextCursor, 100)
		count += len(page.Items)
	}
	if count != 1000 {
		t.Fatalf("retained blocks=%d", count)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := idb.GetMinerEarningsPage(ctx, earningsMinerA, "summary", "", "", 20); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel ignored: %v", err)
	}
}

func TestMinerEarningsQueryIOAndExpiredCursors(t *testing.T) {
	idb := newReadModelTestDB(t)
	idb.BindHolderSource("node")
	rewards := make([]queryevents.MinerReward, 5000)
	for i := range rewards {
		rewards[i] = earningsReward(earningsMinerA, "SPOT_FEE", fmt.Sprintf("ASSET-%05d", i), "1")
	}
	block, model := earningsTestBlock(t, 1, earningsMinerA, rewards...)
	if err := idb.IndexBlockWithReadModel(block, model); err != nil {
		t.Fatal(err)
	}
	for _, view := range []string{"summary", "blocks", "rewards"} {
		for _, height := range []string{"", "1", "2"} {
			if height != "" && view != "rewards" {
				continue
			}
			for _, limit := range []int{1, 20, 100} {
				var work MinerEarningsQueryWork
				page, err := idb.getMinerEarningsPage(context.Background(), earningsMinerA, view, height, "", limit, &work)
				if err != nil {
					t.Fatal(err)
				}
				if work.Scanned > limit+1 || work.PointReads > 4 || work.BatchedReads > limit || work.Batches > 1 {
					t.Fatalf("unbounded %s height=%s limit=%d IO %+v", view, height, limit, work)
				}
				if height == "2" && (len(page.Items) != 0 || work.Scanned != 0 || work.BatchedReads != 0) {
					t.Fatalf("height query scanned unrelated data %+v", work)
				}
				if height == "1" && page.DetailAvailable {
					t.Fatal("5000-row partially trimmed block reported complete")
				}
				if page.HasMore {
					var next MinerEarningsQueryWork
					if _, err = idb.getMinerEarningsPage(context.Background(), earningsMinerA, view, height, page.NextCursor, limit, &next); err != nil {
						t.Fatal(err)
					}
					if next.PointReads > 5 || next.Scanned > limit+1 || next.BatchedReads > limit {
						t.Fatalf("unbounded cursor IO %+v", next)
					}
				}
			}
		}
	}
	page := earningsPage(t, idb, earningsMinerA, "rewards", "", "", 1)
	for _, scope := range []struct{ miner, view, height string }{{earningsMinerB, "rewards", ""}, {earningsMinerA, "summary", ""}, {earningsMinerA, "rewards", "1"}} {
		if _, err := idb.GetMinerEarningsPage(context.Background(), scope.miner, scope.view, scope.height, page.NextCursor, 1); !errors.Is(err, ErrInvalidMinerEarningsCursor) {
			t.Fatalf("cursor scope accepted %+v: %v", scope, err)
		}
	}
	block2, model2 := earningsTestBlock(t, 2, earningsMinerA, rewards[:1000]...)
	if err := idb.IndexBlockWithReadModel(block2, model2); err != nil {
		t.Fatal(err)
	}
	if _, err := idb.GetMinerEarningsPage(context.Background(), earningsMinerA, "rewards", "", page.NextCursor, 1); !errors.Is(err, ErrInvalidMinerEarningsCursor) {
		t.Fatalf("trimmed cursor accepted: %v", err)
	}
	old := earningsPage(t, idb, earningsMinerA, "rewards", "1", "", 100)
	if len(old.Items) != 0 || old.DetailAvailable || !old.DetailPruned {
		t.Fatalf("old height secondary rows survived trim %+v", old)
	}
}

func TestMinerEarningsManyMinersIO(t *testing.T) {
	for _, n := range []int{22, 255, 256, 257, 1025, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			idb := newReadModelTestDB(t)
			idb.BindHolderSource("node")
			rewards := make([]queryevents.MinerReward, n)
			for i := range rewards {
				rewards[i] = earningsReward(fmt.Sprintf("0x%040x", i+1), "BLOCK_ACTIVE", assetid.FB, "3")
			}
			for h := uint64(1); h <= 2; h++ {
				block, model := earningsTestBlock(t, h, earningsMinerA, rewards...)
				batch := idb.NewBatch()
				work, err := idb.applyMinerEarnings(batch, block, model)
				if err == nil {
					err = batch.Commit()
				}
				_ = batch.Close()
				if err != nil {
					t.Fatal(err)
				}
				if h == 2 && (work.Reads != 2*n+2 || work.ReadBatches != 1 || work.Scanned != 0 || work.Writes != 4*n+3) {
					t.Fatalf("miners=%d unbounded work %+v", n, work)
				}
			}
			page := earningsPage(t, idb, rewards[n-1].Miner, "summary", "", "", 20)
			if page.FB.Total != "6" || page.ProducedBlocks != "0" {
				t.Fatalf("tail miner omitted %+v", page)
			}
			t.Logf("miners=%d second block: exact reads=%d, one sorted batch, writes=%d, prefix scans=0", n, 2*n+2, 4*n+3)
		})
	}
}

func TestMinerEarningsConcurrentSnapshot(t *testing.T) {
	idb := newReadModelTestDB(t)
	idb.BindHolderSource("node")
	models := make([]*pb.BlockReadModel, 101)
	blocks := make([]*pb.Block, 101)
	for h := 1; h <= 100; h++ {
		blocks[h], models[h] = earningsTestBlock(t, uint64(h), earningsMinerA, earningsReward(earningsMinerA, "BLOCK_PROPOSER", assetid.FB, "1"))
	}
	if err := idb.IndexBlockWithReadModel(blocks[1], models[1]); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	errCh := make(chan error, 1)
	go func() {
		defer wg.Done()
		for h := 2; h <= 100; h++ {
			if err := idb.IndexBlockWithReadModel(blocks[h], models[h]); err != nil {
				errCh <- err
				return
			}
		}
	}()
	for i := 0; i < 100; i++ {
		page, err := idb.GetMinerEarningsPage(context.Background(), earningsMinerA, "blocks", "", "", 100)
		if err != nil {
			t.Error(err)
			break
		}
		if page.ProducedBlocks != page.IndexedHeight || page.FB.Total != page.ProducedBlocks {
			t.Errorf("mixed snapshot: %+v", page)
			break
		}
		var row MinerProducedBlock
		if len(page.Items) == 0 || json.Unmarshal(page.Items[0], &row) != nil || row.Height != page.IndexedHeight {
			t.Errorf("rows/meta inconsistent %+v", page)
			break
		}
	}
	wg.Wait()
	select {
	case err := <-errCh:
		t.Fatal(err)
	default:
	}
}

                                                                            
                                                                              
func TestMinerEarningsCrashBoundary(t *testing.T) {
	const modeKey = "DEX_TEST_MINER_EARNINGS_CRASH_MODE"
	const pathKey = "DEX_TEST_MINER_EARNINGS_CRASH_PATH"
	if mode := os.Getenv(modeKey); mode != "" {
		idb, err := New(os.Getenv(pathKey))
		if err != nil {
			t.Fatal(err)
		}
		idb.BindHolderSource("node")
		block, model := earningsTestBlock(t, 1, earningsMinerA, earningsReward(earningsMinerA, "BLOCK_PROPOSER", assetid.FB, "7"))
		if mode == "before" {
			batch := idb.NewBatch()
			if _, err = idb.applyMinerEarnings(batch, block, model); err != nil {
				t.Fatal(err)
			}
		} else if err = idb.IndexBlockWithReadModel(block, model); err != nil {
			t.Fatal(err)
		}
		if mode == "flushed" {
			if err = idb.db.Flush(); err != nil {
				t.Fatal(err)
			}
		}
		os.Exit(23)
	}
	for _, mode := range []string{"before", "after", "flushed"} {
		t.Run(mode, func(t *testing.T) {
			path := t.TempDir()
			cmd := exec.Command(os.Args[0], "-test.run=^TestMinerEarningsCrashBoundary$")
			cmd.Env = append(os.Environ(), modeKey+"="+mode, pathKey+"="+path)
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 23 {
				t.Fatalf("crash helper: %v %s", err, output)
			}
			idb, err := New(path)
			if err != nil {
				t.Fatal(err)
			}
			defer idb.Close()
			idb.BindHolderSource("node")
			if mode == "before" {
				if _, err = idb.GetMinerEarningsPage(context.Background(), earningsMinerA, "summary", "", "", 20); !errors.Is(err, ErrMinerEarningsUnavailable) {
					t.Fatalf("uncommitted batch leaked: %v", err)
				}
			} else {
				                                                            
				                                                              
				                                                             
				page, queryErr := idb.GetMinerEarningsPage(context.Background(), earningsMinerA, "summary", "", "", 20)
				h, heightErr := idb.GetSyncHeight()
				if heightErr != nil {
					t.Fatal(heightErr)
				}
				if errors.Is(queryErr, ErrMinerEarningsUnavailable) {
					if mode == "flushed" {
						t.Fatal("flushed batch did not survive process restart")
					}
					if h != 0 {
						t.Fatalf("sync height survived without earnings: %d", h)
					}
				} else if queryErr != nil || page.FB.Total != "7" || page.ProducedBlocks != "1" || h != 1 {
					t.Fatalf("partially recovered batch: page=%+v sync=%d error=%v", page, h, queryErr)
				}
			}
			block, model := earningsTestBlock(t, 1, earningsMinerA, earningsReward(earningsMinerA, "BLOCK_PROPOSER", assetid.FB, "7"))
			if err = idb.IndexBlockWithReadModel(block, model); err != nil {
				t.Fatal(err)
			}
			page := earningsPage(t, idb, earningsMinerA, "summary", "", "", 20)
			if page.FB.Total != "7" || page.ProducedBlocks != "1" {
				t.Fatalf("crash/retry double counted: %+v", page)
			}
		})
	}
}

func BenchmarkMinerEarningsProjection(b *testing.B) {
	for _, n := range []int{0, 22, 255, 256, 257, 1025, 5000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			idb, err := New(b.TempDir())
			if err != nil {
				b.Fatal(err)
			}
			defer idb.Close()
			idb.BindHolderSource("node")
			rewards := make([]queryevents.MinerReward, n)
			for i := range rewards {
				rewards[i] = earningsReward(earningsMinerA, "SPOT_FEE", fmt.Sprintf("ASSET-%05d", i), "1")
			}
			build := func(h uint64) (*pb.Block, *pb.BlockReadModel) {
				block := readModelTestBlock(h, fmt.Sprintf("block-%d", h), fmt.Sprintf("block-%d", h-1))
				block.Header.Miner = "v1_node_" + earningsMinerA
				model := &pb.BlockReadModel{}
				if n > 0 {
					raw, marshalErr := json.Marshal(queryevents.MinerEarningsProjection{Version: 1, Height: h, BlockID: block.BlockHash, Proposer: earningsMinerA, Rewards: rewards})
					if marshalErr != nil {
						b.Fatal(marshalErr)
					}
					model.Mutations = []*pb.ReadModelMutation{readModelPut(0, minerEarningsProjectionKey, raw, pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED)}
				}
				return block, model
			}
			apply := func(block *pb.Block, model *pb.BlockReadModel) MinerEarningsWork {
				batch := idb.NewBatch()
				work, applyErr := idb.applyMinerEarnings(batch, block, model)
				if applyErr == nil {
					applyErr = batch.Commit()
				}
				_ = batch.Close()
				if applyErr != nil {
					b.Fatal(applyErr)
				}
				return work
			}
			block, model := build(1)
			apply(block, model)
			b.ReportAllocs()
			b.ResetTimer()
			var work MinerEarningsWork
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				block, model = build(uint64(i + 2))
				b.StartTimer()
				work = apply(block, model)
			}
			b.ReportMetric(float64(work.Reads), "read_keys/op")
			b.ReportMetric(float64(work.ReadBatches), "read_batches/op")
			b.ReportMetric(float64(work.Writes), "write_keys/op")
			b.ReportMetric(float64(work.Scanned), "prefix_rows/op")
		})
	}
}

func TestMinerFBEarningsBatchSemanticsAndIOBounds(t *testing.T) {
	idb := newReadModelTestDB(t)
	idb.BindHolderSource("source-A")
	addr := func(i int) string { return fmt.Sprintf("0x%040x", i+1) }

	                                                             
	var unreadyWork MinerEarningsQueryWork
	if _, err := idb.getMinerFBEarningsBatch(context.Background(), []string{addr(0)}, &unreadyWork); !errors.Is(err, ErrMinerEarningsUnavailable) {
		t.Fatalf("unready err=%v want ErrMinerEarningsUnavailable", err)
	}
	if unreadyWork.PointReads != 1 || unreadyWork.Batches != 0 || unreadyWork.Scanned != 0 {
		t.Fatalf("unready work=%+v", unreadyWork)
	}

	                                                                                      
	proposer := addr(0)
	bigReward := "9007199254740993123456"          
	rewards := make([]queryevents.MinerReward, 0, 240)
	rewards = append(rewards,
		earningsReward(proposer, "BLOCK_PROPOSER", assetid.FB, bigReward),
		earningsReward(proposer, "SPOT_FEE", assetid.FB, "7"),
		earningsReward(proposer, "SPOT_FEE", "ETH.USDT", "999999"),
		earningsReward(proposer, "SPOT_FEE", "BTC.BTC", "888888"),
	)
	for i := 1; i < 120; i++ {
		rewards = append(rewards, earningsReward(addr(i), "BLOCK_ACTIVE", assetid.FB, fmt.Sprintf("%d", i*100)))
	}
	block5, model5 := earningsTestBlock(t, 5, proposer, rewards...)
	if err := idb.IndexBlockWithReadModel(block5, model5); err != nil {
		t.Fatal(err)
	}

	                                                                                      
	for _, k := range []int{0, 1, 24, 25, 26, 50} {
		miners := make([]string, k)
		for i := 0; i < k; i++ {
			if i == k-1 && k >= 2 {
				miners[i] = addr(500)                                           
			} else {
				miners[i] = addr(i)
			}
		}
		var work MinerEarningsQueryWork
		batch, err := idb.getMinerFBEarningsBatch(context.Background(), miners, &work)
		if err != nil {
			t.Fatalf("K=%d err=%v", k, err)
		}
		wantBatches := 0
		if k > 0 {
			wantBatches = 1
		}
		if work.PointReads != 1 || work.Batches != wantBatches || work.BatchedReads != k || work.Scanned != 0 {
			t.Fatalf("K=%d unexpected IO work=%+v (want PointReads=1 Batches=%d BatchedReads=%d Scanned=0)", k, work, wantBatches, k)
		}
		if !batch.Partial || batch.FirstHeight != "5" || batch.IndexedHeight != "5" || batch.SourceNode != "source-A" || len(batch.Totals) != k {
			t.Fatalf("K=%d unexpected meta=%+v", k, batch)
		}
		if k > 0 && batch.Totals[proposer] != "9007199254740993123463" {
			t.Fatalf("K=%d proposer total=%q want 9007199254740993123463", k, batch.Totals[proposer])
		}
		if k >= 2 && batch.Totals[addr(500)] != "0" {
			t.Fatalf("K=%d unrecorded miner total=%q want 0", k, batch.Totals[addr(500)])
		}
	}

	                                       
	var dupWork MinerEarningsQueryWork
	dupBatch, err := idb.getMinerFBEarningsBatch(context.Background(), []string{proposer, proposer, addr(1)}, &dupWork)
	if err != nil || dupWork.BatchedReads != 2 || len(dupBatch.Totals) != 2 {
		t.Fatalf("dedup failed: err=%v work=%+v batch=%+v", err, dupWork, dupBatch)
	}

	                                            
	tooMany := make([]string, 51)
	for i := range tooMany {
		tooMany[i] = addr(i)
	}
	if _, err := idb.GetMinerFBEarningsBatch(context.Background(), tooMany); !errors.Is(err, ErrInvalidMinerEarningsQuery) {
		t.Fatalf("K=51 err=%v want ErrInvalidMinerEarningsQuery", err)
	}
	if _, err := idb.GetMinerFBEarningsBatch(context.Background(), []string{"not-an-address"}); !errors.Is(err, ErrInvalidMinerEarningsQuery) {
		t.Fatalf("invalid addr err=%v want ErrInvalidMinerEarningsQuery", err)
	}

	                                                            
	idb.BindHolderSource("source-B")
	if _, err := idb.GetMinerFBEarningsBatch(context.Background(), []string{proposer}); !errors.Is(err, ErrMinerEarningsUnavailable) {
		t.Fatalf("switched source err=%v want ErrMinerEarningsUnavailable", err)
	}

	                                           
	idb.BindHolderSource("source-A")
	b := idb.NewBatch()
	_ = b.SetBytes(minerAssetKey(proposer, assetid.FB), []byte(`{"asset_id":"FB","total":"-5"}`))
	if err := b.Commit(); err != nil {
		t.Fatal(err)
	}
	_ = b.Close()
	if _, err := idb.GetMinerFBEarningsBatch(context.Background(), []string{proposer}); !errors.Is(err, ErrMinerEarningsUnavailable) {
		t.Fatalf("corrupt record err=%v want ErrMinerEarningsUnavailable", err)
	}
}
