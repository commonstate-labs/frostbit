package vm

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"dex/keys"
	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/proto"
)

func stateViewGetMany(sv StateView, ks []string) (map[string][]byte, error) {
	if len(ks) == 0 {
		return nil, nil
	}
	if batch, ok := sv.(interface {
		GetMany([]string) (map[string][]byte, error)
	}); ok {
		return batch.GetMany(ks)
	}
	out := make(map[string][]byte, len(ks))
	for _, k := range ks {
		if v, exists, err := sv.Get(k); err != nil {
			return nil, err
		} else if exists {
			out[k] = v
		}
	}
	return out, nil
}

type sessionBlockHookStats struct {
	Duration       time.Duration
	ExpiredCount   int
	ClosingSwept   int
	DeletedCount   int
	ExpiryScanPage int
}

                                                                                                             
                                                                                                                           
func sweepClosingSession(sv StateView, sessionID string, height uint64) error {
	rec, exists, err := loadSessionRecord(sv, sessionID)
	if err != nil || !exists || rec == nil || rec.Status != pb.SessionStatus_SESSION_STATUS_CLOSING {
		return err
	}
	_, err = sweepClosingSessionWithRecord(sv, rec, height)
	return err
}

func sweepClosingSessionWithRecord(sv StateView, rec *pb.SessionRecord, height uint64) (deleted bool, err error) {
	if rec == nil || rec.Status != pb.SessionStatus_SESSION_STATUS_CLOSING {
		return false, nil
	}
	hasRemainingBucket, err := sweepAllSessionAvailableToOwner(sv, rec, height, fmt.Sprintf("session_closing_sweep_%d", height))
	if err != nil {
		return false, err
	}
	hasOpenPos, err := sessionHasOpenFuturePositions(sv, rec.SessionAddress)
	if err != nil {
		return false, err
	}
	if !hasOpenPos && !hasRemainingBucket {
		deleteSessionCompletely(sv, rec)
		return true, nil
	}
	return false, nil
}

                                                                                                         
                                                                                                                
                                                                                                                           
                                                                     
func processSessionBlockHooks(sv StateView, height uint64, touchedSessionIDs map[string]struct{}) (stats sessionBlockHookStats, err error) {
	if height == 0 || !protocol.V11Active(networkChainIDFromView(sv), height) {
		return stats, nil
	}
	startAt := time.Now()
	defer func() { stats.Duration = time.Since(startAt) }()

	                                                                                                     
	if len(touchedSessionIDs) > 0 {
		sids := make([]string, 0, len(touchedSessionIDs))
		recKeys := make([]string, 0, len(touchedSessionIDs))
		for sid := range touchedSessionIDs {
			sids = append(sids, sid)
		}
		sort.Strings(sids)
		for _, sid := range sids {
			recKeys = append(recKeys, keys.KeySession(sid))
		}
		rawRecs, err := stateViewGetMany(sv, recKeys)
		if err != nil {
			return stats, err
		}
		for _, sid := range sids {
			raw := rawRecs[keys.KeySession(sid)]
			if len(raw) == 0 {
				continue
			}
			var rec pb.SessionRecord
			if uErr := proto.Unmarshal(raw, &rec); uErr != nil {
				return stats, fmt.Errorf("decode session %s: %w", sid, uErr)
			}
			if rec.Status != pb.SessionStatus_SESSION_STATUS_CLOSING {
				continue
			}
			deleted, err := sweepClosingSessionWithRecord(sv, &rec, height)
			if err != nil {
				return stats, err
			}
			stats.ClosingSwept++
			if deleted {
				stats.DeletedCount++
			}
		}
	}

	                                                                                                           
	pfx := keys.KeySessionExpiryPrefix(height)
	cursor := ""
	var dueIDs []string
	for {
		pairs, err := scanStateViewOrderedAfter(sv, pfx, cursor, protocol.SessionExpiryScanPage, false)
		if err != nil {
			return stats, fmt.Errorf("scan session expiry height %d: %w", height, err)
		}
		stats.ExpiryScanPage++
		if len(pairs) == 0 {
			break
		}
		for _, pair := range pairs {
			cursor = pair.Key
			sid := strings.TrimPrefix(pair.Key, pfx)
			if sid != "" {
				dueIDs = append(dueIDs, sid)
			} else {
				sv.Del(pair.Key)
			}
		}
		if len(pairs) < protocol.SessionExpiryScanPage {
			break
		}
	}
	if len(dueIDs) == 0 {
		return stats, nil
	}

	                                                                                      
	sort.Strings(dueIDs)
	pageSize := protocol.SessionExpiryScanPage
	if pageSize <= 0 {
		pageSize = 64
	}
	for start := 0; start < len(dueIDs); start += pageSize {
		end := start + pageSize
		if end > len(dueIDs) {
			end = len(dueIDs)
		}
		chunk := dueIDs[start:end]
		recKeys := make([]string, len(chunk))
		for i, sid := range chunk {
			recKeys[i] = keys.KeySession(sid)
		}
		rawRecs, err := stateViewGetMany(sv, recKeys)
		if err != nil {
			return stats, err
		}
		for _, sid := range chunk {
			raw := rawRecs[keys.KeySession(sid)]
			if len(raw) == 0 {
				sv.Del(keys.KeySessionExpiry(height, sid))
				continue
			}
			var rec pb.SessionRecord
			if uErr := proto.Unmarshal(raw, &rec); uErr != nil {
				return stats, fmt.Errorf("decode session %s: %w", sid, uErr)
			}
			if rec.ExpiresAtHeight > height {
				sv.Del(keys.KeySessionExpiry(height, sid))
				continue
			}
			deleted, err := closeOrDeleteSession(sv, &rec, height, fmt.Sprintf("session_expire_%d_%s", height, sid), "session_expire")
			if err != nil {
				return stats, fmt.Errorf("expire session %s at height %d: %w", sid, height, err)
			}
			stats.ExpiredCount++
			if deleted {
				stats.DeletedCount++
			}
		}
	}
	return stats, nil
}
