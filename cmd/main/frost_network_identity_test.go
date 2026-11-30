package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"dex/config"
	"dex/db"
	"dex/logs"
)

func TestFrostRuntimeTrustedNetworkRequiredBeforeOpeningStore(t *testing.T) {
	cfg := &config.Config{}
	cfg.Frost.Enabled = true
	manager, store, err := prepareFrostRuntime(&NodeInstance{}, cfg, false)
	if err == nil || !strings.Contains(err.Error(), "trusted network identity") || manager != nil || store != nil {
		t.Fatalf("unbound runtime reached local storage: manager=%v store=%v err=%v", manager, store, err)
	}
}

func TestFrostRuntimeTrustedNetworkReachesProductionManager(t *testing.T) {
	logger := logs.NewNodeLogger("network-binding", 0)
	dbm, err := db.NewManager(t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}
	defer dbm.Close()
	dbm.InitWriteQueue(128, time.Hour)
	cfg := &config.Config{}
	cfg.Frost.Enabled = true
	node := &NodeInstance{DBManager: dbm, NetworkChainID: 50120, Address: "network-binding", Logger: logger}
	manager, _, err := prepareFrostRuntime(node, cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Start(context.Background()); err != nil {
		t.Fatalf("trusted genesis identity did not reach runtime state reader: %v", err)
	}
	manager.Stop()
}
