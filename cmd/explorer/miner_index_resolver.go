package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"dex/cmd/explorer/indexdb"
	"dex/minerlifecycle"
	"dex/pb"
	"dex/protocol"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
)

const (
	minerIndexCacheTTL         = 5 * time.Minute
	minerIndexRefreshCooldown  = 30 * time.Second
	minerIndexExitingCooldown  = 60 * time.Second
	minerIndexErrorCooldown    = 10 * time.Second
	minerIndexCacheMaxBytes    = 16 << 20
	minerIndexCacheMaxInflight = 2
	minerIPMapMaxBodyBytes     = 4 << 20
	minerIndexMaxEntries       = 100_000
	minerIndexMaxProbedExiting = 1_024
	minerIndexMaxExitingPages  = 4
	minerIndexMaxExitingProbes = 32
	minerIndexProbeConcurrency = 4
	minerIndexMaxAddressLen    = 128
	minerIndexMinLoadTimeout   = 3 * time.Second
	minerIndexMaxLoadTimeout   = 8 * time.Second
)

type minerIndexSnapshot struct {
	byIndex                map[uint32]string
	probedExiting          map[string]struct{}
	discoveryCooldownUntil time.Time
	exitingCooldownUntil   time.Time
	estimatedBytes         int64
}

func (s *server) minerIndexClock() time.Time {
	if s != nil && s.minerIndexNow != nil {
		return s.minerIndexNow()
	}
	return time.Now()
}

func (s *server) minerIndexCacheInstance() *boundedTTLCache[*minerIndexSnapshot] {
	s.minerIndexCacheOnce.Do(func() {
		if s.minerIndexCache == nil {
			maxEntries := len(s.defaultNodes)
			if maxEntries > 32 {
				maxEntries = 32
			}
			if maxEntries < 4 {
				maxEntries = 4
			}
			s.minerIndexCache = newBoundedTTLCache[*minerIndexSnapshot](maxEntries, minerIndexCacheMaxBytes, minerIndexCacheMaxInflight)
		}
	})
	return s.minerIndexCache
}

func (s *server) invalidateMinerIndexCacheForDirty(dirty indexdb.BlockDirtySet) {
	if s == nil || !dirty.FullRefresh {
		return
	}
	s.minerIndexEpoch.Add(1)
	if s.minerIndexCache != nil {
		s.minerIndexCache.DeleteFunc(func(string) bool { return true })
	}
}

func allOfflineReportsResolved(reports []offlineReportInfo) bool {
	for i := range reports {
		if reports[i].Address == "" {
			return false
		}
	}
	return true
}

func estimateMinerIndexSnapshotBytes(byIndex map[uint32]string, probed map[string]struct{}) int64 {
	return 256 + int64(len(byIndex))*128 + int64(len(probed))*96
}

func (s *server) minerIndexSnapshotFresh(snap *minerIndexSnapshot, missing map[uint32]struct{}) bool {
	if snap == nil {
		return false
	}
	allCovered := true
	for idx := range missing {
		if snap.byIndex[idx] == "" {
			allCovered = false
			break
		}
	}
	if allCovered {
		return true
	}
	now := s.minerIndexClock()
	return now.Before(snap.discoveryCooldownUntil) && now.Before(snap.exitingCooldownUntil)
}

