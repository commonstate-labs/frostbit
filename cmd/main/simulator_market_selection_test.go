package main

import (
	"dex/assetid"
	"dex/config"
	"dex/future"
	"dex/keys"
	"dex/pb"
	"errors"
	"fmt"
	mrand "math/rand"
	"reflect"
	"testing"
	"time"
)

func TestSimFutureMarketSelectorEveryOwnerVisitsAllMarkets(t *testing.T) {
	pairs := buildSimTradingPairs(config.DefaultGenesisConfig())
	nodes := make([]*NodeInstance, 19)
	for i := range nodes {
		nodes[i] = &NodeInstance{Address: fmt.Sprintf("owner-%d", i)}
	}
	selector := newSimFutureMarketSelector(nodes, pairs, mrand.New(mrand.NewSource(17)))
	firstDecks := make([][]string, len(nodes))
	long, short := 0, 0
	for round := 0; round < 3; round++ {
		seen := make(map[*NodeInstance]map[string]bool)
		for i := 0; i < len(nodes)*len(pairs); i++ {
			attempt, ok := selector.next()
			if !ok || attempt.node != nodes[i%len(nodes)] {
				t.Fatal("each attempt must select exactly one local owner in round-robin order")
			}
			if seen[attempt.node] == nil {
				seen[attempt.node] = make(map[string]bool)
			}
			pair := attempt.pair.pairKey()
			if seen[attempt.node][pair] {
				t.Fatalf("owner %s repeated %s before visiting the full market pool", attempt.node.Address, pair)
			}
			seen[attempt.node][pair] = true
			if round == 0 {
				firstDecks[i%len(nodes)] = append(firstDecks[i%len(nodes)], pair)
			}
			switch attempt.side {
			case future.Long:
				long++
			case future.Short:
				short++
			default:
				t.Fatalf("invalid independent side %d", attempt.side)
			}
		}
		for _, node := range nodes {
			if len(seen[node]) != len(pairs) {
				t.Fatalf("owner %s saw %d/%d markets", node.Address, len(seen[node]), len(pairs))
			}
		}
	}
	for i := 1; i < len(nodes); i++ {
		if reflect.DeepEqual(firstDecks[0], firstDecks[i]) {
			t.Fatalf("owners 0 and %d ran a lockstep deck", i)
		}
	}
	if long < (long+short)*4/10 || short < (long+short)*4/10 {
		t.Fatalf("fixed-seed independent directions unexpectedly skewed: long=%d short=%d", long, short)
	}
}

func TestSimOrderAttemptBudgetPartitionTotals(t *testing.T) {
	for _, tc := range []struct{ target, partitions int64 }{{1, 1}, {5000, 19}, {5000, 5001}} {
		t.Run(fmt.Sprintf("%d_over_%d", tc.target, tc.partitions), func(t *testing.T) {
			spotTotal, futureTotal := 0, 0
			for owner := int64(0); owner < tc.partitions; owner++ {
				local := simEffectiveTargetTxsPerBlock(tc.target, tc.partitions, owner)
				var spot, futures simOrderAttemptBudget
				                                                               
				                                                                
				for tick := 0; tick < 2500; tick++ {
					futureTotal += futures.next(local, 800, 10*time.Millisecond, 5, true)
					if tick%10 == 0 {
						spotTotal += spot.next(local, 200, 100*time.Millisecond, 5, true)
					}
				}
			}
			if spotTotal != int(tc.target) || futureTotal != int(tc.target)*4 {
				t.Fatalf("single ADD opportunities spot=%d future=%d, want %d/%d", spotTotal, futureTotal, tc.target, tc.target*4)
			}
		})
	}
	for _, local := range []int64{263, 264} {
		var budget simOrderAttemptBudget
		count := 0
		for tick := 0; tick < 500; tick++ {
			count += budget.next(local, 800, 10*time.Millisecond, 5, true)
		}
		if count != int(local*800/1000) {
			t.Fatalf("local %d rounded up each tick: got %d", local, count)
		}
	}
}

