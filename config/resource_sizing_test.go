package config

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResolveResourceLimitsMatrix(t *testing.T) {
	const (
		MiB = int64(1 << 20)
		GiB = uint64(1 << 30)
	)
	tests := []struct {
		name              string
		profile           ResourceProfile
		blockCache        int64
		memTable          int64
		compactors        int
		maxOpenFiles      int
		vmCommit          int
		writeQ            int
		workers           int
		ctrlWorkers       int
		senderQ           int
		gossipIn          int
		gossipPerPeer     int
		archServe         int
		archOrd           int
		archProof         int
		liveServe         int
		pgMax             int
		pgReserve         int
		pgTxBatch         int
		txMsgQ            int
		txMaxPending      int
		txCache           int
		serverMaxConn     int
	}{
		{
			name: "1C2G", profile: ResourceProfile{CPU: 1, MemoryBytes: 2 * GiB, NoFileLimit: 65536},
			blockCache: 32 * MiB, memTable: 8 * MiB, compactors: 1, maxOpenFiles: 512, vmCommit: 2, writeQ: 8000,
			workers: 16, ctrlWorkers: 6, senderQ: 1000, gossipIn: 8192, gossipPerPeer: 4096,
			archServe: 2, archOrd: 1, archProof: 1, liveServe: 20,
			pgMax: 256, pgReserve: 64, pgTxBatch: 8, txMsgQ: 10000, txMaxPending: 10000, txCache: 10000, serverMaxConn: 1024,
		},
		{
			name: "4C8G", profile: ResourceProfile{CPU: 4, MemoryBytes: 8 * GiB, NoFileLimit: 65536},
			blockCache: 128 * MiB, memTable: 8 * MiB, compactors: 2, maxOpenFiles: 512, vmCommit: 2, writeQ: 8000,
			workers: 16, ctrlWorkers: 6, senderQ: 1000, gossipIn: 8192, gossipPerPeer: 4096,
			archServe: 2, archOrd: 1, archProof: 1, liveServe: 20,
			pgMax: 256, pgReserve: 64, pgTxBatch: 8, txMsgQ: 10000, txMaxPending: 10000, txCache: 10000, serverMaxConn: 1024,
		},
		{
			name: "8C16G", profile: ResourceProfile{CPU: 8, MemoryBytes: 16 * GiB, NoFileLimit: 65536},
			blockCache: 256 * MiB, memTable: 16 * MiB, compactors: 2, maxOpenFiles: 1024, vmCommit: 4, writeQ: 16000,
			workers: 24, ctrlWorkers: 10, senderQ: 2000, gossipIn: 16384, gossipPerPeer: 8192,
			archServe: 4, archOrd: 2, archProof: 2, liveServe: 32,
			pgMax: 512, pgReserve: 128, pgTxBatch: 16, txMsgQ: 20000, txMaxPending: 20000, txCache: 20000, serverMaxConn: 1024,
		},
		{
			name: "16C32G", profile: ResourceProfile{CPU: 16, MemoryBytes: 32 * GiB, NoFileLimit: 65536},
			blockCache: 512 * MiB, memTable: 32 * MiB, compactors: 4, maxOpenFiles: 2048, vmCommit: 8, writeQ: 32000,
			workers: 40, ctrlWorkers: 16, senderQ: 4000, gossipIn: 32768, gossipPerPeer: 16384,
			archServe: 8, archOrd: 4, archProof: 4, liveServe: 64,
			pgMax: 1024, pgReserve: 256, pgTxBatch: 32, txMsgQ: 40000, txMaxPending: 30000, txCache: 40000, serverMaxConn: 2048,
		},
		{
			name: "32C64G", profile: ResourceProfile{CPU: 32, MemoryBytes: 64 * GiB, NoFileLimit: 65536},
			blockCache: 1024 * MiB, memTable: 32 * MiB, compactors: 6, maxOpenFiles: 2048, vmCommit: 8, writeQ: 32000,
			workers: 40, ctrlWorkers: 16, senderQ: 4000, gossipIn: 32768, gossipPerPeer: 16384,
			archServe: 12, archOrd: 6, archProof: 4, liveServe: 64,
			pgMax: 2048, pgReserve: 512, pgTxBatch: 64, txMsgQ: 40000, txMaxPending: 30000, txCache: 50000, serverMaxConn: 4096,
		},
		{
			name: "16C8G_low_mem", profile: ResourceProfile{CPU: 16, MemoryBytes: 8 * GiB, NoFileLimit: 65536},
			blockCache: 128 * MiB, memTable: 8 * MiB, compactors: 4, maxOpenFiles: 2048, vmCommit: 8, writeQ: 32000,
			workers: 40, ctrlWorkers: 16, senderQ: 4000, gossipIn: 32768, gossipPerPeer: 16384,
			archServe: 4, archOrd: 2, archProof: 2, liveServe: 24,
			pgMax: 1024, pgReserve: 256, pgTxBatch: 32, txMsgQ: 40000, txMaxPending: 30000, txCache: 40000, serverMaxConn: 2048,
		},
		{
			name: "8C4G_gomemlimit", profile: ResourceProfile{CPU: 8, MemoryBytes: 4 * GiB, NoFileLimit: 65536},
			blockCache: 64 * MiB, memTable: 8 * MiB, compactors: 2, maxOpenFiles: 1024, vmCommit: 4, writeQ: 16000,
			workers: 24, ctrlWorkers: 10, senderQ: 2000, gossipIn: 16384, gossipPerPeer: 8192,
			archServe: 2, archOrd: 1, archProof: 1, liveServe: 20,
			pgMax: 512, pgReserve: 128, pgTxBatch: 16, txMsgQ: 20000, txMaxPending: 20000, txCache: 20000, serverMaxConn: 1024,
		},
		{
			name: "VPS_96pct_16G", profile: ResourceProfile{CPU: 8, MemoryBytes: 155 * GiB / 10, NoFileLimit: 65536},
			blockCache: 256 * MiB, memTable: 16 * MiB, compactors: 2, maxOpenFiles: 1024, vmCommit: 4, writeQ: 16000,
			workers: 24, ctrlWorkers: 10, senderQ: 2000, gossipIn: 16384, gossipPerPeer: 8192,
			archServe: 4, archOrd: 2, archProof: 2, liveServe: 32,
			pgMax: 512, pgReserve: 128, pgTxBatch: 16, txMsgQ: 20000, txMaxPending: 20000, txCache: 20000, serverMaxConn: 1024,
		},
		{
			name: "VPS_96pct_32G", profile: ResourceProfile{CPU: 16, MemoryBytes: 313 * GiB / 10, NoFileLimit: 65536},
			blockCache: 512 * MiB, memTable: 32 * MiB, compactors: 4, maxOpenFiles: 2048, vmCommit: 8, writeQ: 32000,
			workers: 40, ctrlWorkers: 16, senderQ: 4000, gossipIn: 32768, gossipPerPeer: 16384,
			archServe: 8, archOrd: 4, archProof: 4, liveServe: 64,
			pgMax: 1024, pgReserve: 256, pgTxBatch: 32, txMsgQ: 40000, txMaxPending: 30000, txCache: 40000, serverMaxConn: 2048,
		},
		{
			name: "VPS_96pct_64G", profile: ResourceProfile{CPU: 32, MemoryBytes: 628 * GiB / 10, NoFileLimit: 65536},
			blockCache: 992 * MiB, memTable: 32 * MiB, compactors: 6, maxOpenFiles: 2048, vmCommit: 8, writeQ: 32000,
			workers: 40, ctrlWorkers: 16, senderQ: 4000, gossipIn: 32768, gossipPerPeer: 16384,
			archServe: 12, archOrd: 6, archProof: 4, liveServe: 64,
			pgMax: 2048, pgReserve: 512, pgTxBatch: 64, txMsgQ: 40000, txMaxPending: 30000, txCache: 50000, serverMaxConn: 4096,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := defaultConfigBase()
			cfg.ResolveResourceLimitsForProfile(tt.profile)
			if cfg.Database.BlockCacheSizeDB != tt.blockCache || cfg.Database.MemTableSize != tt.memTable ||
				cfg.Database.NumCompactors != tt.compactors || cfg.Database.MaxOpenFiles != tt.maxOpenFiles ||
				cfg.Database.FinalizedVMCommitConcurrency != tt.vmCommit || cfg.Database.WriteQueueSize != tt.writeQ {
				t.Fatalf("Database mismatch: got %+v", cfg.Database)
			}
			if cfg.Sender.WorkerCount != tt.workers || cfg.Sender.ControlWorkerCount != tt.ctrlWorkers ||
				cfg.Sender.QueueCapacity != tt.senderQ || cfg.Sender.TxGossipInputCapacity != tt.gossipIn ||
				cfg.Sender.TxGossipMaxPendingPerPeer != tt.gossipPerPeer ||
				cfg.Sender.ArchiveServeConcurrency != tt.archServe || cfg.Sender.ArchiveOrdinaryConcurrency != tt.archOrd ||
				cfg.Sender.ArchiveProofConcurrency != tt.archProof || cfg.Sender.LiveBlockServeConcurrency != tt.liveServe {
				t.Fatalf("Sender mismatch: got %+v", cfg.Sender)
			}
			if cfg.PeerGate.MaxInflight != tt.pgMax || cfg.PeerGate.ConsensusReserve != tt.pgReserve ||
				cfg.PeerGate.TxBatchMaxInflight != tt.pgTxBatch {
				t.Fatalf("PeerGate mismatch: got %d/%d/%d", cfg.PeerGate.MaxInflight, cfg.PeerGate.ConsensusReserve, cfg.PeerGate.TxBatchMaxInflight)
			}
			if cfg.TxPool.MessageQueueSize != tt.txMsgQ || cfg.TxPool.MaxPendingTxs != tt.txMaxPending ||
				cfg.TxPool.PendingTxCacheSize != tt.txCache || cfg.TxPool.ShortPendingTxCacheSize != tt.txCache ||
				cfg.TxPool.CacheTxSize != tt.txCache || cfg.TxPool.ShortTxCacheSize != tt.txCache {
				t.Fatalf("TxPool mismatch: got msgQ=%d pending=%d caches=%d/%d/%d/%d",
					cfg.TxPool.MessageQueueSize, cfg.TxPool.MaxPendingTxs,
					cfg.TxPool.PendingTxCacheSize, cfg.TxPool.ShortPendingTxCacheSize, cfg.TxPool.CacheTxSize, cfg.TxPool.ShortTxCacheSize)
			}
			if cfg.Server.MaxConnections != tt.serverMaxConn {
				t.Fatalf("Server.MaxConnections = %d, want %d", cfg.Server.MaxConnections, tt.serverMaxConn)
			}
		})
	}
}

