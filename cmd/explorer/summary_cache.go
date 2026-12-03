package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"dex/pb"
)

const (
	summaryFreshTTL          = 5 * time.Second
	summaryStaleTTL          = 60 * time.Second
	summaryMinRefreshGap     = time.Second
	wsSummaryTopic           = "summary"
	wsSummaryRefreshInterval = 5 * time.Second
	wsSummaryWarmMaxNodes    = 6
	summaryCacheMaxBytes     = 4 << 20
	summaryCacheMaxInflight  = 16
)

type cachedNodeSummary struct {
	summary    nodeSummary
	errs       []string
	fetchedAt  time.Time
	generation uint64
}

type summaryCache struct {
	cache      *boundedTTLCache[cachedNodeSummary]
	generation atomic.Uint64
	now        func() time.Time
}

func newSummaryCache(nodeCount int) *summaryCache {
	maxEntries := min(512, max(32, nodeCount*2+16))
	return &summaryCache{
		cache: newBoundedTTLCache[cachedNodeSummary](maxEntries, summaryCacheMaxBytes, summaryCacheMaxInflight),
		now:   time.Now,
	}
}

func (c *summaryCache) nowTime() time.Time {
	if c != nil && c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *summaryCache) key(node string, includeBlock bool) string {
	if includeBlock {
		return "b|" + node
	}
	return "s|" + node
}

func (c *summaryCache) currentGeneration() uint64 {
	if c == nil {
		return 0
	}
	return c.generation.Load()
}

func (c *summaryCache) advanceGeneration() uint64 {
	if c == nil {
		return 0
	}
	return c.generation.Add(1)
}

func (c *summaryCache) Stats() boundedCacheStats {
	if c == nil || c.cache == nil {
		return boundedCacheStats{}
	}
	return c.cache.Stats()
}

func cachedNodeSummaryBytes(entry cachedNodeSummary) int64 {
	n := int64(256 + len(entry.summary.Address) + len(entry.summary.Status) + len(entry.summary.Info) + len(entry.summary.MinerAddress) + len(entry.summary.Error))
	for _, e := range entry.errs {
		n += int64(len(e)) + 16
	}
	if entry.summary.Block != nil {
		n += int64(256 + len(entry.summary.Block.BlockHash) + len(entry.summary.Block.PrevBlockHash) + len(entry.summary.Block.Miner))
	}
	n += int64(len(entry.summary.PendingHeaders)) * 128
	return n
}

func isSummaryTransportFailure(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var statusErr *nodeHTTPStatusError
	return !errors.As(err, &statusErr)
}

func (s *server) collectNodeSummary(ctx context.Context, node string, includeBlock bool) (nodeSummary, []string) {
	summary := nodeSummary{Address: node}
	var errs []string
	start := time.Now()

	var (
		status    *pb.StatusResponse
		statusErr error
		height    *pb.HeightResponse
		heightErr error
	)
	if s.gateway != nil && s.gateway.IsNodeDegraded(node) {
		status, statusErr = s.fetchStatus(ctx, node)
		if !isSummaryTransportFailure(statusErr) {
			height, heightErr = s.fetchHeight(ctx, node)
		}
	} else {
		nodeCtx, cancelNode := context.WithCancel(ctx)
		defer cancelNode()
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			height, heightErr = s.fetchHeight(nodeCtx, node)
			if isSummaryTransportFailure(heightErr) {
				cancelNode()
			}
		}()
		status, statusErr = s.fetchStatus(nodeCtx, node)
		if isSummaryTransportFailure(statusErr) {
			cancelNode()
		}
		wg.Wait()
	}

	suppressStatusCancel := ctx.Err() == nil && errors.Is(statusErr, context.Canceled) && isSummaryTransportFailure(heightErr)
	suppressHeightCancel := ctx.Err() == nil && errors.Is(heightErr, context.Canceled) && isSummaryTransportFailure(statusErr)

	if statusErr != nil && !suppressStatusCancel {
		summary.Error = statusErr.Error()
		errs = append(errs, fmt.Sprintf("%s status: %v", node, statusErr))
	} else if status != nil {
		summary.Status = status.Status
		summary.Info = status.Info
		summary.IsMiner = status.IsMiner
		summary.LivenessState = int(status.LivenessState)
	}

	if heightErr != nil && !suppressHeightCancel {
		if summary.Error != "" {
			summary.Error += "; "
		}
		summary.Error += heightErr.Error()
		errs = append(errs, fmt.Sprintf("%s height: %v", node, heightErr))
	} else if height != nil {
		summary.CurrentHeight = height.CurrentHeight
		summary.LastAcceptedHeight = height.LastAcceptedHeight
		summary.PendingBlocksCount = height.PendingBlocksCount
		summary.PendingTxCount = height.PendingTxCount
		summary.IsSyncing = height.IsSyncing
		summary.SyncTargetHeight = height.SyncTargetHeight
		summary.IsSnapshotSync = height.IsSnapshotSync
		if height.Address != "" {
			summary.MinerAddress = height.Address
		}
	}

	if height != nil {
		wantPending := height.PendingBlocksCount > 0
		if includeBlock && wantPending {
			var wg sync.WaitGroup
			var block *pb.Block
			var blockErr error
			var headers []pendingHeaderInfo
			wg.Add(1)
			go func() {
				defer wg.Done()
				headers, _ = s.fetchPendingHeaders(ctx, node)
			}()
			block, blockErr = s.fetchBlock(ctx, node, height.LastAcceptedHeight)
			wg.Wait()
			if blockErr == nil && block != nil {
				summary.Block = buildBlockSummary(block)
			}
			summary.PendingHeaders = headers
		} else if includeBlock {
			if block, err := s.fetchBlock(ctx, node, height.LastAcceptedHeight); err == nil && block != nil {
				summary.Block = buildBlockSummary(block)
			}
		} else if wantPending {
			summary.PendingHeaders, _ = s.fetchPendingHeaders(ctx, node)
		}
	}

	summary.LatencyMs = time.Since(start).Milliseconds()
	return summary, errs
}

