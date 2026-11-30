package syncer

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dex/cmd/explorer/indexdb"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

func TestReadyHistoryReportsPrunedPrefix(t *testing.T) {
	status := HistorySyncStatus{Enabled: true, State: "ready", IndexedHeight: 120, ChainHeight: 120}
	status.setCoverage(&indexdb.HistoryMetadata{Partial: true, BaseHeight: 21})
	if status.BaseHeight != 21 || status.GapCount != 0 {
		t.Fatalf("lost prefix-only coverage: %+v", status)
	}
	status.setCoverage(nil)
	if status.BaseHeight != 0 {
		t.Fatalf("retained previous source's coverage: %+v", status)
	}
}

func TestIndexedHistoryResumesAtFirstValidHeightAndReportsGaps(t *testing.T) {
	s, idb := newTestSyncer(t)
	if err := idb.SetPartialHistoryBase(291, "retained window"); err != nil {
		t.Fatal(err)
	}
	indexSyncTestBlock(t, idb, syncTestBlock(291, "hash-291"))
	s.getLatestHeightOverride = fixedLatestHeight(305)
	s.fetchBlockOverride = func(_ context.Context, _ string, h uint64) (*pb.Block, error) {
		switch {
		case h >= 292 && h < 300:
			return nil, errBlockNotFound
		case h == 300 || h == 303:
			return nil, errReadModelNotFound
		default:
			return syncTestBlockWithParent(h, fmt.Sprintf("hash-%d", h), fmt.Sprintf("hash-%d", h-1)), nil
		}
	}
	s.syncOnce(context.Background(), 0)
	assertSyncHeight(t, idb, 291)
	s.syncOnce(context.Background(), 0)
	assertSyncHeight(t, idb, 302)
	status := s.GetHistoryStatus()
	if status.GapCount != 1 || status.LastGapStart != 292 || status.LastGapEnd != 300 || status.GapHeight != 303 || status.State != "blocked" {
		t.Fatalf("first segment status %+v", status)
	}
	s.syncOnce(context.Background(), 0)
	assertSyncHeight(t, idb, 305)
	afterRestart := New(idb, s.node, time.Second, testObserverChainID).GetHistoryStatus()
	if afterRestart.GapCount != 2 || afterRestart.LastGapStart != 303 || afterRestart.LastGapEnd != 303 || afterRestart.IndexedHeight != 305 {
		t.Fatalf("persisted gap status %+v", afterRestart)
	}
	for _, h := range []uint64{291, 301, 302, 304, 305} {
		if hash, _ := idb.GetBlockHash(h); hash != fmt.Sprintf("hash-%d", h) {
			t.Fatalf("lost height %d: %s", h, hash)
		}
	}
	for h := uint64(292); h <= 300; h++ {
		if hash, _ := idb.GetBlockHash(h); hash != "" {
			t.Fatalf("invented height %d: %s", h, hash)
		}
	}
}

func TestHistoryContinuesWhenHolderCheckpointUnavailable(t *testing.T) {
	s, idb := newTestSyncer(t)
	s.EnableTokenHolders()
	s.SetHolderHTTPClient(nil)
	s.getLatestHeightOverride = fixedLatestHeight(3)
	s.fetchBlockOverride = func(_ context.Context, _ string, h uint64) (*pb.Block, error) {
		return syncTestBlockWithParent(h, fmt.Sprintf("hash-%d", h), fmt.Sprintf("hash-%d", h-1)), nil
	}
	s.syncOnce(context.Background(), 0)
	assertSyncHeight(t, idb, 3)
	if state, err := idb.GetHolderBootstrapState(); err != nil || state != nil {
		t.Fatalf("unexpected holder checkpoint %+v %v", state, err)
	}
}

func TestAssetBackfillResumesBetweenCanonicalHistoryGaps(t *testing.T) {
	s, idb := newTestSyncer(t)
	heights := []uint64{1, 2, 5, 6, 9, 10}
	load := func(_ context.Context, h uint64) (*finalizedBlock, error) {
		b := syncTestBlockWithParent(h, fmt.Sprintf("hash-%d", h), fmt.Sprintf("hash-%d", h-1))
		b.Body = []*pb.AnyTx{{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{TxId: fmt.Sprintf("0x%064x", h), Status: pb.Status_SUCCEED}, TokenAddress: "FB", Amount: "1",
		}}}}
		model, err := emptyReadModelForBlock(b)
		return &finalizedBlock{Block: b, ReadModel: model}, err
	}
	indexed := uint64(0)
	for _, h := range heights {
		b, err := load(context.Background(), h)
		if err != nil {
			t.Fatal(err)
		}
		if h == indexed+1 {
			err = idb.IndexBlockWithReadModel(b.Block, b.ReadModel)
		} else {
			err = idb.IndexBlockAfterGap(b.Block, b.ReadModel, indexed+1)
		}
		if err != nil {
			t.Fatal(err)
		}
		indexed = h
	}
	                                                                       
	                                                                     
	s.EnableAssetTransactions()
	loads := 0
	err := s.prepareAssetTransactions(context.Background(), s.sourceVersion, s.node, false, indexed, func(ctx context.Context, h uint64) (*finalizedBlock, error) {
		loads++
		return load(ctx, h)
	})
	if err != nil {
		t.Fatal(err)
	}
	page, err := idb.GetAssetTransactionsPage(context.Background(), "FB", "", 20)
	if err != nil || loads != len(heights) || len(page.Items) != len(heights) || page.CoverageGaps != 2 || page.LastGapStart != 7 || page.LastGapEnd != 8 {
		t.Fatalf("loads=%d page=%+v err=%v", loads, page, err)
	}
	for i, item := range page.Items {
		if item.Height != heights[len(heights)-1-i] {
			t.Fatalf("unexpected asset transaction at %d", item.Height)
		}
	}
}

