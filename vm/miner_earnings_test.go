package vm

import (
	"dex/assetid"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"runtime"
	"testing"
	"time"

	"dex/config"
	"dex/db"
	iface "dex/interfaces"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/queryevents"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const earningsRecipient = "0x0000000000000000000000000000000000002222"

                                                                             
                                                                             
type earningsRejectAfterMatch struct{ OrderTxHandler }

func (h *earningsRejectAfterMatch) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	ops, receipt, err := h.OrderTxHandler.DryRun(tx, sv)
	if err == nil && tx.GetOrderTx().GetBaseToken() == FeeToken {
		if receipt == nil || receipt.spotTradingFees == nil {
			return nil, receipt, errors.New("test fixture never reached spot fee collection")
		}
		return nil, receipt, errors.New("test rejection after matching")
	}
	return ops, receipt, err
}

func newEarningsFixture(t *testing.T, count int, reject bool) (*Executor, *db.Manager, *pb.Block, []string) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	cfg.Database.StateDB.CheckpointEvery = 1_000_000
	manager, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("miner-earnings", 0), cfg)
	require.NoError(t, err)
	t.Cleanup(manager.Close)
	manager.InitWriteQueue(4096, time.Hour)
	seed := NewStateView(nil, nil)
	for _, token := range []string{assetid.BTC, assetid.ETHUSDT, FeeToken} {
		seed.Set(keys.KeyToken(token), mustMarshalProto(t, &pb.Token{Address: token, TotalSupply: "1000000000000000000"}))
	}
	miners := make([]string, count)
	active := make(map[string]bool, count)
	for i := range miners {
		miners[i] = fmt.Sprintf("0x%040x", i+101)
		active[miners[i]] = true
		seed.Set(keys.KeyAccount(miners[i]), mustMarshalProto(t, &pb.Account{Address: miners[i], RewardAddress: earningsRecipient}))
	}
	for _, owner := range []string{earningsRecipient, "earnings-maker", "earnings-buyer"} {
		giveSpotAccount(t, seed, owner)
		SetBalance(seed, owner, FeeToken, &pb.TokenBalance{Balance: "1000000000000"})
	}
	SetBalance(seed, "earnings-buyer", assetid.ETHUSDT, &pb.TokenBalance{Balance: "1000000000000"})
	SetBalance(seed, "earnings-maker", assetid.BTC, &pb.TokenBalance{OrderFrozenBalance: "100000000"})
	SetBalance(seed, "earnings-maker", FeeToken, &pb.TokenBalance{Balance: "1000000000000", OrderFrozenBalance: "100000000"})
	block := &pb.Block{BlockHash: "earnings-block", Header: &pb.BlockHeader{Height: 2, PrevBlockHash: "earnings-parent", Miner: keys.KeyNode() + miners[0]}}
	for i, token := range []string{assetid.BTC, FeeToken} {
		seed.Set(keys.KeySpotLastPrice(token+"_"+assetid.ETHUSDT), big.NewInt(100000000).Bytes())
		require.NoError(t, writeSpotOrderSnapshot(seed, &pb.OrderState{OrderId: "rest-" + token, Owner: "earnings-maker", BaseToken: token, QuoteToken: assetid.ETHUSDT, Amount: "100000000", Price: "100000000", Side: pb.OrderSide_SELL, Status: pb.OrderStateStatus_ORDER_OPEN, CreateHeight: 1}))
		block.Body = append(block.Body, &pb.AnyTx{Content: &pb.AnyTx_OrderTx{OrderTx: &pb.OrderTx{
			Base: &pb.BaseMessage{TxId: "buy-" + token, FromAddress: "earnings-buyer", Nonce: uint64(i), Fee: "1000"},
			Op:   pb.OrderOp_ADD, Side: pb.OrderSide_BUY, BaseToken: token, QuoteToken: assetid.ETHUSDT, Amount: "100000000", Price: "100000000",
		}}})
	}
	                                                                         
	replay := proto.Clone(block.Body[0]).(*pb.AnyTx)
	replay.GetBase().TxId = "replay"
	block.Body = append(block.Body, replay)
	_, err = manager.SyncFinalizedStateUpdatesForBlock(1, block.Header.PrevBlockHash, writeOpsAsInterfaces(seed.Diff()), false)
	require.NoError(t, err)
	require.NoError(t, manager.ForceFlush())
	registry := NewHandlerRegistry()
	if reject {
		require.NoError(t, registry.Register(&earningsRejectAfterMatch{}))
	} else {
		require.NoError(t, RegisterDefaultHandlers(registry))
	}
	x := NewExecutor(manager, registry, nil)
	x.SetNetworkChainID(999)
	x.LivenessTracker = &staticActiveLivenessTracker{miners: miners, active: active}
	block.Header.StateRoot = manager.GetStateFingerprint()
	sealHistoryPendingTestBlock(block, 999)
	return x, manager, block, miners
}

