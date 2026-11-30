package syncer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"dex/cmd/explorer/indexdb"
	"dex/keys"
	"dex/pb"
	"dex/utils/diskspace"
	"google.golang.org/protobuf/proto"
)

func syncHolderPage(family string) indexdb.HolderStatePage {
	return indexdb.HolderStatePage{ProjectionVersion: 1, Height: 1, BlockID: "block-1", StateRoot: "0x" + strings.Repeat("01", 32), Family: family, Items: []indexdb.HolderStateItem{}}
}
func syncHolderItem(t *testing.T, i int) indexdb.HolderStateItem {
	t.Helper()
	owner := fmt.Sprintf("0x%040x", i+1)
	raw, err := proto.Marshal(&pb.TokenBalanceRecord{Address: owner, Token: "FB", Balance: &pb.TokenBalance{Balance: "100"}})
	if err != nil {
		t.Fatal(err)
	}
	return indexdb.HolderStateItem{Key: keys.KeyBalance(owner, "FB"), ValueBase64: base64.StdEncoding.EncodeToString(raw)}
}

func TestHolderBootstrapBoundedPagesResumeAndNoUpstreamQueries(t *testing.T) {
	s, idb := newTestSyncer(t)
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/token/holders/state" || r.Method != http.MethodPost {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var req struct {
			Height uint64 `json:"checkpoint_height"`
			Family string `json:"family"`
			Cursor string `json:"cursor"`
			Limit  int    `json:"limit"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req.Limit != 500 {
			t.Errorf("limit=%d", req.Limit)
		}
		if calls > 1 && req.Height != 1 {
			t.Errorf("non-immutable height=%d", req.Height)
		}
		page := syncHolderPage(req.Family)
		if req.Family == "balance" {
			i, _ := strconv.Atoi(req.Cursor)
			page.Items = []indexdb.HolderStateItem{syncHolderItem(t, i)}
			page.HasMore = i < 5
			if page.HasMore {
				page.NextCursor = strconv.Itoa(i + 1)
			}
		}
		_ = json.NewEncoder(w).Encode(page)
	}))
	defer upstream.Close()
	s.SetNode(upstream.URL)
	s.SetHolderHTTPClient(upstream.Client())
	s.EnableTokenHolders()
	version := s.sourceVersion
	if ready, err := s.prepareTokenHolders(context.Background(), version, upstream.URL); err != nil || ready {
		t.Fatalf("first round ready=%v err=%v", ready, err)
	}
	if calls != holderPagesPerRound {
		t.Fatalf("unbounded requests=%d", calls)
	}
	meta, err := idb.GetHolderBootstrapState()
	if err != nil || meta.Cursor != "4" {
		t.Fatalf("resume cursor=%+v %v", meta, err)
	}
	if _, err := idb.GetTokenHoldersPage(context.Background(), "FB", "", 50); !errors.Is(err, indexdb.ErrHoldersNotReady) {
		t.Fatal("incomplete baseline exposed")
	}
	                                                                            
	s2 := New(idb, upstream.URL, time.Second, testObserverChainID)
	s2.SetHolderHTTPClient(upstream.Client())
	s2.EnableTokenHolders()
	if ready, err := s2.prepareTokenHolders(context.Background(), 0, upstream.URL); err != nil || !ready {
		t.Fatalf("second round ready=%v err=%v", ready, err)
	}
	meta, err = idb.GetHolderBootstrapState()
	if err != nil || meta.Phase != "anchoring" {
		t.Fatalf("unverified anchor=%+v %v", meta, err)
	}
	block := syncTestBlockWithParent(1, "block-1", "genesis")
	indexSyncTestBlock(t, idb, block)
	for i := 0; i < 5; i++ {
		page, err := idb.GetTokenHoldersPage(context.Background(), "FB", "", 50)
		if err != nil || len(page.Items) != 6 {
			t.Fatalf("query=%+v %v", page, err)
		}
	}
	if calls != 7 {
		t.Fatalf("front queries caused upstream IO: %d", calls)
	}
	                                                                          
	block = syncTestBlockWithParent(2, "block-2", "block-1")
	model := &pb.BlockReadModel{SchemaVersion: pb.BlockReadModelSchemaVersion, Height: 2, BlockId: block.BlockHash, ParentId: "block-1"}
	if err := pb.SealBlockReadModel(model); err != nil {
		t.Fatal(err)
	}
	if err := s2.indexBlockForSource(0, block, model); !errors.Is(err, indexdb.ErrInvalidHolderProjection) {
		t.Fatalf("missing marker=%v", err)
	}
	if meta, _ := idb.GetHolderBootstrapState(); meta != nil {
		t.Fatal("missing marker did not invalidate ready projection")
	}
	if height, _ := idb.GetSyncHeight(); height != 1 {
		t.Fatal("invalid projection advanced block index")
	}
}

func TestHolderBootstrapExpiredCheckpointAndStaleSource(t *testing.T) {
	s, idb := newTestSyncer(t)
	calls := 0
	mode := "gone"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls > 1 && mode == "gone" {
			w.WriteHeader(http.StatusGone)
			return
		}
		if mode == "switch" {
			s.SetNode("http://replacement")
		}
		page := syncHolderPage("balance")
		page.Items = []indexdb.HolderStateItem{syncHolderItem(t, 0)}
		page.HasMore = true
		page.NextCursor = "next"
		_ = json.NewEncoder(w).Encode(page)
	}))
	defer upstream.Close()
	s.SetNode(upstream.URL)
	s.SetHolderHTTPClient(upstream.Client())
	s.EnableTokenHolders()
	if _, err := s.prepareTokenHolders(context.Background(), s.sourceVersion, upstream.URL); !errors.Is(err, errHolderCheckpointExpired) {
		t.Fatalf("expiry=%v", err)
	}
	if meta, _ := idb.GetHolderBootstrapState(); meta != nil {
		t.Fatal("expired staging retained")
	}
	mode = "switch"
	if _, err := s.prepareTokenHolders(context.Background(), s.sourceVersion, upstream.URL); !errors.Is(err, errSyncSourceChanged) {
		t.Fatalf("source change=%v", err)
	}
	if meta, _ := idb.GetHolderBootstrapState(); meta != nil {
		t.Fatal("late source page became visible")
	}
}

func TestHolderBootstrapHTTPBoundsAndCancellation(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat(" ", holderResponseBytes+1)))
	}))
	defer upstream.Close()
	if _, err := fetchHolderStatePage(context.Background(), upstream.Client(), upstream.URL, 0, "balance", ""); err == nil {
		t.Fatal("oversized response accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fetchHolderStatePage(ctx, upstream.Client(), upstream.URL, 0, "balance", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel=%v", err)
	}
	s, _ := newTestSyncer(t)
	s.EnableTokenHolders()
	if ready, err := s.prepareTokenHolders(context.Background(), 0, "http://node"); err == nil || ready {
		t.Fatal("unguarded client fallback accepted")
	}
}

func TestHolderSyncOnceAnchorsBaselineThenAppliesNextBlock(t *testing.T) {
	s, idb := newTestSyncer(t)
	one := committedTestBlock(1, "genesis")
	two := committedTestBlock(2, one.BlockHash)
	three := committedTestBlock(3, two.BlockHash)
	blocks := map[uint64]*pb.Block{1: one, 2: two, 3: three}
	indexSyncTestBlock(t, idb, one)
	owner := "0x0000000000000000000000000000000000000001"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token/holders/state":
			var req struct {
				Family string `json:"family"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			page := syncHolderPage(req.Family)
			page.Height = 2
			page.BlockID = two.BlockHash
			if req.Family == "balance" {
				page.Items = []indexdb.HolderStateItem{syncHolderItem(t, 0)}
			}
			_ = json.NewEncoder(w).Encode(page)
		case "/getblock":
			raw, _ := io.ReadAll(r.Body)
			var req pb.GetBlockRequest
			if err := proto.Unmarshal(raw, &req); err != nil {
				t.Error(err)
			}
			block := blocks[req.Height]
			model, err := emptyReadModelForBlock(block)
			if err != nil {
				t.Error(err)
				return
			}
			if req.Height == 3 {
				balance, _ := proto.Marshal(&pb.TokenBalanceRecord{Address: owner, Token: "FB", Balance: &pb.TokenBalance{Balance: "150"}})
				for i, item := range []struct {
					key   string
					value []byte
				}{{keys.KeyHolderProjectionVersion(), []byte("1")}, {keys.KeyBalance(owner, "FB"), balance}, {keys.KeyAssetClaimTotal(owner, "FB"), []byte("30")}} {
					model.Mutations = append(model.Mutations, &pb.ReadModelMutation{Ordinal: uint32(i), Key: item.key, Value: item.value, Op: pb.ReadModelMutationOp_READ_MODEL_MUTATION_PUT, Retention: pb.ReadModelRetention_READ_MODEL_RETENTION_CURRENT})
				}
				if err := pb.SealBlockReadModel(model); err != nil {
					t.Error(err)
					return
				}
			}
			response, err := proto.Marshal(&pb.GetBlockResponse{Block: block, ReadModel: model})
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = w.Write(response)
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	s.SetNode(upstream.URL)
	s.httpClient = upstream.Client()
	s.SetHolderHTTPClient(upstream.Client())
	s.EnableTokenHolders()
	s.getLatestHeightOverride = fixedLatestHeight(3)
	s.diskUsage = func(path string) (diskspace.Snapshot, error) {
		return diskspace.Snapshot{Path: path, TotalBytes: 100 * testGiB, FreeBytes: 50 * testGiB, FreePercent: 50}, nil
	}
	s.syncOnce(context.Background(), 0)
	assertSyncHeight(t, idb, 3)
	page, err := idb.GetTokenHoldersPage(context.Background(), "FB", "", 50)
	if err != nil || page.BaselineHeight != 2 || page.IndexedHeight != 3 || len(page.Items) != 1 || page.Items[0].Balance != "150" || page.Items[0].ClaimTotal != "30" || page.Items[0].Total != "180" {
		t.Fatalf("syncOnce holder page=%+v err=%v status=%s", page, err, s.status)
	}
}

