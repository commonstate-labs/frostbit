package main

import (
	"errors"
	"math"
	"reflect"
	"testing"

	"dex/config"
	"dex/consensus"
	"dex/keys"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

func TestLocalObserverReplayRole(t *testing.T) {
	const loopback = "127.0.0.1:16020"
	const remote = "192.0.2.1:16020"
	for _, tc := range []struct {
		name                    string
		chain                   uint64
		mode                    BootstrapMode
		observer, miner         bool
		listen, advertise, peer string
		valid                   bool
	}{
		{"local observer", 51520, LateJoin, true, false, loopback, loopback, loopback, true},
		{"miner", 51520, LateJoin, true, true, loopback, loopback, loopback, false},
		{"ordinary node", 51520, LateJoin, false, false, loopback, loopback, loopback, false},
		{"genesis", 51520, GenesisBootstrap, true, false, loopback, loopback, loopback, false},
		{"wallet chain observer", 50120, LateJoin, true, false, loopback, loopback, loopback, true},
		{"wallet chain miner", 50120, LateJoin, true, true, loopback, loopback, loopback, false},
		{"wallet chain remote peer", 50120, LateJoin, true, false, loopback, loopback, remote, false},
		{"other chain", 50121, LateJoin, true, false, loopback, loopback, loopback, false},
		{"remote listen", 51520, LateJoin, true, false, remote, loopback, loopback, false},
		{"remote advertise", 51520, LateJoin, true, false, loopback, remote, loopback, false},
		{"remote bootstrap", 51520, LateJoin, true, false, loopback, loopback, remote, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := runtimeOptions{ExplorerObserver: tc.observer, ListenAddr: tc.listen}
			peer := PeerInfo{IsMiner: tc.miner, AdvertiseAddr: tc.advertise}
			err := validateLocalObserverReplay(opts, tc.chain, tc.mode, peer, []BootstrapEndpoint{{Endpoint: tc.peer}})
			if (err == nil) != tc.valid {
				t.Fatalf("expected valid=%t, got %v", tc.valid, err)
			}
		})
	}
}

func TestLocalObserverReplaySyncConfig(t *testing.T) {
	cfg := config.DefaultConfig()
	want := consensus.NewRuntimeConfig(cfg.Consensus, cfg.Window)
	for _, observer := range []bool{false, true} {
		cfg.ExplorerObserver = observer
		for _, replay := range []bool{false, true} {
			expected := *want
			if observer && replay {
				expected.Sync.DeepLagStateSyncThreshold = math.MaxUint64
			}
			if got := nodeConsensusConfig(cfg, replay); !reflect.DeepEqual(got, &expected) {
				t.Fatalf("unexpected consensus settings observer=%t replay=%t: %+v", observer, replay, got)
			}
		}
	}
}

func TestLocalObserverReplayChecksPersistedRole(t *testing.T) {
	for _, tc := range []struct {
		found, miner, readErr, valid bool
	}{{false, false, false, true}, {true, false, false, true}, {true, true, false, false}, {false, false, true, false}} {
		data, err := proto.Marshal(&pb.Account{Address: "observer", IsMiner: tc.miner})
		if err != nil {
			t.Fatal(err)
		}
		reads := 0
		err = checkObserverAccount(func(key string) ([]byte, bool, error) {
			reads++
			if key != keys.KeyAccount("observer") {
				t.Fatalf("unexpected state read %q", key)
			}
			if tc.readErr {
				return nil, false, errors.New("unavailable")
			}
			return data, tc.found, nil
		}, "observer")
		if (err == nil) != tc.valid || reads != 1 {
			t.Fatalf("unexpected result %+v: reads=%d, err=%v", tc, reads, err)
		}
	}
}
