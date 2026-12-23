package vm

import (
	"bytes"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
	"dex/protocol"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
)

type govSnapshotEntry struct {
	addrType  byte                                             
	addrBytes []byte
	stake     uint64
}

func decodeCanonical20Addr(addr string) ([20]byte, bool) {
	var out [20]byte
	if len(addr) != 42 || addr[0] != '0' || addr[1] != 'x' {
		return out, false
	}
	for i := 2; i < 42; i++ {
		c := addr[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return out, false
		}
	}
	b, err := hex.DecodeString(addr[2:])
	if err != nil || len(b) != 20 {
		return out, false
	}
	copy(out[:], b)
	return out, true
}

func compareGovSnapshotKey(aType byte, aBytes []byte, bType byte, bBytes []byte) int {
	if aType != bType {
		if aType < bType {
			return -1
		}
		return 1
	}
	return bytes.Compare(aBytes, bBytes)
}

func encodeGovSnapshot(entries []govSnapshotEntry) []byte {
	return encodeGovSnapshotVersion(entries, protocol.GovSnapshotBinaryVersion)
}

                                                                                                                                                  
func encodeGovSnapshotVersion(entries []govSnapshotEntry, version byte) []byte {
	if version == protocol.GovSnapshotBinaryVersion {
		buf := make([]byte, protocol.GovSnapshotHeaderBytes+len(entries)*protocol.GovSnapshotEntryBytes)
		buf[0] = protocol.GovSnapshotBinaryVersion
		binary.BigEndian.PutUint32(buf[1:5], uint32(len(entries)))
		off := protocol.GovSnapshotHeaderBytes
		for _, e := range entries {
			copy(buf[off:off+20], e.addrBytes)
			binary.BigEndian.PutUint64(buf[off+20:off+28], e.stake)
			off += protocol.GovSnapshotEntryBytes
		}
		return buf
	}
	offsetTableStart := protocol.GovSnapshotHeaderBytes
	dataStart := offsetTableStart + len(entries)*4
	totalLen := dataStart
	for _, e := range entries {
		totalLen += 1 + len(e.addrBytes) + 8
	}
	buf := make([]byte, totalLen)
	buf[0] = protocol.GovSnapshotBinaryVersionV2
	binary.BigEndian.PutUint32(buf[1:5], uint32(len(entries)))
	cur := dataStart
	for i, e := range entries {
		binary.BigEndian.PutUint32(buf[offsetTableStart+i*4:offsetTableStart+(i+1)*4], uint32(cur))
		buf[cur] = e.addrType
		copy(buf[cur+1:cur+1+len(e.addrBytes)], e.addrBytes)
		binary.BigEndian.PutUint64(buf[cur+1+len(e.addrBytes):cur+1+len(e.addrBytes)+8], e.stake)
		cur += 1 + len(e.addrBytes) + 8
	}
	return buf
}

func govSnapshotV2EntryLen(addrType byte) (int, bool) {
	switch addrType {
	case 0:
		return 20, true
	case 1:
		return 33, true
	default:
		return 0, false
	}
}

