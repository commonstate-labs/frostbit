package indexdb

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"dex/assetid"
	"dex/keys"
	"dex/pb"
	"dex/queryevents"
	"github.com/stretchr/testify/require"
)

func TestNotificationsBoundedAtomicReplayAndMigration(t *testing.T) {
	for _, count := range []int{99, 100, 101, 5000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			idb := newReadModelTestDB(t)
			require.NoError(t, idb.EnableNotifications())
			block := readModelTestBlock(1, "notifications-1", "genesis")
			for i := 0; i < count; i++ {
				block.Body = append(block.Body, activityTransfer(fmt.Sprintf("tx-%d", i), "alice", "bob", assetid.FB, pb.Status_SUCCEED))
			}
			model := sealedReadModel(t, block)
			started := time.Now()
			require.NoError(t, idb.IndexBlockWithReadModel(block, model))
			elapsed := time.Since(started)
			require.NoError(t, idb.IndexBlockWithReadModel(block, model))
			page, err := idb.GetNotifications("bob", "TRANSFER_IN", "", 50, 0, false)
			require.NoError(t, err)
			require.Equal(t, min(count, 100), page.Total)
			require.Equal(t, uint64(count), page.Groups[0].Last)
			second, err := idb.GetNotifications("bob", "TRANSFER_IN", page.NextCursor, 100, 0, false)
			require.NoError(t, err)
			require.Equal(t, min(count, 100)-50, len(second.Items))
			require.NotEqual(t, page.Items[49].Key, second.Items[0].Key)
			rows, err := idb.ScanPrefix(keys.KeyUserActivityFamilyPrefix(), 100000)
			require.NoError(t, err)
			require.Empty(t, rows)
			stored, err := idb.ScanPrefix(notificationNamespace, 100000)
			require.NoError(t, err)
			require.Len(t, stored, 2*min(count, NotificationLimit)+6)
			bytes := 0
			for _, v := range stored {
				bytes += len(v.Value)
			}
			require.Less(t, bytes, 120000)
			raw, err := idb.Get(KeyHeightManifest(1))
			require.NoError(t, err)
			var m heightManifest
			require.NoError(t, json.Unmarshal([]byte(raw), &m))
			for _, key := range m.Keys {
				require.False(t, notificationSourceKey(key))
			}
			require.NoError(t, idb.EnableNotifications())
			again, err := idb.GetNotifications("bob", "TRANSFER_IN", "", 100, 0, false)
			require.NoError(t, err)
			require.Equal(t, uint64(count), again.Groups[0].Last)
			t.Logf("tx=%d elapsed=%s messageKeys=%d messageValueBytes=%d", count, elapsed, len(stored), bytes)
		})
	}
	                                                                            
	                                                                          
	idb := newReadModelTestDB(t)
	for h := uint64(1); h <= 105; h++ {
		b := readModelTestBlock(h, fmt.Sprintf("old-%d", h), fmt.Sprintf("old-%d", h-1))
		b.Body = []*pb.AnyTx{activityTransfer(fmt.Sprint(h), "alice", "bob", assetid.FB, pb.Status_SUCCEED)}
		require.NoError(t, idb.IndexBlock(b))
	}
	require.NoError(t, idb.EnableNotifications())
	require.NoError(t, idb.EnableNotifications())
	page, err := idb.GetNotifications("bob", "TRANSFER_IN", "", 100, 0, false)
	require.NoError(t, err)
	require.Equal(t, 100, len(page.Items))
	require.Equal(t, uint64(105), page.Groups[0].Last)
	rows, err := idb.ScanPrefix(keys.KeyUserActivityFamilyPrefix(), 10000)
	require.NoError(t, err)
	require.Empty(t, rows)
	for h := uint64(1); h <= 105; h++ {
		raw, err := idb.Get(KeyHeightManifest(h))
		require.NoError(t, err)
		var m heightManifest
		require.NoError(t, json.Unmarshal([]byte(raw), &m))
		for _, key := range m.Keys {
			require.False(t, notificationSourceKey(key))
		}
	}
}

