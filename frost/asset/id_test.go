package asset

import (
	"strings"
	"testing"

	"dex/assetid"

	"github.com/btcsuite/btcd/btcutil/base58"
)

func TestResolveNativeCoins(t *testing.T) {
	for name, want := range map[string]string{"btc": assetid.BTC, "ETH": assetid.ETH, "bsc": assetid.BNB,
		"BASE": assetid.BASE, "Arbitrum-One": assetid.ARB, "trx": assetid.TRX} {
		got, err := Resolve(name, "")
		if err != nil || got.ID != want || got.Contract != "" || assetid.ValidIssued(got.ID) {
			t.Fatalf("native %s: %+v, err=%v want=%s", name, got, err, want)
		}
	}
}

func TestResolveContractIdentity(t *testing.T) {
	const ethUSDT = "0xdAC17F958D2ee523a2206206994597C13D831ec7"
	const tronUSDT = "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t"
	for _, tc := range []struct{ chain, contract, canonical, want string }{
		{"eth", strings.ToLower(ethUSDT), ethUSDT, assetid.ETHUSDT},
		{"ETH", ethUSDT, ethUSDT, assetid.ETHUSDT},
		{"bsc", ethUSDT, ethUSDT, "0x000000000000000000000038dac17f958d2ee523a2206206994597c13d831ec7"},
		{"base", ethUSDT, ethUSDT, "0x000000000000000000002105dac17f958d2ee523a2206206994597c13d831ec7"},
		{"arb", ethUSDT, ethUSDT, "0x00000000000000000000a4b1dac17f958d2ee523a2206206994597c13d831ec7"},
		{"trx", tronUSDT, tronUSDT, assetid.TRXUSDT},
	} {
		got, err := Resolve(tc.chain, tc.contract)
		if err != nil || got.ID != tc.want || got.Contract != tc.canonical || assetid.ValidIssued(got.ID) {
			t.Errorf("%s/%s: %+v, err=%v want=%s", tc.chain, tc.contract, got, err, tc.want)
		}
	}
}

func TestResolveRejectsInvalidContracts(t *testing.T) {
	for _, tc := range []struct{ chain, contract string }{
		{"eth", "0x1234"},
		{"eth", "0x" + strings.Repeat("0", 40)},
		{"trx", "T-not-base58check"},
		{"trx", base58.CheckEncode(make([]byte, 20), 0x41)},
		{"trx", base58.CheckEncode(make([]byte, 20), 0x00)},
		{"trx", base58.CheckEncode(make([]byte, 19), 0x41)},
		{"unknown", ""},
		{"btc", "0x1f9840a85d5aF5bf1D1762F925BDADdC4201F984"},
	} {
		if _, err := Resolve(tc.chain, tc.contract); err == nil {
			t.Errorf("expected invalid identity to fail: %+v", tc)
		}
	}
}

func BenchmarkResolveAssetID(b *testing.B) {
	for _, tc := range []struct{ name, chain, contract string }{
		{"native", "btc", ""},
		{"EVM", "eth", "0xdAC17F958D2ee523a2206206994597C13D831ec7"},
		{"TRON", "trx", "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Resolve(tc.chain, tc.contract); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
