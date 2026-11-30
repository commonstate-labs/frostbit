package vm

import (
	"bytes"
	"dex/formal/itftrace"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"dex/frost/artifact"
	"dex/frost/chain"
	"dex/frost/chain/btc"
	"dex/frost/custodyevidence"
	"dex/keys"
	"dex/pb"
	"dex/utils"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
	"github.com/btcsuite/btcd/btcutil"
	"github.com/btcsuite/btcd/chaincfg"
	"google.golang.org/protobuf/proto"
)

func TestFormalCustodyBTCActualSignedPersistsClassification(t *testing.T) {
	sv, signed := btcDualSignedFixture(t)
	if _, receipt, err := (&FrostWithdrawSignedTxHandler{}).DryRun(&pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawSignedTx{FrostWithdrawSignedTx: signed}}, sv); err != nil || receipt == nil || receipt.Status != "SUCCEED" {
		t.Fatalf("real BTC dual-Signed: %v %+v", err, receipt)
	}
	template, err := btc.FromJSON(signed.TemplateData)
	if err != nil {
		t.Fatal(err)
	}
	id, err := template.TxID()
	if err != nil {
		t.Fatal(err)
	}
	want := []uint32{uint32(len(template.Outputs) - 1)}
	before, err := custodyevidence.InternalBTCOutputs(sv.Get, id)
	if err != nil || !before.KnownArtifact || !reflect.DeepEqual(before.InternalVouts, want) {
		t.Fatalf("actual Signed classification: %+v %v", before, err)
	}
	                                                                              
	                                                                            
	if _, live, err := sv.Get(keys.KeyFrostBtcUtxo(signed.VaultId, id, want[0])); err != nil || !live {
		t.Fatalf("real Signed did not create live change to spend: %v", err)
	}
	rows := formalBTCRows(t, sv)
	removedArchives := 0
	for k := range rows {
		if strings.Contains(k, "archive_") || strings.Contains(k, "btc_utxo") || k == keys.KeyFrostWithdrawJob(signed.JobId) {
			if strings.Contains(k, "archive_") {
				removedArchives++
			}
			delete(rows, k)
		}
	}
	if removedArchives == 0 {
		t.Fatal("fixture did not actually remove cold archives")
	}
	restored := newMemoryStateView(rows)
	after, err := custodyevidence.InternalBTCOutputs(restored.Get, id)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("spent/pruned change lost classification: %+v %v", after, err)
	}
}

                                                                             
                                                                            
                                                                              
func formalCustodyBTCOutputFixture(t *testing.T, migration bool, vout uint32) (StateView, *pb.RechargeRequest, *btc.BTCTemplate, string) {
	t.Helper()
	sv := newMemoryStateView(map[string][]byte{})
	req := seedBTCRechargeFinalizationTest(t, sv, fmt.Sprintf("formal-btc-%t-%d", migration, vout), pb.RechargeRequestStatus_RECHARGE_CHALLENGE_PERIOD)
	address, err := btcutil.NewAddressTaproot(req.NativeScript[2:], &chaincfg.MainNetParams)
	if err != nil {
		t.Fatal(err)
	}
	template := &btc.BTCTemplate{Version: 2, VaultID: 0, KeyEpoch: 1,
		Inputs:      []btc.TxInput{{TxID: strings.Repeat("b", 64), Amount: 100000, Sequence: btc.DefaultSequence}},
		Outputs:     []btc.TxOutput{{Address: address.EncodeAddress(), Amount: 10000}, {Address: address.EncodeAddress(), Amount: 89000}},
		WithdrawIDs: []string{strings.Repeat("c", 64)}}
	if migration {
		template.Outputs = template.Outputs[:1]
		template.WithdrawIDs = nil
	}
	btcDualDecorateTemplate(t, template)
	raw, err := template.BuildSignedRawTx([][]byte{make([]byte, 64)}, [][]byte{make([]byte, 64)})
	if err != nil {
		t.Fatal(err)
	}
	id, err := template.TxID()
	if err != nil {
		t.Fatal(err)
	}
	data, err := template.ToJSON()
	if err != nil {
		t.Fatal(err)
	}
	kind, epoch, source := artifact.KindWithdraw, uint64(1), "formal-btc-permanent-job"
	if migration {
		kind, epoch, source = artifact.KindMigration, 2, "formal-btc-permanent-sweep"
	}
	if _, err := storeFrostArtifact(sv, artifact.Metadata{ArtifactID: id, Kind: kind, Chain: "btc", VaultID: 0, Epoch: epoch, Height: 1, SourceID: source}, raw); err != nil {
		t.Fatal(err)
	}
	if migration {
		sv.Set(keys.KeyFrostPermanentMigration(source), mustMarshalProto(t, &pb.FrostVaultMigrationArchive{
			RawTx: raw, InputSigs: [][]byte{make([]byte, 64)}, GuardianSigs: [][]byte{make([]byte, 64), make([]byte, 64)},
			State: &pb.FrostVaultMigrationState{MigrationId: source, Chain: "btc", VaultId: 0, OldEpoch: 1, NewEpoch: 2, Status: "SIGNED", TemplateData: data, TemplateHash: template.TemplateHash()},
		}))
	} else {
		sv.Set(keys.KeyFrostPermanentWithdrawJob(source), mustMarshalProto(t, &pb.FrostWithdrawJobState{JobId: source, Chain: "btc", VaultId: 0, KeyEpoch: 1, Status: "SIGNED", TemplateData: data, TemplateHash: template.TemplateHash(), WithdrawIds: template.WithdrawIDs}))
	}
	_, oldLock, err := rechargeNativeLockIdentity("btc", req.NativeTxHash, req.NativeVout)
	if err != nil {
		t.Fatal(err)
	}
	sv.Del(oldLock)
	req.NativeChain, req.NativeTxHash, req.NativeVout = "btc", id, vout
	req.Amount = fmt.Sprint(template.Outputs[vout].Amount)
	sv.Set(keys.KeyRechargeRequest(req.RequestId), mustMarshalProto(t, req))
	_, lock, err := rechargeNativeLockIdentity("btc", id, vout)
	if err != nil {
		t.Fatal(err)
	}
	sv.Set(lock, []byte(req.RequestId))
	return sv, req, template, source
}

