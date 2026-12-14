package handlers

import (
	"bytes"
	"dex/config"
	"dex/consensus"
	"dex/db"
	"dex/logs"
	"dex/pb"
	"dex/sender"
	"dex/stats"
	"dex/types"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

func TestPeerGateSourceMismatchActiveMinerNotBannedButInvalidStillBans(t *testing.T) {
	oldChain := pb.GetDefaultChainID()
	pb.SetDefaultChainID(51025)
	consensus.ClearNodePublicKeys()
	consensus.SetNodePublicKeyResolver(nil)
	t.Cleanup(func() {
		pb.SetDefaultChainID(oldChain)
		consensus.ClearNodePublicKeys()
		consensus.SetNodePublicKeyResolver(nil)
	})

	key := newConsensusQueryTestKey(t)
	addr := key.GetAddress()
	consensus.RegisterNodePublicKey(types.NodeID(addr), key.PublicKeyBytes())

	logger := logs.NewNodeLogger("pg-mismatch-test", 0)
	dbMgr, err := db.NewManager(t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}
	dbMgr.InitWriteQueue(100, 10*time.Millisecond)
	defer dbMgr.Close()
	if err := dbMgr.SaveAccount(&pb.Account{
		Address: addr, IsMiner: true, Ip: "198.51.100.10:19000",
		PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): key.PublicKeyBytes(),
		}},
	}); err != nil {
		t.Fatal(err)
	}
	_ = dbMgr.ForceFlush()

	cfg := config.DefaultPeerGateConfig()
	cfg.UnknownRPS = 100
	cfg.UnknownBurst = 100
	cfg.BanThreshold = 3
	pg := NewPeerGate(cfg, logger)
	defer pg.Stop()
	pg.SetDeps(&staticRelayLiveness{active: map[string]bool{addr: true}}, dbMgr)
	overrides := sender.NewMinerEndpointOverrideStore()
	pg.SetMinerEndpointOverrides(overrides)

	pq := &pb.PullQuery{
		RequestId: 1, Address: addr, Responder: "peerB", ChainId: pb.GetDefaultChainID(),
		BlockId: "block-1", RequestedHeight: 1, VrfSeed: []byte("seed"),
		Nonce: bytes.Repeat([]byte{7}, consensus.SnowmanQueryNonceSize),
	}
	pq.Signature, err = key.Sign(consensus.ComputePullQueryDigest(pq))
	if err != nil {
		t.Fatal(err)
	}
	validBody, _ := proto.Marshal(pq)

	wrapped := pg.Middleware("/pullquery", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	newIP := "203.0.113.55"

	                                                                                              
	for i := 0; i < cfg.BanThreshold+2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/pullquery", bytes.NewReader(validBody))
		req.RemoteAddr = newIP + ":19000"
		rec := httptest.NewRecorder()
		wrapped(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("attempt %d: status=%d want 403", i, rec.Code)
		}
		if pg.isBanned(newIP) {
			t.Fatalf("authenticated active miner source mismatch must not trigger ban (attempt %d)", i)
		}
	}

	                                                                                        
	overrides.Apply(addr, "198.51.100.10:19000", newIP+":19000", 1, time.Now())
	req := httptest.NewRequest(http.MethodPost, "/pullquery", bytes.NewReader(validBody))
	req.RemoteAddr = newIP + ":19000"
	rec := httptest.NewRecorder()
	wrapped(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("post-override /pullquery status=%d want 200", rec.Code)
	}

	                                                                        
	badBody := append([]byte(nil), validBody...)
	badBody[len(badBody)-1] ^= 0xff
	attackerIP := "203.0.113.99"
	for i := 1; i <= cfg.BanThreshold; i++ {
		req := httptest.NewRequest(http.MethodPost, "/pullquery", bytes.NewReader(badBody))
		req.RemoteAddr = attackerIP + ":19000"
		rec := httptest.NewRecorder()
		wrapped(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("forged attempt %d status=%d want 403", i, rec.Code)
		}
	}
	if !pg.isBanned(attackerIP) {
		t.Fatal("forged signature must still ban after BanThreshold attempts")
	}
}

