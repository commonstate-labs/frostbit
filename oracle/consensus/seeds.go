package consensus

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"dex/assetid"
	"dex/pb"
	"dex/protocol"
)

                                                                                                                              
type SeedRegistry struct {
	GlobalConfig *pb.OracleGlobalConfig
	Modules      []*pb.OracleModule
	Sources      []*pb.OracleSource
	Feeds        []*pb.OracleFeed
	Markets      []*pb.OracleMarket
}

                                                                                                                                         
func DefaultGlobalConfig(chainID uint64) *pb.OracleGlobalConfig {
	roundInterval := protocol.ProductionOracleRoundIntervalBlocks
	if chainID == protocol.Local20ChainID {
		roundInterval = protocol.Local20OracleRoundIntervalBlocks
	}
	return &pb.OracleGlobalConfig{
		RoundIntervalBlocks: roundInterval,
		QuorumBps:           6667,
		ConfigVersion:       1,
	}
}

                                                                         
func Crypto24x7Schedule() *pb.OracleMarketSchedule {
	return &pb.OracleMarketSchedule{Is_24X7: true}
}

                                                                                           
                                                                                                                                                      
func USEquityMarketSchedule(holidays []*pb.OracleHolidayRange) *pb.OracleMarketSchedule {
	wins := make([]*pb.OracleTradingWindowUTC, 0, 5)
	for day := uint32(0); day < 5; day++ {
		wins = append(wins, &pb.OracleTradingWindowUTC{
			StartWeekMinute: day*1440 + 14*60 + 30,
			EndWeekMinute:   day*1440 + 21*60,
		})
	}
	return &pb.OracleMarketSchedule{
		Is_24X7:                false,
		OpenWindows:            wins,
		Holidays:               holidays,
		ReopenConfirmRounds:    3,
		ClosedMaxDevBps:        500,                               
		ClosedMaxStepBps:       100,                                    
		ClosedEmaWindow:        12,                                       
		ClosedTradeWeightBps:   3000,                                                                  
		ClosedImpactNotional:   "10000000000000000000000",               
		ClosedMinDepth:         "25000000000000000000000",               
		ClosedMaxSpreadBps:     150,                               
		ClosedMinTradeNotional: "500000000000000000000",              
		ClosedTradeOutlierBps:  200,                             
		ClosedMaxLeverage:      5,                                                  
		ClosedOiCap:            "500000000000000000000000",               
	}
}

                                                                                                                
                                                                                                                                             