func TestFormalCustodyBTCInternalVersusPaymentDifferential(t *testing.T) {
	for _, tc := range []struct {
		name      string
		migration bool
		vout      uint32
		internal  bool
	}{
		{"withdraw-change", false, 1, true}, {"migration-sweep", true, 0, true}, {"ordinary-signed-payment", false, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sv, req, _, _ := formalCustodyBTCOutputFixture(t, tc.migration, tc.vout)
			classified, err := custodyevidence.InternalBTCOutputs(sv.Get, req.NativeTxHash)
			if err != nil || !classified.KnownArtifact || slices.Contains(classified.InternalVouts, req.NativeVout) != tc.internal {
				t.Fatalf("classification %+v %v", classified, err)
			}
			if tc.internal {
				before := formalBTCRows(t, sv)
				tx := &pb.WitnessRequestTx{Base: &pb.BaseMessage{TxId: "formal-btc-rejected", FromAddress: req.ReceiverAddress}, NativeChain: "btc", NativeTxHash: req.NativeTxHash, NativeVout: req.NativeVout, NativeScript: req.NativeScript, ReceiverAddress: req.ReceiverAddress, Amount: req.Amount}
				_, receipt, err := (&WitnessRequestTxHandler{}).DryRun(&pb.AnyTx{Content: &pb.AnyTx_WitnessRequestTx{WitnessRequestTx: tx}}, sv)
				if receipt == nil || receipt.Status != "FAILED" || !strings.Contains(receipt.Error, "custody") {
					t.Fatalf("internal admission guard missing: %v %+v", err, receipt)
				}
				if !reflect.DeepEqual(before, formalBTCRows(t, sv)) {
					t.Fatal("internal admission changed state")
				}
			}
			                                                                        
			                                                                    
			if err := applyRechargeFinalized(sv, req, 251, 1); err != nil {
				t.Fatal(err)
			}
			stored := requesterBondStored(t, sv, req.RequestId)
			wantSupply := "0"
			wantStatus := pb.RechargeRequestStatus_RECHARGE_REJECTED
			if !tc.internal {
				wantSupply = req.Amount
				wantStatus = pb.RechargeRequestStatus_RECHARGE_FINALIZED
			}
			if stored.Status != wantStatus || formalRewardSupply(t, sv, req.TokenAddress) != wantSupply || GetBalance(sv, req.ReceiverAddress, req.TokenAddress).Balance != wantSupply {
				t.Fatalf("wrong credit boundary: status=%s supply=%s balance=%s", stored.Status, formalRewardSupply(t, sv, req.TokenAddress), GetBalance(sv, req.ReceiverAddress, req.TokenAddress).Balance)
			}
			if _, found, _ := sv.Get(keys.KeyRechargeCredited(req.RequestId)); found == tc.internal {
				t.Fatal("credited marker disagrees with internal classification")
			}
		})
	}
}

func TestFormalCustodyBTCPermanentCorruptionFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name      string
		migration bool
		mutate    func(*testing.T, StateView, *pb.RechargeRequest, *btc.BTCTemplate, string)
	}{
		{"missing-meta", false, func(t *testing.T, sv StateView, r *pb.RechargeRequest, _ *btc.BTCTemplate, _ string) {
			sv.Del(keys.KeyFrostArtifactMeta(r.NativeTxHash))
		}},
		{"missing-raw", false, func(t *testing.T, sv StateView, r *pb.RechargeRequest, _ *btc.BTCTemplate, _ string) {
			sv.Del(keys.KeyFrostPermanentArtifact(r.NativeTxHash))
		}},
		{"missing-original-template", false, func(t *testing.T, sv StateView, _ *pb.RechargeRequest, _ *btc.BTCTemplate, s string) {
			sv.Del(keys.KeyFrostPermanentWithdrawJob(s))
		}},
		{"withdraw-epoch", false, func(t *testing.T, sv StateView, _ *pb.RechargeRequest, b *btc.BTCTemplate, s string) {
			var j pb.FrostWithdrawJobState
			raw, _, _ := sv.Get(keys.KeyFrostPermanentWithdrawJob(s))
			if err := unmarshalProtoCompat(raw, &j); err != nil {
				t.Fatal(err)
			}
			j.KeyEpoch++
			sv.Set(keys.KeyFrostPermanentWithdrawJob(s), mustMarshalProto(t, &j))
		}},
		{"sweep-new-epoch", true, func(t *testing.T, sv StateView, _ *pb.RechargeRequest, _ *btc.BTCTemplate, s string) {
			var a pb.FrostVaultMigrationArchive
			raw, _, _ := sv.Get(keys.KeyFrostPermanentMigration(s))
			if err := unmarshalProtoCompat(raw, &a); err != nil {
				t.Fatal(err)
			}
			a.State.NewEpoch++
			sv.Set(keys.KeyFrostPermanentMigration(s), mustMarshalProto(t, &a))
		}},
		{"sweep-old-epoch", true, func(t *testing.T, sv StateView, _ *pb.RechargeRequest, _ *btc.BTCTemplate, s string) {
			var a pb.FrostVaultMigrationArchive
			raw, _, _ := sv.Get(keys.KeyFrostPermanentMigration(s))
			if err := unmarshalProtoCompat(raw, &a); err != nil {
				t.Fatal(err)
			}
			a.State.OldEpoch++
			sv.Set(keys.KeyFrostPermanentMigration(s), mustMarshalProto(t, &a))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vout := uint32(1)
			if tc.migration {
				vout = 0
			}
			sv, r, b, s := formalCustodyBTCOutputFixture(t, tc.migration, vout)
			tc.mutate(t, sv, r, b, s)
			if _, err := custodyevidence.InternalBTCOutputs(sv.Get, r.NativeTxHash); err == nil {
				t.Fatal("partial/corrupt permanent evidence treated as external deposit")
			}
			before := formalBTCRows(t, sv)
			if err := applyRechargeFinalized(sv, r, 251, 1); err == nil {
				t.Fatal("unreadable permanent evidence finalized")
			}
			if !reflect.DeepEqual(before, formalBTCRows(t, sv)) {
				t.Fatal("corrupt permanent evidence left partial state")
			}
		})
	}
	sv, r, _, _ := formalCustodyBTCOutputFixture(t, false, 1)
	sv.Del(keys.KeyFrostArtifactMeta(r.NativeTxHash))
	sv.Del(keys.KeyFrostPermanentArtifact(r.NativeTxHash))
	unknown, err := custodyevidence.InternalBTCOutputs(sv.Get, r.NativeTxHash)
	if err != nil || unknown.KnownArtifact || len(unknown.InternalVouts) != 0 {
		t.Fatalf("all absent external tx should be unknown %+v %v", unknown, err)
	}
}

