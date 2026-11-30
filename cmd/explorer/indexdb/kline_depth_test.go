package indexdb

import (
	"dex/keys"
	"dex/pb"
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"testing"

	"google.golang.org/protobuf/proto"
)

func TestIndexBlockKLinesAndDirtySetConsistency(t *testing.T) {
	idb, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idb.Close() })

	const spotPair = "FB_ETH.USDT"
	const futPair = "BTC_ETH.USDT"

	type tradeSpec struct {
		market, pair, id, price, amount string
		height, seq                     uint64
	}
	blocks := []struct {
		height uint64
		owner  string
		trades []tradeSpec
	}{
		{
			height: 1, owner: "0x1111111111111111111111111111111111111111",
			trades: []tradeSpec{
				{market: KLineMarketSpot, pair: spotPair, id: "t1", price: "100", amount: "10", height: 1, seq: 1},
				{market: KLineMarketSpot, pair: spotPair, id: "t2", price: "120", amount: "5", height: 1, seq: 2},
				{market: KLineMarketFuture, pair: futPair, id: "liq_1", price: "500", amount: "3", height: 1, seq: 1},
			},
		},
		{
			height: 2, owner: "0x2222222222222222222222222222222222222222",
			trades: []tradeSpec{
				{market: KLineMarketSpot, pair: spotPair, id: "t3", price: "90", amount: "20", height: 2, seq: 1},
			},
		},
		{height: 3, owner: "0x2222222222222222222222222222222222222222"},
		{height: 4, owner: "0x2222222222222222222222222222222222222222"},
		{height: 5, owner: "0x2222222222222222222222222222222222222222"},
		{
			height: 6, owner: "0x3333333333333333333333333333333333333333",
			trades: []tradeSpec{
				{market: KLineMarketSpot, pair: spotPair, id: "t4", price: "150", amount: "7", height: 6, seq: 1},
			},
		},
	}

	var prevHash string
	for _, blk := range blocks {
		blockID := fmt.Sprintf("blk-%d", blk.height)
		block := &pb.Block{
			BlockHash: blockID,
			Header:    &pb.BlockHeader{Height: blk.height, PrevBlockHash: prevHash},
			Body: []*pb.AnyTx{{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
				Base: &pb.BaseMessage{TxId: fmt.Sprintf("tx-%d", blk.height), FromAddress: blk.owner, Status: pb.Status_SUCCEED},
				To:   "0x4444444444444444444444444444444444444444",
			}}}},
		}
		mutations := make([]*pb.ReadModelMutation, 0, len(blk.trades))
		for idx, tr := range blk.trades {
			raw, err := proto.Marshal(&pb.TradeRecord{
				TradeId: tr.id, Pair: tr.pair, Price: tr.price, Amount: tr.amount,
				Height: tr.height, Timestamp: strconv.FormatUint(tr.height*100+tr.seq, 10),
			})
			if err != nil {
				t.Fatal(err)
			}
			var key string
			if tr.market == KLineMarketSpot {
				key = keys.KeyTradeRecord(tr.pair, int64(tr.height*100+tr.seq), tr.id)
			} else {
				key = keys.KeyFutureTradeRecord(tr.pair, int64(tr.height*100+tr.seq), tr.id)
			}
			mutations = append(mutations, &pb.ReadModelMutation{
				Ordinal: uint32(idx), Key: key, Value: raw, Retention: pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED,
			})
		}
		model := &pb.BlockReadModel{
			SchemaVersion: pb.BlockReadModelSchemaVersion,
			Height:        blk.height,
			BlockId:       blockID,
			ParentId:      prevHash,
			Mutations:     mutations,
		}
		if err := pb.SealBlockReadModel(model); err != nil {
			t.Fatal(err)
		}
		dirty, err := idb.IndexBlockWithReadModelDirty(block, model, 0)
		if err != nil {
			t.Fatalf("index block %d: %v", blk.height, err)
		}
		if dirty == nil || dirty.Height != blk.height {
			t.Fatalf("unexpected dirty height: %+v", dirty)
		}
		if _, ok := dirty.Addresses[blk.owner]; !ok {
			t.Fatalf("dirty missing owner %s", blk.owner)
		}
		if len(blk.trades) > 0 {
			if _, ok := dirty.SpotPairs[spotPair]; !ok {
				t.Fatalf("dirty missing spot pair at block %d", blk.height)
			}
		} else if len(dirty.SpotPairs) != 0 {
			t.Fatalf("empty block %d unexpectedly dirtied spot pairs: %+v", blk.height, dirty.SpotPairs)
		}
		if blk.height == 1 {
			if _, ok := dirty.FuturePairs[futPair]; !ok {
				t.Fatalf("dirty missing future pair at block 1")
			}
		}
		prevHash = blockID
	}

	spotCandles, tip, ready, err := idb.GetKLines(KLineMarketSpot, spotPair, KLineBuckets, 10)
	if err != nil || !ready || tip != 6 {
		t.Fatalf("GetKLines spot ready=%v tip=%d err=%v", ready, tip, err)
	}
	                                                                                                                 
	                        
	b5 := spotCandles["5"]
	if len(b5) != 2 {
		t.Fatalf("bucket 5 len=%d, want 2: %+v", len(b5), b5)
	}
	if b5[0].StartHeight != 1 || b5[0].EndHeight != 5 || b5[0].Open != "100" || b5[0].High != "120" || b5[0].Low != "90" || b5[0].Close != "90" || b5[0].Volume != "35" || b5[0].Trades != 3 {
		t.Fatalf("bucket 5[0] mismatch: %+v", b5[0])
	}
	if b5[1].StartHeight != 6 || b5[1].Open != "150" || b5[1].Volume != "7" || b5[1].Trades != 1 {
		t.Fatalf("bucket 5[1] mismatch: %+v", b5[1])
	}

	                                 
	futCandles, _, futReady, err := idb.GetKLines(KLineMarketFuture, futPair, []uint64{1}, 10)
	if err != nil || !futReady || len(futCandles["1"]) != 1 || futCandles["1"][0].Liquidations != 1 {
		t.Fatalf("future kline liquidation mismatch: ready=%v err=%v rows=%+v", futReady, err, futCandles["1"])
	}
}

