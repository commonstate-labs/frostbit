package main

import (
	"context"
	"dex/config"
	"dex/pb"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	                                                                            
	                                                                  
	explorerMaxNodeResponseBytes           = int64(32 << 20)
	explorerMaxDecodedResponseBytes        = int64(32 << 20)
	explorerDefaultNodeConcurrency         = 128
	explorerDefaultPerNodeConcurrency      = 32
	explorerDefaultWriteConcurrency        = 64
	explorerDefaultPerNodeWriteConcurrency = 16
	explorerDefaultRequestTimeout          = 3 * time.Second
	explorerDefaultHealthProbeInterval     = 4 * time.Second
	explorerHealthProbeTimeout             = 2 * time.Second
	explorerHealthProbeMaxConcurrency      = 8
	explorerHealthFailThreshold            = 3
	explorerHealthHeightLag                = uint64(2)
	explorerAutoNode                       = "auto"
)

var (
	errExplorerNodeNotAllowed = errors.New("node is not allowed")
	errExplorerResponseTooBig = errors.New("node response exceeds explorer response budget")
)

type nodeHealthState struct {
	probed           bool
	healthy          bool
	finalizedHeight  uint64
	consecutiveFails int
	lastOK           time.Time
	lastErr          string
}

type nodeGatewayHealthItem struct {
	Node             string `json:"node"`
	Probed           bool   `json:"probed"`
	Healthy          bool   `json:"healthy"`
	FinalizedHeight  uint64 `json:"finalized_height"`
	ConsecutiveFails int    `json:"consecutive_fails"`
	LastOK           string `json:"last_ok,omitempty"`
	LastError        string `json:"last_error,omitempty"`
}

type nodeGatewayStats struct {
	ReadInflight  int                     `json:"read_inflight"`
	ReadCap       int                     `json:"read_cap"`
	WriteInflight int                     `json:"write_inflight"`
	WriteCap      int                     `json:"write_cap"`
	Nodes         []nodeGatewayHealthItem `json:"nodes"`
}

                                                                              
                                                                               
                                                                            
                                                     
type nodeGateway struct {
	client *http.Client

	defaultNodes []string
	nodes        map[string]string                                                          
	allowed      map[string]struct{}

	global       chan struct{}
	perNode      map[string]chan struct{}
	writeGlobal  chan struct{}
	writePerNode map[string]chan struct{}

	defaultTimeout   time.Duration
	maxResponseBytes int64
	serviceToken     string

	healthMu      sync.RWMutex
	health        map[string]*nodeHealthState
	onHeightProbe func(node string, resp *pb.HeightResponse)
	rr            atomic.Uint64

	probeOnce sync.Once
	stopOnce  sync.Once
	probeCtx  context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
}

