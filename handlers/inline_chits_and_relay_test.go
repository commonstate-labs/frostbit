package handlers

import (
	"bytes"
	"context"
	"dex/config"
	"dex/consensus"
	"dex/db"
	"dex/interfaces"
	"dex/logs"
	"dex/pb"
	"dex/sender"
	"dex/stats"
	"dex/types"
	"dex/utils"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

type staticRelayLiveness struct {
	interfaces.LivenessTracker
	active map[string]bool
}

func (s *staticRelayLiveness) IsActive(addr string) bool            { return s.active[addr] }
func (s *staticRelayLiveness) IsActiveOrProbation(addr string) bool { return s.active[addr] }
func (s *staticRelayLiveness) IsRegistered(addr string) bool        { return s.active[addr] }
func (s *staticRelayLiveness) GetActiveCount() int                  { return len(s.active) }

func TestQueryReplayGuardSingleflightAndIdempotentInlineCache(t *testing.T) {
	var guard consensusQueryReplayGuard
	digest := queryReplayDigest("inline-sf-1")

	const workers = 16
	var acquired atomic.Int32
	var hits atomic.Int32
	var bodies sync.Map
	start := make(chan struct{})
	var wg sync.WaitGroup
	wantPayload := []byte("signed-chits-v1-bytes")

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			res, cached, status := guard.acquireInline(context.Background(), "alice", 5, 4, digest)
			switch status {
			case queryReplayAcquired:
				acquired.Add(1)
				time.Sleep(15 * time.Millisecond)
				guard.completeInline(res, wantPayload)
				bodies.Store(id, wantPayload)
			case queryReplayHit:
				hits.Add(1)
				bodies.Store(id, cached)
			default:
				t.Errorf("unexpected status %v", status)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if acquired.Load() != 1 || hits.Load() != workers-1 {
		t.Fatalf("acquired=%d hits=%d, want 1 and %d", acquired.Load(), hits.Load(), workers-1)
	}
	for i := 0; i < workers; i++ {
		v, ok := bodies.Load(i)
		if !ok || !bytes.Equal(v.([]byte), wantPayload) {
			t.Fatalf("worker %d got mismatched payload %v", i, v)
		}
	}

	                                                                     
	res, cached, status := guard.acquireInline(context.Background(), "alice", 5, 4, digest)
	if res != nil || status != queryReplayHit || !bytes.Equal(cached, wantPayload) {
		t.Fatalf("repeat delivery res=%v status=%v cached=%q", res, status, cached)
	}

	                                                                           
	digest2 := queryReplayDigest("inline-sf-release")
	res2, _, status2 := guard.acquireInline(context.Background(), "alice", 5, 4, digest2)
	if status2 != queryReplayAcquired {
		t.Fatalf("expected initial acquire, got %v", status2)
	}
	done := make(chan queryReplayStatus, 1)
	go func() {
		r, _, st := guard.acquireInline(context.Background(), "alice", 5, 4, digest2)
		if st == queryReplayAcquired {
			guard.completeInline(r, []byte("retried"))
		}
		done <- st
	}()
	time.Sleep(10 * time.Millisecond)
	guard.release(res2)
	if st := <-done; st != queryReplayAcquired {
		t.Fatalf("waiter after release got status=%v want acquired", st)
	}
}

func TestHandleQueryRelayValidationAndLimits(t *testing.T) {
	oldChain := pb.GetDefaultChainID()
	pb.SetDefaultChainID(51025)
	consensus.ClearNodePublicKeys()
	consensus.SetNodePublicKeyResolver(nil)
	t.Cleanup(func() {
		pb.SetDefaultChainID(oldChain)
		consensus.ClearNodePublicKeys()
		consensus.SetNodePublicKeyResolver(nil)
	})

	keyA := newConsensusQueryTestKey(t)
	keyR := newConsensusQueryTestKey(t)
	keyB := newConsensusQueryTestKey(t)
	consensus.RegisterNodePublicKey("nodeA", keyA.PublicKeyBytes())
	consensus.RegisterNodePublicKey("nodeR", keyR.PublicKeyBytes())
	consensus.RegisterNodePublicKey("nodeB", keyB.PublicKeyBytes())

	logger := logs.NewNodeLogger("relay-test", 0)
	pg := newTestPeerGate(t)
	pg.livenessTracker = &staticRelayLiveness{active: map[string]bool{"nodeA": true, "nodeR": true, "nodeB": true}}

	                                                                             
	cfg := config.DefaultConfig()
	dbMgr, err := db.NewManager(t.TempDir(), logger)
	if err != nil {
		t.Fatalf("db.NewManager: %v", err)
	}
	dbMgr.InitWriteQueue(100, 10*time.Millisecond)
	defer dbMgr.Close()
	cmB, err := consensus.InitConsensusManager("nodeB", dbMgr, consensus.DefaultConfig(), nil, nil, logger, cfg)
	if err != nil {
		t.Fatalf("InitConsensusManager: %v", err)
	}
	defer cmB.Stop()
	cmB.SetLocalIdentity(keyB, "nodeB")
	cmB.SetLivenessTracker(pg.livenessTracker)

	hmB := &HandlerManager{
		address:          "nodeB",
		consensusManager: cmB,
		peerGate:         pg,
		keyMgr:           keyB,
		Stats:            stats.NewStats(),
		Logger:           logger,
	}

	makeSignedPull := func(sender, responder string, signer *utils.KeyManager, nonceByte byte) []byte {
		pq := &pb.PullQuery{
			RequestId:       11,
			Address:         sender,
			Responder:       responder,
			ChainId:         pb.GetDefaultChainID(),
			BlockId:         "genesis",
			RequestedHeight: 0,
			VrfSeed:         []byte("seed-0"),
			SeqId:           1,
			Nonce:           bytes.Repeat([]byte{nonceByte}, consensus.SnowmanQueryNonceSize),
		}
		pq.Signature, err = signer.Sign(consensus.ComputePullQueryDigest(pq))
		if err != nil {
			t.Fatalf("sign pull: %v", err)
		}
		raw, err := proto.Marshal(pq)
		if err != nil {
			t.Fatalf("marshal pull: %v", err)
		}
		return raw
	}

	                                                  
	pullBytes := makeSignedPull("nodeA", "nodeB", keyA, 0x11)
	badHop := &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: pb.GetDefaultChainID(),
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY,
		Sender: "nodeR", Target: "nodeB", Hop: 2, Payload: pullBytes,
	}
	_ = consensus.SignQueryRelayEnvelope(badHop, keyR)
	rawBadHop, _ := proto.Marshal(badHop)
	rec := httptest.NewRecorder()
	hmB.HandleQueryRelay(rec, httptest.NewRequest(http.MethodPost, "/relay/query", bytes.NewReader(rawBadHop)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("hop=2 status=%d want=401", rec.Code)
	}

	                                                                       
	badKind := &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: pb.GetDefaultChainID(),
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_UNSPECIFIED,
		Sender: "nodeR", Target: "nodeB", Hop: 1, Payload: pullBytes,
	}
	_ = consensus.SignQueryRelayEnvelope(badKind, keyR)
	rawBadKind, _ := proto.Marshal(badKind)
	rec = httptest.NewRecorder()
	hmB.HandleQueryRelay(rec, httptest.NewRequest(http.MethodPost, "/relay/query", bytes.NewReader(rawBadKind)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unspecified kind status=%d want=401", rec.Code)
	}

	                                                                                  
	                                                                      
	validHop1 := &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: pb.GetDefaultChainID(),
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY,
		Sender: "nodeR", Target: "nodeB", Hop: 1, Payload: pullBytes,
	}
	if err := consensus.SignQueryRelayEnvelope(validHop1, keyR); err != nil {
		t.Fatalf("sign hop=1: %v", err)
	}
	rawHop1, _ := proto.Marshal(validHop1)
	rec1 := httptest.NewRecorder()
	hmB.HandleQueryRelay(rec1, httptest.NewRequest(http.MethodPost, "/relay/query", bytes.NewReader(rawHop1)))
	if rec1.Code != http.StatusOK || rec1.Header().Get(types.HeaderInlineChits) != "1" {
		t.Fatalf("terminal hop=1 pull status=%d header=%q body=%q", rec1.Code, rec1.Header().Get(types.HeaderInlineChits), rec1.Body.String())
	}
	var chits pb.Chits
	if err := pb.UnmarshalSanitize(rec1.Body.Bytes(), &chits); err != nil {
		t.Fatalf("decode inline chits: %v", err)
	}
	if chits.Address != "nodeB" || chits.Requester != "nodeA" || chits.PreferredBlock != "genesis" || len(chits.ChitSignature) == 0 {
		t.Fatalf("unexpected inline chits: %+v", &chits)
	}
	                                                                                   
	directReq := httptest.NewRequest(http.MethodPost, "/pullquery", bytes.NewReader(pullBytes))
	directReq.Header.Set(types.HeaderInlineChits, "1")
	recDirect := httptest.NewRecorder()
	hmB.HandlePullQuery(recDirect, directReq)
	if recDirect.Code != http.StatusOK || !bytes.Equal(recDirect.Body.Bytes(), rec1.Body.Bytes()) {
		t.Fatalf("expected identical cached bytes across relay and direct /pullquery")
	}

	                                                                              
	srvB := httptest.NewTLSServer(http.HandlerFunc(hmB.HandleQueryRelay))
	defer srvB.Close()
	addrB := strings.TrimPrefix(srvB.URL, "https://")

	smR := sender.NewSenderManager(dbMgr, "nodeR", "", nil, 1, logger, cfg)
	defer smR.Stop()
	smR.SetHTTPClient(srvB.Client())
	smR.SetMinerIP("nodeB", addrB)
	hmR := &HandlerManager{
		address:          "nodeR",
		consensusManager: cmB,                                                           
		senderManager:    smR,
		peerGate:         pg,
		keyMgr:           keyR,
		Stats:            stats.NewStats(),
		Logger:           logger,
	}

	pullBytes2 := makeSignedPull("nodeA", "nodeB", keyA, 0x22)
	hop0 := &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: pb.GetDefaultChainID(),
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY,
		Sender: "nodeA", Target: "nodeB", Hop: 0, Payload: pullBytes2,
	}
	if err := consensus.SignQueryRelayEnvelope(hop0, keyA); err != nil {
		t.Fatalf("sign hop=0: %v", err)
	}
	rawHop0, _ := proto.Marshal(hop0)
	recFwd := httptest.NewRecorder()
	hmR.HandleQueryRelay(recFwd, httptest.NewRequest(http.MethodPost, "/relay/query", bytes.NewReader(rawHop0)))
	if recFwd.Code != http.StatusOK {
		t.Fatalf("forward A->R->B status=%d body=%q", recFwd.Code, recFwd.Body.String())
	}
	var fwdChits pb.Chits
	if err := pb.UnmarshalSanitize(recFwd.Body.Bytes(), &fwdChits); err != nil {
		t.Fatalf("decode forwarded chits: %v", err)
	}
	if fwdChits.Address != "nodeB" || fwdChits.Requester != "nodeA" || fwdChits.PreferredBlock != "genesis" {
		t.Fatalf("unexpected forwarded chits: %+v", &fwdChits)
	}

	                                                                                 
	spoofInner := makeSignedPull("nodeR", "nodeB", keyR, 0x33)
	spoofHop0 := &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: pb.GetDefaultChainID(),
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY,
		Sender: "nodeA", Target: "nodeB", Hop: 0, Payload: spoofInner,
	}
	_ = consensus.SignQueryRelayEnvelope(spoofHop0, keyA)
	rawSpoof, _ := proto.Marshal(spoofHop0)
	recSpoof := httptest.NewRecorder()
	hmR.HandleQueryRelay(recSpoof, httptest.NewRequest(http.MethodPost, "/relay/query", bytes.NewReader(rawSpoof)))
	if recSpoof.Code != http.StatusUnauthorized {
		t.Fatalf("spoofed inner sender status=%d want=401", recSpoof.Code)
	}

	                                                                           
	pgRelay := newTestPeerGate(t)
	pgRelay.livenessTracker = pg.livenessTracker
	wrapped := pgRelay.Middleware("/relay/query", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	badReq := httptest.NewRequest(http.MethodPost, "/relay/query", bytes.NewReader([]byte("garbage")))
	badReq.RemoteAddr = "198.51.100.77:19000"
	recPG := httptest.NewRecorder()
	wrapped(recPG, badReq)
	if recPG.Code != http.StatusForbidden {
		t.Fatalf("PeerGate forged /relay/query status=%d want=403", recPG.Code)
	}
	goodReq := httptest.NewRequest(http.MethodPost, "/relay/query", bytes.NewReader(rawHop0))
	goodReq.RemoteAddr = "198.51.100.88:19000"
	recPGOK := httptest.NewRecorder()
	wrapped(recPGOK, goodReq)
	if recPGOK.Code != http.StatusOK {
		t.Fatalf("PeerGate valid /relay/query status=%d want=200", recPGOK.Code)
	}
}
