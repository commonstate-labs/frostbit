package indexdb

import (
	"errors"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/cockroachdb/pebble"
)

const (
	presenceBytes      = 128 << 20
	presenceSmallLimit = 8192
	presenceProbes     = 6
)

var presencePrefixes = [...]string{KeyTxDetailRef(""), KeyAddressCount(""), notificationNamespace + "group/"}

func tracksPresence(key string) bool {
	if len(key) == 0 {
		return false
	}
	switch key[0] {
	case 't':
		return strings.HasPrefix(key, presencePrefixes[0])
	case 'a':
		return strings.HasPrefix(key, presencePrefixes[1])
	case 'e':
		return strings.HasPrefix(key, presencePrefixes[2])
	}
	return false
}

                                                                           
                                                                          
                                                                               
                                                                           
                                                                            
type indexKeyPresence struct {
	mu     sync.RWMutex
	small  map[uint64]struct{}
	words  []uint64
	ready  atomic.Bool
	cancel atomic.Bool
	done   chan struct{}
}

func startIndexKeyPresence(db *pebble.DB) *indexKeyPresence {
	f := &indexKeyPresence{small: make(map[uint64]struct{}), done: make(chan struct{})}
	snapshot := db.NewSnapshot()
	go func() {
		defer close(f.done)
		defer snapshot.Close()
		if err := f.build(snapshot); err != nil {
			log.Printf("[IndexKeyPresence] exact reads retained: %v", err)
		}
	}()
	return f
}

func (f *indexKeyPresence) build(snapshot pebble.Reader) error {
	start := time.Now()
	var counts [len(presencePrefixes)]int
	for i, prefix := range presencePrefixes {
		iter, err := snapshot.NewIter(&pebble.IterOptions{LowerBound: []byte(prefix), UpperBound: prefixUpperBound([]byte(prefix))})
		if err != nil {
			return err
		}
		for ok := iter.First(); ok && !f.cancel.Load(); ok = iter.Next() {
			f.recordHash(xxhash.Sum64(iter.Key()))
			counts[i]++
		}
		if err := errors.Join(iter.Error(), iter.Close()); err != nil {
			return err
		}
		if f.cancel.Load() {
			return nil
		}
	}
	f.ready.Store(true)
	if counts[0]+counts[1]+counts[2] > presenceSmallLimit {
		log.Printf("[IndexKeyPresence] ready refs=%d addresses=%d message_groups=%d build_ms=%d filter_bytes=%d", counts[0], counts[1], counts[2], time.Since(start).Milliseconds(), presenceBytes)
	}
	return nil
}

func (f *indexKeyPresence) stop() {
	if f != nil {
		f.cancel.Store(true)
		<-f.done
	}
}

func (f *indexKeyPresence) recordKey(key string) {
	if f != nil && tracksPresence(key) {
		f.recordHash(xxhash.Sum64String(key))
	}
}

func (f *indexKeyPresence) recordHash(hash uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.words == nil {
		f.small[hash] = struct{}{}
		if len(f.small) <= presenceSmallLimit {
			return
		}
		f.words = make([]uint64, presenceBytes/8)
		for existing := range f.small {
			f.setBits(existing)
		}
		f.small = nil
		return
	}
	f.setBits(hash)
}

                                                                            
                                                                             
func (f *indexKeyPresence) setBits(hash uint64) {
	step := (hash >> 32) | 1
	mask := uint64(len(f.words) - 1)
	for i := 0; i < presenceProbes; i++ {
		f.words[(hash>>6)&mask] |= uint64(1) << (hash & 63)
		hash += step
	}
}

func (idb *IndexDB) mayHaveIndexKey(key string) bool {
	f := idb.presence
	if f == nil || !f.ready.Load() || !tracksPresence(key) {
		return true
	}
	hash := xxhash.Sum64String(key)
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.words == nil {
		_, found := f.small[hash]
		return found
	}
	step := (hash >> 32) | 1
	mask := uint64(len(f.words) - 1)
	for i := 0; i < presenceProbes; i++ {
		if f.words[(hash>>6)&mask]&(uint64(1)<<(hash&63)) == 0 {
			return false
		}
		hash += step
	}
	return true
}
