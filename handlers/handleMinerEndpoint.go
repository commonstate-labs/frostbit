package handlers

import (
	"bytes"
	"crypto/rand"
	"dex/consensus"
	"dex/pb"
	"dex/sender"
	"dex/servicepeer"
	"dex/types"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
)

const (
	minerEndpointMaxBodyBytes          = int64(4 << 10)
	minerEndpointClaimIPRatePerSecond  = 0.2
	minerEndpointClaimIPBurst          = 2
	minerEndpointClaimIPCapacity       = 1024
	minerEndpointMinerCooldown         = 30 * time.Second
	minerEndpointMaxConcurrentProbes   = 4
	minerEndpointOldProbeTimeout       = 500 * time.Millisecond
	minerEndpointReverseChallengeTime  = 2 * time.Second
	minerEndpointCooldownMapMaxEntries = 1024
)

type minerEndpointHandlerState struct {
	claimIPLimiter *acceptedFrontierRequesterLimiter
	probeSem       chan struct{}
	cooldownMu     sync.Mutex
	lastClaimAt    map[string]time.Time
	cooldown       time.Duration
}

func (hm *HandlerManager) getMinerEndpointState() *minerEndpointHandlerState {
	hm.endpointHealOnce.Do(func() {
		hm.endpointHeal = &minerEndpointHandlerState{
			claimIPLimiter: newAcceptedFrontierRequesterLimiter(minerEndpointClaimIPRatePerSecond, minerEndpointClaimIPBurst, minerEndpointClaimIPCapacity),
			probeSem:       make(chan struct{}, minerEndpointMaxConcurrentProbes),
			lastClaimAt:    make(map[string]time.Time),
			cooldown:       minerEndpointMinerCooldown,
		}
	})
	return hm.endpointHeal
}

func (s *minerEndpointHandlerState) checkAndStampMinerCooldown(address string, now time.Time) bool {
	s.cooldownMu.Lock()
	defer s.cooldownMu.Unlock()
	cd := s.cooldown
	if cd <= 0 {
		cd = minerEndpointMinerCooldown
	}
	if last, ok := s.lastClaimAt[address]; ok && now.Sub(last) < cd {
		return false
	}
	if len(s.lastClaimAt) >= minerEndpointCooldownMapMaxEntries {
		for k, ts := range s.lastClaimAt {
			if now.Sub(ts) >= cd {
				delete(s.lastClaimAt, k)
			}
		}
		if len(s.lastClaimAt) >= minerEndpointCooldownMapMaxEntries {
			for k := range s.lastClaimAt {
				delete(s.lastClaimAt, k)
				break
			}
		}
	}
	s.lastClaimAt[address] = now
	return true
}

func canonicalEndpointForClaim(raw string, allowLoopback bool) (string, string, error) {
	if ep, err := servicepeer.CanonicalPublicEndpoint(raw); err == nil {
		host, _, _ := net.SplitHostPort(ep)
		return ep, host, nil
	} else if !allowLoopback {
		return "", "", err
	}
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(raw))
	if err != nil {
		return "", "", fmt.Errorf("invalid endpoint")
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return "", "", servicepeer.ErrInvalidEndpoint
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", "", servicepeer.ErrInvalidEndpoint
	}
	canon := net.JoinHostPort(ip.String(), strconv.Itoa(port))
	return canon, ip.String(), nil
}

                                                                              
                                                                        
