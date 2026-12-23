package handlers

import (
	"dex/db"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"sort"
	"strings"

	"google.golang.org/protobuf/proto"
)

                                                                                              
type ownerSessionRef struct {
	SessionID string
	Address   string
	Status    string                        
}

                                                                                        
                                                                                                          
func listOwnerSessions(dbMgr *db.Manager, owner string) []ownerSessionRef {
	if dbMgr == nil || !protocol.IsCanonicalAccountAddress(owner) {
		return nil
	}
	pfx := keys.KeyOwnerSessionPrefix(owner)
	idxRows, err := dbMgr.ScanByPrefix(pfx, protocol.MaxSessionsPerOwner+1)
	if err != nil || len(idxRows) == 0 {
		return nil
	}
	sKeys := make([]string, 0, len(idxRows))
	for k := range idxRows {
		if sid := strings.TrimPrefix(k, pfx); sid != "" {
			sKeys = append(sKeys, keys.KeySession(sid))
		}
	}
	if len(sKeys) == 0 {
		return nil
	}
	sort.Strings(sKeys)
	if len(sKeys) > protocol.MaxSessionsPerOwner {
		sKeys = sKeys[:protocol.MaxSessionsPerOwner]
	}
	rawMap, err := dbMgr.GetKVs(sKeys)
	if err != nil {
		return nil
	}
	refs := make([]ownerSessionRef, 0, len(sKeys))
	for _, sk := range sKeys {
		raw := rawMap[sk]
		if len(raw) == 0 {
			continue
		}
		var rec pb.SessionRecord
		if proto.Unmarshal(raw, &rec) != nil || rec.SessionId == "" {
			continue
		}
		var status string
		switch rec.Status {
		case pb.SessionStatus_SESSION_STATUS_ACTIVE:
			status = "active"
		case pb.SessionStatus_SESSION_STATUS_CLOSING:
			status = "closing"
		default:
			continue
		}
		addr := rec.SessionAddress
		if addr == "" {
			addr = protocol.SessionAddressFromID(rec.SessionId)
		}
		refs = append(refs, ownerSessionRef{SessionID: rec.SessionId, Address: addr, Status: status})
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Address < refs[j].Address })
	return refs
}

func sessionAddressesFromRefs(refs []ownerSessionRef) []string {
	if len(refs) == 0 {
		return nil
	}
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = r.Address
	}
	return out
}