func TestIndexBlockKLinesObservedAtAndLegacyCompat(t *testing.T) {
	idb, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idb.Close() })

	var legacy KLineCandle
	if err := json.Unmarshal([]byte(`{"start_height":1,"end_height":5,"open":"10","high":"12","low":"9","close":"11","volume":"5","trades":1}`), &legacy); err != nil {
		t.Fatalf("legacy unmarshal: %v", err)
	}
	if legacy.StartTimeMs != 0 {
		t.Fatalf("legacy StartTimeMs=%d, want 0", legacy.StartTimeMs)
	}

	const pair = "FB_ETH.USDT"
	prev := ""
	for _, step := range []struct {
		height uint64
		tsMs   int64
		price  string
	}{
		{height: 1, tsMs: 0, price: "100"},
		{height: 2, tsMs: 1732350002000, price: "110"},
		{height: 3, tsMs: 1732350007000, price: "120"},
		{height: 4, tsMs: 1732350012000},
		{height: 5, tsMs: 1732350017000},
		{height: 6, tsMs: 1732350022000, price: "130"},
	} {
		bid := fmt.Sprintf("blk-%d", step.height)
		blk := &pb.Block{BlockHash: bid, Header: &pb.BlockHeader{Height: step.height, PrevBlockHash: prev}}
		var mutations []*pb.ReadModelMutation
		if step.price != "" {
			raw, err := proto.Marshal(&pb.TradeRecord{
				TradeId: fmt.Sprintf("t-%d", step.height), Pair: pair, Price: step.price, Amount: "10", Height: step.height,
				Timestamp: strconv.FormatUint(step.height, 10),
			})
			if err != nil {
				t.Fatal(err)
			}
			mutations = []*pb.ReadModelMutation{{
				Ordinal: 0, Key: keys.KeyTradeRecord(pair, int64(step.height), fmt.Sprintf("t-%d", step.height)),
				Value: raw, Retention: pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED,
			}}
		}
		model := &pb.BlockReadModel{
			SchemaVersion: pb.BlockReadModelSchemaVersion, Height: step.height, BlockId: bid, ParentId: prev,
			Mutations: mutations,
		}
		if err := pb.SealBlockReadModel(model); err != nil {
			t.Fatal(err)
		}
		if _, err := idb.IndexBlockWithReadModelDirtyObserved(blk, model, 0, step.tsMs); err != nil {
			t.Fatalf("index height %d: %v", step.height, err)
		}
		prev = bid
	}

	candles, _, ready, err := idb.GetKLines(KLineMarketSpot, pair, []uint64{1, 5}, 10)
	if err != nil || !ready {
		t.Fatalf("GetKLines ready=%v err=%v", ready, err)
	}
	                                                           
	b1 := candles["1"]
	if len(b1) != 4 || b1[0].StartTimeMs != 0 || b1[1].StartTimeMs != 1732350002000 || b1[2].StartTimeMs != 1732350007000 || b1[3].StartTimeMs != 1732350022000 {
		t.Fatalf("bucket 1 StartTimeMs mismatch: %+v", b1)
	}
	                                                                                                                               
	b5 := candles["5"]
	if len(b5) != 2 || b5[0].StartTimeMs != 1732350002000 || b5[1].StartTimeMs != 1732350022000 {
		t.Fatalf("bucket 5 StartTimeMs mismatch: %+v", b5)
	}
}

