                                                                             
                                                                                                                        
                                                                                                  
package reporter

import (
	"context"
	"crypto/mldsa"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"dex/interfaces"
	"dex/oracle/consensus"
	"dex/oracle/fetch"
	"dex/oracle/wasm"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
)

                                                                                                        
type RegistrySnapshot struct {
	ChainID         uint64
	Height          uint64
	BlockTsSec      int64
	GlobalConfig    *pb.OracleGlobalConfig
	Modules         map[string]*pb.OracleModule
	Sources         map[string]*pb.OracleSource
	Feeds           []*pb.OracleFeed
	MarketSchedules map[string]*pb.OracleMarketSchedule                                                                     
}

                                                                                               
type TxSigner interface {
	Address() string
	Sign(tx *pb.AnyTx) (string, error)
}

type secp256k1Signer struct {
	addr   string
	signer interfaces.NodeSigner
}

                                                                                 
func NewSecp256k1Signer(address string, nodeSigner interfaces.NodeSigner) TxSigner {
	return &secp256k1Signer{addr: address, signer: nodeSigner}
}

func (s *secp256k1Signer) Address() string                { return s.addr }
func (s *secp256k1Signer) Sign(tx *pb.AnyTx) (string, error) { return txverify.SignWithSigner(tx, s.signer) }

type mldsa65Signer struct {
	addr string
	priv *mldsa.PrivateKey
}

                                                                                         
func NewMLDSA65Signer(priv *mldsa.PrivateKey) (TxSigner, error) {
	if priv == nil {
		return nil, fmt.Errorf("nil ML-DSA-65 private key")
	}
	addr, ok := protocol.DerivePQAddress(protocol.PQAddressVersionMLDSA65, priv.PublicKey().Bytes())
	if !ok {
		return nil, fmt.Errorf("failed to derive pq1 address from ML-DSA-65 key")
	}
	return &mldsa65Signer{addr: addr, priv: priv}, nil
}

func (s *mldsa65Signer) Address() string                { return s.addr }
func (s *mldsa65Signer) Sign(tx *pb.AnyTx) (string, error) { return txverify.SignWithMLDSA65(tx, s.priv) }

type roundCursor struct {
	configVersion uint64
	interval      uint64
	round         uint64
}

func (c roundCursor) sameEpoch(o roundCursor) bool {
	return c.configVersion == o.configVersion && c.interval == o.interval
}

type prefetchedQuotes struct {
	chainID       uint64
	configVersion uint64
	fetchedAt     time.Time
	quotes        []*pb.OracleFeedQuote
}

                                                    
type Config struct {
	RoundProvider    func() (round, configVersion, interval uint64, ok bool)                                                                                        
	SnapshotProvider func(ctx context.Context) (*RegistrySnapshot, error)
	TxSubmitter      func(ctx context.Context, tx *pb.AnyTx) error
	Signer           TxSigner
	Fetcher          *fetch.Fetcher
	Sandbox          *wasm.Sandbox
	PollInterval     time.Duration
	PrefetchInterval time.Duration                                                                   
	PrefetchMaxAge   time.Duration                                                  
	MaxConcurrency   int
	NowFunc          func() time.Time
}

                                                                                    
type Reporter struct {
	cfg Config

	mu           sync.Mutex
	lastReported roundCursor
	hasReported  bool
	lastAttempt  roundCursor
	hasAttempted bool
	pending      roundCursor
	pendingTx    *pb.AnyTx
	cached       *prefetchedQuotes
	lastPrefetch time.Time
	stopCh       chan struct{}
	wg           sync.WaitGroup
	wakeCh       chan struct{}
	prefetchCh   chan struct{}
}

                                          
func NewReporter(cfg Config) (*Reporter, error) {
	if cfg.SnapshotProvider == nil || cfg.TxSubmitter == nil || cfg.Signer == nil || cfg.Fetcher == nil || cfg.Sandbox == nil {
		return nil, fmt.Errorf("reporter requires SnapshotProvider, TxSubmitter, Signer, Fetcher and Sandbox")
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = time.Second
	}
	if cfg.PrefetchInterval <= 0 {
		cfg.PrefetchInterval = 2 * time.Second
	}
	if cfg.PrefetchMaxAge <= 0 {
		cfg.PrefetchMaxAge = 15 * time.Second
	}
	if cfg.MaxConcurrency <= 0 {
		cfg.MaxConcurrency = 8
	}
	if cfg.NowFunc == nil {
		cfg.NowFunc = time.Now
	}
	return &Reporter{
		cfg:        cfg,
		wakeCh:     make(chan struct{}, 1),
		prefetchCh: make(chan struct{}, 1),
	}, nil
}

                                                                                                  
func (r *Reporter) NotifyBlock() {
	if r == nil || r.wakeCh == nil {
		return
	}
	select {
	case r.wakeCh <- struct{}{}:
	default:
	}
}

