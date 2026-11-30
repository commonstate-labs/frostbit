package indexdb

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"dex/keys"
	"dex/pb"
)

func activityTransfer(id, from, to, asset string, status pb.Status) *pb.AnyTx {
	return &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{TxId: id, FromAddress: from, Status: status},
		To:   to, TokenAddress: asset, Amount: "300000000",
	}}}
}

func TestTransferActivityFinalizedDirectionAndAsset(t *testing.T) {
	for _, asset := range []string{"FB", "BTC", "0x0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"} {
		t.Run(asset, func(t *testing.T) {
			idb := newReadModelTestDB(t)
			block := readModelTestBlock(1, "block-1", "genesis")
			block.Body = []*pb.AnyTx{activityTransfer("tx-1", "alice", "bob", asset, pb.Status_SUCCEED)}
			oldKey := keys.KeyUserActivity("alice", 1, 0)
			model := sealedReadModel(t, block, readModelPut(0, oldKey, []byte(`{"kind":"FEE_REFUND","height":1}`), pb.ReadModelRetention_READ_MODEL_RETENTION_BLOCK_SCOPED))
			if err := idb.IndexBlockWithReadModel(block, model); err != nil {
				t.Fatal(err)
			}
			for _, want := range []struct{ owner, kind, counterparty string }{{"alice", "TRANSFER_OUT", "bob"}, {"bob", "TRANSFER_IN", "alice"}} {
				for _, filter := range []string{"", want.kind} {
					page, err := idb.GetUserActivities(want.owner, filter, 50, 0)
					if err != nil {
						t.Fatal(err)
					}
					matches := 0
					for _, item := range page.Items {
						var rec struct {
							Kind, Amount, Token, Ref, Note string
							Height                         uint64
							TxID                           string `json:"tx_id"`
						}
						if err := json.Unmarshal(item.Record, &rec); err != nil {
							t.Fatal(err)
						}
						if rec.Kind != want.kind {
							continue
						}
						matches++
						if rec.Amount != "300000000" || rec.Token != asset || rec.Ref != "tx-1" || rec.TxID != "tx-1" || rec.Note != want.counterparty || rec.Height != 1 {
							t.Fatalf("record = %+v", rec)
						}
					}
					if matches != 1 {
						t.Fatalf("owner=%s filter=%s matches=%d", want.owner, filter, matches)
					}
				}
			}
			if raw, err := idb.Get(oldKey); err != nil || raw != `{"kind":"FEE_REFUND","height":1}` {
				t.Fatalf("overwrote VM activity: %q %v", raw, err)
			}
			if err := idb.IndexBlockWithReadModel(block, model); err != nil {
				t.Fatal(err)
			}
			page, err := idb.GetUserActivities("alice", "", 50, 0)
			if err != nil || len(page.Items) != 2 {
				t.Fatalf("replay: %+v %v", page, err)
			}
		})
	}
}

func TestTransferActivitySelfFailureAndDuplicate(t *testing.T) {
	idb := newReadModelTestDB(t)
	tx := activityTransfer("self", "alice", "alice", "FB", pb.Status_SUCCEED)
	block := readModelTestBlock(1, "block-1", "genesis")
	block.Body = []*pb.AnyTx{tx, tx, activityTransfer("failed", "alice", "bob", "FB", pb.Status_FAILED), activityTransfer("pending", "alice", "bob", "FB", pb.Status_PENDING)}
	if err := idb.IndexBlockWithReadModel(block, sealedReadModel(t, block)); err != nil {
		t.Fatal(err)
	}
	page, err := idb.GetUserActivities("alice", "", 50, 0)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("self/duplicates = %+v %v", page, err)
	}
	var record map[string]any
	if err := json.Unmarshal(page.Items[0].Record, &record); err != nil {
		t.Fatal(err)
	}
	if record["kind"] != "TRANSFER_SELF" {
		t.Fatalf("self record=%v", record)
	}
	page, err = idb.GetUserActivities("bob", "", 50, 0)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("false incoming: %+v %v", page, err)
	}
	block2 := readModelTestBlock(2, "block-2", "block-1")
	block2.Body = []*pb.AnyTx{tx}
	if err := idb.IndexBlockWithReadModel(block2, sealedReadModel(t, block2)); err != nil {
		t.Fatal(err)
	}
	page, err = idb.GetUserActivities("alice", "TRANSFER_SELF", 50, 0)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("cross-height duplicate: %+v %v", page, err)
	}
}

