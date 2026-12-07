package vm

import (
	"fmt"
	"math/big"
	"runtime"
	"strconv"
	"testing"
	"time"

	"dex/assetid"
	"dex/config"
	"dex/db"
	bridgeasset "dex/frost/asset"
	chainpkg "dex/frost/chain"
	"dex/interfaces"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/proto"
)

                                                                                 
type evmV4PerfIO struct {
	gets, batches, batchKeys, scans, scanRows int
	logicalGets, logicalBatches               int
	logicalBatchKeys, sets, dels              int
	prefixes                                  map[string]int
}

func (c *evmV4PerfIO) reset() {
	*c = evmV4PerfIO{prefixes: make(map[string]int)}
}

type evmV4PerfView struct {
	StateView
	io *evmV4PerfIO
}

func (v *evmV4PerfView) Get(k string) ([]byte, bool, error) {
	v.io.logicalGets++
	return v.StateView.Get(k)
}

func (v *evmV4PerfView) GetMany(ks []string) (map[string][]byte, error) {
	v.io.logicalBatches++
	v.io.logicalBatchKeys += len(ks)
	return v.StateView.(interface {
		GetMany([]string) (map[string][]byte, error)
	}).GetMany(ks)
}

func (v *evmV4PerfView) Set(k string, val []byte) {
	v.io.sets++
	v.StateView.Set(k, val)
}

func (v *evmV4PerfView) Del(k string) {
	v.io.dels++
	v.StateView.Del(k)
}

func newEVMV4PerfManager(t *testing.T, name string) *db.Manager {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1                                   
	cfg.Database.StateDB.CheckpointEvery = 1000000
	mgr, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger(name, 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mgr.Close() })
	mgr.InitWriteQueue(1024, time.Hour)
	return mgr
}

func newEVMV4PerfView(mgr *db.Manager) (*evmV4PerfView, *evmV4PerfIO) {
	io := &evmV4PerfIO{}
	io.reset()
	sv := NewStateViewWithLimitScanOrderedAndBatch(
		func(k string) ([]byte, error) {
			io.gets++
			return mgr.Get(k)
		},
		func(ks []string) (map[string][]byte, error) {
			io.batches++
			io.batchKeys += len(ks)
			return mgr.GetKVs(ks)
		},
		func(p string) (map[string][]byte, error) {
			io.scans++
			io.prefixes[p]++
			rows, err := mgr.Scan(p)
			io.scanRows += len(rows)
			return rows, err
		},
		func(p string, l int) (map[string][]byte, error) {
			io.scans++
			io.prefixes[p]++
			rows, err := mgr.ScanKVWithLimit(p, l)
			io.scanRows += len(rows)
			return rows, err
		},
		func(p string, l int) (map[string][]byte, error) {
			io.scans++
			io.prefixes[p]++
			rows, err := mgr.ScanKVWithLimitReverse(p, l)
			io.scanRows += len(rows)
			return rows, err
		},
		func(p string, l int, r bool) ([]interfaces.KVPair, error) {
			io.scans++
			io.prefixes[p]++
			rows, err := mgr.ScanKVWithLimitOrdered(p, l, r)
			io.scanRows += len(rows)
			return rows, err
		},
		func(p, startAfter string, l int, r bool) ([]interfaces.KVPair, error) {
			io.scans++
			io.prefixes[p]++
			rows, err := mgr.ScanKVWithLimitOrderedAfter(p, startAfter, l, r)
			io.scanRows += len(rows)
			return rows, err
		},
	)
	return &evmV4PerfView{StateView: sv, io: io}, io
}

func syncPerfOps(t *testing.T, mgr *db.Manager, height uint64, ops []interface{}) {
	t.Helper()
	if _, err := mgr.SyncStateUpdates(height, ops); err != nil {
		t.Fatalf("SyncStateUpdates(h=%d): %v", height, err)
	}
	if err := mgr.ForceFlush(); err != nil {
		t.Fatalf("ForceFlush(h=%d): %v", height, err)
	}
}

