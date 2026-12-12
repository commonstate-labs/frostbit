package indexdb

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestMinerIndexAddressPersistenceAndReset(t *testing.T) {
	var nilDB *IndexDB
	if got, err := nilDB.GetMinerIndexAddresses([]uint32{0, 1}); err != nil || got != nil {
		t.Fatalf("nilDB get = %v, %v", got, err)
	}
	if err := nilDB.PutMinerIndexAddresses(map[uint32]string{0: "0x1"}); err != nil {
		t.Fatalf("nilDB put = %v", err)
	}

	idb, err := New(filepath.Join(t.TempDir(), "indexdb"))
	if err != nil {
		t.Fatalf("open indexdb: %v", err)
	}
	defer idb.Close()

	addr0 := "0x0000000000000000000000000000000000000001"
	addr4 := "0x0000000000000000000000000000000000000004"
	if err := idb.PutMinerIndexAddresses(map[uint32]string{
		0: addr0,
		4: "  " + addr4 + " ",
		5: "",
		6: strings.Repeat("a", maxMinerIndexAddressLen+1),
	}); err != nil {
		t.Fatalf("put initial: %v", err)
	}

	got, err := idb.GetMinerIndexAddresses([]uint32{0, 4, 4, 5, 6, 99})
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(got) != 2 || got[0] != addr0 || got[4] != addr4 {
		t.Fatalf("got = %+v, want {0:%s, 4:%s}", got, addr0, addr4)
	}

	                                              
	if err := idb.PutMinerIndexAddresses(map[uint32]string{0: addr0, 4: addr4}); err != nil {
		t.Fatalf("idempotent put: %v", err)
	}

	                                                                   
	if err := idb.Reset(); err != nil {
		t.Fatalf("reset: %v", err)
	}
	afterReset, err := idb.GetMinerIndexAddresses([]uint32{0, 4})
	if err != nil {
		t.Fatalf("get after reset: %v", err)
	}
	if len(afterReset) != 0 {
		t.Fatalf("expected empty after reset, got %+v", afterReset)
	}
}
