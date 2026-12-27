package vm

import (
	"dex/assetid"
	"dex/db"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
	"math"
	"math/big"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"google.golang.org/protobuf/proto"
)

func TestCalculateBlockReward_FirstYear(t *testing.T) {
	params := DefaultBlockRewardParams

	                                                  
	reward := CalculateBlockReward(0, params)
	if reward.Cmp(params.InitialReward) != 0 {
		t.Errorf("height 0: expected %s, got %s", params.InitialReward, reward)
	}

	                                
	reward = CalculateBlockReward(1000, params)
	if reward.Cmp(params.InitialReward) != 0 {
		t.Errorf("height 1000: expected %s, got %s", params.InitialReward, reward)
	}

	                                      
	reward = CalculateBlockReward(31535999, params)
	if reward.Cmp(params.InitialReward) != 0 {
		t.Errorf("height 31535999: expected %s, got %s", params.InitialReward, reward)
	}
}

func TestCalculateBlockReward_SecondYear(t *testing.T) {
	params := DefaultBlockRewardParams

	                                                                     
	reward := CalculateBlockReward(31536000, params)
	expected := new(big.Int).Div(params.InitialReward, big.NewInt(2))       

	if reward.Cmp(expected) != 0 {
		t.Errorf("height 31536000: expected %s, got %s", expected, reward)
	}
}

func TestCalculateBlockReward_ThirdYear(t *testing.T) {
	params := DefaultBlockRewardParams

	                                             
	reward := CalculateBlockReward(63072000, params)
	                 
	expected := big.NewInt(250000000)                     

	if reward.Cmp(expected) != 0 {
		t.Errorf("height 63072000: expected %s, got %s", expected, reward)
	}
}

func TestCalculateBlockReward_MinReward(t *testing.T) {
	                                                         
	params := BlockRewardParams{
		InitialReward:   big.NewInt(1000),
		HalvingInterval: 100,
		DecayRate:       decimal.NewFromFloat(0.1),                          
		MinReward:       big.NewInt(50),
		BlocksPerYear:   100,
	}

	                                          
	reward := CalculateBlockReward(500, params)                                      
	if reward.Cmp(params.MinReward) != 0 {
		t.Errorf("expected min reward %s, got %s", params.MinReward, reward)
	}
}

func TestCalculateBlockReward_ZeroBlocksPerYear(t *testing.T) {
	params := BlockRewardParams{
		InitialReward:   big.NewInt(1000000000),
		DecayRate:       decimal.NewFromFloat(0.9),
		MinReward:       big.NewInt(100000),
		BlocksPerYear:   0,                         
		HalvingInterval: 31536000,
	}

	reward := CalculateBlockReward(0, params)
	if reward.Cmp(params.InitialReward) != 0 {
		t.Errorf("expected initial reward %s, got %s", params.InitialReward, reward)
	}
}

func TestSplitBlockReward_NoOtherMinersGetsAll(t *testing.T) {
	total := big.NewInt(1000113991)
	proposer, otherTotal, perMiner := SplitBlockReward(total, 0, decimal.NewFromFloat(0.5))
	if proposer.Cmp(total) != 0 {
		t.Fatalf("expected proposer to get all %s, got %s", total, proposer)
	}
	if otherTotal.Sign() != 0 {
		t.Fatalf("expected no other miner reward, got %s", otherTotal)
	}
	if perMiner != nil {
		t.Fatalf("expected nil perMiner, got %s", perMiner)
	}
}

func TestSplitBlockReward_RemainderGoesToProposer(t *testing.T) {
	total := big.NewInt(100)
	proposer, otherTotal, perMiner := SplitBlockReward(total, 3, decimal.NewFromFloat(0.5))
	if proposer.Cmp(big.NewInt(52)) != 0 {
		t.Fatalf("expected proposer=52, got %s", proposer)
	}
	if otherTotal.Cmp(big.NewInt(48)) != 0 {
		t.Fatalf("expected otherTotal=48, got %s", otherTotal)
	}
	if perMiner == nil || perMiner.Cmp(big.NewInt(16)) != 0 {
		t.Fatalf("expected perMiner=16, got %v", perMiner)
	}
	sum := new(big.Int).Add(proposer, otherTotal)
	if sum.Cmp(total) != 0 {
		t.Fatalf("split should conserve total reward: total=%s proposer=%s other=%s", total, proposer, otherTotal)
	}
}