func formalBTCRows(t *testing.T, sv StateView) map[string][]byte {
	t.Helper()
	rows, err := sv.Scan("")
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range rows {
		rows[k] = bytes.Clone(v)
	}
	return rows
}

                                                                            
                                                                              
                                                                             
func TestFormalCustodyBTCITFDifferential(t *testing.T) {
	traceRoot := os.Getenv("DEX_FORMAL_ITF_BTC_INTERNAL")
	if traceRoot == "" {
		t.Skip("run formal/formal_btc_internal_output.ps1 to generate model traces")
	}
	for _, tc := range []struct {
		name       string
		kind       int64
		operations []string
	}{
		{"spentChangeCannotRechargeTest", 2, []string{"init", "select", "spend", "credit"}},
		{"spentMigrationCannotRechargeTest", 3, []string{"init", "select", "spend", "credit"}},
		{"registeredPayoutStillDepositsTest", 1, []string{"init", "select", "credit"}},
		{"spentExternalCannotDoubleCreditTest", 0, []string{"init", "select", "credit", "spend", "restart", "credit"}},
		{"corruptArtifactFailsClosedTest", 1, []string{"init", "select", "credit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paths, err := filepath.Glob(filepath.Join(traceRoot, tc.name+"_*.itf.json"))
			if err != nil || len(paths) != 1 {
				t.Fatalf("expected exactly one retained trace: paths=%v err=%v", paths, err)
			}
			trace, err := itftrace.Load(paths[0])
			if err != nil {
				t.Fatal(err)
			}
			if len(trace.States) != len(tc.operations) {
				t.Fatalf("trace edges=%d expected=%d", len(trace.States), len(tc.operations))
			}
			var sv StateView
			var req *pb.RechargeRequest
			var accepted bool
			for i, expected := range trace.States {
				switch tc.operations[i] {
				case "init":
				case "select":
					vout := uint32(0)
					if tc.kind == 2 {
						vout = 1
					}
					sv, req, _, _ = formalCustodyBTCOutputFixture(t, tc.kind == 3, vout)
					integrity, err := expected.Bool("integrity")
					if err != nil {
						t.Fatal(err)
					}
					if !integrity {
						sv.Del(keys.KeyFrostPermanentArtifact(req.NativeTxHash))
					}
					if tc.kind == 0 {
						sv.Del(keys.KeyFrostArtifactMeta(req.NativeTxHash))
						sv.Del(keys.KeyFrostPermanentArtifact(req.NativeTxHash))
					}
					live, err := expected.Bool("liveUTXO")
					if err != nil {
						t.Fatal(err)
					}
					if live {
						sv.Set(keys.KeyFrostBtcUtxo(req.VaultId, req.NativeTxHash, req.NativeVout), []byte("model live inventory cut"))
					}
				case "spend":
					sv.Del(keys.KeyFrostBtcUtxo(req.VaultId, req.NativeTxHash, req.NativeVout))
					accepted = false
				case "restart":
					sv = newMemoryStateView(formalBTCRows(t, sv))
				case "credit":
					old := GetBalance(sv, req.ReceiverAddress, req.TokenAddress).Balance
					err := applyRechargeFinalized(sv, req, 251, 1)
					integrity, decodeErr := expected.Bool("integrity")
					if decodeErr != nil {
						t.Fatal(decodeErr)
					}
					if err != nil && integrity {
						t.Fatal(err)
					}
					if err == nil && !integrity {
						t.Fatal("corrupt permanent evidence did not fail closed")
					}
					accepted = GetBalance(sv, req.ReceiverAddress, req.TokenAddress).Balance != old
				default:
					t.Fatal("unknown model operation")
				}
				wantAccepted, err := expected.Bool("accepted")
				if err != nil {
					t.Fatal(err)
				}
				if accepted != wantAccepted {
					t.Fatalf("edge %d %s accepted=%v model=%v", i, tc.operations[i], accepted, wantAccepted)
				}
				if sv == nil {
					continue
				}
				kind, err := expected.Int("kind")
				if err != nil || kind != tc.kind {
					t.Fatalf("bad trace kind %d %v", kind, err)
				}
				expectedCredits, err := expected.Int("credits")
				if err != nil {
					t.Fatal(err)
				}
				_, credited, err := sv.Get(keys.KeyRechargeCredited(req.RequestId))
				if err != nil {
					t.Fatal(err)
				}
				if credited != (expectedCredits == 1) {
					t.Fatalf("edge %d durable credited=%v model count=%d", i, credited, expectedCredits)
				}
				amount, err := strconv.ParseInt(req.Amount, 10, 64)
				if err != nil {
					t.Fatal(err)
				}
				for _, field := range []string{"balance", "supply"} {
					units, err := expected.Int(field)
					if err != nil {
						t.Fatal(err)
					}
					actual := formalRewardSupply(t, sv, req.TokenAddress)
					if field == "balance" {
						actual = GetBalance(sv, req.ReceiverAddress, req.TokenAddress).Balance
					}
					if actual != fmt.Sprint(units/10*amount) {
						t.Fatalf("edge %d %s=%s expected scaled units=%d", i, field, actual, units)
					}
				}
				expectedLive, err := expected.Bool("liveUTXO")
				if err != nil {
					t.Fatal(err)
				}
				_, live, err := sv.Get(keys.KeyFrostBtcUtxo(req.VaultId, req.NativeTxHash, req.NativeVout))
				if err != nil {
					t.Fatal(err)
				}
				if live != expectedLive {
					t.Fatalf("edge %d liveUTXO=%v model=%v", i, live, expectedLive)
				}
			}
		})
	}
}

                                                                              
                                                               
  
                                                                              
                                                                             
                                                                             
                                                                           
                                                                               
                                                           
                                                                                 
                                                                              

const (
	                                                                         
	                                                               
	formalBTCPendingDepositor = "formal-btc-pending-depositor"
	                                                                     
	formalBTCPendingPayee = "formal-btc-pending-payee"
)

type formalBTCPendingFixture struct {
	sv              StateView
	template        *btc.BTCTemplate
	claim           *pb.FrostWithdrawClaimTx
	jobID, txid     string
	asset           string
	vaultID         uint32
	keyEpoch        uint64
	withdrawID      string
	changeVout      uint32
	depositorScript []byte
	payeeScript     []byte
	tweak           []byte
}

                                                                          
                                                                         
                                                   
func formalBTCPendingOperatorKey(t *testing.T, tweak []byte) *btcec.PrivateKey {
	t.Helper()
	op, _ := btcDualTestKeys()
	d := op.Key
	if op.PubKey().SerializeCompressed()[0] == 0x03 {
		d.Negate()
	}
	var tw btcec.ModNScalar
	if tw.SetByteSlice(tweak) {
		t.Fatal("receiver tweak overflows the curve order")
	}
	d.Add(&tw)
	return btcec.PrivKeyFromScalar(&d)
}

