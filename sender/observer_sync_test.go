package sender

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"dex/config"
	"dex/pb"
	"dex/types"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func writeObserverTestPins(t *testing.T, pins map[string]string) string {
	t.Helper()
	raw, err := json.Marshal(pins)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "sync-pins.json")
	require.NoError(t, os.WriteFile(path, raw, 0600))
	return path
}

func observerTestPin(server *httptest.Server) string {
	digest := sha256.Sum256(server.Certificate().Raw)
	return hex.EncodeToString(digest[:])
}

func observerTestSender(t *testing.T, server *httptest.Server, pin string) *SenderManager {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.ExplorerObserver = true
	sm := &SenderManager{cfg: cfg, httpClient: server.Client(), address: "observer"}
	endpoint := server.Listener.Addr().String()
	require.NoError(t, sm.ConfigureObserverSyncPeers(writeObserverTestPins(t, map[string]string{endpoint: pin})))
	t.Cleanup(func() { sm.observerSyncPeers[endpoint].CloseIdleConnections() })
	return sm
}

func TestObserverPinnedSyncThroughNormalEntryPoints(t *testing.T) {
	token := strings.Repeat("a", 32)
	t.Setenv(config.ExplorerServiceTokenEnv, token)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/cert/") {
			if r.Header.Get(config.ExplorerServiceTokenHeader) != "" {
				t.Error("certificate query received an observer credential")
			}
			if r.URL.Path == "/cert/chain" {
				http.Error(w, "test certificate fallback", http.StatusNotFound)
				return
			}
			w.Write([]byte("certificate"))
			return
		}
		if r.Method != http.MethodPost || r.TLS.Version != tls.VersionTLS13 || r.ProtoMajor != 1 ||
			r.Header.Get(config.ExplorerServiceHeader) != "explorer" || r.Header.Get(config.ExplorerServiceTokenHeader) != token {
			http.Error(w, "observer authentication missing", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/getsyncblocks":
			json.NewEncoder(w).Encode(types.SyncBlocksResponse{Blocks: []types.SyncBlockBundle{{Height: 1, BlockID: "block-1", BlockBytes: []byte{1}}}})
		case "/statedb/snapshot/shards":
			json.NewEncoder(w).Encode(types.StateSnapshotShardsResponse{SnapshotHeight: 1})
		case "/statedb/checkpoint/files":
			json.NewEncoder(w).Encode(types.StateCheckpointFilesResponse{SnapshotHeight: 1, ChunkSize: 1, TotalBytes: 1,
				Files: []types.StateCheckpointFile{{Name: "test.sst", Size: 1, Chunks: 1}}})
		case "/statedb/checkpoint/chunk":
			w.Write([]byte("x"))
		case "/getblock":
			raw, err := proto.Marshal(&pb.GetBlockResponse{Block: &pb.Block{BlockHash: "anchor", Header: &pb.BlockHeader{Height: 1}}})
			if err != nil {
				t.Error(err)
			}
			w.Write(raw)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	sm := observerTestSender(t, server, observerTestPin(server))
	sm.SendQueue = newControlWorkerTestQueue(t, 1, 1, 16)
	endpoint := server.Listener.Addr().String()
	require.True(t, sm.HasObserverSyncPeers())
	require.True(t, sm.IsObserverSyncPeer(endpoint))
	require.False(t, sm.IsObserverSyncPeer("127.0.0.1:1"))
	var nilSM *SenderManager
	require.False(t, nilSM.HasObserverSyncPeers())
	require.False(t, nilSM.IsObserverSyncPeer(endpoint))
	done := make(chan uint64, 1)
	require.NoError(t, sm.SendSyncBlocksRequest(endpoint, 1, 1, func(resp *types.SyncBlocksResponse) { done <- resp.Blocks[0].Height }, nil))
	require.Equal(t, uint64(1), awaitControlTest(t, done))
	shards, err := sm.FetchStateSnapshotShards(endpoint, 1)
	require.NoError(t, err)
	require.Equal(t, uint64(1), shards.SnapshotHeight)
	dir, cleanup, err := sm.FetchStateCheckpointFiles(endpoint, 1)
	require.NoError(t, err)
	defer cleanup()
	got, err := os.ReadFile(filepath.Join(dir, "test.sst"))
	require.NoError(t, err)
	require.Equal(t, "x", string(got))
	block, err := sm.FetchFinalizedBlock(endpoint, 1)
	require.NoError(t, err)
	require.Equal(t, "anchor", block.BlockHash)
	cert, err := sm.FetchCertChain(endpoint, 1, 1, 1)
	require.NoError(t, err)
	require.Equal(t, [][]byte{[]byte("certificate")}, cert)
}

func TestObserverPinnedSyncCredentialBoundaries(t *testing.T) {
	token := strings.Repeat("b", 32)
	t.Setenv(config.ExplorerServiceTokenEnv, token)
	var contacted, receivedSecret atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contacted.Add(1)
		if r.Header.Get(config.ExplorerServiceTokenHeader) != "" {
			receivedSecret.Add(1)
		}
		json.NewEncoder(w).Encode(types.StateSnapshotShardsResponse{SnapshotHeight: 1})
	}))
	defer other.Close()
	var redirects atomic.Int32
	redirect := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirects.Add(1)
		if r.Header.Get(config.ExplorerServiceTokenHeader) != token {
			t.Error("missing pinned credential")
		}
		http.Redirect(w, r, other.URL+"/statedb/snapshot/shards", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	endpoint := redirect.Listener.Addr().String()
	bad := observerTestSender(t, redirect, strings.Repeat("0", 64))
	_, err := bad.FetchStateSnapshotShards(endpoint, 1)
	require.ErrorContains(t, err, "certificate mismatch")
	require.Zero(t, redirects.Load(), "failed pin must prevent the HTTP request")
	sm := observerTestSender(t, redirect, observerTestPin(redirect))
	_, err = sm.FetchStateSnapshotShards(endpoint, 1)
	require.Error(t, err)
	require.Equal(t, int32(1), redirects.Load())
	require.Zero(t, contacted.Load())
	_, err = sm.FetchStateSnapshotShards(other.Listener.Addr().String(), 1)
	require.NoError(t, err)
	require.Equal(t, int32(1), contacted.Load())
	require.Zero(t, receivedSecret.Load(), "an unlisted endpoint must remain uncredentialed even if its certificate matches")
	for _, tc := range []struct{ method, target string }{
		{"POST", other.URL + "/getsyncblocks"}, {"POST", redirect.URL + "/service/syncblocks"}, {"POST", redirect.URL + "/pause"},
		{"GET", redirect.URL + "/getblock"}, {"POST", redirect.URL + "/getblock?next=/pause"}, {"POST", redirect.URL + "/%67etblock"},
	} {
		req, err := http.NewRequest(tc.method, tc.target, nil)
		require.NoError(t, err)
		_, err = sm.observerSyncPeers[endpoint].Do(req)
		require.ErrorContains(t, err, "outside permitted")
	}
	t.Setenv(config.ExplorerServiceTokenEnv, "")
	_, err = sm.FetchStateSnapshotShards(endpoint, 1)
	require.Error(t, err)
	require.Equal(t, int32(1), redirects.Load(), "missing credential must not initiate HTTP")
	path := writeObserverTestPins(t, map[string]string{endpoint: observerTestPin(redirect)})
	require.Error(t, sm.ConfigureObserverSyncPeers(path))
	t.Setenv(config.ExplorerServiceTokenEnv, token)
	ordinary := &SenderManager{cfg: config.DefaultConfig(), httpClient: other.Client()}
	require.NoError(t, ordinary.ConfigureObserverSyncPeers(""))
	require.Error(t, ordinary.ConfigureObserverSyncPeers(path))
	_, err = ordinary.FetchStateSnapshotShards(other.Listener.Addr().String(), 1)
	require.NoError(t, err)
	require.Zero(t, receivedSecret.Load())
}
