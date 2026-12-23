package protocol

import (
	"math/big"

	"dex/assetid"
	"dex/pb"
)

const (
	                                                                                                                 
	BuybackPoolAccount = "__fb_buyback_pool__"

	                                     
	OracleMaxWasmBytes           = 65536          
	OracleMaxParseSpecBytes      = 2048
	OracleMaxQuotesPerReport     = 128
	OracleMinSources             = 2
	OracleMaxSourcesPerFeed      = 32
	OracleMaxAllowedHosts        = 16
	OracleMaxEndpointsPerSource  = 16
	OracleMaxHolidaysPerSchedule = 64
	OracleMaxWindowsPerSchedule  = 16
	OracleClosedBookDepthLevels  = 16
	OracleRoundRetainRounds      = 2

	                                                                 
	MaxOpenFuturePositionsPerMarket uint64 = 100
	MaxLazyCancelPerFutureMatch            = 64
	MaxGovOracleFutureBlocks        uint64 = 10_000_000                                                                

	                                             
	ProductionOracleRoundIntervalBlocks uint64 = 1                                                                     
	Local20OracleRoundIntervalBlocks    uint64 = 2                          
	ProductionBuybackIntervalBlocks     uint64 = 60           
	Local20BuybackIntervalBlocks        uint64 = 10

	                              
	OracleBuiltinModuleJSONQuoteV1 = "mod_json_quote_v1"
)

var (
	                                                                                                                            
	OracleWAD = new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)

	                                                                                                               
	SeedCryptoPerpBaseCodes = []string{
		"BTC", "ETH", "BNB", "XRP", "SOL",
		"TRX", "HYPE", "ZEC", "DOGE", "LINK",
		"ADA", "XLM", "BCH", "LTC", "NEAR",
		"AVAX", "UNI", "SUI", "DOT", "AAVE",
	}
	                                                                                                                           
	SeedMetalPerpBaseCodes = []string{}
	                                                                                                                                               
	SeedUSEquityPerpBaseCodes = []string{
		"ANT", "NVDA", "AVGO", "AMD", "MU",
		"TSM", "ARM", "PLTR", "CRWV", "SMCI",
		"AAPL", "TSLA", "SPCX",
	}
)

                                                                                          
func OraclePerpPair(baseCode string) string { return baseCode + "_" + assetid.ETHDAI }

                                                              
func OracleCryptoFeedID(baseCode string) string { return "CRYPTO_" + baseCode + "_USDT" }

                                                                    
func OracleMetalFeedID(baseCode string) string { return "METAL_" + baseCode + "_USD" }

                                                        
func OracleUSEquityFeedID(baseCode string) string { return "USEQ_" + baseCode + "_USD" }

                                                                                                                                   
func OracleRoundForHeight(height, interval uint64) uint64 {
	if interval == 0 {
		return 0
	}
	return height / interval
}

                                                                                                                        
                                                                                                                                                  
func IsOracleRoundSettlementHeight(height, interval uint64) bool {
	return interval > 0 && height%interval == interval-1
}

                                                                                                                                             
func IsHighRiskGovOracleAction(kind pb.GovOracleActionKind) bool {
	switch kind {
	case pb.GovOracleActionKind_GOV_ORACLE_UPDATE_MARKET_SAFE,
		pb.GovOracleActionKind_GOV_ORACLE_EMERGENCY_HALT:
		return false
	default:
		return true
	}
}