func (s *server) resolveOfflineReportAddresses(ctx context.Context, node string, hasNode bool, reports []offlineReportInfo) {
	if s == nil || len(reports) == 0 {
		return
	}
	limit := protocol.MaxLivenessReportsPerBlock
	if limit <= 0 {
		limit = 256
	}
	unique := make([]uint32, 0, min(len(reports), limit))
	missing := make(map[uint32]struct{}, min(len(reports), limit))
	for i := range reports {
		if reports[i].Address != "" {
			continue
		}
		idx := reports[i].Index
		if _, exists := missing[idx]; exists {
			continue
		}
		if len(unique) >= limit {
			break
		}
		missing[idx] = struct{}{}
		unique = append(unique, idx)
	}
	if len(missing) == 0 {
		return
	}

	resolved := make(map[uint32]string, len(missing))
	record := func(idx uint32, addr string) {
		addr = strings.TrimSpace(addr)
		if addr == "" || len(addr) > minerIndexMaxAddressLen {
			return
		}
		if _, need := missing[idx]; need {
			resolved[idx] = addr
			delete(missing, idx)
		}
	}
	applyFromMap := func(src map[uint32]string) {
		for idx := range missing {
			if addr := src[idx]; addr != "" {
				record(idx, addr)
			}
		}
	}

	                                                                              
	if s.nodeDB != nil {
		for _, idx := range unique {
			if _, need := missing[idx]; !need {
				continue
			}
			if acct, err := s.nodeDB.GetMinerByIndex(uint64(idx)); err == nil && acct != nil && acct.Address != "" {
				record(idx, acct.Address)
			}
		}
	}

	                                                             
	if len(missing) > 0 && hasNode {
		if snap, ok := s.minerIndexCacheInstance().Get(node); ok && snap != nil {
			applyFromMap(snap.byIndex)
		}
	}

	                                                                       
	if len(missing) > 0 && s.indexDB != nil {
		needSlice := make([]uint32, 0, len(missing))
		for idx := range missing {
			needSlice = append(needSlice, idx)
		}
		if persisted, err := s.indexDB.GetMinerIndexAddresses(needSlice); err == nil && len(persisted) > 0 {
			applyFromMap(persisted)
		}
	}

	                                                                     
	if len(missing) > 0 && hasNode {
		resolveCtx, cancel := context.WithTimeout(ctx, s.timeoutOrDefault())
		defer cancel()
		cache := s.minerIndexCacheInstance()
		for attempt := 0; attempt < 2 && len(missing) > 0; attempt++ {
			targetMissing := make(map[uint32]struct{}, len(missing))
			for idx := range missing {
				targetMissing[idx] = struct{}{}
			}
			snap, err := cache.getOrRefreshWithTTL(resolveCtx, node, func(prev *minerIndexSnapshot) bool {
				return s.minerIndexSnapshotFresh(prev, targetMissing)
			}, func(_ context.Context, prev *minerIndexSnapshot) (*minerIndexSnapshot, int64, time.Duration, error) {
				return s.refreshMinerIndexSnapshot(node, targetMissing, prev)
			})
			if err != nil || snap == nil {
				break
			}
			applyFromMap(snap.byIndex)
			if len(missing) == 0 || s.minerIndexSnapshotFresh(snap, missing) {
				break
			}
		}
	}

	for i := range reports {
		if reports[i].Address == "" {
			if addr := resolved[reports[i].Index]; addr != "" {
				reports[i].Address = addr
			}
		}
	}
}

func (s *server) minerIndexLoadTimeout() time.Duration {
	t := s.timeoutOrDefault()
	if t < minerIndexMinLoadTimeout {
		t = minerIndexMinLoadTimeout
	}
	if t > minerIndexMaxLoadTimeout {
		t = minerIndexMaxLoadTimeout
	}
	return t
}