func TestNotificationSlotMigrationPreservesIdentity(t *testing.T) {
	idb := newReadModelTestDB(t)
	bucket := notificationBucket{Last: 125}
	for seq := uint64(26); seq <= 125; seq++ {
		bucket.Items = append(bucket.Items, Notification{Key: fmt.Sprint("stable-", seq), Seq: seq,
			Record: queryevents.Event{Owner: "alice", Kind: "TRANSFER_IN", Height: seq, Amount: "1", Token: assetid.FB}})
	}
	raw, err := json.Marshal(bucket)
	require.NoError(t, err)
	require.NoError(t, idb.Set(notificationBucketKey("alice", "TRANSFER_IN"), string(raw)))
	require.NoError(t, idb.Set(notificationNetworkKey, "same-network"))
	for i := 0; i < 2; i++ {
		require.NoError(t, idb.EnableNotifications())
		page, err := idb.GetNotifications("alice", "TRANSFER_IN", "", 100, 0, false)
		require.NoError(t, err)
		require.Equal(t, "same-network", page.NetworkID)
		require.Len(t, page.Items, 100)
		require.Equal(t, uint64(26), page.Groups[0].First)
		for j, n := range page.Items {
			require.Equal(t, uint64(125-j), n.Seq)
			require.Equal(t, fmt.Sprint("stable-", 125-j), n.Key)
		}
	}
	batch := idb.NewBatch()
	defer batch.Close()
	require.NoError(t, idb.appendNotifications(batch, []Notification{{Key: "new-126", Record: queryevents.Event{Owner: "alice", Kind: "TRANSFER_IN", Height: 126}}}))
	require.NoError(t, batch.Commit())
	page, err := idb.GetNotifications("alice", "TRANSFER_IN", "", 100, 0, false)
	require.NoError(t, err)
	require.Len(t, page.Items, 100)
	require.Equal(t, uint64(27), page.Groups[0].First)
	require.Equal(t, "new-126", page.Items[0].Key)
	rows, err := idb.ScanPrefix(notificationRowsPrefix("alice"), 1000)
	require.NoError(t, err)
	require.Len(t, rows, 100)
	                                                          
	require.NoError(t, idb.Set(notificationSlotKey("alice", "TRANSFER_IN", 126), "not-json"))
	catalog, err := idb.GetNotifications("alice", "", "", 100, 0, true)
	require.NoError(t, err)
	require.Empty(t, catalog.Items)
	require.Equal(t, uint64(126), catalog.Groups[0].Last)
}

func TestNotificationFanoutWritesOnlyChangedSlots(t *testing.T) {
	for _, count := range []int{255, 256, 257, 5000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			idb := newReadModelTestDB(t)
			require.NoError(t, idb.EnableNotifications())
			incoming := make([]Notification, 0, count)
			                                                                    
			for i := 0; i < count; i++ {
				owner := fmt.Sprintf("0x%040x", i+1)
				seed := make([]Notification, 100)
				for j := range seed {
					seed[j] = Notification{Key: fmt.Sprintf("%064x", j+1), Record: queryevents.Event{Owner: owner, Kind: "TRANSFER_IN", Height: uint64(j + 1), Amount: "1", Token: assetid.FB}}
				}
				batch := idb.NewBatch()
				require.NoError(t, idb.appendNotifications(batch, seed))
				require.NoError(t, batch.Commit())
				require.NoError(t, batch.Close())
				incoming = append(incoming, Notification{Key: "next", Record: queryevents.Event{Owner: owner, Kind: "TRANSFER_IN", Height: 101, Amount: "1", Token: assetid.FB}})
			}
			batch := idb.NewBatch()
			defer batch.Close()
			started := time.Now()
			require.NoError(t, idb.appendNotifications(batch, incoming))
			                                                                  
			                                                                   
			require.Equal(t, uint32(count*2), batch.batch.Count())
			bytes := len(batch.batch.Repr())
			require.Less(t, bytes, count*1024)
			require.NoError(t, batch.Commit())
			t.Logf("owners=%d retained=%d writes=%d batchBytes=%d appendCommit=%s", count, count*100, batch.batch.Count(), bytes, time.Since(started))
			page, err := idb.GetNotifications(incoming[count-1].Record.Owner, "TRANSFER_IN", "", 100, 0, false)
			require.NoError(t, err)
			require.Len(t, page.Items, 100)
			require.Equal(t, uint64(2), page.Groups[0].First)
			require.Equal(t, uint64(101), page.Groups[0].Last)
		})
	}
}

func TestNotificationReceiptFactsAndKinds(t *testing.T) {
	idb := newReadModelTestDB(t)
	require.NoError(t, idb.EnableNotifications())
	block := readModelTestBlock(1, "facts-1", "genesis")
	block.Body = []*pb.AnyTx{
		activityTransfer("failed", "alice", "bob", assetid.FB, pb.Status_SUCCEED),
		{Content: &pb.AnyTx_IssueTokenTx{IssueTokenTx: &pb.IssueTokenTx{Base: &pb.BaseMessage{TxId: "issued", FromAddress: "alice", Status: pb.Status_SUCCEED}, TotalSupply: "100"}}},
		{Content: &pb.AnyTx_WitnessStakeTx{WitnessStakeTx: &pb.WitnessStakeTx{Base: &pb.BaseMessage{TxId: "exit", FromAddress: "alice", Status: pb.Status_SUCCEED}, Op: pb.OrderOp_REMOVE}}},
	}
	receipt, _ := json.Marshal(queryevents.Receipt{TxID: "failed", Status: "FAILED", Fee: "1000", Error: "insufficient balance"})
	model := sealedReadModel(t, block, readModelPut(0, queryevents.ReceiptPrefix+"0", receipt, pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED))
	require.NoError(t, idb.IndexBlockWithReadModel(block, model))
	page, err := idb.GetNotifications("alice", "", "", 100, 0, false)
	require.NoError(t, err)
	kinds := map[string]Notification{}
	for _, n := range page.Items {
		kinds[n.Record.Kind] = n
	}
	require.Len(t, kinds, 4)
	require.Equal(t, "1000", kinds["FEE_PAID"].Record.Amount)
	require.Equal(t, "insufficient balance", kinds["TX_FAILED"].Record.Note)
	require.Contains(t, kinds, "TOKEN_ISSUED")
	require.Contains(t, kinds, "WITNESS_EXIT_REQUESTED")
	require.NotContains(t, kinds, "TRANSFER_OUT")
	page, err = idb.GetNotifications("bob", "", "", 100, 0, false)
	require.NoError(t, err)
	require.Empty(t, page.Items)
	raw, err := idb.Get(queryevents.ReceiptPrefix + "0")
	require.NoError(t, err)
	require.Empty(t, raw)
}

