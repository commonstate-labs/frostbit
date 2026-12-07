package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"dex/config"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/utils"
	"google.golang.org/protobuf/proto"
)

func TestArchiveRetiredMinerKeepsDataAccessWithoutConsensusAuthority(t *testing.T) {
	for _, phase := range []string{"active", "frozen", "refunded", "refunded-after-tracker-restart"} {
		t.Run(phase, func(t *testing.T) {
			hm, store := newFrostQueryTestHandler(t)
			defer store.Close()
			key := archiveServicePeerTestSigner(t, 662031)
			address, err := utils.AddressFromSecp256k1PubKey(key.PublicKeyBytes())
			if err != nil {
				t.Fatal(err)
			}
			bls, err := key.BLSPublicKeyBytes()
			if err != nil {
				t.Fatal(err)
			}
			account := &pb.Account{Address: address, IsMiner: phase == "active", Ip: "192.0.2.31:6000", RewardAddress: address, PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): key.PublicKeyBytes(),
				int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2):        bls,
			}}}
			enqueueProto(t, store, keys.KeyAccount(address), account)
			store.EnqueueSet(keys.KeyMinerBLSPublicKeyOwner(bls), address)
			if err := store.ForceFlush(); err != nil {
				t.Fatal(err)
			}
			tracker := liveness.NewTracker(liveness.DefaultConfig())
			writer := &liveness.DirectWriter{}
			if _, err := tracker.RegisterMinerAtHeight(writer, address, liveness.DefaultConfig().MinStake, 0); err != nil {
				t.Fatal(err)
			}
			if phase != "active" {
				if err := tracker.RemoveMiner(writer, address, 100); err != nil {
					t.Fatal(err)
				}
			}
			if phase == "refunded" || phase == "refunded-after-tracker-restart" {
				if err := tracker.UnregisterMinersBatch(writer, []string{address}); err != nil {
					t.Fatal(err)
				}
			}
			if phase == "refunded-after-tracker-restart" {
				tracker = liveness.NewTracker(liveness.DefaultConfig())
			}
			cfg := config.DefaultConfig()
			cfg.Network.AdvertiseHost = "192.0.2.32"
			cfg.Server.EnableDebugAPI = false
			hm.cfg = cfg
			pg := NewPeerGate(config.DefaultPeerGateConfig(), logs.NewNodeLogger("retired-archive", 0))
			defer pg.Stop()
			pg.livenessTracker, pg.dbManager = tracker, store
			hm.peerGate = pg
			for _, route := range []string{"/getblock", "/getsyncblocks"} {
				req := httptest.NewRequest(http.MethodPost, route, nil)
				req.RemoteAddr = "192.0.2.31:22345"
				req.Header.Set("X-Node-Address", address)
				if !hm.allowArchiveDataRequest(req) || !hm.authorizeArchiveDataRequest(req) {
					t.Fatalf("%s miner cannot read %s", phase, route)
				}
				req.RemoteAddr = "198.51.100.99:22345"
				if hm.allowArchiveDataRequest(req) || hm.authorizeArchiveDataRequest(req) {
					t.Fatal("wrong source IP acquired data access")
				}
			}
			if phase != "active" && (pg.isMiner(address) || tracker.IsActiveOrProbation(address)) {
				t.Fatal("read access revived consensus eligibility")
			}
			if pg.isVerifiedSource("192.0.2.31") {
				t.Fatal("archive reads promoted an unverified source lease")
			}
		})
	}
}