func newNodeGateway(client *http.Client, nodes []string, maxConcurrent int) *nodeGateway {
	if maxConcurrent <= 0 {
		maxConcurrent = explorerDefaultNodeConcurrency
	}
	perNodeReadCap := explorerDefaultPerNodeConcurrency
	if maxConcurrent < perNodeReadCap {
		perNodeReadCap = maxConcurrent
	}
	writeMax := explorerDefaultWriteConcurrency
	if maxConcurrent < writeMax {
		writeMax = maxConcurrent
	}
	perNodeWriteCap := explorerDefaultPerNodeWriteConcurrency
	if writeMax < perNodeWriteCap {
		perNodeWriteCap = writeMax
	}

	canonical := make([]string, 0, len(nodes))
	known := make(map[string]string, len(nodes)*2)
	allowed := make(map[string]struct{}, len(nodes))
	perNode := make(map[string]chan struct{}, len(nodes))
	writePerNode := make(map[string]chan struct{}, len(nodes))
	health := make(map[string]*nodeHealthState, len(nodes))
	for _, raw := range nodes {
		node := normalizeExplorerNode(raw)
		if node == "" {
			continue
		}
		if _, duplicate := allowed[node]; duplicate {
			continue
		}
		allowed[node] = struct{}{}
		canonical = append(canonical, node)
		known[node] = node
		known[fmt.Sprintf("node-%d", len(canonical)-1)] = node
		perNode[node] = make(chan struct{}, perNodeReadCap)
		writePerNode[node] = make(chan struct{}, perNodeWriteCap)
		health[node] = &nodeHealthState{}
	}
	if client == nil {
		client = &http.Client{}
	}
	defaultTimeout := client.Timeout
	if defaultTimeout <= 0 {
		defaultTimeout = explorerDefaultRequestTimeout
	}
	                                                                          
	                                                                        
	                             
	baseClient := *client
	baseClient.Timeout = 0
	client.Timeout = 0

	gateway := &nodeGateway{
		client:           &baseClient,
		defaultNodes:     canonical,
		nodes:            known,
		allowed:          allowed,
		global:           make(chan struct{}, maxConcurrent),
		perNode:          perNode,
		writeGlobal:      make(chan struct{}, writeMax),
		writePerNode:     writePerNode,
		defaultTimeout:   defaultTimeout,
		maxResponseBytes: explorerMaxNodeResponseBytes,
		serviceToken:     config.ExplorerServiceToken(),
		health:           health,
	}
	client.Transport = nodeGatewayTransport{gateway: gateway}
	return gateway
}

type nodeGatewayTransport struct{ gateway *nodeGateway }

func (t nodeGatewayTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.gateway == nil {
		return nil, errors.New("node gateway transport is not initialized")
	}
	return t.gateway.Do(req)
}

func isExplicitAutoNode(raw string) bool {
	return strings.EqualFold(strings.TrimSpace(raw), explorerAutoNode)
}

func isAutoNodeToken(raw string) bool {
	v := strings.TrimSpace(raw)
	return v == "" || strings.EqualFold(v, explorerAutoNode)
}

func isGatewayWritePath(path string) bool {
	switch path {
	case "/tx", "/local20/evm/submit", "/local20/evm/nonce":
		return true
	default:
		return false
	}
}

func (g *nodeGateway) Resolve(raw string) (string, bool) {
	if g == nil {
		if isAutoNodeToken(raw) {
			return "", false
		}
		return normalizeExplorerNode(raw), true
	}
	value := strings.TrimSpace(raw)
	if isAutoNodeToken(value) {
		return g.pickBalancedNode()
	}
	if node, ok := g.nodes[value]; ok {
		return node, true
	}
	node := normalizeExplorerNode(value)
	if node == "" {
		return "", false
	}
	_, ok := g.allowed[node]
	return node, ok
}

func (g *nodeGateway) pickBalancedNode() (string, bool) {
	if len(g.defaultNodes) == 0 {
		return "", false
	}
	if len(g.defaultNodes) == 1 {
		return g.defaultNodes[0], true
	}
	g.healthMu.RLock()
	var maxH uint64
	hasProbedHealthy := false
	for _, n := range g.defaultNodes {
		if st := g.health[n]; st != nil && st.probed && st.healthy {
			if !hasProbedHealthy || st.finalizedHeight > maxH {
				maxH = st.finalizedHeight
				hasProbedHealthy = true
			}
		}
	}
	var candidates []string
	if hasProbedHealthy {
		for _, n := range g.defaultNodes {
			if st := g.health[n]; st != nil && st.probed && st.healthy && withinHeightLag(st.finalizedHeight, maxH, explorerHealthHeightLag) {
				candidates = append(candidates, n)
			}
		}
	} else {
		for _, n := range g.defaultNodes {
			if st := g.health[n]; st == nil || st.consecutiveFails < explorerHealthFailThreshold {
				candidates = append(candidates, n)
			}
		}
	}
	g.healthMu.RUnlock()
	if len(candidates) == 0 {
		return g.defaultNodes[0], true
	}
	candidates = preferLoopbackCandidates(candidates)
	idx := g.rr.Add(1) - 1
	return candidates[idx%uint64(len(candidates))], true
}

