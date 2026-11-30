package main

import "testing"

func TestExplorerKLineCacheCountUsesBoundedTiers(t *testing.T) {
	tests := []struct {
		count int
		want  int
	}{
		{count: 1, want: 1},
		{count: 2, want: 2},
		{count: 3, want: 4},
		{count: 1000, want: 1024},
		{count: 4096, want: 4096},
		{count: 4097, want: 5000},
		{count: 5000, want: 5000},
		{count: 99999, want: 5000},
		{count: 0, want: 1024},
	}
	for _, tt := range tests {
		if got := explorerKLineCacheCount(tt.count); got != tt.want {
			t.Fatalf("cache count for %d = %d, want %d", tt.count, got, tt.want)
		}
	}
}

func TestExplorerKLineTradeBudgetScalesWithCount(t *testing.T) {
	tests := []struct {
		count int
		want  int
	}{
		{count: 1, want: explorerKLineMinTradeLimit},
		{count: 25, want: explorerKLineMinTradeLimit},
		{count: 26, want: 260},
		{count: 300, want: 3000},
		{count: 1024, want: explorerKLineMaxTradeLimit},
		{count: 5000, want: explorerKLineMaxTradeLimit},
		{count: 99999, want: explorerKLineMaxTradeLimit},
	}
	for _, tt := range tests {
		if got := explorerKLineTradeBudget(tt.count); got != tt.want {
			t.Fatalf("trade budget for %d = %d, want %d", tt.count, got, tt.want)
		}
	}
}

func TestBuildExplorerKLinesPreservesEarliestObservedAt(t *testing.T) {
	resp := buildExplorerKLines(explorerKLineMarketSpot, "FB_ETH.USDT", []TradeRecord{
		{ID: "t3", Height: 3, Time: "1970-01-01T00:00:03Z", ObservedAt: 1732350007000, Price: "120", Amount: "1"},
		{ID: "t1", Height: 1, Time: "1970-01-01T00:00:01Z", ObservedAt: 0, Price: "100", Amount: "1"},
		{ID: "t2", Height: 2, Time: "1970-01-01T00:00:02Z", ObservedAt: 1732350002000, Price: "110", Amount: "1"},
		{ID: "t6", Height: 6, Time: "1970-01-01T00:00:06Z", ObservedAt: 0, Price: "130", Amount: "1"},
	}, 10, []uint64{1, 5})
	b1 := resp.Buckets["1"]
	if len(b1) != 4 || b1[0].StartTimeMs != 0 || b1[1].StartTimeMs != 1732350002000 || b1[2].StartTimeMs != 1732350007000 || b1[3].StartTimeMs != 0 {
		t.Fatalf("bucket 1 StartTimeMs mismatch: %+v", b1)
	}
	b5 := resp.Buckets["5"]
	if len(b5) != 2 || b5[0].StartTimeMs != 1732350002000 || b5[1].StartTimeMs != 0 {
		t.Fatalf("bucket 5 StartTimeMs mismatch: %+v", b5)
	}
}