func commitPerfView(t *testing.T, mgr *db.Manager, height uint64, sv StateView) {
	t.Helper()
	diff := sv.Diff()
	ops := make([]interface{}, len(diff))
	for i := range diff {
		ops[i] = &diff[i]
	}
	syncPerfOps(t, mgr, height, ops)
}

func perfDualETHConfig(t *testing.T, v0Policy pb.VaultDepositPolicy, cutoff, sweepActivate uint64) *pb.FrostVaultConfig {
	t.Helper()
	v3GuardPub := v3BN128Pub(big.NewInt(17))
	_, v4GuardPx, _ := v4TestSecpKey(701)
	v0Ref := "0x1111111111111111111111111111111111111111"
	v1Ref := "0x4444444444444444444444444444444444444444"
	cfg := testVaultCommitteePolicyConfig("eth", 4)
	cfg.SignAlgo = pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128
	cfg.AuthorityProtocol = protocol.AuthorityProtocolV3
	cfg.DepositProtocol = protocol.DepositProtocolVault
	cfg.EvmChainId = 1
	cfg.GuardianPubkey = v3GuardPub
	cfg.VaultCount = 2
	cfg.VaultRefs = []string{v0Ref, v1Ref}
	cfg.VaultSpecs = []*pb.FrostVaultSpec{
		{
			VaultId:             0,
			SignAlgo:            pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
			AuthorityProtocol:   protocol.AuthorityProtocolV3,
			GuardianPubkey:      v3GuardPub,
			VaultRef:            v0Ref,
			DepositPolicy:       v0Policy,
			DepositCutoffHeight: cutoff,
			SweepActivateHeight: sweepActivate,
		},
		{
			VaultId:           1,
			SignAlgo:          pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
			AuthorityProtocol: protocol.AuthorityProtocolV4,
			GuardianPubkey:    v4GuardPx,
			VaultRef:          v1Ref,
			DepositPolicy:     pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN,
		},
	}
	return cfg
}

