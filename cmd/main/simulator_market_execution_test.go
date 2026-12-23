package main

import (
	"dex/assetid"
	"encoding/binary"
	"fmt"
	"math/big"
	"runtime"
	"strings"
	"testing"
	"time"

	"dex/config"
	"dex/consensus"
	"dex/db"
	bridgeasset "dex/frost/asset"
	"dex/future"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/txpool"
	"dex/utils"
	"dex/vm"

	"google.golang.org/protobuf/proto"
)

                                                                               
                                                                          
                                                                             
type simMarketExecution struct {
	db     *db.Manager
	exec   *vm.Executor
	sim    *TxSimulator
	nodes  []*NodeInstance
	pairs  []simTradingPair
	height uint64
	nonces []uint64
}

func newSimMarketExecution(t *testing.T, owners int, admission, configuredMarkets bool) *simMarketExecution {
	t.Helper()
	previousChainID := pb.GetDefaultChainID()
	pb.SetDefaultChainID(protocol.Local20ChainID)
	t.Cleanup(func() { pb.SetDefaultChainID(previousChainID) })
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	cfg.Database.StateDB.CheckpointEvery = 1_000_000
	cfg.TxPool.AppliedBloomEstimatedItems = 1000
	logger := logs.NewNodeLogger("sim-market-execution", 0)
	manager, err := db.NewManagerWithConfig(t.TempDir(), logger, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	manager.InitWriteQueue(4096, time.Hour)
	f := &simMarketExecution{db: manager, nonces: make([]uint64, owners)}
	seed := vm.NewStateView(nil, nil)
	marshal := func(message proto.Message) []byte {
		data, err := proto.Marshal(message)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	const available = int64(1_000_000_000_000_000)
	tokens := make(map[string]*pb.Token)
	for _, asset := range defaultSimExternalAssets {
		identity, err := bridgeasset.Resolve(asset.Chain, asset.Contract)
		if err != nil {
			t.Fatal(err)
		}
		                                                                       
		                                                                  
		tokens[identity.ID] = &pb.Token{Address: identity.ID, Type: pb.TokenType_TOKEN_BRIDGED, NativeChain: identity.Chain, NativeContract: identity.Contract, TotalSupply: fmt.Sprint(available * int64(owners))}
	}
	for _, asset := range protocol.Local20TokenMetadataSeeds() {
		tokens[asset.Address] = &pb.Token{Address: asset.Address, Type: pb.TokenType(asset.Type), NativeChain: asset.NativeChain, NativeContract: asset.NativeContract, TotalSupply: fmt.Sprint(available * int64(owners))}
	}
	for token, data := range tokens {
		seed.Set(keys.KeyToken(token), marshal(data))
	}
	for i, identity := range utils.GenerateTestIdentities(owners) {
		km := utils.NewKeyManager()
		if err := km.InitKey(identity.PrivateKeyHex); err != nil {
			t.Fatal(err)
		}
		seed.Set(keys.KeyAccount(identity.Address), marshal(&pb.Account{Address: identity.Address}))
		for token := range tokens {
			vm.SetBalance(seed, identity.Address, token, &pb.TokenBalance{Balance: fmt.Sprint(available)})
		}
		f.nodes = append(f.nodes, &NodeInstance{ID: i, Address: identity.Address, KeyManager: km, DBManager: manager, ConsensusManager: &consensus.ConsensusNodeManager{}})
	}
	for _, base := range []string{assetid.BTC, assetid.TRX, assetid.FB} {
		pair := simTradingPair{BaseToken: base, QuoteToken: assetid.ETHUSDT, BaseDecimals: 8, QuoteDecimals: 8, MinPrice: simUnit, MaxPrice: simUnit}
		f.pairs = append(f.pairs, pair)
	}
	if configuredMarkets {
		f.pairs = buildSimTradingPairs(config.DefaultGenesisConfig())
	}
	for _, pair := range f.pairs {
		if tokens[pair.BaseToken] == nil || tokens[pair.QuoteToken] == nil {
			t.Fatalf("missing configured token %s/%s", pair.BaseToken, pair.QuoteToken)
		}
		identity, err := protocol.EncodeMarketIdentity(pair.BaseToken, pair.QuoteToken)
		if err != nil {
			t.Fatal(err)
		}
		seed.Set(keys.KeySpotMarketConfig(pair.pairKey()), identity)
		seed.Set(keys.KeySpotLastPrice(pair.pairKey()), big.NewInt(simUnit).Bytes())
	}
	diff := seed.Diff()
	ops := make([]interface{}, len(diff))
	for i := range diff {
		ops[i] = &diff[i]
	}
	if _, err := manager.SyncFinalizedStateUpdates(0, ops, false); err != nil {
		t.Fatal(err)
	}
	if err := manager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	registry := vm.NewHandlerRegistry()
	if err := vm.RegisterDefaultHandlers(registry, cfg); err != nil {
		t.Fatal(err)
	}
	f.exec = vm.NewExecutorWithWitnessService(manager, registry, nil, nil)
	f.exec.SetNetworkChainID(protocol.Local20ChainID)
	vm.SetStrictAudit(true)
	                                                                                            
	                                                                                                               
	f.commit(t)
	f.commit(t)
	mktOps := make([]interface{}, 0, len(f.pairs)*4)
	heightBytes := binary.BigEndian.AppendUint64(nil, f.height)
	for _, pair := range f.pairs {
		pairKey := pair.pairKey()
		identity, err := protocol.EncodeMarketIdentity(pair.BaseToken, pair.QuoteToken)
		if err != nil {
			t.Fatal(err)
		}
		mktRaw := marshal(&pb.OracleMarket{
			Pair: pairKey, Version: 1, BaseCode: pair.BaseToken, QuoteToken: pair.QuoteToken,
			Status: pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE, MaxLeverage: 20, MmRateBps: 250,
			OiCap: "100000000000000000000000000000", InsuranceFloor: "0", InsuranceOiBps: 500, UpdatedHeight: f.height,
		})
		rtRaw := marshal(&pb.OracleMarketRuntimeState{
			Pair: pairKey, SessionMode: pb.OracleSessionMode_ORACLE_SESSION_NORMAL,
			Protection: pb.OracleProtectionReason_ORACLE_PROTECT_NONE, AnchorIndexWad: fmt.Sprint(simUnit), InternalRefWad: fmt.Sprint(simUnit), LastPriceHeight: f.height,
		})
		mktOps = append(mktOps,
			&vm.WriteOp{Key: keys.KeyFutureMarketConfig(pairKey), Value: identity},
			&vm.WriteOp{Key: keys.KeyFutureFundingHeight(pairKey), Value: heightBytes},
			&vm.WriteOp{Key: keys.KeyOracleMarket(pairKey), Value: mktRaw},
			&vm.WriteOp{Key: keys.KeyOracleMarketRuntime(pairKey), Value: rtRaw},
		)
	}
	if _, err := manager.SyncFinalizedStateUpdates(f.height, mktOps, false); err != nil {
		t.Fatal(err)
	}
	if err := manager.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	f.sim = &TxSimulator{nodes: f.nodes, submitLimiter: newSimTxLimiter(5000)}
	f.sim.submitThrottle.Store(simThrottleFullPermille)
	if admission {
		for _, node := range f.nodes {
			pool, err := txpool.NewTxPoolWithConfig(manager, simulatorSignedValidator{}, node.Address, logger, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if err := pool.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = pool.Stop() })
			node.TxPool = pool
		}
	}
	return f
}

func (f *simMarketExecution) commit(t *testing.T, txs ...*pb.AnyTx) map[string]*vm.Receipt {
	t.Helper()
	f.height++
	                                                                          
	                                                                              
	body := make([]*pb.AnyTx, len(txs))
	for i, tx := range txs {
		body[i] = proto.Clone(tx).(*pb.AnyTx)
	}
	block := &pb.Block{BlockHash: fmt.Sprintf("sim-market-%d", f.height), Header: &pb.BlockHeader{Height: f.height, Miner: f.nodes[0].Address, StateRoot: f.db.GetStateFingerprint()}, Body: body}
	if err := f.exec.CommitFinalizedBlock(block); err != nil {
		t.Fatalf("commit height %d: %v", f.height, err)
	}
	receipts := f.exec.TakeCommittedReceipts(block.BlockHash)
	for _, tx := range txs {
		rc := receipts[tx.GetTxId()]
		if rc == nil || rc.Status != "SUCCEED" {
			t.Fatalf("height=%d tx=%s receipt=%+v", f.height, tx.GetTxId(), rc)
		}
	}
	return receipts
}

func (f *simMarketExecution) price(t *testing.T, key string) *big.Int {
	t.Helper()
	raw, exists, err := f.db.GetState(key)
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		return new(big.Int)
	}
	return new(big.Int).SetBytes(raw)
}

