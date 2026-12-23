package main

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	recentBlocksFreshTTL         = time.Second
	recentBlocksWindowTTL        = 2 * time.Minute
	recentBlocksAutoCacheKey     = "/auto"
	recentBlocksStickyMaxLag     = uint64(1)
	recentBlocksAutoMaxAttempts  = 3
	recentBlocksMinAttemptBudget = 800 * time.Millisecond
)

type recentBlockCache struct {
	once    sync.Once
	windows *boundedTTLCache[recentBlockWindow]
	event   atomic.Pointer[recentBlockEvent]
	now     func() time.Time

	                                                                        
	                                                                    
	localMu     sync.RWMutex
	localClosed bool
}

type recentBlockEvent struct {
	height     uint64
	blockID    string
	generation uint64
}

func (s *server) noteRecentBlockFinalized(height uint64, blockID string) {
	cache := &s.recentBlocks
	next := recentBlockEvent{height: height, blockID: blockID, generation: 1}
	for {
		prev := cache.event.Load()
		if prev != nil {
			if prev.height == height && prev.blockID == blockID {
				return
			}
			next.generation = prev.generation + 1
		}
		if cache.event.CompareAndSwap(prev, &next) {
			return
		}
	}
}

func (c *recentBlockCache) generation() uint64 {
	if event := c.event.Load(); event != nil {
		return event.generation
	}
	return 0
}

func (s *server) advanceRecentBlockHeight(height uint64) bool {
	if s == nil || height == 0 {
		return false
	}
	cache := &s.recentBlocks
	for {
		prev := cache.event.Load()
		if prev != nil && height <= prev.height {
			return false
		}
		next := recentBlockEvent{height: height, generation: 1}
		if prev != nil {
			next.generation = prev.generation + 1
		}
		if cache.event.CompareAndSwap(prev, &next) {
			return true
		}
	}
}

func (c *recentBlockCache) stopLocalReads() {
	c.localMu.Lock()
	defer c.localMu.Unlock()
	c.localClosed = true
}

                                                                                
                                                                              
type recentBlockWindow struct {
	rows       []blockHeaderInfo
	count      int
	complete   bool
	revision   uint64
	sourceNode string
	checkedAt  time.Time
	fullAt     time.Time
}

func (w recentBlockWindow) covers(count int) bool {
	return w.count == count || (w.complete && w.count >= count)
}

func (w recentBlockWindow) page(count int) []blockHeaderInfo {
	if w.count == count {
		return w.rows
	}
	return w.rows[:count:count]
}

func recentBlockCount(count int) int {
	if count <= 0 || count > 100 {
		return 100
	}
	return count
}

func (s *server) fetchRecentBlockHeaders(ctx context.Context, node string, count int) ([]blockHeaderInfo, error) {
	if isExplicitAutoNode(node) {
		if len(s.orderedStickyNodes("", recentBlocksStickyMaxLag, 1)) == 0 {
			return nil, errors.New("node is not allowed")
		}
		return s.cachedRecentBlocks(ctx, recentBlocksAutoCacheKey, recentBlockCount(count))
	}
	node = s.pickNode(node)
	if node == "" {
		return nil, errors.New("node is not allowed")
	}
	return s.cachedRecentBlocks(ctx, node, recentBlockCount(count))
}

func (s *server) ensureRecentBlockCache() *recentBlockCache {
	cache := &s.recentBlocks
	cache.once.Do(func() {
		                                                           
		cache.windows = newBoundedTTLCache[recentBlockWindow](min(128, max(16, len(s.defaultNodes)+8)), 8<<20, 8)
		if cache.now == nil {
			cache.now = time.Now
		}
	})
	return cache
}

func (s *server) cachedRecentTipHeader(node string) (blockHeaderInfo, bool) {
	if s == nil {
		return blockHeaderInfo{}, false
	}
	cache := s.ensureRecentBlockCache()
	now, rev := cache.now(), cache.generation()
	isFresh := func(w recentBlockWindow) bool {
		return len(w.rows) > 0 && w.rows[0].Height > 0 && w.revision >= rev && now.Sub(w.checkedAt) < recentBlocksFreshTTL
	}
	if w, ok := cache.windows.Get(node); ok && isFresh(w) {
		return w.rows[0], true
	}
	if w, ok := cache.windows.Get(recentBlocksAutoCacheKey); ok && isFresh(w) && w.sourceNode == node {
		return w.rows[0], true
	}
	return blockHeaderInfo{}, false
}