func perfAssetID(t *testing.T, idx int) (string, string) {
	t.Helper()
	contract := fmt.Sprintf("0x%040x", idx+1000)
	id, err := bridgeasset.Resolve("eth", contract)
	if err != nil {
		t.Fatal(err)
	}
	return id.ID, id.Contract
}

                                                                                                                                                                    
func TestEVMV4SweepPaginationBoundsRealStateView(t *testing.T) {
	v3OpPub := v3BN128Pub(big.NewInt(13))
	_, v4OpPx, _ := v4TestSecpKey(719)
	members := []string{"0x0000000000000000000000000000000000000001", "0x0000000000000000000000000000000000000002", "0x0000000000000000000000000000000000000003", "0x0000000000000000000000000000000000000004"}

	for _, assetCount := range []int{63, 64, 65, 256} {
		t.Run(fmt.Sprintf("assets=%d", assetCount), func(t *testing.T) {
			mgr := newEVMV4PerfManager(t, fmt.Sprintf("v4-sweep-%d", assetCount))
			cfg := perfDualETHConfig(t, pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED, 10, 12)
			var ops []interface{}
			put := func(k string, v []byte) { ops = append(ops, &WriteOp{Key: k, Value: v}) }
			put(keys.KeyFrostVaultConfig("eth", 0), mustMarshalTestProto(t, cfg))
			put(keys.KeyFrostVaultState("eth", 0), mustMarshalTestProto(t, &pb.FrostVaultState{
				Chain: "eth", VaultId: 0, KeyEpoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
				GroupPubkey: v3OpPub, Status: VaultStatusDrainingOut, CommitteeMembers: members, CommitteeThreshold: 3,
			}))
			put(keys.KeyFrostVaultState("eth", 1), mustMarshalTestProto(t, &pb.FrostVaultState{
				Chain: "eth", VaultId: 1, KeyEpoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
				GroupPubkey: v4OpPx, Status: VaultStatusActive, ActiveSinceHeight: 1,
				NextCommitteeReviewHeight: 1 + protocol.VaultCommitteeTermBlocks, CommitteeMembers: members, CommitteeThreshold: 3,
			}))

			expectedAssets := make(map[string]*big.Int, assetCount)
			for i := 0; i < assetCount; i++ {
				aid, _ := perfAssetID(t, i)
				amt := big.NewInt(int64(10000 + i))
				expectedAssets[aid] = amt
				put(keys.KeyFrostVaultAvailableBalance("eth", aid, 0), []byte(amt.String()))
				                                                                                
				put(keys.KeyFrostVaultAvailableBalance("eth", aid, 1), []byte("50000"))
			}
			                                                                                                                              
			ghostAsset, _ := perfAssetID(t, assetCount+999)
			ghostKey := keys.KeyFrostVaultAvailableBalance("eth", ghostAsset, 0)
			put(ghostKey, []byte("77777"))
			syncPerfOps(t, mgr, 1, ops)

			height := uint64(20)
			rounds := 0
			totalSwept := 0
			totalScans := 0
			totalBatchKeys := 0
			totalSets := 0
			sweptSet := make(map[string]bool, assetCount)
			tStart := time.Now()

			for {
				height++
				sv, io := newEVMV4PerfView(mgr)
				if rounds == 0 {
					                                                             
					sv.Del(ghostKey)
				}
				io.reset()
				if err := processLegacyV3VaultDrainAndRetire(sv, height); err != nil {
					t.Fatalf("round %d processLegacyV3VaultDrainAndRetire: %v", rounds, err)
				}

				v0Raw, exists, err := sv.Get(keys.KeyFrostVaultState("eth", 0))
				if err != nil || !exists {
					t.Fatalf("read v0: %v", err)
				}
				var v0 pb.FrostVaultState
				if err := proto.Unmarshal(v0Raw, &v0); err != nil {
					t.Fatal(err)
				}
				if v0.Status == VaultStatusRetired {
					commitPerfView(t, mgr, height, sv)
					break
				}

				rounds++
				if io.scans != 1 {
					t.Fatalf("assets=%d round=%d: expected exactly 1 prefix scan, got %d (prefixes=%v)", assetCount, rounds, io.scans, io.prefixes)
				}
				if io.prefixes[keys.KeyFrostVaultAvailablePrefix("eth")] != 1 {
					t.Fatalf("assets=%d round=%d: expected 1 scan on avail prefix, got %v", assetCount, rounds, io.prefixes)
				}
				totalScans += io.scans
				totalBatchKeys += io.batchKeys
				totalSets += io.sets

				                                                                      
				headRaw, _, _ := sv.Get(keys.KeyFrostWithdrawLiveHead("eth", 0))
				tailRaw, _, _ := sv.Get(keys.KeyFrostWithdrawLiveTail("eth", 0))
				pendRaw, _, _ := sv.Get(keys.KeyFrostWithdrawLivePending("eth", 0))
				head, _ := parseOptionalUint64(headRaw)
				tail, _ := parseOptionalUint64(tailRaw)
				pend, _ := parseOptionalUint64(pendRaw)
				expectedBatch := assetCount - totalSwept
				if expectedBatch > chainpkg.MaxWithdrawalsPerBatch {
					expectedBatch = chainpkg.MaxWithdrawalsPerBatch
				}
				if int(pend) != expectedBatch {
					t.Fatalf("assets=%d round=%d: pending=%d want=%d", assetCount, rounds, pend, expectedBatch)
				}

				prevAsset := ""
				batchWids := make([]*FrostWithdrawRequest, 0, pend)
				for seq := head; seq <= tail; seq++ {
					widRaw, ok, _ := sv.Get(keys.KeyFrostWithdrawLiveIndex("eth", 0, seq))
					if !ok {
						t.Fatalf("missing live index seq=%d", seq)
					}
					wRaw, ok, _ := sv.Get(keys.KeyFrostWithdraw(string(widRaw)))
					if !ok {
						t.Fatalf("missing withdraw %s", string(widRaw))
					}
					w, err := unmarshalWithdrawRequest(wRaw)
					if err != nil {
						t.Fatal(err)
					}
					if !w.IsVaultSweep || w.SweepTargetVaultID != 1 || w.VaultID != 0 {
						t.Fatalf("invalid sweep metadata: %+v", w)
					}
					if w.Asset == ghostAsset {
						t.Fatalf("overlay tombstone ghost asset was leaked into sweep batch")
					}
					if prevAsset != "" && w.Asset <= prevAsset {
						t.Fatalf("sweep assets not strictly sorted: %s <= %s", w.Asset, prevAsset)
					}
					prevAsset = w.Asset
					if sweptSet[w.Asset] {
						t.Fatalf("duplicate sweep for asset %s", w.Asset)
					}
					sweptSet[w.Asset] = true
					batchWids = append(batchWids, w)
				}
				totalSwept += len(batchWids)
				commitPerfView(t, mgr, height, sv)

				                                                                                                              
				height++
				settleSV, _ := newEVMV4PerfView(mgr)
				for _, w := range batchWids {
					amt := expectedAssets[w.Asset]
					settleSV.Set(keys.KeyFrostVaultReservedBalance("eth", w.Asset, 0), []byte("0"))
					if err := creditSweepTargetVault(settleSV, "eth", w.Asset, 1, fmt.Sprintf("job_r%d", rounds), amt, height); err != nil {
						t.Fatalf("creditSweepTargetVault: %v", err)
					}
					settleSV.Del(keys.KeyFrostWithdrawLiveIndex("eth", 0, w.LiveSeq))
				}
				settleSV.Set(keys.KeyFrostWithdrawLivePending("eth", 0), []byte("0"))
				settleSV.Del(keys.KeyFrostWithdrawActiveVaultJob("eth", 0))
				commitPerfView(t, mgr, height, settleSV)
			}
			elapsed := time.Since(tStart)

			wantRounds := (assetCount + chainpkg.MaxWithdrawalsPerBatch - 1) / chainpkg.MaxWithdrawalsPerBatch
			if rounds != wantRounds {
				t.Fatalf("assets=%d: rounds=%d want=%d", assetCount, rounds, wantRounds)
			}
			if totalSwept != assetCount || len(sweptSet) != assetCount {
				t.Fatalf("assets=%d: swept=%d unique=%d (silent omission!)", assetCount, totalSwept, len(sweptSet))
			}
			                                                                       
			for aid, amt := range expectedAssets {
				v0Raw, _ := mgr.Get(keys.KeyFrostVaultAvailableBalance("eth", aid, 0))
				if string(v0Raw) != "0" {
					t.Fatalf("asset %s v0 avail=%s want 0", aid, string(v0Raw))
				}
				sweepInRaw, _ := mgr.Get(keys.KeyFrostVaultSweepIn("eth", aid, 1))
				if string(sweepInRaw) != amt.String() {
					t.Fatalf("asset %s v1 sweepIn=%s want %s", aid, string(sweepInRaw), amt)
				}
			}

			                                                                                    
			retiredSV, retiredIO := newEVMV4PerfView(mgr)
			if err := processLegacyV3VaultDrainAndRetire(retiredSV, height+1); err != nil {
				t.Fatal(err)
			}
			if retiredIO.scans != 0 || retiredIO.gets != 0 || retiredIO.batches != 1 || retiredIO.batchKeys != 10 || retiredIO.sets != 0 || retiredIO.dels != 0 {
				t.Fatalf("RETIRED steady-state IO regression: %+v", retiredIO)
			}
			t.Logf("[Perf][SweepPagination] assets=%d rounds=%d scans=%d batchKeys=%d sets=%d elapsed=%v retiredIO={batches:%d batchKeys:%d scans:%d gets:%d sets:%d}",
				assetCount, rounds, totalScans, totalBatchKeys, totalSets, elapsed,
				retiredIO.batches, retiredIO.batchKeys, retiredIO.scans, retiredIO.gets, retiredIO.sets)
		})
	}
}

                                                                                                                                                                       
func TestEVMV4WithdrawRoutingHighTxBlockRealStateView(t *testing.T) {
	const (
		totalTxs      = 500
		v0PriorityN   = 200
		dustAvoidN    = 150
		v1FallbackN   = 150
		withdrawGross = 10000
	)
	mgr := newEVMV4PerfManager(t, "v4-routing-500")
	cfg := perfDualETHConfig(t, pb.VaultDepositPolicy_VAULT_DEPOSIT_OPEN, 0, 0)
	v3OpPub := v3BN128Pub(big.NewInt(13))
	_, v4OpPx, _ := v4TestSecpKey(727)
	members := []string{"0x0000000000000000000000000000000000000001", "0x0000000000000000000000000000000000000002", "0x0000000000000000000000000000000000000003", "0x0000000000000000000000000000000000000004"}
	userAddr := "0x000000000000000000000000000000000000beef"
	destAddr := "0x7777777777777777777777777777777777777777"

	var ops []interface{}
	put := func(k string, v []byte) { ops = append(ops, &WriteOp{Key: k, Value: v}) }
	put(keys.KeyFrostVaultConfig("eth", 0), mustMarshalTestProto(t, cfg))
	put(keys.KeyFrostVaultState("eth", 0), mustMarshalTestProto(t, &pb.FrostVaultState{
		Chain: "eth", VaultId: 0, KeyEpoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
		GroupPubkey: v3OpPub, Status: VaultStatusActive, ActiveSinceHeight: 1, CommitteeMembers: members, CommitteeThreshold: 3,
	}))
	put(keys.KeyFrostVaultState("eth", 1), mustMarshalTestProto(t, &pb.FrostVaultState{
		Chain: "eth", VaultId: 1, KeyEpoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
		GroupPubkey: v4OpPx, Status: VaultStatusActive, ActiveSinceHeight: 1, CommitteeMembers: members, CommitteeThreshold: 3,
	}))

	assets := make([]string, totalTxs)
	for i := 0; i < totalTxs; i++ {
		aid, contract := perfAssetID(t, i)
		assets[i] = aid
		var v0Bal, v1Bal int64
		switch {
		case i < v0PriorityN:
			v0Bal, v1Bal = withdrawGross+5000, withdrawGross*2                                      
		case i < v0PriorityN+dustAvoidN:
			v0Bal, v1Bal = withdrawGross+1, withdrawGross*2                                                   
		default:
			v0Bal, v1Bal = withdrawGross-100, withdrawGross*2                          
		}
		put(keys.KeyToken(aid), mustMarshalTestProto(t, &pb.Token{
			Address: aid, TotalSupply: strconv.FormatInt(v0Bal+v1Bal, 10),
			Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: "eth", NativeContract: contract,
		}))
		put(keys.KeyNativeTokenIndex("eth", contract), []byte(aid))
		put(keys.KeyBalance(userAddr, aid), mustMarshalTestProto(t, &pb.TokenBalanceRecord{
			Address: userAddr, Token: aid, Balance: &pb.TokenBalance{Balance: strconv.FormatInt(withdrawGross*2, 10)},
		}))
		put(keys.KeyFrostVaultAvailableBalance("eth", aid, 0), []byte(strconv.FormatInt(v0Bal, 10)))
		put(keys.KeyFrostVaultAvailableBalance("eth", aid, 1), []byte(strconv.FormatInt(v1Bal, 10)))
	}
	                                                                                                                   
	for i := 0; i < 100; i++ {
		put(keys.KeyBalance(fmt.Sprintf("0x%040x", 50000+i), assetid.FB), []byte("12345"))
	}
	syncPerfOps(t, mgr, 1, ops)

	                                                                                                         
	isoSV, isoIO := newEVMV4PerfView(mgr)
	if _, err := selectAndReserveAccountWithdraw(isoSV, "eth", assets[0], big.NewInt(withdrawGross)); err != nil {
		t.Fatalf("selectAndReserveAccountWithdraw: %v", err)
	}
	if isoIO.scans != 0 || isoIO.logicalBatches > 2 || isoIO.batches > 2 {
		t.Fatalf("routing single-tx IO bound violated: scans=%d logicalBatches=%d backendBatches=%d", isoIO.scans, isoIO.logicalBatches, isoIO.batches)
	}

	                                                                                          
	sv, io := newEVMV4PerfView(mgr)
	for i := 0; i < 100; i++ {
		sv.Del(keys.KeyBalance(fmt.Sprintf("0x%040x", 50000+i), assetid.FB))
		sv.Set(keys.KeyOrderState(fmt.Sprintf("overlay_noise_%04d", i)), []byte("busy_block"))
	}
	io.reset()

	handler := &FrostWithdrawRequestTxHandler{}
	var mBefore, mAfter runtime.MemStats
	runtime.ReadMemStats(&mBefore)
	tStart := time.Now()

	routedV0, routedV1Dust, routedV1Fallback := 0, 0, 0
	for i := 0; i < totalTxs; i++ {
		txID := fmt.Sprintf("perf_wd_tx_%04d", i)
		tx := &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawRequestTx{
			FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{
				Base:   &pb.BaseMessage{TxId: txID, FromAddress: userAddr, ExecutedHeight: 100},
				Chain:  "eth",
				Asset:  assets[i],
				To:     destAddr,
				Amount: strconv.Itoa(withdrawGross),
			},
		}}
		_, rcpt, err := handler.DryRun(tx, sv)
		if err != nil || rcpt == nil || rcpt.Status != "SUCCEED" {
			t.Fatalf("tx %d failed: rcpt=%+v err=%v", i, rcpt, err)
		}
		widRaw, exists, err := sv.Get(keys.KeyFrostWithdrawTxRef(txID))
		if err != nil || !exists {
			t.Fatalf("missing tx ref for tx %d", i)
		}
		wRaw, exists, err := sv.Get(keys.KeyFrostWithdraw(string(widRaw)))
		if err != nil || !exists {
			t.Fatalf("missing withdraw record for tx %d", i)
		}
		w, err := unmarshalWithdrawRequest(wRaw)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case i < v0PriorityN:
			if w.VaultID != 0 {
				t.Fatalf("tx %d expected v0 priority, got vault %d", i, w.VaultID)
			}
			routedV0++
		case i < v0PriorityN+dustAvoidN:
			if w.VaultID != 1 {
				t.Fatalf("tx %d expected v1 dust-avoidance, got vault %d", i, w.VaultID)
			}
			v0Rem, _, _ := sv.Get(keys.KeyFrostVaultAvailableBalance("eth", assets[i], 0))
			if string(v0Rem) != strconv.Itoa(withdrawGross+1) {
				t.Fatalf("tx %d v0 balance unexpectedly changed to %s", i, string(v0Rem))
			}
			routedV1Dust++
		default:
			if w.VaultID != 1 {
				t.Fatalf("tx %d expected v1 fallback, got vault %d", i, w.VaultID)
			}
			routedV1Fallback++
		}
	}
	elapsed := time.Since(tStart)
	runtime.ReadMemStats(&mAfter)

	if io.scans != 0 || io.scanRows != 0 {
		t.Fatalf("500-tx routing block MUST perform 0 prefix scans, got scans=%d rows=%d", io.scans, io.scanRows)
	}
	if io.logicalBatches != totalTxs*2 {
		t.Fatalf("expected exactly 2 logical GetMany per tx (%d), got %d", totalTxs*2, io.logicalBatches)
	}
	if routedV0 != v0PriorityN || routedV1Dust != dustAvoidN || routedV1Fallback != v1FallbackN {
		t.Fatalf("unexpected routing distribution: v0=%d v1Dust=%d v1Fallback=%d", routedV0, routedV1Dust, routedV1Fallback)
	}
	allocBytes := uint64(0)
	if mAfter.TotalAlloc >= mBefore.TotalAlloc {
		allocBytes = mAfter.TotalAlloc - mBefore.TotalAlloc
	}
	t.Logf("[Perf][Routing500Tx] txs=%d (v0=%d v1DustAvoid=%d v1Fallback=%d) scans=%d logicalBatches=%d backendBatches=%d backendBatchKeys=%d backendGets=%d sets=%d elapsed=%v totalAllocKiB=%d",
		totalTxs, routedV0, routedV1Dust, routedV1Fallback,
		io.scans, io.logicalBatches, io.batches, io.batchKeys, io.gets, io.sets, elapsed, allocBytes/1024)
}

                                                                                                                    
                                                                                                                                                    