func (f *simMarketExecution) fundingHeight(t *testing.T, pair string) uint64 {
	t.Helper()
	raw, exists, err := f.db.GetState(keys.KeyFutureFundingHeight(pair))
	if err != nil || !exists || len(raw) != 8 {
		t.Fatalf("funding height: exists=%v data=%x err=%v", exists, raw, err)
	}
	return binary.BigEndian.Uint64(raw)
}

func TestSimulatorSingleOrdersProduceCrossOwnerPriceAndFunding(t *testing.T) {
	for _, self := range []bool{true, false} {
		t.Run(fmt.Sprintf("self=%v", self), func(t *testing.T) {
			f := newSimMarketExecution(t, 2, true, false)
			pair := f.pairs[0]
			buyer := 1
			if self {
				buyer = 0
			}
			short := f.sim.submitGeneratedFutureOrder(f.nodes[0], pair, big.NewInt(simUnit), big.NewInt(102_000_000), 5, future.Short)
			long := f.sim.submitGeneratedFutureOrder(f.nodes[buyer], pair, big.NewInt(simUnit), big.NewInt(103_000_000), 5, future.Long)
			if !short.ok || !long.ok {
				t.Fatalf("actual signed admission failed: short=%v long=%v", short.ok, long.ok)
			}
			if short.tx.GetBase().ChainId != protocol.Local20ChainID || long.tx.GetBase().ChainId != protocol.Local20ChainID {
				t.Fatal("single-order signing used the wrong chain")
			}
			receipts := f.commit(t, short.tx, long.tx)
			fills := 0
			for _, rc := range receipts {
				for _, event := range rc.Events {
					if event.Kind == vm.EventOrderMatched {
						fills++
						if (event.Payload["maker"] == event.Payload["taker"]) != self {
							t.Fatalf("wrong ownership: %+v", event.Payload)
						}
					}
				}
			}
			if fills != 1 {
				t.Fatalf("fills=%d want=1", fills)
			}
			last := f.price(t, keys.KeyFutureLastPrice(pair.pairKey()))
			ema := f.price(t, keys.KeyFutureEMA(pair.pairKey()))
			if self {
				if last.Sign() != 0 || ema.Sign() != 0 {
					t.Fatalf("self trade poisoned prices: last=%s EMA=%s", last, ema)
				}
			} else if last.Cmp(big.NewInt(102_000_000)) != 0 || ema.Cmp(last) != 0 {
				t.Fatalf("cross-owner prices last=%s EMA=%s", last, ema)
			}
			initial := f.fundingHeight(t, pair.pairKey())
			for f.height < initial+future.DefaultFundingInterval {
				f.commit(t)
			}
			settled := f.fundingHeight(t, pair.pairKey())
			if self {
				if settled != initial {
					t.Fatalf("self-only funding advanced to %d", settled)
				}
			} else {
				if settled != initial+future.DefaultFundingInterval {
					t.Fatalf("funding height=%d", settled)
				}
				raw, exists, err := f.db.GetState(keys.KeyFutureCumulativeFunding(pair.pairKey()))
				var cumulative pb.FutureCumulativeFunding
				if err != nil || !exists || proto.Unmarshal(raw, &cumulative) != nil || cumulative.CumulativeLong == "" || cumulative.CumulativeLong == "0" {
					t.Fatalf("price divergence did not settle funding: %+v err=%v", &cumulative, err)
				}
			}
			t.Logf("signedTx=2 fills=%d self=%v lastPrice=%s EMA=%s initialFunding=%d finalFunding=%d", fills, self, last, ema, initial, settled)
		})
	}
}

