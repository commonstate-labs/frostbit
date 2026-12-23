package main

                                                                             
                                                                         
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"dex/config"
	bridgeasset "dex/frost/asset"
	"dex/frost/chain"
	"dex/frost/chain/btc"
	"dex/frost/chain/evm"
	"dex/frost/core/curve"
	"dex/frost/core/dkg"
	"dex/frost/guardian"
	frostruntime "dex/frost/runtime"
	"dex/frost/runtime/adapters"
	"dex/frost/runtime/planning"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/utils"
	"dex/vm"

	"github.com/btcsuite/btcd/chaincfg"
	"google.golang.org/protobuf/proto"
)

func init() {
	minerLifecycleConfigure = configureMinerLifecycleFunds
	minerLifecycleGenesisFixture = seedMinerLifecycleFunds
	minerLifecycleRuntimeFixture = startMinerLifecycleRuntime
}

func configureMinerLifecycleFunds(_ *testing.T, spec *minerLifecycleNodeSpec, cfg *config.Config, genesis *config.GenesisConfig, peers []PeerInfo) error {
	if spec.Fixture == "none" {
		return nil
	}
	if spec.Fixture == "stress" {
		return configureMinerLifecycleStress(spec, cfg, genesis, peers)
	}
	if spec.Fixture != "funded-inflight" && spec.Fixture != "funded-handover" {
		return fmt.Errorf("unknown lifecycle fixture %q", spec.Fixture)
	}
	if genesis == nil || genesis.EffectiveChainID() != protocol.Local20ChainID {
		return fmt.Errorf("funded fixtures require Local20 genesis chain ID")
	}
	endpoint, err := lifecycleGuardianEndpoint(spec, peers)
	if err != nil {
		return err
	}
	cfg.Frost = testDualCustodyFrostConfig()
	cfg.Frost.Guardian.Endpoint = endpoint.String()
	for name, cc := range cfg.Frost.Chains {
		if name != "btc" && name != "eth" {
			delete(cfg.Frost.Chains, name)
			continue
		}
		if name == "btc" {
			cc.BTCNetwork = "testnet3"
		} else {
			cc.DepositDexChainID = protocol.Local20ChainID
			cc.OnlineDKGVaultRefs = []string{"0x1111111111111111111111111111111111111111"}
		}
		cfg.Frost.Chains[name] = cc
	}
	return config.ValidateVaultCommitteePolicy(cfg.Frost)
}

func lifecycleStateView(node *NodeInstance) vm.StateView {
	db := node.DBManager
	return vm.NewStateViewWithLimitScanOrderedAndBatch(db.Get, db.GetKVs, db.Scan,
		db.ScanKVWithLimit, db.ScanKVWithLimitReverse, db.ScanKVWithLimitOrdered, db.ScanKVWithLimitOrderedAfter)
}

func commitLifecycleFixture(node *NodeInstance, sv vm.StateView) error {
	diff := sv.Diff()
	vm.AuditGlobalConservationDiff(diff, 0, node.DBManager.Get)
	ops := make([]interface{}, len(diff))
	for i := range diff {
		op := &diff[i]
		ops[i] = op
		                                                                           
		if keys.IsStatefulKey(op.GetKey()) {
			continue
		}
		if op.IsDel() {
			node.DBManager.EnqueueDelete(op.GetKey())
		} else {
			node.DBManager.EnqueueSet(op.GetKey(), string(op.GetValue()))
		}
	}
	if _, err := node.DBManager.SyncStateUpdates(0, ops); err != nil {
		return err
	}
	return node.DBManager.ForceFlush()
}

