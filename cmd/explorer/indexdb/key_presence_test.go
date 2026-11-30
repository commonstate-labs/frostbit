package indexdb

import (
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"

	"github.com/cespare/xxhash/v2"
	"github.com/cockroachdb/pebble"
)

func TestIndexKeyPresenceReopenWithConcurrentSetsAndReset(t *testing.T) {
	dir := t.TempDir()
	newDB := func() *IndexDB {
		idb, err := New(dir)
		if err != nil {
			t.Fatal(err)
		}
		return idb
	}
	const rows = presenceSmallLimit + 1
	legacyKey := func(i int) string { return presencePrefixes[i%len(presencePrefixes)] + strconv.Itoa(i) }
	idb := newDB()
	batch := idb.NewBatch()
	for i := 0; i < rows; i++ {
		if err := batch.Set(legacyKey(i), "1"); err != nil {
			t.Fatal(err)
		}
	}
	if err := batch.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := batch.Close(); err != nil {
		t.Fatal(err)
	}
	if err := idb.db.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := idb.Close(); err != nil {
		t.Fatal(err)
	}

	idb = newDB()
	defer idb.Close()
	var workers sync.WaitGroup
	key := func(worker, i int) string {
		return presencePrefixes[i%len(presencePrefixes)] + fmt.Sprintf("new-%d-%d", worker, i)
	}
	for w := 0; w < 4; w++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			b := idb.NewBatch()
			defer b.Close()
			for i := 0; i < 100; i++ {
				var err error
				switch i % 3 {
				case 0:
					err = idb.Set(key(w, i), "new")
				case 1:
					err = b.Set(key(w, i), "new")
				case 2:
					err = b.SetBytes(key(w, i), []byte("new"))
				}
				if err != nil {
					t.Error(err)
					return
				}
			}
			if err := b.Commit(); err != nil {
				t.Error(err)
			}
		}()
	}
	workers.Wait()
	<-idb.presence.done
	if !idb.presence.ready.Load() || len(idb.presence.words)*8 != presenceBytes || idb.presence.small != nil {
		t.Fatal("historical keys did not promote the bounded filter")
	}
	for i := 0; i < rows; i++ {
		if !idb.mayHaveIndexKey(legacyKey(i)) {
			t.Fatalf("lost historical key %d", i)
		}
	}
	for w := 0; w < 4; w++ {
		for i := 0; i < 100; i++ {
			if !idb.mayHaveIndexKey(key(w, i)) {
				t.Fatalf("lost concurrent write %s", key(w, i))
			}
		}
	}

	batch = idb.NewBatch()
	defer batch.Close()
	afterReset := KeyTxDetailRef("staged-before-reset")
	if err := batch.Set(afterReset, "2"); err != nil {
		t.Fatal(err)
	}
	if err := idb.Reset(); err != nil {
		t.Fatal(err)
	}
	if err := batch.Commit(); err != nil {
		t.Fatal(err)
	}
	if raw, err := idb.Get(afterReset); err != nil || raw != "2" || !idb.mayHaveIndexKey(afterReset) {
		t.Fatal("lost staged write after reset", raw, err)
	}
	abandoned := idb.NewBatch()
	k := KeyAddressCount("abandoned")
	if err := abandoned.Set(k, "3"); err != nil {
		t.Fatal(err)
	}
	if err := abandoned.Close(); err != nil {
		t.Fatal(err)
	}
	if raw, err := idb.Get(k); err != nil || raw != "" {
		t.Fatal("uncommitted key became visible", raw, err)
	}
}

var errPresenceScan = errors.New("injected scan failure")

type failedPresenceReader struct {
	pebble.Reader
}

func (r failedPresenceReader) NewIter(opts *pebble.IterOptions) (*pebble.Iterator, error) {
	if string(opts.LowerBound) == presencePrefixes[1] {
		return nil, errPresenceScan
	}
	return r.Reader.NewIter(opts)
}

func TestIndexKeyPresencePartialScanUsesExactReads(t *testing.T) {
	base, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	for _, prefix := range presencePrefixes {
		if err := base.Set(prefix+"legacy", "1"); err != nil {
			t.Fatal(err)
		}
	}
	f := &indexKeyPresence{small: make(map[uint64]struct{})}
	if err := f.build(failedPresenceReader{base.db}); !errors.Is(err, errPresenceScan) {
		t.Fatal(err)
	}
	if len(f.small) != 1 || f.ready.Load() {
		t.Fatal("partial scan must never authorize negative results")
	}
	probe := &IndexDB{presence: f}
	for _, prefix := range presencePrefixes {
		if !probe.mayHaveIndexKey(prefix+"legacy") || !probe.mayHaveIndexKey(prefix+"absent") {
			t.Fatal("partial scan took a shortcut", prefix)
		}
	}
}

                                                                            
                                                                        
func TestIndexKeyPresenceProbeCostAt100MKeys(t *testing.T) {
	f := &indexKeyPresence{words: make([]uint64, 1<<13)}
	probe := &IndexDB{presence: f}
	f.ready.Store(true)
	const count = 100_000_000 / (presenceBytes / (8 << 13))
	for i := 0; i < count; i++ {
		f.recordHash(xxhash.Sum64String(KeyTxDetailRef(strconv.Itoa(i))))
	}
	var positives int
	for i := 0; i < 100_000; i++ {
		if probe.mayHaveIndexKey(KeyAddressCount(strconv.Itoa(i))) {
			positives++
		}
	}
	if positives > 1000 {
		t.Fatalf("absent inputs caused %d exact probes per 100000", positives)
	}
	t.Logf("100M equivalent keys at %d MiB: %d exact probes per 100000 absent keys", presenceBytes>>20, positives)
}