func TestSafeAdd_Basic(t *testing.T) {
	a := big.NewInt(100)
	b := big.NewInt(200)

	result, err := SafeAdd(a, b)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Cmp(big.NewInt(300)) != 0 {
		t.Errorf("expected 300, got %s", result)
	}
}

func TestSafeAdd_Overflow(t *testing.T) {
	a := new(big.Int).Set(MaxUint256)
	b := big.NewInt(1)

	_, err := SafeAdd(a, b)
	if err != ErrOverflow {
		t.Errorf("expected ErrOverflow, got %v", err)
	}
}

func TestSafeAdd_NilValues(t *testing.T) {
	result, err := SafeAdd(nil, big.NewInt(100))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Cmp(big.NewInt(100)) != 0 {
		t.Errorf("expected 100, got %s", result)
	}
}

func TestSafeSub_Basic(t *testing.T) {
	a := big.NewInt(300)
	b := big.NewInt(100)

	result, err := SafeSub(a, b)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Cmp(big.NewInt(200)) != 0 {
		t.Errorf("expected 200, got %s", result)
	}
}

func TestSafeSub_Underflow(t *testing.T) {
	a := big.NewInt(100)
	b := big.NewInt(200)

	_, err := SafeSub(a, b)
	if err != ErrUnderflow {
		t.Errorf("expected ErrUnderflow, got %v", err)
	}
}

func TestParseBalance_Valid(t *testing.T) {
	balance, err := ParseBalance("12345678901234567890")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected, _ := new(big.Int).SetString("12345678901234567890", 10)
	if balance.Cmp(expected) != 0 {
		t.Errorf("expected %s, got %s", expected, balance)
	}
}

func TestEnsureAccountExistsReadFailureDoesNotWriteInit(t *testing.T) {
	owner := "0xf1b0000000000000000000000000000000000075"
	base := newMemStateView()
	sv := keyedReadErrorStateView{StateView: base, key: keys.KeyAccount(owner)}
	if err := ensureAccountExists(sv, owner); err == nil {
		t.Fatal("account read failure must fail closed")
	}
	if _, exists, err := base.Get(keys.KeyAccount(owner)); err != nil {
		t.Fatal(err)
	} else if exists {
		t.Fatal("account read failure created an account")
	}
	if _, exists, err := base.Get(keys.KeyRentOwnerMarker(owner, rent.OwnerMarkerInit)); err != nil {
		t.Fatal(err)
	} else if exists {
		t.Fatal("account read failure wrote a complete owner marker")
	}
}

func TestAddBalanceReadFailureDoesNotOverwrite(t *testing.T) {
	owner := "0xf1b0000000000000000000000000000000000074"
	base := newMemStateView()
	key := keys.KeyBalance(owner, assetid.FB)
	sv := keyedReadErrorStateView{StateView: base, key: key}
	if err := addBalance(sv, owner, assetid.FB, big.NewInt(1)); err == nil {
		t.Fatal("balance read failure must fail closed")
	}
	if _, exists, err := base.Get(key); err != nil {
		t.Fatal(err)
	} else if exists {
		t.Fatal("balance read failure wrote a replacement balance")
	}
}