func TestEmptyNotificationPageDisclosesPartialHistoryBase(t *testing.T) {
	idb := newReadModelTestDB(t)
	require.NoError(t, idb.EnableNotifications())
	require.NoError(t, idb.SetPartialHistoryBase(181, "missing prefix"))
	page, err := idb.GetNotifications("alice", "", "", 50, 0, false)
	require.NoError(t, err)
	require.True(t, page.Partial)
	require.Equal(t, uint64(181), page.CompleteFromHeight)
	require.Empty(t, page.Items)
}

func TestNotificationsCapAcrossBlocksAndKinds(t *testing.T) {
	idb := newReadModelTestDB(t)
	require.NoError(t, idb.EnableNotifications())
	for h := uint64(1); h <= 105; h++ {
		block := readModelTestBlock(h, fmt.Sprintf("n-%d", h), fmt.Sprintf("n-%d", h-1))
		block.Body = []*pb.AnyTx{activityTransfer(fmt.Sprint(h), "alice", "bob", assetid.FB, pb.Status_SUCCEED)}
		data, _ := json.Marshal(queryevents.Event{Kind: "RENT_PAID", Height: h, Token: assetid.FB, Amount: "100"})
		model := sealedReadModel(t, block, readModelPut(0, keys.KeyUserActivity("alice", h, 0), data, pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED))
		require.NoError(t, idb.IndexBlockWithReadModel(block, model))
	}
	page, err := idb.GetNotifications("alice", "", "", 500, 0, false)
	require.NoError(t, err)
	require.Len(t, page.Items, 200)
	require.Len(t, page.Groups, 2)
	for _, g := range page.Groups {
		require.Equal(t, uint64(6), g.First)
		require.Equal(t, uint64(105), g.Last)
	}
}

func TestNotificationsKeepMakerRebatesAndSkipReferralPayouts(t *testing.T) {
	idb := newReadModelTestDB(t)
	require.NoError(t, idb.EnableNotifications())

	batch := idb.NewBatch()
	events := []Notification{
		{Key: "k-spot", Record: queryevents.Event{Owner: "maker", Kind: "spot_trade_maker_rebate", Height: 1, Amount: "40000"}},
		{Key: "k-fut", Record: queryevents.Event{Owner: "maker", Kind: "future_maker_rebate", Height: 1, Amount: "30000"}},
		{Key: "k-fee", Record: queryevents.Event{Owner: "maker", Kind: "future_taker_fee", Height: 1, Amount: "50000"}},
		{Key: "k-bind", Record: queryevents.Event{Owner: "maker", Kind: "INVITER_BOUND", Height: 1}},
		{Key: "k-ref1", Record: queryevents.Event{Owner: "referrer", Kind: "future_referrer_rebate", Height: 1, Amount: "10000"}},
		{Key: "k-ref2", Record: queryevents.Event{Owner: "referrer", Kind: "referral_bonus", Height: 1, Amount: "10000"}},
	}
	for i := 0; i < 150; i++ {
		events = append(events, Notification{Key: fmt.Sprintf("burst-%d", i), Record: queryevents.Event{Owner: "maker", Kind: "spot_trade_maker_rebate", Height: 2, Amount: "400"}})
	}
	require.NoError(t, idb.appendNotifications(batch, events))
	require.NoError(t, batch.Commit())

	catalog, err := idb.GetNotifications("maker", "", "", 10, 0, true)
	require.NoError(t, err)
	gotKinds := map[string]uint64{}
	for _, g := range catalog.Groups {
		gotKinds[g.Kind] = g.Last
	}
	require.Equal(t, uint64(151), gotKinds["spot_trade_maker_rebate"])
	require.Equal(t, uint64(1), gotKinds["future_maker_rebate"])
	require.Equal(t, uint64(1), gotKinds["future_taker_fee"])
	require.Equal(t, uint64(1), gotKinds["INVITER_BOUND"])

	spotPage, err := idb.GetNotifications("maker", "spot_trade_maker_rebate", "", 200, 0, false)
	require.NoError(t, err)
	require.Len(t, spotPage.Items, NotificationLimit)

	futPage, err := idb.GetNotifications("maker", "future_maker_rebate", "", 10, 0, false)
	require.NoError(t, err)
	require.Len(t, futPage.Items, 1)
	require.Equal(t, "30000", futPage.Items[0].Record.Amount)

	refPage, err := idb.GetNotifications("referrer", "", "", 10, 0, true)
	require.NoError(t, err)
	require.Empty(t, refPage.Groups)
	require.Empty(t, refPage.Items)
}
