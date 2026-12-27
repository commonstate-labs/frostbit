package vm

import (
	"dex/assetid"
	"dex/db"
	"dex/formal/itftrace"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/rent"
	"fmt"
	"math"
	"math/big"
	"math/bits"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"google.golang.org/protobuf/proto"
)

const formalMainnet51025SupplyITFEnv = "DEX_FORMAL_ITF_MAINNET51025_SUPPLY"

type formalSupplyModelState struct {
	ChainID              int64
	Phase                int64
	Height               int64
	SourceBal            int64
	OtherOrdinary        int64
	ValAvail             int64
	ValLocked            int64
	FundedValidators     int64
	BridgedTotalSupply   int64
	RuntimeFeePool       int64
	MinerPoolBal         int64
	TotalSupply          int64
	CumulativeMined      int64
	CumulativeBurned     int64
	LastOp               int64
	LastAccepted         bool
	LastBlockReward      int64
	LastDistFees         int64
	LastProposerReward   int64
	LastOtherMinersTotal int64
	LastPerMiner         int64
	Edge                 int64
}

func mustITFInt(t *testing.T, st itftrace.State, field string) int64 {
	t.Helper()
	v, err := st.Int(field)
	if err != nil {
		t.Fatalf("ITF int %s: %v", field, err)
	}
	return v
}

func mustITFBool(t *testing.T, st itftrace.State, field string) bool {
	t.Helper()
	v, err := st.Bool(field)
	if err != nil {
		t.Fatalf("ITF bool %s: %v", field, err)
	}
	return v
}

func decodeFormalSupplyState(t *testing.T, st itftrace.State) formalSupplyModelState {
	t.Helper()
	return formalSupplyModelState{
		ChainID:              mustITFInt(t, st, "chainID"),
		Phase:                mustITFInt(t, st, "phase"),
		Height:               mustITFInt(t, st, "height"),
		SourceBal:            mustITFInt(t, st, "sourceBal"),
		OtherOrdinary:        mustITFInt(t, st, "otherOrdinary"),
		ValAvail:             mustITFInt(t, st, "valAvail"),
		ValLocked:            mustITFInt(t, st, "valLocked"),
		FundedValidators:     mustITFInt(t, st, "fundedValidators"),
		BridgedTotalSupply:   mustITFInt(t, st, "bridgedTotalSupply"),
		RuntimeFeePool:       mustITFInt(t, st, "runtimeFeePool"),
		MinerPoolBal:         mustITFInt(t, st, "minerPoolBal"),
		TotalSupply:          mustITFInt(t, st, "totalSupply"),
		CumulativeMined:      mustITFInt(t, st, "cumulativeMined"),
		CumulativeBurned:     mustITFInt(t, st, "cumulativeBurned"),
		LastOp:               mustITFInt(t, st, "lastOp"),
		LastAccepted:         mustITFBool(t, st, "lastAccepted"),
		LastBlockReward:      mustITFInt(t, st, "lastBlockReward"),
		LastDistFees:         mustITFInt(t, st, "lastDistFees"),
		LastProposerReward:   mustITFInt(t, st, "lastProposerReward"),
		LastOtherMinersTotal: mustITFInt(t, st, "lastOtherMinersTotal"),
		LastPerMiner:         mustITFInt(t, st, "lastPerMiner"),
		Edge:                 mustITFInt(t, st, "edge"),
	}
}

                                                                                                          
func independentProdRewardRaw(h uint64) uint64 {
	const (
		r0   uint64 = 100_000_000
		step uint64 = 25_000_000
	)
	if h == 0 {
		return 0
	}
	epoch := (h - 1) / step
	if epoch >= 64 {
		return 0
	}
	                                                                                   
	div := new(big.Int).Lsh(big.NewInt(1), uint(epoch))
	return new(big.Int).Quo(new(big.Int).SetUint64(r0), div).Uint64()
}

func independentSplitHalf(total *big.Int, otherMiners int) (proposer, otherTotal, perMiner *big.Int) {
	if total == nil || total.Sign() <= 0 {
		return new(big.Int), new(big.Int), new(big.Int)
	}
	otherTarget := new(big.Int).Quo(total, big.NewInt(2))
	baseProposer := new(big.Int).Sub(total, otherTarget)
	if otherMiners <= 0 || otherTarget.Sign() == 0 {
		return new(big.Int).Add(baseProposer, otherTarget), new(big.Int), new(big.Int)
	}
	pm := new(big.Int).Quo(otherTarget, big.NewInt(int64(otherMiners)))
	if pm.Sign() == 0 {
		return new(big.Int).Add(baseProposer, otherTarget), new(big.Int), new(big.Int)
	}
	ot := new(big.Int).Mul(pm, big.NewInt(int64(otherMiners)))
	rem := new(big.Int).Sub(otherTarget, ot)
	return new(big.Int).Add(baseProposer, rem), ot, pm
}

func independentOtherShareAt(chainID, height uint64) (num, den int64) {
	if (chainID == 51025 && height >= 245000) || (chainID == 50120 && height >= 1) {
		return 9, 10
	}
	return 1, 2
}

func independentSplitAt(total *big.Int, otherMiners int, chainID, height uint64) (proposer, otherTotal, perMiner *big.Int) {
	if total == nil || total.Sign() <= 0 {
		return new(big.Int), new(big.Int), new(big.Int)
	}
	num, den := independentOtherShareAt(chainID, height)
	otherTarget := new(big.Int).Quo(new(big.Int).Mul(total, big.NewInt(num)), big.NewInt(den))
	baseProposer := new(big.Int).Sub(total, otherTarget)
	if otherMiners <= 0 || otherTarget.Sign() == 0 {
		return new(big.Int).Add(baseProposer, otherTarget), new(big.Int), new(big.Int)
	}
	pm := new(big.Int).Quo(otherTarget, big.NewInt(int64(otherMiners)))
	if pm.Sign() == 0 {
		return new(big.Int).Add(baseProposer, otherTarget), new(big.Int), new(big.Int)
	}
	ot := new(big.Int).Mul(pm, big.NewInt(int64(otherMiners)))
	rem := new(big.Int).Sub(otherTarget, ot)
	return new(big.Int).Add(baseProposer, rem), ot, pm
}

