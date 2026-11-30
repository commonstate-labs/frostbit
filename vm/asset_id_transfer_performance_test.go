package vm

import (
	"fmt"
	"runtime"
	"strconv"
	"testing"
	"time"

	"dex/keys"
	"dex/pb"
)

                                                                              
                                                                              
func TestSystemAssetIDTransferStateViewCost(t *testing.T) {
	for _, n := range []int{255, 256, 257, 5000} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			manager := metadataPerfDatabase(t, n)
			var io metadataPerfIO
			sv := metadataPerfView(manager, n, &io)
			SetBalance(sv, formalMetadataOwner, FeeToken, &pb.TokenBalance{Balance: strconv.Itoa(n + 1)})
			var recipients [20]string
			for i := range recipients {
				recipients[i] = fmt.Sprintf("0x%040x", i+1)
			}
			txs := make([]*pb.AnyTx, n)
			for i := range txs {
				txs[i] = &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
					Base: &pb.BaseMessage{FromAddress: formalMetadataOwner, TxId: fmt.Sprintf("0xf%063x", i)},
					To:   recipients[i%len(recipients)], TokenAddress: FeeToken, Amount: "1",
				}}}
			}

			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			start := time.Now()
			for _, tx := range txs {
				ops, rc, err := (&TransferTxHandler{}).DryRun(tx, sv)
				if err != nil || rc.Status != "SUCCEED" || len(ops) != 5 {
					t.Fatalf("transfer failed: receipt=%v writes=%d err=%v", rc, len(ops), err)
				}
				applyWriteOpsToStateView(sv, ops)
				releaseStateViewHistory(sv)
			}
			elapsed := time.Since(start)
			runtime.ReadMemStats(&after)
			                                                                             
			if io.scans != 0 || io.batches != 0 || io.gets > 3*len(recipients)+2 {
				t.Fatalf("unexpected StateDB I/O for %d transfers: %+v", n, io)
			}
			if got := GetBalance(sv, formalMetadataOwner, FeeToken).Balance; got != "1" {
				t.Fatalf("sender balance = %s", got)
			}
			for i, owner := range recipients {
				if got := GetBalance(sv, owner, FeeToken).Balance; got != strconv.Itoa((n+len(recipients)-1-i)/len(recipients)) {
					t.Fatalf("unexpected balance %s for recipient %d", got, i)
				}
			}
			size := 0
			for _, op := range sv.Diff() {
				if !op.Del {
					size += len(op.Key) + len(op.Value)
				}
			}
			t.Logf("N=%d gets=%d batches=%d scans=%d handlerWrites=%d diffBytes=%d FBbalanceKeyBytes=%d allocated=%d allocations=%d time=%s",
				n, io.gets, io.batches, io.scans, 5*n, size, len(keys.KeyBalance(formalMetadataOwner, FeeToken)),
				after.TotalAlloc-before.TotalAlloc, after.Mallocs-before.Mallocs, elapsed)
		})
	}
}
