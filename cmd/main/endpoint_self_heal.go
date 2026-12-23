package main

import (
	"context"
	"dex/assetid"
	"dex/consensus"
	"dex/db"
	"dex/interfaces"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/sender"
	"dex/servicepeer"
	"dex/txpool"
	"dex/txverify"
	"dex/types"
	"dex/utils"
	"fmt"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
)

const (
	endpointHealCheckInterval        = 5 * time.Second
	endpointHealStableChecksRequired = 2                                      
	endpointHealClaimRenewInterval   = 5 * time.Minute
	endpointHealClaimTimeout         = 3 * time.Second
	endpointHealMinerInfoCooldown    = 60 * time.Second
	endpointHealMinerInfoCooldownBlk = uint64(20)
)

                                                                                 
                                                                             
                                                                       
                                                                 
                                                                      
                                                                          
                                                                             
                                                                                   
type EndpointSelfHealWatcher struct {
	chainID         uint64
	address         string
	port            string
	advertiseAddr   string
	autoUpdateChain bool
	allowLoopback   bool

	keyMgr           *utils.KeyManager
	txSigner         txverify.AccountTxSigner
	dbManager        *db.Manager
	senderManager    *sender.SenderManager
	consensusManager *consensus.ConsensusNodeManager
	txPool           *txpool.TxPool
	livenessTracker  interfaces.LivenessTracker
	logger           logs.Logger

	                                                  
	getAccount     func(string) (*pb.Account, error)
	getFBBalance   func(string) (*big.Int, error)
	getTipHeight   func() uint64
	activePeers    func() []string
	sendClaim      func(ctx context.Context, peer string, claim *pb.MinerEndpointClaim) error
	submitAndBcast func(tx *pb.AnyTx) error
	nowFn          func() time.Time

	mu                 sync.Mutex
	observedByPeer     map[string]string                                     
	candidateEndpoint  string
	stableCount        int
	claimSeq           uint64
	lastClaimSentAt    time.Time
	lastClaimEndpoint  string
	lastMinerInfoAt    time.Time
	lastMinerInfoBlk   uint64
	hasSubmittedTx     bool
}

