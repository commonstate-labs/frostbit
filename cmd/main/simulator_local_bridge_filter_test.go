package main

import (
	"strconv"
	"testing"

	bridgeasset "dex/frost/asset"
	"dex/keys"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

func TestLocalBridgeAssetsOnlyBTCRegtest(t *testing.T) {
	var assets []simRechargeAsset
	for _, chain := range []string{"eth", "arb", "btc", "bnb", "base", "trx"} {
		assets = append(assets, simRechargeAsset{Chain: chain})
	}
	btc := localBridgeAssets(assets, "regtest")
	if len(btc) != 1 || btc[0].Chain != "btc" || len(assets) != 6 || len(localBridgeAssets(assets, "mainnet")) != 0 {
		t.Fatalf("unexpected local bridge fixtures: %+v", btc)
	}
}

func TestLocalBridgeSelectsOnlyFinalizedFixtureTransactions(t *testing.T) {
	const issuer, witness = "fixture-sender", "witness"
	status := pb.RechargeRequestStatus_RECHARGE_VOTING
	asset, err := bridgeasset.Resolve("btc", "")
	if err != nil {
		t.Fatal(err)
	}
	originals := map[string][]byte{}
	var requests []*pb.RechargeRequest
	for i := 0; i < 33; i++ {
		id := strconv.Itoa(i)
		hash := localProtocolRechargeHash(issuer, "btc", asset.ID, uint64(i))
		if i == 1 {                                                              
			hash = "manual-native-transaction-hash"
		}
		tx := generateWitnessRequestTx(issuer, "btc", hash, 0, nil, "", "1000", issuer, "5", uint64(i))
		tx.GetBase().TxId = id
		req := &pb.RechargeRequest{RequestId: id, NativeTxHash: hash, RequesterAddress: issuer, ReceiverAddress: issuer, NativeChain: "btc", Status: status, SelectedWitnesses: []string{witness}}
		if i > 2 {
			req.RequesterAddress = "manual-sender"
		}
		raw, err := proto.Marshal(tx)
		if err != nil {
			t.Fatal(err)
		}
		originals[keys.KeyTxRaw(id)] = raw
		requests = append(requests, req)
	}
	pendingKey := keys.KeyTxRaw("2")
	pending := originals[pendingKey]
	delete(originals, pendingKey)
	calls, lastSize := 0, 0
	read := func(ids []string) (map[string][]byte, error) {
		calls++
		lastSize = len(ids)
		return originals, nil
	}
	filter := localRechargeFilter{issuer: issuer}
	if got := filter.selectRequests(requests, status, "other-witness", read); len(got) != 0 || calls != 0 {
		t.Fatal("read or selected unassigned requests")
	}
	if got := filter.selectRequests(requests, status, witness, read); len(got) != 1 || got[0].RequestId != "0" || calls != 1 || lastSize != 3 {
		t.Fatal("expected one eligible fixture and a single three-key read")
	}
	originals[pendingKey] = pending
	if got := filter.selectRequests(requests, status, witness, read); len(got) != 2 || calls != 2 || lastSize != 1 {
		t.Fatal("expected a retry only for the missing original")
	}
	if got := filter.selectRequests(requests, status, witness, read); len(got) != 2 || calls != 2 {
		t.Fatal("re-read immutable transactions")
	}
	filter.selectRequests(nil, status, witness, read)
	if len(filter.known) != 0 {
		t.Fatal("kept completed assignments in memory")
	}
}