func newFormalBTCPendingFixture(t *testing.T) *formalBTCPendingFixture {
	t.Helper()
	const withdrawID = "formal-btc-pending-withdraw"
	const inputAmount, gross = uint64(250000), uint64(100000)
	asset := testBridgeAsset(t, "btc", "")
	vaultID, keyEpoch := uint32(0), uint64(7)
	group, guardian := btcDualTestOperatorPubkey(), btcDualTestGuardianPubkey()
	tweak, err := utils.ComputeUserTweakForPubKey(group, formalBTCPendingDepositor)
	if err != nil {
		t.Fatal(err)
	}
	depositorScript, err := utils.BuildTweakedDualCustodyTaprootScriptPubKey(group, formalBTCPendingDepositor, guardian)
	if err != nil {
		t.Fatal(err)
	}
	payeeScript, err := utils.BuildTweakedDualCustodyTaprootScriptPubKey(group, formalBTCPendingPayee, guardian)
	if err != nil {
		t.Fatal(err)
	}
	operator, err := btcInputOperatorPubkey(group, tweak)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(schnorr.SerializePubKey(formalBTCPendingOperatorKey(t, tweak).PubKey()), operator) {
		t.Fatal("tweaked operator secret does not control the deposit script")
	}
	to := btcChangeAddressForTest(t, payeeScript)
	net, fee, change, err := btc.ExpectedUserPaidWithdrawAmounts(inputAmount, []uint64{gross}, 1,
		[][]byte{payeeScript}, depositorScript, btcTestFeeRateSatsPerVByte)
	if err != nil || change == 0 {
		t.Fatalf("fixture must have change: change=%d err=%v", change, err)
	}
	inputTxID := strings.Repeat("5e", 32)
	template, err := btc.NewBTCTemplate(chain.WithdrawTemplateParams{
		Chain: chain.ChainBTC, Asset: asset.ID, VaultID: vaultID, KeyEpoch: keyEpoch, WithdrawIDs: []string{withdrawID},
		Outputs:        []chain.WithdrawOutput{{WithdrawID: withdrawID, To: to, Amount: strconv.FormatUint(net[0], 10)}},
		Inputs:         []chain.UTXO{{TxID: inputTxID, Vout: 0, Amount: inputAmount, ScriptPubKey: depositorScript}},
		GuardianPubkey: guardian, BTCInputPubkeys: [][]byte{operator},
		Fee: fee, ChangeAmount: change, ChangeAddress: btcChangeAddressForTest(t, depositorScript),
	})
	if err != nil {
		t.Fatal(err)
	}
	utxo := mustMarshalProto(t, &pb.FrostUtxo{Txid: inputTxID, Vout: 0, Amount: strconv.FormatUint(inputAmount, 10), VaultId: vaultID,
		ScriptPubkey: depositorScript, Tweak: tweak, FinalizeHeight: 10, RequestId: "formal-btc-pending-deposit"})
	committee := []string{"miner-a", "miner-b", "miner-c"}
	sv := newMemoryStateView(map[string][]byte{
		keys.KeyFrostVaultConfig(chain.ChainBTC, 0): mustMarshalProto(t, &pb.FrostVaultConfig{Chain: chain.ChainBTC, VaultCount: 1,
			SignAlgo: chain.SignAlgoBTC, BtcNetwork: "mainnet", BtcFeeSatsPerVbyte: btcTestFeeRateSatsPerVByte, GuardianPubkey: guardian}),
		keys.KeyFrostVaultState(chain.ChainBTC, vaultID): mustMarshalProto(t, &pb.FrostVaultState{Chain: chain.ChainBTC, VaultId: vaultID,
			KeyEpoch: keyEpoch, Status: VaultStatusActive, GroupPubkey: group, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340,
			CommitteeMembers: committee}),
		keys.KeyFrostWithdraw(withdrawID): mustMarshalProto(t, &pb.FrostWithdrawState{WithdrawId: withdrawID, Seq: 1, Chain: chain.ChainBTC,
			Asset: asset.ID, To: to, Amount: strconv.FormatUint(gross, 10), Status: string(WithdrawStatusQueued), VaultId: vaultID}),
		keys.KeyFrostWithdrawFIFOHead(chain.ChainBTC, asset.ID):               []byte("1"),
		keys.KeyFrostWithdrawFIFOSeq(chain.ChainBTC, asset.ID):                []byte("1"),
		keys.KeyFrostWithdrawFIFOIndex(chain.ChainBTC, asset.ID, 1):           []byte(withdrawID),
		keys.KeyFrostVaultAvailableBalance(chain.ChainBTC, asset.ID, vaultID): []byte(strconv.FormatUint(inputAmount, 10)),
		keys.KeyFrostBtcUtxo(vaultID, inputTxID, 0):                           utxo,
		keys.KeyFrostBtcUtxoFIFOHead(vaultID):                                 []byte("1"),
		keys.KeyFrostBtcUtxoFIFOSeq(vaultID):                                  []byte("1"),
		keys.KeyFrostBtcUtxoFIFOIndex(vaultID, 1):                             utxo,
		keys.KeyFrostBtcSpendableUtxoIndex(vaultID, 1):                        utxo,
		keys.KeyFrostBtcUtxoSeqRef(vaultID, inputTxID, 0):                     []byte("1"),
		keys.KeyToken(asset.ID): mustMarshalProto(t, &pb.Token{Address: asset.ID, TotalSupply: "0", Owner: "system",
			Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: asset.Chain}),
		keys.KeyNativeTokenIndex(asset.Chain, asset.Contract): []byte(asset.ID),
	})
	data, err := template.ToJSON()
	if err != nil {
		t.Fatal(err)
	}
	jobID := chain.ComputeWithdrawJobID(chain.ChainBTC, asset.ID, vaultID, 1, template.TemplateHash(), keyEpoch)
	coordinator, err := chain.WithdrawCoordinator(jobID, keyEpoch, committee)
	if err != nil {
		t.Fatal(err)
	}
	txid, err := template.TxID()
	if err != nil {
		t.Fatal(err)
	}
	return &formalBTCPendingFixture{sv: sv, template: template, jobID: jobID, txid: txid, asset: asset.ID, vaultID: vaultID,
		keyEpoch: keyEpoch, withdrawID: withdrawID, changeVout: uint32(len(template.Outputs) - 1),
		depositorScript: depositorScript, payeeScript: payeeScript, tweak: tweak,
		claim: &pb.FrostWithdrawClaimTx{Base: &pb.BaseMessage{TxId: "formal-btc-pending-claim", FromAddress: coordinator, ExecutedHeight: 100},
			JobId: jobID, WithdrawIds: []string{withdrawID}, VaultId: vaultID, KeyEpoch: keyEpoch, TemplateHash: template.TemplateHash(),
			Chain: chain.ChainBTC, Asset: asset.ID, TemplateData: data}}
}

func (f *formalBTCPendingFixture) runClaim(t *testing.T) {
	t.Helper()
	_, receipt, err := (&FrostWithdrawClaimTxHandler{}).DryRun(&pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawClaimTx{FrostWithdrawClaimTx: f.claim}}, f.sv)
	if err != nil || receipt == nil || receipt.Status != "SUCCEED" {
		t.Fatalf("real legacy BTC Claim: %v %+v", err, receipt)
	}
}

                                                                        
                                                                           
func (f *formalBTCPendingFixture) signed(t *testing.T, badGuardian bool) *pb.AnyTx {
	t.Helper()
	hashes, err := f.template.ComputeTaprootSighash([][]byte{f.depositorScript}, btc.SighashDefault)
	if err != nil {
		t.Fatal(err)
	}
	_, guard := btcDualTestKeys()
	opSig, err := schnorr.Sign(formalBTCPendingOperatorKey(t, f.tweak), hashes[0])
	if err != nil {
		t.Fatal(err)
	}
	guardSig, err := schnorr.Sign(guard, hashes[0])
	if err != nil {
		t.Fatal(err)
	}
	guardian := guardSig.Serialize()
	if badGuardian {
		guardian[63] ^= 1
	}
	data, err := f.template.ToJSON()
	if err != nil {
		t.Fatal(err)
	}
	return &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawSignedTx{FrostWithdrawSignedTx: &pb.FrostWithdrawSignedTx{
		Base:  &pb.BaseMessage{TxId: "formal-btc-pending-signed", FromAddress: f.claim.Base.FromAddress, ExecutedHeight: 201},
		JobId: f.jobID, Chain: "btc", Asset: f.asset, VaultId: f.vaultID, KeyEpoch: f.keyEpoch, WithdrawIds: []string{f.withdrawID},
		TemplateHash: f.template.TemplateHash(), TemplateData: data, InputSigs: [][]byte{opSig.Serialize()}, GuardianSigs: [][]byte{guardian},
		ScriptPubkeys: [][]byte{f.depositorScript}, SignedPackageBytes: opSig.Serialize()}}}
}

                                                                              
                                                                                