func TestEVMV4NoiseResistance20KKeysRealStateView(t *testing.T) {
	const noiseKeys = 20000
	v3OpPub := v3BN128Pub(big.NewInt(13))
	_, v4OpPx, _ := v4TestSecpKey(733)
	_, btcOpPx, _ := v4TestSecpKey(739)
	members := []string{"0x0000000000000000000000000000000000000001", "0x0000000000000000000000000000000000000002", "0x0000000000000000000000000000000000000003", "0x0000000000000000000000000000000000000004"}
	dustAsset, _ := perfAssetID(t, 0)

	type probeResult struct {
		gets, batches, batchKeys, scans, scanRows, sets, dels int
		elapsed                                               time.Duration
	}

	buildAndProbe := func(t *testing.T, withNoise bool, mode string) probeResult {
		t.Helper()
		mgr := newEVMV4PerfManager(t, fmt.Sprintf("v4-noise-%s-%v", mode, withNoise))
		var ops []interface{}
		put := func(k string, v []byte) { ops = append(ops, &WriteOp{Key: k, Value: v}) }

		cfg := perfDualETHConfig(t, pb.VaultDepositPolicy_VAULT_DEPOSIT_CLOSED, 10, 12)
		put(keys.KeyFrostVaultConfig("eth", 0), mustMarshalTestProto(t, cfg))
		v0Status := VaultStatusRetired
		switch mode {
		case "draining_inflight":
			v0Status = VaultStatusDrainingOut
			put(keys.KeyFrostWithdrawActiveVaultJob("eth", 0), []byte("job_inflight_1"))
			put(keys.KeyFrostWithdrawLivePending("eth", 0), []byte("12"))
		case "draining_1wei_dust":
			v0Status = VaultStatusDrainingOut
			put(keys.KeyFrostVaultAvailableBalance("eth", dustAsset, 0), []byte("1"))
		}
		put(keys.KeyFrostVaultState("eth", 0), mustMarshalTestProto(t, &pb.FrostVaultState{
			Chain: "eth", VaultId: 0, KeyEpoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128,
			GroupPubkey: v3OpPub, Status: v0Status, ActiveSinceHeight: 1,
			NextCommitteeReviewHeight: 1 + protocol.VaultCommitteeTermBlocks, CommitteeMembers: members, CommitteeThreshold: 3,
		}))
		put(keys.KeyFrostVaultState("eth", 1), mustMarshalTestProto(t, &pb.FrostVaultState{
			Chain: "eth", VaultId: 1, KeyEpoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
			GroupPubkey: v4OpPx, Status: VaultStatusActive, ActiveSinceHeight: 1,
			NextCommitteeReviewHeight: 1 + protocol.VaultCommitteeTermBlocks, CommitteeMembers: members, CommitteeThreshold: 3,
		}))
		if mode == "auto_transitions" {
			btcCfg := testVaultCommitteePolicyConfig("btc", 4)
			btcCfg.SignAlgo = pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340
			put(keys.KeyFrostVaultConfig("btc", 0), mustMarshalTestProto(t, btcCfg))
			put(keys.KeyFrostVaultState("btc", 0), mustMarshalTestProto(t, &pb.FrostVaultState{
				Chain: "btc", VaultId: 0, KeyEpoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340,
				GroupPubkey: btcOpPx, Status: VaultStatusActive, ActiveSinceHeight: 1,
				NextCommitteeReviewHeight: 1 + protocol.VaultCommitteeTermBlocks, CommitteeMembers: members, CommitteeThreshold: 3,
			}))
			put(keys.KeyFrostActiveMiners(), mustMarshalTestProto(t, testRankedFrostSnapshot(members, 100)))
		}

		                                                                                                                                 
		tombstoneKeys := make([]string, 0, 200)
		if withNoise {
			for i := 0; i < noiseKeys; i++ {
				var k string
				switch i % 4 {
				case 0:
					k = keys.KeyAccount(fmt.Sprintf("0x%040x", 100000+i))
				case 1:
					k = keys.KeyBalance(fmt.Sprintf("0x%040x", 100000+i), assetid.FB)
				case 2:
					k = keys.KeyFrostVaultAvailableBalance("bnb", fmt.Sprintf("bnb_tok_%05d", i), 0)
				default:
					k = keys.KeyOrderState(fmt.Sprintf("noise_order_%06d", i))
				}
				put(k, []byte("noise_payload_for_16_shard_pebble"))
				if i < 200 {
					tombstoneKeys = append(tombstoneKeys, k)
				}
			}
		}
		syncPerfOps(t, mgr, 1, ops)

		sv, io := newEVMV4PerfView(mgr)
		                                                                            
		for i, k := range tombstoneKeys {
			sv.Del(k)
			sv.Set(keys.KeyOrderState(fmt.Sprintf("block_overlay_write_%04d", i)), []byte("dirty"))
		}
		io.reset()

		tStart := time.Now()
		var err error
		if mode == "auto_transitions" {
			top := testRankedFrostSnapshot(members, 100)
			(&Executor{DB: mgr}).processFrostAutoTransitions(&pb.Block{Header: &pb.BlockHeader{Height: 50}}, top, sv)
		} else {
			err = processLegacyV3VaultDrainAndRetire(sv, 50)
		}
		elapsed := time.Since(tStart)
		if err != nil {
			t.Fatalf("mode=%s withNoise=%v failed: %v", mode, withNoise, err)
		}
		return probeResult{
			gets: io.gets, batches: io.batches, batchKeys: io.batchKeys,
			scans: io.scans, scanRows: io.scanRows, sets: io.sets, dels: io.dels,
			elapsed: elapsed,
		}
	}

	for _, mode := range []string{"retired", "draining_inflight", "draining_1wei_dust", "auto_transitions"} {
		t.Run(mode, func(t *testing.T) {
			base := buildAndProbe(t, false, mode)
			loaded := buildAndProbe(t, true, mode)
			if base.gets != loaded.gets || base.batches != loaded.batches ||
				base.batchKeys != loaded.batchKeys || base.scans != loaded.scans ||
				base.scanRows != loaded.scanRows || base.sets != loaded.sets || base.dels != loaded.dels {
				t.Fatalf("mode=%s 20K noise caused IO amplification!\n  baseline=%+v\n  loaded  =%+v", mode, base, loaded)
			}
			switch mode {
			case "retired":
				if loaded.scans != 0 || loaded.gets != 0 || loaded.batches != 1 || loaded.batchKeys != 10 || loaded.sets != 0 {
					t.Fatalf("retired steady-state bound exceeded: %+v", loaded)
				}
			case "draining_inflight":
				if loaded.scans != 0 || loaded.gets != 0 || loaded.batches != 2 || loaded.sets != 0 {
					t.Fatalf("draining_inflight steady-state bound exceeded: %+v", loaded)
				}
			case "draining_1wei_dust":
				if loaded.scans != 1 || loaded.scanRows != 1 || loaded.sets != 0 {
					t.Fatalf("draining_1wei_dust steady-state bound exceeded: %+v", loaded)
				}
			case "auto_transitions":
				if loaded.sets != 0 || loaded.dels != 0 {
					t.Fatalf("auto_transitions steady-state unexpected writes: %+v", loaded)
				}
			}
			t.Logf("[Perf][Noise20K][%s] baseline={gets:%d batches:%d batchKeys:%d scans:%d scanRows:%d sets:%d elapsed:%v} loaded20K={gets:%d batches:%d batchKeys:%d scans:%d scanRows:%d sets:%d elapsed:%v}",
				mode,
				base.gets, base.batches, base.batchKeys, base.scans, base.scanRows, base.sets, base.elapsed,
				loaded.gets, loaded.batches, loaded.batchKeys, loaded.scans, loaded.scanRows, loaded.sets, loaded.elapsed)
		})
	}
}
