package keys

import (
	"fmt"
	"testing"
)

func TestWave2CategoryAndStorageClassIndexParity(t *testing.T) {
	samples := []string{
		"",
		"v",
		"v1",
		"v1_",
		"v2_account_foo",
		"unregistered_prefix_key",
		"v1_unregistered_prefix_key",
		"consensus_meta_height",
		KeyAccount("0x0000000000000000000000000000000000000001"),
		KeyBalance("0x0000000000000000000000000000000000000001", "FB"),
		KeyRentState("0x0000000000000000000000000000000000000001"),
		KeyVMTxFBBalance("tx1"),
		KeyFutureMarketConfig("BTC_USDT"),
		KeyFutureAccountOrderPrefix("0x0000000000000000000000000000000000000001", "BTC_USDT", "open"),
		KeyFuturePositionHistory("pos1"),
		KeyBlockReward(10),
		KeyBlockData("block-1"),
	}
	for _, r := range prefixRegistry {
		samples = append(samples, r.full, r.full+"sample_suffix_123", r.full+"|status:filled|1")
	}
	for _, p := range excludeFromState {
		samples = append(samples, p, p+"excluded_sample")
	}
	for _, p := range storageQueryPrefixes {
		samples = append(samples, p, p+"query_sample")
	}
	for _, p := range storageArchivePrefixes {
		samples = append(samples, p, p+"archive_sample")
	}

	for _, k := range samples {
		if got, want := CategorizeKey(k), categorizeKeyLinear(k); got != want {
			t.Fatalf("CategorizeKey(%q) = %v, linear = %v", k, got, want)
		}
		if got, want := StorageClassForKey(k), storageClassForKeyLinear(k); got != want {
			t.Fatalf("StorageClassForKey(%q) = %v, linear = %v", k, got, want)
		}
	}
}

func TestWave2CategoryAndStorageClassZeroAllocs(t *testing.T) {
	hotKeys := []string{
		KeyBalance("0x0000000000000000000000000000000000000001", "FB"),
		KeyAccount("0x0000000000000000000000000000000000000001"),
		KeyFutureOrderState("order-1"),
		KeyFutureOrderPriceIndex("BTC_USDT", 1, false, "0001", "order-1"),
		KeyFutureTradeRecord("BTC_USDT", 10, "tx-1"),
		KeyUserActivity("0x0000000000000000000000000000000000000001", 10, 1),
		KeyBlockData("block-10"),
		"v1_unregistered_key",
	}
	catAllocs := testing.AllocsPerRun(1000, func() {
		for _, k := range hotKeys {
			_ = CategorizeKey(k)
		}
	})
	if catAllocs != 0 {
		t.Fatalf("CategorizeKey allocated %.2f allocs/run, want 0", catAllocs)
	}
	classAllocs := testing.AllocsPerRun(1000, func() {
		for _, k := range hotKeys {
			_ = StorageClassForKey(k)
		}
	})
	if classAllocs != 0 {
		t.Fatalf("StorageClassForKey allocated %.2f allocs/run, want 0", classAllocs)
	}
	                                                                                   
	if len(categoryIdx.shortRules) != 0 {
		t.Fatalf("unexpected category shortRules fallback: %d", len(categoryIdx.shortRules))
	}
	if len(storageClassIdx.shortRules) != 0 {
		t.Fatalf("unexpected storageClass shortRules fallback: %d", len(storageClassIdx.shortRules))
	}
	_ = fmt.Sprintf("indexed=%d", len(prefixRegistry))
}
