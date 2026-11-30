package protocol

import (
	"math/big"
	"testing"
)

func TestSpotTradingFeeRoundsDownPerFill(t *testing.T) {
	for _, tc := range []struct {
		gross, fee int64
		maker      bool
	}{
		{gross: 1999, fee: 0},
		{gross: 2000, fee: 1},
		{gross: 2500, fee: 1},
		{gross: 4999, fee: 0, maker: true},
		{gross: 5000, fee: 0, maker: true},
		{gross: 10_000, fee: 5},
		{gross: 10_000, fee: 0, maker: true},
	} {
		amount := big.NewInt(tc.gross)
		if got := SpotTradingFee(amount, amount, tc.maker); got.Int64() != tc.fee {
			t.Fatalf("gross=%d maker=%t fee=%s want=%d", tc.gross, tc.maker, got, tc.fee)
		}
	}
}

func TestSplitSpotTakerFeeInvariants(t *testing.T) {
	for _, tc := range []struct {
		gross, taker, maker, proposer int64
	}{
		{0, 0, 0, 0},
		{1, 0, 0, 0},
		{1999, 0, 0, 0},
		{2000, 1, 0, 1},
		{2500, 1, 0, 1},
		{4999, 2, 1, 1},
		{5000, 2, 1, 1},
		{10_000, 5, 4, 1},
		{1_000_000_000_000_000_000, 500_000_000_000_000, 400_000_000_000_000, 100_000_000_000_000},
	} {
		var taker, maker, proposer big.Int
		SplitSpotTakerFee(&taker, &maker, &proposer, big.NewInt(tc.gross))
		if taker.Int64() != tc.taker || maker.Int64() != tc.maker || proposer.Int64() != tc.proposer {
			t.Fatalf("gross=%d got=(%s,%s,%s) want=(%d,%d,%d)", tc.gross, &taker, &maker, &proposer, tc.taker, tc.maker, tc.proposer)
		}
		if new(big.Int).Add(&maker, &proposer).Cmp(&taker) != 0 {
			t.Fatalf("gross=%d zero-sum violated", tc.gross)
		}
		if (taker.Sign() > 0) != (proposer.Sign() > 0) {
			t.Fatalf("gross=%d taker>0 iff proposer>0 violated", tc.gross)
		}
	}
}