func (hm *HandlerManager) HandleMinerEndpointClaim(w http.ResponseWriter, r *http.Request) {
	hm.Stats.RecordAPICall("HandleMinerEndpointClaim")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if hm.emergency != nil && hm.emergency.IsStopped() {
		http.Error(w, "emergency stop active", http.StatusServiceUnavailable)
		return
	}
	reqIP := extractIP(r)
	state := hm.getMinerEndpointState()
	now := time.Now()
	if reqIP != "" && !state.claimIPLimiter.allow(types.NodeID(reqIP), now) {
		http.Error(w, "endpoint claim rate limited", http.StatusTooManyRequests)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, minerEndpointMaxBodyBytes+1))
	if err != nil {
		http.Error(w, "failed to read claim body", http.StatusBadRequest)
		return
	}
	if int64(len(body)) > minerEndpointMaxBodyBytes {
		http.Error(w, "claim request too large", http.StatusRequestEntityTooLarge)
		return
	}

	recordInvalid := func() {
		if hm.peerGate != nil && reqIP != "" {
			hm.peerGate.recordFailure(reqIP)
		}
	}

	                                        
	var claim pb.MinerEndpointClaim
	if err := pb.UnmarshalSanitize(body, &claim); err != nil {
		recordInvalid()
		http.Error(w, "invalid MinerEndpointClaim proto", http.StatusBadRequest)
		return
	}
	if claim.Version != sender.MinerEndpointProtocolVersion ||
		claim.ChainId != pb.GetDefaultChainID() ||
		claim.MinerAddress == "" || claim.MinerAddress == hm.address ||
		claim.Sequence == 0 || len(claim.Signature) == 0 {
		recordInvalid()
		http.Error(w, "invalid MinerEndpointClaim fields", http.StatusUnauthorized)
		return
	}

	                                                                                             
	if !hm.verifyNodeIdentity(claim.MinerAddress, nil) ||
		!consensus.VerifyChitSignature(claim.MinerAddress, sender.ComputeMinerEndpointClaimDigest(&claim), claim.Signature) {
		recordInvalid()
		hm.Logger.Warn("[EndpointHeal] rejected invalid claim signature addr=%s ip=%s", claim.MinerAddress, reqIP)
		http.Error(w, "invalid claim signature", http.StatusUnauthorized)
		return
	}

	if hm.dbManager == nil || hm.senderManager == nil || hm.endpointOverrides == nil || hm.address == "" {
		http.Error(w, "endpoint self-heal unavailable", http.StatusServiceUnavailable)
		return
	}

	                                                                                
	acc, err := hm.dbManager.GetAccount(claim.MinerAddress)
	if err != nil || acc == nil {
		http.Error(w, "unknown miner account", http.StatusForbidden)
		return
	}
	eligible := acc.IsMiner
	if hm.peerGate != nil {
		eligible = hm.peerGate.isMiner(claim.MinerAddress) || hm.peerGate.isPendingTransitionParticipant(claim.MinerAddress)
	}
	if !eligible {
		http.Error(w, "address is not an active/probation miner", http.StatusForbidden)
		return
	}
	chainEndpoint := strings.TrimSpace(acc.Ip)
	if strings.TrimSpace(claim.ChainEndpoint) != chainEndpoint {
		http.Error(w, "claim chain_endpoint does not match on-chain account.Ip", http.StatusConflict)
		return
	}

	                                                                                       
	newEndpoint, newHost, err := canonicalEndpointForClaim(claim.NewEndpoint, hm.allowLoopbackEndpointHeal)
	if err != nil || newEndpoint == chainEndpoint {
		http.Error(w, "invalid or unchanged new_endpoint", http.StatusBadRequest)
		return
	}
	if !hm.allowLoopbackEndpointHeal {
		actualIP := net.ParseIP(reqIP)
		claimedIP := net.ParseIP(newHost)
		if actualIP == nil || claimedIP == nil || !actualIP.Equal(claimedIP) {
			hm.Logger.Warn("[EndpointHeal] rejected source mismatch addr=%s remote=%s claimed=%s", claim.MinerAddress, reqIP, newHost)
			http.Error(w, "claim source IP does not match new_endpoint", http.StatusForbidden)
			return
		}
	}

	                                                                                                 
	if claim.Sequence <= hm.endpointOverrides.LastSequence(claim.MinerAddress) {
		http.Error(w, "stale claim sequence", http.StatusConflict)
		return
	}
	if !state.checkAndStampMinerCooldown(claim.MinerAddress, now) {
		http.Error(w, "miner endpoint claim cooldown active", http.StatusTooManyRequests)
		return
	}
	select {
	case state.probeSem <- struct{}{}:
		defer func() { <-state.probeSem }()
	default:
		http.Error(w, "endpoint probe concurrency limit reached", http.StatusServiceUnavailable)
		return
	}

	                                                                                                       
	if chainEndpoint != "" {
		if oldResp, probeErr := hm.senderManager.ProbeHeightEndpoint(r.Context(), chainEndpoint, minerEndpointOldProbeTimeout); probeErr == nil && oldResp != nil && oldResp.Address == claim.MinerAddress {
			hm.Logger.Warn("[EndpointHeal] refused override for %s: old endpoint %s is still alive", claim.MinerAddress, chainEndpoint)
			http.Error(w, "old chain endpoint is still reachable", http.StatusConflict)
			return
		}
	}

	                                                                     
	nonce := make([]byte, sender.MinerEndpointChallengeNonceSize)
	if _, err := rand.Read(nonce); err != nil {
		http.Error(w, "challenge nonce generation failed", http.StatusInternalServerError)
		return
	}
	ch := &pb.MinerEndpointChallenge{
		Version:        sender.MinerEndpointProtocolVersion,
		ChainId:        pb.GetDefaultChainID(),
		Challenger:     hm.address,
		MinerAddress:   claim.MinerAddress,
		TargetEndpoint: newEndpoint,
		Sequence:       claim.Sequence,
		Nonce:          nonce,
	}
	if err := hm.signMinerEndpointDigest(sender.ComputeMinerEndpointChallengeDigest(ch), &ch.Signature); err != nil {
		http.Error(w, "challenge signing unavailable", http.StatusServiceUnavailable)
		return
	}
	resp, err := hm.senderManager.SendMinerEndpointChallenge(r.Context(), newEndpoint, ch, minerEndpointReverseChallengeTime)
	if err != nil || resp == nil {
		hm.Logger.Debug("[EndpointHeal] reverse challenge failed addr=%s new=%s: %v", claim.MinerAddress, newEndpoint, err)
		http.Error(w, "reverse reachability challenge failed", http.StatusUnprocessableEntity)
		return
	}
	if resp.Version != sender.MinerEndpointProtocolVersion ||
		resp.ChainId != pb.GetDefaultChainID() ||
		resp.Challenger != hm.address ||
		resp.MinerAddress != claim.MinerAddress ||
		resp.TargetEndpoint != newEndpoint ||
		resp.Sequence != claim.Sequence ||
		!bytes.Equal(resp.Nonce, nonce) ||
		len(resp.Signature) == 0 ||
		!consensus.VerifyChitSignature(claim.MinerAddress, sender.ComputeMinerEndpointChallengeResponseDigest(ch, resp), resp.Signature) {
		hm.Logger.Warn("[EndpointHeal] invalid reverse challenge response addr=%s new=%s", claim.MinerAddress, newEndpoint)
		http.Error(w, "invalid reverse challenge response", http.StatusUnprocessableEntity)
		return
	}

	if !hm.endpointOverrides.Apply(claim.MinerAddress, chainEndpoint, newEndpoint, claim.Sequence, time.Now()) {
		http.Error(w, "stale claim sequence", http.StatusConflict)
		return
	}
	if hm.peerGate != nil {
		hm.peerGate.OnMinerEndpointOverride(claim.MinerAddress, newHost)
	}
	hm.senderManager.ClearEndpointHealth(newEndpoint)
	hm.Logger.Info("[EndpointHeal] accepted verified endpoint override addr=%s old=%s new=%s seq=%d",
		claim.MinerAddress, chainEndpoint, newEndpoint, claim.Sequence)
	w.WriteHeader(http.StatusOK)
}

                                                                             
                                                                         
