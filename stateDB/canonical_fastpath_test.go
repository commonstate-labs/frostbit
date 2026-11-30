package statedb

import (
	"bytes"
	"dex/keys"
	"fmt"
	"testing"
)

func TestA2CanonicalStateUpdatesFastPathAndFallbacks(t *testing.T) {
	                                                                                              
	const n = 50000
	ordered := make([]KVUpdate, 0, n+2)
	for i := 0; i < n; i++ {
		ordered = append(ordered, KVUpdate{
			Key:                   keys.KeyBalance(fmt.Sprintf("0x%040x", i+1), "FB"),
			Value:                 []byte("v"),
			OldValue:              []byte("o"),
			OldExists:             true,
			HasOldValue:           true,
			OldValueAuthoritative: true,
		})
	}
	                                                                                                  
	ordered = append(ordered, KVUpdate{
		Key:   keys.KeyBlockReward(1),
		Value: []byte("kv-only"),
	})
	got, count, skipped, _, err := canonicalStateUpdates(ordered)
	if err != nil {
		t.Fatalf("canonicalStateUpdates ordered failed: %v", err)
	}
	if count != n || len(got) != n || skipped != 0 {
		t.Fatalf("got %d stateful updates (count=%d, skipped=%d), want %d", len(got), count, skipped, n)
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].Key >= got[i].Key {
			t.Fatalf("output not strictly sorted at %d: %s >= %s", i, got[i-1].Key, got[i].Key)
		}
	}

	                                                                                             
	k1 := keys.KeyBalance("0x0000000000000000000000000000000000000001", "FB")
	k2 := keys.KeyBalance("0x0000000000000000000000000000000000000002", "FB")
	dupInput := []KVUpdate{
		{Key: k2, Value: []byte("v2a"), OldValue: []byte("old-k2-first"), OldExists: true, HasOldValue: true, OldValueAuthoritative: true},
		{Key: k1, Value: []byte("v1")},
		{Key: k2, Value: []byte("v2b"), OldValue: []byte("old-k2-second"), OldExists: true, HasOldValue: true, OldValueAuthoritative: true},
	}
	merged, mCount, _, _, err := canonicalStateUpdates(dupInput)
	if err != nil {
		t.Fatalf("duplicate canonicalStateUpdates failed: %v", err)
	}
	if mCount != 2 || merged[0].Key != k1 || merged[1].Key != k2 ||
		!bytes.Equal(merged[1].Value, []byte("v2b")) || !bytes.Equal(merged[1].OldValue, []byte("old-k2-first")) {
		t.Fatalf("unexpected merged result: %+v", merged)
	}

	                                                     
	if _, _, _, _, err := canonicalStateUpdates([]KVUpdate{{Key: "unregistered_prefix_key", Value: []byte("x")}}); err == nil {
		t.Fatal("expected error for unregistered key prefix")
	}
}
