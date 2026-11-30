package runtime

import (
	"context"
	"testing"

	"dex/frost/runtime/types"
	"dex/logs"
)

type unboundRuntimeReader struct{ ChainStateReader }

func TestManagerTrustedNetworkRequiredBeforeStarting(t *testing.T) {
	m := NewManager(ManagerConfig{NodeID: "test-node"}, ManagerDeps{
		StateReader: unboundRuntimeReader{newFakeStateReader()}, Logger: logs.NewNodeLogger("network-test", 0),
		VaultProvider: newFakeVaultProvider(), AdapterFactory: newFakeAdapterFactory(),
	})
	if err := m.Start(context.Background()); err == nil || m.IsRunning() {
		t.Fatalf("unbound manager started: %v", err)
	}
}

func TestSigningPrefetchPreservesTrustedNetwork(t *testing.T) {
	reader := newFakeStateReader()
	prefetch := signingPrefetchReader{ChainStateReader: reader}
	if types.NetworkChainID(prefetch) != reader.NetworkChainID() {
		t.Fatal("prefetch dropped the trusted network capability")
	}
	if types.NetworkChainID(signingPrefetchReader{ChainStateReader: unboundRuntimeReader{reader}}) != 0 {
		t.Fatal("prefetch invented a network identity")
	}
}
