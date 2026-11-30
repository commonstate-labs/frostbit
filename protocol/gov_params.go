package protocol

import (
	"fmt"
	"math/big"
	"sort"
	"strconv"
)

                                                                           
const (
	                      
	GovParamSpotNoFillOrderTTLBlocks   = "spot_no_fill_order_ttl_blocks"
	GovParamFutureNoFillOrderTTLBlocks = "future_no_fill_order_ttl_blocks"

	                  
	GovParamSpotTakerFeeBPS    = "spot_taker_fee_bps"
	GovParamSpotMakerFeeBPS    = "spot_maker_fee_bps"
	GovParamSpotMakerRebateBPS = "spot_maker_rebate_bps"
	GovParamSpotProposerFeeBPS = "spot_proposer_fee_bps"

	                           
	GovParamFutureTakerFeeBPS        = "future_taker_fee_bps"
	GovParamFutureMakerFeeBPS        = "future_maker_fee_bps"
	GovParamFutureMakerRebateBPS     = "future_maker_rebate_bps"
	GovParamFutureReferrerRebateBPS  = "future_referrer_rebate_bps"
	GovParamFutureRefereeDiscountBPS = "future_referee_discount_bps"

	                                       
	GovParamFutureDefaultMaxLeverage             = "future_default_max_leverage"
	GovParamFutureDefaultMaintenanceMarginRateBP = "future_default_maintenance_margin_rate_bps"
	GovParamFutureFundingIntervalBlocks          = "future_funding_interval_blocks"
	GovParamFutureMaxFundingRateBPS              = "future_max_funding_rate_bps"

	                     
	GovParamMinRuntimeFeeRaw = "min_runtime_fee_raw"

	                  
	GovParamRentExemptMinRaw     = "rent_exempt_min_raw"
	GovParamRentPerBlockRaw      = "rent_per_block_raw"
	GovParamRentActivationFeeRaw = "rent_activation_fee_raw"

	                          
	GovParamRechargeDepthKBTC  = "recharge_evidence_depth_k.btc"
	GovParamRechargeDepthKETH  = "recharge_evidence_depth_k.eth"
	GovParamRechargeDepthKBNB  = "recharge_evidence_depth_k.bnb"
	GovParamRechargeDepthKBase = "recharge_evidence_depth_k.base"
	GovParamRechargeDepthKArb  = "recharge_evidence_depth_k.arb"
	GovParamRechargeDepthKTRX  = "recharge_evidence_depth_k.trx"

	                                     
	GovParamBTCWithdrawFeeRateSatPerVB = "btc_withdraw_fee_rate_sat_per_vb"
	GovParamMinBTCRechargeSats         = "min_btc_recharge_sats"

	                                
	GovParamMinWitnessRechargeFeeRaw   = "min_witness_recharge_fee_raw"
	GovParamRequesterBondRaw           = "requester_bond_raw"
	GovParamMinChallengeContribution   = "min_challenge_contribution_raw"
	GovParamWitnessCaseBondRaw         = "witness_case_bond_raw"
	GovParamWitnessMinStakeRaw         = "witness_min_stake_raw"
)

                                                                              
const (
	DefaultMinRuntimeFeeRaw uint64 = 1000

	DefaultRentExemptMinRawUint64     uint64 = 1_000_000_000
	DefaultRentPerBlockRawUint64      uint64 = 100
	DefaultRentActivationFeeRawUint64 uint64 = 1_000_000

	DefaultFutureTakerFeeBPS        uint64 = 5
	DefaultFutureMakerFeeBPS        uint64 = 0
	DefaultFutureMakerRebateBPS     uint64 = 3
	DefaultFutureReferrerRebateBPS  uint64 = 2000
	DefaultFutureRefereeDiscountBPS uint64 = 1000

	DefaultFutureMaxLeverage              uint64 = 100
	DefaultFutureMaintenanceMarginRateBPS uint64 = 50
	DefaultFutureFundingIntervalBlocks    uint64 = 10
	DefaultFutureMaxFundingRateBPS        uint64 = 75

	DefaultBTCWithdrawFeeRateSatPerVB uint64 = 25
	DefaultWitnessMinStakeRawUint64   uint64 = 3_200_000_000         
)

                                                                            
type GovParamKV struct {
	Key   string
	Value uint64
}

                                                         
type GovParamBounds struct {
	Min uint64
	Max uint64
}

                                                                                                  
type EffectiveGovParams struct {
	SpotNoFillOrderTTLBlocks   uint64
	FutureNoFillOrderTTLBlocks uint64

	SpotTakerFeeBPS    uint64
	SpotMakerFeeBPS    uint64
	SpotMakerRebateBPS uint64
	SpotProposerFeeBPS uint64

	FutureTakerFeeBPS        uint64
	FutureMakerFeeBPS        uint64
	FutureMakerRebateBPS     uint64
	FutureReferrerRebateBPS  uint64
	FutureRefereeDiscountBPS uint64

	FutureDefaultMaxLeverage              uint64
	FutureDefaultMaintenanceMarginRateBPS uint64
	FutureFundingIntervalBlocks           uint64
	FutureMaxFundingRateBPS               uint64

	MinRuntimeFeeRaw uint64

	RentExemptMinRaw     uint64
	RentPerBlockRaw      uint64
	RentActivationFeeRaw uint64

	RechargeDepthKBTC  uint64
	RechargeDepthKETH  uint64
	RechargeDepthKBNB  uint64
	RechargeDepthKBase uint64
	RechargeDepthKArb  uint64
	RechargeDepthKTRX  uint64

	BTCWithdrawFeeRateSatPerVB uint64
	MinBTCRechargeSats         uint64

	MinWitnessRechargeFeeRaw   uint64
	RequesterBondRaw           uint64
	MinChallengeContribution   uint64
	WitnessCaseBondRaw         uint64
	WitnessMinStakeRaw         uint64
}

