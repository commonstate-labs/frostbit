package keys

import "strings"

                                                                     
                                                                             
                                                                            
                                          
type StorageClass int

const (
	StorageRuntime StorageClass = iota
	StorageQuery
	StorageArchive
)

func (c StorageClass) String() string {
	switch c {
	case StorageRuntime:
		return "runtime"
	case StorageQuery:
		return "query"
	case StorageArchive:
		return "archive"
	default:
		return "runtime"
	}
}

type storageClassRule struct {
	prefix string
	class  StorageClass
}

type storageClassLookupIndex struct {
	verPfx       string
	v1Buckets    [256][]storageClassRule
	otherBuckets [256][]storageClassRule
	shortRules   []storageClassRule
}

var (
	storageQueryPrefixes = []string{
		withVer("query_prune_manifest_h_"),
		withVer("trade_"),
		withVer("future_trade_"),
		withVer("trading_fee_"),
		withVer("referral_rebate_record_"),
		withVer("referral_invitee_"),
		withVer("recharge_query_recent_"),
		withVer("recharge_reward_owner_"),
		withVer("witness_assigned_query_"),
		withVer("witness_history_v1_"),
		withVer("frost_withdraw_query_"),
		withVer("user_act_"),
		withVer("spot_acc_order_"),
		withVer("future_acc_order_"),
		withVer("future_pos_history_"),
		withVer("vm_tx_error_"),
		withVer("vm_tx_height_"),
		withVer("vm_tx_fee_"),
		withVer("vmtx_fbbal_"),
		withVer("transfer_history_"),
		withVer("block_reward_"),
		withVer("frost_planning_log_"),
		withVer("oracle_hist_rnd_"),
		withVer("buyback_hist_"),
	}
	storageArchivePrefixes = []string{
		withVer("archive_recharge_request_"),
		withVer("archive_witness_vote_"),
		withVer("archive_challenge_"),
		withVer("archive_challengecontrib_"),
		withVer("archive_frost_withdraw_"),
		withVer("archive_frost_withdrawref_"),
		withVer("archive_frost_done_withdraw_"),
		withVer("archive_frost_job_"),
		withVer("archive_frost_signed_pkg_"),
		withVer("archive_frost_migration_"),
		withVer("archive_frost_artifact_"),
		withVer("archive_frost_artifact_h_"),
		withVer("archive_gov_prop_"),
		withVer("archive_gov_vote_"),
		withVer("blockdata_"),
		withVer("height_"),
		withVer("blockid_"),
		withVer("latest_block_height"),
		withVer("txraw_"),
	}
	storageClassIdx storageClassLookupIndex
)

func init() {
	verPfx := withVer("")
	idx := storageClassLookupIndex{verPfx: verPfx}
	add := func(prefixes []string, class StorageClass) {
		for _, p := range prefixes {
			rule := storageClassRule{prefix: p, class: class}
			if verPfx != "" && strings.HasPrefix(p, verPfx) && len(p) > len(verPfx) {
				b := p[len(verPfx)]
				idx.v1Buckets[b] = append(idx.v1Buckets[b], rule)
				continue
			}
			if len(p) > 0 && (verPfx == "" || !strings.HasPrefix(verPfx, p)) {
				idx.otherBuckets[p[0]] = append(idx.otherBuckets[p[0]], rule)
				continue
			}
			idx.shortRules = append(idx.shortRules, rule)
		}
	}
	                                                                             
	add(storageQueryPrefixes, StorageQuery)
	add(storageArchivePrefixes, StorageArchive)
	storageClassIdx = idx
}

                                                                         
                                                          
func StorageClassForKey(key string) StorageClass {
	if len(storageClassIdx.shortRules) > 0 {
		return storageClassForKeyLinear(key)
	}
	verPfx := storageClassIdx.verPfx
	if verPfx != "" && strings.HasPrefix(key, verPfx) {
		if len(key) > len(verPfx) {
			for _, r := range storageClassIdx.v1Buckets[key[len(verPfx)]] {
				if strings.HasPrefix(key, r.prefix) {
					return r.class
				}
			}
		}
		return StorageRuntime
	}
	if len(key) > 0 {
		for _, r := range storageClassIdx.otherBuckets[key[0]] {
			if strings.HasPrefix(key, r.prefix) {
				return r.class
			}
		}
	}
	return StorageRuntime
}

func storageClassForKeyLinear(key string) StorageClass {
	for _, p := range storageQueryPrefixes {
		if strings.HasPrefix(key, p) {
			return StorageQuery
		}
	}
	for _, p := range storageArchivePrefixes {
		if strings.HasPrefix(key, p) {
			return StorageArchive
		}
	}
	return StorageRuntime
}

                                                                          
                                                                            
                                                                
func IsPrunableQueryHistoryKey(key string) bool {
	switch {
	case strings.HasPrefix(key, pfxUserAct),
		strings.HasPrefix(key, pfxRechargeRewardOwner),
		strings.HasPrefix(key, pfxTrade),
		strings.HasPrefix(key, pfxFutureTrade),
		strings.HasPrefix(key, pfxFuturePositionHistory),
		strings.HasPrefix(key, pfxTradingFee),
		strings.HasPrefix(key, pfxReferralRebateRecord),
		strings.HasPrefix(key, pfxOracleRoundHistory),
		strings.HasPrefix(key, pfxBuybackHistory):
		return true
	case strings.HasPrefix(key, pfxFrostWithdrawQuery):
		                                                                       
		                                                 
		return !strings.HasSuffix(key, "|kind:active")
	case strings.HasPrefix(key, pfxRechargeQuery):
		return strings.Contains(key, "|kind:terminal|")
	case strings.HasPrefix(key, pfxSpotAccountOrder),
		strings.HasPrefix(key, pfxFutureAccountOrder):
		return strings.Contains(key, "|status:") && !strings.Contains(key, "|status:open|")
	default:
		return false
	}
}

                                                                               
                                                                               
                                                                      
func PrunableArchiveHistoryPrefix(key string) string {
	for _, prefix := range []string{pfxArchiveRechargeRequest, pfxArchiveWitnessVote, pfxArchiveChallenge, pfxArchiveChallengeContrib} {
		if strings.HasPrefix(key, prefix) {
			return prefix
		}
	}
	return ""
}

func hasAnyPrefix(key string, prefixes ...string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}
