package handlers

import (
	"bytes"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"dex/config"
	"dex/consensus"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

type peerGateExitDB struct {
	*peerGateTestDB
	accountReads, pointReads, scans int
}

func (db *peerGateExitDB) GetAccount(address string) (*pb.Account, error) {
	db.accountReads++
	return db.peerGateTestDB.GetAccount(address)
}
func (db *peerGateExitDB) Get(key string) ([]byte, error) {
	db.pointReads++
	return db.peerGateTestDB.Get(key)
}
func (db *peerGateExitDB) Scan(prefix string) (map[string][]byte, error) {
	db.scans++
	return db.peerGateTestDB.Scan(prefix)
}

type peerGateExitFixture struct {
	pg      *PeerGate
	db      *peerGateExitDB
	tracker *liveness.Tracker
	key     *utils.KeyManager
}

const exitPeerIP = "192.0.2.31"

func newPeerGateExitFixture(t *testing.T, joinHeight uint64) *peerGateExitFixture {
	t.Helper()
	consensus.ClearNodePublicKeys()
	t.Cleanup(consensus.ClearNodePublicKeys)
	key := utils.NewKeyManager()
	if err := key.InitKeyRandom(); err != nil {
		t.Fatal(err)
	}
	consensus.RegisterNodePublicKey("exiting", key.PublicKeyBytes())
	db := &peerGateExitDB{peerGateTestDB: &peerGateTestDB{accounts: map[string]*pb.Account{
		"exiting": {Address: "exiting", IsMiner: true, Ip: exitPeerIP + ":6000", PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): key.PublicKeyBytes(),
		}}},
	}}}
	cfg := config.DefaultPeerGateConfig()
	cfg.UnknownBurst, cfg.SyncBurst, cfg.TrustedBurst = 128, 128, 128
	pg := NewPeerGate(cfg, logs.NewNodeLogger("exit-sync-test", 0))
	t.Cleanup(pg.Stop)
	tracker := liveness.NewTracker(liveness.DefaultConfig())
	if _, err := tracker.RegisterMinerAtHeight(&liveness.DirectWriter{}, "exiting", liveness.DefaultConfig().MinStake, joinHeight); err != nil {
		t.Fatal(err)
	}
	pg.dbManager, pg.livenessTracker = db, tracker
	return &peerGateExitFixture{pg: pg, db: db, tracker: tracker, key: key}
}

func (f *peerGateExitFixture) exit(t *testing.T) {
	t.Helper()
	f.db.accounts["exiting"].IsMiner = false
	if err := f.tracker.RemoveMiner(&liveness.DirectWriter{}, "exiting", 952); err != nil {
		t.Fatal(err)
	}
	if f.tracker.GetMinerState("exiting") != int(liveness.StateFrozen) {
		t.Fatal("exit fixture did not enter Frozen")
	}
}

