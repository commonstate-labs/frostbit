package txpool

import (
	"testing"

	"dex/config"
	"dex/db"
	"dex/logs"
)

func TestTxPoolQueueRespectsConfiguredMessageQueueSize(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.TxPool.MessageQueueSize = 24576
	cfg.Database.BlockCacheSizeDB = 8 << 20
	logger := logs.NewNodeLogger("txq-test", 0)
	dbMgr, err := db.NewManagerWithConfig(t.TempDir(), logger, cfg)
	if err != nil {
		t.Fatalf("NewManagerWithConfig: %v", err)
	}
	defer dbMgr.Close()

	tp, err := NewTxPoolWithConfig(dbMgr, nil, "0xlocal", logger, cfg)
	if err != nil {
		t.Fatalf("NewTxPoolWithConfig: %v", err)
	}
	if got := cap(tp.Queue.MsgChan); got != 24576 {
		t.Fatalf("MsgChan cap = %d, want 24576", got)
	}
	if got := cap(tp.pendingSaveQueue); got != 24576 {
		t.Fatalf("pendingSaveQueue cap = %d, want 24576", got)
	}
}
