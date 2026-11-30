package vm

import (
	"dex/db"
	"dex/future"
	"dex/keys"
	"dex/pb"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

type countingPerfStateView struct {
	StateView
	pairPosScans   int
	orderbookScans int
	orderbookItems int
}

func newCountingOverlayStateView(seed StateView) (*countingPerfStateView, ReadThroughFn) {
	base := make(map[string][]byte)
	for _, op := range seed.Diff() {
		if !op.Del {
			base[op.Key] = append([]byte(nil), op.Value...)
		}
	}
	orderedKeys := make([]string, 0, len(base))
	for k := range base {
		orderedKeys = append(orderedKeys, k)
	}
	sort.Strings(orderedKeys)

	c := &countingPerfStateView{}
	read := func(key string) ([]byte, error) {
		if v, ok := base[key]; ok {
			return append([]byte(nil), v...), nil
		}
		return nil, nil
	}
	scan := func(prefix string) (map[string][]byte, error) {
		if strings.HasPrefix(prefix, "v1_future_pair_pos_") {
			c.pairPosScans++
		}
		out := make(map[string][]byte)
		for _, k := range orderedKeys {
			if strings.HasPrefix(k, prefix) {
				out[k] = append([]byte(nil), base[k]...)
			}
		}
		return out, nil
	}
	orderedScan := func(prefix, startAfter string, limit int, reverse bool) ([]KVPair, error) {
		if strings.HasPrefix(prefix, "v1_future_pair:") {
			c.orderbookScans++
		}
		matched := make([]KVPair, 0)
		for _, k := range orderedKeys {
			if !strings.HasPrefix(k, prefix) {
				continue
			}
			if startAfter != "" {
				if reverse && k >= startAfter {
					continue
				}
				if !reverse && k <= startAfter {
					continue
				}
			}
			matched = append(matched, KVPair{Key: k, Value: append([]byte(nil), base[k]...)})
		}
		if reverse {
			for i, j := 0, len(matched)-1; i < j; i, j = i+1, j-1 {
				matched[i], matched[j] = matched[j], matched[i]
			}
		}
		if limit > 0 && len(matched) > limit {
			matched = matched[:limit]
		}
		if strings.HasPrefix(prefix, "v1_future_pair:") {
			c.orderbookItems += len(matched)
		}
		return matched, nil
	}
	orderedLimit := func(prefix string, limit int, reverse bool) ([]KVPair, error) {
		return orderedScan(prefix, "", limit, reverse)
	}
	scanLimit := func(prefix string, limit int) (map[string][]byte, error) {
		pairs, err := orderedScan(prefix, "", limit, false)
		if err != nil {
			return nil, err
		}
		out := make(map[string][]byte, len(pairs))
		for _, p := range pairs {
			out[p.Key] = p.Value
		}
		return out, nil
	}
	scanLimitRev := func(prefix string, limit int) (map[string][]byte, error) {
		pairs, err := orderedScan(prefix, "", limit, true)
		if err != nil {
			return nil, err
		}
		out := make(map[string][]byte, len(pairs))
		for _, p := range pairs {
			out[p.Key] = p.Value
		}
		return out, nil
	}
	ov := NewStateViewWithLimitScanOrdered(read, scan, scanLimit, scanLimitRev, orderedLimit, orderedScan)
	c.StateView = ov
	return c, read
}

func (c *countingPerfStateView) ChangedKeysSince(snap int) map[string]struct{} {
	return stateViewChangedKeysSince(c.StateView, snap)
}

func (c *countingPerfStateView) ScanWithLimit(prefix string, limit int) (map[string][]byte, error) {
	if s, ok := c.StateView.(interface {
		ScanWithLimit(string, int) (map[string][]byte, error)
	}); ok {
		return s.ScanWithLimit(prefix, limit)
	}
	return c.StateView.Scan(prefix)
}

func (c *countingPerfStateView) ScanWithLimitReverse(prefix string, limit int) (map[string][]byte, error) {
	if s, ok := c.StateView.(interface {
		ScanWithLimitReverse(string, int) (map[string][]byte, error)
	}); ok {
		return s.ScanWithLimitReverse(prefix, limit)
	}
	return c.StateView.Scan(prefix)
}

func (c *countingPerfStateView) ScanWithLimitOrdered(prefix string, limit int, reverse bool) ([]KVPair, error) {
	if s, ok := c.StateView.(interface {
		ScanWithLimitOrdered(string, int, bool) ([]KVPair, error)
	}); ok {
		return s.ScanWithLimitOrdered(prefix, limit, reverse)
	}
	return nil, fmt.Errorf("ordered scan unsupported")
}

func (c *countingPerfStateView) ScanWithLimitOrderedAfter(prefix, startAfter string, limit int, reverse bool) ([]KVPair, error) {
	if s, ok := c.StateView.(interface {
		ScanWithLimitOrderedAfter(string, string, int, bool) ([]KVPair, error)
	}); ok {
		return s.ScanWithLimitOrderedAfter(prefix, startAfter, limit, reverse)
	}
	return nil, fmt.Errorf("ordered after scan unsupported")
}

func seedPerfOrder(t *testing.T, sv StateView, pair, owner, orderID string, side future.Side, price, qty *big.Int, lev uint64) {
	t.Helper()
	obSide := pb.OrderSide_BUY
	if side == future.Short {
		obSide = pb.OrderSide_SELL
	}
	st := &pb.FutureOrderState{
		OrderId: orderID, Owner: owner, OwnerAddress: owner, Pair: pair,
		Side: int32(side), Price: price.String(), Amount: qty.String(),
		FilledBase: "0", FilledQuote: "0", Leverage: lev,
		Status: pb.FutureOrderStatus_FUTURE_ORDER_OPEN, CreateHeight: 1,
	}
	writeFutureOrderState(t, sv, st)
	reserveFutureOrderMarginForTest(t, sv, owner, "USDT", orderID, future.CalcRequiredMargin(qty, price, lev))
	pk, err := db.PriceToKey128(price.String())
	if err != nil {
		t.Fatal(err)
	}
	data, _ := proto.Marshal(st)
	sv.Set(keys.KeyFutureOrderPriceIndex(pair, obSide, false, pk, orderID), data)
}

func TestFutureLiquidationPerformance_MultiLiquidationSinglePairScan(t *testing.T) {
	                                                                           
	                                                                           
	                                                                              
	                                                                           
	const (
		pair       = "BTC_USDT"
		height     = uint64(200)
		numAtRisk  = 100
		numHealthy = 400
	)
	scale := new(big.Int).Set(future.PriceScale)
	qty := new(big.Int).Set(scale)
	entry := new(big.Int).Mul(big.NewInt(100), scale)
	mark := new(big.Int).Mul(big.NewInt(98), scale)

	seed := newMemStateView()
	seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
	seed.Set(keys.KeySpotLastPrice(pair), entry.Bytes())
	seed.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
	seed.Set(keys.KeyFutureLiqIndexBackfillDone(pair), []byte{1})

	seedEng := newFutureEngine(seed, 1)
	cfg, _ := seedEng.GetMarketConfig(pair)
	posStore := &svPositionStore{sv: seed}

	for i := 0; i < numAtRisk; i++ {
		pos := &future.Position{
			ID: fmt.Sprintf("long_risk_%04d", i), Owner: fmt.Sprintf("lr_%04d", i), Pair: pair,
			Side: future.Long, EntryPrice: new(big.Int).Set(entry),
			EntryNotionalNumerator: new(big.Int).Mul(entry, qty),
			Quantity:               new(big.Int).Set(qty), Margin: new(big.Int).Set(scale),                          
			Status: future.StatusOpen, OpenHeight: 1, LastCumulativeFunding: new(big.Int),
		}
		if err := posStore.SetPosition(pos); err != nil {
			t.Fatal(err)
		}
		seedEng.RefreshLiquidationIndex(pos, cfg)
	}
	for i := 0; i < numHealthy; i++ {
		pos := &future.Position{
			ID: fmt.Sprintf("long_safe_%04d", i), Owner: fmt.Sprintf("ls_%04d", i), Pair: pair,
			Side: future.Long, EntryPrice: new(big.Int).Set(entry),
			EntryNotionalNumerator: new(big.Int).Mul(entry, qty),
			Quantity:               new(big.Int).Set(qty), Margin: new(big.Int).Mul(big.NewInt(50), scale),
			Status: future.StatusOpen, OpenHeight: 1, LastCumulativeFunding: new(big.Int),
		}
		if err := posStore.SetPosition(pos); err != nil {
			t.Fatal(err)
		}
		seedEng.RefreshLiquidationIndex(pos, cfg)
	}
	for i := 0; i < numAtRisk+numHealthy; i++ {
		pos := &future.Position{
			ID: fmt.Sprintf("short_%04d", i), Owner: fmt.Sprintf("s_%04d", i), Pair: pair,
			Side: future.Short, EntryPrice: new(big.Int).Set(entry),
			EntryNotionalNumerator: new(big.Int).Mul(entry, qty),
			Quantity:               new(big.Int).Set(qty), Margin: new(big.Int).Mul(big.NewInt(10), scale),
			Status: future.StatusOpen, OpenHeight: 1, LastCumulativeFunding: new(big.Int),
		}
		if err := posStore.SetPosition(pos); err != nil {
			t.Fatal(err)
		}
		seedEng.RefreshLiquidationIndex(pos, cfg)
	}

	sv, read := newCountingOverlayStateView(seed)
	start := time.Now()
	if err := checkFutureLiquidations(sv, pair, height); err != nil {
		t.Fatalf("checkFutureLiquidations: %v", err)
	}
	elapsed := time.Since(start)
	if sv.pairPosScans > 1 {
		t.Fatalf("pair_pos prefix scans=%d, want <= 1 (O(K+N log N) aggregation)", sv.pairPosScans)
	}
	open, err := (&svPositionStore{sv: sv}).GetAllOpenPositions(pair)
	if err != nil {
		t.Fatal(err)
	}
	longOI, shortOI := new(big.Int), new(big.Int)
	for _, p := range open {
		if p.Side == future.Long {
			longOI.Add(longOI, p.Quantity)
		} else {
			shortOI.Add(shortOI, p.Quantity)
		}
	}
	if longOI.Cmp(shortOI) != 0 {
		t.Fatalf("OI imbalance after Plan A: long=%s short=%s", longOI, shortOI)
	}
	AuditGlobalConservationDiff(sv.Diff(), height, read)
	t.Logf("N=1000 K=100 Plan A liquidation: pairPosScans=%d open=%d elapsed=%s", sv.pairPosScans, len(open), elapsed)
}

func TestFutureLiquidationPerformance_BankruptcyCutoffStopsAtFirstFishingOrder(t *testing.T) {
	                                                                     
	                                                                          
	                                              
	const pair = "BTC_USDT"
	const height = uint64(200)
	scale := new(big.Int).Set(future.PriceScale)
	qty := new(big.Int).Set(scale)
	entry := new(big.Int).Mul(big.NewInt(100), scale)
	mark := new(big.Int).Mul(big.NewInt(98), scale)

	seed := newMemStateView()
	seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
	seed.Set(keys.KeySpotLastPrice(pair), entry.Bytes())
	seed.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
	seed.Set(keys.KeyFutureLiqIndexBackfillDone(pair), []byte{1})

	seedEng := newFutureEngine(seed, 1)
	cfg, _ := seedEng.GetMarketConfig(pair)
	posStore := &svPositionStore{sv: seed}
	alice := &future.Position{
		ID: "alice_long", Owner: "alice", Pair: pair, Side: future.Long,
		EntryPrice: entry, EntryNotionalNumerator: new(big.Int).Mul(entry, qty),
		Quantity: qty, Margin: scale, Status: future.StatusOpen, OpenHeight: 1,
		LastCumulativeFunding: new(big.Int),
	}
	bob := &future.Position{
		ID: "bob_short", Owner: "bob", Pair: pair, Side: future.Short,
		EntryPrice: entry, EntryNotionalNumerator: new(big.Int).Mul(entry, qty),
		Quantity: qty, Margin: new(big.Int).Mul(big.NewInt(10), scale),
		Status: future.StatusOpen, OpenHeight: 1, LastCumulativeFunding: new(big.Int),
	}
	_ = posStore.SetPosition(alice)
	_ = posStore.SetPosition(bob)
	seedEng.RefreshLiquidationIndex(alice, cfg)
	seedEng.RefreshLiquidationIndex(bob, cfg)

	baseBid := new(big.Int).Mul(big.NewInt(95), scale)
	step := big.NewInt(700_000)                                          
	for i := 0; i < 500; i++ {
		p := new(big.Int).Add(baseBid, new(big.Int).Mul(step, big.NewInt(int64(i))))
		seedPerfOrder(t, seed, pair, fmt.Sprintf("fish_%03d", i), fmt.Sprintf("fish_ord_%03d", i), future.Long, p, qty, 10)
	}

	sv, read := newCountingOverlayStateView(seed)
	if err := checkFutureLiquidations(sv, pair, height); err != nil {
		t.Fatalf("checkFutureLiquidations: %v", err)
	}
	                                                                                                 
	if sv.orderbookScans > 2 {
		t.Fatalf("fishing bids caused excessive orderbook batches=%d (want <= 2)", sv.orderbookScans)
	}
	AuditGlobalConservationDiff(sv.Diff(), height, read)
}

func TestFutureLiquidationPerformance_OrderbookPaginationBoundaries(t *testing.T) {
	                                                                              
	                                                                               
	for _, n := range []int{199, 200, 201} {
		t.Run(fmt.Sprintf("valid_orders_%d", n), func(t *testing.T) {
			const pair = "BTC_USDT"
			const height = uint64(200)
			scale := new(big.Int).Set(future.PriceScale)
			unitQty := new(big.Int).Quo(scale, big.NewInt(10))            
			totalQty := new(big.Int).Mul(unitQty, big.NewInt(int64(n)))
			entry := new(big.Int).Mul(big.NewInt(100), scale)
			mark := new(big.Int).Mul(big.NewInt(994), new(big.Int).Quo(scale, big.NewInt(10)))        
			margin := future.CalcRequiredMargin(totalQty, entry, 100)                                            

			seed := newMemStateView()
			seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
			seed.Set(keys.KeySpotLastPrice(pair), entry.Bytes())
			seed.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
			seed.Set(keys.KeyFutureLiqIndexBackfillDone(pair), []byte{1})

			seedEng := newFutureEngine(seed, 1)
			cfg, _ := seedEng.GetMarketConfig(pair)
			posStore := &svPositionStore{sv: seed}
			alice := &future.Position{
				ID: "alice_page", Owner: "alice", Pair: pair, Side: future.Long,
				EntryPrice: entry, EntryNotionalNumerator: new(big.Int).Mul(entry, totalQty),
				Quantity: totalQty, Margin: margin, Status: future.StatusOpen, OpenHeight: 1,
				LastCumulativeFunding: new(big.Int),
			}
			_ = posStore.SetPosition(alice)
			seedEng.RefreshLiquidationIndex(alice, cfg)

			validBid := new(big.Int).Mul(big.NewInt(992), new(big.Int).Quo(scale, big.NewInt(10)))                
			for i := 0; i < n; i++ {
				seedPerfOrder(t, seed, pair, fmt.Sprintf("m_%03d", i), fmt.Sprintf("ord_%03d", i), future.Long, validBid, unitQty, 10)
			}
			fishingBid := new(big.Int).Mul(big.NewInt(96), scale)                             
			seedPerfOrder(t, seed, pair, "fish", "fish_ord", future.Long, fishingBid, totalQty, 10)

			sv, read := newCountingOverlayStateView(seed)
			if err := checkFutureLiquidations(sv, pair, height); err != nil {
				t.Fatalf("checkFutureLiquidations n=%d: %v", n, err)
			}
			assertFutureMakerOpen(t, sv, "fish_ord", pb.OrderSide_BUY, fishingBid, "0")
			if sv.pairPosScans != 0 {
				obData, obOrdExists, _ := sv.Get(keys.KeyFutureAccountOrder("alice", pair, pb.FutureOrderStatus_FUTURE_ORDER_LIQUIDATED, height, "liq_ob_alice_page"))
				mkData, mkOrdExists, _ := sv.Get(keys.KeyFutureAccountOrder("alice", pair, pb.FutureOrderStatus_FUTURE_ORDER_LIQUIDATED, height, "liq_alice_page"))
				var obSt, mkSt pb.FutureOrderState
				_ = proto.Unmarshal(obData, &obSt)
				_ = proto.Unmarshal(mkData, &mkSt)
				t.Fatalf("full in-band orderbook fill should not invoke Plan A pair scan, got %d (obScans=%d obItems=%d obOrd=%v filled=%s mkOrd=%v mkAmt=%s totalQty=%s)",
					sv.pairPosScans, sv.orderbookScans, sv.orderbookItems, obOrdExists, obSt.FilledBase, mkOrdExists, mkSt.Amount, totalQty)
			}
			AuditGlobalConservationDiff(sv.Diff(), height, read)
		})
	}
}

func TestFutureLiquidationPerformance_FundingAndLiquidationReusesPairCache(t *testing.T) {
	                                                                           
	                                                                                  
	                                                                         
	const pair = "BTC_USDT"
	const height = uint64(200)
	scale := new(big.Int).Set(future.PriceScale)
	qty := new(big.Int).Set(scale)
	entry := new(big.Int).Mul(big.NewInt(100), scale)

	seed := newMemStateView()
	seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
	seed.Set(keys.KeySpotLastPrice(pair), entry.Bytes())
	seed.Set(keys.KeyFutureMarkPrice(pair), entry.Bytes())
	seed.Set(keys.KeyFutureSettleMarkPrice(pair), entry.Bytes())
	_ = (&svCumulativeFundingStore{sv: seed}).SetCumulativeFunding(pair, big.NewInt(75), big.NewInt(75))

	posStore := &svPositionStore{sv: seed}
	for i := 0; i < 50; i++ {
		_ = posStore.SetPosition(&future.Position{
			ID: fmt.Sprintf("fl_%03d", i), Owner: fmt.Sprintf("flo_%03d", i), Pair: pair, Side: future.Long,
			EntryPrice: entry, EntryNotionalNumerator: new(big.Int).Mul(entry, qty),
			Quantity: qty, Margin: big.NewInt(60_000_000),                                  
			Status: future.StatusOpen, OpenHeight: 1, LastCumulativeFunding: new(big.Int),
		})
	}
	for i := 0; i < 200; i++ {
		_ = posStore.SetPosition(&future.Position{
			ID: fmt.Sprintf("hl_%03d", i), Owner: fmt.Sprintf("hlo_%03d", i), Pair: pair, Side: future.Long,
			EntryPrice: entry, EntryNotionalNumerator: new(big.Int).Mul(entry, qty),
			Quantity: qty, Margin: new(big.Int).Mul(big.NewInt(10), scale),
			Status: future.StatusOpen, OpenHeight: 1, LastCumulativeFunding: new(big.Int),
		})
	}
	for i := 0; i < 250; i++ {
		_ = posStore.SetPosition(&future.Position{
			ID: fmt.Sprintf("hs_%03d", i), Owner: fmt.Sprintf("hso_%03d", i), Pair: pair, Side: future.Short,
			EntryPrice: entry, EntryNotionalNumerator: new(big.Int).Mul(entry, qty),
			Quantity: qty, Margin: new(big.Int).Mul(big.NewInt(10), scale),
			Status: future.StatusOpen, OpenHeight: 1, LastCumulativeFunding: new(big.Int),
		})
	}

	sv, read := newCountingOverlayStateView(seed)
	eng := newFutureEngineWithActivity(sv, height)
	if err := eng.ApplyPendingFundingForPair(pair); err != nil {
		t.Fatalf("ApplyPendingFundingForPair: %v", err)
	}
	if sv.pairPosScans != 1 {
		t.Fatalf("funding + Plan A liquidation pair_pos scans=%d, want 1", sv.pairPosScans)
	}
	AuditGlobalConservationDiff(sv.Diff(), height, read)
}

func TestFutureLiquidationPerformance_SmallQtyBandZeroFullScans(t *testing.T) {
	                                                                                                           
	                                                                       
	                                                      
	const pair = "BTC_USDT"
	scale := new(big.Int).Set(future.PriceScale)
	entry := new(big.Int).Mul(big.NewInt(100), scale)

	seed := newMemStateView()
	seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
	seed.Set(keys.KeyFutureMarkPrice(pair), entry.Bytes())
	seed.Set(keys.KeyFutureLiqIndexBackfillDone(pair), []byte{1})

	seedEng := newFutureEngine(seed, 1)
	cfg, _ := seedEng.GetMarketConfig(pair)
	posStore := &svPositionStore{sv: seed}
	for i := 0; i < 1000; i++ {
		p := &future.Position{
			ID: fmt.Sprintf("hl_%04d", i), Owner: fmt.Sprintf("ho_%04d", i), Pair: pair, Side: future.Long,
			EntryPrice: entry, EntryNotionalNumerator: new(big.Int).Mul(entry, scale),
			Quantity: scale, Margin: new(big.Int).Mul(big.NewInt(50), scale), Status: future.StatusOpen, OpenHeight: 1,
			LastCumulativeFunding: big.NewInt(0),
		}
		_ = posStore.SetPosition(p)
		seedEng.RefreshLiquidationIndex(p, cfg)
	}
	for i := 1; i <= 10; i++ {
		q := big.NewInt(int64(i))
		mm := future.CalcMaintenanceMargin(future.CalcNotional(q, entry), cfg.MaintenanceMarginRateOrDefault())
		margin := new(big.Int).Add(mm, big.NewInt(1))
		p := &future.Position{
			ID: fmt.Sprintf("small_%02d", i), Owner: fmt.Sprintf("so_%02d", i), Pair: pair, Side: future.Long,
			EntryPrice: entry, EntryNotionalNumerator: new(big.Int).Mul(entry, q),
			Quantity: q, Margin: margin, Status: future.StatusOpen, OpenHeight: 1,
			LastCumulativeFunding: big.NewInt(0),
		}
		_ = posStore.SetPosition(p)
		seedEng.RefreshLiquidationIndex(p, cfg)
		consLiq := future.CalcConservativeLiquidationPrice(p, p.Margin, cfg.MaintenanceMarginRateOrDefault())
		if consLiq.Cmp(entry) < 0 || future.ShouldLiquidatePosition(p, p.Margin, entry, cfg.MaintenanceMarginRateOrDefault()) {
			t.Fatalf("test setup small_%02d: want consLiq(%s) >= entry(%s) and healthy", i, consLiq, entry)
		}
	}

	sv, _ := newCountingOverlayStateView(seed)
	for block := uint64(1); block <= 10; block++ {
		                                                                                   
		mark := new(big.Int).Add(entry, big.NewInt(int64(block*100)))
		sv.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
		if err := checkFutureLiquidations(sv, pair, 100+block); err != nil {
			t.Fatalf("block %d checkFutureLiquidations: %v", block, err)
		}
	}
	if sv.pairPosScans != 0 {
		t.Fatalf("10 blocks with 1000 healthy + 10 small-qty positions triggered pairPosScans=%d, want 0", sv.pairPosScans)
	}
	liqWrites := 0
	for _, op := range sv.Diff() {
		if strings.HasPrefix(op.Key, "v1_future_liq_") {
			liqWrites++
		}
	}
	if liqWrites != 0 {
		t.Fatalf("healthy non-stale candidates caused redundant liq index writes=%d, want 0", liqWrites)
	}
}

func TestFutureLiquidationPerformance_TruncationContinuationBoundaries(t *testing.T) {
	                                                                                                          
	const pair = "BTC_USDT"
	const scanLimit = 5
	const scanBuffer = 2
	scale := new(big.Int).Set(future.PriceScale)
	entry := new(big.Int).Mul(big.NewInt(100), scale)
	mark := new(big.Int).Mul(big.NewInt(90), scale)                                                

	for _, n := range []int{4, 5, 6} {
		t.Run(fmt.Sprintf("at_risk_%d", n), func(t *testing.T) {
			seed := newMemStateView()
			seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
			seed.Set(keys.KeyFutureMarkPrice(pair), mark.Bytes())
			seed.Set(keys.KeyFutureLiqIndexBackfillDone(pair), []byte{1})
			seed.Set(keys.KeyFutureInsuranceFund(pair), new(big.Int).Mul(big.NewInt(1000), scale).Bytes())

			seedEng := newFutureEngine(seed, 1)
			cfg, _ := seedEng.GetMarketConfig(pair)
			posStore := &svPositionStore{sv: seed}
			for i := 0; i < n; i++ {
				p := &future.Position{
					ID: fmt.Sprintf("risk_%02d", i), Owner: fmt.Sprintf("ro_%02d", i), Pair: pair, Side: future.Long,
					EntryPrice: entry, EntryNotionalNumerator: new(big.Int).Mul(entry, scale),
					Quantity: scale, Margin: new(big.Int).Mul(big.NewInt(5), scale), Status: future.StatusOpen, OpenHeight: 1,
					LastCumulativeFunding: big.NewInt(0),
				}
				_ = posStore.SetPosition(p)
				seedEng.RefreshLiquidationIndex(p, cfg)
			}
			                                       
			counter := &future.Position{
				ID: "short_counter", Owner: "bob", Pair: pair, Side: future.Short,
				EntryPrice: entry, EntryNotionalNumerator: new(big.Int).Mul(entry, new(big.Int).Mul(big.NewInt(int64(n)), scale)),
				Quantity: new(big.Int).Mul(big.NewInt(int64(n)), scale),
				Margin:   new(big.Int).Mul(big.NewInt(500), scale), Status: future.StatusOpen, OpenHeight: 1,
				LastCumulativeFunding: big.NewInt(0),
			}
			_ = posStore.SetPosition(counter)
			seedEng.RefreshLiquidationIndex(counter, cfg)

			sv, read := newCountingOverlayStateView(seed)
			needsContinue, err := checkFutureLiquidationsWithOptions(sv, pair, 100, nil, nil, scanLimit, scanBuffer)
			if err != nil {
				t.Fatalf("block 100 liquidation n=%d: %v", n, err)
			}
			wantContinue := n > scanLimit
			if needsContinue != wantContinue {
				t.Fatalf("n=%d needsContinue=%v, want %v", n, needsContinue, wantContinue)
			}
			if needsContinue {
				scheduleFutureLiqDue(sv, pair, 101)
				if _, exists, _ := sv.Get(keys.KeyFutureLiqDue(101, pair)); !exists {
					t.Fatalf("expected KeyFutureLiqDue(101, %s) to be scheduled", pair)
				}
				                                                                                                     
				if err := processFutureBlockHooks(sv, 101, nil, nil); err != nil {
					t.Fatalf("block 101 continuation hooks: %v", err)
				}
				if _, exists, _ := sv.Get(keys.KeyFutureLiqDue(101, pair)); exists {
					t.Fatalf("KeyFutureLiqDue(101) should be deleted on block 101")
				}
				if _, exists, _ := sv.Get(keys.KeyFutureLiqDue(102, pair)); exists {
					t.Fatalf("KeyFutureLiqDue(102) should NOT be scheduled after draining remaining position")
				}
			}
			for i := 0; i < n; i++ {
				if _, exists, _ := sv.Get(keys.KeyFuturePosition(fmt.Sprintf("risk_%02d", i))); exists {
					t.Fatalf("n=%d: risk_%02d remained open after liquidation", n, i)
				}
			}
			AuditGlobalConservationDiff(sv.Diff(), 101, read)
		})
	}

	t.Run("healthy_small_qty_overflow_never_schedules_continuation", func(t *testing.T) {
		seed := newMemStateView()
		seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
		seed.Set(keys.KeyFutureMarkPrice(pair), entry.Bytes())
		seed.Set(keys.KeyFutureLiqIndexBackfillDone(pair), []byte{1})

		seedEng := newFutureEngine(seed, 1)
		cfg, _ := seedEng.GetMarketConfig(pair)
		posStore := &svPositionStore{sv: seed}
		for i := 0; i < 6; i++ {
			q := big.NewInt(1)
			p := &future.Position{
				ID: fmt.Sprintf("hs_%02d", i), Owner: fmt.Sprintf("hso_%02d", i), Pair: pair, Side: future.Long,
				EntryPrice: entry, EntryNotionalNumerator: new(big.Int).Mul(entry, q),
				Quantity: q, Margin: big.NewInt(1), Status: future.StatusOpen, OpenHeight: 1,
				LastCumulativeFunding: big.NewInt(0),
			}
			_ = posStore.SetPosition(p)
			seedEng.RefreshLiquidationIndex(p, cfg)
			consLiq := future.CalcConservativeLiquidationPrice(p, p.Margin, cfg.MaintenanceMarginRateOrDefault())
			if consLiq.Cmp(entry) < 0 || future.ShouldLiquidatePosition(p, p.Margin, entry, cfg.MaintenanceMarginRateOrDefault()) {
				t.Fatalf("test setup hs_%02d: want consLiq(%s) >= entry(%s) and healthy", i, consLiq, entry)
			}
		}
		sv, _ := newCountingOverlayStateView(seed)
		needsContinue, err := checkFutureLiquidationsWithOptions(sv, pair, 100, nil, nil, scanLimit, scanBuffer)
		if err != nil {
			t.Fatalf("checkFutureLiquidationsWithOptions: %v", err)
		}
		if needsContinue {
			t.Fatalf("healthy small-qty positions must NOT trigger liq_due continuation (liquidatedCount=0)")
		}
	})
}

func TestFutureLiquidationPerformance_ZeroRateFundingZeroLiqIndexWrites(t *testing.T) {
	                                                              
	                                                                                       
	const pair = "BTC_USDT"
	const height = uint64(200)
	scale := new(big.Int).Set(future.PriceScale)
	entry := new(big.Int).Mul(big.NewInt(100), scale)

	seed := newMemStateView()
	seed.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
	seed.Set(keys.KeyFutureSpotEMA(pair), entry.Bytes())
	seed.Set(keys.KeyFutureEMA(pair), entry.Bytes())                            
	seed.Set(keys.KeyFutureMarkPrice(pair), entry.Bytes())
	seed.Set(keys.KeyFutureLiqIndexBackfillDone(pair), []byte{1})
	seed.Set(keys.KeyFutureFundingDue(height, pair), []byte(pair))

	seedEng := newFutureEngine(seed, 1)
	cfg, _ := seedEng.GetMarketConfig(pair)
	posStore := &svPositionStore{sv: seed}
	for i := 0; i < 250; i++ {
		lp := &future.Position{
			ID: fmt.Sprintf("zl_%03d", i), Owner: fmt.Sprintf("zlo_%03d", i), Pair: pair, Side: future.Long,
			EntryPrice: entry, EntryNotionalNumerator: new(big.Int).Mul(entry, scale),
			Quantity: scale, Margin: new(big.Int).Mul(big.NewInt(50), scale), Status: future.StatusOpen, OpenHeight: 1,
			LastCumulativeFunding: big.NewInt(0),
		}
		sp := &future.Position{
			ID: fmt.Sprintf("zs_%03d", i), Owner: fmt.Sprintf("zso_%03d", i), Pair: pair, Side: future.Short,
			EntryPrice: entry, EntryNotionalNumerator: new(big.Int).Mul(entry, scale),
			Quantity: scale, Margin: new(big.Int).Mul(big.NewInt(50), scale), Status: future.StatusOpen, OpenHeight: 1,
			LastCumulativeFunding: big.NewInt(0),
		}
		_ = posStore.SetPosition(lp)
		_ = posStore.SetPosition(sp)
		seedEng.RefreshLiquidationIndex(lp, cfg)
		seedEng.RefreshLiquidationIndex(sp, cfg)
	}

	sv, read := newCountingOverlayStateView(seed)
	if err := processFutureBlockHooks(sv, height, nil, nil); err != nil {
		t.Fatalf("processFutureBlockHooks: %v", err)
	}
	liqWrites := 0
	for _, op := range sv.Diff() {
		if strings.HasPrefix(op.Key, "v1_future_liq_") {
			liqWrites++
		}
	}
	if liqWrites != 0 {
		t.Fatalf("rate==0 funding settlement block wrote %d v1_future_liq_ keys, want 0", liqWrites)
	}
	AuditGlobalConservationDiff(sv.Diff(), height, read)
}
