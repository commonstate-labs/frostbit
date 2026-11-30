package vm

import (
	"bytes"
	"dex/assetid"
	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func sequentialOverlayDiffForTest(ov *overlayStateView, nonQueryOnly bool) []WriteOp {
	ov.mu.RLock()
	defer ov.mu.RUnlock()
	keyList := make([]string, 0, len(ov.overlay))
	for k := range ov.overlay {
		if nonQueryOnly && keys.StorageClassForKey(k) == keys.StorageQuery {
			continue
		}
		keyList = append(keyList, k)
	}
	sort.Strings(keyList)
	out := make([]WriteOp, 0, len(keyList))
	for _, k := range keyList {
		v := ov.overlay[k]
		op := WriteOp{Key: k}
		if v.exist {
			op.Value = cloneBytes(v.val)
		} else {
			op.Del = true
		}
		if base, ok := ov.baseGetCache[k]; ok {
			op.HasOldValue = true
			op.OldExists = base.exist
			op.OldValueAuthoritative = true
			if base.exist {
				op.OldValue = cloneBytes(base.val)
			}
		}
		out = append(out, op)
	}
	return out
}

func TestWave2StateViewParallelDiffBoundaries(t *testing.T) {
	for _, n := range []int{4095, 4096, 4097, 10000} {
		t.Run(fmt.Sprintf("keys_%d", n), func(t *testing.T) {
			base := make(map[string][]byte, n)
			for i := 0; i < n; i++ {
				if i%3 == 0 {
					k := keys.KeyBalance(fmt.Sprintf("0x%040x", i+1), assetid.FB)
					base[k] = []byte(fmt.Sprintf("old-%d", i))
				}
			}
			sv := NewStateView(func(k string) ([]byte, error) {
				if v, ok := base[k]; ok {
					return append([]byte(nil), v...), nil
				}
				return nil, nil
			}, nil)
			ov := sv.(*overlayStateView)
			for i := 0; i < n; i++ {
				addr := fmt.Sprintf("0x%040x", i+1)
				switch i % 4 {
				case 0:
					k := keys.KeyBalance(addr, assetid.FB)
					_, _, _ = sv.Get(k)
					sv.Set(k, []byte(fmt.Sprintf("new-%d", i)))
				case 1:
					k := keys.KeyRentState(addr)
					_, _, _ = sv.Get(k)
					sv.Del(k)
				case 2:
					k := keys.KeyUserActivity(addr, 10, uint32(i))
					sv.Set(k, []byte("act"))
				case 3:
					k := keys.KeyAccount(addr)
					sv.Set(k, []byte(fmt.Sprintf("acc-%d", i)))
				}
			}

			gotDiff := sv.Diff()
			wantDiff := sequentialOverlayDiffForTest(ov, false)
			require.Equal(t, wantDiff, gotDiff)

			gotAudit := ov.NonQueryAuditDiff()
			wantAudit := sequentialOverlayDiffForTest(ov, true)
			require.Equal(t, wantAudit, gotAudit)
		})
	}
}

func TestWave2FinalizedNodeDiffNoopAndStakeSafety(t *testing.T) {
	accKey := keys.KeyAccount("0x0000000000000000000000000000000000000001")
	balKey := keys.KeyBalance("0x0000000000000000000000000000000000000001", assetid.FB)
	rentKey := keys.KeyRentState("0x0000000000000000000000000000000000000001")
	unauthKey := keys.KeyRentState("0x0000000000000000000000000000000000000002")
	realDelKey := keys.KeyFutureOrderState("ord-1")
	realChangeKey := keys.KeyBalance("0x0000000000000000000000000000000000000002", assetid.FB)

	in := []WriteOp{
		                                                                                 
		{Key: accKey, Value: []byte("same-acc"), HasOldValue: true, OldExists: true, OldValue: []byte("same-acc"), OldValueAuthoritative: true},
		                                                            
		{Key: balKey, Value: []byte("same-bal"), HasOldValue: true, OldExists: true, OldValue: []byte("same-bal"), OldValueAuthoritative: true},
		                                                                  
		{Key: rentKey, Del: true, HasOldValue: true, OldExists: false, OldValueAuthoritative: true},
		                                               
		{Key: unauthKey, Del: true, HasOldValue: true, OldExists: false, OldValueAuthoritative: false},
		                                             
		{Key: realDelKey, Del: true, HasOldValue: true, OldExists: true, OldValue: []byte("old-ord"), OldValueAuthoritative: true},
		                                  
		{Key: realChangeKey, Value: []byte("new-bal"), HasOldValue: true, OldExists: true, OldValue: []byte("old-bal"), OldValueAuthoritative: true},
		                                                                
		{Key: keys.KeyUserActivity("0x0000000000000000000000000000000000000001", 1, 1), Value: []byte(`{"kind":"FEE"}`)},
	}

	got := finalizedNodeDiff(in)
	gotKeys := make([]string, 0, len(got))
	for _, op := range got {
		gotKeys = append(gotKeys, op.Key)
	}
	require.Equal(t, []string{accKey, unauthKey, realDelKey, realChangeKey}, gotKeys)
}

func TestWave2RentTxFastPathNoTombstoneAndParity(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	manager, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("wave2-rent", 0), cfg)
	require.NoError(t, err)
	defer manager.Close()

	const exemptCount = 5000
	seed := NewStateView(nil, nil)
	addrs := make([]string, exemptCount)
	for i := 0; i < exemptCount; i++ {
		addr := fmt.Sprintf("0x%040x", i+1)
		addrs[i] = addr
		amt := rent.DefaultRentExemptMinRaw
		if i > 0 {
			amt = "100000000000"
		}
		SetBalance(seed, addr, assetid.FB, &pb.TokenBalance{Balance: amt})
	}
	lowAddr := fmt.Sprintf("0x%040x", exemptCount+1)
	SetBalance(seed, lowAddr, assetid.FB, &pb.TokenBalance{Balance: "999999999"})                               
	malformedAddr := fmt.Sprintf("0x%040x", exemptCount+2)
	seed.Set(keys.KeyBalance(malformedAddr, assetid.FB), []byte("not-a-proto"))
	staleStateAddr := fmt.Sprintf("0x%040x", exemptCount+3)
	SetBalance(seed, staleStateAddr, assetid.FB, &pb.TokenBalance{Balance: "5000000000"})
	seed.Set(keys.KeyRentState(staleStateAddr), []byte(`{"version":1,"owner":"`+staleStateAddr+`","last_accrued_height":1,"unpaid_fb":"0","mode":"charging","expire_height":100,"nominal_fb":"500000000"}`))

	_, err = manager.SyncStateUpdates(1, writeOpsAsInterfaces(seed.Diff()))
	require.NoError(t, err)

	dbReads := 0
	sv := NewStateView(func(k string) ([]byte, error) {
		dbReads++
		return manager.Get(k)
	}, manager.Scan)

	                                                                                        
	for _, addr := range addrs {
		s, settleErr := settleRentOwner(sv, addr, 10)
		require.NoError(t, settleErr)
		require.NotNil(t, s)
		require.NotNil(t, s.Projection)
		require.Equal(t, rent.RentModeExempt, s.Projection.Mode)
		require.Equal(t, "0", s.Projection.UnpaidRentFB)
		require.False(t, s.Projection.NeedsFunding)
	}
	rentStateOverlayKeys := 0
	for _, op := range sv.Diff() {
		if strings.HasPrefix(op.Key, keys.KeyRentState("")) {
			rentStateOverlayKeys++
		}
	}
	require.Zero(t, rentStateOverlayKeys, "5,000 exempt owners must produce 0 KeyRentState tombstones in overlay")
	                                                                                           
	require.LessOrEqual(t, dbReads, exemptCount*2)

	                                                                  
	_, malErr := settleRentOwner(sv, malformedAddr, 10)
	require.Error(t, malErr)

	                                                                                     
	svFast := NewStateView(manager.Get, manager.Scan)
	svRef := NewStateView(manager.Get, manager.Scan)
	gotLow, err := settleRentOwner(svFast, lowAddr, 10)
	require.NoError(t, err)
	wantLow, err := rent.NewRuntime(rentStateViewStore{sv: svRef}).SettleRent(lowAddr, 10)
	require.NoError(t, err)
	require.Equal(t, wantLow.Projection.Mode, gotLow.Projection.Mode)
	require.Equal(t, wantLow.Projection.ExpireHeight, gotLow.Projection.ExpireHeight)
	require.Equal(t, svRef.Diff(), svFast.Diff())

	                                                                                              
	svStaleFast := NewStateView(manager.Get, manager.Scan)
	svStaleRef := NewStateView(manager.Get, manager.Scan)
	_, err = settleRentOwner(svStaleFast, staleStateAddr, 10)
	require.NoError(t, err)
	_, err = rent.NewRuntime(rentStateViewStore{sv: svStaleRef}).SettleRent(staleStateAddr, 10)
	require.NoError(t, err)
	require.Equal(t, svStaleRef.Diff(), svStaleFast.Diff())
	_, exists, err := svStaleFast.Get(keys.KeyRentState(staleStateAddr))
	require.NoError(t, err)
	require.False(t, exists, "existing RentState must still be cleared when account becomes exempt")
}