func withinHeightLag(height, maxH, maxLag uint64) bool {
	return height >= maxH || maxH-height <= maxLag
}

func preferLoopbackCandidates(candidates []string) []string {
	var loopback []string
	for _, n := range candidates {
		if isLoopbackExplorerNode(n) {
			loopback = append(loopback, n)
		}
	}
	if len(loopback) > 0 && len(loopback) < len(candidates) {
		return loopback
	}
	return candidates
}

type scoredGatewayNode struct {
	node     string
	height   uint64
	order    int
	loopback bool
}

func sortScoredGatewayNodes(nodes []scoredGatewayNode, maxH, maxLag uint64) {
	tier := func(n scoredGatewayNode) int {
		if !withinHeightLag(n.height, maxH, maxLag) {
			return 2
		}
		if n.loopback {
			return 0
		}
		return 1
	}
	sort.Slice(nodes, func(i, j int) bool {
		if ti, tj := tier(nodes[i]), tier(nodes[j]); ti != tj {
			return ti < tj
		}
		if nodes[i].height != nodes[j].height {
			return nodes[i].height > nodes[j].height
		}
		return nodes[i].order < nodes[j].order
	})
}

                                                                                 
                                                                            
                                                                               
                                                                                 
func (g *nodeGateway) OrderedStickyNodes(preferred string, maxLag uint64, maxCandidates int) []string {
	if g == nil || len(g.defaultNodes) == 0 || maxCandidates <= 0 {
		return nil
	}
	pref := ""
	if raw := strings.TrimSpace(preferred); raw != "" {
		if resolved, ok := g.nodes[raw]; ok {
			pref = resolved
		} else if norm := normalizeExplorerNode(raw); norm != "" {
			if _, ok := g.allowed[norm]; ok {
				pref = norm
			}
		}
	}

	g.healthMu.RLock()
	var maxH uint64
	hasProbedHealthy := false
	for _, n := range g.defaultNodes {
		if st := g.health[n]; st != nil && st.probed && st.healthy {
			if !hasProbedHealthy || st.finalizedHeight > maxH {
				maxH = st.finalizedHeight
				hasProbedHealthy = true
			}
		}
	}

	out := make([]string, 0, min(maxCandidates, len(g.defaultNodes)))
	added := make(map[string]struct{}, len(g.defaultNodes))
	appendNode := func(n string) bool {
		if n == "" || len(out) >= maxCandidates {
			return len(out) >= maxCandidates
		}
		if _, dup := added[n]; dup {
			return false
		}
		added[n] = struct{}{}
		out = append(out, n)
		return len(out) >= maxCandidates
	}

	if hasProbedHealthy {
		if pref != "" {
			if st := g.health[pref]; st != nil && st.probed && st.healthy && withinHeightLag(st.finalizedHeight, maxH, maxLag) {
				appendNode(pref)
			}
		}
		healthy := make([]scoredGatewayNode, 0, len(g.defaultNodes))
		for i, n := range g.defaultNodes {
			if _, dup := added[n]; dup {
				continue
			}
			if st := g.health[n]; st != nil && st.probed && st.healthy {
				healthy = append(healthy, scoredGatewayNode{node: n, height: st.finalizedHeight, order: i, loopback: isLoopbackExplorerNode(n)})
			}
		}
		sortScoredGatewayNodes(healthy, maxH, maxLag)
		for _, item := range healthy {
			if appendNode(item.node) {
				break
			}
		}
		if len(out) < maxCandidates {
			for _, n := range g.defaultNodes {
				if st := g.health[n]; st == nil || (!st.probed && st.consecutiveFails < explorerHealthFailThreshold) {
					if appendNode(n) {
						break
					}
				}
			}
		}
	} else {
		if pref != "" {
			if st := g.health[pref]; st == nil || st.consecutiveFails < explorerHealthFailThreshold {
				appendNode(pref)
			}
		}
		for _, wantLoopback := range []bool{true, false} {
			for _, n := range g.defaultNodes {
				if isLoopbackExplorerNode(n) != wantLoopback {
					continue
				}
				if st := g.health[n]; st == nil || st.consecutiveFails < explorerHealthFailThreshold {
					if appendNode(n) {
						break
					}
				}
			}
		}
		if len(out) == 0 {
			for _, n := range g.defaultNodes {
				if n == pref {
					continue
				}
				if appendNode(n) {
					break
				}
			}
			appendNode(pref)
		}
	}
	g.healthMu.RUnlock()
	return out
}

                                                                                
                                                                                
                                                                               
                                                               
