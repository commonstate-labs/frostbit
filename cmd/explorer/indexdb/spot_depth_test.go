package indexdb

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"dex/assetid"
	"dex/future"
	"dex/keys"
	"dex/pb"
	"dex/queryevents"

	"google.golang.org/protobuf/proto"
)

func depthOrder(id, base, quote string, bid bool, price, quantity string) *pb.OrderState {
	s := pb.OrderSide_SELL
	if bid {
		s = pb.OrderSide_BUY
	}
	return &pb.OrderState{OrderId: id, Owner: "owner", CreateHeight: 1, BaseToken: base, QuoteToken: quote, Side: s, Price: price, Amount: quantity, Status: pb.OrderStateStatus_ORDER_OPEN}
}
func depthMutation(t testing.TB, st *pb.OrderState) *pb.ReadModelMutation {
	t.Helper()
	raw, err := proto.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	return readModelPut(0, keys.KeySpotAccountOrderFromState(st), raw, pb.ReadModelRetention_READ_MODEL_RETENTION_CURRENT)
}
func depthBlock(t testing.TB, idb *IndexDB, h uint64, mutations ...*pb.ReadModelMutation) {
	t.Helper()
	sort.Slice(mutations, func(i, j int) bool { return mutations[i].Key < mutations[j].Key })
	for i := range mutations {
		mutations[i].Ordinal = uint32(i)
	}
	b := readModelTestBlock(h, fmt.Sprintf("block-%d", h), fmt.Sprintf("block-%d", h-1))
	if err := idb.IndexBlockWithReadModel(b, sealedReadModel(t, b, mutations...)); err != nil {
		t.Fatal(err)
	}
}
func TestSpotDepthRollingMarket(t *testing.T) {
	ctx := context.Background()
	idb := newReadModelTestDB(t)
	base, quote := assetid.BTC, assetid.FB
	m := time.Date(2026, 1, 3, 10, 6, 15, 0, time.UTC)
	bid := depthOrder("bid", base, quote, true, "9500000000", "325")
	ask := depthOrder("ask", base, quote, false, "10500000000", "300")
	badBid := depthOrder("far-bid", base, quote, true, "9499999999", "99999")
	badAsk := depthOrder("far-ask", base, quote, false, "10500000001", "99999")
	                                                                 
	depthBlock(t, idb, 1, depthMutation(t, bid), depthMutation(t, ask), depthMutation(t, badBid), depthMutation(t, badAsk))
	check := func(now time.Time, group string, want string, wantSamples int, wantHours int) {
		t.Helper()
		r, n, e := idb.SpotDepthRanking(ctx, now, group, 100)
		if e != nil || n.Samples != wantSamples || want == "" && len(r) != 0 || want != "" && (len(r) != 1 || r[0].Depth != want || r[0].ActiveHours != wantHours) {
			t.Fatalf("group=%s: %+v, samples=%d, err=%v; want depth=%s samples=%d hours=%d", group, r, n.Samples, e, want, wantSamples, wantHours)
		}
	}
	sample := func(now time.Time, h uint64) {
		t.Helper()
		if err := idb.SampleSpotDepth(ctx, now, h); err != nil {
			t.Fatal(err)
		}
	}
	sample(m, 1)
	check(m, base, "", 0, 0)                                                
	if e := idb.SampleSpotDepth(ctx, m, 2); !errors.Is(e, ErrSpotDepthTipChanged) {
		t.Fatal(e)
	}
	sample(m.Add(time.Minute), 1)
	check(m.Add(time.Minute), base, "300", 1, 0)
	check(m.Add(time.Minute), quote, "30875", 1, 0)
	                                                                         
	ask.FilledBase = "200"
	fill := readModelPut(0, queryevents.SpotMarketFillPrefix+base+"_"+quote, []byte{1}, pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED)
	depthBlock(t, idb, 2, depthMutation(t, ask), fill)
	sample(m.Add(2*time.Minute), 2)
	sample(m.Add(3*time.Minute), 2)
	check(m.Add(3*time.Minute), base, "300", 3, 1)                       
	sample(m.Add(4*time.Minute), 2)
	check(m.Add(4*time.Minute), base, "200", 4, 1)                                    
	                                                                           
	                                                                            
	del := &pb.ReadModelMutation{Key: keys.KeySpotAccountOrderFromState(ask), Op: pb.ReadModelMutationOp_READ_MODEL_MUTATION_DELETE, Retention: pb.ReadModelRetention_READ_MODEL_RETENTION_CURRENT}
	ask.Status = pb.OrderStateStatus_ORDER_CANCELLED
	done := depthMutation(t, ask)
	done.Retention = pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED
	depthBlock(t, idb, 3, del, done)
	sample(m.Add(5*time.Minute), 3)
	                                                                          
	                                                                    
	snap := idb.db.NewSnapshot()
	d, err := spotBook.sampleBook(ctx, snap, depthPair{base, quote})
	snap.Close()
	if err != nil || d.Base.Sign() != 0 {
		t.Fatalf("closed depth=%v error=%v", d, err)
	}
	                                                                           
	later := m.Add(28 * time.Hour)
	sample(later, 3)
	check(later, base, "", 0, 0)
	sample(later.Add(time.Minute), 3)
	check(later.Add(time.Minute), base, "", 1, 0)
}