func TestWave2FutureMarketCacheHitAndInvalidation(t *testing.T) {
	const pair = "BTC_USDT"
	encoded, err := protocol.EncodeMarketIdentity("BTC", "USDT")
	require.NoError(t, err)

	baseReads := 0
	sv := NewStateView(func(k string) ([]byte, error) {
		if k == keys.KeyFutureMarketConfig(pair) {
			baseReads++
			return append([]byte(nil), encoded...), nil
		}
		return nil, nil
	}, nil)

	                                                              
	for i := 0; i < 4000; i++ {
		require.NoError(t, ensureFutureMarket(sv, pair, 10))
		cfg, loadErr := loadFutureMarketConfig(sv, pair)
		require.NoError(t, loadErr)
		require.Equal(t, "BTC", cfg.BaseToken)
		require.Equal(t, "USDT", cfg.QuoteToken)
		                                                           
		cfg.QuoteToken = "MUTATED"
	}
	require.Equal(t, 1, baseReads, "expected exactly 1 underlying read for 4000 market config lookups")

	                                                      
	snapBeforeDel := sv.Snapshot()
	sv.Del(keys.KeyFutureMarketConfig(pair))
	_, err = loadFutureMarketConfig(sv, pair)
	require.Error(t, err)

	                                                            
	require.NoError(t, sv.Revert(snapBeforeDel))
	cfg, err := loadFutureMarketConfig(sv, pair)
	require.NoError(t, err)
	require.Equal(t, "USDT", cfg.QuoteToken)

	                                                                               
	snapBeforeSet := sv.Snapshot()
	sv.Set(keys.KeyFutureMarketConfig(pair), []byte("corrupt-market-config"))
	_, err = loadFutureMarketConfig(sv, pair)
	require.Error(t, err)
	require.NoError(t, sv.Revert(snapBeforeSet))

	                                                    
	ov := sv.(*overlayStateView)
	ov.ApplyWriteOps([]WriteOp{{Key: keys.KeyFutureMarketConfig(pair), Del: true}})
	_, err = loadFutureMarketConfig(sv, pair)
	require.Error(t, err)
}

