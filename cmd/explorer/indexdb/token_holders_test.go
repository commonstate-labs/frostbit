package indexdb

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"dex/keys"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

func holderTestOwner(i int) string { return fmt.Sprintf("0x%040x", i+1) }
func holderTestPage(family string, items ...HolderStateItem) *HolderStatePage {
	return &HolderStatePage{ProjectionVersion: 1, Height: 1, BlockID: "block-1", StateRoot: "0x" + strings.Repeat("01", 32), Family: family, Items: items}
}
func holderTestBalance(t *testing.T, owner, asset string, b *pb.TokenBalance) HolderStateItem {
	t.Helper()
	raw, err := proto.Marshal(&pb.TokenBalanceRecord{Address: owner, Token: asset, Balance: b})
	if err != nil {
		t.Fatal(err)
	}
	return HolderStateItem{keys.KeyBalance(owner, asset), base64.StdEncoding.EncodeToString(raw)}
}
func holderTestClaim(owner, asset, amount string) HolderStateItem {
	return HolderStateItem{keys.KeyAssetClaimTotal(owner, asset), base64.StdEncoding.EncodeToString([]byte(amount))}
}
func holderTestReady(t *testing.T, idb *IndexDB, balances, claims []HolderStateItem) {
	t.Helper()
	balance := holderTestPage("balance", balances...)
	if err := idb.BeginHolderBaseline("http://node", balance); err != nil {
		t.Fatal(err)
	}
	if err := idb.ImportHolderBaselinePage("http://node", "", balance); err != nil {
		t.Fatal(err)
	}
	if err := idb.ImportHolderBaselinePage("http://node", "", holderTestPage("claim_total", claims...)); err != nil {
		t.Fatal(err)
	}
	block := readModelTestBlock(1, "block-1", "genesis")
	if err := idb.IndexBlockWithReadModel(block, sealedReadModel(t, block)); err != nil {
		t.Fatal(err)
	}
}
func holderTestMutations(items ...HolderStateItem) []*pb.ReadModelMutation {
	out := []*pb.ReadModelMutation{readModelPut(0, keys.KeyHolderProjectionVersion(), []byte("1"), pb.ReadModelRetention_READ_MODEL_RETENTION_CURRENT)}
	for i, item := range items {
		raw, _ := base64.StdEncoding.DecodeString(item.ValueBase64)
		out = append(out, readModelPut(uint32(i+1), item.Key, raw, pb.ReadModelRetention_READ_MODEL_RETENTION_CURRENT))
	}
	return out
}

