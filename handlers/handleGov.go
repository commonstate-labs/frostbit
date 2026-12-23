package handlers

import (
	"crypto/sha256"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
)

type govParamChangeJSON struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type govRentRatePointJSON struct {
	EffectiveHeight uint64 `json:"effective_height"`
	RatePerBlock    string `json:"rate_per_block"`
	CumulativeRent  string `json:"cumulative_rent"`
}

type govParamsResponse struct {
	ChainID              uint64                 `json:"chain_id"`
	Height               uint64                 `json:"height"`
	Active               bool                   `json:"active"`
	ActivationHeight     uint64                 `json:"activation_height"`
	VotingWindowBlocks   uint64                 `json:"voting_window_blocks"`
	ExecutionDelayBlocks uint64                 `json:"execution_delay_blocks"`
	Version              uint64                 `json:"version"`
	LastUpdatedHeight    uint64                 `json:"last_updated_height"`
	LastProposalID       uint64                 `json:"last_proposal_id"`
	Params               map[string]string      `json:"params"`
	Overrides            []govParamChangeJSON   `json:"overrides"`
	RentRateSchedule     []govRentRatePointJSON `json:"rent_rate_schedule"`
}

type govProposalJSON struct {
	ProposalID         uint64               `json:"proposal_id"`
	Proposer           string               `json:"proposer"`
	Title              string               `json:"title"`
	Description        string               `json:"description,omitempty"`
	Changes            []govParamChangeJSON `json:"changes"`
	OracleActions      []*pb.GovOracleAction `json:"oracle_actions,omitempty"`
	WasmSHA256         string                `json:"wasm_sha256,omitempty"`
	WasmSize           int                   `json:"wasm_size,omitempty"`
	ExecDelayBlocks    uint64                `json:"exec_delay_blocks,omitempty"`
	Status             string               `json:"status"`
	CreateHeight       uint64               `json:"create_height"`
	VotingEndHeight    uint64               `json:"voting_end_height"`
	LockHeight         uint64               `json:"lock_height,omitempty"`
	ExecuteHeight      uint64               `json:"execute_height,omitempty"`
	FinalizedHeight    uint64               `json:"finalized_height,omitempty"`
	TotalMaturedStake  string               `json:"total_matured_stake"`
	YesStake           string               `json:"yes_stake"`
	NoStake            string               `json:"no_stake"`
	SnapshotVoterCount uint32               `json:"snapshot_voter_count"`
	YesVoterCount      uint32               `json:"yes_voter_count"`
	NoVoterCount       uint32               `json:"no_voter_count"`
	StatusReason       string               `json:"status_reason,omitempty"`
}

type govVoteJSON struct {
	ProposalID   uint64 `json:"proposal_id"`
	Voter        string `json:"voter"`
	Option       string `json:"option"`
	MaturedStake string `json:"matured_stake"`
	VoteHeight   uint64 `json:"vote_height"`
	TxID         string `json:"tx_id"`
}

func govStatusLabel(st pb.GovProposalStatus) string {
	switch st {
	case pb.GovProposalStatus_GOV_PROPOSAL_VOTING:
		return "voting"
	case pb.GovProposalStatus_GOV_PROPOSAL_LOCKED:
		return "locked"
	case pb.GovProposalStatus_GOV_PROPOSAL_EXECUTED:
		return "executed"
	case pb.GovProposalStatus_GOV_PROPOSAL_REJECTED:
		return "rejected"
	case pb.GovProposalStatus_GOV_PROPOSAL_EXPIRED:
		return "expired"
	case pb.GovProposalStatus_GOV_PROPOSAL_EXECUTION_FAILED:
		return "execution_failed"
	default:
		return "unspecified"
	}
}

func govOptionLabel(opt pb.GovVoteOption) string {
	switch opt {
	case pb.GovVoteOption_GOV_VOTE_YES:
		return "yes"
	case pb.GovVoteOption_GOV_VOTE_NO:
		return "no"
	default:
		return "unspecified"
	}
}

