package main

import (
	"crypto/sha256"
	"testing"

	bridgeasset "dex/frost/asset"
	"dex/frost/chain"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/vm"
	"dex/witness"

	"google.golang.org/protobuf/proto"
)

func TestLocalProtocolRechargeHashBindsChain(t *testing.T) {
	original := pb.GetDefaultChainID()
	t.Cleanup(func() { pb.SetDefaultChainID(original) })
	pb.SetDefaultChainID(51520)
	legacy := localProtocolRechargeHash("issuer", "btc", "asset", 7)
	digest := sha256.Sum256([]byte("devnet51520/recharge/issuer/btc/asset/7"))
	if legacy != simulatedExternalTxHash("btc", digest) {
		t.Fatal("51520 fixture changed")
	}
	pb.SetDefaultChainID(50120)
	if localProtocolRechargeHash("issuer", "btc", "asset", 7) == legacy {
		t.Fatal("same transaction fixture on two local networks")
	}
}

func TestLocalProtocolRecognizesOnlyItsBTCFixture(t *testing.T) {
	const owner = "local-issuer"
	asset, err := bridgeasset.Resolve(chain.ChainBTC, "")
	if err != nil {
		t.Fatal(err)
	}
	hash := localProtocolRechargeHash(owner, chain.ChainBTC, asset.ID, 19)
	tx := generateWitnessRequestTx(owner, chain.ChainBTC, hash, 0, nil, "", "15000", owner, "1000", 19)
	tx.GetBase().TxId = "confirmed-tx"
	req := &pb.RechargeRequest{RequestId: "confirmed-tx", RequesterAddress: owner, ReceiverAddress: owner, NativeChain: chain.ChainBTC, NativeTxHash: hash}
	if !isLocalProtocolRecharge(req, tx, owner) {
		t.Fatal("local BTC proof did not match")
	}
	tx.GetBase().Nonce++
	if isLocalProtocolRecharge(req, tx, owner) {
		t.Fatal("matched another nonce")
	}
	tx.GetBase().Nonce--
	req.NativeTxHash = "real deposit hash"
	if isLocalProtocolRecharge(req, tx, owner) {
		t.Fatal("matched an unrelated deposit")
	}
}

func TestLocalProtocolDispatchesWitnessExitAndClaim(t *testing.T) {
	f := newSimMarketExecution(t, 1, true, false)
	w := localProtocolWorker{unstakeLock: 50}
	n := f.nodes[0]
	tx := localProtocolAdmitted(f.sim.submitGeneratedTx(n, func(nonce uint64) *pb.AnyTx {
		return generateWitnessStakeTx(n.Address, pb.OrderOp_ADD, "3200000000", nonce)
	}))
	if tx == nil {
		t.Fatal("missing stake transaction")
	}
	f.commit(t, tx)
	if err := f.db.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	exit := w.exitWitness(f.sim, n, f.height)
	if exit == nil || exit.GetWitnessStakeTx().GetOp() != pb.OrderOp_REMOVE {
		t.Fatal("missing exit")
	}
	f.commit(t, exit)
	if err := f.db.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	if w.exitWitness(f.sim, n, f.height) != nil {
		t.Fatal("claim during lock")
	}
	for range w.unstakeLock {
		f.commit(t)
	}
	claim := w.exitWitness(f.sim, n, f.height)
	if claim == nil || claim.GetWitnessClaimStakeTx() == nil {
		t.Fatal("missing stake claim")
	}
	f.commit(t, claim)
	raw, found, err := f.db.GetState(keys.KeyWitnessInfo(n.Address))
	var info pb.WitnessInfo
	if err != nil || !found || proto.Unmarshal(raw, &info) != nil || info.Status != pb.WitnessStatus_WITNESS_EXITED || info.StakeAmount != "0" {
		t.Fatalf("claim left witness active: %+v %v", info.GetStatus(), err)
	}
	if w.exitWitness(f.sim, n, f.height) != nil {
		t.Fatal("repeated a completed exit")
	}
	info.Status = pb.WitnessStatus_WITNESS_UNSTAKING
	info.StakeAmount = "99"
	info.ActiveCaseCount = 1
	if localWitnessExitTx(&info, n.Address, 99999, 1, 0) != nil {
		t.Fatal("attempted claim during an open case")
	}
}

func TestLocalProtocolCancelsOnlyOwnedAndRefundableBTC(t *testing.T) {
	state := &pb.FrostWithdrawState{WithdrawId: "a", Requester: "owner", Chain: chain.ChainBTC, Status: "QUEUED"}
	if !localCancellableWithdrawal(state, "owner", "a") || localCancellableWithdrawal(state, "other", "a") {
		t.Fatal("wrong ownership gate")
	}
	state.JobId = "job"
	if localCancellableWithdrawal(state, "owner", "a") {
		t.Fatal("cancelling after signing started")
	}
	state.BtcProtocolVersion = protocol.BTCIsolationVersion
	state.BtcUnallocatedAmount = "75"
	if !localCancellableWithdrawal(state, "owner", "a") {
		t.Fatal("missed refundable part")
	}
	state.BtcUnallocatedAmount = "0"
	if localCancellableWithdrawal(state, "owner", "a") {
		t.Fatal("no refund due")
	}
}

