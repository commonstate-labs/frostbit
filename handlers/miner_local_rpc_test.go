package handlers

import (
	"bytes"
	"dex/assetid"
	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/minerrpc"
	"dex/pb"
	"dex/txpool"
	"dex/txverify"
	"dex/utils"
	"google.golang.org/protobuf/proto"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLocalMinerRPCTransactionScopeAndBounds(t *testing.T) {
	address := "0x" + strings.Repeat("1", 40)
	hm := &HandlerManager{address: address}
	h := minerrpc.Guard("127.0.0.1:12345", "secret", hm.LocalMinerRPCHandler(1))
	base := func() *pb.BaseMessage { return &pb.BaseMessage{FromAddress: address, ChainId: 1} }
	txraw := func(tx *pb.AnyTx) []byte {
		raw, err := proto.Marshal(tx)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	valid := &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: &pb.MinerTx{Base: base(), Op: pb.OrderOp_REMOVE}}}
	wrongChain := proto.Clone(valid).(*pb.AnyTx)
	wrongChain.GetBase().ChainId = 2
	wrongOwner := proto.Clone(valid).(*pb.AnyTx)
	wrongOwner.GetBase().FromAddress = "0x" + strings.Repeat("2", 40)
	wrongOp := proto.Clone(valid).(*pb.AnyTx)
	wrongOp.GetMinerTx().Op = pb.OrderOp(99)
	for _, tc := range []struct {
		name, method, path, content string
		raw                         []byte
		code                        int
	}{
		{"valid reaches pool", "POST", "/miner/tx", "application/x-protobuf", txraw(valid), 503},
		{"chain", "POST", "/miner/tx", "application/x-protobuf", txraw(wrongChain), 403},
		{"owner", "POST", "/miner/tx", "application/x-protobuf", txraw(wrongOwner), 403},
		{"operation", "POST", "/miner/tx", "application/x-protobuf", txraw(wrongOp), 403},
		{"nonminer", "POST", "/miner/tx", "application/x-protobuf", txraw(&pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{Base: base()}}}), 403},
		{"oversize", "POST", "/miner/tx", "application/x-protobuf", bytes.Repeat([]byte{1}, 65537), 413},
		{"malformed", "POST", "/miner/tx", "application/x-protobuf", []byte{255}, 400},
		{"method", "GET", "/miner/tx", "application/x-protobuf", nil, 405},
		{"media", "POST", "/miner/tx", "application/json", txraw(valid), 415},
		{"query", "POST", "/miner/tx?force=true", "application/x-protobuf", txraw(valid), 400},
		{"status other", "GET", "/miner/status?address=0x" + strings.Repeat("2", 40), "", nil, 403},
		{"arbitrary route", "POST", "/tx", "application/x-protobuf", txraw(valid), 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "http://127.0.0.1:12345"+tc.path, bytes.NewReader(tc.raw))
			r.RemoteAddr = "127.0.0.1:1"
			r.Header.Set("Authorization", "Bearer secret")
			r.Header.Set("Content-Type", tc.content)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.code {
				t.Fatalf("code=%d want=%d body=%s", w.Code, tc.code, w.Body.String())
			}
		})
	}
}

type localMinerValidator struct{}

func (localMinerValidator) CheckAnyTx(tx *pb.AnyTx) error { return txverify.Verify(tx, 1) }

func TestLocalMinerRPCWaitsForRealSignatureNonceAndFeeAdmission(t *testing.T) {
	logger := logs.NewNodeLogger("local-miner-rpc", 0)
	manager, err := db.NewManager(t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	manager.InitWriteQueue(256, time.Millisecond)
	cfg := config.DefaultConfig()
	cfg.TxPool.AppliedBloomEstimatedItems = 1000
	pool, err := txpool.NewTxPoolWithConfig(manager, localMinerValidator{}, "", logger, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Stop()
	key := utils.NewKeyManager()
	if err := key.InitKeyRandom(); err != nil {
		t.Fatal(err)
	}
	address := key.GetAddress()
	for k, msg := range map[string]proto.Message{keys.KeyAccount(address): &pb.Account{Address: address}, keys.KeyBalance(address, assetid.FB): &pb.TokenBalanceRecord{Address: address, Token: assetid.FB, Balance: &pb.TokenBalance{Balance: "10000000000"}}} {
		raw, _ := proto.Marshal(msg)
		manager.EnqueueSet(k, string(raw))
	}
	if err := manager.ForceFlushHot(); err != nil {
		t.Fatal(err)
	}
	if err := pool.Start(); err != nil {
		t.Fatal(err)
	}
	hm := &HandlerManager{address: address, txPool: pool}
	h := hm.LocalMinerRPCHandler(1)
	makeTx := func(nonce uint64, fee string) *pb.AnyTx {
		tx := &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: &pb.MinerTx{Base: &pb.BaseMessage{FromAddress: address, ChainId: 1, Nonce: nonce, Fee: fee}, Op: pb.OrderOp_REMOVE}}}
		if _, err := txverify.SignWithKeyManager(tx, key); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	call := func(tx *pb.AnyTx) int {
		raw, _ := proto.Marshal(tx)
		r := httptest.NewRequest("POST", "/miner/tx", bytes.NewReader(raw))
		r.RemoteAddr = "127.0.0.1:1"
		r.Header.Set("Content-Type", "application/x-protobuf")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	badSignature := makeTx(0, "1000")
	badSignature.GetBase().Signature[0] ^= 1
	if code := call(badSignature); code == 200 || pool.PendingLen() != 0 {
		t.Fatalf("invalid signature admitted: code=%d pending=%d", code, pool.PendingLen())
	}
	if code := call(makeTx(0, "10000000001")); code == 200 || pool.PendingLen() != 0 {
		t.Fatalf("unaffordable fee admitted: code=%d pending=%d", code, pool.PendingLen())
	}
	if code := call(makeTx(0, "1000")); code != 200 || pool.PendingLen() != 1 {
		t.Fatalf("valid tx not synchronously admitted: code=%d pending=%d", code, pool.PendingLen())
	}
	if code := call(makeTx(0, "2000")); code == 200 || pool.PendingLen() != 1 {
		t.Fatalf("conflicting nonce admitted: code=%d pending=%d", code, pool.PendingLen())
	}
}