func (f *formalBTCPendingFixture) request(id string, vout uint32) *pb.AnyTx {
	receiver, script := formalBTCPendingPayee, f.payeeScript
	if vout == f.changeVout {
		receiver, script = formalBTCPendingDepositor, f.depositorScript
	}
	return &pb.AnyTx{Content: &pb.AnyTx_WitnessRequestTx{WitnessRequestTx: &pb.WitnessRequestTx{
		Base:        &pb.BaseMessage{TxId: id, FromAddress: receiver, ExecutedHeight: 90},
		NativeChain: "btc", NativeTxHash: f.txid, NativeVout: vout, NativeScript: script,
		ReceiverAddress: receiver, Amount: strconv.FormatUint(f.template.Outputs[vout].Amount, 10)}}}
}

                                                                      
                                                                         
func formalBTCAdmit(t *testing.T, sv StateView, tx *pb.AnyTx) (bool, *Receipt) {
	t.Helper()
	before := formalBTCRows(t, sv)
	snap := sv.Snapshot()
	ops, receipt, err := (&WitnessRequestTxHandler{}).DryRun(tx, sv)
	if err != nil {
		_ = sv.Revert(snap)
	}
	if len(ops) != 0 {
		t.Fatalf("witness request returned a duplicate write set (%d)", len(ops))
	}
	admitted := err == nil && receipt != nil && receipt.Status == "SUCCEED"
	if !admitted && !reflect.DeepEqual(before, formalBTCRows(t, sv)) {
		t.Fatal("rejected witness request changed state")
	}
	return admitted, receipt
}

                                                                         
func formalBTCFinalize(t *testing.T, sv StateView, requestID string) error {
	t.Helper()
	req := requesterBondStored(t, sv, requestID)
	req.Status = pb.RechargeRequestStatus_RECHARGE_CHALLENGE_PERIOD
	sv.Set(keys.KeyRechargeRequest(req.RequestId), mustMarshalProto(t, req))
	return applyRechargeFinalized(sv, req, 251, 1)
}

                                                                               
                                                    
func formalBTCClassify(t *testing.T, sv StateView, txid string) (custodyevidence.BTCOutputs, error) {
	t.Helper()
	point, pointErr := custodyevidence.InternalBTCOutputs(sv.Get, txid)
	many, manyErr := custodyevidence.InternalBTCOutputsMany(sv.Get, sv.(interface {
		GetMany([]string) (map[string][]byte, error)
	}).GetMany, []string{txid})
	if (pointErr == nil) != (manyErr == nil) || pointErr == nil && (len(many) != 1 || !reflect.DeepEqual(many[0], point)) {
		t.Fatalf("point/batched classification differ: %+v %v / %+v %v", point, pointErr, many, manyErr)
	}
	return point, pointErr
}

                                                                             
                                                                              
func formalBTCRequirePendingLifecycle(t *testing.T, sv StateView, txid, jobID string, claimed bool) {
	t.Helper()
	owner, marker, err := sv.Get(keys.KeyFrostBtcPendingInternalTx(txid))
	if err != nil {
		t.Fatal(err)
	}
	raw, hot, err := sv.Get(keys.KeyFrostWithdrawJob(jobID))
	if err != nil {
		t.Fatal(err)
	}
	if marker != claimed || hot != claimed {
		t.Fatalf("markerWithinClaimedJob: marker=%v hotJob=%v want %v", marker, hot, claimed)
	}
	if !claimed {
		return
	}
	var job pb.FrostWithdrawJobState
	if err := proto.Unmarshal(raw, &job); err != nil {
		t.Fatal(err)
	}
	template, err := btc.FromJSON(job.TemplateData)
	if err != nil {
		t.Fatal(err)
	}
	id, err := template.TxID()
	if err != nil || string(owner) != jobID || job.Status != frostWithdrawJobStatusClaimed || id != txid {
		t.Fatalf("markerWithinClaimedJob: owner=%q status=%s txid=%s err=%v", owner, job.Status, id, err)
	}
}

func formalBTCRequireCustodyRejection(t *testing.T, sv StateView, tx *pb.AnyTx) {
	t.Helper()
	if admitted, receipt := formalBTCAdmit(t, sv, tx); admitted || receipt == nil || !strings.Contains(receipt.Error, "custody change") {
		t.Fatalf("internalNeverAdmitted: change admitted or not rejected by the custody guard: %+v", receipt)
	}
}

