package vm

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"dex/assetid"
	"dex/buyback"
	"dex/future"
	"dex/keys"
	oracleconsensus "dex/oracle/consensus"
	"dex/pb"
	"dex/protocol"
	"dex/rent"

	"google.golang.org/protobuf/proto"
)

                                                                              
                                                           
func (x *Executor) SetNetworkChainID(chainID uint64) {
	x.networkChainID = chainID
	x.protocolUpgradeSchedule = protocol.UpgradeSchedule(chainID)
}

func protocolVersionFromState(sv StateView) (uint64, error) {
	raw, exists, err := sv.Get(keys.KeyProtocolVersion())
	if err != nil {
		return 0, err
	}
	if !exists {
		return protocol.LegacyVersion, nil
	}
	version, err := protocol.ParseStateVersion(raw)
	if err != nil {
		return 0, err
	}
	return version, nil
}

                                                                               
                                                                            
                                                                         
func (x *Executor) applyProtocolMigrations(sv StateView, height uint64) error {
	if view, ok := sv.(interface{ BindExecutionHeight(uint64) }); ok {
		view.BindExecutionHeight(height)
	}
	if x == nil || sv == nil || x.networkChainID == 0 {
		return nil
	}
	if err := protocol.ValidateUpgradeScheduleEntries(x.networkChainID, x.protocolUpgradeSchedule); err != nil {
		return err
	}
	version, err := protocolVersionFromState(sv)
	if err != nil {
		return fmt.Errorf("load protocol version: %w", err)
	}
	if version > protocol.CurrentVersion {
		return fmt.Errorf("state protocol version %d is newer than binary support %d", version, protocol.CurrentVersion)
	}

	for _, upgrade := range x.protocolUpgradeSchedule {
		if height < upgrade.ActivationHeight {
			break
		}
		receiptKey := keys.KeyProtocolUpgradeReceipt(upgrade.Version)
		receiptValue := protocol.UpgradeReceiptValue(upgrade)
		existing, receiptExists, readErr := sv.Get(receiptKey)
		if readErr != nil {
			return fmt.Errorf("load protocol upgrade receipt v%d: %w", upgrade.Version, readErr)
		} else if receiptExists && string(existing) != receiptValue {
			return fmt.Errorf("conflicting protocol upgrade receipt v%d", upgrade.Version)
		}

		appliedNow := false
		if version < upgrade.Version {
			if version+1 != upgrade.Version {
				return fmt.Errorf("cannot apply protocol upgrade v%d from state v%d", upgrade.Version, version)
			}
			if err := applyProtocolUpgradeAt(sv, x.networkChainID, height, upgrade); err != nil {
				return fmt.Errorf("apply protocol upgrade v%d (%s): %w", upgrade.Version, upgrade.ID, err)
			}
			version = upgrade.Version
			sv.Set(keys.KeyProtocolVersion(), []byte(strconv.FormatUint(version, 10)))
			appliedNow = true
		}
		if !receiptExists {
			if !appliedNow {
				return fmt.Errorf("state protocol version v%d is missing upgrade receipt v%d", version, upgrade.Version)
			}
			sv.Set(receiptKey, []byte(receiptValue))
		}
	}
	return x.applyTokenMetadataMigration(sv, height)
}

func applyProtocolUpgrade(sv StateView, upgrade protocol.Upgrade) error {
	return applyProtocolUpgradeAt(sv, networkChainIDFromView(sv), upgrade.ActivationHeight, upgrade)
}

func applyProtocolUpgradeAt(sv StateView, chainID, height uint64, upgrade protocol.Upgrade) error {
	switch upgrade.ID {
	case protocol.UpgradeBTCFeeConfigV2:
		return migrateBTCFeeConfigV2(sv)
	case protocol.UpgradeBTCIsolationV3:
		return migrateBTCIsolationV3(sv)
	case protocol.UpgradeLocal20EVMFee:
		                                                               
		return nil
	case protocol.UpgradeEVMV4Init:
		return migrateEVMV4Init(sv, chainID, height)
	case protocol.UpgradeEVMV4Activate:
		return migrateEVMV4Activate(sv, chainID, height)
	case protocol.UpgradeV11:
		return migrateV11(sv, chainID, height)
	default:
		return fmt.Errorf("binary does not implement migration %q", upgrade.ID)
	}
}

                                                                       
                                                                                                                       
                                                                                                                                      
                                                                                                                               
