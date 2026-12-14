package consensus

import (
	"bytes"
	"context"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"dex/interfaces"
	"dex/logs"
	"dex/pb"
	"dex/sender"
	"dex/types"
	"encoding/binary"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

                                               
                  
                                               

type QueryManager struct {
	nodeID               types.NodeID
	node                 *Node
	transport            interfaces.Transport
	store                interfaces.BlockStore
	engine               interfaces.ConsensusEngine
	config               *ConsensusConfig
	consensusParams      *ConsensusParamsProvider
	events               interfaces.EventBus
	Logger               logs.Logger
	activePolls          sync.Map
	nextReqID            uint32
	mu                   sync.Mutex
	issueMu              sync.Mutex
	missingBlockRequests map[string]time.Time                                                                   
	issueWake            chan struct{}
	startOnce            sync.Once
	syncManager          *SyncManager                                                    
	                      
	seqID        uint32                                        
	lastSeed     []byte                                                         
	seqHeight    uint64
	seqHeightSet bool
	                                                             
	controlBackoffUntil time.Time
	pushedBlockHeight   uint64
	pushedHeightSet     bool
	pushedBlocks        map[string]struct{}
	                                                                                                  
	livenessReporter interfaces.LivenessReportSink
	livenessTracker  interfaces.LivenessTracker

	                                                                                             
	                                                                                         
	                                                                                            
	                                                                          
	                                                                                                 
	                                                                                    
	pollStatsMu        sync.Mutex
	pollStats          map[types.NodeID]*peerPollRing
	pollStatsHeight    uint64
	pollStatsHeightSet bool

	                                                                   
	                                                                          
	                                                                      
	probeSessions      sync.Map                                       
	probeMu            sync.Mutex
	lastProbeHeight    uint64
	lastProbeHeightSet bool

	                                                                             
	                                                                               
	                                                                     
	livenessMu       sync.RWMutex
	livenessSessions map[uint32]*livenessPollSession
}

const (
	maxMissingBlockRequests   = 256
	missingBlockRetryInterval = 5 * time.Second
	                                                                           
	                                                                        
	maxPerHeightPollPipeline = 4
	                                                                           
	                                                                          
	                                                                       
	maxPerHeightPollOutstanding = 8
	                                                                                                     
	pollStatsMinSamples = 5
	                                                                                                 
	pollStatsOfflineRatio = 0.5
	                                                                              
	                                                                               
	pollStatsWindow = 40
	                                                                         
	                                                                       
	                                                                            
	                                                  
	probationProbeMinReporters = 3
	probationProbeGroupHeights = 10
	                                                                            
	                                                                               
	maxLivenessPollSessions = 64
	maxLivenessGraceWindow  = 1500 * time.Millisecond

	                                           
	maxRelayedTargetsPerPoll  = 2
	maxRelayAttemptsPerTarget = 2
	maxQueryRelayDelay        = 600 * time.Millisecond
)

                                                                                             
                                                            
type peerPollRing struct {
	ring          [pollStatsWindow]bool                                
	head          int
	count         int
	miss          int
	offlineActive bool
	lastSource    interfaces.LivenessObservationSource
	hasSource     bool
}

                                                                              
                                                                                
                                                                                
                                                                                 
                                                                                
func (r *peerPollRing) observe(source interfaces.LivenessObservationSource, missed bool) bool {
	if r.hasSource && source.Compare(r.lastSource) <= 0 {
		return false
	}
	r.lastSource, r.hasSource = source, true
	if !missed {
		if r.offlineActive {
			r.ring = [pollStatsWindow]bool{}
			r.head, r.count, r.miss, r.offlineActive = 0, 0, 0, false
		}
		r.push(false)
		return true
	}
	r.push(true)
	if !r.offlineActive && r.count >= pollStatsMinSamples && float64(r.miss)/float64(r.count) > pollStatsOfflineRatio {
		r.offlineActive = true
	}
	return true
}

func (qm *QueryManager) advancePollStatsHeightLocked(height uint64) {
	if !qm.pollStatsHeightSet || height > qm.pollStatsHeight {
		qm.pollStatsHeight, qm.pollStatsHeightSet = height, true
	}
}

func (r *peerPollRing) push(missed bool) {
	if r.count == pollStatsWindow {
		if r.ring[r.head] {
			r.miss--
		}
	} else {
		r.count++
	}
	r.ring[r.head] = missed
	if missed {
		r.miss++
	}
	r.head = (r.head + 1) % pollStatsWindow
}

type Poll struct {
	requestID      uint32
	blockID        string
	queryKey       string
	startTime      time.Time
	height         uint64
	vrfSeed        []byte                                                                           
	seqID          uint32                                                                     
	queryNonce     []byte                                                                  
	sampledPeers   []types.NodeID                         
	sampledSet     map[types.NodeID]struct{}
	sampleWeights  map[types.NodeID]int                                            
	respondedPeers sync.Map                                                                                       
	                                                                   
	                                                                        
	                                                  
	realRespondedPeers    sync.Map
	localSendFailedPeers  sync.Map
	remoteSendFailedPeers sync.Map

	relayMu      sync.Mutex
	relayStarted map[types.NodeID]struct{}
	relayTimer   *time.Timer
	closed       atomic.Bool
}

func (p *Poll) stopRelay() {
	if p == nil {
		return
	}
	p.closed.Store(true)
	p.relayMu.Lock()
	if p.relayTimer != nil {
		p.relayTimer.Stop()
		p.relayTimer = nil
	}
	p.relayMu.Unlock()
}

type livenessPollSession struct {
	requestID  uint32
	height     uint64
	seqID      uint32
	vrfSeed    []byte
	queryNonce []byte
	sampled    []types.NodeID
	sampledSet map[types.NodeID]struct{}
	deadline   time.Time

	mu            sync.Mutex
	ready         bool
	closed        bool
	realResponded map[types.NodeID]struct{}
	localFailed   map[types.NodeID]struct{}
	remoteFailed  map[types.NodeID]struct{}
	timer         *time.Timer
}

type pollLivenessSnapshot struct {
	sampled       []types.NodeID
	realResponded map[types.NodeID]struct{}
	localFailed   map[types.NodeID]struct{}
	source        interfaces.LivenessObservationSource
}

func (s *livenessPollSession) pendingLocked() int {
	pending := 0
	for _, peer := range s.sampled {
		if _, ok := s.realResponded[peer]; ok {
			continue
		}
		if _, ok := s.localFailed[peer]; ok {
			continue
		}
		if _, ok := s.remoteFailed[peer]; ok {
			continue
		}
		pending++
	}
	return pending
}

func (s *livenessPollSession) snapshotLocked() pollLivenessSnapshot {
	realResp := make(map[types.NodeID]struct{}, len(s.realResponded))
	for peer := range s.realResponded {
		realResp[peer] = struct{}{}
	}
	localFail := make(map[types.NodeID]struct{}, len(s.localFailed))
	for peer := range s.localFailed {
		if _, ok := realResp[peer]; !ok {
			localFail[peer] = struct{}{}
		}
	}
	return pollLivenessSnapshot{
		sampled:       s.sampled,
		realResponded: realResp,
		localFailed:   localFail,
		source:        interfaces.LivenessObservationSource{Height: s.height, SeqID: s.seqID},
	}
}

type probationProbeSession struct {
	mu         sync.Mutex                                                         
	closed     bool
	deadline   time.Time
	requestID  uint32
	height     uint64
	vrfSeed    []byte
	seqID      uint32
	queryNonce []byte
	targets    map[types.NodeID]struct{}
	responded  sync.Map
	failed     sync.Map
	delivered  sync.Map
}

                                                                            
                                                                      
type probationProbeTransport interface {
	SendProbationProbe(types.NodeID, types.Message, func(error)) error
}

type queryFinalizationState interface {
	IsFinalizing(height uint64) bool
}

type queryBroadcastTransport interface {
	BroadcastQuery(types.Message, []types.NodeID, func(types.NodeID, error))
}

type queryPipelineState interface {
	GetQueryPipelineCounts(height uint64) (networkActive int, totalOutstanding int)
}

type queryParamsRegistrar interface {
	RegisterQueryWithParams(
		nodeID types.NodeID,
		requestID uint32,
		blockID string,
		height uint64,
		seqID uint32,
		vrfSeed []byte,
		sampleWeights map[types.NodeID]int,
		params ConsensusPollParams,
	) string
}

type querySelfRegistrar interface {
	RegisterQueryWithSelf(
		nodeID types.NodeID,
		requestID uint32,
		blockID string,
		height uint64,
		seqID uint32,
		vrfSeed []byte,
		sampleWeights map[types.NodeID]int,
		params ConsensusPollParams,
		selfWeight int,
		sampleSeed []byte,
	) string
}

                                                                                          
func computeVRFSeed(parentID string, height uint64, window int, nodeID types.NodeID) []byte {
	h := sha256.New()
	h.Write([]byte(parentID))
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, height)
	h.Write(buf)
	binary.BigEndian.PutUint32(buf[:4], uint32(window))
	h.Write(buf[:4])
	h.Write([]byte(nodeID))
	return h.Sum(nil)
}

