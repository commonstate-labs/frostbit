package protocol

import (
	"math"
	"math/big"
	"testing"
)

func TestGovActivationAndTiming(t *testing.T) {
	if ProductionGovActivationHeight <= ProductionNoFillOrderTTLActivationHeight {
		t.Fatalf("gov activation %d must be > order ttl activation %d", ProductionGovActivationHeight, ProductionNoFillOrderTTLActivationHeight)
	}
	if GovActive(ProductionChainID, ProductionGovActivationHeight-1) {
		t.Fatal("mainnet should not activate before H_gov")
	}
	if !GovActive(ProductionChainID, ProductionGovActivationHeight) {
		t.Fatal("mainnet should activate at H_gov")
	}
	if !GovActive(Local20ChainID, 1) || GovActive(Local20ChainID, 0) {
		t.Fatal("local20 activation mismatch")
	}
	for _, cid := range []uint64{0, 1, 51520, 99999} {
		if GovActive(cid, 1) || GovActive(cid, 1_000_000) {
			t.Fatalf("chain %d should not activate", cid)
		}
		w, d := GovTimingParams(cid)
		if w != 0 || d != 0 {
			t.Fatalf("chain %d timing=(%d,%d), want (0,0)", cid, w, d)
		}
	}
	pw, pd := GovTimingParams(ProductionChainID)
	if pw != 120960 || pd != 100 {
		t.Fatalf("prod timing=(%d,%d), want (120960,100)", pw, pd)
	}
	lw, ld := GovTimingParams(Local20ChainID)
	if lw != 50 || ld != 5 {
		t.Fatalf("local20 timing=(%d,%d), want (50,5)", lw, ld)
	}
}

func TestGovSupermajorityAndVetoExactBigInt(t *testing.T) {
	cases := []struct {
		total, yes, no string
		pass, veto     bool
	}{
		{"3", "2", "1", false, true},                                                    
		{"3", "3", "0", true, false},              
		{"300", "200", "100", false, true},                                     
		{"300", "201", "99", true, false},                                        
		{"100", "67", "33", true, false},                         
		{"100", "66", "34", false, true},                            
		                                                        
		{"30000000000000000000", "20000000000000000000", "10000000000000000000", false, true},
		{"30000000000000000000", "20000000000000000001", "9999999999999999999", true, false},
		{"0", "0", "0", false, false},
	}
	for _, tc := range cases {
		tot, _ := new(big.Int).SetString(tc.total, 10)
		yes, _ := new(big.Int).SetString(tc.yes, 10)
		no, _ := new(big.Int).SetString(tc.no, 10)
		if got := GovVoteSupermajorityReached(yes, tot); got != tc.pass {
			t.Fatalf("pass(%s/%s)=%v want %v", tc.yes, tc.total, got, tc.pass)
		}
		if got := GovVoteVetoReached(no, tot); got != tc.veto {
			t.Fatalf("veto(%s/%s)=%v want %v", tc.no, tc.total, got, tc.veto)
		}
	}
}

func TestGovParamsValidationAndCoupledGuards(t *testing.T) {
	if len(GovParamKeys()) != 32 {
		t.Fatalf("unexpected governed key count=%d", len(GovParamKeys()))
	}
	for _, cid := range []uint64{ProductionChainID, Local20ChainID} {
		h := GovActivationHeight(cid)
		def := DefaultEffectiveGovParams(cid, h)
		if err := ValidateEffectiveGovParams(def); err != nil {
			t.Fatalf("default params invalid for chain %d: %v", cid, err)
		}
	}
	                                                        
	prodDef := DefaultEffectiveGovParams(ProductionChainID, ProductionGovActivationHeight)
	if prodDef.SpotNoFillOrderTTLBlocks != ProductionNoFillOrderTTLBlocks || prodDef.FutureNoFillOrderTTLBlocks != ProductionNoFillOrderTTLBlocks {
		t.Fatalf("mainnet default TTL mismatch: spot=%d future=%d", prodDef.SpotNoFillOrderTTLBlocks, prodDef.FutureNoFillOrderTTLBlocks)
	}
	if prodDef.RechargeDepthKETH != 1 || prodDef.RechargeDepthKBase != 64 {
		t.Fatalf("mainnet default recharge depth mismatch: eth=%d base=%d", prodDef.RechargeDepthKETH, prodDef.RechargeDepthKBase)
	}

	                   
	badCases := []struct {
		name    string
		changes []GovParamKV
	}{
		{"unknown-key", []GovParamKV{{Key: "block_reward", Value: 1}}},
		{"duplicate-key", []GovParamKV{{Key: GovParamMinRuntimeFeeRaw, Value: 2000}, {Key: GovParamMinRuntimeFeeRaw, Value: 3000}}},
		{"spot-split-mismatch", []GovParamKV{{Key: GovParamSpotTakerFeeBPS, Value: 10}}},
		{"spot-maker-fee-and-rebate", []GovParamKV{{Key: GovParamSpotMakerFeeBPS, Value: 1}}},
		{"future-rebate-exceeds-remaining", []GovParamKV{{Key: GovParamFutureMakerRebateBPS, Value: 4}}},
		{"future-maker-fee-and-rebate", []GovParamKV{{Key: GovParamFutureMakerFeeBPS, Value: 1}}},
		{"future-lev-mm-overflow", []GovParamKV{{Key: GovParamFutureDefaultMaintenanceMarginRateBP, Value: 51}}},
		{"rent-activation-ge-exempt", []GovParamKV{{Key: GovParamRentExemptMinRaw, Value: 100_000_000}, {Key: GovParamRentActivationFeeRaw, Value: 100_000_000}}},
		{"rent-rate-zero", []GovParamKV{{Key: GovParamRentPerBlockRaw, Value: 0}}},
		{"rent-rate-above-max", []GovParamKV{{Key: GovParamRentPerBlockRaw, Value: 100_001}}},
		{"witness-stake-lt-case-bond", []GovParamKV{{Key: GovParamWitnessCaseBondRaw, Value: 5_000_000_000}}},
	}
	for _, tc := range badCases {
		if _, _, err := MergeAndValidateGovParams(ProductionChainID, ProductionGovActivationHeight, nil, tc.changes); err == nil {
			t.Fatalf("%s: expected validation error", tc.name)
		}
	}

	                                                                            
	eff, merged, err := MergeAndValidateGovParams(ProductionChainID, ProductionGovActivationHeight, nil, []GovParamKV{
		{Key: GovParamSpotTakerFeeBPS, Value: 10},
		{Key: GovParamSpotMakerFeeBPS, Value: 2},
		{Key: GovParamSpotMakerRebateBPS, Value: 0},
		{Key: GovParamSpotProposerFeeBPS, Value: 10},
	})
	if err != nil || eff.SpotMakerFeeBPS != 2 || len(merged) != 4 {
		t.Fatalf("valid spot fee update failed: eff=%+v err=%v", eff, err)
	}

	                         
	for _, bad := range []string{"", "00", "01", "-1", "+1", " 1", "1 ", "18446744073709551616", "abc"} {
		if _, err := ParseStrictUint64Decimal(bad); err == nil {
			t.Fatalf("ParseStrictUint64Decimal(%q) should fail", bad)
		}
	}
	if v, err := ParseStrictUint64Decimal("0"); err != nil || v != 0 {
		t.Fatalf("0 parse failed: %d %v", v, err)
	}
	if v, err := ParseStrictUint64Decimal("18446744073709551615"); err != nil || v != math.MaxUint64 {
		t.Fatalf("MaxUint64 parse failed: %d %v", v, err)
	}
}