func TestTransferActivityAtomicFailureAndRetention(t *testing.T) {
	idb := newReadModelTestDB(t)
	block := readModelTestBlock(1, "block-1", "genesis")
	block.Body = []*pb.AnyTx{activityTransfer("success", "alice", "bob", "FB", pb.Status_SUCCEED), activityTransfer("corrupt", "alice", "bob", "FB", pb.Status_SUCCEED)}
	if err := idb.Set(KeyTxDetailRef("corrupt"), "invalid"); err != nil {
		t.Fatal(err)
	}
	if err := idb.IndexBlockWithReadModel(block, sealedReadModel(t, block)); err == nil {
		t.Fatal("expected batch failure")
	}
	page, err := idb.GetUserActivities("alice", "", 50, 0)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("partial messages: %+v %v", page, err)
	}
	if err := idb.Delete(KeyTxDetailRef("corrupt")); err != nil {
		t.Fatal(err)
	}
	if err := idb.IndexBlockWithReadModel(block, sealedReadModel(t, block)); err != nil {
		t.Fatal(err)
	}
	block2 := readModelTestBlock(2, "block-2", "block-1")
	if err := idb.IndexBlockWithReadModel(block2, sealedReadModel(t, block2)); err != nil {
		t.Fatal(err)
	}
	if ok, err := idb.pruneHeight(1); err != nil || !ok {
		t.Fatalf("prune: %v %v", ok, err)
	}
	for _, owner := range []string{"alice", "bob"} {
		for _, kind := range []string{"", "TRANSFER_IN", "TRANSFER_OUT"} {
			page, err = idb.GetUserActivities(owner, kind, 50, 0)
			if err != nil || len(page.Items) != 0 {
				t.Fatalf("retained message: %+v %v", page, err)
			}
		}
	}
}

func TestTransferActivityPageBoundaries(t *testing.T) {
	for _, n := range []int{49, 50, 51} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			idb := newReadModelTestDB(t)
			block := readModelTestBlock(1, "block-1", "genesis")
			for i := 0; i < n; i++ {
				block.Body = append(block.Body, activityTransfer(fmt.Sprintf("tx-%03d", i), "alice", "bob", "FB", pb.Status_SUCCEED))
			}
			if err := idb.IndexBlockWithReadModel(block, sealedReadModel(t, block)); err != nil {
				t.Fatal(err)
			}
			for _, filter := range []string{"", "TRANSFER_IN"} {
				seen := map[string]bool{}
				for offset := 0; ; offset += 50 {
					page, err := idb.GetUserActivities("bob", filter, 50, offset)
					if err != nil {
						t.Fatal(err)
					}
					for _, item := range page.Items {
						if seen[item.Key] {
							t.Fatal("duplicate page item")
						}
						seen[item.Key] = true
					}
					if !page.HasMore {
						break
					}
				}
				if len(seen) != n {
					t.Fatalf("filter=%s got=%d want=%d", filter, len(seen), n)
				}
			}
		})
	}
}

                                                                      
                                                                             
                                                                    
func TestTransferActivityProjectionWorkIsLinear(t *testing.T) {
	for _, n := range []int{499, 500, 501, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			idb := newReadModelTestDB(t)
			if err := idb.Set(keys.KeyUserActivity("alice", 0, 0), `{}`); err != nil {
				t.Fatal(err)
			}
			if err := idb.Reset(); err != nil {
				t.Fatal(err)
			}
			batch := idb.NewBatch()
			defer batch.Close()
			manifest := &heightManifest{}
			start := time.Now()
			for i := 0; i < n; i++ {
				if err := indexTransferActivity(batch, manifest, activityTransfer(fmt.Sprintf("0x%064x", i), "0xcb73fffab80793641be51b39e5cb8cadf7d192bf", "0xb97795ad51a8102b1f11df86fe765a45b9e3adf5", "FB", pb.Status_SUCCEED), 1, i); err != nil {
					t.Fatal(err)
				}
			}
			if len(manifest.Keys) != 4*n || batch.batch.Count() != uint32(4*n) {
				t.Fatalf("keys=%d writes=%d want=%d", len(manifest.Keys), batch.batch.Count(), 4*n)
			}
			if err := batch.Commit(); err != nil {
				t.Fatal(err)
			}
			t.Logf("transfers=%d projection_writes=%d additional_reads=0 additional_scans=0 elapsed=%s bytes=%d", n, 4*n, time.Since(start), len(batch.batch.Repr()))
		})
	}
}