type formalSupplyChainEnv struct {
	manager  *db.Manager
	exec     *Executor
	tracker  *liveness.Tracker
	proposer string
	peers    []string
	sender   string
	receiver string
	nonce    uint64
}

func newFormalSupplyChainEnv(t *testing.T, chainID uint64, otherMiners int) *formalSupplyChainEnv {
	t.Helper()
	manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("formal-supply-diff", 0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	manager.InitWriteQueue(256, time.Hour)

	proposer := "0x1111111111111111111111111111111111111111"
	sender := "0x4444444444444444444444444444444444444444"
	receiver := "0x5555555555555555555555555555555555555555"
	peers := make([]string, 0, otherMiners)
	for i := 0; i < otherMiners; i++ {
		peers = append(peers, fmt.Sprintf("0x222222222222222222222222222222222222%04x", i+1))
	}

	tr := liveness.NewTracker(liveness.DefaultConfig())
	for _, m := range append([]string{proposer}, peers...) {
		if _, err := tr.RegisterMiner(nil, m, protocol.MinMinerStakeRaw); err != nil {
			t.Fatalf("register miner %s: %v", m, err)
		}
	}

	                                                                                                     
	const (
		minerInitBal    uint64 = 10_000_000_000          
		receiverInitBal uint64 = 10_000_000_000          
	)
	totalMiners := uint64(1 + len(peers))
	senderBal := protocol.ProductionGenesisFBSupplyRaw - totalMiners*minerInitBal - receiverInitBal

	seed := NewStateView(nil, nil)
	seed.Set(keys.KeyToken(assetid.FB), mustMarshalProto(t, &pb.Token{
		Address:     assetid.FB,
		TotalSupply: strconv.FormatUint(protocol.ProductionGenesisFBSupplyRaw, 10),
		Owner:       "0x0",
		Type:        pb.TokenType_TOKEN_SYSTEM,
	}))
	if receipt := protocol.TokenMetadataReceiptValue(chainID); receipt != "" {
		seed.Set(keys.KeyTokenMetadataUpgradeReceipt(), []byte(receipt))
	}
	seedAccount := func(addr string, bal uint64) {
		seed.Set(keys.KeyAccount(addr), mustMarshalProto(t, &pb.Account{Address: addr}))
		rent.MarkOwnerInitialized(seed, addr)
		SetBalance(seed, addr, assetid.FB, &pb.TokenBalance{Balance: strconv.FormatUint(bal, 10)})
	}
	seedAccount(proposer, minerInitBal)
	for _, p := range peers {
		seedAccount(p, minerInitBal)
	}
	seedAccount(sender, senderBal)
	seedAccount(receiver, receiverInitBal)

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
	exec.SetNetworkChainID(chainID)
	return &formalSupplyChainEnv{
		manager:  manager,
		exec:     exec,
		tracker:  tr,
		proposer: proposer,
		peers:    peers,
		sender:   sender,
		receiver: receiver,
	}
}

func (e *formalSupplyChainEnv) readFBTotalSupply(t *testing.T) *big.Int {
	t.Helper()
	raw, err := e.manager.Get(keys.KeyToken(assetid.FB))
	if err != nil {
		t.Fatalf("read FB token: %v", err)
	}
	var tok pb.Token
	if err := proto.Unmarshal(raw, &tok); err != nil {
		t.Fatalf("unmarshal FB token: %v", err)
	}
	v, ok := new(big.Int).SetString(tok.TotalSupply, 10)
	if !ok {
		t.Fatalf("invalid FB total_supply %q", tok.TotalSupply)
	}
	return v
}

func (e *formalSupplyChainEnv) readFBBalance(t *testing.T, addr string) *big.Int {
	t.Helper()
	raw, err := e.manager.Get(keys.KeyBalance(addr, assetid.FB))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			return new(big.Int)
		}
		t.Fatalf("read balance %s: %v", addr, err)
	}
	if len(raw) == 0 {
		return new(big.Int)
	}
	var rec pb.TokenBalanceRecord
	if err := proto.Unmarshal(raw, &rec); err != nil {
		t.Fatalf("unmarshal balance %s: %v", addr, err)
	}
	if rec.Balance == nil || rec.Balance.Balance == "" {
		return new(big.Int)
	}
	v, ok := new(big.Int).SetString(rec.Balance.Balance, 10)
	if !ok {
		t.Fatalf("invalid balance %s=%q", addr, rec.Balance.Balance)
	}
	return v
}

func (e *formalSupplyChainEnv) sumAllBuckets(t *testing.T) *big.Int {
	t.Helper()
	sum := new(big.Int)
	addrs := append([]string{e.proposer, e.sender, e.receiver, RuntimeFeePoolAccount, rent.RecycleFundAccount}, e.peers...)
	for _, a := range addrs {
		sum.Add(sum, e.readFBBalance(t, a))
	}
	return sum
}

