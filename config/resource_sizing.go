package config

import (
	"math"
	"path"
	"runtime"
	"strconv"
	"strings"
)

const (
	fallbackMemoryBytes      uint64 = 8 << 30
	cgroupMemoryUnlimitedCut uint64 = 1 << 60
)

                                                                                      
type ResourceProfile struct {
	CPU          int
	MemoryBytes  uint64
	MemorySource string
	NoFileLimit  uint64
}

                                                                                                                         
func DetectResourceProfile() ResourceProfile {
	cpu := runtime.GOMAXPROCS(0)
	if cpu < 1 {
		cpu = 1
	}
	mem, source := detectSystemMemoryBytes()
	return ResourceProfile{
		CPU:          cpu,
		MemoryBytes:  mem,
		MemorySource: source,
		NoFileLimit:  detectNoFileLimit(),
	}
}

func normalizeResourceProfile(p ResourceProfile) ResourceProfile {
	if p.CPU < 1 {
		p.CPU = 1
	}
	if p.MemoryBytes == 0 {
		p.MemoryBytes = fallbackMemoryBytes
		if p.MemorySource == "" {
			p.MemorySource = "fallback"
		}
	}
	return p
}

func selectEffectiveMemory(hostMem, cgroupMem uint64, cgroupSource string, goMemLimit int64) (uint64, string) {
	var best uint64
	source := ""
	consider := func(v uint64, src string) {
		if v == 0 {
			return
		}
		if best == 0 || v < best {
			best = v
			source = src
		}
	}
	consider(hostMem, "meminfo")
	consider(cgroupMem, cgroupSource)
	if goMemLimit > 0 && goMemLimit < math.MaxInt64 {
		consider(uint64(goMemLimit), "gomemlimit")
	}
	if best == 0 {
		return fallbackMemoryBytes, "fallback"
	}
	return best, source
}

func parseLinuxMemTotal(data []byte) uint64 {
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0
		}
		kib, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return 0
		}
		return kib * 1024
	}
	return 0
}

func parseLinuxCgroupPaths(data []byte) (v2Rel string, v1MemRel string) {
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		controllers, rel := parts[1], cleanCgroupRel(parts[2])
		if parts[0] == "0" && controllers == "" {
			v2Rel = rel
			continue
		}
		for _, ctrl := range strings.Split(controllers, ",") {
			if ctrl == "memory" {
				v1MemRel = rel
				break
			}
		}
	}
	return v2Rel, v1MemRel
}

func cleanCgroupRel(raw string) string {
	cleaned := path.Clean("/" + strings.TrimSpace(raw))
	return strings.TrimPrefix(cleaned, "/")
}

func detectCgroupMemoryLimitFromFS(cgroupRoot string, cgroupData []byte, hostMem uint64, readFile func(string) ([]byte, error)) (uint64, string) {
	v2Rel, v1MemRel := parseLinuxCgroupPaths(cgroupData)
	                                                                                                           
	if v2Best := readCgroupV2MinLimit(cgroupRoot, v2Rel, readFile); v2Best > 0 {
		return v2Best, "cgroupv2"
	}
	                                                                             
	v1Candidates := []string{path.Join(cgroupRoot, "memory", v1MemRel, "memory.limit_in_bytes")}
	if v1MemRel != "" {
		v1Candidates = append(v1Candidates, path.Join(cgroupRoot, "memory", "memory.limit_in_bytes"))
	}
	for _, p := range v1Candidates {
		if v := parsePositiveCgroupLimit(readFile, p); v > 0 && v < cgroupMemoryUnlimitedCut && (hostMem == 0 || v < hostMem) {
			return v, "cgroupv1"
		}
	}
	return 0, ""
}

