package indexdb

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"dex/pb"

	"github.com/cockroachdb/pebble"
)

type countedRecentTxReader struct {
	*pebble.Snapshot
	gets, detailGets, iterators int
	iterator                    *pebble.Iterator
	stats                       pebble.IteratorStats
}

func (r *countedRecentTxReader) Get(key []byte) ([]byte, io.Closer, error) {
	r.gets++
	if strings.HasPrefix(string(key), "tx_detail_") {
		r.detailGets++
		if r.iterator != nil {
			r.stats = r.iterator.Stats()
		}
	}
	return r.Snapshot.Get(key)
}

func (r *countedRecentTxReader) NewIter(opts *pebble.IterOptions) (*pebble.Iterator, error) {
	r.iterators++
	iter, err := r.Snapshot.NewIter(opts)
	r.iterator = iter
	return iter, err
}

func newRecentQueryDB(t *testing.T) *IndexDB {
	t.Helper()
	idb, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idb.Close() })
	return idb
}

func indexRecentQueryBlock(t *testing.T, idb *IndexDB, height uint64, txs ...*pb.AnyTx) {
	t.Helper()
	if err := idb.IndexBlock(&pb.Block{Header: &pb.BlockHeader{Height: height}, Body: txs}); err != nil {
		t.Fatal(err)
	}
}

func countedRecentQuery(t *testing.T, idb *IndexDB, txType string, count int) ([]*TxRecord, uint64, *countedRecentTxReader) {
	t.Helper()
	r := &countedRecentTxReader{Snapshot: idb.db.NewSnapshot()}
	defer r.Snapshot.Close()
	rows, height, err := recentTxsFromSnapshot(r, txType, count)
	if err != nil {
		t.Fatal(err)
	}
	return rows, height, r
}

func TestRecentTxSnapshotSparseHistoryHasPageSizedIO(t *testing.T) {
	idb := newRecentQueryDB(t)
	for i := 1; i <= 201; i++ {
		indexRecentQueryBlock(t, idb, uint64(i*2000), testTransferTx(fmt.Sprintf("sparse-%03d", i), "alice"))
	}
	if err := idb.SetSyncHeight(1_000_000); err != nil {
		t.Fatal(err)
	}
	if err := idb.db.Flush(); err != nil {
		t.Fatal(err)
	}
	for _, txType := range []string{"all", "Transaction"} {
		for _, count := range []int{0, 49, 50, 51, 199, 200, 201} {
			t.Run(fmt.Sprintf("%s/%d", txType, count), func(t *testing.T) {
				want := count
				if want == 0 {
					want = 50
				}
				if want > 200 {
					want = 200
				}
				started := time.Now()
				rows, height, work := countedRecentQuery(t, idb, txType, count)
				if height != 1_000_000 || len(rows) != want {
					t.Fatalf("height=%d rows=%d want height=1000000 rows=%d", height, len(rows), want)
				}
				for i, row := range rows {
					if row.TxID != fmt.Sprintf("sparse-%03d", 201-i) {
						t.Fatalf("row %d = %+v", i, row)
					}
				}
				if work.iterators != 1 || work.detailGets != want || work.gets != want+2 {
					t.Fatalf("unbounded read work: %+v", work)
				}
				seeks := work.stats.ForwardSeekCount[pebble.InterfaceCall] + work.stats.ReverseSeekCount[pebble.InterfaceCall]
				steps := work.stats.ForwardStepCount[pebble.InterfaceCall] + work.stats.ReverseStepCount[pebble.InterfaceCall]
				if seeks != 1 || steps != want-1 {
					t.Fatalf("iterator seeks=%d steps=%d want 1/%d", seeks, steps, want-1)
				}
				t.Logf("tip=1000000 hits=%d iterators=%d metadataGets=2 detailGets=%d seek=%d steps=%d elapsed=%s", len(rows), work.iterators, work.detailGets, seeks, steps, time.Since(started))
			})
		}
	}
}