func (r *Reporter) requestPrefetch() {
	if r == nil || r.prefetchCh == nil {
		return
	}
	select {
	case r.prefetchCh <- struct{}{}:
	default:
	}
}

                                                                                                                                       
func (r *Reporter) Start(ctx context.Context) {
	r.mu.Lock()
	if r.stopCh != nil {
		r.mu.Unlock()
		return
	}
	stopCh := make(chan struct{})
	r.stopCh = stopCh
	if r.cfg.RoundProvider != nil {
		r.wg.Add(2)
		r.mu.Unlock()
		go r.prefetchLoop(ctx, stopCh)
		go r.submitLoop(ctx, stopCh)
		return
	}
	r.wg.Add(1)
	r.mu.Unlock()

	go func() {
		defer r.wg.Done()
		ticker := time.NewTicker(r.cfg.PollInterval)
		defer ticker.Stop()
		for {
			_, _ = r.RunOnce(ctx)
			select {
			case <-ctx.Done():
				return
			case <-stopCh:
				return
			case <-ticker.C:
			}
		}
	}()
}

                                                     
func (r *Reporter) Stop() {
	r.mu.Lock()
	stopCh := r.stopCh
	r.stopCh = nil
	r.mu.Unlock()
	if stopCh != nil {
		close(stopCh)
		r.wg.Wait()
	}
}

func (r *Reporter) prefetchLoop(ctx context.Context, stopCh <-chan struct{}) {
	defer r.wg.Done()
	ticker := time.NewTicker(r.cfg.PrefetchInterval)
	defer ticker.Stop()
	minGap := 500 * time.Millisecond
	if r.cfg.PrefetchInterval < minGap {
		minGap = r.cfg.PrefetchInterval
	}
	run := func(respectGap bool) {
		if respectGap {
			r.mu.Lock()
			tooSoon := !r.lastPrefetch.IsZero() && r.cfg.NowFunc().Sub(r.lastPrefetch) < minGap
			r.mu.Unlock()
			if tooSoon {
				return
			}
		}
		if r.RefreshCache(ctx) {
			r.NotifyBlock()
		}
	}
	run(false)
	for {
		select {
		case <-ctx.Done():
			return
		case <-stopCh:
			return
		case <-r.prefetchCh:
			run(true)
		case <-ticker.C:
			run(false)
		}
	}
}

