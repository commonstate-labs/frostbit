package handlers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"dex/config"
	"dex/consensus"
	"dex/db"
	"dex/formal/itftrace"
	"dex/logs"
	"dex/pb"
	"dex/sender"
	"dex/stats"
	"dex/types"
	"dex/utils"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

type formalInlineCacheModelState struct {
	RcAcceptedHeight          int64
	RcFinalizedH              int64
	RcFinalizedH1             int64
	RcLocalPref               int64
	RcInFlight                map[int64]struct{}
	RcInFlightWaiters         map[int64]int64
	RcSignCountInResident     map[int64]int64
	RcLastReturnedVal         map[int64]int64
	RcLastReturnedTag         map[int64]int64
	RcFinalizedReturnMismatch bool
	RcUnverifiedPolluted      bool
	RcOps                     int64
}

func decodeFormalInlineCacheState(s itftrace.State) (formalInlineCacheModelState, error) {
	var out formalInlineCacheModelState
	var err error
	for _, f := range []struct {
		name string
		dst  *int64
	}{
		{"rcAcceptedHeight", &out.RcAcceptedHeight},
		{"rcFinalizedH", &out.RcFinalizedH},
		{"rcFinalizedH1", &out.RcFinalizedH1},
		{"rcLocalPref", &out.RcLocalPref},
		{"rcOps", &out.RcOps},
	} {
		if *f.dst, err = s.Int(f.name); err != nil {
			return out, err
		}
	}
	if out.RcInFlight, err = s.SetInts("rcInFlight"); err != nil {
		return out, err
	}
	if out.RcInFlightWaiters, err = s.MapIntInt("rcInFlightWaiters"); err != nil {
		return out, err
	}
	if out.RcSignCountInResident, err = s.MapIntInt("rcSignCountInResident"); err != nil {
		return out, err
	}
	if out.RcLastReturnedVal, err = s.MapIntInt("rcLastReturnedVal"); err != nil {
		return out, err
	}
	if out.RcLastReturnedTag, err = s.MapIntInt("rcLastReturnedTag"); err != nil {
		return out, err
	}
	if out.RcFinalizedReturnMismatch, err = s.Bool("rcFinalizedReturnMismatch"); err != nil {
		return out, err
	}
	if out.RcUnverifiedPolluted, err = s.Bool("rcUnverifiedPolluted"); err != nil {
		return out, err
	}
	return out, nil
}

func formalInlineTestSetup(t *testing.T) (*HandlerManager, *consensus.ConsensusNodeManager, *utils.KeyManager, *utils.KeyManager, *utils.KeyManager, string, string, string, *staticRelayLiveness, *db.Manager, *config.Config, logs.Logger) {
	t.Helper()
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
	addrA, addrR, addrB := keyA.GetAddress(), keyR.GetAddress(), keyB.GetAddress()
	consensus.RegisterNodePublicKey(types.NodeID(addrA), keyA.PublicKeyBytes())
	consensus.RegisterNodePublicKey(types.NodeID(addrR), keyR.PublicKeyBytes())
	consensus.RegisterNodePublicKey(types.NodeID(addrB), keyB.PublicKeyBytes())

	logger := logs.NewNodeLogger("formal-inline", 0)
	cfg := config.DefaultConfig()
	dbMgr, err := db.NewManager(t.TempDir(), logger)
	if err != nil {
		t.Fatalf("db.NewManager: %v", err)
	}
	dbMgr.InitWriteQueue(100, 10*time.Millisecond)
	t.Cleanup(func() { dbMgr.Close() })

	liveness := &staticRelayLiveness{active: map[string]bool{addrA: true, addrR: true, addrB: true}}
	pg := newTestPeerGate(t)
	pg.livenessTracker = liveness

	cmB, err := consensus.InitConsensusManager(types.NodeID(addrB), dbMgr, consensus.DefaultConfig(), nil, nil, logger, cfg)
	if err != nil {
		t.Fatalf("InitConsensusManager: %v", err)
	}
	t.Cleanup(func() { cmB.Stop() })
	cmB.SetLocalIdentity(keyB, addrB)
	cmB.SetLivenessTracker(liveness)

	hmB := &HandlerManager{
		address:          addrB,
		consensusManager: cmB,
		peerGate:         pg,
		keyMgr:           keyB,
		Stats:            stats.NewStats(),
		Logger:           logger,
	}
	return hmB, cmB, keyA, keyR, keyB, addrA, addrR, addrB, liveness, dbMgr, cfg, logger
}

