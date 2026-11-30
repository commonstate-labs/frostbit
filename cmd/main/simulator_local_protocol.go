package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"time"

	bridgeasset "dex/frost/asset"
	"dex/frost/chain"
	"dex/frost/chain/btc"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/vm"

	"google.golang.org/protobuf/proto"
)

                                                                                
                                                                       
func localProtocolRechargeHash(owner, network, asset string, nonce uint64) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("devnet%d/recharge/%s/%s/%s/%d", pb.GetDefaultChainID(), owner, network, asset, nonce)))
	return simulatedExternalTxHash(network, digest)
}

type localProtocolWorker struct {
	arbitrationCursor string
	pending           *pb.AnyTx
	submittedHeight   uint64
	withdrawID        string
	nextWithdraw      uint64
	unstakeLock       uint64
}

func (s *TxSimulator) runLocalProtocolScenario(ctx context.Context, node *NodeInstance, addresses []string) {
	if node == nil || node.WitnessService == nil || len(addresses) < 2 {
		return
	}
	w := localProtocolWorker{unstakeLock: node.WitnessService.ConfigSnapshot().UnstakeLockBlocks}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var lastHeight uint64
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if s.paused.Load() || !isActiveSimNode(node) {
			continue
		}
		_, height := node.ConsensusManager.GetLastAccepted()
		if height <= lastHeight {
			continue
		}
		lastHeight = height
		if !w.observe(node, height) {
			continue
		}
		switch {
		case node.Address == addresses[len(addresses)-1]:
			w.pending = w.exitWitness(s, node, height)
		case node.ID == 4:
			w.pending = w.withdraw(s, node, height)
		}
		if w.pending == nil && !s.disableWitnessVote.Load() {
			w.pending = w.arbitrate(s, node, addresses[0], height)
		}
		if w.pending != nil {
			w.submittedHeight = height
		}
	}
}

func (w *localProtocolWorker) observe(node *NodeInstance, height uint64) bool {
	if w.pending == nil {
		return true
	}
	id := w.pending.GetTxId()
	receipt, err := node.DBManager.GetTxReceipt(id)
	if err != nil {
		                                                                   
		                                                                    
		if w.pending.GetArbitrationVoteTx() != nil && height-w.submittedHeight >= 24 && node.TxPool.GetTransactionById(id) == nil {
			w.pending = nil
			return true
		}
		return false
	}
	                                                                      
	                                                                   
	if receipt.BlockHeight == 0 || (receipt.Status != "SUCCEED" && receipt.Status != "FAILED") {
		return false
	}
	if receipt.Status == "SUCCEED" && w.pending.GetFrostWithdrawRequestTx() != nil {
		                                                                  
		raw, err := node.DBManager.Get(keys.KeyFrostWithdrawTxRef(id))
		if err != nil || len(raw) == 0 {
			return false
		}
		w.withdrawID = string(raw)
	}
	if receipt.Status != "SUCCEED" {
		logs.Info("Local protocol simulation: %T at height %d: %s", w.pending.Content, receipt.BlockHeight, receipt.Error)
	}
	w.pending = nil
	return true
}

                                                                         
                                                                            