func TestFormalCustodyBTCClaimedUnsignedChangeDifferential(t *testing.T) {
	t.Run("admission-and-signed", func(t *testing.T) {
		f := newFormalBTCPendingFixture(t)
		if unknown, err := formalBTCClassify(t, f.sv, f.txid); err != nil || unknown.KnownArtifact || unknown.Pending || len(unknown.InternalVouts) != 0 {
			t.Fatalf("pre-Claim txid must be an unknown external transaction: %+v %v", unknown, err)
		}
		f.runClaim(t)
		formalBTCRequirePendingLifecycle(t, f.sv, f.txid, f.jobID, true)
		pending, err := formalBTCClassify(t, f.sv, f.txid)
		if err != nil || !pending.Pending || pending.KnownArtifact || !reflect.DeepEqual(pending.InternalVouts, []uint32{f.changeVout}) {
			t.Fatalf("claimed change must be the only internal output: %+v %v", pending, err)
		}
		formalBTCRequireCustodyRejection(t, f.sv, f.request("formal-btc-pending-change", f.changeVout))
		                                                                        
		                                                      
		cut := newMemoryStateView(formalBTCRows(t, f.sv))
		cut.Del(keys.KeyFrostBtcPendingInternalTx(f.txid))
		if admitted, receipt := formalBTCAdmit(t, cut, f.request("formal-btc-pending-change", f.changeVout)); !admitted {
			t.Fatalf("pre-fix cut should admit the change; the fixture would not witness the exploit: %+v", receipt)
		}
		                                                                        
		if admitted, receipt := formalBTCAdmit(t, f.sv, f.request("formal-btc-pending-payout", 0)); !admitted {
			t.Fatalf("payout to a registered deposit address must stay admissible while CLAIMED: %+v", receipt)
		}
		if err := formalBTCFinalize(t, f.sv, "formal-btc-pending-payout"); err != nil {
			t.Fatal(err)
		}
		payout := strconv.FormatUint(f.template.Outputs[0].Amount, 10)
		if s := requesterBondStored(t, f.sv, "formal-btc-pending-payout"); s.Status != pb.RechargeRequestStatus_RECHARGE_FINALIZED ||
			formalRewardSupply(t, f.sv, f.asset) != payout || GetBalance(f.sv, formalBTCPendingPayee, f.asset).Balance != payout {
			t.Fatalf("payout credit: status=%s supply=%s", s.Status, formalRewardSupply(t, f.sv, f.asset))
		}
		                                                                      
		before := formalBTCRows(t, f.sv)
		snap := f.sv.Snapshot()
		if _, receipt, err := (&FrostWithdrawSignedTxHandler{}).DryRun(f.signed(t, true), f.sv); err == nil || receipt == nil || receipt.Status == "SUCCEED" {
			t.Fatalf("invalid guardian signature accepted: %v %+v", err, receipt)
		}
		if err := f.sv.Revert(snap); err != nil || !reflect.DeepEqual(before, formalBTCRows(t, f.sv)) {
			t.Fatalf("failed Signed left partial state: %v", err)
		}
		formalBTCRequirePendingLifecycle(t, f.sv, f.txid, f.jobID, true)
		if _, receipt, err := (&FrostWithdrawSignedTxHandler{}).DryRun(f.signed(t, false), f.sv); err != nil || receipt == nil || receipt.Status != "SUCCEED" {
			t.Fatalf("real dual-signed Signed: %v %+v", err, receipt)
		}
		formalBTCRequirePendingLifecycle(t, f.sv, f.txid, f.jobID, false)
		permanent, err := formalBTCClassify(t, f.sv, f.txid)
		if err != nil || !permanent.KnownArtifact || permanent.Pending || !reflect.DeepEqual(permanent.InternalVouts, pending.InternalVouts) {
			t.Fatalf("pendingAgreesWithSigned: pending=%+v permanent=%+v %v", pending, permanent, err)
		}
		raw, found, err := f.sv.Get(keys.KeyFrostBtcUtxo(f.vaultID, f.txid, f.changeVout))
		var change pb.FrostUtxo
		if err != nil || !found || proto.Unmarshal(raw, &change) != nil || change.RequestId != fmt.Sprintf("change:%s:%d", f.txid, f.changeVout) {
			t.Fatalf("Signed must register custody change, got %+v %v", &change, err)
		}
		formalBTCRequireCustodyRejection(t, f.sv, f.request("formal-btc-signed-change", f.changeVout))
	})

	t.Run("finalization-recheck", func(t *testing.T) {
		f := newFormalBTCPendingFixture(t)
		                                                                      
		                                                            
		if admitted, receipt := formalBTCAdmit(t, f.sv, f.request("formal-btc-early-change", f.changeVout)); !admitted {
			t.Fatalf("pre-Claim change request should be admissible: %+v", receipt)
		}
		f.runClaim(t)
		exploited := newMemoryStateView(formalBTCRows(t, f.sv))
		exploited.Del(keys.KeyFrostBtcPendingInternalTx(f.txid))
		if err := formalBTCFinalize(t, f.sv, "formal-btc-early-change"); err != nil {
			t.Fatal(err)
		}
		if s := requesterBondStored(t, f.sv, "formal-btc-early-change"); s.Status != pb.RechargeRequestStatus_RECHARGE_REJECTED ||
			formalRewardSupply(t, f.sv, f.asset) != "0" || GetBalance(f.sv, formalBTCPendingDepositor, f.asset).Balance != "0" {
			t.Fatalf("internalNeverCredited: claimed change finalized: status=%s supply=%s", s.Status, formalRewardSupply(t, f.sv, f.asset))
		}
		if _, credited, _ := f.sv.Get(keys.KeyRechargeCredited("formal-btc-early-change")); credited {
			t.Fatal("claimed change acquired a credited marker")
		}
		if _, live, _ := f.sv.Get(keys.KeyFrostBtcUtxo(f.vaultID, f.txid, f.changeVout)); live {
			t.Fatal("rejected change registered a recharge UTXO")
		}
		                                                                         
		if err := formalBTCFinalize(t, exploited, "formal-btc-early-change"); err != nil {
			t.Fatal(err)
		}
		changeAmount := strconv.FormatUint(f.template.Outputs[f.changeVout].Amount, 10)
		if formalRewardSupply(t, exploited, f.asset) != changeAmount {
			t.Fatal("pre-fix cut did not witness the change remint")
		}
		                                                                        
		                                                                    
		snap := exploited.Snapshot()
		if _, receipt, err := (&FrostWithdrawSignedTxHandler{}).DryRun(f.signed(t, false), exploited); err == nil || receipt == nil || receipt.Status == "SUCCEED" {
			t.Fatalf("Signed adopted a recharge-registered change outpoint: %v %+v", err, receipt)
		}
		_ = exploited.Revert(snap)
		if _, receipt, err := (&FrostWithdrawSignedTxHandler{}).DryRun(f.signed(t, false), f.sv); err != nil || receipt == nil || receipt.Status != "SUCCEED" {
			t.Fatalf("real dual-signed Signed: %v %+v", err, receipt)
		}
		formalBTCRequirePendingLifecycle(t, f.sv, f.txid, f.jobID, false)
		if err := applyRechargeFinalized(f.sv, requesterBondStored(t, f.sv, "formal-btc-early-change"), 252, 1); err != nil ||
			formalRewardSupply(t, f.sv, f.asset) != "0" {
			t.Fatalf("rejected change re-credited after Signed: %v", err)
		}
	})

	t.Run("foreign-marker", func(t *testing.T) {
		f := newFormalBTCPendingFixture(t)
		f.sv.Set(keys.KeyFrostBtcPendingInternalTx(f.txid), []byte("formal-other-job"))
		before := formalBTCRows(t, f.sv)
		snap := f.sv.Snapshot()
		_, receipt, err := (&FrostWithdrawClaimTxHandler{}).DryRun(&pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawClaimTx{FrostWithdrawClaimTx: f.claim}}, f.sv)
		if err == nil || receipt == nil || receipt.Status == "SUCCEED" {
			t.Fatalf("Claim overwrote another job's pending marker: %v %+v", err, receipt)
		}
		if err := f.sv.Revert(snap); err != nil || !reflect.DeepEqual(before, formalBTCRows(t, f.sv)) {
			t.Fatalf("conflicting Claim left partial state: %v", err)
		}
	})
}

