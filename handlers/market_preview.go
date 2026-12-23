package handlers

import (
	"context"
	"dex/consensus"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/queryevents"
	"dex/vm"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"sync/atomic"
	"time"
)

var marketPreviewRejectLogNs atomic.Int64

func logMarketPreviewReject(stage string, err error, height uint64, txs, body int) {
	now := time.Now().UnixNano()
	if prev := marketPreviewRejectLogNs.Load(); now-prev < int64(2*time.Second) || !marketPreviewRejectLogNs.CompareAndSwap(prev, now) {
		return
	}
	logs.Warn("[MarketPreview] stage=%s height=%d txs=%d body=%d err=%v", stage, height, txs, body, err)
}

                                                                             
                                                                                   
type cachedMarketPreview struct {
	markets          []queryevents.PreviewMarket
	height, revision uint64
	parent           string
	data             []byte
	builtAt, expires time.Time
}

const (
	marketPreviewCoalesceWindow = 80 * time.Millisecond
	marketPreviewFallbackTTL    = 2 * time.Second
)

func (hm *HandlerManager) cachedMarketPreviewData(markets []queryevents.PreviewMarket, maxAge time.Duration) []byte {
	now := time.Now()
	hm.marketPreviewCacheMu.Lock()
	defer hm.marketPreviewCacheMu.Unlock()
	c := hm.marketPreviewCache
	if len(c.data) > 0 && now.Before(c.expires) && now.Sub(c.builtAt) < maxAge && slices.Equal(markets, c.markets) {
		return c.data
	}
	return nil
}

func (hm *HandlerManager) handleMarketPreview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var markets []queryevents.PreviewMarket
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	dec.DisallowUnknownFields()
	if dec.Decode(&markets) != nil || dec.Decode(new(any)) != io.EOF || !queryevents.ValidPreviewMarkets(markets) {
		http.Error(w, "invalid markets", http.StatusBadRequest)
		return
	}
	if !hm.marketPreviewBusy.CompareAndSwap(false, true) {
		if raw := hm.cachedMarketPreviewData(markets, marketPreviewFallbackTTL); len(raw) != 0 {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(raw)
			return
		}
		http.Error(w, "preview busy", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 600*time.Millisecond)
	defer cancel()
	                                                                       
	                                                                         
	done := make(chan []byte, 1)
	go func() {
		defer hm.marketPreviewBusy.Store(false)
		defer func() {
			if recover() != nil {
				done <- nil
			}
		}()
		done <- hm.projectMarkets(ctx, markets)
	}()
	select {
	case raw := <-done:
		if len(raw) != 0 && ctx.Err() == nil {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(raw)
			return
		}
	case <-ctx.Done():
	}
	http.Error(w, "preview unavailable", http.StatusServiceUnavailable)
}

func (hm *HandlerManager) projectMarkets(ctx context.Context, markets []queryevents.PreviewMarket) []byte {
	if hm.consensusManager == nil || hm.txPool == nil || hm.dbManager == nil {
		return nil
	}
	store, ok := hm.consensusManager.GetBlockStore().(*consensus.RealBlockStore)
	if !ok {
		return nil
	}
	parent, height, ok := store.PreviewAnchor()
	if !ok {
		return hm.cachedMarketPreviewData(markets, marketPreviewFallbackTTL)
	}
	now := time.Now()
	hm.marketPreviewCacheMu.Lock()
	cache := hm.marketPreviewCache
	hm.marketPreviewCacheMu.Unlock()
	if cache.height == height && cache.parent == parent && now.Before(cache.expires) &&
		slices.Equal(markets, cache.markets) &&
		(cache.revision == hm.txPool.MarketRevision() || now.Sub(cache.builtAt) < marketPreviewCoalesceWindow) {
		return cache.data
	}
	txs, tickets, seq, ok := hm.txPool.MarketCandidates()
	if !ok {
		logMarketPreviewReject("candidates_rejected", nil, height, 0, 0)
		return nil
	}
	preview := &queryevents.MarketPreview{}
	if len(txs) > 0 {
		body, err := store.PlanMarketPreview(hm.cfg, height+1, hm.address, txs)
		if err != nil || ctx.Err() != nil {
			if err == nil {
				err = ctx.Err()
			}
			logMarketPreviewReject("plan_failed", err, height, len(txs), 0)
			return nil
		}
		if len(body) > 0 {
			block := &pb.Block{Body: body, Header: &pb.BlockHeader{
				Height: height + 1, PrevBlockHash: parent, Timestamp: time.Now().Unix(), Miner: keys.KeyNode() + hm.address,
			}}
			preview, err = vm.PreviewMarkets(ctx, hm.dbManager, hm.cfg, pb.GetDefaultChainID(), block, markets, tickets)
			if err != nil {
				logMarketPreviewReject("preview_failed", err, height, len(txs), len(body))
				return nil
			}
		}
	}
	preview.Height, preview.BlockID, preview.Revision = height, parent, seq
	raw, err := json.Marshal(preview)
	if err != nil || len(raw) > queryevents.MaxPreviewBytes || ctx.Err() != nil {
		if err == nil {
			err = ctx.Err()
		}
		logMarketPreviewReject("encode_or_limit", err, height, len(txs), len(raw))
		return nil
	}
	if id, h, stable := store.PreviewAnchor(); !stable || id != parent || h != height {
		logMarketPreviewReject("anchor_moved", nil, height, len(txs), len(raw))
		return hm.cachedMarketPreviewData(markets, marketPreviewFallbackTTL)
	}
	builtAt := time.Now()
	hm.marketPreviewCacheMu.Lock()
	hm.marketPreviewCache = cachedMarketPreview{markets: slices.Clone(markets), height: height, parent: parent, revision: seq, data: raw, builtAt: builtAt, expires: builtAt.Add(3 * time.Second)}
	hm.marketPreviewCacheMu.Unlock()
	return raw
}