func TestRecentTxSnapshotRespectsBothHeightBounds(t *testing.T) {
	idb := newRecentQueryDB(t)
	for h := uint64(1); h <= 4; h++ {
		indexRecentQueryBlock(t, idb, h, testTransferTx(fmt.Sprintf("transfer-%d", h), "alice"), testWitnessRequestTx(fmt.Sprintf("witness-%d", h), "bob"))
	}
	if err := idb.SetPartialHistoryBase(2, "test retained history"); err != nil {
		t.Fatal(err)
	}
	                                                                         
	                                                                      
	if err := idb.SetSyncHeight(3); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"all", "Transaction", "WitnessRequest"} {
		rows, height, err := idb.GetRecentTxsWithHeight(typ, 200)
		if err != nil || height != 3 {
			t.Fatalf("%s height=%d err=%v", typ, height, err)
		}
		want := 2
		if typ == "all" {
			want = 4
		}
		if len(rows) != want {
			t.Fatalf("%s rows=%+v", typ, rows)
		}
		for i, row := range rows {
			if row.Height < 2 || row.Height > 3 || (typ != "all" && row.TxType != typ) {
				t.Fatalf("%s row outside bounds: %+v", typ, row)
			}
			if i > 0 && (rows[i-1].Height < row.Height || (rows[i-1].Height == row.Height && rows[i-1].TxIndex <= row.TxIndex)) {
				t.Fatalf("wrong descending order: %+v", rows)
			}
		}
	}
}

func TestRecentTxSnapshotShortPagesOnlyWhenHistoryIsExhausted(t *testing.T) {
	for _, total := range []int{49, 50, 51, 199, 200, 201} {
		t.Run(fmt.Sprint(total), func(t *testing.T) {
			idb := newRecentQueryDB(t)
			txs := make([]*pb.AnyTx, total)
			for i := range txs {
				txs[i] = testTransferTx(fmt.Sprintf("boundary-%03d", i), "alice")
			}
			indexRecentQueryBlock(t, idb, 1, txs...)
			for _, typ := range []string{"all", "Transaction"} {
				for _, count := range []int{50, 200} {
					want := min(total, count)
					rows, _, work := countedRecentQuery(t, idb, typ, count)
					if len(rows) != want || work.detailGets != want || work.iterators != 1 {
						t.Fatalf("%s count=%d total=%d rows=%d work=%+v", typ, count, total, len(rows), work)
					}
					if rows[0].TxIndex != total-1 || rows[want-1].TxIndex != total-want {
						t.Fatalf("wrong page endpoints: first=%+v last=%+v", rows[0], rows[want-1])
					}
				}
			}
		})
	}
}

func TestRecentTxSnapshotKeepsAtomicViewAcrossCommitAndRetention(t *testing.T) {
	idb := newRecentQueryDB(t)
	indexRecentQueryBlock(t, idb, 1, testTransferTx("snapshot-old", "alice"))
	snapshot := idb.db.NewSnapshot()
	defer snapshot.Close()
	indexRecentQueryBlock(t, idb, 2, testTransferTx("snapshot-new", "alice"))
	if err := idb.PruneToKeepLimited(2, 1, 2); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"all", "Transaction"} {
		rows, height, err := recentTxsFromSnapshot(snapshot, typ, 50)
		if err != nil || height != 1 || len(rows) != 1 || rows[0].TxID != "snapshot-old" {
			t.Fatalf("snapshot mixed commit/retention: rows=%+v height=%d err=%v", rows, height, err)
		}
		rows, height, err = idb.GetRecentTxsWithHeight(typ, 50)
		if err != nil || height != 2 || len(rows) != 1 || rows[0].TxID != "snapshot-new" {
			t.Fatalf("new view missed commit/retention: rows=%+v height=%d err=%v", rows, height, err)
		}
	}
}