func TestFormalCustodyBTCClaimedUnsignedChangeV3(t *testing.T) {
	h := formalBTCIsolationHarnessNew(t)
	h.request(t, 0)
	h.claim(t, 0, 0, 0, 2, true)
	f, c := h.fixtures[0], h.claims[0]
	txid, err := f.template.TxID()
	if err != nil {
		t.Fatal(err)
	}
	changeVout := uint32(len(f.template.Outputs) - 1)
	if changeVout != 1 {
		t.Fatal("v3 fixture must have change")
	}
	formalBTCRequirePendingLifecycle(t, h.sv, txid, c.JobId, true)
	pending, err := formalBTCClassify(t, h.sv, txid)
	if err != nil || !pending.Pending || pending.KnownArtifact || !reflect.DeepEqual(pending.InternalVouts, []uint32{changeVout}) {
		t.Fatalf("v3 claimed change classification: %+v %v", pending, err)
	}
	amount := f.template.Outputs[changeVout].Amount
	formalBTCRequireCustodyRejection(t, h.sv, &pb.AnyTx{Content: &pb.AnyTx_WitnessRequestTx{WitnessRequestTx: &pb.WitnessRequestTx{
		Base:        &pb.BaseMessage{TxId: "formal-v3-pending-change", FromAddress: h.owners[0], ChainId: 51025, ExecutedHeight: 121},
		NativeChain: "btc", NativeTxHash: txid, NativeVout: changeVout, NativeScript: f.scriptPubKey,
		ReceiverAddress: h.owners[0], Amount: strconv.FormatUint(amount, 10), RechargeFee: "1000000"}}})
	                                                                        
	                                                            
	creditView, _, req := requesterBondFixture(t, "formal-v3-pending-remint")
	for _, key := range []string{keys.KeyFrostBtcPendingInternalTx(txid), keys.KeyFrostWithdrawJob(c.JobId), keys.KeyFrostVaultConfig("btc", 0)} {
		value, found, err := h.sv.Get(key)
		if err != nil || !found {
			t.Fatalf("missing pending evidence %s: %v", key, err)
		}
		creditView.Set(key, value)
	}
	asset := testBridgeAsset(t, "btc", "")
	req.NativeChain, req.NativeContract, req.TokenAddress, req.VaultId = "btc", "", asset.ID, 0
	req.Status, req.BtcProtocolVersion = pb.RechargeRequestStatus_RECHARGE_CHALLENGE_PERIOD, 3
	req.NativeTxHash, req.NativeVout, req.Amount = txid, changeVout, strconv.FormatUint(amount, 10)
	creditView.Set(keys.KeyToken(asset.ID), mustMarshalProto(t, &pb.Token{Address: asset.ID, TotalSupply: "0", Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: "btc"}))
	creditView.Set(keys.KeyRechargeRequest(req.RequestId), mustMarshalProto(t, req))
	if err := applyRechargeFinalized(creditView, req, 500, 1, []string{"formal-witness"}); err != nil {
		t.Fatal(err)
	}
	if stored := requesterBondStored(t, creditView, req.RequestId); stored.Status != pb.RechargeRequestStatus_RECHARGE_REJECTED ||
		formalRewardSupply(t, creditView, req.TokenAddress) != "0" {
		t.Fatalf("internalNeverCredited: v3 claimed change status=%s", stored.Status)
	}
	if _, credited, _ := creditView.Get(keys.KeyRechargeCredited(req.RequestId)); credited {
		t.Fatal("v3 claimed change acquired a credited marker")
	}
	ops, receipt, err := (&FrostWithdrawSignedTxHandler{}).DryRun(btcIsolationSignedForTest(t, f, c), h.sv)
	formalBTCIsolationRequireResult(t, ops, receipt, err, true)
	formalBTCRequirePendingLifecycle(t, h.sv, txid, c.JobId, false)
	permanent, err := formalBTCClassify(t, h.sv, txid)
	if err != nil || !permanent.KnownArtifact || permanent.Pending || !reflect.DeepEqual(permanent.InternalVouts, pending.InternalVouts) {
		t.Fatalf("pendingAgreesWithSigned (v3): pending=%+v permanent=%+v %v", pending, permanent, err)
	}
}

                                                                               
                                                                                