func (w *localProtocolWorker) arbitrate(s *TxSimulator, node *NodeInstance, issuer string, height uint64) *pb.AnyTx {
	prefix := keys.KeyArbitratorChallengePrefix(node.Address)
	rows, err := node.DBManager.ScanKVWithLimitOrderedAfter(prefix, w.arbitrationCursor, 1, false)
	if err != nil || len(rows) == 0 {
		w.arbitrationCursor = ""
		return nil
	}
	w.arbitrationCursor = rows[0].Key
	id := string(rows[0].Value)
	raw, found, err := node.DBManager.GetState(keys.KeyChallengeRecord(id))
	var ch pb.ChallengeRecord
	if err != nil || !found || proto.Unmarshal(raw, &ch) != nil || ch.ChallengeId != id || ch.ChallengerAddress != issuer ||
		ch.Reason != "simulator auto-challenge" || ch.Status != pb.ChallengeStatus_CHALLENGE_ACTIVE || ch.BallotRound == 0 ||
		height >= ch.DeadlineHeight || !slices.Contains(ch.Arbitrators, node.Address) {
		return nil
	}
	state, err := node.DBManager.GetKVs([]string{keys.KeyRechargeRequest(ch.RequestId), keys.KeyTxRaw(ch.RequestId), keys.KeyArbitrationVoteRound(id, ch.BallotRound, node.Address)})
	if err != nil || len(state[keys.KeyArbitrationVoteRound(id, ch.BallotRound, node.Address)]) > 0 {
		return nil
	}
	var req pb.RechargeRequest
	var original pb.AnyTx
	if proto.Unmarshal(state[keys.KeyRechargeRequest(ch.RequestId)], &req) != nil || proto.Unmarshal(state[keys.KeyTxRaw(ch.RequestId)], &original) != nil ||
		!isLocalProtocolRecharge(&req, &original, issuer) || req.ChallengeId != id {
		return nil
	}
	                                                                        
	                                                               
	return localProtocolAdmitted(s.submitGeneratedProtocolTx(node, func(nonce uint64) *pb.AnyTx {
		return &pb.AnyTx{Content: &pb.AnyTx_ArbitrationVoteTx{ArbitrationVoteTx: &pb.ArbitrationVoteTx{
			Base: localProtocolBase(node.Address, nonce), ChallengeId: id, BallotRound: ch.BallotRound,
			Vote: &pb.WitnessVote{RequestId: req.RequestId, WitnessAddress: node.Address, VoteType: pb.WitnessVoteType_VOTE_ABSTAIN, BallotRound: ch.BallotRound, Timestamp: uint64(time.Now().Unix())},
		}}}
	}))
}

func isLocalProtocolRecharge(req *pb.RechargeRequest, original *pb.AnyTx, issuer string) bool {
	tx := original.GetWitnessRequestTx()
	if tx == nil || tx.GetBase() == nil || issuer == "" || req.RequestId == "" || original.GetTxId() != req.RequestId ||
		tx.Base.FromAddress != issuer || req.RequesterAddress != issuer || req.ReceiverAddress != issuer || req.NativeChain != chain.ChainBTC ||
		tx.NativeChain != chain.ChainBTC || tx.NativeContract != "" || tx.ReceiverAddress != issuer || tx.NativeTxHash != req.NativeTxHash {
		return false
	}
	asset, err := bridgeasset.Resolve(chain.ChainBTC, "")
	return err == nil && req.NativeTxHash == localProtocolRechargeHash(issuer, chain.ChainBTC, asset.ID, tx.Base.Nonce)
}

func localProtocolBase(owner string, nonce uint64) *pb.BaseMessage {
	return &pb.BaseMessage{FromAddress: owner, Nonce: nonce, Fee: "1000", Status: pb.Status_PENDING}
}

func localProtocolAdmitted(_ uint64, tx *pb.AnyTx, admitted bool) *pb.AnyTx {
	if !admitted {
		return nil
	}
	return tx
}

func localWitnessExitTx(info *pb.WitnessInfo, owner string, height, lock, nonce uint64) *pb.AnyTx {
	if info.Address != owner || info.ActiveCaseCount != 0 || (info.ReservedStakeAmount != "" && info.ReservedStakeAmount != "0") || !simPositiveBalance(info.StakeAmount) {
		return nil
	}
	switch info.Status {
	case pb.WitnessStatus_WITNESS_ACTIVE:
		return generateWitnessStakeTx(owner, pb.OrderOp_REMOVE, info.StakeAmount, nonce)
	case pb.WitnessStatus_WITNESS_UNSTAKING:
		if height >= info.UnstakeHeight && height-info.UnstakeHeight >= lock {
			return &pb.AnyTx{Content: &pb.AnyTx_WitnessClaimStakeTx{WitnessClaimStakeTx: &pb.WitnessClaimStakeTx{Base: localProtocolBase(owner, nonce)}}}
		}
	}
	return nil
}

