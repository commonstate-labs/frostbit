package vm

import (
	"dex/assetid"
	"dex/config"
	"dex/db"
	"dex/interfaces"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/utils"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

func newPerfStateDB(t *testing.T) (*db.Manager, func(t *testing.T) (*custodyTimingView, *custodyTimingIO)) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	cfg.Database.StateDB.CheckpointEvery = 1000000
	m, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("weight-perf", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	m.InitWriteQueue(4096, time.Hour)
	newView := func(t *testing.T) (*custodyTimingView, *custodyTimingIO) {
		t.Helper()
		c := &custodyTimingIO{}
		c.reset()
		scan := func(p string) (map[string][]byte, error) {
			c.scans++
			c.prefixes[p]++
			rows, err := m.Scan(p)
			c.scanRows += len(rows)
			return rows, err
		}
		sv := NewStateViewWithLimitScanOrderedAndBatch(
			func(k string) ([]byte, error) { c.gets++; c.recordKey(k); return m.Get(k) },
			func(ks []string) (map[string][]byte, error) {
				c.batches++
				c.batchKeys += len(ks)
				for _, k := range ks {
					c.recordKey(k)
				}
				return m.GetKVs(ks)
			}, scan,
			func(p string, l int) (map[string][]byte, error) {
				c.scans++
				c.prefixes[p]++
				rows, err := m.ScanKVWithLimit(p, l)
				c.scanRows += len(rows)
				return rows, err
			},
			func(p string, l int) (map[string][]byte, error) {
				c.scans++
				c.prefixes[p]++
				rows, err := m.ScanKVWithLimitReverse(p, l)
				c.scanRows += len(rows)
				return rows, err
			},
			func(p string, l int, r bool) ([]interfaces.KVPair, error) {
				c.scans++
				c.prefixes[p]++
				rows, err := m.ScanKVWithLimitOrdered(p, l, r)
				c.scanRows += len(rows)
				return rows, err
			},
			func(p, a string, l int, r bool) ([]interfaces.KVPair, error) {
				c.scans++
				c.prefixes[p]++
				rows, err := m.ScanKVWithLimitOrderedAfter(p, a, l, r)
				c.scanRows += len(rows)
				return rows, err
			},
		)
		return &custodyTimingView{StateView: sv, io: c}, c
	}
	return m, newView
}

                                                                            
                                                                               
                                                                          
func TestWeightedSamplingAndSnapshotScaleRegression(t *testing.T) {
	scales := []int{20, 255, 256, 257, 10000}
	for _, n := range scales {
		t.Run(fmt.Sprintf("N=%d", n), func(t *testing.T) {
			m, newView := newPerfStateDB(t)
			var ops []interface{}
			global, _ := json.Marshal(&liveness.GlobalInfo{NextIndex: uint32(n), ActiveCount: n, WindowSize: 20})
			ops = append(ops, &WriteOp{Key: keys.KeyLivenessGlobal(), Value: global})
			for i := 0; i < n; i++ {
				stake := protocol.MinMinerStakeRaw
				if i < 7 {
					stake = 10 * protocol.MinMinerStakeRaw
				}
				miner, _ := json.Marshal(&liveness.MinerInfo{
					Index: uint32(i), Address: fmt.Sprintf("0x%040x", i+1),
					State: liveness.StateActive, Stake: stake, MaturedStake: stake,
				})
				ops = append(ops, &WriteOp{Key: keys.KeyLivenessMiner(uint32(i)), Value: miner})
			}
			if _, err := m.SyncStateUpdates(1, ops); err != nil {
				t.Fatal(err)
			}
			if err := m.ForceFlush(); err != nil {
				t.Fatal(err)
			}
			tr := liveness.NewTracker(liveness.DefaultConfig())
			tr.SetStore(m)
			snap0 := tr.GetConsensusVoterSnapshotWithWeights()
			wantTotalWeight := uint64(7*10 + (n - 7))
			if snap0 == nil || snap0.ActiveCount != n || snap0.TotalWeight != wantTotalWeight {
				t.Fatalf("N=%d snapshot=%+v want totalWeight=%d", n, snap0, wantTotalWeight)
			}

			                                                                             
			sv, io := newView(t)
			startBlock := time.Now()
			tr.ProcessBlockWithOnlineReporter(sv, 2, fmt.Sprintf("0x%040x", 1), []uint32{0, 1}, nil, []uint32{0, 1})
			blockDur := time.Since(startBlock)
			snap2 := tr.GetConsensusVoterSnapshotWithWeights()
			if io.gets != 0 || io.batches != 0 || io.scans != 0 {
				t.Fatalf("N=%d steady-state liveness read DB: gets=%d batches=%d scans=%d", n, io.gets, io.batches, io.scans)
			}
			if &snap2.Members[0] != &snap0.Members[0] || &snap2.PrefixSums[0] != &snap0.PrefixSums[0] {
				t.Fatalf("N=%d steady-state block rebuilt immutable snapshot backing arrays", n)
			}
			t.Logf("N=%d totalWeight=%d steadyBlock=%s dbIO=(gets=%d,batches=%d,scans=%d) snapshotReused=true",
				n, wantTotalWeight, blockDur, io.gets, io.batches, io.scans)
		})
	}
}

                                                                                        
                                                                                       
                                                                                    
func TestBuildCertificateActiveMinersBatchIORegression(t *testing.T) {
	km := utils.NewKeyManager()
	if err := km.InitKeyRandom(); err != nil {
		t.Fatal(err)
	}
	blsKey, err := km.BLSPublicKeyBytes()
	if err != nil {
		t.Fatal(err)
	}

	for _, n := range []int{20, 255, 256, 257, 1000} {
		t.Run(fmt.Sprintf("N=%d", n), func(t *testing.T) {
			m, newView := newPerfStateDB(t)
			var ops []interface{}
			global, _ := json.Marshal(&liveness.GlobalInfo{NextIndex: uint32(n), ActiveCount: n, WindowSize: 20})
			ops = append(ops, &WriteOp{Key: keys.KeyLivenessGlobal(), Value: global})
			for i := 0; i < n; i++ {
				addr := fmt.Sprintf("0x%040x", i+1)
				stake := protocol.MinMinerStakeRaw
				if i < 7 {
					stake = 10 * protocol.MinMinerStakeRaw
				}
				miner, _ := json.Marshal(&liveness.MinerInfo{
					Index: uint32(i), Address: addr, State: liveness.StateActive, Stake: stake, MaturedStake: stake,
				})
				ops = append(ops, &WriteOp{Key: keys.KeyLivenessMiner(uint32(i)), Value: miner})
				acct, _ := proto.Marshal(&pb.Account{
					Address: addr, IsMiner: true,
					PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2): blsKey}},
				})
				ops = append(ops, &WriteOp{Key: keys.KeyAccount(addr), Value: acct})
				bal, _ := proto.Marshal(&pb.TokenBalanceRecord{Balance: &pb.TokenBalance{Balance: "0", MinerLockedBalance: fmt.Sprint(stake)}})
				ops = append(ops, &WriteOp{Key: keys.KeyBalance(addr, assetid.FB), Value: bal})
			}
			                                                                                
			ops = append(ops, &WriteOp{Key: keys.KeyAccount("0xdead000000000000000000000000000000000000"), Value: []byte("stale")})
			if _, err := m.SyncStateUpdates(1, ops); err != nil {
				t.Fatal(err)
			}
			if err := m.ForceFlush(); err != nil {
				t.Fatal(err)
			}
			tr := liveness.NewTracker(liveness.DefaultConfig())
			tr.SetStore(m)

			sv, io := newView(t)
			                                                                              
			sv.Del(keys.KeyAccount("0xdead000000000000000000000000000000000000"))
			for i := 0; i < 64; i++ {
				sv.Set(fmt.Sprintf("v1_overlay_tx_%04d", i), []byte("val"))
			}
			io.reset()

			start := time.Now()
			miners, err := BuildCertificateActiveMiners(tr, sv)
			dur := time.Since(start)
			if err != nil {
				t.Fatalf("BuildCertificateActiveMiners: %v", err)
			}
			if len(miners) != n {
				t.Fatalf("len(miners)=%d want %d", len(miners), n)
			}
			if io.gets != 0 || io.scans != 0 || io.batches != 1 || io.batchKeys != 2*n {
				t.Fatalf("N=%d IO violation: gets=%d scans=%d batches=%d batchKeys=%d (want gets=0 scans=0 batches=1 batchKeys=%d)",
					n, io.gets, io.scans, io.batches, io.batchKeys, 2*n)
			}
			if miners[0].EffectiveWeight != 10 || miners[n-1].EffectiveWeight != 1 {
				t.Fatalf("unexpected weights: first=%d last=%d", miners[0].EffectiveWeight, miners[n-1].EffectiveWeight)
			}
			t.Logf("N=%d BuildCertificateActiveMiners=%s batches=%d batchKeys=%d pointGets=%d scans=%d",
				n, dur, io.batches, io.batchKeys, io.gets, io.scans)
		})
	}
}

                                                                 
                                                                                                       
                                                                                              
func TestDifferentiatedExitUnlocksAndChurnScaleRegression(t *testing.T) {
	for _, n := range []int{20, 255, 256, 257} {
		t.Run(fmt.Sprintf("Exits=%d", n), func(t *testing.T) {
			m, newView := newPerfStateDB(t)
			var ops []interface{}
			reward := "0x9999999999999999999999999999999999999999"
			rawReward, _ := proto.Marshal(&pb.Account{Address: reward})
			ops = append(ops, &WriteOp{Key: keys.KeyAccount(reward), Value: rawReward})
			rawRewardBal, _ := proto.Marshal(&pb.TokenBalanceRecord{Balance: &pb.TokenBalance{Balance: "0"}})
			ops = append(ops, &WriteOp{Key: keys.KeyBalance(reward, assetid.FB), Value: rawRewardBal})

			voluntaryCount := 0
			for i := 0; i < n; i++ {
				addr := fmt.Sprintf("0x%040x", i+100)
				isKicked := i%2 == 1
				if !isKicked {
					voluntaryCount++
				}
				rawAcct, _ := proto.Marshal(&pb.Account{Address: addr, RewardAddress: reward, IsMiner: false})
				ops = append(ops, &WriteOp{Key: keys.KeyAccount(addr), Value: rawAcct})
				rawBal, _ := proto.Marshal(&pb.TokenBalanceRecord{Balance: &pb.TokenBalance{Balance: "0", MinerLockedBalance: fmt.Sprint(protocol.MinMinerStakeRaw)}})
				ops = append(ops, &WriteOp{Key: keys.KeyBalance(addr, assetid.FB), Value: rawBal})
				rawExit, _ := proto.Marshal(&pb.MinerExitRecord{MinerAddress: addr, ExitHeight: 10, RewardAddress: reward, Kicked: isKicked})
				ops = append(ops, &WriteOp{Key: keys.KeyMinerExitRecord(addr), Value: rawExit})
			}
			if _, err := m.SyncStateUpdates(1, ops); err != nil {
				t.Fatal(err)
			}
			if err := m.ForceFlush(); err != nil {
				t.Fatal(err)
			}
			sv, io := newView(t)
			                                                                                
			sv.Del(keys.KeyMinerExitRecord(fmt.Sprintf("0x%040x", 101)))
			io.reset()

			exec := &Executor{LivenessTracker: liveness.NewTracker(liveness.DefaultConfig()), networkChainID: protocol.Local20ChainID}
			start := time.Now()
			if err := exec.processMinerExitUnlocks(&pb.Block{Header: &pb.BlockHeader{Height: 110}}, sv); err != nil {
				t.Fatalf("processMinerExitUnlocks: %v", err)
			}
			dur := time.Since(start)
			                                                                                                                                   
			if io.prefixes[keys.KeyMinerExitPrefix()] != 1 {
				t.Fatalf("expected exactly 1 miner_exit prefix scan, got %d", io.prefixes[keys.KeyMinerExitPrefix()])
			}
			if io.gets != 0 {
				t.Fatalf("expected 0 point gets during batched exit unlock, got %d", io.gets)
			}
			                                                                                                              
			maxExpectedBatchKeys := voluntaryCount*3 + 4
			if io.batchKeys > maxExpectedBatchKeys {
				t.Fatalf("batchKeys=%d exceeded voluntary-only bound %d (kicked records leaked IO)", io.batchKeys, maxExpectedBatchKeys)
			}
			t.Logf("Exits=%d voluntaryDue=%d kickedLocked=%d dur=%s scans=%d batches=%d batchKeys=%d pointGets=%d",
				n, voluntaryCount, n-voluntaryCount-1, dur, io.scans, io.batches, io.batchKeys, io.gets)
		})
	}

	                                                                                      
	m, newView := newPerfStateDB(t)
	cfg := liveness.DefaultConfig()
	cfg.MinSamples, cfg.MinReporters, cfg.WindowFloor, cfg.WindowCeil = 3, 3, 3, 3
	tr := liveness.NewTracker(cfg)
	tr.SetStore(m)
	tr.SetActivationChurnPolicy(20, 2, 16)
	svInit, _ := newView(t)
	for i := 0; i < 4; i++ {
		if _, err := tr.RegisterMinerAtHeight(svInit, fmt.Sprintf("0x%040x", i+1), protocol.MinMinerStakeRaw, 0); err != nil {
			t.Fatal(err)
		}
	}
	probIdxs := make([]uint32, 0, 257)
	for i := 0; i < 257; i++ {
		idx, err := tr.RegisterMinerAtHeight(svInit, fmt.Sprintf("0x%040x", i+1000), protocol.MinMinerStakeRaw, 1)
		if err != nil {
			t.Fatal(err)
		}
		probIdxs = append(probIdxs, idx)
	}
	                                                                                                      
	                                                                   
	reportSlice := probIdxs[:protocol.MaxLivenessReportsPerBlock]
	for h := uint64(2); h <= 3; h++ {
		tr.ProcessBlockWithOnlineReporter(svInit, h, fmt.Sprintf("0x%040x", h-1), reportSlice, nil, reportSlice)
	}
	svCheck, ioCheck := newView(t)
	tr.ProcessBlockWithOnlineReporter(svCheck, 4, fmt.Sprintf("0x%040x", 3), reportSlice, nil, reportSlice)
	if ioCheck.minerWrites != 2 {
		t.Fatalf("expected exactly 2 promoted miner writes under churn quota=2, got minerWrites=%d", ioCheck.minerWrites)
	}
	if tr.GetActiveCount() != 6 {
		t.Fatalf("activeCount=%d want 6 (4 genesis + 2 FIFO promoted)", tr.GetActiveCount())
	}
}

                                                                         
                                                                            
                                                                               
                                                                             