func (f *peerGateExitFixture) body(t *testing.T, path string, badSignature bool) []byte {
	t.Helper()
	var msg proto.Message
	var err error
	switch path {
	case "/pushquery":
		q := &pb.PushQuery{Address: "exiting", Responder: "receiver", RequestId: 9, ChainId: pb.GetDefaultChainID(), BlockId: "block-952", RequestedHeight: 952, Nonce: bytes.Repeat([]byte{1}, consensus.SnowmanQueryNonceSize)}
		q.Signature, err = f.key.Sign(consensus.ComputePushQueryDigest(q))
		if badSignature {
			q.BlockId = "tampered"
		}
		msg = q
	case "/pullquery":
		q := &pb.PullQuery{Address: "exiting", Responder: "receiver", RequestId: 9, ChainId: pb.GetDefaultChainID(), BlockId: "block-952", RequestedHeight: 952, Nonce: bytes.Repeat([]byte{1}, consensus.SnowmanQueryNonceSize)}
		q.Signature, err = f.key.Sign(consensus.ComputePullQueryDigest(q))
		if badSignature {
			q.BlockId = "tampered"
		}
		msg = q
	case "/chits":
		q := &pb.Chits{Address: "exiting", Requester: "receiver", RequestId: 9, ChainId: pb.GetDefaultChainID(), QueryNonce: bytes.Repeat([]byte{1}, consensus.SnowmanQueryNonceSize), ChitSignature: []byte("only-the-query-manager-can-verify-this")}
		if badSignature {
			q.ChitSignature = nil                                                               
		}
		msg = q
	default:
		t.Fatalf("unsupported fixture route %s", path)
	}
	if err != nil {
		t.Fatal(err)
	}
	body, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestPeerGateExitHeightSkewRejectsWithoutBanningSync(t *testing.T) {
	for _, path := range []string{"/pushquery", "/pullquery", "/chits"} {
		for _, trusted := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/trusted=%v", path, trusted), func(t *testing.T) {
				f := newPeerGateExitFixture(t, 0)
				body := f.body(t, path, false)                                         
				var lease *TrustedEntry
				var seen int64
				if trusted {
					f.pg.promote(exitPeerIP, "exiting")
					lease = f.pg.trustedIPs[exitPeerIP]
					seen = time.Now().Add(-time.Minute).Unix()
					atomic.StoreInt64(&lease.LastSeen, seen)
				}
				f.exit(t)                                          
				for i := 0; i < f.pg.banThreshold+2; i++ {
					if code := peerGateLegacyRequest(f.pg, path, exitPeerIP, body, func(http.ResponseWriter, *http.Request) { t.Fatal("exited peer reached consensus handler") }); code != http.StatusForbidden {
						t.Fatalf("request %d: status=%d", i, code)
					}
				}
				assertPeerGateExitSync(t, f.pg, exitPeerIP, http.StatusOK)
				if _, exists := f.pg.failCounts.Load(exitPeerIP); exists {
					t.Fatal("ineligible traffic acquired an abuse counter")
				}
				if f.pg.isVerifiedSource(exitPeerIP) != trusted {
					t.Fatal("denial promoted or deleted the existing source lease")
				}
				if lease != nil && atomic.LoadInt64(&lease.LastSeen) != seen {
					t.Fatal("ineligible traffic extended the source lease")
				}
				if f.db.accountReads != f.pg.banThreshold+2 || f.db.pointReads != 0 || f.db.scans != 0 {
					t.Fatalf("unexpected IO: accounts=%d point=%d scans=%d", f.db.accountReads, f.db.pointReads, f.db.scans)
				}
			})
		}
	}
}

func assertPeerGateExitSync(t *testing.T, pg *PeerGate, ip string, want int) {
	t.Helper()
	for _, path := range []string{"/heightquery", "/acceptedfrontier"} {
		called := false
		code := peerGateLegacyRequest(pg, path, ip, nil, func(w http.ResponseWriter, _ *http.Request) { called = true; w.WriteHeader(http.StatusOK) })
		if code != want || called != (want == http.StatusOK) {
			t.Fatalf("sync after exit: %s status=%d called=%v, want=%d", path, code, called, want)
		}
	}
}

func TestPeerGateExitInvalidTrafficStillBans(t *testing.T) {
	for _, path := range []string{"/pushquery", "/pullquery", "/chits"} {
		for _, invalid := range []string{"signature", "source", "malformed"} {
			for _, trusted := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/trusted=%v", path, invalid, trusted), func(t *testing.T) {
					f := newPeerGateExitFixture(t, 0)
					f.exit(t)
					body := f.body(t, path, invalid == "signature")
					ip := exitPeerIP
					if invalid == "source" {
						ip = "198.51.100.99"
					}
					if invalid == "malformed" {
						body = []byte{0xff}
					}
					if trusted {
						f.pg.promote(ip, "exiting")
					}
					for i := 1; i <= f.pg.banThreshold; i++ {
						if code := peerGateLegacyRequest(f.pg, path, ip, body, func(http.ResponseWriter, *http.Request) { t.Fatal("invalid traffic reached handler") }); code != http.StatusForbidden {
							t.Fatalf("request %d: status=%d", i, code)
						}
						if f.pg.isBanned(ip) != (i == f.pg.banThreshold) {
							t.Fatalf("ban threshold changed at request %d", i)
						}
					}
					assertPeerGateExitSync(t, f.pg, ip, http.StatusForbidden)
				})
			}
		}
	}
}