func TestRecentTxSnapshotPreservesOccurrencesButHydratesEachIDOnce(t *testing.T) {
	idb := newRecentQueryDB(t)
	indexRecentQueryBlock(t, idb, 1, testTransferTx("shared-id", "alice"))
	indexRecentQueryBlock(t, idb, 2, testTransferTx("shared-id", "alice"), testTransferTx("shared-id", "alice"))
	for _, typ := range []string{"all", "Transaction"} {
		rows, height, work := countedRecentQuery(t, idb, typ, 50)
		if height != 2 || len(rows) != 3 || work.detailGets != 1 || work.iterators != 1 {
			t.Fatalf("occurrences lost or detail read repeated: rows=%+v work=%+v", rows, work)
		}
		for i, want := range [][2]uint64{{2, 1}, {2, 0}, {1, 0}} {
			if rows[i].TxID != "shared-id" || rows[i].Height != want[0] || rows[i].TxIndex != int(want[1]) {
				t.Fatalf("occurrence %d = %+v", i, rows[i])
			}
		}
	}
}

func TestRecentTxSnapshotHighBlockAndTombstonesKeepReadBound(t *testing.T) {
	idb := newRecentQueryDB(t)
	for h := uint64(1); h <= 2; h++ {
		txs := make([]*pb.AnyTx, 5000)
		for i := range txs {
			txs[i] = testTransferTx(fmt.Sprintf("block-%d-tx-%04d", h, i), "alice")
		}
		indexRecentQueryBlock(t, idb, h, txs...)
	}
	if err := idb.db.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := idb.PruneToKeepLimited(2, 1, 2); err != nil {
		t.Fatal(err)
	}
	                                                                      
	                                                                          
	for _, typ := range []string{"all", "Transaction"} {
		started := time.Now()
		rows, _, work := countedRecentQuery(t, idb, typ, 201)
		if len(rows) != 200 || work.iterators != 1 || work.detailGets != 200 || work.gets != 202 {
			t.Fatalf("high-block work grew beyond page: rows=%d work=%+v", len(rows), work)
		}
		if rows[0].TxIndex != 4999 || rows[199].TxIndex != 4800 || rows[199].Height != 2 {
			t.Fatalf("wrong tail slots: first=%+v last=%+v", rows[0], rows[199])
		}
		internalSeeks := work.stats.ForwardSeekCount[pebble.InternalIterCall] + work.stats.ReverseSeekCount[pebble.InternalIterCall]
		internalSteps := work.stats.ForwardStepCount[pebble.InternalIterCall] + work.stats.ReverseStepCount[pebble.InternalIterCall]
		                                                                       
		                                                                    
		if internalSeeks > 2 || internalSteps > 2*len(rows)+2 {
			t.Fatalf("retention amplified internal scans: seeks=%d steps=%d", internalSeeks, internalSteps)
		}
		t.Logf("%s 5000 retained + 5000 pruned tx: rows=200 iterators=1 detailGets=200 internalSeeks=%d internalSteps=%d elapsed=%s", typ, internalSeeks, internalSteps, time.Since(started))
	}
}

func TestRecentTxSnapshotRejectsCorruptRowsInsteadOfSilentlyShortening(t *testing.T) {
	for _, corruption := range []string{"missing", "json", "id", "type"} {
		t.Run(corruption, func(t *testing.T) {
			idb := newRecentQueryDB(t)
			indexRecentQueryBlock(t, idb, 1, testTransferTx("corrupt", "alice"))
			var err error
			switch corruption {
			case "missing":
				err = idb.Delete(KeyTxDetail("corrupt"))
			case "json":
				err = idb.Set(KeyTxDetail("corrupt"), "{")
			case "id", "type":
				record := TxRecord{TxID: "corrupt", TxType: "Transaction"}
				if corruption == "id" {
					record.TxID = "different"
				} else {
					record.TxType = "Order"
				}
				raw, _ := json.Marshal(record)
				err = idb.Set(KeyTxDetail("corrupt"), string(raw))
			}
			if err != nil {
				t.Fatal(err)
			}
			if rows, _, err := idb.GetRecentTxsWithHeight("Transaction", 50); err == nil || rows != nil {
				t.Fatalf("corruption accepted as a short page: rows=%+v err=%v", rows, err)
			}
		})
	}
}
