package incentive

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeTimer struct {
	ch chan time.Time
}

func (f *fakeTimer) C() <-chan time.Time { return f.ch }
func (f *fakeTimer) Stop() bool          { return true }

type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	delays  []time.Duration
	created chan *fakeTimer
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) NewTimer(d time.Duration) Timer {
	c.mu.Lock()
	c.delays = append(c.delays, d)
	c.mu.Unlock()
	ft := &fakeTimer{ch: make(chan time.Time, 1)}
	c.created <- ft
	return ft
}

type seqRand struct {
	vals []int64
	idx  int
}

func (r *seqRand) Int63n(n int64) int64 {
	v := r.vals[r.idx%len(r.vals)]
	r.idx++
	return v % n
}

type stubPriceProvider map[string]RefPriceQuote

func (s stubPriceProvider) GetRefPrice(_ context.Context, pair string) (RefPriceQuote, error) {
	q, ok := s[pair]
	if !ok {
		return RefPriceQuote{}, errors.New("price unavailable")
	}
	return q, nil
}

type stubBookSource struct {
	mu    sync.Mutex
	books map[string]OrderBookSnapshot
	seq   int
}

func (s *stubBookSource) GetOrderBook(_ context.Context, pair string, _ MarketType) (OrderBookSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.books[pair]
	if !ok {
		return OrderBookSnapshot{}, errors.New("book unavailable")
	}
	s.seq++
	b.SnapshotID = pair + "-" + time.Duration(s.seq).String()
	return b, nil
}

func TestSamplerIntervalsErrorIsolationAndIdempotency(t *testing.T) {
	now := time.Unix(1700000000, 0)
	store := NewMemoryEpochStore()

	                                                    
	dupSnap := SnapshotResult{
		SnapshotID: "dup-1",
		Valid:      true,
		UserScores: map[string]UserSnapshotScore{"0xalice": {Owner: "0xalice", Score: d("100")}},
	}
	require.NoError(t, store.RecordSnapshot(context.Background(), "ep-idemp", dupSnap))
	require.NoError(t, store.RecordSnapshot(context.Background(), "ep-idemp", dupSnap))
	scores, err := store.GetEpochOrderScores(context.Background(), "ep-idemp")
	require.NoError(t, err)
	require.True(t, scores["0xalice"].Equal(d("100")))

	clk := &fakeClock{now: now, created: make(chan *fakeTimer, 8)}
	rng := &seqRand{vals: []int64{0, int64(15 * time.Second), int64(30 * time.Second)}}
	var errPairs []string
	var errMu sync.Mutex

	sampler, err := NewSampler(
		SamplerConfig{
			Markets: []MarketConfig{
				{Pair: "BAD_PAIR", MarketType: MarketSpot, MaxSpread: d("0.01"), DecayExponent: 2},
				{Pair: "BTC_ETH.USDT", MarketType: MarketSpot, MaxSpread: d("0.01"), DecayExponent: 2},
			},
			MinInterval: 30 * time.Second,
			MaxInterval: 60 * time.Second,
			EpochIDFn:   func(time.Time) string { return "ep-run" },
			OnError: func(pair string, _ error) {
				errMu.Lock()
				errPairs = append(errPairs, pair)
				errMu.Unlock()
			},
		},
		stubPriceProvider{"BTC_ETH.USDT": {Pair: "BTC_ETH.USDT", Price: d("100"), ObservedAt: now}},
		&stubBookSource{books: map[string]OrderBookSnapshot{
			"BTC_ETH.USDT": {
				Pair:       "BTC_ETH.USDT",
				MarketType: MarketSpot,
				ObservedAt: now,
				Bids:       []OrderSnapshot{{Owner: "0xalice", Side: SideBuy, Price: d("99.5"), RemainingBase: d("2")}},
				Asks:       []OrderSnapshot{{Owner: "0xalice", Side: SideSell, Price: d("100.5"), RemainingBase: d("2")}},
			},
		}},
		store, clk, rng,
	)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- sampler.Run(ctx) }()

	                                                   
	for range 2 {
		ft := <-clk.created
		ft.ch <- now
	}
	<-clk.created
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)

	                                                                   
	clk.mu.Lock()
	require.Len(t, clk.delays, 3)
	for _, d := range clk.delays {
		require.GreaterOrEqual(t, d, 30*time.Second)
		require.LessOrEqual(t, d, 60*time.Second)
	}
	clk.mu.Unlock()

	                                                                                    
	errMu.Lock()
	require.Equal(t, []string{"BAD_PAIR", "BAD_PAIR"}, errPairs)
	errMu.Unlock()

	runScores, err := store.GetEpochOrderScores(context.Background(), "ep-run")
	require.NoError(t, err)
	                                                                                                               
	require.True(t, runScores["0xalice"].Sub(d("99.99875")).Abs().LessThan(d("0.001")), "got=%s", runScores["0xalice"])
}