func (g *nodeGateway) HealthyOrderedNodes(primary string, maxNodes int) ([]string, int) {
	if g == nil || len(g.defaultNodes) == 0 || maxNodes <= 0 {
		return nil, 0
	}
	pref := ""
	if raw := strings.TrimSpace(primary); raw != "" {
		if resolved, ok := g.nodes[raw]; ok {
			pref = resolved
		} else {
			pref = normalizeExplorerNode(raw)
		}
	}

	out := make([]string, 0, min(maxNodes, len(g.defaultNodes)+1))
	added := make(map[string]struct{}, len(g.defaultNodes)+1)
	appendNode := func(n string) bool {
		if n == "" {
			return false
		}
		if _, dup := added[n]; dup {
			return false
		}
		if len(out) >= maxNodes {
			return false
		}
		added[n] = struct{}{}
		out = append(out, n)
		return true
	}
	if pref != "" {
		appendNode(pref)
	}

	g.healthMu.RLock()
	var maxH uint64
	healthy := make([]scoredGatewayNode, 0, len(g.defaultNodes))
	unprobed := make([]string, 0, len(g.defaultNodes))
	skipped := 0
	for i, n := range g.defaultNodes {
		st := g.health[n]
		if st != nil && st.probed && st.healthy && st.finalizedHeight > maxH {
			maxH = st.finalizedHeight
		}
		if _, dup := added[n]; dup {
			continue
		}
		switch {
		case st != nil && st.probed && st.healthy:
			healthy = append(healthy, scoredGatewayNode{node: n, height: st.finalizedHeight, order: i, loopback: isLoopbackExplorerNode(n)})
		case st == nil || (!st.probed && st.consecutiveFails < explorerHealthFailThreshold):
			unprobed = append(unprobed, n)
		default:
			skipped++
		}
	}
	g.healthMu.RUnlock()

	sortScoredGatewayNodes(healthy, maxH, explorerHealthHeightLag)
	sort.SliceStable(unprobed, func(i, j int) bool {
		return isLoopbackExplorerNode(unprobed[i]) && !isLoopbackExplorerNode(unprobed[j])
	})
	for _, item := range healthy {
		if !appendNode(item.node) {
			skipped++
		}
	}
	for _, n := range unprobed {
		if !appendNode(n) {
			skipped++
		}
	}
	if len(out) == 0 {
		skipped = 0
		for _, n := range g.defaultNodes {
			if !appendNode(n) {
				skipped++
			}
		}
	}
	return out, skipped
}

func (s *server) orderedStickyNodes(preferred string, maxLag uint64, maxCandidates int) []string {
	if s == nil || maxCandidates <= 0 {
		return nil
	}
	if s.gateway != nil {
		return s.gateway.OrderedStickyNodes(preferred, maxLag, maxCandidates)
	}
	if len(s.defaultNodes) == 0 {
		return nil
	}
	allowed := func(node string) bool {
		if node == "" {
			return false
		}
		if len(s.allowedNodes) == 0 {
			return true
		}
		_, ok := s.allowedNodes[node]
		return ok
	}
	pref := normalizeExplorerNode(preferred)
	out := make([]string, 0, min(maxCandidates, len(s.defaultNodes)))
	seen := make(map[string]struct{}, len(s.defaultNodes))
	add := func(n string) bool {
		if !allowed(n) || len(out) >= maxCandidates {
			return len(out) >= maxCandidates
		}
		if _, dup := seen[n]; dup {
			return false
		}
		seen[n] = struct{}{}
		out = append(out, n)
		return len(out) >= maxCandidates
	}
	if pref != "" {
		add(pref)
	}
	for _, raw := range s.defaultNodes {
		if add(normalizeExplorerNode(raw)) {
			break
		}
	}
	return out
}