func TestWave2DeductFeeOnlyAndFBBalanceAfterGate(t *testing.T) {
	                                                                              
	const owner = "0x00000000000000000000000000000000000000aa"
	emptyRead := func(string) ([]byte, error) { return nil, nil }
	svA := NewStateView(emptyRead, nil)
	svB := NewStateView(emptyRead, nil)
	SetBalance(svA, owner, FeeToken, &pb.TokenBalance{Balance: "1000000"})
	SetBalance(svB, owner, FeeToken, &pb.TokenBalance{Balance: "1000000"})
	op, feeA, err := DeductFee(svA, owner, "1000")
	require.NoError(t, err)
	require.NotEmpty(t, op.Value)
	feeB, err := deductFeeOnly(svB, owner, "1000")
	require.NoError(t, err)
	require.Equal(t, feeA, feeB)
	require.True(t, bytes.Equal(svA.Diff()[0].Value, svB.Diff()[0].Value))
	require.Equal(t, svA.Diff(), svB.Diff())

	                                                                                          
	                                                                  
	key, err := crypto.ToECDSA(append(make([]byte, 31), 0x42))
	require.NoError(t, err)
	sender := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
	receiver := strings.ToLower(formalEVMReceiver.Hex())
	height := protocol.Local20EVMFeeActivationHeight

	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	manager, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("wave2-fbbal", 0), cfg)
	require.NoError(t, err)
	defer manager.Close()
	manager.InitWriteQueue(1024, time.Hour)

	seed := NewStateView(nil, nil)
	formalMetadataSeedGenesis(t, seed, "200000000000000")
	for _, addr := range []string{sender, receiver} {
		seed.Set(keys.KeyAccount(addr), mustMarshalProto(t, &pb.Account{Address: addr}))
		SetBalance(seed, addr, assetid.FB, &pb.TokenBalance{Balance: "100000000000000"})
	}
	_, err = manager.SyncStateUpdates(height-1, writeOpsAsInterfaces(seed.Diff()))
	require.NoError(t, err)

	signed, err := types.SignNewTx(key, types.NewLondonSigner(big.NewInt(formalEVMChain)), &types.LegacyTx{
		Nonce: 0, To: &formalEVMReceiver, Value: big.NewInt(120000000000), Gas: 25000, GasPrice: big.NewInt(400000000),
	})
	require.NoError(t, err)
	raw, err := signed.MarshalBinary()
	require.NoError(t, err)
	tx := formalEVMNativeEnvelope(t, formalEVMGoodEnvelope(), raw, signed, sender, 1000)

	reg := NewHandlerRegistry()
	require.NoError(t, RegisterDefaultHandlers(reg))
	exec := NewExecutor(manager, reg, NewSpecExecLRU(8))
	exec.SetNetworkChainID(formalEVMChain)
	exec.SetExplorerObserver(false)

	blk := &pb.Block{
		BlockHash: "wave2-fbbal-block",
		Header:    &pb.BlockHeader{Height: height, PrevBlockHash: "parent", StateRoot: manager.GetStateFingerprint()},
		Body:      []*pb.AnyTx{tx},
	}
	sealHistoryPendingTestBlock(blk, formalEVMChain)

	                                                            
	specRes, err := exec.BuildSpecResult(proto.Clone(blk).(*pb.Block))
	require.NoError(t, err)
	require.True(t, specRes.Valid)
	require.Len(t, specRes.Receipts, 1)
	require.NotEmpty(t, specRes.Receipts[0].FBBalanceAfter)

	                                                                             
	propRes, err := exec.BuildProposalSpecResult(proto.Clone(blk).(*pb.Block))
	require.NoError(t, err)
	require.True(t, propRes.Valid)
	require.Len(t, propRes.Receipts, 1)
	require.NotEmpty(t, propRes.Receipts[0].FBBalanceAfter)

	                                                                                              
	require.NoError(t, exec.CommitFinalizedBlock(proto.Clone(blk).(*pb.Block)))
	manager.ForceFlush()
	committed := exec.TakeCommittedReceipts(blk.BlockHash)
	require.Len(t, committed, 1)
	for id, rc := range committed {
		require.Empty(t, rc.FBBalanceAfter)
		val, _ := manager.Get(keys.KeyVMTxFBBalance(id))
		require.Empty(t, val)
	}
}
