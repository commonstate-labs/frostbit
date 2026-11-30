package vm

import (
	"fmt"
	"math/big"
	"sort"

	"dex/keys"
	"dex/pb"
	"dex/queryevents"
)

                                                                              
                                                                              
                                                                           
func newMinerEarningsProjection(block *pb.Block, enabled bool) *queryevents.MinerEarningsProjection {
	if !enabled {
		return nil
	}
	return &queryevents.MinerEarningsProjection{
		Version: queryevents.MinerEarningsVersion, Height: block.Header.Height,
		BlockID: block.BlockHash, Proposer: keys.MinerAddress(block.Header.Miner),
		Rewards: make([]queryevents.MinerReward, 0),
	}
}

func recordMinerReward(projection *queryevents.MinerEarningsProjection, miner, recipient, asset, kind string, amount *big.Int) {
	if projection == nil || amount == nil || amount.Sign() <= 0 {
		return
	}
	projection.Rewards = append(projection.Rewards, queryevents.MinerReward{
		Miner: miner, RewardAddress: recipient, AssetID: asset, Kind: kind, Amount: amount.String(),
	})
}

                                                                             
                                                                             
                                                                             
func canonicalizeMinerEarnings(projection *queryevents.MinerEarningsProjection) error {
	if projection == nil {
		return nil
	}
	less := func(a, b queryevents.MinerReward) bool {
		if a.Miner != b.Miner {
			return a.Miner < b.Miner
		}
		if a.AssetID != b.AssetID {
			return a.AssetID < b.AssetID
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.RewardAddress < b.RewardAddress
	}
	sort.Slice(projection.Rewards, func(i, j int) bool { return less(projection.Rewards[i], projection.Rewards[j]) })
	count := 0
	for _, reward := range projection.Rewards {
		if count > 0 {
			previous := &projection.Rewards[count-1]
			if !less(*previous, reward) && !less(reward, *previous) {
				left, ok := new(big.Int).SetString(previous.Amount, 10)
				right, rightOK := new(big.Int).SetString(reward.Amount, 10)
				if !ok || !rightOK || left.Sign() <= 0 || right.Sign() <= 0 {
					return fmt.Errorf("invalid captured miner reward amount")
				}
				previous.Amount = left.Add(left, right).String()
				continue
			}
		}
		projection.Rewards[count] = reward
		count++
	}
	projection.Rewards = projection.Rewards[:count]
	return nil
}