func TestTokenHoldersBucketsClaimsAtomicUpdateAndRetention(t *testing.T) {
	idb := newReadModelTestDB(t)
	owner := holderTestOwner(0)
	protocol := "__runtime_fee_pool__"
	holderTestReady(t, idb, []HolderStateItem{
		holderTestBalance(t, owner, "br_asset_with_underscores", &pb.TokenBalance{Balance: "1", MinerLockedBalance: "2", LiquidLockedBalance: "3", WitnessLockedBalance: "4", LeverageLockedBalance: "5", OrderFrozenBalance: "6"}),
		holderTestBalance(t, protocol, "br_asset_with_underscores", &pb.TokenBalance{Balance: "9"}),
	}, []HolderStateItem{holderTestClaim(owner, "br_asset_with_underscores", "7"), holderTestClaim(holderTestOwner(1), "br_asset_with_underscores", "11")})
	page, err := idb.GetTokenHoldersPage(context.Background(), "br_asset_with_underscores", "", 50)
	if err != nil || len(page.Items) != 3 || page.Items[0].Total != "28" || page.Items[1].Total != "11" || page.Items[2].Total != "9" {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	block := readModelTestBlock(2, "block-2", "block-1")
	balance := holderTestBalance(t, owner, "br_asset_with_underscores", &pb.TokenBalance{OrderFrozenBalance: "20"})
	model := sealedReadModel(t, block, holderTestMutations(balance, holderTestClaim(owner, "br_asset_with_underscores", "30"))...)
	if err := idb.IndexBlockWithReadModel(block, model); err != nil {
		t.Fatal(err)
	}
	if err := idb.IndexBlockWithReadModel(block, model); err != nil {
		t.Fatal(err)
	}
	page, err = idb.GetTokenHoldersPage(context.Background(), "br_asset_with_underscores", "", 50)
	if err != nil || page.IndexedHeight != 2 || page.Items[0].Total != "50" {
		t.Fatalf("replaced buckets=%+v err=%v", page, err)
	}
	if _, err := idb.pruneHeight(1); err != nil {
		t.Fatal(err)
	}
	page, err = idb.GetTokenHoldersPage(context.Background(), "br_asset_with_underscores", "", 50)
	if err != nil || len(page.Items) != 3 || page.Items[0].Total != "50" {
		t.Fatalf("retention removed current rows: %+v %v", page, err)
	}
	assertIndexValue(t, idb, KeyReadModelOwner(balance.Key), "")
	assertIndexValue(t, idb, KeyReadModelOwner(keys.KeyHolderProjectionVersion()), "")
	if raw, err := idb.Get(balance.Key); err != nil || raw == "" {
		t.Fatalf("raw CURRENT removed: %v", err)
	}
	block = readModelTestBlock(3, "block-3", "block-2")
	mutations := holderTestMutations()
	for _, key := range []string{keys.KeyBalance(protocol, "br_asset_with_underscores"), keys.KeyAssetClaimTotal(holderTestOwner(1), "br_asset_with_underscores")} {
		mutations = append(mutations, &pb.ReadModelMutation{Ordinal: uint32(len(mutations)), Key: key, Op: pb.ReadModelMutationOp_READ_MODEL_MUTATION_DELETE, Retention: pb.ReadModelRetention_READ_MODEL_RETENTION_CURRENT})
	}
	if err := idb.IndexBlockWithReadModel(block, sealedReadModel(t, block, mutations...)); err != nil {
		t.Fatal(err)
	}
	if _, err := idb.pruneHeight(2); err != nil {
		t.Fatal(err)
	}
	page, err = idb.GetTokenHoldersPage(context.Background(), "br_asset_with_underscores", "", 50)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("zero cleanup=%+v err=%v", page, err)
	}
}

func TestTokenHoldersPaginationBoundariesCursorAndCancellation(t *testing.T) {
	for _, n := range []int{199, 200, 201} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			idb := newReadModelTestDB(t)
			items := make([]HolderStateItem, n)
			for i := range items {
				items[i] = holderTestBalance(t, holderTestOwner(i), "FB", &pb.TokenBalance{Balance: "1"})
			}
			holderTestReady(t, idb, items, nil)
			page, stats, err := idb.tokenHoldersPage(context.Background(), "FB", "", 200)
			if err != nil || len(page.Items) != min(n, 200) || page.HasMore != (n > 200) || stats.RowsScanned != n {
				t.Fatalf("n=%d page=%+v stats=%+v err=%v", n, page, stats, err)
			}
			if n > 200 {
				last, stats, err := idb.tokenHoldersPage(context.Background(), "FB", page.NextCursor, 200)
				if err != nil || len(last.Items) != 1 || last.HasMore || stats.RowsScanned != 1 || last.Items[0].Address != holderTestOwner(200) {
					t.Fatalf("next=%+v stats=%+v err=%v", last, stats, err)
				}
				if _, err := idb.GetTokenHoldersPage(context.Background(), "BTC", page.NextCursor, 50); !errors.Is(err, ErrInvalidHolderCursor) {
					t.Fatalf("cross asset cursor: %v", err)
				}
				if err := idb.ResetTokenHolders(); err != nil {
					t.Fatal(err)
				}
				holderTestReady(t, idb, items, nil)
				                                                                               
				if err := idb.ConfirmHolderBaseline(); err != nil {
					t.Fatal(err)
				}
				if _, err := idb.GetTokenHoldersPage(context.Background(), "FB", page.NextCursor, 50); !errors.Is(err, ErrInvalidHolderCursor) {
					t.Fatalf("generation cursor: %v", err)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if _, err := idb.GetTokenHoldersPage(ctx, "FB", "", 50); !errors.Is(err, context.Canceled) {
				t.Fatalf("cancel=%v", err)
			}
		})
	}
}