func PreciousMetalMarketSchedule(holidays []*pb.OracleHolidayRange) *pb.OracleMarketSchedule {
	wins := make([]*pb.OracleTradingWindowUTC, 0, 9)
	for day := uint32(0); day < 5; day++ {
		wins = append(wins, &pb.OracleTradingWindowUTC{
			StartWeekMinute: day * 1440,
			EndWeekMinute:   day*1440 + 22*60,
		})
		if day < 4 {
			wins = append(wins, &pb.OracleTradingWindowUTC{
				StartWeekMinute: day*1440 + 23*60,
				EndWeekMinute:   (day + 1) * 1440,
			})
		}
	}
	return &pb.OracleMarketSchedule{
		Is_24X7:                false,
		OpenWindows:            wins,
		Holidays:               holidays,
		ReopenConfirmRounds:    2,
		ClosedMaxDevBps:        300,                                
		ClosedMaxStepBps:       50,                                        
		ClosedEmaWindow:        12,
		ClosedTradeWeightBps:   3000,
		ClosedImpactNotional:   "10000000000000000000000",                
		ClosedMinDepth:         "25000000000000000000000",                
		ClosedMaxSpreadBps:     100,                                
		ClosedMinTradeNotional: "500000000000000000000",               
		ClosedTradeOutlierBps:  150,
		ClosedMaxLeverage:      10,
		ClosedOiCap:            "1000000000000000000000000",                 
	}
}

                                                                                                                                              
func PresetUSEquityMarketTemplate(baseCode string, height uint64, holidays []*pb.OracleHolidayRange) *pb.OracleMarket {
	code := strings.ToUpper(baseCode)
	return &pb.OracleMarket{
		Pair:                  protocol.OraclePerpPair(code),
		Version:               1,
		BaseCode:              code,
		QuoteToken:            assetid.ETHDAI,
		FeedId:                protocol.OracleUSEquityFeedID(code),
		Status:                pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE,
		ActivateHeight:        height,
		Schedule:              USEquityMarketSchedule(holidays),
		MaxLeverage:           10,
		MmRateBps:             500,
		OiCap:                 "",
		InsuranceFloor:        "50000000000000000000000",                
		InsuranceOiBps:        500,
		ContractMultiplierNum: "1",
		ContractMultiplierDen: "1",
		UpdatedHeight:         height,
	}
}

                                                                                                                
func PresetMetalMarketTemplate(baseCode string, height uint64, holidays []*pb.OracleHolidayRange) *pb.OracleMarket {
	code := strings.ToUpper(baseCode)
	return &pb.OracleMarket{
		Pair:                  protocol.OraclePerpPair(code),
		Version:               1,
		BaseCode:              code,
		QuoteToken:            assetid.ETHDAI,
		FeedId:                protocol.OracleMetalFeedID(code),
		Status:                pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE,
		ActivateHeight:        height,
		Schedule:              PreciousMetalMarketSchedule(holidays),
		MaxLeverage:           20,
		MmRateBps:             250,
		OiCap:                 "",
		InsuranceFloor:        "50000000000000000000000",                
		InsuranceOiBps:        500,
		ContractMultiplierNum: "1",
		ContractMultiplierDen: "1",
		UpdatedHeight:         height,
	}
}

func makeSeedSource(id, canon string, hosts []string, eps []*pb.OracleSourceEndpoint, spec string, height uint64) *pb.OracleSource {
	return &pb.OracleSource{
		SourceId:            id,
		Version:             1,
		CanonicalUpstreamId: canon,
		ModuleId:            protocol.OracleBuiltinModuleJSONQuoteV1,
		AllowedHosts:        hosts,
		Endpoints:           eps,
		ParseSpec:           []byte(spec),
		AllowRelay:          true,
		Enabled:             true,
		UpdatedHeight:       height,
	}
}

func ep(region, url string) *pb.OracleSourceEndpoint {
	return &pb.OracleSourceEndpoint{RegionTag: region, UrlTemplate: url}
}

                                                                                                                        
func cryptoSourcesFor(code string, height uint64) ([]*pb.OracleSource, []string) {
	lc := strings.ToLower(code)
	pairNoDash := code + "USDT"
	pairDash := code + "-USDT"
	pairUnderscore := code + "_USDT"
	pairLower := lc + "usdt"
	srcs := []*pb.OracleSource{
		makeSeedSource("src_binance_"+lc+"_usdt", "binance",
			[]string{"data-api.binance.vision", "api-gcp.binance.com", "api.binance.com"},
			[]*pb.OracleSourceEndpoint{
				ep("global", "https://data-api.binance.vision/api/v3/ticker/price?symbol="+pairNoDash),
				ep("eu", "https://api-gcp.binance.com/api/v3/ticker/price?symbol="+pairNoDash),
				ep("ap", "https://api.binance.com/api/v3/ticker/price?symbol="+pairNoDash),
			},
			"price=price", height),
		makeSeedSource("src_okx_"+lc+"_usdt", "okx",
			[]string{"www.okx.com"},
			[]*pb.OracleSourceEndpoint{
				ep("global", "https://www.okx.com/api/v5/market/ticker?instId="+pairDash),
			},
			"price=data.0.last;ts=data.0.ts;ts_scale=ms", height),
		makeSeedSource("src_kucoin_"+lc+"_usdt", "kucoin",
			[]string{"api.kucoin.com", "openapi-v2.kucoin.com"},
			[]*pb.OracleSourceEndpoint{
				ep("global", "https://api.kucoin.com/api/v1/market/orderbook/level1?symbol="+pairDash),
				ep("eu", "https://openapi-v2.kucoin.com/api/v1/market/orderbook/level1?symbol="+pairDash),
			},
			"price=data.price;ts=data.time;ts_scale=ms", height),
		makeSeedSource("src_gate_"+lc+"_usdt", "gate",
			[]string{"api.gateio.ws"},
			[]*pb.OracleSourceEndpoint{
				ep("global", "https://api.gateio.ws/api/v4/spot/tickers?currency_pair="+pairUnderscore),
			},
			"price=0.last", height),
		makeSeedSource("src_bitget_"+lc+"_usdt", "bitget",
			[]string{"api.bitget.com"},
			[]*pb.OracleSourceEndpoint{
				ep("global", "https://api.bitget.com/api/v2/spot/market/tickers?symbol="+pairNoDash),
			},
			"price=data.0.lastPr;ts=requestTime;ts_scale=ms", height),
		makeSeedSource("src_mexc_"+lc+"_usdt", "mexc",
			[]string{"api.mexc.com"},
			[]*pb.OracleSourceEndpoint{
				ep("global", "https://api.mexc.com/api/v3/ticker/price?symbol="+pairNoDash),
			},
			"price=price", height),
		makeSeedSource("src_htx_"+lc+"_usdt", "htx",
			[]string{"api.huobi.pro"},
			[]*pb.OracleSourceEndpoint{
				ep("global", "https://api.huobi.pro/market/detail/merged?symbol="+pairLower),
			},
			"price=tick.close;ts=ts;ts_scale=ms", height),
	}
	ids := make([]string, len(srcs))
	for i, s := range srcs {
		ids[i] = s.SourceId
	}
	return srcs, ids
}

