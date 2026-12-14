package handlers

import (
	"bytes"
	"context"
	"dex/config"
	"dex/consensus"
	"dex/db"
	"dex/logs"
	"dex/pb"
	"dex/sender"
	"dex/stats"
	"dex/types"
	"dex/utils"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

                                                                            
                                                                             
              
                                                                                 
                                                                              
                                                                              
                                                                                   
                                                                          
                                                                         
                                                                          
                                                                           
func TestMainnet51025FaultToleranceEndToEnd(t *testing.T) {
	oldChain := pb.GetDefaultChainID()
	pb.SetDefaultChainID(51025)
	consensus.ClearNodePublicKeys()
	consensus.SetNodePublicKeyResolver(nil)
	t.Cleanup(func() {
		pb.SetDefaultChainID(oldChain)
		consensus.ClearNodePublicKeys()
		consensus.SetNodePublicKeyResolver(nil)
	})

	const numNodes = 8
	nodeKeys := make([]*utils.KeyManager, numNodes)
	nodeAddrs := make([]string, numNodes)
	activeMap := make(map[string]bool, numNodes)
	for i := 0; i < numNodes; i++ {
		km := newConsensusQueryTestKey(t)
		nodeKeys[i] = km
		nodeAddrs[i] = km.GetAddress()
		activeMap[nodeAddrs[i]] = true
		consensus.RegisterNodePublicKey(types.NodeID(nodeAddrs[i]), km.PublicKeyBytes())
	}
	liveness := &staticRelayLiveness{active: activeMap}
	cfg := config.DefaultConfig()
	logger := logs.NewNodeLogger("e2e-51025", 0)

	                                                                                       
	                                                                 
	type liveNode struct {
		addr      string
		key       *utils.KeyManager
		dbMgr     *db.Manager
		cm        *consensus.ConsensusNodeManager
		sm        *sender.SenderManager
		hm        *HandlerManager
		overrides *sender.MinerEndpointOverrideStore
		srv       *httptest.Server
		endpoint  string
		chitsSent atomic.Int32
	}
	nodes := make([]*liveNode, 6)
	for i := 0; i < 6; i++ {
		dbMgr, err := db.NewManager(t.TempDir(), logger)
		if err != nil {
			t.Fatal(err)
		}
		dbMgr.InitWriteQueue(100, 10*time.Millisecond)
		t.Cleanup(func() { dbMgr.Close() })

		sm := sender.NewSenderManager(dbMgr, nodeAddrs[i], "", nil, i, logger, cfg)
		overrides := sender.NewMinerEndpointOverrideStore()
		sm.SetMinerEndpointOverrides(overrides)
		t.Cleanup(func() { sm.Stop() })

		cm, err := consensus.InitConsensusManager(types.NodeID(nodeAddrs[i]), dbMgr, consensus.DefaultConfig(), sm, nil, logger, cfg)
		if err != nil {
			t.Fatal(err)
		}
		cm.SetLocalIdentity(nodeKeys[i], nodeAddrs[i])
		cm.SetLivenessTracker(liveness)
		cm.SetMinerEndpointOverrides(overrides)
		t.Cleanup(func() { cm.Stop() })

		pg := newTestPeerGate(t)
		pg.SetDeps(liveness, dbMgr)
		pg.SetMinerEndpointOverrides(overrides)

		hm := &HandlerManager{
			address:                   nodeAddrs[i],
			dbManager:                 dbMgr,
			consensusManager:          cm,
			senderManager:             sm,
			peerGate:                  pg,
			keyMgr:                    nodeKeys[i],
			Stats:                     stats.NewStats(),
			Logger:                    logger,
			allowLoopbackEndpointHeal: true,
		}
		hm.SetMinerEndpointOverrides(overrides)
		hm.getMinerEndpointState().claimIPLimiter = newAcceptedFrontierRequesterLimiter(100, 100, 1024)
		hm.getMinerEndpointState().cooldown = time.Nanosecond

		mux := http.NewServeMux()
		mux.HandleFunc("/pullquery", hm.HandlePullQuery)
		mux.HandleFunc("/acceptedfrontier", hm.HandleAcceptedFrontier)
		mux.HandleFunc("/relay/query", hm.HandleQueryRelay)
		mux.HandleFunc("/heightquery", hm.HandleHeightQuery)
		mux.HandleFunc("/miner/endpoint/claim", hm.HandleMinerEndpointClaim)
		mux.HandleFunc("/miner/endpoint/challenge", hm.HandleMinerEndpointChallenge)
		srv := httptest.NewTLSServer(mux)
		t.Cleanup(srv.Close)

		nodes[i] = &liveNode{
			addr:      nodeAddrs[i],
			key:       nodeKeys[i],
			dbMgr:     dbMgr,
			cm:        cm,
			sm:        sm,
			hm:        hm,
			overrides: overrides,
			srv:       srv,
			endpoint:  strings.TrimPrefix(srv.URL, "https://"),
		}
	}

	                                                                                           
	sharedTransport := nodes[0].srv.Client().Transport.(*http.Transport).Clone()
	sharedClient := &http.Client{Transport: sharedTransport, Timeout: 3 * time.Second}
	for _, n := range nodes {
		n.sm.SetHTTPClient(sharedClient)
		for j := 0; j < numNodes; j++ {
			ep := fmt.Sprintf("127.0.0.1:%d", 65000+j)                                          
			if j < len(nodes) {
				ep = nodes[j].endpoint
				n.sm.SetMinerIP(nodeAddrs[j], ep)
			}
			if err := n.dbMgr.SaveAccount(&pb.Account{
				Address: nodeAddrs[j], IsMiner: true, Ip: ep,
				PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
					int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): nodeKeys[j].PublicKeyBytes(),
				}},
			}); err != nil {
				t.Fatal(err)
			}
		}
		_ = n.dbMgr.ForceFlush()
	}

	makeSignedPull := func(fromIdx, toIdx int, reqID uint32, nonceByte byte) *pb.PullQuery {
		pq := &pb.PullQuery{
			RequestId:       reqID,
			Address:         nodeAddrs[fromIdx],
			Responder:       nodeAddrs[toIdx],
			ChainId:         pb.GetDefaultChainID(),
			BlockId:         "genesis",
			RequestedHeight: 0,
			VrfSeed:         []byte("vrf-51025"),
			SeqId:           1,
			Nonce:           bytes.Repeat([]byte{nonceByte}, consensus.SnowmanQueryNonceSize),
		}
		sig, err := nodeKeys[fromIdx].Sign(consensus.ComputePullQueryDigest(pq))
		if err != nil {
			t.Fatal(err)
		}
		pq.Signature = sig
		return pq
	}

	                                                                                            
	                                                                     
	                                                                                   
	                                                                                      
	directInlineVotes := 1                   
	for _, targetIdx := range []int{0, 1, 2, 3, 5} {
		pq := makeSignedPull(4, targetIdx, 1001, 0xA1)
		raw, _ := proto.Marshal(pq)
		req, _ := http.NewRequest(http.MethodPost, nodes[targetIdx].srv.URL+"/pullquery", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/x-protobuf")
		req.Header.Set(types.HeaderInlineChits, "1")
		resp, err := sharedClient.Do(req)
		if err != nil {
			t.Fatalf("Scenario A pull n4->n%d failed: %v", targetIdx, err)
		}
		var chits pb.Chits
		buf := new(bytes.Buffer)
		_, _ = buf.ReadFrom(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.Header.Get(types.HeaderInlineChits) != "1" {
			t.Fatalf("Scenario A n%d status=%d hdr=%q", targetIdx, resp.StatusCode, resp.Header.Get(types.HeaderInlineChits))
		}
		if err := pb.UnmarshalSanitize(buf.Bytes(), &chits); err != nil {
			t.Fatalf("Scenario A decode chits n%d: %v", targetIdx, err)
		}
		digest := consensus.ComputeChitDigest(consensus.ChitDigestContext{
			ChainID: pb.GetDefaultChainID(), RequestID: 1001, Requester: nodeAddrs[4], Responder: nodeAddrs[targetIdx],
			PreferredBlock: chits.PreferredBlock, QueryHeight: 0, AcceptedBlock: chits.AcceptedBlock, AcceptedHeight: chits.AcceptedHeight,
			VRFSeed: pq.VrfSeed, SeqID: pq.SeqId, QueryNonce: pq.Nonce,
		})
		if !consensus.VerifyChitSignature(nodeAddrs[targetIdx], digest, chits.ChitSignature) {
			t.Fatalf("Scenario A invalid chit signature from n%d", targetIdx)
		}
		directInlineVotes++
	}
	if directInlineVotes < 6 {
		t.Fatalf("Scenario A votes=%d want >= 6 (AlphaConfidence)", directInlineVotes)
	}

	                                                                                     
	                                                                                             
	                                                                                                
	pqN5 := makeSignedPull(4, 5, 1002, 0xB2)
	innerPull, _ := proto.Marshal(pqN5)
	relayPullEnv := &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: pb.GetDefaultChainID(),
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY,
		Sender: nodeAddrs[4], Target: nodeAddrs[5], Hop: 0, Payload: innerPull,
	}
	if err := consensus.SignQueryRelayEnvelope(relayPullEnv, nodeKeys[4]); err != nil {
		t.Fatal(err)
	}
	relayedChitBytes, err := nodes[4].sm.SendQueryRelay(context.Background(), nodes[0].endpoint, relayPullEnv, 2*time.Second)
	if err != nil {
		t.Fatalf("Scenario B relayed PullQuery n4->n0->n5 failed: %v", err)
	}
	var relayedChit pb.Chits
	if err := pb.UnmarshalSanitize(relayedChitBytes, &relayedChit); err != nil {
		t.Fatalf("Scenario B decode relayed chit: %v", err)
	}
	if relayedChit.Address != nodeAddrs[5] || relayedChit.PreferredBlock != "genesis" {
		t.Fatalf("Scenario B unexpected relayed chit: %+v", &relayedChit)
	}
	                                                           
	afQuery := consensus.AcceptedFrontierQuery{
		Requester: types.NodeID(nodeAddrs[4]), Nonce: bytes.Repeat([]byte{0xC3}, 32),
		AnchorHeight: 0, AnchorBlockID: "genesis", TargetHeight: 1,
	}
	afReq, err := consensus.NewSignedAcceptedFrontierRequest(afQuery, nodeKeys[4])
	if err != nil {
		t.Fatal(err)
	}
	afInner, _ := proto.Marshal(afReq)
	relayAFEnv := &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: pb.GetDefaultChainID(),
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_ACCEPTED_FRONTIER,
		Sender: nodeAddrs[4], Target: nodeAddrs[5], Hop: 0, Payload: afInner,
	}
	if err := consensus.SignQueryRelayEnvelope(relayAFEnv, nodeKeys[4]); err != nil {
		t.Fatal(err)
	}
	afRespBytes, err := nodes[4].sm.SendQueryRelay(context.Background(), nodes[0].endpoint, relayAFEnv, 2*time.Second)
	if err != nil {
		t.Fatalf("Scenario B relayed AcceptedFrontier n4->n0->n5 failed: %v", err)
	}
	var afResp pb.AcceptedFrontierResponse
	if err := pb.UnmarshalSanitize(afRespBytes, &afResp); err != nil {
		t.Fatalf("Scenario B decode relayed frontier response: %v", err)
	}
	if _, err := consensus.VerifyAcceptedFrontierResponse(afQuery, types.NodeID(nodeAddrs[5]), &afResp); err != nil {
		t.Fatalf("Scenario B verify relayed frontier response: %v", err)
	}

	                                                                                   
	                                                                                        
	hmN6 := &HandlerManager{address: nodeAddrs[6], keyMgr: nodeKeys[6], Stats: stats.NewStats(), Logger: logger}
	srvN6New := httptest.NewTLSServer(http.HandlerFunc(hmN6.HandleMinerEndpointChallenge))
	defer srvN6New.Close()
	n6NewEndpoint := strings.TrimPrefix(srvN6New.URL, "https://")
	n6OldEndpoint := fmt.Sprintf("127.0.0.1:%d", 65006)

	                                                                                                    
	pgN0 := nodes[0].hm.peerGate
	pqN6 := makeSignedPull(6, 0, 2001, 0xD4)
	rawPQN6, _ := proto.Marshal(pqN6)
	wrappedN0 := pgN0.Middleware("/pullquery", nodes[0].hm.HandlePullQuery)
	for i := 0; i < 6; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/pullquery", bytes.NewReader(rawPQN6))
		req.RemoteAddr = "4.2.2.1:19000"
		req.Header.Set(types.HeaderInlineChits, "1")
		wrappedN0(rec, req)
		if rec.Code != http.StatusForbidden && rec.Code != http.StatusTooManyRequests {
			t.Fatalf("Scenario C pre-claim status=%d want 403/429", rec.Code)
		}
		if pgN0.isBanned("4.2.2.1") {
			t.Fatal("Scenario C authenticated active miner IP migration must not trigger ban")
		}
	}

	                                                                                          
	                                                             
	claim := &pb.MinerEndpointClaim{
		Version: sender.MinerEndpointProtocolVersion, ChainId: pb.GetDefaultChainID(),
		MinerAddress: nodeAddrs[6], ChainEndpoint: n6OldEndpoint, NewEndpoint: n6NewEndpoint, Sequence: 1,
	}
	claim.Signature, err = nodeKeys[6].Sign(sender.ComputeMinerEndpointClaimDigest(claim))
	if err != nil {
		t.Fatal(err)
	}
	if err := nodes[0].sm.SendMinerEndpointClaim(context.Background(), nodes[0].endpoint, claim, 3*time.Second); err != nil {
		t.Fatalf("Scenario C SendMinerEndpointClaim failed: %v", err)
	}
	                                                                                
	if resolved, err := nodes[0].cm.ResolvePeerEndpoint(types.NodeID(nodeAddrs[6])); err != nil || resolved != n6NewEndpoint {
		t.Fatalf("Scenario C transport ResolvePeerEndpoint=%q,%v want %q", resolved, err, n6NewEndpoint)
	}
	if got := nodes[0].sm.LookupMinerIP(nodeAddrs[6]); got != n6NewEndpoint {
		t.Fatalf("Scenario C sender LookupMinerIP=%q want %q", got, n6NewEndpoint)
	}
	                                                                            
	recAfter := httptest.NewRecorder()
	reqAfter := httptest.NewRequest(http.MethodPost, "/pullquery", bytes.NewReader(rawPQN6))
	reqAfter.RemoteAddr = n6NewEndpoint
	reqAfter.Header.Set(types.HeaderInlineChits, "1")
	wrappedN0(recAfter, reqAfter)
	if recAfter.Code != http.StatusOK || recAfter.Header().Get(types.HeaderInlineChits) != "1" {
		t.Fatalf("Scenario C post-heal /pullquery status=%d hdr=%q", recAfter.Code, recAfter.Header().Get(types.HeaderInlineChits))
	}

	                                                                                           
	if err := nodes[0].dbMgr.SaveAccount(&pb.Account{
		Address: nodeAddrs[6], IsMiner: true, Ip: n6NewEndpoint,
		PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): nodeKeys[6].PublicKeyBytes(),
		}},
	}); err != nil {
		t.Fatal(err)
	}
	_ = nodes[0].dbMgr.ForceFlush()
	if resolved, err := nodes[0].cm.ResolvePeerEndpoint(types.NodeID(nodeAddrs[6])); err != nil || resolved != n6NewEndpoint {
		t.Fatalf("Scenario C post-chain-update ResolvePeerEndpoint=%q,%v", resolved, err)
	}
	if nodes[0].overrides.Len() != 0 {
		t.Fatalf("Scenario C override store must auto-converge to 0 entries after MinerInfoTx, got %d", nodes[0].overrides.Len())
	}
}

                                                                         
                                                            
                                                                                          
                                                                                   
                                                                                                     
func TestSteadyStatePerformanceAndAllocationRegression(t *testing.T) {
	                                                               
	store := sender.NewMinerEndpointOverrideStore()
	allocs := testing.AllocsPerRun(1000, func() {
		if _, ok := store.Resolve("0x0000000000000000000000000000000000000001", "1.1.1.1:19000"); ok {
			t.Fatal("unexpected hit")
		}
		if store.MatchesIP("0x0000000000000000000000000000000000000001", "1.1.1.1:19000", "1.1.1.1") {
			t.Fatal("unexpected IP match")
		}
		store.RecordSendResult("1.1.1.1:19000", nil)
	})
	if allocs != 0 {
		t.Fatalf("steady-state empty override store allocated %.1f allocs/op, want 0", allocs)
	}

	                                                                                       
	oldChain := pb.GetDefaultChainID()
	pb.SetDefaultChainID(51025)
	consensus.ClearNodePublicKeys()
	consensus.SetNodePublicKeyResolver(nil)
	t.Cleanup(func() {
		pb.SetDefaultChainID(oldChain)
		consensus.ClearNodePublicKeys()
		consensus.SetNodePublicKeyResolver(nil)
	})

	const K = 20
	kmReq := newConsensusQueryTestKey(t)
	kmResp := newConsensusQueryTestKey(t)
	consensus.RegisterNodePublicKey(types.NodeID(kmReq.GetAddress()), kmReq.PublicKeyBytes())
	consensus.RegisterNodePublicKey(types.NodeID(kmResp.GetAddress()), kmResp.PublicKeyBytes())

	logger := logs.NewNodeLogger("perf-reg", 0)
	dbMgr, err := db.NewManager(t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}
	dbMgr.InitWriteQueue(100, 10*time.Millisecond)
	defer dbMgr.Close()
	cm, err := consensus.InitConsensusManager(types.NodeID(kmResp.GetAddress()), dbMgr, consensus.DefaultConfig(), nil, nil, logger, config.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer cm.Stop()
	cm.SetLocalIdentity(kmResp, kmResp.GetAddress())
	cm.SetLivenessTracker(&staticRelayLiveness{active: map[string]bool{kmReq.GetAddress(): true, kmResp.GetAddress(): true}})
	hm := &HandlerManager{address: kmResp.GetAddress(), consensusManager: cm, keyMgr: kmResp, Stats: stats.NewStats(), Logger: logger}

	var totalHTTPReqs, inlineReplies, asyncChitsNeeded int
	start := time.Now()
	for i := 0; i < K; i++ {
		pq := &pb.PullQuery{
			RequestId: uint32(5000 + i), Address: kmReq.GetAddress(), Responder: kmResp.GetAddress(),
			ChainId: pb.GetDefaultChainID(), BlockId: "genesis", RequestedHeight: 0,
			VrfSeed: []byte("perf-seed"), SeqId: uint32(i + 1),
			Nonce: bytes.Repeat([]byte{byte(i + 1)}, consensus.SnowmanQueryNonceSize),
		}
		pq.Signature, _ = kmReq.Sign(consensus.ComputePullQueryDigest(pq))
		raw, _ := proto.Marshal(pq)

		req := httptest.NewRequest(http.MethodPost, "/pullquery", bytes.NewReader(raw))
		req.Header.Set(types.HeaderInlineChits, "1")
		rec := httptest.NewRecorder()
		hm.HandlePullQuery(rec, req)
		totalHTTPReqs++
		if rec.Code == http.StatusOK && rec.Header().Get(types.HeaderInlineChits) == "1" && rec.Body.Len() > 0 {
			inlineReplies++
		} else {
			asyncChitsNeeded++
		}

		                                                                                             
		recDup := httptest.NewRecorder()
		reqDup := httptest.NewRequest(http.MethodPost, "/pullquery", bytes.NewReader(raw))
		reqDup.Header.Set(types.HeaderInlineChits, "1")
		hm.HandlePullQuery(recDup, reqDup)
		if recDup.Code != http.StatusOK || !bytes.Equal(recDup.Body.Bytes(), rec.Body.Bytes()) {
			t.Fatalf("duplicate query %d did not return identical cached inline Chits", i)
		}
	}
	elapsed := time.Since(start)
	legacyHTTPReqs := K * 2                                   
	newHTTPReqs := totalHTTPReqs + asyncChitsNeeded
	reductionPct := float64(legacyHTTPReqs-newHTTPReqs) * 100.0 / float64(legacyHTTPReqs)
	t.Logf("[PerfRegression] K=%d: legacyHTTP=%d newHTTP=%d reduction=%.1f%% inlineReplies=%d/%d elapsed=%v chitsResponded=%d",
		K, legacyHTTPReqs, newHTTPReqs, reductionPct, inlineReplies, K, elapsed, cm.GetStats().ChitsResponded)
	if inlineReplies != K || reductionPct < 40.0 {
		t.Fatalf("expected >=40%% control-plane HTTP reduction, got %.1f%% (inline=%d/%d)", reductionPct, inlineReplies, K)
	}
	                                                                            
	                                         
	if got := cm.GetStats().ChitsResponded; got != K {
		t.Fatalf("cache miss on duplicates: ChitsResponded=%d want %d (0 duplicate builds)", got, K)
	}
}
