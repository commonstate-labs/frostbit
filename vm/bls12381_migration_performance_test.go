package vm

import (
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"dex/assetid"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
	"dex/protocol"
	"dex/utils"

	"google.golang.org/protobuf/proto"
)

type blsPerfStateView struct {
	*custodyTimingView
	chainID uint64
	height  uint64
}

func (v *blsPerfStateView) NetworkChainID() uint64          { return v.chainID }
func (v *blsPerfStateView) ExecutionHeight() (uint64, bool) { return v.height, true }

func wrapBLSPerfView(v *custodyTimingView, chainID, height uint64) *blsPerfStateView {
	return &blsPerfStateView{custodyTimingView: v, chainID: chainID, height: height}
}

func seedOverlayNoiseAndTombstone(sv StateView, tombstoneKey string) {
	sv.Del(tombstoneKey)
	for i := 0; i < 64; i++ {
		sv.Set(fmt.Sprintf("v1_bls_perf_overlay_%04d", i), []byte("noise"))
	}
}

                                                                                                                        
                                                                                                       
func TestBLS12381MinerInfoBindingIORegression(t *testing.T) {
	const (
		chainID uint64 = 51911
		phaseA  uint64 = 10
		cutover uint64 = 20
	)
	restore := protocol.SetBLS12381ScheduleForTest(chainID, phaseA, cutover)
	defer restore()

	m, newView := newPerfStateDB(t)
	km := newMinerTestKey(t)
	addr := km.GetAddress()
	bnPub, err := km.BLSPublicKeyBytes()
	if err != nil {
		t.Fatal(err)
	}
	tombstoneKey := keys.KeyAccount("0xdead000000000000000000000000000000000001")
	acctRaw, err := proto.Marshal(&pb.Account{
		Address: addr, Index: 0, IsMiner: true, Ip: "10.1.0.1:6000", RewardAddress: addr,
		PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
			int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2):        bnPub,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SyncStateUpdates(1, []interface{}{
		&WriteOp{Key: keys.KeyAccount(addr), Value: acctRaw},
		&WriteOp{Key: tombstoneKey, Value: []byte("stale")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	pop, err := km.SignBLS12381PoP(chainID, addr)
	if err != nil {
		t.Fatal(err)
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_MinerInfoTx{MinerInfoTx: &pb.MinerInfoTx{
		Base: &pb.BaseMessage{
			TxId: "perf-bind-1", FromAddress: addr, ChainId: chainID, ExecutedHeight: phaseA,
			PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
				int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): km.PublicKeyBytes(),
			}},
		},
		Endpoint:          "",
		Bls12381PublicKey: km.GetBLS12381PublicKeyBytes(),
		Bls12381Proof:     pop,
	}}}

	                                                       
	rawSV1, io1 := newView(t)
	sv1 := wrapBLSPerfView(rawSV1, chainID, phaseA)
	seedOverlayNoiseAndTombstone(sv1, tombstoneKey)
	io1.reset()

	start := time.Now()
	ws1, rc1, err := (&MinerInfoTxHandler{}).DryRun(tx, sv1)
	dur1 := time.Since(start)
	if err != nil || rc1 == nil || rc1.Status != "SUCCEED" {
		t.Fatalf("first MinerInfoTx bind failed: rc=%+v err=%v", rc1, err)
	}
	if io1.gets > 2 || io1.batches != 0 || io1.scans != 0 || io1.sets > 2 || len(ws1) > 2 {
		t.Fatalf("first bind IO violation: gets=%d batches=%d scans=%d sets=%d ws=%d (want gets<=2 batches=0 scans=0 sets<=2 ws<=2)",
			io1.gets, io1.batches, io1.scans, io1.sets, len(ws1))
	}
	                                                                      
	if _, err := m.SyncStateUpdates(2, writeOpsAsInterfaces(ws1)); err != nil {
		t.Fatal(err)
	}
	if err := m.ForceFlush(); err != nil {
		t.Fatal(err)
	}

	                                                                         
	rawSV2, io2 := newView(t)
	sv2 := wrapBLSPerfView(rawSV2, chainID, phaseA+1)
	seedOverlayNoiseAndTombstone(sv2, tombstoneKey)
	io2.reset()

	start2 := time.Now()
	ws2, rc2, err := (&MinerInfoTxHandler{}).DryRun(tx, sv2)
	dur2 := time.Since(start2)
	if err != nil || rc2 == nil || rc2.Status != "SUCCEED" {
		t.Fatalf("idempotent MinerInfoTx bind failed: rc=%+v err=%v", rc2, err)
	}
	if io2.gets > 2 || io2.batches != 0 || io2.scans != 0 || io2.sets != 0 || len(ws2) != 0 {
		t.Fatalf("idempotent bind IO violation: gets=%d batches=%d scans=%d sets=%d ws=%d (want gets<=2 batches=0 scans=0 sets=0 ws=0)",
			io2.gets, io2.batches, io2.scans, io2.sets, len(ws2))
	}
	t.Logf("MinerInfoTx firstBind=(dur=%s gets=%d sets=%d ws=%d scans=%d) idempotent=(dur=%s gets=%d sets=%d ws=%d scans=%d)",
		dur1, io1.gets, io1.sets, len(ws1), io1.scans, dur2, io2.gets, io2.sets, len(ws2), io2.scans)
}

                                                               
                                                                                      
                                                                                                                                       
                                                                                                      
func TestBLS12381CutoverScaleAndSteadyStateIORegression(t *testing.T) {
	const (
		chainID uint64 = 51912
		phaseA  uint64 = 10
		hCut    uint64 = 20
	)
	restore := protocol.SetBLS12381ScheduleForTest(chainID, phaseA, hCut)
	defer restore()

	                                                                       
	const maxM = 100
	kms := make([]*utils.KeyManager, maxM)
	bnPubs := make([][]byte, maxM)
	bls12381Pubs := make([][]byte, maxM)
	for i := 0; i < maxM; i++ {
		kms[i] = newMinerTestKey(t)
		bn, err := kms[i].BLSPublicKeyBytes()
		if err != nil {
			t.Fatal(err)
		}
		bnPubs[i] = bn
		bls12381Pubs[i] = kms[i].GetBLS12381PublicKeyBytes()
	}

	for _, M := range []int{4, 20, 100} {
		uSet := []int{0, 1}
		if q := M / 4; q > 1 {
			uSet = append(uSet, q)
		}
		for _, U := range uSet {
			t.Run(fmt.Sprintf("M=%d_U=%d", M, U), func(t *testing.T) {
				m, newView := newPerfStateDB(t)
				var ops []interface{}
				globalRaw, _ := json.Marshal(&liveness.GlobalInfo{NextIndex: uint32(M), ActiveCount: M, WindowSize: 20})
				ops = append(ops, &WriteOp{Key: keys.KeyLivenessGlobal(), Value: globalRaw})

				totalSupply := uint64(0)
				for i := 0; i < M; i++ {
					addr := kms[i].GetAddress()
					stake := protocol.MinMinerStakeRaw
					totalSupply += stake
					minerRaw, _ := json.Marshal(&liveness.MinerInfo{
						Index: uint32(i), Address: addr, State: liveness.StateActive, Stake: stake, MaturedStake: stake,
					})
					ops = append(ops, &WriteOp{Key: keys.KeyLivenessMiner(uint32(i)), Value: minerRaw})

					pkMap := map[int32][]byte{
						int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): kms[i].PublicKeyBytes(),
						int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2):        bnPubs[i],
					}
					if i >= U {                                             
						pkMap[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)] = bls12381Pubs[i]
					}
					acctRaw, _ := proto.Marshal(&pb.Account{
						Address: addr, Index: uint64(i), IsMiner: true, Ip: fmt.Sprintf("10.2.0.%d:6000", i+1),
						RewardAddress: addr, PublicKeys: &pb.PublicKeys{Keys: pkMap},
					})
					ops = append(ops, &WriteOp{Key: keys.KeyAccount(addr), Value: acctRaw})
					balRaw, _ := proto.Marshal(&pb.TokenBalanceRecord{
						Address: addr, Token: assetid.FB,
						Balance: &pb.TokenBalance{Balance: "0", MinerLockedBalance: strconv.FormatUint(stake, 10)},
					})
					ops = append(ops, &WriteOp{Key: keys.KeyBalance(addr, assetid.FB), Value: balRaw})
				}
				tokRaw, _ := proto.Marshal(&pb.Token{
					Address: assetid.FB, TotalSupply: strconv.FormatUint(totalSupply, 10), Owner: "0x0", Type: pb.TokenType_TOKEN_SYSTEM,
				})
				tombstoneKey := keys.KeyAccount("0xdead000000000000000000000000000000000002")
				ops = append(ops,
					&WriteOp{Key: keys.KeyToken(assetid.FB), Value: tokRaw},
					&WriteOp{Key: tombstoneKey, Value: []byte("stale")},
				)
				if _, err := m.SyncStateUpdates(1, ops); err != nil {
					t.Fatal(err)
				}
				if err := m.ForceFlush(); err != nil {
					t.Fatal(err)
				}

				tr := liveness.NewTracker(liveness.DefaultConfig())
				tr.SetStore(m)
				exec := &Executor{DB: m, LivenessTracker: tr, networkChainID: chainID}

				rawSV, io := newView(t)
				sv := wrapBLSPerfView(rawSV, chainID, hCut)
				seedOverlayNoiseAndTombstone(sv, tombstoneKey)
				io.reset()

				start := time.Now()
				changed, err := exec.applyBLS12381Cutover(sv, hCut)
				dur := time.Since(start)
				if err != nil {
					t.Fatalf("applyBLS12381Cutover: %v", err)
				}
				if changed != (U > 0) {
					t.Fatalf("changed=%v want %v", changed, U > 0)
				}
				if io.batches != 1 || io.batchKeys != M || io.scans != 0 {
					t.Fatalf("M=%d U=%d cutover read IO violation: batches=%d batchKeys=%d scans=%d (want batches=1 batchKeys=%d scans=0)",
						M, U, io.batches, io.batchKeys, io.scans, M)
				}
				if U == 0 {
					if io.sets != 1 {
						t.Fatalf("M=%d U=0 cutover writes=%d want 1 (receipt only)", M, io.sets)
					}
				} else {
					                                                                                                                       
					if maxSets := 4*U + 1; io.sets > maxSets {
						t.Fatalf("M=%d U=%d cutover writes=%d exceeded linear bound %d", M, U, io.sets, maxSets)
					}
				}
				if tr.GetActiveCount() != M-U {
					t.Fatalf("post-cutover ActiveCount=%d want %d", tr.GetActiveCount(), M-U)
				}
				cutBatches, cutBatchKeys, cutGets, cutScans, cutSets := io.batches, io.batchKeys, io.gets, io.scans, io.sets
				                                                                  
				AuditGlobalConservationDiff(conservationAuditDiff(sv.Diff()), hCut, m.Get)

				                                                                                   
				io.reset()
				certMiners, err := BuildCertificateActiveMinersForAlgo(tr, sv, pb.SignAlgo_SIGN_ALGO_BLS12381_G2)
				if err != nil || len(certMiners) != M-U {
					t.Fatalf("BuildCertificateActiveMinersForAlgo: len=%d want %d err=%v", len(certMiners), M-U, err)
				}
				if io.scans != 0 || io.gets != 0 || io.batches > 1 {
					t.Fatalf("cert active set IO violation: batches=%d gets=%d scans=%d", io.batches, io.gets, io.scans)
				}
				certBatches, certBatchKeys := io.batches, io.batchKeys

				                                                        
				rawSteady, ioSteady := newView(t)
				svSteady := wrapBLSPerfView(rawSteady, chainID, hCut+1)
				seedOverlayNoiseAndTombstone(svSteady, tombstoneKey)
				ioSteady.reset()

				steadyChanged, err := exec.applyBLS12381Cutover(svSteady, hCut+1)
				if err != nil || steadyChanged {
					t.Fatalf("steady-state cutover hook unexpected result: changed=%v err=%v", steadyChanged, err)
				}
				cleanup, err := exec.installBLS12381PromotionValidator(svSteady, hCut+1)
				if err != nil {
					t.Fatalf("steady-state promotion validator: %v", err)
				}
				if cleanup != nil {
					cleanup()
				}
				if ioSteady.gets != 0 || ioSteady.batches != 0 || ioSteady.batchKeys != 0 || ioSteady.scans != 0 || ioSteady.sets != 0 || ioSteady.dels != 0 {
					t.Fatalf("steady-state H_cut+1 leaked IO: gets=%d batches=%d batchKeys=%d scans=%d sets=%d dels=%d",
						ioSteady.gets, ioSteady.batches, ioSteady.batchKeys, ioSteady.scans, ioSteady.sets, ioSteady.dels)
				}

				t.Logf("M=%d U=%d cutover=%s cutIO=(batches=%d batchKeys=%d gets=%d scans=%d sets=%d) certIO=(batches=%d batchKeys=%d) steadyIO=(0,0,0,0)",
					M, U, dur, cutBatches, cutBatchKeys, cutGets, cutScans, cutSets, certBatches, certBatchKeys)
			})
		}
	}
}

                                                                                             
                                                                                                        
                                                                                                   
                                           
                                                                                      
func TestBLS12381ProbationPromotionGateBoundaryIORegression(t *testing.T) {
	const (
		chainID uint64 = 51913
		phaseA  uint64 = 5
		hCut    uint64 = 10
		Q       int    = 4
	)
	restore := protocol.SetBLS12381ScheduleForTest(chainID, phaseA, hCut)
	defer restore()

	sampleKM := newMinerTestKey(t)
	validBLS12381 := sampleKM.GetBLS12381PublicKeyBytes()

	cases := []struct {
		name           string
		pDue           int
		unmigratedDue  int
		wantPromoted   int
		wantChurnUsed  int
	}{
		{name: "Pdue=Q-1_mixed", pDue: Q - 1, unmigratedDue: 1, wantPromoted: Q - 2, wantChurnUsed: Q - 2},
		{name: "Pdue=Q_mixed", pDue: Q, unmigratedDue: 1, wantPromoted: Q - 1, wantChurnUsed: Q - 1},
		{name: "Pdue=Q+1_mixed_fills_Q", pDue: Q + 1, unmigratedDue: 1, wantPromoted: Q, wantChurnUsed: Q},
		{name: "Pdue=Q+2_mixed_caps_at_Q", pDue: Q + 2, unmigratedDue: 1, wantPromoted: Q, wantChurnUsed: Q},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, newView := newPerfStateDB(t)
			lcfg := liveness.DefaultConfig()
			lcfg.MinSamples = 3
			lcfg.MinReporters = 3
			lcfg.WindowFloor = 3
			lcfg.WindowCeil = 3
			tr := liveness.NewTracker(lcfg)
			tr.SetActivationChurnPolicy(20, Q, 16)

			const activeCount = 4
			const immatureCount = 8
			seedSV := NewStateView(nil, nil)
			var seedOps []interface{}
			for i := 0; i < activeCount; i++ {
				addr := fmt.Sprintf("0x%040x", i+1)
				if _, err := tr.RegisterMinerAtHeight(seedSV, addr, protocol.MinMinerStakeRaw, 0); err != nil {
					t.Fatal(err)
				}
			}
			dueIdxs := make([]uint32, 0, tc.pDue)
			dueAddrs := make([]string, 0, tc.pDue)
			for i := 0; i < tc.pDue; i++ {
				addr := fmt.Sprintf("0x%040x", 100+i)
				idx, err := tr.RegisterMinerAtHeight(seedSV, addr, protocol.MinMinerStakeRaw, 5)                                  
				if err != nil {
					t.Fatal(err)
				}
				dueIdxs = append(dueIdxs, idx)
				dueAddrs = append(dueAddrs, addr)
				pkMap := map[int32][]byte{}
				if i >= tc.unmigratedDue {
					pkMap[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)] = validBLS12381
				}
				acctRaw, _ := proto.Marshal(&pb.Account{Address: addr, IsMiner: true, PublicKeys: &pb.PublicKeys{Keys: pkMap}})
				seedOps = append(seedOps, &WriteOp{Key: keys.KeyAccount(addr), Value: acctRaw})
			}
			                                                                                                        
			for i := 0; i < immatureCount; i++ {
				addr := fmt.Sprintf("0x%040x", 500+i)
				if _, err := tr.RegisterMinerAtHeight(seedSV, addr, protocol.MinMinerStakeRaw, 11); err != nil {
					t.Fatal(err)
				}
				acctRaw, _ := proto.Marshal(&pb.Account{Address: addr, IsMiner: true})
				seedOps = append(seedOps, &WriteOp{Key: keys.KeyAccount(addr), Value: acctRaw})
			}
			tombstoneKey := keys.KeyAccount("0xdead000000000000000000000000000000000003")
			seedOps = append(seedOps, &WriteOp{Key: tombstoneKey, Value: []byte("stale")})
			seedOps = append(seedOps, writeOpsAsInterfaces(seedSV.Diff())...)
			if _, err := m.SyncStateUpdates(1, seedOps); err != nil {
				t.Fatal(err)
			}
			if err := m.ForceFlush(); err != nil {
				t.Fatal(err)
			}

			                                                                                     
			svPrep, _ := newView(t)
			tr.ProcessBlockWithOnlineReporter(svPrep, 10, fmt.Sprintf("0x%040x", 1), dueIdxs, nil, dueIdxs)
			tr.ProcessBlockWithOnlineReporter(svPrep, 11, fmt.Sprintf("0x%040x", 2), dueIdxs, nil, dueIdxs)

			                                                                                                       
			exec := &Executor{DB: m, LivenessTracker: tr, networkChainID: chainID}
			rawSV, io := newView(t)
			sv := wrapBLSPerfView(rawSV, chainID, 12)
			seedOverlayNoiseAndTombstone(sv, tombstoneKey)
			io.reset()

			start := time.Now()
			cleanup, err := exec.installBLS12381PromotionValidator(sv, 12)
			gateDur := time.Since(start)
			if err != nil {
				t.Fatalf("installBLS12381PromotionValidator: %v", err)
			}
			defer cleanup()
			if io.batches != 1 || io.batchKeys != tc.pDue || io.gets != 0 || io.scans != 0 {
				t.Fatalf("%s gate IO violation: batches=%d batchKeys=%d gets=%d scans=%d (want batches=1 batchKeys=%d gets=0 scans=0)",
					tc.name, io.batches, io.batchKeys, io.gets, io.scans, tc.pDue)
			}

			                                                                           
			io.reset()
			tr.ProcessBlockWithOnlineReporter(sv, 12, fmt.Sprintf("0x%040x", 3), dueIdxs, nil, dueIdxs)
			if io.gets != 0 || io.batches != 0 || io.scans != 0 {
				t.Fatalf("%s ProcessBlock callback leaked DB reads: gets=%d batches=%d scans=%d", tc.name, io.gets, io.batches, io.scans)
			}
			for i := 0; i < tc.unmigratedDue; i++ {
				if tr.GetMinerState(dueAddrs[i]) != int(liveness.StateProbation) {
					t.Fatalf("%s unmigrated candidate %d must remain Probation", tc.name, i)
				}
			}
			gotPromoted := tr.GetActiveCount() - activeCount
			if gotPromoted != tc.wantPromoted {
				t.Fatalf("%s promoted=%d want %d", tc.name, gotPromoted, tc.wantPromoted)
			}
			_, used, quota := tr.GetActivationChurnState()
			if used != tc.wantChurnUsed || quota != Q {
				t.Fatalf("%s churn=(used=%d, quota=%d) want (%d, %d)", tc.name, used, quota, tc.wantChurnUsed, Q)
			}
			t.Logf("%s P_due=%d unmigrated=%d promoted=%d churn=%d/%d gateDur=%s batchKeys=%d",
				tc.name, tc.pDue, tc.unmigratedDue, gotPromoted, used, quota, gateDur, tc.pDue)
		})
	}
}