func TestCalculateBlockRewardForChainIsolation(t *testing.T) {
	if got := CalculateBlockRewardForChain(protocol.ProductionChainID, 0); got.Sign() != 0 {
		t.Fatalf("51025 h=0 got=%s want=0", got)
	}
	if got := CalculateBlockRewardForChain(protocol.ProductionChainID, 1); got.Cmp(big.NewInt(100_000_000)) != 0 {
		t.Fatalf("51025 h=1 got=%s want=100000000", got)
	}
	if got := CalculateBlockRewardForChain(protocol.ProductionChainID, 25_000_000); got.Cmp(big.NewInt(100_000_000)) != 0 {
		t.Fatalf("51025 h=25M got=%s want=100000000", got)
	}
	if got := CalculateBlockRewardForChain(protocol.ProductionChainID, 25_000_001); got.Cmp(big.NewInt(50_000_000)) != 0 {
		t.Fatalf("51025 h=25M+1 got=%s want=50000000", got)
	}
	if got := CalculateBlockRewardForChain(protocol.ProductionChainID, 675_000_000); got.Cmp(big.NewInt(1)) != 0 {
		t.Fatalf("51025 h=675M got=%s want=1", got)
	}
	if got := CalculateBlockRewardForChain(protocol.ProductionChainID, 675_000_001); got.Sign() != 0 {
		t.Fatalf("51025 h=675M+1 got=%s want=0", got)
	}
	if got := CalculateBlockRewardForChain(protocol.ProductionChainID, math.MaxUint64); got.Sign() != 0 {
		t.Fatalf("51025 h=MaxUint64 got=%s want=0", got)
	}
	for _, chainID := range []uint64{0, 1, protocol.Local20ChainID, 51520, 99999} {
		if got := CalculateBlockRewardForChain(chainID, 1); got.Cmp(DefaultBlockRewardParams.InitialReward) != 0 {
			t.Fatalf("chain=%d h=1 got=%s want=%s", chainID, got, DefaultBlockRewardParams.InitialReward)
		}
		if got := CalculateBlockRewardForChain(chainID, 675_000_001); got.Cmp(DefaultBlockRewardParams.MinReward) != 0 {
			t.Fatalf("chain=%d h=675M+1 got=%s want=%s", chainID, got, DefaultBlockRewardParams.MinReward)
		}
	}
}

func TestSplitBlockRewardHalfFastPathMatchesDecimal(t *testing.T) {
	ratio := decimal.NewFromFloat(0.5)
	for _, total := range []*big.Int{
		big.NewInt(1), big.NewInt(2), big.NewInt(3), big.NewInt(99), big.NewInt(100),
		big.NewInt(100_000_001), new(big.Int).SetUint64(math.MaxUint64),
	} {
		for _, others := range []int{0, 1, 2, 3, 19} {
			p, o, per := SplitBlockReward(total, others, ratio)
			sum := new(big.Int).Add(p, o)
			if sum.Cmp(total) != 0 {
				t.Fatalf("total=%s others=%d sum=%s", total, others, sum)
			}
			expectedOtherTarget := decimal.NewFromBigInt(total, 0).Mul(ratio).BigInt()
			if others > 0 {
				expectedPer := new(big.Int).Div(expectedOtherTarget, big.NewInt(int64(others)))
				if expectedPer.Sign() > 0 && (per == nil || per.Cmp(expectedPer) != 0) {
					t.Fatalf("total=%s others=%d per=%v want=%s", total, others, per, expectedPer)
				}
			}
		}
	}
}

