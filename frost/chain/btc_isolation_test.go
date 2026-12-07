package chain

import (
	"bytes"
	"errors"
	"strconv"
	"testing"

	"dex/keys"
	"dex/pb"
	"dex/protocol"
)

func TestBTCIsolationRequiresFinalizedVersionAndReceipt(t *testing.T) {
	valid := protocol.UpgradeReceiptValue(protocol.Upgrade{Version: 3, ActivationHeight: 123, ID: protocol.UpgradeBTCIsolationV3})
	for _, tc := range []struct {
		name, version, receipt string
		active, wantErr        bool
	}{
		{"absent", "", "", false, false}, {"legacy", "1", valid, false, false},
		{"v2", "2", valid, false, false}, {"missing receipt", "3", "", false, true},
		{"valid", "3", valid, true, false}, {"noncanonical version", "03", valid, false, true},
		{"future", strconv.FormatUint(protocol.CurrentVersion+1, 10), valid, false, true},
		{"wrong upgrade", "3", "version=3;activation_height=123;id=other", false, true},
		{"zero height", "3", "version=3;activation_height=0;id=" + protocol.UpgradeBTCIsolationV3, false, true},
		{"noncanonical height", "3", "version=3;activation_height=0123;id=" + protocol.UpgradeBTCIsolationV3, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := func(key string) ([]byte, bool, error) {
				value := tc.receipt
				if key == keys.KeyProtocolVersion() {
					value = tc.version
				}
				return []byte(value), value != "", nil
			}
			active, err := BTCIsolationActive(read)
			if active != tc.active || (err != nil) != tc.wantErr {
				t.Fatalf("active=%v err=%v", active, err)
			}
		})
	}
	_, err := BTCIsolationActive(func(string) ([]byte, bool, error) { return nil, false, errors.New("unavailable") })
	if err == nil {
		t.Fatal("storage error must fail closed")
	}
}

func TestBTCIsolationActiveSupportsNonBTCV3AndLaterVersionWithBoundedReads(t *testing.T) {
	r3EVM := protocol.UpgradeReceiptValue(protocol.Upgrade{Version: 3, ActivationHeight: 20, ID: protocol.UpgradeEVMV4Activate})
	r3BTC := protocol.UpgradeReceiptValue(protocol.Upgrade{Version: 3, ActivationHeight: 20, ID: protocol.UpgradeBTCIsolationV3})
	r4BTC := protocol.UpgradeReceiptValue(protocol.Upgrade{Version: 4, ActivationHeight: 40, ID: protocol.UpgradeBTCIsolationV3})
	r4EVM := protocol.UpgradeReceiptValue(protocol.Upgrade{Version: 4, ActivationHeight: 35, ID: protocol.UpgradeEVMV4Activate})
	r3Init := protocol.UpgradeReceiptValue(protocol.Upgrade{Version: 3, ActivationHeight: 15, ID: protocol.UpgradeEVMV4Init})
	r5BTC := protocol.UpgradeReceiptValue(protocol.Upgrade{Version: 5, ActivationHeight: 50, ID: protocol.UpgradeBTCIsolationV3})

	for _, tc := range []struct {
		name      string
		kv        map[string]string
		wantAct   bool
		wantErr   bool
		wantReads int
	}{
		{
			name:      "51025 v3 evm-v4-activate does not activate BTC isolation",
			kv:        map[string]string{keys.KeyProtocolVersion(): "3", keys.KeyProtocolUpgradeReceipt(3): r3EVM},
			wantAct:   false,
			wantErr:   false,
			wantReads: 2,
		},
		{
			name:      "v5 with btc-isolation at v3 early-stops after reading v3",
			kv:        map[string]string{keys.KeyProtocolVersion(): "5", keys.KeyProtocolUpgradeReceipt(3): r3BTC},
			wantAct:   true,
			wantErr:   false,
			wantReads: 2,
		},
		{
			name: "51025 v4 activates btc-isolation after v3 evm-v4-activate",
			kv: map[string]string{
				keys.KeyProtocolVersion():          "4",
				keys.KeyProtocolUpgradeReceipt(3):  r3EVM,
				keys.KeyProtocolUpgradeReceipt(4):  r4BTC,
			},
			wantAct:   true,
			wantErr:   false,
			wantReads: 3,
		},
		{
			name: "v5 activates btc-isolation at max supported version",
			kv: map[string]string{
				keys.KeyProtocolVersion():         "5",
				keys.KeyProtocolUpgradeReceipt(3): r3Init,
				keys.KeyProtocolUpgradeReceipt(4): r4EVM,
				keys.KeyProtocolUpgradeReceipt(5): r5BTC,
			},
			wantAct:   true,
			wantErr:   false,
			wantReads: 4,
		},
		{
			name: "v4 missing v4 receipt fails closed",
			kv: map[string]string{
				keys.KeyProtocolVersion():         "4",
				keys.KeyProtocolUpgradeReceipt(3): r3EVM,
			},
			wantAct:   false,
			wantErr:   true,
			wantReads: 3,
		},
		{
			name: "v4 invalid v4 receipt fails closed",
			kv: map[string]string{
				keys.KeyProtocolVersion():         "4",
				keys.KeyProtocolUpgradeReceipt(3): r3EVM,
				keys.KeyProtocolUpgradeReceipt(4): "version=4;activation_height=40;id=unknown-upgrade",
			},
			wantAct:   false,
			wantErr:   true,
			wantReads: 3,
		},
		{
			name: "v4 mismatched receipt version number fails closed",
			kv: map[string]string{
				keys.KeyProtocolVersion():         "4",
				keys.KeyProtocolUpgradeReceipt(3): r3EVM,
				keys.KeyProtocolUpgradeReceipt(4): r3BTC,
			},
			wantAct:   false,
			wantErr:   true,
			wantReads: 3,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			read := func(key string) ([]byte, bool, error) {
				reads++
				v, ok := tc.kv[key]
				return []byte(v), ok, nil
			}
			active, err := BTCIsolationActive(read)
			if active != tc.wantAct || (err != nil) != tc.wantErr {
				t.Fatalf("active=%v (want %v) err=%v (wantErr=%v)", active, tc.wantAct, err, tc.wantErr)
			}
			if reads != tc.wantReads {
				t.Fatalf("point reads=%d want %d", reads, tc.wantReads)
			}
		})
	}
}

