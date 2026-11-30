package handlers

import (
	"bytes"
	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/stats"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGetBlockMissingObserverSidecarIsUnavailableHistory(t *testing.T) {
	manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("missing-observer-sidecar", 0))
	require.NoError(t, err)
	defer manager.Close()
	manager.InitWriteQueue(32, time.Hour)
	require.NoError(t, manager.SaveBlock(&pb.Block{BlockHash: "sidecar-missing", Header: &pb.BlockHeader{Height: 1}}))
	require.NoError(t, manager.ForceFlush())
	cfg := config.DefaultConfig()
	cfg.Network.AdvertiseHost = "127.0.0.1"
	handler := &HandlerManager{Stats: stats.NewStats(), cfg: cfg, dbManager: manager}
	request := func(include bool) *httptest.ResponseRecorder {
		body, err := proto.Marshal(&pb.GetBlockRequest{Height: 1, IncludeReadModel: include})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/getblock", bytes.NewReader(body))
		req.RemoteAddr = "127.0.0.1:12345"
		response := httptest.NewRecorder()
		handler.HandleGetBlock(response, req)
		return response
	}
	require.Equal(t, http.StatusOK, request(false).Code)
	require.Equal(t, http.StatusNotFound, request(true).Code)
	manager.EnqueueSet(keys.KeyVMCommitHeight(1), "sidecar-missing")
	require.NoError(t, manager.ForceFlush())
	missingModel := request(true)
	require.Equal(t, http.StatusNotFound, missingModel.Code)
	require.Contains(t, missingModel.Body.String(), "read model")
	model := &pb.BlockReadModel{SchemaVersion: pb.BlockReadModelSchemaVersion, Height: 1, BlockId: "sidecar-missing"}
	require.NoError(t, pb.SealBlockReadModel(model))
	raw, err := proto.Marshal(model)
	require.NoError(t, err)
	manager.EnqueueSet(keys.KeyBlockReadModel("sidecar-missing"), string(raw))
	require.NoError(t, manager.ForceFlush())
	noChits := request(true)
	require.Equal(t, http.StatusOK, noChits.Code)
	require.Empty(t, noChits.Header().Get(HeaderBlockObservedAt))

	manager.EnqueueSet("finalization_chits_1", `{"height":1,"finalized_at":1732350000123}`)
	require.NoError(t, manager.ForceFlush())
	withChits := request(true)
	require.Equal(t, http.StatusOK, withChits.Code)
	require.Equal(t, "1732350000123", withChits.Header().Get(HeaderBlockObservedAt))
	require.Empty(t, request(false).Header().Get(HeaderBlockObservedAt))
}
