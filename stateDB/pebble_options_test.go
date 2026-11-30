package statedb

import "testing"

func TestPebbleStoreOptionsPassThroughAndClampROCheckpoint(t *testing.T) {
	liveCfg := Config{
		TableCacheShards: 4,
		BlockCacheSize:   512 << 20,
		MemTableSize:     32 << 20,
		NumCompactors:    4,
		MaxOpenFiles:     2048,
	}
	opts := pebbleStoreOptions(false, liveCfg)
	defer opts.Cache.Unref()
	if opts.ReadOnly {
		t.Fatal("live store must not be read-only")
	}
	if opts.MaxOpenFiles != 2048 || opts.MemTableSize != 32<<20 || opts.Cache.MaxSize() != 512<<20 {
		t.Fatalf("live options mismatch: open=%d memtable=%d cache=%d", opts.MaxOpenFiles, opts.MemTableSize, opts.Cache.MaxSize())
	}
	if opts.MaxConcurrentCompactions == nil || opts.MaxConcurrentCompactions() != 4 {
		t.Fatal("NumCompactors was not passed to Pebble")
	}

	roCfg := clampReadOnlyCheckpointConfig(liveCfg)
	roOpts := pebbleStoreOptions(true, roCfg)
	defer roOpts.Cache.Unref()
	if !roOpts.ReadOnly {
		t.Fatal("checkpoint store must be read-only")
	}
	if roOpts.Cache.MaxSize() != roCheckpointMaxBlockCache || roOpts.MaxOpenFiles != roCheckpointMaxOpenFiles {
		t.Fatalf("RO checkpoint not clamped: cache=%d open=%d", roOpts.Cache.MaxSize(), roOpts.MaxOpenFiles)
	}
}
