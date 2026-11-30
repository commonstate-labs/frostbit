package main

import (
	"dex/handlers"
	"dex/minerrpc"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalMinerRPCPublishesPrivateConfigAndRevokesOnClose(t *testing.T) {
	node := &NodeInstance{Address: "0x" + strings.Repeat("1", 40), AdvertiseAddr: "192.0.2.1:6000", Port: "6000", NetworkChainID: 1, DataPath: t.TempDir(), HandlerManager: &handlers.HandlerManager{}}
	client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: time.Second}
	defer client.CloseIdleConnections()
	request := func(m minerrpc.Manifest, token string) (int, error) {
		r, _ := http.NewRequest("GET", m.NodeURL+"/miner/status", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		res, err := client.Do(r)
		if err != nil {
			return 0, err
		}
		defer res.Body.Close()
		io.Copy(io.Discard, res.Body)
		return res.StatusCode, nil
	}
	first, err := startLocalMinerRPC(node)
	if err != nil {
		t.Fatal(err)
	}
	m1, err := minerrpc.Load(filepath.Join(node.DataPath, minerrpc.ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	if code, err := request(m1, m1.Token); err != nil || code == 403 {
		t.Fatalf("authenticated request code=%d err=%v", code, err)
	}
	first.Close()
	if _, err := request(m1, m1.Token); err == nil {
		t.Fatal("closed listener still accepts credential")
	}
	second, err := startLocalMinerRPC(node)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	m2, err := minerrpc.Load(filepath.Join(node.DataPath, minerrpc.ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	if m2.Token == m1.Token {
		t.Fatal("credential reused across restarts")
	}
	if code, err := request(m2, m1.Token); err != nil || code != 403 {
		t.Fatalf("old token code=%d err=%v", code, err)
	}
}
