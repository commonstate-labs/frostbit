package vm

import (
	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"fmt"
	"google.golang.org/protobuf/proto"
	"runtime"
	"strings"
	"testing"
	"time"
)

type metadataPerfIO struct {
	gets, batches, batchKeys, scans int
	bytes, allocs                   uint64
	elapsed                         time.Duration
}

func metadataPerfDatabase(t *testing.T, noise int) *db.Manager {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	manager, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("metadata-perf", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	manager.InitWriteQueue(1024, time.Hour)
	seed := NewStateView(nil, nil)
	seed.Set(keys.KeyAccount(formalMetadataOwner), mustMarshalProto(t, &pb.Account{Address: formalMetadataOwner}))
	for _, s := range protocol.Local20TokenMetadataSeeds() {
		seed.Set(keys.KeyToken(s.Address), mustMarshalProto(t, &pb.Token{Address: s.Address, Type: pb.TokenType(s.Type), NativeChain: s.NativeChain, NativeContract: s.NativeContract}))
	}
	for i := 0; i < noise; i++ {
		id := fmt.Sprintf("noise-%06d", i)
		seed.Set(keys.KeyToken(id), mustMarshalProto(t, &pb.Token{Address: id}))
	}
	if _, err := manager.SyncStateUpdates(1, writeOpsAsInterfaces(seed.Diff())); err != nil {
		t.Fatal(err)
	}
	if err := manager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	return manager
}

func metadataPerfView(manager *db.Manager, noise int, io *metadataPerfIO) StateView {
	scan := func(prefix string) (map[string][]byte, error) { io.scans++; return manager.Scan(prefix) }
	view := NewStateViewWithLimitScanOrderedAndBatch(func(key string) ([]byte, error) { io.gets++; return manager.Get(key) }, func(keys []string) (map[string][]byte, error) {
		io.batches++
		io.batchKeys += len(keys)
		return manager.GetKVs(keys)
	}, scan,
		func(prefix string, n int) (map[string][]byte, error) {
			io.scans++
			return manager.ScanKVWithLimit(prefix, n)
		},
		func(prefix string, n int) (map[string][]byte, error) {
			io.scans++
			return manager.ScanKVWithLimitReverse(prefix, n)
		},
		func(prefix string, n int, rev bool) ([]KVPair, error) {
			io.scans++
			return manager.ScanKVWithLimitOrdered(prefix, n, rev)
		},
		func(prefix, start string, n int, rev bool) ([]KVPair, error) {
			io.scans++
			return manager.ScanKVWithLimitOrderedAfter(prefix, start, n, rev)
		})
	for i := 0; i < noise; i += 2 {
		view.Del(keys.KeyToken(fmt.Sprintf("noise-%06d", i)))
	}
	view.(*overlayStateView).BindNetworkChainID(protocol.Local20ChainID)
	return view
}

func TestTokenMetadataRealStateViewPerformance(t *testing.T) {
	for _, n := range []int{255, 256, 257, 1077, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			manager := metadataPerfDatabase(t, n)
			var baseline metadataPerfIO
			baselineBytes := 0
			for _, active := range []bool{false, true} {
				io := metadataPerfIO{}
				view := metadataPerfView(manager, n, &io)
				height := protocol.Local20TokenMetadataActivationHeight - 1
				if active {
					height++
				}
				view.(*overlayStateView).BindExecutionHeight(height)
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				started := time.Now()
				for i := 0; i < n; i++ {
					var metadata *pb.TokenMetadata
					if active {
						metadata = &pb.TokenMetadata{Version: 1, Name: "Same name", Symbol: "SAME", Decimals: proto.Uint32(0), Description: "Performance fixture", IconUri: "https://example.com/token.png", IconSha256: make([]byte, 32)}
						if n == 1077 {
							metadata = &pb.TokenMetadata{Version: 1, Name: strings.Repeat("n", 128), Symbol: strings.Repeat("S", 32), Decimals: proto.Uint32(18), Description: strings.Repeat("d", 1024), IconUri: "https://example.com/" + strings.Repeat("p", 492), IconSha256: make([]byte, 32)}
						}
					}
					tx := &pb.AnyTx{Content: &pb.AnyTx_IssueTokenTx{IssueTokenTx: &pb.IssueTokenTx{Base: &pb.BaseMessage{ChainId: protocol.Local20ChainID, TxId: formalMetadataAssetID(i), FromAddress: formalMetadataOwner}, TotalSupply: "100", Metadata: metadata}}}
					ops, rc, err := (&IssueTokenTxHandler{}).DryRun(tx, view)
					if err != nil || rc.Status != "SUCCEED" {
						t.Fatalf("%s %v", rc.Error, err)
					}
					applyWriteOpsToStateView(view, ops)
					releaseStateViewHistory(view)
				}
				io.elapsed = time.Since(started)
				runtime.ReadMemStats(&after)
				io.bytes = after.TotalAlloc - before.TotalAlloc
				io.allocs = after.Mallocs - before.Mallocs
				diff := view.Diff()
				tokenBytes := 0
				created := 0
				for _, op := range diff {
					if strings.HasPrefix(op.Key, keys.KeyToken("0xf")) {
						created++
						tokenBytes += len(op.Value)
					}
				}
				if created != n || io.scans != 0 || io.batches != 0 || io.gets > 2*n+3 {
					t.Fatalf("N=%d created=%d IO=%+v", n, created, io)
				}
				if !active {
					baseline = io
					baselineBytes = tokenBytes
				} else {
					if io.gets != baseline.gets || tokenBytes <= baselineBytes {
						t.Fatalf("IO or metadata bytes invalid old=%+v new=%+v", baseline, io)
					}
				}
				t.Logf("N=%d active=%t tombstones=%d gets=%d batches=%d scans=%d tokenBytes=%d extraTokenBytes=%d allocBytes=%d allocations=%d handlerTime=%s", n, active, (n+1)/2, io.gets, io.batches, io.scans, tokenBytes, tokenBytes-baselineBytes, io.bytes, io.allocs, io.elapsed)
			}
			io := metadataPerfIO{}
			view := metadataPerfView(manager, n, &io)
			start := time.Now()
			if err := (&Executor{networkChainID: protocol.Local20ChainID}).applyTokenMetadataMigration(view, protocol.Local20TokenMetadataActivationHeight); err != nil {
				t.Fatal(err)
			}
			if io.gets != 1 || io.batches != 1 || io.batchKeys != 16 || io.scans != 0 {
				t.Fatalf("migration IO=%+v", io)
			}
			writes := 0
			for _, op := range view.Diff() {
				if !op.Del {
					writes++
				}
			}
			if writes != 17 {
				t.Fatalf("migration writes=%d", writes)
			}
			t.Logf("migration N=%d noise: 1 point read + 1 batch/16 keys + 17 writes + 0 scans, time=%s", n, time.Since(start))
		})
	}
}

