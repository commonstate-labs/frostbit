package indexdb

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"dex/future"
	"dex/keys"
	"dex/pb"
	"dex/queryevents"
	"github.com/cockroachdb/pebble"
	"google.golang.org/protobuf/proto"
)

                                                                                
                                                                               
                                                                            
type MarketDepth struct {
	index *IndexDB
	*depthLayout
	pub *depthSampling
}

type depthSampling struct {
	sampleMu   sync.Mutex
	viewMu     sync.RWMutex
	view       *pebble.Snapshot                                                         
	generation string                                                 
}

type depthLayout struct {
	namespace, ready, level, dirty, fill, series, rank, clock    string
	orderRow, bootstrap, published, building, resume, due        string
	accountOpenPrefix, checkpointFamily, statePrefix, fillPrefix string
}

func newDepthLayout(namespace, accountPrefix, family, statePrefix, fillPrefix string) *depthLayout {
	return &depthLayout{
		namespace: namespace, ready: namespace + "ready", level: namespace + "level/",
		dirty: namespace + "dirty/", fill: namespace + "fill/", series: namespace + "series/",
		rank: namespace + "rank/", clock: namespace + "clock", orderRow: namespace + "order/",
		bootstrap: namespace + "bootstrap", published: namespace + "published", building: namespace + "publishing",
		resume: namespace + "resume/", due: namespace + "due/", accountOpenPrefix: accountPrefix + "owner:",
		checkpointFamily: family, statePrefix: statePrefix, fillPrefix: fillPrefix,
	}
}

var spotBook = newDepthLayout("spot_depth_v1/", keys.KeySpotAccountOrderFamilyPrefix(), "spot_open_order", keys.KeyOrderStatePrefix(), queryevents.SpotMarketFillPrefix)
var futureBook = newDepthLayout("future_depth_v1/", keys.KeyFutureAccountOrderFamilyPrefix(), "future_open_order", keys.KeyFutureOrderStatePrefix(), queryevents.FutureMarketFillPrefix)

func (idb *IndexDB) SpotDepth() *MarketDepth {
	return &MarketDepth{index: idb, depthLayout: spotBook, pub: &idb.spotSampling}
}

func (idb *IndexDB) FutureDepth() *MarketDepth {
	return &MarketDepth{index: idb, depthLayout: futureBook, pub: &idb.futureSampling}
}

                                                                      
                                                                          
type restingDepthOrder struct {
	pair                             depthPair
	id, owner, price, amount, filled string
	side                             pb.OrderSide
	height                           uint64
	open                             bool
}

func (l *depthLayout) decodeOrder(raw []byte) (restingDepthOrder, error) {
	if l == futureBook {
		var f pb.FutureOrderState
		if err := proto.Unmarshal(raw, &f); err != nil {
			return restingDepthOrder{}, err
		}
		base, quote, ok := strings.Cut(f.Pair, "_")
		if !ok || strings.Contains(quote, "_") {
			return restingDepthOrder{}, fmt.Errorf("invalid futures pair %q", f.Pair)
		}
		var side pb.OrderSide
		switch future.Side(f.Side) {
		case future.Long:
			side = pb.OrderSide_BUY
		case future.Short:
			side = pb.OrderSide_SELL
		default:
			return restingDepthOrder{}, fmt.Errorf("invalid futures order side %d", f.Side)
		}
		owner := f.OwnerAddress
		if owner == "" {
			owner = f.Owner
		}
		return restingDepthOrder{pair: depthPair{base, quote}, id: f.OrderId, owner: owner, side: side,
			price: f.Price, amount: f.Amount, filled: f.FilledBase, height: f.CreateHeight,
			open: f.Status == pb.FutureOrderStatus_FUTURE_ORDER_OPEN}, nil
	}
	var s pb.OrderState
	if err := proto.Unmarshal(raw, &s); err != nil {
		return restingDepthOrder{}, err
	}
	return restingDepthOrder{pair: depthPair{s.BaseToken, s.QuoteToken}, id: s.OrderId, owner: s.Owner, side: s.Side,
		price: s.Price, amount: s.Amount, filled: s.FilledBase, height: s.CreateHeight,
		open: !s.IsFilled && s.Status == pb.OrderStateStatus_ORDER_OPEN}, nil
}

                                                                              
func (idb *IndexDB) SampleSpotDepth(ctx context.Context, at time.Time, tip uint64) error {
	return idb.SpotDepth().Sample(ctx, at, tip)
}
func (idb *IndexDB) SpotDepthRanking(ctx context.Context, now time.Time, group string, limit int) ([]SpotDepthRank, SpotDepthStatus, error) {
	return idb.SpotDepth().Ranking(ctx, now, group, limit)
}
func (idb *IndexDB) SpotDepthCoverage(ctx context.Context, now time.Time) (SpotDepthStatus, error) {
	return idb.SpotDepth().Coverage(ctx, now)
}
func (idb *IndexDB) FirstRankedSpotGroup(ctx context.Context, preferred []string) (string, error) {
	return idb.SpotDepth().FirstRankedGroup(ctx, preferred)
}
func (idb *IndexDB) SpotDepthBootstrap() (*SpotDepthBootstrapState, error) {
	return idb.SpotDepth().Bootstrap()
}
func (idb *IndexDB) ResetSpotDepthImport(source string) error {
	return idb.SpotDepth().ResetImport(source)
}
func (idb *IndexDB) ImportSpotDepthPage(ctx context.Context, source, cursor string, page *HolderStatePage) error {
	return idb.SpotDepth().ImportPage(ctx, source, cursor, page)
}
func (idb *IndexDB) ConfirmSpotDepthBaseline(source string) error {
	return idb.SpotDepth().ConfirmBaseline(source)
}
func (idb *IndexDB) ReplaySpotDepthBlock(ctx context.Context, source string, block *pb.Block, model *pb.BlockReadModel) error {
	return idb.SpotDepth().ReplayBlock(ctx, source, block, model)
}