func computePollSampleSeed(vrfSeed []byte, seqID uint32, queryNonce []byte) []byte {
	h := sha256.New()
	h.Write(vrfSeed)
	var seq [4]byte
	binary.BigEndian.PutUint32(seq[:], seqID)
	h.Write(seq[:])
	h.Write(queryNonce)
	return h.Sum(nil)
}

func (qm *QueryManager) issueQuery() {
	qm.issueMu.Lock()
	defer qm.issueMu.Unlock()
	_ = qm.issueQuerySerial()
}

                                                                          
                                                                           
                                      
func (qm *QueryManager) issueQuerySerial() bool {
	_, currentHeight := qm.store.GetLastAccepted()
	nextHeight := currentHeight + 1
	pollParams := pollParamsFromConfig(*qm.config)
	var voterSnapshot *interfaces.ConsensusVoterSnapshot
	if qm.consensusParams != nil {
		var ok bool
		pollParams, voterSnapshot, ok = qm.consensusParams.SnapshotForAnchor(currentHeight)
		if !ok {
			                                                                        
			                                                                       
			                                      
			return false
		}
	} else if weighted, ok := qm.livenessTracker.(consensusWeightedVoterSnapshotSource); ok && weighted != nil {
		if s := weighted.GetConsensusVoterSnapshotWithWeights(); s != nil && s.Height == currentHeight {
			voterSnapshot = s
		}
	}

	blocks := qm.store.GetByHeight(nextHeight)
	if len(blocks) == 0 {
		return false
	}

	                       
	blockID := qm.engine.GetPreference(nextHeight)
	if blockID != "" {
		if _, exists := qm.store.Get(blockID); !exists {
			logs.Warn("[QueryManager] Preferred block %s missing at height %d; waiting for consensus state to recover",
				blockID, nextHeight)
			return false
		}
	}
	if blockID == "" {
		                                                                      
		                                                        
		return false
	}

	block, exists := qm.store.Get(blockID)
	if !exists {
		logs.Warn("[QueryManager] Block %s not found for query at height %d (pending?), retrying after backoff", blockID, nextHeight)
		                                                                               
		time.AfterFunc(500*time.Millisecond, func() {
			qm.tryIssueQuery()
		})
		return false
	}
	                              
	parentID := block.Header.ParentID
	window := block.Header.Window
	vrfSeed := computeVRFSeed(parentID, nextHeight, window, qm.nodeID)

	                                                                            
	                                                                            
	                                                                        
	                                              
	if !qm.seqHeightSet || qm.seqHeight != nextHeight {
		qm.seqID = 0
		qm.seqHeight = nextHeight
		qm.seqHeightSet = true
		qm.pushedBlockHeight = nextHeight
		qm.pushedHeightSet = true
		qm.pushedBlocks = make(map[string]struct{})
	}
	if !bytes.Equal(vrfSeed, qm.lastSeed) {
		qm.lastSeed = vrfSeed
	}

	requestID, err := secureRandUint32()
	if err != nil {
		logs.Warn("[QueryManager] failed to generate secure request ID: %v", err)
		return false
	}
	queryNonce := make([]byte, SnowmanQueryNonceSize)
	if _, err := cryptorand.Read(queryNonce); err != nil {
		logs.Warn("[QueryManager] failed to generate secure query nonce: %v", err)
		return false
	}
	querySeqID := qm.seqID

	qm.issueProbationProbe(block.Header.Height, vrfSeed, querySeqID, pollParams)
	slotCount := pollParams.K
	sampleSeed := computePollSampleSeed(vrfSeed, querySeqID, queryNonce)
	var weightedSample []WeightedSample[types.NodeID]
	selfWeight := 0
	if voterSnapshot != nil {
		if pollParams.ExactWeighted {
			weightedSample, selfWeight = BuildExactWeightedRemoteSample(voterSnapshot, qm.nodeID)
		} else {
			weightedSample = BuildWeightedReplacementSample(voterSnapshot, qm.nodeID, slotCount, sampleSeed)
		}
	} else {
		allPeers := append([]types.NodeID(nil), qm.transport.GetAllPeers(qm.nodeID)...)
		sort.Slice(allPeers, func(i, j int) bool {
			return allPeers[i] < allPeers[j]
		})
		uniquePeers := make([]types.NodeID, 0, len(allPeers))
		seenPeers := make(map[types.NodeID]struct{}, len(allPeers))
		for _, peer := range allPeers {
			if peer == "" || peer == qm.nodeID {
				continue
			}
			if _, duplicate := seenPeers[peer]; duplicate {
				continue
			}
			seenPeers[peer] = struct{}{}
			if qm.livenessTracker == nil || qm.livenessTracker.IsActive(string(peer)) {
				uniquePeers = append(uniquePeers, peer)
				continue
			}
		}
		if pollParams.ExactWeighted {
			weightedSample = make([]WeightedSample[types.NodeID], 0, len(uniquePeers))
			for _, peer := range uniquePeers {
				weightedSample = append(weightedSample, WeightedSample[types.NodeID]{Value: peer, Weight: 1})
			}
			if qm.livenessTracker == nil || qm.livenessTracker.IsActive(string(qm.nodeID)) {
				selfWeight = 1
			}
		} else {
			weightedSample = BuildReplacementSample(uniquePeers, slotCount, sampleSeed)
		}
	}
	if len(weightedSample) == 0 {
		return false
	}
	peers := make([]types.NodeID, 0, len(weightedSample))
	sampleWeights := make(map[types.NodeID]int, len(weightedSample))
	for _, sample := range weightedSample {
		peers = append(peers, sample.Value)
		sampleWeights[sample.Value] = sample.Weight
	}

	queryKey := ""
	if registrar, ok := qm.engine.(querySelfRegistrar); ok {
		queryKey = registrar.RegisterQueryWithSelf(
			qm.nodeID,
			requestID,
			blockID,
			block.Header.Height,
			querySeqID,
			vrfSeed,
			sampleWeights,
			pollParams,
			selfWeight,
			sampleSeed,
		)
	} else if registrar, ok := qm.engine.(queryParamsRegistrar); ok {
		queryKey = registrar.RegisterQueryWithParams(
			qm.nodeID,
			requestID,
			blockID,
			block.Header.Height,
			querySeqID,
			vrfSeed,
			sampleWeights,
			pollParams,
		)
	} else {
		queryKey = qm.engine.RegisterQuery(
			qm.nodeID,
			requestID,
			blockID,
			block.Header.Height,
			querySeqID,
			vrfSeed,
			sampleWeights,
		)
	}
	if queryKey == "" {
		                                                                      
		                                                                 
		return false
	}

	                                                                 
	                                                                
	                                                                           
	                                
	qm.mu.Lock()
	defer qm.mu.Unlock()
	if state, ok := qm.engine.(queryFinalizationState); ok && state.IsFinalizing(nextHeight) {
		return false
	}
	if finalized, ok := qm.store.GetFinalizedAtHeight(nextHeight); ok && finalized != nil {
		return false
	}
	if state, ok := qm.engine.(interface{ IsQueryActive(string) bool }); ok && !state.IsQueryActive(queryKey) {
		return false
	}

	sampledSet := make(map[types.NodeID]struct{}, len(peers))
	for _, p := range peers {
		sampledSet[p] = struct{}{}
	}
	poll := &Poll{
		requestID:     requestID,
		blockID:       blockID,
		queryKey:      queryKey,
		startTime:     time.Now(),
		height:        block.Header.Height,
		vrfSeed:       vrfSeed,
		seqID:         querySeqID,
		queryNonce:    append([]byte(nil), queryNonce...),
		sampledPeers:  peers,
		sampledSet:    sampledSet,
		sampleWeights: sampleWeights,
	}
	qm.activePolls.Store(requestID, poll)
	                                                                                                                
	                                                                                      
	qm.seqID++

	                                             
	isProposer := (block.Header.Proposer == string(qm.nodeID))

	sendFullBlock := false
	if isProposer {
		if !qm.pushedHeightSet || qm.pushedBlockHeight != nextHeight {
			qm.pushedBlockHeight = nextHeight
			qm.pushedHeightSet = true
			qm.pushedBlocks = make(map[string]struct{})
		}
		if _, alreadyPushed := qm.pushedBlocks[blockID]; !alreadyPushed {
			qm.pushedBlocks[blockID] = struct{}{}
			sendFullBlock = true
		}
	}

	var msg types.Message
	if sendFullBlock {
		                                                         
		msg = types.Message{
			Type:       types.MsgPushQuery,
			From:       qm.nodeID,
			RequestID:  requestID,
			BlockID:    blockID,
			Block:      block,                            
			Height:     block.Header.Height,
			VRFSeed:    vrfSeed,
			SeqID:      querySeqID,
			QueryNonce: append([]byte(nil), queryNonce...),
		}
		logs.Debug("[Node %s] Sending PushQuery for block %s (I'm the proposer, seqID=%d)",
			qm.nodeID, blockID, querySeqID)
	} else {
		                                                     
		msg = types.Message{
			Type:       types.MsgPullQuery,
			From:       qm.nodeID,
			RequestID:  requestID,
			BlockID:    blockID,
			Height:     block.Header.Height,
			VRFSeed:    vrfSeed,
			SeqID:      querySeqID,
			QueryNonce: append([]byte(nil), queryNonce...),
		}
		logs.Debug("[Node %s] Sending PullQuery for block %s (seqID=%d)",
			qm.nodeID, blockID, querySeqID)
	}

	if transport, ok := qm.transport.(queryBroadcastTransport); ok {
		transport.BroadcastQuery(msg, peers, func(peer types.NodeID, err error) {
			qm.handleQuerySendFailure(requestID, peer, err)
		})
	} else {
		qm.transport.Broadcast(msg, peers)
	}
	if _, supportsRelay := qm.transport.(QueryRelayTransport); supportsRelay {
		delay := qm.queryRelayDelay()
		poll.relayMu.Lock()
		if !poll.closed.Load() {
			poll.relayTimer = time.AfterFunc(delay, func() {
				qm.triggerSlowPollRelays(poll)
			})
		}
		poll.relayMu.Unlock()
	}
	if qm.node != nil {
		qm.node.Stats.Mu.Lock()
		qm.node.Stats.QueriesSent++
		qm.node.Stats.QueriesPerHeight[block.Header.Height]++
		qm.node.Stats.Mu.Unlock()
	}
	return true
}

                                                                                
                                                                         
                                                                               
func (qm *QueryManager) handleQuerySendFailure(requestID uint32, peer types.NodeID, err error) {
	value, exists := qm.activePolls.Load(requestID)
	if !exists {
		qm.recordLateLivenessSendFailure(requestID, peer, err)
		return
	}
	poll, ok := value.(*Poll)
	if !ok || poll == nil {
		return
	}
	if _, sampled := poll.sampledSet[peer]; !sampled {
		return
	}
	if sender.IsRemoteUnreachableSendError(err) {
		poll.remoteSendFailedPeers.Store(peer, struct{}{})
	} else {
		poll.localSendFailedPeers.Store(peer, struct{}{})
	}
	if current, active := qm.activePolls.Load(requestID); !active || current != poll {
		qm.recordLateLivenessSendFailure(requestID, peer, err)
		return
	}
	if _, alreadySettled := poll.respondedPeers.Load(peer); alreadySettled {
		return
	}
	if sender.IsRemoteUnreachableSendError(err) && qm.tryStartPollRelay(poll, peer, true) {
		return
	}
	if _, alreadySettled := poll.respondedPeers.LoadOrStore(peer, struct{}{}); alreadySettled {
		return
	}
	logs.Debug("[QueryManager] Query send failed request=%d peer=%s; settling sampled slots as abstentions: %v",
		requestID, peer, err)
	qm.engine.SubmitChit(peer, poll.queryKey, "", nil)
}

