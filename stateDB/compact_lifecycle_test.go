package statedb

import (
	"bytes"
	"context"
	"dex/keys"
	"errors"
	"fmt"
	"testing"
	"time"
)

func seedCompactTestState(t *testing.T, db *DB, height uint64, blockID string, val string) {
	t.Helper()
	err := db.ApplyAccountUpdateWithOptions(height, ApplyOptions{BlockID: blockID, ForceCheckpoint: true},
		KVUpdate{Key: keys.KeyOrderState("ord-1"), Value: []byte(val)},
		KVUpdate{Key: keys.KeyOrderState("ord-2"), Value: []byte(val + "-b")},
	)
	if err != nil {
		t.Fatalf("ApplyAccountUpdateWithOptions(%d): %v", height, err)
	}
}

func TestCompactBusinessPrefixWaitsAndExitsOnCheckpointSwitch(t *testing.T) {
	src, err := New(testPebbleConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	seedCompactTestState(t, src, 10, "block-10", "v10")
	wantRoot := src.GetLiveFingerprintBytes()

	dst, err := New(testPebbleConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	seedCompactTestState(t, dst, 1, "block-1", "v1")

	entered := make(chan struct{})
	release := make(chan struct{})
	first := true
	dst.compactShardHook = func(string) {
		if first {
			first = false
			close(entered)
			<-release
		}
	}

	compactErrCh := make(chan error, 1)
	go func() { compactErrCh <- dst.CompactBusinessPrefix(keys.KeyOrderStatePrefix()) }()
	<-entered

	                                                                                     
	hotDone := make(chan error, 1)
	go func() {
		hotDone <- dst.ApplyAccountUpdateWithOptions(2, ApplyOptions{BlockID: "block-2"},
			KVUpdate{Key: keys.KeyOrderState("ord-hot"), Value: []byte("hot")},
		)
	}()
	select {
	case err := <-hotDone:
		if err != nil {
			t.Fatalf("hot apply during compaction failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("hot path ApplyAccountUpdate blocked by background compaction")
	}

	                                                                                
	if err := dst.CompactBusinessPrefix(keys.KeyOrderStatePrefix()); !errors.Is(err, ErrCompactBusy) {
		t.Fatalf("expected ErrCompactBusy for concurrent compaction, got %v", err)
	}

	                                                                                 
	installErrCh := make(chan error, 1)
	go func() {
		installErrCh <- dst.InstallCheckpointDir(context.Background(), 10, "block-10", src.checkpointsDir, wantRoot)
	}()

	                                                                                               
	deadline := time.Now().Add(2 * time.Second)
	for !dst.bgStopRequested.Load() {
		if time.Now().After(deadline) {
			t.Fatal("InstallCheckpointDir did not request compaction stop")
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(release)

	if err := <-installErrCh; err != nil {
		t.Fatalf("InstallCheckpointDir failed: %v", err)
	}
	if err := <-compactErrCh; !errors.Is(err, ErrStateDBSwitching) {
		t.Fatalf("expected ErrStateDBSwitching on interrupted compaction, got %v", err)
	}
	if got := dst.GetLiveFingerprintBytes(); !bytes.Equal(got, wantRoot) {
		t.Fatalf("state root mismatch after switch: got %x want %x", got, wantRoot)
	}
	if got, ok, err := dst.AppliedBlockID(10); err != nil || !ok || got != "block-10" {
		t.Fatalf("applied block mismatch after switch: got=%q ok=%t err=%v", got, ok, err)
	}
	                                                                       
	dst.compactShardHook = nil
	if err := dst.CompactBusinessPrefix(keys.KeyOrderStatePrefix()); err != nil {
		t.Fatalf("compaction after switch failed: %v", err)
	}
}

func TestCompactBusinessPrefixWaitsAndExitsOnClose(t *testing.T) {
	db, err := New(testPebbleConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	seedCompactTestState(t, db, 1, "block-1", "v1")

	entered := make(chan struct{})
	release := make(chan struct{})
	first := true
	db.compactShardHook = func(string) {
		if first {
			first = false
			close(entered)
			<-release
		}
	}

	compactErrCh := make(chan error, 1)
	go func() { compactErrCh <- db.CompactBusinessPrefix(keys.KeyOrderStatePrefix()) }()
	<-entered

	closeErrCh := make(chan error, 1)
	go func() { closeErrCh <- db.Close() }()

	deadline := time.Now().Add(2 * time.Second)
	for !db.bgStopRequested.Load() {
		if time.Now().After(deadline) {
			t.Fatal("Close did not request compaction stop")
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(release)

	if err := <-closeErrCh; err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if err := <-compactErrCh; !errors.Is(err, ErrStateDBClosed) {
		t.Fatalf("expected ErrStateDBClosed, got %v", err)
	}

	                                                                                    
	if _, _, err := db.LastAppliedHeight(); !errors.Is(err, ErrStateDBClosed) {
		t.Fatalf("LastAppliedHeight after close: got %v", err)
	}
	if _, _, err := db.AppliedBlockID(1); !errors.Is(err, ErrStateDBClosed) {
		t.Fatalf("AppliedBlockID after close: got %v", err)
	}
	if err := db.Sync(); !errors.Is(err, ErrStateDBClosed) {
		t.Fatalf("Sync after close: got %v", err)
	}
	if err := db.ApplyAccountUpdateWithOptions(2, ApplyOptions{BlockID: "block-2"}); !errors.Is(err, ErrStateDBClosed) {
		t.Fatalf("ApplyAccountUpdateWithOptions after close: got %v", err)
	}
	if _, err := db.DumpMismatchEvidence(1, "block-1"); !errors.Is(err, ErrStateDBClosed) {
		t.Fatalf("DumpMismatchEvidence after close: got %v", err)
	}
	if _, err := db.ComputeShardFingerprints(0); !errors.Is(err, ErrStateDBClosed) {
		t.Fatalf("ComputeShardFingerprints(0) after close: got %v", err)
	}
	if _, err := db.ComputeShardFingerprints(1); !errors.Is(err, ErrStateDBClosed) {
		t.Fatalf("ComputeShardFingerprints(1) after close: got %v", err)
	}
}

func TestHotApplyUnaffectedByConcurrentCompaction(t *testing.T) {
	db, err := New(testPebbleConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	                                                                   
	seed := make([]KVUpdate, 0, 256)
	for i := 0; i < 256; i++ {
		seed = append(seed, KVUpdate{
			Key:   fmt.Sprintf("%spair-%03d", keys.KeyOrderStatePrefix(), i),
			Value: []byte("open-order-payload"),
		})
	}
	if err := db.ApplyAccountUpdateWithOptions(1, ApplyOptions{BlockID: "block-1"}, seed...); err != nil {
		t.Fatal(err)
	}
	tombstones := make([]KVUpdate, 0, 128)
	for i := 0; i < 128; i++ {
		tombstones = append(tombstones, KVUpdate{
			Key:     fmt.Sprintf("%spair-%03d", keys.KeyOrderStatePrefix(), i),
			Deleted: true,
		})
	}
	if err := db.ApplyAccountUpdateWithOptions(2, ApplyOptions{BlockID: "block-2"}, tombstones...); err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	first := true
	db.compactShardHook = func(string) {
		if first {
			first = false
			close(entered)
			<-release
		}
	}

	compactErrCh := make(chan error, 1)
	go func() { compactErrCh <- db.CompactBusinessPrefix(keys.KeyOrderStatePrefix()) }()
	<-entered

	                                                                                    
	                                                                                  
	                                                                                 
	const hotCommits = 64
	hotStart := time.Now()
	for i := uint64(0); i < hotCommits; i++ {
		h := 3 + i
		if err := db.ApplyAccountUpdateWithOptions(h, ApplyOptions{BlockID: fmt.Sprintf("block-%d", h)},
			KVUpdate{Key: fmt.Sprintf("%shot-%d", keys.KeyOrderStatePrefix(), i), Value: []byte("v")}); err != nil {
			t.Fatalf("hot commit at height %d failed during active compaction: %v", h, err)
		}
	}
	hotDur := time.Since(hotStart)
	close(release)

	if err := <-compactErrCh; err != nil {
		t.Fatalf("compaction failed: %v", err)
	}
	if h, ok, err := db.LastAppliedHeight(); err != nil || !ok || h != 2+hotCommits {
		t.Fatalf("LastAppliedHeight = (%d, %t, %v), want (%d, true, nil)", h, ok, err, 2+hotCommits)
	}
	t.Logf("[Perf][HotApplyDuringCompact] commits=%d total=%v avg=%v (zero blocking on paused shard compaction)",
		hotCommits, hotDur, hotDur/hotCommits)
}
