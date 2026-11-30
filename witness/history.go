package witness

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"dex/keys"
	"dex/pb"
)

                                                                               
                                                                           
type HistorySource struct {
	Height       uint64              `json:"height,omitempty"`
	BlockID      string              `json:"block_id,omitempty"`
	Request      *pb.RechargeRequest `json:"request"`
	Challenge    *pb.ChallengeRecord `json:"challenge,omitempty"`
	Participants map[string]uint32   `json:"participants,omitempty"`
}

type HistoryRow struct {
	Owner          string   `json:"owner"`
	RequestID      string   `json:"request_id"`
	NativeChain    string   `json:"native_chain"`
	NativeTxHash   string   `json:"native_tx_hash"`
	NativeContract string   `json:"native_contract,omitempty"`
	TokenAddress   string   `json:"token_address"`
	Amount         string   `json:"amount"`
	CreateHeight   uint64   `json:"create_height"`
	FinalizeHeight uint64   `json:"finalize_height"`
	Roles          []string `json:"roles"`
	Stage          string   `json:"stage"`
	Mine           string   `json:"mine"`
	DeadlineHeight uint64   `json:"deadline_height"`
	BallotRound    string   `json:"ballot_round,omitempty"`
}

type HistoryFilter struct {
	Owner  string `json:"owner"`
	Role   string `json:"role"`
	Stage  string `json:"stage"`
	Chain  string `json:"chain"`
	Mine   string `json:"mine"`
	Search string `json:"search"`
}

type HistoryCoverage struct {
	Version            int    `json:"version"`
	CompleteFromHeight uint64 `json:"complete_from_height"`
	Partial            bool   `json:"partial"`
	Generation         uint64 `json:"generation"`
}

func HistorySourceKey(id string) string {
	return keys.WitnessHistoryPrefix() + "source/" + hex.EncodeToString([]byte(id))
}
func HistoryMetadataKey() string  { return keys.WitnessHistoryPrefix() + "coverage" }
func historyPart(v string) string { return hex.EncodeToString([]byte(v)) }
func HistoryRowKey(owner, id string) string {
	return keys.WitnessHistoryPrefix() + "row/" + historyPart(owner) + "/" + historyPart(id)
}
func HistoryQueryPrefix(f HistoryFilter) string {
	return fmt.Sprintf("%sindex/%s/%s/%s/%s/%s/", keys.WitnessHistoryPrefix(), historyPart(f.Owner), f.Role, f.Stage, historyPart(f.Chain), f.Mine)
}
func HistoryOrder(r HistoryRow) string {
	return fmt.Sprintf("%020d/%s", ^r.CreateHeight, historyPart(r.RequestID))
}
func HistorySearchPrefix(owner, search string) string {
	return keys.WitnessHistoryPrefix() + "lookup/" + historyPart(owner) + "/" + historyPart(strings.ToLower(search)) + "/"
}

                                                                             
                                                                              
func HistoryIndexKeys(r HistoryRow) []string {
	result := make([]string, 0, 34)
	roles := append([]string{""}, r.Roles...)
	for _, role := range roles {
		for _, stage := range []string{"", r.Stage} {
			for _, chain := range []string{"", r.NativeChain} {
				for _, mine := range []string{"", r.Mine} {
					result = append(result, HistoryQueryPrefix(HistoryFilter{Owner: r.Owner, Role: role, Stage: stage, Chain: chain, Mine: mine})+HistoryOrder(r))
				}
			}
		}
	}
	result = append(result, HistorySearchPrefix(r.Owner, r.RequestID)+HistoryOrder(r))
	if r.NativeTxHash != "" && !strings.EqualFold(r.NativeTxHash, r.RequestID) {
		result = append(result, HistorySearchPrefix(r.Owner, r.NativeTxHash)+HistoryOrder(r))
	}
	sort.Strings(result)
	return result
}

func HistoryMatches(r HistoryRow, f HistoryFilter) bool {
	if r.Owner != f.Owner || f.Stage != "" && r.Stage != f.Stage || f.Chain != "" && r.NativeChain != f.Chain || f.Mine != "" && r.Mine != f.Mine {
		return false
	}
	if f.Role != "" {
		found := false
		for _, role := range r.Roles {
			found = found || role == f.Role
		}
		if !found {
			return false
		}
	}
	return f.Search == "" || strings.EqualFold(f.Search, r.RequestID) || strings.EqualFold(f.Search, r.NativeTxHash)
}

