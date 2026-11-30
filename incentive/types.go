package incentive

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

                                                                                       
                                                                                      
const (
	ScoreScale            int32 = 18
	DefaultRewardDecimals int32 = 8
	DefaultDecayExponent  int32 = 2
	MaxDecayExponent      int32 = 10
	MaxHalfExponent       int32 = 10
	LiquidationTakerID          = "__liquidation__"
)

type MarketType string

const (
	MarketSpot MarketType = "SPOT"
	MarketPerp MarketType = "PERP"
)

type OrderSide string

const (
	SideBuy  OrderSide = "BUY"
	SideSell OrderSide = "SELL"
)

type ConcentrationAction string

const (
	ConcentrationCap        ConcentrationAction = "CAP"
	ConcentrationDisqualify ConcentrationAction = "DISQUALIFY"
)

type SettlementMode string

const (
	ModeLinearSplit  SettlementMode = "LINEAR_SPLIT"
	ModeProductBoost SettlementMode = "PRODUCT_BOOST"
)

type UnallocatedPolicy string

const (
	UnallocatedReturnToTreasury UnallocatedPolicy = "RETURN_TO_TREASURY"
	UnallocatedRollToOtherPool  UnallocatedPolicy = "ROLL_TO_OTHER_POOL"
)

type RemainderPolicy string

const (
	RemainderKeepInTreasury   RemainderPolicy = "KEEP_IN_TREASURY"
	RemainderLargestRemainder RemainderPolicy = "LARGEST_REMAINDER"
)

var (
	ErrInvalidConfig     = errors.New("incentive: invalid config")
	ErrInvalidSnapshot   = errors.New("incentive: invalid snapshot")
	ErrInvalidSettlement = errors.New("incentive: invalid settlement")
	ErrStalledCursor     = errors.New("incentive: trade source pagination cursor did not advance")
)

var (
	decZero = decimal.Zero
	decOne  = decimal.NewFromInt(1)
	decTwo  = decimal.NewFromInt(2)
)

                                                                               
func NormalizeAddress(addr string) string { return strings.ToLower(strings.TrimSpace(addr)) }

                                                         
func AddressSet(addrs ...string) map[string]struct{} {
	set := make(map[string]struct{}, len(addrs))
	for _, a := range addrs {
		if norm := NormalizeAddress(a); norm != "" {
			set[norm] = struct{}{}
		}
	}
	return set
}

func normalizeAddressSet(src map[string]struct{}) map[string]struct{} {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(src))
	for k := range src {
		if norm := NormalizeAddress(k); norm != "" {
			out[norm] = struct{}{}
		}
	}
	return out
}

func isExcluded(normAddr string, excluded map[string]struct{}) bool {
	if len(excluded) == 0 {
		return false
	}
	_, ok := excluded[normAddr]
	return ok
}

                                                                                 
type RefPriceQuote struct {
	Pair       string
	Price      decimal.Decimal
	ObservedAt time.Time
	Source     string
}

                                                                                     
                                                                  
type OrderSnapshot struct {
	OrderID       string
	Owner         string
	Pair          string
	MarketType    MarketType
	Side          OrderSide
	Price         decimal.Decimal
	RemainingBase decimal.Decimal
	FrozenMargin  decimal.Decimal                                                                                           
	Leverage      decimal.Decimal                               
	IsClose       bool                                                                       
}

                                                                                       
type OrderBookSnapshot struct {
	SnapshotID  string
	Pair        string
	MarketType  MarketType
	BlockHeight uint64
	ObservedAt  time.Time
	Bids        []OrderSnapshot
	Asks        []OrderSnapshot
}

                                                                            
type MarketConfig struct {
	Pair              string
	BaseToken         string
	QuoteToken        string
	MarketType        MarketType
	MaxSpread         decimal.Decimal
	DecayExponent     int32
	MinOrderNotional  decimal.Decimal
	CapLeverage       decimal.Decimal
	MaxBookSpread     decimal.Decimal
	MaxRefPriceAge    time.Duration
	ExcludedAddresses map[string]struct{}
}

