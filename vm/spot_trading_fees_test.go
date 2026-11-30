package vm

import (
	"dex/assetid"
	"dex/pb"
	"math/big"
	"strings"
	"testing"
)

func TestSpotTradingFeePayoutRejectsBalanceOverflow(t *testing.T) {
	sv := newMemoryStateView(nil)
	SetBalance(sv, "proposer", assetid.FB, &pb.TokenBalance{Balance: MaxUint256.String()})
	totals := spotFeeTotals{assetid.FB: big.NewInt(1)}
	if err := totals.pay(sv, "proposer", "proposer", 10); err == nil || !strings.Contains(err.Error(), "credit spot trading fees") {
		t.Fatalf("expected checked payout overflow, got %v", err)
	}
	if got := GetBalance(sv, "proposer", assetid.FB).Balance; got != MaxUint256.String() {
		t.Fatalf("overflow changed proposer balance to %s", got)
	}
}