func (e *formalSupplyChainEnv) commitBlock(t *testing.T, height uint64, hasMiner bool, feeRaw uint64) *SpecResult {
	t.Helper()
	miner := ""
	if hasMiner {
		miner = e.proposer
	}
	var txs []*pb.AnyTx
	if feeRaw > 0 {
		txs = append(txs, &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
			Base: &pb.BaseMessage{
				TxId:           fmt.Sprintf("formal-tx-h%d-n%d", height, e.nonce),
				FromAddress:    e.sender,
				Nonce:          e.nonce,
				Fee:            strconv.FormatUint(feeRaw, 10),
				ExecutedHeight: height,
				ChainId:        e.exec.networkChainID,
			},
			To:           e.receiver,
			TokenAddress: assetid.FB,
			Amount:       "1000",
		}}})
		e.nonce++
	}
	blk := &pb.Block{
		BlockHash: fmt.Sprintf("formal-blk-h%d-c%d", height, e.exec.networkChainID),
		Header:    &pb.BlockHeader{Height: height, Miner: miner, Timestamp: 1700000000 + int64(height%1_000_000)*5},
		Body:      txs,
	}
	res, err := e.exec.buildSpecResultWithView(blk, false, false)
	if err != nil {
		t.Fatalf("buildSpecResultWithView h=%d: %v", height, err)
	}
	if !res.Valid {
		t.Fatalf("invalid block h=%d reason=%s", height, res.Reason)
	}
	AuditGlobalConservationDiff(res.Diff, height, e.manager.Get)
	if _, err := e.manager.SyncStateUpdates(height, writeOpsAsInterfaces(res.Diff)); err != nil {
		t.Fatalf("SyncStateUpdates h=%d: %v", height, err)
	}
	if err := e.manager.ForceFlush(); err != nil {
		t.Fatalf("ForceFlush h=%d: %v", height, err)
	}
	                                                                                                   
	if gotBuckets, gotSupply := e.sumAllBuckets(t), e.readFBTotalSupply(t); gotBuckets.Cmp(gotSupply) != 0 {
		t.Fatalf("h=%d conservation mismatch: sumBuckets=%s != totalSupply=%s", height, gotBuckets, gotSupply)
	}
	return res
}

