package vm

import (
	"dex/assetid"
	"fmt"
	"math/big"
	"testing"
	"time"

	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"dex/utils"
)

func newProbationLifecycleDB(t *testing.T) *db.Manager {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Database.StateDB.ShardHexWidth = 1
	cfg.Database.StateDB.CheckpointEvery = 1000000
	m, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("probation-lifecycle", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	m.InitWriteQueue(4096, time.Hour)
	t.Cleanup(func() { m.Close() })
	return m
}

func commitProbationSeed(t *testing.T, m *db.Manager, height uint64, sv StateView) {
	t.Helper()
	diff := sv.Diff()
	ops := make([]interface{}, len(diff))
	for i := range diff {
		ops[i] = &diff[i]
	}
	if _, err := m.SyncStateUpdates(height, ops); err != nil {
		t.Fatal(err)
	}
	if err := m.ForceFlush(); err != nil {
		t.Fatal(err)
	}
}

func probationLifecycleExecutor(t *testing.T, m *db.Manager, tr *liveness.Tracker, chain uint64) *Executor {
	t.Helper()
	reg := NewHandlerRegistry()
	if err := RegisterDefaultHandlers(reg); err != nil {
		t.Fatal(err)
	}
	x := NewExecutor(m, reg, nil)
	x.SetExplorerObserver(false)
	x.SetNetworkChainID(chain)
	x.LivenessTracker = tr
	return x
}

                                                                            
                                                                             
func TestProbationSignedProductionAdmissionHeight(t *testing.T) {
	m := newProbationLifecycleDB(t)
	tr := liveness.NewTracker(liveness.DefaultConfig())
	tr.SetStore(m)
	seed := NewStateView(m.Get, m.Scan)
	const available = "1000000000000"
	reporters := make([]string, 3)
	supply := new(big.Int)
	for i := range reporters {
		key := newMinerTestKey(t)
		hot := key.GetAddress()
		reporters[i] = hot
		idx, err := tr.RegisterMinerAtHeight(seed, hot, protocol.MinMinerStakeRaw, 0)
		if err != nil {
			t.Fatal(err)
		}
		seedMinerTestAccount(t, seed, &pb.Account{Address: hot, Index: uint64(idx), IsMiner: true, RewardAddress: hot, PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{
			int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): key.PublicKeyBytes(), int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2): minerTestBLSKey(t, key),
		}}}, available, fmt.Sprint(protocol.MinMinerStakeRaw))
		seed.Set(keys.KeyIndexToAccount(uint64(idx)), []byte(keys.KeyAccount(hot)))
		supply.Add(supply, new(big.Int).SetUint64(1000000000000+protocol.MinMinerStakeRaw))
	}
	var txs []*pb.AnyTx
	var hotKeys []*utils.KeyManager
	for _, claimed := range []uint64{0, 1, 999999} {
		key := newMinerTestKey(t)
		hotKeys = append(hotKeys, key)
		seedMinerTestAccount(t, seed, &pb.Account{Address: key.GetAddress()}, available, "0")
		supply.Add(supply, new(big.Int).SetUint64(1000000000000))
		mt := buildMinerRegistration(t, key, key, key.GetAddress(), fmt.Sprint(protocol.MinMinerStakeRaw))
		mt.Base.ChainId, mt.Base.ExecutedHeight, mt.Base.Fee = protocol.ProductionChainID, claimed, "1000"
		digest, err := MinerRegistrationPoPDigest(mt)
		if err != nil {
			t.Fatal(err)
		}
		mt.BlsProof, err = key.SignBLS(digest)
		if err != nil {
			t.Fatal(err)
		}
		tx := &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: mt}}
		if _, err := txverify.SignWithKeyManager(tx, key); err != nil {
			t.Fatal(err)
		}
		if err := txverify.VerifyAtHeight(tx, protocol.ProductionChainID, 1); err != nil {
			t.Fatal(err)
		}
		txs = append(txs, tx)
	}
	for _, s := range protocol.Local20TokenMetadataSeeds() {
		tok := &pb.Token{Address: s.Address, Type: pb.TokenType(s.Type), NativeChain: s.NativeChain, NativeContract: s.NativeContract}
		if s.Address == assetid.FB {
			tok.TotalSupply = supply.String()
		}
		seed.Set(keys.KeyToken(s.Address), custodyTimingMarshal(t, tok))
	}
	commitProbationSeed(t, m, 0, seed)
	x := probationLifecycleExecutor(t, m, tr, protocol.ProductionChainID)
	parent := "genesis"
	started := time.Now()
	var indices []uint32
	for height := uint64(1); height <= 17281; height++ {
		block := &pb.Block{BlockHash: fmt.Sprintf("probation-real-%d", height), Header: &pb.BlockHeader{Height: height, PrevBlockHash: parent, StateRoot: m.GetStateFingerprint()}}
		if height == 1 {
			block.Body = txs
		}
		if height >= 17272 {
			block.Header.Miner = reporters[height%3]
			block.Header.SampledReports = indices
			if height >= 17274 {
				block.Header.OnlineReports = indices
			}
		}
		if height == 17275 {
			key := hotKeys[0]
			mt := buildMinerRegistration(t, key, key, key.GetAddress(), "100")
			mt.Base.ChainId, mt.Base.Nonce, mt.Base.ExecutedHeight, mt.Base.Fee = protocol.ProductionChainID, 1, 999999, "1000"
			digest, err := MinerRegistrationPoPDigest(mt)
			if err != nil {
				t.Fatal(err)
			}
			mt.BlsProof, err = key.SignBLS(digest)
			if err != nil {
				t.Fatal(err)
			}
			tx := &pb.AnyTx{Content: &pb.AnyTx_MinerTx{MinerTx: mt}}
			if _, err := txverify.SignWithKeyManager(tx, key); err != nil {
				t.Fatal(err)
			}
			if err := txverify.VerifyAtHeight(tx, protocol.ProductionChainID, height); err != nil {
				t.Fatal(err)
			}
			block.Body = []*pb.AnyTx{tx}
		}
		if err := x.CommitFinalizedBlock(block); err != nil {
			t.Fatalf("height %d: %v", height, err)
		}
		parent = block.BlockHash
		if height == 17275 {
			receipts := x.TakeCommittedReceipts(block.BlockHash)
			if r := receipts[block.Body[0].GetTxId()]; r == nil || r.Status != "SUCCEED" {
				t.Fatalf("signed topup failed: %+v", r)
			}
			info := tr.GetMinerByAddress(hotKeys[0].GetAddress())
			if info.Index != indices[0] || info.JoinHeight != 1 || info.Stake != protocol.MinMinerStakeRaw+100 || tr.GetSampleCountForTest(indices[0]) != 4 {
				t.Fatalf("signed topup reset identity/evidence: %+v", info)
			}
		}
		if height == 1 {
			receipts := x.TakeCommittedReceipts(block.BlockHash)
			for _, tx := range txs {
				if r := receipts[tx.GetTxId()]; r == nil || r.Status != "SUCCEED" {
					t.Fatalf("signed ADD failed: %+v", r)
				}
				info := tr.GetMinerByAddress(tx.GetBase().FromAddress)
				if info == nil || info.JoinHeight != 1 || info.State != liveness.StateProbation {
					t.Fatalf("untrusted ExecutedHeight selected join state: %+v", info)
				}
				indices = append(indices, info.Index)
			}
		}
		for i, key := range hotKeys {
			                                                                         
			                                                                             
			                                                         
			wantActive := height == 17281 && i < 2
			if tr.IsActive(key.GetAddress()) != wantActive {
				t.Fatalf("height %d wrong activation for hotKeys[%d] (%s): got=%v want=%v", height, i, key.GetAddress(), tr.IsActive(key.GetAddress()), wantActive)
			}
		}
		if height == 17276 {
			tr = liveness.NewTracker(liveness.DefaultConfig())
			tr.SetStore(m)
			x = probationLifecycleExecutor(t, m, tr, protocol.ProductionChainID)
		}
	}
	t.Logf("signed production ADD metadata 0/1/999999 + signed topup; 17281 consecutive finalized VM blocks; exactly 10 samples/8 positives/3 reporters at activation; mid-probation executor/tracker reload; root=%x elapsed=%s", m.GetStateFingerprint(), time.Since(started))
}