func HistoryRows(src HistorySource) []HistoryRow {
	r, ch := src.Request, src.Challenge
	if r == nil || r.RequestId == "" {
		return nil
	}
	roles := map[string]uint32{}
	add := func(a string, m uint32) {
		if a != "" && m != 0 {
			roles[a] |= m
		}
	}
	for a, m := range src.Participants {
		add(a, m&7)
	}
	for _, a := range r.SelectedWitnesses {
		add(a, 1)
	}
	for _, list := range [][]*pb.WitnessVote{r.Votes, r.OriginalPositions} {
		for _, v := range list {
			if v != nil {
				add(v.WitnessAddress, 1)
			}
		}
	}
	for _, c := range r.CaseCollateral {
		if c != nil {
			add(c.Address, c.RoleMask&7)
		}
	}
	if ch != nil {
		for _, v := range ch.OriginalVotes {
			if v != nil {
				add(v.WitnessAddress, 1)
			}
		}
		for _, v := range ch.OrdinaryVotes {
			if v != nil {
				add(v.WitnessAddress, 2)
			}
		}
		for _, a := range ch.FinalCourt {
			add(a, 4)
		}
		mask := uint32(2)
		if ch.ArbitrationStage == pb.ArbitrationStage_ARBITRATION_FINAL_COURT {
			mask = 4
		}
		for _, a := range ch.Arbitrators {
			add(a, mask)
		}
	}
	stage := "pending"
	switch r.Status {
	case pb.RechargeRequestStatus_RECHARGE_PENDING, pb.RechargeRequestStatus_RECHARGE_VOTING, pb.RechargeRequestStatus_RECHARGE_CONSENSUS_PASS, pb.RechargeRequestStatus_RECHARGE_CONSENSUS_FAIL:
		stage = "witness"
	case pb.RechargeRequestStatus_RECHARGE_CHALLENGE_PERIOD:
		stage = "publicity"
	case pb.RechargeRequestStatus_RECHARGE_CHALLENGED, pb.RechargeRequestStatus_RECHARGE_ARBITRATION:
		stage = "arbitration"
		if ch != nil && ch.ArbitrationStage == pb.ArbitrationStage_ARBITRATION_FINAL_COURT {
			stage = "court"
		}
	case pb.RechargeRequestStatus_RECHARGE_FINALIZED:
		stage = "finalized"
	case pb.RechargeRequestStatus_RECHARGE_REJECTED:
		stage = "rejected"
	case pb.RechargeRequestStatus_RECHARGE_SHELVED:
		stage = "shelved"
	}
	owners := make([]string, 0, len(roles))
	for a := range roles {
		owners = append(owners, a)
	}
	sort.Strings(owners)
	result := make([]HistoryRow, 0, len(owners))
	for _, a := range owners {
		row := HistoryRow{Owner: a, RequestID: r.RequestId, NativeChain: strings.ToLower(r.NativeChain), NativeTxHash: r.NativeTxHash, NativeContract: r.NativeContract, TokenAddress: r.TokenAddress, Amount: r.Amount, CreateHeight: r.CreateHeight, FinalizeHeight: r.FinalizeHeight, Stage: stage, Mine: "waiting", Roles: []string{}}
		for i, name := range []string{"witness", "arbitrator", "court"} {
			if roles[a]&(1<<i) != 0 {
				row.Roles = append(row.Roles, name)
			}
		}
		if stage == "finalized" || stage == "rejected" {
			row.Mine = "closed"
		} else if stage == "witness" {
			row.DeadlineHeight = r.DeadlineHeight
			if r.VoteAcceptUntilHeight > 0 {
				row.DeadlineHeight = r.VoteAcceptUntilHeight
			}
			for _, member := range r.SelectedWitnesses {
				if member == a {
					row.Mine = "todo"
				}
			}
			for _, v := range r.Votes {
				if v != nil && v.WitnessAddress == a && v.Round == r.Round {
					row.Mine = "voted"
				}
			}
		} else if (stage == "arbitration" || stage == "court") && ch != nil {
			row.DeadlineHeight = ch.DeadlineHeight
			row.BallotRound = fmt.Sprint(ch.BallotRound)
			if ch.Status == pb.ChallengeStatus_CHALLENGE_ACTIVE && !ch.Finalized && !ch.Settled {
				for _, member := range ch.Arbitrators {
					if member == a {
						row.Mine = "todo"
					}
				}
			}
			for _, v := range ch.ArbitrationVotes {
				if v != nil && v.WitnessAddress == a && v.BallotRound == ch.BallotRound {
					row.Mine = "voted"
				}
			}
		}
		result = append(result, row)
	}
	return result
}

                                                                                 
func MergeHistoryParticipants(old HistorySource, next *HistorySource) {
	if next.Participants == nil {
		next.Participants = map[string]uint32{}
	}
	for _, r := range HistoryRows(old) {
		for _, role := range r.Roles {
			switch role {
			case "witness":
				next.Participants[r.Owner] |= 1
			case "arbitrator":
				next.Participants[r.Owner] |= 2
			case "court":
				next.Participants[r.Owner] |= 4
			}
		}
	}
}

                                                                             
                                                                               
func HistoryMutations(old, next HistorySource) (map[string][]byte, []string, error) {
	puts := map[string][]byte{}
	deletes := []string{}
	oldKeys := map[string]string{}
	newKeys := map[string]string{}
	for _, r := range HistoryRows(old) {
		rk := HistoryRowKey(r.Owner, r.RequestID)
		oldKeys[rk] = ""
		for _, k := range HistoryIndexKeys(r) {
			oldKeys[k] = rk
		}
	}
	for _, r := range HistoryRows(next) {
		rk := HistoryRowKey(r.Owner, r.RequestID)
		raw, err := json.Marshal(r)
		if err != nil {
			return nil, nil, err
		}
		puts[rk] = raw
		newKeys[rk] = ""
		for _, k := range HistoryIndexKeys(r) {
			newKeys[k] = rk
			if oldKeys[k] != rk {
				puts[k] = []byte(rk)
			}
		}
	}
	for k := range oldKeys {
		if _, ok := newKeys[k]; !ok {
			deletes = append(deletes, k)
		}
	}
	if next.Request != nil {
		raw, err := json.Marshal(next)
		if err != nil {
			return nil, nil, err
		}
		puts[HistorySourceKey(next.Request.RequestId)] = raw
	}
	sort.Strings(deletes)
	return puts, deletes, nil
}