type simMarketExecutionIO struct{ gets, batches, batchKeys, scans, scanRows, bookVisits int }

func (f *simMarketExecution) countIO(io *simMarketExecutionIO) {
	x := f.exec
	read, batch := x.ReadFn, x.BatchReadFn
	x.ReadFn = func(key string) ([]byte, error) { io.gets++; return read(key) }
	x.BatchReadFn = func(stateKeys []string) (map[string][]byte, error) {
		io.batches++
		io.batchKeys += len(stateKeys)
		return batch(stateKeys)
	}
	scan, ordered, after := x.ScanFn, x.ScanKeysOrderedFn, x.ScanKeysAfterFn
	x.ScanFn = func(prefix string) (map[string][]byte, error) {
		rows, err := scan(prefix)
		io.scans++
		io.scanRows += len(rows)
		return rows, err
	}
	x.ScanKeysOrderedFn = func(prefix string, limit int, reverse bool) ([]string, error) {
		rows, err := ordered(prefix, limit, reverse)
		io.scans++
		io.scanRows += len(rows)
		return rows, err
	}
	x.ScanKeysAfterFn = func(prefix, cursor string, limit int, reverse bool) ([]string, error) {
		rows, err := after(prefix, cursor, limit, reverse)
		io.scans++
		io.scanRows += len(rows)
		return rows, err
	}
	visit := x.ScanFutureOrderbookVisitFn
	x.ScanFutureOrderbookVisitFn = func(prefix, cursor string, limit int, reverse bool, fn vm.FutureOrderbookVisitFn) (bool, error) {
		io.bookVisits++
		return visit(prefix, cursor, limit, reverse, fn)
	}
}

