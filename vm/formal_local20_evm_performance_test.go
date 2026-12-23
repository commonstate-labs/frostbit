package vm

import (
	"dex/assetid"
	"fmt"
	"math/big"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"

	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
)

func TestFormalLocal20EVMTransferStateViewCost(t *testing.T) {
	for _, count := range []int{255, 256, 257, 5000} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.Database.StateDB.ShardHexWidth = 1
			manager, err := db.NewManagerWithConfig(t.TempDir(), logs.NewNodeLogger("formal-evm-cost", 0), cfg)
			require.NoError(t, err)
			t.Cleanup(manager.Close)
			manager.InitWriteQueue(4096, time.Hour)
			key, err := crypto.ToECDSA(append(make([]byte, 31), 0x31))
			require.NoError(t, err)
			owner := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
			receiver := strings.ToLower(formalEVMReceiver.Hex())
			seed := NewStateView(nil, nil)
			formalMetadataSeedGenesis(t, seed, "200000000000000")
			for _, account := range []string{owner, receiver} {
				seed.Set(keys.KeyAccount(account), mustMarshalProto(t, &pb.Account{Address: account}))
				SetBalance(seed, account, assetid.FB, &pb.TokenBalance{Balance: "100000000000000"})
			}
			_, err = manager.SyncStateUpdates(0, writeOpsAsInterfaces(seed.Diff()))
			require.NoError(t, err)
			var baselineIO spotFeePerfIO
			var baselineDiff int
			for _, current := range []bool{false, true} {
				gas, price, fee := uint64(21000), int64(480000000), int64(1008)
				height := protocol.Local20EVMFeeActivationHeight - 1
				if current {
					gas, price, fee = 25000, 400000000, 1000
					height++
				}
				block := &pb.Block{BlockHash: fmt.Sprintf("fee-cost-%t-%d", current, count),
					Header: &pb.BlockHeader{Height: height, PrevBlockHash: "fee-cost-parent", StateRoot: manager.GetStateFingerprint()}}
				for nonce := 0; nonce < count; nonce++ {
					signed, err := types.SignNewTx(key, types.NewLondonSigner(big.NewInt(formalEVMChain)), &types.LegacyTx{
						Nonce: uint64(nonce), To: &formalEVMReceiver, Value: big.NewInt(120000000000), Gas: gas, GasPrice: big.NewInt(price),
					})
					require.NoError(t, err)
					raw, err := signed.MarshalBinary()
					require.NoError(t, err)
					tx := formalEVMNativeEnvelope(t, formalEVMGoodEnvelope(), raw, signed, owner, fee)
					require.NoError(t, txverify.VerifyAtHeight(tx, formalEVMChain, height))
					block.Body = append(block.Body, tx)
				}
				registry := NewHandlerRegistry()
				require.NoError(t, RegisterDefaultHandlers(registry))
				executor := NewExecutor(manager, registry, nil)
				executor.SetNetworkChainID(formalEVMChain)
				var io spotFeePerfIO
				countSpotFeePerfIO(executor, &io)
				var pointKeys []string
				read := executor.ReadFn
				executor.ReadFn = func(key string) ([]byte, error) { pointKeys = append(pointKeys, key); return read(key) }
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				started := time.Now()
				result, err := executor.buildSpecResult(block, false)
				elapsed := time.Since(started)
				runtime.ReadMemStats(&after)
				require.NoError(t, err)
				require.True(t, result.Valid)
				require.Len(t, result.Receipts, count)
				for _, receipt := range result.Receipts {
					require.Equal(t, "SUCCEED", receipt.Status, receipt.Error)
					require.Equal(t, strconv.FormatInt(fee, 10), receipt.Fee)
				}
				if current {
					                                                               
					                                                               
					                                                               
					                                                             
					                                       
					require.Contains(t, pointKeys, keys.KeyProtocolUpgradeReceipt(2))
					require.Contains(t, pointKeys, keys.KeyGovMeta())
					require.Contains(t, pointKeys, keys.KeyGovParams())
					require.LessOrEqual(t, io.gets, baselineIO.gets+4)
					require.Equal(t, baselineIO.batches+1, io.batches)
					require.Equal(t, baselineIO.batchKeys+16, io.batchKeys)
					require.Equal(t, baselineIO.scans+1, io.scans)
					require.Equal(t, baselineIO.scanRows, io.scanRows)
					require.Equal(t, baselineDiff+19, len(result.Diff), "fee markers plus fixed 16 metadata assets and their receipt")
				} else {
					baselineIO, baselineDiff = io, len(result.Diff)
				}
				t.Logf("current=%v tx=%d diff=%d io=%+v elapsed=%s allocs=%d bytes=%d", current, count,
					len(result.Diff), io, elapsed, after.Mallocs-before.Mallocs, after.TotalAlloc-before.TotalAlloc)
			}
		})
	}
}

