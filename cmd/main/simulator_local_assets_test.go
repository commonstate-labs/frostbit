package main

import (
	"dex/keys"
	"dex/pb"
	"dex/txverify"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/proto"
)

func TestLocalAssetCycleExecutesAndRestoresSupply(t *testing.T) {
	f := newSimMarketExecution(t, 2, false, false)
	const chainID = 51520
	pb.SetDefaultChainID(chainID)
	f.exec.SetNetworkChainID(chainID)
	issuer, partner := f.nodes[0], f.nodes[1]
	target := localAssetFreezeTarget(issuer.Address)
	pub := issuer.KeyManager.PublicKeyBytes()
	issue := localAssetIssueTx(issuer.Address, 0, pub)
	id := issue.GenerateTxID()
	intent := localAssetIssue{Issuer: issuer.Address, Nonce: 0, ID: id}
	path := filepath.Join(t.TempDir(), "asset.json")
	if err := intent.save(path); err != nil {
		t.Fatal(err)
	}
	if saved, err := loadLocalAssetIssue(path, issuer.Address, pub); err != nil || saved != intent {
		t.Fatalf("reopened intent %+v: %v", saved, err)
	}
	if _, err := loadLocalAssetIssue(path, partner.Address, partner.KeyManager.PublicKeyBytes()); err == nil {
		t.Fatal("accepted an intent from another network")
	}
	sign := func(tx *pb.AnyTx, actor *NodeInstance) {
		t.Helper()
		if _, err := txverify.SignWithKeyManager(tx, actor.KeyManager); err != nil {
			t.Fatal(err)
		}
		if err := txverify.Verify(tx, chainID); err != nil {
			t.Fatal(err)
		}
	}
	sign(issue, issuer)
	if issue.GetTxId() != id {
		t.Fatal("asset ID changed during signing")
	}
	f.commit(t, issue)
	visited := map[string]int{}
	for step := 0; step < 12; step++ {
		token, err := f.db.GetToken(id)
		if err != nil {
			t.Fatal(err)
		}
		raw, _, err := f.db.GetState(keys.KeyFreeze(target, id))
		if err != nil {
			t.Fatal(err)
		}
		var actor *NodeInstance
		var action *pb.AnyTx
		for _, n := range f.nodes {
			nonce, ok := finalizedSimAccountNonce(n)
			if !ok {
				t.Fatal("missing confirmed account")
			}
			tx := localAssetAction(token, &pb.BaseMessage{FromAddress: n.Address, Nonce: nonce, Fee: "1000"}, issuer.Address, partner.Address, target, string(raw) == "true")
			if tx != nil {
				if action != nil {
					t.Fatal("two simultaneous actions for the same state")
				}
				actor, action = n, tx
			}
		}
		if action == nil {
			t.Fatalf("no action at step %d", step)
		}
		sign(action, actor)
		f.commit(t, action)
		field := action.ProtoReflect().WhichOneof(action.ProtoReflect().Descriptor().Oneofs().ByName("content"))
		visited[string(field.Name())]++
	}
	if visited["mint_token_tx"] != 2 || visited["burn_token_tx"] != 2 || visited["freeze_tx"] != 4 || visited["transfer_ownership_tx"] != 4 {
		t.Fatalf("cycle coverage: %v", visited)
	}
	token, err := f.db.GetToken(id)
	if err != nil || token.Owner != issuer.Address || token.TotalSupply != "100" {
		t.Fatalf("final token %+v: %v", token, err)
	}
	if _, exists, err := f.db.GetState(keys.KeyFreeze(target, id)); err != nil || exists {
		t.Fatalf("freeze marker after cycle: exists=%v err=%v", exists, err)
	}
	data, exists, err := f.db.GetState(keys.KeyBalance(issuer.Address, id))
	var balance pb.TokenBalanceRecord
	if !exists || err != nil || proto.Unmarshal(data, &balance) != nil || balance.GetBalance().GetBalance() != "100" {
		t.Fatal("original supply did not remain with the issuer")
	}
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadLocalAssetIssue(path, issuer.Address, pub); err == nil {
		t.Fatal("accepted corrupt issuance record")
	}
}
