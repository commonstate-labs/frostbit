package vm

import (
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
)

type govDueKeyItem struct {
	key        string
	dueHeight  uint64
	proposalID uint64
}

func parseGovDueKey(key, prefix string) (uint64, uint64, bool) {
	if !strings.HasPrefix(key, prefix) {
		return 0, 0, false
	}
	rest := strings.TrimPrefix(key, prefix)
	parts := strings.Split(rest, "_")
	if len(parts) != 2 {
		return 0, 0, false
	}
	h, err1 := strconv.ParseUint(parts[0], 10, 64)
	id, err2 := strconv.ParseUint(parts[1], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return h, id, true
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && (s[n]&0xC0) == 0x80 {
		n--
	}
	return s[:n]
}

                                                                            
                                                                       
                                                                                                                          
                                                                              
                                                                                  
func processGovBlockStartHook(sv StateView, height uint64) error {
	chainID := networkChainIDFromView(sv)
	if height == 0 || !protocol.GovActive(chainID, height) {
		return nil
	}
	rawMeta, exists, err := sv.Get(keys.KeyGovMeta())
	if err != nil {
		return fmt.Errorf("read gov meta: %w", err)
	}
	if !exists || len(rawMeta) == 0 {
		return nil
	}
	var meta pb.GovMeta
	if err := proto.Unmarshal(rawMeta, &meta); err != nil {
		return fmt.Errorf("decode gov meta: %w", err)
	}
	execDue := meta.LockedExecCount > 0 && meta.EarliestExecHeight > 0 && meta.EarliestExecHeight <= height
	voteExpired := meta.ActiveVotingCount > 0 && meta.EarliestVotingEndHeight > 0 && meta.EarliestVotingEndHeight < height
	if !execDue && !voteExpired {
		return nil
	}

	if execDue {
		if err := executeDueGovProposals(sv, chainID, height); err != nil {
			return err
		}
	}
	if voteExpired {
		if err := expireOverdueGovProposals(sv, height); err != nil {
			return err
		}
	}
	if err := recomputeGovMetaCounters(sv, &meta); err != nil {
		return err
	}
	return saveGovMeta(sv, &meta)
}

func executeDueGovProposals(sv StateView, chainID, height uint64) error {
	prefix := keys.KeyGovExecDuePrefix()
	kvs, err := sv.Scan(prefix)
	if err != nil {
		return fmt.Errorf("scan gov exec due: %w", err)
	}
	due := make([]govDueKeyItem, 0, len(kvs))
	for k := range kvs {
		h, id, ok := parseGovDueKey(k, prefix)
		if !ok {
			sv.Del(k)
			continue
		}
		if h <= height {
			due = append(due, govDueKeyItem{key: k, dueHeight: h, proposalID: id})
		}
	}
	sort.Slice(due, func(i, j int) bool {
		if due[i].dueHeight != due[j].dueHeight {
			return due[i].dueHeight < due[j].dueHeight
		}
		return due[i].proposalID < due[j].proposalID
	})

	for _, item := range due {
		propRaw, exists, err := sv.Get(keys.KeyGovProposal(item.proposalID))
		if err != nil {
			return fmt.Errorf("read locked proposal %d: %w", item.proposalID, err)
		}
		if !exists || len(propRaw) == 0 {
			sv.Del(item.key)
			continue
		}
		var prop pb.GovProposal
		if err := proto.Unmarshal(propRaw, &prop); err != nil {
			return fmt.Errorf("decode locked proposal %d: %w", item.proposalID, err)
		}
		if prop.Status != pb.GovProposalStatus_GOV_PROPOSAL_LOCKED {
			sv.Del(item.key)
			continue
		}

		if applyErr := applyGovProposalParams(sv, chainID, height, &prop); applyErr != nil {
			prop.Status = pb.GovProposalStatus_GOV_PROPOSAL_EXECUTION_FAILED
			prop.FinalizedHeight = height
			prop.StatusReason = truncateUTF8Bytes(applyErr.Error(), protocol.GovMaxStatusReasonBytes)
		} else {
			prop.Status = pb.GovProposalStatus_GOV_PROPOSAL_EXECUTED
			prop.FinalizedHeight = height
			prop.StatusReason = ""
		}

		archivedBytes, err := proto.Marshal(&prop)
		if err != nil {
			return err
		}
		sv.Set(keys.KeyArchiveGovProposal(prop.ProposalId), archivedBytes)
		sv.Del(keys.KeyGovProposal(prop.ProposalId))
		sv.Del(item.key)
	}
	return nil
}

func applyGovProposalParams(sv StateView, chainID, height uint64, prop *pb.GovProposal) error {
	snap := sv.Snapshot()
	if len(prop.Changes) > 0 {
		gp, err := loadGovParamsProto(sv)
		if err != nil {
			return err
		}
		currentOverrides, err := pbChangesToKV(gp.Entries)
		if err != nil {
			return err
		}
		oldEff, err := protocol.ApplyGovOverrides(chainID, height, currentOverrides)
		if err != nil {
			return err
		}
		changes, err := pbChangesToKV(prop.Changes)
		if err != nil {
			return err
		}
		newEff, mergedOverrides, err := protocol.MergeAndValidateGovParams(chainID, height, currentOverrides, changes)
		if err != nil {
			return err
		}

		                                                                                   
		if newEff.RentPerBlockRaw != oldEff.RentPerBlockRaw {
			if err := appendGovRentRatePoint(gp, height, oldEff.RentPerBlockRaw, newEff.RentPerBlockRaw); err != nil {
				return err
			}
		}

		gp.Entries = kvToPBChanges(mergedOverrides)
		gp.Version++
		gp.LastUpdatedHeight = height
		gp.LastProposalId = prop.ProposalId
		rawGP, err := proto.Marshal(gp)
		if err != nil {
			return err
		}
		sv.Set(keys.KeyGovParams(), rawGP)

		                                                                            
		if newEff.FutureDefaultMaintenanceMarginRateBPS != oldEff.FutureDefaultMaintenanceMarginRateBPS ||
			newEff.FutureFundingIntervalBlocks != oldEff.FutureFundingIntervalBlocks {
			if err := applyGovFutureRiskLinkage(sv, height, oldEff, newEff); err != nil {
				_ = sv.Revert(snap)
				return err
			}
		}
		                                                                                                                     
		if newEff.BTCWithdrawFeeRateSatPerVB != oldEff.BTCWithdrawFeeRateSatPerVB {
			if err := syncGovBTCVaultFeeRate(sv, newEff.BTCWithdrawFeeRateSatPerVB); err != nil {
				_ = sv.Revert(snap)
				return err
			}
		}
	}
	if len(prop.OracleActions) > 0 {
		if err := applyGovOracleActionsHook(sv, chainID, height, prop.OracleActions); err != nil {
			_ = sv.Revert(snap)
			return err
		}
	}
	return nil
}

func appendGovRentRatePoint(gp *pb.GovParams, height, oldRate, newRate uint64) error {
	if len(gp.RentRateSchedule) == 0 {
		gp.RentRateSchedule = append(gp.RentRateSchedule, &pb.GovRentRatePoint{
			EffectiveHeight: 0,
			RatePerBlock:    strconv.FormatUint(oldRate, 10),
			CumulativeRent:  "0",
		})
	}
	last := gp.RentRateSchedule[len(gp.RentRateSchedule)-1]
	if height < last.EffectiveHeight {
		return fmt.Errorf("gov rent schedule height regression %d < %d", height, last.EffectiveHeight)
	}
	if height == last.EffectiveHeight {
		                                                                                                               
		last.RatePerBlock = strconv.FormatUint(newRate, 10)
		return nil
	}
	lastRate, err := parseBigIntOrZero(last.RatePerBlock)
	if err != nil {
		return err
	}
	lastCum, err := parseBigIntOrZero(last.CumulativeRent)
	if err != nil {
		return err
	}
	deltaBlocks := new(big.Int).SetUint64(height - last.EffectiveHeight)
	nextCum := new(big.Int).Add(lastCum, new(big.Int).Mul(deltaBlocks, lastRate)) // safe-math-ok: 租金费率分段累计积分（非负块差乘以费率），不写账户余额。
	gp.RentRateSchedule = append(gp.RentRateSchedule, &pb.GovRentRatePoint{
		EffectiveHeight: height,
		RatePerBlock:    strconv.FormatUint(newRate, 10),
		CumulativeRent:  nextCum.String(),
	})
	return nil
}

func applyGovFutureRiskLinkage(sv StateView, height uint64, oldEff, newEff protocol.EffectiveGovParams) error {
	pfx := keys.KeyFutureMarketConfigPrefix()
	kvs, err := sv.Scan(pfx)
	if err != nil {
		return fmt.Errorf("scan future markets for gov linkage: %w", err)
	}
	pairs := make([]string, 0, len(kvs))
	for k := range kvs {
		if strings.HasPrefix(k, pfx) {
			pair := strings.TrimPrefix(k, pfx)
			if pair != "" {
				pairs = append(pairs, pair)
			}
		}
	}
	sort.Strings(pairs)
	mmChanged := newEff.FutureDefaultMaintenanceMarginRateBPS != oldEff.FutureDefaultMaintenanceMarginRateBPS
	fundingChanged := newEff.FutureFundingIntervalBlocks != oldEff.FutureFundingIntervalBlocks
	for _, pair := range pairs {
		if mmChanged {
			sv.Del(keys.KeyFutureLiqIndexBackfillDone(pair))
			scheduleFutureLiqDue(sv, pair, height)
		}
		if fundingChanged {
			lastH := futureFundingLastHeight(sv, pair)
			if lastH > 0 {
				oldDue := lastH + oldEff.FutureFundingIntervalBlocks
				newDue := lastH + newEff.FutureFundingIntervalBlocks
				if newDue < height {
					newDue = height
				}
				if oldDue != newDue {
					sv.Del(keys.KeyFutureFundingDue(oldDue, pair))
					scheduleFutureFundingDue(sv, pair, newDue)
				}
			}
		}
	}
	return nil
}

func syncGovBTCVaultFeeRate(sv StateView, feeRate uint64) error {
	cfgKey := keys.KeyFrostVaultConfig("btc", 0)
	raw, exists, err := sv.Get(cfgKey)
	if err != nil || !exists || len(raw) == 0 {
		return err
	}
	var cfg pb.FrostVaultConfig
	if err := proto.Unmarshal(raw, &cfg); err != nil {
		return fmt.Errorf("decode btc vault config: %w", err)
	}
	cfg.BtcFeeSatsPerVbyte = feeRate
	updated, err := proto.Marshal(&cfg)
	if err != nil {
		return err
	}
	sv.Set(cfgKey, updated)
	return nil
}

func expireOverdueGovProposals(sv StateView, height uint64) error {
	prefix := keys.KeyGovVotingDuePrefix()
	kvs, err := sv.Scan(prefix)
	if err != nil {
		return fmt.Errorf("scan gov voting due: %w", err)
	}
	overdue := make([]govDueKeyItem, 0, len(kvs))
	for k := range kvs {
		h, id, ok := parseGovDueKey(k, prefix)
		if !ok {
			sv.Del(k)
			continue
		}
		if h < height {
			overdue = append(overdue, govDueKeyItem{key: k, dueHeight: h, proposalID: id})
		}
	}
	sort.Slice(overdue, func(i, j int) bool {
		if overdue[i].dueHeight != overdue[j].dueHeight {
			return overdue[i].dueHeight < overdue[j].dueHeight
		}
		return overdue[i].proposalID < overdue[j].proposalID
	})

	for _, item := range overdue {
		propRaw, exists, err := sv.Get(keys.KeyGovProposal(item.proposalID))
		if err != nil {
			return fmt.Errorf("read overdue proposal %d: %w", item.proposalID, err)
		}
		if !exists || len(propRaw) == 0 {
			sv.Del(item.key)
			continue
		}
		var prop pb.GovProposal
		if err := proto.Unmarshal(propRaw, &prop); err != nil {
			return fmt.Errorf("decode overdue proposal %d: %w", item.proposalID, err)
		}
		if prop.Status != pb.GovProposalStatus_GOV_PROPOSAL_VOTING {
			sv.Del(item.key)
			continue
		}
		prop.Status = pb.GovProposalStatus_GOV_PROPOSAL_EXPIRED
		prop.FinalizedHeight = height
		prop.StatusReason = "voting window expired"
		archivedBytes, err := proto.Marshal(&prop)
		if err != nil {
			return err
		}
		sv.Set(keys.KeyArchiveGovProposal(prop.ProposalId), archivedBytes)
		sv.Del(keys.KeyGovProposal(prop.ProposalId))
		sv.Del(keys.KeyGovSnapshot(prop.ProposalId))
		sv.Del(keys.KeyGovVoteBitmap(prop.ProposalId))
		sv.Del(item.key)
	}
	return nil
}