func TestTokenHoldersRestartIncompleteBaselineAndRejectMalformedPages(t *testing.T) {
	path := t.TempDir()
	idb, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	page := holderTestPage("balance", holderTestBalance(t, holderTestOwner(0), "FB", &pb.TokenBalance{Balance: "12"}))
	page.HasMore = true
	page.NextCursor = "page-2"
	if err := idb.BeginHolderBaseline("http://node", page); err != nil {
		t.Fatal(err)
	}
	if err := idb.ImportHolderBaselinePage("http://node", "", page); err != nil {
		t.Fatal(err)
	}
	if err := idb.ImportHolderBaselinePage("http://node", "", page); err != nil {
		t.Fatalf("exact repeated page must no-op: %v", err)
	}
	if empty, err := idb.IsHistoryEmpty(); err != nil || !empty {
		t.Fatalf("staging must not prevent history bootstrap: %v %v", empty, err)
	}
	if err := idb.Close(); err != nil {
		t.Fatal(err)
	}
	idb, err = New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer idb.Close()
	meta, err := idb.GetHolderBootstrapState()
	if err != nil || meta.Cursor != "page-2" {
		t.Fatalf("resume=%+v %v", meta, err)
	}
	if _, err := idb.GetTokenHoldersPage(context.Background(), "FB", "", 50); !errors.Is(err, ErrHoldersNotReady) {
		t.Fatalf("partial baseline exposed: %v", err)
	}
	last := holderTestPage("balance")
	if err := idb.ImportHolderBaselinePage("http://other", "page-2", last); err == nil {
		t.Fatal("source mismatch accepted")
	}
	last.StateRoot = "0x" + strings.Repeat("ff", 32)
	if err := idb.ImportHolderBaselinePage("http://node", "page-2", last); err == nil {
		t.Fatal("root mismatch accepted")
	}
	last = holderTestPage("balance")
	if err := idb.ImportHolderBaselinePage("http://node", "page-2", last); err != nil {
		t.Fatal(err)
	}
	claim := holderTestPage("claim_total", holderTestClaim(holderTestOwner(0), "FB", "-1"))
	if err := idb.ImportHolderBaselinePage("http://node", "", claim); err == nil {
		t.Fatal("negative claim accepted")
	}
	if err := idb.ImportHolderBaselinePage("http://node", "", holderTestPage("claim_total")); err != nil {
		t.Fatal(err)
	}
	bad := readModelTestBlock(1, "wrong-chain", "genesis")
	if err := idb.IndexBlockWithReadModel(bad, sealedReadModel(t, bad)); !errors.Is(err, ErrInvalidHolderProjection) {
		t.Fatalf("anchor mismatch=%v", err)
	}
	if height, _ := idb.GetSyncHeight(); height != 0 {
		t.Fatal("bad anchor advanced height")
	}
	block := readModelTestBlock(1, "block-1", "genesis")
	if err := idb.IndexBlockWithReadModel(block, sealedReadModel(t, block)); err != nil {
		t.Fatal(err)
	}
	block = readModelTestBlock(2, "block-2", "block-1")
	if err := idb.IndexBlockWithReadModel(block, sealedReadModel(t, block)); !errors.Is(err, ErrInvalidHolderProjection) {
		t.Fatalf("missing marker=%v", err)
	}
	if height, _ := idb.GetSyncHeight(); height != 1 {
		t.Fatal("missing marker advanced height")
	}
}

