package queryevents

                                                                           
                                                                            
                                                           
const MinerEarningsKey = "explorer_miner_earnings_v1"
const MinerEarningsVersion uint32 = 1

const (
	MinerRewardBlockProposer = "BLOCK_PROPOSER"
	MinerRewardBlockActive   = "BLOCK_ACTIVE"
	MinerRewardSpotFee       = "SPOT_FEE"
)

                                                                              
                                                                             
                                                                        
type MinerReward struct {
	Miner         string `json:"miner"`
	RewardAddress string `json:"reward_address"`
	AssetID       string `json:"asset_id"`
	Kind          string `json:"kind"`
	Amount        string `json:"amount"`
}

type MinerEarningsProjection struct {
	Version  uint32        `json:"version"`
	Height   uint64        `json:"height"`
	BlockID  string        `json:"block_id"`
	Proposer string        `json:"proposer"`
	Rewards  []MinerReward `json:"rewards"`
}
