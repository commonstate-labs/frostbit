package indexdb

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"dex/assetid"
	"dex/db"
	"dex/future"
	"dex/keys"
	"dex/pb"
	"dex/queryevents"
	"google.golang.org/protobuf/proto"
)

func futureDepthOrder(id, pair string, side future.Side, price, amount string) *pb.FutureOrderState {
	return &pb.FutureOrderState{OrderId: id, Owner: "maker", Pair: pair, Side: int32(side), Price: price, Amount: amount,
		Leverage: 20, CreateHeight: 1, Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN}
}

func futureDepthMutation(t testing.TB, st *pb.FutureOrderState) *pb.ReadModelMutation {
	t.Helper()
	raw, err := proto.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	key := keys.KeyFutureAccountOrderFromState(st)
	retention, ok := compactReadModelRetention(key)
	if !ok {
		t.Fatal(key)
	}
	return readModelPut(0, key, raw, retention)
}

func TestFutureDepthDistinctFromSpot(t *testing.T) {
	idb := newReadModelTestDB(t)
	ctx := context.Background()
	start := time.Date(2026, 1, 12, 10, 10, 0, 0, time.UTC)
	p := depthPair{assetid.ETH, assetid.ETHDAI}
	                                                                        
	spotBid := depthOrder("buy", p.Base, p.Quote, true, "9500000000", "9")
	spotAsk := depthOrder("sell", p.Base, p.Quote, false, "10500000000", "9")
	bid := futureDepthOrder("buy", p.key(), future.Long, spotBid.Price, "325")
	ask := futureDepthOrder("sell", p.key(), future.Short, spotAsk.Price, "300")
	outside := futureDepthOrder("further", p.key(), future.Short, "10500000001", "9999999")
	depthBlock(t, idb, 1, depthMutation(t, spotBid), depthMutation(t, spotAsk),
		futureDepthMutation(t, bid), futureDepthMutation(t, ask), futureDepthMutation(t, outside))
	sample := func(book *MarketDepth, minutes int, tip uint64) {
		t.Helper()
		if err := book.Sample(ctx, start.Add(time.Duration(minutes)*time.Minute), tip); err != nil {
			t.Fatal(err)
		}
	}
	rank := func(book *MarketDepth, minutes int, group, depth string, n, hours int) {
		t.Helper()
		rows, status, err := book.Ranking(ctx, start.Add(time.Duration(minutes)*time.Minute), group, 5)
		if err != nil || status.Samples != n || len(rows) != 1 || rows[0].Pair != p.key() || rows[0].Depth != depth || rows[0].ActiveHours != hours {
			t.Fatalf("%s group=%s rows=%+v coverage=%+v: %v", book.namespace, group, rows, status, err)
		}
	}
	spot, perp := idb.SpotDepth(), idb.FutureDepth()
	for _, book := range []*MarketDepth{spot, perp} {
		sample(book, 0, 1)
		sample(book, 1, 1)
	}
	rank(spot, 1, p.Base, "9", 1, 0)
	rank(perp, 1, p.Base, "300", 1, 0)
	rank(perp, 1, p.Quote, "30875", 1, 0)

	ask.FilledBase = "200"
	fill := readModelPut(0, queryevents.FutureMarketFillPrefix+p.key(), []byte{1}, pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED)
	depthBlock(t, idb, 2, futureDepthMutation(t, ask), fill)
	for _, book := range []*MarketDepth{perp, spot} {
		for i := 2; i <= 4; i++ {
			sample(book, i, 2)
		}
	}
	rank(spot, 4, p.Base, "9", 4, 0)
	rank(perp, 4, p.Base, "200", 4, 1)                              
	if got, err := idb.Get(fill.Key); err != nil || got != "" {
		t.Fatalf("unbounded raw fill marker: %q, %v", got, err)
	}

	del := futureDepthMutation(t, ask)
	del.Op, del.Value = pb.ReadModelMutationOp_READ_MODEL_MUTATION_DELETE, nil
	ask.Status = pb.FutureOrderStatus_FUTURE_ORDER_CANCELLED
	depthBlock(t, idb, 3, del, futureDepthMutation(t, ask))
	snap := idb.db.NewSnapshot()
	defer snap.Close()
	for _, tc := range []struct {
		book *MarketDepth
		want int64
	}{{perp, 0}, {spot, 9}} {
		got, err := tc.book.sampleBook(ctx, snap, p)
		if err != nil || got.Base.Int64() != tc.want {
			t.Fatalf("post-cancel %s %+v: %v", tc.book.namespace, got, err)
		}
	}
}

