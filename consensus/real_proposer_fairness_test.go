package consensus

import (
	"errors"
	"fmt"
	"math/bits"
	"reflect"
	"runtime"
	"testing"
	"time"

	"dex/keys"
	"dex/pb"

	"google.golang.org/protobuf/proto"
)

func fairnessTransactions(owners, count int, nonce uint64) []*pb.AnyTx {
	txs := make([]*pb.AnyTx, count)
	for i := range txs {
		owner := fmt.Sprintf("owner-%05d", i%owners)
		txs[i] = privateTestTransfer(fmt.Sprintf("tx-%06d", i), owner, nonce+uint64(i/owners))
	}
	return txs
}

func TestProposalFairnessRotatesAndPreservesNonce(t *testing.T) {
	const owners = 19
	for _, limit := range []int{1, owners - 1, owners, owners + 1, 5000} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			seen := make(map[string]bool)
			                                                                     
			for height := uint64(0); height < owners; height++ {
				candidates := fairnessTransactions(owners, 10000, 0)
				got := selectNonceReadyProposalTxs(candidates, limit, height, nil, nil, nil)
				if len(got) != limit {
					t.Fatalf("selected=%d, want %d", len(got), limit)
				}
				counts := make(map[string]int)
				for _, tx := range got {
					base := tx.GetBase()
					if base.Nonce != uint64(counts[base.FromAddress]) {
						t.Fatalf("noncontiguous nonce: %+v", base)
					}
					counts[base.FromAddress]++
					seen[base.FromAddress] = true
				}
				for owner := 0; owner < owners; owner++ {
					count := counts[fmt.Sprintf("owner-%05d", owner)]
					if count < limit/owners || count > (limit+owners-1)/owners {
						t.Fatalf("unfair allocation: %v", counts)
					}
				}
				                                                              
				for i, j := 0, len(candidates)-1; i < j; i, j = i+1, j-1 {
					candidates[i], candidates[j] = candidates[j], candidates[i]
				}
				if again := selectNonceReadyProposalTxs(candidates, limit, height, nil, nil, nil); !reflect.DeepEqual(txIDs(got), txIDs(again)) {
					t.Fatal("input arrival order changed fair scheduling")
				}
			}
			if len(seen) != owners {
				t.Fatalf("only %d/%d accounts served", len(seen), owners)
			}
		})
	}
}

func TestProposalFairnessPriorityGapsAndReadFailures(t *testing.T) {
	account, _ := proto.Marshal(&pb.Account{Nonce: 3})
	inputs := []*pb.AnyTx{
		privateTestTransfer("stale", "a", 2), privateTestTransfer("ready", "a", 3),
		privateTestTransfer("gap", "a", 5), privateTestTransfer("other", "z", 0),
		privateTestTransfer("corrupt", "bad", 0), privateTestCert("cert", "protocol"),
	}
	inputs = append(inputs, inputs[1])
	removed := []string{}
	readCalls := 0
	reader := func(wanted []string) (map[string][]byte, error) {
		readCalls++
		if !reflect.DeepEqual(wanted, []string{keys.KeyAccount("a"), keys.KeyAccount("bad"), keys.KeyAccount("z")}) {
			t.Fatalf("keys not sorted/unique: %v", wanted)
		}
		return map[string][]byte{keys.KeyAccount("a"): account, keys.KeyAccount("bad"): {0xff}}, nil
	}
	got := selectNonceReadyProposalTxs(inputs, 10, 1, reader, func(id string) { removed = append(removed, id) }, nil)
	if readCalls != 1 || !reflect.DeepEqual(txIDs(got), []string{"cert", "other", "ready"}) || !reflect.DeepEqual(removed, []string{"stale"}) {
		t.Fatalf("calls=%d selected=%v removed=%v", readCalls, txIDs(got), removed)
	}
	got = selectNonceReadyProposalTxs(inputs, 10, 1, func([]string) (map[string][]byte, error) { return nil, errors.New("unavailable") }, func(string) { t.Fatal("read failure evicted a transaction") }, nil)
	if len(got) != 0 {
		t.Fatal("read failure authorized a nonce")
	}
}

