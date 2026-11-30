package consensus

import (
	"dex/interfaces"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/txpool"
	"dex/types"
	"dex/utils"
	"fmt"
	"google.golang.org/protobuf/proto"
	"reflect"
	"strings"
	"testing"
)

func byteBudgetIssue(id string, nonce uint64, maximal bool) *pb.AnyTx {
	m := &pb.TokenMetadata{Version: 1, Name: "T", Symbol: "T", Decimals: proto.Uint32(0)}
	if maximal {
		m.Name = strings.Repeat("n", 128)
		m.Symbol = strings.Repeat("S", 32)
		m.Description = strings.Repeat("d", 1024)
		m.IconUri = "https://example.com/" + strings.Repeat("p", 492)
		m.IconSha256 = make([]byte, 32)
	}
	return &pb.AnyTx{Content: &pb.AnyTx_IssueTokenTx{IssueTokenTx: &pb.IssueTokenTx{Base: &pb.BaseMessage{TxId: id, FromAddress: "byte-budget-owner", Nonce: nonce, Fee: "1000"}, TotalSupply: "100", Metadata: m}}}
}

func TestProposalByteBudgetExactBoundaryAndVarints(t *testing.T) {
	for _, n := range []int{1, 15, 16, 127, 128, 255, 256, 257, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			body := make([]*pb.AnyTx, n)
			for i := range body {
				body[i] = byteBudgetIssue(fmt.Sprintf("id-%06d", i), uint64(i), false)
			}
			base := 701
			exact := proposalBodyWireSize(body, base)
			for _, delta := range []int{-1, 0, 1} {
				got, err := boundProposalBodyByBytes(body, base, exact+delta)
				if err != nil {
					t.Fatal(err)
				}
				want := n
				if delta < 0 {
					want--
				}
				if len(got) != want {
					t.Fatalf("delta=%d got=%d want=%d", delta, len(got), want)
				}
			}
		})
	}
	if _, err := boundProposalBodyByBytes(nil, 1025, 1024); err == nil {
		t.Fatal("oversized header accepted")
	}
}

func TestProposalByteBudgetMatchesWireWithLongHeaderAndShortIDs(t *testing.T) {
	header := types.BlockHeader{Height: 1 << 32, ParentID: strings.Repeat("p", 1024), Proposer: strings.Repeat("a", 128), Miner: keys.KeyNode() + strings.Repeat("a", 128), Window: 127, StateRoot: string(make([]byte, 32)), TxHash: txpool.ComputeTxsHash(nil), VRFProof: make([]byte, 64), VRFOutput: make([]byte, 32), PublicKey: make([]byte, 128)}
	for i := 0; i < 256; i++ {
		header.SampledReports = append(header.SampledReports, uint32(1<<24+i))
		header.OfflineReports = append(header.OfflineReports, uint32(i))
		header.OnlineReports = append(header.OnlineReports, uint32(i))
	}
	id := header.ComputeIDForChain(50120)
	base := proto.Size(proposalDBBlock(header, id, make([]byte, utils.BLSSignatureSize), nil, nil))
	for _, ids := range [][]string{{"", "0x01", "0x010203", "0x0102030405", "plain-id"}, {"one", "two"}} {
		body := make([]*pb.AnyTx, len(ids))
		for i, s := range ids {
			body[i] = byteBudgetIssue(s, uint64(i), false)
		}
		pool := &txpool.TxPool{}
		short := pool.ConcatFirst8Bytes(body)
		header.TxHash = txpool.ComputeTxsHash(body)
		block := proposalDBBlock(header, header.ComputeIDForChain(50120), make([]byte, utils.BLSSignatureSize), body, short)
		raw, err := proto.Marshal(block)
		if err != nil {
			t.Fatal(err)
		}
		estimate := proposalBodyWireSize(body, base)
		if len(raw) > estimate || estimate-len(raw) > 8*len(body) {
			t.Fatalf("estimate=%d actual=%d", estimate, len(raw))
		}
	}
}