func TestFormalLocal20EVMTransferMigrationStateViewCost(t *testing.T) {
	manager, err := db.NewManager(t.TempDir(), logs.NewNodeLogger("formal-evm-migration", 0))
	require.NoError(t, err)
	t.Cleanup(manager.Close)
	seed := NewStateView(nil, nil)
	formalMetadataSeedGenesis(t, seed, "0")
	_, err = manager.SyncStateUpdates(0, writeOpsAsInterfaces(seed.Diff()))
	require.NoError(t, err)
	executor := NewExecutor(manager, NewHandlerRegistry(), nil)
	defer protocol.SetUpgradeScheduleForTest(formalEVMChain, []protocol.Upgrade{
		{Version: 2, ActivationHeight: protocol.Local20EVMFeeActivationHeight, ID: protocol.UpgradeLocal20EVMFee},
	})()
	executor.SetNetworkChainID(formalEVMChain)
	activation := protocol.Local20EVMFeeActivationHeight
	for _, height := range []uint64{activation - 1, activation, activation + 1} {
		gets, scans := 0, 0
		var readKeys []string
		view := NewStateView(func(key string) ([]byte, error) { gets++; readKeys = append(readKeys, key); return manager.Get(key) },
			func(prefix string) (map[string][]byte, error) { scans++; return manager.Scan(prefix) })
		                                                                         
		for n := 0; n < 5000; n++ {
			key := fmt.Sprintf("formal_fee_overlay_%05d", n)
			view.Set(key, []byte{1})
			if n%2 == 0 {
				view.Del(key)
			}
		}
		releaseStateViewHistory(view)
		gets, scans = 0, 0
		readKeys = nil
		require.NoError(t, executor.applyProtocolMigrations(view, height))
		expectedKeys := []string{keys.KeyProtocolVersion(), keys.KeyTokenMetadataUpgradeReceipt()}
		if height >= activation {
			expectedKeys = append(expectedKeys, keys.KeyProtocolUpgradeReceipt(2))
		}
		if height == activation {
			for _, seed := range protocol.Local20TokenMetadataSeeds() {
				expectedKeys = append(expectedKeys, keys.KeyToken(seed.Address))
			}
		}
		require.ElementsMatch(t, expectedKeys, readKeys)
		require.Equal(t, len(expectedKeys), gets)
		require.Zero(t, scans)
		var migration []WriteOp
		for _, op := range view.Diff() {
			if op.Key == keys.KeyProtocolVersion() || op.Key == keys.KeyProtocolUpgradeReceipt(2) ||
				op.Key == keys.KeyTokenMetadataUpgradeReceipt() || strings.HasPrefix(op.Key, keys.KeyToken("")) {
				migration = append(migration, op)
			}
		}
		if height == activation {
			require.Len(t, migration, 19)
		} else {
			require.Empty(t, migration)
		}
		_, err := manager.SyncStateUpdates(height, writeOpsAsInterfaces(migration))
		require.NoError(t, err)
		t.Logf("height=%d pointReads=%d scans=%d protocolWrites=%d overlay=5000", height, gets, scans, len(migration))
	}
}