func (s *server) collectSummary(ctx context.Context, nodes []string, includeBlock bool) ([]nodeSummary, []string) {
	if len(nodes) > explorerMaxSummaryNodes {
		nodes = nodes[:explorerMaxSummaryNodes]
	}
	results := make([]nodeSummary, len(nodes))
	errs := make([]string, 0)
	if len(nodes) == 0 {
		return results, errs
	}
	var errsMu sync.Mutex
	var wg sync.WaitGroup
	workerCount := min(8, len(nodes))
	jobs := make(chan int)
	for worker := 0; worker < workerCount; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				summary, nodeErrs := s.collectNodeSummary(ctx, nodes[i], includeBlock)
				results[i] = summary
				if len(nodeErrs) > 0 {
					errsMu.Lock()
					errs = append(errs, nodeErrs...)
					errsMu.Unlock()
				}
			}
		}()
	}
	for i := range nodes {
		select {
		case jobs <- i:
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return results, errs
		}
	}
	close(jobs)
	wg.Wait()
	return results, errs
}

func (s *server) summaryFillBaseCtx() context.Context {
	if s != nil && s.wsHub != nil && s.wsHub.ctx != nil {
		return s.wsHub.ctx
	}
	return context.Background()
}

func (s *server) isSummaryWarmNode(node string) bool {
	if s == nil || s.wsHub == nil || s.wsHub.isStopped() {
		return false
	}
	pubNodes := s.publicNodes()
	for i := 0; i < min(wsSummaryWarmMaxNodes, len(pubNodes)); i++ {
		if pubNodes[i] == node {
			return true
		}
	}
	return s.wsHub.hasActiveSummaryNode(node)
}

func (s *server) loadCachedNodeSummary(ctx context.Context, node string, includeBlock bool, minGen uint64, forceRefresh bool) (cachedNodeSummary, error) {
	sc := s.summaryCache
	key := sc.key(node, includeBlock)
	ttl := summaryStaleTTL
	if includeBlock {
		ttl = summaryFreshTTL
	}
	fresh := func(prev cachedNodeSummary) bool {
		if prev.fetchedAt.IsZero() {
			return false
		}
		age := sc.nowTime().Sub(prev.fetchedAt)
		if forceRefresh {
			return age < summaryMinRefreshGap && (minGen == 0 || prev.generation >= minGen)
		}
		return age < summaryFreshTTL && (minGen == 0 || prev.generation >= minGen)
	}
	return sc.cache.getOrRefreshWithTTL(ctx, key, fresh, func(_ context.Context, _ cachedNodeSummary) (cachedNodeSummary, int64, time.Duration, error) {
		baseCtx := s.summaryFillBaseCtx()
		fillCtx, cancel := context.WithTimeout(baseCtx, s.timeoutOrDefault())
		defer cancel()
		gen := sc.currentGeneration()
		summary, nodeErrs := s.collectNodeSummary(fillCtx, node, includeBlock)
		if err := baseCtx.Err(); err != nil {
			return cachedNodeSummary{}, 0, 0, err
		}
		entry := cachedNodeSummary{summary: summary, errs: nodeErrs, fetchedAt: sc.nowTime(), generation: gen}
		return entry, cachedNodeSummaryBytes(entry), ttl, nil
	})
}