func (e *formalSupplyChainEnv) burnFromSender(t *testing.T, height uint64, amount uint64) {
	t.Helper()
	sv := NewStateView(e.manager.Get, nil)
	cur := e.readFBBalance(t, e.sender)
	burn := new(big.Int).SetUint64(amount)
	if cur.Cmp(burn) < 0 {
		t.Fatalf("sender balance %s < burn %s", cur, burn)
	}
	SetBalance(sv, e.sender, assetid.FB, &pb.TokenBalance{Balance: new(big.Int).Sub(cur, burn).String()})
	if _, err := adjustTokenTotalSupplyForAudit(sv, assetid.FB, new(big.Int).Neg(burn)); err != nil {
		t.Fatalf("burn total supply: %v", err)
	}
	diff := sv.Diff()
	AuditGlobalConservationDiff(diff, height, e.manager.Get)
	if _, err := e.manager.SyncStateUpdates(height, writeOpsAsInterfaces(diff)); err != nil {
		t.Fatalf("commit burn: %v", err)
	}
	if err := e.manager.ForceFlush(); err != nil {
		t.Fatalf("flush burn: %v", err)
	}
}

                                                                                                            
func TestFormalMainnet51025SupplyProtocolCurveAndCaps(t *testing.T) {
	if protocol.ProductionGenesisFBSupplyRaw != 15_000_000_000_000_000 {
		t.Fatalf("ProductionGenesisFBSupplyRaw=%d", protocol.ProductionGenesisFBSupplyRaw)
	}
	if protocol.ProductionBlockRewardInitialRaw != 100_000_000 {
		t.Fatalf("ProductionBlockRewardInitialRaw=%d", protocol.ProductionBlockRewardInitialRaw)
	}
	if protocol.ProductionBlockRewardHalvingStep != 25_000_000 {
		t.Fatalf("ProductionBlockRewardHalvingStep=%d", protocol.ProductionBlockRewardHalvingStep)
	}
	if protocol.ProductionMiningSupplyCapRaw != 5_000_000_000_000_000 {
		t.Fatalf("ProductionMiningSupplyCapRaw=%d", protocol.ProductionMiningSupplyCapRaw)
	}
	if protocol.ProductionTotalSupplyCapRaw != 20_000_000_000_000_000 {
		t.Fatalf("ProductionTotalSupplyCapRaw=%d", protocol.ProductionTotalSupplyCapRaw)
	}

	                                                                                             
	pop := uint64(bits.OnesCount64(protocol.ProductionBlockRewardInitialRaw))
	if pop != 12 {
		t.Fatalf("popcount(10^8)=%d want 12", pop)
	}
	wantLifetime := protocol.ProductionBlockRewardHalvingStep * (2*protocol.ProductionBlockRewardInitialRaw - pop)
	if wantLifetime != 4_999_999_700_000_000 {
		t.Fatalf("wantLifetime=%d want 4999999700000000", wantLifetime)
	}
	if protocol.ProductionLifetimeMiningSupplyRaw != wantLifetime {
		t.Fatalf("ProductionLifetimeMiningSupplyRaw=%d want=%d", protocol.ProductionLifetimeMiningSupplyRaw, wantLifetime)
	}
	if wantLifetime >= protocol.ProductionMiningSupplyCapRaw {
		t.Fatalf("lifetime %d must stay strictly below cap %d", wantLifetime, protocol.ProductionMiningSupplyCapRaw)
	}
	if protocol.ProductionGenesisFBSupplyRaw+wantLifetime >= protocol.ProductionTotalSupplyCapRaw {
		t.Fatalf("genesis+lifetime exceeds total cap")
	}

	                                                                                                   
	if got := protocol.ProductionBlockRewardRaw(0); got != 0 {
		t.Fatalf("I2 violation: h=0 reward=%d want 0", got)
	}
	if got := protocol.ProductionCumulativeBlockRewardRaw(0); got != 0 {
		t.Fatalf("h=0 cumulative=%d want 0", got)
	}

	const step = protocol.ProductionBlockRewardHalvingStep
	var prevReward uint64 = math.MaxUint64
	var runningCum uint64
	for k := uint64(0); k < 68; k++ {
		hStart := step*k + 1
		hEnd := step * (k + 1)
		want := independentProdRewardRaw(hStart)
		if k == 26 && want != 1 {
			t.Fatalf("epoch 26 want 1 raw, got %d", want)
		}
		if k >= 27 && want != 0 {
			t.Fatalf("epoch %d want 0 raw, got %d", k, want)
		}
		for _, h := range []uint64{hStart, hStart + 1, hEnd - 1, hEnd} {
			got := protocol.ProductionBlockRewardRaw(h)
			if got != want {
				t.Fatalf("I2 boundary mismatch epoch=%d h=%d got=%d want=%d", k, h, got, want)
			}
			gotBig := protocol.ProductionBlockReward(h)
			if gotBig.Cmp(new(big.Int).SetUint64(want)) != 0 {
				t.Fatalf("ProductionBlockReward(%d)=%s want=%d", h, gotBig, want)
			}
			gotChain := CalculateBlockRewardForChain(protocol.ProductionChainID, h)
			if gotChain.Cmp(new(big.Int).SetUint64(want)) != 0 {
				t.Fatalf("CalculateBlockRewardForChain(51025,%d)=%s want=%d", h, gotChain, want)
			}
		}
		                                             
		if k > 0 && want > prevReward {
			t.Fatalf("I4 monotonicity violation at epoch %d: %d > %d", k, want, prevReward)
		}
		prevReward = want

		                                              
		cumStart := protocol.ProductionCumulativeBlockRewardRaw(hStart)
		if cumStart != runningCum+want {
			t.Fatalf("cumulative start epoch=%d h=%d got=%d want=%d", k, hStart, cumStart, runningCum+want)
		}
		runningCum += step * want
		cumEnd := protocol.ProductionCumulativeBlockRewardRaw(hEnd)
		if cumEnd != runningCum {
			t.Fatalf("cumulative end epoch=%d h=%d got=%d want=%d", k, hEnd, cumEnd, runningCum)
		}
		if cumEnd > protocol.ProductionMiningSupplyCapRaw {
			t.Fatalf("I3 cumulative %d > mining cap %d", cumEnd, protocol.ProductionMiningSupplyCapRaw)
		}
	}
	if runningCum != wantLifetime {
		t.Fatalf("final runningCum=%d want=%d", runningCum, wantLifetime)
	}

	                                                                                                           
	for _, h := range []uint64{
		step*64 + 1,                                                        
		step*65 + 1,
		(1 << 63) - 1,
		1 << 63,
		math.MaxUint64 - 1,
		math.MaxUint64,
	} {
		if got := protocol.ProductionBlockRewardRaw(h); got != 0 {
			t.Fatalf("I4 extreme height h=%d reward=%d want 0", h, got)
		}
		if got := CalculateBlockRewardForChain(protocol.ProductionChainID, h); got.Sign() != 0 {
			t.Fatalf("I4 extreme height h=%d chain51025=%s want 0", h, got)
		}
		if cum := protocol.ProductionCumulativeBlockRewardRaw(h); cum != wantLifetime {
			t.Fatalf("I3 extreme height h=%d cumulative=%d want=%d", h, cum, wantLifetime)
		}
	}
}

                                                                                                          
func TestFormalMainnet51025SupplyChainIDIsolation(t *testing.T) {
	chains := []uint64{0, 1, protocol.Local20ChainID, protocol.ProductionChainID, 51520, 99999}
	heights := []uint64{0, 1, 25_000_000, 25_000_001, 31_536_000, 675_000_000, 675_000_001, 1_600_000_001}
	for _, cid := range chains {
		for _, h := range heights {
			got := CalculateBlockRewardForChain(cid, h)
			if cid == protocol.ProductionChainID {
				want := new(big.Int).SetUint64(independentProdRewardRaw(h))
				if got.Cmp(want) != 0 {
					t.Fatalf("I6 chain 51025 h=%d got=%s want=%s", h, got, want)
				}
			} else {
				want := CalculateBlockReward(h, DefaultBlockRewardParams)
				if got.Cmp(want) != 0 {
					t.Fatalf("I6 non-51025 chain=%d h=%d got=%s want=%s", cid, h, got, want)
				}
				if got.Cmp(DefaultBlockRewardParams.MinReward) < 0 {
					t.Fatalf("I6 non-51025 chain=%d h=%d fell below MinReward: %s", cid, h, got)
				}
			}
		}
	}

	                                                                              
	prodEnv := newFormalSupplyChainEnv(t, protocol.ProductionChainID, 2)
	localEnv := newFormalSupplyChainEnv(t, protocol.Local20ChainID, 2)

	prodBefore1 := prodEnv.readFBTotalSupply(t)
	localBefore1 := localEnv.readFBTotalSupply(t)
	prodEnv.commitBlock(t, 1, true, 0)
	localEnv.commitBlock(t, 1, true, 0)

	prodDelta1 := new(big.Int).Sub(prodEnv.readFBTotalSupply(t), prodBefore1)
	localDelta1 := new(big.Int).Sub(localEnv.readFBTotalSupply(t), localBefore1)
	if prodDelta1.Cmp(big.NewInt(100_000_000)) != 0 {
		t.Fatalf("I6 real executor 51025 h=1 supplyDelta=%s want 100000000", prodDelta1)
	}
	if localDelta1.Cmp(DefaultBlockRewardParams.InitialReward) != 0 {
		t.Fatalf("I6 real executor 50120 h=1 supplyDelta=%s want %s", localDelta1, DefaultBlockRewardParams.InitialReward)
	}

	                                                                                              
	prodBeforeZero := prodEnv.readFBTotalSupply(t)
	localBeforeZero := localEnv.readFBTotalSupply(t)
	prodEnv.commitBlock(t, 675_000_001, true, 0)
	localEnv.commitBlock(t, 675_000_001, true, 0)

	prodDeltaZero := new(big.Int).Sub(prodEnv.readFBTotalSupply(t), prodBeforeZero)
	localDeltaZero := new(big.Int).Sub(localEnv.readFBTotalSupply(t), localBeforeZero)
	if prodDeltaZero.Sign() != 0 {
		t.Fatalf("I6 real executor 51025 h=675000001 supplyDelta=%s want 0", prodDeltaZero)
	}
	if localDeltaZero.Cmp(DefaultBlockRewardParams.MinReward) != 0 {
		t.Fatalf("I6 real executor 50120 h=675000001 supplyDelta=%s want %s", localDeltaZero, DefaultBlockRewardParams.MinReward)
	}
}

                                                                                                                      
func TestFormalMainnet51025SupplySplitBlockRewardMatrix(t *testing.T) {
	ratio := decimal.NewFromFloat(0.5)
	fees := []uint64{0, 1, 2, 3, 999, 1000, 1001, 10_000, 100_000_007}
	miners := []int{0, 1, 2, 3, 4, 5, 19, 100}
	for k := uint64(0); k <= 27; k++ {
		r := protocol.ProductionBlockRewardRaw(protocol.ProductionBlockRewardHalvingStep*k + 1)
		for _, f := range fees {
			tot := new(big.Int).SetUint64(r + f)
			for _, m := range miners {
				p, o, per := SplitBlockReward(tot, m, ratio)
				wantP, wantO, wantPer := independentSplitHalf(tot, m)
				if p.Cmp(wantP) != 0 || o.Cmp(wantO) != 0 {
					t.Fatalf("I5 split mismatch r=%d f=%d m=%d got=(%s,%s) want=(%s,%s)", r, f, m, p, o, wantP, wantO)
				}
				gotPer := new(big.Int)
				if per != nil {
					gotPer = per
				}
				if gotPer.Cmp(wantPer) != 0 {
					t.Fatalf("I5 perMiner mismatch r=%d f=%d m=%d got=%s want=%s", r, f, m, gotPer, wantPer)
				}
				if new(big.Int).Add(p, o).Cmp(tot) != 0 {
					t.Fatalf("I5 sum != total for r=%d f=%d m=%d", r, f, m)
				}
				if new(big.Int).Mul(gotPer, big.NewInt(int64(m))).Cmp(o) != 0 {
					t.Fatalf("I5 otherMinersTotal != perMiner*m for r=%d f=%d m=%d", r, f, m)
				}
			}
		}
	}
}

                                                                                             
                                                                                           
