package vm

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"dex/keys"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

type withdrawFailoverPerformanceView struct {
	*custodyTimingView
	network uint64
}

func (v *withdrawFailoverPerformanceView) NetworkChainID() uint64 { return v.network }

                                                                               
                                                                              
                                                                        
func TestWithdrawFailoverRealStateViewAdmissionCost(t *testing.T) {
	for _, n := range []int{20, 63, 64, 65, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			f := newCustodyTimingFixture(t, n)
			base := map[string][]byte{}
			claim := seedClaimFlowState(t, base, "failover-performance-withdraw")
			seed, _ := f.view(t, false)
			for key, value := range base {
				seed.Set(key, value)
			}
			f.commit(t, 2, seed)
			var baseline [8]int
			var expectedDiff []WriteOp
			for _, network := range []uint64{51025, 50120} {
				view, io := f.view(t, true)
				                                                                 
				                                                                
				view.Set(keys.KeyFrostVaultConfig("eth", 0), base[keys.KeyFrostVaultConfig("eth", 0)])
				io.reset()
				tx := mixedClaimTx(claim, "failover-performance-withdraw", "failover-performance-claim")
				tx.GetFrostWithdrawClaimTx().Base.ChainId = network
				started := time.Now()
				ops, receipt, err := (&FrostWithdrawClaimTxHandler{}).DryRun(tx, &withdrawFailoverPerformanceView{custodyTimingView: view, network: network})
				elapsed := time.Since(started)
				if err != nil || receipt.Status != "SUCCEED" {
					t.Fatalf("claim network=%d: %v %+v", network, err, receipt)
				}
				cost := [8]int{io.gets, io.batches, io.batchKeys, io.scans, io.logicalGets, io.logicalBatches, io.sets, io.dels}
				if io.scans != 0 || io.historyReads != 0 {
					t.Fatalf("Claim scanned unrelated overlay/history: %+v", io)
				}
				if network == 51025 {
					baseline, expectedDiff = cost, ops
				} else if cost != baseline || !reflect.DeepEqual(ops, expectedDiff) {
					t.Fatalf("failover changed Claim IO or state writes: before=%v after=%v opsEqual=%v", baseline, cost, reflect.DeepEqual(ops, expectedDiff))
				}
				var state pb.FrostWithdrawJobState
				raw, found, e := view.Get(keys.KeyFrostWithdrawJob(claim.jobID))
				if e != nil || !found || proto.Unmarshal(raw, &state) != nil || state.ClaimHeight != 200 {
					t.Fatal("Claim state missing")
				}
				t.Logf("backgroundWrites=%d network=%d cost[gets,batches,keys,scans,logicalGets,logicalBatches,sets,dels]=%v elapsed=%s", n, network, cost, elapsed)
			}
		})
	}
}
