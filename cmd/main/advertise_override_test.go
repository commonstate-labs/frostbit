package main

import (
	"context"
	"dex/assetid"
	"dex/config"
	"dex/consensus"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/vm"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func freeTestPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func setupAdvertiseOverrideFixtures(t *testing.T, basePort int) (*config.Config, *config.GenesisConfig, []PeerInfo, []config.BootstrapEndpointConfig) {
	t.Helper()
	peers := make([]PeerInfo, 4)
	endpoints := make([]config.BootstrapEndpointConfig, len(peers))
	for i := range peers {
		peers[i] = testPeerWithIdentity(t, i, true)
		peers[i].Port = strconv.Itoa(basePort + i)
		peers[i].AdvertiseAddr = net.JoinHostPort(fmt.Sprintf("198.51.100.%d", 10+i), peers[i].Port)
		endpoints[i] = config.BootstrapEndpointConfig{Address: peers[i].Address, Endpoint: peers[i].AdvertiseAddr}
	}
	genesisCfg := config.DefaultGenesisConfig()
	genesisCfg.Alloc = map[string]config.GenesisAlloc{
		"default": {Balances: map[string]config.GenesisBalance{
			assetid.FB: {Balance: "1000000000", MinerLockedBalance: vm.MinMinerStake.String()},
		}},
	}
	frostCfg := config.DefaultFrostConfig()
	frostCfg.Enabled = false
	frostCfg.Chains = map[string]config.ChainFrostConfig{}
	cfg := config.DefaultConfig()
	cfg.Frost = frostCfg
	cfg.Server.EnablePprof = false
	cfg.Server.EnableDebugAPI = false
	return cfg, genesisCfg, peers, endpoints
}