func TestOrderBookTopLevelsBoundary49_50_51(t *testing.T) {
	idb, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idb.Close() })

	for _, layout := range []*depthLayout{spotBook, futureBook} {
		b := idb.NewBatch()
		if err := b.Set(KeySyncHeight, "100"); err != nil {
			t.Fatal(err)
		}
		if err := b.Set(layout.ready, `{"height":100}`); err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= 51; i++ {
			bidPx := fmt.Sprintf("%034d", 1000+i)
			askPx := fmt.Sprintf("%034d", 2000+i)
			val := fmt.Sprintf("%d/%d", i*10, i*100)
			if err := b.Set(layout.level+"FB/ETH.USDT/b/"+bidPx, val); err != nil {
				t.Fatal(err)
			}
			if err := b.Set(layout.level+"FB/ETH.USDT/s/"+askPx, val); err != nil {
				t.Fatal(err)
			}
		}
		if err := b.Commit(); err != nil {
			t.Fatal(err)
		}
		b.Close()
	}

	for _, depth := range []int{49, 50, 51} {
		bids, asks, h, ready, err := idb.GetSpotOrderBookTop("FB_ETH.USDT", depth)
		if err != nil || !ready || h != 100 || len(bids) != depth || len(asks) != depth {
			t.Fatalf("spot depth=%d got bids=%d asks=%d h=%d ready=%v err=%v", depth, len(bids), len(asks), h, ready, err)
		}
		if bids[0].Price != "1051" || bids[len(bids)-1].Price != strconv.Itoa(1051-depth+1) {
			t.Fatalf("spot bid order wrong at depth=%d: first=%s last=%s", depth, bids[0].Price, bids[len(bids)-1].Price)
		}
		if asks[0].Price != "2001" || asks[len(asks)-1].Price != strconv.Itoa(2000+depth) {
			t.Fatalf("spot ask order wrong at depth=%d: first=%s last=%s", depth, asks[0].Price, asks[len(asks)-1].Price)
		}
		                               
		fbids, fasks, _, fready, err := idb.GetFutureOrderBookTop("FB_ETH.USDT", depth)
		if err != nil || !fready || len(fbids) != depth || len(fasks) != depth {
			t.Fatalf("future depth=%d got bids=%d asks=%d ready=%v err=%v", depth, len(fbids), len(fasks), fready, err)
		}
		                                 
		gotBase, ok := new(big.Int).SetString(fbids[0].Base, 10)
		if !ok || gotBase.Int64() != 510 {
			t.Fatalf("future top bid base=%s, want 510", fbids[0].Base)
		}
	}
}
