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

type formalFailoverNetworkView struct {
	StateView
	chainID uint64
}

func (s *formalFailoverNetworkView) NetworkChainID() uint64 { return s.chainID }

func formalFailoverClaimFixture(t *testing.T, network uint64) (*formalFailoverNetworkView, map[string][]byte, *claimFlowFixture, []string) {
	t.Helper()
	base := map[string][]byte{}
	f := seedClaimFlowState(t, base, "formal-failover-withdraw")
	var vault pb.FrostVaultState
	if err := proto.Unmarshal(base[keys.KeyFrostVaultState("eth", 0)], &vault); err != nil {
		t.Fatal(err)
	}
	vault.CommitteeMembers = []string{"member-a", "member-b", "member-c", "member-d"}
	base[keys.KeyFrostVaultState("eth", 0)] = mustMarshalProto(t, &vault)
	primary, err := chain.WithdrawCoordinator(f.jobID, 1, vault.CommitteeMembers)
	if err != nil {
		t.Fatal(err)
	}
	f.coordinator = primary
	return &formalFailoverNetworkView{StateView: newMemoryStateView(base), chainID: network}, base, f, vault.CommitteeMembers
}

                                                                                
                                                                                
func TestFormalWithdrawFailoverClaimAdmissionDifferential(t *testing.T) {
	for _, network := range []uint64{50120, 51025, 99999} {
		for _, forgedChain := range []uint64{50120, 51025, 99999} {
			for _, actor := range []string{"member-a", "member-b", "member-c", "member-d", "outsider"} {
				t.Run(fmt.Sprintf("network=%d/txChain=%d/%s", network, forgedChain, actor), func(t *testing.T) {
					sv, _, f, _ := formalFailoverClaimFixture(t, network)
					tx := mixedClaimTx(f, "formal-failover-withdraw", "formal-first")
					tx.GetFrostWithdrawClaimTx().Base.FromAddress = actor
					tx.GetFrostWithdrawClaimTx().Base.ChainId = forgedChain
					before := sv.Diff()
					ops, receipt, err := (&FrostWithdrawClaimTxHandler{}).DryRun(tx, sv)
					failoverNetwork := network == protocol.Local20ChainID || network == protocol.ProductionChainID
					want := actor == f.coordinator || failoverNetwork && actor != "outsider"
					if got := err == nil && receipt != nil && receipt.Status == "SUCCEED"; got != want {
						t.Fatalf("admission mismatch want=%t err=%v receipt=%+v", want, err, receipt)
					}
					if !want {
						if len(ops) != 0 || !reflect.DeepEqual(before, sv.Diff()) {
							t.Fatal("rejected claim changed state")
						}
						return
					}
					var job pb.FrostWithdrawJobState
					raw, found, e := sv.Get(keys.KeyFrostWithdrawJob(f.jobID))
					if e != nil || !found || proto.Unmarshal(raw, &job) != nil || job.ClaimHeight != 200 || job.Status != "CLAIMED" {
						t.Fatalf("wrong finalized claim: %+v %v", &job, e)
					}
					reserved, _, _ := sv.Get(keys.KeyFrostVaultReservedBalance("eth", "USDT", 0))
					if string(reserved) != "10" {
						t.Fatalf("Claim duplicated request reservation: %q", reserved)
					}
				})
			}
		}
	}
}

func TestFormalWithdrawFailoverReservationRestartAndExactSettlement(t *testing.T) {
	for _, network := range []uint64{protocol.Local20ChainID, protocol.ProductionChainID} {
		t.Run(fmt.Sprintf("network=%d", network), func(t *testing.T) {
			sv, base, f, members := formalFailoverClaimFixture(t, network)
			backup := members[0]
			if backup == f.coordinator {
				backup = members[1]
			}
			claim := mixedClaimTx(f, "formal-failover-withdraw", "formal-backup-claim")
			claim.GetFrostWithdrawClaimTx().Base.FromAddress = backup
			claim.GetFrostWithdrawClaimTx().Base.ChainId = network
			if _, r, e := (&FrostWithdrawClaimTxHandler{}).DryRun(claim, sv); e != nil || r.Status != "SUCCEED" {
				t.Fatalf("backup claim: %v %+v", e, r)
			}
			                                                                             
			                                                                              
			replay := proto.Clone(claim).(*pb.AnyTx)
			replay.GetFrostWithdrawClaimTx().Base.FromAddress = f.coordinator
			replay.GetFrostWithdrawClaimTx().Base.ExecutedHeight = 240
			before := sv.Diff()
			if ops, r, e := (&FrostWithdrawClaimTxHandler{}).DryRun(replay, sv); e != nil || r.Status != "SUCCEED" || len(ops) != 0 || !reflect.DeepEqual(before, sv.Diff()) {
				t.Fatalf("replay altered reservation: %v %+v", e, r)
			}
			rows := make(map[string][]byte, len(base)+len(sv.Diff()))
			for k, v := range base {
				rows[k] = append([]byte(nil), v...)
			}
			for _, op := range sv.Diff() {
				if op.Del {
					delete(rows, op.Key)
				} else {
					rows[op.Key] = append([]byte(nil), op.Value...)
				}
			}
			restored := &formalFailoverNetworkView{StateView: newMemoryStateView(rows), chainID: network}
			signed := mixedSignedTx(t, rows, f, "formal-failover-withdraw", "formal-signed")
			signed.GetFrostWithdrawSignedTx().Base.FromAddress = members[2]
			signed.GetFrostWithdrawSignedTx().Base.ChainId = network
			signed.GetFrostWithdrawSignedTx().Base.ExecutedHeight = 250
			if _, r, e := (&FrostWithdrawSignedTxHandler{}).DryRun(signed, restored); e != nil || r.Status != "SUCCEED" {
				t.Fatalf("old complete package after restart: %v %+v", e, r)
			}
			assertPermanentWithdrawalDelivery(t, restored, "formal-failover-withdraw", f.jobID)
			reserved, _, _ := restored.Get(keys.KeyFrostVaultReservedBalance("eth", "USDT", 0))
			if string(reserved) != "0" {
				t.Fatalf("settlement reservation=%q", reserved)
			}
			before = restored.Diff()
			duplicate := proto.Clone(signed).(*pb.AnyTx)
			duplicate.GetFrostWithdrawSignedTx().Base.TxId = "formal-signed-relay"
			duplicate.GetFrostWithdrawSignedTx().Base.FromAddress = members[3]
			_, _, _ = (&FrostWithdrawSignedTxHandler{}).DryRun(duplicate, restored)
			if !reflect.DeepEqual(before, restored.Diff()) {
				t.Fatal("duplicate finalization changed ledger")
			}
		})
	}
}