func (r *Reporter) submitLoop(ctx context.Context, stopCh <-chan struct{}) {
	defer r.wg.Done()
	ticker := time.NewTicker(r.cfg.PollInterval)
	defer ticker.Stop()
	for {
		_, _ = r.SubmitCached(ctx)
		select {
		case <-ctx.Done():
			return
		case <-stopCh:
			return
		case <-r.wakeCh:
		case <-ticker.C:
		}
	}
}

                                                                                                                      
func (r *Reporter) RefreshCache(ctx context.Context) bool {
	if r.cfg.RoundProvider != nil {
		round, _, _, ok := r.cfg.RoundProvider()
		if !ok || round == 0 {
			return false
		}
	}
	r.mu.Lock()
	r.lastPrefetch = r.cfg.NowFunc()
	r.mu.Unlock()
	snap, err := r.cfg.SnapshotProvider(ctx)
	if err != nil || snap == nil || snap.GlobalConfig == nil {
		return false
	}
	now := r.cfg.NowFunc()
	quotes := r.fetchQuotes(ctx, snap, now.Unix())
	if len(quotes) == 0 {
		return false
	}
	r.mu.Lock()
	r.cached = &prefetchedQuotes{
		chainID:       snap.ChainID,
		configVersion: snap.GlobalConfig.ConfigVersion,
		fetchedAt:     now,
		quotes:        quotes,
	}
	r.mu.Unlock()
	return true
}

                                                                                                             
func (r *Reporter) SubmitCached(ctx context.Context) (*pb.AnyTx, error) {
	if r.cfg.RoundProvider == nil {
		return nil, nil
	}
	round, cfgVer, interval, ok := r.cfg.RoundProvider()
	if !ok || round == 0 {
		return nil, nil
	}
	if interval == 0 {
		interval = protocol.ProductionOracleRoundIntervalBlocks
	}
	cur := roundCursor{configVersion: cfgVer, interval: interval, round: round}
	now := r.cfg.NowFunc()
	r.mu.Lock()
	if r.hasReported && cur.sameEpoch(r.lastReported) && cur.round <= r.lastReported.round {
		r.mu.Unlock()
		return nil, nil
	}
	if r.pendingTx != nil && r.pending == cur {
		cachedTx := r.pendingTx
		r.mu.Unlock()
		return r.submitTx(ctx, cur, cachedTx)
	}
	c := r.cached
	if c == nil || len(c.quotes) == 0 || now.Sub(c.fetchedAt) > r.cfg.PrefetchMaxAge || c.configVersion != cfgVer {
		r.mu.Unlock()
		r.requestPrefetch()
		return nil, nil
	}
	chainID := c.chainID
	quotes := append([]*pb.OracleFeedQuote(nil), c.quotes...)
	r.mu.Unlock()

	tx, err := r.buildAndSignTx(chainID, cur.round, quotes)
	if err != nil {
		return nil, err
	}
	return r.submitTx(ctx, cur, tx)
}

type parsedSourceResult struct {
	src   *pb.OracleSource
	quote *wasm.ParsedQuote
	err   error
}

                                                                                                                                               
                                                                                                                        
