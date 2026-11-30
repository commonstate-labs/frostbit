package adapters

import (
	"testing"

	"dex/frost/runtime/types"
)

type networkNoIOGetter struct{}

func (networkNoIOGetter) Get(string) ([]byte, error)             { panic("identity must not read DB") }
func (networkNoIOGetter) Scan(string) (map[string][]byte, error) { panic("identity must not scan DB") }

func TestStateDBReaderTrustedNetworkIsBoundWithoutIO(t *testing.T) {
	for _, id := range []uint64{0, 50120, 51025, ^uint64(0)} {
		reader := NewNetworkStateDBReader(networkNoIOGetter{}, id)
		var narrow types.ChainStateReader = reader
		if got := types.NetworkChainID(narrow); got != id {
			t.Fatalf("bound %d, got %d", id, got)
		}
	}
	if types.NetworkChainID(NewStateDBReader(networkNoIOGetter{})) != 0 {
		t.Fatal("unbound reader invented a network identity")
	}
}