func TestSpotDepthStableRestartAndGap(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	idb, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	base, quote := assetid.BTC, assetid.ETHUSDC
	m := time.Date(2026, 1, 3, 11, 0, 0, 0, time.UTC)
	state := depthOrder("bid", base, quote, true, "99999999", "1000000000000000000000000000000001")
	ask := depthOrder("ask", base, quote, false, "100000001", "1000000000000000000000000000000002")
	depthBlock(t, idb, 1, depthMutation(t, state), depthMutation(t, ask))
	if err = idb.SampleSpotDepth(ctx, m, 1); err != nil {
		t.Fatal(err)
	}
	if err = idb.Close(); err != nil {
		t.Fatal(err)
	}
	idb, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer idb.Close()
	if err = idb.SampleSpotDepth(ctx, m.Add(time.Minute), 1); err != nil {
		t.Fatal(err)
	}
	rows, n, err := idb.SpotDepthRanking(ctx, m.Add(time.Minute), base, 1)
	if err != nil || n.Samples != 1 || len(rows) != 1 || rows[0].Depth != state.Amount {
		t.Fatalf("after restart %+v %d %v", rows, n.Samples, err)
	}
	g := readModelTestBlock(4, "block-4", "block-3")
	if err = idb.IndexBlockAfterGap(g, sealedReadModel(t, g), 2); err != nil {
		t.Fatal(err)
	}
	if err = idb.SampleSpotDepth(ctx, m.Add(2*time.Minute), 4); !errors.Is(err, ErrSpotDepthBaseline) {
		t.Fatalf("gap surfaced as %+v", err)
	}
	if _, _, err = idb.SpotDepthRanking(ctx, m.Add(2*time.Minute), base, 1); !errors.Is(err, ErrSpotDepthBaseline) {
		t.Fatalf("gap rank as %+v", err)
	}
}

func TestSpotDepthWindowBoundaries(t *testing.T) {
	for _, n := range []int{1439, 1440, 1441} {
		obs := make([]int64, 0, n)
		for i := 0; i < n; i++ {
			obs = append(obs, 100+int64(i))
		}
		at := int64(n) + 100
		i := sort.Search(n, func(i int) bool { return obs[i] >= at-depthWindowMinutes })
		obs = obs[i:]
		runs := []depthRun{{100, "99", "101"}, {at - 720, "101", "103"}}
		result := depthMedian(pruneDepthRuns(runs, at-depthWindowMinutes), obs, false)
		expect := "100"
		if n == 1439 {
			expect = "101"
		}
		if result != expect {
			t.Fatalf("n=%d median=%s expected=%s", n, result, expect)
		}
	}
	a := depthOrder("dust", "A", "B", true, "1", "99999999")
	raw, _ := proto.Marshal(a)
	decoded, err := spotBook.decodeOrder(raw)
	if err != nil {
		t.Fatal(err)
	}
	k, _, err := spotBook.bookLevel(decoded)
	if err != nil || k != "" {
		t.Fatal("non-executable dust", k, err)
	}
	prices := []string{"1", "22", "100000000000000000000000000000000"}
	last := ""
	for _, p := range prices {
		k := spotBook.rankKey("asset", p, 0, "pair")
		if last != "" && k >= last {
			t.Fatal("depth not sorted numerically")
		}
		last = k
	}
}

                                                                          
                                                                        