func TestFormalMainnet51025SupplySplitBlockRewardAtMatrix(t *testing.T) {
	cases := []struct {
		chainID uint64
		heights []uint64
		wantAct uint64
	}{
		{protocol.ProductionChainID, []uint64{0, 1, 244_999, 245_000, 245_001, math.MaxUint64}, 245_000},
		{protocol.Local20ChainID, []uint64{0, 1, 244_999, 245_000}, 1},
		{51520, []uint64{0, 1, 244_999, 245_000, math.MaxUint64}, 0},
		{0, []uint64{0, 1, 245_000, math.MaxUint64}, 0},
		{99999, []uint64{0, 1, 245_000, math.MaxUint64}, 0},
	}
	u64Plus := func(add int64) *big.Int {
		v := new(big.Int).SetUint64(math.MaxUint64)
		return v.Add(v, big.NewInt(add))
	}
	u128Plus17 := new(big.Int).Add(new(big.Int).Lsh(big.NewInt(1), 128), big.NewInt(17))
	ten30Plus7 := new(big.Int).Add(new(big.Int).Exp(big.NewInt(10), big.NewInt(30), nil), big.NewInt(7))
	totals := []*big.Int{
		nil, big.NewInt(-1), big.NewInt(0),
		big.NewInt(1), big.NewInt(2), big.NewInt(9), big.NewInt(10), big.NewInt(11),
		big.NewInt(19), big.NewInt(99), big.NewInt(100), big.NewInt(101),
		big.NewInt(1000), big.NewInt(1001), big.NewInt(1003),
		big.NewInt(100_000_000), big.NewInt(100_001_001),
		u64Plus(1), u64Plus(2), u64Plus(10), u128Plus17, ten30Plus7,
	}
	miners := []int{0, 1, 2, 3, 4, 5, 19, 100}

	for _, tc := range cases {
		if got := protocol.BlockRewardSplitActivationHeight(tc.chainID); got != tc.wantAct {
			t.Fatalf("INV-SPLIT-5 chain=%d activation=%d want=%d", tc.chainID, got, tc.wantAct)
		}
		for _, h := range tc.heights {
			wantNum, wantDen := independentOtherShareAt(tc.chainID, h)
			wantActive := wantNum == 9
			if got := protocol.BlockRewardSplit1090Active(tc.chainID, h); got != wantActive {
				t.Fatalf("INV-SPLIT-1/5 chain=%d h=%d active=%v want=%v", tc.chainID, h, got, wantActive)
			}
			gotNum, gotDen := protocol.OtherMinersRewardShareAt(tc.chainID, h)
			if int64(gotNum) != wantNum || int64(gotDen) != wantDen {
				t.Fatalf("INV-SPLIT-1/5 chain=%d h=%d share=%d/%d want=%d/%d", tc.chainID, h, gotNum, gotDen, wantNum, wantDen)
			}
			for _, tot := range totals {
				for _, m := range miners {
					p, o, per := SplitBlockRewardAt(tot, m, tc.chainID, h)
					if tot == nil || tot.Sign() <= 0 {
						if p.Sign() != 0 || o.Sign() != 0 || per != nil {
							t.Fatalf("INV-SPLIT-2 non-positive total chain=%d h=%d tot=%v m=%d got=(%s,%s,%v)", tc.chainID, h, tot, m, p, o, per)
						}
						continue
					}
					wantP, wantO, wantPer := independentSplitAt(tot, m, tc.chainID, h)
					gotPer := new(big.Int)
					if per != nil {
						gotPer = per
					}
					if p.Cmp(wantP) != 0 || o.Cmp(wantO) != 0 || gotPer.Cmp(wantPer) != 0 {
						t.Fatalf("INV-SPLIT-2 mismatch chain=%d h=%d tot=%s m=%d got=(%s,%s,%s) want=(%s,%s,%s)",
							tc.chainID, h, tot, m, p, o, gotPer, wantP, wantO, wantPer)
					}
					if new(big.Int).Add(p, o).Cmp(tot) != 0 {
						t.Fatalf("INV-SPLIT-2 sum != total chain=%d h=%d tot=%s m=%d", tc.chainID, h, tot, m)
					}
					if new(big.Int).Mul(gotPer, big.NewInt(int64(m))).Cmp(o) != 0 {
						t.Fatalf("INV-SPLIT-2 otherTotal != perMiner*m chain=%d h=%d tot=%s m=%d", tc.chainID, h, tot, m)
					}
				}
			}
		}
	}
}

                                                                                         
                                                                                                           
