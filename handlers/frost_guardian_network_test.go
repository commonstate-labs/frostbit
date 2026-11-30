package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"dex/frost/guardian"
)

func TestFrostGuardianTrustedNetworkBinding(t *testing.T) {
	hm, dbm := newFrostQueryTestHandler(t)
	defer dbm.Close()
	request, _ := json.Marshal(guardian.Request{Chain: "btc", Epoch: 2, JobID: "withdraw_test", TemplateHash: make([]byte, 32)})
	response := httptest.NewRecorder()
	hm.HandleFrostGuardianIntent(response, httptest.NewRequest(http.MethodPost, "/frost/guardian/intent", bytes.NewReader(request)))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("unbound guardian status=%d", response.Code)
	}
	if err := hm.BindFrostGuardianNetwork(0); err == nil {
		t.Fatal("zero network identity was bound")
	}
	if err := hm.BindFrostGuardianNetwork(50120); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := hm.BindFrostGuardianNetwork(50120); err != nil {
				t.Error(err)
			}
			if err := hm.BindFrostGuardianNetwork(51025); err == nil {
				t.Error("guardian network rebound")
			}
			if hm.frostGuardianReader.Load().NetworkChainID() != 50120 {
				t.Error("guardian reader identity changed")
			}
		}()
	}
	wg.Wait()
}
