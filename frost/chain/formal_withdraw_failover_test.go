package chain

import (
	"crypto/sha256"
	"fmt"
	"math"
	"strings"
	"testing"

	"dex/protocol"
)

func TestFormalWithdrawFailoverCoordinatorDifferential(t *testing.T) {
	for _, count := range []int{1, 4, 19, 20, 21, 64} {
		members := make([]string, count)
		for i := range members {
			members[i] = fmt.Sprintf("0x%040x", i+1)
		}
		for _, epoch := range []uint64{1, 2, 127, 1024} {
			job := fmt.Sprintf("%064x", epoch+3)
			                                                                 
			seed := sha256.Sum256([]byte(job + "|" + string(rune(epoch)) + "|frost_agg"))
			order := append([]string(nil), members...)
			for i := count - 1; i > 0; i-- {
				input := append(append([]byte(nil), seed[:]...), byte(i))
				digest := sha256.Sum256(input)
				j := int(digest[0]) % (i + 1)
				order[i], order[j] = order[j], order[i]
			}
			seen := map[string]bool{}
			for r := uint64(0); r < uint64(count*3); r++ {
				got, err := WithdrawCoordinatorAtRound(job, epoch, members, r)
				if err != nil || got != order[int(r)%count] {
					t.Fatalf("N=%d epoch=%d round=%d got=%s err=%v", count, epoch, r, got, err)
				}
				if r < uint64(count) {
					seen[got] = true
				}
			}
			if len(seen) != count {
				t.Fatal("bounded rotation omitted a member")
			}
			primary, err := WithdrawCoordinator(job, epoch, members)
			if err != nil || primary != order[0] {
				t.Fatal("initial leader changed")
			}
			for i, member := range members {
				if member != fmt.Sprintf("0x%040x", i+1) {
					t.Fatal("caller committee mutated")
				}
			}
		}
	}
	for _, members := range [][]string{nil, {""}, {"a", "a"}} {
		if _, err := WithdrawCoordinatorAtRound(strings.Repeat("a", 64), 1, members, 0); err == nil {
			t.Fatalf("invalid committee accepted: %v", members)
		}
	}
}

func TestFormalWithdrawFailoverHeightAndNetworkBoundary(t *testing.T) {
	for _, anchor := range []uint64{0, 1, 100, math.MaxUint64 - 3*WithdrawCoordinatorRoundBlocks} {
		for delta := uint64(0); delta <= 3*WithdrawCoordinatorRoundBlocks; delta++ {
			got, err := WithdrawCoordinatorRound(anchor+delta, anchor)
			if err != nil || got != delta/WithdrawCoordinatorRoundBlocks {
				t.Fatalf("anchor=%d delta=%d got=%d err=%v", anchor, delta, got, err)
			}
		}
		if anchor > 0 {
			if _, err := WithdrawCoordinatorRound(anchor-1, anchor); err == nil {
				t.Fatal("future anchor accepted")
			}
		}
	}
	for _, chainID := range []uint64{0, 1, 50120, 51025, 99999, math.MaxUint64} {
		wantEnabled := chainID == protocol.Local20ChainID || chainID == protocol.ProductionChainID
		if protocol.WithdrawFailoverEnabledChain(chainID) != wantEnabled {
			t.Fatalf("network enabled chain=%d want=%t", chainID, wantEnabled)
		}
		for _, height := range []uint64{0, 1, 2, 1000, math.MaxUint64} {
			want := wantEnabled && height >= 1
			if protocol.WithdrawFailoverActive(chainID, height) != want {
				t.Fatalf("network gate chain=%d h=%d want=%t", chainID, height, want)
			}
		}
	}
}

func TestFormalWithdrawFailoverSessionCanonicalIsolation(t *testing.T) {
	job := strings.Repeat("a", 64)
	seen := map[string]bool{}
	for _, round := range []uint64{0, 1, 2, 9, 10, 100, math.MaxUint64} {
		session, err := WithdrawSigningSessionID(job, round)
		if err != nil || seen[session] {
			t.Fatalf("attempt alias: %s %v", session, err)
		}
		seen[session] = true
		parsed, r, err := ParseWithdrawSigningSessionID(session)
		if err != nil || parsed != job || r != round {
			t.Fatalf("roundtrip: %s %v", session, err)
		}
	}
	bad := []string{"", job, "withdraw_" + job + "_r", "withdraw_" + job + "_r01", "withdraw_" + job + "_r+1", "withdraw_" + job + "_r-1", "withdraw_" + job + "_r18446744073709551616", "withdraw_" + strings.ToUpper(job) + "_r0", "withdraw_" + job[:63] + "_r0", "withdraw_" + job + "_r0_r1", "withdraw_" + job + "_r0\n", "migration_" + job + "_r0"}
	for _, value := range bad {
		if _, _, err := ParseWithdrawSigningSessionID(value); err == nil {
			t.Fatalf("ambiguous session accepted: %q", value)
		}
	}
	for _, value := range []string{"", strings.Repeat("a", 63), strings.Repeat("A", 64), strings.Repeat("z", 64)} {
		if _, err := WithdrawSigningSessionID(value, 0); err == nil {
			t.Fatalf("noncanonical job accepted: %q", value)
		}
	}
}
