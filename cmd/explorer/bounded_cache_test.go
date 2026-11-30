package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBoundedCacheCanceledCallerDoesNotWaitForSharedFill(t *testing.T) {
	cache := newBoundedTTLCache[string](1, 1024, 1)
	started := make(chan struct{})
	release := make(chan struct{})
	loader := func(context.Context) (string, int64, error) {
		close(started)
		<-release
		return "ready", 5, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, err := cache.GetOrLoad(ctx, "key", time.Minute, loader)
		result <- err
	}()
	<-started
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled caller error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled caller remained blocked on shared fill")
	}

	second := make(chan struct {
		value string
		err   error
	}, 1)
	go func() {
		value, err := cache.GetOrLoad(context.Background(), "key", time.Minute, loader)
		second <- struct {
			value string
			err   error
		}{value, err}
	}()
	close(release)
	got := <-second
	if got.err != nil || got.value != "ready" {
		t.Fatalf("shared fill result = %q, %v; want ready, nil", got.value, got.err)
	}
}

func TestBoundedCacheStaleInflightDoesNotWriteBack(t *testing.T) {
	cache := newBoundedTTLCache[string](4, 1024, 2)
	started := make(chan struct{})
	release := make(chan struct{})
	calls := 0
	loader := func(context.Context) (string, int64, time.Duration, error) {
		calls++
		if calls == 1 {
			close(started)
			<-release
			return "stale-v1", 8, time.Minute, nil
		}
		return "fresh-v2", 8, time.Minute, nil
	}

	firstDone := make(chan string, 1)
	go func() {
		v, err := cache.GetOrLoadWithTTL(context.Background(), "node-1", loader)
		if err != nil {
			t.Errorf("first load failed: %v", err)
		}
		firstDone <- v
	}()
	<-started
	cache.DeleteMatching(nil, func(key string) bool { return key == "node-1" })
	close(release)
	if got := <-firstDone; got != "stale-v1" {
		t.Fatalf("first caller got %q want stale-v1", got)
	}
	if _, ok := cache.Get("node-1"); ok {
		t.Fatal("stale inflight load unexpectedly populated cache")
	}
	v2, err := cache.GetOrLoadWithTTL(context.Background(), "node-1", loader)
	if err != nil || v2 != "fresh-v2" {
		t.Fatalf("second load = %q, %v; want fresh-v2, nil", v2, err)
	}
	if calls != 2 {
		t.Fatalf("loader calls = %d want 2", calls)
	}
}
