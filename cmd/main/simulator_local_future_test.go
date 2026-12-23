package main

import (
	"path/filepath"
	"testing"
	"time"

	"dex/config"
	"dex/db"
	"dex/interfaces"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/txpool"
	"dex/vm"

	"google.golang.org/protobuf/proto"
)

func TestLocalFutureScenarioFromUnpricedSpotThroughCancel(t *testing.T) {
	f := newSimMarketExecution(t, 2, true, true)
	for _, node := range f.nodes {
		node.DataPath = t.TempDir()
	}
	pair := f.pairs[0]
	priceKey := keys.KeySpotLastPrice(pair.pairKey())
	_, err := f.db.SyncFinalizedStateUpdates(f.height, []interface{}{&vm.WriteOp{Key: priceKey, Del: true}}, false)
	if err != nil {
		t.Fatal(err)
	}
	maker := localFutureWorker{pair: pair, maker: true}
	taker := localFutureWorker{pair: pair}
	step := func(w *localFutureWorker, i int) *pb.AnyTx {
		t.Helper()
		tx := w.advance(f.sim, f.nodes[i])
		if tx == nil {
			t.Fatalf("missing admitted tx at height %d: worker=%+v", f.height, w)
		}
		if duplicate := w.advance(f.sim, f.nodes[i]); duplicate != nil {
			t.Fatalf("submitted twice before receipt: %T", duplicate.Content)
		}
		f.commit(t, tx)
		if err := f.db.ForceFlush(); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	                                                                                         
	                                                                 
	if tx := step(&maker, 0); tx.GetOrderTx() == nil {
		t.Fatal("missing spot SELL")
	}
	maker = localFutureWorker{pair: pair, maker: true}
	if tx := maker.advance(f.sim, f.nodes[0]); tx != nil {
		t.Fatalf("duplicated open spot order after restart: %v", tx)
	}
	if tx := step(&taker, 1); tx.GetOrderTx() == nil || f.price(t, priceKey).Sign() == 0 {
		t.Fatal("cross-account match did not establish spot price")
	}
	for i, w := range []*localFutureWorker{&maker, &taker} {
		if tx := step(w, i); tx.GetFutureOrderTx() == nil {
			t.Fatal("missing opening order")
		}
	}
	if tx := step(&maker, 0); tx.GetFutureAddMarginTx() == nil {
		t.Fatal("missing margin addition")
	}
	                                                                    
	maker = localFutureWorker{pair: pair, maker: true}
	if tx := step(&maker, 0); tx.GetFutureRemoveMarginTx() == nil {
		t.Fatal("missing margin removal")
	}
	rest := step(&maker, 0)
	if rest.GetFutureOrderTx() == nil {
		t.Fatal("missing resting future order")
	}
	maker = localFutureWorker{pair: pair, maker: true}
	if tx := step(&maker, 0); tx.GetFutureOrderCancelTx().GetOrderId() != rest.GetTxId() {
		t.Fatal("did not cancel own resting order after restart")
	}
}

func TestLocalFutureAdmissionRejectionDoesNotWaitForReceipt(t *testing.T) {
	if localFutureAdmitted(1, &pb.AnyTx{}, false) != nil {
		t.Fatal("waiting for rejected transaction")
	}
}

func TestLocalFutureLeavesManualOrderAndMarginAlone(t *testing.T) {
	f := newSimMarketExecution(t, 2, true, true)
	node := f.nodes[0]
	node.DataPath = t.TempDir()
	maker := localFutureWorker{pair: f.pairs[0], maker: true}
	taker := localFutureWorker{pair: f.pairs[0]}
	commit := func(tx *pb.AnyTx) *pb.AnyTx {
		t.Helper()
		if tx == nil {
			t.Fatal("missing transaction")
		}
		f.commit(t, tx)
		if err := f.db.ForceFlush(); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	                                                                        
	                                                                 
	manual := func(w *localFutureWorker, owner *NodeInstance, leg, target string) *pb.AnyTx {
		t.Helper()
		_, tx, ok := f.sim.submitGeneratedTx(owner, func(nonce uint64) *pb.AnyTx {
			tx, _, _ := w.build(owner, localFutureIntent{Leg: leg, Nonce: nonce, Target: target})
			return tx
		})
		if !ok {
			t.Fatal("manual submission rejected")
		}
		return commit(tx)
	}
	manual(&maker, node, localSpotOpen, "")
	manual(&taker, f.nodes[1], localSpotOpen, "")
	manual(&maker, node, localFutureOpen, "")
	manual(&taker, f.nodes[1], localFutureOpen, "")
	posKey := keys.KeyFutureOwnerPairSidePosition(node.Address, maker.pair.pairKey(), int32(maker.side()))
	position, err := f.db.Get(posKey)
	if len(position) == 0 {
		if pairs, scanErr := f.db.ScanKVWithLimitOrdered(keys.KeyFuturePosFIFOPrefix(node.Address, maker.pair.pairKey(), int32(maker.side())), 1, false); scanErr == nil && len(pairs) > 0 {
			position, err = pairs[0].Value, nil
		} else if err == nil {
			err = scanErr
		}
	}
	if err != nil || len(position) == 0 {
		t.Fatalf("position: %s/%v", position, err)
	}
	manual(&maker, node, localMarginAdd, string(position))
	margin := func() string {
		t.Helper()
		raw, err := f.db.Get(keys.KeyFuturePosition(string(position)))
		var pos pb.FuturePositionState
		if err != nil || proto.Unmarshal(raw, &pos) != nil || pos.Margin == "" {
			t.Fatalf("missing position margin: %v", err)
		}
		return pos.Margin
	}
	userMargin := margin()
	userOrder := manual(&maker, node, localFuturePark, "")
	if tx := commit(maker.advance(f.sim, node)); tx.GetFutureAddMarginTx() == nil {
		t.Fatalf("unmarked position with manual +1 margin generated %T", tx.Content)
	}
	if tx := commit(maker.advance(f.sim, node)); tx.GetFutureRemoveMarginTx() == nil {
		t.Fatal("fixture margin was not returned")
	}
	ownOrder := commit(maker.advance(f.sim, node))
	if ownOrder.GetFutureOrderTx() == nil || ownOrder.GetTxId() == userOrder.GetTxId() {
		t.Fatal("missing distinct fixture order")
	}
	restarted := localFutureWorker{pair: maker.pair, maker: true}
	cancel := commit(restarted.advance(f.sim, node))
	if got := cancel.GetFutureOrderCancelTx().GetOrderId(); got != ownOrder.GetTxId() {
		t.Fatalf("canceled %s, want %s", got, ownOrder.GetTxId())
	}
	if got := margin(); got != userMargin {
		t.Fatalf("manual margin changed from %s to %s", userMargin, got)
	}
	raw, err := f.db.Get(keys.KeyFutureOrderState(userOrder.GetTxId()))
	if err != nil || !maker.isOpen(raw, false, userOrder.GetTxId(), node.Address) {
		t.Fatalf("manual order disappeared: %v", err)
	}
}

type localFutureCatchUp struct{}

func (localFutureCatchUp) SyncPressureState() interfaces.SyncPressureState {
	return interfaces.SyncPressureState{CatchUp: true}
}

func TestLocalFutureReopensDatabaseAndRetriesRefusedCancel(t *testing.T) {
	f := newSimMarketExecution(t, 1, false, true)
	node := f.nodes[0]
	node.DataPath = t.TempDir()
	path := filepath.Join(node.DataPath, localFutureIntentFile)
	worker := localFutureWorker{maker: true, pair: f.pairs[0]}
	                                                                             
	                                                                            
	placed := localFutureIntent{Leg: localFuturePark, Owner: node.Address, Pair: worker.pair.pairKey(), Maker: true}
	tx, _, _ := worker.build(node, placed)
	placed.TxID = tx.GenerateTxID()
	tx.GetBase().TxId = placed.TxID
	if err := writeLocalScenarioJSON(path, placed); err != nil {
		t.Fatal(err)
	}
	f.commit(t, tx)
	dbPath := f.db.DataDirectory()
	if err := f.db.CloseWithError(); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	cfg.TxPool.AppliedBloomEstimatedItems = 1000
	manager, err := db.NewManagerWithConfig(dbPath, logs.NewNodeLogger("recovery", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	manager.InitWriteQueue(4096, time.Hour)
	node.DBManager = manager
	pool, err := txpool.NewTxPoolWithConfig(manager, simulatorSignedValidator{}, node.Address, manager.Logger, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Stop() })
	node.TxPool = pool
	pool.SetSyncPressureReader(localFutureCatchUp{})
	if got := worker.advance(f.sim, node); got != nil {
		t.Fatal("pool admitted during sync pressure")
	}
	probe := localFutureWorker{maker: true, pair: worker.pair}
	if err := probe.load(path, node); err != nil || probe.intent != placed {
		t.Fatalf("refusal lost the exact original order: %+v/%v", probe.intent, err)
	}
	pool.SetSyncPressureReader(nil)
	restarted := localFutureWorker{maker: true, pair: worker.pair}
	got := restarted.advance(f.sim, node)
	if got.GetFutureOrderCancelTx().GetOrderId() != placed.TxID || got.GetBase().Nonce != 1 {
		t.Fatalf("refused cancel not retried for the same order: %v", got)
	}
	if restarted.advance(f.sim, node) != nil {
		t.Fatal("duplicate cancel during admission")
	}
}

func TestLocalFutureReplaysCrashBeforeAdmissionAndRejectsChangedIntent(t *testing.T) {
	f := newSimMarketExecution(t, 1, true, true)
	node := f.nodes[0]
	node.DataPath = t.TempDir()
	path := filepath.Join(node.DataPath, localFutureIntentFile)
	worker := localFutureWorker{maker: true, pair: f.pairs[0]}
	record := localFutureIntent{Leg: localFutureOpen, Owner: node.Address, Pair: worker.pair.pairKey(), Maker: true}
	tx, _, _ := worker.build(node, record)
	record.TxID = tx.GenerateTxID()
	if err := writeLocalScenarioJSON(path, record); err != nil {
		t.Fatal(err)
	}
	changed := record
	changed.Leg = localFuturePark
	if err := writeLocalScenarioJSON(path, changed); err != nil {
		t.Fatal(err)
	}
	if got := worker.advance(f.sim, node); got != nil || !worker.disabled {
		t.Fatal("changed record should disable worker")
	}
	if err := writeLocalScenarioJSON(path, record); err != nil {
		t.Fatal(err)
	}
	worker = localFutureWorker{maker: true, pair: f.pairs[0]}
	pool := node.TxPool
	pool.SetSyncPressureReader(localFutureCatchUp{})
	if worker.advance(f.sim, node) != nil {
		t.Fatal("admitted during sync pressure")
	}
	pool.SetSyncPressureReader(nil)
	tx = worker.advance(f.sim, node)
	if tx.GetTxId() != record.TxID || !pool.HasTransaction(record.TxID) {
		t.Fatal("did not replay exact journaled ID")
	}
	worker = localFutureWorker{maker: true, pair: f.pairs[0]}
	if got := worker.advance(f.sim, node); got != nil {
		t.Fatalf("duplicated pending order %v", got)
	}
}

func TestLocalFutureReadsOnlyExactIntentKeys(t *testing.T) {
	f := newSimMarketExecution(t, 1, false, true)
	node := f.nodes[0]
	worker := localFutureWorker{pair: f.pairs[0], maker: true}
	for _, tc := range []struct {
		leg  string
		keys int
	}{{"", 2}, {localSpotOpen, 5}, {localSpotCancel, 5}, {localFutureOpen, 5}, {localFuturePark, 5}, {localFutureCancel, 5}, {localMarginAdd, 4}, {localMarginRemove, 4}} {
		worker.intent = localFutureIntent{}
		if tc.leg != "" {
			worker.intent = localFutureIntent{Leg: tc.leg, TxID: "fixture-tx", Target: "fixture-target"}
		}
		batches := 0
		_, err := worker.snapshot(node.Address, func(want []string) (map[string][]byte, error) {
			batches++
			if len(want) != tc.keys {
				t.Fatalf("%s: %d keys, want %d", tc.leg, len(want), tc.keys)
			}
			return f.db.GetKVs(want)
		})
		if err != nil || batches != 1 {
			t.Fatalf("%s batches=%d err=%v", tc.leg, batches, err)
		}
	}
}

func TestLocalFutureSpotAnchorCancelsOnlyItsRecordedOrder(t *testing.T) {
	f := newSimMarketExecution(t, 1, true, true)
	node := f.nodes[0]
	node.DataPath = t.TempDir()
	worker := localFutureWorker{pair: f.pairs[0], maker: true}
	key := keys.KeySpotLastPrice(worker.pair.pairKey())
	setPrice := func(raw []byte) {
		t.Helper()
		if _, err := f.db.SyncFinalizedStateUpdates(f.height, []interface{}{&vm.WriteOp{Key: key, Value: raw, Del: len(raw) == 0}}, false); err != nil {
			t.Fatal(err)
		}
	}
	setPrice(nil)
	_, manual, ok := f.sim.submitGeneratedTx(node, func(nonce uint64) *pb.AnyTx {
		tx, _, _ := worker.build(node, localFutureIntent{Nonce: nonce, Leg: localSpotOpen})
		return tx
	})
	if !ok {
		t.Fatal("manual sell was refused")
	}
	f.commit(t, manual)
	own := worker.advance(f.sim, node)
	if own.GetOrderTx() == nil || own.GetTxId() == manual.GetTxId() {
		t.Fatal("fixture adopted the manual sell")
	}
	f.commit(t, own)
	if err := f.db.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	setPrice(worker.pair.seedPrice().Bytes())
	restart := localFutureWorker{pair: worker.pair, maker: true}
	cancel := restart.advance(f.sim, node)
	if cancel.GetOrderTx().GetOpTargetId() != own.GetTxId() {
		t.Fatalf("wrong spot cancel: %v", cancel)
	}
	f.commit(t, cancel)
	raw, err := f.db.Get(keys.KeyOrderState(manual.GetTxId()))
	if err != nil || !worker.isOpen(raw, true, manual.GetTxId(), node.Address) {
		t.Fatalf("manual spot order disappeared: %v", err)
	}
}
