package consensus

import (
	"dex/assetid"
	"dex/config"
	"dex/db"
	"dex/interfaces"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/txpool"
	"dex/types"
	"dex/utils"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

func seedZombiePoolAccounts(t *testing.T, dbm *db.Manager, pool *txpool.TxPool, accounts, noncesPerAccount int) {
	t.Helper()
	balBytes, err := proto.Marshal(&pb.TokenBalanceRecord{
		Balance: &pb.TokenBalance{Balance: "1000000000000"},
	})
	if err != nil {
		t.Fatalf("marshal balance: %v", err)
	}
	for i := 0; i < accounts; i++ {
		addr := fmt.Sprintf("zombie-acct-%04d", i)
		dbm.EnqueueSet(keys.KeyBalance(addr, assetid.FB), string(balBytes))
	}
	if err := dbm.ForceFlushHot(); err != nil {
		t.Fatalf("ForceFlushHot: %v", err)
	}
	for i := 0; i < accounts; i++ {
		addr := fmt.Sprintf("zombie-acct-%04d", i)
		for n := 1; n <= noncesPerAccount; n++ {
			tx := privateTestTransfer(fmt.Sprintf("zombie-%04d-%02d", i, n), addr, uint64(n))
			if err := pool.StoreAnyTx(tx); err != nil {
				t.Fatalf("StoreAnyTx(%s, nonce=%d): %v", addr, n, err)
			}
		}
	}
}

func newEmptySuppressionHarness(t *testing.T, maxPending int) (*RealBlockProposer, *txpool.TxPool, *proposerOnlineHeaderReporter) {
	t.Helper()
	previousChainID := pb.GetDefaultChainID()
	pb.SetDefaultChainID(0)
	t.Cleanup(func() { pb.SetDefaultChainID(previousChainID) })

	logger := logs.NewNodeLogger("empty-suppression-test", 100)
	dbm, err := db.NewManager(filepath.Join(t.TempDir(), "db"), logger)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	dbm.InitWriteQueue(1000, time.Millisecond)
	t.Cleanup(func() { dbm.Close() })

	cfg := config.DefaultConfig()
	if maxPending > cfg.TxPool.MaxPendingTxs {
		cfg.TxPool.MaxPendingTxs = maxPending
	}
	pool, err := txpool.NewTxPoolWithConfig(dbm, &mockTxValidator{}, "empty-suppression-test", logger, cfg)
	if err != nil {
		t.Fatalf("NewTxPoolWithConfig: %v", err)
	}
	keyMgr := utils.NewKeyManager()
	if err := keyMgr.InitKeyRandom(); err != nil {
		t.Fatalf("InitKeyRandom: %v", err)
	}
	reporter := &proposerOnlineHeaderReporter{
		mockLivenessTrackerForSyncReports: &mockLivenessTrackerForSyncReports{
			sampled: []uint32{1, 2, 3},
			offline: []uint32{2},
		},
		online: []uint32{1, 3},
	}
	p := &RealBlockProposer{
		maxBlocksPerHeight:  2,
		targetTxsPerBlock:   cfg.TxPool.TargetTxsPerBlock,
		maxTxsPerBlock:      cfg.TxPool.MaxTxsPerBlock,
		maxTxsLimitPerBlock: cfg.TxPool.MaxTxsLimitPerBlock,
		pool:                pool,
		dbManager:           dbm,
		vrfProvider:         utils.NewVRFProvider(),
		windowConfig:        cfg.Window,
		livenessTracker:     verifiedParticipantTrackerForTest(),
		livenessReporter:    reporter,
		keyMgr:              keyMgr,
		selfAddress:         keyMgr.GetAddress(),
	}
	return p, pool, reporter
}

func TestRealBlockProposerEarlyWindowSkipsNonceGapZombiePool(t *testing.T) {
	p, pool, reporter := newEmptySuppressionHarness(t, 10000)
	                                                                                                  
	seedZombiePoolAccounts(t, p.dbManager, pool, 500, 10)
	if got := pool.PendingLen(); got != 5000 {
		t.Fatalf("pending len = %d, want 5000", got)
	}

	proposerID := types.NodeID(p.selfAddress)
	                                                                                                           
	for _, w := range []int{0, 1, 2} {
		block, err := p.ProposeBlock("parent-zombie", 20, proposerID, w)
		if err != nil {
			t.Fatalf("window=%d unexpected err: %v", w, err)
		}
		if block != nil {
			RemoveCachedBlock(block.ID)
			t.Fatalf("window=%d proposed empty block %s under zombie-only pool", w, block.ID)
		}
		if reporter.drains != 0 {
			t.Fatalf("window=%d drained liveness reporter (%d times) on skipped empty proposal", w, reporter.drains)
		}
	}

	                                                                                            
	                                                                  
	store := NewMemoryBlockStore()
	finalizeProposalTriggerBlock(t, store, 1, "genesis")
	events := NewEventBus()
	origWinCfg := p.windowConfig
	p.windowConfig = config.WindowConfig{Enabled: false}                                                      
	pmNodeID := types.NodeID("0x0000000000000000000000000000000000000001")
	pm := mustNewProposalManagerWithProposer(
		t, pmNodeID, nil, store,
		&NodeConfig{ProposalInterval: time.Hour},
		events, p, config.WindowConfig{Enabled: false}, logs.NewNodeLogger("pm-zombie", 100),
	)
	pm.mu.Lock()
	pm.hasFinalized = true
	pm.finalizedHeight = 1
	pm.lastBlockTime = time.Now()            
	pm.proposalNotBefore = time.Time{}
	pm.mu.Unlock()
	if retry := pm.proposeBlock(); retry {
		t.Fatal("ProposalManager.proposeBlock returned retry=true for skipped empty window")
	}
	pm.mu.Lock()
	reserved := pm.proposedHeights[2]
	inFlight := pm.proposalsInFlight[2]
	pm.mu.Unlock()
	p.windowConfig = origWinCfg
	if reserved != "" || inFlight {
		t.Fatalf("skipped empty proposal polluted ProposalManager state: reserved=%q inFlight=%v", reserved, inFlight)
	}
	if reporter.drains != 0 {
		t.Fatalf("ProposalManager skip drained liveness reporter: %d", reporter.drains)
	}

	                                                                                                       
	lastWindow := p.lastProposalWindow()
	if lastWindow != 3 {
		t.Fatalf("lastProposalWindow() = %d, want 3", lastWindow)
	}
	keepalive, err := p.ProposeBlock("parent-zombie", 20, proposerID, lastWindow)
	if err != nil || keepalive == nil {
		t.Fatalf("lastWindow=%d keepalive failed: block=%v err=%v", lastWindow, keepalive, err)
	}
	t.Cleanup(func() { RemoveCachedBlock(keepalive.ID) })
	cachedKeepalive, ok := GetCachedBlock(keepalive.ID)
	if !ok || len(cachedKeepalive.Body) != 0 {
		t.Fatalf("keepalive cached=%v bodyLen=%d", ok, len(cachedKeepalive.Body))
	}
	if reporter.drains != 1 {
		t.Fatalf("keepalive drains = %d, want 1", reporter.drains)
	}

	                                                                                                                  
	ready := privateTestTransfer("ready-0", "ready-acct", 0)
	storePrivateTestTx(t, pool, p.dbManager, ready)
	nonEmpty, err := p.ProposeBlock("parent-zombie", 21, proposerID, 0)
	if err != nil || nonEmpty == nil {
		t.Fatalf("window=0 with 1 ready tx failed: block=%v err=%v", nonEmpty, err)
	}
	t.Cleanup(func() { RemoveCachedBlock(nonEmpty.ID) })
	cachedNonEmpty, ok := GetCachedBlock(nonEmpty.ID)
	if !ok || !reflect.DeepEqual(txIDs(cachedNonEmpty.Body), []string{ready.GetTxId()}) {
		t.Fatalf("window=0 body = %v, want [%s]", txIDs(cachedNonEmpty.Body), ready.GetTxId())
	}
	if reporter.drains != 2 {
		t.Fatalf("drains after non-empty block = %d, want 2", reporter.drains)
	}
}

func TestRealBlockProposerEarlyWindowEmptyPrivateProviderBoundaries(t *testing.T) {
	                                                                                                                  
	t.Run("HasPendingFalseShortCircuits", func(t *testing.T) {
		p, pool, reporter := newEmptySuppressionHarness(t, 1000)
		seedZombiePoolAccounts(t, p.dbManager, pool, 20, 5)
		provider := &privateTxProviderProbe{
			sender:     "arb-bot",
			hasPending: false,
			limits:     interfaces.PrivateProposalLimits{MaxTransactions: 2, MaxOrdersPerBook: 16},
		}
		preflight := &proposalPreflightProbe{}
		p.SetPrivateTxProvider(provider)
		p.SetProposalPreflight(preflight)

		block, err := p.ProposeBlock("parent-priv-none", 30, types.NodeID(p.selfAddress), 0)
		if err != nil || block != nil {
			t.Fatalf("expected (nil, nil), got block=%v err=%v", block, err)
		}
		if provider.hasCalls != 1 || provider.prepareCalls != 0 || preflight.projectCalls != 0 || preflight.calls != 0 || reporter.drains != 0 {
			t.Fatalf("unexpected side effects: has=%d prepare=%d project=%d sim=%d drains=%d",
				provider.hasCalls, provider.prepareCalls, preflight.projectCalls, preflight.calls, reporter.drains)
		}
	})

	                                                                                                                     
	t.Run("HasPendingTrueRejectedCandidateNeverFallsBackToEmpty", func(t *testing.T) {
		p, pool, _ := newEmptySuppressionHarness(t, 1000)
		seedZombiePoolAccounts(t, p.dbManager, pool, 10, 5)
		privTx := privateTestOrder("priv-fail-1", "arb-bot", 0, 31, p.selfAddress)
		provider := &privateTxProviderProbe{
			sender:     "arb-bot",
			hasPending: true,
			limits:     interfaces.PrivateProposalLimits{MaxTransactions: 2, MaxOrdersPerBook: 16},
			batch:      &interfaces.PrivateTxBatch{ID: "bad-batch", Transactions: []*pb.AnyTx{privTx}},
		}
		preflight := &proposalPreflightProbe{err: fmt.Errorf("simulation rejected")}
		p.SetPrivateTxProvider(provider)
		p.SetProposalPreflight(preflight)

		block, err := p.ProposeBlock("parent-priv-reject", 31, types.NodeID(p.selfAddress), 0)
		if err != nil || block != nil {
			if block != nil {
				RemoveCachedBlock(block.ID)
			}
			t.Fatalf("rejected private candidate fell back to empty block: block=%v err=%v", block, err)
		}
		if preflight.calls != 1 {
			t.Fatalf("expected 1 preflight attempt, got %d", preflight.calls)
		}
	})

	                                                                                                                  
	t.Run("HasPendingTrueValidCandidateProducesNonEmptyBlock", func(t *testing.T) {
		p, pool, _ := newEmptySuppressionHarness(t, 1000)
		seedZombiePoolAccounts(t, p.dbManager, pool, 10, 5)
		privTx := privateTestOrder("priv-ok-1", "arb-bot", 0, 32, p.selfAddress)
		provider := &privateTxProviderProbe{
			sender:     "arb-bot",
			hasPending: true,
			limits:     interfaces.PrivateProposalLimits{MaxTransactions: 2, MaxOrdersPerBook: 16},
			batch:      &interfaces.PrivateTxBatch{ID: "good-batch", Transactions: []*pb.AnyTx{privTx}},
		}
		preflight := &proposalPreflightProbe{result: successfulPrivateResult(privTx)}
		p.SetPrivateTxProvider(provider)
		p.SetProposalPreflight(preflight)

		block, err := p.ProposeBlock("parent-priv-ok", 32, types.NodeID(p.selfAddress), 0)
		if err != nil || block == nil {
			t.Fatalf("valid private candidate failed: block=%v err=%v", block, err)
		}
		t.Cleanup(func() { RemoveCachedBlock(block.ID) })
		cached, ok := GetCachedBlock(block.ID)
		if !ok || !reflect.DeepEqual(txIDs(cached.Body), []string{privTx.GetTxId()}) {
			t.Fatalf("unexpected private body: ok=%v txs=%v", ok, txIDs(cached.Body))
		}
	})
}

func TestShouldProposePendingLenConstantTimeUnderZombiePool(t *testing.T) {
	p, pool, _ := newEmptySuppressionHarness(t, 10000)
	p.windowConfig = config.WindowConfig{Enabled: false}
	                                                                                         
	nodeID := types.NodeID("0x0000000000000000000000000000000000000001")
	now := time.Now()

	allocsEmpty := testing.AllocsPerRun(50, func() {
		if !p.ShouldPropose(nodeID, 3, 0, 9, 10, now, "parent-9") {
			t.Fatal("ShouldPropose(empty, window=3) unexpectedly returned false")
		}
	})

	seedZombiePoolAccounts(t, p.dbManager, pool, 500, 10)
	if pool.PendingLen() != 5000 {
		t.Fatalf("pending len = %d, want 5000", pool.PendingLen())
	}

	allocs5k := testing.AllocsPerRun(50, func() {
		if !p.ShouldPropose(nodeID, 0, 0, 9, 10, now, "parent-9") {
			t.Fatal("ShouldPropose(5k zombie, window=0) unexpectedly returned false")
		}
	})
	                                                                                                   
	                                                                            
	if allocs5k > allocsEmpty+5 || allocs5k > 20 {
		t.Fatalf("ShouldPropose allocations grew with zombie pool size: empty=%.1f, 5k=%.1f (expected O(1))", allocsEmpty, allocs5k)
	}
	t.Logf("ShouldPropose allocs/op: empty=%.1f, zombie5000=%.1f", allocsEmpty, allocs5k)
}
