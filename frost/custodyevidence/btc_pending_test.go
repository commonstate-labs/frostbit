package custodyevidence

import (
	"strings"
	"testing"

	"dex/keys"
)

func TestPendingBTCWithdrawalMarkerFailsClosedWithoutClaim(t *testing.T) {
	txid := strings.Repeat("ab", 32)
	state := map[string][]byte{keys.KeyFrostBtcPendingInternalTx(txid): []byte("missing-job")}
	get := func(key string) ([]byte, bool, error) {
		value, ok := state[key]
		return value, ok, nil
	}
	if _, err := InternalBTCOutputs(get, txid); err == nil {
		t.Fatal("pending marker without its claimed job must fail closed")
	}
	if outputs, err := InternalBTCOutputs(get, strings.Repeat("cd", 32)); err != nil || outputs.Pending || len(outputs.InternalVouts) != 0 {
		t.Fatalf("unknown transaction must stay external: outputs=%+v err=%v", outputs, err)
	}
}