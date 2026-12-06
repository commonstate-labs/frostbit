package consensus

import (
	"context"
	"testing"
	"time"
)

func TestRealBlockStoreBackgroundTaskSingleFlightAndStopDrain(t *testing.T) {
	store := &RealBlockStore{dbManager: runtimeRecoveryManager(t)}
	entered := make(chan struct{})
	release := make(chan struct{})

	if !store.startBackgroundTask(&store.compactionRunning, func() {
		close(entered)
		<-release
	}) {
		t.Fatal("expected first background task to start")
	}
	<-entered
	if store.startBackgroundTask(&store.compactionRunning, func() {
		t.Error("duplicate single-flight task should not execute")
	}) {
		t.Fatal("expected single-flight flag to reject duplicate task")
	}

	stopped := make(chan struct{})
	go func() {
		store.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
		t.Fatal("Stop returned while background task was still running")
	case <-time.After(40 * time.Millisecond):
	}

	close(release)
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not finish after background task exited")
	}

	if store.startBackgroundTask(&store.compactionRunning, func() {
		t.Error("task should not start after Stop")
	}) {
		t.Fatal("expected startBackgroundTask to return false after Stop")
	}
}

func TestConsensusNodeManagerStopDrainsRealBlockStore(t *testing.T) {
	store := &RealBlockStore{dbManager: runtimeRecoveryManager(t)}
	entered := make(chan struct{})
	release := make(chan struct{})
	if !store.startBackgroundTask(&store.diskPruneRunning, func() {
		close(entered)
		<-release
	}) {
		t.Fatal("expected disk prune task to start")
	}
	<-entered

	ctx, cancel := context.WithCancel(context.Background())
	mgr := &ConsensusNodeManager{Node: &Node{ctx: ctx, cancel: cancel, store: store}, store: store}
	stopped := make(chan struct{})
	go func() {
		mgr.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
		t.Fatal("ConsensusNodeManager.Stop returned before RealBlockStore background task exited")
	case <-time.After(40 * time.Millisecond):
	}
	close(release)
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("ConsensusNodeManager.Stop timed out waiting for RealBlockStore")
	}
}