func TestResolveResourceLimitsRespectsLowNoFile(t *testing.T) {
	tests := []struct {
		nofile   uint64
		wantOpen int
		wantConn int
	}{
		{nofile: 1024, wantOpen: 128, wantConn: 256},
		{nofile: 4096, wantOpen: 512, wantConn: 1024},
		{nofile: 65536, wantOpen: 2048, wantConn: 4096},
	}
	for _, tt := range tests {
		cfg := defaultConfigBase()
		cfg.ResolveResourceLimitsForProfile(ResourceProfile{CPU: 32, MemoryBytes: 64 << 30, NoFileLimit: tt.nofile})
		if cfg.Database.MaxOpenFiles != tt.wantOpen || cfg.Server.MaxConnections != tt.wantConn {
			t.Fatalf("nofile=%d got open=%d conn=%d, want %d/%d", tt.nofile, cfg.Database.MaxOpenFiles, cfg.Server.MaxConnections, tt.wantOpen, tt.wantConn)
		}
	}
}

func TestMemoryAndCgroupDetection(t *testing.T) {
	meminfo := []byte("MemTotal:       33554432 kB\nMemFree:         1000000 kB\n")
	if got := parseLinuxMemTotal(meminfo); got != 32<<30 {
		t.Fatalf("parseLinuxMemTotal = %d, want %d", got, uint64(32<<30))
	}

	                                                                    
	v2Files := map[string]string{
		"/sys/fs/cgroup/system.slice/dex.service/memory.max": "max\n",
		"/sys/fs/cgroup/system.slice/memory.max":             "17179869184\n",          
		"/sys/fs/cgroup/memory.max":                          "34359738368\n",          
	}
	readMock := func(m map[string]string) func(string) ([]byte, error) {
		return func(p string) ([]byte, error) {
			if v, ok := m[p]; ok {
				return []byte(v), nil
			}
			return nil, os.ErrNotExist
		}
	}
	v2Bytes, v2Src := detectCgroupMemoryLimitFromFS("/sys/fs/cgroup", []byte("0::/system.slice/dex.service\n"), 64<<30, readMock(v2Files))
	if v2Bytes != 16<<30 || v2Src != "cgroupv2" {
		t.Fatalf("cgroup v2 = %d (%s), want 16GiB (cgroupv2)", v2Bytes, v2Src)
	}

	                                                                           
	v1Sentinel := map[string]string{
		"/sys/fs/cgroup/memory/docker/abc/memory.limit_in_bytes": "9223372036854771712\n",
	}
	if v, _ := detectCgroupMemoryLimitFromFS("/sys/fs/cgroup", []byte("4:memory:/docker/abc\n"), 32<<30, readMock(v1Sentinel)); v != 0 {
		t.Fatalf("cgroup v1 sentinel not ignored: %d", v)
	}
	v1Bounded := map[string]string{
		"/sys/fs/cgroup/memory/docker/abc/memory.limit_in_bytes": "6442450944\n",         
	}
	if v, src := detectCgroupMemoryLimitFromFS("/sys/fs/cgroup", []byte("4:memory:/docker/abc\n"), 32<<30, readMock(v1Bounded)); v != 6<<30 || src != "cgroupv1" {
		t.Fatalf("cgroup v1 bounded = %d (%s), want 6GiB (cgroupv1)", v, src)
	}

	                                                                                     
	if v, src := selectEffectiveMemory(64<<30, 6<<30, "cgroupv2", 4<<30); v != 4<<30 || src != "gomemlimit" {
		t.Fatalf("selectEffectiveMemory gomemlimit = %d (%s)", v, src)
	}
	if v, src := selectEffectiveMemory(0, 0, "", math.MaxInt64); v != fallbackMemoryBytes || src != "fallback" {
		t.Fatalf("selectEffectiveMemory fallback = %d (%s)", v, src)
	}
}

