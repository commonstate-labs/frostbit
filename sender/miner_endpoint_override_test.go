package sender

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestMinerEndpointOverrideStoreLifecycleAndAutoConvergence(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	store := NewMinerEndpointOverrideStore()
	store.nowFn = func() time.Time { return now }

	                           
	if store.Len() != 0 {
		t.Fatalf("initial Len=%d want 0", store.Len())
	}
	if _, ok := store.Resolve("miner1", "198.51.100.1:19000"); ok {
		t.Fatal("empty store unexpectedly resolved")
	}

	                                    
	if !store.Apply("miner1", "198.51.100.1:19000", "203.0.113.10:19000", 10, now) {
		t.Fatal("Apply seq=10 failed")
	}
	if store.Len() != 1 {
		t.Fatalf("Len=%d want 1", store.Len())
	}
	if ep, ok := store.Resolve("miner1", "198.51.100.1:19000"); !ok || ep != "203.0.113.10:19000" {
		t.Fatalf("Resolve=%q,%v want 203.0.113.10:19000,true", ep, ok)
	}
	if !store.MatchesIP("miner1", "198.51.100.1:19000", "203.0.113.10") {
		t.Fatal("MatchesIP expected true for new IP")
	}
	                                           
	if store.Apply("miner1", "198.51.100.1:19000", "203.0.113.11:19000", 10, now) {
		t.Fatal("stale sequence 10 must be rejected")
	}

	                                                                                   
	store.RecordSendResult("203.0.113.10:19000", &httpStatusError{statusCode: http.StatusBadRequest})
	store.RecordSendResult("203.0.113.10:19000", ErrPeerHealthSkipped)
	store.RecordSendResult("203.0.113.10:19000", ErrPeerHealthSkipped)
	store.RecordSendResult("203.0.113.10:19000", nil)         
	store.RecordSendResult("203.0.113.10:19000", ErrPeerHealthSkipped)
	store.RecordSendResult("203.0.113.10:19000", ErrPeerHealthSkipped)
	if store.Len() != 1 {
		t.Fatal("2 unreachable failures after reset must not revoke yet")
	}
	                                                     
	store.RecordSendResult("203.0.113.10:19000", ErrPeerHealthSkipped)
	if store.Len() != 0 {
		t.Fatalf("3 consecutive unreachable failures must revoke override, Len=%d", store.Len())
	}
	                                                          
	if store.Apply("miner1", "198.51.100.1:19000", "203.0.113.10:19000", 10, now) {
		t.Fatal("replayed sequence 10 accepted after revocation")
	}

	                                                                                               
	if !store.Apply("miner1", "198.51.100.1:19000", "203.0.113.10:19000", 11, now) {
		t.Fatal("Apply seq=11 failed")
	}
	if _, ok := store.Resolve("miner1", "203.0.113.10:19000"); ok || store.Len() != 0 {
		t.Fatalf("chain convergence must immediately clear override, ok=%v len=%d", ok, store.Len())
	}

	                   
	if !store.Apply("miner1", "203.0.113.10:19000", "203.0.113.20:19000", 12, now) {
		t.Fatal("Apply seq=12 failed")
	}
	now = now.Add(minerEndpointOverrideTTL + time.Second)
	if _, ok := store.Resolve("miner1", "203.0.113.10:19000"); ok || store.Len() != 0 {
		t.Fatal("expired override must be evicted")
	}

	                                               
	for i := 0; i < maxMinerEndpointOverrides+25; i++ {
		addr := fmt.Sprintf("miner-%d", i)
		ep := fmt.Sprintf("203.0.%d.%d:19000", (i/200)+1, (i%200)+1)
		if !store.Apply(addr, "198.51.100.1:19000", ep, 1, now) {
			t.Fatalf("Apply %d failed", i)
		}
	}
	if store.Len() > maxMinerEndpointOverrides {
		t.Fatalf("store exceeded capacity: len=%d max=%d", store.Len(), maxMinerEndpointOverrides)
	}
	_ = errors.New("keep errors import unused check")
}