func (w *localProtocolWorker) exitWitness(s *TxSimulator, node *NodeInstance, height uint64) *pb.AnyTx {
	raw, found, err := node.DBManager.GetState(keys.KeyWitnessInfo(node.Address))
	var info pb.WitnessInfo
	if err != nil || !found || proto.Unmarshal(raw, &info) != nil || localWitnessExitTx(&info, node.Address, height, w.unstakeLock, 0) == nil {
		return nil
	}
	return localProtocolAdmitted(s.submitGeneratedTx(node, func(nonce uint64) *pb.AnyTx {
		return localWitnessExitTx(&info, node.Address, height, w.unstakeLock, nonce)
	}))
}

func localCancellableWithdrawal(withdraw *pb.FrostWithdrawState, owner, id string) bool {
	if id == "" || withdraw.WithdrawId != id || withdraw.Requester != owner || withdraw.Chain != chain.ChainBTC {
		return false
	}
	if withdraw.BtcProtocolVersion == protocol.BTCIsolationVersion {
		return simPositiveBalance(withdraw.BtcUnallocatedAmount)
	}
	return withdraw.Status == string(vm.WithdrawStatusQueued) && withdraw.JobId == ""
}

func (w *localProtocolWorker) withdraw(s *TxSimulator, node *NodeInstance, height uint64) *pb.AnyTx {
	if w.withdrawID != "" {
		id := w.withdrawID
		state, err := node.DBManager.GetKVs([]string{keys.KeyFrostWithdraw(id), keys.KeyFrostPermanentWithdraw(id)})
		if err != nil {
			return nil
		}
		raw := state[keys.KeyFrostWithdraw(id)]
		if len(raw) == 0 {
			raw = state[keys.KeyFrostPermanentWithdraw(id)]
		}
		var withdrawal pb.FrostWithdrawState
		if proto.Unmarshal(raw, &withdrawal) != nil || !localCancellableWithdrawal(&withdrawal, node.Address, id) {
			w.withdrawID = ""
			return nil
		}
		tx := localProtocolAdmitted(s.submitGeneratedTx(node, func(nonce uint64) *pb.AnyTx {
			return &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawCancelTx{FrostWithdrawCancelTx: &pb.FrostWithdrawCancelTx{Base: localProtocolBase(node.Address, nonce), WithdrawId: id}}}
		}))
		if tx != nil {
			w.withdrawID = ""
		}
		return tx
	}
	if height < w.nextWithdraw {
		return nil
	}
	                                                                          
	                                                                     
	w.nextWithdraw = height + 5
	raw, found, err := node.DBManager.GetState(keys.KeyFrostVaultState(chain.ChainBTC, 0))
	var vault pb.FrostVaultState
	if err != nil || !found || proto.Unmarshal(raw, &vault) != nil || len(vault.GroupPubkey) == 0 || vault.Status != vm.VaultStatusActive {
		return nil
	}
	if blocked, _, ok := s.shouldBackpressureSimWithdrawQueue(); !ok || blocked {
		return nil
	}
	asset, err := bridgeasset.Resolve(chain.ChainBTC, "")
	if err != nil {
		return nil
	}
	to, err := s.buildSimWithdrawAddress(chain.ChainBTC, node.Address)
	if err != nil {
		return nil
	}
	isolated, err := chain.BTCIsolationActive(node.DBManager.GetState)
	if err != nil {
		return nil
	}
	tx := localProtocolAdmitted(s.submitGeneratedTx(node, func(nonce uint64) *pb.AnyTx {
		return localProtocolBTCWithdrawal(node.Address, to, asset.ID, nonce, isolated)
	}))
	if tx != nil {
		w.nextWithdraw = height + 100
	}
	return tx
}

func localProtocolBTCWithdrawal(owner, to, asset string, nonce uint64, isolated bool) *pb.AnyTx {
	amount := strconv.FormatUint(10*btc.MinimumWithdrawAmountSats, 10)
	tx := generateWithdrawRequestTx(owner, chain.ChainBTC, asset, to, amount, nonce)
	if isolated {
		req := tx.GetFrostWithdrawRequestTx()
		req.BtcProtocolVersion = protocol.BTCIsolationVersion
		req.BtcMaxParts = 1
		req.BtcMaxTotalFee = strconv.FormatUint(btc.MinimumWithdrawAmountSats, 10)
	}
	return tx
}