func TestFormalCustodyBTCPendingEvidenceCorruptionFailsClosed(t *testing.T) {
	rewriteJob := func(t *testing.T, f *formalBTCPendingFixture, edit func(*pb.FrostWithdrawJobState)) {
		raw, found, err := f.sv.Get(keys.KeyFrostWithdrawJob(f.jobID))
		var job pb.FrostWithdrawJobState
		if err != nil || !found || proto.Unmarshal(raw, &job) != nil {
			t.Fatalf("missing CLAIMED job: %v", err)
		}
		edit(&job)
		f.sv.Set(keys.KeyFrostWithdrawJob(f.jobID), mustMarshalProto(t, &job))
	}
	other := func(t *testing.T, f *formalBTCPendingFixture) *btc.BTCTemplate {
		clone := cloneBTCValidationTemplate(t, f.template)
		clone.Outputs[1].Amount--
		return clone
	}
	for _, tc := range []struct {
		name   string
		mutate func(*testing.T, *formalBTCPendingFixture)
	}{
		{"missing-job", func(t *testing.T, f *formalBTCPendingFixture) { f.sv.Del(keys.KeyFrostWithdrawJob(f.jobID)) }},
		{"job-id", func(t *testing.T, f *formalBTCPendingFixture) {
			rewriteJob(t, f, func(j *pb.FrostWithdrawJobState) { j.JobId = "formal-other-job" })
		}},
		{"job-chain", func(t *testing.T, f *formalBTCPendingFixture) {
			rewriteJob(t, f, func(j *pb.FrostWithdrawJobState) { j.Chain = "eth" })
		}},
		{"template-hash", func(t *testing.T, f *formalBTCPendingFixture) {
			rewriteJob(t, f, func(j *pb.FrostWithdrawJobState) { j.TemplateHash = bytes.Repeat([]byte{7}, 32) })
		}},
		{"template-without-change", func(t *testing.T, f *formalBTCPendingFixture) {
			clone := cloneBTCValidationTemplate(t, f.template)
			clone.Outputs = clone.Outputs[:1]
			data, err := clone.ToJSON()
			if err != nil {
				t.Fatal(err)
			}
			rewriteJob(t, f, func(j *pb.FrostWithdrawJobState) { j.TemplateData, j.TemplateHash = data, clone.TemplateHash() })
		}},
		{"different-transaction", func(t *testing.T, f *formalBTCPendingFixture) {
			clone := other(t, f)
			data, err := clone.ToJSON()
			if err != nil {
				t.Fatal(err)
			}
			rewriteJob(t, f, func(j *pb.FrostWithdrawJobState) { j.TemplateData, j.TemplateHash = data, clone.TemplateHash() })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFormalBTCPendingFixture(t)
			if admitted, receipt := formalBTCAdmit(t, f.sv, f.request("formal-btc-corrupt-payout", 0)); !admitted {
				t.Fatalf("pre-Claim payout request: %+v", receipt)
			}
			f.runClaim(t)
			tc.mutate(t, f)
			if outputs, err := formalBTCClassify(t, f.sv, f.txid); err == nil {
				t.Fatalf("corrupt pending evidence classified as %+v", outputs)
			}
			if admitted, _ := formalBTCAdmit(t, f.sv, f.request("formal-btc-corrupt-late", 0)); admitted {
				t.Fatal("corrupt pending evidence admitted a deposit")
			}
			req := requesterBondStored(t, f.sv, "formal-btc-corrupt-payout")
			req.Status = pb.RechargeRequestStatus_RECHARGE_CHALLENGE_PERIOD
			f.sv.Set(keys.KeyRechargeRequest(req.RequestId), mustMarshalProto(t, req))
			before := formalBTCRows(t, f.sv)
			if err := applyRechargeFinalized(f.sv, req, 251, 1); err == nil {
				t.Fatal("corrupt pending evidence finalized a deposit")
			}
			if !reflect.DeepEqual(before, formalBTCRows(t, f.sv)) || formalRewardSupply(t, f.sv, f.asset) != "0" {
				t.Fatal("corrupt pending evidence left partial state")
			}
		})
	}
}

                                                                              
                                                                              
                                                                          
                                                                            
                                                                   
func TestFormalCustodyBTCPendingITFDifferential(t *testing.T) {
	traceRoot := os.Getenv("DEX_FORMAL_ITF_BTC_INTERNAL")
	if traceRoot == "" {
		t.Skip("run formal/formal_btc_internal_output.ps1 to generate model traces")
	}
	for _, tc := range []struct {
		name       string
		operations []string
	}{
		{"claimedChangeCannotRechargeTest", []string{"init", "claim", "admit", "credit"}},
		{"claimedPayoutStillDepositsTest", []string{"init", "claim", "admit", "credit"}},
		{"claimedChangeStaysInternalAfterSignedTest", []string{"init", "claim", "signed", "admit", "spend", "credit"}},
		{"claimedCorruptPendingEvidenceFailsClosedTest", []string{"init", "claim", "admit", "credit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paths, err := filepath.Glob(filepath.Join(traceRoot, tc.name+"_*.itf.json"))
			if err != nil || len(paths) != 1 {
				t.Fatalf("expected exactly one retained trace: paths=%v err=%v", paths, err)
			}
			trace, err := itftrace.Load(paths[0])
			if err != nil {
				t.Fatal(err)
			}
			if len(trace.States) != len(tc.operations) {
				t.Fatalf("trace edges=%d expected=%d", len(trace.States), len(tc.operations))
			}
			var f *formalBTCPendingFixture
			var vout uint32
			var kind int64
			var receiver, creditID string
			var accepted, admitted bool
			for i, expected := range trace.States {
				integrity := formalBTCIsolationBool(t, expected, "integrity")
				switch tc.operations[i] {
				case "init":
				case "claim":
					kind = formalBTCIsolationInt(t, expected, "kind")
					f = newFormalBTCPendingFixture(t)
					vout, receiver = 0, formalBTCPendingPayee
					if kind == 2 {
						vout, receiver = f.changeVout, formalBTCPendingDepositor
					}
					if kind == 2 || !integrity {
						                                                               
						if ok, receipt := formalBTCAdmit(t, f.sv, f.request("formal-btc-itf-early", vout)); !ok {
							t.Fatalf("pre-Claim request: %+v", receipt)
						}
						creditID = "formal-btc-itf-early"
					}
					f.runClaim(t)
					if !integrity {
						raw, _, _ := f.sv.Get(keys.KeyFrostWithdrawJob(f.jobID))
						var job pb.FrostWithdrawJobState
						if err := proto.Unmarshal(raw, &job); err != nil {
							t.Fatal(err)
						}
						job.TemplateHash = bytes.Repeat([]byte{7}, 32)
						f.sv.Set(keys.KeyFrostWithdrawJob(f.jobID), mustMarshalProto(t, &job))
					}
					accepted = false
				case "admit":
					admitted, _ = formalBTCAdmit(t, f.sv, f.request("formal-btc-itf-admit", vout))
					if admitted {
						creditID = "formal-btc-itf-admit"
					}
					accepted = false
				case "signed":
					if _, receipt, err := (&FrostWithdrawSignedTxHandler{}).DryRun(f.signed(t, false), f.sv); err != nil || receipt == nil || receipt.Status != "SUCCEED" {
						t.Fatalf("real dual-signed Signed: %v %+v", err, receipt)
					}
					accepted = false
				case "spend":
					f.sv.Del(keys.KeyFrostBtcUtxo(f.vaultID, f.txid, vout))
					accepted = false
				case "credit":
					old := GetBalance(f.sv, receiver, f.asset).Balance
					err := formalBTCFinalize(t, f.sv, creditID)
					if err != nil && integrity {
						t.Fatal(err)
					}
					if err == nil && !integrity {
						t.Fatal("corrupt pending evidence did not fail closed")
					}
					accepted = GetBalance(f.sv, receiver, f.asset).Balance != old
				default:
					t.Fatal("unknown model operation")
				}
				if accepted != formalBTCIsolationBool(t, expected, "accepted") || admitted != formalBTCIsolationBool(t, expected, "admitted") {
					t.Fatalf("edge %d %s accepted=%v admitted=%v model=%v/%v", i, tc.operations[i], accepted, admitted,
						formalBTCIsolationBool(t, expected, "accepted"), formalBTCIsolationBool(t, expected, "admitted"))
				}
				if f == nil {
					continue
				}
				if got := formalBTCIsolationInt(t, expected, "kind"); got != kind {
					t.Fatalf("edge %d bad trace kind %d", i, got)
				}
				credited := false
				if creditID != "" {
					if _, credited, err = f.sv.Get(keys.KeyRechargeCredited(creditID)); err != nil {
						t.Fatal(err)
					}
				}
				if credited != (formalBTCIsolationInt(t, expected, "credits") == 1) {
					t.Fatalf("edge %d durable credited=%v model=%d", i, credited, formalBTCIsolationInt(t, expected, "credits"))
				}
				amount := int64(f.template.Outputs[vout].Amount)
				if got, want := GetBalance(f.sv, receiver, f.asset).Balance, fmt.Sprint(formalBTCIsolationInt(t, expected, "balance")/10*amount); got != want {
					t.Fatalf("edge %d balance=%s model=%s", i, got, want)
				}
				if got, want := formalRewardSupply(t, f.sv, f.asset), fmt.Sprint(formalBTCIsolationInt(t, expected, "supply")/10*amount); got != want {
					t.Fatalf("edge %d supply=%s model=%s", i, got, want)
				}
				                                                                
				                               
				phase, hotJob, permanent := formalBTCIsolationInt(t, expected, "phase"), formalBTCIsolationBool(t, expected, "hotJob"), formalBTCIsolationBool(t, expected, "permanent")
				if (phase == 1) != hotJob || (phase == 2) != permanent {
					t.Fatalf("edge %d model phase=%d hotJob=%v permanent=%v", i, phase, hotJob, permanent)
				}
				for _, item := range []struct {
					field, key string
					want       bool
				}{
					{"liveUTXO", keys.KeyFrostBtcUtxo(f.vaultID, f.txid, vout), formalBTCIsolationBool(t, expected, "liveUTXO")},
					{"marker", keys.KeyFrostBtcPendingInternalTx(f.txid), formalBTCIsolationBool(t, expected, "marker")},
					{"hotJob", keys.KeyFrostWithdrawJob(f.jobID), hotJob},
					{"permanent", keys.KeyFrostArtifactMeta(f.txid), permanent},
				} {
					if _, found, err := f.sv.Get(item.key); err != nil || found != item.want {
						t.Fatalf("edge %d %s=%v model=%v err=%v", i, item.field, found, item.want, err)
					}
				}
				verdict := int64(0)
				if outputs, err := formalBTCClassify(t, f.sv, f.txid); err != nil {
					verdict = -1
				} else if slices.Contains(outputs.InternalVouts, vout) {
					verdict = 1
				}
				if want := formalBTCIsolationInt(t, expected, "classified"); verdict != want {
					t.Fatalf("edge %d classifier verdict=%d model=%d", i, verdict, want)
				}
			}
		})
	}
}
