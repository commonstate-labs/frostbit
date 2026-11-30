package vm

import (
	"dex/keys"
	"dex/pb"
	"dex/witness"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"google.golang.org/protobuf/proto"
)

                                                                              
                                                                        
                                                                            
func witnessHistoryDiff(sv StateView, diff []WriteOp, height uint64, blockID string) ([]WriteOp, error) {
	ids := map[string]bool{}
	for _, op := range diff {
		if op.Del {
			continue
		}
		switch {
		case strings.HasPrefix(op.Key, keys.KeyRechargeRequestPrefix()), strings.HasPrefix(op.Key, keys.KeyArchiveRechargeRequest("")):
			var r pb.RechargeRequest
			if err := proto.Unmarshal(op.Value, &r); err != nil {
				return nil, err
			}
			if r.RequestId != "" {
				ids[r.RequestId] = true
			}
		case strings.HasPrefix(op.Key, keys.KeyChallengeRecordPrefix()), strings.HasPrefix(op.Key, keys.KeyArchiveChallengeRecord("")):
			var c pb.ChallengeRecord
			if err := proto.Unmarshal(op.Value, &c); err != nil {
				return nil, err
			}
			if c.RequestId != "" {
				ids[c.RequestId] = true
			}
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	ordered := make([]string, 0, len(ids))
	for id := range ids {
		ordered = append(ordered, id)
	}
	sort.Strings(ordered)
	reads := make([]string, 0, len(ids)*3)
	for _, id := range ordered {
		reads = append(reads, keys.KeyRechargeRequest(id), keys.KeyArchiveRechargeRequest(id))
	}
	sort.Strings(reads)
	values, err := frostStateGetMany(sv, reads)
	if err != nil {
		return nil, err
	}
	sources := make(map[string]witness.HistorySource, len(ids))
	challengeKeys := map[string]bool{}
	for _, id := range ordered {
		var r pb.RechargeRequest
		raw := values[keys.KeyRechargeRequest(id)]
		if len(raw) > 0 {
			if err := proto.Unmarshal(raw, &r); err != nil {
				return nil, err
			}
		}
		if r.RequestId == "" || rechargeRequestTerminal(r.Status) {
			if archived := values[keys.KeyArchiveRechargeRequest(id)]; len(archived) > 0 {
				if err := proto.Unmarshal(archived, &r); err != nil {
					return nil, err
				}
			}
		}
		if r.RequestId == "" {
			continue
		}
		if r.RequestId != id {
			return nil, fmt.Errorf("witness history request identity mismatch")
		}
		sources[id] = witness.HistorySource{Request: &r, Height: height, BlockID: blockID}
		if r.ChallengeId != "" {
			challengeKeys[keys.KeyChallengeRecord(r.ChallengeId)] = true
			challengeKeys[keys.KeyArchiveChallengeRecord(r.ChallengeId)] = true
		}
	}
	reads = reads[:0]
	for k := range challengeKeys {
		reads = append(reads, k)
	}
	sort.Strings(reads)
	challenges, err := frostStateGetMany(sv, reads)
	if err != nil {
		return nil, err
	}
	result := []WriteOp{}
	for _, id := range ordered {
		s, ok := sources[id]
		if !ok {
			continue
		}
		if cid := s.Request.ChallengeId; cid != "" {
			var c pb.ChallengeRecord
			raw := challenges[keys.KeyChallengeRecord(cid)]
			if len(raw) > 0 {
				if err := proto.Unmarshal(raw, &c); err != nil {
					return nil, err
				}
			}
			if c.ChallengeId == "" || c.Finalized || c.Status == pb.ChallengeStatus_CHALLENGE_FINALIZED {
				if raw = challenges[keys.KeyArchiveChallengeRecord(cid)]; len(raw) > 0 {
					if err := proto.Unmarshal(raw, &c); err != nil {
						return nil, err
					}
				}
			}
			if c.ChallengeId != "" {
				if c.RequestId != id || c.ChallengeId != cid {
					return nil, fmt.Errorf("witness history challenge identity mismatch")
				}
				s.Challenge = &c
			}
		}
		raw, err := json.Marshal(s)
		if err != nil {
			return nil, err
		}
		result = append(result, WriteOp{Key: witness.HistorySourceKey(id), Value: raw, Category: "witness_history"})
	}
	return result, nil
}
