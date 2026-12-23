package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"dex/cmd/explorer/indexdb"
	"dex/protocol"
	"dex/utils/peerrep"

	"github.com/cespare/xxhash/v2"
	"github.com/gorilla/websocket"
)

                                                                                                                        
                                                                                                 
const (
	wsAbuseThreshold               = 15
	wsAbuseBanWindow               = 2 * time.Minute
	wsMarketTradesLimit            = 40
	wsClosedPositionsPageLimit     = 50
	defaultMaxWSClients            = 10000
	defaultMaxWSSubs               = 12
	defaultMaxWSPublicGroups       = 512
	defaultMaxWSSubscriptionGroups = 4096
	defaultWSWorkers               = 16
	wsSingleSubQueueDepth          = 4096
	wsSingleSubMaxWorkers          = 16
	wsTopicCacheMaxEntries         = 2048
	wsTopicCacheMaxBytes           = 32 << 20
	wsTopicCacheMaxInflight        = 64
	wsPublicTopicCacheTTL          = 3 * time.Second
	wsPrivateTopicCacheTTL         = 2 * time.Second
	wsMaxMessageBytes              = 2 << 10
	wsMaxParamsBytes               = 1 << 10
	wsMaxRequestIDBytes            = 64
	wsMaxAbuseTrackerEntries       = 4096
	wsClientSendQueueDepth         = 8
	wsMaxOutboundMessageBytes      = 1 << 20
	wsOutboundBudgetBytes          = 64 << 20
	wsOutboundBudgetUnitBytes      = 4 << 10
	wsRecentBlocksTopic            = "recent_blocks"
	wsRecentBlocksRefreshInterval  = 5 * time.Second
)

func firstNonEmpty(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}

                                                                             
                                                                                                                     
func (h *wsHub) newUpgrader() websocket.Upgrader {
	return websocket.Upgrader{CheckOrigin: h.srv.isOriginAllowed}
}

                                                       
type wsMsg struct {
	Action string          `json:"action"`                   
	Topic  string          `json:"topic"`                                            
	Params json.RawMessage `json:"params,omitempty"`
}

                                                                                                    
type wsPush struct {
	Topic  string `json:"topic"`
	Height uint64 `json:"height,omitempty"`
	Error  string `json:"error,omitempty"`
	Code   string `json:"code,omitempty"`
	Data   any    `json:"data,omitempty"`
}

type wsClient struct {
	hub        *wsHub
	conn       *websocket.Conn
	remote     string
	mu         sync.Mutex
	subs       map[string]json.RawMessage                                                  
	reqIDs     map[string]string                                               
	lastHash   map[string]uint64                                              
	send       chan wsOutboundMessage
	sendMu     sync.Mutex
	sendClosed bool
	done       chan struct{}

	previewRevision map[string]uint64
}

type wsOutboundMessage struct {
	data    []byte
	release func()
}

type singleSubJob struct {
	client *wsClient
	key    subKey
	force  bool
}

type wsHubStatsSnapshot struct {
	Clients           int    `json:"clients"`
	MaxClients        int    `json:"max_clients"`
	PublicGroups      int    `json:"public_groups"`
	MaxPublicGroups   int    `json:"max_public_groups"`
	PrivateGroups     int    `json:"private_groups"`
	MaxPrivateGroups  int    `json:"max_private_groups"`
	OutboundSlotsUsed int    `json:"outbound_slots_used"`
	OutboundSlotsCap  int    `json:"outbound_slots_cap"`
	LatestHeight      uint64 `json:"latest_height"`
	PushedMsgsTotal   uint64 `json:"pushed_msgs_total"`
	DroppedMsgsTotal  uint64 `json:"dropped_msgs_total"`
	CapacityRejects   uint64 `json:"capacity_rejects_total"`
	DirtyBroadcasts   uint64 `json:"dirty_broadcasts_total"`
}

type wsHub struct {
	srv      *server
	clients  map[*wsClient]struct{}
	mu       sync.RWMutex
	stopped  bool
	clientIP func(*http.Request) string

	maxClients       int
	maxSubs          int
	workers          int
	maxGroups        int
	maxPublicGroups  int
	maxPrivateGroups int

	                                                                           
	                                                                            
	                                                              
	subMu                sync.Mutex
	subRefs              map[subKey]int
	ownerSessions        map[string]map[string]struct{}                                                                             
	ownerSessionSubCount map[string]int                                                                                                     
	publicGroups         int
	privateGroups        int

	topicCache  *boundedTTLCache[topicPayload]
	singleSubCh chan singleSubJob

	dirtyMu         sync.Mutex
	pendingDirty    indexdb.BlockDirtySet
	hasPendingDirty bool
	dirtyTrigger    chan struct{}
	latestHeight    atomic.Uint64
	previewWake     chan struct{}
	previewTip      atomic.Pointer[previewAnchor]

	                                                                                      
	                                                                                                 
	trigger             chan struct{}
	topicTrigger        chan string
	recentBlocksTrigger chan struct{}
	summaryTrigger      chan struct{}
	lastSummaryHeight   atomic.Uint64
	stopCh              chan struct{}
	startedCh           chan struct{}
	doneCh              chan struct{}
	stopOnce            sync.Once
	ctx                 context.Context
	cancel              context.CancelFunc

	                                                           
	outboundSlots chan struct{}

	                                                                        
	abuse *peerrep.Tracker

	pushedMsgs      atomic.Uint64
	droppedMsgs     atomic.Uint64
	capacityRejects atomic.Uint64
	dirtyBroadcasts atomic.Uint64
}

type subKey struct{ topic, params string }

func (k subKey) cacheKey() string { return k.topic + "|" + k.params }

                                                  
                                                                                                   
                                                                                         
type topicPayload struct {
	data      json.RawMessage
	stable    []byte
	skipCache bool
}

func wsPayloadWeight(payload topicPayload) (int64, bool) {
	if len(payload.data) == 0 || len(payload.data) > wsMaxOutboundMessageBytes {
		return 0, false
	}
	if len(payload.stable) > wsMaxOutboundMessageBytes {
		return 0, false
	}
	return int64(len(payload.data) + len(payload.stable)), true
}

func isPublicWSTopic(topic string) bool {
	switch topic {
	case "summary", "orderbook", "futures", "withdraw_queue", "withdraw_monitor_v2",
		"witness_flow", "witness_list", "recent_txs", "recent_blocks", "dkg_sessions":
		return true
	default:
		return false
	}
}