func TestSimOrderAttemptBudgetPauseConfigurationAndUnusedCredit(t *testing.T) {
	var budget simOrderAttemptBudget
	for i := 0; i < 24; i++ {
		if got := budget.next(1, 200, 100*time.Millisecond, 5, true); got != 0 {
			t.Fatalf("low rate emitted early at tick %d: %d", i, got)
		}
	}
	budget.keepSpotPairCredit(999)
	if budget.carry != 1 {
		t.Fatal("spot must never carry more than one whole credit")
	}
	for i := 0; i < 1000; i++ {
		if got := budget.next(5000, 200, 100*time.Millisecond, 5, false); got != 0 {
			t.Fatal("paused budget emitted attempts")
		}
	}
	if got := budget.next(1, 200, 100*time.Millisecond, 5, true); got != 0 || budget.carry != 0 {
		t.Fatal("resume retained paused credit")
	}
	budget.keepSpotPairCredit(1)
	if got := budget.next(2, 200, 100*time.Millisecond, 5, true); got != 0 {
		t.Fatal("target change retained old credit")
	}
	budget.keepSpotPairCredit(1)
	if got := budget.next(2, 200, 100*time.Millisecond, 1, true); got != 0 {
		t.Fatal("rate change retained old credit")
	}
	var spot simOrderAttemptBudget
	attempts := 0
	for i := 0; i < 500; i++ {
		remaining := spot.next(1, 200, 100*time.Millisecond, 5, true)
		if takeSimOrderAttempts(&remaining, 2) {
			attempts += 2
		}
		spot.keepSpotPairCredit(remaining)
	}
	if attempts != 2 {
		t.Fatalf("low-rate spot pair should eventually receive two credits, got %d", attempts)
	}
}

type simCountingSpotPriceReader struct {
	calls int
	keys  []string
	fail  bool
}

func (r *simCountingSpotPriceReader) GetKVs(keys []string) (map[string][]byte, error) {
	r.calls++
	r.keys = append(r.keys, keys...)
	if r.fail {
		return nil, errors.New("unavailable")
	}
	result := make(map[string][]byte, len(keys))
	for _, key := range keys {
		result[key] = []byte{1}
	}
	return result, nil
}

func TestSimSpotPriceBatchesDeduplicateBeforeOneReadPerDatabase(t *testing.T) {
	for _, count := range []int{255, 256, 257, 5000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			readers := make([]*simCountingSpotPriceReader, 19)
			work := make(map[simSpotPriceReader][]string)
			for i := range readers {
				readers[i] = &simCountingSpotPriceReader{}
			}
			for i := 0; i < count; i++ {
				reader := readers[i%len(readers)]
				work[reader] = append(work[reader], keys.KeySpotLastPrice(fmt.Sprintf("pair-%d", i%7)))
			}
			values := loadSimSpotPriceBatches(work)
			for _, reader := range readers {
				if reader.calls != 1 || len(reader.keys) > 7 || len(values[reader]) != len(reader.keys) {
					t.Fatalf("read amplification: calls=%d keys=%d", reader.calls, len(reader.keys))
				}
			}
		})
	}
	failed := &simCountingSpotPriceReader{fail: true}
	if got := loadSimSpotPriceBatches(map[simSpotPriceReader][]string{failed: {"price"}}); len(got) != 0 {
		t.Fatal("failed price reads must not authorize a market")
	}
}

func simBudgetSpotFixture(t *testing.T, feeBalance string) (*TxSimulator, *NodeInstance, *simSpotOrderScenario) {
	t.Helper()
	s, node := newSimulatorAdmissionFixture(t, nil)
	pair := simTradingPair{BaseToken: assetid.BTC, QuoteToken: assetid.ETHUSDT, BaseDecimals: 8, QuoteDecimals: 6,
		MinPrice: 60000 * simUnit, MaxPrice: 70000 * simUnit, MinAmount: 1_000_000, MaxAmount: 2_000_000}
	syncSimulatorCapitalState(t, node.DBManager, 2, 0, node.Address, pair.BaseToken, "1000000000000000")
	syncSimulatorCapitalState(t, node.DBManager, 3, 0, node.Address, pair.QuoteToken, "1000000000000000")
	syncSimulatorCapitalState(t, node.DBManager, 4, 0, node.Address, assetid.FB, feeBalance)
	return s, node, newSimSpotOrderScenario([]simTradingPair{pair})
}