func (qm *QueryManager) queryTimeout() time.Duration {
	if qm != nil && qm.config != nil && qm.config.QueryTimeout > 0 {
		return qm.config.QueryTimeout
	}
	return 4 * time.Second
}

func (qm *QueryManager) queryRelayDelay() time.Duration {
	delay := qm.queryTimeout() / 3
	if delay > maxQueryRelayDelay {
		delay = maxQueryRelayDelay
	}
	if delay <= 0 {
		delay = 200 * time.Millisecond
	}
	return delay
}

func (qm *QueryManager) tryStartPollRelay(poll *Poll, target types.NodeID, settleAbstainOnExhaust bool) bool {
	if qm == nil || poll == nil || poll.closed.Load() {
		return false
	}
	relayTransport, ok := qm.transport.(QueryRelayTransport)
	if !ok || relayTransport == nil {
		return false
	}
	if settleAbstainOnExhaust && !poll.startTime.IsZero() && time.Since(poll.startTime) >= qm.queryTimeout()/2 {
		return false
	}
	if _, settled := poll.respondedPeers.Load(target); settled {
		return false
	}
	relays := qm.selectPollRelayCandidates(poll, target, relayTransport, maxRelayAttemptsPerTarget)
	if len(relays) == 0 {
		return false
	}
	poll.relayMu.Lock()
	if poll.closed.Load() {
		poll.relayMu.Unlock()
		return false
	}
	if poll.relayStarted == nil {
		poll.relayStarted = make(map[types.NodeID]struct{}, maxRelayedTargetsPerPoll)
	}
	if _, started := poll.relayStarted[target]; started || len(poll.relayStarted) >= maxRelayedTargetsPerPoll {
		poll.relayMu.Unlock()
		return false
	}
	poll.relayStarted[target] = struct{}{}
	poll.relayMu.Unlock()

	go qm.runPullQueryRelay(poll, target, relays, relayTransport, settleAbstainOnExhaust)
	return true
}

func (qm *QueryManager) triggerSlowPollRelays(poll *Poll) {
	if qm == nil || poll == nil || poll.closed.Load() {
		return
	}
	if current, active := qm.activePolls.Load(poll.requestID); !active || current != poll {
		return
	}
	if _, ok := qm.transport.(QueryRelayTransport); !ok {
		return
	}
	candidates := make([]types.NodeID, 0, len(poll.sampledPeers))
	for _, peer := range poll.sampledPeers {
		if _, done := poll.respondedPeers.Load(peer); done {
			continue
		}
		candidates = append(candidates, peer)
	}
	if len(candidates) == 0 {
		return
	}
	sort.Slice(candidates, func(i, j int) bool {
		wi, wj := poll.sampleWeights[candidates[i]], poll.sampleWeights[candidates[j]]
		if wi != wj {
			return wi > wj
		}
		return candidates[i] < candidates[j]
	})
	for _, target := range candidates {
		poll.relayMu.Lock()
		full := len(poll.relayStarted) >= maxRelayedTargetsPerPoll
		poll.relayMu.Unlock()
		if full || poll.closed.Load() {
			break
		}
		qm.tryStartPollRelay(poll, target, false)
	}
}

func (qm *QueryManager) selectPollRelayCandidates(poll *Poll, target types.NodeID, relayTransport QueryRelayTransport, limit int) []types.NodeID {
	if limit <= 0 {
		return nil
	}
	seen := map[types.NodeID]struct{}{qm.nodeID: {}, target: {}}
	out := make([]types.NodeID, 0, limit)
	appendTier := func(tier []types.NodeID) {
		if len(out) >= limit || len(tier) == 0 {
			return
		}
		filtered := make([]types.NodeID, 0, len(tier))
		for _, p := range tier {
			if p == "" {
				continue
			}
			if _, dup := seen[p]; dup {
				continue
			}
			if qm.livenessTracker != nil && !qm.livenessTracker.IsActive(string(p)) {
				continue
			}
			if !relayTransport.IsRelayCandidateHealthy(p) {
				continue
			}
			seen[p] = struct{}{}
			filtered = append(filtered, p)
		}
		if len(filtered) == 0 {
			return
		}
		sort.Slice(filtered, func(i, j int) bool { return filtered[i] < filtered[j] })
		offset := int(poll.requestID) % len(filtered)
		for i := 0; i < len(filtered) && len(out) < limit; i++ {
			out = append(out, filtered[(offset+i)%len(filtered)])
		}
	}

	                                                                      
	var liveResponders []types.NodeID
	poll.realRespondedPeers.Range(func(k, _ interface{}) bool {
		if p, ok := k.(types.NodeID); ok {
			liveResponders = append(liveResponders, p)
		}
		return true
	})
	appendTier(liveResponders)
	                                                           
	var otherSampled []types.NodeID
	for _, p := range poll.sampledPeers {
		if _, failed := poll.remoteSendFailedPeers.Load(p); !failed {
			otherSampled = append(otherSampled, p)
		}
	}
	appendTier(otherSampled)
	                                                 
	if len(out) < limit {
		appendTier(qm.transport.GetAllPeers(qm.nodeID))
	}
	return out
}

func (qm *QueryManager) runPullQueryRelay(poll *Poll, target types.NodeID, relays []types.NodeID, relayTransport QueryRelayTransport, settleAbstainOnExhaust bool) {
	pullMsg := types.Message{
		Type:       types.MsgPullQuery,
		From:       qm.nodeID,
		RequestID:  poll.requestID,
		BlockID:    poll.blockID,
		Height:     poll.height,
		VRFSeed:    poll.vrfSeed,
		SeqID:      poll.seqID,
		QueryNonce: append([]byte(nil), poll.queryNonce...),
	}
	for _, relay := range relays {
		if poll.closed.Load() {
			return
		}
		if _, settled := poll.respondedPeers.Load(target); settled {
			return
		}
		if err := relayTransport.SendRelayedPullQuery(relay, target, pullMsg); err == nil {
			logs.Debug("[QueryManager] Relayed PullQuery succeeded request=%d target=%s via relay=%s",
				poll.requestID, target, relay)
			return
		} else {
			logs.Debug("[QueryManager] Relayed PullQuery failed request=%d target=%s via relay=%s: %v",
				poll.requestID, target, relay, err)
		}
	}
	if !settleAbstainOnExhaust || poll.closed.Load() {
		return
	}
	if current, active := qm.activePolls.Load(poll.requestID); !active || current != poll {
		return
	}
	if _, alreadySettled := poll.respondedPeers.LoadOrStore(target, struct{}{}); alreadySettled {
		return
	}
	logs.Debug("[QueryManager] Relay attempts exhausted request=%d peer=%s; settling sampled slots as abstentions",
		poll.requestID, target)
	qm.engine.SubmitChit(target, poll.queryKey, "", nil)
}

