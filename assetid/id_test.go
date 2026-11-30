package assetid

import (
	"strings"
	"testing"
)

func TestAssetIDNamespaces(t *testing.T) {
	low := []string{FB, ETH, BTC, BNB, TRX, BASE, ARB}
	for i, id := range low {
		want := "0x" + strings.Repeat("0", 63) + string(byte('1'+i))
		if id != want || !Valid(id) || ValidIssued(id) {
			t.Errorf("fixed slot %d: %s want %s", i+1, id, want)
		}
	}
	for _, id := range []string{ETHUSDT, ETHUSDC, TRXUSDT, BNBUSDT, BNBUSDC, BASEUSDC, ARBUSDT, ARBUSDC, ETHDAI, "0x" + strings.Repeat("0", 16) + strings.Repeat("f", 48)} {
		if !Valid(id) || ValidIssued(id) {
			t.Errorf("invalid reserved domain for %s", id)
		}
	}
	for _, id := range []string{"0x" + strings.Repeat("f", 64), "0x" + strings.Repeat("0", 15) + "1" + strings.Repeat("0", 48)} {
		if !ValidIssued(id) {
			t.Errorf("valid issuance ID rejected: %s", id)
		}
	}
	for _, invalid := range []string{"", "FB", "br_" + strings.Repeat("a", 64), strings.Repeat("1", 64), "0X" + strings.Repeat("1", 64),
		"0x" + strings.Repeat("0", 64), "0x" + strings.Repeat("f", 40), "0x" + strings.Repeat("f", 65),
		"0x" + strings.Repeat("A", 64), FB + " ", "0x" + strings.Repeat("1", 63) + "g"} {
		if Valid(invalid) || ValidIssued(invalid) {
			t.Errorf("invalid ID accepted: %q", invalid)
		}
	}
}
