package vm

import (
	"fmt"
	"reflect"
	"testing"

	"dex/frost/chain"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"google.golang.org/protobuf/proto"
)

func TestWithdrawFailoverLegacyBTCAdmissionAndReplay(t *testing.T) {
	for _, network := range []uint64{50120, 51025, 99999} {
		for _, actor := range []string{"backup", "outsider"} {
			t.Run(fmt.Sprintf("%d/%s", network, actor), func(t *testing.T) {
				f := newBTCWithdrawValidationFixture(t)
				f.sv.(interface{ BindNetworkChainID(uint64) }).BindNetworkChainID(network)
				tx := f.claimTx(t, f.template)
				claim := tx.GetFrostWithdrawClaimTx()
				primary := claim.Base.FromAddress
				claim.Base.ChainId = 50120                                                      
				claim.Base.FromAddress = "outsider"
				if actor == "backup" {
					for _, m := range f.committee {
						if m != primary {
							claim.Base.FromAddress = m
							break
						}
					}
				}
				before := f.sv.Diff()
				_, receipt, err := (&FrostWithdrawClaimTxHandler{}).DryRun(tx, f.sv)
				want := protocol.WithdrawFailoverEnabledChain(network) && actor == "backup"
				if got := err == nil && receipt.Status == "SUCCEED"; got != want {
					t.Fatalf("admission want=%v got=%v err=%v", want, got, err)
				}
				if !want {
					if !reflect.DeepEqual(before, f.sv.Diff()) {
						t.Fatal("rejected Claim wrote state")
					}
					return
				}
				before = f.sv.Diff()
				claim.Base.FromAddress = primary
				claim.Base.ExecutedHeight += 50
				ops, receipt, err := (&FrostWithdrawClaimTxHandler{}).DryRun(tx, f.sv)
				if err != nil || receipt.Status != "SUCCEED" || len(ops) != 0 || !reflect.DeepEqual(before, f.sv.Diff()) {
					t.Fatalf("legacy authorized replay changed reservation: %v", err)
				}
			})
		}
	}
}

func TestWithdrawFailoverBTCV3ReservesOnceAndRetainsReplayOwner(t *testing.T) {
	f, claim, parent := seedBTCIsolationPrepareFixture(t)
	enableBTCIsolationForTest(t, f.sv)
	f.sv.(interface{ BindNetworkChainID(uint64) }).BindNetworkChainID(50120)
	var cfg pb.FrostVaultConfig
	cfgRaw, _, _ := f.sv.Get(keys.KeyFrostVaultConfig("btc", 0))
	if err := proto.Unmarshal(cfgRaw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.DepositDexChainId = 50120
	f.sv.Set(keys.KeyFrostVaultConfig("btc", 0), mustMarshalProto(t, &cfg))
	var input pb.FrostUtxo
	inputRaw, _, _ := f.sv.Get(keys.KeyFrostBtcUtxo(f.vaultID, f.txID, 0))
	if err := proto.Unmarshal(inputRaw, &input); err != nil {
		t.Fatal(err)
	}
	fee := f.template.Inputs[0].Amount
	for _, output := range f.template.Outputs {
		fee -= output.Amount
	}
	claim.JobId = chain.BTCWithdrawPartJobID(chain.BTCWithdrawPartIntent{Network: 50120, BTCNetwork: "mainnet", ParentID: parent.WithdrawID, PartSeq: 1, VaultID: f.vaultID, KeyEpoch: f.keyEpoch, Gross: 10000, Fee: fee, OriginID: input.OriginId, TemplateHash: f.template.TemplateHash()})
	primary, _ := chain.WithdrawCoordinator(claim.JobId, f.keyEpoch, f.committee)
	for _, member := range f.committee {
		if member != primary {
			claim.Base.FromAddress = member
			break
		}
	}
	claim.Base.ChainId = 50120
	parentRaw, err := marshalWithdrawRequest(parent)
	if err != nil {
		t.Fatal(err)
	}
	f.sv.Set(keys.KeyFrostWithdraw(parent.WithdrawID), parentRaw)
	f.sv.Set(keys.KeyFrostBtcUtxoAmount(f.vaultID, f.template.Inputs[0].Amount, f.txID, 0), inputRaw)
	tx := &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawClaimTx{FrostWithdrawClaimTx: claim}}
	if _, receipt, err := (&FrostWithdrawClaimTxHandler{}).DryRun(tx, f.sv); err != nil || receipt.Status != "SUCCEED" {
		t.Fatalf("backup v3 Claim: %v", err)
	}
	before := f.sv.Diff()
	if _, receipt, err := (&FrostWithdrawClaimTxHandler{}).DryRun(tx, f.sv); err != nil || receipt.Status != "SUCCEED" || !reflect.DeepEqual(before, f.sv.Diff()) {
		t.Fatalf("backup owner replay: %v", err)
	}
	claim.Base.FromAddress = primary
	if _, receipt, err := (&FrostWithdrawClaimTxHandler{}).DryRun(tx, f.sv); err == nil || receipt.Status != "FAILED" || !reflect.DeepEqual(before, f.sv.Diff()) {
		t.Fatal("v3 recorded owner restriction was weakened")
	}
	state, err := readBTCIsolationParent(f.sv, parent.WithdrawID)
	if err != nil || state.BtcClaimedAmount != "10000" || state.BtcUnallocatedAmount != "10000" || state.BtcNextPartSeq != 2 {
		t.Fatalf("child reserved more than once: %+v %v", state, err)
	}
}