func newWSHub(srv *server, maxClients, maxSubs, maxGroups, workers int) *wsHub {
	if maxClients <= 0 {
		maxClients = defaultMaxWSClients
	}
	if maxSubs <= 0 {
		maxSubs = defaultMaxWSSubs
	}
	if workers <= 0 {
		workers = defaultWSWorkers
	}
	if maxGroups <= 0 {
		maxGroups = defaultMaxWSSubscriptionGroups
	}
	maxPublic := defaultMaxWSPublicGroups
	if maxGroups < maxPublic {
		maxPublic = maxGroups
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &wsHub{
		srv:                 srv,
		clients:             make(map[*wsClient]struct{}),
		maxClients:          maxClients,
		maxSubs:             maxSubs,
		workers:             workers,
		maxGroups:           maxGroups,
		maxPublicGroups:     maxPublic,
		maxPrivateGroups:    maxGroups,
		subRefs:              make(map[subKey]int),
		ownerSessions:        make(map[string]map[string]struct{}),
		ownerSessionSubCount: make(map[string]int),
		topicCache:          newBoundedTTLCache[topicPayload](wsTopicCacheMaxEntries, wsTopicCacheMaxBytes, wsTopicCacheMaxInflight),
		singleSubCh:         make(chan singleSubJob, wsSingleSubQueueDepth),
		dirtyTrigger:        make(chan struct{}, 1),
		previewWake:         make(chan struct{}, 1),
		trigger:             make(chan struct{}, 1),
		topicTrigger:        make(chan string, 1),
		recentBlocksTrigger: make(chan struct{}, 1),
		summaryTrigger:      make(chan struct{}, 1),
		stopCh:              make(chan struct{}),
		startedCh:           make(chan struct{}),
		doneCh:              make(chan struct{}),
		ctx:                 ctx,
		cancel:              cancel,
		outboundSlots:       make(chan struct{}, wsOutboundBudgetBytes/wsOutboundBudgetUnitBytes),
		abuse:               peerrep.New(wsAbuseThreshold, wsAbuseBanWindow),
	}
	h.abuse.SetOnBan(func(key, reason string, count int) {
		log.Printf("ws client %s banned for %s after %d abuse events: %s", key, wsAbuseBanWindow, count, reason)
		h.disconnectByRemote(key)
	})
	h.abuse.SetMaxEntries(wsMaxAbuseTrackerEntries)
	return h
}

func (h *wsHub) Stats() wsHubStatsSnapshot {
	if h == nil {
		return wsHubStatsSnapshot{}
	}
	h.mu.RLock()
	clients := len(h.clients)
	h.mu.RUnlock()
	h.subMu.Lock()
	pubG, privG := h.publicGroups, h.privateGroups
	h.subMu.Unlock()
	maxPub, maxPriv := h.effectiveGroupLimits()
	usedSlots, capSlots := 0, 0
	if h.outboundSlots != nil {
		usedSlots, capSlots = len(h.outboundSlots), cap(h.outboundSlots)
	}
	return wsHubStatsSnapshot{
		Clients:           clients,
		MaxClients:        h.maxClients,
		PublicGroups:      pubG,
		MaxPublicGroups:   maxPub,
		PrivateGroups:     privG,
		MaxPrivateGroups:  maxPriv,
		OutboundSlotsUsed: usedSlots,
		OutboundSlotsCap:  capSlots,
		LatestHeight:      h.latestHeight.Load(),
		PushedMsgsTotal:   h.pushedMsgs.Load(),
		DroppedMsgsTotal:  h.droppedMsgs.Load(),
		CapacityRejects:   h.capacityRejects.Load(),
		DirtyBroadcasts:   h.dirtyBroadcasts.Load(),
	}
}

func (h *wsHub) TopicCacheStats() boundedCacheStats {
	if h == nil || h.topicCache == nil {
		return boundedCacheStats{}
	}
	return h.topicCache.Stats()
}

func (h *wsHub) effectiveGroupLimits() (maxPublic, maxPrivate int) {
	maxPrivate = h.maxPrivateGroups
	if maxPrivate <= 0 {
		maxPrivate = h.maxGroups
	}
	if maxPrivate <= 0 {
		maxPrivate = defaultMaxWSSubscriptionGroups
	}
	maxPublic = h.maxPublicGroups
	if maxPublic <= 0 {
		maxPublic = defaultMaxWSPublicGroups
		if maxPrivate < maxPublic {
			maxPublic = maxPrivate
		}
	}
	return maxPublic, maxPrivate
}

                                                                                          
func (h *wsHub) disconnectByRemote(remote string) {
	h.mu.RLock()
	victims := make([]*wsClient, 0)
	for c := range h.clients {
		if c.remote == remote {
			victims = append(victims, c)
		}
	}
	h.mu.RUnlock()
	for _, c := range victims {
		c.conn.Close()
	}
}

func (h *wsHub) requestClientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	if h != nil && h.clientIP != nil {
		return h.clientIP(r)
	}
	return explorerClientIP(r.RemoteAddr)
}

func (h *wsHub) advanceLatestHeight(height uint64) {
	if height == 0 {
		return
	}
	for {
		cur := h.latestHeight.Load()
		if height <= cur || h.latestHeight.CompareAndSwap(cur, height) {
			return
		}
	}
}

                                                                                 
                                                             
func (h *wsHub) OnBlockDirty(dirty indexdb.BlockDirtySet) {
	if h == nil {
		return
	}
	h.advanceLatestHeight(dirty.Height)
	h.triggerPreview()
	h.dirtyMu.Lock()
	if !h.hasPendingDirty {
		h.pendingDirty = dirty
		h.hasPendingDirty = true
	} else {
		h.pendingDirty.Merge(&dirty)
	}
	h.dirtyMu.Unlock()
	if h.dirtyTrigger != nil {
		select {
		case h.dirtyTrigger <- struct{}{}:
		default:
		}
	}
	if dirty.Height > 0 && (h.srv == nil || h.srv.advanceRecentBlockHeight(dirty.Height)) {
		h.InvalidateRecentBlocksCache()
		h.TriggerRecentBlocks()
	}
	if dirty.Height > 0 {
		h.OnSummaryBlockHeight(dirty.Height)
	}
}

func (h *wsHub) takePendingDirty() (indexdb.BlockDirtySet, bool) {
	h.dirtyMu.Lock()
	defer h.dirtyMu.Unlock()
	if !h.hasPendingDirty {
		return indexdb.BlockDirtySet{}, false
	}
	out := h.pendingDirty
	h.pendingDirty = indexdb.BlockDirtySet{}
	h.hasPendingDirty = false
	return out, true
}

                                                     
func (h *wsHub) Trigger() {
	if h == nil || h.trigger == nil {
		return
	}
	select {
	case h.trigger <- struct{}{}:
	default:
	}
}

                                                                                        
func (h *wsHub) TriggerRecentBlocks() {
	if h == nil || h.recentBlocksTrigger == nil {
		return
	}
	select {
	case h.recentBlocksTrigger <- struct{}{}:
	default:
	}
}

                                                                             
                                                                                 
func (h *wsHub) InvalidateRecentBlocksCache() {
	if h == nil || h.topicCache == nil {
		return
	}
	const prefix = wsRecentBlocksTopic + "|"
	h.topicCache.DeleteFunc(func(key string) bool {
		return strings.HasPrefix(key, prefix)
	})
}

                                                                                
func (h *wsHub) TriggerSummary() {
	if h == nil || h.summaryTrigger == nil {
		return
	}
	select {
	case h.summaryTrigger <- struct{}{}:
	default:
	}
}

                                                                               
                                                                            
func (h *wsHub) OnSummaryBlockHeight(height uint64) {
	if h == nil || height == 0 {
		return
	}
	for {
		cur := h.lastSummaryHeight.Load()
		if height <= cur {
			return
		}
		if h.lastSummaryHeight.CompareAndSwap(cur, height) {
			break
		}
	}
	if h.srv != nil {
		h.srv.invalidateMinerNetworkStatusCache()
		if h.srv.summaryCache != nil {
			h.srv.summaryCache.advanceGeneration()
		}
	}
	h.TriggerSummary()
}

                                                  
func (h *wsHub) TriggerTopic(topic string) {
	if topic == wsRecentBlocksTopic {
		h.TriggerRecentBlocks()
		return
	}
	if topic == wsSummaryTopic {
		h.TriggerSummary()
		return
	}
	if topic == "" {
		h.Trigger()
		return
	}
	if h == nil || h.topicTrigger == nil {
		return
	}
	select {
	case h.topicTrigger <- topic:
	default:
	}
}

                                                                        
func (h *wsHub) Stop() {
	if h == nil {
		return
	}
	h.stopOnce.Do(func() {
		h.mu.Lock()
		h.stopped = true
		clients := make([]*wsClient, 0, len(h.clients))
		for client := range h.clients {
			clients = append(clients, client)
		}
		h.mu.Unlock()
		if h.cancel != nil {
			h.cancel()
		}
		if h.stopCh != nil {
			close(h.stopCh)
		}
		for _, client := range clients {
			_ = client.conn.Close()
		}
	})
	if h.startedCh != nil && h.doneCh != nil {
		select {
		case <-h.startedCh:
			<-h.doneCh
		default:
		}
	}
}

func (h *wsHub) register(c *wsClient) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped {
		return false
	}
	maxClients := h.maxClients
	if maxClients <= 0 {
		maxClients = defaultMaxWSClients
	}
	if len(h.clients) >= maxClients {
		return false
	}
	h.clients[c] = struct{}{}
	return true
}

func (h *wsHub) unregister(c *wsClient) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
	h.releaseClientSubscriptions(c)
}

                                                                                        
                               
