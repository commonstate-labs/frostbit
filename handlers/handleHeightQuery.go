package handlers

import (
	"dex/pb"
	"net"
	"net/http"
	"strings"

	"google.golang.org/protobuf/proto"
)

func sanitizeNodeDexVersion(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) == 0 || len(s) > 64 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		alnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if i == 0 {
			if !alnum {
				return ""
			}
			continue
		}
		if !alnum && c != '.' && c != '_' && c != '+' && c != '-' {
			return ""
		}
	}
	return s
}

func sanitizeNodeBuildCommit(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) < 7 || len(s) > 40 || strings.EqualFold(s, "unknown") {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f':
			b.WriteByte(c)
		case c >= 'A' && c <= 'F':
			b.WriteByte(c + ('a' - 'A'))
		default:
			return ""
		}
	}
	return b.String()
}

func (hm *HandlerManager) HandleHeightQuery(w http.ResponseWriter, r *http.Request) {
	hm.Stats.RecordAPICall("HandleHeightQuery")
	var height, currentHeight uint64
	var pendingCount int
	var isSyncing bool
	var syncTargetHeight uint64
	if hm.consensusManager != nil {
		_, height = hm.consensusManager.GetLastAccepted()
		currentHeight = hm.consensusManager.GetCurrentHeight()
		pendingCount = hm.consensusManager.GetPendingBlocksCount()
		syncStatus := hm.consensusManager.GetSyncStatus()
		isSyncing = syncStatus.IsSyncing
		syncTargetHeight = syncStatus.SyncTargetHeight
	}

	                                         
	var pendingTxCount uint32
	if hm.txPool != nil {
		pendingTxCount = uint32(hm.txPool.PendingLen())
	}

	observedIP := extractIP(r)
	if parsed := net.ParseIP(observedIP); parsed != nil {
		observedIP = parsed.String()
	} else {
		observedIP = ""
	}

	resp := &pb.HeightResponse{
		LastAcceptedHeight: height,
		CurrentHeight:      currentHeight,
		Address:            hm.address,
		PendingBlocksCount: uint32(pendingCount),
		PendingTxCount:     pendingTxCount,
		IsSyncing:          isSyncing,
		SyncTargetHeight:   syncTargetHeight,
		DexVersion:         hm.dexVersion,
		BuildCommit:        hm.buildCommit,
		ObservedRemoteIp:   observedIP,
	}

	data, _ := proto.Marshal(resp)
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.Write(data)
}
