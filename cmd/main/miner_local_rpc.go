package main

import (
	"crypto/rand"
	"dex/minerrpc"
	"dex/pb"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"time"
)

func startLocalMinerRPC(node *NodeInstance) (*http.Server, error) {
	if node.HandlerManager == nil || node.DataPath == "" {
		return nil, fmt.Errorf("local miner RPC dependencies unavailable")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*http.Server, error) { _ = listener.Close(); return nil, err }
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return fail(err)
	}
	dataPath, err := filepath.Abs(node.DataPath)
	if err != nil {
		return fail(err)
	}
	keystore := node.KeystorePath
	if keystore != "" {
		keystore, err = filepath.Abs(keystore)
		if err != nil {
			return fail(err)
		}
	}
	chainID := node.NetworkChainID
	if chainID == 0 {
		chainID = pb.GetDefaultChainID()
	}
	if err := minerrpc.EnsurePrivateDirectory(dataPath); err != nil {
		return fail(fmt.Errorf("protect miner CLI data directory: %w", err))
	}
	m := minerrpc.Manifest{SchemaVersion: minerrpc.SchemaVersion, NodeURL: "http://" + listener.Addr().String(), Address: node.Address, ChainID: chainID, Endpoint: nodeAdvertiseAddr(node), Token: hex.EncodeToString(key), StateDir: filepath.Join(dataPath, "miner-cli-state"), Keystore: keystore}
	if err := minerrpc.EnsurePrivateDirectory(m.StateDir); err != nil {
		return fail(fmt.Errorf("create private miner CLI state directory: %w", err))
	}
	server := &http.Server{Handler: minerrpc.Guard(listener.Addr().String(), m.Token, node.HandlerManager.LocalMinerRPCHandler(chainID)), ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8192}
	if err := minerrpc.Write(filepath.Join(dataPath, minerrpc.ManifestName), m); err != nil {
		return fail(fmt.Errorf("write private miner CLI configuration: %w", err))
	}
	                                                                         
	                                                                 
	limited := &guardedListener{Listener: listener, guard: newConnectionGuard(8, 8, nil)}
	go func() { _ = server.Serve(limited) }()
	return server, nil
}
