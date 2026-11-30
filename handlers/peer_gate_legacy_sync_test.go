package handlers

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"dex/config"
	"dex/consensus"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

type peerGateNoLegacyReads struct{ t *testing.T }

func (db peerGateNoLegacyReads) GetAccount(string) (*pb.Account, error) {
	db.t.Fatal("legacy authorization denial must not read an account")
	return nil, nil
}
func (db peerGateNoLegacyReads) Get(string) ([]byte, error) {
	db.t.Fatal("legacy authorization denial must not read state")
	return nil, nil
}
func (db peerGateNoLegacyReads) Scan(string) (map[string][]byte, error) {
	db.t.Fatal("legacy authorization denial must not scan state")
	return nil, nil
}

                                                                             
                                                                                
func TestPeerGateLegacyDenialsPreserveSyncAcrossMinerLifecycle(t *testing.T) {
	for stateIndex, state := range []struct {
		name       string
		registered bool
		joinHeight uint64
		frozen     bool
		wantState  int
	}{
		{name: "unregistered", wantState: -1},
		{name: "probation", registered: true, joinHeight: 1, wantState: int(liveness.StateProbation)},
		{name: "active_without_lease", registered: true, wantState: int(liveness.StateActive)},
		{name: "exited", registered: true, frozen: true, wantState: int(liveness.StateFrozen)},
	} {
		t.Run(state.name, func(t *testing.T) {
			cfg := config.DefaultPeerGateConfig()
			                                                                    
			                                                                  
			cfg.UnknownBurst = 4 * cfg.BanThreshold
			pg := NewPeerGate(cfg, logs.NewNodeLogger("legacy-sync-test", 0))
			t.Cleanup(pg.Stop)
			tracker := liveness.NewTracker(liveness.DefaultConfig())
			pg.livenessTracker = tracker
			pg.dbManager = peerGateNoLegacyReads{t}
			view := &liveness.DirectWriter{}
			for host := 0; host < 5; host++ {
				address := fmt.Sprintf("miner-%d-%d", stateIndex, host)
				ip := fmt.Sprintf("192.0.2.%d", stateIndex*5+host+1)
				if state.registered {
					if _, err := tracker.RegisterMinerAtHeight(view, address, liveness.DefaultConfig().MinStake, state.joinHeight); err != nil {
						t.Fatal(err)
					}
				}
				if state.frozen {
					if err := tracker.RemoveMiner(view, address, 2); err != nil {
						t.Fatal(err)
					}
				}
				if got := tracker.GetMinerState(address); got != state.wantState {
					t.Fatalf("fixture state=%d, want %d", got, state.wantState)
				}
				for _, path := range []string{"/gossipAnyMsg", "/put"} {
					for attempt := 0; attempt < cfg.BanThreshold+1; attempt++ {
						code := peerGateLegacyRequest(pg, path, ip, nil, func(http.ResponseWriter, *http.Request) {
							t.Fatalf("%s from %s reached handler without a trusted lease", path, ip)
						})
						if code != http.StatusForbidden {
							t.Fatalf("%s attempt=%d status=%d, want 403", path, attempt, code)
						}
					}
					if pg.isBanned(ip) || pg.isVerifiedSource(ip) {
						t.Fatalf("legacy denial banned or promoted %s", ip)
					}
					if _, exists := pg.failCounts.Load(ip); exists {
						t.Fatalf("authorization denial allocated a failure counter for %s", ip)
					}
					for _, syncPath := range []string{"/heightquery", "/acceptedfrontier"} {
						called := false
						code := peerGateLegacyRequest(pg, syncPath, ip, nil, func(w http.ResponseWriter, _ *http.Request) {
							called = true
							w.WriteHeader(http.StatusOK)
						})
						if !called || code != http.StatusOK {
							t.Fatalf("%s after repeated legacy denials: called=%v code=%d", syncPath, called, code)
						}
					}
				}
			}
		})
	}
}