func earningsByKind(t *testing.T, projection *queryevents.MinerEarningsProjection, kind string) map[string]*big.Int {
	t.Helper()
	sums := map[string]*big.Int{}
	for _, reward := range projection.Rewards {
		if reward.Kind != kind {
			continue
		}
		amount, ok := new(big.Int).SetString(reward.Amount, 10)
		require.True(t, ok)
		require.Positive(t, amount.Sign())
		if sums[reward.AssetID] == nil {
			sums[reward.AssetID] = new(big.Int)
		}
		sums[reward.AssetID].Add(sums[reward.AssetID], amount)
	}
	return sums
}

func assertEarningsPaid(t *testing.T, res *SpecResult, block *pb.Block, miners []string, spot map[string]*big.Int) {
	t.Helper()
	p := res.MinerEarnings
	require.NotNil(t, p)
	require.Equal(t, queryevents.MinerEarningsVersion, p.Version)
	require.Equal(t, block.BlockHash, p.BlockID)
	require.Equal(t, block.Header.Height, p.Height)
	require.Equal(t, miners[0], p.Proposer)
	require.Len(t, p.Rewards, len(miners)+len(spot))
	require.Equal(t, spot, earningsByKind(t, p, queryevents.MinerRewardSpotFee))
	var record pb.BlockReward
	balances := map[string]*big.Int{}
	for _, op := range res.Diff {
		switch op.Key {
		case keys.KeyBlockReward(block.Header.Height):
			require.NoError(t, proto.Unmarshal(op.Value, &record))
		case keys.KeyBalance(earningsRecipient, assetid.FB), keys.KeyBalance(earningsRecipient, assetid.BTC), keys.KeyBalance(earningsRecipient, assetid.ETHUSDT):
			var b pb.TokenBalanceRecord
			require.NoError(t, proto.Unmarshal(op.Value, &b))
			balances[op.Key], _ = new(big.Int).SetString(b.GetBalance().GetBalance(), 10)
		}
	}
	                                                                         
	                                                                           
	require.Equal(t, "2000", record.TotalFees)
	require.Equal(t, record.MinerReward, earningsByKind(t, p, queryevents.MinerRewardBlockProposer)[FeeToken].String())
	require.Equal(t, record.OtherMinersReward, earningsByKind(t, p, queryevents.MinerRewardBlockActive)[FeeToken].String())
	paid := map[string]*big.Int{}
	seen := map[string]bool{}
	for _, reward := range p.Rewards {
		require.Equal(t, earningsRecipient, reward.RewardAddress)
		if reward.Kind != queryevents.MinerRewardSpotFee {
			require.False(t, seen[reward.Miner])
			seen[reward.Miner] = true
			if reward.Miner == miners[0] {
				require.Equal(t, queryevents.MinerRewardBlockProposer, reward.Kind)
			} else {
				require.Equal(t, queryevents.MinerRewardBlockActive, reward.Kind)
			}
		}
		if paid[reward.AssetID] == nil {
			paid[reward.AssetID] = new(big.Int)
		}
		amount, _ := new(big.Int).SetString(reward.Amount, 10)
		paid[reward.AssetID].Add(paid[reward.AssetID], amount)
	}
	require.Len(t, seen, len(miners))
	for token, total := range paid {
		credited := new(big.Int).Set(balances[keys.KeyBalance(earningsRecipient, token)])
		if token == FeeToken {
			credited.Sub(credited, big.NewInt(1000000000000))
		}
		require.Equal(t, credited, total, "all components equal actual credited %s balance", token)
	}
	base, _ := new(big.Int).SetString(record.BlockReward, 10)
	blockFB := earningsByKind(t, p, queryevents.MinerRewardBlockProposer)[FeeToken]
	blockFB.Add(blockFB, earningsByKind(t, p, queryevents.MinerRewardBlockActive)[FeeToken])
	require.Equal(t, new(big.Int).Add(base, big.NewInt(2000)), blockFB, "runtime fees included exactly once")
}