func newEndpointSelfHealWatcher(
	chainID uint64,
	node *NodeInstance,
	liveness interfaces.LivenessTracker,
	autoUpdateChain bool,
) *EndpointSelfHealWatcher {
	txSigner := node.TxSigner
	if txSigner == nil && node.KeyManager != nil {
		txSigner = txverify.NewSecp256k1TxSigner(node.KeyManager)
	}
	w := &EndpointSelfHealWatcher{
		chainID:          chainID,
		address:          node.Address,
		port:             node.Port,
		advertiseAddr:    strings.TrimSpace(node.AdvertiseAddr),
		autoUpdateChain:  autoUpdateChain,
		keyMgr:           node.KeyManager,
		txSigner:         txSigner,
		dbManager:        node.DBManager,
		senderManager:    node.SenderManager,
		consensusManager: node.ConsensusManager,
		txPool:           node.TxPool,
		livenessTracker:  liveness,
		logger:           node.Logger,
		observedByPeer:   make(map[string]string),
		claimSeq:         uint64(time.Now().UnixNano()),
		nowFn:            time.Now,
	}
	w.getAccount = func(addr string) (*pb.Account, error) {
		if w.dbManager == nil {
			return nil, fmt.Errorf("db manager unavailable")
		}
		return w.dbManager.GetAccount(addr)
	}
	w.getFBBalance = func(addr string) (*big.Int, error) {
		if w.dbManager == nil {
			return big.NewInt(0), nil
		}
		raw, err := w.dbManager.Get(keys.KeyBalance(addr, assetid.FB))
		if err != nil || len(raw) == 0 {
			return big.NewInt(0), nil
		}
		var rec pb.TokenBalanceRecord
		if err := proto.Unmarshal(raw, &rec); err != nil || rec.Balance == nil || rec.Balance.Balance == "" {
			return big.NewInt(0), nil
		}
		bal, ok := new(big.Int).SetString(rec.Balance.Balance, 10)
		if !ok {
			return big.NewInt(0), nil
		}
		return bal, nil
	}
	w.getTipHeight = func() uint64 {
		if w.consensusManager == nil {
			return 0
		}
		_, h := w.consensusManager.GetLastAccepted()
		return h
	}
	w.activePeers = func() []string {
		if w.livenessTracker != nil {
			all := w.livenessTracker.GetActiveMiners()
			out := make([]string, 0, len(all))
			for _, p := range all {
				if p != "" && p != w.address && w.livenessTracker.IsActive(p) {
					out = append(out, p)
				}
			}
			return out
		}
		if w.consensusManager != nil && w.consensusManager.Transport != nil {
			raw := w.consensusManager.Transport.GetAllPeers(types.NodeID(w.address))
			out := make([]string, 0, len(raw))
			for _, p := range raw {
				if string(p) != "" && string(p) != w.address {
					out = append(out, string(p))
				}
			}
			return out
		}
		return nil
	}
	w.sendClaim = func(ctx context.Context, peer string, claim *pb.MinerEndpointClaim) error {
		if w.senderManager == nil {
			return fmt.Errorf("sender manager unavailable")
		}
		target := peer
		if w.consensusManager != nil {
			if ep, err := w.consensusManager.ResolvePeerEndpoint(types.NodeID(peer)); err == nil && ep != "" {
				target = ep
			}
		}
		return w.senderManager.SendMinerEndpointClaim(ctx, target, claim, endpointHealClaimTimeout)
	}
	w.submitAndBcast = func(tx *pb.AnyTx) error {
		if w.txPool == nil {
			return fmt.Errorf("txpool unavailable")
		}
		if err := w.txPool.SubmitTx(tx, "127.0.0.1", nil); err != nil {
			return err
		}
		if w.senderManager != nil {
			w.senderManager.BroadcastTx(tx)
		}
		return nil
	}
	return w
}

                                                                                      
func (w *EndpointSelfHealWatcher) ObservePeerReport(peer types.NodeID, observedIP string) {
	if w == nil || peer == "" || string(peer) == w.address || observedIP == "" {
		return
	}
	if w.livenessTracker != nil && !w.livenessTracker.IsActive(string(peer)) {
		return
	}
	ip := net.ParseIP(strings.TrimSpace(observedIP))
	if ip == nil {
		return
	}
	if !w.allowLoopback {
		if _, err := servicepeer.CanonicalPublicEndpoint(net.JoinHostPort(ip.String(), "1")); err != nil {
			return
		}
	}
	w.mu.Lock()
	if w.observedByPeer == nil {
		w.observedByPeer = make(map[string]string)
	}
	w.observedByPeer[string(peer)] = ip.String()
	w.mu.Unlock()
}

                                                                      
func (w *EndpointSelfHealWatcher) Start(ctx context.Context) {
	if w == nil || ctx == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(endpointHealCheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.Tick(ctx)
			}
		}
	}()
}

                                                                              
func (w *EndpointSelfHealWatcher) Tick(ctx context.Context) (claimsAccepted int, submittedTx bool) {
	if w == nil || w.keyMgr == nil || !w.keyMgr.HasPrivateKey() || w.getAccount == nil {
		return 0, false
	}
	acc, err := w.getAccount(w.address)
	if err != nil || acc == nil || !acc.IsMiner {
		return 0, false
	}
	if w.livenessTracker != nil && !w.livenessTracker.IsActiveOrProbation(w.address) {
		return 0, false
	}
	chainEndpoint := strings.TrimSpace(acc.Ip)
	candidate := w.resolveCandidateEndpoint()
	if candidate == "" || candidate == chainEndpoint {
		w.mu.Lock()
		w.candidateEndpoint = ""
		w.stableCount = 0
		w.mu.Unlock()
		return 0, false
	}

	now := w.nowFn()
	w.mu.Lock()
	if w.candidateEndpoint == candidate {
		w.stableCount++
	} else {
		w.candidateEndpoint = candidate
		w.stableCount = 1
	}
	stable := w.stableCount
	needClaim := stable >= endpointHealStableChecksRequired &&
		(w.lastClaimEndpoint != candidate || now.Sub(w.lastClaimSentAt) >= endpointHealClaimRenewInterval)
	if !needClaim {
		w.mu.Unlock()
		return 0, false
	}
	w.claimSeq++
	seq := w.claimSeq
	w.lastClaimEndpoint = candidate
	w.lastClaimSentAt = now
	w.mu.Unlock()

	claim := &pb.MinerEndpointClaim{
		Version:       sender.MinerEndpointProtocolVersion,
		ChainId:       w.chainID,
		MinerAddress:  w.address,
		ChainEndpoint: chainEndpoint,
		NewEndpoint:   candidate,
		Sequence:      seq,
	}
	sig, err := w.keyMgr.Sign(sender.ComputeMinerEndpointClaimDigest(claim))
	if err != nil {
		return 0, false
	}
	claim.Signature = sig

	peers := w.activePeers()
	if len(peers) == 0 {
		return 0, false
	}
	var wg sync.WaitGroup
	var acceptedMu sync.Mutex
	sem := make(chan struct{}, 8)
	for _, peer := range peers {
		peer := peer
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if err := w.sendClaim(ctx, peer, claim); err == nil {
				acceptedMu.Lock()
				claimsAccepted++
				acceptedMu.Unlock()
			}
		}()
	}
	wg.Wait()

	if claimsAccepted > 0 && w.logger != nil {
		w.logger.Info("[EndpointHeal] broadcast endpoint claim old=%s new=%s accepted=%d/%d",
			chainEndpoint, candidate, claimsAccepted, len(peers))
	}

	                                                                        
	                                                                        
	                                       
	if !w.autoUpdateChain || claimsAccepted == 0 || isHostnameEndpoint(chainEndpoint) {
		return claimsAccepted, false
	}

	tipHeight := w.getTipHeight()
	w.mu.Lock()
	inCooldown := w.hasSubmittedTx &&
		(now.Sub(w.lastMinerInfoAt) < endpointHealMinerInfoCooldown ||
			(tipHeight >= w.lastMinerInfoBlk && tipHeight-w.lastMinerInfoBlk < endpointHealMinerInfoCooldownBlk))
	w.mu.Unlock()
	if inCooldown {
		return claimsAccepted, false
	}
	if w.getFBBalance != nil {
		bal, balErr := w.getFBBalance(w.address)
		if balErr != nil || bal == nil || bal.Cmp(big.NewInt(protocol.MinRuntimeFeeRaw)) < 0 {
			return claimsAccepted, false
		}
	}

	txSigner := w.txSigner
	if txSigner == nil {
		txSigner = txverify.NewSecp256k1TxSigner(w.keyMgr)
	}
	tx, err := buildEndpointMinerInfoTxWithSigner(w.chainID, w.address, acc, candidate, txSigner)
	if err != nil {
		if w.logger != nil {
			w.logger.Warn("[EndpointHeal] build MinerInfoTx failed: %v", err)
		}
		return claimsAccepted, false
	}
	if err := w.submitAndBcast(tx); err != nil {
		if w.logger != nil {
			w.logger.Warn("[EndpointHeal] submit MinerInfoTx failed: %v", err)
		}
		return claimsAccepted, false
	}
	w.mu.Lock()
	w.hasSubmittedTx = true
	w.lastMinerInfoAt = now
	w.lastMinerInfoBlk = tipHeight
	w.mu.Unlock()
	if w.logger != nil {
		w.logger.Info("[EndpointHeal] submitted auto MinerInfoTx endpoint=%s nonce=%d", candidate, acc.Nonce)
	}
	return claimsAccepted, true
}