var govParamBoundsMap = map[string]GovParamBounds{
	GovParamSpotNoFillOrderTTLBlocks:             {Min: 100, Max: 2_592_000},
	GovParamFutureNoFillOrderTTLBlocks:           {Min: 100, Max: 2_592_000},
	GovParamSpotTakerFeeBPS:                      {Min: 0, Max: 100},
	GovParamSpotMakerFeeBPS:                      {Min: 0, Max: 100},
	GovParamSpotMakerRebateBPS:                   {Min: 0, Max: 100},
	GovParamSpotProposerFeeBPS:                   {Min: 0, Max: 100},
	GovParamFutureTakerFeeBPS:                    {Min: 0, Max: 100},
	GovParamFutureMakerFeeBPS:                    {Min: 0, Max: 100},
	GovParamFutureMakerRebateBPS:                 {Min: 0, Max: 100},
	GovParamFutureReferrerRebateBPS:              {Min: 0, Max: 5000},
	GovParamFutureRefereeDiscountBPS:             {Min: 0, Max: 5000},
	GovParamFutureDefaultMaxLeverage:             {Min: 1, Max: 100},
	GovParamFutureDefaultMaintenanceMarginRateBP: {Min: 25, Max: 2500},
	GovParamFutureFundingIntervalBlocks:          {Min: 10, Max: 17280},
	GovParamFutureMaxFundingRateBPS:              {Min: 1, Max: 1000},
	GovParamMinRuntimeFeeRaw:                     {Min: 100, Max: 100_000_000},
	GovParamRentExemptMinRaw:                     {Min: 100_000_000, Max: 100_000_000_000},
	GovParamRentPerBlockRaw:                      {Min: 1, Max: 100_000},
	GovParamRentActivationFeeRaw:                 {Min: 0, Max: 100_000_000},
	GovParamRechargeDepthKBTC:                    {Min: 1, Max: 144},
	GovParamRechargeDepthKETH:                    {Min: 1, Max: 256},
	GovParamRechargeDepthKBNB:                    {Min: 1, Max: 256},
	GovParamRechargeDepthKBase:                   {Min: 1, Max: 512},
	GovParamRechargeDepthKArb:                    {Min: 1, Max: 512},
	GovParamRechargeDepthKTRX:                    {Min: 1, Max: 256},
	GovParamBTCWithdrawFeeRateSatPerVB:           {Min: 1, Max: 500},
	GovParamMinBTCRechargeSats:                   {Min: 10_000, Max: 10_000_000},
	GovParamMinWitnessRechargeFeeRaw:             {Min: 0, Max: 1_000_000_000},
	GovParamRequesterBondRaw:                     {Min: 100_000_000, Max: 100_000_000_000},
	GovParamMinChallengeContribution:             {Min: 100_000_000, Max: 100_000_000_000},
	GovParamWitnessCaseBondRaw:                   {Min: 100_000_000, Max: 100_000_000_000},
	GovParamWitnessMinStakeRaw:                   {Min: 1_000_000_000, Max: 1_000_000_000_000},
}

var sortedGovParamKeys []string

