package certchain

import (
	"dex/keys"
	"dex/utils"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cockroachdb/pebble"
)

type recoveryCertStore struct {
	*memoryCertStore
	getErrors, scanErrors map[string]error
	gets, scans, writes   int
}

func (s *recoveryCertStore) Get(key string) ([]byte, error) {
	s.gets++
	if err := s.getErrors[key]; err != nil {
		return nil, err
	}
	value, ok := s.items[key]
	if !ok {
		return nil, pebble.ErrNotFound
	}
	return append([]byte(nil), value...), nil
}
func (s *recoveryCertStore) Scan(prefix string) (map[string][]byte, error) {
	s.scans++
	if err := s.scanErrors[prefix]; err != nil {
		return nil, err
	}
	return s.memoryCertStore.Scan(prefix)
}
func (s *recoveryCertStore) EnqueueSet(key, value string) {
	s.writes++
	s.memoryCertStore.EnqueueSet(key, value)
}

func recoveryCertFixture(t *testing.T, count int) (*recoveryCertStore, *Tracker, []minerKey) {
	t.Helper()
	store := &recoveryCertStore{memoryCertStore: newMemoryCertStore(), getErrors: map[string]error{}, scanErrors: map[string]error{}}
	tracker := NewTracker(Config{CheckpointInterval: 5, Quorum: 0.667})
	tracker.SetStore(store)
	miners := makeMiners(t, 3)
	if err := tracker.UpdateMinerSet(minerSnapshots(t, miners)); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= count; i++ {
		h := uint64(i * 5)
		tracker.OnCheckpointExecuted(h, []byte(fmt.Sprintf("block-%d", h)), []byte(fmt.Sprintf("root-%d", h)), activeMinerSnapshots(t, miners))
	}
	store.gets, store.scans, store.writes = 0, 0, 0
	return store, tracker, miners
}

func certRecoverySnapshot(t *Tracker) string {
	data, _ := json.Marshal(struct {
		Prev, Genesis   map[uint32]*MinerSnapshot
		Pending         map[uint64]*pendingCert
		Last, Assembled uint64
	}{t.prevMinerSet, t.genesisMinerSet, t.pendingByHeight, t.lastCheckpoint, t.lastAssembledCert})
	return string(data)
}

func TestReloadFromDBCheckedCertFailuresHaveNoPublishedStateOrSideEffects(t *testing.T) {
	failure := errors.New("injected certificate store failure")
	var callbacks atomic.Int32
	for _, test := range []struct {
		name       string
		breakStore func(*recoveryCertStore)
	}{
		{"genesis_read", func(s *recoveryCertStore) { s.getErrors[keys.KeyCertMinerSet(0)] = failure }},
		{"genesis_decode", func(s *recoveryCertStore) { s.items[keys.KeyCertMinerSet(0)] = []byte{0xff} }},
		{"fallback_genesis_read", func(s *recoveryCertStore) {
			delete(s.items, keys.KeyCertMinerSet(0))
			s.getErrors[keys.KeyCertMinerSet(5)] = failure
		}},
		{"global_read", func(s *recoveryCertStore) { s.getErrors[keys.KeyCertGlobal()] = failure }},
		{"global_decode", func(s *recoveryCertStore) { s.items[keys.KeyCertGlobal()] = []byte{0xff} }},
		{"snapshot_read", func(s *recoveryCertStore) { s.getErrors[keys.KeyCertMinerSet(10)] = failure }},
		{"snapshot_decode", func(s *recoveryCertStore) { s.items[keys.KeyCertMinerSet(10)] = []byte{0xff} }},
		{"snapshot_required", func(s *recoveryCertStore) { delete(s.items, keys.KeyCertMinerSet(10)) }},
		{"certificate_read", func(s *recoveryCertStore) { s.getErrors[keys.KeyCertCertificate(10)] = failure }},
		{"certificate_decode", func(s *recoveryCertStore) { s.items[keys.KeyCertCertificate(10)] = []byte{0xff} }},
		{"pending_scan", func(s *recoveryCertStore) { s.scanErrors[keys.KeyCertPendingPrefix()] = failure }},
		{"pending_decode", func(s *recoveryCertStore) { s.items[keys.KeyCertPendingCheckpoint(5)] = []byte{0xff} }},
		{"signature_scan", func(s *recoveryCertStore) { s.scanErrors[keys.KeyCertSignaturePrefix(5)] = failure }},
		{"signature_decode", func(s *recoveryCertStore) { s.items[keys.KeyCertSignature(5, 0)] = []byte{0xff} }},
		{"late_legacy_read", func(s *recoveryCertStore) { s.getErrors[keys.KeyCertPending()] = failure }},
		{"late_legacy_decode", func(s *recoveryCertStore) { s.items[keys.KeyCertPending()] = []byte{0xff} }},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, source, miners := recoveryCertFixture(t, 2)
			                                                                  
			                                                                     
			for _, miner := range miners {
				sig, err := utils.BLSSignWithCache(miner.priv, string(source.pendingByHeight[5].Digest))
				if err != nil {
					t.Fatal(err)
				}
				store.EnqueueSet(keys.KeyCertSignature(5, miner.idx), string(sig))
			}
			tracker := NewTracker(source.cfg)
			if err := tracker.UpdateMinerSet(minerSnapshots(t, miners[:1])); err != nil {
				t.Fatal(err)
			}
			tracker.db = store
			tracker.localAddress = miners[0].addr
			tracker.onDigestReady = func(uint64, []byte, uint32, bool) { callbacks.Add(1) }
			before := certRecoverySnapshot(tracker)
			test.breakStore(store)
			store.writes = 0
			if err := tracker.ReloadFromDBChecked(); err == nil {
				t.Fatal("recovery swallowed storage failure")
			}
			if certRecoverySnapshot(tracker) != before {
				t.Fatal("failed recovery published incomplete certificate state")
			}
			if store.writes != 0 {
				t.Fatal("failed recovery assembled or backfilled persisted data")
			}
			                                                                        
			clean, _, _ := recoveryCertFixture(t, 2)
			tracker.db = clean
			if err := tracker.ReloadFromDBChecked(); err != nil {
				t.Fatal(err)
			}
			if tracker.lastCheckpoint != 10 || len(tracker.pendingByHeight) != 2 || clean.writes != 0 {
				t.Fatal("retry failed or performed business writes")
			}
		})
	}
	time.Sleep(20 * time.Millisecond)
	if callbacks.Load() != 0 {
		t.Fatal("checked recovery issued signature callbacks")
	}
}