func TestFormalWithdrawFailoverBTCClaimAdmissionDifferential(t *testing.T) {
	for _, isolated := range []bool{false, true} {
		for _, network := range []uint64{50120, 51025, 99999} {
			for _, actorKind := range []string{"primary", "backup", "outsider"} {
				t.Run(fmt.Sprintf("v3=%t/network=%d/%s", isolated, network, actorKind), func(t *testing.T) {
					var f *btcWithdrawValidationFixture
					var claim *pb.FrostWithdrawClaimTx
					if isolated {
						var parent *FrostWithdrawRequest
						f, claim, parent = seedBTCIsolationPrepareFixture(t)
						enableBTCIsolationForTest(t, f.sv)
						f.sv.(interface{ BindNetworkChainID(uint64) }).BindNetworkChainID(network)
						data, e := marshalWithdrawRequest(parent)
						if e != nil {
							t.Fatal(e)
						}
						f.sv.Set(keys.KeyFrostWithdraw(parent.WithdrawID), data)
						uRaw, _, _ := f.sv.Get(keys.KeyFrostBtcUtxo(f.vaultID, f.txID, 0))
						f.sv.Set(keys.KeyFrostBtcUtxoAmount(f.vaultID, f.template.Inputs[0].Amount, f.txID, 0), uRaw)
						var u pb.FrostUtxo
						if e := proto.Unmarshal(uRaw, &u); e != nil {
							t.Fatal(e)
						}
						fee := f.template.Inputs[0].Amount
						for _, out := range f.template.Outputs {
							fee -= out.Amount
						}
						claim.JobId = chain.BTCWithdrawPartJobID(chain.BTCWithdrawPartIntent{Network: network, BTCNetwork: "mainnet", ParentID: parent.WithdrawID, PartSeq: 1, VaultID: f.vaultID, KeyEpoch: f.keyEpoch, Gross: 10000, Fee: fee, OriginID: u.OriginId, TemplateHash: f.template.TemplateHash()})
						cfgRaw, _, _ := f.sv.Get(keys.KeyFrostVaultConfig("btc", 0))
						var cfg pb.FrostVaultConfig
						if e := proto.Unmarshal(cfgRaw, &cfg); e != nil {
							t.Fatal(e)
						}
						cfg.DepositDexChainId = network
						f.sv.Set(keys.KeyFrostVaultConfig("btc", 0), mustMarshalProto(t, &cfg))
					} else {
						f = newBTCWithdrawValidationFixture(t)
						claim = f.claimTx(t, f.template).GetFrostWithdrawClaimTx()
					}
					primary, e := chain.WithdrawCoordinator(claim.JobId, claim.KeyEpoch, f.committee)
					if e != nil {
						t.Fatal(e)
					}
					actor := primary
					if actorKind == "backup" {
						for _, member := range f.committee {
							if member != primary {
								actor = member
								break
							}
						}
					}
					if actorKind == "outsider" {
						actor = "not-a-member"
					}
					claim.Base.FromAddress = actor
					claim.Base.ChainId = network
					sv := &formalFailoverNetworkView{StateView: f.sv, chainID: network}
					before := sv.Diff()
					tx := &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawClaimTx{FrostWithdrawClaimTx: claim}}
					_, receipt, err := (&FrostWithdrawClaimTxHandler{}).DryRun(tx, sv)
					failoverNetwork := network == protocol.Local20ChainID || network == protocol.ProductionChainID
					want := actorKind == "primary" || failoverNetwork && actorKind == "backup"
					if got := err == nil && receipt != nil && receipt.Status == "SUCCEED"; got != want {
						t.Fatalf("BTC first Claim want=%t err=%v receipt=%+v", want, err, receipt)
					}
					if !want {
						if !reflect.DeepEqual(before, sv.Diff()) {
							t.Fatal("rejected BTC Claim mutated state")
						}
						return
					}
					lock, ok, err := sv.Get(keys.KeyFrostBtcLockedUtxo(f.vaultID, f.txID, 0))
					if err != nil || !ok || string(lock) != claim.JobId {
						t.Fatalf("input reservation missing: %q %v", lock, err)
					}
					before = sv.Diff()
					claim.Base.FromAddress = primary
					_, _, _ = (&FrostWithdrawClaimTxHandler{}).DryRun(tx, sv)
					if !reflect.DeepEqual(before, sv.Diff()) {
						t.Fatal("BTC Claim replay changed reservation")
					}
				})
			}
		}
	}
}