func init() {
	sortedGovParamKeys = make([]string, 0, len(govParamBoundsMap))
	for k := range govParamBoundsMap {
		sortedGovParamKeys = append(sortedGovParamKeys, k)
	}
	sort.Strings(sortedGovParamKeys)
}

                                                                               
func GovParamKeys() []string {
	out := make([]string, len(sortedGovParamKeys))
	copy(out, sortedGovParamKeys)
	return out
}

                                                               
func GovParamBoundsFor(key string) (GovParamBounds, bool) {
	b, ok := govParamBoundsMap[key]
	return b, ok
}

                                                                      
func IsValidGovParamKey(key string) bool {
	_, ok := govParamBoundsMap[key]
	return ok
}

                                                                                                                         
func ParseStrictUint64Decimal(raw string) (uint64, error) {
	if len(raw) == 0 || len(raw) > 20 {
		return 0, fmt.Errorf("invalid unsigned decimal %q", raw)
	}
	if len(raw) > 1 && raw[0] == '0' {
		return 0, fmt.Errorf("leading zero not allowed in %q", raw)
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, fmt.Errorf("non-digit in %q", raw)
		}
	}
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("uint64 overflow in %q: %w", raw, err)
	}
	return v, nil
}

                                                                                             
func DefaultEffectiveGovParams(chainID, height uint64) EffectiveGovParams {
	ttl := NoFillOrderTTLBlocksAt(chainID, height)
	return EffectiveGovParams{
		SpotNoFillOrderTTLBlocks:              ttl,
		FutureNoFillOrderTTLBlocks:            ttl,
		SpotTakerFeeBPS:                       SpotTakerFeeBPS,
		SpotMakerFeeBPS:                       SpotMakerFeeBPS,
		SpotMakerRebateBPS:                    SpotMakerRebateBPS,
		SpotProposerFeeBPS:                    SpotProposerFeeBPS,
		FutureTakerFeeBPS:                     DefaultFutureTakerFeeBPS,
		FutureMakerFeeBPS:                     DefaultFutureMakerFeeBPS,
		FutureMakerRebateBPS:                  DefaultFutureMakerRebateBPS,
		FutureReferrerRebateBPS:               DefaultFutureReferrerRebateBPS,
		FutureRefereeDiscountBPS:              DefaultFutureRefereeDiscountBPS,
		FutureDefaultMaxLeverage:              DefaultFutureMaxLeverage,
		FutureDefaultMaintenanceMarginRateBPS: DefaultFutureMaintenanceMarginRateBPS,
		FutureFundingIntervalBlocks:           DefaultFutureFundingIntervalBlocks,
		FutureMaxFundingRateBPS:               DefaultFutureMaxFundingRateBPS,
		MinRuntimeFeeRaw:                      DefaultMinRuntimeFeeRaw,
		RentExemptMinRaw:                      DefaultRentExemptMinRawUint64,
		RentPerBlockRaw:                       DefaultRentPerBlockRawUint64,
		RentActivationFeeRaw:                  DefaultRentActivationFeeRawUint64,
		RechargeDepthKBTC:                     RechargeEvidenceDepthKAt(chainID, height, "btc"),
		RechargeDepthKETH:                     RechargeEvidenceDepthKAt(chainID, height, "eth"),
		RechargeDepthKBNB:                     RechargeEvidenceDepthKAt(chainID, height, "bnb"),
		RechargeDepthKBase:                    RechargeEvidenceDepthKAt(chainID, height, "base"),
		RechargeDepthKArb:                     RechargeEvidenceDepthKAt(chainID, height, "arb"),
		RechargeDepthKTRX:                     RechargeEvidenceDepthKAt(chainID, height, "trx"),
		BTCWithdrawFeeRateSatPerVB:            DefaultBTCWithdrawFeeRateSatPerVB,
		MinBTCRechargeSats:                    MinBTCRechargeSats,
		MinWitnessRechargeFeeRaw:              uint64(MinWitnessRechargeFeeRaw),
		RequesterBondRaw:                      uint64(RequesterBondRaw),
		MinChallengeContribution:              uint64(MinChallengeContributionRaw),
		WitnessCaseBondRaw:                    uint64(WitnessCaseBondRaw),
		WitnessMinStakeRaw:                    DefaultWitnessMinStakeRawUint64,
	}
}

                                                             
func (p EffectiveGovParams) Get(key string) (uint64, bool) {
	switch key {
	case GovParamSpotNoFillOrderTTLBlocks:
		return p.SpotNoFillOrderTTLBlocks, true
	case GovParamFutureNoFillOrderTTLBlocks:
		return p.FutureNoFillOrderTTLBlocks, true
	case GovParamSpotTakerFeeBPS:
		return p.SpotTakerFeeBPS, true
	case GovParamSpotMakerFeeBPS:
		return p.SpotMakerFeeBPS, true
	case GovParamSpotMakerRebateBPS:
		return p.SpotMakerRebateBPS, true
	case GovParamSpotProposerFeeBPS:
		return p.SpotProposerFeeBPS, true
	case GovParamFutureTakerFeeBPS:
		return p.FutureTakerFeeBPS, true
	case GovParamFutureMakerFeeBPS:
		return p.FutureMakerFeeBPS, true
	case GovParamFutureMakerRebateBPS:
		return p.FutureMakerRebateBPS, true
	case GovParamFutureReferrerRebateBPS:
		return p.FutureReferrerRebateBPS, true
	case GovParamFutureRefereeDiscountBPS:
		return p.FutureRefereeDiscountBPS, true
	case GovParamFutureDefaultMaxLeverage:
		return p.FutureDefaultMaxLeverage, true
	case GovParamFutureDefaultMaintenanceMarginRateBP:
		return p.FutureDefaultMaintenanceMarginRateBPS, true
	case GovParamFutureFundingIntervalBlocks:
		return p.FutureFundingIntervalBlocks, true
	case GovParamFutureMaxFundingRateBPS:
		return p.FutureMaxFundingRateBPS, true
	case GovParamMinRuntimeFeeRaw:
		return p.MinRuntimeFeeRaw, true
	case GovParamRentExemptMinRaw:
		return p.RentExemptMinRaw, true
	case GovParamRentPerBlockRaw:
		return p.RentPerBlockRaw, true
	case GovParamRentActivationFeeRaw:
		return p.RentActivationFeeRaw, true
	case GovParamRechargeDepthKBTC:
		return p.RechargeDepthKBTC, true
	case GovParamRechargeDepthKETH:
		return p.RechargeDepthKETH, true
	case GovParamRechargeDepthKBNB:
		return p.RechargeDepthKBNB, true
	case GovParamRechargeDepthKBase:
		return p.RechargeDepthKBase, true
	case GovParamRechargeDepthKArb:
		return p.RechargeDepthKArb, true
	case GovParamRechargeDepthKTRX:
		return p.RechargeDepthKTRX, true
	case GovParamBTCWithdrawFeeRateSatPerVB:
		return p.BTCWithdrawFeeRateSatPerVB, true
	case GovParamMinBTCRechargeSats:
		return p.MinBTCRechargeSats, true
	case GovParamMinWitnessRechargeFeeRaw:
		return p.MinWitnessRechargeFeeRaw, true
	case GovParamRequesterBondRaw:
		return p.RequesterBondRaw, true
	case GovParamMinChallengeContribution:
		return p.MinChallengeContribution, true
	case GovParamWitnessCaseBondRaw:
		return p.WitnessCaseBondRaw, true
	case GovParamWitnessMinStakeRaw:
		return p.WitnessMinStakeRaw, true
	default:
		return 0, false
	}
}

                                                                                                              
func (p EffectiveGovParams) RechargeDepthForChain(chain string) uint64 {
	switch chain {
	case "btc":
		return p.RechargeDepthKBTC
	case "eth":
		return p.RechargeDepthKETH
	case "bnb":
		return p.RechargeDepthKBNB
	case "base":
		return p.RechargeDepthKBase
	case "arb":
		return p.RechargeDepthKArb
	case "trx":
		return p.RechargeDepthKTRX
	default:
		return 0
	}
}

