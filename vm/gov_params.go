package vm

import (
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"fmt"
	"strconv"

	"google.golang.org/protobuf/proto"
)

type govParamsCacheStore interface {
	getCachedGovParams(chainID, height uint64) (protocol.EffectiveGovParams, *pb.GovParams, bool)
	setCachedGovParams(chainID, height uint64, params protocol.EffectiveGovParams, raw *pb.GovParams)
}

func (s *overlayStateView) getCachedGovParams(chainID, height uint64) (protocol.EffectiveGovParams, *pb.GovParams, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.govParamsCache.valid && s.govParamsCache.chainID == chainID && s.govParamsCache.height == height {
		return s.govParamsCache.params, s.govParamsCache.raw, true
	}
	return protocol.EffectiveGovParams{}, nil, false
}

func (s *overlayStateView) setCachedGovParams(chainID, height uint64, params protocol.EffectiveGovParams, raw *pb.GovParams) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.govParamsCache = cachedGovParams{valid: true, chainID: chainID, height: height, params: params, raw: raw}
}

func pbChangesToKV(changes []*pb.GovParamChange) ([]protocol.GovParamKV, error) {
	out := make([]protocol.GovParamKV, 0, len(changes))
	for _, ch := range changes {
		if ch == nil {
			return nil, fmt.Errorf("nil governance parameter change")
		}
		v, err := protocol.ParseStrictUint64Decimal(ch.Value)
		if err != nil {
			return nil, fmt.Errorf("invalid value for %q: %w", ch.Key, err)
		}
		out = append(out, protocol.GovParamKV{Key: ch.Key, Value: v})
	}
	return out, nil
}

func kvToPBChanges(kvs []protocol.GovParamKV) []*pb.GovParamChange {
	out := make([]*pb.GovParamChange, len(kvs))
	for i, kv := range kvs {
		out[i] = &pb.GovParamChange{Key: kv.Key, Value: strconv.FormatUint(kv.Value, 10)}
	}
	return out
}

                                                                                                                                      
func DecodeGovParamsAt(chainID, height uint64, raw []byte) (protocol.EffectiveGovParams, *pb.GovParams, error) {
	if !protocol.GovActive(chainID, height) || len(raw) == 0 {
		return protocol.DefaultEffectiveGovParams(chainID, height), nil, nil
	}
	var gp pb.GovParams
	if err := proto.Unmarshal(raw, &gp); err != nil {
		return protocol.EffectiveGovParams{}, nil, fmt.Errorf("decode gov params: %w", err)
	}
	kvs, err := pbChangesToKV(gp.Entries)
	if err != nil {
		return protocol.EffectiveGovParams{}, nil, err
	}
	eff, err := protocol.ApplyGovOverrides(chainID, height, kvs)
	if err != nil {
		return protocol.EffectiveGovParams{}, nil, err
	}
	return eff, &gp, nil
}

func loadGovParamsProto(sv StateView) (*pb.GovParams, error) {
	raw, exists, err := sv.Get(keys.KeyGovParams())
	if err != nil {
		return nil, err
	}
	if !exists || len(raw) == 0 {
		return &pb.GovParams{}, nil
	}
	var gp pb.GovParams
	if err := proto.Unmarshal(raw, &gp); err != nil {
		return nil, fmt.Errorf("decode gov params: %w", err)
	}
	return &gp, nil
}

                                                                                                                                            
                                                                                                                              
func EffectiveGovParamsAndScheduleAt(sv StateView, height uint64) (protocol.EffectiveGovParams, *pb.GovParams) {
	chainID := networkChainIDFromView(sv)
	if !protocol.GovActive(chainID, height) {
		return protocol.DefaultEffectiveGovParams(chainID, height), nil
	}
	if cache, ok := sv.(govParamsCacheStore); ok {
		if p, raw, hit := cache.getCachedGovParams(chainID, height); hit {
			return p, raw
		}
	}
	rawBytes, exists, err := sv.Get(keys.KeyGovParams())
	if err != nil || !exists || len(rawBytes) == 0 {
		def := protocol.DefaultEffectiveGovParams(chainID, height)
		if err == nil {
			if cache, ok := sv.(govParamsCacheStore); ok {
				cache.setCachedGovParams(chainID, height, def, nil)
			}
		}
		return def, nil
	}
	eff, gp, err := DecodeGovParamsAt(chainID, height, rawBytes)
	if err != nil {
		return protocol.DefaultEffectiveGovParams(chainID, height), nil
	}
	if cache, ok := sv.(govParamsCacheStore); ok {
		cache.setCachedGovParams(chainID, height, eff, gp)
	}
	return eff, gp
}

                                                                                                       
func EffectiveGovParamsAt(sv StateView, height uint64) protocol.EffectiveGovParams {
	p, _ := EffectiveGovParamsAndScheduleAt(sv, height)
	return p
}

func executionHeightFromView(sv StateView) uint64 {
	if sv == nil {
		return 0
	}
	if h, ok := sv.(interface{ ExecutionHeight() (uint64, bool) }); ok {
		if height, bound := h.ExecutionHeight(); bound {
			return height
		}
	}
	return 0
}
