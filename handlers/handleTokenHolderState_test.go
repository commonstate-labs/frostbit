package handlers

import (
	"bytes"
	"context"
	"dex/assetid"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"dex/keys"
	statedb "dex/stateDB"
)

func holderStateHTTP(hm *HandlerManager, request holderStateRequest, remote string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(request)
	r := httptest.NewRequest(http.MethodPost, "/token/holders/state", bytes.NewReader(body))
	r.RemoteAddr = remote
	w := httptest.NewRecorder()
	hm.HandleTokenHolderState(w, r)
	return w
}

func TestHandleTokenHolderStateBootstrapIdentityAndFixedHeight(t *testing.T) {
	hm, manager, _ := newSnapshotHandlerWithoutCheckpoint(t, 7)
	updates := []interface{}{
		snapshotHandlerTestWrite{keys.KeyBalance("owner-one", assetid.FB), []byte("first")},
		snapshotHandlerTestWrite{keys.KeyBalance("owner-two", assetid.FB), []byte("second")},
		snapshotHandlerTestWrite{keys.KeyAssetClaimTotal("claim-only", assetid.FB), []byte("11")},
	}
	if _, err := manager.SyncFinalizedStateUpdatesForBlock(8, "block-8", updates, false); err != nil {
		t.Fatal(err)
	}
	w := holderStateHTTP(hm, holderStateRequest{Family: "balance", Limit: 1}, "127.0.0.1:12345")
	if w.Code != http.StatusOK {
		t.Fatalf("bootstrap: %d %s", w.Code, w.Body.String())
	}
	var first statedb.HolderCheckpointPage
	if err := json.Unmarshal(w.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if first.Height != 8 || first.BlockID != "block-8" || len(first.StateRoot) != 66 || !first.HasMore || first.NextCursor == "" || first.ProjectionVersion != 1 {
		t.Fatalf("invalid bootstrap envelope: %+v", first)
	}
	if _, err := manager.SyncFinalizedStateUpdatesForBlock(9, "block-9", []interface{}{snapshotHandlerTestWrite{keys.KeyAssetClaimTotal("claim-only", assetid.FB), []byte("99")}}, false); err != nil {
		t.Fatal(err)
	}
	w = holderStateHTTP(hm, holderStateRequest{CheckpointHeight: 8, Family: "balance", Cursor: first.NextCursor, Limit: 1}, "127.0.0.1:12345")
	var second statedb.HolderCheckpointPage
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &second) != nil {
		t.Fatalf("page: %d %s", w.Code, w.Body.String())
	}
	if second.HasMore || len(second.Items) != 1 || second.Items[0].Key == first.Items[0].Key || second.BlockID != first.BlockID || second.StateRoot != first.StateRoot {
		t.Fatalf("bad continuation: %+v", second)
	}
	w = holderStateHTTP(hm, holderStateRequest{CheckpointHeight: 8, Family: "claim_total"}, "127.0.0.1:12345")
	var claims statedb.HolderCheckpointPage
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &claims) != nil {
		t.Fatalf("claim page: %d %s", w.Code, w.Body.String())
	}
	if len(claims.Items) != 1 || claims.Items[0].ValueBase64 != base64.StdEncoding.EncodeToString([]byte("11")) || claims.StateRoot != first.StateRoot {
		t.Fatalf("claims used live state: %+v", claims)
	}
}

func TestHandleTokenHolderStateRejectsUnboundedAndUnauthorizedQueries(t *testing.T) {
	hm, _, root := newSnapshotHandlerWithoutCheckpoint(t, 7)
	for _, req := range []holderStateRequest{
		{Family: "account"}, {Family: "balance", Limit: -1}, {Family: "balance", Limit: 1001},
		{Family: "claim_total"}, {Family: "balance", Cursor: "fake"},
	} {
		w := holderStateHTTP(hm, req, "127.0.0.1:12345")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("invalid query %+v: %d %s", req, w.Code, w.Body.String())
		}
		assertCheckpointWasNotCreated(t, root, 7)
	}
	w := holderStateHTTP(hm, holderStateRequest{Family: "balance"}, "203.0.113.5:12345")
	if w.Code != http.StatusForbidden {
		t.Fatalf("unauthorized status %d", w.Code)
	}
	assertCheckpointWasNotCreated(t, root, 7)
	w = holderStateHTTP(hm, holderStateRequest{CheckpointHeight: 7, Family: "balance"}, "127.0.0.1:12345")
	if w.Code != http.StatusGone {
		t.Fatalf("missing checkpoint status %d", w.Code)
	}
	assertCheckpointWasNotCreated(t, root, 7)
	w = httptest.NewRecorder()
	hm.HandleTokenHolderState(w, httptest.NewRequest(http.MethodGet, "/token/holders/state", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status %d", w.Code)
	}
}