func TestFutureDepthCheckpointUsesFutureFamilyOnly(t *testing.T) {
	ctx := context.Background()
	idb := newReadModelTestDB(t)
	if err := idb.SetPartialHistoryBase(99, "pruned"); err != nil {
		t.Fatal(err)
	}
	depthBlock(t, idb, 99)
	p := depthPair{assetid.BNB, assetid.BNBUSDT}
	a := futureDepthOrder("sell", p.key(), future.Short, "101000000", "3333")
	b := futureDepthOrder("buy", p.key(), future.Long, "99000000", "3000")
	page := &HolderStatePage{Family: "future_open_order", ProjectionVersion: 1, Height: 99, BlockID: "block-99", StateRoot: "0x" + strings.Repeat("a", 64)}
	for _, ord := range []*pb.FutureOrderState{a, b} {
		raw := futureDepthMutation(t, ord).Value
		page.Items = append(page.Items, HolderStateItem{Key: keys.KeyFutureOrderState(ord.OrderId), ValueBase64: base64.StdEncoding.EncodeToString(raw)})
	}
	spot, perp := idb.SpotDepth(), idb.FutureDepth()
	if err := spot.ImportPage(ctx, "node", "", page); err == nil {
		t.Fatal("spot accepted futures snapshot")
	}
	oldKey := page.Items[0].Key
	page.Items[0].Key = keys.KeyOrderState(a.OrderId)
	if err := perp.ImportPage(ctx, "node", "", page); err == nil {
		t.Fatal("futures accepted spot order key")
	}
	page.Items[0].Key = oldKey
	if err := perp.ImportPage(ctx, "node", "", page); err != nil {
		t.Fatal(err)
	}
	if st, err := spot.Bootstrap(); err != nil || st.Phase != "partial" {
		t.Fatal(st, err)
	}

	                                                                            
	a.FilledBase = "3000"
	depthBlock(t, idb, 100, futureDepthMutation(t, a))
	tm := time.Now().Truncate(time.Minute)
	for _, at := range []time.Time{tm.Add(-time.Minute), tm} {
		if err := perp.Sample(ctx, at, 100); err != nil {
			t.Fatal(err)
		}
	}
	rows, status, err := perp.Ranking(ctx, tm, p.Base, 5)
	if err != nil || status.Samples != 1 || len(rows) != 1 || rows[0].Depth != "333" {
		t.Fatal(rows, status, err)
	}
	if _, _, err = spot.Ranking(ctx, tm, p.Base, 5); !errors.Is(err, ErrSpotDepthBaseline) {
		t.Fatalf("spot gained false coverage: %v", err)
	}

	                                                                      
	                                                               
	view := idb.db.NewSnapshot()
	defer view.Close()
	perp.pub.view = view
	perp.pub.generation = "block-100"
	g := readModelTestBlock(103, "block-103", "block-102")
	if err = idb.IndexBlockAfterGap(g, sealedReadModel(t, g), 101); err != nil {
		t.Fatal(err)
	}
	if _, _, err = perp.Ranking(ctx, tm, p.Base, 5); !errors.Is(err, ErrSpotDepthBaseline) {
		t.Fatalf("old future rows survived gap: %v", err)
	}
}

func TestFutureDepthManyMarketsBoundedTopPage(t *testing.T) {
	testDepthManyMarketsBoundedTopPage(t, true)
}

                                                                          
                                                                       