func proposalToJSON(p *pb.GovProposal, includeWasm bool) govProposalJSON {
	changes := make([]govParamChangeJSON, 0, len(p.Changes))
	for _, ch := range p.Changes {
		if ch != nil {
			changes = append(changes, govParamChangeJSON{Key: ch.Key, Value: ch.Value})
		}
	}
	actions := p.OracleActions
	var wasmSHA256 string
	var wasmSize int
	clonedActions := false
	for i, act := range p.OracleActions {
		if act == nil || act.Module == nil {
			continue
		}
		m := act.Module
		sum := m.Sha256
		if len(sum) == 0 && len(m.WasmBytecode) > 0 {
			h := sha256.Sum256(m.WasmBytecode)
			sum = h[:]
		}
		if wasmSHA256 == "" && len(sum) > 0 {
			wasmSHA256 = hex.EncodeToString(sum)
		}
		wasmSize += len(m.WasmBytecode)
		if !includeWasm {
			if !clonedActions {
				actions = append([]*pb.GovOracleAction(nil), p.OracleActions...)
				clonedActions = true
			}
			actCopy := proto.Clone(act).(*pb.GovOracleAction)
			actCopy.Module.Sha256 = sum
			actCopy.Module.WasmBytecode = nil
			actions[i] = actCopy
		}
	}
	return govProposalJSON{
		ProposalID:         p.ProposalId,
		Proposer:           p.Proposer,
		Title:              p.Title,
		Description:        p.Description,
		Changes:            changes,
		OracleActions:      actions,
		WasmSHA256:         wasmSHA256,
		WasmSize:           wasmSize,
		ExecDelayBlocks:    p.ExecDelayBlocks,
		Status:             govStatusLabel(p.Status),
		CreateHeight:       p.CreateHeight,
		VotingEndHeight:    p.VotingEndHeight,
		LockHeight:         p.LockHeight,
		ExecuteHeight:      p.ExecuteHeight,
		FinalizedHeight:    p.FinalizedHeight,
		TotalMaturedStake:  p.TotalMaturedStake,
		YesStake:           p.YesStake,
		NoStake:            p.NoStake,
		SnapshotVoterCount: p.SnapshotVoterCount,
		YesVoterCount:      p.YesVoterCount,
		NoVoterCount:       p.NoVoterCount,
		StatusReason:       p.StatusReason,
	}
}

func matchesGovStatusFilter(filter string, st pb.GovProposalStatus) bool {
	if filter == "" {
		return true
	}
	if filter == "open" {
		return st == pb.GovProposalStatus_GOV_PROPOSAL_VOTING || st == pb.GovProposalStatus_GOV_PROPOSAL_LOCKED
	}
	return govStatusLabel(st) == filter
}

func writeGovJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

                                  
func (hm *HandlerManager) HandleGovParams(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if hm.Stats != nil {
		hm.Stats.RecordAPICall("GovParams")
	}
	var height uint64
	if hm.dbManager != nil {
		height = hm.dbManager.GetCurrentHeight()
	}
	eff, rawGP, chainID := hm.effectiveGovParamsAt(height)
	votingWin, execDelay := protocol.GovTimingParams(chainID)
	paramsMap := make(map[string]string, len(protocol.GovParamKeys()))
	for _, k := range protocol.GovParamKeys() {
		if v, ok := eff.Get(k); ok {
			paramsMap[k] = strconv.FormatUint(v, 10)
		}
	}
	overrides := make([]govParamChangeJSON, 0)
	schedule := make([]govRentRatePointJSON, 0)
	var version, lastUpd, lastProp uint64
	if rawGP != nil {
		version, lastUpd, lastProp = rawGP.Version, rawGP.LastUpdatedHeight, rawGP.LastProposalId
		for _, ch := range rawGP.Entries {
			if ch != nil {
				overrides = append(overrides, govParamChangeJSON{Key: ch.Key, Value: ch.Value})
			}
		}
		for _, pt := range rawGP.RentRateSchedule {
			if pt != nil {
				schedule = append(schedule, govRentRatePointJSON{
					EffectiveHeight: pt.EffectiveHeight,
					RatePerBlock:    pt.RatePerBlock,
					CumulativeRent:  pt.CumulativeRent,
				})
			}
		}
	}
	writeGovJSON(w, govParamsResponse{
		ChainID:              chainID,
		Height:               height,
		Active:               protocol.GovActive(chainID, height),
		ActivationHeight:     protocol.GovActivationHeight(chainID),
		VotingWindowBlocks:   votingWin,
		ExecutionDelayBlocks: execDelay,
		Version:              version,
		LastUpdatedHeight:    lastUpd,
		LastProposalID:       lastProp,
		Params:               paramsMap,
		Overrides:            overrides,
		RentRateSchedule:     schedule,
	})
}

                                                              
func (hm *HandlerManager) HandleGovProposals(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if hm.Stats != nil {
		hm.Stats.RecordAPICall("GovProposals")
	}
	if hm.dbManager == nil {
		http.Error(w, "store unavailable", http.StatusServiceUnavailable)
		return
	}
	q := r.URL.Query()
	statusFilter := strings.ToLower(strings.TrimSpace(q.Get("status")))
	limit := 20
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			http.Error(w, "invalid limit", http.StatusBadRequest)
			return
		}
		if n > 100 {
			n = 100
		}
		limit = n
	}
	var afterID uint64
	if raw := strings.TrimSpace(q.Get("after")); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			http.Error(w, "invalid after cursor", http.StatusBadRequest)
			return
		}
		afterID = n
	}

	const maxGovScan = 500
	pageLimit := limit
	if statusFilter != "" {
		pageLimit = 100
	}
	byID := make(map[uint64]*pb.GovProposal)
	hotCursor := ""
	if afterID > 0 {
		hotCursor = keys.KeyGovProposal(afterID)
	}
	for scanned := 0; scanned < maxGovScan && len(byID) < limit; {
		pairs, err := hm.dbManager.ScanKVWithLimitOrderedAfter(keys.KeyGovProposalPrefix(), hotCursor, pageLimit, true)
		if err != nil || len(pairs) == 0 {
			break
		}
		for _, pair := range pairs {
			hotCursor = pair.Key
			scanned++
			p := new(pb.GovProposal)
			if proto.Unmarshal(pair.Value, p) != nil || p.ProposalId == 0 {
				continue
			}
			if afterID > 0 && p.ProposalId >= afterID {
				continue
			}
			if matchesGovStatusFilter(statusFilter, p.Status) {
				byID[p.ProposalId] = p
			}
		}
		if len(pairs) < pageLimit {
			break
		}
	}
	if statusFilter != "open" && statusFilter != "voting" && statusFilter != "locked" {
		prefix := keys.KeyArchiveGovProposalPrefix()
		cursor := ""
		if afterID > 0 {
			cursor = keys.KeyArchiveGovProposal(afterID)
		}
		for scanned := 0; scanned < maxGovScan && len(byID) < limit; {
			pairs, err := hm.dbManager.ScanKVWithLimitOrderedAfter(prefix, cursor, pageLimit, true)
			if err != nil || len(pairs) == 0 {
				break
			}
			for _, pair := range pairs {
				cursor = pair.Key
				scanned++
				p := new(pb.GovProposal)
				if proto.Unmarshal(pair.Value, p) != nil || p.ProposalId == 0 {
					continue
				}
				if _, exists := byID[p.ProposalId]; exists {
					continue
				}
				if matchesGovStatusFilter(statusFilter, p.Status) {
					byID[p.ProposalId] = p
				}
			}
			if len(pairs) < pageLimit {
				break
			}
		}
	}

	ids := make([]uint64, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] > ids[j] })
	if len(ids) > limit {
		ids = ids[:limit]
	}
	items := make([]govProposalJSON, 0, len(ids))
	for _, id := range ids {
		items = append(items, proposalToJSON(byID[id], false))
	}
	var nextAfter uint64
	if len(items) == limit && len(items) > 0 {
		nextAfter = items[len(items)-1].ProposalID
	}
	writeGovJSON(w, map[string]any{
		"proposals":  items,
		"next_after": nextAfter,
	})
}

                                                                                 
func (hm *HandlerManager) HandleGovProposal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if hm.Stats != nil {
		hm.Stats.RecordAPICall("GovProposal")
	}
	if hm.dbManager == nil {
		http.Error(w, "store unavailable", http.StatusServiceUnavailable)
		return
	}
	q := r.URL.Query()
	id, err := strconv.ParseUint(strings.TrimSpace(q.Get("id")), 10, 64)
	if err != nil || id == 0 {
		http.Error(w, "valid positive proposal id required", http.StatusBadRequest)
		return
	}
	raw, err := hm.dbManager.Get(keys.KeyGovProposal(id))
	if err != nil || len(raw) == 0 {
		raw, err = hm.dbManager.Get(keys.KeyArchiveGovProposal(id))
		if err != nil || len(raw) == 0 {
			http.Error(w, "proposal not found", http.StatusNotFound)
			return
		}
	}
	var prop pb.GovProposal
	if err := proto.Unmarshal(raw, &prop); err != nil {
		http.Error(w, "failed to decode proposal", http.StatusInternalServerError)
		return
	}

	resp := map[string]any{
		"proposal": proposalToJSON(&prop, true),
	}
	incVotes := strings.ToLower(strings.TrimSpace(q.Get("include_votes")))
	if incVotes == "1" || incVotes == "true" {
		voteLimit := 50
		if rawLim := strings.TrimSpace(q.Get("vote_limit")); rawLim != "" {
			n, err := strconv.Atoi(rawLim)
			if err != nil || n <= 0 {
				http.Error(w, "invalid vote_limit", http.StatusBadRequest)
				return
			}
			if n > 200 {
				n = 200
			}
			voteLimit = n
		}
		voteAfter := strings.TrimSpace(q.Get("vote_after"))
		cursor := ""
		if voteAfter != "" {
			if !protocol.IsCanonicalAccountAddress(voteAfter) {
				http.Error(w, "invalid vote_after address", http.StatusBadRequest)
				return
			}
			cursor = keys.KeyArchiveGovVote(id, voteAfter)
		}
		pairs, err := hm.dbManager.ScanKVWithLimitOrderedAfter(keys.KeyArchiveGovVotePrefix(id), cursor, voteLimit, false)
		if err != nil {
			http.Error(w, "failed to scan votes", http.StatusInternalServerError)
			return
		}
		votes := make([]govVoteJSON, 0, len(pairs))
		for _, pair := range pairs {
			var rec pb.GovVoteRecord
			if proto.Unmarshal(pair.Value, &rec) == nil {
				votes = append(votes, govVoteJSON{
					ProposalID:   rec.ProposalId,
					Voter:        rec.Voter,
					Option:       govOptionLabel(rec.Option),
					MaturedStake: rec.MaturedStake,
					VoteHeight:   rec.VoteHeight,
					TxID:         rec.TxId,
				})
			}
		}
		nextVoteAfter := ""
		if len(votes) == voteLimit && len(votes) > 0 {
			nextVoteAfter = votes[len(votes)-1].Voter
		}
		resp["votes"] = votes
		resp["next_vote_after"] = nextVoteAfter
	}
	writeGovJSON(w, resp)
}
