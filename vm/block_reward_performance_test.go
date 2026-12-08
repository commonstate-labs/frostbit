package vm

import (
	"dex/assetid"
	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
	"fmt"
	"runtime"
	"testing"
	"time"
)

type blockRewardPerfIO struct {
	gets, batches, batchKeys, scans, writes int
	bytes, allocs                           uint64
	elapsed                                 time.Duration
}

func seedBlockRewardPerfDB(t *testing.T, minerCount int, chainID uint64) (*db.Manager, []string, string, string) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	manager, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("reward-perf", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	manager.InitWriteQueue(2048, time.Hour)

	seed := NewStateView(nil, nil)
	seed.Set(keys.KeyToken(assetid.FB), mustMarshalProto(t, &pb.Token{
		Address: assetid.FB, TotalSupply: fmt.Sprint(protocol.ProductionGenesisFBSupplyRaw), Owner: "0x0", Type: pb.TokenType_TOKEN_SYSTEM,
	}))
	if r := protocol.TokenMetadataReceiptValue(chainID); r != "" {
		seed.Set(keys.KeyTokenMetadataUpgradeReceipt(), []byte(r))
	}
	var appliedVer uint64
	for _, u := range protocol.UpgradeSchedule(chainID) {
		if u.ActivationHeight <= 25_000_000 {
			seed.Set(keys.KeyProtocolUpgradeReceipt(u.Version), []byte(protocol.UpgradeReceiptValue(u)))
			appliedVer = u.Version
		}
	}
	if appliedVer > 0 {
		seed.Set(keys.KeyProtocolVersion(), []byte(fmt.Sprint(appliedVer)))
	}
	miners := make([]string, minerCount)
	for i := 0; i < minerCount; i++ {
		addr := fmt.Sprintf("0x10000000000000000000000000000000%08x", i+1)
		miners[i] = addr
		seed.Set(keys.KeyAccount(addr), mustMarshalProto(t, &pb.Account{Address: addr, IsMiner: true}))
		rent.MarkOwnerInitialized(seed, addr)
		SetBalance(seed, addr, assetid.FB, &pb.TokenBalance{Balance: "10000000000", MinerLockedBalance: "3200000000"})
	}
	sender := "0x2000000000000000000000000000000000000001"
	receiver := "0x2000000000000000000000000000000000000002"
	for _, addr := range []string{sender, receiver} {
		seed.Set(keys.KeyAccount(addr), mustMarshalProto(t, &pb.Account{Address: addr}))
		rent.MarkOwnerInitialized(seed, addr)
		SetBalance(seed, addr, assetid.FB, &pb.TokenBalance{Balance: "100000000000"})
	}
	for i := 0; i < minerCount; i++ {
		seed.Set(keys.KeyToken(fmt.Sprintf("noise-%06d", i)), mustMarshalProto(t, &pb.Token{Address: fmt.Sprintf("noise-%06d", i)}))
	}
	if _, err := manager.SyncStateUpdates(1, writeOpsAsInterfaces(seed.Diff())); err != nil {
		t.Fatal(err)
	}
	                                                                                                     
	var tombstones []WriteOp
	for i := 0; i < minerCount; i += 2 {
		tombstones = append(tombstones, WriteOp{Key: keys.KeyToken(fmt.Sprintf("noise-%06d", i)), Del: true})
	}
	if _, err := manager.SyncStateUpdates(2, writeOpsAsInterfaces(tombstones)); err != nil {
		t.Fatal(err)
	}
	if err := manager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	return manager, miners, sender, receiver
}