func TestSpotDepthHighVolumeLevels(t *testing.T) {
	idb := newReadModelTestDB(t)
	ctx := context.Background()
	b := new(big.Int).Lsh(big.NewInt(1), 100).String()
	base, quote := assetid.BTC, assetid.FB
	m := time.Date(2026, 1, 6, 5, 0, 0, 0, time.UTC)
	depthBlock(t, idb, 1)
	if err := idb.SampleSpotDepth(ctx, m, 1); err != nil {
		t.Fatal(err)
	}
	rows := make([]*pb.ReadModelMutation, 0, 5000)
	for i := 0; i < 5000; i++ {
		price := int64(100000000)
		if i%2 == 0 {
			price -= 1 + int64(i%10)
		} else {
			price += 1 + int64(i%10)
		}
		rows = append(rows, depthMutation(t, depthOrder(strconv.Itoa(i), base, quote, i%2 == 0, strconv.FormatInt(price, 10), b)))
	}
	start := time.Now()
	depthBlock(t, idb, 2, rows...)
	levels, err := idb.ScanPrefix(spotBook.level, 100)
	if err != nil || len(levels) != 10 {
		t.Fatalf("price levels=%d err=%v", len(levels), err)
	}
	if err = idb.SampleSpotDepth(ctx, m.Add(time.Minute), 2); err != nil {
		t.Fatal(err)
	}
	if err = idb.SampleSpotDepth(ctx, m.Add(2*time.Minute), 2); err != nil {
		t.Fatal(err)
	}
	r, _, err := idb.SpotDepthRanking(ctx, m.Add(2*time.Minute), base, 1)
	if err != nil || len(r) != 1 {
		t.Fatalf("history %+v err=%v", r, err)
	}
	t.Logf("5,000 changed makers, %d aggregated price levels, elapsed %v", len(levels), time.Since(start))
}