func TestTokenHoldersLargePebbleWorkBounds(t *testing.T) {
	idb := newReadModelTestDB(t)
	start := time.Now()
	first := holderTestPage("balance")
	if err := idb.BeginHolderBaseline("http://node", first); err != nil {
		t.Fatal(err)
	}
	cursor := ""
	for offset := 0; offset < 50000; offset += 500 {
		page := holderTestPage("balance")
		for i := offset; i < offset+500; i++ {
			page.Items = append(page.Items, holderTestBalance(t, holderTestOwner(i), "FB", &pb.TokenBalance{Balance: "100"}))
		}
		page.HasMore = offset+500 < 50000
		if page.HasMore {
			page.NextCursor = fmt.Sprint(offset + 500)
		}
		if err := idb.ImportHolderBaselinePage("http://node", cursor, page); err != nil {
			t.Fatal(err)
		}
		cursor = page.NextCursor
	}
	if err := idb.ImportHolderBaselinePage("http://node", "", holderTestPage("claim_total")); err != nil {
		t.Fatal(err)
	}
	block := readModelTestBlock(1, "block-1", "genesis")
	if err := idb.IndexBlockWithReadModel(block, sealedReadModel(t, block)); err != nil {
		t.Fatal(err)
	}
	baselineTime := time.Since(start)
	                                                                       
	changes := make(map[holderIdentity]*holderChange, 10000)
	for i := 0; i < 10000; i++ {
		item := holderTestBalance(t, holderTestOwner(i), "FB", &pb.TokenBalance{Balance: "99"})
		raw, _ := base64.StdEncoding.DecodeString(item.ValueBase64)
		if err := collectHolderChange(changes, item.Key, raw, false); err != nil {
			t.Fatal(err)
		}
		if err := collectHolderChange(changes, keys.KeyAssetClaimTotal(holderTestOwner(i), "FB"), []byte("1"), false); err != nil {
			t.Fatal(err)
		}
	}
	batch := idb.NewBatch()
	start = time.Now()
	work, err := idb.applyHolderChanges(batch, changes)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Commit(); err != nil {
		t.Fatal(err)
	}
	batch.Close()
	updateTime := time.Since(start)
	if work.RowsRead != 10000 || work.RowsWritten != 10000 || work.RowsScanned != 0 {
		t.Fatalf("nonlinear update work: %+v", work)
	}
	start = time.Now()
	page, read, err := idb.tokenHoldersPage(context.Background(), "FB", "", 200)
	if err != nil || len(page.Items) != 200 || read.RowsScanned != 201 || !page.HasMore {
		t.Fatalf("unbounded page %+v %v", read, err)
	}
	if page.Items[0].Total != "100" {
		t.Fatal("both family update double counted")
	}
	missing, readMissing, err := idb.tokenHoldersPage(context.Background(), "different-asset", "", 200)
	if err != nil || len(missing.Items) != 0 || readMissing.RowsScanned != 0 {
		t.Fatalf("cross asset scan %+v %v", readMissing, err)
	}
	t.Logf("50k baseline=%s; 5k two-sided tx-equivalent + 10k claims update=%s reads=%d writes=%d scans=%d; page200=%s scanned=%d", baselineTime, updateTime, work.RowsRead, work.RowsWritten, work.RowsScanned, time.Since(start), read.RowsScanned)
	                                                                             
	if err := idb.ResetTokenHolders(); err != nil {
		t.Fatal(err)
	}
	iter, err := idb.db.NewIter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer iter.Close()
	if iter.SeekGE([]byte(holderNamespace)) && strings.HasPrefix(string(iter.Key()), holderNamespace) {
		t.Fatal("reset leaked previous generation")
	}
}

func TestTokenHoldersMetadataSerialization(t *testing.T) {
	raw, err := json.Marshal(TokenHoldersPage{Items: []TokenHolder{}})
	if err != nil || !strings.Contains(string(raw), `"next_cursor":""`) {
		t.Fatalf("terminal cursor missing: %s %v", raw, err)
	}
}

func TestTokenHoldersRejectAmbiguousOwnerAcrossAllMutations(t *testing.T) {
	item := holderTestBalance(t, "alice_team", "FB", &pb.TokenBalance{Balance: "1"})
	raw, _ := base64.StdEncoding.DecodeString(item.ValueBase64)
	for _, test := range []struct {
		key   string
		value []byte
		del   bool
	}{
		{item.Key, raw, false}, {item.Key, nil, true}, {keys.KeyAssetClaimTotal("alice_team", "FB"), []byte("1"), false},
	} {
		if err := collectHolderChange(make(map[holderIdentity]*holderChange), test.key, test.value, test.del); err == nil {
			t.Fatalf("ambiguous key accepted: %s", test.key)
		}
	}
	for _, owner := range []string{holderTestOwner(0), "__runtime_fee_pool__", "alice"} {
		item := holderTestBalance(t, owner, "FB", &pb.TokenBalance{Balance: "1"})
		raw, _ := base64.StdEncoding.DecodeString(item.ValueBase64)
		if err := collectHolderChange(make(map[holderIdentity]*holderChange), item.Key, raw, false); err != nil {
			t.Fatalf("valid owner %s: %v", owner, err)
		}
	}
}