func TestReloadFromDBCheckedCertSuccessDefersAssemblyAndSignsToNormalHooks(t *testing.T) {
	store, source, miners := recoveryCertFixture(t, 2)
	for _, miner := range miners {
		sig, err := utils.BLSSignWithCache(miner.priv, string(source.pendingByHeight[5].Digest))
		if err != nil {
			t.Fatal(err)
		}
		store.EnqueueSet(keys.KeyCertSignature(5, miner.idx), string(sig))
	}
	tracker := NewTracker(source.cfg)
	tracker.db = store
	requests := make(chan certSignRequest, 4)
	tracker.localAddress = miners[0].addr
	tracker.onDigestReady = func(h uint64, d []byte, i uint32, _ bool) { requests <- certSignRequest{h, d, i} }
	store.writes = 0
	if err := tracker.ReloadFromDBChecked(); err != nil {
		t.Fatal(err)
	}
	if store.writes != 0 || tracker.pendingByHeight[5] == nil || len(tracker.pendingByHeight[5].Signatures) != 3 {
		t.Fatal("recovery assembled or lost pending signatures")
	}
	select {
	case <-requests:
		t.Fatal("checked reload signed")
	case <-time.After(20 * time.Millisecond):
	}
	tracker.OnFinalizedHeight(11)
	if request := receiveCertSignRequest(t, requests); request.height != 10 {
		t.Fatalf("normal height hook did not resume pending signer: %+v", request)
	}
	                                                                        
	legacy := NewTracker(source.cfg)
	legacy.db = store
	legacy.ReloadFromDB()
	if _, ok := legacy.GetCertificate(5); !ok {
		t.Fatal("legacy immediate assembly behavior changed")
	}
}

func TestReloadFromDBCheckedCertLegitimateMissingAndFallbackHaveNoWrites(t *testing.T) {
	store, source, _ := recoveryCertFixture(t, 1)
	delete(store.items, keys.KeyCertMinerSet(0))
	tracker := NewTracker(source.cfg)
	tracker.db = store
	if err := tracker.ReloadFromDBChecked(); err != nil {
		t.Fatal(err)
	}
	if len(tracker.genesisMinerSet) != 3 || store.writes != 0 {
		t.Fatal("fallback genesis was not rebuilt without writes")
	}
	legacy := NewTracker(source.cfg)
	legacy.db = store
	legacy.ReloadFromDB()
	if certRecoverySnapshot(tracker) != certRecoverySnapshot(legacy) {
		t.Fatal("successful state differs from legacy reconstruction")
	}
	if _, ok := store.items[keys.KeyCertMinerSet(0)]; !ok {
		t.Fatal("legacy genesis backfill behavior changed")
	}
	empty := &recoveryCertStore{memoryCertStore: newMemoryCertStore(), getErrors: map[string]error{}, scanErrors: map[string]error{}}
	tracker.db = empty
	if err := tracker.ReloadFromDBChecked(); err != nil {
		t.Fatalf("legitimate empty store rejected: %v", err)
	}
	if len(tracker.pendingByHeight) != 0 || len(tracker.prevMinerSet) != 0 {
		t.Fatal("empty store did not clear obsolete state")
	}
}

func TestReloadFromDBCheckedCertReadWorkIsLinear(t *testing.T) {
	for _, count := range []int{19, 20, 21} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			store, source, _ := recoveryCertFixture(t, count)
			tracker := NewTracker(source.cfg)
			tracker.db = store
			if err := tracker.ReloadFromDBChecked(); err != nil {
				t.Fatal(err)
			}
			if store.gets != 6+2*count || store.scans != 1+count || store.writes != 0 {
				t.Fatalf("recovery amplification gets=%d scans=%d writes=%d", store.gets, store.scans, store.writes)
			}
			store.gets, store.scans = 0, 0
			tracker.OnFinalizedHeight(uint64(count*5 + 1))
			if store.gets != 0 || store.scans != 0 {
				t.Fatal("normal finalized hook gained DB reads")
			}
		})
	}
}
