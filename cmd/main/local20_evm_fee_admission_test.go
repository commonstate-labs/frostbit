package main

import (
	"math/big"
	"testing"

	"dex/protocol"
	"dex/txverify"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

func TestValidatorUsesCurrentLocal20FeesFromGenesis(t *testing.T) {
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	receiver := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")
	signed, err := types.SignNewTx(key, types.NewEIP155Signer(big.NewInt(protocol.Local20ChainID)), &types.LegacyTx{
		To: &receiver, Gas: 25_000, GasPrice: big.NewInt(480_000_000), Value: big.NewInt(10_000_000_000),
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := signed.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	historical, err := txverify.ProjectLocal20EVMTransferAtHeight(raw, protocol.Local20ChainID, protocol.Local20EVMFeeActivationHeight-1)
	if err != nil {
		t.Fatal(err)
	}
	current, err := txverify.ProjectLocal20EVMTransfer(raw, protocol.Local20ChainID)
	if err != nil {
		t.Fatal(err)
	}
	for _, finalizedHeight := range []uint64{0, 1} {
		validator := &TestValidator{ChainID: protocol.Local20ChainID, FinalizedHeight: func() uint64 { return finalizedHeight }}
		if err := validator.CheckAnyTx(historical); err == nil {
			t.Fatalf("old fee admitted after finalized height %d", finalizedHeight)
		}
		if err := validator.CheckAnyTx(current); err != nil {
			t.Fatalf("current admission rejected after finalized height %d: %v", finalizedHeight, err)
		}
	}
}
