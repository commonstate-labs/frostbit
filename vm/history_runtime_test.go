package vm

import (
	"dex/db"
	"dex/keys"
	"dex/witness"
	"errors"
	"testing"
)

type historyWitnessReloadDB struct {
	*db.Manager
	failPrefix string
	corrupt    bool
}

func (d *historyWitnessReloadDB) Scan(prefix string) (map[string][]byte, error) {
	if prefix == d.failPrefix {
		if d.corrupt {
			return map[string][]byte{prefix + "broken": {0xff, 0xff}}, nil
		}
		return nil, errors.New("injected witness recovery read failure")
	}
	return d.Manager.Scan(prefix)
}

func TestHistoryRuntimeWitnessReloadFailureStaysRetryable(t *testing.T) {
	for _, prefix := range []string{keys.KeyWitnessInfoPrefix(), keys.KeyRechargeRequestPrefix(), keys.KeyChallengeRecordPrefix()} {
		for _, corrupt := range []bool{false, true} {
			x, manager, _, _ := newHistoryPendingVMFixture(t, true, 0)
			reader := &historyWitnessReloadDB{Manager: manager.Manager, failPrefix: prefix, corrupt: corrupt}
			x.DB = reader
			x.SetWitnessService(witness.NewService(witness.DefaultConfig()))
			if err := x.RefreshHistoryRuntime(); err == nil {
				t.Fatalf("prefix %s corrupt=%v reported successful rebuild", prefix, corrupt)
			}
			if !x.historyRecoveryNeeded {
				t.Fatal("failed reload lost its retry marker")
			}
			reader.failPrefix = ""
			x.mu.Lock()
			err := x.recoverHistoryPending()
			x.mu.Unlock()
			if err != nil || x.historyRecoveryNeeded {
				t.Fatalf("read recovery did not clear marker: %v", err)
			}
		}
	}
}