func TestMainnet51025ZeroBlockRewardConservationAndEmptyBlock(t *testing.T) {
	const (
		proposer = "0x1111111111111111111111111111111111111111"
		peer1    = "0x2222222222222222222222222222222222222222"
		peer2    = "0x3333333333333333333333333333333333333333"
		sender   = "0x4444444444444444444444444444444444444444"
		receiver = "0x5555555555555555555555555555555555555555"
	)
	const zeroRewardHeight uint64 = 675_000_001
	const initialSupply = "15000000000000000"

	setup := func(t *testing.T) *Executor {
		t.Helper()
		manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("zero-reward-test", 0))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { manager.Close() })
		manager.InitWriteQueue(256, time.Hour)

		tr := liveness.NewTracker(liveness.DefaultConfig())
		for _, m := range []string{proposer, peer1, peer2} {
			if _, err := tr.RegisterMiner(nil, m, protocol.MinMinerStakeRaw); err != nil {
				t.Fatalf("register miner %s: %v", m, err)
			}
		}
		seed := NewStateView(nil, nil)
		seed.Set(keys.KeyToken(assetid.FB), mustMarshalProto(t, &pb.Token{
			Address: assetid.FB, TotalSupply: initialSupply, Owner: "0x0", Type: pb.TokenType_TOKEN_SYSTEM,
		}))
		seed.Set(keys.KeyTokenMetadataUpgradeReceipt(), []byte(protocol.TokenMetadataReceiptValue(protocol.ProductionChainID)))
		for _, addr := range []string{proposer, peer1, peer2, sender, receiver} {
			seed.Set(keys.KeyAccount(addr), mustMarshalProto(t, &pb.Account{Address: addr}))
			rent.MarkOwnerInitialized(seed, addr)
			SetBalance(seed, addr, assetid.FB, &pb.TokenBalance{Balance: "10000000000"})
		}
		if _, err := manager.SyncStateUpdates(1, writeOpsAsInterfaces(seed.Diff())); err != nil {
			t.Fatal(err)
		}
		if err := manager.ForceFlush(); err != nil {
			t.Fatal(err)
		}
		reg := NewHandlerRegistry()
		reg.Register(&TransferTxHandler{})
		exec := NewExecutor(manager, reg, nil)
		exec.LivenessTracker = tr
		exec.SetNetworkChainID(protocol.ProductionChainID)
		return exec
	}

	diffValue := func(diff []WriteOp, key string) ([]byte, bool) {
		for _, op := range diff {
			if op.Key == key && !op.Del {
				return op.Value, true
			}
		}
		return nil, false
	}

	t.Run("zero block reward with tx fees preserves total supply and distributes fees", func(t *testing.T) {
		exec := setup(t)
		fee := "1001"
		tx := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{
				TxId: "tx-zero-reward-fee", FromAddress: sender, Nonce: 0, Fee: fee,
				ExecutedHeight: zeroRewardHeight, ChainId: protocol.ProductionChainID,
			},
			To: receiver, TokenAddress: assetid.FB, Amount: "5000",
		}}}
		blk := &pb.Block{
			BlockHash: "blk-zero-reward-fee",
			Header:    &pb.BlockHeader{Height: zeroRewardHeight, Miner: proposer, Timestamp: 1700000000},
			Body:      []*pb.AnyTx{tx},
		}
		res, err := exec.buildSpecResultWithView(blk, false, false)
		if err != nil {
			t.Fatalf("execute block: %v", err)
		}
		if !res.Valid {
			t.Fatalf("expected valid block, reason=%s", res.Reason)
		}
		for _, op := range res.Diff {
			if op.Key == keys.KeyToken(assetid.FB) {
				t.Fatalf("zero-reward block with fees must not write FB token key")
			}
		}
		rawRec, ok := diffValue(res.Diff, keys.KeyBlockReward(zeroRewardHeight))
		if !ok {
			t.Fatalf("missing block reward record in diff")
		}
		var rec pb.BlockReward
		if err := proto.Unmarshal(rawRec, &rec); err != nil {
			t.Fatal(err)
		}
		if rec.BlockReward != "0" || rec.TotalFees != fee || rec.MinerReward != "101" || rec.OtherMinersReward != "900" {
			t.Fatalf("unexpected block reward record: %+v", &rec)
		}
	})

	t.Run("zero block reward empty block writes nothing", func(t *testing.T) {
		exec := setup(t)
		blk := &pb.Block{
			BlockHash: "blk-zero-reward-empty",
			Header:    &pb.BlockHeader{Height: zeroRewardHeight, Miner: proposer, Timestamp: 1700000005},
		}
		res, err := exec.buildSpecResultWithView(blk, false, false)
		if err != nil {
			t.Fatalf("execute empty block: %v", err)
		}
		if !res.Valid {
			t.Fatalf("expected valid empty block, reason=%s", res.Reason)
		}
		if _, ok := diffValue(res.Diff, keys.KeyBlockReward(zeroRewardHeight)); ok {
			t.Fatalf("expected no KeyBlockReward write on zero-reward empty block")
		}
		for _, op := range res.Diff {
			if op.Key == keys.KeyToken(assetid.FB) {
				t.Fatalf("zero-reward empty block must not write FB token key")
			}
		}
	})
}