func (r *Reporter) RunOnce(ctx context.Context) (*pb.AnyTx, error) {
	if r.cfg.RoundProvider != nil {
		round, cfgVer, interval, ok := r.cfg.RoundProvider()
		if !ok || round == 0 {
			return nil, nil
		}
		cur := roundCursor{configVersion: cfgVer, interval: interval, round: round}
		r.mu.Lock()
		skip := r.hasReported && cur.sameEpoch(r.lastReported) && cur.round <= r.lastReported.round
		r.mu.Unlock()
		if skip {
			return nil, nil
		}
	}
	snap, err := r.cfg.SnapshotProvider(ctx)
	if err != nil || snap == nil || snap.GlobalConfig == nil {
		return nil, err
	}
	interval := snap.GlobalConfig.RoundIntervalBlocks
	if interval == 0 {
		interval = protocol.ProductionOracleRoundIntervalBlocks
	}
	                                                                                                                                 
	                                                                                                       
	round := protocol.OracleRoundForHeight(snap.Height+1, interval)
	if round == 0 {
		return nil, nil
	}
	cur := roundCursor{configVersion: snap.GlobalConfig.ConfigVersion, interval: interval, round: round}

	r.mu.Lock()
	if r.hasReported && cur.sameEpoch(r.lastReported) && cur.round <= r.lastReported.round {
		r.mu.Unlock()
		return nil, nil
	}
	if r.pendingTx != nil && r.pending == cur {
		cached := r.pendingTx
		r.mu.Unlock()
		if err := r.cfg.TxSubmitter(ctx, cached); err != nil {
			return nil, fmt.Errorf("submit OracleReportTx: %w", err)
		}
		r.mu.Lock()
		r.pendingTx = nil
		r.lastReported = cur
		r.hasReported = true
		r.mu.Unlock()
		return cached, nil
	}
	if r.hasAttempted && r.lastAttempt == cur {
		r.mu.Unlock()
		return nil, nil
	}
	r.mu.Unlock()

	now := r.cfg.NowFunc()
	quotes := r.fetchQuotes(ctx, snap, now.Unix())

	r.mu.Lock()
	r.lastAttempt = cur
	r.hasAttempted = true
	if len(quotes) > 0 {
		r.cached = &prefetchedQuotes{
			chainID:       snap.ChainID,
			configVersion: snap.GlobalConfig.ConfigVersion,
			fetchedAt:     now,
			quotes:        quotes,
		}
	}
	r.mu.Unlock()

	if len(quotes) == 0 {
		return nil, nil
	}

	tx, err := r.buildAndSignTx(snap.ChainID, round, quotes)
	if err != nil {
		return nil, err
	}
	return r.submitTx(ctx, cur, tx)
}

func (r *Reporter) fetchQuotes(ctx context.Context, snap *RegistrySnapshot, nowSec int64) []*pb.OracleFeedQuote {
	isOpenOrWarming := func(feedID string) bool {
		if len(snap.MarketSchedules) == 0 {
			return true
		}
		sched, ok := snap.MarketSchedules[feedID]
		if !ok || sched == nil {
			return true
		}
		                                                                                          
		return consensus.IsScheduledOpen(sched, nowSec) || consensus.IsScheduledOpen(sched, nowSec+120)
	}

	                                                                                                                              
	neededPrimary := make(map[string]*pb.OracleSource)
	enabledFeeds := make([]*pb.OracleFeed, 0, len(snap.Feeds))
	for _, f := range snap.Feeds {
		if f == nil || !f.Enabled || !isOpenOrWarming(f.FeedId) {
			continue
		}
		enabledFeeds = append(enabledFeeds, f)
		for _, sid := range f.SourceIds {
			if src, ok := snap.Sources[sid]; ok && src != nil && src.Enabled && !fetch.IsFallbackSource(src) {
				neededPrimary[sid] = src
			}
		}
	}
	sort.Slice(enabledFeeds, func(i, j int) bool { return enabledFeeds[i].FeedId < enabledFeeds[j].FeedId })
	r.cfg.Fetcher.SetBatchSources(neededPrimary)

	                                                         
	results := make(map[string]parsedSourceResult, len(neededPrimary))
	var resMu sync.Mutex
	fetchSet := func(targets map[string]*pb.OracleSource) {
		if len(targets) == 0 {
			return
		}
		var wg sync.WaitGroup
		sem := make(chan struct{}, r.cfg.MaxConcurrency)
		for sid, src := range targets {
			sid, src := sid, src
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				mod, ok := snap.Modules[src.ModuleId]
				if !ok || mod == nil || !mod.Enabled {
					return
				}
				fetched, err := r.cfg.Fetcher.FetchSource(ctx, src)
				if err != nil {
					resMu.Lock()
					results[sid] = parsedSourceResult{src: src, err: err}
					resMu.Unlock()
					return
				}
				parsed, err := r.cfg.Sandbox.Parse(ctx, mod, src.ParseSpec, fetched.RawBody)
				resMu.Lock()
				results[sid] = parsedSourceResult{src: src, quote: parsed, err: err}
				resMu.Unlock()
			}()
		}
		wg.Wait()
	}
	fetchSet(neededPrimary)

	                                                                                                     
	aggregateFeed := func(f *pb.OracleFeed) (*pb.OracleFeedQuote, error) {
		var samples []fetch.SourceQuote
		for idx, sid := range f.SourceIds {
			rItem, ok := results[sid]
			if !ok || rItem.err != nil || rItem.quote == nil {
				continue
			}
			samples = append(samples, fetch.SourceQuote{
				Source:      rItem.src,
				SourceIndex: uint32(idx),
				PriceWad:    rItem.quote.PriceWad,
				SourceTsSec: rItem.quote.SourceTsSec,
			})
		}
		return fetch.AggregateLocalQuotes(f, samples, nowSec)
	}

	quotes := make([]*pb.OracleFeedQuote, 0, len(enabledFeeds))
	needFallbackFeeds := make([]*pb.OracleFeed, 0)
	fallbackTargets := make(map[string]*pb.OracleSource)
	for _, f := range enabledFeeds {
		if q, err := aggregateFeed(f); err == nil && q != nil {
			quotes = append(quotes, q)
			continue
		}
		hasFallback := false
		for _, sid := range f.SourceIds {
			if src, ok := snap.Sources[sid]; ok && src != nil && src.Enabled && fetch.IsFallbackSource(src) {
				fallbackTargets[sid] = src
				hasFallback = true
			}
		}
		if hasFallback {
			needFallbackFeeds = append(needFallbackFeeds, f)
		}
	}
	if len(fallbackTargets) > 0 {
		r.cfg.Fetcher.SetBatchSources(fallbackTargets)
		fetchSet(fallbackTargets)
		for _, f := range needFallbackFeeds {
			if q, err := aggregateFeed(f); err == nil && q != nil {
				quotes = append(quotes, q)
			}
		}
	}
	                                                                                                       
	sort.Slice(quotes, func(i, j int) bool { return quotes[i].FeedId < quotes[j].FeedId })
	if len(quotes) > protocol.OracleMaxQuotesPerReport {
		quotes = quotes[:protocol.OracleMaxQuotesPerReport]
	}
	return quotes
}

