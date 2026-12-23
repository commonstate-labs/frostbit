                                                                                                  
                                                                                                                         
package buyback

import (
	"fmt"
	"math/big"

	"dex/pb"
	"dex/protocol"
)

const (
	                                                  
	BPS uint32 = 10000
	                                                                                        
	MaxSlippageBpsLimit uint32 = 1000
	                                                                                    
	MinMakersPerExec      uint32 = 1
	MaxMakersPerExecLimit uint32 = 64
	                                                                                             
	MaxEmaSampleClampBps uint32 = 5000
)

var (
	                                                                             
	PriceScale = big.NewInt(100_000_000)

	bigZero = big.NewInt(0)
	bigOne  = big.NewInt(1)
	bpsBig  = big.NewInt(int64(BPS))
)

                                                                                                  
func DefaultBuybackConfig(chainID uint64) *pb.BuybackConfig {
	if chainID == protocol.Local20ChainID {
		return &pb.BuybackConfig{
			Enabled:              true,
			IntervalBlocks:       protocol.Local20BuybackIntervalBlocks,
			MaxQuotePerExec:      "1000000000000000000000",                 
			MinQuotePerExec:      "1000000000000000000",                
			MaxSlippageBps:       500,                           
			EmaWindowBlocks:      10,
			EmaSampleClampBps:    1000,                          
			MinAnchorVolDai:   "1000000000000000000",             
			MinAnchorSamples:  1,
			MaxMakersPerExec:  MaxMakersPerExecLimit,
		}
	}
	return &pb.BuybackConfig{
		Enabled:           true,
		IntervalBlocks:    protocol.ProductionBuybackIntervalBlocks,
		MaxQuotePerExec:   "5000000000000000000000",                 
		MinQuotePerExec:   "50000000000000000000",                
		MaxSlippageBps:    500,                           
		EmaWindowBlocks:   120,
		EmaSampleClampBps: 1000,                            
		MinAnchorVolDai:   "100000000000000000000",               
		MinAnchorSamples:  6,
		MaxMakersPerExec:  MaxMakersPerExecLimit,
	}
}

                                                                                                       
func ValidateBuybackConfig(cfg *pb.BuybackConfig) error {
	if cfg == nil {
		return fmt.Errorf("buyback config is nil")
	}
	if cfg.IntervalBlocks == 0 {
		return fmt.Errorf("interval_blocks must be > 0")
	}
	if cfg.MaxSlippageBps > MaxSlippageBpsLimit {
		return fmt.Errorf("max_slippage_bps %d exceeds limit %d", cfg.MaxSlippageBps, MaxSlippageBpsLimit)
	}
	if cfg.MaxMakersPerExec < MinMakersPerExec || cfg.MaxMakersPerExec > MaxMakersPerExecLimit {
		return fmt.Errorf("max_makers_per_exec %d out of range [%d, %d]", cfg.MaxMakersPerExec, MinMakersPerExec, MaxMakersPerExecLimit)
	}
	minQuote, err := parseCanonicalPositiveBigInt(cfg.MinQuotePerExec)
	if err != nil {
		return fmt.Errorf("invalid min_quote_per_exec: %w", err)
	}
	maxQuote, err := parseCanonicalPositiveBigInt(cfg.MaxQuotePerExec)
	if err != nil {
		return fmt.Errorf("invalid max_quote_per_exec: %w", err)
	}
	if maxQuote.Cmp(minQuote) < 0 {
		return fmt.Errorf("max_quote_per_exec (%s) must be >= min_quote_per_exec (%s)", maxQuote, minQuote)
	}
	if cfg.EmaWindowBlocks == 0 {
		return fmt.Errorf("ema_window_blocks must be > 0")
	}
	if cfg.EmaSampleClampBps == 0 || cfg.EmaSampleClampBps > MaxEmaSampleClampBps {
		return fmt.Errorf("ema_sample_clamp_bps %d out of range [1, %d]", cfg.EmaSampleClampBps, MaxEmaSampleClampBps)
	}
	if _, err := parseCanonicalPositiveBigInt(cfg.MinAnchorVolDai); err != nil {
		return fmt.Errorf("invalid min_anchor_vol_dai: %w", err)
	}
	if cfg.MinAnchorSamples == 0 {
		return fmt.Errorf("min_anchor_samples must be > 0")
	}
	return nil
}

                                                                                                                                 
func parseCanonicalNonNegBigInt(s string) (*big.Int, error) {
	if len(s) == 0 || (len(s) > 1 && s[0] == '0') {
		return nil, fmt.Errorf("non-canonical integer %q", s)
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return nil, fmt.Errorf("non-canonical integer %q", s)
		}
	}
	v, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return nil, fmt.Errorf("parse integer %q failed", s)
	}
	return v, nil
}

                                                                                
func parseCanonicalPositiveBigInt(s string) (*big.Int, error) {
	v, err := parseCanonicalNonNegBigInt(s)
	if err != nil {
		return nil, err
	}
	if v.Sign() <= 0 {
		return nil, fmt.Errorf("integer must be > 0")
	}
	return v, nil
}

func nonNegBig(v *big.Int) *big.Int {
	if v == nil || v.Sign() <= 0 {
		return new(big.Int)
	}
	return new(big.Int).Set(v)
}

func maxBig(a, b *big.Int) *big.Int {
	if a.Cmp(b) >= 0 {
		return new(big.Int).Set(a)
	}
	return new(big.Int).Set(b)
}

func minBig(a, b *big.Int) *big.Int {
	if a.Cmp(b) <= 0 {
		return new(big.Int).Set(a)
	}
	return new(big.Int).Set(b)
}
