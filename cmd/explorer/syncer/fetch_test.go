package syncer

import (
	"context"
	"crypto/sha256"
	"dex/config"
	"dex/pb"
	"dex/types"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"google.golang.org/protobuf/proto"
)

const testObserverChainID = 51025

func committedTestBlock(height uint64, parent string) *pb.Block {
	empty := sha256.Sum256(nil)
	header := types.BlockHeader{Height: height, ParentID: parent, Miner: "observer-test", Proposer: "observer-test", TxHash: hex.EncodeToString(empty[:])}
	return &pb.Block{Header: &pb.BlockHeader{Height: height, PrevBlockHash: parent, Miner: header.Miner, TxsHash: header.TxHash}, BlockHash: header.ComputeIDForChain(testObserverChainID)}
}

func TestNativeObserverRejectsGapAndCorruptionThenResumes(t *testing.T) {
	s, idb := newTestSyncer(t)
	one := committedTestBlock(1, "genesis")
	two := committedTestBlock(2, one.BlockHash)
	var mode atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req pb.GetBlockRequest
		body, err := io.ReadAll(r.Body)
		if err != nil || r.URL.Path != "/getblock" || proto.Unmarshal(body, &req) != nil || !req.IncludeReadModel || req.Height < 1 || req.Height > 2 {
			t.Errorf("invalid getblock request: path=%s height=%d err=%v", r.URL.Path, req.Height, err)
			http.Error(w, "invalid", http.StatusBadRequest)
			return
		}
		block := one
		if req.Height == 2 {
			block = two
			switch mode.Load() {
			case 0:
				http.Error(w, "Finalized Explorer read model unavailable on this node", http.StatusNotFound)
				return
			case 1:
				block = proto.Clone(two).(*pb.Block)
				block.Header.Timestamp++                                                                         
			}
		}
		sidecar, err := emptyReadModelForBlock(block)
		if err != nil {
			t.Error(err)
			return
		}
		raw, err := proto.Marshal(&pb.GetBlockResponse{Block: block, ReadModel: sidecar})
		if err != nil {
			t.Error(err)
			return
		}
		if req.Height == 2 {
			w.Header().Set("X-DEX-Block-Observed-At", "1732350009999")
		}
		_, _ = w.Write(raw)
	}))
	defer upstream.Close()
	s.SetNode(upstream.URL)
	s.httpClient = upstream.Client()
	s.getLatestHeightOverride = fixedLatestHeight(2)
	s.SetIndexDiskPressureFreeBytes(0)
	for _, result := range []struct {
		mode        int32
		height, gap uint64
		state       string
	}{
		{0, 1, 2, "blocked"}, {1, 1, 2, "blocked"}, {2, 2, 0, "ready"},
	} {
		mode.Store(result.mode)
		s.syncOnce(context.Background(), 0)
		assertSyncHeight(t, idb, result.height)
		status := s.GetHistoryStatus()
		if status.State != result.state || status.GapHeight != result.gap || status.IndexedHeight != result.height || status.ChainHeight != 2 {
			t.Fatalf("mode=%d progress=%+v", result.mode, status)
		}
	}
	if fb, err := s.fetchFinalizedBlock(context.Background(), upstream.URL, 2); err != nil || fb.ObservedAtMs != 1732350009999 {
		t.Fatalf("expected ObservedAtMs=1732350009999, got fb=%+v err=%v", fb, err)
	}
	if fb, err := s.fetchFinalizedBlock(context.Background(), upstream.URL, 1); err != nil || fb.ObservedAtMs != 0 {
		t.Fatalf("expected missing header ObservedAtMs=0, got fb=%+v err=%v", fb, err)
	}
	s.chainID++
	if _, err := s.fetchFinalizedBlock(context.Background(), upstream.URL, 2); err == nil {
		t.Fatal("accepted block from a different chain ID")
	}
}

func TestSetExplorerServiceHeadersIncludesConfiguredToken(t *testing.T) {
	t.Setenv(config.ExplorerServiceTokenEnv, "syncer-service-secret")
	header := make(http.Header)
	setExplorerServiceHeaders(header)
	if got := header.Get(config.ExplorerServiceHeader); got != "explorer" {
		t.Fatalf("service header=%q, want explorer", got)
	}
	if got := header.Get(config.ExplorerServiceTokenHeader); got != "syncer-service-secret" {
		t.Fatalf("service token=%q, want configured token", got)
	}
}

func TestLegacyNotFoundDistinguishesMissingBodyFromReadModel(t *testing.T) {
	for _, sidecar := range []bool{false, true} {
		s, _ := newTestSyncer(t)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			if sidecar {
				_, _ = w.Write([]byte("Finalized Explorer read model unavailable on this node"))
				return
			}
			raw, _ := proto.Marshal(&pb.GetBlockResponse{Error: "Block not found at height 599"})
			_, _ = w.Write(raw)
		}))
		if closer, ok := s.httpClient.Transport.(interface{ Close() error }); ok {
			_ = closer.Close()
		}
		s.httpClient = server.Client()
		_, err := s.fetchFinalizedBlock(context.Background(), server.URL, 599)
		server.Close()
		if err == nil || errors.Is(err, errBlockNotFound) == sidecar {
			t.Fatalf("sidecar=%t error=%v", sidecar, err)
		}
	}
}