func (s *server) cachedRecentBlocks(ctx context.Context, node string, count int) ([]blockHeaderInfo, error) {
	cache := s.ensureRecentBlockCache()
	key := node
	if node == "" {
		                                            
		key = "/local/" + strconv.Itoa(count)
	}
	requestRevision := cache.generation()
	fresh := func(w recentBlockWindow) bool {
		now := cache.now()
		return w.covers(count) && w.revision >= requestRevision &&
			now.Sub(w.checkedAt) < recentBlocksFreshTTL && now.Sub(w.fullAt) < recentBlocksWindowTTL
	}
	if w, ok := cache.windows.Get(key); ok && fresh(w) {
		return w.page(count), nil
	}

	timeout := s.timeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	load := func(_ context.Context, previous recentBlockWindow) (recentBlockWindow, int64, error) {
		loadCtx, cancelLoad := context.WithTimeout(context.Background(), timeout)
		defer cancelLoad()
		revision := cache.generation()
		var window recentBlockWindow
		var err error
		if node == "" {
			cache.localMu.RLock()
			defer cache.localMu.RUnlock()
			if cache.localClosed {
				return window, 0, errors.New("Explorer is shutting down")
			}
			window.rows, err = localRecentBlockHeaders(loadCtx, s.nodeDB, count)
			window.count = count
			window.fullAt = cache.now()
		} else if node == recentBlocksAutoCacheKey {
			window, err = s.refreshAutoRecentBlockWindow(loadCtx, count, previous)
		} else {
			window, err = s.refreshRecentBlockWindow(loadCtx, node, count, previous)
		}
		window.checkedAt = cache.now()
		window.revision = revision
		return window, window.weight(), err
	}
	for {
		window, err := cache.windows.getOrRefresh(ctx, key, recentBlocksWindowTTL, fresh, load)
		if err != nil {
			return nil, err
		}
		                                                                     
		                                                                     
		if window.covers(count) && window.revision >= requestRevision {
			return window.page(count), nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
}

func (w recentBlockWindow) weight() int64 {
	weight := int64(128 + len(w.sourceNode) + 128*cap(w.rows))
	for _, block := range w.rows {
		weight += int64(len(block.BlockHash) + len(block.Miner) + len(block.Accumulated) + len(block.BlockReward) + len(block.StateRoot))
	}
	return weight
}

func consecutiveRecentBlocks(rows []blockHeaderInfo, count int) bool {
	if len(rows) != count || count == 0 {
		return false
	}
	for i, block := range rows {
		if block.BlockHash == "" || block.Height == 0 || (i > 0 && rows[i-1].Height-1 != block.Height) {
			return false
		}
	}
	return true
}

func (s *server) refreshRecentBlockWindow(ctx context.Context, node string, count int, prev recentBlockWindow) (recentBlockWindow, error) {
	depth := count
	if prev.complete && prev.count >= count && s.recentBlocks.now().Sub(prev.fullAt) < recentBlocksWindowTTL {
		depth = prev.count
		probeCount := min(2, depth)
		for probeCount < depth {
			head, err := s.loadRecentBlockHeaders(ctx, node, probeCount)
			if err != nil {
				return recentBlockWindow{}, err
			}
			if !consecutiveRecentBlocks(head, probeCount) || head[0].Height < prev.rows[0].Height {
				break
			}
			delta := head[0].Height - prev.rows[0].Height
			if delta >= uint64(depth) {
				break
			}
			if delta >= uint64(probeCount) {
				                                                               
				                                                    
				if probeCount > 2 {
					break
				}
				probeCount = int(delta) + 1
				continue
			}
			overlap := len(head) - int(delta)
			matches := true
			for i := range overlap {
				if head[int(delta)+i].BlockHash != prev.rows[i].BlockHash {
					matches = false
					break
				}
			}
			if !matches {
				break
			}
			if delta == 0 && slices.Equal(head, prev.rows[:len(head)]) {
				return prev, nil
			}
			rows := make([]blockHeaderInfo, depth)
			copy(rows, head)
			copy(rows[len(head):], prev.rows[overlap:])
			prev.rows = rows
			return prev, nil
		}
	}
	rows, err := s.loadRecentBlockHeaders(ctx, node, depth)
	if err != nil {
		return recentBlockWindow{}, err
	}
	return recentBlockWindow{rows: rows, count: depth, complete: consecutiveRecentBlocks(rows, depth), fullAt: s.recentBlocks.now()}, nil
}

func (s *server) refreshAutoRecentBlockWindow(ctx context.Context, count int, prev recentBlockWindow) (recentBlockWindow, error) {
	candidates := s.orderedStickyNodes(prev.sourceNode, recentBlocksStickyMaxLag, recentBlocksAutoMaxAttempts)
	if len(candidates) == 0 {
		return recentBlockWindow{}, errors.New("node is not allowed")
	}
	var lastErr error
	for i, candidate := range candidates {
		attemptCtx := ctx
		var cancel context.CancelFunc
		remainingCandidates := len(candidates) - i
		if remainingCandidates > 1 {
			if deadline, ok := ctx.Deadline(); ok {
				rem := time.Until(deadline)
				if rem <= 0 {
					if lastErr != nil {
						return recentBlockWindow{}, lastErr
					}
					return recentBlockWindow{}, ctx.Err()
				}
				budget := rem / time.Duration(remainingCandidates)
				if budget < recentBlocksMinAttemptBudget && rem > recentBlocksMinAttemptBudget {
					budget = recentBlocksMinAttemptBudget
				}
				if budget < rem {
					attemptCtx, cancel = context.WithTimeout(ctx, budget)
				}
			}
		}
		window, err := s.refreshRecentBlockWindow(attemptCtx, candidate, count, prev)
		if cancel != nil {
			cancel()
		}
		if err == nil {
			window.sourceNode = candidate
			return window, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return recentBlockWindow{}, lastErr
}
