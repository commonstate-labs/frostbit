package testharness

import (
	"bytes"
	"dex/assetid"
	"fmt"
	"strconv"
	"testing"

	"dex/config"
	"dex/frost/runtime/committee"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/vm"
	"google.golang.org/protobuf/proto"
)

                                                                        
                                                                                
                                                                               
func TestMinerFundedLifecycleFrozenCustodiansFinishClaimedWithdrawals(t *testing.T) {
	previous := pb.GetDefaultChainID()
	pb.SetDefaultChainID(config.DefaultChainID)
	defer pb.SetDefaultChainID(previous)
	f := newBatchQueueFixture(t, 0)
	h := f.h
	stake := strconv.FormatUint(protocol.MinMinerStakeRaw, 10)
	for _, member := range h.Committee {
		minerFundedQueueSigned(t, h, h.BuildMinerTx(member, pb.OrderOp_ADD, stake))
	}
	batchMineOK(t, h)
	for _, name := range []string{"btc", "eth"} {
		want := 256
		if name == "eth" {
			want = 64
		}
		job := f.agreedJob(t, name, want)
		f.jobs[job.JobID] = job
		if got := f.tick(t, name); len(got) != 1 || got[0].JobID != job.JobID {
			t.Fatalf("%s did not start the agreed batch", name)
		}
	}
	claims := map[string]*pb.FrostWithdrawClaimTx{}
	for len(claims) < 2 {
		select {
		case claim := <-f.submitter.claims:
			claims[claim.Chain] = claim
		case err := <-f.net.errors:
			t.Fatal(err)
		case <-f.ctx.Done():
			t.Fatal("Claim timeout")
		}
	}
	batchMineOK(t, h)
	select {
	case <-f.net.bothStarted:
	case err := <-f.net.errors:
		t.Fatal(err)
	case <-f.ctx.Done():
		t.Fatal("ROAST sessions did not start")
	}
	                                                                        
	                                                                            
	                                                                            
	exiting := h.Committee[:3]
	for _, member := range exiting {
		minerFundedQueueSigned(t, h, h.BuildMinerTx(member, pb.OrderOp_REMOVE, ""))
	}
	batchMineOK(t, h)
	exitHeight := h.Height()
	assertFrozen := func() {
		t.Helper()
		for _, member := range exiting {
			if h.Liveness.GetMinerState(member) != int(liveness.StateFrozen) || h.Liveness.IsActiveOrProbation(member) {
				t.Fatalf("exiting custodian still mines: %s", member)
			}
			var balance pb.TokenBalanceRecord
			if err := proto.Unmarshal(batchMustRead(t, h, keys.KeyBalance(member, assetid.FB)), &balance); err != nil {
				t.Fatal(err)
			}
			if balance.GetBalance().GetMinerLockedBalance() != stake {
				t.Fatalf("custody stake released: %+v", &balance)
			}
			batchMustRead(t, h, keys.KeyMinerExitRecord(member))
		}
		                                                                   
		                                                                       
		provider := committee.NewDefaultVaultCommitteeProvider(f.reader, committee.DefaultVaultCommitteeProviderConfig())
		for _, chain := range []string{"btc", "eth"} {
			signers, err := provider.VaultCommittee(chain, 0, 1)
			if err != nil || len(signers) != len(h.Committee) {
				t.Fatalf("serving provider lost custodians: %s %v", chain, err)
			}
			for i, signer := range signers {
				if string(signer.ID) != h.Committee[i] || signer.Index != uint32(i) || !bytes.Equal(signer.PublicKey, h.KeyManagers[h.Committee[i]].PublicKeyBytes()) {
					t.Fatalf("serving provider changed old epoch signer %d: %+v", i, signer)
				}
			}
			threshold, err := provider.CalculateThreshold(chain, 0)
			if err != nil || threshold != 3 {
				t.Fatalf("serving threshold changed: %d %v", threshold, err)
			}
		}
	}
	assertFrozen()
	                                                                      
	                                                          
	for h.Height() < exitHeight+100 {
		batchMineOK(t, h)
	}
	assertFrozen()
	for name, claim := range claims {
		var job pb.FrostWithdrawJobState
		if err := proto.Unmarshal(batchMustRead(t, h, keys.KeyFrostWithdrawJob(claim.JobId)), &job); err != nil {
			t.Fatal(err)
		}
		if job.Status != "CLAIMED" {
			t.Fatalf("%s in-flight claim changed: %s", name, job.Status)
		}
	}
	close(f.net.gate)
	signed := batchReceiveSigned(t, f.ctx, f.submitter, f.net)
	var signedTxs []*pb.AnyTx
	for _, name := range []string{"btc", "eth"} {
		f.net.mu.Lock()
		shares := len(f.net.sessionShares[claims[name].JobId])
		f.net.mu.Unlock()
		if shares < 3 {
			t.Fatalf("%s used only %d real partial signatures", name, shares)
		}
		signedTxs = append(signedTxs, &pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawSignedTx{FrostWithdrawSignedTx: signed[name]}})
	}
	batchMineOK(t, h, signedTxs...)
	assertFrozen()                                                                
	durable := map[string][]byte{}
	for _, name := range []string{"btc", "eth"} {
		claim := claims[name]
		if _, exists := h.RawGet(keys.KeyFrostWithdrawJob(claim.JobId)); exists {
			t.Fatal("Signed left a hot claimed job")
		}
		for _, id := range claim.WithdrawIds {
			var withdrawal pb.FrostWithdrawState
			key := keys.KeyFrostPermanentWithdraw(id)
			raw := batchMustRead(t, h, key)
			if err := proto.Unmarshal(raw, &withdrawal); err != nil {
				t.Fatal(err)
			}
			if withdrawal.Status != "SIGNED" {
				t.Fatalf("withdrawal did not finish: %+v", &withdrawal)
			}
			durable[key] = raw
		}
		durable[keys.KeyFrostVaultAvailableBalance(name, f.assets[name], 0)] = batchMustRead(t, h, keys.KeyFrostVaultAvailableBalance(name, f.assets[name], 0))
	}
	                                                                         
	                                                                      
	replay, err := h.MineBlock(signedTxs...)
	if err != nil {
		t.Fatal(err)
	}
	if len(replay.Receipts) != 2 {
		t.Fatal("missing replay receipts")
	}
	for _, receipt := range replay.Receipts {
		if receipt.Status != "FAILED" {
			t.Fatalf("retired job was accepted again: %+v", receipt)
		}
	}
	for key, want := range durable {
		if !bytes.Equal(batchMustRead(t, h, key), want) {
			t.Fatalf("replay changed %s", key)
		}
	}
	assertFrozen()
	                                                                          
	recovered := liveness.NewTracker(liveness.DefaultConfig())
	recovered.SetStore(h.DB)
	for _, member := range exiting {
		if !recovered.IsRegistered(member) || recovered.GetMinerState(member) != int(liveness.StateFrozen) {
			t.Fatal("restart lost frozen custody obligation")
		}
	}
	t.Logf("strict-conservation flow: 1500 signed requests, 320 completed withdrawals, 3 Frozen/4 custodians, maturity=%d blocks; no external broadcast", h.Height()-exitHeight)
}

func minerFundedQueueSigned(t *testing.T, h *Harness, tx *pb.AnyTx) {
	t.Helper()
	tx.GetBase().ChainId = config.DefaultChainID
	                                                                     
	                                                                          
	                                                                     
	var account pb.Account
	if err := proto.Unmarshal(batchMustRead(t, h, keys.KeyAccount(tx.GetBase().FromAddress)), &account); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.nonces[account.Address] = account.Nonce
	h.mu.Unlock()
	if err := h.QueueTx(tx); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	tx = h.queue[len(h.queue)-1]
	if miner := tx.GetMinerTx(); miner != nil && miner.Op == pb.OrderOp_ADD {
		digest, err := vm.MinerRegistrationPoPDigest(miner)
		if err != nil {
			t.Fatal(err)
		}
		miner.BlsProof, err = h.KeyManagers[miner.Base.FromAddress].SignBLS(digest)
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := txverify.SignWithPrivateKey(tx, h.PrivateKeys[tx.GetBase().FromAddress]); err != nil {
		t.Fatal(err)
	}
	if err := txverify.Verify(tx, config.DefaultChainID); err != nil {
		t.Fatal(fmt.Errorf("signed miner envelope: %w", err))
	}
}