func TestFormalMainnet51025SupplySplit1090RealExecutor(t *testing.T) {
	cases := []struct {
		name         string
		chainID      uint64
		height       uint64
		wantBlockP   int64
		wantBlockO   int64
		wantSlashP   int64
		wantSlashO   int64
	}{
		{"prod-51025-h244999-50-50", protocol.ProductionChainID, 244_999, 50_000_501, 25_000_250, 503, 250},
		{"prod-51025-h245000-10-90", protocol.ProductionChainID, 245_000, 10_000_101, 45_000_450, 101, 451},
		{"local20-50120-h1-10-90", protocol.Local20ChainID, 1, 100_000_101, 450_000_450, 101, 451},
		{"dev-51520-h245000-50-50", 51520, 245_000, 500_000_501, 250_000_250, 503, 250},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newFormalSupplyChainEnv(t, tc.chainID, 2)
			propBefore := env.readFBBalance(t, env.proposer)
			p0Before := env.readFBBalance(t, env.peers[0])
			p1Before := env.readFBBalance(t, env.peers[1])

			env.commitBlock(t, tc.height, true, 1001)
			propDelta := new(big.Int).Sub(env.readFBBalance(t, env.proposer), propBefore)
			p0Delta := new(big.Int).Sub(env.readFBBalance(t, env.peers[0]), p0Before)
			p1Delta := new(big.Int).Sub(env.readFBBalance(t, env.peers[1]), p1Before)
			if propDelta.Cmp(big.NewInt(tc.wantBlockP)) != 0 ||
				p0Delta.Cmp(big.NewInt(tc.wantBlockO)) != 0 ||
				p1Delta.Cmp(big.NewInt(tc.wantBlockO)) != 0 {
				t.Fatalf("INV-SPLIT-1/5 executor payout mismatch chain=%d h=%d got=(%s,%s,%s) want=(%d,%d,%d)",
					tc.chainID, tc.height, propDelta, p0Delta, p1Delta, tc.wantBlockP, tc.wantBlockO, tc.wantBlockO)
			}

			                                                                                      
			sv := NewStateView(env.manager.Get, nil)
			readBal := func(addr string) *big.Int {
				b, err := getBalanceStrict(sv, addr, assetid.FB)
				if err != nil {
					t.Fatalf("getBalanceStrict %s: %v", addr, err)
				}
				v, err := ParseBalance(b.Balance)
				if err != nil {
					t.Fatalf("ParseBalance %s: %v", addr, err)
				}
				return v
			}
			spBefore, s0Before, s1Before := readBal(env.proposer), readBal(env.peers[0]), readBal(env.peers[1])
			env.exec.distributeSlashedFB(&pb.Block{Header: &pb.BlockHeader{Height: tc.height, Miner: env.proposer}}, big.NewInt(1003), nil, sv)
			spDelta := new(big.Int).Sub(readBal(env.proposer), spBefore)
			s0Delta := new(big.Int).Sub(readBal(env.peers[0]), s0Before)
			s1Delta := new(big.Int).Sub(readBal(env.peers[1]), s1Before)
			if spDelta.Cmp(big.NewInt(tc.wantSlashP)) != 0 ||
				s0Delta.Cmp(big.NewInt(tc.wantSlashO)) != 0 ||
				s1Delta.Cmp(big.NewInt(tc.wantSlashO)) != 0 {
				t.Fatalf("INV-SPLIT-4 slash payout mismatch chain=%d h=%d got=(%s,%s,%s) want=(%d,%d,%d)",
					tc.chainID, tc.height, spDelta, s0Delta, s1Delta, tc.wantSlashP, tc.wantSlashO, tc.wantSlashO)
			}
		})
	}
}

                                                                                                     
                                                                           
