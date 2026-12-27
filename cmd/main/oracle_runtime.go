package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"dex/config"
	"dex/interfaces"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/oracle/consensus"
	"dex/oracle/fetch"
	"dex/oracle/reporter"
	"dex/oracle/wasm"
	"dex/pb"
	"dex/protocol"
	"dex/types"

	"google.golang.org/protobuf/proto"
)

                                                                                                              
                                                                                  
func startNodeOracleReporter(
	node *NodeInstance,
	cfg config.OracleConfig,
	chainID uint64,
	livenessTracker *liveness.Tracker,
) (func(), error) {
	if !cfg.Enabled || node == nil || node.observerReplayFromGenesis || node.KeyManager == nil || !node.KeyManager.HasPrivateKey() {
		return nil, nil
	}
	if node.DBManager == nil || node.TxPool == nil || node.ConsensusManager == nil {
		return nil, fmt.Errorf("oracle reporter missing node dependencies")
	}

	ctx, cancel := context.WithCancel(context.Background())
	sandbox := wasm.NewSandbox(ctx)
	fetcher := fetch.NewFetcher(fetch.Config{
		PreferredRegion: strings.TrimSpace(cfg.Region),
		BatchCacheTTL:   1500 * time.Millisecond,
		JitterMax:       150 * time.Millisecond,
	})

	var oracleSigner reporter.TxSigner
	if node.PQPrivateKey != nil {
		s, err := reporter.NewMLDSA65Signer(node.PQPrivateKey)
		if err != nil {
			cancel()
			_ = sandbox.Close(context.Background())
			return nil, fmt.Errorf("init PQ oracle reporter signer: %w", err)
		}
		oracleSigner = s
	} else {
		oracleSigner = reporter.NewSecp256k1Signer(node.Address, node.KeyManager)
	}

	oracleEligible := func() bool {
		if livenessTracker == nil {
			return true
		}
		m := livenessTracker.GetMinerByAddress(node.Address)
		return m != nil && m.Address == node.Address && liveness.CappedActiveMaturedStake(m) > 0
	}

	rep, err := reporter.NewReporter(reporter.Config{
		Signer:           oracleSigner,
		Fetcher:          fetcher,
		Sandbox:          sandbox,
		PollInterval:     250 * time.Millisecond,
		PrefetchInterval: 2 * time.Second,
		PrefetchMaxAge:   15 * time.Second,
		MaxConcurrency:   cfg.MaxConcurrency,
		RoundProvider: func() (uint64, uint64, uint64, bool) {
			height := max(node.ConsensusManager.GetCurrentHeight(), node.DBManager.GetCurrentHeight())
			if !protocol.V11Active(chainID, height) || !oracleEligible() {
				return 0, 0, 0, false
			}
			metaRaw, err := node.DBManager.Get(keys.KeyOracleMeta())
			if err != nil || len(metaRaw) == 0 {
				return 0, 0, 0, false
			}
			var gcfg pb.OracleGlobalConfig
			if proto.Unmarshal(metaRaw, &gcfg) != nil || gcfg.RoundIntervalBlocks == 0 {
				return 0, 0, 0, false
			}
			return protocol.OracleRoundForHeight(height+1, gcfg.RoundIntervalBlocks), gcfg.ConfigVersion, gcfg.RoundIntervalBlocks, true
		},
		SnapshotProvider: func(_ context.Context) (*reporter.RegistrySnapshot, error) {
			height := max(node.ConsensusManager.GetCurrentHeight(), node.DBManager.GetCurrentHeight())
			if !protocol.V11Active(chainID, height) || !oracleEligible() {
				return nil, nil
			}
			metaRaw, err := node.DBManager.Get(keys.KeyOracleMeta())
			if err != nil || len(metaRaw) == 0 {
				return nil, nil
			}
			var gcfg pb.OracleGlobalConfig
			if err := proto.Unmarshal(metaRaw, &gcfg); err != nil {
				return nil, err
			}
			mods := make(map[string]*pb.OracleModule)
			if mMap, err := node.DBManager.Scan(keys.KeyOracleModulePrefix()); err == nil {
				for _, raw := range mMap {
					var m pb.OracleModule
					if proto.Unmarshal(raw, &m) == nil && m.Enabled {
						mods[m.ModuleId] = &m
					}
				}
			}
			srcs := make(map[string]*pb.OracleSource)
			if sMap, err := node.DBManager.Scan(keys.KeyOracleSourcePrefix()); err == nil {
				for _, raw := range sMap {
					var s pb.OracleSource
					if proto.Unmarshal(raw, &s) == nil && s.Enabled {
						srcs[s.SourceId] = &s
					}
				}
			}
			var feeds []*pb.OracleFeed
			if fMap, err := node.DBManager.Scan(keys.KeyOracleFeedPrefix()); err == nil {
				for _, raw := range fMap {
					var f pb.OracleFeed
					if proto.Unmarshal(raw, &f) == nil && f.Enabled {
						feeds = append(feeds, &f)
					}
				}
			}
			nowSec := time.Now().Unix()
			scheds := make(map[string]*pb.OracleMarketSchedule)
			if mkMap, err := node.DBManager.Scan(keys.KeyOracleMarketPrefix()); err == nil {
				for _, raw := range mkMap {
					var m pb.OracleMarket
					if proto.Unmarshal(raw, &m) != nil || m.FeedId == "" || m.Status == pb.OracleMarketStatus_ORACLE_MARKET_DELISTED || m.Status == pb.OracleMarketStatus_ORACLE_MARKET_SETTLED {
						continue
					}
					if prev, exists := scheds[m.FeedId]; !exists || (!consensus.IsScheduledOpen(prev, nowSec) && !consensus.IsScheduledOpen(prev, nowSec+120)) {
						scheds[m.FeedId] = m.Schedule
					}
				}
			}
			return &reporter.RegistrySnapshot{
				ChainID:         chainID,
				Height:          height,
				BlockTsSec:      nowSec,
				GlobalConfig:    &gcfg,
				Modules:         mods,
				Sources:         srcs,
				Feeds:           feeds,
				MarketSchedules: scheds,
			}, nil
		},
		TxSubmitter: func(_ context.Context, tx *pb.AnyTx) error {
			if err := node.TxPool.SubmitTx(tx, "127.0.0.1", nil); err != nil {
				return err
			}
			if node.SenderManager != nil {
				node.SenderManager.BroadcastTx(tx)
			}
			return nil
		},
	})
	if err != nil {
		cancel()
		_ = sandbox.Close(context.Background())
		return nil, err
	}

	rep.Start(ctx)
	if bus := node.ConsensusManager.GetEventBus(); bus != nil {
		bus.Subscribe(types.EventBlockFinalized, func(interfaces.Event) { rep.NotifyBlock() })
	}
	logs.Info("[OracleReporter] Started validator oracle reporter node=%s region=%s concurrency=%d", node.Address, cfg.Region, cfg.MaxConcurrency)
	stop := func() {
		cancel()
		rep.Stop()
		_ = sandbox.Close(context.Background())
	}
	return stop, nil
}