func TestHandleTokenHolderStateCanceledBootstrapDoesNotCreateCheckpoint(t *testing.T) {
	hm, _, root := newSnapshotHandlerWithoutCheckpoint(t, 7)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequest(http.MethodPost, "/token/holders/state", bytes.NewBufferString(`{"family":"balance"}`)).WithContext(ctx)
	r.RemoteAddr = "127.0.0.1:12345"
	w := httptest.NewRecorder()
	hm.HandleTokenHolderState(w, r)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("cancel status %d", w.Code)
	}
	assertCheckpointWasNotCreated(t, root, 7)
}

func TestMarketOrderBootstrapPinsCheckpointAcrossFinalizations(t *testing.T) {
	t.Run("spot", func(t *testing.T) { checkPinnedOrderCheckpoint(t, "spot_open_order", keys.KeyOrderState) })
	t.Run("future", func(t *testing.T) { checkPinnedOrderCheckpoint(t, "future_open_order", keys.KeyFutureOrderState) })
}

func checkPinnedOrderCheckpoint(t *testing.T, family string, orderKey func(string) string) {
	t.Helper()
	hm, manager, _ := newSnapshotHandlerWithoutCheckpoint(t, 7)
	if _, err := manager.SyncFinalizedStateUpdatesForBlock(8, "block-8", []interface{}{
		snapshotHandlerTestWrite{orderKey("first"), []byte("old-1")},
		snapshotHandlerTestWrite{orderKey("second"), []byte("old-2")},
		snapshotHandlerTestWrite{keys.KeyBalance("ignored", assetid.FB), []byte("other")},
	}, false); err != nil {
		t.Fatal(err)
	}
	w := holderStateHTTP(hm, holderStateRequest{Family: family, Limit: 1}, "127.0.0.1:12345")
	var first, second statedb.HolderCheckpointPage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &first) != nil || first.Height != 8 || !first.HasMore || len(first.Items) != 1 {
		t.Fatalf("first page %d %s", w.Code, w.Body.String())
	}
	if _, err := manager.SyncFinalizedStateUpdatesForBlock(9, "block-9", []interface{}{
		snapshotHandlerTestWrite{orderKey("second"), []byte("new")},
	}, false); err != nil {
		t.Fatal(err)
	}
	w = holderStateHTTP(hm, holderStateRequest{CheckpointHeight: 8, Family: family, Limit: 1, Cursor: first.NextCursor}, "127.0.0.1:12345")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &second) != nil || second.HasMore || second.BlockID != first.BlockID || second.StateRoot != first.StateRoot || len(second.Items) != 1 {
		t.Fatalf("second page %d %s", w.Code, w.Body.String())
	}
	got := map[string]string{first.Items[0].Key: first.Items[0].ValueBase64, second.Items[0].Key: second.Items[0].ValueBase64}
	if got[orderKey("first")] != base64.StdEncoding.EncodeToString([]byte("old-1")) || got[orderKey("second")] != base64.StdEncoding.EncodeToString([]byte("old-2")) {
		t.Fatalf("wrong checkpoint rows: %+v", got)
	}
	if w := holderStateHTTP(hm, holderStateRequest{Family: family}, "203.0.113.5:12345"); w.Code != http.StatusForbidden {
		t.Fatalf("public checkpoint request status %d", w.Code)
	}
	if w := holderStateHTTP(hm, holderStateRequest{Family: "balance", CheckpointHeight: 8, Cursor: first.NextCursor}, "127.0.0.1:12345"); w.Code != http.StatusBadRequest {
		t.Fatalf("cross-family checkpoint cursor status %d", w.Code)
	}
}