func (g *nodeGateway) IsAllowed(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	_, ok := g.Resolve(raw)
	return ok
}

func (g *nodeGateway) Do(req *http.Request) (*http.Response, error) {
	if g == nil || g.client == nil {
		return nil, errors.New("node gateway is not initialized")
	}
	if req == nil || req.URL == nil {
		return nil, errors.New("invalid node request")
	}
	if !strings.EqualFold(req.URL.Scheme, "https") {
		return nil, errExplorerNodeNotAllowed
	}
	node := normalizeExplorerNode(req.URL.Host)
	if node == "" {
		return nil, errExplorerNodeNotAllowed
	}
	if _, ok := g.allowed[node]; !ok {
		return nil, errExplorerNodeNotAllowed
	}

	var cancel context.CancelFunc
	if _, hasDeadline := req.Context().Deadline(); !hasDeadline && g.defaultTimeout > 0 {
		var ctx context.Context
		ctx, cancel = context.WithTimeout(req.Context(), g.defaultTimeout)
		req = req.WithContext(ctx)
	}
	finishCancel := func() {
		if cancel != nil {
			cancel()
		}
	}

	globalGate, perNodeMap := g.global, g.perNode
	if isGatewayWritePath(req.URL.Path) {
		globalGate, perNodeMap = g.writeGlobal, g.writePerNode
	}

	if err := acquireGatewaySlot(req.Context(), globalGate); err != nil {
		finishCancel()
		return nil, err
	}
	perNode := perNodeMap[node]
	if perNode == nil {
		<-globalGate
		finishCancel()
		return nil, errExplorerNodeNotAllowed
	}
	if err := acquireGatewaySlot(req.Context(), perNode); err != nil {
		<-globalGate
		finishCancel()
		return nil, err
	}

	                                                                             
	                                                                           
	                                                              
	req.Header.Set(config.ExplorerServiceHeader, "explorer")
	if g.serviceToken != "" {
		req.Header.Set(config.ExplorerServiceTokenHeader, g.serviceToken)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		<-perNode
		<-globalGate
		finishCancel()
		if !errors.Is(err, context.Canceled) {
			g.recordRequestFailure(node, err.Error())
		}
		return nil, err
	}
	if resp.StatusCode >= http.StatusInternalServerError {
		g.recordRequestFailure(node, resp.Status)
	} else {
		g.recordRequestSuccess(node)
	}
	if resp.Body == nil {
		<-perNode
		<-globalGate
		finishCancel()
		return resp, nil
	}
	if resp.ContentLength > g.maxResponseBytes {
		_ = resp.Body.Close()
		<-perNode
		<-globalGate
		finishCancel()
		return nil, errExplorerResponseTooBig
	}
	resp.Body = &gatewayReadCloser{
		ReadCloser: resp.Body,
		remaining:  g.maxResponseBytes,
		release: func() {
			<-perNode
			<-globalGate
			finishCancel()
		},
	}
	return resp, nil
}

                                                                              
                                                 
func (g *nodeGateway) SetOnHeightProbe(fn func(node string, resp *pb.HeightResponse)) {
	if g == nil {
		return
	}
	g.healthMu.Lock()
	g.onHeightProbe = fn
	g.healthMu.Unlock()
}

                                                                                
                                                                               