func TestPeerGateExitLegacyLeaseDoesNotRetainMiningAuthority(t *testing.T) {
	for _, path := range []string{"/put", "/gossipAnyMsg"} {
		t.Run(path, func(t *testing.T) {
			f := newPeerGateExitFixture(t, 0)
			f.pg.promote(exitPeerIP, "exiting")
			if code := peerGateLegacyRequest(f.pg, path, exitPeerIP, nil, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }); code != http.StatusOK {
				t.Fatalf("Active legacy request status=%d", code)
			}
			f.exit(t)
			for i := 0; i < f.pg.banThreshold+2; i++ {
				if code := peerGateLegacyRequest(f.pg, path, exitPeerIP, nil, func(http.ResponseWriter, *http.Request) { t.Fatal("stale trusted lease authorized exited miner") }); code != http.StatusForbidden {
					t.Fatalf("Frozen legacy request status=%d", code)
				}
			}
			assertPeerGateExitSync(t, f.pg, exitPeerIP, http.StatusOK)
			if !f.pg.isVerifiedSource(exitPeerIP) || f.db.accountReads != 0 || f.db.pointReads != 0 || f.db.scans != 0 {
				t.Fatal("legacy eligibility check dropped source lease or added DB IO with tracker")
			}
		})
	}
}

func TestPeerGateExitHostnameCompatibilityAndProbation(t *testing.T) {
	for _, path := range []string{"/pushquery", "/pullquery", "/chits"} {
		for _, joinHeight := range []uint64{0, 1} {
			t.Run(fmt.Sprintf("%s/join=%d", path, joinHeight), func(t *testing.T) {
				f := newPeerGateExitFixture(t, joinHeight)
				f.db.accounts["exiting"].Ip = "miner.example.test:6000"
				body := f.body(t, path, false)
				if code := peerGateLegacyRequest(f.pg, path, exitPeerIP, body, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }); code != http.StatusOK {
					t.Fatalf("eligible hostname source status=%d", code)
				}
				if f.pg.isVerifiedSource(exitPeerIP) {
					t.Fatal("hostname source obtained a bound lease")
				}
				f.exit(t)
				for i := 0; i < f.pg.banThreshold+2; i++ {
					if code := peerGateLegacyRequest(f.pg, path, exitPeerIP, body, func(http.ResponseWriter, *http.Request) { t.Fatal("exited hostname source reached handler") }); code != http.StatusForbidden {
						t.Fatalf("ineligible hostname source status=%d", code)
					}
				}
				assertPeerGateExitSync(t, f.pg, exitPeerIP, http.StatusOK)
			})
		}
	}
}

func TestPeerGateExitAdmissionReadBounds(t *testing.T) {
	for _, path := range []string{"/pushquery", "/pullquery"} {
		for _, cold := range []bool{false, true} {
			for _, count := range []int{19, 20, 21} {
				t.Run(fmt.Sprintf("%s/cold=%v/N=%d", path, cold, count), func(t *testing.T) {
					f := newPeerGateExitFixture(t, 0)
					body := f.body(t, path, false)
					f.exit(t)
					if cold {
						consensus.ClearNodePublicKeys()
					}
					for i := 0; i < count; i++ {
						if code := peerGateLegacyRequest(f.pg, path, exitPeerIP, body, func(http.ResponseWriter, *http.Request) { t.Fatal("exited sender admitted") }); code != http.StatusForbidden {
							t.Fatalf("status=%d", code)
						}
					}
					want := count
					if cold {
						want++                                                          
					}
					if f.db.accountReads != want || f.db.pointReads != 0 || f.db.scans != 0 {
						t.Fatalf("N=%d accounts=%d want=%d points=%d scans=%d", count, f.db.accountReads, want, f.db.pointReads, f.db.scans)
					}
				})
			}
		}
	}
}