func TestRetiredMinerArchiveIdentityRequiresPermanentBindingWithConstantIO(t *testing.T) {
	key := archiveServicePeerTestSigner(t, 662032)
	address, err := utils.AddressFromSecp256k1PubKey(key.PublicKeyBytes())
	if err != nil {
		t.Fatal(err)
	}
	bls, err := key.BLSPublicKeyBytes()
	if err != nil {
		t.Fatal(err)
	}
	base := &pb.Account{Address: address, RewardAddress: address, Ip: "192.0.2.44:6000", PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
		int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): key.PublicKeyBytes(), int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2): bls,
	}}}
	for _, tc := range []struct {
		name      string
		mutate    func(*pb.Account)
		owner     string
		readError bool
		want      bool
		reads     int
	}{
		{name: "registered-history", owner: address, want: true, reads: 1},
		{name: "normal-account-with-endpoint", mutate: func(a *pb.Account) { a.PublicKeys = nil }},
		{name: "missing-owner", reads: 1},
		{name: "another-owner", owner: "0x0000000000000000000000000000000000000001", reads: 1},
		{name: "read-error", owner: address, readError: true, reads: 1},
		{name: "address-key-mismatch", mutate: func(a *pb.Account) { a.Address = "0x0000000000000000000000000000000000000001" }},
		{name: "invalid-secp", mutate: func(a *pb.Account) { a.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)] = []byte{2} }},
		{name: "invalid-bls", mutate: func(a *pb.Account) { a.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)] = []byte{1, 2, 3} }},
		{name: "active-but-unregistered", mutate: func(a *pb.Account) { a.IsMiner = true }},
		{name: "missing-fixed-reward", mutate: func(a *pb.Account) { a.RewardAddress = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := proto.Clone(base).(*pb.Account)
			if tc.mutate != nil {
				tc.mutate(account)
			}
			reads := 0
			got := retiredMinerArchiveIdentity(account, address, func(k string) ([]byte, error) {
				reads++
				if k != keys.KeyMinerBLSPublicKeyOwner(bls) {
					t.Fatalf("unexpected identity read %s", k)
				}
				if tc.readError {
					return nil, errors.New("unavailable")
				}
				return []byte(tc.owner), nil
			})
			if got != tc.want || reads != tc.reads {
				t.Fatalf("admission=%v reads=%d want=%v/%d", got, reads, tc.want, tc.reads)
			}
		})
	}
}

func TestRetiredMinerArchiveIdentitySupportsBLS12381WithConstantIO(t *testing.T) {
	key := archiveServicePeerTestSigner(t, 662033)
	address, err := utils.AddressFromSecp256k1PubKey(key.PublicKeyBytes())
	if err != nil {
		t.Fatal(err)
	}
	bnPub, err := key.BLSPublicKeyBytes()
	if err != nil {
		t.Fatal(err)
	}
	bls12381Pub := key.GetBLS12381PublicKeyBytes()
	wantOwnerKey := keys.KeyMinerBLS12381PublicKeyOwner(bls12381Pub)

	for _, tc := range []struct {
		name      string
		keysMap   map[int32][]byte
		owner     string
		readError bool
		want      bool
		reads     int
	}{
		{
			name: "bls12381-only-registered",
			keysMap: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): key.PublicKeyBytes(),
				int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2):         bls12381Pub,
			},
			owner: address, want: true, reads: 1,
		},
		{
			name: "dual-key-registered-single-read",
			keysMap: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): key.PublicKeyBytes(),
				int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2):        bnPub,
				int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2):         bls12381Pub,
			},
			owner: address, want: true, reads: 1,
		},
		{
			name: "bls12381-missing-owner",
			keysMap: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): key.PublicKeyBytes(),
				int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2):         bls12381Pub,
			},
			want: false, reads: 1,
		},
		{
			name: "bls12381-wrong-owner",
			keysMap: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): key.PublicKeyBytes(),
				int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2):         bls12381Pub,
			},
			owner: "0x0000000000000000000000000000000000000001", want: false, reads: 1,
		},
		{
			name: "bls12381-read-error",
			keysMap: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): key.PublicKeyBytes(),
				int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2):         bls12381Pub,
			},
			owner: address, readError: true, want: false, reads: 1,
		},
		{
			name: "bls12381-invalid-encoding-zero-io",
			keysMap: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): key.PublicKeyBytes(),
				int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2):         []byte{1, 2, 3},
			},
			owner: address, want: false, reads: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &pb.Account{
				Address: address, RewardAddress: address, Ip: "192.0.2.45:6000",
				PublicKeys: &pb.PublicKeys{Keys: tc.keysMap},
			}
			reads := 0
			got := retiredMinerArchiveIdentity(account, address, func(k string) ([]byte, error) {
				reads++
				if k != wantOwnerKey {
					t.Fatalf("unexpected identity read %s want %s", k, wantOwnerKey)
				}
				if tc.readError {
					return nil, errors.New("unavailable")
				}
				return []byte(tc.owner), nil
			})
			if got != tc.want || reads != tc.reads {
				t.Fatalf("admission=%v reads=%d want=%v/%d", got, reads, tc.want, tc.reads)
			}
		})
	}
}