func TestBTCIsolationIntentsPreventCrossContextReplay(t *testing.T) {
	base := BTCWithdrawPartIntent{Network: 51025, BTCNetwork: "testnet3", ParentID: "parent-A", PartSeq: 1, VaultID: 2, KeyEpoch: 7, Gross: 100000, Fee: 1200, OriginID: bytes.Repeat([]byte{1}, 32), TemplateHash: bytes.Repeat([]byte{2}, 32)}
	want := BTCWithdrawPartJobID(base)
	mutations := []func(*BTCWithdrawPartIntent){
		func(v *BTCWithdrawPartIntent) { v.Network++ }, func(v *BTCWithdrawPartIntent) { v.BTCNetwork = "mainnet" },
		func(v *BTCWithdrawPartIntent) { v.ParentID = "parent-B" }, func(v *BTCWithdrawPartIntent) { v.PartSeq++ },
		func(v *BTCWithdrawPartIntent) { v.VaultID++ }, func(v *BTCWithdrawPartIntent) { v.KeyEpoch++ },
		func(v *BTCWithdrawPartIntent) { v.Gross++ }, func(v *BTCWithdrawPartIntent) { v.Fee++ },
		func(v *BTCWithdrawPartIntent) { v.OriginID = bytes.Repeat([]byte{3}, 32) }, func(v *BTCWithdrawPartIntent) { v.TemplateHash = bytes.Repeat([]byte{4}, 32) },
	}
	for i, mutate := range mutations {
		other := base
		mutate(&other)
		if BTCWithdrawPartJobID(other) == want {
			t.Fatalf("intent mutation %d permitted replay", i)
		}
	}
	origin := BTCOriginID(51025, "testnet3", "tx", 1, false)
	if bytes.Equal(origin, BTCOriginID(51025, "testnet3", "tx", 1, true)) {
		t.Fatal("legacy boundary misrepresented as original deposit")
	}
	if bytes.Equal(origin, BTCOriginID(51025, "mainnet", "tx", 1, false)) {
		t.Fatal("cross network origin reuse")
	}
	parent := &pb.FrostVaultMigrationState{MigrationId: "migration", VaultId: 2, OldEpoch: 7, NewEpoch: 8, BtcProtocolVersion: 3, BtcChildCount: 2, BtcManifestHash: BTCMigrationManifestAccumulate(nil, []byte("A")), BtcTotalInputAmount: "200000", BtcTotalOutputAmount: "198000", BtcTotalFeeAmount: "2000"}
	hash := BTCMigrationManifestIntentHash(51025, "testnet3", parent)
	parent.BtcManifestHash = BTCMigrationManifestAccumulate(nil, []byte("B"))
	if bytes.Equal(hash, BTCMigrationManifestIntentHash(51025, "testnet3", parent)) {
		t.Fatal("changed manifest retained authorization")
	}
	if bytes.Equal(BTCMigrationManifestAccumulate([]byte("A"), []byte("B")), BTCMigrationManifestAccumulate([]byte("B"), []byte("A"))) {
		t.Fatal("manifest order not committed")
	}
}