func TestPeerGateLegacyDenialsKeepResourceLimitsAndTrustedAccess(t *testing.T) {
	for _, path := range []string{"/gossipAnyMsg", "/put"} {
		t.Run(path, func(t *testing.T) {
			pg := newTestPeerGate(t)
			const unknownIP = "192.0.2.21"
			denied := func(http.ResponseWriter, *http.Request) { t.Fatal("unknown legacy request admitted") }
			if code := peerGateLegacyRequest(pg, path, unknownIP, nil, denied); code != http.StatusForbidden {
				t.Fatalf("first request status=%d, want 403", code)
			}
			if code := peerGateLegacyRequest(pg, path, unknownIP, nil, denied); code != http.StatusTooManyRequests {
				t.Fatalf("exhausted unknown bucket status=%d, want 429", code)
			}
			if pg.isVerifiedSource(unknownIP) || pg.isBanned(unknownIP) {
				t.Fatal("resource rejection changed source authorization")
			}
			const trustedIP = "192.0.2.22"
			pg.promote(trustedIP, "verified-miner")
			called := false
			if code := peerGateLegacyRequest(pg, path, trustedIP, nil, func(w http.ResponseWriter, _ *http.Request) {
				called = true
				w.WriteHeader(http.StatusOK)
			}); !called || code != http.StatusOK {
				t.Fatalf("trusted legacy request called=%v status=%d", called, code)
			}
		})
	}
}

func TestPeerGateBadSignaturesStillBanSynchronization(t *testing.T) {
	consensus.ClearNodePublicKeys()
	consensus.SetNodePublicKeyResolver(nil)
	t.Cleanup(func() {
		consensus.ClearNodePublicKeys()
		consensus.SetNodePublicKeyResolver(nil)
	})
	key := utils.NewKeyManager()
	if err := key.InitKeyRandom(); err != nil {
		t.Fatal(err)
	}
	consensus.RegisterNodePublicKey("alice", key.PublicKeyBytes())
	msg := &pb.PushQuery{
		Address: "alice", Responder: "bob", ChainId: pb.GetDefaultChainID(),
		RequestId: 1, BlockId: "block-original", RequestedHeight: 1,
		Nonce: bytes.Repeat([]byte{7}, consensus.SnowmanQueryNonceSize),
	}
	var err error
	msg.Signature, err = key.Sign(consensus.ComputePushQueryDigest(msg))
	if err != nil {
		t.Fatal(err)
	}
	msg.BlockId = "block-tampered-after-signing"
	body, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	for _, trusted := range []bool{false, true} {
		t.Run(fmt.Sprintf("trusted=%v", trusted), func(t *testing.T) {
			cfg := config.DefaultPeerGateConfig()
			cfg.UnknownBurst = cfg.BanThreshold + 1
			pg := NewPeerGate(cfg, logs.NewNodeLogger("bad-signature-ban-test", 0))
			t.Cleanup(pg.Stop)
			const ip = "192.0.2.23"
			if trusted {
				pg.promote(ip, "alice")
			}
			for attempt := 1; attempt <= cfg.BanThreshold; attempt++ {
				code := peerGateLegacyRequest(pg, "/pushquery", ip, body, func(http.ResponseWriter, *http.Request) {
					t.Fatal("bad signature reached handler")
				})
				if code != http.StatusForbidden {
					t.Fatalf("bad signature attempt=%d status=%d", attempt, code)
				}
				if banned := pg.isBanned(ip); banned != (attempt == cfg.BanThreshold) {
					t.Fatalf("attempt=%d banned=%v threshold=%d", attempt, banned, cfg.BanThreshold)
				}
			}
			if code := peerGateLegacyRequest(pg, "/heightquery", ip, nil, func(http.ResponseWriter, *http.Request) {
				t.Fatal("banned source reached synchronization handler")
			}); code != http.StatusForbidden {
				t.Fatalf("banned height query status=%d, want 403", code)
			}
		})
	}
}

func peerGateLegacyRequest(pg *PeerGate, path, ip string, body []byte, next http.HandlerFunc) int {
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.RemoteAddr = ip + ":23456"
	rr := httptest.NewRecorder()
	pg.Middleware(path, next)(rr, req)
	return rr.Code
}