func (f *simMarketExecution) futureOrder(owner, pair int, side future.Side, quantity int64) *pb.AnyTx {
	nonce := f.nonces[owner]
	f.nonces[owner]++
	tx := generateFutureOrderTx(f.nodes[owner].Address, f.pairs[pair].pairKey(), fmt.Sprint(quantity), "102000000", 5, int32(side), false, nonce)
	tx.GetBase().TxId = fmt.Sprintf("future-%d-%d", owner, nonce)
	return tx
}

                                                                            
                                                                        
                                                                           
func TestSimulatorMarketRealStateViewScale(t *testing.T) {
	for _, tc := range []struct {
		name         string
		resting, txs int
		self         bool
	}{
		{"page_199", 199, 1, false}, {"page_200", 200, 1, false}, {"page_201", 201, 1, false},
		{"self_5000", 0, 5000, true}, {"local19_5000", 0, 5000, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSimMarketExecution(t, 19, false, tc.txs == 5000)
			if tc.resting > 0 {
				makers := make([]*pb.AnyTx, tc.resting)
				for i := range makers {
					                                                                                                                      
					owner := 0
					if i > 0 {
						owner = 2 + i%3
					}
					makers[i] = f.futureOrder(owner, 0, future.Short, simUnit)
				}
				f.commit(t, makers...)
			}
			body := make([]*pb.AnyTx, 0, tc.txs)
			if tc.resting > 0 {
				                                                                
				                                                                   
				nonce := f.nonces[0]
				f.nonces[0]++
				body = append(body, &pb.AnyTx{Content: &pb.AnyTx_FutureOrderCancelTx{FutureOrderCancelTx: &pb.FutureOrderCancelTx{
					Base: &pb.BaseMessage{TxId: "cancel-persisted", FromAddress: f.nodes[0].Address, Nonce: nonce, Fee: "1000"}, OrderId: "future-0-0",
				}}})
				body = append(body, f.futureOrder(0, 0, future.Short, simUnit))
				body = append(body, f.futureOrder(1, 0, future.Long, int64(tc.resting)*simUnit))
			} else {
				for i := 0; i < 4000; i++ {
					cycle := i / 2
					owner := cycle % 19
					side := future.Short
					if i%2 == 1 {
						side = future.Long
					}
					if !tc.self {
						owner = cycle % 9
						if side == future.Long {
							owner = 9 + cycle%10
						}
					}
					body = append(body, f.futureOrder(owner, (cycle/19)%len(f.pairs), side, simUnit))
				}
				for i := 0; i < 1000; i++ {
					owner := i % 19
					nonce := f.nonces[owner]
					f.nonces[owner]++
					pair := f.pairs[(i/2)%len(f.pairs)]
					side := pb.OrderSide_SELL
					if i%2 == 1 {
						side = pb.OrderSide_BUY
					}
					tx := generateOrderTx(f.nodes[owner].Address, pair.BaseToken, pair.QuoteToken, fmt.Sprint(simUnit), fmt.Sprint(simUnit), nonce, side)
					tx.GetBase().TxId = fmt.Sprintf("spot-%d", i)
					body = append(body, tx)
				}
			}
			var io simMarketExecutionIO
			                                                                  
			                                                                    
			f.exec.HotState.Reset()
			f.countIO(&io)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			start := time.Now()
			receipts := f.commit(t, body...)
			elapsed := time.Since(start)
			runtime.ReadMemStats(&after)
			fills, cross := 0, 0
			for _, rc := range receipts {
				if !strings.HasPrefix(rc.TxID, "future-") {
					continue
				}
				for _, event := range rc.Events {
					if event.Kind == vm.EventOrderMatched {
						if tc.resting > 0 && event.Payload["maker_order_id"] == "future-0-0" {
							t.Fatal("canceled persisted maker resurrected")
						}
						fills++
						if event.Payload["maker"] != event.Payload["taker"] {
							cross++
						}
					}
				}
			}
			wantFills := 2000
			if tc.resting > 0 {
				wantFills = tc.resting
			}
			if fills != wantFills || (!tc.self && cross != fills) || (tc.self && cross != 0) {
				t.Fatalf("fills=%d cross=%d want=%d self=%v", fills, cross, wantFills, tc.self)
			}
			positions, err := f.db.Scan(keys.KeyFuturePositionPrefix())
			if err != nil {
				t.Fatal(err)
			}
			if tc.self && len(positions) != 0 {
				t.Fatalf("self baseline positions=%d", len(positions))
			}
			if !tc.self && len(positions) == 0 {
				t.Fatal("cross-owner workload left no positions")
			}
			                                                                                                                   
			if tc.txs == 5000 && !tc.self && len(positions) != 4000 {
				t.Fatalf("local19 multi-market open positions=%d want=4000", len(positions))
			}
			                                                                      
			                                                                      
			work := len(body) + tc.resting + 19
			if io.gets+io.batchKeys > work*150 || io.scans > work*10 || io.scanRows > work*100 || io.bookVisits > work*4 {
				t.Fatalf("IO exceeded linear budget: work=%d IO=%+v", work, io)
			}
			if tc.resting > 0 && io.bookVisits > (tc.resting+199)/200+2 {
				t.Fatalf("maker scan amplified with tombstones: resting=%d visits=%d", tc.resting, io.bookVisits)
			}
			for _, pair := range f.pairs {
				if tc.resting > 0 && pair.pairKey() != f.pairs[0].pairKey() {
					continue
				}
				p := f.price(t, keys.KeyFutureLastPrice(pair.pairKey()))
				if (p.Sign() > 0) == tc.self {
					t.Fatalf("price=%s self=%v", p, tc.self)
				}
			}
			t.Logf("tx=%d resting=%d fills=%d crossFills=%d positions=%d viewIO=%+v commit=%s allocations=%d bytes=%d", len(body), tc.resting, fills, cross, len(positions), io, elapsed, after.Mallocs-before.Mallocs, after.TotalAlloc-before.TotalAlloc)
			if tc.txs == 5000 {
				for f.height < 11 {
					f.commit(t)
				}
				io = simMarketExecutionIO{}
				fundingStart := time.Now()
				f.commit(t)
				fundingElapsed := time.Since(fundingStart)
				for _, pair := range f.pairs {
					want := uint64(12)
					if tc.self {
						want = 2
					}
					if got := f.fundingHeight(t, pair.pairKey()); got != want {
						t.Fatalf("funding height %s=%d want=%d", pair.pairKey(), got, want)
					}
				}
				                                                                        
				                                                             
				if io.gets+io.batchKeys > len(positions)*15+len(f.pairs)*20+200 || io.scans > len(f.pairs)*5+20 || io.scanRows > len(positions)+len(f.pairs)*2+20 {
					t.Fatalf("funding work not bounded by open positions: %+v", io)
				}
				t.Logf("funding pairs=%d openPositions=%d self=%v viewIO=%+v commit=%s", len(f.pairs), len(positions), tc.self, io, fundingElapsed)
			}
		})
	}
}
