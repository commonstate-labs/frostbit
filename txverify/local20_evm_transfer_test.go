package txverify

import (
	"bytes"
	"crypto/ecdsa"
	"dex/assetid"
	"dex/pb"
	"dex/protocol"
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

func local20EVMSigningKey(t testing.TB) *ecdsa.PrivateKey {
	t.Helper()
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func local20SignedBytes(t testing.TB, tx types.TxData, signer types.Signer, key *ecdsa.PrivateKey) ([]byte, *types.Transaction) {
	t.Helper()
	signed, err := types.SignNewTx(key, signer, tx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := signed.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	return raw, signed
}

func local20EVMLegacyTx() *types.LegacyTx {
	to := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")
	return &types.LegacyTx{
		To: &to, Nonce: 42, Gas: 25_000, GasPrice: big.NewInt(400_000_000), Value: big.NewInt(12_340_000_000_000_000),
	}
}

func TestProjectLocal20EVMTransferFees(t *testing.T) {
	key := local20EVMSigningKey(t)
	chainID := big.NewInt(50120)
	signer := types.NewLondonSigner(chainID)
	for _, tt := range []struct {
		name    string
		type2   bool
		cap     int64
		tip     int64
		wantFee string
	}{
		{name: "legacy base", cap: 400_000_000, wantFee: "1000"},
		{name: "legacy sub-unit price", cap: 400_399_999, wantFee: "1000"},
		{name: "legacy next native unit", cap: 400_400_000, wantFee: "1001"},
		{name: "legacy higher price", cap: 499_999_999, wantFee: "1249"},
		{name: "type 2 base", type2: true, cap: 800_000_000, wantFee: "1000"},
		{name: "type 2 tip", type2: true, cap: 800_000_000, tip: 19_999_999, wantFee: "1049"},
		{name: "type 2 cap clamps tip", type2: true, cap: 499_999_999, tip: 200_000_000, wantFee: "1249"},
		{name: "legacy below base", cap: 399_999_999},
		{name: "type 2 below base", type2: true, cap: 399_999_999, tip: 100_000_000},
		{name: "type 2 tip above cap", type2: true, cap: 400_000_000, tip: 400_000_001},
	} {
		t.Run(tt.name, func(t *testing.T) {
			legacy := local20EVMLegacyTx()
			legacy.GasPrice = big.NewInt(tt.cap)
			var tx types.TxData = legacy
			if tt.type2 {
				tx = &types.DynamicFeeTx{ChainID: chainID, To: legacy.To, Nonce: legacy.Nonce, Gas: legacy.Gas,
					Value: legacy.Value, GasFeeCap: legacy.GasPrice, GasTipCap: big.NewInt(tt.tip)}
			}
			raw, signed := local20SignedBytes(t, tx, signer, key)
			projected, err := ProjectLocal20EVMTransfer(raw, 50120)
			if tt.wantFee == "" {
				if err == nil {
					t.Fatal("invalid fee accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			transfer := projected.GetTransaction()
			base := transfer.GetBase()
			if transfer.TokenAddress != assetid.FB || transfer.Amount != "1234000" || transfer.To != strings.ToLower(legacy.To.Hex()) || !bytes.Equal(transfer.EvmRawTx, raw) {
				t.Fatalf("incorrect transfer projection: %v", transfer)
			}
			if base.Fee != tt.wantFee || base.FromAddress != strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex()) || base.Nonce != 42 || base.ChainId != 50120 {
				t.Fatalf("incorrect base projection: %v", base)
			}
			if base.TxId != signed.Hash().Hex() || projected.GenerateTxID() != base.TxId {
				t.Fatal("Ethereum hash and native TxID diverged")
			}
			if err := Verify(projected, 50120); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProjectLocal20EVMTransferRejectsUnsupportedTransactions(t *testing.T) {
	key := local20EVMSigningKey(t)
	signer := types.NewEIP155Signer(big.NewInt(50120))
	for _, tt := range []struct {
		name   string
		mutate func(*types.LegacyTx)
	}{
		{name: "contract creation", mutate: func(tx *types.LegacyTx) { tx.To = nil }},
		{name: "calldata", mutate: func(tx *types.LegacyTx) { tx.Data = []byte{1} }},
		{name: "gas too low", mutate: func(tx *types.LegacyTx) { tx.Gas = 24_999 }},
		{name: "gas too high", mutate: func(tx *types.LegacyTx) { tx.Gas = 30_000_001 }},
		{name: "nonce cannot advance", mutate: func(tx *types.LegacyTx) { tx.Nonce = ^uint64(0) }},
		{name: "zero value", mutate: func(tx *types.LegacyTx) { tx.Value = new(big.Int) }},
		{name: "sub-unit value", mutate: func(tx *types.LegacyTx) { tx.Value = big.NewInt(9_999_999_999) }},
		{name: "value outside uint256", mutate: func(tx *types.LegacyTx) { tx.Value = new(big.Int).Lsh(big.NewInt(1), 256) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tx := local20EVMLegacyTx()
			tt.mutate(tx)
			raw, _ := local20SignedBytes(t, tx, signer, key)
			if _, err := ProjectLocal20EVMTransfer(raw, 50120); err == nil {
				t.Fatal("unsupported transaction accepted")
			}
		})
	}
	tx := local20EVMLegacyTx()
	raw, signed := local20SignedBytes(t, tx, signer, key)
	if _, err := ProjectLocal20EVMTransfer(raw, 1); err == nil {
		t.Fatal("EVM transaction accepted by a non-Local20 node")
	}
	if _, err := ProjectLocal20EVMTransfer(append(raw, 0), 50120); err == nil {
		t.Fatal("noncanonical RLP accepted")
	}
	tx.V, tx.R, tx.S = signed.RawSignatureValues()
	tx.S = new(big.Int).Sub(crypto.S256().Params().N, tx.S)
	highS, err := types.NewTx(tx).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name   string
		signer types.Signer
	}{
		{name: "legacy without replay protection", signer: types.HomesteadSigner{}},
		{name: "wrong signed chain", signer: types.NewEIP155Signer(big.NewInt(1))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw, _ := local20SignedBytes(t, local20EVMLegacyTx(), tt.signer, key)
			if _, err := ProjectLocal20EVMTransfer(raw, 50120); err == nil {
				t.Fatal("wrong-chain signature accepted")
			}
		})
	}
	if _, err := ProjectLocal20EVMTransfer(highS, 50120); err == nil {
		t.Fatal("high-S signature accepted")
	}
	oversized := make([]byte, pb.MaxLocal20EVMRawTxSize+1)
	if _, err := ProjectLocal20EVMTransfer(oversized, 50120); err == nil {
		t.Fatal("oversized raw transaction accepted")
	}
	if err := pb.Sanitize(&pb.Transaction{EvmRawTx: oversized}); !errors.Is(err, pb.ErrDataBloat) {
		t.Fatalf("raw transaction protobuf size guard: %v", err)
	}
}

func TestVerifyLocal20EVMTransferHistoricalFees(t *testing.T) {
	key := local20EVMSigningKey(t)
	signer := types.NewLondonSigner(big.NewInt(50120))
	for _, tt := range []struct {
		name string
		gas  uint64
		cap  int64
		tip  int64
		kind uint8
		fee  string
	}{
		{name: "legacy original", gas: 21_000, cap: 480_000_000, fee: "1008"},
		{name: "legacy large gas", gas: 25_000, cap: 499_999_999, fee: "1029"},
		{name: "type 2 original", gas: 21_000, cap: 960_000_000, kind: 2, fee: "1008"},
		{name: "type 2 large gas", gas: 30_000_000, cap: 499_999_999, tip: 200_000_000, kind: 2, fee: "1029"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			legacy := local20EVMLegacyTx()
			legacy.Gas, legacy.GasPrice = tt.gas, big.NewInt(tt.cap)
			var data types.TxData = legacy
			if tt.kind == 2 {
				data = &types.DynamicFeeTx{ChainID: big.NewInt(50120), Nonce: legacy.Nonce, To: legacy.To,
					Value: legacy.Value, Gas: tt.gas, GasFeeCap: big.NewInt(tt.cap), GasTipCap: big.NewInt(tt.tip)}
			}
			raw, signed := local20SignedBytes(t, data, signer, key)
			                                                                      
			tx := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
				Base: &pb.BaseMessage{TxId: signed.Hash().Hex(), FromAddress: strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex()),
					ChainId: 50120, Nonce: 42, Fee: tt.fee},
				To: strings.ToLower(legacy.To.Hex()), TokenAddress: assetid.FB, Amount: "1234000", EvmRawTx: raw,
			}}}
			for _, metadataHeight := range []uint64{0, protocol.Local20EVMFeeActivationHeight - 1, protocol.Local20EVMFeeActivationHeight + 1} {
				tx.GetBase().ExecutedHeight = metadataHeight
				if err := VerifyAtHeight(tx, 50120, protocol.Local20EVMFeeActivationHeight-1); err != nil {
					t.Fatalf("historical fee rejected with execution metadata %d: %v", metadataHeight, err)
				}
				if err := VerifyAtHeight(tx, 50120, protocol.Local20EVMFeeActivationHeight); err == nil {
					t.Fatal("old fee envelope accepted at activation")
				}
				if err := Verify(tx, 50120); err == nil {
					t.Fatal("old fee envelope accepted by current admission")
				}
			}
		})
	}
}

func TestVerifyLocal20EVMTransferActivationBoundary(t *testing.T) {
	key := local20EVMSigningKey(t)
	input := local20EVMLegacyTx()
	                                                                        
	                                                                           
	input.GasPrice = big.NewInt(480_000_000)
	raw, _ := local20SignedBytes(t, input, types.NewEIP155Signer(big.NewInt(50120)), key)
	tx, err := ProjectLocal20EVMTransfer(raw, 50120)
	if err != nil {
		t.Fatal(err)
	}
	if tx.GetBase().Fee != "1200" {
		t.Fatalf("new fee is %s, want 1200", tx.GetBase().Fee)
	}
	tx.GetBase().ExecutedHeight = protocol.Local20EVMFeeActivationHeight - 1
	if err := VerifyAtHeight(tx, 50120, protocol.Local20EVMFeeActivationHeight); err != nil {
		t.Fatalf("current fee rejected: %v", err)
	}
	if err := VerifyAtHeight(tx, 50120, protocol.Local20EVMFeeActivationHeight-1); err == nil {
		t.Fatal("current fee accepted in historical block")
	}
	tx.GetBase().Fee = "1008"
	if err := VerifyAtHeight(tx, 50120, protocol.Local20EVMFeeActivationHeight-1); err != nil {
		t.Fatalf("historical fee rejected: %v", err)
	}
	if err := VerifyAtHeight(tx, 50120, protocol.Local20EVMFeeActivationHeight); err == nil {
		t.Fatal("historical fee accepted in current block")
	}
}

func TestProduction51025EVMTransferAndDomainIsolation(t *testing.T) {
	key := local20EVMSigningKey(t)
	prodID := big.NewInt(int64(protocol.ProductionChainID))
	signer := types.NewLondonSigner(prodID)
	legacy := local20EVMLegacyTx()
	legacy.GasPrice = big.NewInt(480_000_000)
	for _, type2 := range []bool{false, true} {
		var txData types.TxData = legacy
		if type2 {
			txData = &types.DynamicFeeTx{ChainID: prodID, To: legacy.To, Nonce: legacy.Nonce, Gas: legacy.Gas, Value: legacy.Value, GasFeeCap: big.NewInt(800_000_000), GasTipCap: big.NewInt(0)}
		}
		raw, _ := local20SignedBytes(t, txData, signer, key)
		tx, err := ProjectLocal20EVMTransfer(raw, protocol.ProductionChainID)
		if err != nil {
			t.Fatalf("type2=%v project 51025: %v", type2, err)
		}
		if err := VerifyAtHeight(tx, protocol.ProductionChainID, 1); err != nil {
			t.Fatalf("type2=%v verify 51025 H1: %v", type2, err)
		}
		if err := VerifyAtHeight(tx, protocol.ProductionChainID, 0); err != nil {
			t.Fatalf("type2=%v verify 51025 H0 must use current fee rule: %v", type2, err)
		}
		if err := VerifyAtHeight(tx, protocol.Local20ChainID, 1); err == nil {
			t.Fatalf("type2=%v 51025 tx accepted on 50120", type2)
		}
		if err := VerifyAtHeight(tx, 99999, 1); err == nil {
			t.Fatalf("type2=%v 51025 tx accepted on inactive chain", type2)
		}
		                                                                           
		if !type2 {
			tx.GetBase().Fee = "1008"
			if err := VerifyAtHeight(tx, protocol.ProductionChainID, 0); err == nil {
				t.Fatal("historical Local20 fee accepted on 51025 at height 0")
			}
		}
	}
}

func BenchmarkVerifyLocal20EVMTransfer(b *testing.B) {
	key := local20EVMSigningKey(b)
	raw, _ := local20SignedBytes(b, local20EVMLegacyTx(), types.NewEIP155Signer(big.NewInt(50120)), key)
	tx, err := ProjectLocal20EVMTransfer(raw, 50120)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := Verify(tx, 50120); err != nil {
			b.Fatal(err)
		}
	}
}