func TestSplitBlockRewardAtBoundaries(t *testing.T) {
	huge, _ := new(big.Int).SetString("11579208923731619542357098500868790785326998466564056403945758400791312963993", 10)
	cases := []struct {
		name               string
		chainID, height    uint64
		total              *big.Int
		others             int
		wantP, wantO, want *big.Int
	}{
		{"prod_pre_h", protocol.ProductionChainID, 244999, big.NewInt(100_000_000), 2, big.NewInt(50_000_000), big.NewInt(50_000_000), big.NewInt(25_000_000)},
		{"prod_at_h", protocol.ProductionChainID, 245000, big.NewInt(100_000_000), 2, big.NewInt(10_000_000), big.NewInt(90_000_000), big.NewInt(45_000_000)},
		{"prod_post_h_odd", protocol.ProductionChainID, 245001, big.NewInt(1001), 2, big.NewInt(101), big.NewInt(900), big.NewInt(450)},
		{"prod_h0_fallback", protocol.ProductionChainID, 0, big.NewInt(100), 2, big.NewInt(50), big.NewInt(50), big.NewInt(25)},
		{"prod_max_uint64", protocol.ProductionChainID, math.MaxUint64, big.NewInt(1003), 2, big.NewInt(101), big.NewInt(902), big.NewInt(451)},
		{"prod_no_others", protocol.ProductionChainID, 245000, big.NewInt(100_000_000), 0, big.NewInt(100_000_000), big.NewInt(0), nil},
		{"prod_per_miner_zero", protocol.ProductionChainID, 245000, big.NewInt(11), 10, big.NewInt(11), big.NewInt(0), nil},
		{"prod_zero_total", protocol.ProductionChainID, 245000, big.NewInt(0), 2, big.NewInt(0), big.NewInt(0), nil},
		{"prod_neg_total", protocol.ProductionChainID, 245000, big.NewInt(-10), 2, big.NewInt(0), big.NewInt(0), nil},
		{"local20_h0", protocol.Local20ChainID, 0, big.NewInt(100), 2, big.NewInt(50), big.NewInt(50), big.NewInt(25)},
		{"local20_h1", protocol.Local20ChainID, 1, big.NewInt(100), 2, big.NewInt(10), big.NewInt(90), big.NewInt(45)},
		{"dev_51520_iso", 51520, 245000, big.NewInt(100), 2, big.NewInt(50), big.NewInt(50), big.NewInt(25)},
		{"zero_chain_iso", 0, 245000, big.NewInt(100), 2, big.NewInt(50), big.NewInt(50), big.NewInt(25)},
		{"other_chain_iso", 99999, 245000, big.NewInt(100), 2, big.NewInt(50), big.NewInt(50), big.NewInt(25)},
	}
	for _, tc := range cases {
		p, o, per := SplitBlockRewardAt(tc.total, tc.others, tc.chainID, tc.height)
		if p.Cmp(tc.wantP) != 0 || o.Cmp(tc.wantO) != 0 {
			t.Fatalf("%s: got (%s,%s) want (%s,%s)", tc.name, p, o, tc.wantP, tc.wantO)
		}
		if (tc.want == nil) != (per == nil) || (per != nil && per.Cmp(tc.want) != 0) {
			t.Fatalf("%s: perMiner=%v want %v", tc.name, per, tc.want)
		}
	}
	                                    
	p, o, per := SplitBlockRewardAt(huge, 7, protocol.ProductionChainID, 245000)
	wantOTarget := new(big.Int).Quo(new(big.Int).Mul(huge, big.NewInt(9)), big.NewInt(10))
	wantPer := new(big.Int).Div(wantOTarget, big.NewInt(7))
	wantO := new(big.Int).Mul(wantPer, big.NewInt(7))
	wantP := new(big.Int).Sub(huge, wantO)
	if p.Cmp(wantP) != 0 || o.Cmp(wantO) != 0 || per.Cmp(wantPer) != 0 || new(big.Int).Add(p, o).Cmp(huge) != 0 {
		t.Fatalf("huge split mismatch: got=(%s,%s,%s) want=(%s,%s,%s)", p, o, per, wantP, wantO, wantPer)
	}
}