func (g *nodeGateway) StartHealthProbe(interval time.Duration) {
	if g == nil || len(g.defaultNodes) == 0 {
		return
	}
	if interval <= 0 {
		interval = explorerDefaultHealthProbeInterval
	}
	g.probeOnce.Do(func() {
		g.probeCtx, g.cancel = context.WithCancel(context.Background())
		g.wg.Add(1)
		go func() {
			defer g.wg.Done()
			g.probeAllNodes(g.probeCtx)
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-g.probeCtx.Done():
					return
				case <-ticker.C:
					g.probeAllNodes(g.probeCtx)
				}
			}
		}()
	})
}

func (g *nodeGateway) Stop() {
	if g == nil {
		return
	}
	g.stopOnce.Do(func() {
		if g.cancel != nil {
			g.cancel()
		}
	})
	g.wg.Wait()
}

func (g *nodeGateway) probeAllNodes(ctx context.Context) {
	sem := make(chan struct{}, explorerHealthProbeMaxConcurrency)
	var wg sync.WaitGroup
	for _, node := range g.defaultNodes {
		if ctx.Err() != nil {
			break
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return
		}
		wg.Add(1)
		go func(target string) {
			defer func() {
				<-sem
				wg.Done()
			}()
			g.probeSingleNode(ctx, target)
		}(node)
	}
	wg.Wait()
}

func (g *nodeGateway) probeSingleNode(parent context.Context, node string) {
	ctx, cancel := context.WithTimeout(parent, explorerHealthProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+node+"/heightquery", nil)
	if err != nil {
		g.recordProbeFailure(node, err.Error())
		return
	}
	req.Header.Set("Accept", "application/x-protobuf")
	req.Header.Set("X-Node-Address", "explorer-probe")
	req.Header.Set(config.ExplorerServiceHeader, "explorer")
	if g.serviceToken != "" {
		req.Header.Set(config.ExplorerServiceTokenHeader, g.serviceToken)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		g.recordProbeFailure(node, err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		g.recordProbeFailure(node, resp.Status)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		g.recordProbeFailure(node, err.Error())
		return
	}
	var hr pb.HeightResponse
	if err := pb.UnmarshalSanitize(raw, &hr); err != nil {
		g.recordProbeFailure(node, err.Error())
		return
	}
	g.healthMu.Lock()
	if st := g.health[node]; st != nil {
		st.probed = true
		st.healthy = true
		st.finalizedHeight = hr.LastAcceptedHeight
		st.consecutiveFails = 0
		st.lastOK = time.Now()
		st.lastErr = ""
	}
	onHeightProbe := g.onHeightProbe
	g.healthMu.Unlock()
	if onHeightProbe != nil {
		onHeightProbe(node, &hr)
	}
}

func (g *nodeGateway) recordProbeFailure(node, reason string) {
	g.healthMu.Lock()
	if st := g.health[node]; st != nil {
		st.probed = true
		st.consecutiveFails++
		st.lastErr = reason
		if st.consecutiveFails >= explorerHealthFailThreshold {
			st.healthy = false
		}
	}
	g.healthMu.Unlock()
}

func (g *nodeGateway) recordRequestFailure(node, reason string) {
	g.healthMu.Lock()
	if st := g.health[node]; st != nil {
		st.consecutiveFails++
		st.lastErr = reason
		if st.consecutiveFails >= explorerHealthFailThreshold {
			st.healthy = false
		}
	}
	g.healthMu.Unlock()
}

func (g *nodeGateway) IsNodeDegraded(node string) bool {
	if g == nil {
		return false
	}
	g.healthMu.RLock()
	st := g.health[node]
	degraded := st != nil && st.consecutiveFails > 0
	g.healthMu.RUnlock()
	return degraded
}

func (g *nodeGateway) recordRequestSuccess(node string) {
	g.healthMu.Lock()
	if st := g.health[node]; st != nil && st.consecutiveFails > 0 {
		st.consecutiveFails = 0
		st.lastErr = ""
		if st.probed {
			st.healthy = true
		}
	}
	g.healthMu.Unlock()
}

func (g *nodeGateway) HealthSnapshot() []nodeGatewayHealthItem {
	if g == nil {
		return nil
	}
	g.healthMu.RLock()
	defer g.healthMu.RUnlock()
	out := make([]nodeGatewayHealthItem, 0, len(g.defaultNodes))
	for _, n := range g.defaultNodes {
		item := nodeGatewayHealthItem{Node: n}
		if st := g.health[n]; st != nil {
			item.Probed = st.probed
			item.Healthy = st.healthy
			item.FinalizedHeight = st.finalizedHeight
			item.ConsecutiveFails = st.consecutiveFails
			item.LastError = st.lastErr
			if !st.lastOK.IsZero() {
				item.LastOK = st.lastOK.UTC().Format(time.RFC3339)
			}
		}
		out = append(out, item)
	}
	return out
}

func (g *nodeGateway) Stats() nodeGatewayStats {
	if g == nil {
		return nodeGatewayStats{}
	}
	return nodeGatewayStats{
		ReadInflight:  len(g.global),
		ReadCap:       cap(g.global),
		WriteInflight: len(g.writeGlobal),
		WriteCap:      cap(g.writeGlobal),
		Nodes:         g.HealthSnapshot(),
	}
}

func acquireGatewaySlot(ctx context.Context, gate chan struct{}) error {
	select {
	case gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type gatewayReadCloser struct {
	io.ReadCloser
	remaining int64
	release   func()
	once      sync.Once
}

func (r *gatewayReadCloser) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, errExplorerResponseTooBig
	}
	limit := r.remaining + 1
	if int64(len(p)) > limit {
		p = p[:int(limit)]
	}
	n, err := r.ReadCloser.Read(p)
	r.remaining -= int64(n)
	if r.remaining < 0 {
		return n, errExplorerResponseTooBig
	}
	return n, err
}

func (r *gatewayReadCloser) Close() error {
	err := r.ReadCloser.Close()
	r.once.Do(r.release)
	return err
}

func normalizeExplorerNode(raw string) string {
	value := strings.TrimSpace(raw)
	value = strings.TrimSuffix(value, "/")
	if value == "" {
		return ""
	}
	if strings.Contains(value, "://") {
		u, err := url.Parse(value)
		if err != nil || (!strings.EqualFold(u.Scheme, "https") && !strings.EqualFold(u.Scheme, "http")) || u.Host == "" || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
			return ""
		}
		value = u.Host
	}
	if strings.ContainsAny(value, "/?#@") {
		return ""
	}
	if _, _, err := net.SplitHostPort(value); err != nil {
		return ""
	}
	return value
}