func (w *EndpointSelfHealWatcher) resolveCandidateEndpoint() string {
	                                                                   
	if w.advertiseAddr != "" {
		if ep, err := servicepeer.CanonicalPublicEndpoint(w.advertiseAddr); err == nil {
			return ep
		}
		if w.allowLoopback {
			if host, port, err := net.SplitHostPort(w.advertiseAddr); err == nil && net.ParseIP(host) != nil && port != "" {
				return net.JoinHostPort(net.ParseIP(host).String(), port)
			}
		}
	}
	                                                                                  
	if w.port == "" {
		return ""
	}
	peers := w.activePeers()
	activeSet := make(map[string]struct{}, len(peers))
	for _, p := range peers {
		activeSet[p] = struct{}{}
	}
	quorum := min(3, len(activeSet)/2+1)
	if quorum < 1 {
		quorum = 1
	}

	w.mu.Lock()
	counts := make(map[string]int, len(w.observedByPeer))
	for peer, ip := range w.observedByPeer {
		if len(activeSet) > 0 {
			if _, ok := activeSet[peer]; !ok {
				continue
			}
		}
		counts[ip]++
	}
	w.mu.Unlock()

	bestIP := ""
	bestCount := 0
	for ip, cnt := range counts {
		if cnt > bestCount || (cnt == bestCount && ip < bestIP) {
			bestIP, bestCount = ip, cnt
		}
	}
	if bestIP == "" || bestCount < quorum {
		return ""
	}
	cand := net.JoinHostPort(bestIP, w.port)
	if !w.allowLoopback {
		if ep, err := servicepeer.CanonicalPublicEndpoint(cand); err == nil {
			return ep
		}
		return ""
	}
	return cand
}

func isHostnameEndpoint(endpoint string) bool {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		return false
	}
	host := ep
	if h, _, err := net.SplitHostPort(ep); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return host != "" && net.ParseIP(host) == nil
}

func buildEndpointMinerInfoTx(chainID uint64, account *pb.Account, newEndpoint string, keyMgr *utils.KeyManager) (*pb.AnyTx, error) {
	if keyMgr == nil || !keyMgr.HasPrivateKey() {
		return nil, fmt.Errorf("missing MinerInfoTx dependencies")
	}
	return buildEndpointMinerInfoTxWithSigner(chainID, keyMgr.GetAddress(), account, newEndpoint, txverify.NewSecp256k1TxSigner(keyMgr))
}

func buildEndpointMinerInfoTxWithSigner(chainID uint64, address string, account *pb.Account, newEndpoint string, txSigner txverify.AccountTxSigner) (*pb.AnyTx, error) {
	if chainID == 0 || account == nil || newEndpoint == "" || txSigner == nil {
		return nil, fmt.Errorf("missing MinerInfoTx dependencies")
	}
	if address == "" {
		address = txSigner.Address()
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_MinerInfoTx{MinerInfoTx: &pb.MinerInfoTx{
		Base: &pb.BaseMessage{
			FromAddress: address,
			Nonce:       account.Nonce,
			Fee:         strconv.FormatInt(protocol.MinRuntimeFeeRaw, 10),
			ChainId:     chainID,
		},
		Endpoint: newEndpoint,
	}}}
	if _, err := txSigner.SignAnyTx(tx); err != nil {
		return nil, fmt.Errorf("sign endpoint MinerInfoTx: %w", err)
	}
	return tx, nil
}