func TestTokenMetadataBlockByteLimit(t *testing.T) {
	metadata := &pb.TokenMetadata{Version: 1, Name: strings.Repeat("n", 128), Symbol: strings.Repeat("S", 32), Decimals: proto.Uint32(18), Description: strings.Repeat("d", 1024), IconUri: "https://example.com/" + strings.Repeat("p", 492), IconSha256: make([]byte, 32)}
	if err := pb.ValidateIssueTokenMetadata(metadata); err != nil {
		t.Fatal(err)
	}
	tx := &pb.AnyTx{Content: &pb.AnyTx_IssueTokenTx{IssueTokenTx: &pb.IssueTokenTx{Base: &pb.BaseMessage{ChainId: protocol.Local20ChainID, TxId: strings.Repeat("a", 66), FromAddress: formalMetadataOwner, Signature: make([]byte, 65)}, TotalSupply: "100", Metadata: metadata}}}
	block := &pb.Block{BlockHash: strings.Repeat("b", 100), Header: &pb.BlockHeader{Height: protocol.Local20TokenMetadataActivationHeight, StateRoot: make([]byte, 32)}}
	for {
		block.Body = append(block.Body, tx)
		if proto.Size(block) > pb.MaxTotalSize {
			break
		}
	}
	overflow := len(block.Body)
	if err := pb.Sanitize(block); err == nil {
		t.Fatal("oversized max-metadata block accepted")
	}
	block.Body = block.Body[:overflow-1]
	if err := pb.Sanitize(block); err != nil {
		t.Fatal(err)
	}
	t.Logf("metadataBytes=%d txBytes=%d acceptedTxs=%d blockBytes=%d overflowTxs=%d hardLimit=%d", proto.Size(metadata), proto.Size(tx), len(block.Body), proto.Size(block), overflow, pb.MaxTotalSize)
	block.Body = make([]*pb.AnyTx, 5000)
	for i := range block.Body {
		block.Body[i] = tx
	}
	if err := pb.Sanitize(block); err == nil {
		t.Fatal("5000 maximal metadata transactions falsely accepted as one block")
	}
}

func TestTokenMetadataProduction51025H1RealStateViewPerformance(t *testing.T) {
	for _, noise := range []int{255, 256, 257, 1077} {
		t.Run(fmt.Sprint(noise), func(t *testing.T) {
			manager := metadataPerfDatabase(t, noise)
			io := metadataPerfIO{}
			view := metadataPerfView(manager, noise, &io)
			view.(*overlayStateView).BindNetworkChainID(protocol.ProductionChainID)
			exec := &Executor{networkChainID: protocol.ProductionChainID}
			start := time.Now()
			if err := exec.applyTokenMetadataMigration(view, protocol.ProductionTokenMetadataActivationHeight); err != nil {
				t.Fatal(err)
			}
			if io.gets != 1 || io.batches != 1 || io.batchKeys != 16 || io.scans != 0 {
				t.Fatalf("51025 H1 migration IO=%+v", io)
			}
			writes := 0
			for _, op := range view.Diff() {
				if !op.Del {
					writes++
				}
			}
			if writes != 17 {
				t.Fatalf("51025 H1 migration writes=%d, want 17", writes)
			}
			h1Elapsed := time.Since(start)
			                                                                                          
			if _, err := manager.SyncStateUpdates(2, writeOpsAsInterfaces(view.Diff())); err != nil {
				t.Fatal(err)
			}
			if err := manager.ForceFlush(); err != nil {
				t.Fatal(err)
			}
			io2 := metadataPerfIO{}
			view2 := metadataPerfView(manager, noise, &io2)
			view2.(*overlayStateView).BindNetworkChainID(protocol.ProductionChainID)
			if err := exec.applyTokenMetadataMigration(view2, protocol.ProductionTokenMetadataActivationHeight+1); err != nil {
				t.Fatal(err)
			}
			if io2.gets != 1 || io2.batches != 0 || io2.scans != 0 {
				t.Fatalf("51025 H2 steady-state IO=%+v", io2)
			}
			t.Logf("51025 noise=%d H1: gets=1 batches=1 batchKeys=16 scans=0 writes=17 elapsed=%s; H2: gets=1 batches=0 scans=0", noise, h1Elapsed)
		})
	}
}
