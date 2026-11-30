package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

                                                                               
                                                                
func writeLocalScenarioJSON(path string, record any) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".local-simulation-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}

const localFutureIntentFile = "local-simulator-future.json"

func (w *localFutureWorker) load(path string, node *NodeInstance) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		w.intent = localFutureIntent{}
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	const maxBytes = 4096
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return err
	}
	var record localFutureIntent
	if len(raw) > maxBytes || json.Unmarshal(raw, &record) != nil {
		return fmt.Errorf("invalid futures intent at %s", path)
	}
	if record.Owner != node.Address || record.Pair != w.pair.pairKey() || record.Maker != w.maker {
		return fmt.Errorf("unexpected futures intent owner, pair or role at %s", path)
	}
	needsTarget := record.Leg == localSpotCancel || record.Leg == localFutureCancel ||
		record.Leg == localMarginAdd || record.Leg == localMarginRemove
	tx, _, _ := w.build(node, record)
	if tx == nil || (record.Target != "") != needsTarget || tx.GenerateTxID() != record.TxID {
		return fmt.Errorf("futures intent differs from its transaction at %s", path)
	}
	w.intent = record
	return nil
}
