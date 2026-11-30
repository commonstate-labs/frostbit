package protocol

import (
	"strings"
	"testing"
)

func evidenceHash(chain, hexByte string) string {
	raw := strings.Repeat(hexByte, 32)
	if chain == "btc" || chain == "trx" {
		return raw
	}
	return "0x" + raw
}

func TestRechargeEvidenceDepthKTable(t *testing.T) {
	want := map[string]uint64{"btc": 2, "eth": 64, "bnb": 64, "base": 64, "arb": 64, "trx": 20, "": 0, "BTC": 0, "bsc": 0, "doge": 0}
	for chain, k := range want {
		if got := RechargeEvidenceDepthK(chain); got != k {
			t.Errorf("K(%q)=%d want %d", chain, got, k)
		}
	}
}

func TestValidateRechargeEvidenceDepthBoundary(t *testing.T) {
	for _, chain := range []string{"btc", "eth", "bnb", "base", "arb", "trx"} {
		k := RechargeEvidenceDepthK(chain)
		recharge, reference := evidenceHash(chain, "11"), evidenceHash(chain, "22")
		const height = uint64(1_000)
		for _, depth := range []uint64{k - 1, k, k + 1} {
			err := ValidateRechargeEvidence(chain, height, recharge, height+depth-1, reference)
			if (depth >= k) != (err == nil) {
				t.Errorf("%s depth=%d K=%d err=%v", chain, depth, k, err)
			}
		}
		if err := ValidateRechargeEvidence(chain, height, recharge, height-1, reference); err == nil {
			t.Errorf("%s accepted a reference block below the recharge block", chain)
		}
		for name, args := range map[string][4]any{
			"zero recharge height":   {uint64(0), recharge, k - 1, reference},
			"missing recharge hash":  {height, "", height + k, reference},
			"missing reference hash": {height, recharge, height + k, ""},
			"zero reference height":  {height, recharge, uint64(0), reference},
		} {
			if err := ValidateRechargeEvidence(chain, args[0].(uint64), args[1].(string), args[2].(uint64), args[3].(string)); err == nil {
				t.Errorf("%s accepted %s", chain, name)
			}
		}
	}
	if err := ValidateRechargeEvidence("doge", 1, strings.Repeat("11", 32), 100, strings.Repeat("22", 32)); err == nil {
		t.Fatal("unsupported chain accepted")
	}
}

func TestValidateRechargeEvidenceRequiresCanonicalBlockHashes(t *testing.T) {
	for _, chain := range []string{"btc", "eth", "trx", "base"} {
		k := RechargeEvidenceDepthK(chain)
		good := evidenceHash(chain, "ab")
		bad := []string{strings.ToUpper(good), " " + good, good[:len(good)-1], good + "00", strings.Repeat("g", len(good))}
		if chain == "btc" || chain == "trx" {
			bad = append(bad, "0x"+good)
		} else {
			bad = append(bad, strings.TrimPrefix(good, "0x"), "0X"+strings.TrimPrefix(good, "0x"))
		}
		for _, hash := range bad {
			if err := ValidateRechargeEvidence(chain, 10, hash, 10+k, good); err == nil {
				t.Errorf("%s accepted recharge hash %q", chain, hash)
			}
			if err := ValidateRechargeEvidence(chain, 10, good, 10+k, hash); err == nil {
				t.Errorf("%s accepted reference hash %q", chain, hash)
			}
		}
		if err := ValidateRechargeEvidence(chain, 10, good, 10+k, good); err != nil {
			t.Errorf("%s rejected canonical evidence: %v", chain, err)
		}
	}
}

func TestValidateRechargeEvidenceShape(t *testing.T) {
	bare1, bare2 := strings.Repeat("11", 32), strings.Repeat("22", 32)
	pref1, pref2 := "0x"+bare1, "0x"+bare2
	for _, tc := range []struct {
		name      string
		rh, refh  uint64
		rha, reha string
		ok        bool
	}{
		{"bare canonical equal height", 100, 100, bare1, bare2, true},
		{"bare canonical higher ref", 100, 101, bare1, bare2, true},
		{"prefixed canonical higher ref", 100, 163, pref1, pref2, true},
		{"zero recharge height", 0, 100, bare1, bare2, false},
		{"inverted heights", 100, 99, bare1, bare2, false},
		{"missing recharge hash", 100, 101, "", bare2, false},
		{"missing reference hash", 100, 101, bare1, "", false},
		{"mixed prefix bare then 0x", 100, 101, bare1, pref2, false},
		{"mixed prefix 0x then bare", 100, 101, pref1, bare2, false},
		{"uppercase bare", 100, 101, strings.Repeat("AA", 32), bare2, false},
		{"uppercase 0X prefix", 100, 101, "0X" + bare1, pref2, false},
		{"short hash", 100, 101, bare1[:62], bare2, false},
		{"non hex", 100, 101, strings.Repeat("zz", 32), bare2, false},
	} {
		err := ValidateRechargeEvidenceShape(tc.rh, tc.rha, tc.refh, tc.reha)
		if (err == nil) != tc.ok {
			t.Errorf("%s: err=%v want ok=%v", tc.name, err, tc.ok)
		}
	}
}

