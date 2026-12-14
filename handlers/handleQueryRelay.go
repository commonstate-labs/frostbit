package handlers

import (
	"context"
	"dex/consensus"
	"dex/pb"
	"dex/types"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	relayRequesterRPS          = 10
	relayRequesterBurst        = 20
	relayTargetRPS             = 20
	relayTargetBurst           = 40
	relayLimiterCapacity       = 1024
	relayMaxConcurrentForwards = 16
	relayMaxRequestBytes       = int64(16 << 10)
)

type queryRelayHandlerState struct {
	requesterLimiter *acceptedFrontierRequesterLimiter
	targetLimiter    *acceptedFrontierRequesterLimiter
	forwardSem       chan struct{}
}

func (hm *HandlerManager) getQueryRelayState() *queryRelayHandlerState {
	hm.relayStateOnce.Do(func() {
		hm.relayState = &queryRelayHandlerState{
			requesterLimiter: newAcceptedFrontierRequesterLimiter(relayRequesterRPS, relayRequesterBurst, relayLimiterCapacity),
			targetLimiter:    newAcceptedFrontierRequesterLimiter(relayTargetRPS, relayTargetBurst, relayLimiterCapacity),
			forwardSem:       make(chan struct{}, relayMaxConcurrentForwards),
		}
	})
	return hm.relayState
}

                                                                               
                                                                               
  
                                                                             
                                                                              
                                                                      
                                                                             
                                                                                
func (hm *HandlerManager) HandleQueryRelay(w http.ResponseWriter, r *http.Request) {
	hm.Stats.RecordAPICall("HandleQueryRelay")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if hm.emergency != nil && hm.emergency.IsStopped() {
		http.Error(w, "emergency stop active", http.StatusServiceUnavailable)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, relayMaxRequestBytes+1))
	if err != nil {
		http.Error(w, "failed to read relay body", http.StatusBadRequest)
		return
	}
	if int64(len(body)) > relayMaxRequestBytes {
		http.Error(w, "relay request too large", http.StatusRequestEntityTooLarge)
		return
	}
	var env pb.QueryRelayEnvelope
	if err := pb.UnmarshalSanitize(body, &env); err != nil {
		http.Error(w, "invalid QueryRelayEnvelope proto", http.StatusBadRequest)
		return
	}
	if err := consensus.VerifyQueryRelayEnvelope(&env); err != nil {
		hm.Logger.Warn("[QueryRelay] rejected envelope: %v", err)
		http.Error(w, "invalid QueryRelayEnvelope", http.StatusUnauthorized)
		return
	}
	if hm.consensusManager == nil || hm.address == "" {
		http.Error(w, "consensus unavailable", http.StatusServiceUnavailable)
		return
	}

	switch env.Hop {
	case 1:
		hm.handleTerminalQueryRelay(w, r, &env)
	case 0:
		hm.handleForwardQueryRelay(w, r, &env)
	default:
		http.Error(w, "relay hop limit exceeded", http.StatusBadRequest)
	}
}

func (hm *HandlerManager) handleTerminalQueryRelay(w http.ResponseWriter, r *http.Request, env *pb.QueryRelayEnvelope) {
	if env.Target != hm.address || env.Sender == hm.address {
		http.Error(w, "relay target mismatch", http.StatusForbidden)
		return
	}
	if !hm.isActiveRelayPeer(env.Sender) {
		http.Error(w, "relay peer is not active", http.StatusForbidden)
		return
	}
	var (
		respBytes  []byte
		statusCode int
		errMsg     string
	)
	switch env.Kind {
	case pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY:
		respBytes, statusCode, errMsg = hm.processPullQueryBytes(r.Context(), env.Payload, true)
	case pb.QueryRelayKind_QUERY_RELAY_KIND_ACCEPTED_FRONTIER:
		respBytes, statusCode, errMsg = hm.processAcceptedFrontierBytes(env.Payload)
	default:
		http.Error(w, "unsupported relay kind", http.StatusBadRequest)
		return
	}
	if statusCode != http.StatusOK {
		if statusCode == http.StatusServiceUnavailable {
			w.Header().Set("Retry-After", "1")
		}
		http.Error(w, errMsg, statusCode)
		return
	}
	if len(respBytes) > consensus.QueryRelayMaxResponseBytes {
		http.Error(w, "relay response exceeds size bound", http.StatusBadGateway)
		return
	}
	if env.Kind == pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY {
		writeInlineChitsResponse(w, respBytes)
		return
	}
	writeAcceptedFrontierResponse(w, respBytes)
}