func (qm *QueryManager) issueProbationProbe(height uint64, vrfSeed []byte, seqID uint32, pollParams ConsensusPollParams) {
	if qm.livenessReporter == nil || qm.livenessTracker == nil {
		return
	}
	                                                                          
	                                                                         
	                                                                   
	if !qm.claimProbationProbeHeight(height) {
		return
	}

	activeReporters, probationPeers := qm.probeMembershipSnapshot()
	if len(activeReporters) == 0 || len(probationPeers) == 0 {
		return
	}
	reporterCount := probationProbeReporterCount(pollParams, len(activeReporters))
	selected := make([]types.NodeID, 0)
	for _, target := range probationPeers {
		group := buildProbationProbeReporterGroup(activeReporters, target, height, reporterCount)
		if containsNodeID(group, qm.nodeID) {
			selected = append(selected, target)
		}
	}
	if len(selected) == 0 {
		return
	}
	requestID, err := secureRandUint32()
	if err != nil {
		return
	}
	if _, collision := qm.activePolls.Load(requestID); collision {
		return
	}
	if _, collision := qm.probeSessions.Load(requestID); collision {
		return
	}
	nonce := make([]byte, SnowmanQueryNonceSize)
	if _, err := cryptorand.Read(nonce); err != nil {
		return
	}
	targets := make(map[types.NodeID]struct{}, len(selected))
	for _, target := range selected {
		targets[target] = struct{}{}
	}
	session := &probationProbeSession{
		requestID:  requestID,
		height:     height,
		vrfSeed:    append([]byte(nil), vrfSeed...),
		seqID:      seqID,
		queryNonce: append([]byte(nil), nonce...),
		targets:    targets,
	}
	timeout := qm.config.QueryTimeout
	if timeout <= 0 {
		timeout = 4 * time.Second
	}
	session.deadline = time.Now().Add(timeout)
	qm.probeSessions.Store(requestID, session)
	time.AfterFunc(timeout, func() { qm.finishProbationProbe(session) })

	msg := types.Message{
		Type:       types.MsgPullQuery,
		From:       qm.nodeID,
		RequestID:  requestID,
		BlockID:    "",                                                          
		Height:     height,
		VRFSeed:    append([]byte(nil), vrfSeed...),
		SeqID:      seqID,
		QueryNonce: append([]byte(nil), nonce...),
	}
	for peer := range targets {
		complete := func(err error) { qm.completeProbationProbeSend(session, peer, err) }
		if transport, ok := qm.transport.(probationProbeTransport); ok {
			if err := transport.SendProbationProbe(peer, msg, complete); err != nil {
				complete(err)
			}
		} else if err := qm.transport.Send(peer, msg); err != nil {
			complete(err)
		}
		                                                                        
		                                                                       
	}
}

func (qm *QueryManager) completeProbationProbeSend(session *probationProbeSession, peer types.NodeID, err error) {
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed || (!session.deadline.IsZero() && !time.Now().Before(session.deadline)) {
		return
	}
	if current, active := qm.probeSessions.Load(session.requestID); !active || current != session {
		return
	}
	if _, targeted := session.targets[peer]; !targeted {
		return
	}
	if _, done := session.delivered.Load(peer); done {
		return
	}
	if _, done := session.failed.Load(peer); done {
		return
	}
	if err != nil {
		session.failed.Store(peer, struct{}{})
	} else {
		session.delivered.Store(peer, struct{}{})
	}
}

func (qm *QueryManager) claimProbationProbeHeight(height uint64) bool {
	if qm == nil {
		return false
	}
	qm.probeMu.Lock()
	defer qm.probeMu.Unlock()
	if qm.lastProbeHeightSet && height <= qm.lastProbeHeight {
		return false
	}
	qm.lastProbeHeight = height
	qm.lastProbeHeightSet = true
	return true
}

func (qm *QueryManager) probeMembershipSnapshot() (active, probation []types.NodeID) {
	if qm == nil || qm.livenessTracker == nil {
		return nil, nil
	}
	for _, address := range qm.livenessTracker.GetActiveMiners() {
		if address == "" {
			continue
		}
		switch {
		case qm.livenessTracker.IsActive(address):
			active = append(active, types.NodeID(address))
		case qm.livenessTracker.GetMinerState(address) == 0:
			probation = append(probation, types.NodeID(address))
		}
	}
	return canonicalNodeIDs(active), canonicalNodeIDs(probation)
}

