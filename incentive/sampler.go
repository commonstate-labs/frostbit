package incentive

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"time"
)

                                                     
type RealClock struct{}

func (RealClock) Now() time.Time              { return time.Now() }
func (RealClock) NewTimer(d time.Duration) Timer { return realTimer{time.NewTimer(d)} }

type realTimer struct{ *time.Timer }

func (t realTimer) C() <-chan time.Time { return t.Timer.C }

                                                                                
type CryptoRandSource struct{}

func (CryptoRandSource) Int63n(n int64) int64 {
	if n <= 1 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(n))
	if err != nil {
		return 0
	}
	return v.Int64()
}

                                                                                       
type SamplerConfig struct {
	Markets     []MarketConfig
	MinInterval time.Duration
	MaxInterval time.Duration
	EpochIDFn   func(time.Time) string
	OnError     func(pair string, err error)
}

func (c SamplerConfig) Validate() error {
	if len(c.Markets) == 0 || c.MinInterval <= 0 || c.MaxInterval < c.MinInterval || c.EpochIDFn == nil {
		return ErrInvalidConfig
	}
	for _, m := range c.Markets {
		if err := m.Validate(); err != nil {
			return err
		}
	}
	return nil
}

                                                                                                   
type Sampler struct {
	cfg   SamplerConfig
	price RefPriceProvider
	books OrderBookSource
	store EpochStore
	clock Clock
	rng   RandSource
}

func NewSampler(cfg SamplerConfig, price RefPriceProvider, books OrderBookSource, store EpochStore, clock Clock, rng RandSource) (*Sampler, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if price == nil || books == nil || store == nil {
		return nil, ErrInvalidConfig
	}
	if clock == nil {
		clock = RealClock{}
	}
	if rng == nil {
		rng = CryptoRandSource{}
	}
	return &Sampler{cfg: cfg, price: price, books: books, store: store, clock: clock, rng: rng}, nil
}

func (s *Sampler) nextInterval() time.Duration {
	span := s.cfg.MaxInterval - s.cfg.MinInterval
	if span <= 0 {
		return s.cfg.MinInterval
	}
	return s.cfg.MinInterval + time.Duration(s.rng.Int63n(int64(span)+1))
}

                                                                                                              
func (s *Sampler) SampleOnce(ctx context.Context) ([]SnapshotResult, error) {
	results := make([]SnapshotResult, 0, len(s.cfg.Markets))
	var errs []error
	for _, m := range s.cfg.Markets {
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		quote, err := s.price.GetRefPrice(ctx, m.Pair)
		if err != nil {
			s.reportErr(m.Pair, err)
			errs = append(errs, fmt.Errorf("%s ref price: %w", m.Pair, err))
			continue
		}
		book, err := s.books.GetOrderBook(ctx, m.Pair, m.MarketType)
		if err != nil {
			s.reportErr(m.Pair, err)
			errs = append(errs, fmt.Errorf("%s orderbook: %w", m.Pair, err))
			continue
		}
		if book.ObservedAt.IsZero() {
			book.ObservedAt = s.clock.Now()
		}
		res, err := ScoreSnapshot(book, quote, m)
		if err != nil {
			s.reportErr(m.Pair, err)
			errs = append(errs, err)
			continue
		}
		epochID := s.cfg.EpochIDFn(book.ObservedAt)
		if err := s.store.RecordSnapshot(ctx, epochID, res); err != nil {
			s.reportErr(m.Pair, err)
			errs = append(errs, err)
			continue
		}
		results = append(results, res)
	}
	return results, errors.Join(errs...)
}

                                                           
func (s *Sampler) Run(ctx context.Context) error {
	for {
		t := s.clock.NewTimer(s.nextInterval())
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C():
			_, _ = s.SampleOnce(ctx)
		}
	}
}

func (s *Sampler) reportErr(pair string, err error) {
	if s.cfg.OnError != nil {
		s.cfg.OnError(pair, err)
	}
}
