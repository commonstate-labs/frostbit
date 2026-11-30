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
	"sync/atomic"
	"testing"
	"time"

	"dex/assetid"
	"dex/cmd/explorer/indexdb"
	"dex/keys"
	"dex/pb"

	"google.golang.org/protobuf/proto"
)

func depthSyncBlock(height uint64) *pb.Block {
	return syncTestBlockWithParent(height, fmt.Sprintf("hash-%d", height), fmt.Sprintf("hash-%d", height-1))
}
func partialDepthIndex(t *testing.T, tip uint64) (*Syncer, *indexdb.IndexDB) {
	t.Helper()
	s, idb := newTestSyncer(t)
	if err := idb.SetPartialHistoryBase(10, "checkpoint source"); err != nil {
		t.Fatal(err)
	}
	for h := uint64(10); h <= tip; h++ {
		indexSyncTestBlock(t, idb, depthSyncBlock(h))
	}
	return s, idb
}
func spotCheckpointItem(i int) indexdb.HolderStateItem {
	id := fmt.Sprintf("0x%064x", i+1)
	side := pb.OrderSide_BUY
	price := "99000000"
	if i%2 != 0 {
		side = pb.OrderSide_SELL
		price = "101000000"
	}
	state := &pb.OrderState{OrderId: id, Owner: fmt.Sprintf("0x%040x", i+1), BaseToken: assetid.BTC, QuoteToken: assetid.FB,
		Price: price, Amount: "100000000", Side: side, CreateHeight: 1, Status: pb.OrderStateStatus_ORDER_OPEN}
	data, _ := proto.Marshal(state)
	return indexdb.HolderStateItem{Key: keys.KeyOrderState(id), ValueBase64: base64.StdEncoding.EncodeToString(data)}
}
func TestMarketDepthRecoveryResumesPagedCheckpointAndReplaysOnlyTail(t *testing.T) {
	t.Run("spot", func(t *testing.T) { checkMarketDepthRecovery(t, spotDepthCheckpointFamily, spotCheckpointItem) })
	t.Run("future", func(t *testing.T) {
		checkMarketDepthRecovery(t, futureDepthCheckpointFamily, func(i int) indexdb.HolderStateItem {
			id := fmt.Sprintf("0x%064x", i+1)
			order := &pb.FutureOrderState{OrderId: id, Owner: fmt.Sprintf("0x%040x", i+1), Pair: assetid.BTC + "_" + assetid.FB, Side: int32(1 + i%2), Price: "100000000", Amount: "100000000", CreateHeight: 1, Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN}
			raw, err := proto.Marshal(order)
			if err != nil {
				t.Fatal(err)
			}
			return indexdb.HolderStateItem{Key: keys.KeyFutureOrderState(id), ValueBase64: base64.StdEncoding.EncodeToString(raw)}
		})
	})
}

