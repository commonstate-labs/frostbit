package indexdb

import (
	"fmt"
	"strconv"
	"testing"

	"dex/pb"
	"dex/queryevents"
	"github.com/stretchr/testify/require"
)

                                                                             
                                                                             
                                                                                
func TestIndexReadsForMostlyNewKeys(t *testing.T) {
	dir := t.TempDir()
	idb, err := New(dir)
	require.NoError(t, err)
	seed := idb.NewBatch()
	for i := 0; i < 5000; i++ {
		id := fmt.Sprintf("existing-%d", i)
		require.NoError(t, seed.Set(KeyTxDetailRef(id), "2"))
		require.NoError(t, seed.Set(KeyTxDetail(id), "detail"))
		require.NoError(t, seed.Set(KeyAddressCount(id), "7"))
		require.NoError(t, seed.Set(notificationBucketKey(id, "TRANSFER_IN"), `{"last":7}`))
	}
	require.NoError(t, seed.Commit())
	require.NoError(t, seed.Close())
	require.NoError(t, idb.db.Flush())
	require.NoError(t, idb.Close())

	idb, err = New(dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, idb.Close()) })
	<-idb.presence.done
	require.True(t, idb.presence.ready.Load())
	for _, n := range []int{4999, 5000, 5001} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			txs := make([]*pb.AnyTx, n)
			increments := make(map[string]int, n)
			events := make([]Notification, n)
			for i := range txs {
				id := fmt.Sprintf("new-%d-%d", n, i)
				if i < 20 {
					id = fmt.Sprintf("existing-%d", i)
				}
				txs[i] = referenceTestTx(id)
				increments[id] = 1
				events[i] = Notification{Key: id, Record: queryevents.Event{Owner: id, Kind: "TRANSFER_IN"}}
			}
			refs, work, err := idb.readBlockTransactionReferences(txs)
			require.NoError(t, err)
			require.Equal(t, n, len(refs))
			require.Equal(t, transactionReference{raw: "2", hasDetail: true}, refs["existing-0"])
			b := idb.NewBatch()
			defer b.Close()
			require.NoError(t, idb.flushAddressIncrements(b, increments))
			require.NoError(t, idb.appendNotifications(b, events))
			require.LessOrEqual(t, work.Seeks, 50)                                      
			require.LessOrEqual(t, b.addressCountReads, 30)
			require.LessOrEqual(t, b.notificationGroupReads, 30)
			t.Logf("workset=%d ref_seeks=%d address_reads=%d message_group_reads=%d", n, work.Seeks, b.addressCountReads, b.notificationGroupReads)
		})
	}
}