func TestMinerEarningsSharedRecipientActualPayoutAndRollback(t *testing.T) {
	for _, reject := range []bool{false, true} {
		t.Run(fmt.Sprintf("late_failure_%v", reject), func(t *testing.T) {
			x, _, block, miners := newEarningsFixture(t, 22, reject)
			res, err := x.buildSpecResult(block, false)
			require.NoError(t, err)
			require.Equal(t, "SUCCEED", res.Receipts[0].Status)
			spot := map[string]*big.Int{assetid.BTC: big.NewInt(10000), FeeToken: big.NewInt(10000)}
			if reject {
				require.Equal(t, "FAILED", res.Receipts[1].Status)
				require.Contains(t, res.Receipts[1].Error, "after matching")
				delete(spot, FeeToken)
			} else {
				require.Equal(t, "SUCCEED", res.Receipts[1].Status)
			}
			require.Equal(t, "FAILED", res.Receipts[2].Status)
			require.Contains(t, []string{"", "0"}, res.Receipts[2].Fee)
			assertEarningsPaid(t, res, block, miners, spot)
			_, cached := x.Cache.Get(block.BlockHash)
			require.False(t, cached, "finalized facts must not enter the speculative LRU")
		})
	}
}

type earningsProposalCapture struct{}

func (*earningsProposalCapture) capturePostTransactions(StateView, *pb.Block, []*Receipt) error {
	return nil
}

type earningsFinalizedActiveSet struct {
	*staticActiveLivenessTracker
	processed bool
}

func (tracker *earningsFinalizedActiveSet) ProcessBlock(iface.LivenessWriteView, uint64, []uint32, []uint32) ([]uint32, []iface.LivenessSlashEvent) {
	tracker.processed = true
	tracker.miners = nil
	tracker.active = nil
	return nil, nil
}

func TestMinerEarningsObserverAndFinalizedBoundary(t *testing.T) {
	x, _, block, _ := newEarningsFixture(t, 2, false)
	for _, mode := range []string{"ordinary", "cached", "proposal", "finalized"} {
		x.SetExplorerObserver(mode != "ordinary")
		var captures []specExecutionCapture
		if mode == "proposal" {
			captures = append(captures, &earningsProposalCapture{})
		}
		res, err := x.buildSpecResult(proto.Clone(block).(*pb.Block), mode == "cached", captures...)
		require.NoError(t, err)
		if mode == "finalized" {
			require.NotNil(t, res.MinerEarnings)
		} else {
			require.Nil(t, res.MinerEarnings, mode)
		}
	}
	                                                                         
	empty := &pb.Block{BlockHash: "empty-earnings", Header: &pb.BlockHeader{Height: 2}}
	res, err := x.buildSpecResult(empty, false)
	require.NoError(t, err)
	require.NotNil(t, res.MinerEarnings.Rewards)
	require.Empty(t, res.MinerEarnings.Rewards)
	model, err := buildBlockReadModelWithMinerEarnings(empty, res.Diff, res.MinerEarnings)
	require.NoError(t, err)
	require.NoError(t, pb.VerifyBlockReadModel(model, empty.Header.Height, empty.BlockHash))
	mutation := readModelMutationMap(model)[queryevents.MinerEarningsKey]
	require.NotNil(t, mutation)
	require.Equal(t, pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED, mutation.Retention)
	require.Equal(t, pb.ReadModelMutationOp_READ_MODEL_MUTATION_PUT, mutation.Op)
	require.Contains(t, string(mutation.Value), `"rewards":[]`)
	res.MinerEarnings.BlockID = "wrong-parent"
	_, err = buildBlockReadModelWithMinerEarnings(empty, nil, res.MinerEarnings)
	require.Error(t, err)
}