func BenchmarkFutureDepthFinalized5000(b *testing.B) {
	for _, enabled := range []bool{false, true} {
		name := "baseline"
		if enabled {
			name = "with_depth"
		}
		b.Run(name, func(b *testing.B) {
			idb, err := New(b.TempDir())
			if err != nil {
				b.Fatal(err)
			}
			defer idb.Close()
			pair := assetid.BTC + "_" + assetid.ETHUSDC
			orders := make([]*pb.FutureOrderState, 5000)
			muts := make([]*pb.ReadModelMutation, len(orders))
			for i := range orders {
				side, price := future.Short, int64(100000001+i%40)
				if i%2 == 0 {
					side, price = future.Long, int64(99999999-i%40)
				}
				id := strconv.Itoa(10000 + i)
				orders[i] = futureDepthOrder(id, pair, side, strconv.FormatInt(price, 10), "10000000000000000")
				muts[i] = futureDepthMutation(b, orders[i])
			}
			depthBlock(b, idb, 1, muts...)
			if enabled {
				if err := idb.FutureDepth().Sample(context.Background(), time.Now(), 1); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				b.StopTimer()
				h := uint64(i + 2)
				for j, ord := range orders {
					ord.FilledBase = strconv.Itoa(100 + i)
					muts[j] = futureDepthMutation(b, ord)
					muts[j].Ordinal = uint32(j)
				}
				block := readModelTestBlock(h, "block-"+strconv.Itoa(i+2), "block-"+strconv.Itoa(i+1))
				model := sealedReadModel(b, block, muts...)
				b.StartTimer()
				if err := idb.IndexBlockWithReadModel(block, model); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

                                                                          
                                                                            
func TestFutureDepthMatchesPriceIndexBounds(t *testing.T) {
	ctx := context.Background()
	pair := depthPair{assetid.ETH, assetid.ETHDAI}
	other := depthPair{assetid.BTC, assetid.ETHUSDT}
	limit := "1" + strings.Repeat("0", 33)
	orders := []*pb.FutureOrderState{
		futureDepthOrder("near", pair.key(), future.Long, strings.Repeat("9", 33), "200"),
		futureDepthOrder("at", pair.key(), future.Short, limit, "130"),
		futureDepthOrder("above", pair.key(), future.Short, "1"+strings.Repeat("0", 32)+"1", "800"),
		futureDepthOrder("wide", pair.key(), future.Long, "1"+strings.Repeat("0", 34), "1100"),
		futureDepthOrder("other-buy", other.key(), future.Long, "99000000", "20"),
		futureDepthOrder("other-sell", other.key(), future.Short, "101000000", "20"),
	}
	for _, source := range []string{"current_rows", "finalized_delta", "checkpoint"} {
		t.Run(source, func(t *testing.T) {
			idb := newReadModelTestDB(t)
			perp := idb.FutureDepth()
			spot := idb.SpotDepth()
			tip := uint64(1)
			now := time.Now().Truncate(time.Minute)
			var mutations []*pb.ReadModelMutation
			var items []HolderStateItem
			for _, order := range orders {
				mutation := futureDepthMutation(t, order)
				mutations = append(mutations, mutation)
				items = append(items, HolderStateItem{Key: keys.KeyFutureOrderState(order.OrderId), ValueBase64: base64.StdEncoding.EncodeToString(mutation.Value)})
			}
			spotBid := depthOrder("spot-buy", pair.Base, pair.Quote, true, "99000000", "10")
			spotAsk := depthOrder("spot-sell", pair.Base, pair.Quote, false, "101000000", "10")
			if source == "checkpoint" {
				tip = 99
				if err := idb.SetPartialHistoryBase(tip, "pruned"); err != nil {
					t.Fatal(err)
				}
				depthBlock(t, idb, tip)
				page := HolderStatePage{ProjectionVersion: 1, Height: 99, BlockID: "block-99", StateRoot: "0x" + strings.Repeat("a", 64), Family: "future_open_order", Items: items}
				if err := perp.ImportPage(ctx, "node", "", &page); err != nil {
					t.Fatal(err)
				}
				if err := perp.ConfirmBaseline("node"); err != nil {
					t.Fatal(err)
				}
				page.Family = "spot_open_order"
				page.Items = nil
				for _, s := range []*pb.OrderState{spotBid, spotAsk} {
					page.Items = append(page.Items, HolderStateItem{Key: keys.KeyOrderState(s.OrderId), ValueBase64: base64.StdEncoding.EncodeToString(depthMutation(t, s).Value)})
				}
				if err := spot.ImportPage(ctx, "node", "", &page); err != nil {
					t.Fatal(err)
				}
				if err := spot.ConfirmBaseline("node"); err != nil {
					t.Fatal(err)
				}
			} else {
				if source == "finalized_delta" {
					depthBlock(t, idb, tip)
					if err := perp.Sample(ctx, now.Add(-time.Minute), tip); err != nil {
						t.Fatal(err)
					}
					tip++
				}
				mutations = append(mutations, depthMutation(t, spotBid), depthMutation(t, spotAsk))
				depthBlock(t, idb, tip, mutations...)
			}
			for _, book := range []*MarketDepth{spot, perp} {
				if err := book.Sample(ctx, now, tip); err != nil {
					t.Fatal(err)
				}
			}
			snap := idb.db.NewSnapshot()
			defer snap.Close()
			for _, order := range orders {
				_, matchErr := db.PriceToKey128(order.Price)
				raw, err := getIndexValue(snap, perp.orderRow+order.OrderId)
				if err != nil || (raw != "") != (matchErr == nil) {
					t.Fatalf("order %s price %s: shadow=%t, price index error=%v read=%v", order.OrderId, order.Price, raw != "", matchErr, err)
				}
			}
			for _, tc := range []struct {
				book   *MarketDepth
				market depthPair
				want   int64
			}{{perp, pair, 130}, {perp, other, 20}, {spot, pair, 10}} {
				levels, err := tc.book.sampleBook(ctx, snap, tc.market)
				if err != nil || levels.Base.Int64() != tc.want {
					t.Fatalf("market=%+v depth=%s want=%d err=%v", tc.market, levels.Base.String(), tc.want, err)
				}
			}
		})
	}
}
