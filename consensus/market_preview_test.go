package consensus

import (
	"testing"

	"dex/pb"
)

func TestMarketPreviewUsesReadyNoncePrefixAndStableParent(t *testing.T) {
	_, store, key, cfg := newObserverStoreFixture(t)
	id, height, ok := store.PreviewAnchor()
	if !ok || height != 598 || id != "observer-tip-598" {
		t.Fatalf("unexpected preview parent %s at %d", id, height)
	}
	store.finalizeMu.Lock()
	_, _, ok = store.PreviewAnchor()
	store.finalizeMu.Unlock()
	if !ok {
		t.Fatal("preview anchor must not block on finalizeMu")
	}
	store.historyRuntimeRecoveryNeeded.Store(true)
	_, _, ok = store.PreviewAnchor()
	store.historyRuntimeRecoveryNeeded.Store(false)
	if ok {
		t.Fatal("accepted anchor while observer recovery is pending")
	}
	store.mu.Lock()
	origH := store.lastAcceptedHeight
	store.lastAcceptedHeight = origH + 1
	store.mu.Unlock()
	_, _, ok = store.PreviewAnchor()
	store.mu.Lock()
	store.lastAcceptedHeight = origH
	store.mu.Unlock()
	if ok {
		t.Fatal("accepted mismatched accepted height and StateDB height")
	}
	tx := func(id string, nonce uint64) *pb.AnyTx {
		return &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
			Base: &pb.BaseMessage{FromAddress: key.GetAddress(), TxId: id, Nonce: nonce},
		}}}
	}
	zero, one, gap := tx("zero", 0), tx("one", 1), tx("gap", 3)
	got, err := store.PlanMarketPreview(cfg, height+1, key.GetAddress(), []*pb.AnyTx{one, gap, zero})
	if err != nil || len(got) != 2 || got[0] != zero || got[1] != one {
		t.Fatalf("preview must respect nonce order and exclude gaps: %v, %v", got, err)
	}
}