func TestActivationChurnV2BoundaryScaleRegression(t *testing.T) {
	const hAct = protocol.ProductionActivationChurnV2ActivationHeight
	seedOverlay := func(sv *custodyTimingView, io *custodyTimingIO) {
		sv.Del(keys.KeyAccount("0xdead000000000000000000000000000000000000"))
		for i := 0; i < 64; i++ {
			sv.Set(fmt.Sprintf("v1_overlay_churn_%04d", i), []byte("v"))
		}
		io.reset()
	}

	                                                                                                        
	for _, n := range []int{255, 256, 257} {
		t.Run(fmt.Sprintf("Prod51025_N=%d", n), func(t *testing.T) {
			m, newView := newPerfStateDB(t)
			if _, err := m.SyncStateUpdates(1, []interface{}{&WriteOp{Key: keys.KeyAccount("0xdead000000000000000000000000000000000000"), Value: []byte("stale")}}); err != nil {
				t.Fatal(err)
			}
			if err := m.ForceFlush(); err != nil {
				t.Fatal(err)
			}
			cfg := liveness.DefaultConfig()
			cfg.MinSamples, cfg.MinReporters, cfg.WindowFloor, cfg.WindowCeil = 3, 3, 10, 10
			tr := liveness.NewTracker(cfg)
			tr.SetStore(m)
			exec := &Executor{LivenessTracker: tr, networkChainID: protocol.ProductionChainID}

			svInit, _ := newView(t)
			for i := 0; i < 4; i++ {
				if _, err := tr.RegisterMinerAtHeight(svInit, fmt.Sprintf("0x%040x", i+1), protocol.MinMinerStakeRaw, 0); err != nil {
					t.Fatal(err)
				}
			}
			probIdxs := make([]uint32, 0, n)
			for i := 0; i < n; i++ {
				idx, err := tr.RegisterMinerAtHeight(svInit, fmt.Sprintf("0x%040x", i+1000), protocol.MinMinerStakeRaw, 1)
				if err != nil {
					t.Fatal(err)
				}
				probIdxs = append(probIdxs, idx)
			}
			reportSlice := probIdxs
			if len(reportSlice) > protocol.MaxLivenessReportsPerBlock {
				reportSlice = reportSlice[:protocol.MaxLivenessReportsPerBlock]
			}
			for step, h := range []uint64{hAct - 3, hAct - 2} {
				if err := exec.applyChainProbationPolicy(h); err != nil {
					t.Fatal(err)
				}
				tr.ProcessBlockWithOnlineReporter(svInit, h, fmt.Sprintf("0x%040x", step+1), reportSlice, nil, reportSlice)
			}

			                                                                       
			svPre, ioPre := newView(t)
			seedOverlay(svPre, ioPre)
			tPre := time.Now()
			if err := exec.applyChainProbationPolicy(hAct - 1); err != nil {
				t.Fatal(err)
			}
			tr.ProcessBlockWithOnlineReporter(svPre, hAct-1, fmt.Sprintf("0x%040x", 3), reportSlice, nil, reportSlice)
			durPre := time.Since(tPre)
			if ioPre.gets != 0 || ioPre.batches != 0 || ioPre.scans != 0 || ioPre.minerWrites != 2 {
				t.Fatalf("N=%d H=%d IO=(gets=%d batches=%d scans=%d minerWrites=%d) want (0,0,0,2)", n, hAct-1, ioPre.gets, ioPre.batches, ioPre.scans, ioPre.minerWrites)
			}
			if ep, used, quota := tr.GetActivationChurnState(); ep != 5 || used != 2 || quota != 2 || tr.GetActiveCount() != 6 {
				t.Fatalf("N=%d H=%d state=(ep=%d used=%d quota=%d active=%d) want (5,2,2,6)", n, hAct-1, ep, used, quota, tr.GetActiveCount())
			}

			                                                                        
			svAct, ioAct := newView(t)
			seedOverlay(svAct, ioAct)
			tAct := time.Now()
			if err := exec.applyChainProbationPolicy(hAct); err != nil {
				t.Fatal(err)
			}
			tr.ProcessBlockWithOnlineReporter(svAct, hAct, fmt.Sprintf("0x%040x", 4), reportSlice, nil, reportSlice)
			durAct := time.Since(tAct)
			if ioAct.gets != 0 || ioAct.batches != 0 || ioAct.scans != 0 || ioAct.minerWrites != 4 {
				t.Fatalf("N=%d H=%d IO=(gets=%d batches=%d scans=%d minerWrites=%d) want (0,0,0,4)", n, hAct, ioAct.gets, ioAct.batches, ioAct.scans, ioAct.minerWrites)
			}
			if ep, used, quota := tr.GetActivationChurnState(); ep != 6 || used != 4 || quota != 4 || tr.GetActiveCount() != 10 {
				t.Fatalf("N=%d H=%d state=(ep=%d used=%d quota=%d active=%d) want (6,4,4,10)", n, hAct, ep, used, quota, tr.GetActiveCount())
			}

			                                                                            
			svPost, ioPost := newView(t)
			seedOverlay(svPost, ioPost)
			if err := exec.applyChainProbationPolicy(hAct + 1); err != nil {
				t.Fatal(err)
			}
			tr.ProcessBlockWithOnlineReporter(svPost, hAct+1, fmt.Sprintf("0x%040x", 1), reportSlice, nil, reportSlice)
			if ioPost.gets != 0 || ioPost.batches != 0 || ioPost.scans != 0 || ioPost.minerWrites != 0 || tr.GetActiveCount() != 10 {
				t.Fatalf("N=%d H=%d IO=(gets=%d batches=%d scans=%d minerWrites=%d) active=%d want (0,0,0,0) active=10",
					n, hAct+1, ioPost.gets, ioPost.batches, ioPost.scans, ioPost.minerWrites, tr.GetActiveCount())
			}
			t.Logf("Prod51025 N=%d H=%d(%s,writes=%d) H=%d(%s,writes=%d) dbReads=0", n, hAct-1, durPre, ioPre.minerWrites, hAct, durAct, ioAct.minerWrites)
		})
	}

	                                                                                
	t.Run("Local20_N=20_IsolatedAt103680", func(t *testing.T) {
		m, newView := newPerfStateDB(t)
		cfg := liveness.DefaultConfig()
		cfg.MinSamples, cfg.MinReporters, cfg.WindowFloor, cfg.WindowCeil = 3, 3, 10, 10
		tr := liveness.NewTracker(cfg)
		tr.SetStore(m)
		exec := &Executor{LivenessTracker: tr, networkChainID: protocol.Local20ChainID}

		svInit, _ := newView(t)
		for i := 0; i < 4; i++ {
			if _, err := tr.RegisterMinerAtHeight(svInit, fmt.Sprintf("0x%040x", i+1), protocol.MinMinerStakeRaw, 0); err != nil {
				t.Fatal(err)
			}
		}
		probIdxs := make([]uint32, 0, 20)
		for i := 0; i < 20; i++ {
			idx, err := tr.RegisterMinerAtHeight(svInit, fmt.Sprintf("0x%040x", i+1000), protocol.MinMinerStakeRaw, 1)
			if err != nil {
				t.Fatal(err)
			}
			probIdxs = append(probIdxs, idx)
		}
		for step, h := range []uint64{hAct - 2, hAct - 1} {
			if err := exec.applyChainProbationPolicy(h); err != nil {
				t.Fatal(err)
			}
			tr.ProcessBlockWithOnlineReporter(svInit, h, fmt.Sprintf("0x%040x", step+1), probIdxs, nil, probIdxs)
		}
		svAct, ioAct := newView(t)
		seedOverlay(svAct, ioAct)
		if err := exec.applyChainProbationPolicy(hAct); err != nil {
			t.Fatal(err)
		}
		tr.ProcessBlockWithOnlineReporter(svAct, hAct, fmt.Sprintf("0x%040x", 3), probIdxs, nil, probIdxs)
		if ioAct.gets != 0 || ioAct.batches != 0 || ioAct.scans != 0 || ioAct.minerWrites != 2 {
			t.Fatalf("Local20 H=%d IO=(gets=%d batches=%d scans=%d minerWrites=%d) want (0,0,0,2)", hAct, ioAct.gets, ioAct.batches, ioAct.scans, ioAct.minerWrites)
		}
		if _, used, quota := tr.GetActivationChurnState(); used != 2 || quota != 2 || tr.GetActiveCount() != 6 {
			t.Fatalf("Local20 H=%d used=%d quota=%d active=%d want (2,2,6)", hAct, used, quota, tr.GetActiveCount())
		}
	})

	                                                                                               
	t.Run("EndToEndProcessLivenessHooks_N=257", func(t *testing.T) {
		m, newView := newPerfStateDB(t)
		cfg := liveness.DefaultConfig()
		cfg.MinSamples, cfg.MinReporters, cfg.WindowFloor, cfg.WindowCeil = 3, 3, 10, 10
		tr := liveness.NewTracker(cfg)
		tr.SetStore(m)
		exec := &Executor{LivenessTracker: tr, networkChainID: protocol.ProductionChainID}

		svInit, _ := newView(t)
		for i := 0; i < 4; i++ {
			if _, err := tr.RegisterMinerAtHeight(svInit, fmt.Sprintf("0x%040x", i+1), protocol.MinMinerStakeRaw, 0); err != nil {
				t.Fatal(err)
			}
		}
		probIdxs := make([]uint32, 0, 257)
		for i := 0; i < 257; i++ {
			idx, err := tr.RegisterMinerAtHeight(svInit, fmt.Sprintf("0x%040x", i+1000), protocol.MinMinerStakeRaw, 1)
			if err != nil {
				t.Fatal(err)
			}
			probIdxs = append(probIdxs, idx)
		}
		reportSlice := probIdxs[:protocol.MaxLivenessReportsPerBlock]
		for step, h := range []uint64{hAct - 3, hAct - 2} {
			blk := &pb.Block{Header: &pb.BlockHeader{Height: h, Miner: fmt.Sprintf("0x%040x", step+1), SampledReports: reportSlice, OnlineReports: reportSlice}}
			if _, _, err := exec.processLivenessHooks(blk, svInit); err != nil {
				t.Fatal(err)
			}
		}

		for _, tc := range []struct {
			height      uint64
			miner       string
			wantWrites  int
			wantActive  int
			wantQuota   int
		}{
			{hAct - 1, fmt.Sprintf("0x%040x", 3), 2, 6, 2},
			{hAct, fmt.Sprintf("0x%040x", 4), 4, 10, 4},
			{hAct + 1, fmt.Sprintf("0x%040x", 1), 0, 10, 4},
		} {
			sv, io := newView(t)
			seedOverlay(sv, io)
			blk := &pb.Block{Header: &pb.BlockHeader{Height: tc.height, Miner: tc.miner, SampledReports: reportSlice, OnlineReports: reportSlice}}
			t0 := time.Now()
			if _, _, err := exec.processLivenessHooks(blk, sv); err != nil {
				t.Fatalf("H=%d processLivenessHooks: %v", tc.height, err)
			}
			dur := time.Since(t0)
			if io.minerWrites != tc.wantWrites || tr.GetActiveCount() != tc.wantActive {
				t.Fatalf("H=%d minerWrites=%d active=%d want writes=%d active=%d", tc.height, io.minerWrites, tr.GetActiveCount(), tc.wantWrites, tc.wantActive)
			}
			if _, _, quota := tr.GetActivationChurnState(); quota != tc.wantQuota {
				t.Fatalf("H=%d quota=%d want %d", tc.height, quota, tc.wantQuota)
			}
			                                                                                 
			if unpromotedReads := io.readKeys[keys.KeyAccount(fmt.Sprintf("0x%040x", 1200))]; unpromotedReads != 0 {
				t.Fatalf("H=%d read unpromoted probation account %d times", tc.height, unpromotedReads)
			}
			t.Logf("EndToEnd H=%d dur=%s minerWrites=%d active=%d quota=%d gets=%d scans=%d", tc.height, dur, io.minerWrites, tr.GetActiveCount(), tc.wantQuota, io.gets, io.scans)
		}
	})
}