func (s *server) tryCachedSummary(nodes []string, includeBlock bool) ([]nodeSummary, []string, bool, bool) {
	if s == nil || s.summaryCache == nil || includeBlock || len(nodes) == 0 {
		return nil, nil, false, false
	}
	sc := s.summaryCache
	now, curGen := sc.nowTime(), sc.currentGeneration()
	results := make([]nodeSummary, len(nodes))
	errs := make([]string, 0)
	needsRefresh := false
	for i, node := range nodes {
		entry, ok := sc.cache.Get(sc.key(node, false))
		if !ok || entry.fetchedAt.IsZero() || now.Sub(entry.fetchedAt) >= summaryStaleTTL {
			return nil, nil, false, false
		}
		results[i] = entry.summary
		errs = append(errs, entry.errs...)
		if now.Sub(entry.fetchedAt) >= summaryFreshTTL || entry.generation < curGen {
			needsRefresh = true
		}
	}
	return results, errs, true, needsRefresh
}

func (s *server) getSummary(ctx context.Context, nodes []string, includeBlock, allowSWR bool) ([]nodeSummary, []string) {
	if len(nodes) > explorerMaxSummaryNodes {
		nodes = nodes[:explorerMaxSummaryNodes]
	}
	if s == nil || s.summaryCache == nil || len(nodes) == 0 {
		return s.collectSummary(ctx, nodes, includeBlock)
	}
	sc := s.summaryCache
	now, curGen := sc.nowTime(), sc.currentGeneration()
	results := make([]nodeSummary, len(nodes))
	nodeErrs := make([][]string, len(nodes))
	var missing []int
	triggerWarm := false

	for i, node := range nodes {
		entry, ok := sc.cache.Get(sc.key(node, includeBlock))
		if ok && !entry.fetchedAt.IsZero() {
			age := now.Sub(entry.fetchedAt)
			if age < summaryFreshTTL && entry.generation >= curGen {
				results[i], nodeErrs[i] = entry.summary, entry.errs
				continue
			}
			if !includeBlock && allowSWR && age < summaryStaleTTL && s.isSummaryWarmNode(node) {
				results[i], nodeErrs[i] = entry.summary, entry.errs
				triggerWarm = true
				continue
			}
		}
		missing = append(missing, i)
	}
	if triggerWarm && s.wsHub != nil {
		s.wsHub.TriggerSummary()
	}

	if len(missing) > 0 {
		workerCount := min(8, len(missing))
		jobs := make(chan int)
		var wg sync.WaitGroup
		for w := 0; w < workerCount; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobs {
					node := nodes[idx]
					entry, err := s.loadCachedNodeSummary(ctx, node, includeBlock, curGen, false)
					if err != nil {
						results[idx] = nodeSummary{Address: node, Error: err.Error()}
						nodeErrs[idx] = []string{fmt.Sprintf("%s summary: %v", node, err)}
						continue
					}
					results[idx], nodeErrs[idx] = entry.summary, entry.errs
				}
			}()
		}
		for _, idx := range missing {
			select {
			case jobs <- idx:
			case <-ctx.Done():
				results[idx] = nodeSummary{Address: nodes[idx], Error: ctx.Err().Error()}
				nodeErrs[idx] = []string{fmt.Sprintf("%s summary: %v", nodes[idx], ctx.Err())}
			}
		}
		close(jobs)
		wg.Wait()
	}

	errs := make([]string, 0)
	for _, list := range nodeErrs {
		errs = append(errs, list...)
	}
	return results, errs
}

func (s *server) refreshNodeSummaries(ctx context.Context, nodes []string, targetGen uint64) {
	if s == nil || s.summaryCache == nil || len(nodes) == 0 || ctx.Err() != nil {
		return
	}
	workerCount := min(8, len(nodes))
	jobs := make(chan string)
	var wg sync.WaitGroup
	for w := 0; w < workerCount; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for node := range jobs {
				_, _ = s.loadCachedNodeSummary(ctx, node, false, targetGen, true)
			}
		}()
	}
	for _, node := range nodes {
		select {
		case jobs <- node:
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return
		}
	}
	close(jobs)
	wg.Wait()
}

func buildSummaryPayload(nodes []string, results []nodeSummary, errs []string, elapsedMs int64, skipCache bool) topicPayload {
	stableNodes := make([]nodeSummary, len(results))
	for i, n := range results {
		n.LatencyMs = 0
		stableNodes[i] = n
	}
	stable, _ := json.Marshal(summaryResponse{Nodes: stableNodes, Errors: errs, Selected: nodes})
	data, _ := json.Marshal(summaryResponse{
		GeneratedAt: time.Now().Format(time.RFC3339),
		Nodes:       results,
		Errors:      errs,
		Selected:    nodes,
		ElapsedMs:   elapsedMs,
	})
	return topicPayload{data: data, stable: stable, skipCache: skipCache}
}