func (s *server) refreshMinerIndexSnapshot(node string, missing map[uint32]struct{}, prev *minerIndexSnapshot) (*minerIndexSnapshot, int64, time.Duration, error) {
	epoch := s.minerIndexEpoch.Load()
	now := s.minerIndexClock()
	fillCtx, cancel := context.WithTimeout(s.summaryFillBaseCtx(), s.minerIndexLoadTimeout())
	defer cancel()

	next := &minerIndexSnapshot{
		byIndex:       make(map[uint32]string),
		probedExiting: make(map[string]struct{}),
	}
	if prev != nil {
		next.discoveryCooldownUntil = prev.discoveryCooldownUntil
		next.exitingCooldownUntil = prev.exitingCooldownUntil
		next.byIndex = make(map[uint32]string, len(prev.byIndex))
		for k, v := range prev.byIndex {
			next.byIndex[k] = v
		}
		next.probedExiting = make(map[string]struct{}, len(prev.probedExiting))
		for addr := range prev.probedExiting {
			next.probedExiting[addr] = struct{}{}
		}
	}

	canAddIndex := func(idx uint32) bool {
		if _, exists := next.byIndex[idx]; exists {
			return true
		}
		return len(next.byIndex) < minerIndexMaxEntries &&
			estimateMinerIndexSnapshotBytes(next.byIndex, next.probedExiting)+128 <= minerIndexCacheMaxBytes
	}

	                                                                               
	if prev == nil || !now.Before(next.discoveryCooldownUntil) {
		entries, err := s.fetchMinerIPMap(fillCtx, node)
		if err != nil {
			errUntil := now.Add(minerIndexErrorCooldown)
			if errUntil.After(next.discoveryCooldownUntil) {
				next.discoveryCooldownUntil = errUntil
			}
			if errUntil.After(next.exitingCooldownUntil) {
				next.exitingCooldownUntil = errUntil
			}
			next.estimatedBytes = estimateMinerIndexSnapshotBytes(next.byIndex, next.probedExiting)
			ttl := minerIndexErrorCooldown
			if len(next.byIndex) > 0 {
				ttl = minerIndexCacheTTL
			}
			if s.minerIndexEpoch.Load() != epoch {
				return nil, 1, 0, nil
			}
			return next, next.estimatedBytes, ttl, nil
		}
		for _, entry := range entries {
			if entry == nil || entry.Index > math.MaxUint32 {
				continue
			}
			addr := strings.TrimSpace(entry.Address)
			if addr == "" || len(addr) > minerIndexMaxAddressLen {
				continue
			}
			idx := uint32(entry.Index)
			if !canAddIndex(idx) {
				break
			}
			next.byIndex[idx] = addr
		}
		next.discoveryCooldownUntil = now.Add(minerIndexRefreshCooldown)
	}

	stillMissing := false
	for idx := range missing {
		if next.byIndex[idx] == "" {
			stillMissing = true
			break
		}
	}

	                                                                            
	if stillMissing && !now.Before(next.exitingCooldownUntil) {
		exitingAddrs := s.fetchBoundedExitingMiners(fillCtx, node)
		toProbe := make([]string, 0, min(len(exitingAddrs), minerIndexMaxExitingProbes))
		for _, addr := range exitingAddrs {
			if len(toProbe) >= minerIndexMaxExitingProbes {
				break
			}
			if _, seen := next.probedExiting[addr]; seen {
				continue
			}
			toProbe = append(toProbe, addr)
		}
		if len(toProbe) > 0 {
			type probeResult struct {
				addr   string
				hasIdx bool
				idx    uint32
			}
			results := make([]probeResult, 0, len(toProbe))
			var mu sync.Mutex
			sem := make(chan struct{}, minerIndexProbeConcurrency)
			var wg sync.WaitGroup
		probeLoop:
			for _, addr := range toProbe {
				select {
				case <-fillCtx.Done():
					break probeLoop
				case sem <- struct{}{}:
				}
				if fillCtx.Err() != nil {
					<-sem
					break probeLoop
				}
				wg.Add(1)
				go func(target string) {
					defer wg.Done()
					defer func() { <-sem }()
					_, live, err := s.fetchAccountByAddress(fillCtx, node, target)
					if err != nil {
						return
					}
					res := probeResult{addr: target}
					if live != nil {
						res.hasIdx = true
						res.idx = live.Index
					}
					mu.Lock()
					results = append(results, res)
					mu.Unlock()
				}(addr)
			}
			wg.Wait()
			for _, res := range results {
				if len(next.probedExiting) < minerIndexMaxProbedExiting &&
					estimateMinerIndexSnapshotBytes(next.byIndex, next.probedExiting)+96 <= minerIndexCacheMaxBytes {
					next.probedExiting[res.addr] = struct{}{}
				}
				if res.hasIdx && canAddIndex(res.idx) {
					next.byIndex[res.idx] = res.addr
				}
			}
		}
		next.exitingCooldownUntil = now.Add(minerIndexExitingCooldown)
	}

	                                                                                
	if s.indexDB != nil && s.minerIndexEpoch.Load() == epoch {
		delta := make(map[uint32]string)
		for idx, addr := range next.byIndex {
			if prev == nil || prev.byIndex[idx] != addr {
				delta[idx] = addr
			}
		}
		if len(delta) > 0 {
			_ = s.indexDB.PutMinerIndexAddresses(delta)
		}
	}

	next.estimatedBytes = estimateMinerIndexSnapshotBytes(next.byIndex, next.probedExiting)
	if s.minerIndexEpoch.Load() != epoch {
		return nil, 1, 0, nil
	}
	return next, next.estimatedBytes, minerIndexCacheTTL, nil
}