func TestRechargeEvidenceDepthKAtActivationBoundary(t *testing.T) {
	act := ProductionFinalizedEvidenceDepthHeight
	if act < 2 || FinalizedEvidenceDepthActivationHeight(ProductionChainID) != act {
		t.Fatalf("unexpected production activation height %d", act)
	}
	if FinalizedEvidenceDepthActivationHeight(Local20ChainID) != Local20FinalizedEvidenceDepthHeight {
		t.Fatalf("unexpected local20 activation height")
	}
	if FinalizedEvidenceDepthActivationHeight(0) != 0 || FinalizedEvidenceDepthActivationHeight(99999) != 0 {
		t.Fatalf("unknown/zero chain must remain fail-closed inactive")
	}
	cases := []struct {
		chainID, height uint64
		want            map[string]uint64
	}{
		{0, act, map[string]uint64{"btc": 2, "eth": 64, "bnb": 64, "base": 64, "arb": 64, "trx": 20, "doge": 0}},
		{ProductionChainID, act - 1, map[string]uint64{"btc": 2, "eth": 64, "bnb": 64, "base": 64, "arb": 64, "trx": 20, "doge": 0}},
		{ProductionChainID, act, map[string]uint64{"btc": 2, "eth": 1, "bnb": 1, "base": 64, "arb": 1, "trx": 20, "doge": 0}},
		{Local20ChainID, 0, map[string]uint64{"btc": 2, "eth": 64, "bnb": 64, "base": 64, "arb": 64, "trx": 20, "doge": 0}},
		{Local20ChainID, 1, map[string]uint64{"btc": 2, "eth": 1, "bnb": 1, "base": 64, "arb": 1, "trx": 20, "doge": 0}},
	}
	for _, tc := range cases {
		for chain, want := range tc.want {
			if got := RechargeEvidenceDepthKAt(tc.chainID, tc.height, chain); got != want {
				t.Errorf("KAt(chainID=%d,h=%d,%s)=%d want %d", tc.chainID, tc.height, chain, got, want)
			}
		}
	}
	for _, chain := range []string{"eth", "bnb", "arb"} {
		h1, h2 := evidenceHash(chain, "11"), evidenceHash(chain, "22")
		if err := ValidateRechargeEvidenceAt(ProductionChainID, act-1, chain, 1000, h1, 1000, h2); err == nil {
			t.Errorf("%s accepted depth=1 before activation", chain)
		}
		if err := ValidateRechargeEvidenceAt(ProductionChainID, act-1, chain, 1000, h1, 1062, h2); err == nil {
			t.Errorf("%s accepted depth=63 before activation", chain)
		}
		if err := ValidateRechargeEvidenceAt(ProductionChainID, act-1, chain, 1000, h1, 1063, h2); err != nil {
			t.Errorf("%s rejected depth=64 before activation: %v", chain, err)
		}
		if err := ValidateRechargeEvidenceAt(ProductionChainID, act, chain, 1000, h1, 1000, h2); err != nil {
			t.Errorf("%s rejected depth=1 at activation: %v", chain, err)
		}
		if err := ValidateRechargeEvidenceAt(ProductionChainID, act, chain, 1000, h1, 999, h2); err == nil {
			t.Errorf("%s accepted inverted heights at activation", chain)
		}
		if err := ValidateRechargeEvidenceAt(ProductionChainID, act, chain, 0, h1, 1000, h2); err == nil {
			t.Errorf("%s accepted zero recharge height at activation", chain)
		}
	}
	h1, h2 := evidenceHash("base", "11"), evidenceHash("base", "22")
	if err := ValidateRechargeEvidenceAt(ProductionChainID, act, "base", 1000, h1, 1000, h2); err == nil {
		t.Error("base accepted depth=1 after activation")
	}
	if err := ValidateRechargeEvidenceAt(ProductionChainID, act, "base", 1000, h1, 1062, h2); err == nil {
		t.Error("base accepted depth=63 after activation")
	}
	if err := ValidateRechargeEvidenceAt(ProductionChainID, act, "base", 1000, h1, 1063, h2); err != nil {
		t.Errorf("base rejected depth=64 after activation: %v", err)
	}
}