func runBlockRewardPerfCase(t *testing.T, manager *db.Manager, miners []string, sender, receiver string, chainID, height uint64, withTx bool) blockRewardPerfIO {
	t.Helper()
	var io blockRewardPerfIO
	tr := liveness.NewTracker(liveness.DefaultConfig())
	for _, m := range miners {
		if _, err := tr.RegisterMiner(nil, m, protocol.MinMinerStakeRaw); err != nil {
			t.Fatalf("register miner %s: %v", m, err)
		}
		if !tr.IsActive(m) {
			t.Fatalf("expected miner %s to be active at genesis", m)
		}
	}
	reg := NewHandlerRegistry()
	reg.Register(&TransferTxHandler{})
	exec := NewExecutor(manager, reg, nil)
	exec.LivenessTracker = tr
	exec.SetNetworkChainID(chainID)
	exec.ReadFn = func(k string) ([]byte, error) { io.gets++; return manager.Get(k) }
	exec.BatchReadFn = func(ks []string) (map[string][]byte, error) {
		io.batches++
		io.batchKeys += len(ks)
		return manager.GetKVs(ks)
	}
	exec.ScanFn = func(p string) (map[string][]byte, error) { io.scans++; return manager.Scan(p) }
	exec.ScanWithLimitFn = func(p string, n int) (map[string][]byte, error) { io.scans++; return manager.ScanKVWithLimit(p, n) }
	exec.ScanWithLimitReverseFn = func(p string, n int) (map[string][]byte, error) { io.scans++; return manager.ScanKVWithLimitReverse(p, n) }
	exec.ScanWithLimitOrderedFn = func(p string, n int, rev bool) ([]KVPair, error) { io.scans++; return manager.ScanKVWithLimitOrdered(p, n, rev) }
	exec.ScanWithLimitAfterFn = func(p, start string, n int, rev bool) ([]KVPair, error) {
		io.scans++
		return manager.ScanKVWithLimitOrderedAfter(p, start, n, rev)
	}
	if orig := exec.ScanKeysOrderedFn; orig != nil {
		exec.ScanKeysOrderedFn = func(p string, n int, rev bool) ([]string, error) { io.scans++; return orig(p, n, rev) }
	}
	if orig := exec.ScanKeysAfterFn; orig != nil {
		exec.ScanKeysAfterFn = func(p, start string, n int, rev bool) ([]string, error) { io.scans++; return orig(p, start, n, rev) }
	}

	var body []*pb.AnyTx
	if withTx {
		body = []*pb.AnyTx{{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{
				TxId: fmt.Sprintf("perf-tx-%d-%d", chainID, height), FromAddress: sender, Nonce: 0,
				Fee: "1001", ExecutedHeight: height, ChainId: chainID,
			},
			To: receiver, TokenAddress: assetid.FB, Amount: "1000",
		}}}}
	}
	blk := &pb.Block{
		BlockHash: fmt.Sprintf("perf-blk-%d-%d", chainID, height),
		Header:    &pb.BlockHeader{Height: height, Miner: miners[0], Timestamp: 1700000000},
		Body:      body,
	}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	started := time.Now()
	res, err := exec.buildSpecResultWithView(blk, false, false)
	io.elapsed = time.Since(started)
	runtime.ReadMemStats(&after)
	if err != nil || !res.Valid {
		t.Fatalf("chain=%d height=%d err=%v valid=%v reason=%s", chainID, height, err, res != nil && res.Valid, func() string {
			if res != nil {
				return res.Reason
			}
			return ""
		}())
	}
	io.bytes = after.TotalAlloc - before.TotalAlloc
	io.allocs = after.Mallocs - before.Mallocs
	io.writes = len(res.Diff)
	return io
}

func activeUpgradeReceiptCount(chainID, height uint64) int {
	n := 0
	for _, u := range protocol.UpgradeSchedule(chainID) {
		if height >= u.ActivationHeight {
			n++
		}
	}
	return n
}

func TestBlockRewardProduction51025RealStateViewPerformance(t *testing.T) {
	const activeHeight uint64 = 25_000_001
	extraUpgradeReceipts := activeUpgradeReceiptCount(protocol.ProductionChainID, activeHeight) - activeUpgradeReceiptCount(protocol.Local20ChainID, activeHeight)
	if extraUpgradeReceipts < 0 {
		extraUpgradeReceipts = 0
	}
	for _, minerCount := range []int{22, 255, 256, 257} {
		t.Run(fmt.Sprintf("miners_%d", minerCount), func(t *testing.T) {
			baseMgr, baseMiners, baseSender, baseReceiver := seedBlockRewardPerfDB(t, minerCount, protocol.Local20ChainID)
			prodMgr, prodMiners, prodSender, prodReceiver := seedBlockRewardPerfDB(t, minerCount, protocol.ProductionChainID)
			baseline := runBlockRewardPerfCase(t, baseMgr, baseMiners, baseSender, baseReceiver, protocol.Local20ChainID, activeHeight, true)
			prodActive := runBlockRewardPerfCase(t, prodMgr, prodMiners, prodSender, prodReceiver, protocol.ProductionChainID, activeHeight, true)
			prodZeroWithFee := runBlockRewardPerfCase(t, prodMgr, prodMiners, prodSender, prodReceiver, protocol.ProductionChainID, 675_000_001, true)
			prodZeroEmpty := runBlockRewardPerfCase(t, prodMgr, prodMiners, prodSender, prodReceiver, protocol.ProductionChainID, 675_000_001, false)

			if prodActive.scans > baseline.scans || prodActive.batches > baseline.batches || prodActive.batchKeys > baseline.batchKeys || prodActive.gets > baseline.gets+extraUpgradeReceipts || prodActive.writes > baseline.writes {
				t.Fatalf("51025 active block regressed IO vs baseline (extraUpgradeReceipts=%d): prod=%+v baseline=%+v", extraUpgradeReceipts, prodActive, baseline)
			}
			if prodZeroWithFee.gets >= prodActive.gets || prodZeroWithFee.writes >= prodActive.writes {
				t.Fatalf("51025 zero-reward block with fees should skip FB token read/write: zero=%+v active=%+v", prodZeroWithFee, prodActive)
			}
			if prodZeroEmpty.writes >= prodZeroWithFee.writes {
				t.Fatalf("51025 zero-reward empty block should do fewer writes than fee block: empty=%+v fee=%+v", prodZeroEmpty, prodZeroWithFee)
			}
			t.Logf("miners=%d baseline(gets=%d batches=%d scans=%d writes=%d elapsed=%s) prod51025_25M+1(gets=%d writes=%d elapsed=%s) prod51025_675M+1_fee(gets=%d writes=%d elapsed=%s) prod51025_675M+1_empty(gets=%d writes=%d elapsed=%s)",
				minerCount, baseline.gets, baseline.batches, baseline.scans, baseline.writes, baseline.elapsed,
				prodActive.gets, prodActive.writes, prodActive.elapsed,
				prodZeroWithFee.gets, prodZeroWithFee.writes, prodZeroWithFee.elapsed,
				prodZeroEmpty.gets, prodZeroEmpty.writes, prodZeroEmpty.elapsed)
		})
	}
}