func TestMinerEarningsFinalizedStateRootParity(t *testing.T) {
	var root []byte
	var previous map[string][]byte
	var receipts map[string]*Receipt
	for _, observer := range []bool{false, true} {
		x, manager, block, miners := newEarningsFixture(t, 22, false)
		x.SetExplorerObserver(observer)
		tracker := &earningsFinalizedActiveSet{staticActiveLivenessTracker: x.LivenessTracker.(*staticActiveLivenessTracker)}
		x.LivenessTracker = tracker
		require.NoError(t, x.CommitFinalizedBlock(block))
		require.True(t, tracker.processed)
		require.Empty(t, tracker.GetActiveMiners(), "finalized membership deliberately differs from the paid set")
		current := map[string][]byte{}
		for _, address := range append(miners, earningsRecipient, "earnings-maker", "earnings-buyer") {
			for _, key := range []string{keys.KeyAccount(address), keys.KeyBalance(address, FeeToken), keys.KeyBalance(address, assetid.BTC), keys.KeyBalance(address, assetid.ETHUSDT)} {
				raw, _ := manager.Get(key)
				current[key] = raw
			}
		}
		currentReceipts := x.TakeCommittedReceipts(block.BlockHash)
		                                                                
		                                                                    
		                                                                    
		                                                    
		for _, receipt := range currentReceipts {
			if observer {
				require.NotEmpty(t, receipt.FBBalanceAfter)
			} else {
				require.Empty(t, receipt.FBBalanceAfter)
			}
			receipt.observedFeeCharged = ""
			receipt.FBBalanceAfter = ""
		}
		if !observer {
			root, previous, receipts = append([]byte(nil), manager.GetStateFingerprint()...), current, currentReceipts
		} else {
			require.Equal(t, root, manager.GetStateFingerprint())
			require.Equal(t, previous, current, "balances, account nonce and payout recipients unchanged")
			require.Equal(t, receipts, currentReceipts)
			raw, err := manager.Get(keys.KeyBlockReadModel(block.BlockHash))
			require.NoError(t, err)
			var model pb.BlockReadModel
			require.NoError(t, proto.Unmarshal(raw, &model))
			require.NoError(t, pb.VerifyBlockReadModel(&model, block.Header.Height, block.BlockHash))
			mutation := readModelMutationMap(&model)[queryevents.MinerEarningsKey]
			require.NotNil(t, mutation)
			var projection queryevents.MinerEarningsProjection
			require.NoError(t, json.Unmarshal(mutation.Value, &projection))
			require.Len(t, projection.Rewards, 24)
			require.Equal(t, miners[0], projection.Proposer)
		}
		t.Logf("observer=%v finalized root=%x", observer, manager.GetStateFingerprint())
	}
}

func TestMinerEarningsMinerFanoutNoAdditionalIO(t *testing.T) {
	for _, count := range []int{22, 255, 256, 257} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			x, _, block, miners := newEarningsFixture(t, count, false)
			var io spotFeePerfIO
			countSpotFeePerfIO(x, &io)
			baseline, err := x.buildSpecResult(proto.Clone(block).(*pb.Block), true)
			require.NoError(t, err)
			oldIO := io
			io = spotFeePerfIO{}
			start := time.Now()
			observed, err := x.buildSpecResult(proto.Clone(block).(*pb.Block), false)
			elapsed := time.Since(start)
			require.NoError(t, err)
			require.Equal(t, oldIO, io)
			require.Equal(t, baseline.Diff, observed.Diff)
			require.Equal(t, baseline.Receipts, observed.Receipts)
			assertEarningsPaid(t, observed, block, miners, map[string]*big.Int{assetid.BTC: big.NewInt(10000), FeeToken: big.NewInt(10000)})
			raw, err := json.Marshal(observed.MinerEarnings)
			require.NoError(t, err)
			t.Logf("miners=%d rows=%d sidecarBytes=%d IO=%+v unchanged=true build=%s", count, len(observed.MinerEarnings.Rewards), len(raw), io, elapsed)
		})
	}
}