func (s *server) resolveNode(raw string) (string, bool) {
	if s != nil && s.gateway != nil {
		return s.gateway.Resolve(raw)
	}
	if s == nil {
		return "", false
	}
	if isAutoNodeToken(raw) {
		if len(s.defaultNodes) == 0 {
			return "", false
		}
		value := normalizeExplorerNode(s.defaultNodes[0])
		if value == "" {
			return "", false
		}
		if len(s.allowedNodes) == 0 {
			return value, true
		}
		_, ok := s.allowedNodes[value]
		return value, ok
	}
	value := normalizeExplorerNode(raw)
	if value == "" {
		return "", false
	}
	if len(s.allowedNodes) == 0 {
		return value, true
	}
	_, ok := s.allowedNodes[value]
	return value, ok
}

func (s *server) nodeDo(req *http.Request) (*http.Response, error) {
	if s != nil && s.gateway != nil {
		return s.gateway.Do(req)
	}
	if s == nil || s.client == nil {
		return nil, errors.New("node client is not initialized")
	}
	return s.client.Do(req)
}

func writeBoundedNodeResponse(w http.ResponseWriter, resp *http.Response) {
	if resp == nil {
		http.Error(w, "node returned no response", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	body, err := readResponseBody(resp)
	if err != nil {
		http.Error(w, "node response exceeds Explorer budget", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}