func (h *wsHub) replaceSubscriptionLocked(c *wsClient, topic string, params json.RawMessage) (bool, bool) {
	newKey := subKey{topic: topic, params: string(params)}
	oldRaw, hadOld := c.subs[topic]
	oldKey := subKey{topic: topic, params: string(oldRaw)}
	if hadOld && oldKey == newKey {
		return true, true
	}

	maxPub, maxPriv := h.effectiveGroupLimits()
	isPub := isPublicWSTopic(topic)

	h.subMu.Lock()
	defer h.subMu.Unlock()
	if h.subRefs == nil {
		h.subRefs = make(map[subKey]int)
	}
	newRefs := h.subRefs[newKey]
	if newRefs == 0 {
		                                                                                
		releasingSoleOld := hadOld && h.subRefs[oldKey] == 1
		if isPub {
			after := h.publicGroups
			if releasingSoleOld && after > 0 {
				after--
			}
			if after >= maxPub {
				return false, false
			}
		} else {
			after := h.privateGroups
			if releasingSoleOld && after > 0 {
				after--
			}
			if after >= maxPriv {
				return false, false
			}
		}
	}
	if hadOld {
		h.decrementGroupLocked(oldKey)
	}
	if h.subRefs[newKey] == 0 {
		if isPub {
			h.publicGroups++
		} else {
			h.privateGroups++
		}
		if owner, ok := sessionSubOwner(newKey); ok {
			if h.ownerSessionSubCount == nil {
				h.ownerSessionSubCount = make(map[string]int)
			}
			h.ownerSessionSubCount[owner]++
		}
	}
	h.subRefs[newKey]++
	c.subs[topic] = params
	return true, false
}

func sessionSubOwner(key subKey) (string, bool) {
	switch key.topic {
	case "my_positions", "my_orders", "my_future_orders":
	default:
		return "", false
	}
	p := parseSimpleParams([]byte(key.params))
	if p["include_sessions"] != "1" {
		return "", false
	}
	owner := strings.ToLower(strings.TrimSpace(firstNonEmpty(p["address"], p["owner"])))
	if owner == "" {
		return "", false
	}
	return owner, true
}

                                                                                                      
                                                                                            