func TestGenesisValidatorAdvertiseAddrOverrideGuard(t *testing.T) {
	consensus.ClearNodePublicKeys()
	t.Cleanup(consensus.ClearNodePublicKeys)

	basePort := freeTestPort(t)
	cfg, genesisCfg, peers, endpoints := setupAdvertiseOverrideFixtures(t, basePort)
	listenAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(basePort))
	newEndpoint := net.JoinHostPort("203.0.113.55", strconv.Itoa(basePort))
	valKey := testRuntimeKey(t, testPrivateKeyForIndex(0))

	t.Run("rejects_conflict_when_resume_false", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		opts := runtimeOptions{
			KeyManager:    valKey,
			DataDir:       t.TempDir(),
			BootstrapMode: "genesis",
			Resume:        false,
			BasePort:      basePort,
			ListenAddr:    listenAddr,
			AdvertiseAddr: newEndpoint,
			NoSimulator:   true,
		}
		_, err := startSingleNode(ctx, cfg, genesisCfg, opts, peers, endpoints, nil, len(peers), basePort)
		if err == nil || !strings.Contains(err.Error(), "conflicts with manifest endpoint") {
			t.Fatalf("expected manifest endpoint conflict error, got: %v", err)
		}
	})

	t.Run("rejects_conflict_on_empty_db_even_when_resume_true", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		dataDir := t.TempDir()
		opts := runtimeOptions{
			KeyManager:    valKey,
			DataDir:       dataDir,
			BootstrapMode: "genesis",
			Resume:        true,
			BasePort:      basePort,
			ListenAddr:    listenAddr,
			AdvertiseAddr: newEndpoint,
			NoSimulator:   true,
		}
		_, err := startSingleNode(ctx, cfg, genesisCfg, opts, peers, endpoints, nil, len(peers), basePort)
		if err == nil || !strings.Contains(err.Error(), "requires resuming finalized state with height > 0") {
			t.Fatalf("expected empty-DB bootstrap guard error, got: %v", err)
		}
		mgr, openErr := db.NewManager(nodeDataPath(dataDir, peers[0].Address), logs.NewNodeLogger("check", 0))
		if openErr != nil {
			t.Fatalf("reopen db: %v", openErr)
		}
		defer mgr.Close()
		if raw, getErr := mgr.Get(keys.KeyAccount(peers[0].Address)); getErr == nil && len(raw) > 0 {
			t.Fatal("genesis account should not be seeded after fail-closed advertise-addr refusal")
		}
	})

	t.Run("allows_override_when_resuming_finalized_height_gt_0", func(t *testing.T) {
		dataDir := t.TempDir()
		ctx1, cancel1 := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel1()
		origOpts := runtimeOptions{
			KeyManager:    valKey,
			DataDir:       dataDir,
			BootstrapMode: "genesis",
			Resume:        false,
			BasePort:      basePort,
			ListenAddr:    listenAddr,
			AdvertiseAddr: peers[0].AdvertiseAddr,
			NoSimulator:   true,
		}
		l1, err := startSingleNode(ctx1, cfg, genesisCfg, origOpts, peers, endpoints, nil, len(peers), basePort)
		if err != nil {
			t.Fatalf("initial genesis start: %v", err)
		}
		n1 := l1.Instance()
		blk1 := &pb.Block{
			BlockHash: "block-1-test",
			Header:    &pb.BlockHeader{Height: 1, PrevBlockHash: "genesis", Miner: peers[0].Address},
		}
		if err := n1.DBManager.SaveBlock(blk1); err != nil {
			t.Fatalf("SaveBlock: %v", err)
		}
		if err := n1.DBManager.ForceFlush(); err != nil {
			t.Fatalf("ForceFlush: %v", err)
		}
		stopCtx1, stopCancel1 := context.WithTimeout(context.Background(), 10*time.Second)
		_ = l1.Stop(stopCtx1)
		stopCancel1()

		origManifestEP := peers[0].AdvertiseAddr
		migPort := freeTestPort(t)
		migListen := net.JoinHostPort("127.0.0.1", strconv.Itoa(migPort))
		migEndpoint := net.JoinHostPort("203.0.113.55", strconv.Itoa(migPort))
		ctx2, cancel2 := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel2()
		migOpts := runtimeOptions{
			KeyManager:    valKey,
			DataDir:       dataDir,
			BootstrapMode: "genesis",
			Resume:        true,
			BasePort:      migPort,
			ListenAddr:    migListen,
			AdvertiseAddr: migEndpoint,
			NoSimulator:   true,
		}
		l2, err := startSingleNode(ctx2, cfg, genesisCfg, migOpts, peers, endpoints, nil, len(peers), migPort)
		if err != nil {
			t.Fatalf("resumed migrated start failed: %v", err)
		}
		t.Cleanup(func() {
			stopCtx2, stopCancel2 := context.WithTimeout(context.Background(), 10*time.Second)
			defer stopCancel2()
			_ = l2.Stop(stopCtx2)
		})
		if got := nodeAdvertiseAddr(l2.Instance()); got != migEndpoint {
			t.Fatalf("resumed advertise_addr = %q, want %q", got, migEndpoint)
		}
		if peers[0].AdvertiseAddr != origManifestEP {
			t.Fatalf("manifest peers[0].AdvertiseAddr mutated to %q, want %q", peers[0].AdvertiseAddr, origManifestEP)
		}
	})

	t.Run("non_genesis_latejoin_unrestricted", func(t *testing.T) {
		obsPort := freeTestPort(t)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		obsKey := testRuntimeKey(t, testPrivateKeyForIndex(99))
		wantAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(obsPort))
		opts := runtimeOptions{
			KeyManager:    obsKey,
			DataDir:       filepath.Join(t.TempDir(), "latejoin"),
			BootstrapMode: "latejoin",
			Resume:        false,
			BasePort:      obsPort,
			ListenAddr:    wantAddr,
			AdvertiseAddr: wantAddr,
			NoSimulator:   true,
		}
		l, err := startSingleNode(ctx, cfg, genesisCfg, opts, peers, endpoints, nil, len(peers), obsPort)
		if err != nil {
			t.Fatalf("latejoin start failed: %v", err)
		}
		t.Cleanup(func() {
			stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer stopCancel()
			_ = l.Stop(stopCtx)
		})
		if got := nodeAdvertiseAddr(l.Instance()); got != wantAddr {
			t.Fatalf("latejoin advertise_addr = %q, want %q", got, wantAddr)
		}
	})
}