func migrateV11(sv StateView, chainID, height uint64) error {
	ensureBuybackPoolAccount(sv)

	                                         
	pfx := keys.KeyFutureMarketConfigPrefix()
	existingMarkets, err := sv.Scan(pfx)
	if err != nil {
		return fmt.Errorf("scan legacy future markets: %w", err)
	}
	legacyRetained := make(map[string]bool)
	posStore := &svPositionStore{sv: sv}
	ins := &svInsuranceFund{sv: sv}
	for _, k := range sortedBytesMapKeys(existingMarkets) {
		pair := strings.TrimPrefix(k, pfx)
		if pair == "" {
			continue
		}
		identity, decErr := protocol.DecodeMarketIdentity(pair, existingMarkets[k])
		if decErr != nil {
			continue
		}
		openPos, err := posStore.GetAllOpenPositions(pair)
		if err != nil {
			return fmt.Errorf("check legacy positions %s: %w", pair, err)
		}
		hasOpenOrder := false
		for _, side := range []pb.OrderSide{pb.OrderSide_BUY, pb.OrderSide_SELL} {
			orders, oErr := scanStateViewOrdered(sv, keys.KeyFutureOrderPriceIndexPrefix(pair, side, false), 1, false)
			if oErr != nil {
				return fmt.Errorf("check legacy orders %s: %w", pair, oErr)
			}
			if len(orders) > 0 {
				hasOpenOrder = true
				break
			}
		}
		if len(openPos) > 0 || hasOpenOrder {
			                                                                                                 
			                                                                                                                     
			for _, p := range openPos {
				if p == nil || p.Status != future.StatusOpen {
					continue
				}
				sv.Set(keys.KeyFuturePosFIFO(p.Owner, p.Pair, int32(p.Side), 0), []byte(p.ID))
				lastSeq, openCount, _, _ := loadFuturePosMeta(sv, p.Owner, p.Pair, p.Side)
				saveFuturePosMeta(sv, p.Owner, p.Pair, p.Side, lastSeq, openCount+1)
			}
			legacyRetained[pair] = true
			if err := saveOracleMarket(sv, &pb.OracleMarket{
				Pair:                 pair,
				Version:              1,
				BaseCode:             identity.BaseToken,
				QuoteToken:           identity.QuoteToken,
				Status:               pb.OracleMarketStatus_ORACLE_MARKET_REDUCE_ONLY,
				LegacyUnpermissioned: true,
				UpdatedHeight:        height,
			}); err != nil {
				return err
			}
			continue
		}

		                                                                              
		insBal, err := ins.GetBalance(pair)
		if err != nil {
			return err
		}
		if insBal != nil && insBal.Sign() > 0 {
			switch identity.QuoteToken {
			case assetid.ETHDAI:
				if err := NewLedger(sv).Move(MoveRequest{
					Account: protocol.BuybackPoolAccount, Token: assetid.ETHDAI, Amount: insBal,
					From: BucketMargin, To: BucketAvailable,
					Reason: "v11_legacy_future_ins_to_buyback", Height: height, Ref: pair,
				}); err != nil {
					return err
				}
			case assetid.FB:
				if _, err := adjustTokenTotalSupplyForAudit(sv, assetid.FB, new(big.Int).Neg(insBal)); err != nil {
					return err
				}
			default:
				if err := NewLedger(sv).Move(MoveRequest{
					Account: rent.RecycleFundAccount, Token: identity.QuoteToken, Amount: insBal,
					From: BucketMargin, To: BucketAvailable,
					Reason: "v11_legacy_future_ins_to_recycle", Height: height, Ref: pair,
				}); err != nil {
					return err
				}
			}
			sv.Del(keys.KeyFutureInsuranceFund(pair))
		}
		sv.Del(keys.KeyFutureInsuranceShortfall(pair))
		sv.Del(keys.KeyFutureMarketConfig(pair))
		sv.Del(keys.KeyFutureMarkPrice(pair))
		sv.Del(keys.KeyFutureSettleMarkPrice(pair))
		sv.Del(keys.KeyFutureSpotEMA(pair))
		sv.Del(keys.KeyFutureEMA(pair))
		sv.Del(keys.KeyFutureEMAHeights(pair))
		sv.Del(keys.KeyFutureCumulativeFunding(pair))
		sv.Del(keys.KeyFutureFundingHeight(pair))
		sv.Del(keys.KeyFutureFundingRate(pair))
		sv.Del(keys.KeyFutureLiqIndexBackfillDone(pair))
	}

	                                                                                                                                                                                             
	reg, err := oracleconsensus.DefaultSeedRegistry(chainID, height, oracleconsensus.BuiltinJSONQuoteV1Wasm())
	if err != nil {
		return fmt.Errorf("build v1.1 oracle seed registry: %w", err)
	}
	if err := saveOracleGlobalConfig(sv, reg.GlobalConfig); err != nil {
		return err
	}
	for _, m := range reg.Modules {
		raw, err := proto.Marshal(m)
		if err != nil {
			return err
		}
		sv.Set(keys.KeyOracleModule(m.ModuleId), raw)
	}
	for _, s := range reg.Sources {
		raw, err := proto.Marshal(s)
		if err != nil {
			return err
		}
		sv.Set(keys.KeyOracleSource(s.SourceId), raw)
	}
	for _, f := range reg.Feeds {
		raw, err := proto.Marshal(f)
		if err != nil {
			return err
		}
		sv.Set(keys.KeyOracleFeed(f.FeedId), raw)
	}
	blockTsSec := executionTimestampSecFromView(sv)
	for _, mkt := range reg.Markets {
		if legacyRetained[mkt.Pair] {
			continue
		}
		if err := registerNewOracleMarket(sv, mkt, height, blockTsSec); err != nil {
			return err
		}
	}
	if err := saveBuybackConfig(sv, buyback.DefaultBuybackConfig(chainID)); err != nil {
		return err
	}
	if err := saveBuybackState(sv, &pb.BuybackState{
		TotalDaiSpent:        "0",
		TotalFbBurnedBuyback: "0",
		TotalFbBurnedRent:    "0",
		TotalDaiFromFuture:   "0",
		TotalDaiFromRent:     "0",
	}); err != nil {
		return err
	}

	                                                                            
	if _, err := processRentRecycleSweepToBuyback(sv, height, "v11_migration"); err != nil {
		return fmt.Errorf("sweep historical rent recycle fund: %w", err)
	}
	return nil
}

func migrateBTCFeeConfigV2(sv StateView) error {
	key := keys.KeyFrostVaultConfig("btc", 0)
	raw, exists, err := sv.Get(key)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("BTC vault config is missing")
	}
	var cfg pb.FrostVaultConfig
	if err := proto.Unmarshal(raw, &cfg); err != nil {
		return fmt.Errorf("decode BTC vault config: %w", err)
	}
	switch cfg.BtcFeeSatsPerVbyte {
	case 0:
		cfg.BtcFeeSatsPerVbyte = protocol.BTCFeeSatsPerVByteV2
		encoded, marshalErr := proto.Marshal(&cfg)
		if marshalErr != nil {
			return fmt.Errorf("encode BTC vault config: %w", marshalErr)
		}
		sv.Set(key, encoded)
	case protocol.BTCFeeSatsPerVByteV2:
		                                                         
	default:
		return fmt.Errorf("BTC fee rate is %d, want legacy 0 or v2 value %d", cfg.BtcFeeSatsPerVbyte, protocol.BTCFeeSatsPerVByteV2)
	}
	return nil
}
