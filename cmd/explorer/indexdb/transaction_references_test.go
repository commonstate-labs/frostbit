package indexdb

import (
	"crypto/sha256"
	"dex/pb"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/vfs"
)

func referenceTestTx(id string) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{Base: &pb.BaseMessage{TxId: id}}}}
}

func TestBlockTransactionReferencesBoundariesAndTombstones(t *testing.T) {
	for _, n := range []int{127, 128, 129, 4999, 5000, 5001} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			idb, err := New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer idb.Close()
			txs := make([]*pb.AnyTx, 0, n*2+2)
			for i := n - 1; i >= 0; i-- {
				id := fmt.Sprintf("tx-%06d", i)
				txs = append(txs, referenceTestTx(id), referenceTestTx(id))
				if i%3 == 0 {
					if err := idb.Set(KeyTxDetailRef(id), "2"); err != nil {
						t.Fatal(err)
					}
					if err := idb.Set(KeyTxDetail(id), "detail"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := idb.db.Flush(); err != nil {
				t.Fatal(err)
			}
			                                                                         
			if err := idb.Delete(KeyTxDetailRef("tx-000000")); err != nil {
				t.Fatal(err)
			}
			if err := idb.Delete(KeyTxDetail("tx-000003")); err != nil {
				t.Fatal(err)
			}
			txs = append(txs, nil, referenceTestTx(""))
			refs, work, err := idb.readBlockTransactionReferences(txs)
			if err != nil {
				t.Fatal(err)
			}
			shared := (n+2)/3 - 1                                  
			if len(refs) != n || work.Unique != n || work.Iterators != 2 || work.Seeks < 2*shared || work.Seeks > n+shared {
				t.Fatal(work, len(refs))
			}
			for i := 0; i < n; i++ {
				id := fmt.Sprintf("tx-%06d", i)
				raw, err := idb.Get(KeyTxDetailRef(id))
				if err != nil {
					t.Fatal(err)
				}
				if refs[id].raw != raw {
					t.Fatal("batch changed refcount", id)
				}
				wantDetail := i%3 == 0 && i != 0 && i != 3
				if refs[id].hasDetail != wantDetail {
					t.Fatal("batch ignored detail tombstone", id)
				}
			}
		})
	}
}

type referenceReadFS struct {
	vfs.FS
	reads atomic.Int64
}
type referenceReadFile struct {
	vfs.File
	reads *atomic.Int64
}

func (f *referenceReadFile) ReadAt(p []byte, off int64) (int, error) {
	f.reads.Add(1)
	return f.File.ReadAt(p, off)
}
func (fs *referenceReadFS) Open(name string, options ...vfs.OpenOption) (vfs.File, error) {
	f, e := fs.FS.Open(name, options...)
	if e != nil {
		return nil, e
	}
	return &referenceReadFile{File: f, reads: &fs.reads}, nil
}

                                                                          
                                                                      
func TestTransactionReferenceBatchReducesProductionSSTReads(t *testing.T) {
	for _, compacted := range []bool{false, true} {
		t.Run(fmt.Sprintf("compacted=%v", compacted), func(t *testing.T) { testTransactionReferenceSSTReads(t, compacted) })
	}
}

func testTransactionReferenceSSTReads(t *testing.T, compacted bool) {
	const historySize, incoming = 200000, 5000
	fs := &referenceReadFS{FS: vfs.Default}
	dir := filepath.Join(t.TempDir(), "index")
	open := func() *IndexDB {
		opts := newIndexDBOptions()
		opts.FS = fs
		opts.DisableAutomaticCompactions = true
		opts.Cache = pebble.NewCache(8 << 20)
		db, err := pebble.Open(dir, opts)
		opts.Cache.Unref()
		if err != nil {
			t.Fatal(err)
		}
		return &IndexDB{db: db, path: dir}
	}
	idb := open()
	for offset := 0; offset < historySize; offset += 25000 {
		b := idb.db.NewBatch()
		for i := offset; i < offset+25000; i++ {
			id := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("historical:%d", i))))
			if err := b.Set([]byte(KeyTxDetailRef(id)), []byte("1"), nil); err != nil {
				t.Fatal(err)
			}
		}
		if err := b.Commit(pebble.NoSync); err != nil {
			t.Fatal(err)
		}
		b.Close()
		if err := idb.db.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	if err := idb.db.Flush(); err != nil {
		t.Fatal(err)
	}
	if compacted {
		if err := idb.db.Compact([]byte(KeyTxDetailRef("")), prefixUpperBound([]byte(KeyTxDetailRef(""))), false); err != nil {
			t.Fatal(err)
		}
	}

	idb.Close()
	txs := make([]*pb.AnyTx, incoming)
	for i := range txs {
		txs[i] = referenceTestTx(fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("incoming:%d", i)))))
	}
	idb = open()
	fs.reads.Store(0)
	start := time.Now()
	for _, tx := range txs {
		raw, err := idb.Get(KeyTxDetailRef(tx.GetTxId()))
		if err != nil || raw != "" {
			t.Fatal(raw, err)
		}
	}
	pointDuration, pointReads := time.Since(start), fs.reads.Load()
	idb.Close()
	idb = open()
	defer idb.Close()
	fs.reads.Store(0)
	start = time.Now()
	refs, work, err := idb.readBlockTransactionReferences(txs)
	if err != nil {
		t.Fatal(err)
	}
	batchDuration, batchReads := time.Since(start), fs.reads.Load()
	if work.Unique != incoming || work.Seeks != incoming || work.Iterators != 1 || len(refs) != incoming {
		t.Fatal(work)
	}
	for _, r := range refs {
		if r.raw != "" || r.hasDetail {
			t.Fatal("invented prior transaction")
		}
	}
	t.Logf("history=%d incoming=%d: random Get reads=%d duration=%s; sorted iterator reads=%d duration=%s; seeks=%d iterators=%d; StateDB IO=0", historySize, incoming, pointReads, pointDuration, batchReads, batchDuration, work.Seeks, work.Iterators)
	if pointReads == 0 || batchReads > pointReads || (!compacted && batchReads*10 >= pointReads*9) {
		t.Fatalf("no meaningful physical read reduction: random=%d ordered=%d", pointReads, batchReads)
	}
	                                                                          
	                                                                    
	fs.reads.Store(0)
	if err := idb.IndexBlock(&pb.Block{Header: &pb.BlockHeader{Height: 1}, BlockHash: "reference-io-block", Body: txs}); err != nil {
		t.Fatal(err)
	}
	productionReads := fs.reads.Load()
	if productionReads > pointReads || (!compacted && productionReads*10 >= pointReads*9) {
		t.Fatalf("production path bypassed batch: reads=%d baseline=%d", productionReads, pointReads)
	}
	t.Logf("production IndexBlock: %d tx, physical reads=%d (baseline ref reads alone=%d)", incoming, productionReads, pointReads)
}