func TestMinerEarningsCanonicalOrderAndTupleAggregation(t *testing.T) {
	p := newMinerEarningsProjection(&pb.Block{BlockHash: "canonical", Header: &pb.BlockHeader{Height: 2, Miner: "hot"}}, true)
	recordMinerReward(p, "hot", "shared", FeeToken, queryevents.MinerRewardBlockProposer, big.NewInt(7))
	recordMinerReward(p, "other", "shared", FeeToken, queryevents.MinerRewardBlockActive, big.NewInt(3))
	recordMinerReward(p, "hot", "shared", FeeToken, queryevents.MinerRewardBlockProposer, big.NewInt(5))
	recordMinerReward(p, "hot", "shared", FeeToken, queryevents.MinerRewardSpotFee, big.NewInt(2))
	recordMinerReward(p, "hot", "other-recipient", FeeToken, queryevents.MinerRewardBlockProposer, big.NewInt(1))
	recordMinerReward(p, "hot", "shared", FeeToken, queryevents.MinerRewardBlockActive, big.NewInt(0))
	require.NoError(t, canonicalizeMinerEarnings(p))
	require.Equal(t, []queryevents.MinerReward{
		{Miner: "hot", RewardAddress: "other-recipient", AssetID: FeeToken, Kind: queryevents.MinerRewardBlockProposer, Amount: "1"},
		{Miner: "hot", RewardAddress: "shared", AssetID: FeeToken, Kind: queryevents.MinerRewardBlockProposer, Amount: "12"},
		{Miner: "hot", RewardAddress: "shared", AssetID: FeeToken, Kind: queryevents.MinerRewardSpotFee, Amount: "2"},
		{Miner: "other", RewardAddress: "shared", AssetID: FeeToken, Kind: queryevents.MinerRewardBlockActive, Amount: "3"},
	}, p.Rewards)
}

                                                                           
                                                                             
                                                                             
                                                                             
func TestMinerEarningsRealStateViewPerformance(t *testing.T) {
	for _, test := range []struct {
		name                   string
		fills, takers, futures int
	}{
		{"local20_22", 22, 1, 0}, {"page_255", 255, 1, 0}, {"page_256", 256, 1, 0}, {"page_257", 257, 1, 0},
		{"local20_5000tx", 1000, 990, 4000},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager, block := newSpotFeePerfBlock(t, test.fills, test.takers, test.futures, 0)
			var baseline *SpecResult
			var baselineIO spotFeePerfIO
			for _, capture := range []bool{false, true} {
				registry := NewHandlerRegistry()
				require.NoError(t, RegisterDefaultHandlers(registry))
				x := NewExecutor(manager, registry, nil)
				x.SetNetworkChainID(999)
				var io spotFeePerfIO
				countSpotFeePerfIO(x, &io)
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				start := time.Now()
				res, err := x.buildSpecResult(proto.Clone(block).(*pb.Block), !capture)
				elapsed := time.Since(start)
				runtime.ReadMemStats(&after)
				require.NoError(t, err)
				for _, receipt := range res.Receipts {
					require.Equal(t, "SUCCEED", receipt.Status, receipt.Error)
				}
				if !capture {
					baseline, baselineIO = res, io
					require.Nil(t, res.MinerEarnings)
				} else {
					require.Equal(t, baselineIO, io, "collector adds zero DB IO")
					require.Equal(t, baseline.Diff, res.Diff, "collector adds zero state writes")
					require.Equal(t, baseline.Receipts, res.Receipts)
					require.Len(t, res.MinerEarnings.Rewards, 2)
				}
				t.Logf("capture=%v tx=%d maker_fills=%d diff=%d IO=%+v duration=%s allocs=%d bytes=%d", capture, len(block.Body), test.fills, len(res.Diff), io, elapsed, after.Mallocs-before.Mallocs, after.TotalAlloc-before.TotalAlloc)
			}
		})
	}
}