func TestSpotDepthCancelledSample(t *testing.T) {
	idb := newReadModelTestDB(t)
	m := time.Now()
	depthBlock(t, idb, 1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := idb.SampleSpotDepth(ctx, m, 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	coverage, err := idb.SpotDepthCoverage(context.Background(), m)
	if err != nil || coverage.Samples != 0 {
		t.Fatal(coverage, err)
	}
}

func TestSpotDepthCheckpointClosesPreGapOrders(t *testing.T) {
	ctx := context.Background()
	idb := newReadModelTestDB(t)
	if err := idb.SetPartialHistoryBase(99, "pruned"); err != nil {
		t.Fatal(err)
	}
	depthBlock(t, idb, 99)
	meta, e := idb.SpotDepthBootstrap()
	if e != nil || meta.Phase != "partial" {
		t.Fatal(meta, e)
	}
	base, quote := assetid.BTC, assetid.FB
	bid := depthOrder("old-bid", base, quote, true, "99999999", "3000")
	ask := depthOrder("old-ask", base, quote, false, "100000001", "3333")
	asItem := func(st *pb.OrderState) HolderStateItem {
		raw, _ := proto.Marshal(st)
		return HolderStateItem{Key: keys.KeyOrderState(st.OrderId), ValueBase64: base64.StdEncoding.EncodeToString(raw)}
	}
	page := &HolderStatePage{Family: "spot_open_order", ProjectionVersion: 1, Height: 99, BlockID: "block-99", StateRoot: "0x" + strings.Repeat("a", 64), Items: []HolderStateItem{asItem(bid)}, NextCursor: "cursor1", HasMore: true}
	if err := idb.ImportSpotDepthPage(ctx, "node", "", page); err != nil {
		t.Fatal(err)
	}
	meta, e = idb.SpotDepthBootstrap()
	if e != nil || meta.Cursor != "cursor1" {
		t.Fatal(meta, e)
	}
	                                                                            
	ask.FilledBase = "3000"
	mut := depthMutation(t, ask)
	depthBlock(t, idb, 100, mut)
	openAsk := proto.Clone(ask).(*pb.OrderState)
	openAsk.FilledBase = ""
	page.Items = []HolderStateItem{asItem(openAsk)}
	page.HasMore = false
	page.NextCursor = ""
	if err := idb.ImportSpotDepthPage(ctx, "node", "cursor1", page); err != nil {
		t.Fatal(err)
	}
	b := readModelTestBlock(100, "block-100", "block-99")
	if err := idb.ReplaySpotDepthBlock(ctx, "node", b, sealedReadModel(t, b)); !errors.Is(err, ErrSpotDepthBaseline) {
		t.Fatalf("other sidecar accepted: %v", err)
	}
	if err := idb.ReplaySpotDepthBlock(ctx, "node", b, sealedReadModel(t, b, mut)); err != nil {
		t.Fatal(err)
	}
	if st, err := idb.SpotDepthBootstrap(); err != nil || st.Phase != "ready" {
		t.Fatal(st, err)
	}
	tm := time.Date(2026, 2, 2, 5, 4, 3, 0, time.UTC)
	if err := idb.SampleSpotDepth(ctx, tm, 100); err != nil {
		t.Fatal(err)
	}
	if err := idb.SampleSpotDepth(ctx, tm.Add(time.Minute), 100); err != nil {
		t.Fatal(err)
	}
	rows, st, err := idb.SpotDepthRanking(ctx, tm.Add(time.Minute), base, 100)
	if err != nil || len(rows) != 1 || rows[0].Depth != "333" || st.Samples != 1 {
		t.Fatal(rows, st, err)
	}
	del := depthMutation(t, bid)
	del.Op = pb.ReadModelMutationOp_READ_MODEL_MUTATION_DELETE
	del.Value = nil
	depthBlock(t, idb, 101, del)
	snap := idb.db.NewSnapshot()
	defer snap.Close()
	d, err := spotBook.sampleBook(ctx, snap, depthPair{base, quote})
	if err != nil || d.Base.Sign() != 0 {
		t.Fatal(d, err)
	}
}
func TestSpotDepthRankPageBoundaries(t *testing.T) {
	for _, markets := range []int{99, 100, 101} {
		t.Run(strconv.Itoa(markets), func(t *testing.T) {
			ctx := context.Background()
			idb := newReadModelTestDB(t)
			m := time.Now().UTC().Truncate(time.Minute)
			var mutations []*pb.ReadModelMutation
			for i := 0; i < markets; i++ {
				base := fmt.Sprintf("asset%03d", i)
				for _, bid := range []bool{true, false} {
					px := "99000000"
					if !bid {
						px = "101000000"
					}
					mutations = append(mutations, depthMutation(t, depthOrder(fmt.Sprintf("%s-%t", base, bid), base, assetid.FB, bid, px, strconv.Itoa(1000+i))))
				}
			}
			depthBlock(t, idb, 1, mutations...)
			if err := idb.SampleSpotDepth(ctx, m.Add(-time.Minute), 1); err != nil {
				t.Fatal(err)
			}
			if err := idb.SampleSpotDepth(ctx, m, 1); err != nil {
				t.Fatal(err)
			}
			rows, status, err := idb.SpotDepthRanking(ctx, m, assetid.FB, 100)
			if err != nil || len(rows) != min(markets, 100) || status.Samples != 1 || rows[0].BaseToken != fmt.Sprintf("asset%03d", markets-1) {
				t.Fatal(len(rows), status, err)
			}
			g, err := idb.FirstRankedSpotGroup(ctx, []string{assetid.ETH, assetid.FB})
			if err != nil || g != assetid.FB {
				t.Fatal(g, err)
			}
		})
	}
}

                                                                           
                                                                              
                                                                                   
func BenchmarkSpotDepthFinalized5000(b *testing.B) {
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
			ctx := context.Background()
			base, quote := assetid.BTC, assetid.FB
			states := make([]*pb.OrderState, 5000)
			initial := make([]*pb.ReadModelMutation, len(states))
			for i := range states {
				p := int64(100000000 + 1 + i%40)
				if i%2 == 0 {
					p = 99999999 - int64(i%40)
				}
				states[i] = depthOrder(fmt.Sprintf("maker-%06d", i), base, quote, i%2 == 0, strconv.FormatInt(p, 10), "10000000000000000")
				initial[i] = depthMutation(b, states[i])
			}
			depthBlock(b, idb, 1, initial...)
			if enabled {
				if err := idb.SampleSpotDepth(ctx, time.Now(), 1); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for run := 0; run < b.N; run++ {
				b.StopTimer()
				mutations := make([]*pb.ReadModelMutation, 0, len(states))
				for _, st := range states {
					st.FilledBase = strconv.Itoa(100 + run)
					mutations = append(mutations, depthMutation(b, st))
				}
				for i, m := range mutations {
					m.Ordinal = uint32(i)
				}
				block := readModelTestBlock(uint64(run+2), fmt.Sprintf("block-%d", 2+run), fmt.Sprintf("block-%d", 1+run))
				model := sealedReadModel(b, block, mutations...)
				b.StartTimer()
				if err := idb.IndexBlockWithReadModel(block, model); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestSpotDepthManyMarketsBoundedTopPage(t *testing.T) {
	testDepthManyMarketsBoundedTopPage(t, false)
}

func testDepthManyMarketsBoundedTopPage(t *testing.T, futures bool) {
	if testing.Short() {
		t.Skip("scale market discovery")
	}
	const markets = 5000
	ctx := context.Background()
	idb := newReadModelTestDB(t)
	book := idb.SpotDepth()
	if futures {
		book = idb.FutureDepth()
	}
	m := time.Now().Truncate(time.Minute)
	var muts []*pb.ReadModelMutation
	for i := 0; i < markets; i++ {
		base := fmt.Sprintf("0x%064x", 1_000_000+i)
		for _, bid := range []bool{true, false} {
			price := "99999999"
			if !bid {
				price = "100000001"
			}
			id, amount := fmt.Sprintf("maker-%d-%t", i, bid), strconv.Itoa(i+900000)
			if futures {
				side := future.Short
				if bid {
					side = future.Long
				}
				muts = append(muts, futureDepthMutation(t, futureDepthOrder(id, base+"_"+assetid.FB, side, price, amount)))
			} else {
				muts = append(muts, depthMutation(t, depthOrder(id, base, assetid.FB, bid, price, amount)))
			}
		}
	}
	depthBlock(t, idb, 1, muts...)
	start := time.Now()
	if err := book.Sample(ctx, m.Add(-time.Minute), 1); err != nil {
		t.Fatal(err)
	}
	boot := time.Since(start)
	start = time.Now()
	if err := book.Sample(ctx, m, 1); err != nil {
		t.Fatal(err)
	}
	refresh := time.Since(start)
	start = time.Now()
	rows, st, err := book.Ranking(ctx, m, assetid.FB, 100)
	if len(rows) != 100 || err != nil || st.Samples != 1 || rows[0].BaseToken != fmt.Sprintf("0x%064x", 1_000_000+markets-1) {
		t.Fatal(len(rows), err, st)
	}
	read := time.Since(start)
	start = time.Now()
	if err := book.Sample(ctx, m.Add(time.Minute), 1); err != nil {
		t.Fatal(err)
	}
	steady := time.Since(start)
	st, err = book.Coverage(ctx, m.Add(time.Minute))
	if err != nil || st.marketsVisited != 0 || st.rankWrites != 0 {
		t.Fatal("quiet minute touched markets", st, err)
	}
	t.Logf("%d markets, %d makers; bootstrap and sample %v, first ranked minute %v, top100 read %v, quiet minute %v: visited %d markets, %d rank writes", markets, len(muts), boot, refresh, read, steady, st.marketsVisited, st.rankWrites)
}

func TestSpotDepthUnpublishedGenerationDoesNotLeak(t *testing.T) {
	idb := newReadModelTestDB(t)
	ctx := context.Background()
	m := time.Now().Truncate(time.Minute)
	p := depthPair{assetid.BTC, assetid.FB}
	bid := depthOrder("b", p.Base, p.Quote, true, "99000000", "1000")
	ask := depthOrder("s", p.Base, p.Quote, false, "101000000", "1000")
	depthBlock(t, idb, 1, depthMutation(t, bid), depthMutation(t, ask))
	if err := idb.SampleSpotDepth(ctx, m.Add(-2*time.Minute), 1); err != nil {
		t.Fatal(err)
	}
	if err := idb.SampleSpotDepth(ctx, m.Add(-time.Minute), 1); err != nil {
		t.Fatal(err)
	}
	                                                                         
	                                                                            
	                                                                        
	var clock depthObservations
	if err := readDepthJSON(idb.db, spotBook.clock, &clock); err != nil {
		t.Fatal(err)
	}
	key := spotBook.series + p.Base + "/" + p.Quote
	var old depthVersion
	if err := readDepthJSON(idb.db, key, &old); err != nil {
		t.Fatal(err)
	}
	now := m.Unix() / 60
	b := idb.NewBatch()
	fake := &bookWindow{Changes: []depthRun{{now - 10, "20000000", "1000000000"}}}
	if err := setDepthJSON(b, key, depthVersion{At: now, Current: fake, Previous: old.Current, BaseScore: "20000000", QuoteScore: "1000000000"}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct{ group, old, score string }{{p.Base, "1000", "20000000"}, {p.Quote, "990", "1000000000"}} {
		if err := b.Delete(spotBook.rankKey(r.group, r.old, 0, p.key())); err != nil {
			t.Fatal(err)
		}
		if err := setDepthJSON(b, spotBook.rankKey(r.group, r.score, 0, p.key()), SpotDepthRank{Pair: p.key(), BaseToken: p.Base, QuoteToken: p.Quote, Depth: r.score}); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Set(spotBook.building, "1"); err != nil {
		t.Fatal(err)
	}
	if err := b.Set(spotBook.resume+p.Base+"/"+p.Quote, "1"); err != nil {
		t.Fatal(err)
	}
	if err := b.Commit(); err != nil {
		t.Fatal(err)
	}
	b.Close()
	assert := func(tm time.Time, count int) {
		rows, st, err := idb.SpotDepthRanking(ctx, tm, p.Quote, 100)
		if err != nil || len(rows) != 1 || rows[0].Depth != "990" || st.Samples != count {
			t.Fatal(rows, st, err)
		}
	}
	before, st, err := idb.SpotDepthRanking(ctx, m, p.Quote, 100)
	if err != nil || len(before) != 0 || st.Samples != 0 {
		t.Fatal("unpublished result exposed", before, st, err)
	}
	if err := idb.SampleSpotDepth(ctx, m, 1); err != nil {
		t.Fatal(err)
	}
	assert(m, 2)
}

                                                                         
                                                                         
func TestSpotDepthScheduledMedianMatchesObservedMinutes(t *testing.T) {
	ctx := context.Background()
	idb := newReadModelTestDB(t)
	epoch := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := depthPair{assetid.BTC, assetid.FB}
	ask := depthOrder("a", p.Base, p.Quote, false, "101000000", "10000")
	var bid *pb.OrderState
	h := uint64(1)
	depthBlock(t, idb, h, depthMutation(t, ask))
	type observation struct{ at, q int }
	var observations []observation
	current := 0
	changes := map[int]int{0: 3000, 4: 0, 6: 2000, 88: 1500, 120: 4000, 301: 0, 379: 6000, 1601: 3800, 1615: 2000}
	for i := 0; i <= 1660; i++ {
		now := epoch.Add(time.Duration(i) * time.Minute)
		if q, change := changes[i]; change {
			var muts []*pb.ReadModelMutation
			if bid != nil {
				del := depthMutation(t, bid)
				del.Value = nil
				del.Op = pb.ReadModelMutationOp_READ_MODEL_MUTATION_DELETE
				muts = append(muts, del)
				bid = nil
			}
			if q > 0 {
				bid = depthOrder(fmt.Sprintf("bid-%d", i), p.Base, p.Quote, true, "99000000", strconv.Itoa(q))
				muts = append(muts, depthMutation(t, bid))
			}
			current = q
			h++
			depthBlock(t, idb, h, muts...)
		}
		if i >= 68 && i < 120 || i >= 810 && i < 890 {
			continue
		}
		if err := idb.SampleSpotDepth(ctx, now, h); err != nil {
			t.Fatal(err)
		}
		lo := sort.Search(len(observations), func(j int) bool { return observations[j].at >= i-depthWindowMinutes })
		observations = observations[lo:]
		expected := 0
		if n := len(observations); n != 0 {
			quantities := make([]int, n)
			for j, ob := range observations {
				quantities[j] = ob.q
			}
			sort.Ints(quantities)
			expected = (quantities[n/2] + quantities[(n-1)/2]) / 2
		}
		rows, status, err := idb.SpotDepthRanking(ctx, now, p.Base, 1)
		if err != nil || status.Samples != len(observations) || expected == 0 && len(rows) != 0 || expected != 0 && (len(rows) != 1 || rows[0].Depth != strconv.Itoa(expected)) {
			t.Fatalf("minute=%d want=%d samples=%d got=%v status=%+v err=%v", i, expected, len(observations), rows, status, err)
		}
		observations = append(observations, observation{i, current})
	}
}