func formalSignedPullBytes(t *testing.T, senderAddr, responderAddr string, signer *utils.KeyManager, reqID uint32, height uint64, blockID string, nonceByte byte, tamperSig bool) ([]byte, *pb.PullQuery) {
	t.Helper()
	pq := &pb.PullQuery{
		RequestId:       reqID,
		Address:         senderAddr,
		Responder:       responderAddr,
		ChainId:         pb.GetDefaultChainID(),
		BlockId:         blockID,
		RequestedHeight: height,
		VrfSeed:         []byte("seed-formal"),
		SeqId:           reqID,
		Nonce:           bytes.Repeat([]byte{nonceByte}, consensus.SnowmanQueryNonceSize),
	}
	sig, err := signer.Sign(consensus.ComputePullQueryDigest(pq))
	if err != nil {
		t.Fatalf("sign PullQuery: %v", err)
	}
	if tamperSig {
		sig[0] ^= 0xff
	}
	pq.Signature = sig
	raw, err := proto.Marshal(pq)
	if err != nil {
		t.Fatalf("marshal PullQuery: %v", err)
	}
	return raw, pq
}

                                                                                             
                                                                                         
                                                            
                                                                                                         
                                                                                                
                                                                                                      
                                                                                                 
func TestFormalRelayInlineReplayCacheITF(t *testing.T) {
	path := os.Getenv("DEX_FORMAL_ITF_RELAY_INLINE_CACHE")
	if path == "" {
		t.Skip("set DEX_FORMAL_ITF_RELAY_INLINE_CACHE via formal/formal_relay_poll_frontier.ps1")
	}
	trace, err := itftrace.Load(path)
	if err != nil {
		t.Fatalf("load ITF %s: %v", path, err)
	}

	                                                                                         
	var guard consensusQueryReplayGuard
	digestFor := func(d int64) []byte {
		sum := sha256.Sum256([]byte{byte(d), 'f', 'o', 'r', 'm', 'a', 'l'})
		return sum[:]
	}
	heightFor := func(d int64) uint64 {
		if d == 2 {
			return 100
		}
		return 101
	}
	localPref := "CAND_A"
	signCount := map[int64]int64{}
	firstBytes := map[int64][]byte{}
	inFlightRes := map[int64]*consensusQueryReplayReservation{}
	waiterDone := map[int64]chan []byte{}

	var prev formalInlineCacheModelState
	for idx, raw := range trace.States {
		st, err := decodeFormalInlineCacheState(raw)
		if err != nil {
			t.Fatalf("step %d decode: %v", idx, err)
		}
		if st.RcFinalizedReturnMismatch || st.RcUnverifiedPolluted {
			t.Fatalf("step %d ITF invariant anomaly: finalMismatch=%v unverifiedPolluted=%v",
				idx, st.RcFinalizedReturnMismatch, st.RcUnverifiedPolluted)
		}
		if idx == 0 {
			prev = st
			continue
		}
		                                                                     
		if st.RcLocalPref != prev.RcLocalPref {
			localPref = "CAND_B"
		}
		                                          
		for d := range st.RcInFlight {
			if _, existed := prev.RcInFlight[d]; !existed {
				res, cached, status := guard.acquireInline(context.Background(), "nodeA", heightFor(d), uint64(st.RcAcceptedHeight), digestFor(d))
				if status != queryReplayAcquired || res == nil || cached != nil {
					t.Fatalf("step %d digest %d expected queryReplayAcquired, got status=%v", idx, d, status)
				}
				inFlightRes[d] = res
			} else if st.RcInFlightWaiters[d] > prev.RcInFlightWaiters[d] {
				                                                                  
				ch := make(chan []byte, 1)
				waiterDone[d] = ch
				go func(dig int64, accH uint64) {
					_, body, status := guard.acquireInline(context.Background(), "nodeA", heightFor(dig), accH, digestFor(dig))
					if status != queryReplayHit {
						t.Errorf("concurrent singleflight waiter status=%v want=queryReplayHit", status)
					}
					ch <- body
				}(d, uint64(st.RcAcceptedHeight))
				time.Sleep(15 * time.Millisecond)
			}
		}
		                                                                
		for d := range prev.RcInFlight {
			if _, stillInFlight := st.RcInFlight[d]; !stillInFlight {
				pref := localPref
				if heightFor(d) <= uint64(st.RcAcceptedHeight) {
					pref = "CAND_A"                         
				}
				signCount[d]++
				payload := []byte(pref + "|sig-tag-1")
				firstBytes[d] = payload
				guard.completeInline(inFlightRes[d], payload)
				delete(inFlightRes, d)
				if ch, hasWaiter := waiterDone[d]; hasWaiter {
					select {
					case got := <-ch:
						if !bytes.Equal(got, payload) {
							t.Fatalf("step %d singleflight waiter bytes=%q != %q", idx, got, payload)
						}
					case <-time.After(1 * time.Second):
						t.Fatalf("step %d singleflight waiter hung", idx)
					}
					delete(waiterDone, d)
				}
				if signCount[d] != st.RcSignCountInResident[d] {
					t.Fatalf("step %d digest %d signCount=%d != ITF %d", idx, d, signCount[d], st.RcSignCountInResident[d])
				}
			}
		}
		                                                                                                               
		if st.RcOps > prev.RcOps && st.RcLocalPref == prev.RcLocalPref &&
			len(st.RcInFlight) == len(prev.RcInFlight) && st.RcInFlightWaiters[0] == prev.RcInFlightWaiters[0] {
			res, body, status := guard.acquireInline(context.Background(), "nodeA", heightFor(0), uint64(st.RcAcceptedHeight), digestFor(0))
			if res != nil || status != queryReplayHit || !bytes.Equal(body, firstBytes[0]) {
				t.Fatalf("step %d InvInlineReplayIdempotence violated: res=%v status=%v body=%q want=%q",
					idx, res, status, body, firstBytes[0])
			}
		}
		prev = st
	}

	                                                                                                  
	hmB, _, keyA, _, _, addrA, _, addrB, _, _, _, _ := formalInlineTestSetup(t)

	                                                                                               
	badBytes, _ := formalSignedPullBytes(t, addrA, addrB, keyA, 10, 0, "genesis", 0xaa, true)
	reqBad := httptest.NewRequest(http.MethodPost, "/pullquery", bytes.NewReader(badBytes))
	reqBad.Header.Set(types.HeaderInlineChits, "1")
	recBad := httptest.NewRecorder()
	hmB.HandlePullQuery(recBad, reqBad)
	if recBad.Code != http.StatusUnauthorized {
		t.Fatalf("unverified PullQuery status=%d want=401", recBad.Code)
	}
	hmB.queryReplay.mu.Lock()
	entryCountAfterBad := 0
	if st := hmB.queryReplay.bySender[addrA]; st != nil {
		entryCountAfterBad = st.total
	}
	hmB.queryReplay.mu.Unlock()
	if entryCountAfterBad != 0 {
		t.Fatalf("InvInlineReplayIdempotence violated: unverified request polluted replay cache (total=%d)", entryCountAfterBad)
	}

	                                                                                             
	                                                                                     
	                                                                                                  
	goodBytes, _ := formalSignedPullBytes(t, addrA, addrB, keyA, 11, 0, "genesis", 0xbb, false)
	req1 := httptest.NewRequest(http.MethodPost, "/pullquery", bytes.NewReader(goodBytes))
	req1.Header.Set(types.HeaderInlineChits, "1")
	rec1 := httptest.NewRecorder()
	hmB.HandlePullQuery(rec1, req1)
	if rec1.Code != http.StatusOK || rec1.Header().Get(types.HeaderInlineChits) != "1" || rec1.Body.Len() == 0 {
		t.Fatalf("first inline PullQuery failed: code=%d hdr=%q len=%d", rec1.Code, rec1.Header().Get(types.HeaderInlineChits), rec1.Body.Len())
	}
	var chits1 pb.Chits
	if err := pb.UnmarshalSanitize(rec1.Body.Bytes(), &chits1); err != nil {
		t.Fatalf("decode chits1: %v", err)
	}
	if chits1.PreferredBlock != "genesis" || chits1.Address != addrB || chits1.Requester != addrA {
		t.Fatalf("InvInlineReplayIdempotence violated: finalized height H=0 returned pref=%q want=genesis", chits1.PreferredBlock)
	}

	                                                                                                
	req2 := httptest.NewRequest(http.MethodPost, "/pullquery", bytes.NewReader(goodBytes))
	req2.Header.Set(types.HeaderInlineChits, "1")
	rec2 := httptest.NewRecorder()
	hmB.HandlePullQuery(rec2, req2)
	if rec2.Code != http.StatusOK || rec2.Header().Get(types.HeaderInlineChits) != "1" {
		t.Fatalf("repeat inline PullQuery failed: code=%d hdr=%q", rec2.Code, rec2.Header().Get(types.HeaderInlineChits))
	}
	if !bytes.Equal(rec1.Body.Bytes(), rec2.Body.Bytes()) {
		t.Fatalf("InvInlineReplayIdempotence violated: repeated PullQuery digest re-signed instead of returning identical cached bytes")
	}

	                                                                                                 
	freshH0Bytes, _ := formalSignedPullBytes(t, addrA, addrB, keyA, 12, 0, "genesis", 0xcc, false)
	req3 := httptest.NewRequest(http.MethodPost, "/pullquery", bytes.NewReader(freshH0Bytes))
	req3.Header.Set(types.HeaderInlineChits, "1")
	rec3 := httptest.NewRecorder()
	hmB.HandlePullQuery(rec3, req3)
	var chits3 pb.Chits
	if err := pb.UnmarshalSanitize(rec3.Body.Bytes(), &chits3); err != nil || chits3.PreferredBlock != "genesis" {
		t.Fatalf("fresh finalized H=0 query pref=%q err=%v want=genesis", chits3.PreferredBlock, err)
	}
}

                                                                                                 
                                                                                         
                                                                                   
                                                                                              