func seedMinerLifecycleFunds(t *testing.T, spec *minerLifecycleNodeSpec, node *NodeInstance, cfg *config.Config, _ *config.GenesisConfig, peers []PeerInfo) error {
	if spec.Fixture == "stress" {
		return seedMinerLifecycleStress(t, spec, node)
	}
	if spec.Fixture != "funded-inflight" && spec.Fixture != "funded-handover" {
		return fmt.Errorf("unsupported funded fixture")
	}
	if len(peers) < 4 {
		return fmt.Errorf("four genesis members required")
	}
	members := make([]string, len(peers))
	for i, p := range peers {
		members[i] = p.Address
	}
	sort.Strings(members)
	var nextMembers []string
	if spec.Fixture == "funded-handover" {
		if len(members) < 8 {
			return fmt.Errorf("handover fixture requires eight distinct genesis miners")
		}
		nextMembers = append([]string(nil), members[4:8]...)
	}
	members = members[:4]
	user := members[0]
	groups := map[string]curve.Group{"btc": curve.NewSecp256k1Group(), "eth": curve.NewBN256Group()}
	polynomial := &dkg.Polynomial{Coefficients: []*big.Int{big.NewInt(7), big.NewInt(11), big.NewInt(13)}}
	guardianBTC, err := cfg.Frost.GuardianPublicKey("btc")
	if err != nil {
		return err
	}
	btcPoint := groups["btc"].ScalarBaseMult(big.NewInt(7))
	btcAddress, err := utils.DualCustodyTaprootAddress(btcPoint.X.FillBytes(make([]byte, 32)), guardianBTC, &chaincfg.TestNet3Params)
	if err != nil {
		return err
	}
	script, err := btc.AddressScript(btcAddress)
	if err != nil {
		return err
	}
	sv := lifecycleStateView(node)
	put := func(key string, message proto.Message) {
		raw, e := proto.Marshal(message)
		if e != nil {
			t.Fatal(e)
		}
		sv.Set(key, raw)
	}
	candidates, err := selectFrostCandidatePeers(peers, cfg.Frost)
	if err != nil {
		return err
	}
	topK, err := buildFrostActiveMinersFromPeers(candidates)
	if err != nil {
		return err
	}
	put(keys.KeyFrostActiveMiners(), topK)
	assets := map[string]string{}
	configs := buildVaultConfigs(cfg.Frost, len(peers))
	for _, name := range []string{"btc", "eth"} {
		contract := ""
		if name == "eth" {
			contract = "0x3333333333333333333333333333333333333333"
		}
		asset, err := bridgeasset.Resolve(name, contract)
		if err != nil {
			return err
		}
		assets[name] = asset.ID
		total := "10000000"
		if name == "btc" {
			total = "30000000"
		}
		token := &pb.Token{Address: asset.ID, Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: name, NativeContract: asset.Contract, TotalSupply: "0"}
		if raw, found, err := sv.Get(keys.KeyToken(asset.ID)); err != nil {
			return err
		} else if found {
			if err := proto.Unmarshal(raw, token); err != nil {
				return err
			}
		}
		supply, ok := new(big.Int).SetString(token.TotalSupply, 10)
		if !ok {
			return fmt.Errorf("invalid initial supply")
		}
		added, _ := new(big.Int).SetString(total, 10)
		token.TotalSupply = supply.Add(supply, added).String()
		put(keys.KeyToken(asset.ID), token)
		sv.Set(keys.KeyNativeTokenIndex(name, asset.Contract), []byte(asset.ID))
		balance := &pb.TokenBalanceRecord{Address: user, Token: asset.ID, Balance: &pb.TokenBalance{Balance: "0"}}
		if raw, found, err := sv.Get(keys.KeyBalance(user, asset.ID)); err != nil {
			return err
		} else if found {
			if err := proto.Unmarshal(raw, balance); err != nil {
				return err
			}
		}
		available, ok := new(big.Int).SetString(balance.Balance.Balance, 10)
		if !ok {
			return fmt.Errorf("invalid initial balance")
		}
		balance.Balance.Balance = available.Add(available, added).String()
		put(keys.KeyBalance(user, asset.ID), balance)
		vc := configs[name]
		if err := config.ValidateOnChainVaultCommitteePolicy(vc); err != nil {
			return err
		}
		put(keys.KeyFrostVaultConfig(name, 0), vc)
		put(keys.KeyFrostVaultState(name, 0), &pb.FrostVaultState{Chain: name, VaultId: 0, KeyEpoch: 1, Status: "ACTIVE", SignAlgo: vc.SignAlgo,
			GroupPubkey: groups[name].SerializePoint(groups[name].ScalarBaseMult(big.NewInt(7))), CommitteeMembers: members, CommitteeThreshold: 3,
			ActiveSinceHeight: 1, NextCommitteeReviewHeight: 1 + protocol.VaultCommitteeTermBlocks})
		                                                                        
		                                                                   
		sv.Del(keys.KeyFrostVaultTransition(name, 0, 1))
		sv.Set(keys.KeyFrostVaultAvailableBalance(name, asset.ID, 0), []byte(total))
	}
	for i, amount := range []string{"10000000", "20000000"} {
		txid := fmt.Sprintf("%064x", i+1)
		u := &pb.FrostUtxo{Txid: txid, Amount: amount, VaultId: 0, FinalizeHeight: 0, ScriptPubkey: script}
		put(keys.KeyFrostBtcUtxo(0, txid, 0), u)
		put(keys.KeyFrostBtcUtxoFIFOIndex(0, uint64(i+1)), u)
		put(keys.KeyFrostBtcSpendableUtxoIndex(0, uint64(i+1)), u)
		sv.Set(keys.KeyFrostBtcUtxoSeqRef(0, txid, 0), []byte(strconv.Itoa(i+1)))
	}
	sv.Set(keys.KeyFrostBtcUtxoFIFOSeq(0), []byte("2"))
	if err := commitLifecycleFixture(node, sv); err != nil {
		return err
	}
	                                                                            
	                                                                          
	                                                                       
	sv = lifecycleStateView(node)
	for i := 0; i < 64; i++ {
		tx := &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawRequestTx{FrostWithdrawRequestTx: &pb.FrostWithdrawRequestTx{
			Base:  &pb.BaseMessage{TxId: fmt.Sprintf("lifecycle-genesis-eth-%03d", i), FromAddress: user, ChainId: protocol.Local20ChainID},
			Chain: "eth", Asset: assets["eth"], To: fmt.Sprintf("0x%040x", 3000+i), Amount: "100000"}}}
		_, receipt, err := (&vm.FrostWithdrawRequestTxHandler{}).DryRun(tx, sv)
		if err != nil || receipt.Status != "SUCCEED" {
			return fmt.Errorf("initial Request %d: %v %+v", i, err, receipt)
		}
	}
	if err := commitLifecycleFixture(node, sv); err != nil {
		return err
	}
	reader := adapters.NewNetworkStateDBReader(node.DBManager, node.NetworkChainID)
	factory := chain.NewDefaultAdapterFactory()
	factory.RegisterAdapter(evm.NewETHAdapter())
	jobs, _, err := planning.NewJobWindowPlanner(reader, factory, 1).PlanJobWindow("eth", assets["eth"])
	if err != nil || len(jobs) != 1 {
		return fmt.Errorf("initial plan: jobs=%d err=%v", len(jobs), err)
	}
	job := jobs[0]
	coordinator, err := chain.WithdrawCoordinator(job.JobID, 1, members)
	if err != nil {
		return err
	}
	claim := &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawClaimTx{FrostWithdrawClaimTx: &pb.FrostWithdrawClaimTx{
		Base:  &pb.BaseMessage{TxId: "lifecycle-genesis-eth-claim", FromAddress: coordinator, ChainId: protocol.Local20ChainID},
		JobId: job.JobID, WithdrawIds: job.WithdrawIDs, VaultId: 0, KeyEpoch: 1, TemplateHash: job.TemplateHash, TemplateData: job.TemplateData,
		Chain: "eth", Asset: "", BatchSeq: job.BatchSeq}}}
	sv = lifecycleStateView(node)
	_, receipt, err := (&vm.FrostWithdrawClaimTxHandler{}).DryRun(claim, sv)
	if err != nil || receipt.Status != "SUCCEED" {
		return fmt.Errorf("initial Claim: %v %+v", err, receipt)
	}
	if err := commitLifecycleFixture(node, sv); err != nil {
		return err
	}
	for i, member := range members {
		if member != node.Address {
			continue
		}
		store, err := adapters.NewDBLocalShareStoreWithExternalWrapKey(node.DBManager, node.FrostWrapKey)
		if err != nil {
			return err
		}
		for _, name := range []string{"btc", "eth"} {
			share := polynomial.Evaluate(big.NewInt(int64(i+1)), groups[name])
			if err := store.SaveLocalShare(name, 0, 1, share.FillBytes(make([]byte, 32))); err != nil {
				return err
			}
		}
	}
	if err := node.DBManager.ForceFlush(); err != nil {
		return err
	}
	var transitions map[string]*pb.VaultTransitionState
	if spec.Fixture == "funded-handover" {
		transitions, err = seedLifecycleHandover(node, nextMembers, configs)
		if err != nil {
			return err
		}
	}
	publicDigest := sha256.Sum256(job.TemplateData)
	metadata := map[string]any{
		"kind": "synthetic-genesis-" + spec.Fixture, "chain_id": protocol.Local20ChainID, "committee": members, "threshold": 3,
		"btc_asset": assets["btc"], "btc_utxos": 2, "btc_available": "30000000", "eth_asset": assets["eth"],
		"requester": user, "eth_requests": 64, "eth_gross": "6400000", "job_id": job.JobID, "coordinator": coordinator,
		"template_sha256": hex.EncodeToString(publicDigest[:]), "state_root": hex.EncodeToString(node.DBManager.GetStateFingerprint()),
		"next_committee_review_height": 1 + protocol.VaultCommitteeTermBlocks, "guardian_endpoint": cfg.Frost.Guardian.Endpoint}
	if spec.Fixture == "funded-handover" {
		metadata["old_committee"], metadata["new_committee"] = members, nextMembers
		metadata["old_threshold"], metadata["new_threshold"] = 3, 3
		metadata["transition_epoch"], metadata["creation_boundary"] = 2, "preseeded-unexecuted-task"
		metadata["term_blocks"], metadata["maturity_blocks"] = protocol.VaultCommitteeTermBlocks, cfg.Frost.Vault.MaturityBlocks
		metadata["transitions"] = transitions
		metadata["epoch2_shares_seeded"], metadata["retained_fixed_key_marker"] = false, false
	}
	writeLifecycleJSON(t, filepath.Join(filepath.Dir(spec.DataDir), "funded-fixture.json"), metadata)
	return nil
}

                                                                                  
func startMinerLifecycleRuntime(t *testing.T, spec *minerLifecycleNodeSpec, node *NodeInstance, cfg *config.Config) error {
	if spec.Fixture != "funded-inflight" && spec.Fixture != "funded-handover" && spec.Fixture != "stress" {
		return fmt.Errorf("unsupported runtime fixture %q", spec.Fixture)
	}
	if spec.Fixture != "stress" {
		if err := restoreLifecycleWithdrawQueries(t, spec, node); err != nil {
			return err
		}
	} else if !spec.Observer {
		if err := startMinerLifecycleStressOracleFeeder(spec, node); err != nil {
			return err
		}
	}
	if spec.Slot == 0 {
		endpoint, err := lifecycleGuardianEndpoint(spec, []PeerInfo{{AdvertiseAddr: spec.SlotZeroEndpoint}})
		if err != nil || !lifecycleLocalIP(endpoint.Hostname()) {
			return fmt.Errorf("Guardian listener must bind this host's local interface: %v", err)
		}
		guardianBTC, err := cfg.Frost.GuardianPublicKey("btc")
		if err != nil {
			return err
		}
		guardianETH, err := cfg.Frost.GuardianPublicKey("eth")
		if err != nil {
			return err
		}
		reader := adapters.NewNetworkStateDBReader(node.DBManager, node.NetworkChainID)
		signer, err := guardian.NewSigner(guardian.KeyFile{BTCPrivateKey: fmt.Sprintf("%064x", 31), AccountPrivateKey: fmt.Sprintf("%064x", 31)}, guardianBTC, guardianETH,
			guardian.ResolverFunc(func(_ context.Context, req guardian.Request) (*guardian.Intent, error) {
				return frostruntime.ResolveGuardianIntent(reader, req)
			}))
		if err != nil {
			return err
		}
		listener, err := net.Listen("tcp", endpoint.Host)
		if err != nil {
			return err
		}
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, err := os.Stat(filepath.Join(spec.Root, "enable-custody-signing")); err != nil {
				http.Error(w, "test signing barrier", http.StatusServiceUnavailable)
				return
			}
			signer.ServeHTTP(w, r)
		})}
		t.Cleanup(func() { _ = server.Close() })
		go func() { _ = server.Serve(listener) }()
	}
	return nil
}

                                                                              
                                                                            
                                                                              
                                                                          