func TestGapProbeWorkIsBoundedAndRetriesFailedHeight(t *testing.T) {
	for _, length := range []uint64{historyGapProbeBudget - 1, historyGapProbeBudget, historyGapProbeBudget + 1, 3 * historyGapProbeBudget} {
		t.Run(fmt.Sprint(length), func(t *testing.T) {
			s, idb := newTestSyncer(t)
			indexSyncTestBlocks(t, idb, 2)
			next := 3 + length
			s.getLatestHeightOverride = fixedLatestHeight(next)
			calls := map[uint64]int{}
			s.fetchBlockOverride = func(_ context.Context, _ string, h uint64) (*pb.Block, error) {
				calls[h]++
				if h == 5 && calls[h] == 1 {
					return nil, context.DeadlineExceeded
				}
				if h >= 3 && h < next {
					return nil, errBlockNotFound
				}
				return syncTestBlockWithParent(h, fmt.Sprintf("hash-%d", h), fmt.Sprintf("hash-%d", h-1)), nil
			}
			for i := 0; i < 8 && s.GetHistoryStatus().IndexedHeight < next; i++ {
				before := len(calls)
				s.syncOnce(context.Background(), 0)
				if len(calls)-before > historyGapProbeBudget+2 {
					t.Fatalf("per-round budget exceeded %d", len(calls)-before)
				}
			}
			assertSyncHeight(t, idb, next)
			for h := uint64(4); h < next; h++ {
				want := 1
				if h == 5 {
					want = 2
				}
				if calls[h] != want {
					t.Fatalf("height %d requests %d want %d", h, calls[h], want)
				}
			}
		})
	}
}

func TestGapRequiresSameSourceAndDoesNotSkipTransientAbsence(t *testing.T) {
	for _, mode := range []string{"overlap mismatch", "source changed", "gap recovered", "invalid candidate"} {
		t.Run(mode, func(t *testing.T) {
			s, idb := newTestSyncer(t)
			indexSyncTestBlocks(t, idb, 2)
			s.getLatestHeightOverride = fixedLatestHeight(4)
			s.lastIntegrityCheck = time.Now()
			second := false
			s.fetchBlockOverride = func(_ context.Context, _ string, h uint64) (*pb.Block, error) {
				if h == 3 && (!second || mode != "gap recovered") {
					return nil, errReadModelNotFound
				}
				if h == 2 && mode == "overlap mismatch" {
					return syncTestBlock(2, "other-chain"), nil
				}
				if h == 4 && mode == "source changed" {
					s.SetNode("https://other.example")
				}
				if h == 4 && mode == "invalid candidate" {
					return syncTestBlock(8, "hash-8"), nil
				}
				return syncTestBlockWithParent(h, fmt.Sprintf("hash-%d", h), fmt.Sprintf("hash-%d", h-1)), nil
			}
			s.syncOnce(context.Background(), 0)
			second = true
			s.syncOnce(context.Background(), 0)
			want := uint64(2)
			if mode == "gap recovered" {
				want = 4
			}
			assertSyncHeight(t, idb, want)
			if s.GetHistoryStatus().GapCount != 0 {
				t.Fatalf("spurious gap %+v", s.GetHistoryStatus())
			}
		})
	}
}

func TestOnlyRecognizedNotFoundResponsesAreHistoryAbsences(t *testing.T) {
	binaryMissing, _ := proto.Marshal(&pb.GetBlockResponse{Error: "Block not found at height 77"})
	for _, tc := range []struct {
		status int
		body   string
		want   bool
	}{
		{404, string(binaryMissing), true}, {404, "Finalized Explorer read model unavailable on this node", true},
		{404, "not found", false}, {404, "Finalized block unavailable at this height", false},
		{503, "Committed block data unavailable", false}, {404, strings.Replace(string(binaryMissing), "77", "78", 1), false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		s, _ := newTestSyncer(t)
		s.httpClient = server.Client()
		_, err := s.fetchFinalizedBlock(context.Background(), server.URL, 77)
		server.Close()
		if err == nil || historyUnavailable(err) != tc.want {
			t.Fatalf("response %d %q classified as %v", tc.status, tc.body, err)
		}
	}
}