func TestAdaptiveSingleSideOverrideAndFailClosed(t *testing.T) {
	                                                                                                                            
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	raw := `{"Sender":{"WorkerCount":12,"ArchiveServeConcurrency":2},"PeerGate":{"maxInflight":128}}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFromDir(dir)
	if err != nil {
		t.Fatalf("single-side override failed: %v", err)
	}
	if cfg.Sender.WorkerCount != 12 || cfg.Sender.ControlWorkerCount != 5 {
		t.Fatalf("worker override got %d/%d, want 12/5", cfg.Sender.WorkerCount, cfg.Sender.ControlWorkerCount)
	}
	if cfg.Sender.ArchiveServeConcurrency != 2 || cfg.Sender.ArchiveOrdinaryConcurrency != 1 {
		t.Fatalf("archive override got %d/%d, want 2/1", cfg.Sender.ArchiveServeConcurrency, cfg.Sender.ArchiveOrdinaryConcurrency)
	}
	if cfg.PeerGate.MaxInflight != 128 || cfg.PeerGate.ConsensusReserve != 32 {
		t.Fatalf("peergate override got %d/%d, want 128/32", cfg.PeerGate.MaxInflight, cfg.PeerGate.ConsensusReserve)
	}

	                                    
	badCases := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"negative_cache", func(c *Config) { c.Database.BlockCacheSizeDB = -1 }, "non-negative"},
		{"negative_worker", func(c *Config) { c.Sender.WorkerCount = -1 }, "non-negative"},
		{"negative_txbatch", func(c *Config) { c.PeerGate.TxBatchMaxInflight = -1 }, "non-negative"},
		{"control_ge_total", func(c *Config) { c.Sender.WorkerCount = 8; c.Sender.ControlWorkerCount = 8 }, "ControlWorkerCount"},
		{"archive_lt_2", func(c *Config) { c.Sender.ArchiveServeConcurrency = 1; c.Sender.ArchiveOrdinaryConcurrency = 1 }, "ArchiveServeConcurrency"},
		{"ordinary_ge_serve", func(c *Config) { c.Sender.ArchiveServeConcurrency = 4; c.Sender.ArchiveOrdinaryConcurrency = 4 }, "ArchiveOrdinaryConcurrency"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			c := DefaultConfig()
			tc.mutate(c)
			if err := c.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestRepositoryConfigProfilesValidateAndProdSecurityRedlines(t *testing.T) {
	for _, env := range []string{"dev", "test", "local20", "prod"} {
		dir := filepath.Join("env", env)
		cfg, err := LoadFromDir(dir)
		if err != nil {
			t.Fatalf("LoadFromDir(%s) failed: %v", dir, err)
		}
		if env == "prod" {
			assertProdRedlines(t, dir, cfg)
		}
	}

	                                                                                                                                                           
	if _, err := os.Stat(filepath.Join("..", "deploy", "mainnet51025")); err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatalf("stat deploy/mainnet51025: %v", err)
	}
	tplPath := filepath.Join("..", "deploy", "mainnet51025", "config.prod-51025.template.json")
	raw, err := os.ReadFile(tplPath)
	if err != nil {
		t.Fatalf("read %s: %v", tplPath, err)
	}
	cfg := defaultConfigBase()
	if err := json.Unmarshal(raw, cfg); err != nil {
		t.Fatalf("unmarshal %s: %v", tplPath, err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate %s: %v", tplPath, err)
	}
	assertProdRedlines(t, tplPath, cfg)
}

func assertProdRedlines(t *testing.T, label string, cfg *Config) {
	t.Helper()
	if cfg.Server.EnableDebugAPI || cfg.Server.EnablePprof {
		t.Fatalf("%s must disable debug/pprof API", label)
	}
	if cfg.PeerGate.UnknownRPS != 0.1 || cfg.PeerGate.UnknownBurst != 1 ||
		cfg.PeerGate.SyncRPS != 5 || cfg.PeerGate.SyncBurst != 10 ||
		cfg.PeerGate.BanThreshold != 5 {
		t.Fatalf("%s weakened PeerGate DDoS redlines: %+v", label, cfg.PeerGate)
	}
	if cfg.Sender.TxGossipFanout != 4 {
		t.Fatalf("%s TxGossipFanout = %d, want 4", label, cfg.Sender.TxGossipFanout)
	}
	if cfg.TxPool.TargetTxsPerBlock != 1500 || cfg.TxPool.MaxTxsPerBlock != 3000 || cfg.TxPool.MaxTxsLimitPerBlock != 5000 {
		t.Fatalf("%s block tx policy = %d/%d/%d, want 1500/3000/5000", label,
			cfg.TxPool.TargetTxsPerBlock, cfg.TxPool.MaxTxsPerBlock, cfg.TxPool.MaxTxsLimitPerBlock)
	}
	if cfg.Consensus.ProposalInterval != 10*time.Second ||
		cfg.Consensus.PollInterval != 25*time.Millisecond ||
		cfg.Consensus.MaxConcurrentQueries != 15 {
		t.Fatalf("%s consensus timing = poll:%v concurrent:%d proposal:%v, want 25ms/15/10s",
			label, cfg.Consensus.PollInterval, cfg.Consensus.MaxConcurrentQueries, cfg.Consensus.ProposalInterval)
	}
}
