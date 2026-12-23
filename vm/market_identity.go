package vm

import (
	"fmt"

	"dex/future"
	"dex/keys"
	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/proto"
)

                                                                            
                                                                       
func DecodeMarketAsset(assetID string, data []byte) (*pb.Token, error) {
	if data == nil {
		return nil, fmt.Errorf("asset is not registered: %s", assetID)
	}
	var token pb.Token
	if err := unmarshalProtoCompat(data, &token); err != nil {
		return nil, fmt.Errorf("decode registered asset %s: %w", assetID, err)
	}
	if token.Address != assetID {
		return nil, fmt.Errorf("token registry identity mismatch for %s", assetID)
	}
	return &token, nil
}

                                                                           
                                                        
func ResolveMarketAssets(a, b *pb.Token) (protocol.MarketIdentity, error) {
	if a == nil || b == nil {
		return protocol.MarketIdentity{}, fmt.Errorf("both market assets must be registered")
	}
	decimals := func(token *pb.Token) uint32 {
		var declared *uint32
		if token.Metadata != nil {
			declared = token.Metadata.Decimals
		}
		return protocol.MarketAssetDecimals(token.Address, declared)
	}
	return protocol.CanonicalMarketIdentity(a.Address, b.Address, decimals(a), decimals(b))
}

func loadCanonicalMarketAssets(sv StateView, baseToken, quoteToken string) (protocol.MarketIdentity, error) {
	baseKey, quoteKey := keys.KeyToken(baseToken), keys.KeyToken(quoteToken)
	assets, err := getStateMany(sv, []string{baseKey, quoteKey})
	if err != nil {
		return protocol.MarketIdentity{}, fmt.Errorf("read market assets: %w", err)
	}
	baseAsset, err := DecodeMarketAsset(baseToken, assets[baseKey])
	if err != nil {
		return protocol.MarketIdentity{}, err
	}
	quoteAsset, err := DecodeMarketAsset(quoteToken, assets[quoteKey])
	if err != nil {
		return protocol.MarketIdentity{}, err
	}
	return ResolveMarketAssets(baseAsset, quoteAsset)
}

                                                                           
                                                                            
func prepareSpotMarket(sv StateView, baseToken, quoteToken string) (protocol.MarketIdentity, []byte, error) {
	submitted, err := protocol.NewMarketIdentity(baseToken, quoteToken)
	if err != nil {
		return protocol.MarketIdentity{}, nil, err
	}
	registered, exists, err := readSpotMarketIdentity(sv, submitted.Pair)
	if err != nil {
		return protocol.MarketIdentity{}, nil, err
	}
	if exists {
		                                                                       
		                                                         
		if registered != submitted {
			return protocol.MarketIdentity{}, nil, fmt.Errorf("spot market identity conflict for %s", submitted.Pair)
		}
		return registered, nil, nil
	}
	identity, err := loadCanonicalMarketAssets(sv, baseToken, quoteToken)
	if err != nil {
		return protocol.MarketIdentity{}, nil, err
	}
	if identity != submitted {
		return protocol.MarketIdentity{}, nil, fmt.Errorf("noncanonical market direction: use %s / %s", identity.BaseToken, identity.QuoteToken)
	}
	encoded, err := protocol.EncodeMarketIdentity(baseToken, quoteToken)
	return identity, encoded, err
}

func readSpotMarketIdentity(sv StateView, pair string) (protocol.MarketIdentity, bool, error) {
	data, exists, err := sv.Get(keys.KeySpotMarketConfig(pair))
	if err != nil {
		return protocol.MarketIdentity{}, false, fmt.Errorf("read spot market config for %s: %w", pair, err)
	}
	if !exists {
		return protocol.MarketIdentity{}, false, nil
	}
	identity, err := protocol.DecodeMarketIdentity(pair, data)
	if err != nil {
		return protocol.MarketIdentity{}, false, fmt.Errorf("decode spot market config for %s: %w", pair, err)
	}
	return identity, true, nil
}

                                                                            
func loadFutureMarketConfig(sv StateView, pair string) (*future.MarketConfig, error) {
	return loadFutureMarketConfigAt(sv, pair, executionHeightFromView(sv))
}

func applyOracleMarketRiskOverrides(sv StateView, pair string, height uint64, cfg *future.MarketConfig) {
	if cfg == nil || !protocol.V11Active(networkChainIDFromView(sv), height) {
		return
	}
	raw, exists, err := sv.Get(keys.KeyOracleMarket(pair))
	if err != nil || !exists || len(raw) == 0 {
		return
	}
	var mkt pb.OracleMarket
	if proto.Unmarshal(raw, &mkt) != nil || mkt.LegacyUnpermissioned {
		return
	}
	if mkt.MaxLeverage > 0 {
		cfg.MaxLeverage = mkt.MaxLeverage
	}
	if mkt.MmRateBps > 0 {
		cfg.MaintenanceMarginRateBps = uint64(mkt.MmRateBps)
	}
}

func loadFutureMarketConfigAt(sv StateView, pair string, height uint64) (*future.MarketConfig, error) {
	if height == 0 {
		height = executionHeightFromView(sv)
	}
	gp := EffectiveGovParamsAt(sv, height)
	ov, hasCache := sv.(*overlayStateView)
	if hasCache {
		if cfg, hit := ov.cachedFutureMarket(pair); hit {
			cp := cfg
			cp.MaxLeverage = gp.FutureDefaultMaxLeverage
			cp.MaintenanceMarginRateBps = gp.FutureDefaultMaintenanceMarginRateBPS
			applyOracleMarketRiskOverrides(sv, pair, height, &cp)
			return &cp, nil
		}
	}
	data, exists, err := sv.Get(keys.KeyFutureMarketConfig(pair))
	if err != nil {
		return nil, fmt.Errorf("read future market config for %s: %w", pair, err)
	}
	if !exists {
		return nil, fmt.Errorf("future market not registered: %s", pair)
	}
	identity, err := protocol.DecodeMarketIdentity(pair, data)
	if err != nil {
		return nil, fmt.Errorf("decode future market config for %s: %w", pair, err)
	}
	cfg := future.MarketConfig{
		Pair:                     pair,
		BaseToken:                identity.BaseToken,
		QuoteToken:               identity.QuoteToken,
		MaxLeverage:              gp.FutureDefaultMaxLeverage,
		MaintenanceMarginRateBps: gp.FutureDefaultMaintenanceMarginRateBPS,
	}
	if hasCache {
		ov.rememberFutureMarket(pair, cfg)
	}
	applyOracleMarketRiskOverrides(sv, pair, height, &cfg)
	return &cfg, nil
}

func futureMarketQuoteToken(sv StateView, pair string) (string, error) {
	cfg, err := loadFutureMarketConfig(sv, pair)
	if err != nil {
		return "", err
	}
	if cfg == nil || cfg.QuoteToken == "" {
		return "", fmt.Errorf("future market %s has no quote token", pair)
	}
	return cfg.QuoteToken, nil
}