func lookupGovSnapshot(blob []byte, voter string) (int, uint64, bool) {
	if len(blob) < protocol.GovSnapshotHeaderBytes {
		return -1, 0, false
	}
	count := int(binary.BigEndian.Uint32(blob[1:5]))
	if count == 0 {
		return -1, 0, false
	}
	switch blob[0] {
	case protocol.GovSnapshotBinaryVersion:
		if len(blob) != protocol.GovSnapshotHeaderBytes+count*protocol.GovSnapshotEntryBytes {
			return -1, 0, false
		}
		target, ok := decodeCanonical20Addr(voter)
		if !ok {
			return -1, 0, false
		}
		lo, hi := 0, count
		for lo < hi {
			mid := int(uint(lo+hi) >> 1)
			off := protocol.GovSnapshotHeaderBytes + mid*protocol.GovSnapshotEntryBytes
			cmp := bytes.Compare(blob[off:off+20], target[:])
			if cmp == 0 {
				return mid, binary.BigEndian.Uint64(blob[off+20 : off+28]), true
			}
			if cmp < 0 {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		return -1, 0, false

	case protocol.GovSnapshotBinaryVersionV2:
		offsetTableStart := protocol.GovSnapshotHeaderBytes
		dataStart := offsetTableStart + count*4
		if len(blob) < dataStart {
			return -1, 0, false
		}
		targetType, targetBytes, ok := protocol.DecodeCanonicalAccountKey(voter)
		if !ok {
			return -1, 0, false
		}
		lo, hi := 0, count
		for lo < hi {
			mid := int(uint(lo+hi) >> 1)
			off := int(binary.BigEndian.Uint32(blob[offsetTableStart+mid*4 : offsetTableStart+(mid+1)*4]))
			if off < dataStart || off >= len(blob) {
				return -1, 0, false
			}
			entryType := blob[off]
			addrLen, validType := govSnapshotV2EntryLen(entryType)
			if !validType || off+1+addrLen+8 > len(blob) {
				return -1, 0, false
			}
			cmp := compareGovSnapshotKey(entryType, blob[off+1:off+1+addrLen], targetType, targetBytes)
			if cmp == 0 {
				return mid, binary.BigEndian.Uint64(blob[off+1+addrLen : off+1+addrLen+8]), true
			}
			if cmp < 0 {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		return -1, 0, false

	default:
		return -1, 0, false
	}
}

func govVoteBitmapSize(count int) int { return (count + 7) / 8 }

func govVoteBitmapGet(bm []byte, idx int) bool {
	if idx < 0 || idx>>3 >= len(bm) {
		return false
	}
	return (bm[idx>>3] & byte(1<<(uint(idx)&7))) != 0
}

func govVoteBitmapSet(bm []byte, idx int) {
	bm[idx>>3] |= byte(1 << (uint(idx) & 7))
}

func cappedGovMaturedStake(m *liveness.MinerInfo) uint64 {
	if m == nil || m.State != liveness.StateActive || m.MaturedStake == 0 {
		return 0
	}
	if m.Stake > 0 && m.MaturedStake > m.Stake {
		return m.Stake
	}
	return m.MaturedStake
}

func loadGovMeta(sv StateView) (*pb.GovMeta, error) {
	raw, exists, err := sv.Get(keys.KeyGovMeta())
	if err != nil {
		return nil, err
	}
	if !exists || len(raw) == 0 {
		return &pb.GovMeta{NextProposalId: 1}, nil
	}
	var m pb.GovMeta
	if err := proto.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("decode gov meta: %w", err)
	}
	if m.NextProposalId == 0 {
		m.NextProposalId = 1
	}
	return &m, nil
}

func saveGovMeta(sv StateView, meta *pb.GovMeta) error {
	raw, err := proto.Marshal(meta)
	if err != nil {
		return err
	}
	sv.Set(keys.KeyGovMeta(), raw)
	return nil
}

func recomputeGovMetaCounters(sv StateView, meta *pb.GovMeta) error {
	meta.ActiveVotingCount = 0
	meta.LockedExecCount = 0
	meta.EarliestVotingEndHeight = 0
	meta.EarliestExecHeight = 0
	kvs, err := sv.Scan(keys.KeyGovProposalPrefix())
	if err != nil {
		return err
	}
	for _, raw := range kvs {
		if len(raw) == 0 {
			continue
		}
		var p pb.GovProposal
		if err := proto.Unmarshal(raw, &p); err != nil {
			return err
		}
		switch p.Status {
		case pb.GovProposalStatus_GOV_PROPOSAL_VOTING:
			meta.ActiveVotingCount++
			if meta.EarliestVotingEndHeight == 0 || p.VotingEndHeight < meta.EarliestVotingEndHeight {
				meta.EarliestVotingEndHeight = p.VotingEndHeight
			}
		case pb.GovProposalStatus_GOV_PROPOSAL_LOCKED:
			meta.LockedExecCount++
			if meta.EarliestExecHeight == 0 || p.ExecuteHeight < meta.EarliestExecHeight {
				meta.EarliestExecHeight = p.ExecuteHeight
			}
		}
	}
	return nil
}

func parseBigIntOrZero(raw string) (*big.Int, error) {
	if raw == "" {
		return new(big.Int), nil
	}
	v, ok := new(big.Int).SetString(raw, 10)
	if !ok || v.Sign() < 0 {
		return nil, fmt.Errorf("invalid non-negative integer %q", raw)
	}
	return v, nil
}

func loadActiveMinerInfoByAddr(sv StateView, addr string) (*liveness.MinerInfo, error) {
	accRaw, exists, err := sv.Get(keys.KeyAccount(addr))
	if err != nil || !exists || len(accRaw) == 0 {
		return nil, fmt.Errorf("proposer account not found")
	}
	var acc pb.Account
	if err := unmarshalProtoCompat(accRaw, &acc); err != nil {
		return nil, fmt.Errorf("decode proposer account: %w", err)
	}
	if !acc.IsMiner {
		return nil, fmt.Errorf("proposer is not a miner")
	}
	mRaw, mExists, err := sv.Get(keys.KeyLivenessMiner(uint32(acc.Index)))
	if err != nil || !mExists || len(mRaw) == 0 {
		return nil, fmt.Errorf("proposer liveness miner record not found")
	}
	var info liveness.MinerInfo
	if err := json.Unmarshal(mRaw, &info); err != nil {
		return nil, fmt.Errorf("decode proposer liveness record: %w", err)
	}
	if info.Address != addr || cappedGovMaturedStake(&info) == 0 {
		return nil, fmt.Errorf("proposer must be an Active miner with positive MaturedStake")
	}
	return &info, nil
}

func buildGovActiveSnapshot(sv StateView, v11Active bool) ([]govSnapshotEntry, *big.Int, error) {
	prefix := keys.KeyLivenessMinerPrefix()
	cursor := ""
	seen := make(map[string]struct{})
	entries := make([]govSnapshotEntry, 0, 64)
	total := new(big.Int)
	for {
		pairs, err := scanStateViewOrderedAfter(sv, prefix, cursor, protocol.GovMinerScanPageSize, false)
		if err != nil {
			return nil, nil, fmt.Errorf("scan liveness miners: %w", err)
		}
		if len(pairs) == 0 {
			break
		}
		for _, pair := range pairs {
			cursor = pair.Key
			if len(pair.Value) == 0 {
				continue
			}
			var info liveness.MinerInfo
			if err := json.Unmarshal(pair.Value, &info); err != nil {
				return nil, nil, fmt.Errorf("decode liveness miner %s: %w", pair.Key, err)
			}
			stake := cappedGovMaturedStake(&info)
			if stake == 0 {
				continue
			}
			addrType, addrBytes, ok := protocol.DecodeCanonicalAccountKey(info.Address)
			if !ok || (!v11Active && addrType != 0) {
				return nil, nil, fmt.Errorf("invalid canonical miner address %q", info.Address)
			}
			dedupKey := string(append([]byte{addrType}, addrBytes...))
			if _, dup := seen[dedupKey]; dup {
				return nil, nil, fmt.Errorf("duplicate active miner address %q", info.Address)
			}
			seen[dedupKey] = struct{}{}
			entries = append(entries, govSnapshotEntry{addrType: addrType, addrBytes: addrBytes, stake: stake})
			total.Add(total, new(big.Int).SetUint64(stake)) // safe-math-ok: 治理活跃矿工快照总质押权重的非负累加，不写账户余额。
		}
		if len(pairs) < protocol.GovMinerScanPageSize {
			break
		}
	}
	if len(entries) == 0 || total.Sign() <= 0 {
		return nil, nil, fmt.Errorf("no active validators with matured stake")
	}
	sort.Slice(entries, func(i, j int) bool {
		return compareGovSnapshotKey(entries[i].addrType, entries[i].addrBytes, entries[j].addrType, entries[j].addrBytes) < 0
	})
	return entries, total, nil
}

                                                                           
type GovProposalTxHandler struct{}

func (h *GovProposalTxHandler) Kind() string { return "gov_proposal" }

func (h *GovProposalTxHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	wrap, ok := tx.GetContent().(*pb.AnyTx_GovProposalTx)
	if !ok || wrap.GovProposalTx == nil || wrap.GovProposalTx.Base == nil {
		return nil, failedReceipt(tx.GetBase(), "invalid gov proposal tx"), errors.New("invalid gov proposal tx")
	}
	ptx := wrap.GovProposalTx
	base := ptx.Base
	height := base.ExecutedHeight
	chainID := networkChainIDFromView(sv)

	if !protocol.GovActive(chainID, height) {
		return nil, failedReceipt(base, "governance not active"), errors.New("governance not active")
	}
	if len(ptx.Title) == 0 || len(ptx.Title) > protocol.GovMaxTitleBytes || !utf8.ValidString(ptx.Title) || strings.TrimSpace(ptx.Title) == "" {
		return nil, failedReceipt(base, "invalid proposal title"), errors.New("invalid proposal title")
	}
	if len(ptx.Description) > protocol.GovMaxDescriptionBytes || !utf8.ValidString(ptx.Description) {
		return nil, failedReceipt(base, "invalid proposal description"), errors.New("invalid proposal description")
	}
	v11Active := protocol.V11Active(chainID, height)
	if len(ptx.OracleActions) > 0 && !v11Active {
		return nil, failedReceipt(base, "oracle governance actions require v1.1 activation"), errors.New("oracle governance actions require v1.1 activation")
	}
	if len(ptx.OracleActions) > protocol.GovMaxOracleActionsPerProp {
		return nil, failedReceipt(base, "too many oracle governance actions"), errors.New("too many oracle governance actions")
	}
	if (len(ptx.Changes) == 0 && len(ptx.OracleActions) == 0) || len(ptx.Changes) > protocol.GovMaxChangesPerProposal {
		return nil, failedReceipt(base, "invalid proposal changes count"), errors.New("invalid proposal changes count")
	}

	                                                                            
	meta, err := loadGovMeta(sv)
	if err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	if meta.ActiveVotingCount+meta.LockedExecCount >= protocol.GovMaxOpenProposals {
		return nil, failedReceipt(base, "too many open governance proposals"), errors.New("too many open governance proposals")
	}
	if _, err := loadActiveMinerInfoByAddr(sv, base.FromAddress); err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}

	                                                                             
	var proposerVoting uint32
	if openProps, scanErr := sv.Scan(keys.KeyGovProposalPrefix()); scanErr == nil {
		for _, raw := range openProps {
			var existing pb.GovProposal
			if proto.Unmarshal(raw, &existing) == nil && existing.Status == pb.GovProposalStatus_GOV_PROPOSAL_VOTING && existing.Proposer == base.FromAddress {
				proposerVoting++
			}
		}
	} else {
		return nil, failedReceipt(base, scanErr.Error()), scanErr
	}
	if proposerVoting >= protocol.GovMaxVotingPerProposer {
		return nil, failedReceipt(base, "too many active voting proposals from proposer"), errors.New("too many active voting proposals from proposer")
	}

	                                                                           
	var parsedChanges []protocol.GovParamKV
	if len(ptx.Changes) > 0 {
		parsedChanges, err = pbChangesToKV(ptx.Changes)
		if err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
		gp, err := loadGovParamsProto(sv)
		if err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
		currentOverrides, err := pbChangesToKV(gp.Entries)
		if err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
		if _, _, err := protocol.MergeAndValidateGovParams(chainID, height, currentOverrides, parsedChanges); err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
		sort.Slice(parsedChanges, func(i, j int) bool { return parsedChanges[i].Key < parsedChanges[j].Key })
	}

	                                                                                                                         
	highRisk := false
	for _, act := range ptx.OracleActions {
		if act == nil || act.Kind == pb.GovOracleActionKind_GOV_ORACLE_UNSPECIFIED {
			return nil, failedReceipt(base, "invalid oracle governance action"), errors.New("invalid oracle governance action")
		}
		if protocol.IsHighRiskGovOracleAction(act.Kind) {
			highRisk = true
		}
	}
	if len(ptx.OracleActions) > 0 {
		if err := validateGovOracleActionsHook(sv, chainID, height, ptx.OracleActions); err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
	}
	execDelay := protocol.GovExecutionDelayForRisk(chainID, highRisk)

	                                                                                                                 
	entries, totalStake, err := buildGovActiveSnapshot(sv, v11Active)
	if err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	votingWindow, _ := protocol.GovTimingParams(chainID)
	proposalID := meta.NextProposalId
	meta.NextProposalId = proposalID + 1
	votingEnd := height + votingWindow

	prop := &pb.GovProposal{
		ProposalId:         proposalID,
		Proposer:           base.FromAddress,
		Title:              ptx.Title,
		Description:        ptx.Description,
		Changes:            kvToPBChanges(parsedChanges),
		OracleActions:      ptx.OracleActions,
		ExecDelayBlocks:    execDelay,
		Status:             pb.GovProposalStatus_GOV_PROPOSAL_VOTING,
		CreateHeight:       height,
		VotingEndHeight:    votingEnd,
		TotalMaturedStake:  totalStake.String(),
		YesStake:           "0",
		NoStake:            "0",
		SnapshotVoterCount: uint32(len(entries)),
	}
	propBytes, err := proto.Marshal(prop)
	if err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	snapVer := protocol.GovSnapshotBinaryVersion
	if v11Active {
		snapVer = protocol.GovSnapshotBinaryVersionV2
	}
	sv.Set(keys.KeyGovProposal(proposalID), propBytes)
	sv.Set(keys.KeyGovSnapshot(proposalID), encodeGovSnapshotVersion(entries, snapVer))
	sv.Set(keys.KeyGovVoteBitmap(proposalID), make([]byte, govVoteBitmapSize(len(entries))))
	sv.Set(keys.KeyGovVotingDue(votingEnd, proposalID), []byte{1})

	meta.ActiveVotingCount++
	if meta.EarliestVotingEndHeight == 0 || votingEnd < meta.EarliestVotingEndHeight {
		meta.EarliestVotingEndHeight = votingEnd
	}
	if err := saveGovMeta(sv, meta); err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	return nil, &Receipt{TxID: base.TxId, Status: "SUCCEED"}, nil
}

func (h *GovProposalTxHandler) Apply(tx *pb.AnyTx) error { return ErrNotImplemented }

                                                                                          
type GovVoteTxHandler struct{}

func (h *GovVoteTxHandler) Kind() string { return "gov_vote" }

func (h *GovVoteTxHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	wrap, ok := tx.GetContent().(*pb.AnyTx_GovVoteTx)
	if !ok || wrap.GovVoteTx == nil || wrap.GovVoteTx.Base == nil {
		return nil, failedReceipt(tx.GetBase(), "invalid gov vote tx"), errors.New("invalid gov vote tx")
	}
	vtx := wrap.GovVoteTx
	base := vtx.Base
	height := base.ExecutedHeight
	chainID := networkChainIDFromView(sv)

	if !protocol.GovActive(chainID, height) {
		return nil, failedReceipt(base, "governance not active"), errors.New("governance not active")
	}
	if vtx.ProposalId == 0 || (vtx.Option != pb.GovVoteOption_GOV_VOTE_YES && vtx.Option != pb.GovVoteOption_GOV_VOTE_NO) {
		return nil, failedReceipt(base, "invalid vote proposal_id or option"), errors.New("invalid vote proposal_id or option")
	}

	propRaw, exists, err := sv.Get(keys.KeyGovProposal(vtx.ProposalId))
	if err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	if !exists || len(propRaw) == 0 {
		return nil, failedReceipt(base, "proposal not found or not active"), errors.New("proposal not found or not active")
	}
	var prop pb.GovProposal
	if err := proto.Unmarshal(propRaw, &prop); err != nil {
		return nil, failedReceipt(base, "corrupt proposal"), err
	}
	if prop.Status != pb.GovProposalStatus_GOV_PROPOSAL_VOTING {
		return nil, failedReceipt(base, "proposal not in voting status"), errors.New("proposal not in voting status")
	}
	if height > prop.VotingEndHeight {
		return nil, failedReceipt(base, "proposal voting window ended"), errors.New("proposal voting window ended")
	}

	snapRaw, snapExists, err := sv.Get(keys.KeyGovSnapshot(vtx.ProposalId))
	if err != nil || !snapExists {
		return nil, failedReceipt(base, "proposal snapshot missing"), errors.New("proposal snapshot missing")
	}
	idx, voterStake, found := lookupGovSnapshot(snapRaw, base.FromAddress)
	if !found || voterStake == 0 {
		return nil, failedReceipt(base, "voter not in proposal snapshot"), errors.New("voter not in proposal snapshot")
	}

	bmRaw, bmExists, err := sv.Get(keys.KeyGovVoteBitmap(vtx.ProposalId))
	if err != nil || !bmExists || idx>>3 >= len(bmRaw) {
		return nil, failedReceipt(base, "proposal vote bitmap missing"), errors.New("proposal vote bitmap missing")
	}
	if govVoteBitmapGet(bmRaw, idx) {
		return nil, failedReceipt(base, "voter already voted on proposal"), errors.New("voter already voted on proposal")
	}
	bmNext := make([]byte, len(bmRaw))
	copy(bmNext, bmRaw)
	govVoteBitmapSet(bmNext, idx)

	totalStake, err := parseBigIntOrZero(prop.TotalMaturedStake)
	if err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	yesStake, err := parseBigIntOrZero(prop.YesStake)
	if err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	noStake, err := parseBigIntOrZero(prop.NoStake)
	if err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	delta := new(big.Int).SetUint64(voterStake)
	if vtx.Option == pb.GovVoteOption_GOV_VOTE_YES {
		yesStake.Add(yesStake, delta)
		prop.YesVoterCount++
	} else {
		noStake.Add(noStake, delta)
		prop.NoVoterCount++
	}
	prop.YesStake = yesStake.String()
	prop.NoStake = noStake.String()

	                                                                
	voteRecBytes, err := proto.Marshal(&pb.GovVoteRecord{
		ProposalId:   vtx.ProposalId,
		Voter:        base.FromAddress,
		Option:       vtx.Option,
		MaturedStake: delta.String(),
		VoteHeight:   height,
		TxId:         base.TxId,
	})
	if err != nil {
		return nil, failedReceipt(base, err.Error()), err
	}
	sv.Set(keys.KeyArchiveGovVote(vtx.ProposalId, base.FromAddress), voteRecBytes)

	switch {
	case protocol.GovVoteSupermajorityReached(yesStake, totalStake):
		highRisk := false
		for _, act := range prop.OracleActions {
			if act != nil && protocol.IsHighRiskGovOracleAction(act.Kind) {
				highRisk = true
				break
			}
		}
		execDelay := protocol.GovExecutionDelayForRisk(chainID, highRisk)
		if prop.ExecDelayBlocks > execDelay {
			execDelay = prop.ExecDelayBlocks
		}
		prop.ExecDelayBlocks = execDelay
		execHeight := height + execDelay
		prop.Status = pb.GovProposalStatus_GOV_PROPOSAL_LOCKED
		prop.LockHeight = height
		prop.ExecuteHeight = execHeight
		updatedBytes, err := proto.Marshal(&prop)
		if err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
		sv.Set(keys.KeyGovProposal(vtx.ProposalId), updatedBytes)
		sv.Set(keys.KeyGovExecDue(execHeight, vtx.ProposalId), []byte{1})
		sv.Del(keys.KeyGovSnapshot(vtx.ProposalId))
		sv.Del(keys.KeyGovVoteBitmap(vtx.ProposalId))
		sv.Del(keys.KeyGovVotingDue(prop.VotingEndHeight, vtx.ProposalId))

		meta, err := loadGovMeta(sv)
		if err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
		if err := recomputeGovMetaCounters(sv, meta); err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
		if err := saveGovMeta(sv, meta); err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}

	case protocol.GovVoteVetoReached(noStake, totalStake):
		prop.Status = pb.GovProposalStatus_GOV_PROPOSAL_REJECTED
		prop.FinalizedHeight = height
		prop.StatusReason = "veto threshold reached"
		archivedBytes, err := proto.Marshal(&prop)
		if err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
		sv.Set(keys.KeyArchiveGovProposal(vtx.ProposalId), archivedBytes)
		sv.Del(keys.KeyGovProposal(vtx.ProposalId))
		sv.Del(keys.KeyGovSnapshot(vtx.ProposalId))
		sv.Del(keys.KeyGovVoteBitmap(vtx.ProposalId))
		sv.Del(keys.KeyGovVotingDue(prop.VotingEndHeight, vtx.ProposalId))

		meta, err := loadGovMeta(sv)
		if err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
		if err := recomputeGovMetaCounters(sv, meta); err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
		if err := saveGovMeta(sv, meta); err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}

	default:
		updatedBytes, err := proto.Marshal(&prop)
		if err != nil {
			return nil, failedReceipt(base, err.Error()), err
		}
		sv.Set(keys.KeyGovProposal(vtx.ProposalId), updatedBytes)
		sv.Set(keys.KeyGovVoteBitmap(vtx.ProposalId), bmNext)
	}

	return nil, &Receipt{TxID: base.TxId, Status: "SUCCEED"}, nil
}

func (h *GovVoteTxHandler) Apply(tx *pb.AnyTx) error { return ErrNotImplemented }
