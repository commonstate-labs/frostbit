package main

import (
	"context"
	"errors"
	"sync/atomic"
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

func TestReadAPICacheHitExpiryErrorAndSingleflightDetach(t *testing.T) {
	if k1, k2 := readAPICacheKey("/api/tradingpairs", "", "127.0.0.1:19000", "market=spot"),
		readAPICacheKey("/api/tradingpairs", " AUTO ", "203.0.113.1:19000", "market=spot"); k1 != "/api/tradingpairs|auto|market=spot" || k1 != k2 {
		t.Fatalf("auto cache keys mismatch: %q vs %q", k1, k2)
	}
	if got := readAPICacheKey("/api/tokenregistry", "203.0.113.1:19000", "203.0.113.1:19000", ""); got != "/api/tokenregistry|203.0.113.1:19000|" {
		t.Fatalf("explicit node cache key = %q", got)
	}

	s := &server{
		readAPICache: newBoundedTTLCache[[]byte](128, 16<<20, 8),
		timeout:      time.Second,
	}

	                                                                            
	var calls atomic.Int32
	if _, err := s.loadReadAPIJSON(context.Background(), "err-key", 60*time.Millisecond, func(context.Context) (any, error) {
		calls.Add(1)
		return nil, errors.New("upstream down")
	}); err == nil {
		t.Fatal("expected upstream error")
	}
	v1, err := s.loadReadAPIJSON(context.Background(), "err-key", 60*time.Millisecond, func(context.Context) (any, error) {
		return map[string]int32{"n": calls.Add(1)}, nil
	})
	if err != nil || string(v1) != `{"n":2}` {
		t.Fatalf("post-error load = %q, %v; want {\"n\":2}", v1, err)
	}

	                                                                
	v2, err := s.loadReadAPIJSON(context.Background(), "err-key", 60*time.Millisecond, func(context.Context) (any, error) {
		return map[string]int32{"n": calls.Add(1)}, nil
	})
	if err != nil || string(v2) != string(v1) || calls.Load() != 2 {
		t.Fatalf("cache hit = %q, %v calls=%d; want cached {\"n\":2} with 2 calls", v2, err, calls.Load())
	}

	                                               
	time.Sleep(80 * time.Millisecond)
	v3, err := s.loadReadAPIJSON(context.Background(), "err-key", 60*time.Millisecond, func(context.Context) (any, error) {
		return map[string]int32{"n": calls.Add(1)}, nil
	})
	if err != nil || string(v3) != `{"n":3}` || calls.Load() != 3 {
		t.Fatalf("post-expiry load = %q, %v calls=%d; want {\"n\":3} with 3 calls", v3, err, calls.Load())
	}

	                                                                             
	started := make(chan struct{})
	release := make(chan struct{})
	var sfCalls atomic.Int32
	loader := func(ctx context.Context) (any, error) {
		sfCalls.Add(1)
		close(started)
		select {
		case <-release:
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return map[string]string{"status": "ok"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	firstCtx, cancelFirst := context.WithCancel(context.Background())
	firstErr := make(chan error, 1)
	go func() {
		_, err := s.loadReadAPIJSON(firstCtx, "sf-key", time.Second, loader)
		firstErr <- err
	}()
	<-started

	secondRes := make(chan struct {
		data []byte
		err  error
	}, 1)
	go func() {
		data, err := s.loadReadAPIJSON(context.Background(), "sf-key", time.Second, loader)
		secondRes <- struct {
			data []byte
			err  error
		}{data, err}
	}()
	                                                                   
	time.Sleep(20 * time.Millisecond)
	cancelFirst()
	select {
	case err := <-firstErr:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("first caller err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("first caller did not unblock on cancel")
	}
	close(release)
	got := <-secondRes
	if got.err != nil || string(got.data) != `{"status":"ok"}` || sfCalls.Load() != 1 {
		t.Fatalf("second caller = %q, %v calls=%d; want {\"status\":\"ok\"} with 1 shared call", got.data, got.err, sfCalls.Load())
	}

	                                                                 
	busySrv := &server{readAPICache: newBoundedTTLCache[[]byte](4, 4096, 1), timeout: time.Second}
	busyStarted, busyRelease := make(chan struct{}), make(chan struct{})
	go func() {
		_, _ = busySrv.loadReadAPIJSON(context.Background(), "slot-1", time.Second, func(context.Context) (any, error) {
			close(busyStarted)
			<-busyRelease
			return map[string]bool{"ok": true}, nil
		})
	}()
	<-busyStarted
	direct, err := busySrv.loadReadAPIJSON(context.Background(), "slot-2", time.Second, func(context.Context) (any, error) {
		return map[string]string{"direct": "yes"}, nil
	})
	close(busyRelease)
	if err != nil || string(direct) != `{"direct":"yes"}` {
		t.Fatalf("busy fallback = %q, %v; want direct response", direct, err)
	}
}
