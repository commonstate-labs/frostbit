package vm

import (
	"strings"
	"testing"

	"dex/pb"
	"dex/queryevents"
)

func TestObserverMarketActivityOnlyCountsDistinctCrossOwnerFillsPerBook(t *testing.T) {
	block := &pb.Block{Header: &pb.BlockHeader{Height: 1}, BlockHash: "B"}
	var receipts []*Receipt
	add := func(tx *pb.AnyTx, status, pair, maker, taker string) {
		block.Body = append(block.Body, tx)
		receipts = append(receipts, &Receipt{TxID: tx.GetTxId(), Status: status, Events: []Event{matchedEvent(pair, taker, maker, "1", "2")}})
	}
	add(spotOrderAnyTx(), "SUCCEED", "busy", "maker", "taker")
	add(spotOrderAnyTx(), "SUCCEED", "busy", "maker2", "taker")
	add(spotOrderAnyTx(), "SUCCEED", "self", "same", "same")
	add(spotOrderAnyTx(), "FAILED", "failed", "a", "b")
	add(futureOrderAnyTx(), "SUCCEED", "futures", "a", "b")
	add(spotOrderAnyTx(), "SUCCEED", "missing", "", "b")
	add(futureOrderAnyTx(), "SUCCEED", "futures", "c", "d")
	add(futureOrderAnyTx(), "SUCCEED", "self", "c", "c")
	add(futureOrderAnyTx(), "FAILED", "failed", "c", "d")
	add(futureOrderAnyTx(), "SUCCEED", "mismatch", "c", "d")
	receipts[len(receipts)-1].TxID = "different transaction"
	var spot, futures []string
	err := projectObserverFacts(block, nil, [][]*Receipt{receipts}, func(key string, value []byte, retention pb.ReadModelRetention) {
		if strings.HasPrefix(key, queryevents.SpotMarketFillPrefix) || strings.HasPrefix(key, queryevents.FutureMarketFillPrefix) {
			if len(value) != 1 || value[0] != 1 || retention != pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED {
				t.Fatalf("unexpected marker %s %x %v", key, value, retention)
			}
			if pair, ok := strings.CutPrefix(key, queryevents.SpotMarketFillPrefix); ok {
				spot = append(spot, pair)
			} else {
				futures = append(futures, strings.TrimPrefix(key, queryevents.FutureMarketFillPrefix))
			}
		}
	})
	if err != nil || len(spot) != 1 || spot[0] != "busy" || len(futures) != 1 || futures[0] != "futures" {
		t.Fatalf("projected spot %v, futures %v: %v", spot, futures, err)
	}
}
