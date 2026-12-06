package db

import (
	"errors"
	"testing"
	"time"

	"dex/keys"
	"dex/pb"
	"dex/utils/diskspace"

	"google.golang.org/protobuf/proto"
)

func TestCloseWithErrorWaitsForInFlightPruneCompaction(t *testing.T) {
	mgr := newQueryPruneTestManager(t)

	rawLog, err := proto.Marshal(&pb.FrostWithdrawPlanningLogTx{
		WithdrawId: "w-1",
		Reporter:   "node-1",
		Logs:       []*pb.FrostPlanningLog{{Step: "plan", Status: "OK"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rawState, err := proto.Marshal(&pb.FrostWithdrawState{WithdrawId: "w-1", Status: "SIGNED"})
	if err != nil {
		t.Fatal(err)
	}
	mgr.EnqueueSet(keys.KeyFrostPlanningLog("w-1", "node-1"), string(rawLog))
	mgr.EnqueueSet(keys.KeyArchiveFrostWithdraw("w-1"), string(rawState))
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	mgr.maintCompactHook = func() {
		close(entered)
		<-release
	}

	pruneErrCh := make(chan error, 1)
	go func() {
		_, err := mgr.PruneFrostPlanningLogsWithDiskUsage(1_000, diskspace.Snapshot{TotalBytes: 100, FreeBytes: 1, FreePercent: 1})
		pruneErrCh <- err
	}()
	select {
	case <-entered:
	case err := <-pruneErrCh:
		t.Fatalf("prune exited before entering compact hook: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for prune compact hook")
	}

	closeErrCh := make(chan error, 1)
	go func() { closeErrCh <- mgr.CloseWithError() }()

	deadline := time.Now().Add(2 * time.Second)
	for !mgr.maintStop.Load() {
		if time.Now().After(deadline) {
			t.Fatal("CloseWithError did not signal maintenance stop")
		}
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case err := <-closeErrCh:
		t.Fatalf("CloseWithError returned while maintenance compaction still held DB: %v", err)
	case <-time.After(30 * time.Millisecond):
	}

	close(release)
	if err := <-pruneErrCh; err != nil {
		t.Fatalf("in-flight prune failed: %v", err)
	}
	if err := <-closeErrCh; err != nil {
		t.Fatalf("CloseWithError failed: %v", err)
	}
	if _, err := mgr.PruneFrostPlanningLogsWithDiskUsage(1_000, diskspace.Snapshot{TotalBytes: 100, FreeBytes: 30, FreePercent: 30}); !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("expected ErrManagerClosed after close, got %v", err)
	}
	if err := mgr.CompactOrderIndexes(); !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("CompactOrderIndexes after close: expected ErrManagerClosed, got %v", err)
	}
}