func TestProposalFairnessFinalizedProgressUnderRefill(t *testing.T) {
	const owners = 19
	p, _ := newPrivateProposerHarness(t, 1)
	nonces := make(map[string]uint64, owners)
	for i := 0; i < owners; i++ {
		owner := fmt.Sprintf("owner-%05d", i)
		nonces[owner] = 7
		raw, _ := proto.Marshal(&pb.Account{Address: owner, Nonce: 7})
		p.dbManager.EnqueueSet(keys.KeyAccount(owner), string(raw))
	}
	if err := p.dbManager.ForceFlushHot(); err != nil {
		t.Fatal(err)
	}
	for height := uint64(1); height <= 2*owners; height++ {
		var candidates []*pb.AnyTx
		for i := 0; i < owners; i++ {
			owner := fmt.Sprintf("owner-%05d", i)
			backlog := 5
			if i == 0 {
				backlog = 2000
			}                                           
			for j := 0; j < backlog; j++ {
				nonce := nonces[owner] + uint64(j)
				candidates = append(candidates, privateTestTransfer(fmt.Sprintf("%s-%d", owner, nonce), owner, nonce))
			}
		}
		selected := p.selectNonceReadyTxsAtHeight(candidates, 1, height)
		if len(selected) != 1 {
			t.Fatalf("height %d selected %d", height, len(selected))
		}
		base := selected[0].GetBase()
		if base.Nonce != nonces[base.FromAddress] {
			t.Fatal("selected a non-ready nonce")
		}
		nonces[base.FromAddress]++
		raw, _ := proto.Marshal(&pb.Account{Address: base.FromAddress, Nonce: nonces[base.FromAddress]})
		p.dbManager.EnqueueSet(keys.KeyAccount(base.FromAddress), string(raw))
		if err := p.dbManager.ForceFlushHot(); err != nil {
			t.Fatal(err)
		}
	}
	for owner, nonce := range nonces {
		if nonce != 9 {
			t.Fatalf("%s only advanced to %d under low-address refill", owner, nonce)
		}
	}
}

func TestProposalFairnessRealStateDBScale(t *testing.T) {
	const candidates, limit = 30000, 5000
	for _, owners := range []int{19, candidates} {
		t.Run(fmt.Sprint(owners), func(t *testing.T) {
			p, _ := newPrivateProposerHarness(t, limit)
			for i := 0; i < owners; i++ {
				owner := fmt.Sprintf("owner-%05d", i)
				raw, err := proto.Marshal(&pb.Account{Address: owner, Nonce: 7})
				if err != nil {
					t.Fatal(err)
				}
				p.dbManager.EnqueueSet(keys.KeyAccount(owner), string(raw))
			}
			if err := p.dbManager.ForceFlushHot(); err != nil {
				t.Fatal(err)
			}
			input := fairnessTransactions(owners, candidates, 7)
			calls, readKeys := 0, 0
			reader := func(wanted []string) (map[string][]byte, error) {
				calls++
				readKeys += len(wanted)
				return p.dbManager.GetKVs(wanted)
			}
			stats := &proposalSelectionStats{}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			started := time.Now()
			output := selectNonceReadyProposalTxs(input, limit, 10400, reader, nil, stats)
			elapsed := time.Since(started)
			runtime.ReadMemStats(&after)
			if len(output) != limit || calls != 1 || readKeys != owners {
				t.Fatalf("output=%d calls=%d keys=%d", len(output), calls, readKeys)
			}
			comparisonLimit := 2 * (owners + 2*limit) * bits.Len(uint(owners))
			if stats.comparisons > comparisonLimit {
				t.Fatalf("heap comparisons %d exceed O((A+T)logA) bound %d", stats.comparisons, comparisonLimit)
			}
			counts := make(map[string]int)
			for _, tx := range output {
				base := tx.GetBase()
				if base.Nonce != 7+uint64(counts[base.FromAddress]) {
					t.Fatalf("StateDB nonce was ignored for %s", base.FromAddress)
				}
				counts[base.FromAddress]++
			}
			if len(counts) != min(owners, limit) {
				t.Fatalf("served %d owners", len(counts))
			}
			t.Logf("candidates=%d owners=%d selected=%d: baseline_head_visits=%d heap_comparisons=%d batch_calls=%d read_keys=%d prefix_scans=0 allocated_bytes=%d elapsed=%s", candidates, owners, limit, owners*limit, stats.comparisons, calls, readKeys, after.TotalAlloc-before.TotalAlloc, elapsed)
		})
	}
}