func canonicalNodeIDs(nodes []types.NodeID) []types.NodeID {
	if len(nodes) == 0 {
		return nil
	}
	sorted := append([]types.NodeID(nil), nodes...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	result := sorted[:0]
	for _, node := range sorted {
		if node == "" || (len(result) > 0 && result[len(result)-1] == node) {
			continue
		}
		result = append(result, node)
	}
	return result
}

                                                                              
                                                                              
                                                                          
                                                                             
                                                                            
                                                                              
                                                                            
func probationProbeReporterCount(params ConsensusPollParams, activeCount int) int {
	if activeCount <= 0 {
		return 0
	}
	count := params.K * params.Beta
	if count < probationProbeMinReporters {
		count = probationProbeMinReporters
	}
	if count > activeCount {
		count = activeCount
	}
	return count
}

func buildProbationProbeReporterGroup(active []types.NodeID, target types.NodeID, height uint64, reporterCount int) []types.NodeID {
	active = canonicalNodeIDs(active)
	if len(active) == 0 {
		return nil
	}
	filtered := active[:0]
	for _, reporter := range active {
		if reporter != target {
			filtered = append(filtered, reporter)
		}
	}
	active = filtered
	if len(active) == 0 {
		return nil
	}
	count := reporterCount
	if count < probationProbeMinReporters {
		count = probationProbeMinReporters
	}
	if count > len(active) {
		count = len(active)
	}
	digest := sha256.Sum256(append([]byte("dex/probation-probe/reporter/v1\x00"), []byte(target)...))
	n := uint64(len(active))
	base := binary.BigEndian.Uint64(digest[:8]) % n
	round := uint64(0)
	if height > 0 {
		round = (height - 1) / probationProbeGroupHeights
	}
	                                                                     
	                                                                           
	                                                                            
	                                                            
	start := (base + (round%n)*uint64(count)) % n
	result := make([]types.NodeID, count)
	for i := 0; i < count; i++ {
		result[i] = active[(start+uint64(i))%n]
	}
	return result
}

func containsNodeID(nodes []types.NodeID, target types.NodeID) bool {
	for _, node := range nodes {
		if node == target {
			return true
		}
	}
	return false
}

func (qm *QueryManager) finishProbationProbe(session *probationProbeSession) {
	if session == nil {
		return
	}
	session.mu.Lock()
	if session.closed || !qm.probeSessions.CompareAndDelete(session.requestID, session) {
		session.mu.Unlock()
		return
	}
	session.closed = true
	sampled := make([]string, 0, len(session.targets))
	toReportOffline := make([]string, 0)
	unknown := make([]string, 0)
	for peer := range session.targets {
		_, responded := session.responded.Load(peer)
		_, delivered := session.delivered.Load(peer)
		if !responded && !delivered {
			unknown = append(unknown, string(peer))
			continue
		}
		sampled = append(sampled, string(peer))
		                                                                     
		                                                                        
		                                                                
		if !responded {
			toReportOffline = append(toReportOffline, string(peer))
		}
	}
	session.mu.Unlock()
	sort.Strings(sampled)
	sort.Strings(toReportOffline)
	source := interfaces.LivenessObservationSource{Height: session.height, SeqID: session.seqID}
	if invalidator, ok := qm.livenessReporter.(interfaces.LivenessSourcedInvalidator); ok && len(unknown) > 0 {
		invalidator.InvalidateLivenessAt(source, unknown)
	}
	qm.reportLivenessObservations(source, sampled, toReportOffline)
}

func (qm *QueryManager) reportLivenessObservations(source interfaces.LivenessObservationSource, sampled, offline []string) {
	if qm == nil || qm.livenessReporter == nil || (len(sampled) == 0 && len(offline) == 0) {
		return
	}
	if sourced, ok := qm.livenessReporter.(interfaces.LivenessSourcedReportSink); ok {
		sourced.ReportLivenessAt(source, sampled, offline, nil)
		return
	}
	if atomic, ok := qm.livenessReporter.(interfaces.LivenessAtomicReportSink); ok {
		atomic.ReportLiveness(sampled, offline)
		return
	}
	if len(sampled) > 0 {
		qm.livenessReporter.ReportSampled(sampled)
	}
	if len(offline) > 0 {
		qm.livenessReporter.ReportOffline(offline)
	}
}

func (qm *QueryManager) reportLivenessOnline(source interfaces.LivenessObservationSource, peer types.NodeID) {
	if qm == nil || qm.livenessReporter == nil {
		return
	}
	addresses := []string{string(peer)}
	if sourced, ok := qm.livenessReporter.(interfaces.LivenessSourcedReportSink); ok {
		sourced.ReportLivenessAt(source, addresses, nil, addresses)
		return
	}
	if sink, ok := qm.livenessReporter.(interfaces.LivenessOnlineReportSink); ok {
		sink.ReportLivenessWithOnline(addresses, nil, addresses)
	}
}

func NewQueryManager(id types.NodeID, transport interfaces.Transport, store interfaces.BlockStore, engine interfaces.ConsensusEngine, config *ConsensusConfig, events interfaces.EventBus, logger logs.Logger) *QueryManager {
	qm := &QueryManager{
		nodeID:       id,
		transport:    transport,
		store:        store,
		engine:       engine,
		config:       config,
		events:       events,
		Logger:       logger,
		issueWake:    make(chan struct{}, 1),
		pollStats:    make(map[types.NodeID]*peerPollRing),
		pushedBlocks: make(map[string]struct{}),
	}

	events.Subscribe(types.EventQueryComplete, func(e interfaces.Event) {
		data, ok := e.Data().(QueryCompleteData)
		if !ok {
			if ptr, okPtr := e.Data().(*QueryCompleteData); okPtr && ptr != nil {
				data = *ptr
				ok = true
			}
		}
		if !ok {
			logs.Debug("[QueryManager] QueryComplete event has unexpected data type: %T", e.Data())
			return
		}

		if data.Reason == "finalizing" {
			                                                                 
			                                                                  
			qm.discardPollsByQueryKeys(data.QueryKeys)
		} else {
			qm.cleanupPollsByQueryKeys(data.QueryKeys, data.Reason)
		}

		if (data.Reason == "timeout" || data.Reason == "parent_missing") && len(data.QueryKeys) > 0 {
			                                                                                       
			                                         
			backoff := 300*time.Millisecond + time.Duration(rand.Int63n(400))*time.Millisecond
			logs.Debug("[QueryManager] Query %s, will retry after %v (count=%d)", data.Reason, backoff, len(data.QueryKeys))
			time.AfterFunc(backoff, func() {
				qm.tryIssueQuery()
			})
		} else if data.Reason == "success" && len(data.QueryKeys) > 0 {
			                                                                        
			                                                                     
			                                               
			qm.tryIssueQuery()
		}
	})

	events.Subscribe(types.EventSyncComplete, func(e interfaces.Event) {
		                                                                    
		qm.tryIssueQuery()
	})

	events.Subscribe(types.EventBlockReceived, func(e interfaces.Event) {
		                                             
		if qm.engine.GetActiveQueryCount() == 0 {
			qm.tryIssueQuery()
		}
	})

	return qm
}

                                                                        
func (qm *QueryManager) SetSyncManager(sm *SyncManager) {
	qm.syncManager = sm
}

                                                     
func (qm *QueryManager) SetLivenessReporter(reporter interfaces.LivenessReportSink) {
	qm.livenessReporter = reporter
}

                                                                         
                                                                           
func (qm *QueryManager) SetLivenessTracker(tracker interfaces.LivenessTracker) {
	qm.livenessTracker = tracker
}

                                                                             
                                                                          
func (qm *QueryManager) tryIssueQuery() {
	select {
	case qm.issueWake <- struct{}{}:
	default:
	}
}

                                                          
func (qm *QueryManager) issueQueryIfReady() {
	_, _ = qm.issueQueryIfReadyWithStatus()
}

func (qm *QueryManager) issueQueryIfReadyWithStatus() (issued bool, contended bool) {
	qm.issueMu.Lock()
	defer qm.issueMu.Unlock()
	if qm.livenessTracker == nil || !qm.livenessTracker.IsActive(string(qm.nodeID)) {
		return false, false
	}

	                                          
	if qm.syncManager != nil {
		if qm.syncManager.ShouldPauseConsensusForCatchUp() {
			return false, false
		}
	}

	_, currentHeight := qm.store.GetLastAccepted()
	nextHeight := currentHeight + 1
	pollParams := pollParamsFromConfig(*qm.config)
	if qm.consensusParams != nil {
		var ok bool
		pollParams, _, ok = qm.consensusParams.SnapshotForAnchor(currentHeight)
		if !ok {
			return false, false
		}
	}

	qm.mu.Lock()
	if state, ok := qm.engine.(queryFinalizationState); ok && state.IsFinalizing(nextHeight) {
		qm.mu.Unlock()
		return false, false
	}

	blocks := qm.store.GetByHeight(nextHeight)
	if len(blocks) == 0 {
		qm.mu.Unlock()
		return false, false
	}
	contended = len(blocks) > 1
	pipelineLimit, outstandingLimit := resolvePerHeightPollLimits(pollParams, len(blocks))

	if qm.engine.GetActiveQueryCount() >= qm.config.MaxConcurrentQueries {
		qm.mu.Unlock()
		return false, contended
	}
	if state, ok := qm.engine.(queryPipelineState); ok {
		networkActive, totalOutstanding := state.GetQueryPipelineCounts(nextHeight)
		if networkActive >= pipelineLimit || totalOutstanding >= outstandingLimit {
			qm.mu.Unlock()
			return false, contended
		}
	} else if qm.activePollCountAtHeight(nextHeight, pipelineLimit) >= pipelineLimit {
		                                                                   
		                                                       
		qm.mu.Unlock()
		return false, contended
	}

	                                                                               
	if qm.shouldBackoffForSenderPressureLocked() {
		qm.mu.Unlock()
		return false, contended
	}
	qm.mu.Unlock()

	return qm.issueQuerySerial(), contended
}

func (qm *QueryManager) activePollCountAtHeight(height uint64, limit int) int {
	count := 0
	qm.activePolls.Range(func(_, value interface{}) bool {
		poll, ok := value.(*Poll)
		if ok && poll.height == height {
			count++
		}
		return count < limit
	})
	return count
}

                                                                                          
func (qm *QueryManager) shouldBackoffForSenderPressureLocked() bool {
	now := time.Now()
	controlLen, controlCap, immediateLen, immediateCap, ok := qm.senderQueueState()
	if !ok {
		return false
	}

	if controlCap <= 0 {
		controlCap = 64
	}
	controlUsage := float64(controlLen) / float64(controlCap)
	if controlUsage >= 0.5 {
		pause := 50 * time.Millisecond
		if controlUsage >= 0.75 {
			pause = 150 * time.Millisecond
		}
		if controlUsage >= 0.9 {
			pause = 300 * time.Millisecond
		}
		until := now.Add(pause)
		if until.After(qm.controlBackoffUntil) {
			qm.controlBackoffUntil = until
		}
	}
	if immediateCap <= 0 {
		immediateCap = 1024
	}
	immediateUsage := float64(immediateLen) / float64(immediateCap)
	if immediateUsage >= 0.25 {
		pause := 50 * time.Millisecond
		if immediateUsage >= 0.5 {
			pause = 150 * time.Millisecond
		}
		if immediateUsage >= 0.75 {
			pause = 300 * time.Millisecond
		}
		until := now.Add(pause)
		if until.After(qm.controlBackoffUntil) {
			qm.controlBackoffUntil = until
		}
	}

	return now.Before(qm.controlBackoffUntil)
}

func (qm *QueryManager) senderQueueState() (controlLen, controlCap, immediateLen, immediateCap int, ok bool) {
	rt, isReal := qm.transport.(*RealTransport)
	if !isReal || rt == nil || rt.senderManager == nil || rt.senderManager.SendQueue == nil {
		return 0, 0, 0, 0, false
	}

	sq := rt.senderManager.SendQueue
	controlLen = sq.ControlQueueLen()
	controlCap = 64
	immediateLen = sq.ImmediateQueueLen()
	immediateCap = 1024
	for _, ch := range sq.GetChannelStats() {
		switch ch.Name {
		case "controlChan":
			controlCap = ch.Cap
		case "immediateChan":
			immediateCap = ch.Cap
		}
	}
	return controlLen, controlCap, immediateLen, immediateCap, true
}

func secureRandUint32() (uint32, error) {
	var b [4]byte
	if _, err := cryptorand.Read(b[:]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(b[:]), nil
}

func parseProposerFromBlockID(blockID string) (types.NodeID, bool) {
	                                                              
	if !strings.HasPrefix(blockID, "block-") {
		return "", false
	}
	rest := strings.TrimPrefix(blockID, "block-")
	heightSep := strings.Index(rest, "-")
	if heightSep <= 0 || heightSep+1 >= len(rest) {
		return "", false
	}
	rest = rest[heightSep+1:]                               
	proposerSep := strings.Index(rest, "-")
	if proposerSep <= 0 {
		return "", false
	}
	proposer := rest[:proposerSep]
	return types.NodeID(proposer), proposer != ""
}

func parseHeightFromBlockID(blockID string) (uint64, bool) {
	                                             
	if !strings.HasPrefix(blockID, "block-") {
		return 0, false
	}
	rest := strings.TrimPrefix(blockID, "block-")
	sep := strings.Index(rest, "-")
	if sep <= 0 {
		return 0, false
	}
	h, err := strconv.ParseUint(rest[:sep], 10, 64)
	return h, err == nil
}

                                                                               
func (qm *QueryManager) RequestBlock(blockID string, from types.NodeID) {
	if blockID == "" || from == "" {
		return
	}
	if _, exists := qm.store.Get(blockID); exists {
		return
	}
	                                                                                     
	if qm.syncManager != nil {
		_, localAccepted := qm.store.GetLastAccepted()
		if blockHeight, ok := parseHeightFromBlockID(blockID); ok && blockHeight > localAccepted {
			if diff := blockHeight - localAccepted; diff > qm.syncManager.deepLagStateSyncThreshold() {
				qm.syncManager.TriggerSyncFromChit(blockHeight, from)
				return
			}
		}
	}

	if qm.reserveMissingBlockRequest(blockID, time.Now()) {
		logs.Warn("[QueryManager] Requesting missing block %s from %s", blockID, from)
		if err := qm.transport.Send(from, types.Message{
			Type:      types.MsgGet,
			From:      qm.nodeID,
			RequestID: 0,                                   
			BlockID:   blockID,
		}); err != nil {
			logs.Warn("[QueryManager] Failed to request missing block %s from %s: %v",
				blockID, from, err)
		}
	}
}

                                                                                           
                                                                                              
func (qm *QueryManager) reserveMissingBlockRequest(blockID string, now time.Time) bool {
	qm.mu.Lock()
	defer qm.mu.Unlock()
	if qm.missingBlockRequests == nil {
		qm.missingBlockRequests = make(map[string]time.Time)
	}
	if last, exists := qm.missingBlockRequests[blockID]; exists {
		if now.Sub(last) < missingBlockRetryInterval {
			return false
		}
	} else if len(qm.missingBlockRequests) >= maxMissingBlockRequests {
		for id, last := range qm.missingBlockRequests {
			if now.Sub(last) >= missingBlockRetryInterval {
				delete(qm.missingBlockRequests, id)
			}
		}
		if len(qm.missingBlockRequests) >= maxMissingBlockRequests {
			return false
		}
	}
	qm.missingBlockRequests[blockID] = now
	return true
}

func (qm *QueryManager) verifyPollChitMessage(
	msg types.Message,
	requestID uint32,
	height uint64,
	vrfSeed []byte,
	seqID uint32,
	queryNonce []byte,
	sampledSet map[types.NodeID]struct{},
) (types.NodeID, string) {
	from := types.NodeID(msg.From)
	if qm.livenessTracker != nil && !qm.livenessTracker.IsActive(string(from)) {
		return "", "inactive_responder"
	}
	if msg.RequestID != requestID {
		logs.Debug("[QueryManager] Reject chit from %s: request ID %d does not match active poll %d",
			from, msg.RequestID, requestID)
		return "", "request_mismatch"
	}
	if len(msg.QueryNonce) != SnowmanQueryNonceSize || !bytes.Equal(msg.QueryNonce, queryNonce) {
		logs.Debug("[QueryManager] Reject chit from %s: query nonce mismatch (req=%d height=%d)",
			from, requestID, height)
		return "", "nonce_mismatch"
	}
	if msg.PreferredIDHeight != height {
		logs.Debug("[QueryManager] Reject chit from %s: query height %d does not match active poll %d (req=%d)",
			from, msg.PreferredIDHeight, height, requestID)
		return "", "height_mismatch"
	}
	if _, sampled := sampledSet[from]; !sampled {
		logs.Debug("[QueryManager] Reject chit from %s: not in sampled set (req=%d height=%d)",
			from, requestID, height)
		return "", "unsampled"
	}
	if len(msg.ChitSignature) == 0 {
		logs.Debug("[QueryManager] Reject chit from %s: missing ECDSA signature (req=%d height=%d preferred=%s)",
			from, requestID, height, msg.PreferredID)
		return "", "unsigned"
	}
	if _, hasPub := ResolveNodePublicKey(string(from)); !hasPub {
		logs.Warn("[QueryManager] Reject chit from %s: missing public key (req=%d height=%d preferred=%s)",
			from, requestID, height, msg.PreferredID)
		return "", "missing_public_key"
	}
	digest := ComputeChitDigest(ChitDigestContext{
		ChainID:        pb.GetDefaultChainID(),
		RequestID:      requestID,
		Requester:      string(qm.nodeID),
		Responder:      string(from),
		PreferredBlock: msg.PreferredID,
		QueryHeight:    height,
		AcceptedBlock:  msg.AcceptedID,
		AcceptedHeight: msg.AcceptedHeight,
		VRFSeed:        vrfSeed,
		SeqID:          seqID,
		QueryNonce:     queryNonce,
	})
	if !VerifyChitSignature(string(from), digest, msg.ChitSignature) {
		logs.Warn("[QueryManager] Reject chit from %s: ECDSA verify failed (req=%d height=%d preferred=%s seq=%d)",
			from, requestID, height, msg.PreferredID, seqID)
		return "", "invalid_signature"
	}
	return from, ""
}

func (qm *QueryManager) HandleChit(msg types.Message) {
	traceOutcome := "inactive_poll"
	var tracePoll *Poll
	if logs.ConsensusTraceEnabled() {
		started := time.Now()
		defer func() { qm.traceReceivedChit(msg, tracePoll, traceOutcome, started) }()
	}
	if qm.handleProbationProbeChit(msg) {
		traceOutcome = "probation_probe"
		return
	}
	verifiedHeightHint := false
	if poll, ok := qm.activePolls.Load(msg.RequestID); ok {
		p := poll.(*Poll)
		tracePoll = p
		from, reject := qm.verifyPollChitMessage(msg, p.requestID, p.height, p.vrfSeed, p.seqID, p.queryNonce, p.sampledSet)
		if reject != "" {
			traceOutcome = reject
			return
		}
		if current, active := qm.activePolls.Load(msg.RequestID); !active || current != p {
			traceOutcome = "expired_during_verification"
			                                                                     
			                                                                    
			qm.recordVerifiedLateLivenessReply(msg.RequestID, from, true)
			return
		}
		                                                                       
		                                                                        
		if _, duplicate := p.realRespondedPeers.LoadOrStore(from, struct{}{}); !duplicate {
			qm.reportLivenessOnline(interfaces.LivenessObservationSource{Height: p.height, SeqID: p.seqID}, from)
		}
		if current, active := qm.activePolls.Load(msg.RequestID); !active || current != p {
			traceOutcome = "expired_during_verification"
			qm.recordVerifiedLateLivenessReply(msg.RequestID, from, false)
			return
		}
		if _, duplicate := p.respondedPeers.LoadOrStore(from, struct{}{}); duplicate {
			traceOutcome = "duplicate"
			logs.Debug("[QueryManager] Reject duplicate chit from %s (req=%d height=%d)",
				from, p.requestID, p.height)
			return
		}
		verifiedHeightHint = true
		traceOutcome = "verified"
		if msg.PreferredID != "" {
			if _, exists := qm.store.Get(msg.PreferredID); !exists {
				qm.RequestBlock(msg.PreferredID, from)
			}
		}

		qm.engine.SubmitChit(from, p.queryKey, msg.PreferredID, msg.ChitSignature)
	} else {
		traceOutcome = qm.handleLateLivenessChit(msg)
	}

	                                                                                                           
	if verifiedHeightHint && qm.syncManager != nil && msg.AcceptedHeight > 0 {
		_, localAccepted := qm.store.GetLastAccepted()
		if msg.AcceptedHeight > localAccepted {
			qm.syncManager.TriggerSyncFromChit(msg.AcceptedHeight, types.NodeID(msg.From))
		}
	}
}

func (qm *QueryManager) handleProbationProbeChit(msg types.Message) bool {
	value, exists := qm.probeSessions.Load(msg.RequestID)
	if !exists {
		return false
	}
	session, ok := value.(*probationProbeSession)
	if !ok || session == nil {
		return true
	}
	from := types.NodeID(msg.From)
	if _, targeted := session.targets[from]; !targeted {
		return false
	}
	if msg.RequestID != session.requestID || msg.PreferredIDHeight != session.height || msg.PreferredID != "" ||
		len(msg.QueryNonce) != SnowmanQueryNonceSize || !bytes.Equal(msg.QueryNonce, session.queryNonce) || len(msg.ChitSignature) == 0 {
		return true
	}
	if _, hasPub := ResolveNodePublicKey(string(from)); !hasPub {
		return true
	}
	digest := ComputeChitDigest(ChitDigestContext{
		ChainID:        pb.GetDefaultChainID(),
		RequestID:      session.requestID,
		Requester:      string(qm.nodeID),
		Responder:      string(from),
		PreferredBlock: "",
		QueryHeight:    session.height,
		AcceptedBlock:  msg.AcceptedID,
		AcceptedHeight: msg.AcceptedHeight,
		VRFSeed:        session.vrfSeed,
		SeqID:          session.seqID,
		QueryNonce:     session.queryNonce,
	})
	if !VerifyChitSignature(string(from), digest, msg.ChitSignature) {
		return true
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed || (!session.deadline.IsZero() && !time.Now().Before(session.deadline)) {
		return true
	}
	if current, active := qm.probeSessions.Load(msg.RequestID); !active || current != session {
		return true
	}
	if _, duplicate := session.responded.LoadOrStore(from, struct{}{}); !duplicate {
		qm.reportLivenessOnline(interfaces.LivenessObservationSource{Height: session.height, SeqID: session.seqID}, from)
	}
	                                                                             
	                                                                              
	return true
}

func (qm *QueryManager) discardPollsByQueryKeys(keys []string) {
	if len(keys) == 0 {
		return
	}
	keySet := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		keySet[key] = struct{}{}
	}

	                                                                           
	                                                                            
	                                      
	qm.mu.Lock()
	defer qm.mu.Unlock()
	qm.activePolls.Range(func(k, v interface{}) bool {
		poll, ok := v.(*Poll)
		if ok {
			if _, discard := keySet[poll.queryKey]; discard {
				poll.stopRelay()
				qm.activePolls.Delete(k)
			}
		}
		return true
	})
}

func (qm *QueryManager) livenessGrace() time.Duration {
	if qm != nil && qm.config != nil && qm.config.QueryTimeout > 0 && qm.config.QueryTimeout < maxLivenessGraceWindow {
		return qm.config.QueryTimeout
	}
	return maxLivenessGraceWindow
}

func snapshotPollNodeSet(m *sync.Map) map[types.NodeID]struct{} {
	out := make(map[types.NodeID]struct{})
	m.Range(func(key, _ interface{}) bool {
		if nid, ok := key.(types.NodeID); ok {
			out[nid] = struct{}{}
		}
		return true
	})
	return out
}

func (qm *QueryManager) storeLivenessSession(session *livenessPollSession) {
	var evicted *livenessPollSession
	qm.livenessMu.Lock()
	if qm.livenessSessions == nil {
		qm.livenessSessions = make(map[uint32]*livenessPollSession)
	}
	if _, exists := qm.livenessSessions[session.requestID]; !exists && len(qm.livenessSessions) >= maxLivenessPollSessions {
		var oldestID uint32
		var oldest *livenessPollSession
		for id, s := range qm.livenessSessions {
			if oldest == nil || s.deadline.Before(oldest.deadline) {
				oldestID, oldest = id, s
			}
		}
		if oldest != nil {
			delete(qm.livenessSessions, oldestID)
			evicted = oldest
		}
	}
	qm.livenessSessions[session.requestID] = session
	qm.livenessMu.Unlock()
	if evicted != nil {
		                                                                                 
		evicted.mu.Lock()
		evicted.closed = true
		if evicted.timer != nil {
			evicted.timer.Stop()
		}
		evicted.mu.Unlock()
	}
}

func (qm *QueryManager) deleteLivenessSession(requestID uint32, expected *livenessPollSession) {
	qm.livenessMu.Lock()
	if qm.livenessSessions != nil && qm.livenessSessions[requestID] == expected {
		delete(qm.livenessSessions, requestID)
	}
	qm.livenessMu.Unlock()
}

func (qm *QueryManager) getLivenessSession(requestID uint32) *livenessPollSession {
	qm.livenessMu.RLock()
	var session *livenessPollSession
	if qm.livenessSessions != nil {
		session = qm.livenessSessions[requestID]
	}
	qm.livenessMu.RUnlock()
	return session
}

func (qm *QueryManager) closeAllLivenessSessions() {
	qm.livenessMu.Lock()
	sessions := make([]*livenessPollSession, 0, len(qm.livenessSessions))
	for _, s := range qm.livenessSessions {
		sessions = append(sessions, s)
	}
	qm.livenessSessions = nil
	qm.livenessMu.Unlock()
	for _, s := range sessions {
		s.mu.Lock()
		s.closed = true
		if s.timer != nil {
			s.timer.Stop()
		}
		s.mu.Unlock()
	}
}

func (qm *QueryManager) handleLateLivenessChit(msg types.Message) string {
	session := qm.getLivenessSession(msg.RequestID)
	if session == nil {
		return "inactive_poll"
	}
	from := types.NodeID(msg.From)
	if !time.Now().Before(session.deadline) {
		return "inactive_poll"
	}
	if qm.livenessTracker != nil && !qm.livenessTracker.IsActive(string(from)) {
		return "inactive_responder"
	}
	if _, sampled := session.sampledSet[from]; !sampled {
		return "unsampled"
	}
	session.mu.Lock()
	closed := session.closed
	_, duplicate := session.realResponded[from]
	session.mu.Unlock()
	if closed {
		return "inactive_poll"
	}
	if duplicate {
		return "duplicate"
	}
	verifiedFrom, reject := qm.verifyPollChitMessage(msg, session.requestID, session.height, session.vrfSeed, session.seqID, session.queryNonce, session.sampledSet)
	if reject != "" {
		return reject
	}
	if qm.recordVerifiedLateLivenessReply(session.requestID, verifiedFrom, true) {
		return "late_liveness_verified"
	}
	return "inactive_poll"
}

func (qm *QueryManager) recordVerifiedLateLivenessReply(requestID uint32, from types.NodeID, emitOnline bool) bool {
	session := qm.getLivenessSession(requestID)
	if session == nil {
		return false
	}
	if _, sampled := session.sampledSet[from]; !sampled {
		return false
	}
	var (
		recorded bool
		settled  *pollLivenessSnapshot
	)
	session.mu.Lock()
	if !session.closed && time.Now().Before(session.deadline) {
		if _, duplicate := session.realResponded[from]; !duplicate {
			session.realResponded[from] = struct{}{}
			recorded = true
			if session.ready && session.pendingLocked() == 0 {
				session.closed = true
				if session.timer != nil {
					session.timer.Stop()
				}
				snap := session.snapshotLocked()
				settled = &snap
			}
		}
	}
	session.mu.Unlock()
	if recorded && emitOnline {
		qm.reportLivenessOnline(interfaces.LivenessObservationSource{Height: session.height, SeqID: session.seqID}, from)
	}
	if settled != nil {
		qm.deleteLivenessSession(session.requestID, session)
		qm.applyPollLivenessSnapshots([]pollLivenessSnapshot{*settled}, "liveness_grace")
	}
	return recorded
}

func (qm *QueryManager) recordLateLivenessSendFailure(requestID uint32, peer types.NodeID, err error) {
	session := qm.getLivenessSession(requestID)
	if session == nil {
		return
	}
	if _, sampled := session.sampledSet[peer]; !sampled {
		return
	}
	var settled *pollLivenessSnapshot
	session.mu.Lock()
	if !session.closed {
		if _, responded := session.realResponded[peer]; !responded {
			if sender.IsRemoteUnreachableSendError(err) {
				session.remoteFailed[peer] = struct{}{}
			} else {
				session.localFailed[peer] = struct{}{}
			}
			if session.ready && session.pendingLocked() == 0 {
				session.closed = true
				if session.timer != nil {
					session.timer.Stop()
				}
				snap := session.snapshotLocked()
				settled = &snap
			}
		}
	}
	session.mu.Unlock()
	if settled != nil {
		qm.deleteLivenessSession(session.requestID, session)
		qm.applyPollLivenessSnapshots([]pollLivenessSnapshot{*settled}, "liveness_grace")
	}
}

func (qm *QueryManager) finishLivenessSession(session *livenessPollSession) {
	if session == nil {
		return
	}
	var settled *pollLivenessSnapshot
	session.mu.Lock()
	if !session.closed {
		session.closed = true
		if session.timer != nil {
			session.timer.Stop()
		}
		snap := session.snapshotLocked()
		settled = &snap
	}
	session.mu.Unlock()
	if settled == nil {
		return
	}
	qm.applyPollLivenessSnapshots([]pollLivenessSnapshot{*settled}, "liveness_grace")
	qm.deleteLivenessSession(session.requestID, session)
}

func (qm *QueryManager) cleanupPollsByQueryKeys(keys []string, reason string) {
	if len(keys) == 0 {
		return
	}
	keySet := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		keySet[k] = struct{}{}
	}

	now := time.Now()
	grace := qm.livenessGrace()
	var polls []pollLivenessSnapshot
	qm.activePolls.Range(func(k, v interface{}) bool {
		p := v.(*Poll)
		if _, ok := keySet[p.queryKey]; !ok {
			return true
		}
		realResp := snapshotPollNodeSet(&p.realRespondedPeers)
		localFail := snapshotPollNodeSet(&p.localSendFailedPeers)
		remoteFail := snapshotPollNodeSet(&p.remoteSendFailedPeers)
		deadline := p.startTime.Add(grace)

		pendingCount := 0
		if reason == "success" && !p.startTime.IsZero() && now.Before(deadline) && len(realResp) > 0 {
			for _, peer := range p.sampledPeers {
				if _, ok := realResp[peer]; ok {
					continue
				}
				if _, ok := localFail[peer]; ok {
					continue
				}
				if _, ok := remoteFail[peer]; ok {
					continue
				}
				pendingCount++
			}
		}

		if pendingCount > 0 {
			sampledSet := p.sampledSet
			if len(sampledSet) == 0 {
				sampledSet = make(map[types.NodeID]struct{}, len(p.sampledPeers))
				for _, peer := range p.sampledPeers {
					sampledSet[peer] = struct{}{}
				}
			}
			session := &livenessPollSession{
				requestID:     p.requestID,
				height:        p.height,
				seqID:         p.seqID,
				vrfSeed:       p.vrfSeed,
				queryNonce:    p.queryNonce,
				sampled:       p.sampledPeers,
				sampledSet:    sampledSet,
				deadline:      deadline,
				realResponded: realResp,
				localFailed:   localFail,
				remoteFailed:  remoteFail,
			}
			                                                                         
			                                                                  
			qm.storeLivenessSession(session)
			if !qm.activePolls.CompareAndDelete(k, p) {
				qm.deleteLivenessSession(session.requestID, session)
				session.mu.Lock()
				session.closed = true
				session.mu.Unlock()
				return true
			}
			p.stopRelay()
			                                                                           
			var immediate *pollLivenessSnapshot
			session.mu.Lock()
			if !session.closed {
				for peer := range snapshotPollNodeSet(&p.realRespondedPeers) {
					session.realResponded[peer] = struct{}{}
				}
				for peer := range snapshotPollNodeSet(&p.localSendFailedPeers) {
					session.localFailed[peer] = struct{}{}
				}
				for peer := range snapshotPollNodeSet(&p.remoteSendFailedPeers) {
					session.remoteFailed[peer] = struct{}{}
				}
				session.ready = true
				if session.pendingLocked() == 0 || !time.Now().Before(session.deadline) {
					session.closed = true
					snap := session.snapshotLocked()
					immediate = &snap
				} else {
					session.timer = time.AfterFunc(time.Until(session.deadline), func() {
						qm.finishLivenessSession(session)
					})
				}
			}
			session.mu.Unlock()
			if immediate != nil {
				qm.deleteLivenessSession(session.requestID, session)
				polls = append(polls, *immediate)
			}
			return true
		}

		if qm.activePolls.CompareAndDelete(k, p) {
			p.stopRelay()
			realResp = snapshotPollNodeSet(&p.realRespondedPeers)
			localFail = snapshotPollNodeSet(&p.localSendFailedPeers)
			polls = append(polls, pollLivenessSnapshot{
				sampled:       p.sampledPeers,
				realResponded: realResp,
				localFailed:   localFail,
				source:        interfaces.LivenessObservationSource{Height: p.height, SeqID: p.seqID},
			})
		}
		return true
	})

	qm.applyPollLivenessSnapshots(polls, reason)
}

func (qm *QueryManager) applyPollLivenessSnapshots(polls []pollLivenessSnapshot, reason string) {
	if len(polls) == 0 {
		return
	}
	removed := len(polls)

	                                                                            
	                                                                             
	sort.Slice(polls, func(i, j int) bool { return polls[i].source.Compare(polls[j].source) < 0 })
	validPolls := 0
	skippedPolls := 0
	type peerObservation struct {
		source    interfaces.LivenessObservationSource
		responded bool
	}
	latest := make(map[types.NodeID]peerObservation)
	unknown := make(map[interfaces.LivenessObservationSource][]string)
	qm.pollStatsMu.Lock()
	if qm.pollStats == nil {
		qm.pollStats = make(map[types.NodeID]*peerPollRing)
	}
	for _, p := range polls {
		qm.advancePollStatsHeightLocked(p.source.Height)
		if qm.pollStatsHeight > 0 && p.source.Height < qm.pollStatsHeight-1 {
			continue
		}
		                                                                        
		                                                                      
		                                                                          
		if len(p.realResponded) == 0 {
			skippedPolls++
			for _, peer := range p.sampled {
				unknown[p.source] = append(unknown[p.source], string(peer))
			}
			continue
		}
		validPolls++
		for _, peer := range p.sampled {
			_, responded := p.realResponded[peer]
			if !responded {
				if _, localFail := p.localFailed[peer]; localFail {
					unknown[p.source] = append(unknown[p.source], string(peer))
					continue
				}
			}
			st := qm.pollStats[peer]
			if st == nil {
				st = &peerPollRing{}
				qm.pollStats[peer] = st
			}
			if st.observe(p.source, !responded) {
				latest[peer] = peerObservation{source: p.source, responded: responded}
			}
		}
	}
	type reportBatch struct{ sampled, offline []string }
	batches := make(map[interfaces.LivenessObservationSource]*reportBatch)
	reportedOffline := 0
	                                                                         
	                                                                        
	for peer, observation := range latest {
		if qm.pollStatsHeight > 0 && observation.source.Height < qm.pollStatsHeight-1 {
			continue
		}
		batch := batches[observation.source]
		if batch == nil {
			batch = &reportBatch{}
			batches[observation.source] = batch
		}
		batch.sampled = append(batch.sampled, string(peer))
		if !observation.responded && qm.pollStats[peer] != nil && qm.pollStats[peer].offlineActive {
			batch.offline = append(batch.offline, string(peer))
			reportedOffline++
		}
	}
	qm.pollStatsMu.Unlock()
	if invalidator, ok := qm.livenessReporter.(interfaces.LivenessSourcedInvalidator); ok && len(unknown) > 0 {
		unknownSources := make([]interfaces.LivenessObservationSource, 0, len(unknown))
		for source := range unknown {
			unknownSources = append(unknownSources, source)
		}
		sort.Slice(unknownSources, func(i, j int) bool { return unknownSources[i].Compare(unknownSources[j]) < 0 })
		for _, source := range unknownSources {
			peers := unknown[source]
			sort.Strings(peers)
			invalidator.InvalidateLivenessAt(source, peers)
		}
	}
	sources := make([]interfaces.LivenessObservationSource, 0, len(batches))
	for source := range batches {
		sources = append(sources, source)
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].Compare(sources[j]) < 0 })
	for _, source := range sources {
		batch := batches[source]
		sort.Strings(batch.sampled)
		sort.Strings(batch.offline)
		qm.reportLivenessObservations(source, batch.sampled, batch.offline)
	}
	if reportedOffline > 0 && qm.livenessReporter != nil {
		logs.Info("[QueryManager] Reported %d offline miner(s) after cleanup (reason=%s)", reportedOffline, reason)
	} else if removed > 0 {
		logs.Debug("[QueryManager] Cleaned %d poll(s) (reason=%s, valid=%d, skipped=%d, sampled=%d)",
			removed, reason, validPolls, skippedPolls, len(latest))
	}
}

