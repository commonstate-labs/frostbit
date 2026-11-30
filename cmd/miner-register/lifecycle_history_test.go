package main

import (
	"path/filepath"
	"strings"
	"testing"

	"dex/minerlifecycle"
)

func TestLifecycleConfirmedExitSurvivesPrunedNonceReceiptWithoutResubmitting(t *testing.T) {
	for _, phase := range []string{"exit_pending", "not_mining"} {
		t.Run(phase, func(t *testing.T) {
			km := lifecycleTestKey(t, "61")
			f := newLifecycleFixture(t, km)
			f.finalizeAfter = 1
			loads := 0
			runner := testLifecycleRunner(km, &loads)
			path := filepath.Join(t.TempDir(), "exit.json")
			args := lifecycleArgs("exit", f, km, path)
			first, code, _ := runLifecycleJSON(t, runner, args)
			if code != 0 || first.LocalConfirmation == nil || first.LocalConfirmation.ReceiptHeight != "101" {
				t.Fatalf("confirmation not saved: %+v code=%d", first, code)
			}
			f.mu.Lock()
			f.finalizeAfter = 0
			f.status = *first.Status
			f.status.ObservedHeight = "250"
			f.status.ObservedBlockID = "block-250-test"
			f.status.Exit.Phase = phase
			if phase == "not_mining" {
				f.status.Account.MinerLocked = "0"
				f.status.Exit.ExitHeight = ""
			}
			f.mu.Unlock()
			second, code, _ := runLifecycleJSON(t, runner, args)
			if code != 0 || second.Outcome != "exit_previously_confirmed" || second.TxID != first.TxID || second.Status.Receipt.State != "not_found" {
				t.Fatalf("pruned recovery: %+v code=%d", second, code)
			}
			f.mu.Lock()
			submissions := len(f.submissions)
			f.mu.Unlock()
			if submissions != 1 || loads != 1 {
				t.Fatalf("recovery re-signed or re-submitted: sends=%d loads=%d", submissions, loads)
			}
			status, code, _ := runLifecycleJSON(t, runner, lifecycleArgs("status", f, km, path))
			if code != 0 || status.LocalConfirmation == nil || status.Status.Receipt.State != "not_found" {
				t.Fatalf("local history must stay separate from current receipt: %+v", status)
			}
		})
	}
}

func TestLifecycleHistoricalConfirmationDoesNotAuthorizeAnotherLifecycle(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*minerlifecycle.Status)
	}{
		{"rejoined", func(s *minerlifecycle.Status) { s.Account.IsMiner = true; s.Exit.Phase = "mining" }},
		{"another_exit", func(s *minerlifecycle.Status) { s.Exit.ExitHeight = "220" }},
		{"state_behind", func(s *minerlifecycle.Status) { s.ObservedHeight = "90" }},
		{"nonce_not_consumed", func(s *minerlifecycle.Status) { s.Account.FinalizedNonce = "6" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			km := lifecycleTestKey(t, "62")
			f := newLifecycleFixture(t, km)
			f.finalizeAfter = 1
			loads := 0
			runner := testLifecycleRunner(km, &loads)
			path := filepath.Join(t.TempDir(), "exit.json")
			args := lifecycleArgs("exit", f, km, path)
			first, code, _ := runLifecycleJSON(t, runner, args)
			if code != 0 {
				t.Fatal(first.Error)
			}
			f.mu.Lock()
			f.finalizeAfter = 0
			f.status = *first.Status
			tc.mutate(&f.status)
			f.mu.Unlock()
			result, code, _ := runLifecycleJSON(t, runner, args)
			if code != 1 || result.Error == "" {
				t.Fatalf("accepted mismatched history: %+v code=%d", result, code)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.submissions) != 1 {
				t.Fatal("submitted after history mismatch")
			}
		})
	}
}

func TestLifecycleRejectsMalformedStoredConfirmation(t *testing.T) {
	km := lifecycleTestKey(t, "63")
	a, _, err := newExitAttempt(km, 50120, 4, "1000")
	if err != nil {
		t.Fatal(err)
	}
	a.Confirmation = &exitConfirmation{ReceiptHeight: "101", ObservedHeight: "100", ObservedBlockID: "block-100-test"}
	path := filepath.Join(t.TempDir(), "exit.json")
	if err := writeExitAttempt(path, *a); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readExitAttempt(path, km.GetAddress(), 50120); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("malformed confirmation accepted: %v", err)
	}
}