func readCgroupV2MinLimit(cgroupRoot, rel string, readFile func(string) ([]byte, error)) uint64 {
	var best uint64
	cur := rel
	for {
		p := path.Join(cgroupRoot, cur, "memory.max")
		if v := parsePositiveCgroupLimit(readFile, p); v > 0 && v < cgroupMemoryUnlimitedCut {
			if best == 0 || v < best {
				best = v
			}
		}
		if cur == "" {
			break
		}
		next := path.Dir(cur)
		if next == "." || next == "/" || next == cur {
			cur = ""
		} else {
			cur = next
		}
	}
	return best
}

func parsePositiveCgroupLimit(readFile func(string) ([]byte, error), filePath string) uint64 {
	raw, err := readFile(filePath)
	if err != nil {
		return 0
	}
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "max" {
		return 0
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampInt64(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func roundToInt64(v, unit int64) int64 {
	if unit <= 0 {
		return v
	}
	return ((v + unit/2) / unit) * unit
}

func profileTier(p ResourceProfile) (cpu, memUnits, tier int) {
	p = normalizeResourceProfile(p)
	cpu = p.CPU
	memUnits = max(1, int((p.MemoryBytes+(1<<30))/(4<<30)))
	tier = min(max(1, cpu/4), memUnits)
	return cpu, memUnits, tier
}

                                                                                                            
func ResolveSenderControlWorkers(workerCount, controlWorkers int) int {
	if workerCount < 1 {
		workerCount = 1
	}
	if controlWorkers > 0 {
		return controlWorkers
	}
	if workerCount == 1 {
		return 1
	}
	return clampInt(workerCount*5/12, 1, min(16, workerCount-1))
}

                                                                                                  
func ResolveSenderArchiveServe(sc SenderConfig) (serve, ordinary, proof, live int) {
	return resolveSenderArchiveServeForProfile(sc, DetectResourceProfile())
}

func resolveSenderArchiveServeForProfile(sc SenderConfig, p ResourceProfile) (serve, ordinary, proof, live int) {
	cpu, memUnits, tier := profileTier(p)
	serve = sc.ArchiveServeConcurrency
	if serve == 0 {
		serve = clampInt(tier*2, 2, 12)
	}
	ordinary = sc.ArchiveOrdinaryConcurrency
	if ordinary == 0 {
		ordinary = max(1, serve/2)
	}
	proof = sc.ArchiveProofConcurrency
	if proof == 0 {
		proof = clampInt(tier, 1, 4)
	}
	live = sc.LiveBlockServeConcurrency
	if live == 0 {
		live = min(clampInt(cpu*4, 20, 64), max(20, memUnits*12))
	}
	return serve, ordinary, proof, live
}

func resolvePeerGateInflightForCPU(cfg PeerGateConfig, cpu int) PeerGateConfig {
	if cpu < 1 {
		cpu = 1
	}
	if cfg.MaxInflight == 0 {
		cfg.MaxInflight, _ = peerGateInflightForCPU(cpu)
	}
	if cfg.ConsensusReserve == 0 && cfg.MaxInflight > 0 {
		cfg.ConsensusReserve = cfg.MaxInflight / 4
		if cfg.ConsensusReserve == 0 && cfg.MaxInflight > 1 {
			cfg.ConsensusReserve = 1
		}
	}
	if cfg.TxBatchMaxInflight == 0 && cfg.MaxInflight > cfg.ConsensusReserve {
		cfg.TxBatchMaxInflight = min(clampInt(cpu*2, 8, 64), cfg.MaxInflight-cfg.ConsensusReserve)
	}
	return cfg
}

                                                                                                           
func (c *Config) ResolveResourceLimits() ResourceProfile {
	p := DetectResourceProfile()
	c.ResolveResourceLimitsForProfile(p)
	return p
}

                                                                                                                             
func (c *Config) ResolveResourceLimitsForProfile(p ResourceProfile) {
	if c == nil {
		return
	}
	p = normalizeResourceProfile(p)
	cpu, memUnits, _ := profileTier(p)
	mem := p.MemoryBytes

	                                                                               
	if c.Database.BlockCacheSizeDB == 0 {
		c.Database.BlockCacheSizeDB = clampInt64(roundToInt64(int64(mem/64), 32<<20), 32<<20, 1024<<20)
	}
	if c.Database.MemTableSize == 0 {
		c.Database.MemTableSize = clampInt64(roundToInt64(int64(mem/1024), 8<<20), 8<<20, 32<<20)
	}
	if c.Database.NumCompactors == 0 {
		if cpu < 4 {
			c.Database.NumCompactors = 1
		} else {
			c.Database.NumCompactors = clampInt(cpu/4, 2, 6)
		}
	}
	if c.Database.MaxOpenFiles == 0 {
		v := clampInt(cpu*128, 512, 2048)
		if p.NoFileLimit > 0 {
			v = min(v, max(128, int(p.NoFileLimit/8)))
		}
		c.Database.MaxOpenFiles = v
	}
	if c.Database.FinalizedVMCommitConcurrency == 0 {
		c.Database.FinalizedVMCommitConcurrency = clampInt(cpu/2, 2, 8)
	}
	if c.Database.WriteQueueSize == 0 {
		c.Database.WriteQueueSize = clampInt(cpu*2000, 8000, 32000)
	}

	                                              
	if c.Sender.WorkerCount == 0 {
		c.Sender.WorkerCount = clampInt(cpu*2+8, 16, 40)
	}
	if c.Sender.ControlWorkerCount == 0 {
		c.Sender.ControlWorkerCount = ResolveSenderControlWorkers(c.Sender.WorkerCount, 0)
	}
	if c.Sender.QueueCapacity == 0 {
		c.Sender.QueueCapacity = clampInt(cpu*250, 1000, 4000)
	}
	if c.Sender.TxGossipInputCapacity == 0 {
		c.Sender.TxGossipInputCapacity = clampInt(cpu*2048, 8192, 32768)
	}
	if c.Sender.TxGossipMaxPendingPerPeer == 0 {
		c.Sender.TxGossipMaxPendingPerPeer = clampInt(cpu*1024, 4096, 16384)
	}
	c.Sender.ArchiveServeConcurrency,
		c.Sender.ArchiveOrdinaryConcurrency,
		c.Sender.ArchiveProofConcurrency,
		c.Sender.LiveBlockServeConcurrency = resolveSenderArchiveServeForProfile(c.Sender, p)

	           
	c.PeerGate = resolvePeerGateInflightForCPU(c.PeerGate, cpu)

	         
	if c.TxPool.MessageQueueSize == 0 {
		c.TxPool.MessageQueueSize = clampInt(cpu*2500, 10000, 40000)
	}
	if c.TxPool.MaxPendingTxs == 0 {
		c.TxPool.MaxPendingTxs = clampInt(cpu*2500, 10000, 30000)
	}
	txCache := max(c.TxPool.MaxPendingTxs, clampInt(cpu*2500, 10000, 50000))
	if c.TxPool.PendingTxCacheSize == 0 {
		c.TxPool.PendingTxCacheSize = txCache
	}
	if c.TxPool.ShortPendingTxCacheSize == 0 {
		c.TxPool.ShortPendingTxCacheSize = txCache
	}
	if c.TxPool.CacheTxSize == 0 {
		c.TxPool.CacheTxSize = txCache
	}
	if c.TxPool.ShortTxCacheSize == 0 {
		c.TxPool.ShortTxCacheSize = txCache
	}

	         
	if c.Server.MaxConnections == 0 {
		v := clampInt(cpu*128, 1024, 4096)
		if p.NoFileLimit > 0 {
			v = min(v, max(256, int(p.NoFileLimit/4)))
		}
		if c.Server.MaxConnectionsPerIP > 0 && v < c.Server.MaxConnectionsPerIP {
			v = c.Server.MaxConnectionsPerIP
		}
		c.Server.MaxConnections = v
	}
	_ = memUnits
}