func (s *server) fetchMinerIPMap(ctx context.Context, node string) ([]*pb.MinerIPEntry, error) {
	resolvedNode := s.pickNode(node)
	if resolvedNode == "" {
		return nil, errors.New("node is not allowed")
	}
	reqBytes, err := proto.Marshal(&pb.GetMinerIPMapRequest{})
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("https://%s/discovery/miner_ips", resolvedNode)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBytes))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/x-protobuf")
	httpReq.Header.Set("Accept", "application/x-protobuf")
	httpReq.Header.Set("X-Node-Address", "explorer-api")

	httpResp, err := s.nodeDo(httpReq)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return nil, &nodeHTTPStatusError{StatusCode: httpResp.StatusCode}
	}
	if httpResp.ContentLength > minerIPMapMaxBodyBytes {
		return nil, errExplorerResponseTooBig
	}

	var reader io.Reader = httpResp.Body
	if strings.EqualFold(httpResp.Header.Get("Content-Encoding"), "gzip") {
		gz, err := gzip.NewReader(httpResp.Body)
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		reader = gz
	}
	raw, err := io.ReadAll(io.LimitReader(reader, minerIPMapMaxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > minerIPMapMaxBodyBytes {
		return nil, errExplorerResponseTooBig
	}
	var resp pb.GetMinerIPMapResponse
	if err := proto.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return resp.Entries, nil
}

func (s *server) fetchBoundedExitingMiners(ctx context.Context, node string) []string {
	resolvedNode := s.pickNode(node)
	if resolvedNode == "" {
		return nil
	}
	seenAddrs := make(map[string]struct{})
	seenCursors := make(map[string]struct{})
	addrs := make([]string, 0, minerlifecycle.MaxListLimit)
	cursor := ""

	for page := 0; page < minerIndexMaxExitingPages; page++ {
		if ctx.Err() != nil {
			break
		}
		params := url.Values{
			"state": {"exiting"},
			"limit": {strconv.Itoa(minerlifecycle.MaxListLimit)},
		}
		if cursor != "" {
			params.Set("cursor", cursor)
		}
		endpoint := &url.URL{Scheme: "https", Host: resolvedNode, Path: "/miner/list", RawQuery: params.Encode()}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
		if err != nil {
			break
		}
		resp, err := s.nodeDo(req)
		if err != nil {
			break
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, minerListMaxBodyBytes+1))
		_ = resp.Body.Close()
		if readErr != nil || len(raw) > minerListMaxBodyBytes || resp.StatusCode != http.StatusOK {
			break
		}
		var list minerlifecycle.ListResult
		if json.Unmarshal(raw, &list) != nil || !list.Consistent || list.Error != "" {
			break
		}
		for _, item := range list.Items {
			addr := strings.TrimSpace(item.Address)
			if addr == "" || len(addr) > minerIndexMaxAddressLen {
				continue
			}
			if _, dup := seenAddrs[addr]; dup {
				continue
			}
			seenAddrs[addr] = struct{}{}
			addrs = append(addrs, addr)
		}
		if !list.HasMore || list.NextCursor == "" {
			break
		}
		if _, dup := seenCursors[list.NextCursor]; dup {
			break
		}
		seenCursors[list.NextCursor] = struct{}{}
		cursor = list.NextCursor
	}
	return addrs
}