func checkMarketDepthRecovery(t *testing.T, family string, item func(int) indexdb.HolderStateItem) {
	t.Helper()
	s, idb := partialDepthIndex(t, 12)
	depth := idb.SpotDepth()
	if family == futureDepthCheckpointFamily {
		depth = idb.FutureDepth()
	}
	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/token/holders/state", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var q struct {
			Height         uint64 `json:"checkpoint_height"`
			Cursor, Family string
			Limit          int
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		i, _ := strconv.Atoi(q.Cursor)
		if (i == 0 && q.Height != 0) || (i > 0 && q.Height != 10) || q.Limit != holderImportPageSize || q.Family != family {
			t.Errorf("bad request %+v", q)
			return
		}
		page := indexdb.HolderStatePage{ProjectionVersion: 1, Height: 10, BlockID: "hash-10", StateRoot: "0x" + strings.Repeat("00", 32), Family: q.Family, Items: []indexdb.HolderStateItem{item(i)}, HasMore: i < 6}
		if page.HasMore {
			page.NextCursor = strconv.Itoa(i + 1)
		}
		_ = json.NewEncoder(w).Encode(page)
	})
	up := httptest.NewServer(mux)
	defer up.Close()
	s.SetNode(up.URL)
	s.SetHolderHTTPClient(up.Client())
	var loaded []uint64
	load := func(_ context.Context, h uint64) (*finalizedBlock, error) {
		loaded = append(loaded, h)
		b := depthSyncBlock(h)
		model, err := emptyReadModelForBlock(b)
		return &finalizedBlock{Block: b, ReadModel: model}, err
	}
	advanced, err := s.recoverDepth(context.Background(), depth, family, s.sourceVersion, up.URL, load)
	if err != nil || !advanced || calls.Load() != holderPagesPerRound || len(loaded) != 0 {
		t.Fatalf("first round progress=%v pages=%d loads=%v error=%v", advanced, calls.Load(), loaded, err)
	}
	                                                                       
	s2 := New(idb, up.URL, time.Hour, testObserverChainID)
	s2.SetHolderHTTPClient(up.Client())
	if _, err := s2.recoverDepth(context.Background(), depth, family, s2.sourceVersion, up.URL, load); err != nil {
		t.Fatal(err)
	}
	st, err := depth.Bootstrap()
	if err != nil || st == nil || st.Phase != "ready" || calls.Load() != 7 || fmt.Sprint(loaded) != "[11 12]" {
		t.Fatalf("state=%+v pages=%d loaded=%v err=%v", st, calls.Load(), loaded, err)
	}
	n := calls.Load()
	if _, err = s2.recoverDepth(context.Background(), depth, family, s2.sourceVersion, up.URL, load); err != nil || calls.Load() != n || len(loaded) != 2 {
		t.Fatalf("ready projection did extra work: calls=%d load=%v error=%v", calls.Load(), loaded, err)
	}
}
func TestSpotDepthRecoveryIsolatedFromSlowOrUnsupportedSource(t *testing.T) {
	s, idb := partialDepthIndex(t, 10)
	waiting := make(chan struct{})
	release := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(waiting)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer up.Close()
	defer close(release)
	s.SetNode(up.URL)
	s.SetHolderHTTPClient(up.Client())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.recoverDepth(ctx, idb.SpotDepth(), spotDepthCheckpointFamily, s.sourceVersion, up.URL, nil)
		done <- err
	}()
	select {
	case <-waiting:
	case <-time.After(time.Second):
		t.Fatal("checkpoint read never started")
	}
	block := depthSyncBlock(11)
	model, _ := emptyReadModelForBlock(block)
	if err := s.commitBlockForSource(s.sourceVersion, block, model, 0); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled error=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("checkpoint read ignored cancellation")
	}
	unsupported := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "unsupported family", 400) }))
	defer unsupported.Close()
	s.SetNode(unsupported.URL)
	s.SetHolderHTTPClient(unsupported.Client())
	if _, err := s.recoverDepth(context.Background(), idb.SpotDepth(), spotDepthCheckpointFamily, s.sourceVersion, unsupported.URL, nil); err == nil {
		t.Fatal("unsupported checkpoint represented as empty")
	}
	assertSyncHeight(t, idb, 11)
	st, err := idb.SpotDepthBootstrap()
	if err != nil || st == nil || st.Phase != "partial" {
		t.Fatalf("error published incomplete checkpoint: %+v %v", st, err)
	}
}

func TestSpotDepthRecoveryDiscardsExpiredOrChangedCheckpoint(t *testing.T) {
	for _, reason := range []string{"expired", "wrong root", "changed source"} {
		t.Run(reason, func(t *testing.T) {
			s, idb := partialDepthIndex(t, 10)
			calls := 0
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var q struct{ Cursor string }
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
					t.Error(err)
					return
				}
				if calls == 2 && reason == "expired" {
					http.Error(w, "gone", http.StatusGone)
					return
				}
				if calls == 2 && reason == "changed source" {
					s.SetNode("https://another.example")
				}
				p := indexdb.HolderStatePage{ProjectionVersion: 1, Family: spotDepthCheckpointFamily, Height: 10, BlockID: "hash-10", StateRoot: "0x" + strings.Repeat("22", 32), Items: []indexdb.HolderStateItem{spotCheckpointItem(calls)}, HasMore: calls == 1}
				if p.HasMore {
					p.NextCursor = "page-2"
				}
				if calls == 2 && reason == "wrong root" {
					p.StateRoot = "0x" + strings.Repeat("11", 32)
				}
				if calls == 3 && q.Cursor != "" {
					t.Errorf("new import started at stale cursor %q", q.Cursor)
				}
				_ = json.NewEncoder(w).Encode(p)
			}))
			defer up.Close()
			s.SetNode(up.URL)
			s.SetHolderHTTPClient(up.Client())
			_, err := s.recoverDepth(context.Background(), idb.SpotDepth(), spotDepthCheckpointFamily, s.sourceVersion, up.URL, nil)
			if reason == "changed source" {
				if !errors.Is(err, errSyncSourceChanged) {
					t.Fatalf("stale page committed: %v", err)
				}
				                                                                 
				if _, e := s.recoverDepth(context.Background(), idb.SpotDepth(), spotDepthCheckpointFamily, s.sourceVersion, s.GetNode(), nil); e != nil {
					t.Fatal(e)
				}
				s.SetNode(up.URL)
			}
			state, e := idb.SpotDepthBootstrap()
			if e != nil || state == nil || state.Phase != "partial" {
				t.Fatalf("invalid generation leaked: %+v %v first=%v", state, e, err)
			}
			if _, e = s.recoverDepth(context.Background(), idb.SpotDepth(), spotDepthCheckpointFamily, s.sourceVersion, up.URL, nil); e != nil {
				t.Fatal(e)
			}
			state, e = idb.SpotDepthBootstrap()
			if e != nil || state == nil || state.Phase != "ready" || calls != 3 {
				t.Fatalf("fresh checkpoint not promoted: %+v calls=%d err=%v", state, calls, e)
			}
		})
	}
}
