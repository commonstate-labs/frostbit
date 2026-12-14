package main

import (
	"encoding/json"
	"net/http"
	"runtime"
	"time"
)

type explorerMetricsSnapshot struct {
	Timestamp  string                            `json:"timestamp"`
	HTTP       map[string]workClassStatsSnapshot `json:"http,omitempty"`
	Gateway    nodeGatewayStats                  `json:"gateway"`
	WS         wsHubStatsSnapshot                `json:"ws"`
	SyncHeight uint64                            `json:"sync_height"`
	Caches     explorerCachesMetrics             `json:"caches"`
	Runtime    explorerRuntimeMetrics            `json:"runtime"`
}

type explorerCachesMetrics struct {
	KLine        boundedCacheStats `json:"kline"`
	WSTopic      boundedCacheStats `json:"ws_topic"`
	MinerVersion boundedCacheStats `json:"miner_version"`
}

type explorerRuntimeMetrics struct {
	Goroutines     int    `json:"goroutines"`
	HeapAllocBytes uint64 `json:"heap_alloc_bytes"`
	HeapInuseBytes uint64 `json:"heap_inuse_bytes"`
	GCCycles       uint32 `json:"gc_cycles"`
}

func (s *server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	snap := explorerMetricsSnapshot{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Caches: explorerCachesMetrics{
			KLine: explorerKLineCache.Stats(),
		},
		Runtime: explorerRuntimeMetrics{
			Goroutines:     runtime.NumGoroutine(),
			HeapAllocBytes: ms.HeapAlloc,
			HeapInuseBytes: ms.HeapInuse,
			GCCycles:       ms.NumGC,
		},
	}
	if s.guard != nil {
		snap.HTTP = s.guard.StatsSnapshot()
	}
	if s.gateway != nil {
		snap.Gateway = s.gateway.Stats()
	}
	if s.wsHub != nil {
		snap.WS = s.wsHub.Stats()
		snap.Caches.WSTopic = s.wsHub.TopicCacheStats()
	}
	if s.minerVersions != nil {
		snap.Caches.MinerVersion = s.minerVersions.CacheStats()
	}
	if s.indexDB != nil {
		if h, err := s.indexDB.GetSyncHeight(); err == nil {
			snap.SyncHeight = h
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(snap)
}
