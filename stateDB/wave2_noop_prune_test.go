package statedb

import (
	"bytes"
	"dex/keys"
	"fmt"
	"testing"
	"time"
)

func TestWave2NoopPruningParityAndNegativeControls(t *testing.T) {
	                                                                                          
	                                                                             
	bal1 := keys.KeyBalance("0x0000000000000000000000000000000000000001", "FB")
	bal2 := keys.KeyBalance("0x0000000000000000000000000000000000000002", "FB")
	rent1 := keys.KeyRentState("0x0000000000000000000000000000000000000001")
	rent2 := keys.KeyRentState("0x0000000000000000000000000000000000000002")
	ord1 := keys.KeyFutureOrderState("ord-1")

	mixed := []KVUpdate{
		                                                
		{Key: bal1, Value: []byte("same"), HasOldValue: true, OldExists: true, OldValue: []byte("same"), OldValueAuthoritative: true},
		                             
		{Key: bal2, Value: []byte("new"), HasOldValue: true, OldExists: true, OldValue: []byte("old"), OldValueAuthoritative: true},
		                                                                      
		{Key: rent1, Deleted: true, HasOldValue: true, OldExists: false, OldValueAuthoritative: true},
		                                               
		{Key: rent2, Deleted: true, HasOldValue: true, OldExists: false, OldValueAuthoritative: false},
		                                                   
		{Key: ord1, Deleted: true, HasOldValue: true, OldExists: true, OldValue: []byte("open"), OldValueAuthoritative: true},
	}
	got, statefulCount, noopSkipped, _, err := canonicalStateUpdates(mixed)
	if err != nil {
		t.Fatalf("canonicalStateUpdates(mixed) failed: %v", err)
	}
	if statefulCount != 3 || len(got) != 3 || noopSkipped != 2 {
		t.Fatalf("got stateful=%d len=%d noopSkipped=%d, want 3/3/2", statefulCount, len(got), noopSkipped)
	}

	                                                                                                   
	                                                        
	dupRoundTrip := []KVUpdate{
		{Key: bal2, Value: []byte("v2"), HasOldValue: true, OldExists: true, OldValue: []byte("v1"), OldValueAuthoritative: true},
		{Key: rent1, Value: []byte("temp"), HasOldValue: true, OldExists: false, OldValueAuthoritative: true},
		{Key: bal2, Value: []byte("v1"), HasOldValue: true, OldExists: true, OldValue: []byte("v2"), OldValueAuthoritative: true},
		{Key: rent1, Deleted: true, HasOldValue: true, OldExists: true, OldValue: []byte("temp"), OldValueAuthoritative: true},
	}
	gotDup, dupCount, dupSkipped, _, err := canonicalStateUpdates(dupRoundTrip)
	if err != nil {
		t.Fatalf("canonicalStateUpdates(dupRoundTrip) failed: %v", err)
	}
	if dupCount != 0 || len(gotDup) != 0 || dupSkipped != 2 {
		t.Fatalf("dupRoundTrip got stateful=%d len=%d skipped=%d, want 0/0/2", dupCount, len(gotDup), dupSkipped)
	}

	                                                                                       
	unregNoop := []KVUpdate{{
		Key:                   "unregistered_prefix_noop",
		Deleted:               true,
		HasOldValue:           true,
		OldExists:             false,
		OldValueAuthoritative: true,
	}}
	if _, _, _, _, err := canonicalStateUpdates(unregNoop); err == nil {
		t.Fatal("expected fail-closed error for unregistered prefix noop")
	}

	                                                                                                 
	                                                                                           
	                                                                        
	dbPruned, err := New(testPebbleConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer dbPruned.Close()

	dbRef, err := New(testPebbleConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer dbRef.Close()

	const (
		realChangeN = 25000
		sameWriteN  = 25000
		transientN  = 25000
		realDelN    = 20000
	)
	seed := make([]KVUpdate, 0, realChangeN+sameWriteN+realDelN)
	for i := 0; i < realChangeN; i++ {
		seed = append(seed, KVUpdate{
			Key:   keys.KeyBalance(fmt.Sprintf("0x%040x", i+1), "FB"),
			Value: []byte(fmt.Sprintf("seed-chg-%d", i)),
		})
	}
	for i := 0; i < sameWriteN; i++ {
		seed = append(seed, KVUpdate{
			Key:   keys.KeyAccount(fmt.Sprintf("0x%040x", i+1)),
			Value: []byte(fmt.Sprintf("seed-same-%d", i)),
		})
	}
	for i := 0; i < realDelN; i++ {
		seed = append(seed, KVUpdate{
			Key:   keys.KeyFutureOrderState(fmt.Sprintf("ord-%06d", i)),
			Value: []byte(fmt.Sprintf("seed-del-%d", i)),
		})
	}
	if err := dbPruned.ApplyAccountUpdate(1, seed...); err != nil {
		t.Fatalf("seed pruned db failed: %v", err)
	}
	if err := dbRef.ApplyAccountUpdate(1, seed...); err != nil {
		t.Fatalf("seed ref db failed: %v", err)
	}
	requireLiveMatchesStore(t, dbPruned)
	requireLiveMatchesStore(t, dbRef)

	authBatch := make([]KVUpdate, 0, realChangeN+sameWriteN+transientN+realDelN)
	refBatch := make([]KVUpdate, 0, len(authBatch))
	for i := 0; i < realChangeN; i++ {
		u := KVUpdate{
			Key:                   keys.KeyBalance(fmt.Sprintf("0x%040x", i+1), "FB"),
			Value:                 []byte(fmt.Sprintf("next-chg-%d", i)),
			OldValue:              []byte(fmt.Sprintf("seed-chg-%d", i)),
			OldExists:             true,
			HasOldValue:           true,
			OldValueAuthoritative: true,
		}
		authBatch = append(authBatch, u)
		u.OldValueAuthoritative = false
		refBatch = append(refBatch, u)
	}
	for i := 0; i < sameWriteN; i++ {
		v := []byte(fmt.Sprintf("seed-same-%d", i))
		u := KVUpdate{
			Key:                   keys.KeyAccount(fmt.Sprintf("0x%040x", i+1)),
			Value:                 v,
			OldValue:              v,
			OldExists:             true,
			HasOldValue:           true,
			OldValueAuthoritative: true,
		}
		authBatch = append(authBatch, u)
		u.OldValueAuthoritative = false
		refBatch = append(refBatch, u)
	}
	for i := 0; i < transientN; i++ {
		u := KVUpdate{
			Key:                   keys.KeyRentState(fmt.Sprintf("0x%040x", i+1)),
			Deleted:               true,
			OldExists:             false,
			HasOldValue:           true,
			OldValueAuthoritative: true,
		}
		authBatch = append(authBatch, u)
		u.OldValueAuthoritative = false
		refBatch = append(refBatch, u)
	}
	for i := 0; i < realDelN; i++ {
		u := KVUpdate{
			Key:                   keys.KeyFutureOrderState(fmt.Sprintf("ord-%06d", i)),
			Deleted:               true,
			OldValue:              []byte(fmt.Sprintf("seed-del-%d", i)),
			OldExists:             true,
			HasOldValue:           true,
			OldValueAuthoritative: true,
		}
		authBatch = append(authBatch, u)
		u.OldValueAuthoritative = false
		refBatch = append(refBatch, u)
	}

	_, effCount, skippedCount, _, err := canonicalStateUpdates(authBatch)
	if err != nil {
		t.Fatalf("canonicalStateUpdates(95k) failed: %v", err)
	}
	if effCount != realChangeN+realDelN || skippedCount != sameWriteN+transientN {
		t.Fatalf("95k pruning counts got eff=%d skipped=%d, want eff=%d skipped=%d",
			effCount, skippedCount, realChangeN+realDelN, sameWriteN+transientN)
	}

	tPruned := time.Now()
	if err := dbPruned.ApplyAccountUpdate(2, authBatch...); err != nil {
		t.Fatalf("ApplyAccountUpdate pruned failed: %v", err)
	}
	dPruned := time.Since(tPruned)

	tRef := time.Now()
	if err := dbRef.ApplyAccountUpdate(2, refBatch...); err != nil {
		t.Fatalf("ApplyAccountUpdate ref failed: %v", err)
	}
	dRef := time.Since(tRef)

	rootPruned := dbPruned.GetLiveFingerprintBytes()
	rootRef := dbRef.GetLiveFingerprintBytes()
	if !bytes.Equal(rootPruned, rootRef) {
		t.Fatalf("StateFingerprint mismatch between pruned (%x) and unpruned ref (%x)", rootPruned[:8], rootRef[:8])
	}
	requireLiveMatchesStore(t, dbPruned)
	requireLiveMatchesStore(t, dbRef)

	                                                                                                          
	                                                               
	delKey := keys.KeyAccount(fmt.Sprintf("0x%040x", 1))
	if err := dbPruned.ApplyAccountUpdate(3, KVUpdate{
		Key:                   delKey,
		Deleted:               true,
		OldExists:             false,
		HasOldValue:           true,
		OldValueAuthoritative: false,
	}); err != nil {
		t.Fatalf("ApplyAccountUpdate non-auth del failed: %v", err)
	}
	requireStoreKeyMissing(t, dbPruned, delKey)
	requireLiveMatchesStore(t, dbPruned)

	t.Logf("95k real Pebble ApplyAccountUpdate: pruned=%s (eff=%d skipped=%d) vs unpruned=%s", dPruned, effCount, skippedCount, dRef)
}