func TestLocalProtocolBTCWithdrawalTerms(t *testing.T) {
	for _, isolated := range []bool{false, true} {
		tx := localProtocolBTCWithdrawal("owner", "destination", "asset", 17, isolated).GetFrostWithdrawRequestTx()
		if tx.Amount != "100000" || (isolated && (tx.BtcMaxTotalFee != "10000" || tx.BtcMaxParts != 1 || tx.BtcProtocolVersion != protocol.BTCIsolationVersion)) || (!isolated && (tx.BtcMaxTotalFee != "" || tx.BtcMaxParts != 0 || tx.BtcProtocolVersion != 0)) {
			t.Fatalf("unexpected BTC request %+v", tx)
		}
	}
}

func TestLocalProtocolVotesOnlyOncePerAssignedRound(t *testing.T) {
	f := newSimMarketExecution(t, 2, true, false)
	f.exec.SetWitnessService(witness.NewService(witness.DefaultConfig()))
	issuer, voter := f.nodes[0], f.nodes[1]
	asset, err := bridgeasset.Resolve(chain.ChainBTC, "")
	if err != nil {
		t.Fatal(err)
	}
	hash := localProtocolRechargeHash(issuer.Address, chain.ChainBTC, asset.ID, 7)
	source := generateWitnessRequestTx(issuer.Address, chain.ChainBTC, hash, 0, nil, "", "100000", issuer.Address, "1000", 7)
	source.GetBase().TxId = "request"
	req := &pb.RechargeRequest{RequestId: "request", NativeChain: chain.ChainBTC, NativeTxHash: hash, ReceiverAddress: issuer.Address, RequesterAddress: issuer.Address, ChallengeId: "challenge", ArbitrationProtocolVersion: protocol.ArbitrationProtocolVersion, Status: pb.RechargeRequestStatus_RECHARGE_CHALLENGED}
	ch := &pb.ChallengeRecord{ChallengeId: "challenge", RequestId: req.RequestId, Reason: "simulator auto-challenge", ChallengerAddress: issuer.Address, Status: pb.ChallengeStatus_CHALLENGE_ACTIVE, ArbitrationRound: 1, OrdinaryCommitteeSizes: []uint32{4, 8, 16}, OrdinaryThresholdBps: 7500, BallotRound: 1, Arbitrators: []string{voter.Address, "second", "third", "fourth"}, DeadlineHeight: 1000}
	ops := []interface{}{&vm.WriteOp{Key: keys.KeyArbitratorChallenge(voter.Address, ch.ChallengeId), Value: []byte(ch.ChallengeId)}}
	for key, msg := range map[string]proto.Message{keys.KeyRechargeRequest(req.RequestId): req, keys.KeyChallengeRecord(ch.ChallengeId): ch} {
		raw, err := proto.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		ops = append(ops, &vm.WriteOp{Key: key, Value: raw})
	}
	if _, err := f.db.SyncFinalizedStateUpdates(f.height, ops, false); err != nil {
		t.Fatal(err)
	}
	raw, err := proto.Marshal(source)
	if err != nil {
		t.Fatal(err)
	}
	f.db.EnqueueSet(keys.KeyTxRaw(req.RequestId), string(raw))
	if err := f.db.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	w := localProtocolWorker{}
	if tx := w.arbitrate(f.sim, issuer, issuer.Address, f.height); tx != nil {
		t.Fatal("unassigned signer")
	}
	tx := w.arbitrate(f.sim, voter, issuer.Address, f.height)
	if tx == nil || tx.GetArbitrationVoteTx().Vote.VoteType != pb.WitnessVoteType_VOTE_ABSTAIN {
		t.Fatal("missing evidence-aware ballot")
	}
	f.commit(t, tx)
	if err := f.db.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	restarted := localProtocolWorker{}
	if dup := restarted.arbitrate(f.sim, voter, issuer.Address, f.height); dup != nil {
		t.Fatal("duplicate after restart")
	}
}

func TestLocalProtocolFinalizedBTCRequestToCancellation(t *testing.T) {
	f := newSimMarketExecution(t, 1, true, false)
	node := f.nodes[0]
	vault := &pb.FrostVaultState{Chain: chain.ChainBTC, VaultId: 0, Status: vm.VaultStatusActive, GroupPubkey: []byte{1}}
	raw, err := proto.Marshal(vault)
	if err != nil {
		t.Fatal(err)
	}
	asset, err := bridgeasset.Resolve(chain.ChainBTC, "")
	if err != nil {
		t.Fatal(err)
	}
	f.sim.btcNetwork = "regtest"
	cfg, err := proto.Marshal(&pb.FrostVaultConfig{Chain: chain.ChainBTC, SignAlgo: chain.SignAlgoBTC, BtcNetwork: "regtest", VaultCount: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.SyncFinalizedStateUpdates(f.height, []interface{}{&vm.WriteOp{Key: keys.KeyFrostVaultState(chain.ChainBTC, 0), Value: raw}, &vm.WriteOp{Key: keys.KeyFrostVaultConfig(chain.ChainBTC, 0), Value: cfg}, &vm.WriteOp{Key: keys.KeyNativeTokenIndex(chain.ChainBTC, ""), Value: []byte(asset.ID)}}, false); err != nil {
		t.Fatal(err)
	}
	w := localProtocolWorker{}
	w.pending = w.withdraw(f.sim, node, f.height)
	if w.pending == nil || w.pending.GetFrostWithdrawRequestTx() == nil {
		t.Fatal("expected withdrawal request")
	}
	f.commit(t, w.pending)
	if err = f.db.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	if !w.observe(node, f.height) || w.withdrawID == "" {
		t.Fatal("could not resolve finalized withdrawal ID from StateDB")
	}
	cancel := w.withdraw(f.sim, node, f.height)
	if cancel == nil || cancel.GetFrostWithdrawCancelTx() == nil {
		t.Fatal("expected cancellation")
	}
	f.commit(t, cancel)
}
