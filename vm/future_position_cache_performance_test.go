package vm

import (
	"fmt"
	"math/big"
	"testing"

	"dex/future"
	"dex/keys"
	"dex/protocol"

	"github.com/stretchr/testify/require"
)

type positionHistoryProbe struct {
	*overlayStateView
	calls, entries int
}

func (v *positionHistoryProbe) ChangedKeysSince(snap int) map[string]struct{} {
	v.calls++
	v.entries += v.Snapshot() - snap
	return v.overlayStateView.ChangedKeysSince(snap)
}

func TestSvPositionStore_FreshStoresSkipBlockHistory(t *testing.T) {
	mgr := newOrderExpiryPerfManager(t, "position-history")
	const pair = "BTC_USDT"
	for _, n := range []int{31, 32, 33, 2000, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			base, io := newOrderExpiryRealView(mgr, nil, protocol.Local20ChainID)
			sv := &positionHistoryProbe{overlayStateView: base}
			sv.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
			fresh := func() *svPositionStore { return &svPositionStore{sv: sv, height: 10} }

			                                                                       
			                                                                  
			for i := 0; i < n; i++ {
				p := &future.Position{
					ID: fmt.Sprint(i), Owner: fmt.Sprintf("owner-%d", i/33), Pair: pair, Side: future.Long,
					FifoSeq: uint64(i%33 + 1), Status: future.StatusOpen,
					EntryPrice: big.NewInt(100), Quantity: big.NewInt(1), Margin: big.NewInt(1),
				}
				sv.Del(keys.KeyFuturePosition("expired-" + p.ID))
				require.NoError(t, fresh().SetPosition(p))
				got, err := fresh().GetPosition(p.ID)
				require.NoError(t, err)
				require.NotNil(t, got)
				require.Equal(t, p.ID, got.ID)
				require.Zero(t, sv.calls, "fresh stores inspected %d historical entries", sv.entries)
			}
			io.reset()
			positions, err := fresh().GetOpenPositionsFIFO("owner-0", pair, future.Long, big.NewInt(33))
			require.NoError(t, err)
			require.Len(t, positions, min(n, 33))
			for i, p := range positions {
				require.Equal(t, fmt.Sprint(i), p.ID)
			}
			require.Zero(t, sv.calls)
			require.Zero(t, io.gets+io.batches+io.batchKeys, "all positions and metadata are in the overlay")
			require.LessOrEqual(t, io.scans, 2)
		})
	}
}

func TestSvPositionStore_TracksChangesAfterColdLookup(t *testing.T) {
	const pair = "BTC_USDT"
	base, _ := newOrderExpiryRealView(newOrderExpiryPerfManager(t, "position-cache"), nil, protocol.Local20ChainID)
	base.Set(keys.KeyFutureMarketConfig(pair), futureMarketFixture(t, pair))
	sv := &positionHistoryProbe{overlayStateView: base}
	                                                                  
	reader := func() *svPositionStore { return &svPositionStore{sv: sv, height: 1} }
	owner, market, side := reader(), reader(), reader()
	byOwner, err := owner.GetPositionsByOwner("alice")
	require.NoError(t, err)
	require.Empty(t, byOwner)
	byPair, err := market.GetAllOpenPositions(pair)
	require.NoError(t, err)
	require.Empty(t, byPair)
	pos, err := side.GetPositionByOwnerAndPairSide("alice", pair, future.Long)
	require.NoError(t, err)
	require.Nil(t, pos)
	require.Zero(t, sv.calls)

	before := sv.Snapshot()
	writer := &svPositionStore{sv: base, height: 1}
	require.NoError(t, writer.SetPosition(&future.Position{
		ID: "p", Owner: "alice", Pair: pair, Side: future.Long, Status: future.StatusOpen,
		EntryPrice: big.NewInt(100), Quantity: big.NewInt(1), Margin: big.NewInt(1),
	}))
	byOwner, err = owner.GetPositionsByOwner("alice")
	require.NoError(t, err)
	require.Len(t, byOwner, 1)
	byPair, err = market.GetAllOpenPositions(pair)
	require.NoError(t, err)
	require.Len(t, byPair, 1)
	pos, err = side.GetPositionByOwnerAndPairSide("alice", pair, future.Long)
	require.NoError(t, err)
	require.NotNil(t, pos)
	require.Equal(t, "p", pos.ID)
	require.Equal(t, 3, sv.calls)
	require.Equal(t, 3*(sv.Snapshot()-before), sv.entries)

	                                                                                
	sv.ReleaseHistory()
	cached := reader()
	pos, err = cached.GetPosition("p")
	require.NoError(t, err)
	require.NotNil(t, pos)
	require.NoError(t, writer.DeletePosition("p"))
	sv.ReleaseHistory()
	pos, err = cached.GetPosition("p")
	require.NoError(t, err)
	require.Nil(t, pos)
}