func TestHolderStartupSourceChangeInvalidatesBeforeUnreachableNode(t *testing.T) {
	_, idb := newTestSyncer(t)
	page := syncHolderPage("balance")
	page.Items = []indexdb.HolderStateItem{syncHolderItem(t, 0)}
	if err := idb.BeginHolderBaseline("http://old-node", &page); err != nil {
		t.Fatal(err)
	}
	if err := idb.ImportHolderBaselinePage("http://old-node", "", &page); err != nil {
		t.Fatal(err)
	}
	page = syncHolderPage("claim_total")
	if err := idb.ImportHolderBaselinePage("http://old-node", "", &page); err != nil {
		t.Fatal(err)
	}
	indexSyncTestBlock(t, idb, syncTestBlockWithParent(1, "block-1", "genesis"))
	if _, err := idb.GetTokenHoldersPage(context.Background(), "FB", "", 50); err != nil {
		t.Fatal(err)
	}
	s := New(idb, "http://unreachable-new-node", time.Second, testObserverChainID)
	s.EnableTokenHolders()
	                                                                      
	if _, err := idb.GetTokenHoldersPage(context.Background(), "FB", "", 50); !errors.Is(err, indexdb.ErrHoldersNotReady) {
		t.Fatalf("old source exposed at startup: %v", err)
	}
	s.getLatestHeightOverride = func(context.Context, string) (uint64, error) { return 0, errors.New("node unreachable") }
	s.syncOnce(context.Background(), 0)
	if _, err := idb.GetTokenHoldersPage(context.Background(), "FB", "", 50); !errors.Is(err, indexdb.ErrHoldersNotReady) {
		t.Fatalf("old source exposed after failed fetch: %v", err)
	}
}