func (h *wsHub) updateOwnerSessionsFromPayload(params []byte, raw json.RawMessage) {
	if h == nil || len(raw) == 0 {
		return
	}
	p := parseSimpleParams(params)
	if p["include_sessions"] != "1" {
		return
	}
	owner := strings.ToLower(strings.TrimSpace(firstNonEmpty(p["address"], p["owner"])))
	if owner == "" {
		return
	}
	var env struct {
		SessionAddresses []string `json:"session_addresses"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return
	}
	h.subMu.Lock()
	defer h.subMu.Unlock()
	if h.ownerSessionSubCount[owner] <= 0 {
		delete(h.ownerSessions, owner)
		return
	}
	if len(env.SessionAddresses) == 0 {
		delete(h.ownerSessions, owner)
		return
	}
	if h.ownerSessions == nil {
		h.ownerSessions = make(map[string]map[string]struct{})
	}
	set := make(map[string]struct{}, minInt(len(env.SessionAddresses), protocol.MaxSessionsPerOwner))
	for _, sa := range env.SessionAddresses {
		if !protocol.IsSessionAddress(sa) {
			continue
		}
		set[sa] = struct{}{}
		if len(set) >= protocol.MaxSessionsPerOwner {
			break
		}
	}
	if len(set) == 0 {
		delete(h.ownerSessions, owner)
	} else {
		h.ownerSessions[owner] = set
	}
}

func (h *wsHub) decrementGroupLocked(key subKey) {
	refs := h.subRefs[key]
	if refs <= 1 {
		if refs > 0 {
			delete(h.subRefs, key)
			if isPublicWSTopic(key.topic) {
				if h.publicGroups > 0 {
					h.publicGroups--
				}
			} else {
				if h.privateGroups > 0 {
					h.privateGroups--
				}
			}
			if owner, ok := sessionSubOwner(key); ok {
				if cur := h.ownerSessionSubCount[owner] - 1; cur <= 0 {
					delete(h.ownerSessionSubCount, owner)
					delete(h.ownerSessions, owner)
				} else {
					h.ownerSessionSubCount[owner] = cur
				}
			}
		}
		return
	}
	h.subRefs[key] = refs - 1
}

                                                                       
func (h *wsHub) removeSubscriptionLocked(c *wsClient, topic string) {
	params, exists := c.subs[topic]
	if !exists {
		return
	}
	key := subKey{topic: topic, params: string(params)}
	h.subMu.Lock()
	h.decrementGroupLocked(key)
	h.subMu.Unlock()
	delete(c.subs, topic)
	delete(c.reqIDs, topic)
}

func (h *wsHub) releaseClientSubscriptions(c *wsClient) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.subs) == 0 {
		return
	}
	h.subMu.Lock()
	for topic, params := range c.subs {
		h.decrementGroupLocked(subKey{topic: topic, params: string(params)})
	}
	h.subMu.Unlock()
	clear(c.subs)
	clear(c.reqIDs)
}

                                           
func (h *wsHub) handleWS(w http.ResponseWriter, r *http.Request) {
	if h.isStopped() {
		http.Error(w, "Explorer is shutting down", http.StatusServiceUnavailable)
		return
	}
	remote := h.requestClientIP(r)
	if h.abuse != nil && h.abuse.IsBanned(remote) {
		http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
		return
	}
	up := h.newUpgrader()
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("ws upgrade: %v", err)
		return
	}
	c := &wsClient{
		hub:    h,
		conn:   conn,
		remote: remote,
		subs:   make(map[string]json.RawMessage),
		reqIDs: make(map[string]string),
		send:   make(chan wsOutboundMessage, wsClientSendQueueDepth),
		done:   make(chan struct{}),
	}
	if !h.register(c) {
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseTryAgainLater, "WebSocket capacity reached"), time.Now().Add(time.Second))
		_ = conn.Close()
		return
	}
	go c.writePump()
	go c.readPump()
}

func (h *wsHub) isStopped() bool {
	if h == nil {
		return true
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.stopped
}

func (h *wsHub) sendClientError(c *wsClient, topic, code, message, reqID string) {
	if h == nil || c == nil {
		return
	}
	var data any
	if reqID != "" {
		data = map[string]string{
			"request_id": reqID,
			"code":       code,
			"error":      message,
		}
	}
	raw, err := json.Marshal(wsPush{
		Topic:  topic,
		Height: h.latestHeight.Load(),
		Code:   code,
		Error:  message,
		Data:   data,
	})
	if err != nil || len(raw) > wsMaxOutboundMessageBytes {
		return
	}
	release, ok := h.reserveOutbound(len(raw))
	if !ok {
		h.droppedMsgs.Add(1)
		return
	}
	if c.enqueueOutbound(wsOutboundMessage{data: raw, release: release}) {
		h.pushedMsgs.Add(1)
	} else {
		h.droppedMsgs.Add(1)
	}
}

func (h *wsHub) enqueueSingleSub(c *wsClient, key subKey, reqID string, force bool) {
	if h == nil || h.singleSubCh == nil {
		return
	}
	                                                                                                                   
	                                                                                                    
	if !force && key.topic == wsSummaryTopic && h.srv != nil && h.srv.summaryCache != nil {
		var p summarySubParams
		_ = json.Unmarshal([]byte(key.params), &p)
		if !p.IncludeBlock {
			nodes := h.resolveSummaryNodes(p.Nodes)
			if results, errs, ok, needsRefresh := h.srv.tryCachedSummary(nodes, false); ok {
				h.pushGroup(key, []*wsClient{c}, buildSummaryPayload(nodes, results, errs, 0, true))
				if needsRefresh {
					h.TriggerSummary()
				}
				return
			}
		}
	}
	if !force && h.topicCache != nil {
		if payload, ok := h.topicCache.Get(key.cacheKey()); ok {
			h.pushGroup(key, []*wsClient{c}, payload)
			return
		}
	}
	select {
	case h.singleSubCh <- singleSubJob{client: c, key: key, force: force}:
	default:
		h.capacityRejects.Add(1)
		h.sendClientError(c, key.topic, "BUSY", "subscription refresh queue busy", reqID)
	}
}

func (c *wsClient) readPump() {
	defer func() {
		c.closeOutbound()
		close(c.done)
		c.hub.unregister(c)
		_ = c.conn.Close()
	}()
	c.conn.SetReadLimit(wsMaxMessageBytes)
	c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	c.conn.SetPongHandler(func(string) error { c.conn.SetReadDeadline(time.Now().Add(60 * time.Second)); return nil })
	for {
		_, msg, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		var m wsMsg
		if json.Unmarshal(msg, &m) != nil {
			if c.hub.abuse != nil {
				c.hub.abuse.RecordFailure(c.remote, "invalid ws msg")
			}
			continue
		}
		if m.Action != "sub" && m.Action != "unsub" {
			if c.hub.abuse != nil {
				c.hub.abuse.RecordFailure(c.remote, "unknown action")
			}
			continue
		}
		if !isAllowedWSTopic(m.Topic) {
			if c.hub.abuse != nil {
				c.hub.abuse.RecordFailure(c.remote, "unknown topic")
			}
			continue
		}
		params, reqID, err := canonicalWSParamsWithRequestID(m.Params)
		if err != nil {
			if c.hub.abuse != nil {
				c.hub.abuse.RecordFailure(c.remote, "invalid topic params")
			}
			continue
		}
		c.mu.Lock()
		switch m.Action {
		case "sub":
			maxSubs := c.hub.maxSubs
			if maxSubs <= 0 {
				maxSubs = defaultMaxWSSubs
			}
			if _, exists := c.subs[m.Topic]; !exists && len(c.subs) >= maxSubs {
				c.mu.Unlock()
				c.hub.capacityRejects.Add(1)
				c.hub.sendClientError(c, m.Topic, "CAPACITY_REACHED", "per-client subscription limit reached", reqID)
				continue
			}
			admitted, sameKey := c.hub.replaceSubscriptionLocked(c, m.Topic, params)
			if !admitted {
				c.mu.Unlock()
				c.hub.capacityRejects.Add(1)
				c.hub.sendClientError(c, m.Topic, "CAPACITY_REACHED", "subscription capacity reached", reqID)
				continue
			}
			if c.reqIDs == nil {
				c.reqIDs = make(map[string]string)
			}
			if reqID != "" {
				c.reqIDs[m.Topic] = reqID
			} else {
				delete(c.reqIDs, m.Topic)
			}
			delete(c.lastHash, m.Topic)
			delete(c.previewRevision, m.Topic)
			newKey := subKey{topic: m.Topic, params: string(params)}
			c.mu.Unlock()
			if _, ok := previewSubscription(newKey); ok {
				c.hub.triggerPreview()
			}
			                                                                                                       
			c.hub.enqueueSingleSub(c, newKey, reqID, sameKey)
			continue
		case "unsub":
			c.hub.removeSubscriptionLocked(c, m.Topic)
			delete(c.lastHash, m.Topic)
			delete(c.previewRevision, m.Topic)
		}
		c.mu.Unlock()
	}
}

func isAllowedWSTopic(topic string) bool {
	switch topic {
	case "summary", "orderbook", "futures", "withdraw_queue", "withdraw_monitor_v2", "witness_flow",
		"witness_list", "witness_my", "recent_txs", "recent_blocks", "dkg_sessions",
		"my_orders", "my_future_orders", "account", "my_positions",
		"my_closed_positions", "referral", "user_activity":
		return true
	default:
		return false
	}
}

func canonicalWSParams(raw json.RawMessage) (json.RawMessage, error) {
	canonical, _, err := canonicalWSParamsWithRequestID(raw)
	return canonical, err
}

                                                                                
                                                                               
                                                             
func canonicalWSParamsWithRequestID(raw json.RawMessage) (json.RawMessage, string, error) {
	if len(raw) == 0 {
		return json.RawMessage("{}"), "", nil
	}
	if len(raw) > wsMaxParamsBytes {
		return nil, "", fmt.Errorf("params exceed %d bytes", wsMaxParamsBytes)
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, "", err
	}
	reqID := ""
	if obj, ok := value.(map[string]any); ok {
		if rawID, exists := obj["request_id"]; exists {
			idStr, isStr := rawID.(string)
			if !isStr || len(idStr) > wsMaxRequestIDBytes {
				return nil, "", fmt.Errorf("invalid request_id")
			}
			reqID = idStr
			delete(obj, "request_id")
		}
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return nil, "", err
	}
	return json.RawMessage(canonical), reqID, nil
}

func (c *wsClient) writePump() {
	ticker := time.NewTicker(30 * time.Second)
	defer func() { ticker.Stop(); c.conn.Close() }()
	for {
		select {
		case <-c.done:
			c.conn.WriteMessage(websocket.CloseMessage, nil)
			return
		case msg := <-c.send:
			c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			err := c.conn.WriteMessage(websocket.TextMessage, msg.data)
			if msg.release != nil {
				msg.release()
			}
			if err != nil {
				return
			}
		case <-ticker.C:
			c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func (h *wsHub) topicCacheTTL(topic string) time.Duration {
	if isPublicWSTopic(topic) {
		return wsPublicTopicCacheTTL
	}
	return wsPrivateTopicCacheTTL
}

func (h *wsHub) handleSingleSubJob(job singleSubJob) {
	if h == nil || job.client == nil {
		return
	}
	hubCtx := h.ctx
	if hubCtx == nil {
		hubCtx = context.Background()
	}
	if hubCtx.Err() != nil {
		return
	}
	                                                                         
	job.client.mu.Lock()
	curParams, stillSub := job.client.subs[job.key.topic]
	stillMatch := stillSub && string(curParams) == job.key.params
	job.client.mu.Unlock()
	if !stillMatch {
		return
	}

	var payload topicPayload
	if h.topicCache != nil {
		cacheKey := job.key.cacheKey()
		if job.force {
			h.topicCache.Delete(cacheKey)
		}
		var err error
		ttl := h.topicCacheTTL(job.key.topic)
		payload, err = h.topicCache.GetOrLoadWithTTL(hubCtx, cacheKey, func(_ context.Context) (topicPayload, int64, time.Duration, error) {
			fetched := h.fetchTopicData(job.key.topic, []byte(job.key.params))
			weight, fits := wsPayloadWeight(fetched)
			if !fits {
				return topicPayload{}, 0, 0, errors.New("empty or oversized payload")
			}
			entryTTL := ttl
			if fetched.skipCache {
				entryTTL = 0
			}
			return fetched, weight, entryTTL, nil
		})
		if err != nil {
			return
		}
	} else {
		payload = h.fetchTopicData(job.key.topic, []byte(job.key.params))
		if _, fits := wsPayloadWeight(payload); !fits {
			return
		}
	}
	h.pushGroup(job.key, []*wsClient{job.client}, payload)
}

                                                                             
                                                
func (h *wsHub) run() {
	close(h.startedCh)
	defer close(h.doneCh)
	recent := h.recentBlocksTrigger
	recentTicker := time.NewTicker(wsRecentBlocksRefreshInterval)
	defer recentTicker.Stop()
	recentTick := recentTicker.C

	summaryCh := h.summaryTrigger
	hasSummaryWarm := h.srv != nil && h.srv.summaryCache != nil
	var summaryTicker *time.Ticker
	var summaryTick <-chan time.Time
	if hasSummaryWarm {
		summaryTicker = time.NewTicker(wsSummaryRefreshInterval)
		defer summaryTicker.Stop()
		summaryTick = summaryTicker.C
	}

	var auxWG sync.WaitGroup
	if h.previewWake != nil {
		auxWG.Add(1)
		go func() {
			defer auxWG.Done()
			h.runMarketPreviews()
		}()
	}
	if h.workers > 1 {
		auxWG.Add(1)
		go func() {
			defer auxWG.Done()
			for {
				select {
				case <-h.stopCh:
					return
				case <-h.recentBlocksTrigger:
				case <-recentTicker.C:
				}
				h.broadcastTopic(wsRecentBlocksTopic)
			}
		}()
		recent = nil
		recentTick = nil
		if hasSummaryWarm {
			auxWG.Add(1)
			go func() {
				defer auxWG.Done()
				h.refreshAndBroadcastSummary()
				summaryTicker.Reset(wsSummaryRefreshInterval)
				for {
					select {
					case <-h.stopCh:
						return
					case <-h.summaryTrigger:
					case <-summaryTicker.C:
					}
					h.refreshAndBroadcastSummary()
					summaryTicker.Reset(wsSummaryRefreshInterval)
				}
			}()
			summaryCh = nil
			summaryTick = nil
		}
	} else if hasSummaryWarm {
		h.TriggerSummary()
	}

	if h.singleSubCh != nil {
		subWorkers := h.workers
		if subWorkers < 2 {
			subWorkers = 2
		}
		if subWorkers > wsSingleSubMaxWorkers {
			subWorkers = wsSingleSubMaxWorkers
		}
		for i := 0; i < subWorkers; i++ {
			auxWG.Add(1)
			go func() {
				defer auxWG.Done()
				for {
					select {
					case <-h.stopCh:
						return
					case job := <-h.singleSubCh:
						h.handleSingleSubJob(job)
					}
				}
			}()
		}
	}
	defer auxWG.Wait()

	fallback := time.NewTicker(30 * time.Second)
	defer fallback.Stop()
	for {
		select {
		case <-h.dirtyTrigger:
			if dirty, ok := h.takePendingDirty(); ok {
				h.dirtyBroadcasts.Add(1)
				h.broadcastSelected("", &dirty)
			}
		case <-h.trigger:
			h.broadcast()
		case <-recent:
			h.broadcastTopic(wsRecentBlocksTopic)
		case <-recentTick:
			h.broadcastTopic(wsRecentBlocksTopic)
		case <-summaryCh:
			if hasSummaryWarm {
				h.refreshAndBroadcastSummary()
				summaryTicker.Reset(wsSummaryRefreshInterval)
			} else {
				h.broadcastTopic(wsSummaryTopic)
			}
		case <-summaryTick:
			h.refreshAndBroadcastSummary()
			summaryTicker.Reset(wsSummaryRefreshInterval)
		case topic := <-h.topicTrigger:
			h.broadcastTopic(topic)
		case <-fallback.C:
			h.broadcast()
		case <-h.stopCh:
			return
		}
	}
}

func (h *wsHub) broadcast() {
	h.broadcastSelected("", nil)
}

func (h *wsHub) broadcastTopic(onlyTopic string) {
	h.broadcastSelected(onlyTopic, nil)
}

func dirtyHasAddress(addrs map[string]struct{}, raw string) bool {
	if len(addrs) == 0 || raw == "" {
		return false
	}
	if _, ok := addrs[raw]; ok {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(raw))
	if lower != raw {
		_, ok := addrs[lower]
		return ok
	}
	return false
}

func subKeyMatchesDirty(key subKey, dirty *indexdb.BlockDirtySet) bool {
	return (*wsHub)(nil).subKeyMatchesDirtyLocked(key, dirty)
}

func (h *wsHub) subKeyMatchesDirtyLocked(key subKey, dirty *indexdb.BlockDirtySet) bool {
	if dirty == nil || dirty.FullRefresh {
		return true
	}
	switch key.topic {
	case "recent_txs":
		return true
	case "orderbook":
		p := parseSimpleParams([]byte(key.params))
		_, hit := dirty.SpotPairs[strings.TrimSpace(p["pair"])]
		return hit
	case "futures":
		p := parseSimpleParams([]byte(key.params))
		_, hit := dirty.FuturePairs[strings.TrimSpace(p["pair"])]
		return hit
	case "withdraw_queue", "withdraw_monitor_v2":
		return dirty.HasWithdrawChange
	case "witness_flow", "witness_list", "witness_my":
		return dirty.HasWitnessChange
	case "dkg_sessions":
		return dirty.HasDKGChange
	case "account", "my_orders", "my_future_orders", "my_positions", "my_closed_positions", "referral", "user_activity":
		p := parseSimpleParams([]byte(key.params))
		owner := strings.TrimSpace(firstNonEmpty(p["address"], p["owner"]))
		if dirtyHasAddress(dirty.Addresses, owner) {
			return true
		}
		if h != nil && p["include_sessions"] == "1" && owner != "" {
			for sessAddr := range h.ownerSessions[strings.ToLower(owner)] {
				if dirtyHasAddress(dirty.Addresses, sessAddr) {
					return true
				}
			}
		}
		return false
	default:
		return false
	}
}

func (h *wsHub) broadcastSelected(onlyTopic string, dirty *indexdb.BlockDirtySet) {
	hubCtx := h.ctx
	if hubCtx == nil {
		hubCtx = context.Background()
	}
	if hubCtx.Err() != nil {
		return
	}
	h.mu.RLock()
	if len(h.clients) == 0 {
		h.mu.RUnlock()
		return
	}
	h.subMu.Lock()
	recipients := make(map[subKey][]*wsClient)
	for key := range h.subRefs {
		if onlyTopic != "" {
			if key.topic != onlyTopic {
				continue
			}
		} else if key.topic == wsRecentBlocksTopic || key.topic == wsSummaryTopic {
			continue
		}
		if !h.subKeyMatchesDirtyLocked(key, dirty) {
			continue
		}
		recipients[key] = nil
	}
	h.subMu.Unlock()
	if len(recipients) == 0 {
		h.mu.RUnlock()
		return
	}
	for c := range h.clients {
		c.mu.Lock()
		if onlyTopic != "" {
			if raw, ok := c.subs[onlyTopic]; ok {
				key := subKey{onlyTopic, string(raw)}
				if _, match := recipients[key]; match {
					recipients[key] = append(recipients[key], c)
				}
			}
		} else {
			for topic, params := range c.subs {
				key := subKey{topic, string(params)}
				if _, match := recipients[key]; match {
					recipients[key] = append(recipients[key], c)
				}
			}
		}
		c.mu.Unlock()
	}
	h.mu.RUnlock()

	if dirty != nil && h.topicCache != nil {
		for key := range recipients {
			h.topicCache.Delete(key.cacheKey())
		}
	}

	if onlyTopic == wsRecentBlocksTopic {
		deliver := func(key subKey, clients []*wsClient) {
			if hubCtx.Err() != nil || len(clients) == 0 {
				return
			}
			payload := h.fetchTopicData(key.topic, []byte(key.params))
			if weight, fits := wsPayloadWeight(payload); fits {
				if h.topicCache != nil && !payload.skipCache {
					h.topicCache.Set(key.cacheKey(), payload, weight, h.topicCacheTTL(key.topic))
				}
				h.pushGroup(key, clients, payload)
			}
		}
		if len(recipients) == 1 {
			for key, clients := range recipients {
				deliver(key, clients)
			}
			return
		}
		limit := min(len(recipients), 4)
		if h.workers > 0 && h.workers < limit {
			limit = h.workers
		}
		if limit < 1 {
			limit = 1
		}
		sem := make(chan struct{}, limit)
		var wg sync.WaitGroup
		for key, clients := range recipients {
			if len(clients) == 0 {
				continue
			}
			select {
			case sem <- struct{}{}:
			case <-hubCtx.Done():
				wg.Wait()
				return
			}
			wg.Add(1)
			go func(k subKey, cs []*wsClient) {
				defer func() {
					<-sem
					wg.Done()
				}()
				deliver(k, cs)
			}(key, clients)
		}
		wg.Wait()
		return
	}

	                                                                                          
	                                                                                     
	workerCount := h.workers
	if workerCount <= 0 {
		workerCount = defaultWSWorkers
	}
	if workerCount > 1 {
		workerCount--
	}
	if workerCount > len(recipients) {
		workerCount = len(recipients)
	}
	type broadcastJob struct {
		key     subKey
		clients []*wsClient
	}
	jobs := make(chan broadcastJob)
	var wg sync.WaitGroup
	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				var (
					job broadcastJob
					ok  bool
				)
				select {
				case <-hubCtx.Done():
					return
				case job, ok = <-jobs:
					if !ok {
						return
					}
				}
				payload := h.fetchTopicData(job.key.topic, []byte(job.key.params))
				if weight, fits := wsPayloadWeight(payload); fits {
					if h.topicCache != nil {
						h.topicCache.Set(job.key.cacheKey(), payload, weight, h.topicCacheTTL(job.key.topic))
					}
					h.pushGroup(job.key, job.clients, payload)
				}
			}
		}()
	}
	for k, clients := range recipients {
		if len(clients) == 0 {
			continue
		}
		select {
		case jobs <- broadcastJob{key: k, clients: clients}:
		case <-hubCtx.Done():
			close(jobs)
			wg.Wait()
			return
		}
	}
	close(jobs)
	wg.Wait()
}

func (h *wsHub) pushGroup(key subKey, clients []*wsClient, payload topicPayload) {
	hashInput := payload.stable
	if hashInput == nil {
		hashInput = payload.data
	}
	hash := xxhash.Sum64(hashInput)
	height := h.latestHeight.Load()
	var sharedMsg []byte
	for _, c := range clients {
		c.mu.Lock()
		previous, sent := c.lastHash[key.topic]
		params, subscribed := c.subs[key.topic]
		if !subscribed || string(params) != key.params || (sent && previous == hash) {
			c.mu.Unlock()
			continue
		}
		reqID := c.reqIDs[key.topic]
		var msg []byte
		if reqID == "" {
			if sharedMsg == nil {
				var err error
				sharedMsg, err = json.Marshal(wsPush{Topic: key.topic, Height: height, Data: payload.data})
				if err != nil || len(sharedMsg) > wsMaxOutboundMessageBytes {
					c.mu.Unlock()
					return
				}
			}
			msg = sharedMsg
		} else {
			injected := withWSRequestID(payload.data, reqID)
			if len(injected) == 0 {
				injected = payload.data
			}
			var err error
			msg, err = json.Marshal(wsPush{Topic: key.topic, Height: height, Data: injected})
			if err != nil || len(msg) > wsMaxOutboundMessageBytes {
				c.mu.Unlock()
				continue
			}
		}
		release, ok := h.reserveOutbound(len(msg))
		if ok && c.enqueueOutbound(wsOutboundMessage{data: msg, release: release}) {
			if c.lastHash == nil {
				c.lastHash = make(map[string]uint64)
			}
			c.lastHash[key.topic] = hash
			h.pushedMsgs.Add(1)
		} else {
			h.droppedMsgs.Add(1)
		}
		c.mu.Unlock()
	}
}

func (h *wsHub) reserveOutbound(size int) (func(), bool) {
	if size <= 0 || size > wsMaxOutboundMessageBytes {
		return nil, false
	}
	if h.outboundSlots == nil {
		return func() {}, true
	}
	units := (size + wsOutboundBudgetUnitBytes - 1) / wsOutboundBudgetUnitBytes
	acquired := 0
	for acquired < units {
		select {
		case h.outboundSlots <- struct{}{}:
			acquired++
		default:
			for acquired > 0 {
				<-h.outboundSlots
				acquired--
			}
			return nil, false
		}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			for i := 0; i < units; i++ {
				<-h.outboundSlots
			}
		})
	}, true
}

func (c *wsClient) enqueueOutbound(message wsOutboundMessage) bool {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if c.sendClosed {
		if message.release != nil {
			message.release()
		}
		return false
	}
	select {
	case c.send <- message:
		return true
	default:
		if message.release != nil {
			message.release()
		}
		return false
	}
}

func (c *wsClient) closeOutbound() {
	c.sendMu.Lock()
	c.sendClosed = true
	for {
		select {
		case message := <-c.send:
			if message.release != nil {
				message.release()
			}
		default:
			c.sendMu.Unlock()
			return
		}
	}
}

                                                                           
func (h *wsHub) fetchTopicData(topic string, params []byte) topicPayload {
	baseCtx := h.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	timeout := h.srv.timeout
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	ctx, cancel := context.WithTimeout(baseCtx, timeout)
	defer cancel()

	plain := func(raw json.RawMessage) topicPayload { return topicPayload{data: raw} }

	switch topic {
	case "summary":
		return h.fetchSummaryData(ctx, params)
	case "orderbook":
		return plain(h.fetchOrderBookData(ctx, params))
	case "futures":
		return plain(h.fetchFuturesData(ctx, params))
	case "withdraw_queue":
		return plain(h.fetchWithdrawQueueData(ctx, params))
	case "withdraw_monitor_v2":
		return plain(h.fetchWithdrawMonitorInvalidationData(params))
	case "witness_flow":
		return plain(h.invokeHandlerJSON(ctx, h.srv.handleWitnessRequests, "GET", h.buildQueryURL("/api/witness/requests", params, "node"), nil))
	case "witness_list":
		return plain(h.invokeHandlerJSON(ctx, h.srv.handleWitnessList, "GET", h.buildQueryURL("/api/witness/list", params, "node"), nil))
	case "witness_my":
		return plain(h.fetchWitnessMyData(ctx, params))
	case "recent_txs":
		return plain(h.invokeHandlerJSON(ctx, h.srv.handleRecentTxs, "POST", "/api/recenttxs", bytes.NewReader(params)))
	case wsRecentBlocksTopic:
		return h.fetchRecentBlocksData(ctx, params)
	case "dkg_sessions":
		return plain(h.invokeHandlerJSON(ctx, h.srv.handleFrostDKGSessions, "GET", h.buildQueryURL("/api/frost/dkg/list", params, "node"), nil))
	case "my_orders":
		raw := h.invokeHandlerJSONIncludingErrors(ctx, h.srv.handleMyOrders, "GET", h.buildQueryURL("/api/myorders", params, "node", "address", "pair", "status", "include_sessions"), nil)
		h.updateOwnerSessionsFromPayload(params, raw)
		return plain(raw)
	case "my_future_orders":
		raw := h.invokeHandlerJSONIncludingErrors(ctx, h.srv.handleFutureMyOrders, "GET", h.buildQueryURL("/api/future/myorders", params, "node", "address", "pair", "status", "include_sessions"), nil)
		h.updateOwnerSessionsFromPayload(params, raw)
		return plain(raw)
	case "account":
		p := parseSimpleParams(params)
		if p["address"] == "" || (!isAutoNodeToken(p["node"]) && !h.srv.isNodeAllowed(p["node"])) {
			return topicPayload{}
		}
		return plain(h.invokeHandlerJSON(ctx, h.srv.handleAddress, "POST", "/api/address", bytes.NewReader(params)))
	case "my_positions":
		return plain(h.fetchOpenPositionsData(ctx, params))
	case "my_closed_positions":
		p := parseSimpleParams(params)
		owner := firstNonEmpty(p["owner"], p["address"])
		if owner == "" {
			raw, _ := json.Marshal(APIError{Error: "owner is required", Code: "INVALID_PARAMS"})
			return plain(h.withClosedPositionsHistory(raw, p["request_id"]))
		}
		v := url.Values{}
		v.Set("owner", owner)
		v.Set("status", firstNonEmpty(p["status"], "closed"))
		v.Set("cursor", p["cursor"])
		v.Set("limit", strconv.Itoa(boundedReadModelInt(p["limit"], 10, 1, wsClosedPositionsPageLimit)))
		raw := h.invokeHandlerJSONIncludingErrors(ctx, h.srv.handleFuturePositionsReadModel, "GET", "/api/future/positions?"+v.Encode(), nil)
		return plain(h.withClosedPositionsHistory(raw, p["request_id"]))
	case "referral":
		return plain(h.fetchReferralData(ctx, params))
	case "user_activity":
		return plain(h.invokeHandlerJSON(ctx, h.srv.handleUserActivity, "GET", h.buildQueryURL("/api/user/activity", params, "node", "address", "kind", "offset", "limit", "cursor", "catalog"), nil))
	}
	return topicPayload{}
}

func (h *wsHub) fetchRecentBlocksData(ctx context.Context, params []byte) topicPayload {
	var req recentBlocksRequest
	if len(bytes.TrimSpace(params)) > 0 {
		if err := json.Unmarshal(params, &req); err != nil {
			raw, _ := json.Marshal(recentBlocksResponse{Error: "invalid request body"})
			return topicPayload{data: raw, skipCache: true}
		}
	}
	resp := h.srv.buildRecentBlocksResponse(ctx, req)
	raw, err := json.Marshal(resp)
	if err != nil {
		return topicPayload{}
	}
	return topicPayload{data: raw, skipCache: resp.Error != ""}
}

func (h *wsHub) withClosedPositionsHistory(raw json.RawMessage, requestID string) json.RawMessage {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil || payload == nil {
		return nil
	}
	if requestID != "" {
		payload["request_id"], _ = json.Marshal(requestID)
	}
	if h.srv.syncer != nil {
		payload["history_sync"], _ = json.Marshal(h.srv.syncer.GetHistoryStatus())
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	return encoded
}

func withWSRequestID(raw json.RawMessage, requestID string) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil || payload == nil {
		return nil
	}
	if requestID != "" {
		encodedID, err := json.Marshal(requestID)
		if err != nil {
			return nil
		}
		payload["request_id"] = encodedID
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	return encoded
}

func (h *wsHub) fetchOpenPositionsData(ctx context.Context, params []byte) json.RawMessage {
	p := parseSimpleParams(params)
	fail := func(code, message string) json.RawMessage {
		raw, _ := json.Marshal(APIError{Code: code, Error: message})
		return withWSRequestID(raw, p["request_id"])
	}
	if p["address"] == "" {
		return fail("INVALID_PARAMS", "owner is required")
	}
	node := h.srv.pickNode(p["node"])
	if node == "" {
		return fail("NODE_UNAVAILABLE", "positions node is unavailable or not allowed")
	}
	v := url.Values{}
	v.Set("owner", p["address"])
	v.Set("status", firstNonEmpty(p["status"], "OPEN"))
	v.Set("offset", firstNonEmpty(p["offset"], "0"))
	v.Set("limit", firstNonEmpty(p["limit"], "500"))
	if p["include_sessions"] == "1" {
		v.Set("include_sessions", "1")
	}
	endpoint := &url.URL{Scheme: "https", Host: node, Path: "/future/positions", RawQuery: boundedExplorerProxyQuery(v).Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return fail("INVALID_PARAMS", "invalid positions request")
	}
	resp, err := h.srv.nodeDo(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fail("NODE_TIMEOUT", "positions node request timed out")
		}
		return fail("NODE_UNAVAILABLE", "positions node request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message := readNodeErrorMessage(resp)
		if message == "" {
			message = http.StatusText(resp.StatusCode)
		}
		return fail("NODE_REQUEST_FAILED", fmt.Sprintf("positions node returned HTTP %d: %s", resp.StatusCode, message))
	}
	body, err := readResponseBody(resp)
	if err != nil {
		return fail("INVALID_NODE_RESPONSE", "could not read positions node response")
	}
	var response map[string]json.RawMessage
	if err := json.Unmarshal(body, &response); err != nil || response == nil {
		return fail("INVALID_NODE_RESPONSE", "positions node returned an invalid JSON object")
	}
	var upstreamError string
	if json.Unmarshal(response["error"], &upstreamError) == nil && upstreamError != "" {
		return fail("NODE_REQUEST_FAILED", upstreamError)
	}
	var positions []json.RawMessage
	if raw := response["positions"]; len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &positions) != nil {
		return fail("INVALID_NODE_RESPONSE", "positions node response is missing a positions array")
	}
	h.updateOwnerSessionsFromPayload(params, body)
	return withWSRequestID(body, p["request_id"])
}

func (h *wsHub) invokeHandlerJSON(ctx context.Context, handler http.HandlerFunc, method, path string, body io.Reader) json.RawMessage {
	req := httptest.NewRequest(method, path, body).WithContext(ctx)
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code >= 400 {
		return nil
	}
	return json.RawMessage(rec.Body.Bytes())
}

func (h *wsHub) invokeHandlerJSONIncludingErrors(ctx context.Context, handler http.HandlerFunc, method, path string, body io.Reader) json.RawMessage {
	req := httptest.NewRequest(method, path, body).WithContext(ctx)
	rec := httptest.NewRecorder()
	handler(rec, req)
	raw := bytes.TrimSpace(rec.Body.Bytes())
	if len(raw) == 0 || !json.Valid(raw) {
		return nil
	}
	return json.RawMessage(raw)
}

func parseSimpleParams(params []byte) map[string]string {
	m := make(map[string]interface{})
	json.Unmarshal(params, &m)
	out := make(map[string]string, len(m))
	for k, v := range m {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

func (h *wsHub) buildQueryURL(path string, params []byte, keys ...string) string {
	p := parseSimpleParams(params)
	q := url.Values{}
	for _, k := range keys {
		v, ok := p[k]
		if !ok || v == "" {
			continue
		}
		if k == "node" && !isAutoNodeToken(v) && !h.srv.isNodeAllowed(v) {
			log.Printf("ws buildQueryURL: node %q not in whitelist, dropping", v)
			continue
		}
		q.Set(k, v)
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

                  

type summarySubParams struct {
	Nodes        []string `json:"nodes"`
	IncludeBlock bool     `json:"include_block"`
	IncludeFrost bool     `json:"include_frost"`
}

func (h *wsHub) resolveSummaryNodes(raw []string) []string {
	if h == nil || h.srv == nil {
		return nil
	}
	nodes := h.srv.selectSummaryNodes(raw)
	if len(nodes) == 0 {
		nodes = h.srv.selectSummaryNodes(h.srv.publicNodes())
	}
	return nodes
}

func (h *wsHub) hasActiveSummaryNode(node string) bool {
	if h == nil || h.srv == nil || node == "" {
		return false
	}
	h.subMu.Lock()
	defer h.subMu.Unlock()
	for key, refs := range h.subRefs {
		if refs <= 0 || key.topic != wsSummaryTopic {
			continue
		}
		var p summarySubParams
		_ = json.Unmarshal([]byte(key.params), &p)
		for _, n := range h.resolveSummaryNodes(p.Nodes) {
			if n == node {
				return true
			}
		}
	}
	return false
}

func (h *wsHub) refreshAndBroadcastSummary() {
	if h == nil || h.srv == nil || h.srv.summaryCache == nil {
		return
	}
	hubCtx := h.ctx
	if hubCtx == nil {
		hubCtx = context.Background()
	}
	if hubCtx.Err() != nil {
		return
	}

	                                                                                  
	recipients := make(map[subKey][]*wsClient)
	h.mu.RLock()
	if len(h.clients) > 0 {
		h.subMu.Lock()
		for key := range h.subRefs {
			if key.topic == wsSummaryTopic {
				recipients[key] = nil
			}
		}
		h.subMu.Unlock()
		if len(recipients) > 0 {
			for c := range h.clients {
				c.mu.Lock()
				if raw, ok := c.subs[wsSummaryTopic]; ok {
					key := subKey{wsSummaryTopic, string(raw)}
					if _, match := recipients[key]; match {
						recipients[key] = append(recipients[key], c)
					}
				}
				c.mu.Unlock()
			}
		}
	}
	h.mu.RUnlock()

	                                                                                                             
	seen := make(map[string]struct{}, wsSummaryWarmMaxNodes+len(recipients))
	targets := make([]string, 0, wsSummaryWarmMaxNodes)
	addTarget := func(node string) {
		if _, dup := seen[node]; !dup {
			seen[node] = struct{}{}
			targets = append(targets, node)
		}
	}
	pubNodes := h.srv.publicNodes()
	for i := 0; i < min(wsSummaryWarmMaxNodes, len(pubNodes)); i++ {
		if n := h.srv.pickNode(pubNodes[i]); n != "" {
			addTarget(n)
		}
	}
	type subSpec struct {
		key     subKey
		clients []*wsClient
		nodes   []string
		incBlk  bool
	}
	specs := make([]subSpec, 0, len(recipients))
	for key, clients := range recipients {
		if len(clients) == 0 {
			continue
		}
		var p summarySubParams
		_ = json.Unmarshal([]byte(key.params), &p)
		nodes := h.resolveSummaryNodes(p.Nodes)
		for _, n := range nodes {
			addTarget(n)
		}
		specs = append(specs, subSpec{key: key, clients: clients, nodes: nodes, incBlk: p.IncludeBlock})
	}

	h.srv.refreshNodeSummaries(hubCtx, targets, h.srv.summaryCache.currentGeneration())
	for _, spec := range specs {
		if hubCtx.Err() != nil {
			return
		}
		results, errs := h.srv.getSummary(hubCtx, spec.nodes, spec.incBlk, false)
		h.pushGroup(spec.key, spec.clients, buildSummaryPayload(spec.nodes, results, errs, 0, true))
	}
}

func (h *wsHub) fetchSummaryData(ctx context.Context, params []byte) topicPayload {
	var p summarySubParams
	_ = json.Unmarshal(params, &p)
	nodes := h.resolveSummaryNodes(p.Nodes)
	start := time.Now()
	results, errs := h.srv.getSummary(ctx, nodes, p.IncludeBlock, true)
	return buildSummaryPayload(nodes, results, errs, time.Since(start).Milliseconds(), h.srv != nil && h.srv.summaryCache != nil)
}

                    

type orderbookSubParams struct {
	Node string `json:"node"`
	Pair string `json:"pair"`
}

type orderbookPushData struct {
	Node      string `json:"node,omitempty"`
	Pair      string `json:"pair,omitempty"`
	Orderbook any    `json:"orderbook"`
	Trades    any    `json:"trades"`
}

func (h *wsHub) fetchOrderBookData(ctx context.Context, params []byte) json.RawMessage {
	var p orderbookSubParams
	json.Unmarshal(params, &p)
	if p.Pair == "" || (p.Node == "" && h.srv.indexDB == nil) {
		return nil
	}
	ob, err1 := h.srv.getOrderBook(ctx, p.Node, p.Pair, defaultOrderBookDepth)
	trades, err2 := h.srv.fetchTradesFromNode(ctx, p.Node, p.Pair, wsMarketTradesLimit)
	if err1 != nil && err2 != nil {
		return nil
	}
	data, _ := json.Marshal(orderbookPushData{Node: p.Node, Pair: p.Pair, Orderbook: ob, Trades: trades})
	return data
}

                  

type futuresSubParams struct {
	Node string `json:"node"`
	Pair string `json:"pair"`
}

func (h *wsHub) fetchFuturesData(ctx context.Context, params []byte) json.RawMessage {
	var p futuresSubParams
	json.Unmarshal(params, &p)
	if p.Node == "" || p.Pair == "" {
		return nil
	}
	type result struct {
		key  string
		data json.RawMessage
	}
	ch := make(chan result, 3)
	go func() {
		raw := h.proxyGetRaw(ctx, p.Node, fmt.Sprintf("/future/market?pair=%s", url.QueryEscape(p.Pair)))
		ch <- result{"market", raw}
	}()
	go func() {
		if raw, ok := h.srv.getFutureOrderBookLocal(p.Pair, defaultOrderBookDepth); ok {
			ch <- result{"orderbook", raw}
			return
		}
		raw := h.proxyGetRaw(ctx, p.Node, fmt.Sprintf("/future/orderbook?pair=%s", url.QueryEscape(p.Pair)))
		ch <- result{"orderbook", aggregateRawFutureOrderBook(raw, p.Pair, defaultOrderBookDepth)}
	}()
	go func() {
		raw := h.proxyGetRaw(ctx, p.Node, fmt.Sprintf("/future/trades?pair=%s&limit=%d", url.QueryEscape(p.Pair), wsMarketTradesLimit))
		ch <- result{"trades", raw}
	}()

	out := make(map[string]json.RawMessage, 5)
	out["node"], _ = json.Marshal(p.Node)
	out["pair"], _ = json.Marshal(p.Pair)
	for i := 0; i < 3; i++ {
		r := <-ch
		if r.data == nil || !json.Valid(r.data) {
			out[r.key] = futuresUpstreamError(r.key)
			continue
		}
		out[r.key] = r.data
	}
	data, _ := json.Marshal(out)
	return data
}

func futuresUpstreamError(source string) json.RawMessage {
	data, _ := json.Marshal(map[string]string{
		"error": fmt.Sprintf("%s upstream request failed", source),
	})
	return data
}

                         

func (h *wsHub) fetchWithdrawQueueData(ctx context.Context, params []byte) json.RawMessage {
	p := parseSimpleParams(params)
	resp, err := h.srv.fetchMergedFrostWithdrawMonitorStates(
		ctx,
		p["node"],
		p["chain"],
		p["asset"],
		parseExplorerWithdrawMonitorLimit(p["limit"]),
		parseExplorerWithdrawMonitorCompletedLimit(p["completed_limit"]),
	)
	if err != nil {
		return nil
	}
	queue, _ := json.Marshal(buildFrostWithdrawQueueItems(resp.States))
	jobs, _ := json.Marshal(buildFrostWithdrawJobItems(resp.States))
	out := map[string]json.RawMessage{}
	if queue != nil {
		out["queue"] = queue
	}
	if jobs != nil {
		out["jobs"] = jobs
	}
	if len(out) == 0 {
		return nil
	}
	data, _ := json.Marshal(out)
	return data
}

func (h *wsHub) fetchWithdrawMonitorInvalidationData(params []byte) json.RawMessage {
	p := parseSimpleParams(params)
	node := h.srv.pickNode(p["node"])
	if node == "" {
		return nil
	}
	data, _ := json.Marshal(map[string]any{
		"invalidated": true,
		"revision":    h.srv.frostWithdrawMonitorRevision(),
	})
	return data
}

                     

func (h *wsHub) fetchWitnessMyData(ctx context.Context, params []byte) json.RawMessage {
	p := parseSimpleParams(params)
	node := h.srv.pickNode(p["node"])
	myReqs := json.RawMessage(`[]`)
	if p["summary_only"] != "1" {
		myReqs = h.invokeHandlerJSON(ctx, h.srv.handleWitnessMyRequests, "GET", fmt.Sprintf("/api/witness/my_requests?node=%s&witness=%s", url.QueryEscape(p["node"]), url.QueryEscape(p["address"])), nil)
	}
	list := h.invokeHandlerJSON(ctx, h.srv.handleWitnessList, "GET", h.buildQueryURL("/api/witness/list", params, "node"), nil)
	cfg := h.proxyGetRaw(ctx, node, "/witness/config")
	out := map[string]json.RawMessage{}
	if myReqs != nil {
		out["my_requests"] = myReqs
	}
	if list != nil {
		out["witnesses"] = list
	}
	if cfg != nil {
		out["witness_config"] = cfg
	}
	if hresp, err := h.srv.fetchHeight(ctx, node); err == nil && hresp != nil {
		if hb, err := json.Marshal(hresp.LastAcceptedHeight); err == nil {
			out["current_height"] = hb
		}
	}
	if len(out) == 0 {
		return nil
	}
	out["node"], _ = json.Marshal(p["node"])
	out["address"], _ = json.Marshal(p["address"])
	data, _ := json.Marshal(out)
	return data
}

                   

func (h *wsHub) fetchReferralData(ctx context.Context, params []byte) json.RawMessage {
	p := parseSimpleParams(params)
	p["node"] = h.srv.pickNode(p["node"])
	if p["node"] == "" || p["address"] == "" {
		return nil
	}
	query := url.Values{}
	query.Set("address", p["address"])
	info := h.proxyGetRaw(ctx, p["node"], "/referral/info?"+query.Encode())
	addrBody, _ := json.Marshal(map[string]string{"node": p["node"], "address": p["address"]})
	addr := h.invokeHandlerJSON(ctx, h.srv.handleAddress, "POST", "/api/address", bytes.NewReader(addrBody))
	if info == nil && addr == nil {
		return json.RawMessage(`{"error":"account data unavailable"}`)
	}
	out := map[string]json.RawMessage{}
	if info != nil {
		out["info"] = info
	} else {
		out["info_error"] = json.RawMessage("true")
	}
	if addr != nil {
		out["address"] = addr
	} else {
		out["address_error"] = json.RawMessage("true")
	}
	data, _ := json.Marshal(out)
	return data
}

func (h *wsHub) proxyGetRaw(ctx context.Context, node, path string) json.RawMessage {
	rawNode := node
	node = h.srv.pickNode(node)
	if node == "" {
		log.Printf("ws proxyGetRaw: node %q not in whitelist, blocked", rawNode)
		return nil
	}
	reqURL := fmt.Sprintf("https://%s%s", node, path)
	req, err := http.NewRequestWithContext(ctx, "GET", reqURL, nil)
	if err != nil {
		return nil
	}
	resp, err := h.srv.nodeDo(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	body, err := readResponseBody(resp)
	if err != nil {
		return nil
	}
	return json.RawMessage(body)
}
