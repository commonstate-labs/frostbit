package vm

import (
	"dex/assetid"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
	"dex/protocol"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

func seedGovPerfMiners(t *testing.T, sv StateView, n int) []string {
	t.Helper()
	addrs := make([]string, n)
	for i := 0; i < n; i++ {
		idx := uint32(i + 1)
		addr := fmt.Sprintf("0x%040x", i+1)
		addrs[i] = addr
		accRaw, err := proto.Marshal(&pb.Account{Address: addr, Index: uint64(idx), IsMiner: true})
		if err != nil {
			t.Fatal(err)
		}
		sv.Set(keys.KeyAccount(addr), accRaw)
		rec := &liveness.MinerInfo{
			Index:        idx,
			Address:      addr,
			State:        liveness.StateActive,
			Stake:        10_000_000_000,
			MaturedStake: 10_000_000_000,
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		sv.Set(keys.KeyLivenessMiner(idx), raw)
	}
	return addrs
}

                                                                                                                                                                 
func TestGovOrdinaryBlockZeroScanBounds(t *testing.T) {
	propH := &GovProposalTxHandler{}
	for _, n := range []int{20, 255, 256, 257, 10000} {
		t.Run(fmt.Sprintf("N=%d", n), func(t *testing.T) {
			mgr := newOrderExpiryPerfManager(t, fmt.Sprintf("gov-ord-%d", n))
			seedSV, _ := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
			seedSV.BindExecutionHeight(10)
			addrs := seedGovPerfMiners(t, seedSV, n)
			commitOrderExpiryRealView(t, mgr, nil, 10, seedSV)

			                                                             
			openSV, _ := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
			openSV.BindExecutionHeight(11)
			for i := 0; i < int(protocol.GovMaxOpenProposals); i++ {
				_, rc, err := propH.DryRun(makeGovProposalTx(
					fmt.Sprintf("open-%d", i), addrs[i/2], protocol.Local20ChainID, 11, "open",
					[]*pb.GovParamChange{{Key: protocol.GovParamMinRuntimeFeeRaw, Value: strconv.Itoa(2000 + i)}},
				), openSV)
				if err != nil || rc.Status != "SUCCEED" {
					t.Fatalf("seed open proposal %d failed: %v %+v", i, err, rc)
				}
			}
			commitOrderExpiryRealView(t, mgr, nil, 11, openSV)

			                                                                                                      
			sv, io := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
			sv.BindExecutionHeight(12)
			io.reset()
			start := time.Now()
			if err := processGovBlockStartHook(sv, 12); err != nil {
				t.Fatalf("ordinary block hook failed: %v", err)
			}
			elapsed := time.Since(start)
			diff := sv.Diff()
			if io.scans != 0 {
				t.Fatalf("N=%d ordinary block scans=%d want 0 (prefixes=%v)", n, io.scans, io.prefixes)
			}
			if io.gets != 1 {
				t.Fatalf("N=%d ordinary block gets=%d want 1 (KeyGovMeta only)", n, io.gets)
			}
			if len(diff) != 0 {
				t.Fatalf("N=%d ordinary block writes=%d want 0", n, len(diff))
			}
			t.Logf("N=%d ordinary block: scans=%d gets=%d writes=%d elapsed=%s", n, io.scans, io.gets, len(diff), elapsed)
		})
	}
}

                                                                                                                                                    
func TestGovProposalSnapshotPaginationBounds(t *testing.T) {
	propH := &GovProposalTxHandler{}
	for _, n := range []int{20, 255, 256, 257, 10000} {
		t.Run(fmt.Sprintf("N=%d", n), func(t *testing.T) {
			mgr := newOrderExpiryPerfManager(t, fmt.Sprintf("gov-snap-%d", n))
			seedSV, _ := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
			seedSV.BindExecutionHeight(10)
			addrs := seedGovPerfMiners(t, seedSV, n)
			commitOrderExpiryRealView(t, mgr, nil, 10, seedSV)

			                                                                
			rejSV, rejIO := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
			rejSV.BindExecutionHeight(11)
			rejIO.reset()
			_, rc, err := propH.DryRun(makeGovProposalTx(
				"rej", fmt.Sprintf("0x%040x", n+999), protocol.Local20ChainID, 11, "rej",
				[]*pb.GovParamChange{{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "2000"}},
			), rejSV)
			if err == nil || rc.Status != "FAILED" {
				t.Fatalf("expected non-miner proposer rejection")
			}
			if rejIO.scans != 0 || rejIO.gets > 3 {
				t.Fatalf("N=%d rejected proposer: scans=%d gets=%d (want scans=0, gets<=3)", n, rejIO.scans, rejIO.gets)
			}

			                                                                                               
			sv, io := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
			sv.BindExecutionHeight(11)
			sv.Del(keys.KeyLivenessMiner(uint32(n)))
			sv.Del(keys.KeyLivenessMiner(uint32(n - 1)))
			io.reset()
			start := time.Now()
			_, rc, err = propH.DryRun(makeGovProposalTx(
				"ok", addrs[0], protocol.Local20ChainID, 11, "ok",
				[]*pb.GovParamChange{{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "2000"}},
			), sv)
			elapsed := time.Since(start)
			if err != nil || rc.Status != "SUCCEED" {
				t.Fatalf("N=%d valid proposal failed: %v %+v", n, err, rc)
			}
			maxScans := int(math.Ceil(float64(n)/float64(protocol.GovMinerScanPageSize))) + 2
			if io.scans > maxScans {
				t.Fatalf("N=%d snapshot scans=%d exceeds bound %d (prefixes=%v)", n, io.scans, maxScans, io.prefixes)
			}
			snapRaw, ok, err := sv.Get(keys.KeyGovSnapshot(1))
			if err != nil || !ok {
				t.Fatalf("missing snapshot blob")
			}
			wantBytes := protocol.GovSnapshotHeaderBytes + (n-2)*protocol.GovSnapshotEntryBytes
			if protocol.V11Active(protocol.Local20ChainID, 11) {
				                                                                                                  
				wantBytes = protocol.GovSnapshotHeaderBytes + (n-2)*(4+1+20+8)
			}
			if len(snapRaw) != wantBytes {
				t.Fatalf("N=%d snapshot bytes=%d want %d", n, len(snapRaw), wantBytes)
			}
			t.Logf("N=%d snapshot: scans=%d (bound=%d) scanRows=%d snapBytes=%d elapsed=%s", n, io.scans, maxScans, io.scanRows, len(snapRaw), elapsed)
		})
	}
}

                                                                                                                                                      
func TestGovVoteAndFinalizeO1CleanupBounds(t *testing.T) {
	const n = 10000
	mgr := newOrderExpiryPerfManager(t, "gov-vote-10k")
	seedSV, _ := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(10)
	addrs := seedGovPerfMiners(t, seedSV, n)
	                                                                                                                          
	seedGovActiveMiner(t, seedSV, 1, addrs[0], liveness.StateActive, 300_000_000_000_000)
	commitOrderExpiryRealView(t, mgr, nil, 10, seedSV)

	propH, voteH := &GovProposalTxHandler{}, &GovVoteTxHandler{}
	pSV, _ := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
	pSV.BindExecutionHeight(11)
	if _, rc, err := propH.DryRun(makeGovProposalTx(
		"p-10k", addrs[0], protocol.Local20ChainID, 11, "10k",
		[]*pb.GovParamChange{{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "3000"}},
	), pSV); err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("create 10k proposal failed: %v %+v", err, rc)
	}
	commitOrderExpiryRealView(t, mgr, nil, 11, pSV)

	                                                                                      
	v1SV, v1IO := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
	v1SV.BindExecutionHeight(12)
	v1IO.reset()
	start := time.Now()
	if _, rc, err := voteH.DryRun(makeGovVoteTx("v1", addrs[1], protocol.Local20ChainID, 12, 1, pb.GovVoteOption_GOV_VOTE_YES), v1SV); err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("non-locking vote failed: %v %+v", err, rc)
	}
	v1Elapsed := time.Since(start)
	v1Diff := v1SV.Diff()
	if v1IO.scans != 0 {
		t.Fatalf("vote scans=%d want 0", v1IO.scans)
	}
	if len(v1Diff) > 4 {
		t.Fatalf("vote writes=%d want <= 4", len(v1Diff))
	}
	snapKey := keys.KeyGovSnapshot(1)
	for _, op := range v1Diff {
		if op.Key == snapKey {
			t.Fatalf("single vote must not rewrite snapshot key")
		}
	}
	commitOrderExpiryRealView(t, mgr, nil, 12, v1SV)

	                                                                      
	v2SV, v2IO := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
	v2SV.BindExecutionHeight(13)
	v2IO.reset()
	if _, rc, err := voteH.DryRun(makeGovVoteTx("v2", addrs[0], protocol.Local20ChainID, 13, 1, pb.GovVoteOption_GOV_VOTE_YES), v2SV); err != nil || rc.Status != "SUCCEED" {
		t.Fatalf("locking vote failed: %v %+v", err, rc)
	}
	v2Diff := v2SV.Diff()
	delCount := 0
	for _, op := range v2Diff {
		if op.Del {
			delCount++
		}
	}
	                                                                                             
	if v2IO.scans > 1 || v2IO.scanRows > int(protocol.GovMaxOpenProposals) || delCount > 4 {
		t.Fatalf("lock cleanup: scans=%d scanRows=%d delCount=%d (want scans<=1, rows<=%d, dels<=4)", v2IO.scans, v2IO.scanRows, delCount, protocol.GovMaxOpenProposals)
	}
	if v2IO.prefixes[keys.KeyLivenessMinerPrefix()] != 0 {
		t.Fatalf("lock cleanup must never scan miners")
	}
	commitOrderExpiryRealView(t, mgr, nil, 13, v2SV)

	                                                           
	execH := uint64(13) + protocol.Local20GovExecutionDelayBlocks
	eSV, eIO := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
	eSV.BindExecutionHeight(execH)
	eIO.reset()
	if err := processGovBlockStartHook(eSV, execH); err != nil {
		t.Fatalf("exec hook failed: %v", err)
	}
	eDiff := eSV.Diff()
	execDels := 0
	for _, op := range eDiff {
		if op.Del {
			execDels++
		}
	}
	if execDels > 4 {
		t.Fatalf("finalize delCount=%d want <= 4", execDels)
	}
	t.Logf("N=10000 vote: writes=%d scans=%d elapsed=%s; lock dels=%d; exec dels=%d", len(v1Diff), v1IO.scans, v1Elapsed, delCount, execDels)
}

                                                                                                                                                             
func TestGovHighTxBlockCacheHitAndRentScheduleBounds(t *testing.T) {
	mgr := newOrderExpiryPerfManager(t, "gov-high-tx")
	seedSV, _ := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
	seedSV.BindExecutionHeight(1)
	m1 := govTestAddr(1)
	user := govTestAddr(500)
	seedGovActiveMiner(t, seedSV, 1, m1, liveness.StateActive, 1000)
	SetBalance(seedSV, user, assetid.FB, &pb.TokenBalance{Balance: "100000000"})

	                                                                                                 
	gp := &pb.GovParams{
		Version:           10,
		LastUpdatedHeight: 100,
		LastProposalId:    10,
		Entries: []*pb.GovParamChange{
			{Key: protocol.GovParamMinRuntimeFeeRaw, Value: "2500"},
			{Key: protocol.GovParamRentPerBlockRaw, Value: "1100"},
		},
	}
	prevRate := uint64(100)
	for i := 1; i <= 10; i++ {
		nextRate := uint64(100 + i*100)
		if err := appendGovRentRatePoint(gp, uint64(i*10), prevRate, nextRate); err != nil {
			t.Fatal(err)
		}
		prevRate = nextRate
	}
	rawGP, _ := proto.Marshal(gp)
	seedSV.Set(keys.KeyGovParams(), rawGP)
	if _, err := settleRentOwner(seedSV, user, 5); err != nil {
		t.Fatal(err)
	}
	commitOrderExpiryRealView(t, mgr, nil, 100, seedSV)

	                                                                           
	sv, io := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
	sv.BindExecutionHeight(105)
	govParamGets := 0
	origRead := sv.read
	sv.read = func(k string) ([]byte, error) {
		if k == keys.KeyGovParams() {
			govParamGets++
		}
		return origRead(k)
	}
	io.reset()
	start := time.Now()
	for i := 0; i < 2000; i++ {
		eff := EffectiveGovParamsAt(sv, 105)
		if eff.MinRuntimeFeeRaw != 2500 || eff.RentPerBlockRaw != 1100 {
			t.Fatalf("unexpected cached gov params: %+v", eff)
		}
	}
	                                                                                                       
	beforeRentGets := govParamGets
	settled, err := settleRentOwner(sv, user, 105)
	if err != nil {
		t.Fatalf("rent settle across 10 breakpoints: %v", err)
	}
	elapsed := time.Since(start)
	                  
	                                                                                           
	                                                                           
	if settled.PaidFB != "60000" {
		t.Fatalf("10-segment rent paid=%s want 60000", settled.PaidFB)
	}
	if govParamGets != 1 || beforeRentGets != 1 {
		t.Fatalf("KeyGovParams DB gets=%d (beforeRent=%d), want exactly 1 for 2000 txs + rent", govParamGets, beforeRentGets)
	}
	if strings.Contains(settled.PaidFB, "-") {
		t.Fatalf("negative rent paid")
	}
	t.Logf("2000-tx block + 10-segment rent: KeyGovParams DB gets=%d totalScans=%d rentPaid=%s elapsed=%s", govParamGets, io.scans, settled.PaidFB, elapsed)
}