func restoreLifecycleWithdrawQueries(t *testing.T, spec *minerLifecycleNodeSpec, node *NodeInstance) error {
	started := time.Now()
	db := node.DBManager
	before := hex.EncodeToString(db.GetStateFingerprint())
	const pageSize = 256
	cursor := ""
	refs := make(map[string]string)
	scans, rowsRead, batches, keysRead := 0, 0, 0, 0
	for {
		rows, err := db.ScanKVWithLimitOrderedAfter(keys.KeyFrostWithdrawLiveIndexPrefix("eth", 0), cursor, pageSize, false)
		scans++
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			id := string(row.Value)
			if row.Key <= cursor || id == "" || strings.TrimSpace(id) != id {
				return fmt.Errorf("invalid lifecycle live reference %q", row.Key)
			}
			if previous, exists := refs[id]; exists && previous != row.Key {
				return fmt.Errorf("duplicate lifecycle live reference %q", id)
			}
			refs[id], cursor = row.Key, row.Key
			rowsRead++
		}
	}
	ids := make([]string, 0, len(refs))
	for id := range refs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	type queryWrite struct{ key, id string }
	writes := make([]queryWrite, 0, 3*len(ids))
	for offset := 0; offset < len(ids); offset += pageSize {
		end := min(offset+pageSize, len(ids))
		readKeys := make([]string, end-offset)
		for i, id := range ids[offset:end] {
			readKeys[i] = keys.KeyFrostWithdraw(id)
		}
		values, err := db.GetKVs(readKeys)
		batches++
		keysRead += len(readKeys)
		if err != nil {
			return err
		}
		for i, id := range ids[offset:end] {
			var state pb.FrostWithdrawState
			raw := values[readKeys[i]]
			if len(raw) == 0 || proto.Unmarshal(raw, &state) != nil || state.WithdrawId != id || state.Chain != "eth" || state.VaultId != 0 ||
				keys.KeyFrostWithdrawLiveIndex(state.Chain, state.VaultId, state.LiveSeq) != refs[id] {
				return fmt.Errorf("lifecycle live/source mismatch for %q", id)
			}
			if state.Status == "SIGNED" || state.Status == "CANCELLED" {
				continue
			}
			if state.Status != "QUEUED" && state.Status != "SIGNING" {
				return fmt.Errorf("invalid lifecycle active withdrawal status for %q", id)
			}
			for _, key := range []string{
				keys.KeyFrostWithdrawQueryGlobalState(false, state.RequestHeight, state.Seq, id),
				keys.KeyFrostWithdrawQueryChainState(state.Chain, false, state.RequestHeight, state.Seq, id),
				keys.KeyFrostWithdrawQueryChainVaultState(state.Chain, state.VaultId, false, state.RequestHeight, state.Seq, id),
			} {
				if keys.IsStatefulKey(key) || keys.StorageClassForKey(key) != keys.StorageQuery {
					return fmt.Errorf("lifecycle recovery refused non-query key %q", key)
				}
				writes = append(writes, queryWrite{key, id})
			}
		}
	}
	                                                                         
	                                                                   
	for _, write := range writes {
		db.EnqueueSet(write.key, write.id)
	}
	if err := db.ForceFlush(); err != nil {
		return err
	}
	after := hex.EncodeToString(db.GetStateFingerprint())
	if before != after {
		return fmt.Errorf("lifecycle query recovery changed StateDB fingerprint")
	}
	writeLifecycleJSON(t, filepath.Join(filepath.Dir(spec.DataDir), "query-recovery.json"), map[string]any{
		"slot": spec.Slot, "source_rows": rowsRead, "unique_ids": len(ids), "scans": scans,
		"read_batches": batches, "read_keys": keysRead, "query_writes": len(writes),
		"state_root_before": before, "state_root_after": after, "elapsed_ms": time.Since(started).Milliseconds(),
	})
	return nil
}