func TestFormalMainnet51025SupplyRealExecutorConservationAndBurnImmunity(t *testing.T) {
	env := newFormalSupplyChainEnv(t, protocol.ProductionChainID, 2)
	var cumulativeMined uint64

	                                                                                            
	{
		supplyBefore := env.readFBTotalSupply(t)
		propBefore := env.readFBBalance(t, env.proposer)
		p0Before := env.readFBBalance(t, env.peers[0])
		p1Before := env.readFBBalance(t, env.peers[1])

		env.commitBlock(t, 25_000_000, true, 1001)
		cumulativeMined += 100_000_000

		supplyDelta := new(big.Int).Sub(env.readFBTotalSupply(t), supplyBefore)
		if supplyDelta.Cmp(big.NewInt(100_000_000)) != 0 {
			t.Fatalf("h=25M supplyDelta=%s want 100000000", supplyDelta)
		}
		                                                                                                                                       
		propDelta := new(big.Int).Sub(env.readFBBalance(t, env.proposer), propBefore)
		p0Delta := new(big.Int).Sub(env.readFBBalance(t, env.peers[0]), p0Before)
		p1Delta := new(big.Int).Sub(env.readFBBalance(t, env.peers[1]), p1Before)
		if propDelta.Cmp(big.NewInt(10_000_101)) != 0 || p0Delta.Cmp(big.NewInt(45_000_450)) != 0 || p1Delta.Cmp(big.NewInt(45_000_450)) != 0 {
			t.Fatalf("h=25M payout mismatch prop=%s p0=%s p1=%s (want 10000101/45000450/45000450)", propDelta, p0Delta, p1Delta)
		}
		if env.readFBBalance(t, RuntimeFeePoolAccount).Sign() != 0 {
			t.Fatalf("h=25M fee pool not drained: %s", env.readFBBalance(t, RuntimeFeePoolAccount))
		}
	}

	                                                                                                                            
	{
		supplyBefore := env.readFBTotalSupply(t)
		propBefore := env.readFBBalance(t, env.proposer)
		env.commitBlock(t, 25_000_001, false, 1000)
		if env.readFBTotalSupply(t).Cmp(supplyBefore) != 0 {
			t.Fatalf("I3 empty-miner block changed totalSupply")
		}
		if env.readFBBalance(t, env.proposer).Cmp(propBefore) != 0 {
			t.Fatalf("I5 empty-miner block paid proposer")
		}
		if gotPool := env.readFBBalance(t, RuntimeFeePoolAccount); gotPool.Cmp(big.NewInt(1000)) != 0 {
			t.Fatalf("I5 empty-miner block feePool=%s want 1000", gotPool)
		}
	}

	                                                                                                               
	env.burnFromSender(t, 25_000_002, 500_000_000)

	                                                                                                            
	                                                                                                            
	{
		supplyBefore := env.readFBTotalSupply(t)
		poolBefore := env.readFBBalance(t, RuntimeFeePoolAccount)
		propBefore := env.readFBBalance(t, env.proposer)
		p0Before := env.readFBBalance(t, env.peers[0])
		p1Before := env.readFBBalance(t, env.peers[1])

		res := env.commitBlock(t, 675_000_001, true, 1003)
		for _, op := range res.Diff {
			if op.Key == keys.KeyToken(assetid.FB) {
				t.Fatalf("I5 zero-reward block with fees must not mutate KeyToken(FB)")
			}
		}
		if env.readFBTotalSupply(t).Cmp(supplyBefore) != 0 {
			t.Fatalf("I3/I5 zero-reward block after burn changed totalSupply")
		}
		if env.readFBBalance(t, RuntimeFeePoolAccount).Cmp(poolBefore) != 0 {
			t.Fatalf("I5 zero-reward block feePool=%s want=%s (must spend current block fees)", env.readFBBalance(t, RuntimeFeePoolAccount), poolBefore)
		}
		propDelta := new(big.Int).Sub(env.readFBBalance(t, env.proposer), propBefore)
		p0Delta := new(big.Int).Sub(env.readFBBalance(t, env.peers[0]), p0Before)
		p1Delta := new(big.Int).Sub(env.readFBBalance(t, env.peers[1]), p1Before)
		if propDelta.Cmp(big.NewInt(101)) != 0 || p0Delta.Cmp(big.NewInt(451)) != 0 || p1Delta.Cmp(big.NewInt(451)) != 0 {
			t.Fatalf("I5 zero-reward fee payout mismatch prop=%s p0=%s p1=%s (want 101/451/451)", propDelta, p0Delta, p1Delta)
		}
		if cumulativeMined > protocol.ProductionMiningSupplyCapRaw {
			t.Fatalf("I3 cumulativeMined=%d exceeded cap", cumulativeMined)
		}
	}

	                                                                                                                                     
	{
		supplyBefore := env.readFBTotalSupply(t)
		poolBefore := env.readFBBalance(t, RuntimeFeePoolAccount)
		propBefore := env.readFBBalance(t, env.proposer)
		res := env.commitBlock(t, 675_000_002, true, 0)
		for _, op := range res.Diff {
			if op.Key == keys.KeyToken(assetid.FB) || op.Key == keys.KeyBlockReward(675_000_002) {
				t.Fatalf("I5 zero-reward empty block wrote unexpected key %s", op.Key)
			}
		}
		if env.readFBTotalSupply(t).Cmp(supplyBefore) != 0 ||
			env.readFBBalance(t, RuntimeFeePoolAccount).Cmp(poolBefore) != 0 ||
			env.readFBBalance(t, env.proposer).Cmp(propBefore) != 0 {
			t.Fatalf("I5 zero-reward empty block mutated balances or supply")
		}
	}
}

                                                                                             
                                                                                          