func (c MarketConfig) Validate() error {
	if strings.TrimSpace(c.Pair) == "" {
		return ErrInvalidConfig
	}
	if c.MarketType != MarketSpot && c.MarketType != MarketPerp {
		return ErrInvalidConfig
	}
	if c.MaxSpread.Sign() <= 0 || c.MinOrderNotional.Sign() < 0 || c.MaxBookSpread.Sign() < 0 || c.MaxRefPriceAge < 0 {
		return ErrInvalidConfig
	}
	if c.DecayExponent < 0 || c.DecayExponent > MaxDecayExponent {
		return ErrInvalidConfig
	}
	if c.MarketType == MarketPerp && c.CapLeverage.Sign() <= 0 {
		return ErrInvalidConfig
	}
	return nil
}

                                                                                     
type UserSnapshotScore struct {
	Owner    string
	BidScore decimal.Decimal
	AskScore decimal.Decimal
	Score    decimal.Decimal
}

                                                                        
type SnapshotResult struct {
	SnapshotID    string
	Pair          string
	MarketType    MarketType
	BlockHeight   uint64
	ObservedAt    time.Time
	RefPrice      decimal.Decimal
	BestBid       decimal.Decimal
	BestAsk       decimal.Decimal
	Valid         bool
	InvalidReason string
	UserScores    map[string]UserSnapshotScore
}

                                                                                               
type TradeFill struct {
	TradeID       string
	Pair          string
	MarketType    MarketType
	BlockHeight   uint64
	Timestamp     time.Time
	Price         decimal.Decimal
	BaseAmount    decimal.Decimal
	Notional      decimal.Decimal                                                       
	MakerAddress  string
	TakerAddress  string
	MakerFee      decimal.Decimal
	FeeToken      string
	MakerGasFB    decimal.Decimal
	IsLiquidation bool
}

                                                        
type TradePage struct {
	Trades     []TradeFill
	NextCursor string
	HasMore    bool
}

                                                                                    
type ConcentrationConfig struct {
	Enabled           bool
	MinVolumeForCheck decimal.Decimal
	MinUniqueTakers   int
	MaxTopTakerShare  decimal.Decimal                                   
	Action            ConcentrationAction
}

                                                                                        
type WashTradeConfig struct {
	ExcludedAddresses   map[string]struct{}
	ExcludeLiquidations bool
	Concentration       ConcentrationConfig
}

                                                                                   
type MakerTradeStats struct {
	Owner             string
	ValidVolume       decimal.Decimal
	RawVolume         decimal.Decimal
	SelfTradeVolume   decimal.Decimal
	CappedVolume      decimal.Decimal
	UniqueTakers      int
	EligibleMakerFees map[string]decimal.Decimal
	EligibleGasFB     decimal.Decimal
	Disqualified      bool
}

                                                                                            
type RebateConfig struct {
	MakerFeeRebateRate    decimal.Decimal                     
	MaxFeeRebatePerUser   map[string]decimal.Decimal                                
	GasRebateRate         decimal.Decimal                     
	MaxGasRebateFBPerUser decimal.Decimal                                             
	MaxTotalGasRebateFB   decimal.Decimal                                           
}

                                                                                       
type SettlementConfig struct {
	Mode              SettlementMode
	TotalPoolRaw      *big.Int
	RewardDecimals    int32
	BookPoolRatio     decimal.Decimal                             
	VolumePoolRatio   decimal.Decimal                             
	BookHalfExp       int32                                                                            
	VolumeHalfExp     int32                                                                            
	MinMakerVolume    decimal.Decimal
	UnallocatedPolicy UnallocatedPolicy
	RemainderPolicy   RemainderPolicy
	Rebate            RebateConfig
}

                                                                                   
type UserSettlement struct {
	Owner           string
	BookScore       decimal.Decimal
	MakerVolume     decimal.Decimal
	BookPayoutRaw   *big.Int
	VolumePayoutRaw *big.Int
	TotalPayoutRaw  *big.Int
	FeeRebates      map[string]decimal.Decimal
	GasRebateRaw    *big.Int
}

                                                                           
type EpochSettlement struct {
	EpochID           string
	Mode              SettlementMode
	TotalPoolRaw      *big.Int
	DistributedRaw    *big.Int
	UnallocatedRaw    *big.Int
	DustRemainderRaw  *big.Int
	TotalGasRebateRaw *big.Int
	Users             []UserSettlement
}

                                                                                            

type RefPriceProvider interface {
	GetRefPrice(ctx context.Context, pair string) (RefPriceQuote, error)
}

type OrderBookSource interface {
	GetOrderBook(ctx context.Context, pair string, marketType MarketType) (OrderBookSnapshot, error)
}

type TradeSource interface {
	ListTrades(ctx context.Context, epochID string, market MarketConfig, cursor string, limit int) (TradePage, error)
}

type EpochStore interface {
	RecordSnapshot(ctx context.Context, epochID string, result SnapshotResult) error
	GetEpochOrderScores(ctx context.Context, epochID string) (map[string]decimal.Decimal, error)
	SaveSettlement(ctx context.Context, settlement EpochSettlement) error
}

type Timer interface {
	C() <-chan time.Time
	Stop() bool
}

type Clock interface {
	Now() time.Time
	NewTimer(d time.Duration) Timer
}

type RandSource interface {
	Int63n(n int64) int64
}
