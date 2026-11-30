package vm

import (
	"dex/keys"
	"fmt"
	"math/big"
	"sort"
)

                                                                         
                                                                      
type spotOrderFees struct {
	baseToken, quoteToken string
	base, quote           big.Int
	takerFillFees         []string
	makerFillRebates      []string
	minerFillFees         []string
}

type spotFeeTotals map[string]*big.Int

func (totals *spotFeeTotals) add(token string, amount *big.Int) {
	if amount.Sign() == 0 {
		return
	}
	if *totals == nil {
		*totals = make(spotFeeTotals)
	}
	if total := (*totals)[token]; total != nil {
		                                                              
		                                                                   
		total.Add(total, amount)
		return
	}
	(*totals)[token] = new(big.Int).Set(amount)
}

func (totals spotFeeTotals) pay(sv StateView, rewardAddress, proposer string, height uint64) error {
	tokens := make([]string, 0, len(totals))
	for token := range totals {
		tokens = append(tokens, token)
	}
	sort.Strings(tokens)
	readKeys := make([]string, 0, len(tokens)+1)
	readKeys = append(readKeys, keys.KeyAccount(rewardAddress))
	for _, token := range tokens {
		readKeys = append(readKeys, keys.KeyBalance(rewardAddress, token))
	}
	if _, err := getStateMany(sv, readKeys); err != nil {
		return fmt.Errorf("load spot trading fee reward account: %w", err)
	}
	if err := ensureAccountExists(sv, rewardAddress); err != nil {
		return fmt.Errorf("ensure spot trading fee reward account: %w", err)
	}
	ledger := NewLedger(sv)
	for _, token := range tokens {
		amount := totals[token]
		if err := addBalance(sv, rewardAddress, token, amount); err != nil {
			return fmt.Errorf("credit spot trading fees for %s: %w", token, err)
		}
		if err := ledger.Post(LedgerEntry{
			Account: rewardAddress, Token: token, Amount: amount.String(),
			From: BucketFeePool, To: BucketAvailable, Reason: "spot_trade_fee_reward",
			Height: height, Ref: proposer,
		}); err != nil {
			return fmt.Errorf("record spot trading fee reward for %s: %w", token, err)
		}
	}
	return nil
}