func TestProposalByteBudgetOversizedOwnerAndCertPriority(t *testing.T) {
	cert := privateTestCert("cert", "alice")
	huge := byteBudgetIssue("huge", 0, true)
	huge.GetIssueTokenTx().Metadata.Description = strings.Repeat("a", 4096)
	blocked := byteBudgetIssue("blocked", 1, false)
	other := privateTestTransfer("other", "bob", 0)
	body := []*pb.AnyTx{cert, huge, blocked, other}
	got, err := boundProposalBodyByBytes(body, 100, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(txIDs(got), []string{"cert", "other"}) {
		t.Fatalf("selected %v", txIDs(got))
	}
	if !reflect.DeepEqual(txIDs(body), []string{"cert", "huge", "blocked", "other"}) {
		t.Fatal("mutated input")
	}
}

func TestProposalByteBudget5000MaximumMetadata(t *testing.T) {
	for _, maximum := range []bool{false, true} {
		body := make([]*pb.AnyTx, 5000)
		for i := range body {
			body[i] = byteBudgetIssue(fmt.Sprintf("tx-%06d", i), uint64(i), maximum)
		}
		got, err := boundProposalBodyByBytes(body, 1024, pb.MaxTotalSize)
		if err != nil {
			t.Fatal(err)
		}
		if proposalBodyWireSize(got, 1024) > pb.MaxTotalSize || len(got) == 0 {
			t.Fatal("invalid budget")
		}
		if maximum && len(got) >= 5000 || !maximum && len(got) != 5000 {
			t.Fatalf("maximum=%t selected=%d", maximum, len(got))
		}
		t.Logf("input=5000 maximum=%t selected=%d estimatedBytes=%d", maximum, len(got), proposalBodyWireSize(got, 1024))
	}
}

func TestRealBlockProposerByteBudgetRetainsOmittedPoolTransactions(t *testing.T) {
	p, pool := newPrivateProposerHarness(t, 1500)
	first := byteBudgetIssue("issue-000000", 0, true)
	storePrivateTestTx(t, pool, p.dbManager, first)
	for i := 1; i < 1500; i++ {
		tx := byteBudgetIssue(fmt.Sprintf("issue-%06d", i), uint64(i), true)
		if err := pool.StoreAnyTx(tx); err != nil {
			t.Fatal(err)
		}
	}
	reporter := &proposerOnlineHeaderReporter{mockLivenessTrackerForSyncReports: &mockLivenessTrackerForSyncReports{sampled: []uint32{1, 2, 3}, offline: []uint32{2}}, online: []uint32{1, 3}}
	p.livenessReporter = reporter
	block, err := p.ProposeBlock(strings.Repeat("parent", 80), 100, types.NodeID(p.selfAddress), 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { RemoveCachedBlock(block.ID) })
	cached, ok := GetCachedBlock(block.ID)
	if !ok {
		t.Fatal("no cached block")
	}
	if len(block.CanonicalPayload) > pb.MaxTotalSize || len(cached.Body) >= 1500 || len(cached.Body) == 0 {
		t.Fatalf("bytes=%d selected=%d", len(block.CanonicalPayload), len(cached.Body))
	}
	if err := pb.Sanitize(cached); err != nil {
		t.Fatal(err)
	}
	if pool.PendingLen() != 1500 || reporter.drains != 1 {
		t.Fatalf("pending=%d drains=%d", pool.PendingLen(), reporter.drains)
	}
	for i, tx := range cached.Body {
		if tx.GetBase().Nonce != uint64(i) {
			t.Fatal("nonce prefix changed")
		}
	}
	t.Logf("1500 max-metadata pending selected=%d actualBytes=%d hardLimit=%d all retained", len(cached.Body), len(block.CanonicalPayload), pb.MaxTotalSize)
}

func TestRealBlockProposerOversizedPrivateBatchSkipsPreflight(t *testing.T) {
	p, pool := newPrivateProposerHarness(t, 4)
	normal := privateTestTransfer("ordinary-byte-budget", "alice", 0)
	storePrivateTestTx(t, pool, p.dbManager, normal)
	buy := privateTestOrder("private-too-large", "capital", 0, 20, p.selfAddress)
	buy.GetOrderTx().BaseToken = strings.Repeat("x", pb.MaxTotalSize)
	sell := privateTestOrder("private-second", "capital", 1, 20, p.selfAddress)
	provider := &privateTxProviderProbe{limits: interfaces.PrivateProposalLimits{MaxTransactions: 2, MaxOrdersPerBook: 64}, batch: &interfaces.PrivateTxBatch{ID: "oversized", Transactions: []*pb.AnyTx{buy, sell}}}
	preflight := &proposalPreflightProbe{result: successfulPrivateResult(buy, sell)}
	p.SetPrivateTxProvider(provider)
	p.SetProposalPreflight(preflight)
	block, err := p.ProposeBlock("parent-over-budget", 20, types.NodeID(p.selfAddress), 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { RemoveCachedBlock(block.ID) })
	cached, _ := GetCachedBlock(block.ID)
	if !reflect.DeepEqual(txIDs(cached.Body), []string{normal.GetTxId()}) || preflight.calls != 0 || provider.validateCalls != 0 {
		t.Fatalf("body=%v fullPreflights=%d validated=%d", txIDs(cached.Body), preflight.calls, provider.validateCalls)
	}
}

func TestProposalMetadataActivationDefersV2WithoutDroppingNonce(t *testing.T) {
	p, pool := newPrivateProposerHarness(t, 4)
	pb.SetDefaultChainID(protocol.Local20ChainID)
	issue := byteBudgetIssue("pending-metadata", 0, false)
	next := privateTestTransfer("next-nonce", issue.GetBase().FromAddress, 1)
	storePrivateTestTx(t, pool, p.dbManager, issue)
	storePrivateTestTx(t, pool, p.dbManager, next)
	h := protocol.Local20TokenMetadataActivationHeight
	before := p.pruneExpiredProposalCandidates([]*pb.AnyTx{issue, next}, h-1)
	if pool.PendingLen() != 2 || len(before) != 1 || len(p.selectNonceReadyTxs(before, 4)) != 0 {
		t.Fatal("V2 deployment-window deferral lost transaction or bypassed account nonce")
	}
	after := p.pruneExpiredProposalCandidates([]*pb.AnyTx{issue, next}, h)
	if len(p.selectNonceReadyTxs(after, 4)) != 2 {
		t.Fatal("activation did not release the ready nonce chain")
	}
	legacy := byteBudgetIssue("old-metadata", 0, false)
	legacy.GetIssueTokenTx().Metadata = nil
	legacy.GetBase().FromAddress = "old-owner"
	storePrivateTestTx(t, pool, p.dbManager, legacy)
	if got := p.pruneExpiredProposalCandidates([]*pb.AnyTx{legacy}, h); len(got) != 0 || pool.PendingLen() != 2 {
		t.Fatal("legacy queued issue survived activation")
	}
}