func TestFormalRelayInlineQueryRelayHTTPGuards(t *testing.T) {
	hmB, cmB, keyA, keyR, keyB, addrA, addrR, addrB, liveness, dbMgr, cfg, logger := formalInlineTestSetup(t)
	keyInactive := newConsensusQueryTestKey(t)
	addrInactive := keyInactive.GetAddress()
	consensus.RegisterNodePublicKey(types.NodeID(addrInactive), keyInactive.PublicKeyBytes())

	                                                                                                                
	srvB := httptest.NewTLSServer(http.HandlerFunc(hmB.HandleQueryRelay))
	defer srvB.Close()
	epB := strings.TrimPrefix(srvB.URL, "https://")

	smR := sender.NewSenderManager(dbMgr, addrR, "", nil, 1, logger, cfg)
	defer smR.Stop()
	smR.SetHTTPClient(srvB.Client())
	smR.SetMinerIP(addrB, epB)

	pgR := newTestPeerGate(t)
	pgR.livenessTracker = liveness
	hmR := &HandlerManager{
		address:          addrR,
		consensusManager: cmB,
		senderManager:    smR,
		peerGate:         pgR,
		keyMgr:           keyR,
		Stats:            stats.NewStats(),
		Logger:           logger,
	}

	postRelay := func(hm *HandlerManager, env *pb.QueryRelayEnvelope, signer *utils.KeyManager) *httptest.ResponseRecorder {
		if signer != nil {
			if err := consensus.SignQueryRelayEnvelope(env, signer); err != nil {
				t.Fatalf("sign envelope: %v", err)
			}
		}
		raw, err := proto.Marshal(env)
		if err != nil {
			t.Fatalf("marshal envelope: %v", err)
		}
		rec := httptest.NewRecorder()
		hm.HandleQueryRelay(rec, httptest.NewRequest(http.MethodPost, "/relay/query", bytes.NewReader(raw)))
		return rec
	}

	pullPayload, _ := formalSignedPullBytes(t, addrA, addrB, keyA, 21, 0, "genesis", 0x21, false)

	                                                                                                     
	recOK := postRelay(hmR, &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: 51025,
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY,
		Sender: addrA, Target: addrB, Hop: 0, Payload: pullPayload,
	}, keyA)
	if recOK.Code != http.StatusOK || recOK.Header().Get(types.HeaderInlineChits) != "1" {
		t.Fatalf("valid hop=0 PullQuery forward failed: code=%d body=%q", recOK.Code, recOK.Body.String())
	}
	var gotChits pb.Chits
	if err := pb.UnmarshalSanitize(recOK.Body.Bytes(), &gotChits); err != nil || gotChits.Address != addrB || gotChits.Requester != addrA {
		t.Fatalf("unexpected relayed Chits: %+v err=%v", &gotChits, err)
	}

	                                                                                                                  
	fQuery := consensus.AcceptedFrontierQuery{
		Requester: types.NodeID(addrA), Nonce: bytes.Repeat([]byte{0x42}, consensus.AcceptedFrontierNonceSize),
		AnchorHeight: 0, AnchorBlockID: "genesis", TargetHeight: 1,
	}
	fReq, err := consensus.NewSignedAcceptedFrontierRequest(fQuery, keyA)
	if err != nil {
		t.Fatalf("NewSignedAcceptedFrontierRequest: %v", err)
	}
	fPayload, _ := proto.Marshal(fReq)
	recFr := postRelay(hmR, &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: 51025,
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_ACCEPTED_FRONTIER,
		Sender: addrA, Target: addrB, Hop: 0, Payload: fPayload,
	}, keyA)
	if recFr.Code != http.StatusOK {
		t.Fatalf("valid hop=0 AcceptedFrontier forward failed: code=%d body=%q", recFr.Code, recFr.Body.String())
	}
	var fResp pb.AcceptedFrontierResponse
	if err := pb.UnmarshalSanitize(recFr.Body.Bytes(), &fResp); err != nil {
		t.Fatalf("decode frontier response: %v", err)
	}
	if _, err := consensus.VerifyAcceptedFrontierResponse(fQuery, types.NodeID(addrB), &fResp); err != nil {
		t.Fatalf("VerifyAcceptedFrontierResponse failed: %v", err)
	}

	                                                                        
	if rec := postRelay(hmR, &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: 51025,
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY,
		Sender: addrA, Target: addrB, Hop: 2, Payload: pullPayload,
	}, keyA); rec.Code == http.StatusOK {
		t.Fatalf("InvRelayStrictOneHop violated: hop=2 returned 200")
	}

	                                                    
	if rec := postRelay(hmR, &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: 51025,
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_UNSPECIFIED,
		Sender: addrA, Target: addrB, Hop: 0, Payload: pullPayload,
	}, keyA); rec.Code == http.StatusOK {
		t.Fatalf("kind allowlist violated: UNSPECIFIED kind returned 200")
	}

	                                                                                                        
	selfTargetPayload, _ := formalSignedPullBytes(t, addrA, addrR, keyA, 22, 0, "genesis", 0x22, false)
	if rec := postRelay(hmR, &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: 51025,
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY,
		Sender: addrA, Target: addrR, Hop: 0, Payload: selfTargetPayload,
	}, keyA); rec.Code != http.StatusBadRequest {
		t.Fatalf("InvRelayStrictOneHop violated: target==relayer status=%d want=400", rec.Code)
	}
	selfSenderPayload, _ := formalSignedPullBytes(t, addrR, addrB, keyR, 23, 0, "genesis", 0x23, false)
	if rec := postRelay(hmR, &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: 51025,
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY,
		Sender: addrR, Target: addrB, Hop: 0, Payload: selfSenderPayload,
	}, keyR); rec.Code != http.StatusBadRequest {
		t.Fatalf("InvRelayStrictOneHop violated: sender==relayer status=%d want=400", rec.Code)
	}

	                                                                                          
	inactSenderPayload, _ := formalSignedPullBytes(t, addrInactive, addrB, keyInactive, 24, 0, "genesis", 0x24, false)
	if rec := postRelay(hmR, &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: 51025,
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY,
		Sender: addrInactive, Target: addrB, Hop: 0, Payload: inactSenderPayload,
	}, keyInactive); rec.Code != http.StatusForbidden {
		t.Fatalf("InvRelayStrictOneHop violated: inactive sender status=%d want=403", rec.Code)
	}
	inactTargetPayload, _ := formalSignedPullBytes(t, addrA, addrInactive, keyA, 25, 0, "genesis", 0x25, false)
	if rec := postRelay(hmR, &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: 51025,
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY,
		Sender: addrA, Target: addrInactive, Hop: 0, Payload: inactTargetPayload,
	}, keyA); rec.Code != http.StatusForbidden {
		t.Fatalf("InvRelayStrictOneHop violated: inactive target status=%d want=403", rec.Code)
	}
	                                                                       
	if rec := postRelay(hmB, &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: 51025,
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY,
		Sender: addrInactive, Target: addrB, Hop: 1, Payload: pullPayload,
	}, keyInactive); rec.Code != http.StatusForbidden {
		t.Fatalf("InvRelayStrictOneHop violated: inactive hop=1 relayer status=%d want=403", rec.Code)
	}

	                                                                                                   
	spoofPayload, _ := formalSignedPullBytes(t, addrR, addrB, keyR, 26, 0, "genesis", 0x26, false)
	if rec := postRelay(hmR, &pb.QueryRelayEnvelope{
		Version: consensus.QueryRelayVersion, ChainId: 51025,
		Kind: pb.QueryRelayKind_QUERY_RELAY_KIND_PULL_QUERY,
		Sender: addrA, Target: addrB, Hop: 0, Payload: spoofPayload,
	}, keyA); rec.Code != http.StatusUnauthorized {
		t.Fatalf("inner payload sender spoofing status=%d want=401", rec.Code)
	}

	                                                                               
	                                                                                                  
	                                                             
	badVote := consensus.AcceptedFrontierVote{
		Peer: types.NodeID(addrB), RequestDigest: consensus.ComputeAcceptedFrontierRequestDigest(fQuery),
		Status: consensus.AcceptedFrontierStatusBelowTarget, AcceptedHeight: 0,
		ObservedAnchorID: "genesis", TargetHeight: 1, TargetBlockID: "",
	}
	badResp, err := consensus.NewSignedAcceptedFrontierResponse(fQuery, badVote, keyB)
	if err != nil {
		t.Fatalf("sign frontier response: %v", err)
	}
	badResp.Signature[0] ^= 0xff                                                
	badRespBytes, _ := proto.Marshal(badResp)
	malRelaySrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(badRespBytes)
	}))
	defer malRelaySrv.Close()
	malAddr := strings.TrimPrefix(malRelaySrv.URL, "https://")

	smA := sender.NewSenderManager(dbMgr, addrA, "", nil, 1, logger, cfg)
	defer smA.Stop()
	smA.SetHTTPClient(malRelaySrv.Client())
	smA.SetMinerIP(addrR, malAddr)

	rtA := consensus.NewRealTransport(types.NodeID(addrA), dbMgr, smA, context.Background()).(*consensus.RealTransport)
	rtA.SetAddress(addrA)
	rtA.SetSigner(keyA)
	rtA.SetBootstrapPeers(map[types.NodeID]string{types.NodeID(addrR): malAddr})
	var cbCalled atomic.Bool
	if err := rtA.SendRelayedAcceptedFrontier(types.NodeID(addrR), types.NodeID(addrB), fQuery, func(consensus.AcceptedFrontierVote) {
		cbCalled.Store(true)
	}); err == nil || cbCalled.Load() {
		t.Fatalf("RealTransport Anti-Framing violated: err=%v cbCalled=%v (want non-nil err & false)", err, cbCalled.Load())
	}
}