func (r *Reporter) buildAndSignTx(chainID, round uint64, quotes []*pb.OracleFeedQuote) (*pb.AnyTx, error) {
	                                                                     
	tx := &pb.AnyTx{
		Content: &pb.AnyTx_OracleReportTx{
			OracleReportTx: &pb.OracleReportTx{
				Base: &pb.BaseMessage{
					FromAddress: r.cfg.Signer.Address(),
					ChainId:     chainID,
					Fee:         strconv.FormatInt(protocol.MinRuntimeFeeRaw, 10),
					Nonce:       0,
				},
				Round:  round,
				Quotes: quotes,
			},
		},
	}
	if _, err := r.cfg.Signer.Sign(tx); err != nil {
		return nil, fmt.Errorf("sign OracleReportTx: %w", err)
	}
	return tx, nil
}

func (r *Reporter) submitTx(ctx context.Context, cur roundCursor, tx *pb.AnyTx) (*pb.AnyTx, error) {
	r.mu.Lock()
	r.pending = cur
	r.pendingTx = tx
	r.mu.Unlock()
	if err := r.cfg.TxSubmitter(ctx, tx); err != nil {
		if msg := err.Error(); strings.Contains(msg, "stale oracle report") || strings.Contains(msg, "already pending") || strings.Contains(msg, "duplicate oracle report") {
			r.mu.Lock()
			if r.pendingTx == tx {
				r.pendingTx = nil
			}
			r.mu.Unlock()
		}
		return nil, fmt.Errorf("submit OracleReportTx: %w", err)
	}
	r.mu.Lock()
	r.pendingTx = nil
	r.lastReported = cur
	r.hasReported = true
	r.mu.Unlock()
	return tx, nil
}