var webullEquityTickerIDs = map[string]string{
	"ANT":  "951025944",
	"NVDA": "913257561",
	"AVGO": "913256091",
	"AMD":  "913254235",
	"MU":   "913324077",
	"TSM":  "913324459",
	"ARM":  "950988322",
	"PLTR": "950172475",
	"CRWV": "951004421",
	"SMCI": "913257435",
	"AAPL": "913256135",
	"TSLA": "913255598",
	"SPCX": "951015522",
}

                                                                                                                                         
func usEquitySourcesFor(code string, height uint64) ([]*pb.OracleSource, []string) {
	uc := strings.ToUpper(code)
	lc := strings.ToLower(code)
	srcs := []*pb.OracleSource{
		makeSeedSource("src_yahoo_"+lc+"_usd", "yahoo",
			[]string{"query1.finance.yahoo.com", "query2.finance.yahoo.com"},
			[]*pb.OracleSourceEndpoint{
				ep("global", "https://query1.finance.yahoo.com/v8/finance/chart/"+uc+"?interval=1d&range=1d"),
				ep("us", "https://query2.finance.yahoo.com/v8/finance/chart/"+uc+"?interval=1d&range=1d"),
			},
			"price=chart.result.0.meta.regularMarketPrice;ts=chart.result.0.meta.regularMarketTime", height),
		makeSeedSource("src_cnbc_"+lc+"_usd", "cnbc",
			[]string{"quote.cnbc.com"},
			[]*pb.OracleSourceEndpoint{
				ep("global", "https://quote.cnbc.com/quote-html-webservice/restQuote/symbolType/symbol?symbols="+uc+"&noform=1&output=json"),
			},
			"price=FormattedQuoteResult.FormattedQuote.0.last", height),
		makeSeedSource("src_robinhood_"+lc+"_usd", "robinhood",
			[]string{"api.robinhood.com"},
			[]*pb.OracleSourceEndpoint{
				ep("global", "https://api.robinhood.com/quotes/?symbols="+uc),
			},
			"price=results.0.last_trade_price", height),
	}
	if wbID, ok := webullEquityTickerIDs[uc]; ok {
		srcs = append(srcs, makeSeedSource("src_webull_"+lc+"_usd", "webull",
			[]string{"quotes-gw.webullfintech.com"},
			[]*pb.OracleSourceEndpoint{
				ep("global", "https://quotes-gw.webullfintech.com/api/bgw/quote/realtime?ids="+wbID+"&includeSecu=1"),
			},
			"price=0.close", height))
	}
	ids := make([]string, len(srcs))
	for i, s := range srcs {
		ids[i] = s.SourceId
	}
	return srcs, ids
}

                                                                                                 
                                                                                                                                                                               
                                                                                                                 
func DefaultSeedRegistry(chainID, height uint64, builtinWasm []byte) (*SeedRegistry, error) {
	sum := sha256.Sum256(builtinWasm)
	mod := &pb.OracleModule{
		ModuleId:      protocol.OracleBuiltinModuleJSONQuoteV1,
		Version:       1,
		AbiVersion:    1,
		WasmBytecode:  append([]byte(nil), builtinWasm...),
		Sha256:        sum[:],
		Enabled:       true,
		UpdatedHeight: height,
	}
	if err := ValidateOracleModule(mod); err != nil {
		return nil, fmt.Errorf("invalid builtin wasm module: %w", err)
	}

	reg := &SeedRegistry{
		GlobalConfig: DefaultGlobalConfig(chainID),
		Modules:      []*pb.OracleModule{mod},
	}

	staleBlocks := uint64(30)
	if chainID == protocol.Local20ChainID {
		staleBlocks = 20
	}
	mkFeed := func(id string, cls pb.OracleAssetClass, base, quote string, sids []string, minSrc uint32, spreadBps, devBps, jumpBps uint32) *pb.OracleFeed {
		return &pb.OracleFeed{
			FeedId:             id,
			Version:            1,
			AssetClass:         cls,
			BaseSymbol:         base,
			QuoteSymbol:        quote,
			SourceIds:          sids,
			MinSources:         minSrc,
			MaxSourceSpreadBps: spreadBps,
			MaxValidatorDevBps: devBps,
			MaxJumpBps:         jumpBps,
			JumpConfirmRounds:  2,
			MaxSourceAgeSec:    120,
			MaxStaleBlocks:     staleBlocks,
			Enabled:            true,
			UpdatedHeight:      height,
		}
	}

	                                                                                                          
	for _, code := range protocol.SeedCryptoPerpBaseCodes {
		cSrcs, cIDs := cryptoSourcesFor(code, height)
		reg.Sources = append(reg.Sources, cSrcs...)
		feedID := protocol.OracleCryptoFeedID(code)
		reg.Feeds = append(reg.Feeds, mkFeed(feedID, pb.OracleAssetClass_ORACLE_ASSET_CRYPTO, code, "USDT", cIDs, 3, 300, 200, 1000))

		maxLev := uint64(10)
		mmBps := uint32(500)
		if code == "BTC" || code == "ETH" {
			maxLev = 20
			mmBps = 250
		}
		reg.Markets = append(reg.Markets, &pb.OracleMarket{
			Pair:                  protocol.OraclePerpPair(code),
			Version:               1,
			BaseCode:              code,
			QuoteToken:            assetid.ETHDAI,
			FeedId:                feedID,
			Status:                pb.OracleMarketStatus_ORACLE_MARKET_ACTIVE,
			ActivateHeight:        height,
			Schedule:              Crypto24x7Schedule(),
			MaxLeverage:           maxLev,
			MmRateBps:             mmBps,
			OiCap:                 "",
			InsuranceFloor:        "50000000000000000000000",              
			InsuranceOiBps:        500,                            
			ContractMultiplierNum: "1",
			ContractMultiplierDen: "1",
			UpdatedHeight:         height,
		})
	}

	                                                                                                                                         
	for _, code := range protocol.SeedUSEquityPerpBaseCodes {
		eSrcs, eIDs := usEquitySourcesFor(code, height)
		reg.Sources = append(reg.Sources, eSrcs...)
		feedID := protocol.OracleUSEquityFeedID(code)
		reg.Feeds = append(reg.Feeds, mkFeed(feedID, pb.OracleAssetClass_ORACLE_ASSET_US_EQUITY, code, "USD", eIDs, protocol.OracleMinSources, 300, 200, 1000))
		reg.Markets = append(reg.Markets, PresetUSEquityMarketTemplate(code, height, nil))
	}

	return reg, nil
}
