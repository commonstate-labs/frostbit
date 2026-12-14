package handlers

import (
	"context"
	"dex/consensus"
	"dex/logs"
	"dex/pb"
	"dex/types"
	"io"
	"net/http"

	"google.golang.org/protobuf/proto"
)

func writeInlineChitsResponse(w http.ResponseWriter, body []byte) {
	if len(body) > 0 {
		w.Header().Set(types.HeaderInlineChits, "1")
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
		return
	}
	w.WriteHeader(http.StatusOK)
}

                                           
func (hm *HandlerManager) HandlePullQuery(w http.ResponseWriter, r *http.Request) {
	hm.Stats.RecordAPICall("HandlePullQuery")
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Failed to read request body", http.StatusBadRequest)
		return
	}
	inlineBytes, statusCode, errMsg := hm.processPullQueryBytes(r.Context(), bodyBytes, r.Header.Get(types.HeaderInlineChits) == "1")
	if statusCode != http.StatusOK {
		if statusCode == http.StatusServiceUnavailable {
			w.Header().Set("Retry-After", "1")
		}
		http.Error(w, errMsg, statusCode)
		return
	}
	writeInlineChitsResponse(w, inlineBytes)
}

                                                                          
                                                                         
func (hm *HandlerManager) processPullQueryBytes(ctx context.Context, bodyBytes []byte, wantInline bool) ([]byte, int, string) {
	var pullQuery pb.PullQuery
	if err := pb.UnmarshalSanitize(bodyBytes, &pullQuery); err != nil {
		return nil, http.StatusBadRequest, "Invalid PullQuery proto"
	}
	                                                                            
	                                                               
	digest, err := hm.validatePullQuery(&pullQuery)
	if err != nil {
		hm.Logger.Warn("[PullQuery] rejected envelope: %v", err)
		return nil, http.StatusUnauthorized, "Invalid PullQuery envelope"
	}
	if hm.consensusManager == nil {
		return nil, http.StatusServiceUnavailable, "Consensus unavailable"
	}
	_, localAccepted := hm.consensusManager.GetLastAccepted()
	reservation, cached, status := hm.queryReplay.acquireInline(ctx, pullQuery.Address, pullQuery.RequestedHeight, localAccepted, digest)
	switch status {
	case queryReplayWindowRejected, queryReplayDuplicateNoBody:
		logs.ConsensusTracef("event=query_rx peer=%s req=%d height=%d result=replay_or_window", pullQuery.Address, pullQuery.RequestId, pullQuery.RequestedHeight)
		return nil, http.StatusOK, ""
	case queryReplayCanceled:
		return nil, http.StatusServiceUnavailable, "Request canceled"
	case queryReplayHit:
		if wantInline {
			return cached, http.StatusOK, ""
		}
		return nil, http.StatusOK, ""
	}
	completed := false
	defer func() {
		if !completed {
			hm.queryReplay.release(reservation)
		}
	}()

	                                                                                     
	msg := types.Message{
		RequestID:  pullQuery.RequestId,
		Type:       types.MsgPullQuery,
		From:       types.NodeID(pullQuery.Address),
		BlockID:    pullQuery.BlockId,
		Height:     pullQuery.RequestedHeight,
		VRFSeed:    pullQuery.VrfSeed,
		SeqID:      pullQuery.SeqId,
		QueryNonce: append([]byte(nil), pullQuery.Nonce...),
	}
	if pullQuery.RequestId%16 == 0 {
		logs.ConsensusTracef("event=query_rx peer=%s req=%d height=%d result=envelope_valid", pullQuery.Address, pullQuery.RequestId, pullQuery.RequestedHeight)
	}

	if wantInline {
		if chits, handled := hm.consensusManager.TryHandlePullQueryInline(msg); handled {
			if chits == nil {
				hm.queryReplay.completeInline(reservation, nil)
				completed = true
				return nil, http.StatusOK, ""
			}
			if encoded, marshalErr := proto.Marshal(chits); marshalErr == nil && len(encoded) <= maxInlineChitsCacheBytes {
				hm.queryReplay.completeInline(reservation, encoded)
				completed = true
				return encoded, http.StatusOK, ""
			}
		}
	}

	if rt, ok := hm.consensusManager.Transport.(*consensus.RealTransport); ok {
		if err := rt.EnqueueReceivedMessage(msg); err != nil {
			logs.ConsensusTracef("event=query_rx peer=%s req=%d height=%d result=queue_rejected", pullQuery.Address, pullQuery.RequestId, pullQuery.RequestedHeight)
			hm.Logger.Warn("[Handler] Failed to enqueue PullQuery: %v", err)
			return nil, http.StatusServiceUnavailable, "Service temporarily unavailable"
		}
	}
	hm.queryReplay.completeInline(reservation, nil)
	completed = true
	return nil, http.StatusOK, ""
}