func TestHandleMinerEndpointClaimSevenGatesAndReverseChallenge(t *testing.T) {
	oldChain := pb.GetDefaultChainID()
	pb.SetDefaultChainID(51025)
	consensus.ClearNodePublicKeys()
	consensus.SetNodePublicKeyResolver(nil)
	t.Cleanup(func() {
		pb.SetDefaultChainID(oldChain)
		consensus.ClearNodePublicKeys()
		consensus.SetNodePublicKeyResolver(nil)
	})

	keyMiner := newConsensusQueryTestKey(t)
	keyPeer := newConsensusQueryTestKey(t)
	minerAddr := keyMiner.GetAddress()
	peerAddr := keyPeer.GetAddress()
	consensus.RegisterNodePublicKey(types.NodeID(minerAddr), keyMiner.PublicKeyBytes())
	consensus.RegisterNodePublicKey(types.NodeID(peerAddr), keyPeer.PublicKeyBytes())

	logger := logs.NewNodeLogger("endpoint-claim-test", 0)
	dbMgr, err := db.NewManager(t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}
	dbMgr.InitWriteQueue(100, 10*time.Millisecond)
	defer dbMgr.Close()

	                                                                                                                   
	var oldAlive atomic.Bool
	oldAlive.Store(true)
	oldSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !oldAlive.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		raw, _ := proto.Marshal(&pb.HeightResponse{Address: minerAddr, LastAcceptedHeight: 10})
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	}))
	defer oldSrv.Close()
	oldEndpoint := strings.TrimPrefix(oldSrv.URL, "https://")

	hmMiner := &HandlerManager{
		address: minerAddr,
		keyMgr:  keyMiner,
		Stats:   stats.NewStats(),
		Logger:  logger,
	}
	var newChallengeBlocked atomic.Bool
	newSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if newChallengeBlocked.Load() {
			http.Error(w, "nat unreachable", http.StatusBadGateway)
			return
		}
		hmMiner.HandleMinerEndpointChallenge(w, r)
	}))
	defer newSrv.Close()
	newEndpoint := strings.TrimPrefix(newSrv.URL, "https://")

	if err := dbMgr.SaveAccount(&pb.Account{
		Address: minerAddr, IsMiner: true, Ip: oldEndpoint,
		PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): keyMiner.PublicKeyBytes(),
		}},
	}); err != nil {
		t.Fatal(err)
	}
	_ = dbMgr.ForceFlush()

	cfg := config.DefaultConfig()
	smPeer := sender.NewSenderManager(dbMgr, peerAddr, "", nil, 1, logger, cfg)
	defer smPeer.Stop()
	                                                 
	transport := oldSrv.Client().Transport.(*http.Transport).Clone()
	smPeer.SetHTTPClient(&http.Client{Transport: transport, Timeout: 3 * time.Second})

	overrides := sender.NewMinerEndpointOverrideStore()
	pg := newTestPeerGate(t)
	pg.livenessTracker = &staticRelayLiveness{active: map[string]bool{minerAddr: true, peerAddr: true}}
	pg.promote("198.51.100.1", minerAddr)                                         

	hmPeer := &HandlerManager{
		address:       peerAddr,
		dbManager:     dbMgr,
		senderManager: smPeer,
		peerGate:      pg,
		keyMgr:        keyPeer,
		Stats:         stats.NewStats(),
		Logger:        logger,
	}
	hmPeer.SetMinerEndpointOverrides(overrides)
	                                                                             
	hmPeer.getMinerEndpointState().claimIPLimiter = newAcceptedFrontierRequesterLimiter(100, 100, 1024)
	hmPeer.getMinerEndpointState().cooldown = time.Nanosecond

	signClaim := func(chainEP, newEP string, seq uint64, badSig bool) []byte {
		c := &pb.MinerEndpointClaim{
			Version:       sender.MinerEndpointProtocolVersion,
			ChainId:       pb.GetDefaultChainID(),
			MinerAddress:  minerAddr,
			ChainEndpoint: chainEP,
			NewEndpoint:   newEP,
			Sequence:      seq,
		}
		sig, err := keyMiner.Sign(sender.ComputeMinerEndpointClaimDigest(c))
		if err != nil {
			t.Fatal(err)
		}
		if badSig {
			sig[0] ^= 0xff
		}
		c.Signature = sig
		raw, _ := proto.Marshal(c)
		return raw
	}

	                                                                                           
	for _, badEP := range []string{"10.0.0.1:19000", "169.254.169.254:80", "127.0.0.1:19000", "evil.example.com:19000"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/miner/endpoint/claim", bytes.NewReader(signClaim(oldEndpoint, badEP, 1, false)))
		req.RemoteAddr = "203.0.113.1:19000"
		hmPeer.HandleMinerEndpointClaim(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("SSRF endpoint %q status=%d want 400", badEP, rec.Code)
		}
	}

	                                                                     
	recSpoof := httptest.NewRecorder()
	reqSpoof := httptest.NewRequest(http.MethodPost, "/miner/endpoint/claim", bytes.NewReader(signClaim(oldEndpoint, "1.1.1.1:19000", 1, false)))
	reqSpoof.RemoteAddr = "1.0.0.1:19000"
	hmPeer.HandleMinerEndpointClaim(recSpoof, reqSpoof)
	if recSpoof.Code != http.StatusForbidden {
		t.Fatalf("cross-IP claim status=%d want 403", recSpoof.Code)
	}

	                                                                                 
	recBadSig := httptest.NewRecorder()
	reqBadSig := httptest.NewRequest(http.MethodPost, "/miner/endpoint/claim", bytes.NewReader(signClaim(oldEndpoint, "1.1.1.1:19000", 1, true)))
	reqBadSig.RemoteAddr = "1.1.1.1:19000"
	hmPeer.HandleMinerEndpointClaim(recBadSig, reqBadSig)
	if recBadSig.Code != http.StatusUnauthorized {
		t.Fatalf("bad sig claim status=%d want 401", recBadSig.Code)
	}

	                                                                   
	hmPeer.allowLoopbackEndpointHeal = true

	                                                                                    
	recOldLive := httptest.NewRecorder()
	hmPeer.HandleMinerEndpointClaim(recOldLive, httptest.NewRequest(http.MethodPost, "/miner/endpoint/claim", bytes.NewReader(signClaim(oldEndpoint, newEndpoint, 1, false))))
	if recOldLive.Code != http.StatusConflict {
		t.Fatalf("live old endpoint status=%d want 409, body=%q", recOldLive.Code, recOldLive.Body.String())
	}

	                                                                                            
	oldAlive.Store(false)
	newChallengeBlocked.Store(true)
	recNAT := httptest.NewRecorder()
	hmPeer.HandleMinerEndpointClaim(recNAT, httptest.NewRequest(http.MethodPost, "/miner/endpoint/claim", bytes.NewReader(signClaim(oldEndpoint, newEndpoint, 2, false))))
	if recNAT.Code != http.StatusUnprocessableEntity {
		t.Fatalf("NAT unreachable reverse challenge status=%d want 422", recNAT.Code)
	}
	if overrides.Len() != 0 {
		t.Fatal("failed reverse challenge must not populate override table")
	}

	                                                                                 
	newChallengeBlocked.Store(false)
	recOK := httptest.NewRecorder()
	hmPeer.HandleMinerEndpointClaim(recOK, httptest.NewRequest(http.MethodPost, "/miner/endpoint/claim", bytes.NewReader(signClaim(oldEndpoint, newEndpoint, 3, false))))
	if recOK.Code != http.StatusOK {
		t.Fatalf("valid claim status=%d want 200, body=%q", recOK.Code, recOK.Body.String())
	}
	if ep, ok := overrides.Resolve(minerAddr, oldEndpoint); !ok || ep != newEndpoint {
		t.Fatalf("override Resolve=%q,%v want %q,true", ep, ok, newEndpoint)
	}
	if pg.isVerifiedSource("198.51.100.1") {
		t.Fatal("prior trusted IP lease must be revoked on endpoint override")
	}

	                                          
	recReplay := httptest.NewRecorder()
	hmPeer.HandleMinerEndpointClaim(recReplay, httptest.NewRequest(http.MethodPost, "/miner/endpoint/claim", bytes.NewReader(signClaim(oldEndpoint, newEndpoint, 3, false))))
	if recReplay.Code != http.StatusConflict {
		t.Fatalf("replayed sequence status=%d want 409", recReplay.Code)
	}

	                                          
	recH := httptest.NewRecorder()
	reqH := httptest.NewRequest(http.MethodPost, "/heightquery", nil)
	reqH.RemoteAddr = "203.0.113.42:54321"
	hmPeer.HandleHeightQuery(recH, reqH)
	var hResp pb.HeightResponse
	if err := pb.UnmarshalSanitize(recH.Body.Bytes(), &hResp); err != nil {
		t.Fatalf("unmarshal HeightResponse: %v", err)
	}
	if hResp.ObservedRemoteIp != "203.0.113.42" {
		t.Fatalf("ObservedRemoteIp=%q want 203.0.113.42", hResp.ObservedRemoteIp)
	}
}