func (qm *QueryManager) Start(ctx context.Context) {
	qm.startOnce.Do(func() {
		go qm.runQueryScheduler(ctx)
	})
}

func (qm *QueryManager) runQueryScheduler(ctx context.Context) {
	interval := qm.config.PollInterval
	if interval <= 0 {
		logs.Error("[QueryManager] invalid PollInterval %v; scheduler not started", interval)
		return
	}

	cleanupLogger := logs.SetThreadNodeContext(string(qm.nodeID))
	defer cleanupLogger()
	defer qm.closeAllLivenessSessions()
	timer := time.NewTimer(0)
	defer timer.Stop()
	var nextAttempt time.Time

	for {
		select {
		case <-timer.C:
		case <-qm.issueWake:
		case <-ctx.Done():
			return
		}

		now := time.Now()
		if !nextAttempt.IsZero() && now.Before(nextAttempt) {
			resetQueryTimer(timer, time.Until(nextAttempt))
			continue
		}

		                                                                   
		                                                                   
		                                                                       
		                                                                     
		                                                                        
		                             
		attemptStarted := now
		issued, contended := qm.issueQueryIfReadyWithStatus()
		if contended {
			jitter := time.Duration(rand.Int63n(int64(2*interval) + 1))
			nextAttempt = attemptStarted.Add(interval + jitter)
			resetQueryTimer(timer, time.Until(nextAttempt))
		} else if issued {
			nextAttempt = attemptStarted.Add(interval)
			resetQueryTimer(timer, time.Until(nextAttempt))
		} else {
			resetQueryTimer(timer, interval)
		}
	}
}

func resetQueryTimer(timer *time.Timer, delay time.Duration) {
	if delay < 0 {
		delay = 0
	}
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timer.Reset(delay)
}