func (p *EffectiveGovParams) set(key string, val uint64) error {
	switch key {
	case GovParamSpotNoFillOrderTTLBlocks:
		p.SpotNoFillOrderTTLBlocks = val
	case GovParamFutureNoFillOrderTTLBlocks:
		p.FutureNoFillOrderTTLBlocks = val
	case GovParamSpotTakerFeeBPS:
		p.SpotTakerFeeBPS = val
	case GovParamSpotMakerFeeBPS:
		p.SpotMakerFeeBPS = val
	case GovParamSpotMakerRebateBPS:
		p.SpotMakerRebateBPS = val
	case GovParamSpotProposerFeeBPS:
		p.SpotProposerFeeBPS = val
	case GovParamFutureTakerFeeBPS:
		p.FutureTakerFeeBPS = val
	case GovParamFutureMakerFeeBPS:
		p.FutureMakerFeeBPS = val
	case GovParamFutureMakerRebateBPS:
		p.FutureMakerRebateBPS = val
	case GovParamFutureReferrerRebateBPS:
		p.FutureReferrerRebateBPS = val
	case GovParamFutureRefereeDiscountBPS:
		p.FutureRefereeDiscountBPS = val
	case GovParamFutureDefaultMaxLeverage:
		p.FutureDefaultMaxLeverage = val
	case GovParamFutureDefaultMaintenanceMarginRateBP:
		p.FutureDefaultMaintenanceMarginRateBPS = val
	case GovParamFutureFundingIntervalBlocks:
		p.FutureFundingIntervalBlocks = val
	case GovParamFutureMaxFundingRateBPS:
		p.FutureMaxFundingRateBPS = val
	case GovParamMinRuntimeFeeRaw:
		p.MinRuntimeFeeRaw = val
	case GovParamRentExemptMinRaw:
		p.RentExemptMinRaw = val
	case GovParamRentPerBlockRaw:
		p.RentPerBlockRaw = val
	case GovParamRentActivationFeeRaw:
		p.RentActivationFeeRaw = val
	case GovParamRechargeDepthKBTC:
		p.RechargeDepthKBTC = val
	case GovParamRechargeDepthKETH:
		p.RechargeDepthKETH = val
	case GovParamRechargeDepthKBNB:
		p.RechargeDepthKBNB = val
	case GovParamRechargeDepthKBase:
		p.RechargeDepthKBase = val
	case GovParamRechargeDepthKArb:
		p.RechargeDepthKArb = val
	case GovParamRechargeDepthKTRX:
		p.RechargeDepthKTRX = val
	case GovParamBTCWithdrawFeeRateSatPerVB:
		p.BTCWithdrawFeeRateSatPerVB = val
	case GovParamMinBTCRechargeSats:
		p.MinBTCRechargeSats = val
	case GovParamMinWitnessRechargeFeeRaw:
		p.MinWitnessRechargeFeeRaw = val
	case GovParamRequesterBondRaw:
		p.RequesterBondRaw = val
	case GovParamMinChallengeContribution:
		p.MinChallengeContribution = val
	case GovParamWitnessCaseBondRaw:
		p.WitnessCaseBondRaw = val
	case GovParamWitnessMinStakeRaw:
		p.WitnessMinStakeRaw = val
	default:
		return fmt.Errorf("unknown governance parameter key %q", key)
	}
	return nil
}

                                                                                               
func ValidateGovParamSingle(key string, val uint64) error {
	b, ok := govParamBoundsMap[key]
	if !ok {
		return fmt.Errorf("governance parameter %q is not allowed", key)
	}
	if val < b.Min || val > b.Max {
		return fmt.Errorf("governance parameter %q=%d outside [%d, %d]", key, val, b.Min, b.Max)
	}
	return nil
}

                                                                                                 
func ValidateEffectiveGovParams(p EffectiveGovParams) error {
	for _, key := range sortedGovParamKeys {
		v, _ := p.Get(key)
		if err := ValidateGovParamSingle(key, v); err != nil {
			return err
		}
	}
	                              
	if p.SpotMakerRebateBPS+p.SpotProposerFeeBPS != p.SpotTakerFeeBPS {
		return fmt.Errorf("spot fee split mismatch: maker_rebate(%d)+proposer(%d) != taker(%d)",
			p.SpotMakerRebateBPS, p.SpotProposerFeeBPS, p.SpotTakerFeeBPS)
	}
	if p.SpotMakerFeeBPS != 0 && p.SpotMakerRebateBPS != 0 {
		return fmt.Errorf("spot maker_fee(%d) and maker_rebate(%d) cannot both be nonzero",
			p.SpotMakerFeeBPS, p.SpotMakerRebateBPS)
	}
	                                                                                      
	if p.FutureMakerFeeBPS != 0 && p.FutureMakerRebateBPS != 0 {
		return fmt.Errorf("future maker_fee(%d) and maker_rebate(%d) cannot both be nonzero",
			p.FutureMakerFeeBPS, p.FutureMakerRebateBPS)
	}
	if p.FutureRefereeDiscountBPS+p.FutureReferrerRebateBPS > SpotFeeBPSDenominator {
		return fmt.Errorf("future discount(%d)+referrer_rebate(%d) exceeds %d",
			p.FutureRefereeDiscountBPS, p.FutureReferrerRebateBPS, SpotFeeBPSDenominator)
	}
	if p.FutureMakerRebateBPS > 0 {
		if p.FutureTakerFeeBPS == 0 {
			return fmt.Errorf("future maker_rebate(%d) requires positive taker_fee", p.FutureMakerRebateBPS)
		}
		lhs := new(big.Int).Mul(new(big.Int).SetUint64(p.FutureMakerRebateBPS), big.NewInt(SpotFeeBPSDenominator))
		rhs := new(big.Int).Mul(
			new(big.Int).SetUint64(p.FutureTakerFeeBPS),
			new(big.Int).SetUint64(SpotFeeBPSDenominator-p.FutureRefereeDiscountBPS-p.FutureReferrerRebateBPS),
		)
		if lhs.Cmp(rhs) > 0 {
			return fmt.Errorf("future maker_rebate(%d) exceeds remaining taker fee after referral", p.FutureMakerRebateBPS)
		}
	}
	                                                                          
	if p.FutureDefaultMaxLeverage*p.FutureDefaultMaintenanceMarginRateBPS > 5000 {
		return fmt.Errorf("future max_leverage(%d)*mm_rate_bps(%d) exceeds 5000",
			p.FutureDefaultMaxLeverage, p.FutureDefaultMaintenanceMarginRateBPS)
	}
	                              
	if p.RentActivationFeeRaw >= p.RentExemptMinRaw {
		return fmt.Errorf("rent activation_fee(%d) must be < exempt_min(%d)",
			p.RentActivationFeeRaw, p.RentExemptMinRaw)
	}
	if p.RentPerBlockRaw > p.RentExemptMinRaw/100 {
		return fmt.Errorf("rent per_block(%d)*100 exceeds exempt_min(%d)",
			p.RentPerBlockRaw, p.RentExemptMinRaw)
	}
	                        
	if p.WitnessMinStakeRaw < p.WitnessCaseBondRaw {
		return fmt.Errorf("witness min_stake(%d) must be >= case_bond(%d)",
			p.WitnessMinStakeRaw, p.WitnessCaseBondRaw)
	}
	return nil
}

                                                                                                                                      
func MergeAndValidateGovParams(chainID, height uint64, currentOverrides, changes []GovParamKV) (EffectiveGovParams, []GovParamKV, error) {
	if len(changes) == 0 || len(changes) > GovMaxChangesPerProposal {
		return EffectiveGovParams{}, nil, fmt.Errorf("invalid governance changes count %d", len(changes))
	}
	merged := make(map[string]uint64, len(currentOverrides)+len(changes))
	for _, kv := range currentOverrides {
		if err := ValidateGovParamSingle(kv.Key, kv.Value); err != nil {
			return EffectiveGovParams{}, nil, fmt.Errorf("invalid stored override %s: %w", kv.Key, err)
		}
		merged[kv.Key] = kv.Value
	}
	seenChange := make(map[string]struct{}, len(changes))
	for _, ch := range changes {
		if _, dup := seenChange[ch.Key]; dup {
			return EffectiveGovParams{}, nil, fmt.Errorf("duplicate governance parameter key %q", ch.Key)
		}
		seenChange[ch.Key] = struct{}{}
		if err := ValidateGovParamSingle(ch.Key, ch.Value); err != nil {
			return EffectiveGovParams{}, nil, err
		}
		merged[ch.Key] = ch.Value
	}
	eff := DefaultEffectiveGovParams(chainID, height)
	out := make([]GovParamKV, 0, len(merged))
	for k, v := range merged {
		if err := eff.set(k, v); err != nil {
			return EffectiveGovParams{}, nil, err
		}
		out = append(out, GovParamKV{Key: k, Value: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	if err := ValidateEffectiveGovParams(eff); err != nil {
		return EffectiveGovParams{}, nil, err
	}
	return eff, out, nil
}

                                                                                                    
func ApplyGovOverrides(chainID, height uint64, overrides []GovParamKV) (EffectiveGovParams, error) {
	eff := DefaultEffectiveGovParams(chainID, height)
	for _, kv := range overrides {
		if err := ValidateGovParamSingle(kv.Key, kv.Value); err != nil {
			return EffectiveGovParams{}, err
		}
		if err := eff.set(kv.Key, kv.Value); err != nil {
			return EffectiveGovParams{}, err
		}
	}
	if err := ValidateEffectiveGovParams(eff); err != nil {
		return EffectiveGovParams{}, err
	}
	return eff, nil
}
