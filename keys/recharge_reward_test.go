package keys

import "testing"

func TestRechargeRewardOwnerIsPrunableQueryHistory(t *testing.T) {
	first := KeyRechargeRewardOwner("0xf1b000000000000000000000000000000000000a", "request-1")
	second := KeyRechargeRewardOwner("0xf1b000000000000000000000000000000000000a", "request-2")
	if first == second || first == KeyRechargeRewardOwner("0xf1b0000000000000000000000000000000000009", "request-1") {
		t.Fatal("owner and request must both distinguish reward attributions")
	}
	if prefix := KeyRechargeRewardOwnerPrefix("0xf1b000000000000000000000000000000000000a"); first[:len(prefix)] != prefix || second[:len(prefix)] != prefix {
		t.Fatal("owner prefix must enumerate its reward attributions")
	}
	if IsStatefulKey(first) || StorageClassForKey(first) != StorageQuery || !IsPrunableQueryHistoryKey(first) {
		t.Fatalf("reward attribution must be prunable query history outside consensus state: %s", first)
	}
}