func (hm *HandlerManager) handleForwardQueryRelay(w http.ResponseWriter, r *http.Request, env *pb.QueryRelayEnvelope) {
	if env.Sender == hm.address || env.Target == hm.address || env.Sender == env.Target {
		http.Error(w, "invalid relay endpoints", http.StatusBadRequest)
		return
	}
	if !hm.isActiveRelayPeer(env.Sender) || !hm.isActiveRelayPeer(env.Target) {
		http.Error(w, "relay requires active sender and target", http.StatusForbidden)
		return
	}
	if err := hm.verifyInnerRelayPayload(env); err != nil {
		hm.Logger.Warn("[QueryRelay] rejected inner payload sender=%s target=%s kind=%v: %v",
			env.Sender, env.Target, env.Kind, err)
		http.Error(w, "invalid inner relay payload", http.StatusUnauthorized)
		return
	}
	if hm.senderManager == nil {
		http.Error(w, "relay forwarding unavailable", http.StatusServiceUnavailable)
		return
	}

	state := hm.getQueryRelayState()
	now := time.Now()
	if !state.requesterLimiter.allow(types.NodeID(env.Sender), now) ||
		!state.targetLimiter.allow(types.NodeID(env.Target), now) {
		http.Error(w, "relay rate limited", http.StatusTooManyRequests)
		return
	}
	select {
	case state.forwardSem <- struct{}{}:
		defer func() { <-state.forwardSem }()
	default:
		http.Error(w, "relay concurrency limit reached", http.StatusServiceUnavailable)
		return
	}

	fwd := &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion,
		ChainId: pb.GetDefaultChainID(),
		Kind:    env.Kind,
		Sender:  hm.address,
		Target:  env.Target,
		Hop:     1,
		Payload: env.Payload,
	}
	if err := hm.signQueryRelayEnvelope(fwd); err != nil {
		hm.Logger.Warn("[QueryRelay] failed to sign forward envelope: %v", err)
		http.Error(w, "relay signing unavailable", http.StatusServiceUnavailable)
		return
	}
	targetEndpoint := env.Target
	if ep, err := hm.consensusManager.ResolvePeerEndpoint(types.NodeID(env.Target)); err == nil && ep != "" {
		targetEndpoint = ep
	}
	respBytes, err := hm.senderManager.SendQueryRelay(r.Context(), targetEndpoint, fwd, consensus.QueryRelayForwardTimeout)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			http.Error(w, "relay forward timeout", http.StatusGatewayTimeout)
			return
		}
		http.Error(w, "relay forward failed", http.StatusBadGateway)
		return
	}
	if len(respBytes) > consensus.QueryRelayMaxResponseBytes {
		http.Error(w, "relay response exceeds size bound", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/x-protobuf")
	if env.Kind == pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY && len(respBytes) > 0 {
		w.Header().Set(types.HeaderInlineChits, "1")
	}
	w.WriteHeader(http.StatusOK)
	if len(respBytes) > 0 {
		_, _ = w.Write(respBytes)
	}
}

func (hm *HandlerManager) verifyInnerRelayPayload(env *pb.QueryRelayEnvelope) error {
	switch env.Kind {
	case pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY:
		var pq pb.PullQuery
		if err := pb.UnmarshalSanitize(env.Payload, &pq); err != nil {
			return fmt.Errorf("decode inner PullQuery: %w", err)
		}
		if pq.Address != env.Sender || pq.Responder != env.Target ||
			pq.ChainId != pb.GetDefaultChainID() || len(pq.Nonce) != consensus.SnowmanQueryNonceSize || len(pq.Signature) == 0 {
			return fmt.Errorf("inner PullQuery identity/chain/nonce mismatch")
		}
		if !consensus.VerifyChitSignature(pq.Address, consensus.ComputePullQueryDigest(&pq), pq.Signature) {
			return fmt.Errorf("inner PullQuery signature invalid")
		}
		return nil
	case pb.QueryRelayKind_QUERY_RELAY_KIND_ACCEPTED_FRONTIER:
		var req pb.AcceptedFrontierRequest
		if err := pb.UnmarshalSanitize(env.Payload, &req); err != nil {
			return fmt.Errorf("decode inner AcceptedFrontierRequest: %w", err)
		}
		query, err := consensus.VerifyAcceptedFrontierRequest(&req)
		if err != nil {
			return fmt.Errorf("verify inner AcceptedFrontierRequest: %w", err)
		}
		if string(query.Requester) != env.Sender {
			return fmt.Errorf("inner AcceptedFrontierRequest requester %s != envelope sender %s", query.Requester, env.Sender)
		}
		return nil
	default:
		return fmt.Errorf("unsupported relay kind %v", env.Kind)
	}
}

func (hm *HandlerManager) isActiveRelayPeer(address string) bool {
	if address == "" {
		return false
	}
	if hm.peerGate != nil && hm.peerGate.livenessTracker != nil {
		return hm.peerGate.livenessTracker.IsActive(address)
	}
	if hm.dbManager != nil {
		acc, err := hm.dbManager.GetAccount(address)
		return err == nil && acc != nil && acc.IsMiner
	}
	return hm.verifyNodeIdentity(address, nil)
}

func (hm *HandlerManager) signQueryRelayEnvelope(env *pb.QueryRelayEnvelope) error {
	if hm.keyMgr != nil {
		return consensus.SignQueryRelayEnvelope(env, hm.keyMgr)
	}
	if hm.consensusManager != nil {
		return hm.consensusManager.SignQueryRelay(env)
	}
	return fmt.Errorf("no query relay signer configured")
}