func TestFormalMainnet51025SupplyITFDifferential(t *testing.T) {
	pattern := strings.TrimSpace(os.Getenv(formalMainnet51025SupplyITFEnv))
	if pattern == "" {
		t.Skipf("%s is not set; run via formal/formal_mainnet51025_supply.ps1", formalMainnet51025SupplyITFEnv)
	}
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) == 0 {
		t.Fatalf("no ITF files matched %q (err=%v)", pattern, err)
	}
	trace, err := itftrace.Load(matches[0])
	if err != nil {
		t.Fatalf("load ITF %s: %v", matches[0], err)
	}
	if len(trace.States) != 18 {
		t.Fatalf("expected 18 ITF states (init + 17 edges), got %d", len(trace.States))
	}

	                                                                                              
	                                                                           
	                                                                  
	prodHeightForModel := map[int64]uint64{
		1:  1,
		2:  244_999,
		3:  25_000_001,
		4:  50_000_000,
		5:  50_000_001,
		6:  75_000_000,
		7:  650_000_001,
		8:  675_000_000,
		9:  675_000_001,
		10: 675_000_002,
		11: 675_000_003,
	}
	                                                                                                      
	                                                                                                        
	otherMinersByEdge := map[int64]int{
		5: 2, 6: 3, 7: 2, 8: 0, 10: 0, 11: 2, 12: 2, 13: 1, 15: 2, 16: 2, 17: 0,
	}

	env := newFormalSupplyChainEnv(t, protocol.ProductionChainID, 3)
	prev := decodeFormalSupplyState(t, trace.States[0])
	blockEdgesChecked := 0

	for i := 1; i < len(trace.States); i++ {
		cur := decodeFormalSupplyState(t, trace.States[i])
		op := cur.LastOp
		edge := cur.Edge
		if edge != int64(i) {
			t.Fatalf("state %d edge=%d want %d", i, edge, i)
		}
		if cur.BridgedTotalSupply != 0 {
			t.Fatalf("edge %d bridgedTotalSupply != 0", edge)
		}

		switch op {
		case 1:                                                                                                    
			if cur.LastAccepted {
				if cur.SourceBal <= 0 || cur.ValAvail != cur.ValLocked {
					t.Fatalf("edge %d invalid accepted funding state", edge)
				}
			} else if cur.SourceBal != prev.SourceBal || cur.Phase != prev.Phase {
				t.Fatalf("edge %d rejected funding mutated state", edge)
			}
		case 4:                                                                                          
			burnAmt := cur.CumulativeBurned - prev.CumulativeBurned
			if burnAmt <= 0 || cur.CumulativeMined != prev.CumulativeMined {
				t.Fatalf("edge %d invalid burn transition", edge)
			}
			prodH := prodHeightForModel[cur.Height] + 100                                        
			env.burnFromSender(t, prodH, uint64(burnAmt)*100_000_000)
		case 3:            
			modelH := cur.Height
			prodH, ok := prodHeightForModel[modelH]
			if !ok {
				t.Fatalf("edge %d unmapped model height %d", edge, modelH)
			}
			otherCount, ok := otherMinersByEdge[edge]
			if !ok {
				t.Fatalf("edge %d missing otherMinersCount mapping", edge)
			}

			                                                                                     
			if (modelH >= 3) != (prodH >= protocol.ProductionBlockRewardSplit1090ActivationHeight) {
				t.Fatalf("edge %d split polarity mismatch: modelH=%d prodH=%d", edge, modelH, prodH)
			}
			modelReward := cur.LastBlockReward
			modelFees := cur.LastDistFees
			modelTot := big.NewInt(modelReward + modelFees)
			hasMiner := cur.CumulativeMined > prev.CumulativeMined ||
				modelReward > 0 || modelFees > 0 || (modelH >= 9 && edge != 17)
			if hasMiner && modelTot.Sign() > 0 {
				gotP, gotO, gotPer := SplitBlockRewardAt(modelTot, otherCount, protocol.ProductionChainID, prodH)
				if gotP.Int64() != cur.LastProposerReward || gotO.Int64() != cur.LastOtherMinersTotal {
					t.Fatalf("edge %d SplitBlockRewardAt(%s,%d,51025,%d)=(%s,%s) != model(%d,%d)",
						edge, modelTot, otherCount, prodH, gotP, gotO, cur.LastProposerReward, cur.LastOtherMinersTotal)
				}
				gotPerVal := int64(0)
				if gotPer != nil {
					gotPerVal = gotPer.Int64()
				}
				if gotPerVal != cur.LastPerMiner {
					t.Fatalf("edge %d perMiner=%d != model %d", edge, gotPerVal, cur.LastPerMiner)
				}
			}

			                                                                                                           
			wantProdReward := independentProdRewardRaw(prodH)
			gotProdReward := protocol.ProductionBlockRewardRaw(prodH)
			if gotProdReward != wantProdReward {
				t.Fatalf("edge %d prodH=%d reward=%d want=%d", edge, prodH, gotProdReward, wantProdReward)
			}
			                                                                                                 
			if hasMiner && (modelReward == 0) != (gotProdReward == 0) {
				t.Fatalf("edge %d polarity mismatch: modelReward=%d prodReward=%d at prodH=%d", edge, modelReward, gotProdReward, prodH)
			}
			prodFee := uint64(0)
			if modelFees > 0 {
				prodFee = uint64(protocol.MinRuntimeFeeRaw) + uint64(modelFees)                                                   
			} else if !hasMiner && cur.RuntimeFeePool > prev.RuntimeFeePool {
				prodFee = uint64(protocol.MinRuntimeFeeRaw)
			}

			supplyBefore := env.readFBTotalSupply(t)
			poolBefore := env.readFBBalance(t, RuntimeFeePoolAccount)
			propBefore := env.readFBBalance(t, env.proposer)
			peerBefore := make([]*big.Int, len(env.peers))
			for j, peer := range env.peers {
				peerBefore[j] = env.readFBBalance(t, peer)
			}
			res := env.commitBlock(t, prodH, hasMiner, prodFee)

			expectedSupplyDelta := uint64(0)
			if hasMiner {
				expectedSupplyDelta = wantProdReward
			}
			gotSupplyDelta := new(big.Int).Sub(env.readFBTotalSupply(t), supplyBefore)
			if gotSupplyDelta.Cmp(new(big.Int).SetUint64(expectedSupplyDelta)) != 0 {
				t.Fatalf("edge %d prodH=%d supplyDelta=%s want=%d", edge, prodH, gotSupplyDelta, expectedSupplyDelta)
			}
			if hasMiner {
				wantP, _, wantPer := independentSplitAt(new(big.Int).SetUint64(wantProdReward+prodFee), len(env.peers), protocol.ProductionChainID, prodH)
				if gotP := new(big.Int).Sub(env.readFBBalance(t, env.proposer), propBefore); gotP.Cmp(wantP) != 0 {
					t.Fatalf("edge %d prodH=%d proposerDelta=%s want=%s", edge, prodH, gotP, wantP)
				}
				for j, peer := range env.peers {
					if gotPeer := new(big.Int).Sub(env.readFBBalance(t, peer), peerBefore[j]); gotPeer.Cmp(wantPer) != 0 {
						t.Fatalf("edge %d prodH=%d peer[%d]Delta=%s want=%s", edge, prodH, j, gotPeer, wantPer)
					}
				}
			}
			if expectedSupplyDelta == 0 {
				for _, wop := range res.Diff {
					if wop.Key == keys.KeyToken(assetid.FB) {
						t.Fatalf("edge %d prodH=%d zero-mint block unexpectedly wrote KeyToken(FB)", edge, prodH)
					}
				}
			}
			                                                                                         
			expectedPool := new(big.Int).Set(poolBefore)
			if !hasMiner {
				expectedPool.Add(expectedPool, new(big.Int).SetUint64(prodFee))
			}
			if gotPool := env.readFBBalance(t, RuntimeFeePoolAccount); gotPool.Cmp(expectedPool) != 0 {
				t.Fatalf("edge %d prodH=%d feePool=%s want=%s", edge, prodH, gotPool, expectedPool)
			}
			blockEdgesChecked++
		default:
			t.Fatalf("edge %d unexpected op %d", edge, op)
		}
		prev = cur
	}
	if blockEdgesChecked != 11 {
		t.Fatalf("expected 11 block edges replayed, got %d", blockEdgesChecked)
	}
}