func (hm *HandlerManager) HandleMinerEndpointChallenge(w http.ResponseWriter, r *http.Request) {
	hm.Stats.RecordAPICall("HandleMinerEndpointChallenge")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if hm.emergency != nil && hm.emergency.IsStopped() {
		http.Error(w, "emergency stop active", http.StatusServiceUnavailable)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, minerEndpointMaxBodyBytes+1))
	if err != nil {
		http.Error(w, "failed to read challenge body", http.StatusBadRequest)
		return
	}
	if int64(len(body)) > minerEndpointMaxBodyBytes {
		http.Error(w, "challenge request too large", http.StatusRequestEntityTooLarge)
		return
	}
	var ch pb.MinerEndpointChallenge
	if err := pb.UnmarshalSanitize(body, &ch); err != nil {
		http.Error(w, "invalid MinerEndpointChallenge proto", http.StatusBadRequest)
		return
	}
	if ch.Version != sender.MinerEndpointProtocolVersion ||
		ch.ChainId != pb.GetDefaultChainID() ||
		ch.MinerAddress != hm.address ||
		ch.Challenger == "" || ch.Challenger == hm.address ||
		ch.Sequence == 0 ||
		len(ch.Nonce) != sender.MinerEndpointChallengeNonceSize ||
		len(ch.Signature) == 0 {
		http.Error(w, "invalid MinerEndpointChallenge fields", http.StatusUnauthorized)
		return
	}
	if !hm.verifyNodeIdentity(ch.Challenger, nil) ||
		!consensus.VerifyChitSignature(ch.Challenger, sender.ComputeMinerEndpointChallengeDigest(&ch), ch.Signature) {
		http.Error(w, "invalid challenger signature", http.StatusUnauthorized)
		return
	}

	resp := &pb.MinerEndpointChallengeResponse{
		Version:        sender.MinerEndpointProtocolVersion,
		ChainId:        pb.GetDefaultChainID(),
		Challenger:     ch.Challenger,
		MinerAddress:   hm.address,
		TargetEndpoint: ch.TargetEndpoint,
		Sequence:       ch.Sequence,
		Nonce:          append([]byte(nil), ch.Nonce...),
	}
	if err := hm.signMinerEndpointDigest(sender.ComputeMinerEndpointChallengeResponseDigest(&ch, resp), &resp.Signature); err != nil {
		http.Error(w, "challenge response signing unavailable", http.StatusServiceUnavailable)
		return
	}
	encoded, err := proto.Marshal(resp)
	if err != nil {
		http.Error(w, "marshal challenge response failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(encoded)
}

func (hm *HandlerManager) signMinerEndpointDigest(digest []byte, out *[]byte) error {
	if hm.keyMgr == nil || !hm.keyMgr.HasPrivateKey() {
		return fmt.Errorf("local key manager unavailable")
	}
	sig, err := hm.keyMgr.Sign(digest)
	if err != nil {
		return err
	}
	*out = sig
	return nil
}