func TestSimSpotProductionTickCountsDepthAdds(t *testing.T) {
	s, node, state := simBudgetSpotFixture(t, "100000000000")
	now := time.Now()
	liquidity := newSimSpotLiquidityState(node, state.pairs[0])
	liquidity.lastReconcile = now
	state.liquidity[state.pairs[0].pairKey()] = liquidity
	if remaining := s.runSimSpotOrderAttempts(state, now, 1); remaining != 0 || node.TxPool.PendingLen() != 1 {
		t.Fatalf("one depth credit generated extra orders: remaining=%d pending=%d", remaining, node.TxPool.PendingLen())
	}
	if remaining := s.runSimSpotOrderAttempts(state, now, 2); remaining != 0 || node.TxPool.PendingLen() != 3 {
		t.Fatalf("two depth credits generated extra orders: remaining=%d pending=%d", remaining, node.TxPool.PendingLen())
	}
	if len(state.crosses) != 0 {
		t.Fatal("depth maintenance must not also create an unbudgeted cross")
	}
}

func TestSimSpotProductionTickCountsCrossAndPendingLeg(t *testing.T) {
	s, node, state := simBudgetSpotFixture(t, "1000")
	now := time.Now()
	pairKey := state.pairs[0].pairKey()
	liquidity := newSimSpotLiquidityState(node, state.pairs[0])
	liquidity.lastReconcile = now
	                                                                        
	                                                                        
	for i := 0; i < simSpotLiquidityLevels; i++ {
		liquidity.buyOrders[i].orderID = fmt.Sprintf("existing-buy-%d", i)
		liquidity.sellOrders[i].orderID = fmt.Sprintf("existing-sell-%d", i)
	}
	state.liquidity[pairKey] = liquidity
	if remaining := s.runSimSpotOrderAttempts(state, now, 1); remaining != 1 || node.TxPool.PendingLen() != 0 {
		t.Fatal("new spot pair must wait for two credits")
	}
	if remaining := s.runSimSpotOrderAttempts(state, now, 2); remaining != 0 || node.TxPool.PendingLen() != 1 {
		t.Fatalf("pair attempts/admissions confused: remaining=%d pending=%d", remaining, node.TxPool.PendingLen())
	}
	pending := state.crosses[pairKey]
	if pending == nil || pending.buyOrder.orderID != "" || pending.sellOrder.orderID == "" {
		t.Fatal("one fee budget should leave exactly the unadmitted BUY pending")
	}
	syncSimulatorCapitalState(t, node.DBManager, 5, 0, node.Address, assetid.FB, "100000000000")
	if remaining := s.runSimSpotOrderAttempts(state, now, 0); remaining != 0 || node.TxPool.PendingLen() != 1 {
		t.Fatal("pending BUY must not bypass a zero ADD budget")
	}
	if remaining := s.runSimSpotOrderAttempts(state, now, 1); remaining != 0 || node.TxPool.PendingLen() != 2 {
		t.Fatalf("pending BUY must consume exactly one credit: remaining=%d pending=%d", remaining, node.TxPool.PendingLen())
	}
	if pending.buyOrder.orderID == "" || node.TxPool.PendingAccountTxs(node.Address)[1].GetOrderTx().Side != pb.OrderSide_BUY {
		t.Fatal("pending leg did not resume through real admission")
	}
}

func TestSimMarketSelectorAndBudgetSteadyAllocations(t *testing.T) {
	pairs := buildSimTradingPairs(config.DefaultGenesisConfig())
	nodes := make([]*NodeInstance, 19)
	for i := range nodes {
		nodes[i] = &NodeInstance{Address: fmt.Sprint(i)}
	}
	selector := newSimFutureMarketSelector(nodes, pairs, mrand.New(mrand.NewSource(17)))
	for range len(nodes) * len(pairs) {
		selector.next()
	}
	var budget simOrderAttemptBudget
	allocs := testing.AllocsPerRun(100, func() {
		for range 5000 {
			selector.next()
			budget.next(264, 800, 10*time.Millisecond, 5, true)
		}
	})
	if allocs != 0 {
		t.Fatalf("5000 steady selector/budget operations allocated %v times", allocs)
	}
	t.Logf("19 owners, %d markets, 5000 selections: %.0f steady allocations; zero KV operations", len(pairs), allocs)
}

func BenchmarkSimMarketSelectorAndBudget(b *testing.B) {
	pairs := buildSimTradingPairs(config.DefaultGenesisConfig())
	nodes := make([]*NodeInstance, 19)
	selector := newSimFutureMarketSelector(nodes, pairs, mrand.New(mrand.NewSource(17)))
	for range len(nodes) * len(pairs) {
		selector.next()
	}
	var budget simOrderAttemptBudget
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		selector.next()
		budget.next(264, 800, 10*time.Millisecond, 5, true)
	}
}
